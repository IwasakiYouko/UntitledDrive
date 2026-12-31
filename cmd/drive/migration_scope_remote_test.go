// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"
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
	if whole {
		otherPool = "default"
	}
	seed(otherPool, "other", "x")
	d.rows("insert into replicas(blob,pool) values('other',$1)", dst)
	d.rows("update transfers set status='failed' where pool=$1 and object='other'", dst)
	other := d.one("select remote_name from transfers where pool=$1 and object='other'", dst).s("remote_name")
	var stored []byte
	var storedKey, corruptKey, oversizedKey string
	var readbacks, mismatches, overflows int
	reject := true
	remoteExec = func(got profile, op, name string, file *os.File, out io.Writer) (string, int) {
		want := p
		if !whole && op == "PUT" {
			want.migrationRate = 1024
		}
		if got != want || name == other {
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
			storedKey = name
		} else if op == "GET" {
			if stored == nil || name != storedKey {
				return "404", 22
			}
			if name == oversizedKey {
				if n, err := out.Write(stored); err != nil || n != len(stored) {
					t.Fatal("expected the exact-size prefix to fit")
				}
				if n, err := out.Write([]byte("!")); n != 0 || err != io.ErrShortWrite {
					t.Fatal("extra byte was not rejected immediately")
				}
				overflows++
				return "200", 23 // curl reports a failed output write.
			}
			if name == corruptKey {
				mismatches++
				_, _ = io.WriteString(out, "dAta") // Correct length, wrong SHA-256.
				return "200", 0
			}
			readbacks++
			_, _ = out.Write(stored)
		} else {
			t.Fatalf("unexpected operation %s", op)
		}
		return "200", 0
	}
	request := M{"selection": M{"targetId": dst, "kind": "larger", "value": "1"},
		"migrationPlan": M{"bytesPerSecond": 1024}}
	if whole {
		request = M{"targetId": dst}
	}
	preview := func(wantBlobs int64) M {
		t.Helper()
		params := "kind=larger&value=1"
		if whole {
			params = "kind=all"
		}
		r := callDrive("GET", "/api/v1/admin/pools?estimateSource="+src+"&estimateTarget="+dst+"&"+params, admin, nil, nil)
		if r.Code != 200 {
			t.Fatalf("migration preview: HTTP %d", r.Code)
		}
		result := decodeJSON(t, r)
		// The estimate filters objects, but the retirement count must not.
		got := int64(-1)
		items, _ := result["items"].([]any)
		for _, raw := range items {
			item, _ := raw.(map[string]any)
			if item["id"] == src {
				retire, _ := item["retire"].(map[string]any)
				got = M(retire).n("blobs")
			}
		}
		if got != wantBlobs {
			t.Fatalf("source retirement count: got %d, want %d", got, wantBlobs)
		}
		estimate, _ := result["migrationEstimate"].(map[string]any)
		return M(estimate)
	}
	primaries := int64(2)
	if whole {
		primaries = 1 // The unrelated object starts in a different pool.
	}
	if e := preview(primaries); e.n("objects") != 1 || e.n("writeBytes") != 4 || e.n("reusableBytes") != 0 {
		t.Fatalf("wrong initial target traffic inputs: %v", e)
	}
	next, latePool := "late", dst
	total, versions := int64(9), int64(3)
	if !whole {
		// Leave one selected object after the first verified switch.
		seed(src, "tail", "tail")
		next, latePool = "tail", src
		total, versions = 13, 4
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
			d.one("select object from migration_pending where job=$1 and object='move'", job) == nil ||
			d.one("select object from job_objects where job=$1", job) != nil ||
			d.one(poolSQL+" where id=$1", dst).n("used") != 5 || d.user(owner).n("used") != total {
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
	if j := step(); j.has("estimatedSeconds") || j.has("migrationScope") == whole || j.s("status") != "queued" || j.n("done") != 0 ||
		j.n("remaining") != 2 || j.n("remotePending") != 1 {
		t.Fatalf("staging counted as completed migration: %v", j)
	}
	checkSource()

	if e := preview(versions); e.n("objects") != versions-1 || e.has("writeBytes") || e.has("reusableBytes") {
		t.Fatalf("pending transfer treated as predictable traffic: %v", e)
	}

	// Advance just this expiry. The job runs before GC, as in the worker.
	oldKey := d.one("select remote_name from transfers where pool=$1 and object='move'", dst).s("remote_name")
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	d.rows("update replicas set keep_until=now() where pool=$1 and blob='move'", dst)
	// Exercise the real retention trigger, then restore the immediate GC path.
	d.rows("savepoint held_expiry")
	d.rows(`update settings set vals=vals || '{"enabled":true,"retainDays":14}'::jsonb where section='backup'`)
	d.expireReplicas()
	d.runJob()
	d.rows(`update settings set vals=vals || '{"enabled":false}'::jsonb where section='backup'`)
	waitReceipt := func() M {
		j := d.enrichJob(d.one("select * from jobs where id=$1", job))
		if j.has("estimatedSeconds") {
			t.Fatal("cleanup wait must not have a completion estimate")
		}
		wait, _ := j["replicaCleanupWait"].(M)
		return wait
	}
	eligible := d.one("select eligible from garbage where pool=$1 and object='move' and eligible>now()", dst)
	if w := waitReceipt(); w.s("reason") != "backup_retention" || eligible == nil || w.s("eligibleAt") != eligible.s("eligible") {
		t.Fatalf("missing backup retention deadline for this replica: %v", w)
	}
	d.rows("rollback to savepoint held_expiry")
	d.expireReplicas()
	d.runJob()
	d.rows("commit")
	if d.one("select status from jobs where id=$1", job).s("status") != "queued" ||
		d.one("select blob from replicas where pool=$1 and blob='move'", dst) != nil ||
		d.one("select remote_name from transfers where pool=$1 and object='move'", dst).s("remote_name") != oldKey {
		t.Fatal("migration did not wait for the expiring transfer to be collected")
	}
	if w := waitReceipt(); w.s("reason") != "pending" || w.has("eligibleAt") {
		t.Fatalf("ordinary cleanup must not imply backup retention: %v", w)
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
	if j := step(); j.has("replicaCleanupWait") || j.s("status") != "queued" || j.n("done") != 0 || j.n("remotePending") != 1 ||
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
	if !whole {
		// Window closes after staging but before a remote worker claims it.
		now := time.Now().UTC()
		window := M{"timezone": "UTC", "start": now.Add(time.Hour).Format("15:04"), "end": now.Add(2*time.Hour).Format("15:04")}
		d.rows("begin")
		d.rows(`update jobs set "migrationPlan"=jsonb_set("migrationPlan",'{window}',$2::jsonb) where id=$1`, job, jsonStr(window))
		d.rows("update transfers set retry_at=now() where pool=$1 and object='move'", dst)
		d.push()
		attempts := d.one("select attempts from transfers where pool=$1 and object='move'", dst).n("attempts")
		d.rows("rollback")
		if attempts != 0 {
			t.Fatal("remote worker claimed a replica outside the migration window")
		}
	}
	for range 3 {
		push("move")
	}
	retry := func(reason string) {
		t.Helper()
		if j := step(); j.s("status") != "failed" || j.s("error") != reason || j.n("remoteFailed") != 1 || j.n("done") != 0 {
			t.Fatalf("failed transfer lost attribution: %v", j)
		}
		checkSource()
		if r := callDrive("POST", "/api/v1/admin/jobs/"+job+"/retry", admin, nil, nil); r.Code != 200 {
			t.Fatalf("retry: HTTP %d", r.Code)
		}
	}
	retry(remoteMigrationFailed)
	reject = false
	// A successful PUT followed by corrupt readbacks must not switch the source.
	corruptKey = d.one("select remote_name from transfers where pool=$1 and object='move'", dst).s("remote_name")
	for range 3 {
		push("move")
	}
	if mismatches != 3 || string(stored) != "data" {
		t.Fatal("expected a successful upload and three bad readbacks")
	}
	if r := callDrive("GET", "/api/v1/files/move/download", user, nil, nil); r.Code != 200 || r.Body.String() != "data" {
		t.Fatal("source unreadable after corrupt readback")
	}
	retry(remoteMigrationMismatch)
	if d.one("select from transfers where pool=$1 and object='move' and status='queued' and remote_name<>$2 and not readback_mismatch", dst, corruptKey) == nil {
		t.Fatal("retry did not isolate the failed receipt")
	}
	oversizedKey = d.one("select remote_name from transfers where pool=$1 and object='move'", dst).s("remote_name")
	for range 3 {
		push("move")
	}
	if overflows != 3 {
		t.Fatal("expected three oversized readbacks")
	}
	retry(remoteMigrationMismatch)
	push("move")
	if e := preview(versions); e.n("objects") != versions-1 || e.n("writeBytes") != total-5 || e.n("reusableBytes") != 4 {
		t.Fatalf("verified replica counted as a new upload: %v", e)
	}
	checkSource()
	step()
	j := step()
	if string(stored) != "data" || readbacks != 1 {
		t.Fatal("first object not verified exactly once")
	}
	if j.s("status") != "queued" || j.n("done") != 1 || j.n("remaining") != 1 || j.n("remotePending") != 1 || j.n("estimatedSeconds") <= 0 {
		t.Fatalf("expected a fresh estimate after the verified switch: %v", j)
	}
	// Model an old enqueue and a switch transaction that began before the
	// receipt transaction. Neither duration belongs to the actual PUT.
	readProgress := func() M { return d.enrichJob(d.one("select * from jobs where id=$1", job)) }
	d.rows("begin")
	d.rows("update jobs set created=created-interval '1 day' where id=$1", job)
	d.rows("update job_objects set created=created-interval '1 hour' where job=$1", job)
	if readProgress().n("estimatedSeconds") != j.n("estimatedSeconds") {
		t.Fatal("idle time or transaction start order changed the measured rate")
	}
	d.rows("update jobs set status='paused' where id=$1", job)
	if got := readProgress(); got.has("estimatedSeconds") || got.has("estimateValidForMs") {
		t.Fatal("paused migration kept its estimate")
	}
	d.rows("update jobs set status='queued' where id=$1", job)
	if readProgress().n("estimatedSeconds") != j.n("estimatedSeconds") {
		t.Fatal("resume lost a fresh sample")
	}
	d.rows("update pools set marker='offline' where id=$1", dst)
	if got := readProgress(); got.has("estimatedSeconds") || got.has("estimateValidForMs") {
		t.Fatal("offline target kept its estimate")
	}
	d.rows("rollback")
	d.rows("begin")
	d.rows("update transfers set remote_name=remote_name||'x' where pool=$1 and object='move'", dst)
	if got := readProgress(); got.has("estimatedSeconds") || got.has("estimateValidForMs") {
		t.Fatal("a different transfer inherited the sample")
	}
	d.rows("rollback")
	sample := recentMigrationSample(job)
	// Age the same receipt and bound its remaining lifetime across the query.
	sample.finished = time.Now().Add(-migrationSampleAge / 3)
	rememberMigrationSample(job, sample)
	deadline := sample.finished.Add(migrationSampleAge)
	upperMs := time.Until(deadline).Milliseconds()
	got := readProgress()
	lowerMs := time.Until(deadline).Milliseconds()
	if ms := got.n("estimateValidForMs"); got.n("estimatedSeconds") != j.n("estimatedSeconds") || ms <= 0 || ms < lowerMs || ms > upperMs {
		t.Fatalf("expected unchanged estimate with %d..%d ms left: %v", lowerMs, upperMs, got)
	}
	sample.finished = time.Now().Add(-migrationSampleAge)
	rememberMigrationSample(job, sample)
	if got := readProgress(); got.has("estimatedSeconds") || got.has("estimateValidForMs") {
		t.Fatal("stale upload sample still displayed")
	}
	push(next)
	switched := step()
	if st := d.jobRemoteTransferStats(switched); st.verifiedBytes != 4 || st.sampleDuration <= 0 {
		t.Fatal("fresh transfer did not restore timing or included bytes from another receipt")
	}
	j = step()
	if string(stored) != next || readbacks != 2 {
		t.Fatal("second object not verified exactly once")
	}
	if j.s("status") != "done" || j.n("done") != 2 || j.n("trackedObjects") != 2 ||
		d.one("select object from migration_pending where job=$1", job) != nil ||
		d.one("select pool from blobs where id='move'").s("pool") != dst ||
		d.one("select pool from blobs where id='other'").s("pool") != otherPool ||
		d.one("select pool from blobs where id='late'").s("pool") != latePool ||
		d.one("select object from transfers where pool=$1 and object='other' and status='failed' and remote_name=$2", dst, other) == nil ||
		d.one("select blob from replicas where pool=$1 and blob='move' and keep_until>now()", src) == nil ||
		d.one(poolSQL+" where id=$1", dst).n("used") != 9 || d.user(owner).n("used") != total || d.reservedQuota(owner) != 0 ||
		d.one("select count(*) n from versions").n("n") != versions {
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

// Exercise the shared SMB/NFS retry path with an isolated directory and
// synthetic filesystem type. Writes, readbacks and unlink use the mount code.
func TestMountedMigrationExpiryRetry(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const src, dst, owner = "retry-src", "retry-dst", "retry-owner"
	user := seedUserSession(d, owner, "user", 64<<20)
	prevProfiles, prevStat := profiles, statPoolFS
	t.Cleanup(func() { profiles, statPoolFS = prevProfiles, prevStat })
	p := profile{Driver: "smb", Mount: t.TempDir(), Approved: true}
	profiles = map[string]profile{"mounted": p}
	statPoolFS = func(path string) (fsStats, error) {
		if path == p.Mount {
			return fsStats{dev: 901, fsType: 0xff534d42, free: 64 << 20, rawWritable: 64 << 20}, nil
		}
		return prevStat(path)
	}
	d.addPool(src, src, 1<<20, 1)
	d.addPool(dst, dst, 1<<20, 1)
	marker := d.one("update pools set driver='smb',profile='mounted',endpoint_id=$1 where id=$2 returning marker", p.identity(), dst)
	must(os.WriteFile(p.Mount+"/drive-"+dst, []byte(marker.s("marker")), 0600))
	seed := func(obj, body string) {
		d.rows("insert into blobs values($1,$2,$3,$4)", obj, src, len(body), digest(body))
		d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$1,'file',$2)", obj, owner)
		d.rows("insert into versions(id,file,blob,author) values($1,$1,$1,$2)", obj, owner)
		d.rows("insert into replicas(blob,pool,keep_until) values($1,$2,now()+interval '7 days')", obj, dst)
		must(bulk.WriteFile(src+"/"+obj, []byte(body), 0600))
		must(bulk.WriteFile(dst+"/"+obj, []byte(body), 0600))
	}
	seed("move", "data")
	seed("other", "x")
	other := d.one("update transfers set status='failed' where pool=$1 and object='other' returning remote_name", dst)
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	job := d.queueScopedMigration(src, dst, M{"kind": "larger", "value": "1"}, false).s("id")
	d.rows("commit")
	step := func() M {
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915277)")
		d.expireReplicas()
		d.runJob()
		d.rows("commit")
		return d.one("select status,done from jobs where id=$1", job)
	}
	push := func() M {
		d.rows("begin")
		d.rows("update transfers set retry_at=now() where pool=$1 and object='move'", dst)
		d.push()
		d.rows("commit")
		return d.one("select remote_name,status,attempts from transfers where pool=$1 and object='move'", dst)
	}
	step()
	old := d.one("select remote_name from transfers where pool=$1 and object='move'", dst).s("remote_name")
	must(os.WriteFile(p.Mount+"/"+old, []byte("unrelated"), 0600)) // O_EXCL makes the first upload fail.
	if tr := push(); tr.s("status") != "queued" || tr.n("attempts") != 1 {
		t.Fatal("expected a pending retry")
	}
	d.rows("update replicas set keep_until=now() where pool=$1 and blob='move'", dst)
	if j := step(); j.s("status") != "queued" ||
		d.one("select remote_name from migration_expiries where job=$1 and not collected", job).s("remote_name") != old {
		t.Fatal("expiry did not capture the original pending key")
	}
	tr := push()
	key := tr.s("remote_name")
	if tr.s("status") != "done" || key == old ||
		d.one("select remote_name from migration_expiries where job=$1 and not collected", job).s("remote_name") != key {
		t.Fatal("verified retry did not move its expiry binding")
	}
	if j := step(); j.s("status") != "queued" || j.n("done") != 0 || d.one("select pool from blobs where id='move'").s("pool") != src {
		t.Fatal("expired receipt promoted or blocked the object")
	}
	// A stale expiry must not remove a replacement at either location.
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	d.rows("update migration_expiries set remote_name=$2 where job=$1", job, old)
	_, failed := d.collectGarbageItemLocked(dst, "move")
	d.rows("rollback")
	data, err := os.ReadFile(p.Mount + "/" + key)
	if !failed || err != nil || string(data) != "data" || !localStagingBlobExists(dst, "move") {
		t.Fatal("stale expiry affected the replacement")
	}
	d.collectPoolGarbage(dst)
	if _, err := os.Stat(p.Mount + "/" + key); !os.IsNotExist(err) {
		t.Fatal("verified expired retry was not collected")
	}
	step()
	if tr := push(); tr.s("status") != "done" || tr.s("remote_name") == key || tr.s("remote_name") == old {
		t.Fatal("replacement did not get an independent verified receipt")
	}
	step()
	data, err = os.ReadFile(p.Mount + "/" + old)
	if j := step(); j.s("status") != "done" || j.n("done") != 1 || err != nil || string(data) != "unrelated" ||
		d.one("select pool from blobs where id='move'").s("pool") != dst ||
		d.one("select remote_name from transfers where pool=$1 and object='other' and status='failed'", dst).s("remote_name") != other.s("remote_name") ||
		d.user(owner).n("used") != 5 || d.one(poolSQL+" where id=$1", dst).n("used") != 5 {
		t.Fatalf("unexpected switch, unrelated transfer or accounting: %v", j)
	}

	// Skip a waiting item after a new version crosses its date cutoff.
	// Cancellation keeps the history, and GC still needs the old name.
	admin := seedUserSession(d, "retry-admin", "superadmin", 64<<20)
	post := func(path string, body M, want int) M {
		t.Helper()
		r := callDrive("POST", "/api/v1/admin/"+path, admin, strings.NewReader(jsonStr(body)), map[string]string{"Content-Type": "application/json"})
		if r.Code != want {
			t.Fatalf("%s: HTTP %d", path, r.Code)
		}
		if want == 204 {
			return nil
		}
		return decodeJSON(t, r)
	}
	waitFailed := func(obj string, selection M) {
		t.Helper()
		job = post("pools/"+src+"/migrate", M{"selection": selection}, 200).s("id")
		if j := step(); j.s("status") != "failed" {
			t.Fatalf("expected failed replica: %v", j)
		}
		d.rows("update replicas set keep_until=now() where pool=$1 and blob=$2", dst, obj)
		step()
	}
	d.rows("update versions set created='2000-01-01' where id='other'")
	waitFailed("other", M{"targetId": dst, "kind": "before", "value": "2001-01-01", "timezone": "UTC"})
	skipped := job
	d.rows("insert into versions(id,file,blob,author,created) values('later','other','other',$1,'2002-01-01')", owner)
	post("jobs/"+job+"/retry", M{}, 200)
	step()
	if j := post("jobs/"+job+"/cancel", M{}, 200); j.n("skippedDateChanged") != 1 || j.n("done") != 0 ||
		d.one("select remote_name from migration_expiries where job=$1 and not collected", job).s("remote_name") != other.s("remote_name") {
		t.Fatal("skip lost its history or dropped the pending GC guard")
	}
	// A later job must explain the old queue entry, never claim it as its own.
	job = post("pools/"+src+"/migrate", M{"targetId": dst}, 200).s("id")
	checkBlocked := func(reason string) {
		t.Helper()
		d.runJob()
		j := d.enrichJob(d.one("select * from jobs where id=$1", job))
		if j.s("status") != "failed" || j.s("error") != reason || j.n("done") != 0 || j.has("replicaCleanupWait") ||
			d.one("select pool from blobs where id='other'").s("pool") != src ||
			d.one("select remote_name from transfers where pool=$1 and object='other' and status='failed'", dst).s("remote_name") != other.s("remote_name") {
			t.Fatalf("wrong prior cleanup failure or changed source/transfer: %v", j)
		}
	}
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	d.rows("savepoint wrong_key")
	d.rows("update migration_expiries set remote_name=$2 where job=$1", skipped, old)
	checkBlocked(remoteMigrationMissing)
	d.rows("rollback to savepoint wrong_key")
	checkBlocked(remoteMigrationCleanup)
	d.rows("commit")
	post("jobs/"+job+"/cancel", M{}, 200)

	job = post("pools/"+src+"/migrate", M{"selection": M{"targetId": dst, "kind": "user", "value": owner}}, 200).s("id")
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	// Simulate the deadline set by protect_garbage without delaying the rest of the fixture.
	d.rows("update garbage set eligible=now()+interval '1 day' where pool=$1 and object='other'", dst)
	checkBlocked(remoteMigrationBackup)
	d.rows("rollback")
	post("jobs/"+job+"/cancel", M{}, 200)
	d.collectPoolGarbage(dst)
	if d.one("select job from migration_expiries where job=$1", skipped) != nil {
		t.Fatal("collected expiry survived a skipped item")
	}

	// A later job on the same pair can rotate its failed key via pool retry.
	stable := require(d.one("select remote_name from transfers where pool=$1 and object='move' and status='done'", dst))
	must(bulk.WriteFile(dst+"/other", []byte("x"), 0600))
	d.rows("insert into replicas(blob,pool,keep_until) values('other',$1,now()+interval '7 days')", dst)
	prior := require(d.one("update transfers set status='failed' where pool=$1 and object='other' returning remote_name", dst))
	waitFailed("other", M{"targetId": dst, "kind": "user", "value": owner})
	post("pools/"+dst+"/retry", M{}, 204)
	if d.one(`select e.job from migration_expiries e join transfers t using(pool,object,remote_name)
		where e.job=$1 and e.object='other' and not e.collected and t.status='queued' and t.remote_name<>$2`, job, prior.s("remote_name")) == nil {
		t.Fatal("manual rotation did not follow the exact expired transfer")
	}
	post("jobs/"+job+"/retry", M{}, 200)
	step()
	d.collectPoolGarbage(dst)
	step()
	d.rows("begin")
	d.push()
	d.rows("commit")
	step()
	if j := step(); j.s("status") != "done" || j.n("done") != 1 ||
		d.one("select pool from blobs where id='other'").s("pool") != dst ||
		d.one("select remote_name from transfers where pool=$1 and object='move' and status='done'", dst).s("remote_name") != stable.s("remote_name") ||
		d.one("select skip_reason from migration_pending where job=$1 and object='other'", skipped).s("skip_reason") != "date_changed" ||
		d.user(owner).n("used") != 6 || d.one(poolSQL+" where id=$1", dst).n("used") != 5 {
		t.Fatalf("manual retry changed unrelated state or accounting: %v", j)
	}

	// A copy can rebuild the skipped replica before its first GC pass.
	rebuild := func(obj string) (string, string) {
		t.Helper()
		seed(obj, "y")
		d.rows("update versions set created='2000-01-01' where id=$1", obj)
		first := require(d.one("update transfers set status='failed' where pool=$1 and object=$2 returning remote_name", dst, obj))
		waitFailed(obj, M{"targetId": dst, "kind": "before", "value": "2001-01-01", "timezone": "UTC"})
		skip := job
		d.rows("insert into versions(id,file,blob,author) values($1,$2,$2,$3)", "newer-"+obj, obj, owner)
		post("jobs/"+job+"/retry", M{}, 200)
		step()
		post("jobs/"+job+"/cancel", M{}, 200)
		if d.one(`select e.job from migration_expiries e join garbage g using(pool,object)
			where e.job=$1 and e.remote_name=$2 and not e.collected`, skip, first.s("remote_name")) == nil {
			t.Fatal("expected a pending expiry before the copy")
		}
		job = post("pools/"+src+"/replicate", M{"targetId": dst}, 200).s("id")
		step()
		return skip, first.s("remote_name")
	}
	purge := func(obj, skip, rotated string) {
		t.Helper()
		for _, suffix := range []string{"", "/purge"} {
			if r := callDrive("DELETE", "/api/v1/files/"+obj+suffix, user, nil, nil); r.Code != 204 {
				t.Fatalf("remove rebuilt file: HTTP %d", r.Code)
			}
		}
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915277)")
		// Advance only this object's timed source replica after the purge.
		d.rows("update replicas set keep_until=now() where pool=$1 and blob=$2 and keep_until is not null", src, obj)
		d.runStorageMaintenance()
		d.rows("commit")
		d.collectPoolGarbage(dst)
		if _, err := os.Stat(p.Mount + "/" + rotated); !os.IsNotExist(err) || localStagingBlobExists(dst, obj) ||
			d.one("select from garbage where pool=$1 and object=$2 union all select from transfers where pool=$1 and object=$2", dst, obj) != nil ||
			d.one("select skip_reason from migration_pending where job=$1 and object=$2", skip, obj).s("skip_reason") != "date_changed" ||
			d.one("select remote_name from transfers where pool=$1 and object='move' and status='done'", dst).s("remote_name") != stable.s("remote_name") ||
			d.user(owner).n("used") != 6 || d.one(poolSQL+" where id=$1", dst).n("used") != 5 {
			t.Fatalf("%s: subsequent GC blocked or affected skip history, unrelated transfer or accounting", obj)
		}
	}
	skip, first := rebuild("rebuilt")
	d.collectPoolGarbage(dst)
	if d.one("select job from migration_expiries where job=$1", skip) != nil ||
		d.one("select object from garbage where pool=$1 and object='rebuilt'", dst) != nil ||
		d.one(`select from replicas r join transfers t on t.pool=r.pool and t.object=r.blob
			where r.pool=$1 and r.blob='rebuilt' and r.keep_until is null and t.remote_name=$2 and t.status='failed'`, dst, first) == nil ||
		!d.verifyBlob(dst, "rebuilt", digest("y"), 1) || d.user(owner).n("used") != 8 || d.one(poolSQL+" where id=$1", dst).n("used") != 6 {
		t.Fatal("cancelled GC left a guard or changed the rebuilt replica or accounting")
	}
	post("pools/"+dst+"/retry", M{}, 204)
	d.rows("begin")
	d.push()
	d.rows("commit")
	rotated := require(d.one("select remote_name from transfers where pool=$1 and object='rebuilt' and status='done'", dst)).s("remote_name")
	if j := step(); j.s("status") != "done" || j.n("done") != 1 || rotated == first {
		t.Fatalf("rebuilt copy did not finish under a new key: %v", j)
	}
	purge("rebuilt", skip, rotated)

	// A new migration retries the failed copy before its old GC item runs.
	for _, obj := range []string{"before-switch", "after-switch"} {
		skip, first := rebuild(obj)
		if j := step(); j.s("status") != "failed" {
			t.Fatalf("%s: expected failed copy, got %v", obj, j)
		}
		post("jobs/"+job+"/cancel", M{}, 200)
		job = post("pools/"+src+"/migrate", M{"targetId": dst}, 200).s("id")
		if j := step(); j.s("status") != "failed" || j.n("done") != 0 {
			t.Fatalf("%s: missing migration failure: %v", obj, j)
		}
		post("jobs/"+job+"/retry", M{}, 200)
		key := require(d.one(`select t.remote_name from transfers t join migration_expiries e using(pool,object,remote_name)
			join garbage g using(pool,object) where t.pool=$1 and t.object=$2 and t.status='queued'
			and e.job=$3 and not e.collected and t.remote_name<>$4`, dst, obj, skip, first)).s("remote_name")
		if obj == "before-switch" {
			d.collectPoolGarbage(dst)
			if d.one("select job from migration_expiries where job=$1", skip) != nil ||
				d.one("select from garbage where pool=$1 and object=$2", dst, obj) != nil ||
				d.one("select pool from blobs where id=$1", obj).s("pool") != src || !d.verifyBlob(dst, obj, digest("y"), 1) {
				t.Fatal("retry blocked cleanup cancellation or switched before readback")
			}
		}
		d.rows("begin")
		d.push()
		d.rows("commit")
		step()
		if obj == "after-switch" {
			if d.one(`select from blobs b join garbage g on g.pool=b.pool and g.object=b.id
				join migration_expiries e on e.pool=g.pool and e.object=g.object
				where b.pool=$1 and b.id=$2 and e.job=$3 and e.remote_name=$4 and not e.collected
				and not exists(select from replicas where pool=$1 and blob=$2)`, dst, obj, skip, key) == nil {
				t.Fatal("expected the primary alone to protect the pending GC item")
			}
			d.collectPoolGarbage(dst)
		}
		data, err := os.ReadFile(p.Mount + "/" + key)
		if j := step(); j.s("status") != "done" || j.n("done") != 1 || err != nil || string(data) != "y" ||
			d.one("select pool from blobs where id=$1", obj).s("pool") != dst ||
			d.one("select from garbage where pool=$1 and object=$2", dst, obj) != nil ||
			d.one("select job from migration_expiries where job=$1", skip) != nil ||
			d.one("select from replicas where pool=$1 and blob=$2 and keep_until>now()", src, obj) == nil ||
			d.user(owner).n("used") != 8 || d.one(poolSQL+" where id=$1", dst).n("used") != 6 {
			t.Fatalf("%s: cancellation lost the verified primary or left an expiry: %v", obj, j)
		}
		purge(obj, skip, key)
	}
}

// Interleave committed file edits with the actual readback of each object.
// The synthetic endpoint withholds the GET body until the edit has returned.
func TestWholeRemoteMigrationVersionChanges(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const src, dst, owner = "edit-src", "edit-remote", "edit-owner"
	const old, newer = "original", "replacement"
	const physical = int64(len(old) + len(newer))
	admin := seedUserSession(d, "edit-admin", "superadmin", 64<<20)
	user := seedUserSession(d, owner, "user", 64<<20)
	prevProfiles, prevExec := profiles, remoteExec
	t.Cleanup(func() { profiles, remoteExec = prevProfiles, prevExec })
	p := profile{Driver: "s3", URL: "https://127.0.0.1:8495/synthetic", Region: "test", Approved: true}
	profiles = map[string]profile{"edit": p}
	d.addPool(src, src, 64<<20, 1)
	d.addPool(dst, dst, 64<<20, 1)
	d.rows("update users set pool=$1 where id=$2", src, owner)
	marker := d.one("update pools set driver='s3',profile='edit',endpoint_id=$1 where id=$2 returning marker", p.identity(), dst).s("marker")
	stored := map[string][]byte{}
	var beforeReply func(string)
	remoteExec = func(got profile, op, name string, file *os.File, out io.Writer) (string, int) {
		if got != p {
			t.Fatal("unexpected remote profile")
		}
		switch {
		case op == "GET" && name == "drive-"+dst:
			_, _ = io.WriteString(out, marker)
		case op == "PUT" && stored[name] == nil:
			data, err := io.ReadAll(file)
			must(err)
			stored[name] = data
		case op == "GET" && stored[name] != nil:
			if edit := beforeReply; edit != nil {
				beforeReply = nil
				edit(name)
			}
			_, _ = out.Write(stored[name])
		default:
			t.Fatalf("unexpected or repeated remote operation: %s", op)
		}
		return "200", 0
	}

	upload := func(data, match string) M {
		t.Helper()
		body, ct := multipartBody(t, "", "note.txt", []byte(data))
		headers := map[string]string{"Content-Type": ct}
		if match != "" {
			headers["If-Match"] = `"` + match + `"`
		}
		r := callDrive("POST", "/api/v1/files?conflict=overwrite", user, body, headers)
		if r.Code != 200 {
			t.Fatalf("upload: HTTP %d", r.Code)
		}
		return decodeJSON(t, r)
	}
	first := upload(old, "")
	file, v1 := first.s("id"), first.s("versionId")
	path := "/api/v1/files/" + file
	read := func(version, want string) {
		t.Helper()
		url := path + "/download"
		if version != "" {
			url += "?versionId=" + version
		}
		r := callDrive("GET", url, user, nil, nil)
		if r.Code != 200 || r.Body.String() != want {
			t.Fatalf("version %q: HTTP %d, wrong content", version, r.Code)
		}
	}
	r := callDrive("POST", "/api/v1/admin/pools/"+src+"/migrate", admin,
		strings.NewReader(jsonStr(M{"targetId": dst})), map[string]string{"Content-Type": "application/json"})
	if r.Code != 200 {
		t.Fatalf("queue: HTTP %d", r.Code)
	}
	job := decodeJSON(t, r).s("id")
	step := func() M {
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915277)")
		d.runJob()
		d.rows("commit")
		return d.enrichJob(d.one("select * from jobs where id=$1", job))
	}
	transfer := func(version, content string, done int64, edit func()) string {
		t.Helper()
		j := step()
		wait := d.one(`select m.object,t.remote_name from migration_pending m
			join versions v on v.blob=m.object join blobs b on b.id=m.object
			join transfers t on t.object=m.object and t.pool=$3
			where m.job=$1 and v.id=$2 and b.pool=$4 and t.status='queued'`, job, version, dst, src)
		if j.s("status") != "queued" || j.n("done") != done || j.n("remotePending") != 1 || wait == nil {
			t.Fatalf("expected a separate transfer for version %s: %v", version, j)
		}
		beforeReply = func(key string) {
			if key != wait.s("remote_name") || string(stored[key]) != content {
				t.Fatal("readback did not match the waiting object")
			}
			edit()
		}
		d.rows("begin")
		release := d.push()
		d.rows("commit")
		if release != nil {
			release()
		}
		obj := wait.s("object")
		if beforeReply != nil || d.one("select pool from blobs where id=$1", obj).s("pool") != src ||
			d.one("select from job_objects where job=$1 and object=$2", job, obj) != nil {
			t.Fatal("missing readback or premature switch")
		}
		j = step()
		if j.n("done") != done+1 || j.n("remaining") != 1-done || d.one(`select from job_objects jo join blobs b on b.id=jo.object
			where jo.job=$1 and jo.object=$2 and b.pool=$3`, job, obj, dst) == nil {
			t.Fatalf("wrong switch for version %s: %v", version, j)
		}
		return obj
	}

	var v2 string
	a := transfer(v1, old, 0, func() {
		replacement := upload(newer, v1)
		v2 = replacement.s("versionId")
		if replacement.s("id") != file || replacement.b("conflictCopy") || v2 == "" || v2 == v1 {
			t.Fatal("expected overwrite on the same file")
		}
	})
	if d.one("select pool from tree where id=$1 and version_id=$2", file, v2).s("pool") != src ||
		d.user(owner).n("used") != physical || d.one(poolSQL+" where id=$1", dst).n("used") != int64(len(old)) {
		t.Fatal("first receipt moved or charged the replacement")
	}
	read("", newer)
	read(v1, old)
	b := transfer(v2, newer, 1, func() {
		if r := callDrive("POST", path+"/versions/"+v1+"/restore", user, nil, nil); r.Code != 204 {
			t.Fatalf("restore: HTTP %d", r.Code)
		}
	})
	j := step()
	history := d.rows("select id,blob from versions where file=$1 order by seq", file)
	if len(history) != 3 || d.one("select version_id from tree where id=$1", file).s("version_id") != history[2].s("id") ||
		history[0].s("id") != v1 || history[1].s("id") != v2 ||
		history[2].s("id") == v1 || history[2].s("id") == v2 || a == b ||
		history[0].s("blob") != a || history[1].s("blob") != b || history[2].s("blob") != a {
		t.Fatalf("restore did not preserve the three versions: %v", history)
	}
	read("", old)
	read(v1, old)
	read(v2, newer)
	if j.s("status") != "done" || j.n("done") != 2 || j.n("trackedObjects") != 2 || len(stored) != 2 ||
		d.one("select from migration_pending where job=$1", job) != nil ||
		d.one(poolSQL+" where id=$1", dst).n("used") != physical || d.one(poolSQL+" where id=$1", src).n("used") != physical ||
		d.user(owner).n("used") != physical+int64(len(old)) || d.reservedQuota(owner) != 0 {
		t.Fatalf("wrong migration completion or accounting: %v", j)
	}
}
