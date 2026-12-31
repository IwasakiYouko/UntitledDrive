// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
)

func TestLocalMigrateBackRepairFailure(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const a, b, owner = "back-a", "back-b", "back-user"
	super := seedUserSession(d, "back-admin", "superadmin", 64<<20)
	user := seedUserSession(d, owner, "user", 64<<20)
	d.addPool(a, a, 1<<20, 1)
	d.addPool(b, b, 1<<20, 1)

	// Seed the retention window after A -> B. Both originals are on B.
	// A still has both replica records, but only the first file is present.
	data := map[string]string{"back1": "first", "back2": "second payload"}
	total := int64(len(data["back1"]) + len(data["back2"]))
	for obj, body := range data {
		d.rows("insert into blobs values($1,$2,$3,$4)", obj, b, len(body), digest(body))
		d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$1,'file',$2)", obj, owner)
		d.rows("insert into versions(id,file,blob,author) values($1,$1,$1,$2)", obj, owner)
		d.rows("insert into replicas(blob,pool,keep_until) values($1,$2,now()+interval '7 days')", obj, a)
		must(bulk.WriteFile(b+"/"+obj, []byte(body), 0600))
	}
	must(bulk.WriteFile(a+"/back1", []byte(data["back1"]), 0600))
	rec := callDrive("POST", "/api/v1/admin/pools/"+b+"/migrate", super,
		strings.NewReader(jsonStr(M{"targetId": a})), map[string]string{"Content-Type": "application/json"})
	if rec.Code != 200 {
		t.Fatalf("queue B -> A: HTTP %d", rec.Code)
	}
	job := decodeJSON(t, rec).s("id")
	step := func() {
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915277)")
		d.runJob()
		d.rows("commit")
	}
	step()
	if d.one("select pool from blobs where id='back1'").s("pool") != a {
		t.Fatal("first object did not switch back")
	}

	// The missing file is still charged. Shrinking the budget mid-job must block repair before writing.
	setBudget := func(n int64) {
		t.Helper()
		r := callDrive("PATCH", "/api/v1/admin/pools/"+a, super,
			strings.NewReader(jsonStr(M{"budget": n})), map[string]string{"Content-Type": "application/json"})
		if r.Code != 200 {
			t.Fatalf("set repair budget %d: HTTP %d", n, r.Code)
		}
	}
	setBudget(total - 1)
	step()
	blocked := d.one("select status,done,error from jobs where id=$1", job)
	target := d.one(poolSQL+" where id=$1", a)
	if _, err := bulk.Lstat(a + "/back2"); !errors.Is(err, fs.ErrNotExist) ||
		blocked.s("status") != "failed" || blocked.n("done") != 1 || !strings.Contains(blocked.s("error"), "预算") ||
		d.one("select pool from blobs where id='back2'").s("pool") != b || !d.verifyBlob(b, "back2", digest(data["back2"]), int64(len(data["back2"]))) ||
		target.n("used") != total || target.n("reserved") != 0 || target.n("deadBytes") != 0 ||
		d.one(poolSQL+" where id=$1", b).n("used") != total || d.user(owner).n("used") != total || d.reservedQuota(owner) != 0 {
		t.Fatalf("over-budget repair changed content or accounting: job=%v pool=%v stat=%v", blocked, target, err)
	}
	setBudget(total) // Exactly enough: the repair below must reach directory sync without a second charge.
	if r := callDrive("POST", "/api/v1/admin/jobs/"+job+"/retry", super, nil, nil); r.Code != 200 {
		t.Fatalf("retry missing replica: HTTP %d", r.Code)
	}

	// Fail directory sync after the verified repair lands, before switching B -> A.
	savedSync := syncJobPoolFn
	defer func() { syncJobPoolFn = savedSync }()
	landed := false
	syncJobPoolFn = func(pid string) {
		body, err := bulk.ReadFile(a + "/back2")
		landed = pid == a && err == nil && string(body) == data["back2"]
		fail(503, "storage", "simulated repair sync failure")
	}
	step()
	syncJobPoolFn = savedSync
	st := d.one("select status,done,error from jobs where id=$1", job)
	tracked := d.rows("select object from job_objects where job=$1", job)
	if !landed || st.s("status") != "failed" || st.n("done") != 1 || st.s("error") == "" ||
		len(tracked) != 1 || tracked[0].s("object") != "back1" {
		t.Fatalf("repair failure not isolated: landed=%v job=%v", landed, st)
	}
	entries, err := fs.ReadDir(bulk.FS(), a)
	if err != nil || len(entries) != 2 || entries[0].Name() != ".drive" || entries[1].Name() != "back1" {
		t.Fatalf("unexpected migration target entries after rollback: %v (%v)", entries, err)
	}
	for obj, pid := range map[string]string{"back1": a, "back2": b} {
		dl := callDrive("GET", "/api/v1/files/"+obj+"/download", user, nil, nil)
		if d.one("select pool from blobs where id=$1", obj).s("pool") != pid || dl.Code != 200 || dl.Body.String() != data[obj] ||
			!d.verifyBlob(pid, obj, digest(data[obj]), int64(len(data[obj]))) ||
			d.one("select count(*) n from versions where file=$1", obj).n("n") != 1 {
			t.Fatalf("wrong primary, unreadable content or extra version for %s", obj)
		}
		pool := d.one(poolSQL+" where id=$1", pid)
		if pool.n("used") != total || pool.n("reserved") != 0 {
			t.Fatalf("unexpected accounting on %s: %v", pid, pool)
		}
	}
	if d.user(owner).n("used") != total || d.reservedQuota(owner) != 0 {
		t.Fatal("failed repair changed user accounting")
	}
}

