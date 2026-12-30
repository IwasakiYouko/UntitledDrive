// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMultiPoolReplicaFailoverSnapshotRestoreAndMissingGuard(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "rf-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "rf-u", "user", 64<<20)
	srcStateDir := filepath.Join(root, "postgres", "state")
	srcBulkRoot := filepath.Join(root, "postgres", "bulk")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	keyBytes, err := os.ReadFile(filepath.Join(srcStateDir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(root, "replica-failover-backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_STATE", srcStateDir)
	t.Setenv("DRIVE_BACKUP", backupDir)
	t.Cleanup(func() {
		clearObservedBackupMount(backupDir)
		clearObservedDefaultMount()
	})

	createLocalPool := func(name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/admin/pools", superCookie,
			strings.NewReader(fmt.Sprintf(`{"name":%q,"driver":"local","budget":0,"weight":1}`, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("create pool %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	upload := func(cookie, fname string, data []byte) (string, M) {
		t.Helper()
		body, ct := multipartBody(t, "", fname, data)
		up := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 {
			t.Fatalf("upload %s: %d %s", fname, up.Code, up.Body.String())
		}
		fid := decodeJSON(t, up).s("id")
		return fid, d.one("select pool,blob,hash,size from tree where id=$1", fid)
	}

	// Upload 1 file to default BEFORE creating extra active pools so it deterministically lands on default.
	defData := []byte("backup-failover-default-data")
	defFileID, defMeta := upload(superCookie, "def.txt", defData)
	if defMeta.s("pool") != "default" {
		t.Fatalf("expected def.txt on default, got %v", defMeta)
	}

	primaryPool := createLocalPool("Backup Failover Primary")
	repPoolA := createLocalPool("Backup Failover Rep A")
	repPoolB := createLocalPool("Backup Failover Rep B")

	// Pin rf-u to primaryPool and upload 2 files (non-empty + legitimate 0-byte) to primaryPool.

	if pin := callDrive("PATCH", "/api/v1/admin/users/rf-u", superCookie,
		strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, primaryPool)), jsonHdr); pin.Code != 200 {
		t.Fatalf("pin rf-u: %d %s", pin.Code, pin.Body.String())
	}
	repData := bytes.Repeat([]byte("REPLICA-FAILOVER-DATA-32BYTES---"), 96) // 3072 B
	repFileID, repMeta := upload(userCookie, "rep.bin", repData)
	zeroFileID, zeroMeta := upload(userCookie, "empty.txt", []byte{})
	if repMeta.s("pool") != primaryPool || zeroMeta.s("pool") != primaryPool || zeroMeta.n("size") != 0 {
		t.Fatalf("unexpected primaryPool uploads: rep=%v zero=%v", repMeta, zeroMeta)
	}
	expectedLogicalBytes := int64(len(defData) + len(repData))

	// Replicate primaryPool -> repPoolA and repPoolB (2 physical replicas each) and default -> repPoolA.
	for _, pair := range [][2]string{
		{primaryPool, repPoolA},
		{primaryPool, repPoolB},
		{"default", repPoolA},
	} {
		rec := callDrive("POST", "/api/v1/admin/pools/"+pair[0]+"/replicate", superCookie,
			strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, pair[1])), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("queue replicate %s->%s: %d %s", pair[0], pair[1], rec.Code, rec.Body.String())
		}
	}
	for range 16 {
		if d.one("select id from jobs where status='queued' and kind='replicate' limit 1") == nil {
			break
		}
		d.rows("begin")
		d.runJob()
		d.rows("commit")
	}
	if n := d.one("select count(*) n from jobs where kind='replicate' and status<>'done'").n("n"); n != 0 {
		t.Fatalf("expected all 3 replicate jobs done, still unfinished=%d", n)
	}
	if n := d.one("select count(*) n from replicas where blob=$1", repMeta.s("blob")).n("n"); n != 2 {
		t.Fatalf("expected 2 replicas for rep.bin, got %d", n)
	}
	if n := d.one("select count(*) n from replicas where blob=$1", zeroMeta.s("blob")).n("n"); n != 2 {
		t.Fatalf("expected 2 replicas for empty.txt, got %d", n)
	}
	if n := d.one("select count(*) n from replicas where blob=$1 and pool=$2", defMeta.s("blob"), repPoolA).n("n"); n != 1 {
		t.Fatalf("expected 1 replica for def.txt on repPoolA, got %d", n)
	}

	// 1. POOL-08 guard: default pool offline MUST fail snapshot 503 offline even though repPoolA holds a local replica.
	defSentinelPath := filepath.Join(srcBulkRoot, "default", ".drive")
	defSentinelOrig, err := os.ReadFile(defSentinelPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(defSentinelPath); err != nil {
		t.Fatal(err)
	}
	d.rows("begin isolation level repeatable read")
	pDef, okDef := catchProblem(func() { d.snapshot("snapdefdown") })
	d.rows("rollback")
	if err := os.WriteFile(defSentinelPath, defSentinelOrig, 0600); err != nil {
		t.Fatal(err)
	}
	if !okDef || pDef.status != 503 || pDef.code != "offline" {
		t.Fatalf("default pool offline must fail snapshot 503 offline without failover, got ok=%v problem=%+v", okDef, pDef)
	}
	if _, err := os.Stat(filepath.Join(backupDir, "snapdefdown")); !os.IsNotExist(err) {
		t.Fatalf("failed default-offline snapshot must not be published: err=%v", err)
	}

	// 2. Take primaryPool offline AND remove both replica files for 0-byte empty.txt:
	//    missing physical file for a 0-byte blob must fail snapshot loudly, NEVER treated as an empty file.
	primSentinelPath := filepath.Join(srcBulkRoot, primaryPool, ".drive")
	if err := os.Remove(primSentinelPath); err != nil {
		t.Fatal(err)
	}
	zeroRepAPath := filepath.Join(srcBulkRoot, repPoolA, zeroMeta.s("blob"))
	zeroRepBPath := filepath.Join(srcBulkRoot, repPoolB, zeroMeta.s("blob"))
	if err := os.Remove(zeroRepAPath); err != nil {
		t.Fatalf("remove zero replica on repPoolA: %v", err)
	}
	if err := os.Remove(zeroRepBPath); err != nil {
		t.Fatalf("remove zero replica on repPoolB: %v", err)
	}
	d.rows("begin isolation level repeatable read")
	pMiss, okMiss := catchProblem(func() { d.snapshot("snapmisszero") })
	d.rows("rollback")
	if !okMiss || pMiss.status == 200 {
		t.Fatalf("missing 0-byte blob on primary and all replicas must fail snapshot loudly, got ok=%v problem=%+v", okMiss, pMiss)
	}
	if _, err := os.Stat(filepath.Join(backupDir, "snapmisszero")); !os.IsNotExist(err) {
		t.Fatalf("failed missing-blob snapshot must not be published: err=%v", err)
	}

	// Restore legitimate 0-byte replica file on repPoolA while primaryPool REMAINS OFFLINE.
	if err := os.WriteFile(zeroRepAPath, []byte{}, 0600); err != nil {
		t.Fatal(err)
	}

	// 3. Snapshot with primaryPool offline: fails over to verified local replicas, records each logical blob ONCE,
	//    excludes physical replicas table from manifest, and never mutates source blobs.pool.
	d.rows("begin isolation level repeatable read")
	snapSize := d.snapshot("snaprf")
	d.rows("commit")
	if snapSize != expectedLogicalBytes {
		t.Fatalf("snapshot logical size mismatch (must not multiply by replicas): got %d want %d", snapSize, expectedLogicalBytes)
	}
	manifestBlobs := map[string]int{}
	manifestTables := map[string]int{}
	verifiedSize, _ := inspectSnapshotAssets("snaprf", func(r snapshotRow) {
		manifestTables[r.Table]++
		if r.Table == "blobs" {
			m := M(decode(r.Row).(map[string]any))
			manifestBlobs[m.s("id")]++
		}
	}, "")
	if verifiedSize != expectedLogicalBytes {
		t.Fatalf("inspectSnapshotAssets size mismatch: got %d want %d", verifiedSize, expectedLogicalBytes)
	}
	if manifestTables["replicas"] != 0 || manifestTables["pools"] != 0 || manifestTables["packs"] != 0 {
		t.Fatalf("manifest must exclude physical topology/replica tables, got counts=%v", manifestTables)
	}
	if len(manifestBlobs) != 3 || manifestBlobs[defMeta.s("blob")] != 1 || manifestBlobs[repMeta.s("blob")] != 1 || manifestBlobs[zeroMeta.s("blob")] != 1 {
		t.Fatalf("expected each logical blob recorded exactly once in manifest, got %v", manifestBlobs)
	}
	if got := d.one("select pool from blobs where id=$1", repMeta.s("blob")).s("pool"); got != primaryPool {
		t.Fatalf("failover snapshot must not mutate source blobs.pool, got %q", got)
	}

	// 4. Restore failover-captured snapshot into a fresh empty instance via official `dr restore --yes`
	//    and verify contents (incl. 0-byte), ownership, collapsed pool, zero phantom replicas, and exact accounting.
	dstDB := fmt.Sprintf("tdb_rfr_%d", sharedFixtureSeq.Add(1))
	if _, err := sharedFixturePsql("CREATE DATABASE " + dstDB); err != nil {
		t.Fatalf("create restore db %s: %v", dstDB, err)
	}
	t.Cleanup(func() {
		_, _ = sharedFixturePsql("DROP DATABASE IF EXISTS " + dstDB + " WITH (FORCE)")
	})

	t.Run("restore_to_fresh_instance", func(t *testing.T) {
		savedBulk, savedBox, savedTok := bulk, box, token
		defer func() {
			clearObservedDefaultMount()
			bulk, box, token = savedBulk, savedBox, savedTok
		}()
		dstState := filepath.Join(root, "rf-dst-state")
		dstBulkDir := filepath.Join(root, "rf-dst-bulk")
		for _, p := range []string{dstState, dstBulkDir} {
			if err := os.MkdirAll(p, 0700); err != nil {
				t.Fatal(err)
			}
		}
		dstKeyPath := filepath.Join(dstState, "master.key")
		if err := os.WriteFile(dstKeyPath, keyBytes, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dstKeyPath, 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DRIVE_PG_DATABASE", dstDB)
		t.Setenv("DRIVE_STATE", dstState)
		dstBulkRoot, err := os.OpenRoot(dstBulkDir)
		if err != nil {
			t.Fatal(err)
		}
		defer dstBulkRoot.Close()
		bulk = dstBulkRoot

		runStartupBootstrap(dstState)
		maintenance([]string{"dr", "restore", "snaprf", "--yes"})

		dDst := connect()
		defer dDst.close()

		if n := dDst.one("select count(*) n from pools").n("n"); n != 1 || dDst.one("select id from pools where id='default'") == nil {
			t.Fatalf("restored instance must contain only default pool, count=%d", n)
		}
		if n := dDst.one("select count(*) n from replicas").n("n"); n != 0 {
			t.Fatalf("restored instance must have 0 physical replicas, got %d", n)
		}
		if uPin := dDst.one("select pool from users where id='rf-u'"); uPin == nil || uPin["pool"] != nil {
			t.Fatalf("restored user stale pool pin must be cleared to NULL, got %v", uPin)
		}
		for _, tc := range []struct {
			name string
			meta M
		}{
			{"def.txt", defMeta},
			{"rep.bin", repMeta},
			{"empty.txt", zeroMeta},
		} {
			bRow := dDst.one("select pool,size,hash from blobs where id=$1", tc.meta.s("blob"))
			if bRow == nil || bRow.s("pool") != "default" || bRow.n("size") != tc.meta.n("size") || bRow.s("hash") != tc.meta.s("hash") {
				t.Fatalf("restored blob metadata mismatch for %s: %v", tc.name, bRow)
			}
			if !dDst.verifyBlob("default", tc.meta.s("blob"), tc.meta.s("hash"), tc.meta.n("size")) {
				t.Fatalf("restored blob verifyBlob failed for %s", tc.name)
			}
		}
		if p, ok := catchProblem(func() { fsckReadOnlyCLI(dstState, []string{"--pool", "default"}) }); ok {
			t.Fatalf("fsck --pool default failed after failover snapshot restore: %+v", p)
		}

		// Verify ownership attribution on restored files.
		if own := dDst.one("select owner from files where id=$1", defFileID).s("owner"); own != "rf-sup" {
			t.Fatalf("def.txt owner mismatch after restore: got %q want rf-sup", own)
		}
		if own := dDst.one("select owner from files where id=$1", repFileID).s("owner"); own != "rf-u" {
			t.Fatalf("rep.bin owner mismatch after restore: got %q want rf-u", own)
		}
		if own := dDst.one("select owner from files where id=$1", zeroFileID).s("owner"); own != "rf-u" {
			t.Fatalf("empty.txt owner mismatch after restore: got %q want rf-u", own)
		}

		// Seed fresh sessions on restored instance and verify downloads + exact pool/user/dashboard accounting.
		tokSup := id()
		dDst.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'rf-sup','password','test',now()+interval '1 hour')", id(), digest(tokSup))
		cookieSupDst := seal(tokSup)
		tokU := id()
		dDst.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'rf-u','password','test',now()+interval '1 hour')", id(), digest(tokU))
		cookieUDst := seal(tokU)

		if dl := callDrive("GET", "/api/v1/files/"+defFileID+"/download", cookieSupDst, nil, nil); dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), defData) {
			t.Fatalf("restored def.txt download mismatch: code=%d len=%d", dl.Code, dl.Body.Len())
		}
		if dl := callDrive("GET", "/api/v1/files/"+repFileID+"/download", cookieUDst, nil, nil); dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), repData) {
			t.Fatalf("restored rep.bin download mismatch: code=%d len=%d", dl.Code, dl.Body.Len())
		}
		if dl := callDrive("GET", "/api/v1/files/"+zeroFileID+"/download", cookieUDst, nil, nil); dl.Code != 200 || dl.Body.Len() != 0 {
			t.Fatalf("restored empty.txt download mismatch: code=%d len=%d", dl.Code, dl.Body.Len())
		}

		if defUsedDB := dDst.one(poolSQL + " where id='default'").n("used"); defUsedDB != expectedLogicalBytes {
			t.Fatalf("restored default pool DB used mismatch: got %d want %d", defUsedDB, expectedLogicalBytes)
		}
		poolsResp := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", cookieSupDst, nil, nil))
		poolItems, _ := poolsResp["items"].([]any)
		if len(poolItems) != 1 || M(poolItems[0].(map[string]any)).n("used") != expectedLogicalBytes {
			t.Fatalf("restored /admin/pools used mismatch (want %d): %v", expectedLogicalBytes, poolsResp)
		}
		if dash := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", cookieSupDst, nil, nil)); dash.n("used") != expectedLogicalBytes {
			t.Fatalf("restored dashboard used mismatch: got %d want %d", dash.n("used"), expectedLogicalBytes)
		}
		if spSup := decodeJSON(t, callDrive("GET", "/api/v1/space", cookieSupDst, nil, nil)); spSup.n("used") != int64(len(defData)) {
			t.Fatalf("restored rf-sup /space used mismatch: got %v want %d", spSup, len(defData))
		}
		if spU := decodeJSON(t, callDrive("GET", "/api/v1/space", cookieUDst, nil, nil)); spU.n("used") != int64(len(repData)) {
			t.Fatalf("restored rf-u /space used mismatch: got %v want %d", spU, len(repData))
		}
	})
}
