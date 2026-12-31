// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPoolMigrationScopeFullLocalReuse(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const src, dst, owner = "full-src", "full-dst", "full-owner"
	admin := seedUserSession(d, "full-admin", "superadmin", 64<<20)
	user := seedUserSession(d, owner, "user", 64<<20)
	d.addPool(src, src, 1<<20, 1)
	d.addPool(dst, dst, 8, 1)
	for obj, body := range map[string]string{"a-good": "good", "b-repair": "heal", "c-new": "x"} {
		d.rows("insert into blobs values($1,$2,$3,$4)", obj, src, len(body), digest(body))
		d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$1,'file',$2)", obj, owner)
		d.rows("insert into versions(id,file,blob,author) values($1,$1,$1,$2)", obj, owner)
		must(bulk.WriteFile(src+"/"+obj, []byte(body), 0600))
		if obj != "c-new" {
			d.rows("insert into replicas(blob,pool,keep_until) values($1,$2,now()+interval '7 days')", obj, dst)
			if obj == "b-repair" {
				body = "oops" // Same size, wrong hash.
			}
			must(bulk.WriteFile(dst+"/"+obj, []byte(body), 0600))
		}
	}
	before, err := bulk.Lstat(dst + "/a-good")
	must(err)
	// Another pool on this filesystem has reserved all four writable bytes.
	d.rows(`insert into uploads(id,uid,owner,parent,name,pool,size,conflict,expires,deadline)
		values('busy',$1,$1,'','busy','default',4,'',now()+interval '1 hour',now()+interval '1 day')`, owner)
	saved := statPoolFS
	defer func() { statPoolFS = saved }()
	raw := int64(4)
	statPoolFS = func(string) (fsStats, error) {
		return fsStats{dev: 101, free: raw + 100, rawWritable: raw}, nil
	}
	queue := func(limit string, want int) M {
		t.Helper()
		body := M{"selection": M{"targetId": dst, "kind": "larger", "value": limit}}
		r := callDrive("POST", "/api/v1/admin/pools/"+src+"/migrate", admin,
			strings.NewReader(jsonStr(body)), map[string]string{"Content-Type": "application/json"})
		if r.Code != want {
			t.Fatalf("scope > %s: HTTP %d, want %d", limit, r.Code, want)
		}
		return decodeJSON(t, r)
	}
	queue("0", 507)
	if d.one("select id from jobs where kind='migrate'") != nil {
		t.Fatal("missing replica admitted to full pool")
	}
	job := queue("1", 200).s("id")
	step := func() {
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915277)")
		d.runJob()
		d.rows("commit")
	}
	step()
	step()
	st := d.enrichJob(d.one("select * from jobs where id=$1", job))
	after, err := bulk.Lstat(dst + "/a-good")
	must(err)
	bad, err := bulk.ReadFile(dst + "/b-repair")
	must(err)
	if st.s("status") != "failed" || !strings.Contains(st.s("error"), "空间") || st.n("done") != 1 || st.n("remaining") != 1 ||
		!os.SameFile(before, after) || !d.verifyBlob(dst, "a-good", digest("good"), 4) ||
		d.one("select pool from blobs where id='a-good'").s("pool") != dst ||
		string(bad) != "oops" || d.one("select pool from blobs where id='b-repair'").s("pool") != src ||
		!d.verifyBlob(src, "b-repair", digest("heal"), 4) || d.one(poolSQL+" where id=$1", dst).n("used") != 8 {
		t.Fatalf("intact copy not reused or repair consumed reserved space: %v", st)
	}

	raw = 8 // Exactly four bytes for repair after reservations, still no extra pool budget.
	if r := callDrive("POST", "/api/v1/admin/jobs/"+job+"/retry", admin, nil, nil); r.Code != 200 {
		t.Fatalf("retry: HTTP %d", r.Code)
	}
	step()
	step()
	st = d.enrichJob(d.one("select * from jobs where id=$1", job))
	p := d.one(poolSQL+" where id=$1", dst)
	if st.s("status") != "done" || st.n("done") != 2 || st.n("trackedObjects") != 2 ||
		d.one("select pool from blobs where id='b-repair'").s("pool") != dst || !d.verifyBlob(dst, "b-repair", digest("heal"), 4) ||
		d.one("select pool from blobs where id='c-new'").s("pool") != src ||
		p.n("used") != 8 || p.n("reserved") != 0 || p.n("deadBytes") != 0 ||
		d.user(owner).n("used") != 9 || d.reservedQuota(owner) != 4 || d.one("select count(*) n from versions").n("n") != 3 {
		t.Fatalf("repair changed scope, billing or reservation: job=%v pool=%v", st, p)
	}

	t.Run("whole_after_purge", func(t *testing.T) {
		// c-new is the only live primary left on src. Its replica fills the target.
		const target = "full-back"
		d.addPool(target, target, 1, 1)
		must(bulk.WriteFile(target+"/c-new", []byte("x"), 0600))
		d.rows("insert into replicas(blob,pool,keep_until) values('c-new',$1,now()+interval '7 days')", target)
		d.rows("insert into blobs values('a-gone',$1,3,$2)", src, digest("old"))
		d.rows("insert into files(id,owner,name,kind,author) values('a-gone',$1,'old','file',$1)", owner)
		d.rows("insert into versions(id,file,blob,author) values('a-gone','a-gone','a-gone',$1)", owner)
		must(bulk.WriteFile(src+"/a-gone", []byte("old"), 0600))
		must(bulk.WriteFile("default/a-gone", []byte("old"), 0600))
		until := d.one(`insert into replicas(blob,pool,keep_until) values('a-gone','default',now()+interval '7 days')
			returning keep_until`).s("keep_until")
		for _, suffix := range []string{"a-gone", "a-gone/purge"} {
			if r := callDrive("DELETE", "/api/v1/files/"+suffix, user, nil, nil); r.Code != 204 {
				t.Fatalf("%s: HTTP %d", suffix, r.Code)
			}
		}
		retained := func() bool {
			return d.one("select pool from blobs where id='a-gone'").s("pool") == src &&
				d.one("select id from versions where blob='a-gone'") == nil &&
				d.one("select blob from replicas where blob='a-gone' and pool<>'default'") == nil &&
				d.one("select keep_until from replicas where blob='a-gone' and pool='default' and keep_until>now()").s("keep_until") == until
		}
		_, _, pools := d.snapshotPools()
		if e := pools[target]; e == nil || !e.healthyForWrite || e.canWrite || e.used != 1 || e.budget != 1 || until == "" || !retained() {
			t.Fatal("expected a full local target and a purged source pinned only by a third pool")
		}
		r := callDrive("POST", "/api/v1/admin/pools/"+src+"/migrate", admin,
			strings.NewReader(jsonStr(M{"targetId": target})), map[string]string{"Content-Type": "application/json"})
		if r.Code != 200 {
			t.Fatalf("queue whole migration to full target: HTTP %d", r.Code)
		}
		j := decodeJSON(t, r)
		if j.s("status") != "queued" || j.has("migrationScope") || j.n("remaining") != 1 || j.n("remainingBytes") != 1 {
			t.Fatalf("unexpected whole-pool queue receipt: %v", j)
		}
		step()
		step()
		j = d.enrichJob(d.one("select * from jobs where id=$1", j.s("id")))
		if j.s("status") != "done" || j.n("done") != 1 || j.n("trackedObjects") != 1 || j.n("remaining") != 0 ||
			d.one("select object from job_objects where job=$1", j.s("id")).s("object") != "c-new" ||
			d.one("select pool from blobs where id='c-new'").s("pool") != target || !d.verifyBlob(target, "c-new", digest("x"), 1) ||
			!retained() || d.one(poolSQL+" where id=$1", target).n("used") != 1 || d.user(owner).n("used") != 9 {
			t.Fatalf("whole migration changed the retained object or miscounted reuse: %v", j)
		}
	})
}

