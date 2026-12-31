// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestV32WholePoolMigrationUpgrade(t *testing.T) {
	root, fixture := setupSharedDriveFixture(t)
	// Build v32 in a separate database, without downgrading the template.
	name := fmt.Sprintf("tdb_v32_%d", sharedFixtureSeq.Add(1))
	fixture.rows("create database " + name)
	t.Cleanup(func() { fixture.rows("drop database " + name) })
	t.Setenv("DRIVE_PG_DATABASE", name)
	t.Setenv("DRIVE_BACKUP", "")
	d := connect()
	defer d.close()
	defer clearObservedDefaultMount()
	d.rows("begin; create schema drive; create table drive.schema_version(v int primary key)")
	for _, step := range schemaMigrations {
		d.rows(step.sql)
		d.rows("insert into schema_version values($1)", step.rev)
	}
	d.rows("insert into installation(key_id) values($1)", fixture.one("select key_id from installation").s("key_id"))
	d.rows("create table drive.storage_revision(v int primary key)")
	for rev := int64(1); rev <= 32; rev++ {
		d.applyStorageRevision(rev)
	}
	d.rows("insert into pools(id,name,budget,weight,marker) values('default','Default',0,1,$1)",
		fixture.one("select marker from pools where id='default'").s("marker"))

	const src, dst, owner, job = "v32-src", "v32-dst", "v32-user", "v32-job"
	d.addPool(src, src, 1<<20, 1)
	d.addPool(dst, dst, 1<<20, 1)
	seedUserSession(d, owner, "user", 64<<20)
	data := map[string]string{"first": "moved", "second": "pending"}
	total := int64(len(data["first"]) + len(data["second"]))
	for obj, body := range data {
		d.rows("insert into blobs values($1,$2,$3,$4)", obj, src, len(body), digest(body))
		d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$1,'file',$2)", obj, owner)
		d.rows("insert into versions(id,file,blob,author) values($1,$1,$1,$2)", obj, owner)
		must(bulk.WriteFile(src+"/"+obj, []byte(body), 0600))
	}
	d.rows("insert into jobs(id,kind,source,target,tracked) values($1,'migrate',$2,$3,true)", job, src, dst)
	d.rows("commit")

	// Run one committed step on the old schema, then resume on fresh connections.
	step := func() {
		worker := connect()
		defer worker.close()
		worker.rows("begin")
		worker.rows("select pg_advisory_xact_lock(915277)")
		worker.runJob()
		worker.rows("commit")
	}
	check := func(status string, done, remainingBytes int64) {
		t.Helper()
		j := d.enrichJob(d.one("select * from jobs where id=$1", job))
		if j.s("status") != status || j.s("source") != src || j.s("target") != dst || !j.b("tracked") ||
			j.has("migrationScope") || j.n("done") != done || j.n("trackedObjects") != done ||
			j.n("remaining") != 2-done || j.n("remainingBytes") != remainingBytes {
			t.Fatalf("unexpected whole-pool progress: %v", j)
		}
		pool := d.one(poolSQL+" where id=$1", dst)
		if pool.n("used") != total-remainingBytes || pool.n("reserved") != 0 ||
			d.user(owner).n("used") != total || d.reservedQuota(owner) != 0 ||
			d.one("select count(*) n from versions").n("n") != 2 {
			t.Fatalf("unexpected accounting after %d objects: %v", done, pool)
		}
	}
	step()
	check("queued", 1, int64(len(data["second"])))
	runStartupBootstrap(filepath.Join(root, "postgres", "state"))
	if d.one("select v from storage_revision where v=33") == nil ||
		d.one(`select id from jobs where id=$1 and "migrationScope" is null`, job) == nil ||
		d.one("select object from migration_pending where job=$1", job) != nil ||
		d.one("select object from job_objects where job=$1", job).s("object") != "first" {
		t.Fatal("upgrade lost the first receipt or converted the whole-pool job to a selection")
	}
	check("queued", 1, int64(len(data["second"])))
	step() // Move the remaining object.
	step() // Finish the live scan.
	check("done", 2, 0)
	step() // A later tick must not reprocess the completed job.
	check("done", 2, 0)
	for obj, body := range data {
		if d.one("select pool from blobs where id=$1", obj).s("pool") != dst ||
			d.one("select object from job_objects where job=$1 and object=$2", job, obj) == nil ||
			!d.verifyBlob(dst, obj, digest(body), int64(len(body))) {
			t.Fatalf("missing migrated content or receipt for %s", obj)
		}
	}
}
