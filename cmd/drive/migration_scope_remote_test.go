// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestScopedRemoteMigrationReceipt(t *testing.T) {
	testRemoteMigrationReceipt(t, false)
}

func TestWholeRemoteMigrationReceipt(t *testing.T) {
	testRemoteMigrationReceipt(t, true)
}

func testRemoteMigrationReceipt(t *testing.T, whole bool) {
	t.Helper()
	_, d := setupSharedDriveFixture(t)
	const src, dst, owner = "scope-src", "scope-remote", "scope-owner"
	admin := seedUserSession(d, "scope-admin", "superadmin", 64<<20)
	user := seedUserSession(d, owner, "user", 64<<20)
	prevProfiles, prevExec := profiles, remoteExec
	t.Cleanup(func() { profiles, remoteExec = prevProfiles, prevExec })
	p := profile{Driver: "s3", URL: "https://127.0.0.1:8495/synthetic", Region: "test", Approved: true}
	profiles = map[string]profile{"scope": p}
	d.addPool(src, src, 1<<20, 1)
	d.addPool(dst, dst, 1<<20, 1)
	d.rows("update pools set driver='s3',profile='scope',endpoint_id=$1 where id=$2", p.identity(), dst)
	marker := d.one("select marker from pools where id=$1", dst).s("marker")
	seed := func(pool, obj, body string) {
		d.rows("insert into blobs values($1,$2,$3,$4)", obj, pool, len(body), digest(body))
		d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$1,'file',$2)", obj, owner)
		d.rows("insert into versions(id,file,blob,author) values($1,$1,$1,$2)", obj, owner)
		must(bulk.WriteFile(pool+"/"+obj, []byte(body), 0600))
	}
	seed(src, "move", "data")
	otherPool := src
	remaining := int64(1)
	if whole {
		otherPool = "default"
		remaining = 2
	}
	seed(otherPool, "other", "x")
	d.rows("insert into replicas(blob,pool) values('other',$1)", dst)
	d.rows("update transfers set status='failed' where pool=$1 and object='other'", dst)
	other := d.one("select remote_name from transfers where pool=$1 and object='other'", dst).s("remote_name")
	var stored []byte
	var readbacks int
	reject := true
	remoteExec = func(got profile, op, name string, file *os.File, out io.Writer) (string, int) {
		if got != p || name == other {
			t.Fatal("unrelated destination or transfer")
		}
		if op == "GET" && name == "drive-"+dst {
			_, _ = io.WriteString(out, marker)
		} else if op == "PUT" {
			if reject {
				return "501", 22
			}
			var err error
			stored, err = io.ReadAll(file)
			must(err)
		} else if op == "GET" {
			if stored == nil {
				return "404", 22
			}
			readbacks++
			_, _ = out.Write(stored)
		} else {
			t.Fatalf("unexpected operation %s", op)
		}
		return "200", 0
	}
	request := M{"selection": M{"targetId": dst, "kind": "larger", "value": "1"}}
	if whole {
		request = M{"targetId": dst}
	}
	rec := callDrive("POST", "/api/v1/admin/pools/"+src+"/migrate", admin,
		strings.NewReader(jsonStr(request)), map[string]string{"Content-Type": "application/json"})
	if rec.Code != 200 {
		t.Fatalf("queue: HTTP %d", rec.Code)
	}
	job := decodeJSON(t, rec).s("id")
	if !whole {
		seed(src, "late", "late") // Eligible by size but absent from the original manifest.
	}
	step := func() M {
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915277)")
		d.runJob()
		d.rows("commit")
		return d.enrichJob(d.one("select * from jobs where id=$1", job))
	}
	checkSource := func() {
		t.Helper()
		if d.one("select pool from blobs where id='move'").s("pool") != src || !d.verifyBlob(src, "move", digest("data"), 4) ||
			d.one("select object from migration_pending where job=$1", job).s("object") != "move" ||
			d.one("select object from job_objects where job=$1", job) != nil ||
			d.one(poolSQL+" where id=$1", dst).n("used") != 5 || d.user(owner).n("used") != 9 {
			t.Fatal("unconfirmed transfer changed source, manifest or accounting")
		}
	}
	var keepUntil string
	if whole {
		// The third pool's timed replica keeps the purged source row alive.
		seed(src, "a-gone", "gone")
		must(bulk.WriteFile("default/a-gone", []byte("gone"), 0600))
		keepUntil = d.one(`insert into replicas(blob,pool,keep_until) values('a-gone','default',now()+interval '7 days')
			returning keep_until`).s("keep_until")
		if j := step(); j.n("remotePending") != 1 || d.one("select object from migration_pending where job=$1", job).s("object") != "a-gone" {
			t.Fatalf("expected a pending transfer before deletion: %v", j)
		}
		if r := callDrive("DELETE", "/api/v1/files/a-gone", user, nil, nil); r.Code != 204 {
			t.Fatalf("trash: HTTP %d", r.Code)
		}
		if j := step(); j.s("status") != "queued" || j.n("remaining") != 2 || j.n("remotePending") != 1 ||
			d.one("select object from migration_pending where job=$1", job).s("object") != "a-gone" {
			t.Fatalf("trashed version lost its wait: %v", j)
		}
		if r := callDrive("DELETE", "/api/v1/files/a-gone/purge", user, nil, nil); r.Code != 204 {
			t.Fatalf("purge: HTTP %d", r.Code)
		}
		// Let maintenance and GC finish before the next migration tick.
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915277)")
		d.runStorageMaintenance()
		d.rows("commit")
		d.collectPoolGarbage(dst)
		if d.one("select pool from blobs where id='a-gone'").s("pool") != src ||
			d.one("select object from migration_pending where job=$1", job).s("object") != "a-gone" ||
			d.one("select blob from replicas where pool=$1 and blob='a-gone'", dst) != nil ||
			d.one("select object from transfers where pool=$1 and object='a-gone'", dst) != nil {
			t.Fatal("expected a retained source with no target replica or transfer")
		}
	}
	// The destination still has a timed replica from an earlier migration.
	must(bulk.WriteFile(dst+"/move", []byte("data"), 0600))
	d.rows("insert into replicas(blob,pool,keep_until) values('move',$1,now()+interval '7 days')", dst)
	step()
	if whole {
		// A lower ID must not replace the in-flight object. The live scan picks it up later.
		seed(src, "late", "late")
	}
	if j := step(); j.has("migrationScope") == whole || j.s("status") != "queued" || j.n("done") != 0 ||
		j.n("remaining") != remaining || j.n("remotePending") != 1 {
		t.Fatalf("staging counted as completed migration: %v", j)
	}
	checkSource()

	// Advance just this expiry. The job runs before GC, as in the worker.
	oldKey := d.one("select remote_name from transfers where pool=$1 and object='move'", dst).s("remote_name")
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	d.rows("update replicas set keep_until=now() where pool=$1 and blob='move'", dst)
	d.expireReplicas()
	d.runJob()
	d.rows("commit")
	if d.one("select status from jobs where id=$1", job).s("status") != "queued" ||
		d.one("select blob from replicas where pool=$1 and blob='move'", dst) != nil ||
		d.one("select remote_name from transfers where pool=$1 and object='move'", dst).s("remote_name") != oldKey {
		t.Fatal("migration did not wait for the expiring transfer to be collected")
	}
	d.collectPoolGarbage(dst)

	// The same absence without evidence must still stop. Roll back this fault.
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	require(d.one("delete from migration_expiries where job=$1 and object='move' and collected returning job", job))
	d.runJob()
	blocked := d.one("select status,error,done from jobs where id=$1", job)
	d.rows("rollback")
	if blocked.s("status") != "failed" || blocked.s("error") != remoteMigrationMissing || blocked.n("done") != 0 {
		t.Fatalf("unexplained disappearance accepted: %v", blocked)
	}
	if j := step(); j.s("status") != "queued" || j.n("done") != 0 || j.n("remotePending") != 1 ||
		d.one("select object from transfers where pool=$1 and object='move' and remote_name<>$2", dst, oldKey) == nil ||
		d.one("select object from migration_expiries where job=$1", job) != nil {
		t.Fatalf("expiry did not produce exactly one replacement: %v", j)
	}
	checkSource()

	push := func(obj string) {
		d.rows("update transfers set retry_at=now() where pool=$1 and object=$2", dst, obj)
		d.rows("begin")
		release := d.push()
		d.rows("commit")
		if release != nil {
			release()
		}
	}
	for range 3 {
		push("move")
	}
	if j := step(); j.s("status") != "failed" || j.n("remoteFailed") != 1 || j.n("done") != 0 {
		t.Fatalf("failed transfer lost attribution: %v", j)
	}
	checkSource()
	if r := callDrive("POST", "/api/v1/admin/jobs/"+job+"/retry", admin, nil, nil); r.Code != 200 {
		t.Fatalf("retry: HTTP %d", r.Code)
	}
	reject = false
	push("move")
	checkSource()
	step()
	j := step()
	if string(stored) != "data" || readbacks != 1 {
		t.Fatal("first object not verified exactly once")
	}
	latePool, used := src, int64(5)
	if whole {
		if j.s("status") != "queued" || j.n("done") != 1 || j.n("remaining") != 1 || j.n("remotePending") != 1 {
			t.Fatalf("whole-pool job lost its live scan: %v", j)
		}
		push("late")
		step()
		j = step()
		if string(stored) != "late" || readbacks != 2 {
			t.Fatal("new source object not verified exactly once")
		}
		latePool, used = dst, 9
	}
	if j.s("status") != "done" || j.n("done") != remaining || j.n("trackedObjects") != remaining ||
		d.one("select object from migration_pending where job=$1", job) != nil ||
		d.one("select pool from blobs where id='move'").s("pool") != dst ||
		d.one("select pool from blobs where id='other'").s("pool") != otherPool ||
		d.one("select pool from blobs where id='late'").s("pool") != latePool ||
		d.one("select object from transfers where pool=$1 and object='other' and status='failed' and remote_name=$2", dst, other) == nil ||
		d.one("select blob from replicas where pool=$1 and blob='move' and keep_until>now()", src) == nil ||
		d.one(poolSQL+" where id=$1", dst).n("used") != used || d.user(owner).n("used") != 9 || d.reservedQuota(owner) != 0 ||
		d.one("select count(*) n from versions").n("n") != 3 {
		t.Fatalf("retry changed scope, receipt or accounting: %v", j)
	}
	if !whole {
		return
	}

	if d.one("select pool from blobs where id='a-gone'").s("pool") != src ||
		d.one("select keep_until from replicas where pool='default' and blob='a-gone'").s("keep_until") != keepUntil ||
		d.one("select id from files where id='a-gone'") != nil ||
		d.one("select object from job_objects where job=$1 and object='a-gone'", job) != nil ||
		d.one("select object from transfers where pool=$1 and object='a-gone'", dst) != nil {
		t.Fatal("purged object was revived, counted or its retention changed")
	}

	// An older untracked job can also wait without a scope. A late receipt
	// after cancellation must never promote its replica.
	seed(src, "cancel", "stay")
	job = "legacy-cancel"
	d.rows("insert into jobs(id,kind,source,target,tracked) values($1,'migrate',$2,$3,false)", job, src, dst)
	if j := step(); j.has("migrationScope") || j.n("remotePending") != 1 || j.n("done") != 0 {
		t.Fatalf("legacy migration did not wait: %v", j)
	}
	if r := callDrive("POST", "/api/v1/admin/jobs/"+job+"/cancel", admin, nil, nil); r.Code != 200 {
		t.Fatalf("cancel: HTTP %d", r.Code)
	}
	push("cancel")
	if j := step(); j.s("status") != "cancelled" || j.n("done") != 0 ||
		d.one("select status from transfers where pool=$1 and object='cancel'", dst).s("status") != "done" ||
		d.one("select pool from blobs where id='cancel'").s("pool") != src || !d.verifyBlob(src, "cancel", digest("stay"), 4) {
		t.Fatalf("late receipt switched a cancelled migration: %v", j)
	}
}
