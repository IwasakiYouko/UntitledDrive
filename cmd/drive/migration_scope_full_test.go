// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"os"
	"strings"
	"testing"
)

func TestPoolMigrationScopeFullLocalReuse(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const src, dst, owner = "full-src", "full-dst", "full-owner"
	admin := seedUserSession(d, "full-admin", "superadmin", 64<<20)
	seedUserSession(d, owner, "user", 64<<20)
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
}
