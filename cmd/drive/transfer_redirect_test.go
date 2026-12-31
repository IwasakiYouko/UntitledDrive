// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"io"
	"net/http"
	"net/http/httptest"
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

	t.Run("committed_redirect_maintenance", func(t *testing.T) {
		const obj = "local-before-cleanup"
		ref := makeFailed(obj)
		ref["targetId"] = "default"
		used := d.user(owner).n("used")
		oldUsed := d.one(poolSQL+" where id=$1", old).n("used")
		destUsed := d.one(poolSQL + " where id='default'").n("used")
		other := old + "/unrelated"
		must(bulk.WriteFile(other, []byte("keep"), 0600))

		// Simulate interruption after the switch commits, before any request
		// callbacks run. Maintenance uses a new connection in this process.
		req := httptest.NewRequest("POST", path+"/redirect", nil)
		req.AddCookie(&http.Cookie{Name: "drive", Value: super})
		c := &request{db: connect(), r: req, method: "POST", path: "/admin/transfers/redirect", data: ref}
		defer c.close()
		c.rows("begin")
		c.rows("select pg_advisory_xact_lock(915277)")
		c.session()
		c.route()
		if outcome, state := c.commitExplicit(); outcome != txCommitConfirmed {
			t.Fatalf("switch COMMIT: %v %s", outcome, state)
		}
		c.close()

		stage := d.one("select quarantine from redirect_staging where pool=$1 and object=$2 and dest='default'", old, obj)
		if stage.s("quarantine") == "" || !localStagingBlobExists(old, obj) {
			t.Fatal("missing committed cleanup record or original stage")
		}
		held := func() string {
			return jsonStr(d.rows(`select h.* from transfer_holds h join transfers t using(pool,object,remote_name)
				where h.pool=$1 and t.status='held' order by h.object`, old))
		}
		before := held()
		if d.one(`select from transfer_holds h join transfers t using(pool,object,remote_name)
			where h.pool=$1 and h.object=$2 and h.target='default' and t.status='held'`, old, obj) == nil {
			t.Fatal("missing old hold after switch")
		}
		w := connect()
		defer w.close()
		for pass := 0; pass <= 2; pass++ {
			if pass > 0 {
				w.collectGarbage()
				for _, name := range []string{obj, stage.s("quarantine")} {
					if _, err := bulk.Lstat(old + "/" + name); !os.IsNotExist(err) {
						t.Fatalf("maintenance %d: stage still present or inaccessible: %s (%v)", pass, name, err)
					}
				}
				if d.one("select from redirect_staging where object=$1", obj) != nil {
					t.Fatalf("maintenance %d: cleanup record still present", pass)
				}
			}
			if d.one("select pool from blobs where id=$1", obj).s("pool") != "default" || !d.verifyBlob("default", obj, digest(payload), n) {
				t.Fatalf("pass %d: committed target missing or unreadable", pass)
			}
			dest := d.one(poolSQL + " where id='default'")
			if d.one("select count(*) n from versions where file=$1", obj).n("n") != 1 || d.user(owner).n("used") != used ||
				dest.n("reserved") != 0 || dest.n("used") != destUsed+n || d.one(poolSQL+" where id=$1", old).n("used") != oldUsed {
				t.Fatalf("pass %d: incorrect version count or accounting", pass)
			}
			if data, err := bulk.ReadFile(other); err != nil || string(data) != "keep" || held() != before {
				t.Fatalf("pass %d: unrelated file or held objects changed", pass)
			}
		}
	})

	t.Run("local_publish_commit_failure", func(t *testing.T) {
		// Exercise the real publish and final COMMIT separately so the
		// public file is observable before request-exit compensation.
		attempt := func(ref M, commit bool, beforeExit func()) {
			t.Helper()
			req := httptest.NewRequest("POST", path+"/redirect", nil)
			req.AddCookie(&http.Cookie{Name: "drive", Value: super})
			c := &request{db: connect(), r: req, method: "POST", path: "/admin/transfers/redirect", data: ref}
			defer c.close()
			c.rows("begin")
			c.rows("select pg_advisory_xact_lock(915277)")
			c.session()
			c.route()
			obj := ref.s("objectId")
			if !localStagingBlobExists("default", obj) {
				t.Fatal("expected a real published file before COMMIT")
			}
			if !commit {
				c.rows("create temporary table fail_redirect(id int primary key, parent int references fail_redirect(id) deferrable initially deferred)")
				c.rows("insert into fail_redirect values(1,2)")
			}
			outcome, state := c.commitExplicit()
			if commit && outcome != txCommitConfirmed || !commit && (outcome != txCommitRolledBack || state != "23503") {
				t.Fatalf("unexpected COMMIT outcome %v %s", outcome, state)
			}
			// Withhold the acknowledgement even on success. onExit has
			// only the new connection's view of the committed state.
			c.close()
			if beforeExit != nil {
				beforeExit()
			}
			for i := len(c.onExit) - 1; i >= 0; i-- {
				c.onExit[i]()
			}
		}
		const obj = "local-rollback"
		ref := makeFailed(obj)
		ref["targetId"] = "default"
		attempt(ref, false, nil)
		if _, err := bulk.Lstat("default/" + obj); !os.IsNotExist(err) ||
			d.one("select pool from blobs where id=$1", obj).s("pool") != old ||
			d.one("select status from transfers where object=$1", obj).s("status") != "failed" {
			t.Fatal("failed commit left a publication or changed the old route")
		}
		read(old, obj)
		attempt(ref, false, func() {
			must(bulk.Rename("default/"+obj, "default/"+obj+"-aside"))
			must(bulk.WriteFile("default/"+obj, []byte(payload), 0600))
		})
		read("default", obj)
		// The same replacement is now a matching pre-existing file.
		attempt(ref, false, nil)
		read("default", obj)
		read(old, obj)
		success := makeFailed("local-lost-reply")
		success["targetId"] = "default"
		attempt(success, true, nil)
		read("default", "local-lost-reply")
		if d.one("select pool from blobs where id='local-lost-reply'").s("pool") != "default" {
			t.Fatal("committed publication lost its primary binding")
		}
	})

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

