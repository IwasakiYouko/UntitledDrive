// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestPoolMigrationPlan(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	admin := seedUserSession(d, "plan-admin", "superadmin", 64<<20)
	seedUserSession(d, "plan-owner", "user", 64<<20)
	window := M{"start": "23:00", "end": "01:00", "timezone": "Asia/Shanghai"}
	plan := M{"bytesPerSecond": 1, "window": window}
	for _, tc := range []struct {
		utc  string
		open bool
	}{{"14:59", false}, {"15:00", true}, {"16:59", true}, {"17:00", false}} {
		if d.one("select migration_window_open($1::jsonb,$2::timestamptz) ok",
			jsonStr(plan), "2026-12-30 "+tc.utc+"+00").b("ok") != tc.open {
			t.Fatalf("wrong cross-midnight window at %s UTC", tc.utc)
		}
	}
	const data = "0123456789abc"
	for _, src := range []string{"later", "ready"} {
		d.addPool(src, src, 1<<20, 1)
		d.addPool(src+"-dst", src+"-dst", 1<<20, 1)
		d.rows("insert into blobs values($1,$1,$2,$3)", src, len(data), digest(data))
		d.rows("insert into files(id,owner,name,kind,author) values($1,'plan-owner',$1,'file','plan-owner')", src)
		d.rows("insert into versions(id,file,blob,author) values($1,$1,$1,'plan-owner')", src)
		must(bulk.WriteFile(src+"/"+src, []byte(data), 0600))
	}
	queue := func(src string, body M, want int) M {
		t.Helper()
		r := callDrive("POST", "/api/v1/admin/pools/"+src+"/migrate", admin,
			strings.NewReader(jsonStr(body)), map[string]string{"Content-Type": "application/json"})
		if r.Code != want {
			t.Fatalf("queue %s: got %d, want %d", src, r.Code, want)
		}
		return decodeJSON(t, r)
	}
	body := M{"targetId": "later-dst", "migrationPlan": plan}
	window["end"] = window["start"]
	queue("later", body, 400)
	queue("later", M{"targetId": "later-dst", "migrationPlan": M{"bytesPerSecond": -1}}, 400)
	now := time.Now().UTC()
	window["timezone"] = "UTC"
	window["start"], window["end"] = now.Add(3*time.Hour).Format("15:04"), now.Add(4*time.Hour).Format("15:04")
	later := queue("later", body, 200)
	if !later.b("waitingForWindow") || later.s("status") != "queued" || later.has("migrationScope") {
		t.Fatalf("whole-pool job not waiting: %v", later)
	}
	ready := queue("ready", M{"selection": M{"targetId": "ready-dst", "kind": "user", "value": "plan-owner"},
		"migrationPlan": M{"bytesPerSecond": 1}}, 200)
	step := func() {
		// Backdate both jobs by more than a tick. The older closed job
		// must yield, and unused credit must not build up beyond one tick.
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915277)")
		d.rows("update jobs set updated=now()-interval '2 hours' where id=$1", later.s("id"))
		d.rows("update jobs set updated=now()-interval '1 hour' where id=$1", ready.s("id"))
		d.runJob()
		d.rows("commit")
	}
	state := func(j M) M { return d.enrichJob(d.one("select * from jobs where id=$1", j.s("id"))) }
	step() // Commit the reservation before writing the first segment.
	step()
	part := d.one("select * from migration_parts where job=$1", ready.s("id"))
	_, _, pools := d.snapshotPools()
	if pools["ready-dst"].reserved != 13 || pools["ready-dst"].unwritten != 3 ||
		part.n("pos") != 10 || state(ready).n("done") != 0 || !d.verifyBlob("ready", "ready", digest(data), 13) ||
		d.one("select job from migration_parts where job=$1", later.s("id")) != nil {
		t.Fatalf("copy not bounded to one tick: %v", part)
	}
	prefix, err := bulk.ReadFile("ready-dst/" + part.s("name"))
	if err != nil || string(prefix) != data[:10] {
		t.Fatalf("wrong staged bytes: %q, %v", prefix, err)
	}
	step()
	step()
	_, _, pools = d.snapshotPools()
	if j := state(ready); pools["ready-dst"].reserved != 0 || j.s("status") != "done" || j.n("done") != 1 || j.n("trackedObjects") != 1 ||
		!d.verifyBlob("ready-dst", "ready", digest(data), 13) || d.one("select job from migration_parts") != nil {
		t.Fatalf("scoped copy did not resume: %v", j)
	}
	// Model the open half of the same daily cycle without waiting for wall time.
	window["start"], window["end"] = now.Add(-time.Hour).Format("15:04"), now.Add(time.Hour).Format("15:04")
	d.rows(`update jobs set "migrationPlan"=$2::jsonb where id=$1`, later.s("id"), jsonStr(plan))
	step() // Whole-pool reservation.
	step()
	step()
	step()
	if j := state(later); j.has("waitingForWindow") || j.s("status") != "done" || j.n("done") != 1 ||
		!d.verifyBlob("later-dst", "later", digest(data), 13) || d.user("plan-owner").n("used") != 26 {
		t.Fatalf("whole-pool copy did not resume: %v", j)
	}
}

