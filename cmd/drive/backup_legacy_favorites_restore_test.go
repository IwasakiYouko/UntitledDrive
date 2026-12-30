// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLegacyPreV28SnapshotFavoritesRestoreAndOrdering(t *testing.T) {
	root, _ := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	srcStateDir := filepath.Join(root, "postgres", "state")
	keyBytes, err := os.ReadFile(filepath.Join(srcStateDir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(root, "legacy-favorites-backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_BACKUP", backupDir)
	t.Cleanup(func() {
		clearObservedBackupMount(backupDir)
		clearObservedDefaultMount()
	})

	// Build a synthetic pre-v28 snapshot manifest whose favorites rows omit the
	// v28 `created` column (and users rows omit v27 delete_after/status_changed_at),
	// with fixed, mutually distinct UTC timestamps.
	const snapKey = "snapfav27"
	snapDir := filepath.Join(backupDir, snapKey)
	if err := os.MkdirAll(snapDir, 0700); err != nil {
		t.Fatal(err)
	}

	type synthBlob struct {
		id   string
		body []byte
		hash string
	}
	writeBlob := func(blobID string, body []byte) synthBlob {
		t.Helper()
		if err := os.WriteFile(filepath.Join(snapDir, blobID), body, 0600); err != nil {
			t.Fatal(err)
		}
		return synthBlob{
			id:   blobID,
			body: body,
			hash: fmt.Sprintf("%x", sha256.Sum256(body)),
		}
	}
	bOld := writeBlob("legfav-blob-old", []byte("legacy-pre-v28-favorite-old-file"))
	bNew := writeBlob("legfav-blob-new", []byte("legacy-pre-v28-favorite-new-file"))
	bFresh := writeBlob("legfav-blob-fresh", []byte("legacy-pre-v28-unfavorited-fresh-file"))
	expectedBytes := int64(len(bOld.body) + len(bNew.body) + len(bFresh.body))

	manifestRows := []snapshotRow{
		{Table: "settings", Row: json.RawMessage(`{"section":"site","version":1,"vals":{"siteName":"LegacyFavSite","locale":"zh-CN","theme":"system"}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"auth","version":1,"vals":{"registration":false,"approval":true,"emailLogin":false,"adminIdle":30,"defaultQuota":10737418240}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"storage","version":1,"vals":{"maxVersions":10,"trashDays":30}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"links","version":1,"vals":{"defaultDays":7,"maxDays":90,"allowPermanent":false}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"performance","version":1,"vals":{"workers":1}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"media","version":1,"vals":{"transcode":false}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"backup","version":1,"vals":{"enabled":false}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"providers","version":1,"vals":{"enabled":false,"providers":[]}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"smtp","version":1,"vals":{"enabled":false}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"access","version":1,"vals":{}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"captcha","version":1,"vals":{"mode":"local"}}`)},
		{Table: "users", Row: json.RawMessage(`{"id":"legfav-sup","username":"legfavsup","display_name":"Legacy Fav Admin","email":"","verified":false,"password":"invalid","role":"superadmin","status":"active","quota":0,"pool":null,"preferences":{},"totp":"","last_step":-1,"recovery":[],"created":"2020-01-01T00:00:00Z"}`)},
		{Table: "users", Row: json.RawMessage(`{"id":"legfav-u","username":"legfavu","display_name":"Legacy Fav User","email":"","verified":false,"password":"invalid","role":"user","status":"active","quota":67108864,"pool":null,"preferences":{},"totp":"","last_step":-1,"recovery":[],"created":"2020-01-02T00:00:00Z"}`)},
		// Parent folder appears before its child file (matching snapshot() topological order).
		// Fixed, mutually distinct updated timestamps:
		//   fav-file-fresh: 2020-12-01 (oldest updated; NOT favorited in manifest, favorited via API after restore)
		//   fav-file-old:   2021-01-10 (child of fav-dir-mid; favorited in pre-v28 manifest without created)
		//   fav-dir-mid:    2021-02-10 (folder; favorited in pre-v28 manifest without created)
		//   fav-file-new:   2021-03-10 (file; favorited in pre-v28 manifest without created)
		{Table: "files", Row: json.RawMessage(`{"id":"fav-dir-mid","owner":"legfav-u","parent":null,"name":"LegacyFavFolder","kind":"folder","author":"legfav-u","created":"2021-02-01T00:00:00Z","updated":"2021-02-10T00:00:00Z","deleted":null,"deleted_by":null}`)},
		{Table: "files", Row: json.RawMessage(`{"id":"fav-file-old","owner":"legfav-u","parent":"fav-dir-mid","name":"legacy-old.txt","kind":"file","author":"legfav-u","created":"2021-01-01T00:00:00Z","updated":"2021-01-10T00:00:00Z","deleted":null,"deleted_by":null}`)},
		{Table: "files", Row: json.RawMessage(`{"id":"fav-file-new","owner":"legfav-u","parent":null,"name":"legacy-new.txt","kind":"file","author":"legfav-u","created":"2021-03-01T00:00:00Z","updated":"2021-03-10T00:00:00Z","deleted":null,"deleted_by":null}`)},
		{Table: "files", Row: json.RawMessage(`{"id":"fav-file-fresh","owner":"legfav-u","parent":null,"name":"fresh-after-restore.txt","kind":"file","author":"legfav-u","created":"2020-11-01T00:00:00Z","updated":"2020-12-01T00:00:00Z","deleted":null,"deleted_by":null}`)},
		{Table: "blobs", Row: json.RawMessage(fmt.Sprintf(`{"id":%q,"pool":"default","size":%d,"hash":%q}`, bOld.id, len(bOld.body), bOld.hash))},
		{Table: "blobs", Row: json.RawMessage(fmt.Sprintf(`{"id":%q,"pool":"default","size":%d,"hash":%q}`, bNew.id, len(bNew.body), bNew.hash))},
		{Table: "blobs", Row: json.RawMessage(fmt.Sprintf(`{"id":%q,"pool":"default","size":%d,"hash":%q}`, bFresh.id, len(bFresh.body), bFresh.hash))},
		{Table: "versions", Row: json.RawMessage(fmt.Sprintf(`{"id":"legfav-v-old","seq":1,"file":"fav-file-old","blob":%q,"author":"legfav-u","created":"2021-01-10T00:00:00Z"}`, bOld.id))},
		{Table: "versions", Row: json.RawMessage(fmt.Sprintf(`{"id":"legfav-v-new","seq":2,"file":"fav-file-new","blob":%q,"author":"legfav-u","created":"2021-03-10T00:00:00Z"}`, bNew.id))},
		{Table: "versions", Row: json.RawMessage(fmt.Sprintf(`{"id":"legfav-v-fresh","seq":3,"file":"fav-file-fresh","blob":%q,"author":"legfav-u","created":"2020-12-01T00:00:00Z"}`, bFresh.id))},
		// Pre-v28 favorites rows strictly omit `created`.
		{Table: "favorites", Row: json.RawMessage(`{"uid":"legfav-u","file":"fav-file-old"}`)},
		{Table: "favorites", Row: json.RawMessage(`{"uid":"legfav-u","file":"fav-dir-mid"}`)},
		{Table: "favorites", Row: json.RawMessage(`{"uid":"legfav-u","file":"fav-file-new"}`)},
	}

	var manifestBuf bytes.Buffer
	for _, r := range manifestRows {
		fmt.Fprintln(&manifestBuf, seal(jsonStr(r)))
	}
	if err := os.WriteFile(filepath.Join(snapDir, "manifest"), manifestBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	manifestSum := fmt.Sprintf("%x", sha256.Sum256(manifestBuf.Bytes()))
	if err := os.WriteFile(filepath.Join(snapDir, "seal"), []byte(seal(snapKey+":"+manifestSum)), 0600); err != nil {
		t.Fatal(err)
	}

	dstDB := fmt.Sprintf("tdb_legfav_%d", sharedFixtureSeq.Add(1))
	if _, err := sharedFixturePsql("CREATE DATABASE " + dstDB); err != nil {
		t.Fatalf("create restore db %s: %v", dstDB, err)
	}
	t.Cleanup(func() {
		_, _ = sharedFixturePsql("DROP DATABASE IF EXISTS " + dstDB + " WITH (FORCE)")
	})

	savedBulk, savedBox, savedTok := bulk, box, token
	defer func() {
		clearObservedDefaultMount()
		bulk, box, token = savedBulk, savedBox, savedTok
	}()

	dstState := filepath.Join(root, "legfav-dst-state")
	dstBulkDir := filepath.Join(root, "legfav-dst-bulk")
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

	// Initialize synthetic empty v29 instance, then run formal verify + restore.
	runStartupBootstrap(dstState)
	if gotSize := inspectSnapshot(snapKey, nil, ""); gotSize != expectedBytes {
		t.Fatalf("inspectSnapshot size mismatch: got %d want %d", gotSize, expectedBytes)
	}
	maintenance([]string{"dr", "verify", snapKey, "--yes"})
	maintenance([]string{"dr", "restore", snapKey, "--yes"})

	dDst := connect()
	defer dDst.close()

	// 1. Confirm all 3 legacy favorites rows survived restore with created IS NULL (no DB mutation).
	favRows := dDst.rows("select file, created is null created_null from favorites where uid='legfav-u' order by file")
	wantDBFiles := []string{"fav-dir-mid", "fav-file-new", "fav-file-old"}
	if len(favRows) != len(wantDBFiles) {
		t.Fatalf("expected %d restored favorites rows, got %d (%v)", len(wantDBFiles), len(favRows), favRows)
	}
	for i, wantFile := range wantDBFiles {
		if favRows[i].s("file") != wantFile || !favRows[i].b("created_null") {
			t.Fatalf("restored favorite row[%d] mismatch: got %v want file=%s created_null=true", i, favRows[i], wantFile)
		}
	}

	// 2. Mint a fresh session for legfav-u and verify associated files, folder hierarchy, and accounting.
	tokU := id()
	dDst.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'legfav-u','password','test',now()+interval '1 hour')", id(), digest(tokU))
	cookieU := seal(tokU)

	for _, tc := range []struct {
		id   string
		body []byte
	}{
		{"fav-file-old", bOld.body},
		{"fav-file-new", bNew.body},
		{"fav-file-fresh", bFresh.body},
	} {
		dl := callDrive("GET", "/api/v1/files/"+tc.id+"/download", cookieU, nil, nil)
		if dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), tc.body) {
			t.Fatalf("restored file %s download mismatch: code=%d body=%q", tc.id, dl.Code, dl.Body.String())
		}
	}
	dirRec := callDrive("GET", "/api/v1/files?parentId=fav-dir-mid", cookieU, nil, nil)
	if dirRec.Code != 200 {
		t.Fatalf("browse restored favorited folder expected 200, got %d %s", dirRec.Code, dirRec.Body.String())
	}
	dirItems, _ := decodeJSON(t, dirRec)["items"].([]any)
	if len(dirItems) != 1 || M(dirItems[0].(map[string]any)).s("id") != "fav-file-old" || !M(dirItems[0].(map[string]any)).b("favorite") {
		t.Fatalf("expected fav-file-old inside fav-dir-mid with favorite=true, got %v", dirItems)
	}
	if sp := decodeJSON(t, callDrive("GET", "/api/v1/space", cookieU, nil, nil)); sp.n("used") != expectedBytes {
		t.Fatalf("restored user /space used mismatch: got %v want %d", sp, expectedBytes)
	}

	assertFavIDs := func(target string, wantIDs []string) []M {
		t.Helper()
		rec := callDrive("GET", target, cookieU, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET %s expected 200, got %d %s", target, rec.Code, rec.Body.String())
		}
		rawItems, _ := decodeJSON(t, rec)["items"].([]any)
		if len(rawItems) != len(wantIDs) {
			t.Fatalf("GET %s expected %d items, got %d (%v)", target, len(wantIDs), len(rawItems), rawItems)
		}
		out := make([]M, len(rawItems))
		gotIDs := make([]string, len(rawItems))
		for i, raw := range rawItems {
			m := M(raw.(map[string]any))
			out[i] = m
			gotIDs[i] = m.s("id")
			if !m.b("favorite") {
				t.Fatalf("GET %s item[%d] (%s) expected favorite=true, got %v", target, i, gotIDs[i], m)
			}
		}
		for i := range wantIDs {
			if gotIDs[i] != wantIDs[i] {
				t.Fatalf("GET %s order mismatch: got %v want %v", target, gotIDs, wantIDs)
			}
		}
		return out
	}

	// 3. Before adding any new favorite: legacy NULL-created favorites order by fallback updatedAt DESC
	//    with files and folders interleaved: fav-file-new (2021-03-10) > fav-dir-mid (2021-02-10) > fav-file-old (2021-01-10).
	preMix := assertFavIDs("/api/v1/files?view=favorites", []string{"fav-file-new", "fav-dir-mid", "fav-file-old"})
	for _, it := range preMix {
		if it.has("favoritedAt") {
			t.Fatalf("legacy pre-v28 restored favorite must not fabricate favoritedAt, got %v", it)
		}
	}

	// 4. Favorite fav-file-fresh (oldest updated=2020-12-01) via official API so it enters favorites via
	//    production write path, verify PATCH populated a real non-NULL created timestamp, then pin ONLY
	//    this post-restore new favorite's created column to a fixed UTC timestamp (2021-02-20T00:00:00Z)
	//    strictly between legacy fav-file-new (2021-03-10) and fav-dir-mid (2021-02-10). The 3 legacy
	//    snapshot-restored rows remain untouched with created IS NULL.
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	if rec := callDrive("PATCH", "/api/v1/files/fav-file-fresh", cookieU, jsonPayload(M{"favorite": true}), jsonHdr); rec.Code != 200 {
		t.Fatalf("favorite fav-file-fresh expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	freshRow := dDst.one("select created from favorites where uid='legfav-u' and file='fav-file-fresh'")
	if freshRow == nil || freshRow.s("created") == "" {
		t.Fatalf("PATCH favorite must populate non-NULL created timestamp, got %v", freshRow)
	}
	if _, err := time.Parse(time.RFC3339Nano, freshRow.s("created")); err != nil {
		t.Fatalf("PATCH favorite invalid RFC3339Nano created %q: %v", freshRow.s("created"), err)
	}
	const fixedFreshFavAt = "2021-02-20T00:00:00Z"
	dDst.rows("update favorites set created=$1 where uid='legfav-u' and file='fav-file-fresh'", fixedFreshFavAt)
	if n := dDst.one("select count(*) n from favorites where uid='legfav-u' and file<>'fav-file-fresh' and created is null").n("n"); n != 3 {
		t.Fatalf("expected all 3 legacy snapshot-restored favorites to keep created IS NULL, got %d", n)
	}

	// 5. Clock-independent mixed FILE-11 ordering (DESC default & explicit ASC) across 4 fixed,
	//    mutually distinct sort timestamps:
	//      fav-file-new   : legacy created=NULL -> fallback updated 2021-03-10T00:00:00Z
	//      fav-file-fresh : new favorite fixed created              2021-02-20T00:00:00Z (overrides oldest updated 2020-12-01)
	//      fav-dir-mid    : legacy created=NULL -> fallback updated 2021-02-10T00:00:00Z
	//      fav-file-old   : legacy created=NULL -> fallback updated 2021-01-10T00:00:00Z
	descItems := assertFavIDs("/api/v1/files?view=favorites", []string{"fav-file-new", "fav-file-fresh", "fav-dir-mid", "fav-file-old"})
	if descItems[1].s("favoritedAt") != fixedFreshFavAt {
		t.Fatalf("DESC order fav-file-fresh expected favoritedAt=%q, got %v", fixedFreshFavAt, descItems[1])
	}
	for _, idx := range []int{0, 2, 3} {
		if descItems[idx].has("favoritedAt") {
			t.Fatalf("DESC order legacy restored item[%d] must still omit favoritedAt, got %v", idx, descItems[idx])
		}
	}

	ascItems := assertFavIDs("/api/v1/files?view=favorites&sort=favoritedAt&order=asc", []string{"fav-file-old", "fav-dir-mid", "fav-file-fresh", "fav-file-new"})
	if ascItems[2].s("favoritedAt") != fixedFreshFavAt {
		t.Fatalf("ASC order fav-file-fresh expected favoritedAt=%q, got %v", fixedFreshFavAt, ascItems[2])
	}
	for _, idx := range []int{0, 1, 3} {
		if ascItems[idx].has("favoritedAt") {
			t.Fatalf("ASC order legacy restored item[%d] must still omit favoritedAt, got %v", idx, ascItems[idx])
		}
	}

	// 6. Verify admin GET /api/v1/admin/users after formal pre-v27 users snapshot restore returns
	//    both restored legacy accounts with all baseline-required compatibility fields (not merely HTTP 200).
	t.Run("admin_users_after_prev27_restore", func(t *testing.T) {
		tokSup := id()
		dDst.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'legfav-sup','password','test',now()+interval '1 hour')", id(), digest(tokSup))
		cookieSup := seal(tokSup)

		rec := callDrive("GET", "/api/v1/admin/users", cookieSup, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /api/v1/admin/users expected 200, got %d %s", rec.Code, rec.Body.String())
		}
		resp := decodeJSON(t, rec)
		if resp.n("total") != 2 || resp.n("page") != 1 || resp.n("limit") != 50 || resp.b("hasMore") || resp.n("pendingCount") != 0 || resp.n("pendingDeleteCount") != 0 {
			t.Fatalf("unexpected admin users pagination/counts after pre-v27 restore: %v", resp)
		}
		rawItems, ok := resp["items"].([]any)
		if !ok || len(rawItems) != 2 {
			t.Fatalf("expected 2 restored users in /admin/users, got %v", resp["items"])
		}
		// Default order: pending desc, created desc, id asc -> legfav-u (2020-01-02) before legfav-sup (2020-01-01).
		gotU := M(rawItems[0].(map[string]any))
		gotSup := M(rawItems[1].(map[string]any))
		assertLegacyCompatUser := func(got M, wantID, wantUsername, wantDisplay, wantRole string, wantQuota, wantUsed int64) {
			t.Helper()
			if got.s("id") != wantID || got.s("username") != wantUsername || got.s("displayName") != wantDisplay ||
				got.s("role") != wantRole || got.s("status") != "active" || got.s("email") != "" || got.b("verified") ||
				got.n("quota") != wantQuota || got.n("used") != wantUsed {
				t.Fatalf("restored user %s core fields mismatch: %v", wantID, got)
			}
			if !got.b("hasPassword") || got.b("totp") || got.has("password") || got.has("recovery") {
				t.Fatalf("restored user %s auth/secret flags mismatch: %v", wantID, got)
			}
			if got.b("hasAvatar") || got.s("avatarUrl") != "" {
				t.Fatalf("restored pre-v4 user %s expected empty avatar compat fields, got %v", wantID, got)
			}
			if got.has("acceptedTermsVersion") || got.has("acceptedTermsAt") || got.s("acceptedTermsLang") != "" {
				t.Fatalf("restored pre-v14 user %s must not infer terms consent, got %v", wantID, got)
			}
			if got.has("deleteAfter") || got.has("statusChangedAt") {
				t.Fatalf("restored pre-v27 user %s must omit NULL v27 timestamps, got %v", wantID, got)
			}
			lpo, ok := got["linkPolicyOverride"].(map[string]any)
			if !ok || len(lpo) != 0 {
				t.Fatalf("restored user %s expected empty linkPolicyOverride {}, got %v", wantID, got["linkPolicyOverride"])
			}
			elpRaw, ok := got["effectiveLinkPolicy"].(map[string]any)
			if !ok {
				t.Fatalf("restored user %s missing effectiveLinkPolicy: %v", wantID, got)
			}
			elp := M(elpRaw)
			srcRaw, ok := elp["sources"].(map[string]any)
			if !ok {
				t.Fatalf("restored user %s missing effectiveLinkPolicy.sources: %v", wantID, elp)
			}
			src := M(srcRaw)
			if !elp.b("allowCreate") || elp.n("defaultDays") != 7 || elp.n("maxDays") != 90 || elp.b("allowPermanent") ||
				elp.b("roleException") || elp.b("userException") ||
				src.s("allowCreate") != "site" || src.s("maxDays") != "site" || src.s("allowPermanent") != "site" {
				t.Fatalf("restored user %s effectiveLinkPolicy compat mismatch: %v", wantID, elp)
			}
			if got.s("poolId") != "" || got.s("groupId") != "" || got.s("groupName") != "" {
				t.Fatalf("restored user %s expected default site pool binding, got %v", wantID, got)
			}
			pr := M(got["poolRule"].(map[string]any))
			if pr.s("source") != "site" || len(pr["poolIds"].([]any)) != 0 || len(pr["directPoolIds"].([]any)) != 0 {
				t.Fatalf("restored user %s poolRule compat mismatch: %v", wantID, pr)
			}
			pu := got["poolUsage"].([]any)
			if wantUsed > 0 {
				if len(pu) != 1 || M(pu[0].(map[string]any)).s("poolId") != "default" || M(pu[0].(map[string]any)).n("bytes") != wantUsed {
					t.Fatalf("restored user %s poolUsage mismatch: %v", wantID, pu)
				}
			} else if len(pu) != 0 {
				t.Fatalf("restored user %s expected empty poolUsage, got %v", wantID, pu)
			}
		}
		assertLegacyCompatUser(gotU, "legfav-u", "legfavu", "Legacy Fav User", "user", 67108864, expectedBytes)
		assertLegacyCompatUser(gotSup, "legfav-sup", "legfavsup", "Legacy Fav Admin", "superadmin", 0, 0)

		// Filter query over restored pre-v27 rows must succeed cleanly with exact match.
		filtRec := callDrive("GET", "/api/v1/admin/users?status=active&role=user&q=legfavu", cookieSup, nil, nil)
		if filtRec.Code != 200 {
			t.Fatalf("filtered GET /api/v1/admin/users expected 200, got %d %s", filtRec.Code, filtRec.Body.String())
		}
		filtResp := decodeJSON(t, filtRec)
		filtItems := filtResp["items"].([]any)
		if filtResp.n("total") != 1 || len(filtItems) != 1 || M(filtItems[0].(map[string]any)).s("id") != "legfav-u" {
			t.Fatalf("filtered /admin/users mismatch: %v", filtResp)
		}
	})
}

