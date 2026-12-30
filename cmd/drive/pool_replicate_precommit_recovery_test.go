// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestLocalReplicatePreCommitInterruptRestartRecovery(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "lrp-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "lrp-u", "user", 64<<20)
	stateDir := filepath.Join(root, "postgres", "state")
	bulkRoot := filepath.Join(root, "postgres", "bulk")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	savedTok := token
	savedRenameNoReplace, savedSyncPool := renameJobNoReplaceFn, syncJobPoolFn
	savedStat := statPoolFS
	t.Cleanup(func() {
		token = savedTok
		renameJobNoReplaceFn = savedRenameNoReplace
		syncJobPoolFn = savedSyncPool
		statPoolFS = savedStat
		clearObservedDefaultMount()
	})

	createLocalPool := func(name string, budget int64) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/admin/pools", superCookie,
			strings.NewReader(fmt.Sprintf(`{"name":%q,"driver":"local","budget":%d,"weight":1}`, name, budget)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("create local pool %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	srcPool := createLocalPool("Rep PreCommit Src", 0)
	dstPool := createLocalPool("Rep PreCommit Dst", 8192)

	if pin := callDrive("PATCH", "/api/v1/admin/users/lrp-u", superCookie,
		strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, srcPool)), jsonHdr); pin.Code != 200 {
		t.Fatalf("pin lrp-u: %d %s", pin.Code, pin.Body.String())
	}
	upload := func(fname string, payload []byte) string {
		t.Helper()
		body, ct := multipartBody(t, "", fname, payload)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 {
			t.Fatalf("upload %s: %d %s", fname, up.Code, up.Body.String())
		}
		return decodeJSON(t, up).s("id")
	}

	payloadSmall := bytes.Repeat([]byte("R1"), 1024) // 2048 B
	payloadLarge := bytes.Repeat([]byte("R2"), 1536) // 3072 B
	fileSmall := upload("r1.bin", payloadSmall)
	fileLarge := upload("r2.bin", payloadLarge)
	if unpin := callDrive("PATCH", "/api/v1/admin/users/lrp-u", superCookie,
		strings.NewReader(`{"poolId":""}`), jsonHdr); unpin.Code != 200 {
		t.Fatalf("unpin lrp-u: %d %s", unpin.Code, unpin.Body.String())
	}

	// Query in exact runJob() order (order by b.id) rather than guessing by upload order.
	blobs := d.rows("select id,size,hash from blobs where pool=$1 order by id", srcPool)
	if len(blobs) != 2 {
		t.Fatalf("expected 2 blobs on srcPool, got %d", len(blobs))
	}
	b1ID, b1Size, b1Hash := blobs[0].s("id"), blobs[0].n("size"), blobs[0].s("hash")
	b2ID, b2Size, b2Hash := blobs[1].s("id"), blobs[1].n("size"), blobs[1].s("hash")
	b1Payload := payloadSmall
	if b1Size == int64(len(payloadLarge)) {
		b1Payload = payloadLarge
	}
	totalBytes := b1Size + b2Size

	repRec := callDrive("POST", "/api/v1/admin/pools/"+srcPool+"/replicate", superCookie,
		strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, dstPool)), jsonHdr)
	if repRec.Code != 200 {
		t.Fatalf("queue replicate: %d %s", repRec.Code, repRec.Body.String())
	}
	jobID := decodeJSON(t, repRec).s("id")

	findJob := func() M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/admin/jobs", superCookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("list jobs: %d %s", rec.Code, rec.Body.String())
		}
		items, _ := decodeJSON(t, rec)["items"].([]any)
		for _, raw := range items {
			m := M(raw.(map[string]any))
			if m.s("id") == jobID {
				return m
			}
		}
		t.Fatalf("job %s not found", jobID)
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

	assertDstEntries := func(stage string, expectedBlobs ...string) {
		t.Helper()
		want := map[string]bool{".drive": true}
		for _, bid := range expectedBlobs {
			want[bid] = true
		}
		ents, err := os.ReadDir(filepath.Join(bulkRoot, dstPool))
		if err != nil {
			t.Fatalf("%s ReadDir dstPool: %v", stage, err)
		}
		if len(ents) != len(want) {
			names := make([]string, 0, len(ents))
			for _, e := range ents {
				names = append(names, e.Name())
			}
			t.Fatalf("%s unexpected dstPool entries: got=%v want=%v", stage, names, want)
		}
		for _, bid := range expectedBlobs {
			fi, err := os.Lstat(filepath.Join(bulkRoot, dstPool, bid))
			if err != nil {
				t.Fatalf("%s Lstat %s: %v", stage, bid, err)
			}
			if st, ok := fi.Sys().(*syscall.Stat_t); !ok || st.Nlink != 1 {
				t.Fatalf("%s expected nlink=1 for %s, got %v", stage, bid, fi.Sys())
			}
		}
	}

	// 1. Pre-commit interrupt on b1: target file is atomically renamed & synced onto dstPool,
	// then DB rolls back before COMMIT.
	var ops []string
	renameJobNoReplaceFn = func(pid, oldBase, newBase string) error {
		if pid == dstPool && newBase == b1ID {
			ops = append(ops, "rename_noreplace")
		}
		return savedRenameNoReplace(pid, oldBase, newBase)
	}
	syncJobPoolFn = func(pid string) {
		if pid == dstPool {
			ops = append(ops, "sync")
		}
		savedSyncPool(pid)
	}
	d.rows("begin")
	d.runJob()
	d.rows("rollback")
	renameJobNoReplaceFn, syncJobPoolFn = savedRenameNoReplace, savedSyncPool

	if len(ops) != 2 || ops[0] != "rename_noreplace" || ops[1] != "sync" {
		t.Fatalf("expected atomic publish order [rename_noreplace sync], got %v", ops)
	}
	assertDstEntries("after pre-commit rollback", b1ID)

	dstPath1 := filepath.Join(bulkRoot, dstPool, b1ID)
	origInfo1, err := os.Stat(dstPath1)
	if err != nil {
		t.Fatalf("expected b1 landed on dstPool: %v", err)
	}
	if got, err := os.ReadFile(dstPath1); err != nil || !bytes.Equal(got, b1Payload) {
		t.Fatalf("landed b1 payload mismatch: err=%v len=%d", err, len(got))
	}
	if p := d.one("select pool from blobs where id=$1", b1ID).s("pool"); p != srcPool || !d.verifyBlob(srcPool, b1ID, b1Hash, b1Size) {
		t.Fatalf("source b1 must stay intact on srcPool after pre-commit rollback, pool=%s", p)
	}
	if n := d.one("select count(*) n from replicas where blob=$1", b1ID).n("n"); n != 0 {
		t.Fatalf("expected 0 replicas after pre-commit rollback, got %d", n)
	}
	if n := d.one("select count(*) n from job_objects where job=$1", jobID).n("n"); n != 0 {
		t.Fatalf("expected 0 job_objects after pre-commit rollback, got %d", n)
	}
	if dstUsed := d.one(poolSQL+" where id=$1", dstPool).n("used"); dstUsed != 0 {
		t.Fatalf("expected dstPool used=0 after pre-commit rollback, got %d", dstUsed)
	}
	if j0 := findJob(); j0.s("status") != "queued" || j0.n("done") != 0 || j0.n("trackedObjects") != 0 || j0.n("remaining") != 2 || j0.n("remainingBytes") != totalBytes {
		t.Fatalf("unexpected job state after pre-commit rollback: %v", j0)
	}

	// 2. Simulate process restart, then recover under tight physical free space (< b1Size):
	// runJob must verify & reuse dstPath1 in-place (same inode), keep srcPool primary, and record 1 permanent replica.
	clearObservedDefaultMount()
	runStartupBootstrap(stateDir)

	statPoolFS = func(p string) (fsStats, error) {
		st, err := savedStat(p)
		if err == nil {
			st.free = 512
			st.rawWritable = 512
		}
		return st, err
	}
	if _, _, evals := d.snapshotPools(); evals[dstPool].canFit(b1Size) {
		t.Fatal("expected simulated free space < b1Size to prove in-place reuse")
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	statPoolFS = savedStat

	afterInfo1, err := os.Stat(dstPath1)
	if err != nil {
		t.Fatalf("reused dstPath1 missing: %v", err)
	}
	if !os.SameFile(origInfo1, afterInfo1) {
		t.Fatal("restart recovery must verify and reuse pre-landed b1 in-place without overwriting")
	}
	assertDstEntries("after b1 in-place reuse commit", b1ID)
	if p := d.one("select pool from blobs where id=$1", b1ID).s("pool"); p != srcPool {
		t.Fatalf("replicate recovery must keep b1 primary on srcPool, got %s", p)
	}
	if !d.verifyBlob(srcPool, b1ID, b1Hash, b1Size) || !d.verifyBlob(dstPool, b1ID, b1Hash, b1Size) {
		t.Fatal("b1 integrity verification failed on srcPool or dstPool after recovery")
	}
	if r := d.one("select pool,keep_until from replicas where blob=$1 and pool=$2", b1ID, dstPool); r == nil || r["keep_until"] != nil {
		t.Fatalf("expected permanent replica (keep_until IS NULL) on dstPool for b1, got %v", r)
	}
	if n := d.one("select count(*) n from replicas where pool=$1", dstPool).n("n"); n != 1 {
		t.Fatalf("expected exactly 1 replica on dstPool after b1 recovery, got %d", n)
	}
	if j1 := findJob(); j1.s("status") != "queued" || j1.n("done") != 1 || j1.n("trackedObjects") != 1 || j1.n("remaining") != 1 || j1.n("remainingBytes") != b2Size {
		t.Fatalf("unexpected job state after b1 recovery: %v", j1)
	}
	if usedDB, usedAPI := d.one(poolSQL+" where id=$1", dstPool).n("used"), poolUsedAPI(dstPool); usedDB != b1Size || usedAPI != b1Size {
		t.Fatalf("dstPool used mismatch after b1 recovery (want %d): db=%d api=%d", b1Size, usedDB, usedAPI)
	}
	if srcUsed := d.one(poolSQL+" where id=$1", srcPool).n("used"); srcUsed != totalBytes {
		t.Fatalf("srcPool used mismatch after b1 recovery: got %d want %d", srcUsed, totalBytes)
	}
	if sp := decodeJSON(t, callDrive("GET", "/api/v1/space", userCookie, nil, nil)); sp.n("used") != totalBytes {
		t.Fatalf("user space must stay %d without replica double-count, got %v", totalBytes, sp)
	}

	// 3. Unknown regular file at dstPool/<b2> must fail cleanly without overwriting it or altering accounting.
	dstPath2 := filepath.Join(bulkRoot, dstPool, b2ID)
	unknownData := []byte("unknown-existing-content-must-not-be-overwritten")
	if err := os.WriteFile(dstPath2, unknownData, 0600); err != nil {
		t.Fatal(err)
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")

	if jFail := findJob(); jFail.s("status") != "failed" || jFail.s("error") == "" || jFail.n("done") != 1 || jFail.n("trackedObjects") != 1 || jFail.n("remaining") != 1 || jFail.n("remainingBytes") != b2Size {
		t.Fatalf("unknown file at dstPath2 must fail replicate cleanly: %v", jFail)
	}
	if got, err := os.ReadFile(dstPath2); err != nil || !bytes.Equal(got, unknownData) {
		t.Fatalf("unknown file at dstPath2 must never be overwritten: err=%v got=%q", err, string(got))
	}
	if p := d.one("select pool from blobs where id=$1", b2ID).s("pool"); p != srcPool || !d.verifyBlob(srcPool, b2ID, b2Hash, b2Size) {
		t.Fatalf("source b2 must remain intact after unknown-file refusal, pool=%s", p)
	}
	if n := d.one("select count(*) n from replicas where pool=$1", dstPool).n("n"); n != 1 {
		t.Fatalf("refused b2 must not insert replica, got %d", n)
	}
	if dstUsed := d.one(poolSQL+" where id=$1", dstPool).n("used"); dstUsed != b1Size {
		t.Fatalf("refused b2 must keep dstPool used=%d, got %d", b1Size, dstUsed)
	}

	// 4. Clear obstructing unknown file, retry to completion (+ extra no-op tick):
	// b1 must not be re-copied or double-counted, and both replicas/accounting/downloads remain exact.
	if err := os.Remove(dstPath2); err != nil {
		t.Fatal(err)
	}
	if ret := callDrive("POST", "/api/v1/admin/jobs/"+jobID+"/retry", superCookie, strings.NewReader("{}"), jsonHdr); ret.Code != 200 {
		t.Fatalf("retry replicate: %d %s", ret.Code, ret.Body.String())
	}
	for range 3 {
		d.rows("begin")
		d.runJob()
		d.rows("commit")
	}

	finalInfo1, err := os.Stat(dstPath1)
	if err != nil || !os.SameFile(origInfo1, finalInfo1) {
		t.Fatalf("b1 must stay untouched in-place across remaining replicate ticks: err=%v", err)
	}
	assertDstEntries("after replicate completion", b1ID, b2ID)
	if jDone := findJob(); jDone.s("status") != "done" || jDone.n("done") != 2 || jDone.n("trackedObjects") != 2 || jDone.n("remaining") != 0 || jDone.n("remainingBytes") != 0 {
		t.Fatalf("unexpected completed replicate job state: %v", jDone)
	}
	if n := d.one("select count(*) n from replicas where pool=$1 and keep_until is null", dstPool).n("n"); n != 2 {
		t.Fatalf("expected 2 permanent replicas on dstPool, got %d", n)
	}
	if n := d.one("select count(*) n from replicas where blob in ($1,$2)", b1ID, b2ID).n("n"); n != 2 {
		t.Fatalf("expected exactly 2 total replica rows (no duplicate), got %d", n)
	}
	if usedDB, usedAPI := d.one(poolSQL+" where id=$1", dstPool).n("used"), poolUsedAPI(dstPool); usedDB != totalBytes || usedAPI != totalBytes {
		t.Fatalf("dstPool final used mismatch (want %d): db=%d api=%d", totalBytes, usedDB, usedAPI)
	}
	if srcUsed := d.one(poolSQL+" where id=$1", srcPool).n("used"); srcUsed != totalBytes {
		t.Fatalf("srcPool final used mismatch: got %d want %d", srcUsed, totalBytes)
	}
	if sp := decodeJSON(t, callDrive("GET", "/api/v1/space", userCookie, nil, nil)); sp.n("used") != totalBytes {
		t.Fatalf("final user space must remain %d, got %v", totalBytes, sp)
	}
	if !d.verifyBlob(srcPool, b1ID, b1Hash, b1Size) || !d.verifyBlob(srcPool, b2ID, b2Hash, b2Size) ||
		!d.verifyBlob(dstPool, b1ID, b1Hash, b1Size) || !d.verifyBlob(dstPool, b2ID, b2Hash, b2Size) {
		t.Fatal("final blob integrity check failed on srcPool or dstPool")
	}
	if dl1 := callDrive("GET", "/api/v1/files/"+fileSmall+"/download", userCookie, nil, nil); dl1.Code != 200 || !bytes.Equal(dl1.Body.Bytes(), payloadSmall) {
		t.Fatalf("r1.bin download mismatch: code=%d", dl1.Code)
	}
	if dl2 := callDrive("GET", "/api/v1/files/"+fileLarge+"/download", userCookie, nil, nil); dl2.Code != 200 || !bytes.Equal(dl2.Body.Bytes(), payloadLarge) {
		t.Fatalf("r2.bin download mismatch: code=%d", dl2.Code)
	}
}