// Exercise the real segment writer. Roll back its SQL progress after fsync,
// keeping the same disk state a process exit before COMMIT would leave.
func TestMigrationPartInterrupted(t *testing.T) {
	for _, tc := range []struct {
		name string
		pos  int64
	}{{"first", 0}, {"resume", 10}} {
		t.Run(tc.name, func(t *testing.T) {
			_, d := setupSharedDriveFixture(t)
			admin := seedUserSession(d, "plan-admin", "superadmin", 64<<20)
			seedUserSession(d, "plan-owner", "user", 64<<20)
			const data = "0123456789abcdefghijfinal"
			const size = int64(len(data))
			d.addPool("dst", "dst", size, 1)
			d.rows("insert into blobs values('item','default',$1,$2)", size, digest(data))
			d.rows("insert into files(id,owner,name,kind,author) values('item','plan-owner','item','file','plan-owner')")
			d.rows("insert into versions(id,file,blob,author) values('item','item','item','plan-owner')")
			must(bulk.WriteFile("default/item", []byte(data), 0600))
			job := id()
			d.rows(`insert into jobs(id,kind,source,target,tracked,"migrationPlan")
				values($1,'migrate','default','dst',true,'{"bytesPerSecond":1}')`, job)
			part := func() M { return d.one("select * from migration_parts where job=$1", job) }
			step := func(rollback bool) {
				t.Helper()
				d.rows("begin")
				d.rows("select pg_advisory_xact_lock(915277)")
				d.rows("update jobs set updated=now()-interval '1 hour' where id=$1", job)
				d.runJob()
				if rollback {
					p := part()
					d.rows("rollback")
					if p.n("pos") != tc.pos+10 {
						t.Fatalf("interruption point was not reached: %d", p.n("pos"))
					}
				} else {
					d.rows("commit")
				}
			}
			step(false)
			intent := part()
			path := "dst/" + intent.s("name")
			if _, err := bulk.Lstat(path); intent == nil || !os.IsNotExist(err) {
				t.Fatal("expected a committed reservation before file creation")
			}
			if tc.pos > 0 {
				step(false)
			}
			step(true)
			st, err := bulk.Lstat(path)
			if err != nil || st.Size() != tc.pos+10 || part().s("ticket") != intent.s("ticket") || part().n("pos") != tc.pos {
				t.Fatal("lost ownership or advanced past the committed offset")
			}
			_, _, pools := d.snapshotPools()
			if pools["dst"].reserved != size || pools["dst"].unwritten != size-st.Size() {
				t.Fatal("uncommitted suffix was omitted or reserved twice")
			}
			if tc.pos == 0 {
				// Cancellation leaves the only retirement blocker on this pool.
				d.rows("update pools set status='readonly' where id='dst'")
				if r := callDrive("POST", "/api/v1/admin/jobs/"+job+"/cancel", admin, nil, nil); r.Code != 200 {
					t.Fatalf("cancel: HTTP %d", r.Code)
				}
				clean := func() {
					d.rows("begin")
					d.rows("select pg_advisory_xact_lock(915277)")
					d.cleanMigrationParts()
					d.rows("commit")
				}
				clean()
				retire := d.poolRetireCheck("dst")
				if got, err := bulk.Lstat(path); err != nil || !os.SameFile(st, got) || retire.b("ready") || retire.n("migrationParts") != 1 {
					t.Fatal("read-only target was changed or allowed to retire")
				}
				d.rows("update pools set status='active' where id='dst'")
				clean()
				if _, err := bulk.Lstat(path); !os.IsNotExist(err) || part() != nil || !d.poolRetireCheck("dst").b("ready") ||
					!d.verifyBlob("default", "item", digest(data), size) {
					t.Fatal("writable cleanup did not release just the private file")
				}
				return
			}

			// A replacement with identical bytes and length is not ours.
			must(bulk.Rename(path, path+".saved"))
			must(bulk.WriteFile(path, []byte(data[:st.Size()]), 0600))
			step(false)
			failed := d.one("select status,error,done from jobs where id=$1", job)
			_, _, pools = d.snapshotPools()
			if got, err := bulk.ReadFile(path); err != nil || string(got) != data[:st.Size()] || failed.s("status") != "failed" ||
				!strings.Contains(failed.s("error"), "临时文件身份") || failed.n("done") != 0 || pools["dst"].reserved != size {
				t.Fatal("replacement was used, changed or lost its reservation")
			}
			must(bulk.Remove(path))
			must(bulk.Rename(path+".saved", path))
			if r := callDrive("POST", "/api/v1/admin/jobs/"+job+"/retry", admin, nil, nil); r.Code != 200 {
				t.Fatalf("retry: HTTP %d", r.Code)
			}
			// Poison the uncommitted suffix. A restart from zero could only
			// produce ten bytes this tick. Reusing the suffix would keep '!'.
			f, err := bulk.OpenFile(path, os.O_WRONLY, 0)
			must(err)
			_, err = f.WriteAt([]byte("!"), tc.pos)
			must(err)
			must(f.Close())
			step(false)
			after, err := bulk.Lstat(path)
			must(err)
			if got, err := bulk.ReadFile(path); err != nil || !os.SameFile(st, after) ||
				string(got) != data[:20] || part().n("pos") != 20 {
				t.Fatal("did not resume the confirmed prefix on the original inode")
			}
			step(false)
			step(false)
			_, _, pools = d.snapshotPools()
			if done := d.one("select status,done from jobs where id=$1", job); done.s("status") != "done" || done.n("done") != 1 ||
				part() != nil || !d.verifyBlob("dst", "item", digest(data), size) || pools["dst"].reserved != 0 ||
				pools["dst"].used != size || d.user("plan-owner").n("used") != size {
				t.Fatal("recovered migration lost data or charged twice")
			}
		})
	}
}

