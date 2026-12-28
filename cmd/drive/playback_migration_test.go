// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use a private socket directory short enough for sockaddr_un. Never fall
// back to a runner's database, service configuration or default socket.
func regressionCluster(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("pg_config", "--bindir").Output()
	if err != nil || os.Geteuid() == 0 {
		t.Fatal("requires pg_config, PostgreSQL server tools and a non-root runner")
	}
	root, err := os.MkdirTemp("/tmp", "drive-pg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	data := filepath.Join(root, "data")
	run := func(bin string, args ...string) {
		t.Helper()
		cmd := exec.Command(filepath.Join(strings.TrimSpace(string(out)), bin), args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=" + root}
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", bin, err, b)
		}
	}
	run("initdb", "-D", data, "-U", "fixture", "-A", "trust", "-E", "UTF8", "--no-sync")
	run("pg_ctl", "-D", data, "-l", root+"/server.log", "-o", "-h '' -k "+root+" -p 55432 -F", "-w", "start")
	t.Cleanup(func() { run("pg_ctl", "-D", data, "-m", "immediate", "-w", "stop") })
	for _, k := range []string{"PGSERVICE", "PGHOSTADDR", "PGPASSWORD", "PGOPTIONS"} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PGUSER", "fixture")
	t.Setenv("PGPASSFILE", "/dev/null")
	t.Setenv("DRIVE_PG_SOCKET", root)
	t.Setenv("DRIVE_PG_PORT", "55432")
	t.Setenv("DRIVE_PG_DATABASE", "postgres")
	return root
}

// Run the real startup transaction via the read-only fsck command. Keep
// main's fatal exits, globals and the unbounded worker inside a child process.
func regressionStart(t *testing.T, root, name, mode string) {
	t.Helper()
	for _, dir := range []string{"state", "bulk"} {
		if err := os.MkdirAll(filepath.Join(root, name, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDriveRegressionChild$", "--", mode)
	cmd.Dir = root
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "PGUSER=fixture", "PGPASSFILE=/dev/null",
		"DRIVE_PG_SOCKET=" + root, "DRIVE_PG_PORT=55432", "DRIVE_PG_DATABASE=" + name,
		"DRIVE_STATE=" + root + "/" + name + "/state", "BULK_DIR=" + root + "/" + name + "/bulk"}
	if b, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(b), "fixture completed") {
		t.Fatalf("drive %s: %v %s", mode, err, b)
	}
}

func TestDriveRegressionChild(t *testing.T) {
	if len(os.Args) != 4 || os.Args[2] != "--" {
		return
	}
	root, err := os.Getwd()
	if err != nil || !strings.HasPrefix(root, "/tmp/drive-pg-") || root != os.Getenv("DRIVE_PG_SOCKET") {
		t.Fatal("missing private cluster")
	}
	mode := os.Args[3]
	os.Args = []string{os.Args[0], "fsck"}
	main()
	if mode == "worker" {
		d := connect()
		defer d.close()
		go videoWorker()
		for d.one("select id from jobs where status in ('queued','running') limit 1") != nil {
			time.Sleep(100 * time.Millisecond)
		}
	}
	fmt.Println("fixture completed")
}

func TestIdentityEventsUpgrade(t *testing.T) {
	root := regressionCluster(t)
	admin := connect()
	defer admin.close()
	var fresh string
	for _, name := range []string{"fresh", "early", "existing"} {
		admin.rows("create database " + name)
		t.Log("database", name)
		func() {
			t.Setenv("DRIVE_PG_DATABASE", name)
			d := connect()
			defer d.close()
			if name != "fresh" {
				d.rows("create schema drive; create table drive.schema_version(v int primary key); insert into drive.schema_version values(1),(2),(3)")
				d.rows(migration)
				d.rows(secondMigration)
				old, _, ok := strings.Cut(thirdMigration, "CREATE TABLE identity_events")
				if !ok {
					t.Fatal("version 3 fixture boundary changed")
				}
				if name == "early" {
					d.rows(old)
					if !d.one("select to_regclass('drive.identity_events') is null ok").b("ok") {
						t.Fatal("early fixture already has event table")
					}
				} else {
					d.rows(thirdMigration)
					d.rows("insert into identity_events(event) values('prior')")
				}
				d.rows("insert into audit(actor,action,target) values('fixture','prior','kept')")
			}
			regressionStart(t, root, name, "startup")
			if d.one("select array_agg(v order by v)::text versions from schema_version").s("versions") != "{1,2,3,4}" {
				t.Fatal("unexpected migration ledger")
			}
			schema := d.one(`select jsonb_build_array(
				(select jsonb_agg(jsonb_build_array(column_name,data_type,is_nullable,column_default) order by ordinal_position)
				 from information_schema.columns where table_schema='drive' and table_name='identity_events'),
				(select jsonb_agg(pg_get_constraintdef(oid) order by conname) from pg_constraint where conrelid='drive.identity_events'::regclass),
				(select jsonb_agg(indexdef order by indexname) from pg_indexes where schemaname='drive' and tablename='identity_events')
			)::text shape`).s("shape")
			if name == "fresh" {
				fresh = schema
			} else if schema != fresh || d.one("select actor from audit where action='prior' and target='kept'") == nil {
				t.Fatalf("schema mismatch or lost audit row: %s", schema)
			}
			if name == "existing" && d.one("select event from identity_events where event='prior'") == nil {
				t.Fatal("lost prior event")
			}
			d.rows("insert into identity_events(event) values('once')")
			if d.one("insert into identity_events(event) values('once') on conflict do nothing returning event") != nil ||
				d.one("select event from identity_events where event='once' and created is not null") == nil {
				t.Fatal("event uniqueness or creation default missing")
			}
		}()
	}
}

func regressionVideos(t *testing.T) (string, *db) {
	t.Helper()
	root := regressionCluster(t)
	regressionStart(t, root, "postgres", "startup")
	d := connect()
	t.Cleanup(d.close)
	d.rows(`insert into users(id,username,display_name,password,role,quota)
		select u,u,u,'invalid','user',0 from unnest(array['a','b']) u;
		insert into files(id,owner,name,kind,author) select 'file-'||id,id,'clip','file',id from users;
		update settings set vals=vals||'{"transcode":true}'::jsonb where section='media'`)
	return root, d
}

// Each request owns a connection and transaction just as in serve.
// Closing a failed transaction rolls it back.
func regressionJob(file M, key, action string) (result M) {
	defer func() {
		if v := recover(); v != nil {
			if p, ok := v.(problem); ok && p.status == 429 && p.code == "busy" {
				result = M{"code": "busy"}
				return
			}
			panic(v)
		}
	}()
	d := connect()
	defer d.close()
	d.rows("begin")
	c := &request{db: d, w: httptest.NewRecorder(), method: "POST", role: "superadmin", uid: "operator"}
	if action == "" {
		result = c.queueVideo(file, d.settings("media"))
	} else {
		result = c.pools([]string{"jobs", key, action}).(M)
	}
	d.rows("commit")
	return result
}

func TestVideoOwnerQuota(t *testing.T) {
	_, d := regressionVideos(t)
	clip := func(owner, content string) M {
		return M{"id": "file-" + owner, "hash": digest(content), "blob": content}
	}
	shared := clip("a", "shared")
	legacy := "media-" + digest(shared.s("hash")+"transcode1080")
	d.rows("insert into jobs(id,kind,source,target) values($1,'transcode','shared','')", legacy)
	a := regressionJob(shared, "", "").s("jobId")
	b := regressionJob(clip("b", "shared"), "", "").s("jobId")
	if a == b || a == legacy || b == legacy || a == "" || b == "" {
		t.Fatal("shared content reused another owner's job")
	}
	d.rows("update jobs set status='running' where id=$1", a)
	d.rows(`insert into jobs(id,kind,source,target,status)
		select s,'transcode',s,'a',s from unnest(array['paused','failed','done','cancelled']) s;
		insert into jobs(id,kind,source,target) values('other','migrate','pool','a')`)
	for i := range 8 {
		if r := regressionJob(clip("a", fmt.Sprint(i)), "", ""); r.s("status") != "queued" {
			t.Fatal(r)
		}
	}

	// Hold the owner's lock until both independent requests are waiting.
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(hashtextextended('a',734))")
	results := make(chan M, 2)
	for _, content := range []string{"ten", "eleven"} {
		go func() {
			// Report unexpected panics on the test goroutine so cleanup still runs.
			defer func() {
				if v := recover(); v != nil {
					results <- M{"panic": v}
				}
			}()
			results <- regressionJob(clip("a", content), "", "")
		}()
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && d.one("select count(*) n from pg_locks where locktype='advisory' and not granted").n("n") < 2 {
		time.Sleep(10 * time.Millisecond)
	}
	waiters := d.one("select count(*) n from pg_locks where locktype='advisory' and not granted").n("n")
	d.rows("commit")
	x, y := <-results, <-results
	if x.s("code") == "busy" {
		x, y = y, x
	}
	if waiters != 2 || x.s("status") != "queued" || y.s("code") != "busy" {
		t.Fatalf("waiters=%d, concurrent requests: %v %v", waiters, x, y)
	}
	if r := regressionJob(shared, "", ""); r.s("jobId") != a || r.s("status") != "running" {
		t.Fatal("duplicate at capacity", r)
	}
	if r := regressionJob(clip("b", "ten"), "", ""); r.s("status") != "queued" {
		t.Fatal("B blocked by A", r)
	}
	for owner, want := range map[string]int64{"a": 10, "b": 2, "": 1} {
		if got := d.one("select count(*) n from jobs where kind='transcode' and target=$1 and status in ('queued','running')", owner).n("n"); got != want {
			t.Fatalf("owner %q: got %d, want %d", owner, got, want)
		}
	}
	for key, action := range map[string]string{"paused": "resume", "failed": "retry"} {
		if r := regressionJob(nil, key, action); r.s("code") != "busy" || d.one("select status from jobs where id=$1", key).s("status") != key {
			t.Fatal("admin bypassed quota", r)
		}
	}
	regressionJob(nil, a, "pause")
	if r := regressionJob(nil, "paused", "resume"); r.s("status") != "queued" || r.s("target") != "a" {
		t.Fatal("resume after freeing a slot", r)
	}
}

func TestVideoWorkerLegacyAndOwnership(t *testing.T) {
	root, d := regressionVideos(t)
	path := filepath.Join(root, "postgres", "bulk", "default", "clip")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if out, err := command(ctx, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=size=64x48:duration=0.25:rate=8", "-c:v", "mpeg4", "-threads", "1", "-f", "matroska", path).CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	hash := digest(string(data))
	d.rows("insert into blobs(id,pool,size,hash) values('clip','default',$1,$2)", len(data), hash)
	d.rows("insert into versions(id,file,blob,author) select id,id,'clip',owner from files")
	legacy := "media-" + digest(hash+"transcode1080")
	d.rows("insert into jobs(id,kind,source,target) values($1,'transcode','clip','')", legacy)
	want := map[string]string{legacy: "done"}
	for owner, status := range map[string]string{"a": "failed", "b": "done"} {
		r := regressionJob(d.one("select id,hash,blob from tree where owner=$1", owner), "", "")
		want[r.s("jobId")] = status
	}
	// Only B still has a live reference. A must fail even though the bytes
	// are readable, while the original unowned job remains runnable.
	d.rows("update files set deleted=now() where owner='a'")
	regressionStart(t, root, "postgres", "worker")
	if len(want) != 3 || d.one("select target from jobs where id=$1 and target=''", legacy) == nil {
		t.Fatal("legacy job was reused or attributed")
	}
	for key, status := range want {
		if got := d.one("select status from jobs where id=$1", key).s("status"); got != status {
			t.Fatalf("%s: got %s, want %s", key, got, status)
		}
	}
}
