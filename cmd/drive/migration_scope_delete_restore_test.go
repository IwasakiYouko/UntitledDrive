// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestPoolMigrationScopeConcurrentDeleteAndRestore(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const src, dst = "edit-src", "edit-dst"
	const old, newer, tail = "old", "newer", "later"
	d.addPool(src, src, 1<<20, 1)
	d.addPool(dst, dst, 1<<20, 1)
	admin := seedUserSession(d, "edit-admin", "superadmin", 64<<20)
	type result struct {
		purgedStatus                       int
		current, original, previous, later string
		used, reserved                     int64
	}
	run := func(owner string, migrate bool) result {
		t.Helper()
		cookie := seedUserSession(d, owner, "user", 64<<20)
		gone, doc, later := owner+"-gone", owner+"-doc", owner+"-later"
		for _, file := range []string{gone, doc, later} {
			d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$1,'file',$2)", file, owner)
		}
		seed := func(file, suffix, body string) string {
			obj := owner + suffix
			d.rows("insert into blobs values($1,$2,$3,$4)", obj, src, len(body), digest(body))
			d.rows("insert into versions(id,file,blob,author) values($1,$2,$1,$3)", obj, file, owner)
			must(bulk.WriteFile(src+"/"+obj, []byte(body), 0600))
			return obj
		}
		// The worker takes pending objects in ID order, one per transaction.
		trashVersion := seed(gone, "-a", "trash")
		purgeVersion := seed(gone, "-b", "purge")
		v1 := seed(doc, "-c", old)
		v2 := seed(doc, "-d", newer)
		final := seed(later, "-e", tail)
		var job string
		if migrate {
			body := M{"selection": M{"kind": "user", "value": owner, "targetId": dst}}
			r := callDrive("POST", "/api/v1/admin/pools/"+src+"/migrate", admin,
				strings.NewReader(jsonStr(body)), map[string]string{"Content-Type": "application/json"})
			j := decodeJSON(t, r)
			job = j.s("id")
			if r.Code != 200 || job == "" || j.n("remaining") != 5 {
				t.Fatalf("unexpected migration queue: HTTP %d %v", r.Code, j)
			}
		}
		beginStep := func() {
			d.rows("begin")
			d.rows("select pg_advisory_xact_lock(915277)")
			d.runJob()
		}
		mutate := func(method, path, object string) {
			t.Helper()
			write := func() int { return callDrive(method, "/api/v1/files/"+path, cookie, nil, nil).Code }
			if !migrate {
				if code := write(); code != 204 {
					t.Fatalf("control %s: HTTP %d", path, code)
				}
				return
			}
			// Keep the real migration step uncommitted until this request
			// demonstrably waits on this transaction's advisory lock.
			beginStep()
			if d.one("select from job_objects where job=$1 and object=$2", job, object) == nil {
				d.rows("rollback")
				t.Fatalf("missing migration receipt for %s", object)
			}
			done := make(chan int, 1)
			go func() { done <- write() }()
			ticker := time.NewTicker(5 * time.Millisecond)
			defer ticker.Stop()
			deadline := time.Now().Add(3 * time.Second)
			waiting := false
			for time.Now().Before(deadline) {
				if d.one(`select from pg_catalog.pg_locks where locktype='advisory'
					and classid=0::oid and objid=915277::oid and objsubid=1 and not granted
					and pg_backend_pid()=any(pg_blocking_pids(pid))`) != nil {
					waiting = true
					break
				}
				<-ticker.C
			}
			d.rows("commit")
			select {
			case code := <-done:
				if !waiting || code != 204 {
					t.Fatalf("%s: contention=%t HTTP %d", path, waiting, code)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s still blocked after migration commit", path)
			}
		}
		mutate("DELETE", gone, trashVersion)
		if d.one("select from files where id=$1 and deleted is not null", gone) == nil {
			t.Fatal("deleted file missing from trash")
		}
		mutate("DELETE", gone+"/purge", purgeVersion)
		mutate("POST", doc+"/versions/"+v1+"/restore", v1)
		if migrate {
			for range 3 { // Remaining history, later file, then completion.
				beginStep()
				d.rows("commit")
			}
			j := d.enrichJob(d.one("select * from jobs where id=$1", job))
			if j.s("status") != "done" || j.n("done") != 5 || j.n("trackedObjects") != 5 || j.n("skippedItems") != 0 ||
				d.one("select from job_objects where job=$1 and object=$2", job, final) == nil ||
				d.one("select pool from blobs where id=$1", final).s("pool") != dst {
				t.Fatalf("later object blocked or migration miscounted: %v", j)
			}
		}
		if d.one("select from files where id=$1", gone) != nil || d.one("select from versions where file=$1", gone) != nil {
			t.Fatal("purged file or history reappeared")
		}
		versions := d.rows("select id,blob from versions where file=$1 order by seq", doc)
		if len(versions) != 3 || versions[0].s("id") != v1 || versions[1].s("id") != v2 ||
			versions[2].s("blob") != v1 || versions[2].s("id") == v1 || versions[2].s("id") == v2 {
			t.Fatalf("unexpected restored history: %v", versions)
		}
		download := func(path string) string {
			t.Helper()
			r := callDrive("GET", "/api/v1/files/"+path, cookie, nil, nil)
			if r.Code != 200 {
				t.Fatalf("%s: HTTP %d", path, r.Code)
			}
			return r.Body.String()
		}
		return result{
			callDrive("GET", "/api/v1/files/"+gone+"/download", cookie, nil, nil).Code,
			download(doc + "/download"), download(doc + "/download?versionId=" + v1),
			download(doc + "/download?versionId=" + v2), download(later + "/download"),
			d.user(owner).n("used"), d.reservedQuota(owner),
		}
	}
	control := run("control", false)
	want := result{404, old, old, newer, tail, int64(2*len(old) + len(newer) + len(tail)), 0}
	if got := run("moving", true); got != control || control != want {
		t.Fatalf("with migration=%+v without migration=%+v want=%+v", got, control, want)
	}
}