func TestMigrationPackedRepairInterrupted(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	admin := seedUserSession(d, "plan-admin", "superadmin", 64<<20)
	seedUserSession(d, "plan-owner", "user", 64<<20)
	const data, path = "0123456789abc", "dst/item"
	const size = int64(len(data))
	const retired = size + packHeaderSize
	d.addPool("dst", "dst", size+retired, 1)
	d.rows("insert into blobs values('item','default',$1,$2)", size, digest(data))
	d.rows("insert into files(id,owner,name,kind,author) values('item','plan-owner','item','file','plan-owner')")
	d.rows("insert into versions(id,file,blob,author) values('item','item','item','plan-owner')")
	must(bulk.WriteFile("default/item", []byte(data), 0600))
	d.rows("insert into replicas(blob,pool) values('item','dst')")
	if !(&request{db: d}).packBytes("dst", "item", []byte(data), digest(data)) {
		t.Fatal("expected a packed replica")
	}
	entry := d.one("select pack,start_pos from pack_entries where pool='dst' and blob='item'")
	f, err := bulk.OpenFile("dst/packs/"+entry.s("pack"), os.O_WRONLY, 0)
	must(err)
	_, err = f.WriteAt([]byte("!"), entry.n("start_pos")+packHeaderSize)
	must(err)
	must(f.Close())
	job := id()
	d.rows(`insert into jobs(id,kind,source,target,tracked,"migrationPlan")
		values($1,'migrate','default','dst',true,'{"bytesPerSecond":1}')`, job)
	step := func(rollback bool) {
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915277)")
		d.rows("update jobs set updated=now()-interval '1 hour' where id=$1", job)
		d.runJob()
		if rollback {
			d.rows("rollback")
		} else {
			d.rows("commit")
		}
	}
	step(false) // Reservation.
	step(false) // Confirm the first ten bytes.
	step(true)  // Keep the published inode but roll back the pack retirement and switch.
	st, err := bulk.Lstat(path)
	must(err)
	_, _, pools := d.snapshotPools()
	if st.Size() != size || d.one("select pos from migration_parts where job=$1", job).n("pos") != 10 ||
		pools["dst"].reserved != retired || pools["dst"].unwritten != 0 || pools["dst"].deadBytes != 0 ||
		d.one("select pool from blobs where id='item'").s("pool") != "default" || !d.verifyBlob("default", "item", digest(data), size) {
		t.Fatal("wrong rollback state after publishing the repair")
	}

	// Equal content alone must not authorize the switch.
	must(bulk.Rename(path, path+".saved"))
	must(bulk.WriteFile(path, []byte(data), 0600))
	step(false)
	if j := d.one("select status,done from jobs where id=$1", job); j.s("status") != "failed" || j.n("done") != 0 ||
		d.one("select pool from blobs where id='item'").s("pool") != "default" {
		t.Fatal("unowned replacement accepted")
	}
	must(bulk.Rename(path, path+".other"))
	must(bulk.Rename(path+".saved", path))
	if r := callDrive("POST", "/api/v1/admin/jobs/"+job+"/retry", admin, nil, nil); r.Code != 200 {
		t.Fatalf("retry: HTTP %d", r.Code)
	}
	step(false)
	step(false)
	_, _, pools = d.snapshotPools()
	got, err := bulk.Lstat(path)
	if j := d.one("select status,done from jobs where id=$1", job); j.s("status") != "done" || j.n("done") != 1 ||
		err != nil || !os.SameFile(st, got) || !d.verifyBlob("dst", "item", digest(data), size) ||
		d.one("select pool from blobs where id='item'").s("pool") != "dst" || d.one("select job from migration_parts where job=$1", job) != nil ||
		d.one("select blob from replicas where pool='default' and blob='item' and keep_until>now()") == nil ||
		pools["dst"].reserved != 0 || pools["dst"].used != size || pools["dst"].deadBytes != retired || d.user("plan-owner").n("used") != size {
		t.Fatal("repair did not recover the original inode and settle once")
	}
}
