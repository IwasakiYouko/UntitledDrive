// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLocalPoolRetirementAndDeadSpaceReclaim(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "pool-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "pool-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	// 1. Default pool can never be retired.
	if rec := callDrive("DELETE", "/api/v1/admin/pools/default", superCookie, nil, nil); rec.Code != 409 {
		t.Fatalf("expected 409 deleting default pool, got %d %s", rec.Code, rec.Body.String())
	}

	// 2. Create a tight-budget local pool (4096 bytes) and pin pool-u to it.
	mk := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"Temp Local","driver":"local","budget":4096,"weight":1}`), map[string]string{"Content-Type": "application/json"})
	if mk.Code != 200 {
		t.Fatalf("create local pool: %d %s", mk.Code, mk.Body.String())
	}
	poolID := decodeJSON(t, mk).s("id")
	if pin := callDrive("PATCH", "/api/v1/admin/users/pool-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, poolID)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("pin user to pool: %d %s", pin.Code, pin.Body.String())
	}
	// Pinned user blocks pool retirement.
	if rec := callDrive("DELETE", "/api/v1/admin/pools/"+poolID, superCookie, nil, nil); rec.Code != 409 {
		t.Fatalf("expected 409 while user pinned to pool, got %d", rec.Code)
	}

	// 3. Upload two 1800-byte small files -> both packed on poolID.
	dataA := bytes.Repeat([]byte("A"), 1800)
	dataB := bytes.Repeat([]byte("B"), 1800)
	bodyA, ctA := multipartBody(t, "", "a.bin", dataA)
	upA := callDrive("POST", "/api/v1/files", userCookie, bodyA, map[string]string{"Content-Type": ctA})
	if upA.Code != 200 {
		t.Fatalf("upload a.bin: %d %s", upA.Code, upA.Body.String())
	}
	fileA := decodeJSON(t, upA).s("id")
	bodyB, ctB := multipartBody(t, "", "b.bin", dataB)
	upB := callDrive("POST", "/api/v1/files", userCookie, bodyB, map[string]string{"Content-Type": ctB})
	if upB.Code != 200 {
		t.Fatalf("upload b.bin: %d %s", upB.Code, upB.Body.String())
	}
	fileB := decodeJSON(t, upB).s("id")

	// Budget enforcement: 4096 - 3600 < 1000 must reject 507.
	bodyOver, ctOver := multipartBody(t, "", "over.bin", bytes.Repeat([]byte("X"), 1000))
	if over := callDrive("POST", "/api/v1/files", userCookie, bodyOver, map[string]string{"Content-Type": ctOver}); over.Code != 507 {
		t.Fatalf("expected 507 over pool budget, got %d %s", over.Code, over.Body.String())
	}

	pkRow := d.one("select id from packs where pool=$1", poolID)
	if pkRow == nil {
		t.Fatal("expected pack row for local pool")
	}
	packID := pkRow.s("id")
	packPath := filepath.Join(bulkRoot, poolID, "packs", packID)
	sentinelPath := filepath.Join(bulkRoot, poolID, ".drive")

	// Unpin user: active packed blobs still block retirement, and rejection must not delete disk files.
	if unpin := callDrive("PATCH", "/api/v1/admin/users/pool-u", superCookie, strings.NewReader(`{"poolId":""}`), map[string]string{"Content-Type": "application/json"}); unpin.Code != 200 {
		t.Fatalf("unpin user: %d", unpin.Code)
	}
	if rec := callDrive("DELETE", "/api/v1/admin/pools/"+poolID, superCookie, nil, nil); rec.Code != 409 {
		t.Fatalf("expected 409 with active packed blobs, got %d", rec.Code)
	}
	if _, err := os.Stat(packPath); err != nil {
		t.Fatalf("rejected retire deleted pack file: %v", err)
	}
	if _, err := os.Stat(sentinelPath); err != nil {
		t.Fatalf("rejected retire deleted sentinel: %v", err)
	}

	// 4. Purge a.bin only -> partial pack is NOT compacted, deadBytes counts retired entry.
	if r := callDrive("DELETE", "/api/v1/files/"+fileA, userCookie, nil, nil); r.Code != 204 {
		t.Fatalf("trash a.bin: %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/files/"+fileA+"/purge", userCookie, nil, nil); r.Code != 204 {
		t.Fatalf("purge a.bin: %d", r.Code)
	}
	d.rows("delete from blobs b where not exists(select from versions where blob=b.id) and not exists(select from replicas where blob=b.id)")
	d.collectGarbage()
	pState := d.one(poolSQL+" where id=$1", poolID)
	if pState.n("deadBytes") != 1800+packHeaderSize || pState.n("used") != 1800 {
		t.Fatalf("unexpected partial pack state: %v", pState)
	}
	if _, err := os.Stat(packPath); err != nil {
		t.Fatalf("partial pack file should still exist: %v", err)
	}

	// 5. Purge b.bin -> deferred garbage still blocks retirement until eligible.
	if r := callDrive("DELETE", "/api/v1/files/"+fileB, userCookie, nil, nil); r.Code != 204 {
		t.Fatalf("trash b.bin: %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/files/"+fileB+"/purge", userCookie, nil, nil); r.Code != 204 {
		t.Fatalf("purge b.bin: %d", r.Code)
	}
	d.rows("delete from blobs b where not exists(select from versions where blob=b.id) and not exists(select from replicas where blob=b.id)")
	d.rows("update garbage set eligible=now()+interval '1 day' where pool=$1", poolID)
	d.collectGarbage()
	if rec := callDrive("DELETE", "/api/v1/admin/pools/"+poolID, superCookie, nil, nil); rec.Code != 409 {
		t.Fatalf("expected 409 while deferred garbage exists, got %d", rec.Code)
	}

	// Once garbage becomes eligible, collectGarbage reclaims the 100% empty pack and deadBytes drops to 0.
	d.rows("update garbage set eligible=now()-interval '1 second' where pool=$1", poolID)
	d.collectGarbage()
	pState = d.one(poolSQL+" where id=$1", poolID)
	if pState.n("deadBytes") != 0 || pState.n("used") != 0 || d.one("select id from packs where pool=$1", poolID) != nil {
		t.Fatalf("expected empty pack & deadBytes reclaimed, got %v", pState)
	}
	if _, err := os.Stat(packPath); !os.IsNotExist(err) {
		t.Fatalf("expected empty pack file removed from disk, got err=%v", err)
	}

	// Dead-space budget reclamation verified: a 3000-byte upload now fits within the 4096-byte budget!
	if pin := callDrive("PATCH", "/api/v1/admin/users/pool-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, poolID)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("re-pin user: %d", pin.Code)
	}
	dataC := bytes.Repeat([]byte("C"), 3000)
	bodyC, ctC := multipartBody(t, "", "c.bin", dataC)
	upC := callDrive("POST", "/api/v1/files", userCookie, bodyC, map[string]string{"Content-Type": ctC})
	if upC.Code != 200 {
		t.Fatalf("upload c.bin after deadBytes reclaim failed: %d %s", upC.Code, upC.Body.String())
	}
	if unpin := callDrive("PATCH", "/api/v1/admin/users/pool-u", superCookie, strings.NewReader(`{"poolId":""}`), map[string]string{"Content-Type": "application/json"}); unpin.Code != 200 {
		t.Fatalf("unpin user: %d", unpin.Code)
	}

	// 6. Active migration job and post-migration 7-day retained replica both block retirement.
	mig := callDrive("POST", "/api/v1/admin/pools/"+poolID+"/migrate", superCookie, strings.NewReader(`{"targetId":"default"}`), map[string]string{"Content-Type": "application/json"})
	if mig.Code != 200 {
		t.Fatalf("queue migrate: %d %s", mig.Code, mig.Body.String())
	}
	if rec := callDrive("DELETE", "/api/v1/admin/pools/"+poolID, superCookie, nil, nil); rec.Code != 409 {
		t.Fatalf("expected 409 while migrate job queued, got %d", rec.Code)
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	if rec := callDrive("DELETE", "/api/v1/admin/pools/"+poolID, superCookie, nil, nil); rec.Code != 409 {
		t.Fatalf("expected 409 while 7-day post-migration replica retained, got %d", rec.Code)
	}

	// Expire retained replica and drain garbage.
	d.rows("update replicas set keep_until=now()-interval '1 second' where pool=$1", poolID)
	d.rows("with stale as (delete from replicas r where keep_until<=now() returning pool,blob) insert into garbage select pool,blob from stale on conflict do nothing")
	d.collectGarbage()

	// 7. In-flight upload blocks retirement.
	if pin := callDrive("PATCH", "/api/v1/admin/users/pool-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, poolID)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("pin for upload: %d", pin.Code)
	}
	tusUp := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "512",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "inflight.bin"}),
	})
	if tusUp.Code != 201 {
		t.Fatalf("create in-flight upload: %d %s", tusUp.Code, tusUp.Body.String())
	}
	tusLoc := tusUp.Header().Get("Location")
	if unpin := callDrive("PATCH", "/api/v1/admin/users/pool-u", superCookie, strings.NewReader(`{"poolId":""}`), map[string]string{"Content-Type": "application/json"}); unpin.Code != 200 {
		t.Fatalf("unpin after tus create: %d", unpin.Code)
	}
	if rec := callDrive("DELETE", "/api/v1/admin/pools/"+poolID, superCookie, nil, nil); rec.Code != 409 {
		t.Fatalf("expected 409 with in-flight upload, got %d", rec.Code)
	}
	if cancel := callDrive("DELETE", tusLoc, userCookie, nil, map[string]string{"Tus-Resumable": "1.0.0"}); cancel.Code != 204 {
		t.Fatalf("cancel upload: %d", cancel.Code)
	}
	d.collectGarbage()

	// 8. Even with a lingering empty pack row (and readonly pool), retirement succeeds (204)
	//    and cleans up packs metadata + on-disk pack file, sentinel, and pool directory.
	if ro := callDrive("PATCH", "/api/v1/admin/pools/"+poolID, superCookie, strings.NewReader(`{"status":"readonly"}`), map[string]string{"Content-Type": "application/json"}); ro.Code != 200 {
		t.Fatalf("set readonly: %d %s", ro.Code, ro.Body.String())
	}
	leftoverID := "pk-empty-leftover"
	d.rows("insert into packs(id,pool,bytes,dead,sealed) values($1,$2,64,64,true)", leftoverID, poolID)
	leftoverDir := filepath.Join(bulkRoot, poolID, "packs")
	if err := os.MkdirAll(leftoverDir, 0700); err != nil {
		t.Fatal(err)
	}
	leftoverFile := filepath.Join(leftoverDir, leftoverID)
	if err := os.WriteFile(leftoverFile, make([]byte, 64), 0600); err != nil {
		t.Fatal(err)
	}

	retire := callDrive("DELETE", "/api/v1/admin/pools/"+poolID, superCookie, nil, nil)
	if retire.Code != 204 {
		t.Fatalf("expected 204 retiring emptied local pool with empty pack row, got %d %s", retire.Code, retire.Body.String())
	}
	if d.one("select id from pools where id=$1", poolID) != nil || d.one("select id from packs where pool=$1", poolID) != nil {
		t.Fatal("retired pool or empty pack row still exists in DB")
	}
	if _, err := os.Stat(filepath.Join(bulkRoot, poolID)); !os.IsNotExist(err) {
		t.Fatalf("expected retired pool directory removed on disk, got err=%v", err)
	}

	// 9. Reusing the retired pool name creates a fresh pool ID cleanly without old packs.
	mk2 := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"Temp Local","driver":"local","budget":8192,"weight":1}`), map[string]string{"Content-Type": "application/json"})
	if mk2.Code != 200 {
		t.Fatalf("recreate pool with same name: %d %s", mk2.Code, mk2.Body.String())
	}
	newPoolID := decodeJSON(t, mk2).s("id")
	if newPoolID == "" || newPoolID == poolID {
		t.Fatalf("expected fresh pool id, got %q (old %q)", newPoolID, poolID)
	}
	if pin := callDrive("PATCH", "/api/v1/admin/users/pool-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, newPoolID)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("pin to recreated pool: %d", pin.Code)
	}
	freshData := []byte("fresh-pool-content-after-recreate")
	bodyF, ctF := multipartBody(t, "", "fresh.txt", freshData)
	upF := callDrive("POST", "/api/v1/files", userCookie, bodyF, map[string]string{"Content-Type": ctF})
	if upF.Code != 200 {
		t.Fatalf("upload to recreated pool failed: %d %s", upF.Code, upF.Body.String())
	}
	freshID := decodeJSON(t, upF).s("id")
	dl := callDrive("GET", "/api/v1/files/"+freshID+"/download", userCookie, nil, nil)
	if dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), freshData) {
		t.Fatalf("download from recreated pool failed: %d %q", dl.Code, dl.Body.String())
	}
}