func TestLocalWholeMigrationRetryAfterPurge(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const src, dst, owner = "purge-src", "purge-dst", "purge-user"
	admin := seedUserSession(d, "purge-admin", "superadmin", 64<<20)
	user := seedUserSession(d, owner, "user", 64<<20)
	d.addPool(src, src, 1<<20, 1)
	d.addPool(dst, dst, 1<<20, 1)
	for obj, body := range map[string]string{"gone": "old", "live": "keep"} {
		d.rows("insert into blobs values($1,$2,$3,$4)", obj, src, len(body), digest(body))
		d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$1,'file',$2)", obj, owner)
		d.rows("insert into versions(id,file,blob,author) values($1,$1,$1,$2)", obj, owner)
		must(bulk.WriteFile(src+"/"+obj, []byte(body), 0600))
	}
	must(bulk.WriteFile(dst+"/gone", []byte("old"), 0600))
	until := d.one(`insert into replicas(blob,pool,keep_until) values('gone',$1,now()+interval '7 days')
		returning keep_until`, dst).s("keep_until")
	r := callDrive("POST", "/api/v1/admin/pools/"+src+"/migrate", admin,
		strings.NewReader(jsonStr(M{"targetId": dst})), map[string]string{"Content-Type": "application/json"})
	if r.Code != 200 {
		t.Fatalf("queue whole migration: HTTP %d", r.Code)
	}
	job := decodeJSON(t, r).s("id")
	step := func() {
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915277)")
		d.runStorageMaintenance()
		d.runJob()
		d.rows("commit")
	}
	state := func() M { return d.enrichJob(d.one("select * from jobs where id=$1", job)) }
	d.rows("update pools set status='readonly' where id=$1", dst)
	step()
	if j := state(); j.s("status") != "failed" || !strings.Contains(j.s("error"), "只读") || j.n("done") != 0 || j.n("remaining") != 2 {
		t.Fatalf("expected failure before the first switch: %v", j)
	}
	d.rows("update pools set status='active' where id=$1", dst)
	for _, suffix := range []string{"gone", "gone/purge"} {
		if del := callDrive("DELETE", "/api/v1/files/"+suffix, user, nil, nil); del.Code != 204 {
			t.Fatalf("%s: HTTP %d", suffix, del.Code)
		}
	}
	// Purge removed the version, but the timed replica still pins the source row.
	retained := func() bool {
		return d.one("select id from versions where blob='gone'") == nil &&
			d.one("select pool from blobs where id='gone'").s("pool") == src &&
			d.one("select keep_until from replicas where blob='gone' and pool=$1 and keep_until>now()", dst).s("keep_until") == until
	}
	if until == "" || !retained() {
		t.Fatal("expected a retained source without versions before retry")
	}
	r = callDrive("POST", "/api/v1/admin/jobs/"+job+"/retry", admin, nil, nil)
	if r.Code != 200 {
		t.Fatalf("retry: HTTP %d", r.Code)
	}
	if j := decodeJSON(t, r); j.s("id") != job || j.s("status") != "queued" || j.n("done") != 0 || j.n("remaining") != 1 || j.n("remainingBytes") != 4 {
		t.Fatalf("retry counted a retained object without versions: %v", j)
	}
	step()
	step()
	j := state()
	if j.s("status") != "done" || j.n("remaining") != 0 || j.n("remainingBytes") != 0 || j.n("done") != 1 || j.n("trackedObjects") != 1 ||
		d.one("select object from job_objects where job=$1", job).s("object") != "live" ||
		d.one("select pool from blobs where id='live'").s("pool") != dst || !d.verifyBlob(dst, "live", digest("keep"), 4) || !retained() {
		t.Fatalf("retry moved or counted the purged object, or blocked the live one: %v", j)
	}
}
