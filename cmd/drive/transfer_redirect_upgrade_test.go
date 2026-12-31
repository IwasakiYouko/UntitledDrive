// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestV30PendingRedirectUpgrade(t *testing.T) {
	root, fixture := setupSharedDriveFixture(t)
	// Build a populated v30 database without downgrading the migrated fixture.
	name := fmt.Sprintf("tdb_v30_%d", sharedFixtureSeq.Add(1))
	fixture.rows("create database " + name)
	t.Cleanup(func() { fixture.rows("drop database " + name) })
	t.Setenv("DRIVE_PG_DATABASE", name)
	t.Setenv("DRIVE_BACKUP", "")
	d := connect()
	defer d.close()
	d.rows("begin; create schema drive; create table drive.schema_version(v int primary key)")
	for _, step := range schemaMigrations {
		d.rows(step.sql)
		d.rows("insert into schema_version values($1)", step.rev)
	}
	d.rows("insert into installation(key_id) values($1)", fixture.one("select key_id from installation").s("key_id"))
	d.rows("create table drive.storage_revision(v int primary key)")
	for rev := int64(1); rev <= 30; rev++ {
		d.applyStorageRevision(rev)
	}
	d.rows("insert into pools(id,name,budget,weight,marker) values('default','Default',0,1,$1)",
		fixture.one("select marker from pools where id='default'").s("marker"))

	const old, target, obj, owner = "v30-old", "v30-target", "v30-blob", "v30-owner"
	const payload = "pending redirect"
	n, key := int64(len(payload)), id()
	prevProfiles, prevExec := profiles, remoteExec
	defer func() { profiles, remoteExec = prevProfiles, prevExec }()
	profiles = map[string]profile{}
	for _, pid := range []string{old, target} {
		p := profile{Driver: "s3", URL: "https://127.0.0.1:8495/" + pid, Region: "test", Approved: true}
		profiles[pid] = p
		d.addPool(pid, pid, 1<<20, 1)
		d.rows("update pools set driver='s3',profile=id,endpoint_id=$1 where id=$2", p.identity(), pid)
	}
	d.rows(`insert into users(id,username,display_name,password,role,quota,pool)
		values($1,$1,$1,'invalid','user',67108864,$2)`, owner, target)
	d.rows("insert into blobs values($1,$2,$3,$4)", obj, old, n, digest(payload))
	d.rows("insert into files(id,owner,name,kind,author) values('file30',$1,'pending','file',$1)", owner)
	d.rows("insert into versions(id,file,blob,author) values('ver30','file30',$1,$2)", obj, owner)
	must(bulk.WriteFile(old+"/"+obj, []byte(payload), 0600))
	// The v30 worker lost the target acknowledgement. Only the route, old
	// hold and queued target key exist; no staging identity was recorded.
	d.rows("insert into upload_routes(object,version,stage,target) values($1,'ver30',$2,$3)", obj, old, target)
	d.rows("update transfers set status='held',attempts=3 where object=$1", obj)
	d.rows(`insert into transfer_holds(pool,object,remote_name,endpoint,marker,size,hash,target)
		select t.pool,t.object,t.remote_name,p.endpoint_id,p.marker,b.size,b.hash,$2
		from transfers t join pools p on p.id=t.pool join blobs b on b.id=t.object where t.object=$1`, obj, target)
	d.rows("insert into transfers(pool,object,remote_name,attempts) values($1,$2,$3,1)", target, obj, key)
	d.rows("commit")

	marker := d.one("select marker from pools where id=$1", target).s("marker")
	reads := 0
	remoteExec = func(p profile, op, name string, _ *os.File, dst io.Writer) (string, int) {
		if p != profiles[target] || op != "GET" {
			t.Fatal("unexpected endpoint or repeated write")
		}
		switch name {
		case "drive-" + target:
			_, _ = io.WriteString(dst, marker)
		case key:
			reads++
			_, _ = io.WriteString(dst, payload)
		default:
			t.Fatal("target key changed")
		}
		return "200", 0
	}
	defer clearObservedDefaultMount()
	runStartupBootstrap(filepath.Join(root, "postgres", "state"))
	if d.one(poolSQL+" where id=$1", target).n("reserved") != n || d.user(owner).n("used") != n ||
		d.one("select from upload_routes where object=$1 and stage=$2 and target=$3 and version='ver30'", obj, old, target) == nil {
		t.Fatal("upgrade lost the pending route or changed its accounting")
	}
	for i := range 2 {
		d.rows("begin")
		release := d.push()
		d.rows("commit")
		if (release != nil) != (i == 0) {
			t.Fatalf("unexpected staging release on pass %d", i+1)
		}
		if release != nil {
			if !localStagingBlobExists(old, obj) || d.one(`select from redirect_staging
				where object=$1 and pool=$2 and dest=$3 and dest_key=$4`, obj, old, target, key) == nil {
				t.Fatal("missing staged file or verified destination receipt before release")
			}
			release()
		}
	}
	dest := d.one(poolSQL+" where id=$1", target)
	if reads != 1 || dest.n("reserved") != 0 || dest.n("used") != n || localStagingBlobExists(old, obj) ||
		d.one(`select from transfers t join blobs b on b.id=t.object and b.pool=t.pool
			where t.pool=$1 and t.object=$2 and t.remote_name=$3 and t.status='done'`, target, obj, key) == nil {
		t.Fatal("pending target was not verified and settled exactly once")
	}
	if d.user(owner).n("used") != n || d.one("select count(*) n from versions where file='file30'").n("n") != 1 ||
		d.one(poolSQL+" where id=$1", old).n("used") != n ||
		d.one(`select from transfer_holds h join transfers t using(pool,object,remote_name)
			where h.pool=$1 and h.object=$2 and h.target=$3 and t.status='held'`, old, obj, target) == nil {
		t.Fatal("upgrade changed logical billing, version count or the uncertain old hold")
	}
}
