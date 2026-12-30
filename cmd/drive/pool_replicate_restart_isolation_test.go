// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMultiLocalPoolReplicateRestartRecoveryIsolation(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "mpr-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "mpr-u", "user", 64<<20)
	stateDir := filepath.Join(root, "postgres", "state")
	bulkRoot := filepath.Join(root, "postgres", "bulk")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	savedTok := token
	t.Cleanup(func() {
		token = savedTok
		clearObservedDefaultMount()
	})

	createLocalPool := func(name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/admin/pools", superCookie,
			strings.NewReader(fmt.Sprintf(`{"name":%q,"driver":"local","budget":65536,"weight":1}`, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("create pool %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	srcA := createLocalPool("Local Rep Src A")
	dstA := createLocalPool("Local Rep Dst A")
	srcB := createLocalPool("Local Rep Src B")
	dstB := createLocalPool("Local Rep Dst B")

	uploadTo := func(pid, fname string, payload []byte) {
		t.Helper()
		if pin := callDrive("PATCH", "/api/v1/admin/users/mpr-u", superCookie,
			strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, pid)), jsonHdr); pin.Code != 200 {
			t.Fatalf("pin %s: %d %s", pid, pin.Code, pin.Body.String())
		}
		body, ct := multipartBody(t, "", fname, payload)
		if up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct}); up.Code != 200 {
			t.Fatalf("upload %s to %s: %d %s", fname, pid, up.Code, up.Body.String())
		}
		if unpin := callDrive("PATCH", "/api/v1/admin/users/mpr-u", superCookie,
			strings.NewReader(`{"poolId":""}`), jsonHdr); unpin.Code != 200 {
			t.Fatalf("unpin: %d %s", unpin.Code, unpin.Body.String())
		}
	}

	uploadTo(srcA, "a1.bin", bytes.Repeat([]byte("A"), 2048))
	uploadTo(srcA, "a2.bin", bytes.Repeat([]byte("B"), 3072))
	uploadTo(srcB, "b1.bin", bytes.Repeat([]byte("C"), 4096))
	uploadTo(srcB, "b2.bin", bytes.Repeat([]byte("D"), 5120))

	blobsA := d.rows("select id,size,hash from blobs where pool=$1 order by id", srcA)
	blobsB := d.rows("select id,size,hash from blobs where pool=$1 order by id", srcB)
	if len(blobsA) != 2 || len(blobsB) != 2 {
		t.Fatalf("expected 2 blobs per source pool, got A=%d B=%d", len(blobsA), len(blobsB))
	}
	a1ID, a1Size, a1Hash := blobsA[0].s("id"), blobsA[0].n("size"), blobsA[0].s("hash")
	a2ID, a2Size, a2Hash := blobsA[1].s("id"), blobsA[1].n("size"), blobsA[1].s("hash")
	b1ID, b1Size, b1Hash := blobsB[0].s("id"), blobsB[0].n("size"), blobsB[0].s("hash")
	b2ID, b2Size, b2Hash := blobsB[1].s("id"), blobsB[1].n("size"), blobsB[1].s("hash")
	totalA := a1Size + a2Size
	totalB := b1Size + b2Size

	findJob := func(jid string) M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/admin/jobs", superCookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("list jobs: %d %s", rec.Code, rec.Body.String())
		}
		items, _ := decodeJSON(t, rec)["items"].([]any)
		for _, raw := range items {
			m := M(raw.(map[string]any))
			if m.s("id") == jid {
				return m
			}
		}
		t.Fatalf("job %s not found", jid)
		return nil
	}

	poolUsedAPI := func(pid string) int64 {
		t.Helper()
		rec := callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("list pools: %d %s", rec.Code, rec.Body.String())
		}
		items, _ := decodeJSON(t, rec)["items"].([]any)
		for _, raw := range items {
			m := M(raw.(map[string]any))
			if m.s("id") == pid {
				return m.n("used")
			}
		}
		t.Fatalf("pool %s not found", pid)
		return -1
	}

	trackedSet := func(jid string) map[string]bool {
		out := map[string]bool{}
		for _, r := range d.rows("select object from job_objects where job=$1", jid) {
			out[r.s("object")] = true
		}
		return out
	}

	replicaSet := func(pid string) map[string]bool {
		out := map[string]bool{}
		for _, r := range d.rows("select blob from replicas where pool=$1", pid) {
			out[r.s("blob")] = true
		}
		return out
	}

	runTick := func() {
		d.rows("begin")
		d.runJob()
		d.rows("commit")
	}

	jobAction := func(jid, action string) {
		t.Helper()
		rec := callDrive("POST", "/api/v1/admin/jobs/"+jid+"/"+action, superCookie, strings.NewReader("{}"), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("%s job %s: %d %s", action, jid, rec.Code, rec.Body.String())
		}
	}

	assertAbsent := func(pid, blobID string) {
		t.Helper()
		if _, err := os.Lstat(filepath.Join(bulkRoot, pid, blobID)); !os.IsNotExist(err) {
			t.Fatalf("unexpected blob %s on pool %s: err=%v", blobID, pid, err)
		}
	}

	// Queue two concurrent local replicate jobs on two distinct local pool pairs.
	recA := callDrive("POST", "/api/v1/admin/pools/"+srcA+"/replicate", superCookie,
		strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, dstA)), jsonHdr)
	if recA.Code != 200 {
		t.Fatalf("queue jobA: %d %s", recA.Code, recA.Body.String())
	}
	jobA := decodeJSON(t, recA).s("id")

	recB := callDrive("POST", "/api/v1/admin/pools/"+srcB+"/replicate", superCookie,
		strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, dstB)), jsonHdr)
	if recB.Code != 200 {
		t.Fatalf("queue jobB: %d %s", recB.Code, recB.Body.String())
	}
	jobB := decodeJSON(t, recB).s("id")

	// Advance each job deterministically by exactly 1 of 2 blobs, then leave both paused mid-progress.
	jobAction(jobB, "pause")
	runTick()
	jobAction(jobA, "pause")
	jobAction(jobB, "resume")
	runTick()
	jobAction(jobB, "pause")

	// Verify mid-progress state before simulated process restart.
	if ja := findJob(jobA); ja.s("status") != "paused" || ja.s("source") != srcA || ja.s("target") != dstA ||
		ja.n("done") != 1 || ja.n("trackedObjects") != 1 || ja.n("remaining") != 1 || ja.n("remainingBytes") != a2Size {
		t.Fatalf("unexpected jobA mid-progress before restart: %v", ja)
	}
	if jb := findJob(jobB); jb.s("status") != "paused" || jb.s("source") != srcB || jb.s("target") != dstB ||
		jb.n("done") != 1 || jb.n("trackedObjects") != 1 || jb.n("remaining") != 1 || jb.n("remainingBytes") != b2Size {
		t.Fatalf("unexpected jobB mid-progress before restart: %v", jb)
	}

	// Simulate process restart via real startup bootstrap.
	clearObservedDefaultMount()
	runStartupBootstrap(stateDir)

	// Recover ONLY jobA per existing rules (resume -> run ticks to completion + 1 extra no-op tick).
	jobAction(jobA, "resume")
	runTick()
	runTick()
	runTick()

	// 1. jobA must complete with exact count (no double-counting a1) and exact accounting on dstA.
	jaDone := findJob(jobA)
	jaTracked := trackedSet(jobA)
	dstAReps := replicaSet(dstA)
	if jaDone.s("status") != "done" || jaDone.s("source") != srcA || jaDone.s("target") != dstA || jaDone.s("targetName") != "Local Rep Dst A" ||
		jaDone.n("done") != 2 || jaDone.n("trackedObjects") != 2 || jaDone.n("remaining") != 0 || jaDone.n("remainingBytes") != 0 ||
		len(jaTracked) != 2 || !jaTracked[a1ID] || !jaTracked[a2ID] ||
		len(dstAReps) != 2 || !dstAReps[a1ID] || !dstAReps[a2ID] {
		t.Fatalf("jobA completion/attribution mismatch after restart recovery: job=%v tracked=%v reps=%v", jaDone, jaTracked, dstAReps)
	}
	if usedDB, usedAPI := d.one(poolSQL+" where id=$1", dstA).n("used"), poolUsedAPI(dstA); usedDB != totalA || usedAPI != totalA {
		t.Fatalf("dstA accounting mismatch (expected %d, no double count): db=%d api=%d", totalA, usedDB, usedAPI)
	}
	if !d.verifyBlob(dstA, a1ID, a1Hash, a1Size) || !d.verifyBlob(dstA, a2ID, a2Hash, a2Size) {
		t.Fatal("dstA replicated blobs failed integrity verification")
	}
	assertAbsent(dstA, b1ID)
	assertAbsent(dstA, b2ID)

	// 2. Unrecovered jobB must remain strictly isolated in target pool attribution, progress, and accounting.
	jbStill := findJob(jobB)
	jbTracked := trackedSet(jobB)
	dstBReps := replicaSet(dstB)
	if jbStill.s("status") != "paused" || jbStill.s("source") != srcB || jbStill.s("target") != dstB || jbStill.s("targetName") != "Local Rep Dst B" ||
		jbStill.n("done") != 1 || jbStill.n("trackedObjects") != 1 || jbStill.n("remaining") != 1 || jbStill.n("remainingBytes") != b2Size ||
		len(jbTracked) != 1 || !jbTracked[b1ID] || jbTracked[a1ID] || jbTracked[a2ID] ||
		len(dstBReps) != 1 || !dstBReps[b1ID] || dstBReps[b2ID] || dstBReps[a1ID] || dstBReps[a2ID] {
		t.Fatalf("jobB cross-contaminated after jobA restart recovery: job=%v tracked=%v reps=%v", jbStill, jbTracked, dstBReps)
	}
	if usedDB, usedAPI := d.one(poolSQL+" where id=$1", dstB).n("used"), poolUsedAPI(dstB); usedDB != b1Size || usedAPI != b1Size {
		t.Fatalf("dstB accounting distorted after jobA recovery (expected %d): db=%d api=%d", b1Size, usedDB, usedAPI)
	}
	if !d.verifyBlob(dstB, b1ID, b1Hash, b1Size) {
		t.Fatal("dstB pre-restart blob b1 failed integrity verification")
	}
	assertAbsent(dstB, b2ID)
	assertAbsent(dstB, a1ID)
	assertAbsent(dstB, a2ID)

	// 3. Subsequent recovery of jobB replicates ONLY remaining b2 without double-counting b1 or disturbing jobA/dstA.
	jobAction(jobB, "resume")
	runTick()
	runTick()

	jbDone := findJob(jobB)
	jbFinalTracked := trackedSet(jobB)
	dstBFinalReps := replicaSet(dstB)
	if jbDone.s("status") != "done" || jbDone.s("target") != dstB || jbDone.n("done") != 2 || jbDone.n("trackedObjects") != 2 ||
		jbDone.n("remaining") != 0 || jbDone.n("remainingBytes") != 0 ||
		len(jbFinalTracked) != 2 || !jbFinalTracked[b1ID] || !jbFinalTracked[b2ID] ||
		len(dstBFinalReps) != 2 || !dstBFinalReps[b1ID] || !dstBFinalReps[b2ID] {
		t.Fatalf("jobB final completion/attribution mismatch: job=%v tracked=%v reps=%v", jbDone, jbFinalTracked, dstBFinalReps)
	}
	if usedDB, usedAPI := d.one(poolSQL+" where id=$1", dstB).n("used"), poolUsedAPI(dstB); usedDB != totalB || usedAPI != totalB {
		t.Fatalf("dstB final accounting mismatch (expected %d, no double count): db=%d api=%d", totalB, usedDB, usedAPI)
	}
	if !d.verifyBlob(dstB, b1ID, b1Hash, b1Size) || !d.verifyBlob(dstB, b2ID, b2Hash, b2Size) {
		t.Fatal("dstB final replicated blobs failed integrity verification")
	}
	if jaFrozen := findJob(jobA); jaFrozen.s("status") != "done" || jaFrozen.n("done") != 2 || jaFrozen.n("trackedObjects") != 2 || poolUsedAPI(dstA) != totalA {
		t.Fatalf("completed jobA/dstA mutated by jobB recovery: job=%v dstAUsed=%d", jaFrozen, poolUsedAPI(dstA))
	}
}
