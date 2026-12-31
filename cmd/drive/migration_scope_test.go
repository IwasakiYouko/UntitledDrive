// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
)

func TestPoolMigrationScope(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	super := seedUserSession(d, "scope-admin", "superadmin", 64<<20)
	seedUserSession(d, "alice", "user", 64<<20)
	bob := seedUserSession(d, "bob", "user", 64<<20)
	d.addPool("scope-src", "Source", 1<<20, 1)
	d.addPool("scope-dst", "Target", 1<<20, 1)
	d.rows("insert into user_groups(id,name) values('team','Team')")
	d.rows("insert into user_group_members(uid,group_id) values('alice','team')")
	seed := func(obj, owner, body, date string) {
		d.rows("insert into blobs values($1,'scope-src',$2,$3)", obj, len(body), digest(body))
		d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$1,'file','bob')", obj, owner)
		d.rows("insert into versions(id,file,blob,author,created) values($1,$1,$1,'bob',$2)", obj, date)
		must(bulk.WriteFile("scope-src/"+obj, []byte(body), 0600))
	}
	seed("first", "alice", "aaaaa", "2026-01-01")
	seed("second", "alice", "bbbbbb", "2026-01-01")
	seed("other", "bob", "ccccc", "2026-01-02")
	// The reused blob straddles the date boundary and must not move by date.
	d.rows("insert into versions(id,file,blob,author,created) values('reuse','second','second','alice','2026-01-02')")
	post := func(path string, body M, want int) M {
		t.Helper()
		rec := callDrive("POST", "/api/v1/admin/"+path, super, strings.NewReader(jsonStr(body)), map[string]string{"Content-Type": "application/json"})
		if rec.Code != want {
			t.Fatalf("%s: HTTP %d, want %d", path, rec.Code, want)
		}
		return decodeJSON(t, rec)
	}
	const path = "pools/scope-src/migrate"
	post(path, M{"targetId": "scope-dst", "selection": nil}, 400)
	post(path, M{"selection": M{"targetId": "scope-dst", "kind": "larger", "value": "-1"}}, 400)
	post(path, M{"selection": M{"targetId": "scope-dst", "kind": "group", "value": "missing"}}, 409)
	if d.one("select id from jobs where kind='migrate'") != nil {
		t.Fatal("invalid or empty scope created a job")
	}
	for _, tc := range []struct {
		kind, value string
		count, size int64
	}{
		{"before", "2026-01-02", 1, 5},
		{"larger", "5", 1, 6},
		{"user", "alice", 2, 11},
		{"group", "team", 2, 11},
	} {
		s := M{"kind": tc.kind, "value": tc.value, "targetId": "scope-dst"}
		if tc.kind == "before" {
			s["timezone"] = "UTC"
		}
		j := post(path, M{"selection": s}, 200)
		scope := M(j["migrationScope"].(map[string]any))
		if scope.s("kind") != tc.kind || scope.s("value") != tc.value || scope.n("count") != tc.count ||
			j.n("remaining") != tc.count || j.n("remainingBytes") != tc.size {
			t.Fatalf("wrong scope or progress: %v", j)
		}
		if tc.kind != "group" {
			post("jobs/"+j.s("id")+"/cancel", M{}, 200)
			if d.one("select object from migration_pending where job=$1", j.s("id")) != nil {
				t.Fatal("cancelled scope retained runnable items")
			}
		}
	}

	// Each tick uses a fresh database connection in the same process.
	job := d.one("select id from jobs where kind='migrate' and status='queued'").s("id")
	step := func() {
		worker := connect()
		defer worker.close()
		worker.rows("begin")
		worker.rows("select pg_advisory_xact_lock(915277)")
		worker.runJob()
		worker.rows("commit")
	}
	step()
	d.rows("delete from user_group_members where uid='alice'")
	d.rows("insert into user_group_members(uid,group_id) values('bob','team')")
	step()
	rec := callDrive("GET", "/api/v1/admin/jobs?status=failed", super, nil, nil)
	items := decodeJSON(t, rec)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected one stopped job, got %d", len(items))
	}
	failed := M(items[0].(map[string]any))
	if failed.s("id") != job || failed.s("error") != invalidMigrationScope || failed.n("done") != 1 ||
		failed.n("remaining") != 1 || failed.n("remainingBytes") != 6 || failed.n("trackedObjects") != 1 {
		t.Fatalf("scope lost on membership change: %v", failed)
	}
	d.rows("insert into user_group_members(uid,group_id) values('alice','team')")
	retry := post("jobs/"+job+"/retry", M{}, 200)
	if retry.s("status") != "queued" || retry.n("remaining") != 1 || retry.n("done") != 1 {
		t.Fatalf("retry widened the scope: %v", retry)
	}
	step()
	step()
	final := d.enrichJob(d.one("select * from jobs where id=$1", job))
	if final.s("status") != "done" || final.n("done") != 2 || final.n("trackedObjects") != 2 ||
		d.one("select object from migration_pending where job=$1", job) != nil {
		t.Fatalf("wrong final progress: %v", final)
	}
	for obj, pid := range map[string]string{"first": "scope-dst", "second": "scope-dst", "other": "scope-src"} {
		b := d.one("select * from blobs where id=$1", obj)
		if b.s("pool") != pid || !d.verifyBlob(pid, obj, b.s("hash"), b.n("size")) {
			t.Fatalf("wrong location or content for %s", obj)
		}
	}
	if d.poolRetireCheck("scope-src").b("ready") || d.one("select blob from replicas where blob='other'") != nil ||
		d.user("alice").n("used") != 17 || d.user("bob").n("used") != 5 ||
		d.one(poolSQL+" where id='scope-dst'").n("used") != 11 || d.one("select count(*) n from versions").n("n") != 4 {
		t.Fatal("scoped job affected retirement, replicas, versions or accounting")
	}

	// POOL-10.4: two invalidated entries precede the only eligible one.
	seed("a-gone", "bob", "gone", "2000-01-01")
	seed("b-restored", "bob", "old", "2000-01-01")
	seed("c-eligible", "bob", "keep", "2000-01-01")
	d.rows("insert into versions(id,file,blob,author,created) values('newer','b-restored','other','bob','2026-01-02')")
	dateJob := post(path, M{"selection": M{"targetId": "scope-dst", "kind": "before", "value": "2001-01-01", "timezone": "UTC"}}, 200)
	if dateJob.n("remaining") != 3 {
		t.Fatalf("unexpected date scope: %v", dateJob)
	}
	for _, suffix := range []string{"a-gone", "a-gone/purge"} {
		if r := callDrive("DELETE", "/api/v1/files/"+suffix, bob, nil, nil); r.Code != 204 {
			t.Fatalf("%s: HTTP %d", suffix, r.Code)
		}
	}
	// Model the normal pre-dispatch metadata sweep for just the purged fixture.
	require(d.one(`delete from blobs b where id='a-gone' and not exists(select from versions where blob=b.id)
		and not exists(select from replicas where blob=b.id) returning id`))
	if r := callDrive("POST", "/api/v1/files/b-restored/versions/b-restored/restore", bob, nil, nil); r.Code != 204 {
		t.Fatalf("restore: HTTP %d", r.Code)
	}
	state := func() M { return d.enrichJob(d.one("select * from jobs where id=$1", dateJob.s("id"))) }
	step()
	step()
	d.rows("update pools set status='readonly' where id='scope-dst'")
	step()
	stopped := state()
	if stopped.s("status") != "failed" || !strings.Contains(stopped.s("error"), "只读") ||
		stopped.n("done") != 0 || stopped.n("trackedObjects") != 0 ||
		stopped.n("remaining") != 1 || stopped.n("remainingBytes") != 4 || stopped.n("skippedItems") != 2 ||
		stopped.n("skippedUnreferenced") != 1 || stopped.n("skippedDateChanged") != 1 {
		t.Fatalf("skips or temporary failure misclassified: %v", stopped)
	}
	d.rows("update pools set status='active' where id='scope-dst'")
	resumed := post("jobs/"+dateJob.s("id")+"/retry", M{}, 200)
	if resumed.n("remaining") != 1 || resumed.n("skippedItems") != 2 {
		t.Fatalf("retry changed pending or skipped items: %v", resumed)
	}
	step()
	step()
	ended := state()
	if ended.s("status") != "done" || ended.n("done") != 1 || ended.n("trackedObjects") != 1 || ended.n("remaining") != 0 ||
		ended.n("skippedItems") != 2 || ended.n("skippedUnreferenced") != 1 || ended.n("skippedDateChanged") != 1 ||
		d.one("select object from job_objects where job=$1", dateJob.s("id")).s("object") != "c-eligible" {
		t.Fatalf("later object blocked or skips counted as migrations: %v", ended)
	}
	if d.one("select id from blobs where id='a-gone'") != nil ||
		d.one("select blob from versions where file='b-restored' order by seq desc limit 1").s("blob") != "b-restored" ||
		d.one("select pool from blobs where id='b-restored'").s("pool") != "scope-src" ||
		!d.verifyBlob("scope-src", "b-restored", digest("old"), 3) || !d.verifyBlob("scope-dst", "c-eligible", digest("keep"), 4) ||
		d.one("select blob from replicas where blob in ('a-gone','b-restored')") != nil || d.poolRetireCheck("scope-src").b("ready") ||
		d.user("bob").n("used") != 20 || d.one(poolSQL+" where id='scope-dst'").n("used") != 15 ||
		d.one("select count(*) n from versions").n("n") != 8 {
		t.Fatal("migration changed deletion, restoration, retirement or accounting")
	}
}