func TestLegacyPreV26AndV26SnapshotKnownDevicesRestore(t *testing.T) {
	root, _ := setupSharedDriveFixture(t)
	srcStateDir := filepath.Join(root, "postgres", "state")
	keyBytes, err := os.ReadFile(filepath.Join(srcStateDir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}

	baseSettings := func(siteName string) []snapshotRow {
		return []snapshotRow{
			{Table: "settings", Row: json.RawMessage(fmt.Sprintf(`{"section":"site","version":1,"vals":{"siteName":%q,"locale":"zh-CN","theme":"system"}}`, siteName))},
			{Table: "settings", Row: json.RawMessage(`{"section":"auth","version":1,"vals":{"registration":false,"approval":true,"emailLogin":false,"adminIdle":30,"defaultQuota":10737418240,"loginChallenge":3,"loginLock":10,"lockMinutes":15}}`)},
			{Table: "settings", Row: json.RawMessage(`{"section":"storage","version":1,"vals":{"maxVersions":10,"trashDays":30}}`)},
			{Table: "settings", Row: json.RawMessage(`{"section":"links","version":1,"vals":{"defaultDays":7,"maxDays":90,"allowPermanent":false}}`)},
			{Table: "settings", Row: json.RawMessage(`{"section":"performance","version":1,"vals":{"workers":1}}`)},
			{Table: "settings", Row: json.RawMessage(`{"section":"media","version":1,"vals":{"transcode":false}}`)},
			{Table: "settings", Row: json.RawMessage(`{"section":"backup","version":1,"vals":{"enabled":false}}`)},
			{Table: "settings", Row: json.RawMessage(`{"section":"providers","version":1,"vals":{"enabled":false,"providers":[]}}`)},
			{Table: "settings", Row: json.RawMessage(`{"section":"smtp","version":1,"vals":{"enabled":false}}`)},
			{Table: "settings", Row: json.RawMessage(`{"section":"access","version":1,"vals":{}}`)},
			{Table: "settings", Row: json.RawMessage(`{"section":"captcha","version":1,"vals":{"mode":"local"}}`)},
		}
	}

	restoreSyntheticManifest := func(t *testing.T, snapKey string, rows []snapshotRow) *db {
		t.Helper()
		rateLock.Lock()
		rates = map[string][]time.Time{}
		rateLock.Unlock()

		seq := sharedFixtureSeq.Add(1)
		backupDir := filepath.Join(root, fmt.Sprintf("kd-bk-%d", seq))
		snapDir := filepath.Join(backupDir, snapKey)
		if err := os.MkdirAll(snapDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(backupDir, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DRIVE_BACKUP", backupDir)
		t.Cleanup(func() {
			clearObservedBackupMount(backupDir)
			clearObservedDefaultMount()
		})

		var manifestBuf bytes.Buffer
		for _, r := range rows {
			fmt.Fprintln(&manifestBuf, seal(jsonStr(r)))
		}
		if err := os.WriteFile(filepath.Join(snapDir, "manifest"), manifestBuf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		manifestSum := fmt.Sprintf("%x", sha256.Sum256(manifestBuf.Bytes()))
		if err := os.WriteFile(filepath.Join(snapDir, "seal"), []byte(seal(snapKey+":"+manifestSum)), 0600); err != nil {
			t.Fatal(err)
		}

		dstDB := fmt.Sprintf("tdb_legkd_%d", seq)
		if _, err := sharedFixturePsql("CREATE DATABASE " + dstDB); err != nil {
			t.Fatalf("create restore db %s: %v", dstDB, err)
		}
		t.Cleanup(func() {
			_, _ = sharedFixturePsql("DROP DATABASE IF EXISTS " + dstDB + " WITH (FORCE)")
		})

		savedBulk, savedBox, savedTok := bulk, box, token
		t.Cleanup(func() {
			clearObservedDefaultMount()
			bulk, box, token = savedBulk, savedBox, savedTok
		})

		dstState := filepath.Join(root, fmt.Sprintf("kd-state-%d", seq))
		dstBulkDir := filepath.Join(root, fmt.Sprintf("kd-bulk-%d", seq))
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
		t.Cleanup(func() { _ = dstBulkRoot.Close() })
		bulk = dstBulkRoot

		runStartupBootstrap(dstState)
		if gotSize := inspectSnapshot(snapKey, nil, ""); gotSize != 0 {
			t.Fatalf("inspectSnapshot %s expected 0 blob bytes, got %d", snapKey, gotSize)
		}
		maintenance([]string{"dr", "verify", snapKey, "--yes"})
		maintenance([]string{"dr", "restore", snapKey, "--yes"})

		dDst := connect()
		t.Cleanup(func() { dDst.close() })
		return dDst
	}

	// 1. Pre-v26 snapshot (table missing): manifest contains NO known_devices table/rows at all.
	t.Run("pre_v26_table_missing", func(t *testing.T) {
		rows := append(baseSettings("LegacyPreV26Site"),
			snapshotRow{Table: "users", Row: json.RawMessage(`{"id":"kd-pre-sup","username":"kdpresup","display_name":"Pre26 Admin","email":"","verified":false,"password":"invalid","role":"superadmin","status":"active","quota":0,"pool":null,"preferences":{},"totp":"","last_step":-1,"recovery":[],"created":"2025-12-01T00:00:00Z"}`)},
			snapshotRow{Table: "users", Row: json.RawMessage(`{"id":"kd-pre-u","username":"kdpreu","display_name":"Pre26 User","email":"","verified":false,"password":"invalid","role":"user","status":"active","quota":67108864,"pool":null,"preferences":{},"totp":"","last_step":-1,"recovery":[],"created":"2025-12-02T00:00:00Z"}`)},
		)
		dDst := restoreSyntheticManifest(t, "snapkdpre26", rows)
		if dDst.one("select 1 x from information_schema.tables where table_schema='drive' and table_name='known_devices'") == nil {
			t.Fatal("restored v29 target must retain drive.known_devices table")
		}
		if n := dDst.one("select count(*) n from users where id in ('kd-pre-sup','kd-pre-u')").n("n"); n != 2 {
			t.Fatalf("expected 2 restored pre-v26 users, got %d", n)
		}
		if n := dDst.one("select count(*) n from known_devices").n("n"); n != 0 {
			t.Fatalf("pre-v26 snapshot without known_devices table must restore 0 rows (no fabricated devices), got %d", n)
		}
	})

	// 2. v26 snapshot (table present): preserves full per-user rows, normalizes omitted/null browser & os to '',
	//    and recognizes the restored device on subsequent login without emitting a duplicate new-device alert.
	t.Run("v26_rows_and_missing_fields", func(t *testing.T) {
		t.Setenv("DRIVE_TRUST_LOCAL_PROXY", "")
		const synthPass = "LegacyKdV26Strong!2026"
		passHash := passwordOp(synthPass, "")
		fpKnown := digest("device:kd-v26-u:Chrome:Windows:127.0.0.0/24")
		fpOmitted := digest("device:kd-v26-u:legacy-omitted-fields")
		fpSup := digest("device:kd-v26-sup:Firefox:Linux:127.0.0.0/24")

		const (
			knownCreated   = "2026-01-10T01:02:03Z"
			knownLastSeen  = "2026-01-15T04:05:06Z"
			omitCreated    = "2026-01-11T02:03:04Z"
			omitLastSeen   = "2026-01-12T05:06:07Z"
			supCreated     = "2026-01-09T00:00:00Z"
			supLastSeen    = "2026-01-14T00:00:00Z"
		)

		rows := append(baseSettings("LegacyV26Site"),
			snapshotRow{Table: "users", Row: json.RawMessage(`{"id":"kd-v26-sup","username":"kdv26sup","display_name":"V26 Admin","email":"","verified":false,"password":"invalid","role":"superadmin","status":"active","quota":0,"pool":null,"preferences":{},"totp":"","last_step":-1,"recovery":[],"created":"2026-01-01T00:00:00Z"}`)},
			snapshotRow{Table: "users", Row: json.RawMessage(fmt.Sprintf(`{"id":"kd-v26-u","username":"kdv26u","display_name":"V26 User","email":"","verified":false,"password":%q,"role":"user","status":"active","quota":67108864,"pool":null,"preferences":{},"totp":"","last_step":-1,"recovery":[],"created":"2026-01-02T00:00:00Z"}`, passHash))},
			snapshotRow{Table: "known_devices", Row: json.RawMessage(fmt.Sprintf(`{"uid":"kd-v26-u","fingerprint":%q,"browser":"Chrome","os":"Windows","created":%q,"last_seen":%q}`, fpKnown, knownCreated, knownLastSeen))},
			// Field-missing row: strictly omits `browser` and sets `os: null` to exercise backup.go normalization.
			snapshotRow{Table: "known_devices", Row: json.RawMessage(fmt.Sprintf(`{"uid":"kd-v26-u","fingerprint":%q,"os":null,"created":%q,"last_seen":%q}`, fpOmitted, omitCreated, omitLastSeen))},
			snapshotRow{Table: "known_devices", Row: json.RawMessage(fmt.Sprintf(`{"uid":"kd-v26-sup","fingerprint":%q,"browser":"Firefox","os":"Linux","created":%q,"last_seen":%q}`, fpSup, supCreated, supLastSeen))},
		)
		dDst := restoreSyntheticManifest(t, "snapkdv26", rows)

		if n := dDst.one("select count(*) n from known_devices").n("n"); n != 3 {
			t.Fatalf("expected 3 restored v26 known_devices rows, got %d", n)
		}
		if n := dDst.one("select count(*) n from known_devices where uid='kd-v26-u'").n("n"); n != 2 {
			t.Fatalf("expected 2 known_devices rows owned by kd-v26-u, got %d", n)
		}
		if n := dDst.one("select count(*) n from known_devices where uid='kd-v26-sup'").n("n"); n != 1 {
			t.Fatalf("expected 1 known_devices row owned by kd-v26-sup, got %d", n)
		}

		// Verify full row values preserved verbatim.
		rKnown := dDst.one("select uid,fingerprint,browser,os,created,last_seen from known_devices where uid='kd-v26-u' and fingerprint=$1", fpKnown)
		if rKnown == nil || rKnown.s("browser") != "Chrome" || rKnown.s("os") != "Windows" || rKnown.s("created") != knownCreated || rKnown.s("last_seen") != knownLastSeen {
			t.Fatalf("restored full known_devices row mismatch: got %v", rKnown)
		}

		// Verify omitted browser & null os normalized to non-NULL empty strings while preserving attribution & timestamps.
		rOmit := dDst.one("select uid,fingerprint,browser,os,browser is not null browser_nn,os is not null os_nn,created,last_seen from known_devices where uid='kd-v26-u' and fingerprint=$1", fpOmitted)
		if rOmit == nil || !rOmit.b("browser_nn") || !rOmit.b("os_nn") || rOmit.s("browser") != "" || rOmit.s("os") != "" || rOmit.s("created") != omitCreated || rOmit.s("last_seen") != omitLastSeen {
			t.Fatalf("restored field-omitted known_devices row mismatch: got %v", rOmit)
		}

		// Verify distinct superadmin row ownership & values preserved verbatim.
		rSup := dDst.one("select uid,fingerprint,browser,os,created,last_seen from known_devices where uid='kd-v26-sup' and fingerprint=$1", fpSup)
		if rSup == nil || rSup.s("browser") != "Firefox" || rSup.s("os") != "Linux" || rSup.s("created") != supCreated || rSup.s("last_seen") != supLastSeen {
			t.Fatalf("restored superadmin known_devices row mismatch: got %v", rSup)
		}

		// Runtime continuity check (smtp.enabled=false -> zero mail): login from restored known Chrome/Windows
		// loopback device updates last_seen without duplicating the row or emitting a new-device alert.
		req := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/login", jsonPayload(M{"username": "kdv26u", "password": synthPass}))
		req.RemoteAddr = "127.0.0.1:41001"
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		rec := httptest.NewRecorder()
		serve(rec, req)
		if rec.Code != 200 {
			t.Fatalf("post-restore login from restored known device expected 200, got %d %s", rec.Code, rec.Body.String())
		}
		if n := dDst.one("select count(*) n from notifications where uid='kd-v26-u'").n("n"); n != 0 {
			t.Fatalf("restored known device must not trigger new-device notification, got %d", n)
		}
		if n := dDst.one("select count(*) n from known_devices where uid='kd-v26-u'").n("n"); n != 2 {
			t.Fatalf("restored known device login must not duplicate known_devices row, got %d", n)
		}
		rAfter := dDst.one("select created,last_seen from known_devices where uid='kd-v26-u' and fingerprint=$1", fpKnown)
		origSeen, err1 := time.Parse(time.RFC3339Nano, knownLastSeen)
		newSeen, err2 := time.Parse(time.RFC3339Nano, rAfter.s("last_seen"))
		if err1 != nil || err2 != nil || rAfter.s("created") != knownCreated || !newSeen.After(origSeen) {
			t.Fatalf("expected created=%q unchanged and last_seen > %q, got %v (errs %v/%v)", knownCreated, knownLastSeen, rAfter, err1, err2)
		}
	})
}
