// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestFailedUploadRedirect(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const owner, old, target = "redirect-owner", "old-pool", "new-pool"
	const path = "/api/v1/admin/transfers"
	const payload = "verified primary"
	n := int64(len(payload))
	user := seedUserSession(d, owner, "user", 64<<20)
	admin := seedUserSession(d, "redirect-admin", "admin", 64<<20)
	super := seedUserSession(d, "redirect-super", "superadmin", 64<<20)
	prevProfiles, prevExec := profiles, remoteExec
	t.Cleanup(func() { profiles, remoteExec = prevProfiles, prevExec })
	profiles = map[string]profile{}
	markers := map[string]string{}
	for _, pid := range []string{old, target} {
		p := profile{Driver: "s3", URL: "https://127.0.0.1:8495/" + pid, Region: "test", Approved: true}
		profiles[pid] = p
		d.addPool(pid, pid, 1<<20, 1)
		d.rows("update pools set driver='s3',profile=id,endpoint_id=$1 where id=$2", p.identity(), pid)
		markers[pid] = d.one("select marker from pools where id=$1", pid).s("marker")
	}
	d.rows(`insert into pool_rules(scope,scope_id,pool_ids,allow_overflow) values('user',$1,'["new-pool"]',true)`, owner)
	makeFailed := func(obj string) M {
		t.Helper()
		d.rows("insert into blobs values($1,$2,$3,$4)", obj, old, n, digest(payload))
		d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$1,'file',$2)", obj, owner)
		d.rows("insert into versions(id,file,blob,author) values($1,$1,$1,$2)", obj, owner)
		d.recordUploadRoute(old, obj, obj)
		must(bulk.WriteFile(old+"/"+obj, []byte(payload), 0600))
		d.rows("update transfers set status='failed',attempts=3 where object=$1", obj)
		rec := callDrive("GET", path+"?poolId="+old, super, nil, nil)
		key := d.one("select remote_name from transfers where object=$1", obj).s("remote_name")
		if rec.Code != 200 || strings.Contains(rec.Body.String(), key) {
			t.Fatalf("unexpected transfer list or key disclosure: %d", rec.Code)
		}
		for _, raw := range decodeJSON(t, rec)["items"].([]any) {
			row := M(raw.(map[string]any))
			if row.s("objectId") == obj && row.b("redirectable") && row.s("transferTag") != "" {
				return M{"poolId": old, "objectId": obj, "transferTag": row.s("transferTag"), "targetId": target}
			}
		}
		t.Fatal("missing eligible upload")
		return nil
	}
	post := func(cookie, op string, body M) int {
		return callDrive("POST", path+"/"+op, cookie, strings.NewReader(jsonStr(body)), map[string]string{"Content-Type": "application/json"}).Code
	}
	expect := func(got, want int) {
		t.Helper()
		if got != want {
			t.Fatalf("HTTP %d, want %d", got, want)
		}
	}
	const obj = "stage-one"
	ref := makeFailed(obj)
	choices := callDrive("GET", path+"/targets?poolId="+old+"&objectId="+obj+"&transferTag="+ref.s("transferTag"), super, nil, nil)
	expect(choices.Code, 200)
	items := decodeJSON(t, choices)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != target {
		t.Fatal("targets must follow the owner's primary rule without overflow")
	}
	expect(post(user, "redirect", ref), 403)
	expect(post(admin, "redirect", ref), 403)
	ref["targetId"] = "default"
	expect(post(super, "redirect", ref), 409)
	ref["targetId"] = target
	d.rows("update blobs set size=$2 where id=$1", obj, 6<<30)
	expect(post(super, "redirect", ref), 507)
	d.rows("update blobs set size=$2 where id=$1", obj, n)
	d.rows("update pools set status='readonly' where id=$1", target)
	expect(post(super, "redirect", ref), 409)
	d.rows("update pools set status='active',budget=1 where id=$1", target)
	expect(post(super, "redirect", ref), 507)
	d.rows("update pools set budget=$2 where id=$1", target, n)
	d.rows("insert into remote_health(endpoint,halted,reason) values($1,true,'authorization')", profiles[target].identity())
	expect(post(super, "redirect", ref), 409)
	d.rows("delete from remote_health where endpoint=$1", profiles[target].identity())
	d.rows("insert into replicas(blob,pool) values($1,'default')", obj)
	expect(post(super, "redirect", ref), 409)
	d.rows("delete from replicas where blob=$1", obj)
	d.rows("begin")
	d.rows("select from transfers where object=$1 for update", obj)
	code := post(super, "redirect", ref)
	d.rows("rollback")
	expect(code, 409)
	res := make(chan int, 2)
	for range 2 {
		go func() { res <- post(super, "redirect", ref) }()
	}
	a, b := <-res, <-res
	expect(min(a, b), 200)
	expect(max(a, b), 409)
	expect(post(super, "redirect", ref), 409)
	state := func(pid string) M {
		return d.one("select * from transfers where pool=$1 and object=$2", pid, obj)
	}
	h := state(old)
	key := state(target).s("remote_name")
	if h.s("status") != "held" || h.s("remote_name") == key || d.one(poolSQL+" where id=$1", target).n("reserved") != n {
		t.Fatal("old key or destination reservation lost")
	}
	checkOld := M{"poolId": old, "objectId": obj, "transferTag": transferTag(old, obj, h.s("remote_name"), h.s("updated")), "confirm": true}
	expect(post(super, "reconcile", checkOld), 409)
	// The substitute deliberately blocks I/O until an independent writer
	// commits. A free advisory lock alone would miss idle long transactions.
	unrelatedWrite := func(object string) {
		t.Helper()
		w := connect()
		defer w.close()
		w.rows("begin")
		if !w.one("select pg_try_advisory_xact_lock(915277) ok").b("ok") ||
			w.one(`select from live_redirect_claims c join pg_stat_activity a on a.pid=c.backend
				where c.object=$1 and a.xact_start is null`, object) == nil {
			t.Fatal("slow operation retained the global lock or an open transaction")
		}
		require(w.one("update users set display_name='independent' where id='redirect-admin' returning id"))
		w.rows("commit")
	}
	var stored []byte
	var writes, deletes int
	good, oldKnown := false, false
	remoteExec = func(p profile, op, name string, src *os.File, dst io.Writer) (string, int) {
		for pid, marker := range markers {
			if p == profiles[pid] && op == "GET" && name == "drive-"+pid {
				_, _ = io.WriteString(dst, marker)
				return "200", 0
			}
		}
		if p == profiles[old] && name == h.s("remote_name") && op == "DELETE" {
			deletes++
			return "204", 0
		}
		if p == profiles[old] && name == h.s("remote_name") && op == "GET" {
			unrelatedWrite(obj)
			if !oldKnown {
				return "404", 22
			}
			_, _ = io.WriteString(dst, payload)
			return "200", 0
		}
		if p != profiles[target] || name != key {
			t.Fatal("unexpected object or endpoint")
		}
		switch op {
		case "PUT":
			unrelatedWrite(obj)
			writes++
			var err error
			stored, err = io.ReadAll(src)
			must(err)
		case "GET":
			if stored == nil {
				return "404", 22
			}
			if good {
				_, _ = dst.Write(stored)
			}
		default:
			t.Fatal("unexpected remote mutation")
		}
		return "200", 0
	}
	tick := func() {
		w := connect()
		defer w.close()
		w.rows("begin")
		release := w.push()
		w.rows("commit")
		if release != nil {
			release()
		}
	}
	read := func(pid, object string) {
		t.Helper()
		r := d.open(M{"pool": pid, "blob": object})
		defer r.Close()
		data, err := io.ReadAll(r)
		if err != nil || string(data) != payload {
			t.Fatal("primary unreadable")
		}
	}
	tick()
	read(old, obj)
	if state(target).s("status") != "queued" || d.one("select pool from blobs where id=$1", obj).s("pool") != old {
		t.Fatal("failed readback published the new location")
	}
	good = true
	d.rows("update transfers set retry_at=now() where pool=$1", target)
	tick()
	tick()
	if writes != 1 || state(target).s("status") != "done" || localStagingBlobExists(old, obj) ||
		d.one("select pool from blobs where id=$1", obj).s("pool") != target || d.one(poolSQL+" where id=$1", target).n("reserved") != 0 {
		t.Fatal("retry did not commit exactly once and release staging")
	}
	if d.user(owner).n("used") != n || d.one("select count(*) n from versions where blob=$1", obj).n("n") != 1 {
		t.Fatal("remote redirect changed billing or version count")
	}
	expect(post(super, "reconcile", checkOld), 503)
	if d.poolRetireCheck(old).b("ready") || d.one(poolSQL+" where id=$1", old).n("used") != n || state(old).s("status") != "held" {
		t.Fatal("unknown old object lost retirement protection or charge")
	}
	oldKnown = true
	expect(post(super, "reconcile", checkOld), 200)
	expect(post(super, "reconcile", checkOld), 409)
	if d.one("select from garbage where pool=$1 and object=$2", old, obj) == nil || d.one(poolSQL+" where id=$1", old).n("used") != n {
		t.Fatal("old object not charged pending collection")
	}
	collect := func() {
		d.rows("update garbage set eligible=now() where pool=$1 and object=$2", old, obj)
		collectRedirectHold(old, obj)
	}
	oldKnown = false
	collect()
	if deletes != 0 || state(old) == nil || d.one(poolSQL+" where id=$1", old).n("used") != n {
		t.Fatal("collector trusted stale confirmation")
	}
	oldKnown = true
	collect()
	if deletes != 1 || state(old) != nil || d.one(poolSQL+" where id=$1", old).n("used") != 0 {
		t.Fatal("confirmed collection did not settle the old object exactly once")
	}
	local := makeFailed("stage-two")
	local["targetId"] = "default"
	d.rows(`update pool_rules set pool_ids='["default"]' where scope_id=$1`, owner)
	originalCopy := copyRedirect
	t.Cleanup(func() { copyRedirect = originalCopy })
	reduceBudget := true
	copyRedirect = func(dst io.Writer, src io.Reader) (int64, error) {
		unrelatedWrite("stage-two")
		if d.one(poolSQL+" where id='default'").n("reserved") != n {
			t.Fatal("copy lacked its local capacity reservation")
		}
		if reduceBudget {
			d.rows("update pools set budget=1 where id='default'")
		}
		return io.Copy(dst, src)
	}
	expect(post(super, "redirect", local), 507)
	if localStagingBlobExists("default", "stage-two") || !localStagingBlobExists(old, "stage-two") {
		t.Fatal("late capacity change published an unreserved object")
	}
	reduceBudget = false
	d.rows("update pools set budget=0 where id='default'")
	expect(post(super, "redirect", local), 200)
	copyRedirect = originalCopy
	read("default", "stage-two")
	if localStagingBlobExists(old, "stage-two") || d.user(owner).n("used") != 2*n ||
		d.one("select count(*) n from versions where author=$1", owner).n("n") != 2 {
		t.Fatal("local release, logical billing or version count incorrect")
	}

	// Purge after PUT but before the readback receipt commits. A stale
	// success must not resurrect the target, even on a fresh worker.
	d.rows("update pools set budget=1048576 where id=$1", target)
	d.rows(`update pool_rules set pool_ids='["new-pool"]' where scope_id=$1`, owner)
	for _, object := range []string{"purge-stage", "replace-stage"} {
		ref := makeFailed(object)
		expect(post(super, "redirect", ref), 200)
		name := d.one("select remote_name from transfers where pool=$1 and object=$2", target, object).s("remote_name")
		remoteExec = func(p profile, op, k string, src *os.File, dst io.Writer) (string, int) {
			if p != profiles[target] {
				t.Fatal("unexpected target")
			}
			if k == "drive-"+target && op == "GET" {
				_, _ = io.WriteString(dst, markers[target])
				return "200", 0
			}
			if k != name {
				t.Fatal("unexpected key")
			}
			switch op {
			case "PUT":
				return "201", 0
			case "GET":
				unrelatedWrite(object)
				d.rows("begin")
				d.rows("select pg_advisory_xact_lock(915277)")
				d.rows("delete from files where id=$1", object)
				d.rows("delete from blobs where id=$1", object)
				d.rows("commit")
				d.releaseStage(object)
				if !localStagingBlobExists(old, object) {
					t.Fatal("active worker lost its stage")
				}
				_, _ = io.WriteString(dst, payload)
				return "200", 0
			default:
				t.Fatal("unexpected cleanup of an unknown object")
				return "", 1
			}
		}
		tick()
		if d.one("select from blobs where id=$1", object) != nil ||
			d.one("select count(*) n from transfers where object=$1 and status='held'", object).n("n") != 2 {
			t.Fatal("late success resurrected purged route")
		}
		path := old + "/" + object
		if object == "replace-stage" {
			must(bulk.Rename(path, path+"-original"))
			must(bulk.WriteFile(path, []byte(payload), 0600))
		} else {
			d.rows("update pools set status='readonly' where id=$1", old)
			d.releaseStage(object)
			if !localStagingBlobExists(old, object) {
				t.Fatal("released from read-only pool")
			}
			d.rows("update pools set status='active' where id=$1", old)
		}
		d.rows("update garbage set eligible=now() where object=$1", object)
		d.collectGarbage()
		if localStagingBlobExists(old, object) != (object == "replace-stage") ||
			d.one("select count(*) n from transfer_holds where object=$1", object).n("n") != 2 {
			t.Fatal("stage leaked, replacement removed, or remote hold lost")
		}
	}
}