func TestLocalMigrationReplicaSymlink(t *testing.T) {
	for _, scope := range []string{"whole", "scoped"} {
		t.Run(scope, func(t *testing.T) {
			_, d := setupSharedDriveFixture(t)
			const src, dst, owner = "link-src", "link-dst", "link-owner"
			admin := seedUserSession(d, "link-admin", "superadmin", 64<<20)
			seedUserSession(d, owner, "user", 64<<20)
			d.addPool(src, src, 1<<20, 1)
			d.addPool(dst, dst, 4, 1)
			d.rows("insert into blobs values('item',$1,4,$2)", src, digest("data"))
			d.rows("insert into files(id,owner,name,kind,author) values('item',$1,'item','file',$1)", owner)
			d.rows("insert into versions(id,file,blob,author) values('item','item','item',$1)", owner)
			d.rows("insert into replicas(blob,pool,keep_until) values('item',$1,now()+interval '7 days')", dst)
			must(bulk.WriteFile(src+"/item", []byte("data"), 0600))
			must(bulk.WriteFile(dst+"/item", []byte("data"), 0600))
			body := M{"targetId": dst}
			if scope == "scoped" {
				body = M{"selection": M{"targetId": dst, "kind": "user", "value": owner}}
			}
			r := callDrive("POST", "/api/v1/admin/pools/"+src+"/migrate", admin,
				strings.NewReader(jsonStr(body)), map[string]string{"Content-Type": "application/json"})
			if r.Code != 200 {
				t.Fatalf("queue: HTTP %d", r.Code)
			}
			job := decodeJSON(t, r).s("id")
			step := func() {
				d.rows("begin")
				d.rows("select pg_advisory_xact_lock(915277)")
				d.runJob()
				d.rows("commit")
			}
			state := func() M { return d.enrichJob(d.one("select * from jobs where id=$1", job)) }

			// Following this link would yield the expected size and hash.
			const link = "../" + src + "/item"
			path := filepath.Join(bulk.Name(), dst, "item")
			must(bulk.Rename(dst+"/item", dst+"/saved"))
			must(os.Symlink(link, path))
			step()
			got, err := os.Readlink(path)
			if j := state(); err != nil || got != link || j.s("status") != "failed" || !strings.Contains(j.s("error"), "校验失败") ||
				j.n("done") != 0 || j.n("trackedObjects") != 0 || j.n("remaining") != 1 ||
				d.one("select pool from blobs where id='item'").s("pool") != src || !d.verifyBlob(src, "item", digest("data"), 4) {
				t.Fatalf("invalid replica changed source, link or progress: %v, link=%q (%v)", j, got, err)
			}
			must(bulk.Remove(dst + "/item"))
			must(bulk.Rename(dst+"/saved", dst+"/item"))
			if r := callDrive("POST", "/api/v1/admin/jobs/"+job+"/retry", admin, nil, nil); r.Code != 200 {
				t.Fatalf("retry: HTTP %d", r.Code)
			}
			step()
			step()
			if j := state(); j.s("status") != "done" || j.n("done") != 1 || j.n("trackedObjects") != 1 || j.n("remaining") != 0 ||
				d.one("select pool from blobs where id='item'").s("pool") != dst || !d.verifyBlob(dst, "item", digest("data"), 4) {
				t.Fatalf("same job did not reuse the restored replica exactly once: %v", j)
			}
		})
	}
}