func TestHeldTransferReview(t *testing.T) {
	runHeldTransferReview(t, false)
}

func TestRestoredTransferProofIsolation(t *testing.T) {
	runHeldTransferReview(t, true)
}

func runHeldTransferReview(t *testing.T, isolate bool) {
	_, d := setupSharedDriveFixture(t)
	const pid, owner, body = "review-source", "review-owner", "held primary"
	const base = "/api/v1/admin/transfers/"
	n := int64(len(body))
	user := seedUserSession(d, owner, "user", 64<<20)
	admin := seedUserSession(d, "review-admin", "admin", 64<<20)
	super := seedUserSession(d, "review-super", "superadmin", 64<<20)
	oldProfiles, oldExec := profiles, remoteExec
	t.Cleanup(func() { profiles, remoteExec = oldProfiles, oldExec })
	p := profile{Driver: "s3", URL: "https://127.0.0.1:8495/review", Region: "test", Approved: true}
	profiles = map[string]profile{pid: p}
	d.addPool(pid, pid, 1<<20, 1)
	d.rows("update pools set driver='s3',profile=id,endpoint_id=$1 where id=$2", p.identity(), pid)
	marker := d.one("select marker from pools where id=$1", pid).s("marker")
	post := func(cookie, op string, ref M, code int) M {
		t.Helper()
		rec := callDrive("POST", base+op, cookie, strings.NewReader(jsonStr(ref)), map[string]string{"Content-Type": "application/json"})
		if rec.Code != code {
			t.Fatalf("%s HTTP %d want %d: %s", op, rec.Code, code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	var key, mode, restoredTicket string
	var puts, probes, objectReads int
	var duringRead func()
	remoteExec = func(got profile, op, name string, src *os.File, dst io.Writer) (string, int) {
		if got != p || op == "DELETE" {
			t.Fatal("review changed endpoint or deleted data")
		}
		if op == "GET" && name == "drive-"+pid {
			probes++
			if duringRead != nil {
				fn := duringRead
				duringRead = nil
				fn()
			}
			switch mode {
			case "before-dispatch":
				return "501", 22
			case "bad-marker":
				_, _ = io.WriteString(dst, "bad")
				return "200", 0
			}
			_, _ = io.WriteString(dst, marker)
			return "200", 0
		}
		if name != key {
			t.Fatal("wrong remote key")
		}
		if op == "PUT" {
			puts++
			x := d.one("select ticket from transfer_unissued where remote_name=$1", key)
			if restoredTicket != "" {
				if x == nil || x.s("ticket") != restoredTicket {
					t.Fatal("resend lost the restored key's isolation")
				}
			} else if x != nil {
				t.Fatal("PUT preceded durable ticket consumption")
			}
			return "501", 22
		}
		objectReads++
		switch mode {
		case "timeout":
			return "000", 28
		case "hidden":
			return "403", 22
		case "present":
			_, _ = io.WriteString(dst, body)
			return "200", 0
		}
		return "404", 22
	}
	failThree := func(obj string) {
		for range 3 {
			d.rows("update transfers set retry_at=now() where object=$1", obj)
			w := connect()
			w.rows("begin")
			w.push()
			w.rows("commit")
			w.close()
		}
	}
	var beforeRedirect func()
	prepare := func(obj, target string, dispatched bool) M {
		t.Helper()
		d.rows("begin")
		d.rows("insert into blobs values($1,$2,$3,$4)", obj, pid, n, digest(body))
		d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$1,'file',$2)", obj, owner)
		d.rows("insert into versions(id,file,blob,author) values($1,$1,$1,$2)", obj, owner)
		d.recordUploadRoute(pid, obj, obj)
		must(bulk.WriteFile(pid+"/"+obj, []byte(body), 0600))
		d.rows("commit")
		key = require(d.one("select remote_name from transfer_unissued where object=$1", obj)).s("remote_name")
		mode = "before-dispatch"
		if dispatched {
			mode = "missing"
			w := connect()
			w.rows("begin")
			w.push()
			w.rows("rollback")
			w.close()
			if puts != 1 || d.one("select from transfer_unissued where object=$1", obj) != nil {
				t.Fatal("worker rollback restored a consumed ticket")
			}
		}
		failThree(obj)
		if beforeRedirect != nil {
			beforeRedirect()
		}
		ref := func(status string) M {
			tr := require(d.one("select * from transfers where pool=$1 and object=$2 and status=$3", pid, obj, status))
			return M{"poolId": pid, "objectId": obj, "transferTag": transferTag(pid, obj, key, tr.s("updated"))}
		}
		req := ref("failed")
		req["targetId"] = target
		post(super, "redirect", req, 200)
		return ref("held")
	}
	ref := prepare("review-unissued", "default", false)
	review := func(status, why string) {
		t.Helper()
		r := post(super, "review", ref, 200)
		if r.s("status") != status || r.s("reason") != why || r.s("transferTag") != ref.s("transferTag") {
			t.Fatalf("unexpected review receipt %v, want %s/%s", r, status, why)
		}
	}
	if isolate {
		// One ticket already belongs to a hold. The second will be
		// redirected after isolation, updating its transaction identity.
		oldHold, oldKey := ref, key
		beforeRedirect = func() {
			d.retryPoolTransfers(pid)
			restoredTicket = isolatedTicketPrefix + require(d.one(`select x.ticket from transfer_unissued x
				join transfers t using(pool,object,remote_name) where x.pool=$1 and x.remote_name=$2 and t.status='queued'`, pid, key)).s("ticket")
			before := probes
			console := &request{db: d, uid: "console", role: "superadmin"}
			for _, want := range []int64{2, 0} {
				d.rows("begin")
				d.rows("select pg_advisory_xact_lock(915277)")
				got := console.isolateTransferProofs()
				d.rows("commit")
				if got != want {
					t.Fatalf("isolated %d tickets, want %d", got, want)
				}
			}
			if probes != before || objectReads != 0 || puts != 0 {
				t.Fatal("isolation triggered remote I/O")
			}
			mode = "missing"
			failThree("review-restored")
			if puts != 3 {
				t.Fatal("restored key did not reach three failed sends")
			}
			restoredTicket = ""
		}
		ref = prepare("review-restored", "default", false)
		beforeRedirect = nil
		reads := objectReads
		mode = "missing"
		review("held", "unconfirmed")
		if objectReads != reads+1 {
			t.Fatal("post-isolation redirect skipped independent object check")
		}
		mode = "present"
		review("held", "isolated_present")
		ref["confirm"] = true
		post(super, "reconcile", ref, 409)
		if d.one(poolSQL+" where id=$1", pid).n("used") != 2*n {
			t.Fatal("resend changed the restored holds' physical usage")
		}
		ref, key = oldHold, oldKey
		duringRead = func() {
			d.rows("insert into replicas(blob,pool) values($1,$2)", ref.s("objectId"), pid)
		}
		review("held", "referenced")
		d.rows("delete from replicas where blob=$1 and pool=$2", ref.s("objectId"), pid)
		review("held", "isolated_present")
		ref["confirm"] = true
		post(super, "reconcile", ref, 409)
		if objectReads != reads+4 || puts != 3 || d.one("select from garbage where pool=$1", pid) != nil ||
			d.one("select count(*) n from audit where action='dr-isolate-transfer-proofs'").n("n") != 2 {
			t.Fatal("isolated review skipped readback, scheduled collection or lost audit")
		}
		ref = prepare("review-new", "default", false)
		mode = "missing"
		review("released", "never_dispatched")
		if d.poolRetireCheck(pid).b("ready") || d.one(poolSQL+" where id=$1", pid).n("used") != 2*n ||
			d.one("select count(*) n from transfer_holds where pool=$1", pid).n("n") != 2 ||
			d.one("select count(*) n from transfer_settlements").n("n") != 1 ||
			d.user(owner).n("used") != 3*n || !d.verifyBlob("default", "review-new", digest(body), n) {
			t.Fatal("restored holds or independent new transfer changed")
		}
		return
	}
	post(user, "review", ref, 403)
	post(admin, "review", ref, 403)
	ref["confirm"] = true
	post(super, "review", ref, 400)
	delete(ref, "confirm")
	d.rows("update transfer_holds set target='other' where pool=$1", pid)
	review("held", "changed")
	d.rows("update transfer_holds set target='default' where pool=$1", pid)
	mode = "bad-marker"
	review("held", "marker_unconfirmed")
	mode = "missing"
	duringRead = func() {
		d.rows("begin")
		if !d.one("select pg_try_advisory_xact_lock(915277) ok").b("ok") {
			t.Fatal("review held the global lock during marker read")
		}
		d.rows("insert into replicas(blob,pool) values($1,$2)", ref.s("objectId"), pid)
		d.rows("commit")
	}
	review("held", "referenced")
	d.rows("delete from replicas where pool=$1", pid)
	if puts != 0 || d.poolRetireCheck(pid).b("ready") || d.one(poolSQL+" where id=$1", pid).n("used") != n {
		t.Fatal("unconfirmed review lost its hold")
	}
	duringRead = func() { review("held", "referenced") }
	review("released", "never_dispatched")
	before := probes
	review("released", "never_dispatched")
	if probes != before || puts != 0 || !d.poolRetireCheck(pid).b("ready") ||
		d.one(poolSQL+" where id=$1", pid).n("used") != 0 ||
		d.one("select count(*) n from transfer_settlements").n("n") != 1 ||
		d.one("select from transfer_holds where pool=$1", pid) != nil ||
		d.one("select from transfers where pool=$1", pid) != nil ||
		d.user(owner).n("used") != n || d.one("select count(*) n from versions where author=$1", owner).n("n") != 1 ||
		!d.verifyBlob("default", ref.s("objectId"), digest(body), n) {
		t.Fatal("incorrect settlement, replay, version, billing or destination")
	}
	const mid = "review-middle"
	middle := p
	middle.URL += "/middle"
	profiles[mid] = middle
	d.addPool(mid, mid, 1<<20, 1)
	d.rows("update pools set driver='s3',profile=id,endpoint_id=$1 where id=$2", middle.identity(), mid)
	midMarker := d.one("select marker from pools where id=$1", mid).s("marker")
	middleRef := func(obj string) M {
		tr := require(d.one("select * from transfers where pool=$1 and object=$2", mid, obj))
		return M{"poolId": mid, "objectId": obj, "transferTag": transferTag(mid, obj, tr.s("remote_name"), tr.s("updated"))}
	}
	redirectTwice := func(obj string) M {
		first := prepare(obj, mid, false)
		d.rows("update transfers set status='failed',attempts=3 where pool=$1 and object=$2", mid, obj)
		req := middleRef(obj)
		req["targetId"] = "default"
		post(super, "redirect", req, 200)
		mode = "missing"
		return first
	}
	const chain = "review-chain"
	ref = redirectTwice(chain)
	review("released", "never_dispatched")
	if !d.verifyBlob("default", chain, digest(body), n) || d.user(owner).n("used") != 2*n ||
		d.one("select count(*) n from versions where blob=$1", chain).n("n") != 1 ||
		d.one("select from transfer_holds where pool=$1 and object=$2", mid, chain) == nil {
		t.Fatal("review crossed redirect generations")
	}

	const purged = "review-purged"
	ref = prepare(purged, mid, false)
	d.rows("delete from files where id=$1", purged)
	d.rows("delete from blobs where id=$1", purged)
	mode = "missing"
	review("held", "referenced")
	d.rows("update garbage set eligible=now() where object=$1", purged)
	d.releaseStage(purged)
	review("released", "never_dispatched")
	if d.one("select from garbage where pool=$1 and object=$2", pid, purged) != nil {
		t.Fatal("purged stage still blocks retirement")
	}
	const retired = "review-retired"
	first := redirectTwice(retired)
	ref = first
	d.rows("update pools set marker=$2 where id=$1", mid, id())
	review("held", "changed")
	d.rows("update pools set marker=$2 where id=$1", mid, midMarker)
	ref = middleRef(purged)
	originalExec := remoteExec
	remoteExec = func(got profile, op, name string, src *os.File, dst io.Writer) (string, int) {
		if got != middle || op != "GET" || name != "drive-"+mid {
			t.Fatal("unexpected purge review I/O")
		}
		_, _ = io.WriteString(dst, midMarker)
		return "200", 0
	}
	review("released", "never_dispatched")
	for _, obj := range []string{chain, retired} {
		ref = middleRef(obj)
		review("released", "never_dispatched")
	}
	remoteExec = originalExec
	if rec := callDrive("DELETE", "/api/v1/admin/pools/"+mid, super, nil, nil); rec.Code != 204 {
		t.Fatalf("intermediate retirement HTTP %d", rec.Code)
	}
	ref = first
	if d.one(poolSQL+" where id=$1", pid).n("used") != n {
		t.Fatal("retirement alone settled the source")
	}
	review("released", "never_dispatched")
	review("released", "never_dispatched")
	if !d.poolRetireCheck(pid).b("ready") || d.one(poolSQL+" where id=$1", pid).n("used") != 0 ||
		!d.verifyBlob("default", retired, digest(body), n) || d.user(owner).n("used") != 3*n ||
		d.one("select count(*) n from versions where blob=$1", retired).n("n") != 1 {
		t.Fatal("retired intermediate blocked settlement or changed destination accounting")
	}
	settled := d.one("select count(*) n from transfer_settlements").n("n")
	ref = prepare("review-dispatched", "default", true)
	review("held", "unconfirmed")
	review("held", "unconfirmed")
	mode = "timeout"
	review("held", "unconfirmed")
	mode = "present"
	review("held", "present")
	mode = "hidden"
	review("held", "suspended")
	if d.poolRetireCheck(pid).b("ready") || d.one(poolSQL+" where id=$1", pid).n("used") != n ||
		d.one("select count(*) n from transfer_settlements").n("n") != settled {
		t.Fatal("ambiguous response released an attempted write")
	}
}

func TestTransferKeyRotation(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const pool, obj = "rotate-source", "rotate-blob"
	d.addPool(pool, pool, 1<<20, 1)
	d.rows("update pools set driver='s3',profile=id,endpoint_id=$1 where id=$2", digest(pool), pool)
	d.rows("begin")
	d.rows("insert into blobs values($1,$2,1,$3)", obj, pool, digest("x"))
	d.recordUploadRoute(pool, obj, obj)
	d.rows("commit")
	proof := func() M {
		return require(d.one(`select x.ticket,x.remote_name from transfer_unissued x
			join transfers t using(pool,object,remote_name) where x.pool=$1 and x.object=$2`, pool, obj))
	}
	first := proof()
	d.rows("update transfers set status='failed' where pool=$1", pool)
	d.retryPoolTransfers(pool)
	if cur := proof(); cur.s("ticket") != first.s("ticket") || cur.s("remote_name") != first.s("remote_name") {
		t.Fatal("ordinary retry changed its binding")
	}
	d.rows("delete from upload_routes where object=$1", obj)
	d.rows("update transfers set status='failed' where pool=$1", pool)
	d.retryPoolTransfers(pool)
	second := proof()
	d.requeueReplica(pool, obj)
	third := proof()
	for _, k := range []string{"ticket", "remote_name"} {
		if first.s(k) == second.s(k) || second.s(k) == third.s(k) {
			t.Fatalf("stale %s after rotation", k)
		}
	}
	consumeUnissued(pool, obj, third.s("remote_name"), third.s("ticket"))
	d.requeueReplica(pool, obj)
	if d.one("select from transfer_unissued where object=$1", obj) != nil {
		t.Fatal("rotation recreated proof for an unknown write")
	}
}