func TestNodeRevocationEnforcedInRemoteAccess(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "nd-sup", "superadmin", 64<<20)
	_ = seedUserSession(d, "nd-u", "user", 64<<20)

	prevProfiles := profiles
	profiles = map[string]profile{
		"node1": {Driver: "node", URL: "https://127.0.0.1:9445/store", CA: "/ca.pem", Cert: "/c.pem", Key: "/k.pem", Approved: true},
	}
	t.Cleanup(func() { profiles = prevProfiles })

	driverAvail := func() bool {
		rec := callDrive("GET", "/api/v1/admin/drivers", superCookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("drivers: %d %s", rec.Code, rec.Body.String())
		}
		result := decodeJSON(t, rec)
		records, _ := result["compatibility"].(map[string]any)
		// Local selection, enrollment and revocation must not change release evidence.
		for status, targets := range map[string][]string{
			"unknown":    {"xfs", "ext4"},
			"pending":    {"openssh", "samba", "windows", "nfsv4", "aws-s3", "minio", "r2", "node"},
			"unreleased": {"rclone-sftp", "rclone-s3", "azure", "ftps", "gcs"},
		} {
			for _, target := range targets {
				record, _ := records[target].(map[string]any)
				if record["status"] != status || len(record) != 1 {
					t.Fatalf("unexpected release record for %s, expected only status %s", target, status)
				}
			}
		}
		if _, ok := records["profile-node1"]; ok {
			t.Fatal("local profile leaked into release records")
		}
		items, _ := result["items"].([]any)
		for _, raw := range items {
			m := M(raw.(map[string]any))
			if m.s("id") == "profile-node1" {
				return m.b("available")
			}
		}
		t.Fatal("profile-node1 missing from /admin/drivers")
		return false
	}

	// 1. Unenrolled node profile cannot be registered as a pool yet.
	if driverAvail() {
		t.Fatal("unenrolled node profile must not be available for pool creation")
	}
	unapprovedPool := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"Node Pool","driver":"profile-node1","budget":1048576,"weight":1}`), map[string]string{"Content-Type": "application/json"})
	if unapprovedPool.Code != 503 || !strings.Contains(unapprovedPool.Body.String(), `"profile"`) {
		t.Fatalf("expected 503 profile for unenrolled node, got %d %s", unapprovedPool.Code, unapprovedPool.Body.String())
	}

	// 2. Issuing a new enrollment code supersedes any prior unconsumed code.
	code1 := decodeJSON(t, callDrive("POST", "/api/v1/admin/nodes", superCookie, strings.NewReader(`{"profile":"node1"}`), map[string]string{"Content-Type": "application/json"})).s("code")
	iss2 := decodeJSON(t, callDrive("POST", "/api/v1/admin/nodes", superCookie, strings.NewReader(`{"profile":"node1"}`), map[string]string{"Content-Type": "application/json"}))
	enrollID, code2 := iss2.s("id"), iss2.s("code")
	fp := strings.Repeat("cd", 32)
	oldClaim := callDrive("POST", "/api/v1/node-enrollment", "", strings.NewReader(fmt.Sprintf(`{"code":%q,"nodeId":"node-one","fingerprint":%q}`, code1, fp)), map[string]string{"Origin": "", "Content-Type": "application/json"})
	if oldClaim.Code != 403 {
		t.Fatalf("expected 403 claiming superseded code, got %d", oldClaim.Code)
	}
	claim := callDrive("POST", "/api/v1/node-enrollment", "", strings.NewReader(fmt.Sprintf(`{"code":%q,"nodeId":"node-one","fingerprint":%q}`, code2, fp)), map[string]string{"Origin": "", "Content-Type": "application/json"})
	if claim.Code != 200 {
		t.Fatalf("claim code2: %d %s", claim.Code, claim.Body.String())
	}
	if app := callDrive("POST", "/api/v1/admin/nodes/"+enrollID+"/approve", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}); app.Code != 200 {
		t.Fatalf("approve node: %d %s", app.Code, app.Body.String())
	}
	if !driverAvail() {
		t.Fatal("approved node profile should now be available")
	}

	// Seed a pool row bound to profile node1 (avoids network probe in offline unit test).
	d.addPool("node-pool-1", "Node Pool", 1<<20, 1)
	d.rows("update pools set driver='node',profile='node1',endpoint_id=$1 where id='node-pool-1'", profiles["node1"].identity())
	d.rows("update users set pool='node-pool-1' where id='nd-u'")

	if _, ok := d.remote("node-pool-1"); !ok {
		t.Fatal("approved node pool should be accessible via remote()")
	}
	if chosen := d.choose("nd-u", 1024); chosen != "node-pool-1" {
		t.Fatalf("expected choose() to pick approved node pool, got %q", chosen)
	}

	// 3. Revoking enrollment immediately blocks remote(), choose(), drivers(), retry, and flags pool suspendedReason='revoked'.
	if rev := callDrive("POST", "/api/v1/admin/nodes/"+enrollID+"/revoke", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}); rev.Code != 200 {
		t.Fatalf("revoke node: %d %s", rev.Code, rev.Body.String())
	}
	if driverAvail() {
		t.Fatal("revoked node profile must not remain available")
	}
	pRow := d.one(poolSQL + " where id='node-pool-1'")
	if pRow.s("suspendedReason") != "revoked" {
		t.Fatalf("expected suspendedReason='revoked', got %v", pRow)
	}
	assertPanicsProblem := func(label string, wantStatus int, wantCode string, fn func()) {
		t.Helper()
		var got any
		func() {
			defer func() { got = recover() }()
			fn()
		}()
		p, ok := got.(problem)
		if !ok || p.status != wantStatus || p.code != wantCode {
			t.Fatalf("%s: expected problem{%d %q}, got %#v", label, wantStatus, wantCode, got)
		}
	}
	assertPanicsProblem("remote() after revoke", 503, "profile", func() { d.remote("node-pool-1") })
	assertPanicsProblem("choose() after revoke", 503, "pool_unavailable", func() { d.choose("nd-u", 1024) })

	if retry := callDrive("POST", "/api/v1/admin/pools/node-pool-1/retry", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}); retry.Code != 503 || !strings.Contains(retry.Body.String(), `"profile"`) {
		t.Fatalf("expected 503 profile on retry after revoke, got %d %s", retry.Code, retry.Body.String())
	}
}

func TestPoolInterruptedWriteReply(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	prev := remoteExec
	t.Cleanup(func() { remoteExec = prev })
	p := profile{Driver: "s3", URL: "https://127.0.0.1:8495/reply", Region: "test", Approved: true}
	const reset = "\nRecv failure: Connection reset by peer"
	for _, op := range []string{"PUT", "DELETE"} {
		calls := 0
		remoteExec = func(_ profile, method, _ string, _ *os.File, _ io.Writer) (string, int) {
			calls++
			if method != op {
				t.Fatalf("unexpected method %s", method)
			}
			return "200" + reset, 56
		}
		pr, caught := catchProblem(func() { p.transfer(op, "synthetic", nil, io.Discard) })
		if !caught || pr.status != 503 || pr.code != "remote" || calls != 1 {
			t.Fatalf("%s: expected one unconfirmed request, got %d calls and %v", op, calls, pr)
		}
		if d.one("select from remote_health where endpoint=$1 and halted", p.identity()) != nil ||
			d.one("select from remote_denials where endpoint=$1", p.identity()) != nil {
			t.Fatalf("%s: interrupted reply suspended the endpoint or counted as a denial", op)
		}
	}
	// The same diagnostic without a successful response must still stop new attempts.
	calls := 0
	remoteExec = func(profile, string, string, *os.File, io.Writer) (string, int) {
		calls++
		return "000" + reset, 56
	}
	for range 2 {
		pr, caught := catchProblem(func() { p.transfer("PUT", "synthetic", nil, io.Discard) })
		if !caught || pr.code != "authorization_required" || calls != 1 {
			t.Fatal("unconfirmed authentication did not halt the endpoint")
		}
	}
}

func TestCrossPoolGarbageIsolation(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "gc-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "gc-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	// Deterministic IDs ensure both faulty pools run BEFORE zz-healthy-local.
	const (
		faultyLocal  = "00-faulty-local"
		faultyRemote = "01-faulty-remote"
		readonlyPool = "02-readonly-local"
		healthyLocal = "zz-healthy-local"
	)
	d.addPool(faultyLocal, "Faulty Local", 8192, 1)
	d.addPool(readonlyPool, "Readonly Local", 8192, 1)
	d.addPool(healthyLocal, "Healthy Local", 8192, 1)

	seedPackedGarbage := func(pid, fname string) string {
		t.Helper()
		if pin := callDrive("PATCH", "/api/v1/admin/users/gc-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, pid)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
			t.Fatalf("pin %s: %d %s", pid, pin.Code, pin.Body.String())
		}
		body, ct := multipartBody(t, "", fname, bytes.Repeat([]byte("G"), 1024))
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 {
			t.Fatalf("upload %s to %s: %d %s", fname, pid, up.Code, up.Body.String())
		}
		fid := decodeJSON(t, up).s("id")
		if r := callDrive("DELETE", "/api/v1/files/"+fid, userCookie, nil, nil); r.Code != 204 {
			t.Fatalf("trash %s: %d", fname, r.Code)
		}
		if r := callDrive("DELETE", "/api/v1/files/"+fid+"/purge", userCookie, nil, nil); r.Code != 204 {
			t.Fatalf("purge %s: %d", fname, r.Code)
		}
		pk := d.one("select id from packs where pool=$1", pid)
		if pk == nil {
			t.Fatalf("expected pack on %s", pid)
		}
		return filepath.Join(bulkRoot, pid, "packs", pk.s("id"))
	}

	faultyPackPath := seedPackedGarbage(faultyLocal, "faulty.bin")
	readonlyPackPath := seedPackedGarbage(readonlyPool, "readonly.bin")
	healthyPackPath := seedPackedGarbage(healthyLocal, "healthy.bin")

	if unpin := callDrive("PATCH", "/api/v1/admin/users/gc-u", superCookie, strings.NewReader(`{"poolId":""}`), map[string]string{"Content-Type": "application/json"}); unpin.Code != 200 {
		t.Fatalf("unpin user: %d", unpin.Code)
	}
	d.rows("delete from blobs b where not exists(select from versions where blob=b.id) and not exists(select from replicas where blob=b.id)")
	d.rows("update garbage set eligible=now()-interval '1 second'")

	// Place an unknown orphan file in healthyLocal/packs to confirm GC never auto-deletes unknown orphans.
	unknownOrphan := filepath.Join(bulkRoot, healthyLocal, "packs", "unknown-orphan.dat")
	if err := os.WriteFile(unknownOrphan, []byte("keep-me"), 0600); err != nil {
		t.Fatal(err)
	}

	// Mark readonlyPool readonly (must stay untouched by GC).
	if ro := callDrive("PATCH", "/api/v1/admin/pools/"+readonlyPool, superCookie, strings.NewReader(`{"status":"readonly"}`), map[string]string{"Content-Type": "application/json"}); ro.Code != 200 {
		t.Fatalf("set readonly: %d %s", ro.Code, ro.Body.String())
	}

	// Fault 1: sabotage faultyLocal's .drive sentinel so checkPool panics 503 offline.
	faultySentinel := filepath.Join(bulkRoot, faultyLocal, ".drive")
	origMarker, err := os.ReadFile(faultySentinel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(faultySentinel); err != nil {
		t.Fatal(err)
	}

	// Fault 2: broken SMB remote pool whose mount is a local dir (discardRemote panics 503 mount).
	fakeMount := filepath.Join(root, "fake-smb-mount")
	if err := os.MkdirAll(fakeMount, 0700); err != nil {
		t.Fatal(err)
	}
	prevProfiles := profiles
	profiles = map[string]profile{
		"smb-broken": {Driver: "smb", Mount: fakeMount, Approved: true},
	}
	t.Cleanup(func() { profiles = prevProfiles })
	d.addPool(faultyRemote, "Faulty Remote", 1<<20, 1)
	d.rows("update pools set driver='smb',profile='smb-broken',endpoint_id=$1 where id=$2", profiles["smb-broken"].identity(), faultyRemote)
	d.rows("insert into transfers(pool,object,remote_name,status) values($1,'rem-obj-1','rem-key-1','done')", faultyRemote)
	d.rows("insert into garbage(pool,object) values($1,'rem-obj-1')", faultyRemote)
	d.rows("update garbage set eligible=now()-interval '1 second' where pool=$1", faultyRemote)

	// 1. Run GC: healthyLocal must still reclaim its empty pack & deadBytes despite both faulty pools.
	d.collectGarbage()

	hState := d.one(poolSQL+" where id=$1", healthyLocal)
	if hState.n("deadBytes") != 0 || d.one("select id from packs where pool=$1", healthyLocal) != nil || d.one("select object from garbage where pool=$1", healthyLocal) != nil {
		t.Fatalf("healthyLocal was blocked by faulty pools: state=%v", hState)
	}
	if _, err := os.Stat(healthyPackPath); !os.IsNotExist(err) {
		t.Fatalf("expected healthyLocal empty pack removed after commit, got err=%v", err)
	}
	if _, err := os.Stat(unknownOrphan); err != nil {
		t.Fatalf("GC must never auto-delete unknown orphan file: %v", err)
	}

	// Faulty local, faulty remote, and readonly pools must retain full accounting and files.
	if d.one("select object from garbage where pool=$1", faultyLocal) == nil || d.one("select id from packs where pool=$1", faultyLocal) == nil || d.one("select blob from pack_entries where pool=$1", faultyLocal) == nil {
		t.Fatal("faultyLocal lost garbage/pack accounting on failure")
	}
	if _, err := os.Stat(faultyPackPath); err != nil {
		t.Fatalf("faultyLocal pack file should not be deleted on failure: %v", err)
	}
	if d.one("select object from garbage where pool=$1 and object='rem-obj-1'", faultyRemote) == nil || d.one("select object from transfers where pool=$1 and object='rem-obj-1' and status='done'", faultyRemote) == nil {
		t.Fatal("faultyRemote lost garbage or transfer row on remote delete failure")
	}
	if d.one("select object from garbage where pool=$1", readonlyPool) == nil || d.one("select id from packs where pool=$1", readonlyPool) == nil {
		t.Fatal("readonlyPool should be skipped by GC")
	}
	if _, err := os.Stat(readonlyPackPath); err != nil {
		t.Fatalf("readonlyPool pack file should remain intact: %v", err)
	}

	// 2. Restore faultyLocal sentinel -> failed item succeeds on retry while faultyRemote stays retryable.
	if err := os.WriteFile(faultySentinel, origMarker, 0600); err != nil {
		t.Fatal(err)
	}
	d.collectGarbage()

	fState := d.one(poolSQL+" where id=$1", faultyLocal)
	if fState.n("deadBytes") != 0 || d.one("select id from packs where pool=$1", faultyLocal) != nil || d.one("select object from garbage where pool=$1", faultyLocal) != nil {
		t.Fatalf("faultyLocal failed to recover on retry: state=%v", fState)
	}
	if _, err := os.Stat(faultyPackPath); !os.IsNotExist(err) {
		t.Fatalf("expected faultyLocal pack removed after retry commit, got err=%v", err)
	}
	if d.one("select object from garbage where pool=$1 and object='rem-obj-1'", faultyRemote) == nil || d.one("select object from transfers where pool=$1 and object='rem-obj-1' and status='done'", faultyRemote) == nil {
		t.Fatal("faultyRemote should still retain retryable item")
	}
	if d.one("select object from garbage where pool=$1", readonlyPool) == nil {
		t.Fatal("readonlyPool should still be protected on retry")
	}
}

func TestGCStarvationAndRemoteMarkerLockIsolation(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "gc2-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "gc2-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	// 1. Distinguish pool-level marker errors (poolError) from single-item remote DELETE errors.
	if !gcPoolWideError(poolError{problem{503, "remote", "远端传输失败"}}) {
		t.Fatal("remote marker failure wrapped in poolError must be treated as pool-wide")
	}
	if !gcPoolWideError(poolError{problem{503, "integrity", "远端回读校验失败"}}) {
		t.Fatal("remote marker integrity failure wrapped in poolError must be treated as pool-wide")
	}
	if gcPoolWideError(problem{503, "remote", "远端传输失败"}) {
		t.Fatal("single-item remote DELETE failure must not be misclassified as pool-wide")
	}

	// 2. Same-pool head-of-line starvation prevention: 3 repeatedly failing items must not starve item #4.
	const starvePool = "starve-local"
	d.addPool(starvePool, "Starve Local", 8192, 1)
	stuckObjs := []string{"00-stuck-1", "00-stuck-2", "00-stuck-3"}
	for _, obj := range stuckObjs {
		dir := filepath.Join(bulkRoot, starvePool, obj)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		// Non-empty directory causes bulk.Remove to return ENOTEMPTY regardless of UID.
		if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("block"), 0600); err != nil {
			t.Fatal(err)
		}
		d.rows("insert into garbage(pool,object) values($1,$2)", starvePool, obj)
		d.rows("update garbage set eligible=now()-interval '10 seconds' where pool=$1 and object=$2", starvePool, obj)
	}

	// Seed a 4th healthy packed item strictly AFTER the 3 stuck items by eligible timestamp.
	if pin := callDrive("PATCH", "/api/v1/admin/users/gc2-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, starvePool)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("pin starvePool: %d %s", pin.Code, pin.Body.String())
	}
	body, ct := multipartBody(t, "", "zz-healthy.bin", bytes.Repeat([]byte("H"), 1024))
	up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
	if up.Code != 200 {
		t.Fatalf("upload healthy item: %d %s", up.Code, up.Body.String())
	}
	fid := decodeJSON(t, up).s("id")
	if r := callDrive("DELETE", "/api/v1/files/"+fid, userCookie, nil, nil); r.Code != 204 {
		t.Fatalf("trash healthy item: %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/files/"+fid+"/purge", userCookie, nil, nil); r.Code != 204 {
		t.Fatalf("purge healthy item: %d", r.Code)
	}
	if unpin := callDrive("PATCH", "/api/v1/admin/users/gc2-u", superCookie, strings.NewReader(`{"poolId":""}`), map[string]string{"Content-Type": "application/json"}); unpin.Code != 200 {
		t.Fatalf("unpin user: %d", unpin.Code)
	}
	pk := d.one("select id from packs where pool=$1", starvePool)
	if pk == nil {
		t.Fatal("expected pack on starvePool")
	}
	healthyPackPath := filepath.Join(bulkRoot, starvePool, "packs", pk.s("id"))
	d.rows("delete from blobs b where not exists(select from versions where blob=b.id) and not exists(select from replicas where blob=b.id)")
	d.rows("update garbage set eligible=now()-interval '5 seconds' where pool=$1 and object not in ('00-stuck-1','00-stuck-2','00-stuck-3')", starvePool)

	// Tick 1 hits the 3 stuck items and rotates their eligible timestamps to the tail.
	d.collectGarbage()
	// Tick 2 must reach the 4th healthy item first and reclaim its empty pack & deadBytes.
	d.collectGarbage()

	st := d.one(poolSQL+" where id=$1", starvePool)
	if st.n("deadBytes") != 0 || d.one("select id from packs where pool=$1", starvePool) != nil {
		t.Fatalf("4th healthy item was starved behind 3 failing items: state=%v", st)
	}
	if _, err := os.Stat(healthyPackPath); !os.IsNotExist(err) {
		t.Fatalf("expected healthy empty pack removed after commit, got err=%v", err)
	}
	if n := d.one("select count(*) n from garbage where pool=$1", starvePool).n("n"); n != 3 {
		t.Fatalf("expected 3 stuck items still retryable in garbage, got %d", n)
	}

	// Unblock the 3 stuck items -> Tick 3 drains them cleanly on retry.
	for _, obj := range stuckObjs {
		if err := os.Remove(filepath.Join(bulkRoot, starvePool, obj, "keep")); err != nil {
			t.Fatal(err)
		}
	}
	d.collectGarbage()
	if n := d.one("select count(*) n from garbage where pool=$1", starvePool).n("n"); n != 0 {
		t.Fatalf("expected all 3 unblocked items drained on retry, got %d remaining", n)
	}

	// 3. Failing remote pool marker preflight must NOT acquire or block on global write lock 915277.
	fakeMount := filepath.Join(root, "fake-smb-preflight")
	if err := os.MkdirAll(fakeMount, 0700); err != nil {
		t.Fatal(err)
	}
	prevProfiles := profiles
	profiles = map[string]profile{
		"smb-marker-fail": {Driver: "smb", Mount: fakeMount, Approved: true},
	}
	t.Cleanup(func() { profiles = prevProfiles })
	const remotePool = "marker-fail-remote"
	d.addPool(remotePool, "Marker Fail Remote", 1<<20, 1)
	d.rows("update pools set driver='smb',profile='smb-marker-fail',endpoint_id=$1 where id=$2", profiles["smb-marker-fail"].identity(), remotePool)
	for i := range 5 {
		obj := fmt.Sprintf("rem-obj-%d", i)
		d.rows("insert into transfers(pool,object,remote_name,status) values($1,$2,$3,'done')", remotePool, obj, fmt.Sprintf("rem-key-%d", i))
		d.rows("insert into garbage(pool,object) values($1,$2)", remotePool, obj)
	}
	d.rows("update garbage set eligible=now()-interval '1 second' where pool=$1", remotePool)

	blocker := connect()
	defer blocker.close()
	blocker.rows("begin")
	blocker.rows("select pg_advisory_xact_lock(915277)")
	started := time.Now()
	d.collectPoolGarbage(remotePool)
	elapsed := time.Since(started)
	blocker.rows("rollback")

	if elapsed >= 2*time.Second {
		t.Fatalf("remote marker preflight should fail outside lock 915277, took %v", elapsed)
	}
	if n := d.one("select count(*) n from garbage where pool=$1", remotePool).n("n"); n != 5 {
		t.Fatalf("expected all 5 remote garbage rows preserved for retry, got %d", n)
	}
	if n := d.one("select count(*) n from transfers where pool=$1 and status='done'", remotePool).n("n"); n != 5 {
		t.Fatalf("expected all 5 remote transfers rows preserved, got %d", n)
	}
}

func TestRemoteDeleteRetryAndLockStateChanges(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "rm-sup", "superadmin", 64<<20)

	prevProfiles := profiles
	prevExec := remoteExec
	t.Cleanup(func() {
		profiles = prevProfiles
		remoteExec = prevExec
	})

	profiles = map[string]profile{
		"wd1":   {Driver: "webdav", URL: "https://127.0.0.1:8443/wd1", User: "u", Secret: "s", Approved: true},
		"wd2":   {Driver: "webdav", URL: "https://127.0.0.1:8443/wd2", User: "u", Secret: "s", Approved: true},
		"wd3":   {Driver: "webdav", URL: "https://127.0.0.1:8443/wd3", User: "u", Secret: "s", Approved: true},
		"wd4":   {Driver: "webdav", URL: "https://127.0.0.1:8443/wd4", User: "u", Secret: "s", Approved: true},
		"sftp1": {Driver: "sftp", URL: "sftp://127.0.0.1:2222/sf1", User: "u", Secret: "s", Pin: "sha256-pin", Approved: true},
		"sftp2": {Driver: "sftp", URL: "sftp://127.0.0.1:2222/sf2", User: "u", Secret: "s", Pin: "sha256-pin", Approved: true},
		"sftp4": {Driver: "sftp", URL: "sftp://127.0.0.1:2222/sf4", User: "u", Secret: "s", Pin: "sha256-pin", Approved: true},
		"nd1":   {Driver: "node", URL: "https://127.0.0.1:9445/nd1", CA: "/ca.pem", Cert: "/c.pem", Key: "/k.pem", Approved: true},
	}

	seedRemotePool := func(pid, driver, profName string) string {
		d.addPool(pid, "Pool "+pid, 1<<20, 1)
		d.rows("update pools set driver=$1,profile=$2,endpoint_id=$3 where id=$4", driver, profName, profiles[profName].identity(), pid)
		return d.one("select marker from pools where id=$1", pid).s("marker")
	}
	seedRemoteGarbage := func(pid, obj, rkey string) {
		d.rows("insert into transfers(pool,object,remote_name,status) values($1,$2,$3,'done')", pid, obj, rkey)
		d.rows("insert into garbage(pool,object) values($1,$2)", pid, obj)
		d.rows("update garbage set eligible=now()-interval '1 second' where pool=$1 and object=$2", pid, obj)
	}
	assertRetained := func(label, pid, obj, rkey string) {
		t.Helper()
		if d.one("select object from garbage where pool=$1 and object=$2", pid, obj) == nil {
			t.Fatalf("%s: garbage row was wrongly deleted", label)
		}
		tr := d.one("select remote_name,status from transfers where pool=$1 and object=$2", pid, obj)
		if tr == nil || tr.s("status") != "done" || tr.s("remote_name") != rkey {
			t.Fatalf("%s: transfer locator was wrongly mutated or deleted: %v", label, tr)
		}
		if r := callDrive("DELETE", "/api/v1/admin/pools/"+pid, superCookie, nil, nil); r.Code != 409 {
			t.Fatalf("%s: expected 409 blocking retire, got %d", label, r.Code)
		}
	}
	assertNoExtraProbes := func(label string, ops []string) {
		t.Helper()
		for _, op := range ops {
			if strings.Contains(op, ":HEAD:") {
				t.Fatalf("%s: unexpected extra HEAD probe in ops=%v", label, ops)
			}
		}
	}
	countOp := func(ops []string, target string) int {
		n := 0
		for _, op := range ops {
			if op == target {
				n++
			}
		}
		return n
	}
	assertDiscardPanics := func(label, pid, obj, wantCode string) {
		t.Helper()
		var got any
		d.rows("begin")
		func() {
			defer func() { got = recover() }()
			d.discardRemote(pid, obj)
		}()
		d.rows("rollback")
		p, ok := got.(problem)
		if !ok || p.status != 503 || p.code != wantCode {
			t.Fatalf("%s: expected problem{503 %q}, got %#v", label, wantCode, got)
		}
	}

	// 1. Normal synchronous delete success (WebDAV 204/200, SFTP exit 0) drains accounting & unblocks retirement.
	wdMarker := seedRemotePool("wd-ok", "webdav", "wd1")
	seedRemoteGarbage("wd-ok", "obj-wd-204", "key-wd-204")
	seedRemoteGarbage("wd-ok", "obj-wd-200", "key-wd-200")
	sfMarker := seedRemotePool("sf-ok", "sftp", "sftp1")
	seedRemoteGarbage("sf-ok", "obj-sf-ok", "key-sf-ok")

	var ops []string
	remoteExec = func(p profile, op, key string, _ *os.File, dst io.Writer) (string, int) {
		ops = append(ops, p.Driver+":"+op+":"+key)
		switch key {
		case "drive-wd-ok":
			_, _ = io.WriteString(dst, wdMarker)
			return "200", 0
		case "drive-sf-ok":
			_, _ = io.WriteString(dst, sfMarker)
			return "000", 0
		case "key-wd-204":
			if op == "DELETE" {
				return "204", 0
			}
		case "key-wd-200":
			if op == "DELETE" {
				return "200", 0
			}
		case "key-sf-ok":
			if op == "DELETE" {
				return "000", 0
			}
		}
		return "500", 22
	}

	d.collectGarbage()
	assertNoExtraProbes("normal delete", ops)
	if d.one("select object from garbage where pool in ('wd-ok','sf-ok')") != nil || d.one("select object from transfers where pool in ('wd-ok','sf-ok')") != nil {
		t.Fatalf("expected normally deleted WebDAV/SFTP objects drained, ops=%v", ops)
	}
	if r := callDrive("DELETE", "/api/v1/admin/pools/wd-ok", superCookie, nil, nil); r.Code != 204 {
		t.Fatalf("expected 204 retiring wd-ok after normal delete, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/admin/pools/sf-ok", superCookie, nil, nil); r.Code != 204 {
		t.Fatalf("expected 204 retiring sf-ok after normal delete, got %d %s", r.Code, r.Body.String())
	}

	// 2. Object still present remotely while WebDAV returns double-404 (e.g. permission hiding)
	//    or SFTP returns curl 21 (+ would-be 78) MUST NOT auto-write-off or issue extra HEAD/post-marker probes.
	wd404Marker := seedRemotePool("wd-404", "webdav", "wd2")
	seedRemoteGarbage("wd-404", "obj-wd-404", "key-wd-404")
	sf21Marker := seedRemotePool("sf-21", "sftp", "sftp2")
	seedRemoteGarbage("sf-21", "obj-sf-21", "key-sf-21")

	remoteStillPresent := map[string]bool{"key-wd-404": true, "key-sf-21": true}
	wdMarkerReads, sfMarkerReads := 0, 0
	ops = nil
	remoteExec = func(p profile, op, key string, _ *os.File, dst io.Writer) (string, int) {
		ops = append(ops, p.Driver+":"+op+":"+key)
		switch key {
		case "drive-wd-404":
			wdMarkerReads++
			_, _ = io.WriteString(dst, wd404Marker)
			return "200", 0
		case "drive-sf-21":
			sfMarkerReads++
			_, _ = io.WriteString(dst, sf21Marker)
			return "000", 0
		case "key-wd-404":
			if op == "DELETE" || op == "HEAD" {
				return "404", 22
			}
		case "key-sf-21":
			if op == "DELETE" {
				return "000", 21
			}
			if op == "HEAD" {
				return "000", 78
			}
		}
		return "500", 22
	}

	d.collectPoolGarbage("wd-404")
	d.collectPoolGarbage("sf-21")
	assertNoExtraProbes("missing-code non-writeoff", ops)
	if wdMarkerReads != 2 || sfMarkerReads != 2 {
		t.Fatalf("expected exactly preflight + pre-DELETE marker reads (2 each), got wd=%d sf=%d ops=%v", wdMarkerReads, sfMarkerReads, ops)
	}
	if !remoteStillPresent["key-wd-404"] || !remoteStillPresent["key-sf-21"] {
		t.Fatal("simulated remote objects should still be present")
	}
	assertRetained("webdav permission-hiding double 404", "wd-404", "obj-wd-404", "key-wd-404")
	assertRetained("sftp curl 21+78 while object present", "sf-21", "obj-sf-21", "key-sf-21")
	assertDiscardPanics("webdav 404 reports pending verification", "wd-404", "obj-wd-404", "remote")
	assertDiscardPanics("sftp 21 reports pending verification", "sf-21", "obj-sf-21", "remote")

	// 3. Async accepted (HTTP 202) and WebDAV 207 Multi-Status MUST NOT be treated as completed deletion.
	if gcPoolWideError(problem{503, "remote_accepted", "远端删除仅异步受理，尚未确认完成，已保留账目待核"}) {
		t.Fatal("single-item 202 async accepted must not be misclassified as pool-wide")
	}
	wd202Marker := seedRemotePool("wd-202", "webdav", "wd3")
	seedRemoteGarbage("wd-202", "obj-wd-202", "key-wd-202")

	wd202Status := "202"
	ops = nil
	remoteExec = func(p profile, op, key string, _ *os.File, dst io.Writer) (string, int) {
		ops = append(ops, p.Driver+":"+op+":"+key)
		if key == "drive-wd-202" {
			_, _ = io.WriteString(dst, wd202Marker)
			return "200", 0
		}
		if key == "key-wd-202" && op == "DELETE" {
			return wd202Status, 0
		}
		return "500", 22
	}
	assertDiscardPanics("webdav 202 async accepted", "wd-202", "obj-wd-202", "remote_accepted")
	d.collectPoolGarbage("wd-202")
	assertNoExtraProbes("webdav 202 async accepted", ops)
	assertRetained("webdav 202 async accepted", "wd-202", "obj-wd-202", "key-wd-202")

	wd202Status = "207"
	ops = nil
	d.rows("update garbage set eligible=now()-interval '1 second' where pool='wd-202'")
	d.collectPoolGarbage("wd-202")
	assertNoExtraProbes("webdav 207 multi-status", ops)
	if got := countOp(ops, "webdav:DELETE:key-wd-202"); got != 1 {
		t.Fatalf("webdav 207 branch must invoke DELETE once (not exit at preflight), got %d ops=%v", got, ops)
	}
	assertRetained("webdav 207 multi-status", "wd-202", "obj-wd-202", "key-wd-202")

	wd202Status = "204"
	d.rows("update garbage set eligible=now()-interval '1 second' where pool='wd-202'")
	d.collectPoolGarbage("wd-202")
	if d.one("select object from garbage where pool='wd-202'") != nil || d.one("select object from transfers where pool='wd-202'") != nil {
		t.Fatal("expected wd-202 drained once server returns synchronous 204")
	}
	if r := callDrive("DELETE", "/api/v1/admin/pools/wd-202", superCookie, nil, nil); r.Code != 204 {
		t.Fatalf("expected 204 retiring wd-202 after synchronous 204, got %d %s", r.Code, r.Body.String())
	}

	// 4. Remote delete succeeds then local PG transaction rolls back: subsequent retry (404 / curl 21)
	//    MUST preserve transfers locator, garbage, and pool retirement block rather than auto-writing-off.
	wdRbMarker := seedRemotePool("wd-rb", "webdav", "wd4")
	seedRemoteGarbage("wd-rb", "obj-wd-rb", "key-wd-rb")
	sfRbMarker := seedRemotePool("sf-rb", "sftp", "sftp4")
	seedRemoteGarbage("sf-rb", "obj-sf-rb", "key-sf-rb")

	remoteStore := map[string]bool{"key-wd-rb": true, "key-sf-rb": true}
	ops = nil
	remoteExec = func(p profile, op, key string, _ *os.File, dst io.Writer) (string, int) {
		ops = append(ops, p.Driver+":"+op+":"+key)
		switch key {
		case "drive-wd-rb":
			_, _ = io.WriteString(dst, wdRbMarker)
			return "200", 0
		case "drive-sf-rb":
			_, _ = io.WriteString(dst, sfRbMarker)
			return "000", 0
		case "key-wd-rb":
			if op == "DELETE" {
				if remoteStore[key] {
					delete(remoteStore, key)
					return "204", 0
				}
				return "404", 22
			}
		case "key-sf-rb":
			if op == "DELETE" {
				if remoteStore[key] {
					delete(remoteStore, key)
					return "000", 0
				}
				return "000", 21
			}
		}
		return "500", 22
	}

	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	if stopPool, failed := d.collectGarbageItemLocked("wd-rb", "obj-wd-rb"); stopPool || failed {
		t.Fatalf("attempt 1 wd-rb unexpectedly failed: stopPool=%v failed=%v", stopPool, failed)
	}
	if stopPool, failed := d.collectGarbageItemLocked("sf-rb", "obj-sf-rb"); stopPool || failed {
		t.Fatalf("attempt 1 sf-rb unexpectedly failed: stopPool=%v failed=%v", stopPool, failed)
	}
	d.rows("rollback")

	if len(remoteStore) != 0 {
		t.Fatalf("expected remote objects removed before simulated local rollback, remaining=%v", remoteStore)
	}
	assertRetained("webdav immediately after rollback", "wd-rb", "obj-wd-rb", "key-wd-rb")
	assertRetained("sftp immediately after rollback", "sf-rb", "obj-sf-rb", "key-sf-rb")

	d.collectPoolGarbage("wd-rb")
	d.collectPoolGarbage("sf-rb")
	assertNoExtraProbes("post-rollback retry", ops)
	if got := countOp(ops, "webdav:DELETE:key-wd-rb"); got != 2 {
		t.Fatalf("expected 2 WebDAV DELETE calls across rollback+retry, got %d ops=%v", got, ops)
	}
	if got := countOp(ops, "sftp:DELETE:key-sf-rb"); got != 2 {
		t.Fatalf("expected 2 SFTP DELETE calls across rollback+retry, got %d ops=%v", got, ops)
	}
	assertRetained("webdav post-rollback retry preserves tracking", "wd-rb", "obj-wd-rb", "key-wd-rb")
	assertRetained("sftp post-rollback retry preserves tracking", "sf-rb", "obj-sf-rb", "key-sf-rb")

	// 5. Auth refusal (403) halts remote_health and retains accounting; lock-protected state changes
	//    after lock-free preflight must be caught inside global lock 915277.
	d.rows("update garbage set eligible=now()-interval '1 second' where pool='wd-404'")
	remoteExec = func(p profile, op, key string, _ *os.File, dst io.Writer) (string, int) {
		if key == "drive-wd-404" {
			_, _ = io.WriteString(dst, wd404Marker)
			return "200", 0
		}
		if key == "key-wd-404" && op == "DELETE" {
			return "403", 22
		}
		return "500", 22
	}
	d.collectPoolGarbage("wd-404")
	assertRetained("webdav DELETE 403", "wd-404", "obj-wd-404", "key-wd-404")
	if d.one("select endpoint from remote_health where endpoint=$1 and halted", profiles["wd2"].identity()) == nil {
		t.Fatal("expected remote_health halted after 403")
	}
	d.rows("delete from remote_health where endpoint=$1", profiles["wd2"].identity())

	deleteCalls := 0
	// 5a. Pool switched to readonly after preflight.
	d.rows("update garbage set eligible=now()-interval '1 second' where pool='wd-404'")
	remoteExec = func(p profile, op, key string, _ *os.File, dst io.Writer) (string, int) {
		if key == "drive-wd-404" {
			_, _ = io.WriteString(dst, wd404Marker)
			return "200", 0
		}
		if op == "DELETE" {
			deleteCalls++
		}
		return "204", 0
	}
	if !d.preflightGarbagePool("wd-404") {
		t.Fatal("expected preflight to pass before readonly flip")
	}
	d.rows("update pools set status='readonly' where id='wd-404'")
	d.collectPoolGarbageLocked("wd-404")
	if deleteCalls != 0 {
		t.Fatalf("readonly flip after preflight must block remote DELETE, got %d calls", deleteCalls)
	}
	assertRetained("readonly after preflight", "wd-404", "obj-wd-404", "key-wd-404")

	// 5b. Node enrollment revoked after preflight.
	d.rows("insert into node_enrollments(id,profile,endpoint,expires,node_id,fingerprint,status) values('enr-state','nd1',$1,now()+interval '1 hour','nd-state',$2,'approved')", profiles["nd1"].URL, strings.Repeat("ef", 32))
	ndMarker := seedRemotePool("nd-state", "node", "nd1")
	seedRemoteGarbage("nd-state", "obj-nd-1", "key-nd-1")
	remoteExec = func(p profile, op, key string, _ *os.File, dst io.Writer) (string, int) {
		if key == "drive-nd-state" {
			_, _ = io.WriteString(dst, ndMarker)
			return "200", 0
		}
		if op == "DELETE" {
			deleteCalls++
		}
		return "204", 0
	}
	if !d.preflightGarbagePool("nd-state") {
		t.Fatal("expected preflight to pass before node revocation")
	}
	d.rows("update node_enrollments set status='revoked' where id='enr-state'")
	d.collectPoolGarbageLocked("nd-state")
	if deleteCalls != 0 {
		t.Fatalf("node revocation after preflight must block remote DELETE, got %d calls", deleteCalls)
	}
	assertRetained("node revoked after preflight", "nd-state", "obj-nd-1", "key-nd-1")

	// 5c. Object becomes referenced in blobs after preflight.
	d.rows("update pools set status='active' where id='wd-404'")
	d.rows("update garbage set eligible=now()-interval '1 second' where pool='wd-404'")
	remoteExec = func(p profile, op, key string, _ *os.File, dst io.Writer) (string, int) {
		if key == "drive-wd-404" {
			_, _ = io.WriteString(dst, wd404Marker)
			return "200", 0
		}
		if op == "DELETE" {
			deleteCalls++
		}
		return "204", 0
	}
	if !d.preflightGarbagePool("wd-404") {
		t.Fatal("expected preflight to pass before active blob re-reference")
	}
	d.rows("insert into blobs(id,pool,size,hash) values('obj-wd-404','wd-404',12,'deadbeef')")
	d.collectPoolGarbageLocked("wd-404")
	if deleteCalls != 0 {
		t.Fatalf("active blob reference after preflight must block remote DELETE, got %d calls", deleteCalls)
	}
	if d.one("select object from transfers where pool='wd-404' and object='obj-wd-404' and status='done'") == nil {
		t.Fatal("active blob transfer row must remain intact")
	}
	if d.one("select object from garbage where pool='wd-404' and object='obj-wd-404'") != nil {
		t.Fatal("stale garbage row for active blob should be cleared")
	}
}

func TestPoolMigrateReplicateProgressFailureAndRetireBlockers(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "mig-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "mig-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	// Create two local pools: source (srcPool) and target (dstPool).
	mkSrc := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"Migrate Source","driver":"local","budget":32768,"weight":1}`), map[string]string{"Content-Type": "application/json"})
	if mkSrc.Code != 200 {
		t.Fatalf("create source pool: %d %s", mkSrc.Code, mkSrc.Body.String())
	}
	srcPool := decodeJSON(t, mkSrc).s("id")

	mkDst := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"Migrate Target","driver":"local","budget":32768,"weight":1}`), map[string]string{"Content-Type": "application/json"})
	if mkDst.Code != 200 {
		t.Fatalf("create target pool: %d %s", mkDst.Code, mkDst.Body.String())
	}
	dstPool := decodeJSON(t, mkDst).s("id")

	// Pin user to srcPool and upload 2 files (2048 bytes each).
	if pin := callDrive("PATCH", "/api/v1/admin/users/mig-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, srcPool)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("pin user: %d %s", pin.Code, pin.Body.String())
	}
	payload1 := bytes.Repeat([]byte("M"), 2048)
	payload2 := bytes.Repeat([]byte("N"), 2048)
	body1, ct1 := multipartBody(t, "", "m1.bin", payload1)
	up1 := callDrive("POST", "/api/v1/files", userCookie, body1, map[string]string{"Content-Type": ct1})
	if up1.Code != 200 {
		t.Fatalf("upload m1: %d %s", up1.Code, up1.Body.String())
	}
	file1 := decodeJSON(t, up1).s("id")
	body2, ct2 := multipartBody(t, "", "m2.bin", payload2)
	up2 := callDrive("POST", "/api/v1/files", userCookie, body2, map[string]string{"Content-Type": ct2})
	if up2.Code != 200 {
		t.Fatalf("upload m2: %d %s", up2.Code, up2.Body.String())
	}
	file2 := decodeJSON(t, up2).s("id")

	// Verify GET /admin/pools & DELETE 409 expose exact authoritative retire blockers (pinned_users + blobs + pack_entries).
	delBlocked := callDrive("DELETE", "/api/v1/admin/pools/"+srcPool, superCookie, nil, nil)
	if delBlocked.Code != 409 {
		t.Fatalf("expected 409 blocking retire, got %d %s", delBlocked.Code, delBlocked.Body.String())
	}
	retireInfo, ok := decodeJSON(t, delBlocked)["retire"].(map[string]any)
	if !ok || M(retireInfo).b("ready") || M(retireInfo).n("pinnedUsers") != 1 || M(retireInfo).n("blobs") != 2 {
		t.Fatalf("expected authoritative retire blockers on 409, got %#v", retireInfo)
	}

	// Unpin user and set srcPool readonly (documented pre-migration step); target readonly must reject migrate.
	if unpin := callDrive("PATCH", "/api/v1/admin/users/mig-u", superCookie, strings.NewReader(`{"poolId":""}`), map[string]string{"Content-Type": "application/json"}); unpin.Code != 200 {
		t.Fatalf("unpin user: %d", unpin.Code)
	}
	if ro := callDrive("PATCH", "/api/v1/admin/pools/"+srcPool, superCookie, strings.NewReader(`{"status":"readonly"}`), map[string]string{"Content-Type": "application/json"}); ro.Code != 200 {
		t.Fatalf("set src readonly: %d %s", ro.Code, ro.Body.String())
	}
	if roDst := callDrive("PATCH", "/api/v1/admin/pools/"+dstPool, superCookie, strings.NewReader(`{"status":"readonly"}`), map[string]string{"Content-Type": "application/json"}); roDst.Code != 200 {
		t.Fatalf("set dst readonly: %d %s", roDst.Code, roDst.Body.String())
	}
	if badMig := callDrive("POST", "/api/v1/admin/pools/"+srcPool+"/migrate", superCookie, strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, dstPool)), map[string]string{"Content-Type": "application/json"}); badMig.Code != 503 {
		t.Fatalf("expected 503 migrating to readonly target, got %d %s", badMig.Code, badMig.Body.String())
	}
	if actDst := callDrive("PATCH", "/api/v1/admin/pools/"+dstPool, superCookie, strings.NewReader(`{"status":"active"}`), map[string]string{"Content-Type": "application/json"}); actDst.Code != 200 {
		t.Fatalf("restore dst active: %d", actDst.Code)
	}

	// Queue migrate from readonly srcPool -> active dstPool: must return queued with real remaining counts.
	mig := callDrive("POST", "/api/v1/admin/pools/"+srcPool+"/migrate", superCookie, strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, dstPool)), map[string]string{"Content-Type": "application/json"})
	if mig.Code != 200 {
		t.Fatalf("queue migrate: %d %s", mig.Code, mig.Body.String())
	}
	migJob := decodeJSON(t, mig)
	jobID := migJob.s("id")
	if migJob.s("status") != "queued" || migJob.s("sourceName") != "Migrate Source" || migJob.s("targetName") != "Migrate Target" || migJob.n("done") != 0 || migJob.n("remaining") != 2 || migJob.n("remainingBytes") != 4096 {
		t.Fatalf("unexpected queued migrate job payload: %v", migJob)
	}

	// Duplicate migrate and conflicting replicate must be rejected 409 job_exists.
	if dup := callDrive("POST", "/api/v1/admin/pools/"+srcPool+"/migrate", superCookie, strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, dstPool)), map[string]string{"Content-Type": "application/json"}); dup.Code != 409 || decodeJSON(t, dup).s("code") != "job_exists" {
		t.Fatalf("expected 409 job_exists on duplicate migrate, got %d %s", dup.Code, dup.Body.String())
	}
	if dupOther := callDrive("POST", "/api/v1/admin/pools/"+srcPool+"/migrate", superCookie, strings.NewReader(`{"targetId":"default"}`), map[string]string{"Content-Type": "application/json"}); dupOther.Code != 409 || decodeJSON(t, dupOther).s("code") != "job_exists" {
		t.Fatalf("expected 409 job_exists on conflicting source migrate, got %d %s", dupOther.Code, dupOther.Body.String())
	}
	if dupRep := callDrive("POST", "/api/v1/admin/pools/"+srcPool+"/replicate", superCookie, strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, dstPool)), map[string]string{"Content-Type": "application/json"}); dupRep.Code != 409 || decodeJSON(t, dupRep).s("code") != "job_exists" {
		t.Fatalf("expected 409 job_exists on replicate during migrate, got %d %s", dupRep.Code, dupRep.Body.String())
	}

	// Seed a CORRUPTED pre-existing replica on dstPool for one blob: runJob must verify SHA-256 and repair it, never promote corrupt data.
	firstBlob := d.one("select id from blobs where pool=$1 order by id limit 1", srcPool).s("id")
	d.rows("insert into replicas(blob,pool) values($1,$2)", firstBlob, dstPool)
	if err := os.WriteFile(filepath.Join(bulkRoot, dstPool, firstBlob), bytes.Repeat([]byte("X"), 2048), 0600); err != nil {
		t.Fatal(err)
	}

	// Tick 1 migrates firstBlob (detecting & replacing corrupt replica) -> done=1, remaining=1.
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	jobsList := callDrive("GET", "/api/v1/admin/jobs", superCookie, nil, nil)
	if jobsList.Code != 200 {
		t.Fatalf("list jobs: %d %s", jobsList.Code, jobsList.Body.String())
	}
	findJob := func(id string) M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/admin/jobs", superCookie, nil, nil)
		items, _ := decodeJSON(t, rec)["items"].([]any)
		for _, raw := range items {
			m := M(raw.(map[string]any))
			if m.s("id") == id {
				return m
			}
		}
		t.Fatalf("job %s not found", id)
		return nil
	}
	j1 := findJob(jobID)
	if j1.s("status") != "queued" || j1.n("done") != 1 || j1.n("remaining") != 1 || j1.n("remainingBytes") != 2048 {
		t.Fatalf("unexpected mid-migration progress: %v", j1)
	}

	// Switch dstPool readonly mid-migration -> tick 2 must fail job cleanly, preserve 2nd source blob & done=1.
	if roDst := callDrive("PATCH", "/api/v1/admin/pools/"+dstPool, superCookie, strings.NewReader(`{"status":"readonly"}`), map[string]string{"Content-Type": "application/json"}); roDst.Code != 200 {
		t.Fatalf("set dst readonly mid-flight: %d", roDst.Code)
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	jFail := findJob(jobID)
	if jFail.s("status") != "failed" || jFail.n("done") != 1 || jFail.n("remaining") != 1 || jFail.s("error") == "" {
		t.Fatalf("expected failed job preserving progress when target readonly: %v", jFail)
	}
	if n := d.one("select count(*) n from blobs where pool=$1", srcPool).n("n"); n != 1 {
		t.Fatalf("source blob must survive failed migration step, remaining=%d", n)
	}

	// Restore dstPool active and retry job -> migrates only the 2nd blob (no double counting / double billing).
	if actDst := callDrive("PATCH", "/api/v1/admin/pools/"+dstPool, superCookie, strings.NewReader(`{"status":"active"}`), map[string]string{"Content-Type": "application/json"}); actDst.Code != 200 {
		t.Fatalf("restore dst active: %d", actDst.Code)
	}
	if ret := callDrive("POST", "/api/v1/admin/jobs/"+jobID+"/retry", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}); ret.Code != 200 || decodeJSON(t, ret).s("status") != "queued" {
		t.Fatalf("retry job: %d %s", ret.Code, ret.Body.String())
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("begin")
	d.runJob()
	d.rows("commit")

	jDone := findJob(jobID)
	if jDone.s("status") != "done" || jDone.n("done") != 2 || jDone.n("remaining") != 0 || jDone.n("remainingBytes") != 0 {
		t.Fatalf("expected completed migration without double count: %v", jDone)
	}
	if dstUsed := d.one(poolSQL+" where id=$1", dstPool).n("used"); dstUsed != 4096 {
		t.Fatalf("expected exact 4096 bytes billed on target pool, got %d", dstUsed)
	}
	// Verify both files read back intact from dstPool (confirming corrupt pre-existing replica was repaired).
	if dl1 := callDrive("GET", "/api/v1/files/"+file1+"/download", userCookie, nil, nil); dl1.Code != 200 || !bytes.Equal(dl1.Body.Bytes(), payload1) {
		t.Fatalf("m1 download mismatch after migrate: code=%d", dl1.Code)
	}
	if dl2 := callDrive("GET", "/api/v1/files/"+file2+"/download", userCookie, nil, nil); dl2.Code != 200 || !bytes.Equal(dl2.Body.Bytes(), payload2) {
		t.Fatalf("m2 download mismatch after migrate: code=%d", dl2.Code)
	}

	// Post-migration: srcPool still blocked by 2 timed 7-day replicas; DELETE 409 reports timedReplicas=2 & replicaKeepUntil.
	delRep := callDrive("DELETE", "/api/v1/admin/pools/"+srcPool, superCookie, nil, nil)
	if delRep.Code != 409 {
		t.Fatalf("expected 409 while 7-day replicas retained, got %d", delRep.Code)
	}
	retRep := M(decodeJSON(t, delRep)["retire"].(map[string]any))
	if retRep.n("timedReplicas") != 2 || retRep.n("permanentReplicas") != 0 || retRep.s("replicaKeepUntil") == "" {
		t.Fatalf("expected timedReplicas=2 and replicaKeepUntil, got %v", retRep)
	}

	// Replicate dstPool -> default and cancel mid-way: cancelled job must NOT fabricate remaining count.
	rep := callDrive("POST", "/api/v1/admin/pools/"+dstPool+"/replicate", superCookie, strings.NewReader(`{"targetId":"default"}`), map[string]string{"Content-Type": "application/json"})
	if rep.Code != 200 {
		t.Fatalf("queue replicate: %d %s", rep.Code, rep.Body.String())
	}
	repID := decodeJSON(t, rep).s("id")
	if can := callDrive("POST", "/api/v1/admin/jobs/"+repID+"/cancel", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}); can.Code != 200 {
		t.Fatalf("cancel replicate: %d %s", can.Code, can.Body.String())
	}
	jCan := findJob(repID)
	if jCan.s("status") != "cancelled" || jCan["remaining"] != nil {
		t.Fatalf("cancelled job must not fabricate remaining count, got %v", jCan)
	}

	// Remote target migrate must NOT complete while remote transfer is queued/failed, and completes once verified done.
	prevProfiles := profiles
	t.Cleanup(func() { profiles = prevProfiles })
	profiles = map[string]profile{
		"wd-mig": {Driver: "webdav", URL: "https://127.0.0.1:8443/wd-mig", User: "u", Secret: "s", Approved: true},
	}
	d.addPool("rem-mig", "Remote Migrate Target", 65536, 1)
	d.rows("update pools set driver='webdav',profile='wd-mig',endpoint_id=$1 where id='rem-mig'", profiles["wd-mig"].identity())

	remMig := callDrive("POST", "/api/v1/admin/pools/"+dstPool+"/migrate", superCookie, strings.NewReader(`{"targetId":"rem-mig"}`), map[string]string{"Content-Type": "application/json"})
	if remMig.Code != 200 {
		t.Fatalf("queue remote migrate: %d %s", remMig.Code, remMig.Body.String())
	}
	remJobID := decodeJSON(t, remMig).s("id")
	// 2 blobs -> 2 ticks copy locally & enqueue transfers; 3rd tick sees queued transfers -> MUST stay queued, not done!
	for range 3 {
		d.rows("begin")
		d.runJob()
		d.rows("commit")
	}
	jWait := findJob(remJobID)
	if jWait.s("status") != "queued" || jWait.n("done") != 2 || jWait.n("remaining") != 0 || jWait.n("remotePending") != 2 {
		t.Fatalf("remote migrate must wait for verified transfers before done: %v", jWait)
	}
	// Mark one transfer failed -> next runJob marks job failed with remoteFailed=1.
	d.rows("update transfers set status='failed' where pool='rem-mig' and object=$1", firstBlob)
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	jRemFail := findJob(remJobID)
	if jRemFail.s("status") != "failed" || jRemFail.n("remoteFailed") != 1 {
		t.Fatalf("remote migrate must surface failed transfer: %v", jRemFail)
	}
	// Once all transfers reach verified done and job is retried -> completes cleanly.
	d.rows("update transfers set status='done' where pool='rem-mig'")
	if ret := callDrive("POST", "/api/v1/admin/jobs/"+remJobID+"/retry", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}); ret.Code != 200 {
		t.Fatalf("retry remote migrate: %d", ret.Code)
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	jRemDone := findJob(remJobID)
	if jRemDone.s("status") != "done" || jRemDone.n("remotePending") != 0 || jRemDone.n("remoteFailed") != 0 {
		t.Fatalf("expected remote migrate done after verified transfers: %v", jRemDone)
	}
}

func TestRemoteMigrateAttributionAndExpiredSourceProtection(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "ra-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "ra-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	prevProfiles := profiles
	t.Cleanup(func() { profiles = prevProfiles })
	profiles = map[string]profile{
		"wd-attr": {Driver: "webdav", URL: "https://127.0.0.1:8443/wd-attr", User: "u", Secret: "s", Approved: true},
	}

	// Setup local source pools srcA, srcB and shared remote target remT.
	d.addPool("src-a", "Source A", 65536, 1)
	d.addPool("src-b", "Source B", 65536, 1)
	d.addPool("rem-t", "Remote Target", 65536, 1)
	d.rows("update pools set driver='webdav',profile='wd-attr',endpoint_id=$1 where id='rem-t'", profiles["wd-attr"].identity())

	uploadTo := func(pid, fname string, payload []byte) (string, string) {
		t.Helper()
		if pin := callDrive("PATCH", "/api/v1/admin/users/ra-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, pid)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
			t.Fatalf("pin %s: %d %s", pid, pin.Code, pin.Body.String())
		}
		body, ct := multipartBody(t, "", fname, payload)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 {
			t.Fatalf("upload %s to %s: %d %s", fname, pid, up.Code, up.Body.String())
		}
		fid := decodeJSON(t, up).s("id")
		blob := d.one("select blob from tree where id=$1", fid).s("blob")
		return fid, blob
	}

	// 1. Seed an unrelated direct upload on rem-t whose transfer is FAILED.
	_, unrelatedBlob := uploadTo("rem-t", "unrelated.bin", bytes.Repeat([]byte("U"), 1024))
	d.rows("update transfers set status='failed' where pool='rem-t' and object=$1", unrelatedBlob)

	// Upload distinct files to src-a and src-b, then unpin user.
	payloadA := bytes.Repeat([]byte("A"), 2048)
	payloadB := bytes.Repeat([]byte("B"), 2048)
	fileA, blobA := uploadTo("src-a", "a.bin", payloadA)
	_, blobB := uploadTo("src-b", "b.bin", payloadB)
	if unpin := callDrive("PATCH", "/api/v1/admin/users/ra-u", superCookie, strings.NewReader(`{"poolId":""}`), map[string]string{"Content-Type": "application/json"}); unpin.Code != 200 {
		t.Fatalf("unpin user: %d", unpin.Code)
	}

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

	// 2. Migrate src-a -> rem-t: unrelated failed transfer on rem-t must NOT fail this job,
	//    and GET /admin/jobs must distinguish scoped counts from target pool-wide counts.
	mig := callDrive("POST", "/api/v1/admin/pools/src-a/migrate", superCookie, strings.NewReader(`{"targetId":"rem-t"}`), map[string]string{"Content-Type": "application/json"})
	if mig.Code != 200 {
		t.Fatalf("queue migrate src-a -> rem-t: %d %s", mig.Code, mig.Body.String())
	}
	migID := decodeJSON(t, mig).s("id")

	// Tick 1 copies blobA to rem-t staging & creates timed replica on src-a + queued transfer on rem-t.
	// Tick 2 sees blobA queued (unrelatedBlob failed is out-of-scope) -> stays queued!
	for range 2 {
		d.rows("begin")
		d.runJob()
		d.rows("commit")
	}
	jQueued := findJob(migID)
	if jQueued.s("status") != "queued" || jQueued.s("remoteScope") != "job" ||
		jQueued.n("trackedObjects") != 1 ||
		jQueued.n("remotePending") != 1 || jQueued.n("remoteFailed") != 0 || jQueued.n("remoteUnverified") != 0 ||
		jQueued.n("targetPoolPending") != 1 || jQueued.n("targetPoolFailed") != 1 {
		t.Fatalf("expected per-job scoped vs pool-wide distinction without false failure, got %v", jQueued)
	}

	// 3. Missing transfer record on rem-t MUST NOT be inferred as done!
	d.rows("delete from transfers where pool='rem-t' and object=$1", blobA)
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	jMissing := findJob(migID)
	if jMissing.s("status") != "failed" || jMissing.n("remoteUnverified") != 1 {
		t.Fatalf("missing transfer record must fail job as unverified (not done), got %v", jMissing)
	}

	// 4. Pause/cancel the job and expire keep_until past now() while rem-t has NO confirmed done transfer:
	//    expireReplicas() + collectGarbage() MUST retain the source replica on src-a,
	//    DELETE src-a MUST remain 409 with unconfirmedRemoteReplicas=1,
	//    and downloading fileA MUST still succeed via verified failover even if rem-t staging is lost!
	if can := callDrive("POST", "/api/v1/admin/jobs/"+migID+"/cancel", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}); can.Code != 200 {
		t.Fatalf("cancel migrate: %d %s", can.Code, can.Body.String())
	}
	d.rows("update replicas set keep_until=now()-interval '2 days' where pool='src-a' and blob=$1", blobA)
	d.rows("begin")
	d.expireReplicas()
	d.rows("commit")
	d.collectGarbage()

	if d.one("select blob from replicas where pool='src-a' and blob=$1", blobA) == nil {
		t.Fatal("expired source replica was wrongly dropped while remote transfer unconfirmed")
	}
	if d.one("select object from garbage where pool='src-a' and object=$1", blobA) != nil {
		t.Fatal("unconfirmed remote migration source replica must not enter garbage")
	}
	delSrc := callDrive("DELETE", "/api/v1/admin/pools/src-a", superCookie, nil, nil)
	if delSrc.Code != 409 {
		t.Fatalf("expected 409 protecting src-a while remote transfer unconfirmed, got %d", delSrc.Code)
	}
	retSrc := M(decodeJSON(t, delSrc)["retire"].(map[string]any))
	if retSrc.n("unconfirmedRemoteReplicas") != 1 {
		t.Fatalf("expected unconfirmedRemoteReplicas=1, got %v", retSrc)
	}

	// Remove rem-t local staging file: remote fetch fails (no done transfer), failover to expired-but-protected src-a must succeed!
	if err := os.Remove(filepath.Join(bulkRoot, "rem-t", blobA)); err != nil {
		t.Fatalf("remove rem-t staging: %v", err)
	}
	if dl := callDrive("GET", "/api/v1/files/"+fileA+"/download", userCookie, nil, nil); dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), payloadA) {
		t.Fatalf("expected readable source failover past keep_until while remote unconfirmed, got code=%d", dl.Code)
	}

	// Also test queued/failed transfer past keep_until still protects src-a replica.
	d.rows("insert into transfers(pool,object,remote_name,status) values('rem-t',$1,'rk-a','failed')", blobA)
	d.rows("begin")
	d.expireReplicas()
	d.rows("commit")
	d.collectGarbage()
	if d.one("select blob from replicas where pool='src-a' and blob=$1", blobA) == nil {
		t.Fatal("source replica was dropped while remote transfer status='failed'")
	}

	// Once rem-t transfer reaches verified status='done' (and keep_until<=now()), expireReplicas + GC drain src-a cleanly,
	// and src-a can be retired (204).
	d.rows("update transfers set status='done' where pool='rem-t' and object=$1", blobA)
	d.rows("begin")
	d.expireReplicas()
	d.rows("commit")
	d.collectGarbage()
	if d.one("select blob from replicas where pool='src-a' and blob=$1", blobA) != nil {
		t.Fatal("expected expired source replica cleaned after remote transfer confirmed done")
	}
	if ret := callDrive("DELETE", "/api/v1/admin/pools/src-a", superCookie, nil, nil); ret.Code != 204 {
		t.Fatalf("expected 204 retiring src-a after confirmed remote done + expiry + GC, got %d %s", ret.Code, ret.Body.String())
	}

	// 5. Replicate src-b -> rem-t: unrelated failed transfer on rem-t must NOT block replicate completion
	//    once blobB itself has transfers.status='done', while missing transfer for blobB must fail.
	rep := callDrive("POST", "/api/v1/admin/pools/src-b/replicate", superCookie, strings.NewReader(`{"targetId":"rem-t"}`), map[string]string{"Content-Type": "application/json"})
	if rep.Code != 200 {
		t.Fatalf("queue replicate src-b -> rem-t: %d %s", rep.Code, rep.Body.String())
	}
	repID := decodeJSON(t, rep).s("id")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	// Delete blobB transfer record -> replicate must fail as unverified (not infer done).
	d.rows("delete from transfers where pool='rem-t' and object=$1", blobB)
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	jRepMiss := findJob(repID)
	if jRepMiss.s("status") != "failed" || jRepMiss.n("remoteUnverified") != 1 {
		t.Fatalf("replicate with missing transfer record must fail as unverified, got %v", jRepMiss)
	}
	// Restore blobB transfer as verified done (while unrelatedBlob is STILL failed on rem-t!) and retry -> must reach done!
	d.rows("insert into transfers(pool,object,remote_name,status) values('rem-t',$1,'rk-b','done')", blobB)
	if retryRep := callDrive("POST", "/api/v1/admin/jobs/"+repID+"/retry", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}); retryRep.Code != 200 {
		t.Fatalf("retry replicate: %d %s", retryRep.Code, retryRep.Body.String())
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	jRepDone := findJob(repID)
	if jRepDone.s("status") != "done" || jRepDone.n("remoteUnverified") != 0 || jRepDone.n("remoteFailed") != 0 {
		t.Fatalf("replicate must succeed when its own transfer is done despite unrelated failed transfer on target, got %v", jRepDone)
	}
}

func TestRepeatedPoolJobsIsolationAndEvidenceDistinction(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "rj-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "rj-u", "user", 64<<20)

	prevProfiles := profiles
	t.Cleanup(func() { profiles = prevProfiles })
	profiles = map[string]profile{
		"wd-rep": {Driver: "webdav", URL: "https://127.0.0.1:8443/wd-rep", User: "u", Secret: "s", Approved: true},
	}

	d.addPool("src-r", "Repeated Source", 65536, 1)
	d.addPool("src-rep", "Repeated Replicate Source", 65536, 1)
	d.addPool("rem-r", "Repeated Remote", 65536, 1)
	d.rows("update pools set driver='webdav',profile='wd-rep',endpoint_id=$1 where id='rem-r'", profiles["wd-rep"].identity())

	uploadTo := func(pid, fname string, payload []byte) string {
		t.Helper()
		if pin := callDrive("PATCH", "/api/v1/admin/users/rj-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, pid)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
			t.Fatalf("pin %s: %d %s", pid, pin.Code, pin.Body.String())
		}
		body, ct := multipartBody(t, "", fname, payload)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 {
			t.Fatalf("upload %s: %d %s", fname, up.Code, up.Body.String())
		}
		fid := decodeJSON(t, up).s("id")
		if unpin := callDrive("PATCH", "/api/v1/admin/users/rj-u", superCookie, strings.NewReader(`{"poolId":""}`), map[string]string{"Content-Type": "application/json"}); unpin.Code != 200 {
			t.Fatalf("unpin: %d", unpin.Code)
		}
		return d.one("select blob from tree where id=$1", fid).s("blob")
	}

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

	// 1. Job J1 migrates blob1 (src-r -> rem-r), blob1 remote transfer FAILS -> J1 becomes failed.
	//    While J1 remains failed (uncancelled), same-pair migrate and replicate MUST be rejected 409 job_exists.
	blob1 := uploadTo("src-r", "b1.bin", bytes.Repeat([]byte("1"), 1024))
	j1Resp := callDrive("POST", "/api/v1/admin/pools/src-r/migrate", superCookie, strings.NewReader(`{"targetId":"rem-r"}`), map[string]string{"Content-Type": "application/json"})
	if j1Resp.Code != 200 {
		t.Fatalf("queue J1: %d %s", j1Resp.Code, j1Resp.Body.String())
	}
	j1ID := decodeJSON(t, j1Resp).s("id")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("update transfers set status='failed' where pool='rem-r' and object=$1", blob1)
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	if j1Failed := findJob(j1ID); j1Failed.s("status") != "failed" || j1Failed.n("remoteFailed") != 1 {
		t.Fatalf("expected J1 failed with remoteFailed=1, got %v", j1Failed)
	}
	for _, op := range []string{"migrate", "replicate"} {
		dup := callDrive("POST", "/api/v1/admin/pools/src-r/"+op, superCookie, strings.NewReader(`{"targetId":"rem-r"}`), map[string]string{"Content-Type": "application/json"})
		body := decodeJSON(t, dup)
		exJob, _ := body["job"].(map[string]any)
		if dup.Code != 409 || body.s("code") != "job_exists" || M(exJob).s("id") != j1ID || M(exJob).s("status") != "failed" {
			t.Fatalf("failed uncancelled J1 must block new %s on same pair with 409 job_exists, got %d %v", op, dup.Code, body)
		}
	}
	if can := callDrive("POST", "/api/v1/admin/jobs/"+j1ID+"/cancel", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}); can.Code != 200 {
		t.Fatalf("cancel J1: %d %s", can.Code, can.Body.String())
	}

	// 2. Upload blob2 to src-r and start J2 (same pair src-r -> rem-r):
	//    - J1's old failed blob1 must NOT fail J2 or be reassigned to J2.
	//    - J1 (cancelled) must NOT show J2's new pending/failed transfers.
	blob2 := uploadTo("src-r", "b2.bin", bytes.Repeat([]byte("2"), 1024))
	j2Resp := callDrive("POST", "/api/v1/admin/pools/src-r/migrate", superCookie, strings.NewReader(`{"targetId":"rem-r"}`), map[string]string{"Content-Type": "application/json"})
	if j2Resp.Code != 200 {
		t.Fatalf("queue J2: %d %s", j2Resp.Code, j2Resp.Body.String())
	}
	j2ID := decodeJSON(t, j2Resp).s("id")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("begin")
	d.runJob()
	d.rows("commit")

	j2Mid := findJob(j2ID)
	if j2Mid.s("status") != "queued" || j2Mid.s("remoteScope") != "job" || j2Mid.n("trackedObjects") != 1 ||
		j2Mid.n("remotePending") != 1 || j2Mid.n("remoteFailed") != 0 || j2Mid.n("targetPoolFailed") != 1 {
		t.Fatalf("J2 must ignore J1's old failed blob1 and separate pool-wide hint: %v", j2Mid)
	}
	j1AfterJ2 := findJob(j1ID)
	if j1AfterJ2.s("status") != "cancelled" || j1AfterJ2.n("trackedObjects") != 1 || j1AfterJ2["remotePending"] != nil || j1AfterJ2["remoteFailed"] != nil {
		t.Fatalf("cancelled J1 must remain terminal and unaffected by J2 transfers: %v", j1AfterJ2)
	}

	// Once blob2 transfer reaches verified done (while J1's blob1 is STILL failed!), J2 must complete done.
	d.rows("update transfers set status='done' where pool='rem-r' and object=$1", blob2)
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	j2Done := findJob(j2ID)
	if j2Done.s("status") != "done" || j2Done.n("done") != 1 || j2Done.n("trackedObjects") != 1 || j2Done.n("remoteFailed") != 0 {
		t.Fatalf("J2 must finish done once its own blob2 is verified done: %v", j2Done)
	}

	// 3. Start J3 (same pair src-r -> rem-r) when src-r is GENUINELY EMPTY (done=0, tracked=0) while blob1 is still failed on rem-r:
	//    Must distinguish genuine empty work (completes done) from missing tracking evidence, and never pollute completed J2.
	j3Resp := callDrive("POST", "/api/v1/admin/pools/src-r/migrate", superCookie, strings.NewReader(`{"targetId":"rem-r"}`), map[string]string{"Content-Type": "application/json"})
	if j3Resp.Code != 200 {
		t.Fatalf("queue empty J3: %d %s", j3Resp.Code, j3Resp.Body.String())
	}
	j3ID := decodeJSON(t, j3Resp).s("id")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	j3Done := findJob(j3ID)
	if j3Done.s("status") != "done" || j3Done.n("done") != 0 || j3Done.n("trackedObjects") != 0 {
		t.Fatalf("genuinely empty J3 should complete done without absorbing J1's failed blob1: %v", j3Done)
	}

	// 4. Evidence-missing test: J4 processes blob3 (done=1), then job_objects row is lost -> must NOT false-complete as empty set!
	blob3 := uploadTo("src-r", "b3.bin", bytes.Repeat([]byte("3"), 1024))
	j4Resp := callDrive("POST", "/api/v1/admin/pools/src-r/migrate", superCookie, strings.NewReader(`{"targetId":"rem-r"}`), map[string]string{"Content-Type": "application/json"})
	if j4Resp.Code != 200 {
		t.Fatalf("queue J4: %d %s", j4Resp.Code, j4Resp.Body.String())
	}
	j4ID := decodeJSON(t, j4Resp).s("id")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("update transfers set status='done' where pool='rem-r' and object=$1", blob3)
	d.rows("delete from job_objects where job=$1", j4ID)
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	j4Missing := findJob(j4ID)
	if j4Missing.s("status") != "failed" || j4Missing.n("trackedObjects") != 0 || j4Missing.n("remoteUnverified") != 1 {
		t.Fatalf("missing job_objects tracking rows must fail job (not false empty-set done): %v", j4Missing)
	}
	// Completed J2 must remain frozen done despite J4 failing on the same pool pair!
	j2Frozen := findJob(j2ID)
	if j2Frozen.s("status") != "done" || j2Frozen.n("remoteFailed") != 0 || j2Frozen.n("remotePending") != 0 {
		t.Fatalf("completed J2 must not be polluted by later J4 on same pair: %v", j2Frozen)
	}
	if can4 := callDrive("POST", "/api/v1/admin/jobs/"+j4ID+"/cancel", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}); can4.Code != 200 {
		t.Fatalf("cancel J4: %d", can4.Code)
	}

	// 5. Repeated replicate on same pair (src-rep -> rem-r):
	//    R1 replicates r1 -> transfer fails -> R1 becomes failed -> uncancelled failed R1 must reject new replicate/migrate 409 job_exists.
	//    After cancelling R1, R2 replicates new r2 -> r2 transfer done -> R2 must succeed!
	r1 := uploadTo("src-rep", "r1.bin", bytes.Repeat([]byte("R"), 1024))
	r1Resp := callDrive("POST", "/api/v1/admin/pools/src-rep/replicate", superCookie, strings.NewReader(`{"targetId":"rem-r"}`), map[string]string{"Content-Type": "application/json"})
	if r1Resp.Code != 200 {
		t.Fatalf("queue R1: %d %s", r1Resp.Code, r1Resp.Body.String())
	}
	r1ID := decodeJSON(t, r1Resp).s("id")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("update transfers set status='failed' where pool='rem-r' and object=$1", r1)
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	if r1Failed := findJob(r1ID); r1Failed.s("status") != "failed" || r1Failed.n("remoteFailed") != 1 {
		t.Fatalf("expected R1 failed with remoteFailed=1, got %v", r1Failed)
	}
	for _, op := range []string{"replicate", "migrate"} {
		dup := callDrive("POST", "/api/v1/admin/pools/src-rep/"+op, superCookie, strings.NewReader(`{"targetId":"rem-r"}`), map[string]string{"Content-Type": "application/json"})
		body := decodeJSON(t, dup)
		exJob, _ := body["job"].(map[string]any)
		if dup.Code != 409 || body.s("code") != "job_exists" || M(exJob).s("id") != r1ID || M(exJob).s("status") != "failed" {
			t.Fatalf("failed uncancelled R1 must block new %s on same pair with 409 job_exists, got %d %v", op, dup.Code, body)
		}
	}
	if canR1 := callDrive("POST", "/api/v1/admin/jobs/"+r1ID+"/cancel", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}); canR1.Code != 200 {
		t.Fatalf("cancel R1: %d", canR1.Code)
	}

	r2 := uploadTo("src-rep", "r2.bin", bytes.Repeat([]byte("S"), 1024))
	r2Resp := callDrive("POST", "/api/v1/admin/pools/src-rep/replicate", superCookie, strings.NewReader(`{"targetId":"rem-r"}`), map[string]string{"Content-Type": "application/json"})
	if r2Resp.Code != 200 {
		t.Fatalf("queue R2: %d %s", r2Resp.Code, r2Resp.Body.String())
	}
	r2ID := decodeJSON(t, r2Resp).s("id")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("update transfers set status='done' where pool='rem-r' and object=$1", r2)
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	r2Done := findJob(r2ID)
	if r2Done.s("status") != "done" || r2Done.n("done") != 1 || r2Done.n("trackedObjects") != 1 {
		t.Fatalf("R2 must finish done for r2 without absorbing or failing on R1's failed r1: %v", r2Done)
	}

	// 6. Legacy untracked historical job (tracked=false) reports legacy_untracked without fabricating remote counts.
	d.rows("insert into jobs(id,kind,source,target,status,done,tracked) values('legacy-done','migrate','src-r','rem-r','done',3,false)")
	jLegacy := findJob("legacy-done")
	if jLegacy.s("remoteScope") != "legacy_untracked" || jLegacy["remotePending"] != nil || jLegacy["remoteFailed"] != nil {
		t.Fatalf("legacy pre-upgrade completed job must report legacy_untracked without fabricated counts: %v", jLegacy)
	}

	// 7. job_objects must NOT permanently block retiring src-r once all real references/replicas/garbage are drained.
	d.rows("update transfers set status='done' where pool='rem-r' and object in ($1,$2,$3)", blob1, blob2, blob3)
	d.rows("update replicas set keep_until=now()-interval '1 second' where pool='src-r'")
	d.rows("begin")
	d.cleanStaging()
	d.expireReplicas()
	d.rows("commit")
	d.collectGarbage()
	if ret := callDrive("DELETE", "/api/v1/admin/pools/src-r", superCookie, nil, nil); ret.Code != 204 {
		t.Fatalf("job_objects must not block pool retirement, got %d %s", ret.Code, ret.Body.String())
	}
}

func TestSamePairLegacyAndTrackedJobsRestartRecovery(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "srj-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "srj-u", "user", 64<<20)
	stateDir := filepath.Join(root, "postgres", "state")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	prevProfiles := profiles
	savedTok := token
	t.Cleanup(func() {
		profiles = prevProfiles
		token = savedTok
		clearObservedDefaultMount()
	})
	profiles = map[string]profile{
		"wd-rec": {Driver: "webdav", URL: "https://127.0.0.1:8443/wd-rec", User: "u", Secret: "s", Approved: true},
	}

	d.addPool("src-mig", "Restart Migrate Source", 65536, 1)
	d.addPool("src-rep", "Restart Replicate Source", 65536, 1)
	d.addPool("rem-rec", "Restart Remote Target", 65536, 1)
	d.rows("update pools set driver='webdav',profile='wd-rec',endpoint_id=$1 where id='rem-rec'", profiles["wd-rec"].identity())

	uploadTo := func(pid, fname string, payload []byte) string {
		t.Helper()
		if pin := callDrive("PATCH", "/api/v1/admin/users/srj-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, pid)), jsonHdr); pin.Code != 200 {
			t.Fatalf("pin %s: %d %s", pid, pin.Code, pin.Body.String())
		}
		body, ct := multipartBody(t, "", fname, payload)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 {
			t.Fatalf("upload %s: %d %s", fname, up.Code, up.Body.String())
		}
		fid := decodeJSON(t, up).s("id")
		if unpin := callDrive("PATCH", "/api/v1/admin/users/srj-u", superCookie, strings.NewReader(`{"poolId":""}`), jsonHdr); unpin.Code != 200 {
			t.Fatalf("unpin: %d", unpin.Code)
		}
		return d.one("select blob from tree where id=$1", fid).s("blob")
	}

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

	trackedSet := func(jid string) map[string]bool {
		out := map[string]bool{}
		for _, r := range d.rows("select object from job_objects where job=$1", jid) {
			out[r.s("object")] = true
		}
		return out
	}

	// Part 1: Legacy untracked migrate (L1, tracked=false) + restart + cancel -> new tracked migrate (J2, tracked=true)
	//         interrupted mid-way -> restart -> retry -> done, while preserving L1's failed object retirement guard.
	blob1 := uploadTo("src-mig", "m1.bin", bytes.Repeat([]byte("1"), 1024))
	d.rows("insert into jobs(id,kind,source,target,status,done,tracked) values('leg-mig-1','migrate','src-mig','rem-rec','queued',0,false)")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("update transfers set status='failed' where pool='rem-rec' and object=$1", blob1)
	d.rows("begin")
	d.runJob()
	d.rows("commit")

	blob2 := uploadTo("src-mig", "m2.bin", bytes.Repeat([]byte("2"), 1024))
	blob3 := uploadTo("src-mig", "m3.bin", bytes.Repeat([]byte("3"), 1024))

	// Real restart while legacy L1 is failed (uncancelled): L1 keeps source_target_legacy, blocks new same-pair job & retire.
	clearObservedDefaultMount()
	runStartupBootstrap(stateDir)

	l1AfterRestart := findJob("leg-mig-1")
	if l1AfterRestart.s("status") != "failed" || l1AfterRestart.n("done") != 1 || l1AfterRestart.n("remaining") != 2 ||
		l1AfterRestart.s("remoteScope") != "source_target_legacy" || l1AfterRestart.n("remoteFailed") != 1 ||
		len(trackedSet("leg-mig-1")) != 0 {
		t.Fatalf("legacy failed L1 state distorted across restart: %v", l1AfterRestart)
	}
	if dup := callDrive("POST", "/api/v1/admin/pools/src-mig/migrate", superCookie, strings.NewReader(`{"targetId":"rem-rec"}`), jsonHdr); dup.Code != 409 || decodeJSON(t, dup).s("code") != "job_exists" {
		t.Fatalf("legacy uncancelled L1 must block new migrate 409 job_exists, got %d %s", dup.Code, dup.Body.String())
	}
	if ret := callDrive("DELETE", "/api/v1/admin/pools/src-mig", superCookie, nil, nil); ret.Code != 409 {
		t.Fatalf("active/failed legacy L1 must block pool retirement 409, got %d", ret.Code)
	}

	// Cancel L1, then start new tracked J2 on same pair (src-mig -> rem-rec).
	if can := callDrive("POST", "/api/v1/admin/jobs/leg-mig-1/cancel", superCookie, strings.NewReader("{}"), jsonHdr); can.Code != 200 {
		t.Fatalf("cancel L1: %d %s", can.Code, can.Body.String())
	}
	j2Resp := callDrive("POST", "/api/v1/admin/pools/src-mig/migrate", superCookie, strings.NewReader(`{"targetId":"rem-rec"}`), jsonHdr)
	if j2Resp.Code != 200 {
		t.Fatalf("queue J2: %d %s", j2Resp.Code, j2Resp.Body.String())
	}
	j2ID := decodeJSON(t, j2Resp).s("id")

	// Tick 1 migrates first remaining blob (one of blob2/blob3); switch rem-rec readonly so Tick 2 fails J2 mid-way.
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("update pools set status='readonly' where id='rem-rec'")
	d.rows("begin")
	d.runJob()
	d.rows("commit")

	// Real restart while J2 is failed mid-progress (done=1, 1 remaining).
	clearObservedDefaultMount()
	runStartupBootstrap(stateDir)

	j2Mid := findJob(j2ID)
	j2MidSet := trackedSet(j2ID)
	if j2Mid.s("status") != "failed" || j2Mid.n("done") != 1 || j2Mid.n("remaining") != 1 ||
		j2Mid.s("remoteScope") != "job" || j2Mid.n("trackedObjects") != 1 ||
		j2Mid.n("remotePending") != 1 || j2Mid.n("remoteFailed") != 0 || j2Mid.n("targetPoolFailed") != 1 ||
		len(j2MidSet) != 1 || j2MidSet[blob1] {
		t.Fatalf("J2 mid-progress state/attribution broken after restart: %v set=%v", j2Mid, j2MidSet)
	}
	l1Frozen := findJob("leg-mig-1")
	if l1Frozen.s("status") != "cancelled" || l1Frozen.n("done") != 1 || l1Frozen.s("remoteScope") != "legacy_untracked" || l1Frozen["remotePending"] != nil {
		t.Fatalf("cancelled legacy L1 polluted after restart/J2: %v", l1Frozen)
	}

	// Restore rem-rec active and retry J2: must migrate ONLY the remaining blob without double-counting or absorbing blob1.
	d.rows("update pools set status='active' where id='rem-rec'")
	if ret := callDrive("POST", "/api/v1/admin/jobs/"+j2ID+"/retry", superCookie, strings.NewReader("{}"), jsonHdr); ret.Code != 200 {
		t.Fatalf("retry J2: %d %s", ret.Code, ret.Body.String())
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("update transfers set status='done' where pool='rem-rec' and object in ($1,$2)", blob2, blob3)
	d.rows("begin")
	d.runJob()
	d.rows("commit")

	j2Done := findJob(j2ID)
	j2FinalSet := trackedSet(j2ID)
	if j2Done.s("status") != "done" || j2Done.n("done") != 2 || j2Done.n("trackedObjects") != 2 ||
		j2Done.n("remotePending") != 0 || j2Done.n("remoteFailed") != 0 ||
		len(j2FinalSet) != 2 || !j2FinalSet[blob2] || !j2FinalSet[blob3] || j2FinalSet[blob1] {
		t.Fatalf("J2 final completion/attribution mismatch: %v set=%v", j2Done, j2FinalSet)
	}
	if len(trackedSet("leg-mig-1")) != 0 {
		t.Fatalf("legacy L1 must remain untracked in job_objects, got %v", trackedSet("leg-mig-1"))
	}

	// Retirement protection: even with L1 cancelled & J2 done, L1's unconfirmed failed blob1 MUST protect src-mig past keep_until.
	d.rows("update replicas set keep_until=now()-interval '2 days' where pool='src-mig'")
	d.rows("begin")
	d.cleanStaging()
	d.expireReplicas()
	d.rows("commit")
	d.collectGarbage()
	if d.one("select blob from replicas where pool='src-mig' and blob=$1", blob1) == nil {
		t.Fatal("src-mig source replica for cancelled legacy L1's unconfirmed blob1 was wrongly dropped")
	}
	if d.one("select blob from replicas where pool='src-mig' and blob in ($1,$2)", blob2, blob3) != nil {
		t.Fatal("confirmed done J2 source replicas should expire past keep_until")
	}
	delProt := callDrive("DELETE", "/api/v1/admin/pools/src-mig", superCookie, nil, nil)
	if delProt.Code != 409 || M(decodeJSON(t, delProt)["retire"].(map[string]any)).n("unconfirmedRemoteReplicas") != 1 {
		t.Fatalf("src-mig must stay 409 protected for unconfirmed blob1: %d %s", delProt.Code, delProt.Body.String())
	}
	// Once blob1 transfer reaches verified done and drains, src-mig retires cleanly 204.
	d.rows("update transfers set status='done' where pool='rem-rec' and object=$1", blob1)
	d.rows("begin")
	d.cleanStaging()
	d.expireReplicas()
	d.rows("commit")
	d.collectGarbage()
	if delOK := callDrive("DELETE", "/api/v1/admin/pools/src-mig", superCookie, nil, nil); delOK.Code != 204 {
		t.Fatalf("src-mig retirement after all transfers confirmed done expected 204, got %d %s", delOK.Code, delOK.Body.String())
	}

	// Part 2: Legacy untracked replicate (LR1, paused -> restart -> resume -> fail -> retry -> done)
	//         followed by new tracked replicate (R2) on same (src-rep -> rem-rec).
	r1 := uploadTo("src-rep", "r1.bin", bytes.Repeat([]byte("A"), 1024))
	d.rows("insert into jobs(id,kind,source,target,status,done,tracked) values('leg-rep-1','replicate','src-rep','rem-rec','queued',0,false)")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	r2 := uploadTo("src-rep", "r2.bin", bytes.Repeat([]byte("B"), 1024))
	if p := callDrive("POST", "/api/v1/admin/jobs/leg-rep-1/pause", superCookie, strings.NewReader("{}"), jsonHdr); p.Code != 200 {
		t.Fatalf("pause LR1: %d %s", p.Code, p.Body.String())
	}

	clearObservedDefaultMount()
	runStartupBootstrap(stateDir)

	lr1Paused := findJob("leg-rep-1")
	if lr1Paused.s("status") != "paused" || lr1Paused.n("done") != 1 || lr1Paused.n("remaining") != 1 || lr1Paused.s("remoteScope") != "source_target_legacy" {
		t.Fatalf("paused legacy LR1 distorted after restart: %v", lr1Paused)
	}
	if dup := callDrive("POST", "/api/v1/admin/pools/src-rep/replicate", superCookie, strings.NewReader(`{"targetId":"rem-rec"}`), jsonHdr); dup.Code != 409 || decodeJSON(t, dup).s("code") != "job_exists" {
		t.Fatalf("paused legacy LR1 must block new replicate 409 job_exists, got %d %s", dup.Code, dup.Body.String())
	}

	// Mark r1 failed, resume LR1 -> replicates ONLY r2 (done=2, tracked stays false), then fails because r1 is failed.
	d.rows("update transfers set status='failed' where pool='rem-rec' and object=$1", r1)
	if res := callDrive("POST", "/api/v1/admin/jobs/leg-rep-1/resume", superCookie, strings.NewReader("{}"), jsonHdr); res.Code != 200 {
		t.Fatalf("resume LR1: %d %s", res.Code, res.Body.String())
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	lr1Fail := findJob("leg-rep-1")
	if lr1Fail.s("status") != "failed" || lr1Fail.n("done") != 2 || lr1Fail.n("remaining") != 0 ||
		lr1Fail.s("remoteScope") != "source_target_legacy" || lr1Fail.n("remoteFailed") != 1 || lr1Fail.n("remotePending") != 1 ||
		len(trackedSet("leg-rep-1")) != 0 {
		t.Fatalf("legacy LR1 must surface failed r1 via source_target_legacy without flipping tracked: %v", lr1Fail)
	}

	// Confirm r1+r2 done and retry LR1 -> reaches done and freezes as legacy_untracked.
	d.rows("update transfers set status='done' where pool='rem-rec' and object in ($1,$2)", r1, r2)
	if ret := callDrive("POST", "/api/v1/admin/jobs/leg-rep-1/retry", superCookie, strings.NewReader("{}"), jsonHdr); ret.Code != 200 {
		t.Fatalf("retry LR1: %d %s", ret.Code, ret.Body.String())
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	lr1Done := findJob("leg-rep-1")
	if lr1Done.s("status") != "done" || lr1Done.n("done") != 2 || lr1Done.s("remoteScope") != "legacy_untracked" {
		t.Fatalf("legacy LR1 expected done/legacy_untracked, got %v", lr1Done)
	}

	// Upload r3 and run new tracked R2 on same (src-rep -> rem-rec): tracks ONLY r3, never re-runs r1/r2 or alters LR1.
	r3 := uploadTo("src-rep", "r3.bin", bytes.Repeat([]byte("C"), 1024))
	r2Resp := callDrive("POST", "/api/v1/admin/pools/src-rep/replicate", superCookie, strings.NewReader(`{"targetId":"rem-rec"}`), jsonHdr)
	if r2Resp.Code != 200 {
		t.Fatalf("queue R2: %d %s", r2Resp.Code, r2Resp.Body.String())
	}
	r2ID := decodeJSON(t, r2Resp).s("id")
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	d.rows("update transfers set status='done' where pool='rem-rec' and object=$1", r3)
	d.rows("begin")
	d.runJob()
	d.rows("commit")

	r2Done := findJob(r2ID)
	r2Set := trackedSet(r2ID)
	if r2Done.s("status") != "done" || r2Done.n("done") != 1 || r2Done.n("trackedObjects") != 1 ||
		len(r2Set) != 1 || !r2Set[r3] || r2Set[r1] || r2Set[r2] {
		t.Fatalf("R2 must track and complete ONLY r3, got %v set=%v", r2Done, r2Set)
	}
	lr1Frozen := findJob("leg-rep-1")
	if lr1Frozen.s("status") != "done" || lr1Frozen.n("done") != 2 || lr1Frozen.s("remoteScope") != "legacy_untracked" || len(trackedSet("leg-rep-1")) != 0 {
		t.Fatalf("completed legacy LR1 polluted by R2: %v", lr1Frozen)
	}
}

func TestLocalCrossPoolMigratePreCommitInterruptAndRetry(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "lmi-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "lmi-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkLocal := func(name string, budget int64) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/admin/pools", superCookie,
			strings.NewReader(fmt.Sprintf(`{"name":%q,"driver":"local","budget":%d,"weight":1}`, name, budget)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("create local pool %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	srcPool := mkLocal("Interrupt Src", 0)
	dstPool := mkLocal("Interrupt Dst", 4096)

	if pin := callDrive("PATCH", "/api/v1/admin/users/lmi-u", superCookie,
		strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, srcPool)), jsonHdr); pin.Code != 200 {
		t.Fatalf("pin lmi-u: %d %s", pin.Code, pin.Body.String())
	}
	upload := func(fname string, payload []byte) (string, string, string) {
		t.Helper()
		body, ct := multipartBody(t, "", fname, payload)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 {
			t.Fatalf("upload %s: %d %s", fname, up.Code, up.Body.String())
		}
		fid := decodeJSON(t, up).s("id")
		row := d.one("select blob,hash from tree where id=$1", fid)
		return fid, row.s("blob"), row.s("hash")
	}
	payload1 := bytes.Repeat([]byte("A1"), 1024)
	payload2 := bytes.Repeat([]byte("B2"), 1024)
	file1, blob1, hash1 := upload("m1.bin", payload1)
	file2, blob2, hash2 := upload("m2.bin", payload2)
	if blob2 < blob1 {
		file1, file2 = file2, file1
		blob1, blob2 = blob2, blob1
		hash1, hash2 = hash2, hash1
		payload1, payload2 = payload2, payload1
	}

	mig := callDrive("POST", "/api/v1/admin/pools/"+srcPool+"/migrate", superCookie,
		strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, dstPool)), jsonHdr)
	if mig.Code != 200 {
		t.Fatalf("queue migrate: %d %s", mig.Code, mig.Body.String())
	}
	jobID := decodeJSON(t, mig).s("id")

	findJob := func() M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/admin/jobs", superCookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("list jobs: %d %s", rec.Code, rec.Body.String())
		}
		for _, raw := range decodeJSON(t, rec)["items"].([]any) {
			m := M(raw.(map[string]any))
			if m.s("id") == jobID {
				return m
			}
		}
		t.Fatalf("job %s not found", jobID)
		return nil
	}

	assertDstCleanAndSingleLink := func(stage string, expectedBlobs ...string) {
		t.Helper()
		want := map[string]bool{".drive": true}
		for _, id := range expectedBlobs {
			want[id] = true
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
			t.Fatalf("%s unexpected entries in dstPool (residual tmp link?): got=%v want=%v", stage, names, want)
		}
		for _, e := range ents {
			if !want[e.Name()] {
				t.Fatalf("%s unexpected file %q in dstPool", stage, e.Name())
			}
		}
		for _, id := range expectedBlobs {
			p := filepath.Join(bulkRoot, dstPool, id)
			fi, err := os.Lstat(p)
			if err != nil {
				t.Fatalf("%s Lstat %s: %v", stage, p, err)
			}
			st, ok := fi.Sys().(*syscall.Stat_t)
			if !ok {
				t.Fatalf("%s expected *syscall.Stat_t on %s", stage, p)
			}
			if st.Nlink != 1 {
				t.Fatalf("%s expected nlink=1 on %s (no residual temp hard link), got nlink=%d", stage, p, st.Nlink)
			}
		}
	}

	// 1. Interruption window: runJob publishes verified blob1 onto local dstPool via atomic
	// renameat2(RENAME_NOREPLACE) + dir sync (zero double-hard-link window), then DB rolls back BEFORE COMMIT.
	savedRenameNoReplace, savedLinkBlob, savedRemoveTmp, savedSyncPool := renameJobNoReplaceFn, linkJobBlobFn, removeJobTmpFn, syncJobPoolFn
	defer func() {
		renameJobNoReplaceFn, linkJobBlobFn, removeJobTmpFn, syncJobPoolFn = savedRenameNoReplace, savedLinkBlob, savedRemoveTmp, savedSyncPool
	}()
	var step1Ops []string
	var step1RenamePID, step1RenameOld, step1RenameNew string
	step1LinkCalls, step1RemoveCalls := 0, 0
	renameJobNoReplaceFn = func(pid, oldBase, newBase string) error {
		step1Ops = append(step1Ops, "rename_noreplace")
		step1RenamePID, step1RenameOld, step1RenameNew = pid, oldBase, newBase
		return savedRenameNoReplace(pid, oldBase, newBase)
	}
	linkJobBlobFn = func(oldRel, newRel string) error {
		step1LinkCalls++
		return savedLinkBlob(oldRel, newRel)
	}
	removeJobTmpFn = func(rel string) error {
		step1RemoveCalls++
		return savedRemoveTmp(rel)
	}
	syncJobPoolFn = func(pid string) {
		if pid == dstPool {
			step1Ops = append(step1Ops, "sync")
		}
		savedSyncPool(pid)
	}
	d.rows("begin")
	d.runJob()
	d.rows("rollback")
	renameJobNoReplaceFn, linkJobBlobFn, removeJobTmpFn, syncJobPoolFn = savedRenameNoReplace, savedLinkBlob, savedRemoveTmp, savedSyncPool

	if len(step1Ops) != 2 || step1Ops[0] != "rename_noreplace" || step1Ops[1] != "sync" {
		t.Fatalf("expected atomic no-overwrite publish order [rename_noreplace sync], got %v", step1Ops)
	}
	if step1LinkCalls != 0 || step1RemoveCalls != 0 {
		t.Fatalf("primary atomic publish must not use hard-link window: linkCalls=%d removeCalls=%d", step1LinkCalls, step1RemoveCalls)
	}
	if step1RenamePID != dstPool || step1RenameNew != blob1 || step1RenameOld == "" || step1RenameOld == blob1 || strings.Contains(step1RenameOld, "/") {
		t.Fatalf("unexpected rename_noreplace args: pid=%q old=%q new=%q", step1RenamePID, step1RenameOld, step1RenameNew)
	}
	assertDstCleanAndSingleLink("after step1 atomic publish pre-commit interrupt", blob1)

	dstPath1 := filepath.Join(bulkRoot, dstPool, blob1)
	origDstInfo1, err := os.Stat(dstPath1)
	if err != nil {
		t.Fatalf("expected blob1 landed on dstPool before pre-commit interrupt: %v", err)
	}
	if got, err := os.ReadFile(dstPath1); err != nil || !bytes.Equal(got, payload1) {
		t.Fatalf("landed dstPath1 payload mismatch: err=%v len=%d", err, len(got))
	}
	// Source blob1 must remain primary & readable before migration confirmation, with zero DB accounting on dstPool.
	if p := d.one("select pool from blobs where id=$1", blob1).s("pool"); p != srcPool {
		t.Fatalf("pre-commit interrupt must keep blob1 on srcPool, got %s", p)
	}
	if !d.verifyBlob(srcPool, blob1, hash1, int64(len(payload1))) {
		t.Fatal("source blob1 must remain intact before migration confirmation")
	}
	if n := d.one("select count(*) n from replicas where blob=$1", blob1).n("n"); n != 0 {
		t.Fatalf("pre-commit interrupt must leave 0 replicas, got %d", n)
	}
	if n := d.one("select count(*) n from job_objects where job=$1", jobID).n("n"); n != 0 {
		t.Fatalf("pre-commit interrupt must leave 0 job_objects, got %d", n)
	}
	if dstUsed := d.one(poolSQL+" where id=$1", dstPool).n("used"); dstUsed != 0 {
		t.Fatalf("pre-commit interrupt must bill 0 on dstPool, got %d", dstUsed)
	}

	// 2. Retry same job even when physical free space on dstPool is now < blob1 size (because dstPath1 already occupies it):
	// must verify & reuse dstPath1 in-place (same inode), keep source 7-day replica, and avoid double-counting/double-billing.
	savedStat := statPoolFS
	defer func() { statPoolFS = savedStat }()
	statPoolFS = func(p string) (fsStats, error) {
		st, err := savedStat(p)
		if err == nil {
			st.free = 512
			st.rawWritable = 512
		}
		return st, err
	}
	if _, _, evals := d.snapshotPools(); evals[dstPool].canFit(int64(len(payload1))) {
		t.Fatal("expected simulated physical free space < payload1 so retry proves in-place reuse")
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	statPoolFS = savedStat

	afterDstInfo1, err := os.Stat(dstPath1)
	if err != nil {
		t.Fatalf("reused dstPath1 missing after retry: %v", err)
	}
	if !os.SameFile(origDstInfo1, afterDstInfo1) {
		t.Fatal("retry must reuse verified pre-existing dstPath1 in-place without overwriting")
	}
	assertDstCleanAndSingleLink("after step2 in-place reuse commit", blob1)
	if p := d.one("select pool from blobs where id=$1", blob1).s("pool"); p != dstPool {
		t.Fatalf("blob1 must move to dstPool after retry commit, got %s", p)
	}
	if r := d.one("select keep_until from replicas where blob=$1 and pool=$2", blob1, srcPool); r == nil || r["keep_until"] == nil {
		t.Fatalf("source pool must retain timed 7-day replica after migration commit, got %v", r)
	}
	if !d.verifyBlob(srcPool, blob1, hash1, int64(len(payload1))) {
		t.Fatal("source replica for blob1 must remain readable after migration commit")
	}
	if j1 := findJob(); j1.s("status") != "queued" || j1.n("done") != 1 || j1.n("trackedObjects") != 1 || j1.n("remaining") != 1 {
		t.Fatalf("retry of landed blob1 must count once (done=1, tracked=1), got %v", j1)
	}
	if dstUsed := d.one(poolSQL+" where id=$1", dstPool).n("used"); dstUsed != 2048 {
		t.Fatalf("expected exact 2048 billed on dstPool after blob1 retry, got %d", dstUsed)
	}

	// 3. Unrelated regular file at dstPool/<blob2> (no replica row) MUST NOT be overwritten; source & unrelated file survive.
	dstPath2 := filepath.Join(bulkRoot, dstPool, blob2)
	unrelated := []byte("unrelated-existing-file-must-survive")
	if err := os.WriteFile(dstPath2, unrelated, 0600); err != nil {
		t.Fatal(err)
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")

	if jFail := findJob(); jFail.s("status") != "failed" || jFail.n("done") != 1 || jFail.n("trackedObjects") != 1 || jFail.s("error") == "" {
		t.Fatalf("mismatched untracked dst file must fail job cleanly without incrementing done: %v", jFail)
	}
	if got, err := os.ReadFile(dstPath2); err != nil || !bytes.Equal(got, unrelated) {
		t.Fatalf("unrelated regular file at dstPath2 must never be overwritten: err=%v got=%q", err, string(got))
	}
	probeTmp3 := "probe-" + id()
	probePath3 := filepath.Join(bulkRoot, dstPool, probeTmp3)
	if err := os.WriteFile(probePath3, []byte("probe-noreplace-regular"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplaceInPool(dstPool, probeTmp3, blob2); !errors.Is(err, os.ErrExist) {
		t.Fatalf("renameNoReplaceInPool over existing regular file must fail with EEXIST, got %v", err)
	}
	if err := os.Remove(probePath3); err != nil {
		t.Fatalf("probe temp file must survive failed renameat2(RENAME_NOREPLACE): %v", err)
	}
	if got, err := os.ReadFile(dstPath2); err != nil || !bytes.Equal(got, unrelated) {
		t.Fatalf("renameNoReplaceInPool must keep unrelated regular file intact: err=%v got=%q", err, string(got))
	}
	if p := d.one("select pool from blobs where id=$1", blob2).s("pool"); p != srcPool || !d.verifyBlob(srcPool, blob2, hash2, int64(len(payload2))) {
		t.Fatalf("source blob2 must remain intact on srcPool when dstPath2 conflicts, pool=%s", p)
	}
	if dstUsed := d.one(poolSQL+" where id=$1", dstPool).n("used"); dstUsed != 2048 {
		t.Fatalf("failed conflict step must keep dstPool used=2048, got %d", dstUsed)
	}

	// 4. Symlink at dstPool/<blob2> MUST NOT be followed or overwritten.
	if err := os.Remove(dstPath2); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(root, "symlink-victim.txt")
	victimData := []byte("symlink-target-must-stay-untouched")
	if err := os.WriteFile(victim, victimData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, dstPath2); err != nil {
		t.Fatal(err)
	}
	if ret := callDrive("POST", "/api/v1/admin/jobs/"+jobID+"/retry", superCookie, strings.NewReader("{}"), jsonHdr); ret.Code != 200 {
		t.Fatalf("retry before symlink check: %d %s", ret.Code, ret.Body.String())
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")

	if jSym := findJob(); jSym.s("status") != "failed" || jSym.n("done") != 1 {
		t.Fatalf("symlink at dstPath2 must fail job without advancing done: %v", jSym)
	}
	if lst, err := os.Lstat(dstPath2); err != nil || lst.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink at dstPath2 must remain intact, err=%v mode=%v", err, lst)
	}
	if got, err := os.ReadFile(victim); err != nil || !bytes.Equal(got, victimData) {
		t.Fatalf("symlink target must remain untouched: err=%v got=%q", err, string(got))
	}
	probeTmp4 := "probe-" + id()
	probePath4 := filepath.Join(bulkRoot, dstPool, probeTmp4)
	if err := os.WriteFile(probePath4, []byte("probe-noreplace-symlink"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplaceInPool(dstPool, probeTmp4, blob2); !errors.Is(err, os.ErrExist) {
		t.Fatalf("renameNoReplaceInPool over existing symlink must fail with EEXIST, got %v", err)
	}
	if err := os.Remove(probePath4); err != nil {
		t.Fatalf("probe temp file must survive symlink EEXIST: %v", err)
	}
	if lst, err := os.Lstat(dstPath2); err != nil || lst.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("renameNoReplaceInPool must keep symlink intact, err=%v mode=%v", err, lst)
	}
	if got, err := os.ReadFile(victim); err != nil || !bytes.Equal(got, victimData) {
		t.Fatalf("renameNoReplaceInPool must keep symlink target untouched: err=%v got=%q", err, string(got))
	}

	// 5. Clear obstructing symlink; verify:
	// (a) non-unsupported rename error (EACCES) does NOT fall back to hard-link path;
	// (b) explicit unsupported error (EOPNOTSUPP) engages the hard-link compatibility path with checked unlink;
	// (c) final retry uses real renameat2(RENAME_NOREPLACE) with nlink=1, zero temp entries, exact 4096 B billing and intact downloads.
	if err := os.Remove(dstPath2); err != nil {
		t.Fatal(err)
	}
	if ret := callDrive("POST", "/api/v1/admin/jobs/"+jobID+"/retry", superCookie, strings.NewReader("{}"), jsonHdr); ret.Code != 200 {
		t.Fatalf("retry before rename EACCES check: %d %s", ret.Code, ret.Body.String())
	}
	permLinkCalls := 0
	renameJobNoReplaceFn = func(pid, oldBase, newBase string) error {
		return syscall.EACCES
	}
	linkJobBlobFn = func(oldRel, newRel string) error {
		permLinkCalls++
		return savedLinkBlob(oldRel, newRel)
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	renameJobNoReplaceFn, linkJobBlobFn = savedRenameNoReplace, savedLinkBlob

	if permLinkCalls != 0 {
		t.Fatalf("non-unsupported rename error must not fall back to bulk.Link, got %d calls", permLinkCalls)
	}
	if jPerm := findJob(); jPerm.s("status") != "failed" || jPerm.n("done") != 1 || jPerm.n("trackedObjects") != 1 {
		t.Fatalf("rename EACCES must fail job cleanly without committing blob2: %v", jPerm)
	}
	if p := d.one("select pool from blobs where id=$1", blob2).s("pool"); p != srcPool || !d.verifyBlob(srcPool, blob2, hash2, int64(len(payload2))) {
		t.Fatalf("source blob2 must stay intact on srcPool after rename EACCES, pool=%s", p)
	}
	assertDstCleanAndSingleLink("after rename EACCES failure", blob1)

	if ret := callDrive("POST", "/api/v1/admin/jobs/"+jobID+"/retry", superCookie, strings.NewReader("{}"), jsonHdr); ret.Code != 200 {
		t.Fatalf("retry before EOPNOTSUPP fallback tmp-unlink failure check: %d %s", ret.Code, ret.Body.String())
	}
	fallbackLinkCalls := 0
	renameJobNoReplaceFn = func(pid, oldBase, newBase string) error {
		return syscall.EOPNOTSUPP
	}
	linkJobBlobFn = func(oldRel, newRel string) error {
		fallbackLinkCalls++
		return savedLinkBlob(oldRel, newRel)
	}
	removeJobTmpFn = func(rel string) error {
		return errors.New("simulated temp hardlink unlink failure")
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	renameJobNoReplaceFn, linkJobBlobFn, removeJobTmpFn = savedRenameNoReplace, savedLinkBlob, savedRemoveTmp

	if fallbackLinkCalls != 1 {
		t.Fatalf("expected EOPNOTSUPP to engage hard-link compatibility fallback once, got %d", fallbackLinkCalls)
	}
	if jRmFail := findJob(); jRmFail.s("status") != "failed" || jRmFail.n("done") != 1 || jRmFail.n("trackedObjects") != 1 {
		t.Fatalf("fallback temp hardlink unlink failure must fail job without committing blob2: %v", jRmFail)
	}
	if p := d.one("select pool from blobs where id=$1", blob2).s("pool"); p != srcPool || !d.verifyBlob(srcPool, blob2, hash2, int64(len(payload2))) {
		t.Fatalf("source blob2 must stay intact on srcPool after fallback temp unlink failure, pool=%s", p)
	}
	assertDstCleanAndSingleLink("after fallback tmp-unlink failure rollback", blob1)

	if ret := callDrive("POST", "/api/v1/admin/jobs/"+jobID+"/retry", superCookie, strings.NewReader("{}"), jsonHdr); ret.Code != 200 {
		t.Fatalf("final retry: %d %s", ret.Code, ret.Body.String())
	}
	var finalOps []string
	finalLinkCalls, finalRemoveCalls := 0, 0
	renameJobNoReplaceFn = func(pid, oldBase, newBase string) error {
		finalOps = append(finalOps, "rename_noreplace")
		return savedRenameNoReplace(pid, oldBase, newBase)
	}
	linkJobBlobFn = func(oldRel, newRel string) error {
		finalLinkCalls++
		return savedLinkBlob(oldRel, newRel)
	}
	removeJobTmpFn = func(rel string) error {
		finalRemoveCalls++
		return savedRemoveTmp(rel)
	}
	syncJobPoolFn = func(pid string) {
		if pid == dstPool {
			finalOps = append(finalOps, "sync")
		}
		savedSyncPool(pid)
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	renameJobNoReplaceFn, linkJobBlobFn, removeJobTmpFn, syncJobPoolFn = savedRenameNoReplace, savedLinkBlob, savedRemoveTmp, savedSyncPool
	d.rows("begin")
	d.runJob()
	d.rows("commit")

	if len(finalOps) != 2 || finalOps[0] != "rename_noreplace" || finalOps[1] != "sync" {
		t.Fatalf("expected final atomic publish order [rename_noreplace sync], got %v", finalOps)
	}
	if finalLinkCalls != 0 || finalRemoveCalls != 0 {
		t.Fatalf("final atomic publish must not use hard-link window: linkCalls=%d removeCalls=%d", finalLinkCalls, finalRemoveCalls)
	}
	assertDstCleanAndSingleLink("after final migration completion", blob1, blob2)

	if jDone := findJob(); jDone.s("status") != "done" || jDone.n("done") != 2 || jDone.n("trackedObjects") != 2 || jDone.n("remaining") != 0 {
		t.Fatalf("expected completed migration without double-counting: %v", jDone)
	}
	if dstUsed := d.one(poolSQL+" where id=$1", dstPool).n("used"); dstUsed != 4096 {
		t.Fatalf("expected exact 4096 billed on dstPool, got %d", dstUsed)
	}
	if sp := decodeJSON(t, callDrive("GET", "/api/v1/space", userCookie, nil, nil)); sp.n("used") != 4096 {
		t.Fatalf("expected exact 4096 user quota used, got %v", sp)
	}
	if dl1 := callDrive("GET", "/api/v1/files/"+file1+"/download", userCookie, nil, nil); dl1.Code != 200 || !bytes.Equal(dl1.Body.Bytes(), payload1) {
		t.Fatalf("file1 download mismatch after retry: code=%d", dl1.Code)
	}
	if dl2 := callDrive("GET", "/api/v1/files/"+file2+"/download", userCookie, nil, nil); dl2.Code != 200 || !bytes.Equal(dl2.Body.Bytes(), payload2) {
		t.Fatalf("file2 download mismatch after retry: code=%d", dl2.Code)
	}
	if !d.verifyBlob(dstPool, blob1, hash1, int64(len(payload1))) || !d.verifyBlob(dstPool, blob2, hash2, int64(len(payload2))) {
		t.Fatal("migrated blobs failed verifyBlob on dstPool")
	}
}

func TestLocalMigrateBackWithinRetentionProtectsPrimaryAndAccounting(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "mbk-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "mbk-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkLocal := func(name string, budget int64) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/admin/pools", superCookie,
			strings.NewReader(fmt.Sprintf(`{"name":%q,"driver":"local","budget":%d,"weight":1}`, name, budget)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("create local pool %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	// Pool A has an exact 4096-byte budget matching the two 2048-byte files so migrate-back
	// also verifies A's own 7-day replicas are never double-counted against A's budget.
	poolA := mkLocal("Migrate Back A", 4096)
	poolB := mkLocal("Migrate Back B", 8192)

	pinUser := func(pid string) {
		t.Helper()
		if rec := callDrive("PATCH", "/api/v1/admin/users/mbk-u", superCookie,
			strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, pid)), jsonHdr); rec.Code != 200 {
			t.Fatalf("pin user to %q: %d %s", pid, rec.Code, rec.Body.String())
		}
	}
	setPoolStatus := func(pid, status string) {
		t.Helper()
		if rec := callDrive("PATCH", "/api/v1/admin/pools/"+pid, superCookie,
			strings.NewReader(fmt.Sprintf(`{"status":%q}`, status)), jsonHdr); rec.Code != 200 {
			t.Fatalf("set pool %s status=%s: %d %s", pid, status, rec.Code, rec.Body.String())
		}
	}
	upload := func(fname string, payload []byte) (string, string, string) {
		t.Helper()
		body, ct := multipartBody(t, "", fname, payload)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 {
			t.Fatalf("upload %s: %d %s", fname, up.Code, up.Body.String())
		}
		fid := decodeJSON(t, up).s("id")
		row := d.one("select blob,hash from tree where id=$1", fid)
		return fid, row.s("blob"), row.s("hash")
	}
	runAllQueued := func(maxTicks int) {
		t.Helper()
		for range maxTicks {
			if d.one("select id from jobs where status='queued' and kind in ('migrate','replicate') limit 1") == nil {
				return
			}
			d.rows("begin")
			d.runJob()
			d.rows("commit")
		}
		t.Fatal("queued migration job did not finish within tick budget")
	}

	// 1. Upload two 2048 B files onto Pool A (packed) and order by blob ID so runJob processes blob1 first.
	pinUser(poolA)
	payload1 := bytes.Repeat([]byte("P1"), 1024)
	payload2 := bytes.Repeat([]byte("P2"), 1024)
	file1, blob1, hash1 := upload("back1.bin", payload1)
	file2, blob2, hash2 := upload("back2.bin", payload2)
	pinUser("")
	if blob2 < blob1 {
		file1, file2 = file2, file1
		blob1, blob2 = blob2, blob1
		hash1, hash2 = hash2, hash1
		payload1, payload2 = payload2, payload1
	}

	d.rows("begin")
	d.cleanStaging()
	d.rows("commit")

	if d.one("select blob from pack_entries where pool=$1 and blob=$2", poolA, blob1) == nil ||
		d.one("select blob from pack_entries where pool=$1 and blob=$2", poolA, blob2) == nil {
		t.Fatal("expected both small files packed on Pool A before A->B migration")
	}
	if aUsed := d.one(poolSQL+" where id=$1", poolA).n("used"); aUsed != 4096 {
		t.Fatalf("initial Pool A used=%d, want 4096", aUsed)
	}

	// 2. Migrate A -> B: B becomes primary (4096 B), A retains 7-day timed replicas (4096 B, at budget), user space stays 4096 B.
	setPoolStatus(poolA, "readonly")
	migAB := callDrive("POST", "/api/v1/admin/pools/"+poolA+"/migrate", superCookie,
		strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, poolB)), jsonHdr)
	if migAB.Code != 200 {
		t.Fatalf("queue A->B migrate: %d %s", migAB.Code, migAB.Body.String())
	}
	jobAB := decodeJSON(t, migAB).s("id")
	runAllQueued(5)

	if st := d.one("select status,done from jobs where id=$1", jobAB); st.s("status") != "done" || st.n("done") != 2 {
		t.Fatalf("expected A->B done=2, got %v", st)
	}
	if n := d.one("select count(*) n from blobs where pool=$1 and id in ($2,$3)", poolB, blob1, blob2).n("n"); n != 2 {
		t.Fatalf("expected both blobs primary on Pool B after A->B, got %d", n)
	}
	if n := d.one("select count(*) n from replicas where pool=$1 and blob in ($2,$3) and keep_until>now()", poolA, blob1, blob2).n("n"); n != 2 {
		t.Fatalf("expected 2 active 7-day replicas on Pool A after A->B, got %d", n)
	}
	if aUsed, bUsed := d.one(poolSQL+" where id=$1", poolA).n("used"), d.one(poolSQL+" where id=$1", poolB).n("used"); aUsed != 4096 || bUsed != 4096 {
		t.Fatalf("after A->B expected A.used=4096 B.used=4096, got A=%d B=%d", aUsed, bUsed)
	}
	if sp := decodeJSON(t, callDrive("GET", "/api/v1/space", userCookie, nil, nil)); sp.n("used") != 4096 {
		t.Fatalf("user space must stay 4096 after A->B, got %v", sp)
	}

	// 3. Capacity guard check before migrate-back: restore A active; while B has an extra blob NOT replicated on A,
	//    migrating B -> full-budget A MUST still reject 507 capacity.
	setPoolStatus(poolA, "active")
	pinUser(poolB)
	extraFile, _, _ := upload("extra-only-on-b.bin", bytes.Repeat([]byte("E"), 512))
	pinUser("")
	if over := callDrive("POST", "/api/v1/admin/pools/"+poolB+"/migrate", superCookie,
		strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, poolA)), jsonHdr); over.Code != 507 {
		t.Fatalf("expected 507 migrating B->A when B has extra un-replicated blob exceeding A budget, got %d %s", over.Code, over.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/files/"+extraFile, userCookie, nil, nil); r.Code != 204 {
		t.Fatalf("trash extra file: %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/files/"+extraFile+"/purge", userCookie, nil, nil); r.Code != 204 {
		t.Fatalf("purge extra file: %d", r.Code)
	}
	d.rows("begin")
	d.cleanStaging()
	d.rows("delete from blobs b where not exists(select from versions where blob=b.id) and not exists(select from replicas where blob=b.id)")
	d.rows("commit")
	d.collectGarbage()

	// 4. Within 7-day retention window, migrate BACK B -> A:
	//    - Seed a stale deferred garbage(A, blob1) row to verify migrate-back clears stale garbage for restored primary.
	//    - Corrupt ONLY blob2's payload slice inside A's pack to verify repair deletes stale pack_entries(A, blob2) so reads succeed.
	d.rows("insert into garbage(pool,object,eligible) values($1,$2,now()+interval '14 days') on conflict do nothing", poolA, blob1)
	pe2 := d.one("select pack,start_pos from pack_entries where pool=$1 and blob=$2", poolA, blob2)
	if pe2 == nil {
		t.Fatal("expected pack_entries row for blob2 on Pool A")
	}
	packPathA := filepath.Join(bulkRoot, poolA, "packs", pe2.s("pack"))
	pf, err := os.OpenFile(packPathA, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open Pool A pack to corrupt blob2 slice: %v", err)
	}
	if _, err := pf.WriteAt([]byte{0xff}, pe2.n("start_pos")+packHeaderSize); err != nil {
		pf.Close()
		t.Fatalf("corrupt blob2 payload byte in pack: %v", err)
	}
	if err := pf.Close(); err != nil {
		t.Fatalf("close pack: %v", err)
	}

	setPoolStatus(poolB, "readonly")
	migBA := callDrive("POST", "/api/v1/admin/pools/"+poolB+"/migrate", superCookie,
		strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, poolA)), jsonHdr)
	if migBA.Code != 200 {
		t.Fatalf("migrate-back B->A within 7d retention must succeed without double-counting A budget, got %d %s", migBA.Code, migBA.Body.String())
	}
	jobBA := decodeJSON(t, migBA).s("id")

	// Tick 1: intact packed blob1 reuses Pool A's pack entry in-place at full budget=4096 (0 new deadBytes, stale garbage cleared).
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	if st := d.one("select status,done from jobs where id=$1", jobBA); st.s("status") != "queued" || st.n("done") != 1 {
		t.Fatalf("intact blob1 migrate-back at full budget expected queued done=1, got %v", st)
	}
	if aSt := d.one(poolSQL+" where id=$1", poolA); aSt.n("used") != 4096 || aSt.n("deadBytes") != 0 {
		t.Fatalf("intact blob1 reuse must keep Pool A used=4096 deadBytes=0, got %v", aSt)
	}

	// Tick 2: corrupt packed blob2 requires writing loose A/blob2 and retiring pack_entries(A, blob2),
	// adding 2048+64=2112 B of unreclaimable deadBytes (blob1 still lives in the same pack).
	// At budget=4096 (rawBudget=0 < 2112), runJob MUST fail without exceeding budget and keep blob2 intact on Pool B.
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	if st := d.one("select status,done,error from jobs where id=$1", jobBA); st.s("status") != "failed" || st.n("done") != 1 || st.s("error") == "" {
		t.Fatalf("corrupt packed replica repair exceeding budget via new deadBytes must fail cleanly: %v", st)
	}
	if p := d.one("select pool from blobs where id=$1", blob2).s("pool"); p != poolB || !d.verifyBlob(poolB, blob2, hash2, int64(len(payload2))) {
		t.Fatalf("blob2 must stay intact on Pool B when repair deadBytes exceed budget, pool=%s", p)
	}
	if aSt := d.one(poolSQL+" where id=$1", poolA); aSt.n("used") != 4096 || aSt.n("deadBytes") != 0 {
		t.Fatalf("failed repair must keep Pool A strictly within budget (used=4096 deadBytes=0), got %v", aSt)
	}

	// Raise Pool A budget by EXACTLY the net new deadBytes (2048+64=2112 -> budget=6208, strictly < 4096+2048+2112),
	// proving blob2's already-counted 2048 B is NOT double-counted while new deadBytes ARE enforced.
	exactRepairBudget := int64(4096 + 2048 + packHeaderSize)
	if rec := callDrive("PATCH", "/api/v1/admin/pools/"+poolA, superCookie,
		strings.NewReader(fmt.Sprintf(`{"budget":%d}`, exactRepairBudget)), jsonHdr); rec.Code != 200 {
		t.Fatalf("raise Pool A budget to exact repair budget: %d %s", rec.Code, rec.Body.String())
	}
	if ret := callDrive("POST", "/api/v1/admin/jobs/"+jobBA+"/retry", superCookie, strings.NewReader("{}"), jsonHdr); ret.Code != 200 {
		t.Fatalf("retry B->A after raising budget for deadBytes: %d %s", ret.Code, ret.Body.String())
	}
	runAllQueued(4)

	if st := d.one("select status,done from jobs where id=$1", jobBA); st.s("status") != "done" || st.n("done") != 2 {
		t.Fatalf("expected B->A done=2, got %v", st)
	}
	// Primary & replica identity after migrate-back: A is primary (0 replicas, 0 stale garbage), B holds 7-day replicas.
	if n := d.one("select count(*) n from blobs where pool=$1 and id in ($2,$3)", poolA, blob1, blob2).n("n"); n != 2 {
		t.Fatalf("expected both blobs primary on Pool A after migrate-back, got %d", n)
	}
	if n := d.one("select count(*) n from replicas where pool=$1", poolA).n("n"); n != 0 {
		t.Fatalf("expected 0 replicas remaining on Pool A after migrate-back, got %d", n)
	}
	if n := d.one("select count(*) n from garbage where pool=$1", poolA).n("n"); n != 0 {
		t.Fatalf("expected stale garbage cleared on Pool A after migrate-back, got %d", n)
	}
	if n := d.one("select count(*) n from replicas where pool=$1 and blob in ($2,$3) and keep_until>now()", poolB, blob1, blob2).n("n"); n != 2 {
		t.Fatalf("expected 2 active 7-day replicas on Pool B after migrate-back, got %d", n)
	}
	if d.one("select blob from pack_entries where pool=$1 and blob=$2", poolA, blob1) == nil {
		t.Fatal("intact blob1 reused on Pool A must keep its pack_entries row")
	}
	if d.one("select blob from pack_entries where pool=$1 and blob=$2", poolA, blob2) != nil {
		t.Fatal("repaired loose blob2 on Pool A must clear its stale corrupt pack_entries row")
	}
	if aSt, bSt := d.one(poolSQL+" where id=$1", poolA), d.one(poolSQL+" where id=$1", poolB); aSt.n("used") != 4096 || aSt.n("deadBytes") != 2048+packHeaderSize || aSt.n("used")+aSt.n("deadBytes") != exactRepairBudget || bSt.n("used") != 4096 {
		t.Fatalf("after B->A expected A(used=4096 deadBytes=%d total=%d) B(used=4096), got A=%v B=%v", 2048+packHeaderSize, exactRepairBudget, aSt, bSt)
	}
	if sp := decodeJSON(t, callDrive("GET", "/api/v1/space", userCookie, nil, nil)); sp.n("used") != 4096 {
		t.Fatalf("user space must stay 4096 after migrate-back, got %v", sp)
	}

	// 5. Execute expired retention cleanup (both B's expired 7-day replicas AND a simulated eligible stale garbage row on A):
	//    B's expired replicas MUST be reclaimed to 0, while Pool A's restored primary files MUST survive intact and readable.
	d.rows("insert into garbage(pool,object,eligible) values($1,$2,now()-interval '1 second'),($1,$3,now()-interval '1 second') on conflict do nothing", poolA, blob1, blob2)
	setPoolStatus(poolB, "active")
	d.rows("update replicas set keep_until=now()-interval '1 second' where pool=$1", poolB)
	d.rows("begin")
	d.cleanStaging()
	d.expireReplicas()
	d.rows("commit")
	d.collectGarbage()

	if n := d.one("select count(*) n from replicas where blob in ($1,$2)", blob1, blob2).n("n"); n != 0 {
		t.Fatalf("expected all expired replicas cleared after GC, got %d", n)
	}
	if n := d.one("select count(*) n from garbage where object in ($1,$2)", blob1, blob2).n("n"); n != 0 {
		t.Fatalf("expected all garbage cleared after GC, got %d", n)
	}
	if _, err := os.Stat(filepath.Join(bulkRoot, poolB, blob1)); !os.IsNotExist(err) {
		t.Fatalf("expired replica blob1 on Pool B should be removed, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(bulkRoot, poolB, blob2)); !os.IsNotExist(err) {
		t.Fatalf("expired replica blob2 on Pool B should be removed, err=%v", err)
	}
	if n := d.one("select count(*) n from blobs where pool=$1 and id in ($2,$3)", poolA, blob1, blob2).n("n"); n != 2 {
		t.Fatalf("Pool A primary blobs must survive expired retention cleanup, got %d", n)
	}
	if aUsed, bUsed := d.one(poolSQL+" where id=$1", poolA).n("used"), d.one(poolSQL+" where id=$1", poolB).n("used"); aUsed != 4096 || bUsed != 0 {
		t.Fatalf("after expired cleanup expected A.used=4096 B.used=0, got A=%d B=%d", aUsed, bUsed)
	}
	if sp := decodeJSON(t, callDrive("GET", "/api/v1/space", userCookie, nil, nil)); sp.n("used") != 4096 {
		t.Fatalf("user space must remain exact 4096 after expired cleanup, got %v", sp)
	}
	if dl1 := callDrive("GET", "/api/v1/files/"+file1+"/download", userCookie, nil, nil); dl1.Code != 200 || !bytes.Equal(dl1.Body.Bytes(), payload1) {
		t.Fatalf("file1 download failed after migrate-back + expired cleanup: code=%d len=%d", dl1.Code, dl1.Body.Len())
	}
	if dl2 := callDrive("GET", "/api/v1/files/"+file2+"/download", userCookie, nil, nil); dl2.Code != 200 || !bytes.Equal(dl2.Body.Bytes(), payload2) {
		t.Fatalf("file2 download failed after migrate-back + expired cleanup: code=%d len=%d", dl2.Code, dl2.Body.Len())
	}
	if !d.verifyBlob(poolA, blob1, hash1, int64(len(payload1))) || !d.verifyBlob(poolA, blob2, hash2, int64(len(payload2))) {
		t.Fatal("restored primary blobs on Pool A failed verifyBlob after expired cleanup")
	}
}

func TestLocalMigrateBackQueueDriftExpiryAndReadonly(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "mbd-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "mbd-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkLocal := func(name string, budget int64) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/admin/pools", superCookie,
			strings.NewReader(fmt.Sprintf(`{"name":%q,"driver":"local","budget":%d,"weight":1}`, name, budget)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("create local pool %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	poolA := mkLocal("Drift Back A", 4096)
	poolB := mkLocal("Drift Back B", 8192)

	patchPool := func(pid, body string) {
		t.Helper()
		if rec := callDrive("PATCH", "/api/v1/admin/pools/"+pid, superCookie, strings.NewReader(body), jsonHdr); rec.Code != 200 {
			t.Fatalf("patch pool %s (%s): %d %s", pid, body, rec.Code, rec.Body.String())
		}
	}
	pinUser := func(pid string) {
		t.Helper()
		if rec := callDrive("PATCH", "/api/v1/admin/users/mbd-u", superCookie,
			strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, pid)), jsonHdr); rec.Code != 200 {
			t.Fatalf("pin user to %q: %d %s", pid, rec.Code, rec.Body.String())
		}
	}
	upload := func(fname string, payload []byte) (string, string, string) {
		t.Helper()
		body, ct := multipartBody(t, "", fname, payload)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 {
			t.Fatalf("upload %s: %d %s", fname, up.Code, up.Body.String())
		}
		fid := decodeJSON(t, up).s("id")
		row := d.one("select blob,hash from tree where id=$1", fid)
		return fid, row.s("blob"), row.s("hash")
	}
	runOneTick := func() {
		d.rows("begin")
		d.runJob()
		d.rows("commit")
	}
	retryJob := func(jid string) {
		t.Helper()
		if rec := callDrive("POST", "/api/v1/admin/jobs/"+jid+"/retry", superCookie, strings.NewReader("{}"), jsonHdr); rec.Code != 200 {
			t.Fatalf("retry job %s: %d %s", jid, rec.Code, rec.Body.String())
		}
	}

	// Upload two 2048 B files onto Pool A (packed) and order by blob ID so runJob processes blob1 first.
	pinUser(poolA)
	payload1 := bytes.Repeat([]byte("D1"), 1024)
	payload2 := bytes.Repeat([]byte("D2"), 1024)
	file1, blob1, hash1 := upload("d1.bin", payload1)
	file2, blob2, hash2 := upload("d2.bin", payload2)
	pinUser("")
	if blob2 < blob1 {
		file1, file2 = file2, file1
		blob1, blob2 = blob2, blob1
		hash1, hash2 = hash2, hash1
		payload1, payload2 = payload2, payload1
	}
	d.rows("begin")
	d.cleanStaging()
	d.rows("commit")

	// Migrate A -> B: A now holds 7-day replicas filling A's 4096 B budget (canWrite=false).
	patchPool(poolA, `{"status":"readonly"}`)
	migAB := callDrive("POST", "/api/v1/admin/pools/"+poolA+"/migrate", superCookie,
		strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, poolB)), jsonHdr)
	if migAB.Code != 200 {
		t.Fatalf("queue A->B: %d %s", migAB.Code, migAB.Body.String())
	}
	for range 3 {
		runOneTick()
	}

	// Queue migrate-back B -> A (admitted via canReuseAll while A's 7-day replicas exist at budget=4096).
	patchPool(poolA, `{"status":"active"}`)
	patchPool(poolB, `{"status":"readonly"}`)
	migBA := callDrive("POST", "/api/v1/admin/pools/"+poolB+"/migrate", superCookie,
		strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, poolA)), jsonHdr)
	if migBA.Code != 200 {
		t.Fatalf("queue migrate-back B->A: %d %s", migBA.Code, migBA.Body.String())
	}
	jobBA := decodeJSON(t, migBA).s("id")

	// 1. Target A switches to readonly BEFORE execution: runJob must fail cleanly and preserve source on B.
	patchPool(poolA, `{"status":"readonly"}`)
	runOneTick()
	if st := d.one("select status,done,error from jobs where id=$1", jobBA); st.s("status") != "failed" || st.n("done") != 0 || st.s("error") == "" {
		t.Fatalf("readonly target drift must fail queued migrate-back cleanly: %v", st)
	}
	if n := d.one("select count(*) n from blobs where pool=$1 and id in ($2,$3)", poolB, blob1, blob2).n("n"); n != 2 {
		t.Fatalf("readonly target drift must keep both sources on Pool B, got %d", n)
	}

	// 2. Replicas on A expire before execution (worker expireReplicas runs before runJob, pack_entries still present):
	//    (a) If A's live budget is insufficient (< 2048 B), runJob MUST fail without exceeding budget.
	patchPool(poolA, `{"status":"active","budget":1024}`)
	d.rows("update replicas set keep_until=now()-interval '1 second' where pool=$1", poolA)
	d.rows("begin")
	d.expireReplicas()
	d.rows("commit")
	retryJob(jobBA)
	runOneTick()

	if st := d.one("select status,done,error from jobs where id=$1", jobBA); st.s("status") != "failed" || st.n("done") != 0 || st.s("error") == "" {
		t.Fatalf("expired replica with insufficient live budget must fail cleanly: %v", st)
	}
	if aSt := d.one(poolSQL+" where id=$1", poolA); aSt.n("used") != 0 || aSt.n("deadBytes") != 0 {
		t.Fatalf("rejected over-budget step must not bill or create deadBytes on Pool A: %v", aSt)
	}
	if n := d.one("select count(*) n from blobs where pool=$1 and id in ($2,$3)", poolB, blob1, blob2).n("n"); n != 2 {
		t.Fatalf("insufficient budget failure must preserve both sources on Pool B, got %d", n)
	}

	//    (b) With exact 4096 B live budget, blob1's intact pack_entries(A, blob1) is verified & reused in-place
	//        with deadBytes=0 (no over-budget!) and stale garbage(A, blob1) cleared.
	patchPool(poolA, `{"budget":4096}`)
	retryJob(jobBA)
	runOneTick()

	if st := d.one("select status,done from jobs where id=$1", jobBA); st.s("status") != "queued" || st.n("done") != 1 {
		t.Fatalf("expected blob1 in-place pack reuse to advance done=1, got %v", st)
	}
	if aSt := d.one(poolSQL+" where id=$1", poolA); aSt.n("used") != 2048 || aSt.n("deadBytes") != 0 {
		t.Fatalf("reusing expired-but-uncollected intact pack entry must keep used=2048 deadBytes=0 (within 4096 budget): %v", aSt)
	}
	if d.one("select object from garbage where pool=$1 and object=$2", poolA, blob1) != nil {
		t.Fatal("stale garbage(A, blob1) must be cleared after reuse")
	}

	//    (c) Collect garbage for blob2 (removes pack_entries(A, blob2) -> adds 2112 B deadBytes in shared pack):
	//        at budget=4096, 2048+2112+2048 > 4096 -> runJob MUST fail without exceeding budget and keep blob2 on B.
	d.collectGarbage()
	if d.one("select blob from pack_entries where pool=$1 and blob=$2", poolA, blob2) != nil {
		t.Fatal("expected GC to remove expired pack_entries(A, blob2)")
	}
	runOneTick()

	if st := d.one("select status,done,error from jobs where id=$1", jobBA); st.s("status") != "failed" || st.n("done") != 1 || st.s("error") == "" {
		t.Fatalf("expired & GC'd blob2 exceeding live budget (used+deadBytes) must fail cleanly: %v", st)
	}
	if p := d.one("select pool from blobs where id=$1", blob2).s("pool"); p != poolB || !d.verifyBlob(poolB, blob2, hash2, int64(len(payload2))) {
		t.Fatalf("blob2 must remain intact on Pool B after capacity rejection, pool=%s", p)
	}

	//    (d) Expand Pool A budget to 8192 and retry: runJob re-copies GC'd blob2 from B to A and finishes done=2.
	patchPool(poolA, `{"budget":8192}`)
	retryJob(jobBA)
	runOneTick()
	runOneTick()

	if st := d.one("select status,done from jobs where id=$1", jobBA); st.s("status") != "done" || st.n("done") != 2 {
		t.Fatalf("expected retry after expanding budget to re-copy blob2 and finish done=2, got %v", st)
	}
	if aSt := d.one(poolSQL+" where id=$1", poolA); aSt.n("used") != 4096 || aSt.n("used")+aSt.n("deadBytes") > 8192 {
		t.Fatalf("expected Pool A used=4096 and used+deadBytes<=8192 after re-copy, got %v", aSt)
	}
	if dl1 := callDrive("GET", "/api/v1/files/"+file1+"/download", userCookie, nil, nil); dl1.Code != 200 || !bytes.Equal(dl1.Body.Bytes(), payload1) {
		t.Fatalf("file1 download mismatch after queue-drift recovery: code=%d", dl1.Code)
	}
	if dl2 := callDrive("GET", "/api/v1/files/"+file2+"/download", userCookie, nil, nil); dl2.Code != 200 || !bytes.Equal(dl2.Body.Bytes(), payload2) {
		t.Fatalf("file2 download mismatch after queue-drift re-copy: code=%d", dl2.Code)
	}
	if !d.verifyBlob(poolA, blob1, hash1, int64(len(payload1))) || !d.verifyBlob(poolA, blob2, hash2, int64(len(payload2))) {
		t.Fatal("Pool A blobs failed verifyBlob after queue-drift recovery")
	}
}
