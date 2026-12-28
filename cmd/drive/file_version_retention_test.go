// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

func TestFileVersionRetentionByDaysAndCountUnion(t *testing.T) {
	_, d := setupDriveFixture(t)
	cookieSuper := seedUserSession(d, "ver-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "ver-admin", "admin", 64<<20)
	cookieUser := seedUserSession(d, "ver-user", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	upload := func(cookie, parentID, name string, payload []byte, conflict string) M {
		t.Helper()
		body, ct := multipartBody(t, parentID, name, payload)
		target := "/api/v1/files"
		if conflict != "" {
			target += "?conflict=" + conflict
		}
		rec := callDrive("POST", target, cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s (%s): %d %s", name, conflict, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	shaHex := func(b []byte) string {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}
	userUsed := func(uid string) int64 {
		return d.user(uid).n("used")
	}

	// 1. Existing permission boundary (superadmin-only for /admin/settings/storage) + stock/legacy default (versionDays omitted -> 0 off).
	if r := callDrive("GET", "/api/v1/admin/settings/storage", cookieAdmin, nil, nil); r.Code != 403 {
		t.Fatalf("ordinary admin GET /admin/settings/storage expected 403, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/storage", cookieAdmin, strings.NewReader(`{"version":1,"values":{"maxVersions":10,"versionDays":7,"trashDays":30}}`), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin PATCH /admin/settings/storage expected 403, got %d", r.Code)
	}

	// Simulate legacy DB row without versionDays key; GET must normalize to versionDays=0, and privacy retention must reflect it.
	d.rows(`update settings set vals=vals - 'versionDays' where section='storage'`)
	storGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/storage", cookieSuper, nil, nil))
	storVer := int64(storGet["version"].(float64))
	storVals := M(storGet["values"].(map[string]any))
	if storVals.n("maxVersions") != 10 || storVals.n("versionDays") != 0 {
		t.Fatalf("expected legacy storage defaults maxVersions=10, versionDays=0, got %v", storVals)
	}
	priv0 := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))
	ret0 := M(priv0["retention"].(map[string]any))
	if ret0.n("maxVersions") != 10 || ret0.n("versionDays") != 0 {
		t.Fatalf("privacy retention expected maxVersions=10, versionDays=0, got %v", ret0)
	}

	// 2. Validation boundaries for versionDays (0..365 integer only).
	for _, badBody := range []string{
		fmt.Sprintf(`{"version":%d,"values":{"maxVersions":10,"trashDays":30,"versionDays":-1}}`, storVer),
		fmt.Sprintf(`{"version":%d,"values":{"maxVersions":10,"trashDays":30,"versionDays":366}}`, storVer),
		fmt.Sprintf(`{"version":%d,"values":{"maxVersions":10,"trashDays":30,"versionDays":1.5}}`, storVer),
		fmt.Sprintf(`{"version":%d,"values":{"maxVersions":10,"trashDays":30,"versionDays":"7"}}`, storVer),
		fmt.Sprintf(`{"version":%d,"values":{"maxVersions":10,"trashDays":30,"versionDays":true}}`, storVer),
		fmt.Sprintf(`{"version":%d,"values":{"maxVersions":10,"trashDays":30,"versionDays":null}}`, storVer),
	} {
		if r := callDrive("PATCH", "/api/v1/admin/settings/storage", cookieSuper, strings.NewReader(badBody), jsonHdr); r.Code != 400 {
			t.Fatalf("expected 400 for invalid storage payload %s, got %d %s", badBody, r.Code, r.Body.String())
		}
	}

	// 3. FILE-06.1 baseline with versionDays=0 (off): 12 overwrites keep exactly 10 versions and reduce user quota accordingly.
	f1 := upload(cookieUser, "", "count-only.txt", []byte(strings.Repeat("a", 100)), "")
	f1ID := f1.s("id")
	for i := 2; i <= 12; i++ {
		payload := []byte(strings.Repeat("b", 100*i))
		upload(cookieUser, "", "count-only.txt", payload, "overwrite")
	}
	f1Vers := d.rows("select v.id,b.size from versions v join blobs b on b.id=v.blob where v.file=$1 order by v.seq asc", f1ID)
	if len(f1Vers) != 10 {
		t.Fatalf("FILE-06.1 expected 10 versions after 12 uploads with versionDays=0, got %d", len(f1Vers))
	}
	// Retained versions are #3..#12: sizes 300+400+...+1200 = 7500 bytes (versions #1=100, #2=200 pruned).
	var expectedF1Bytes int64
	for i := 3; i <= 12; i++ {
		expectedF1Bytes += int64(100 * i)
	}
	if got := userUsed("ver-user"); got != expectedF1Bytes {
		t.Fatalf("FILE-06.1 expected user quota used=%d after pruning oldest 2 versions, got %d", expectedF1Bytes, got)
	}

	// 4. Enable day-based retention: maxVersions=2, versionDays=7 (union retention).
	upd1Rec := callDrive("PATCH", "/api/v1/admin/settings/storage", cookieSuper,
		strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"maxVersions":2,"versionDays":7,"trashDays":30}}`, storVer)), jsonHdr)
	if upd1Rec.Code != 200 {
		t.Fatalf("PATCH storage maxVersions=2, versionDays=7 failed: %d %s", upd1Rec.Code, upd1Rec.Body.String())
	}
	storVer = int64(decodeJSON(t, upd1Rec)["version"].(float64))

	// Legacy client PATCH omitting versionDays preserves versionDays=7 instead of silently resetting it.
	updCompatRec := callDrive("PATCH", "/api/v1/admin/settings/storage", cookieSuper,
		strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"maxVersions":2,"trashDays":30}}`, storVer)), jsonHdr)
	if updCompatRec.Code != 200 {
		t.Fatalf("legacy PATCH omitting versionDays failed: %d %s", updCompatRec.Code, updCompatRec.Body.String())
	}
	updCompat := decodeJSON(t, updCompatRec)
	storVer = int64(updCompat["version"].(float64))
	if M(updCompat["values"].(map[string]any)).n("versionDays") != 7 {
		t.Fatalf("legacy PATCH omitting versionDays must preserve 7, got %v", updCompat["values"])
	}
	priv1 := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))
	ret1 := M(priv1["retention"].(map[string]any))
	if ret1.n("maxVersions") != 2 || ret1.n("versionDays") != 7 {
		t.Fatalf("privacy retention expected live maxVersions=2, versionDays=7, got %v", ret1)
	}

	// Upload 5 distinct versions of a new file within the 7-day window -> ALL 5 must be retained (not truncated to maxVersions=2).
	cookieUser2 := seedUserSession(d, "ver-u2", "user", 64<<20)
	vPayloads := [][]byte{
		[]byte(strings.Repeat("1", 111)),
		[]byte(strings.Repeat("2", 222)),
		[]byte(strings.Repeat("3", 333)),
		[]byte(strings.Repeat("4", 444)),
		[]byte(strings.Repeat("5", 555)),
	}
	f2 := upload(cookieUser2, "", "union.txt", vPayloads[0], "")
	f2ID := f2.s("id")
	for i := 1; i < len(vPayloads); i++ {
		upload(cookieUser2, "", "union.txt", vPayloads[i], "overwrite")
	}
	f2Vers := d.rows("select v.id,v.blob,b.size,b.hash from versions v join blobs b on b.id=v.blob where v.file=$1 order by v.seq asc", f2ID)
	if len(f2Vers) != 5 {
		t.Fatalf("union retention (maxVersions=2, versionDays=7) expected all 5 recent versions kept, got %d", len(f2Vers))
	}
	sum5 := int64(111 + 222 + 333 + 444 + 555)
	if got := userUsed("ver-u2"); got != sum5 {
		t.Fatalf("expected user-2 used=%d covering all 5 retained versions, got %d", sum5, got)
	}

	// 5. FILE-06.2 restore old version (v1) within 7-day window -> creates version #6 with v1 hash, count +1, quota increases.
	// First verify quota enforcement rolls back restore cleanly when quota is too tight.
	d.rows("update users set quota=$2 where id=$1", "ver-u2", sum5+50)
	if r := callDrive("POST", "/api/v1/files/"+f2ID+"/versions/"+f2Vers[0].s("id")+"/restore", cookieUser2, strings.NewReader(`{}`), jsonHdr); r.Code != 507 {
		t.Fatalf("restore exceeding quota expected 507, got %d %s", r.Code, r.Body.String())
	}
	if cnt := d.one("select count(*) n from versions where file=$1", f2ID).n("n"); cnt != 5 {
		t.Fatalf("failed quota restore must roll back cleanly leaving 5 versions, got %d", cnt)
	}
	d.rows("update users set quota=$2 where id=$1", "ver-u2", int64(64<<20))
	if r := callDrive("POST", "/api/v1/files/"+f2ID+"/versions/"+f2Vers[0].s("id")+"/restore", cookieUser2, strings.NewReader(`{}`), jsonHdr); r.Code != 204 {
		t.Fatalf("FILE-06.2 restore v1 expected 204, got %d %s", r.Code, r.Body.String())
	}
	f2VersAfterRestore := d.rows("select v.id,v.blob,b.size,b.hash from versions v join blobs b on b.id=v.blob where v.file=$1 order by v.seq asc", f2ID)
	if len(f2VersAfterRestore) != 6 {
		t.Fatalf("FILE-06.2 expected 6 versions after restoring v1 within 7d window, got %d", len(f2VersAfterRestore))
	}
	if curHash := f2VersAfterRestore[5].s("hash"); curHash != shaHex(vPayloads[0]) {
		t.Fatalf("FILE-06.2 restored current version hash mismatch: got %s want %s", curHash, shaHex(vPayloads[0]))
	}
	if got := userUsed("ver-u2"); got != sum5+111 {
		t.Fatalf("FILE-06.2 expected used=%d after restore, got %d", sum5+111, got)
	}

	// 6. Conservative time-origin boundary + periodic cleanExpiredVersions + DR-07 deferred purge:
	// Backdate v1=-12d, v2=-10d, v3=-8d, v4=-1d, v5=-12h, v6=-1h.
	// - v1 (created -12d, superseded at -10d) & v2 (created -10d, superseded at -8d): BOTH older than 7d and rn > 2 -> PRUNED.
	// - v3 (created -8d, superseded at -1d): active within last 7d -> CONSERVATIVELY RETAINED.
	// - v4 (-1d), v5 (-12h), v6 (-1h, current): RETAINED.
	ageHours := []int64{288, 240, 192, 24, 12, 1}
	for i, hrs := range ageHours {
		d.rows("update versions set created=now()-make_interval(hours => $2) where id=$1", f2VersAfterRestore[i].s("id"), hrs)
	}
	v2BlobID := f2VersAfterRestore[1].s("blob") // unique to v2 (v1 blob is still referenced by restored v6)

	// Enable backup setting flag to verify DR-07 deferred purge trigger on unreferenced pruned blob.
	d.rows(`update settings set vals=vals || '{"enabled":true,"retainDays":14}'::jsonb where section='backup'`)
	d.cleanExpiredVersions()
	d.rows("delete from blobs b where not exists(select from versions where blob=b.id) and not exists(select from replicas where blob=b.id)")
	d.rows(`update settings set vals=vals || '{"enabled":false}'::jsonb where section='backup'`)

	remVers := d.rows("select v.id from versions v where v.file=$1 order by v.seq asc", f2ID)
	if len(remVers) != 4 {
		t.Fatalf("expected 4 remaining versions (v3 conservatively kept, v4, v5, v6; v1 & v2 pruned), got %d", len(remVers))
	}
	for i, wantIdx := range []int{2, 3, 4, 5} {
		if remVers[i].s("id") != f2VersAfterRestore[wantIdx].s("id") {
			t.Fatalf("remaining version[%d] expected %s, got %s", i, f2VersAfterRestore[wantIdx].s("id"), remVers[i].s("id"))
		}
	}
	// Used quota must drop by pruned v1 (111) + v2 (222) = 333 bytes -> remaining 333+444+555+111 = 1443 bytes.
	if got := userUsed("ver-u2"); got != int64(333+444+555+111) {
		t.Fatalf("expected user-2 used=%d after periodic expiry, got %d", 333+444+555+111, got)
	}
	// Pruned unreferenced v2 blob must be in garbage with deferred DR-07 eligible > now() + 10 days.
	gRow := d.one("select (eligible > now() + interval '10 days') deferred from garbage where object=$1", v2BlobID)
	if gRow == nil || !gRow.b("deferred") {
		t.Fatalf("expected pruned unreferenced blob %s to enter DR-07 deferred garbage, got %v", v2BlobID, gRow)
	}

	// 7. Trashed files (both directly trashed and inside a trashed folder) must NOT have versions pruned by cleanExpiredVersions.
	folderRec := callDrive("POST", "/api/v1/folders", cookieUser2, strings.NewReader(`{"parentId":"","name":"TrashDir"}`), jsonHdr)
	if folderRec.Code != 200 {
		t.Fatalf("mkdir TrashDir: %d %s", folderRec.Code, folderRec.Body.String())
	}
	trashDirID := decodeJSON(t, folderRec).s("id")
	fTrashed := upload(cookieUser2, trashDirID, "in-trash.txt", []byte("t1"), "")
	fTrashedID := fTrashed.s("id")
	upload(cookieUser2, trashDirID, "in-trash.txt", []byte("t2"), "overwrite")
	upload(cookieUser2, trashDirID, "in-trash.txt", []byte("t3"), "overwrite")
	upload(cookieUser2, trashDirID, "in-trash.txt", []byte("t4"), "overwrite")
	d.rows("update versions set created=now()-interval '20 days' where file=$1", fTrashedID)
	if r := callDrive("DELETE", "/api/v1/files/"+trashDirID, cookieUser2, nil, nil); r.Code != 204 {
		t.Fatalf("soft-delete TrashDir: %d %s", r.Code, r.Body.String())
	}
	d.cleanExpiredVersions()
	if cnt := d.one("select count(*) n from versions where file=$1", fTrashedID).n("n"); cnt != 4 {
		t.Fatalf("cleanExpiredVersions must not prune versions inside trashed folder, got %d", cnt)
	}

	// 8. Current version unconditional protection even when maxVersions=1 and ALL versions are older than versionDays.
	updOneRec := callDrive("PATCH", "/api/v1/admin/settings/storage", cookieSuper,
		strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"maxVersions":1,"versionDays":7,"trashDays":30}}`, storVer)), jsonHdr)
	if updOneRec.Code != 200 {
		t.Fatalf("PATCH maxVersions=1 failed: %d %s", updOneRec.Code, updOneRec.Body.String())
	}
	storVer = int64(decodeJSON(t, updOneRec)["version"].(float64))

	fCur := upload(cookieUser2, "", "old-current.txt", []byte("old-1"), "")
	fCurID := fCur.s("id")
	upload(cookieUser2, "", "old-current.txt", []byte("old-2"), "overwrite")
	fCurLatest := upload(cookieUser2, "", "old-current.txt", []byte("old-3-current"), "overwrite")
	fCurLatestVerID := fCurLatest.s("versionId")
	curVers := d.rows("select id from versions where file=$1 order by seq asc", fCurID)
	d.rows("update versions set created=now()-interval '30 days' where id=$1", curVers[0].s("id"))
	d.rows("update versions set created=now()-interval '20 days' where id=$1", curVers[1].s("id"))
	d.rows("update versions set created=now()-interval '15 days' where id=$1", curVers[2].s("id"))
	d.cleanExpiredVersions()
	curAfter := d.rows("select id from versions where file=$1 order by seq asc", fCurID)
	if len(curAfter) != 1 || curAfter[0].s("id") != fCurLatestVerID {
		t.Fatalf("current version must always be protected even when older than versionDays; got %v want [%s]", curAfter, fCurLatestVerID)
	}

	// 9. Turning versionDays off (7 -> 0) must NOT retroactively sweep untouched files with > maxVersions versions;
	// subsequent overwrite on that file enforces maxVersions=1.
	// f2 currently has 4 versions while maxVersions=1.
	updOffRec := callDrive("PATCH", "/api/v1/admin/settings/storage", cookieSuper,
		strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"maxVersions":1,"versionDays":0,"trashDays":30}}`, storVer)), jsonHdr)
	if updOffRec.Code != 200 {
		t.Fatalf("PATCH versionDays=0 failed: %d %s", updOffRec.Code, updOffRec.Body.String())
	}
	d.cleanExpiredVersions()
	if cnt := d.one("select count(*) n from versions where file=$1", f2ID).n("n"); cnt != 4 {
		t.Fatalf("turning versionDays off must NOT retroactively sweep untouched file (expected 4), got %d", cnt)
	}
	upload(cookieUser2, "", "union.txt", []byte("after-off-v7"), "overwrite")
	if cnt := d.one("select count(*) n from versions where file=$1", f2ID).n("n"); cnt != 1 {
		t.Fatalf("overwrite after versionDays=0 must enforce maxVersions=1, got %d", cnt)
	}

	// 10. Verify storageVersionRetention helper handles legacy/missing and malformed configs safely.
	if mv, vd := storageVersionRetention(M{"maxVersions": float64(10), "trashDays": float64(30)}); mv != 10 || vd != 0 {
		t.Fatalf("legacy map without versionDays expected (10,0), got (%d,%d)", mv, vd)
	}
	if mv, vd := storageVersionRetention(M{"maxVersions": float64(0), "versionDays": float64(999)}); mv != 10 || vd != 365 {
		t.Fatalf("clamped storageVersionRetention expected (10,365), got (%d,%d)", mv, vd)
	}
}
