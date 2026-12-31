// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestScopedRemoteMigrationReceipt(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const src, dst, owner = "scope-src", "scope-remote", "scope-owner"
	admin := seedUserSession(d, "scope-admin", "superadmin", 64<<20)
	seedUserSession(d, owner, "user", 64<<20)
	prevProfiles, prevExec := profiles, remoteExec
	t.Cleanup(func() { profiles, remoteExec = prevProfiles, prevExec })
	p := profile{Driver: "s3", URL: "https://127.0.0.1:8495/synthetic", Region: "test", Approved: true}
	profiles = map[string]profile{"scope": p}
	d.addPool(src, src, 1<<20, 1)
	d.addPool(dst, dst, 1<<20, 1)
	d.rows("update pools set driver='s3',profile='scope',endpoint_id=$1 where id=$2", p.identity(), dst)
	marker := d.one("select marker from pools where id=$1", dst).s("marker")
	seed := func(obj, body string) {
		d.rows("insert into blobs values($1,$2,$3,$4)", obj, src, len(body), digest(body))
		d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$1,'file',$2)", obj, owner)
		d.rows("insert into versions(id,file,blob,author) values($1,$1,$1,$2)", obj, owner)
		must(bulk.WriteFile(src+"/"+obj, []byte(body), 0600))
	}
	seed("move", "data")
	seed("other", "x")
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
	rec := callDrive("POST", "/api/v1/admin/pools/"+src+"/migrate", admin,
		strings.NewReader(jsonStr(request)), map[string]string{"Content-Type": "application/json"})
	if rec.Code != 200 {
		t.Fatalf("queue: HTTP %d", rec.Code)
	}
	job := decodeJSON(t, rec).s("id")
	seed("late", "late") // Eligible by size but absent from the original manifest.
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
	step()
	if j := step(); j.s("status") != "queued" || j.n("done") != 0 || j.n("remaining") != 1 || j.n("remotePending") != 1 {
		t.Fatalf("staging counted as completed migration: %v", j)
	}
	checkSource()

	push := func() {
		d.rows("update transfers set retry_at=now() where pool=$1 and object='move'", dst)
		d.rows("begin")
		release := d.push()
		d.rows("commit")
		if release != nil {
			release()
		}
	}
	for range 3 {
		push()
	}
	if j := step(); j.s("status") != "failed" || j.n("remoteFailed") != 1 || j.n("done") != 0 {
		t.Fatalf("failed transfer lost attribution: %v", j)
	}
	checkSource()
	if r := callDrive("POST", "/api/v1/admin/jobs/"+job+"/retry", admin, nil, nil); r.Code != 200 {
		t.Fatalf("retry: HTTP %d", r.Code)
	}
	reject = false
	push()
	checkSource()
	step()
	j := step()
	if j.s("status") != "done" || j.n("done") != 1 || j.n("trackedObjects") != 1 || string(stored) != "data" || readbacks != 1 ||
		d.one("select pool from blobs where id='move'").s("pool") != dst ||
		d.one("select count(*) n from blobs where id in ('other','late') and pool=$1", src).n("n") != 2 ||
		d.one("select object from transfers where pool=$1 and object='other' and status='failed' and remote_name=$2", dst, other) == nil ||
		d.one("select blob from replicas where pool=$1 and blob='move' and keep_until>now()", src) == nil ||
		d.one(poolSQL+" where id=$1", dst).n("used") != 5 || d.user(owner).n("used") != 9 || d.reservedQuota(owner) != 0 ||
		d.one("select count(*) n from versions").n("n") != 3 {
		t.Fatalf("retry changed scope, receipt or accounting: %v", j)
	}
}
