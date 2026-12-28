// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestFileVersionRetentionByDaysAndCountUnion(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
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
	runMaint := func() {
		t.Helper()
		d.rows("begin")
		d.runStorageMaintenance()
		d.rows("commit")
	}
	patchStorage := func(ver, maxVersions, versionDays int64) int64 {
		t.Helper()
		rec := callDrive("PATCH", "/api/v1/admin/settings/storage", cookieSuper,
			strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"maxVersions":%d,"versionDays":%d,"trashDays":30}}`, ver, maxVersions, versionDays)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("PATCH storage (maxVersions=%d, versionDays=%d) failed: %d %s", maxVersions, versionDays, rec.Code, rec.Body.String())
		}
		return int64(decodeJSON(t, rec)["version"].(float64))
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
	var expectedF1Bytes int64
	for i := 3; i <= 12; i++ {
		expectedF1Bytes += int64(100 * i)
	}
	if got := userUsed("ver-user"); got != expectedF1Bytes {
		t.Fatalf("FILE-06.1 expected user quota used=%d after pruning oldest 2 versions, got %d", expectedF1Bytes, got)
	}

	// 4. Enable day-based retention: maxVersions=2, versionDays=7 (union retention).
	storVer = patchStorage(storVer, 2, 7)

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

	// Upload 5 distinct versions within the 7-day window -> ALL 5 retained (not truncated to maxVersions=2).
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

	// 5. FILE-06.2 restore old version (v1) within 7-day window + quota overflow rollback protection.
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

	// 6. Write-time pruning with conservative time-origin protection + DR-07 deferred purge (global maintenance does NOT sweep untouched files):
	// Backdate v1=-12d, v2=-10d, v3=-8d, v4=-1d, v5=-12h, v6=-1h.
	// Before any new write, runMaint() leaves all 6 versions untouched.
	// On overwrite v7:
	// - v1 (-12d, superseded -10d) & v2 (-10d, superseded -8d): BOTH older than 7d and rn > 2 -> PRUNED.
	// - v3 (-8d, superseded -1d): active within last 7d -> CONSERVATIVELY RETAINED.
	// - v4 (-1d), v5 (-12h), v6 (-1h), v7 (now, current rn=1): RETAINED.
	ageHours := []int64{288, 240, 192, 24, 12, 1}
	for i, hrs := range ageHours {
		d.rows("update versions set created=now()-make_interval(hours => $2) where id=$1", f2VersAfterRestore[i].s("id"), hrs)
	}
	v2BlobID := f2VersAfterRestore[1].s("blob") // unique to v2 (v1 blob is still referenced by restored v6)
	runMaint()
	if cnt := d.one("select count(*) n from versions where file=$1", f2ID).n("n"); cnt != 6 {
		t.Fatalf("global background maintenance must not sweep untouched file versions, got %d", cnt)
	}
	v7Payload := []byte(strings.Repeat("7", 77))
	f2V7 := upload(cookieUser2, "", "union.txt", v7Payload, "overwrite")
	f2V7ID := f2V7.s("versionId")
	remVers := d.rows("select v.id from versions v where v.file=$1 order by v.seq asc", f2ID)
	if len(remVers) != 5 {
		t.Fatalf("write-time union prune expected 5 versions (v3 conservatively kept, v4, v5, v6, v7; v1 & v2 pruned), got %d", len(remVers))
	}
	for i, wantID := range []string{
		f2VersAfterRestore[2].s("id"),
		f2VersAfterRestore[3].s("id"),
		f2VersAfterRestore[4].s("id"),
		f2VersAfterRestore[5].s("id"),
		f2V7ID,
	} {
		if remVers[i].s("id") != wantID {
			t.Fatalf("remaining version[%d] expected %s, got %s", i, wantID, remVers[i].s("id"))
		}
	}
	if got := userUsed("ver-u2"); got != int64(333+444+555+111+77) {
		t.Fatalf("expected user-2 used=%d after write-time pruning of v1+v2, got %d", 333+444+555+111+77, got)
	}
	// Maintenance collects unreferenced v2 blob into DR-07 deferred garbage when backup is enabled.
	d.rows(`update settings set vals=vals || '{"enabled":true,"retainDays":14}'::jsonb where section='backup'`)
	runMaint()
	d.rows(`update settings set vals=vals || '{"enabled":false}'::jsonb where section='backup'`)
	gRow := d.one("select (eligible > now() + interval '10 days') deferred from garbage where object=$1", v2BlobID)
	if gRow == nil || !gRow.b("deferred") {
		t.Fatalf("expected pruned unreferenced blob %s to enter DR-07 deferred garbage, got %v", v2BlobID, gRow)
	}

	// 7. Retroactive setting-shortening guardrails (all untouched files MUST keep 100% of existing versions across maintenance):
	cookieRetro := seedUserSession(d, "ver-retro", "user", 64<<20)

	// 7a. Keep versionDays=7, lower maxVersions 10 -> 2 on an untouched file with 10 versions ALL older than 7 days.
	storVer = patchStorage(storVer, 10, 7)
	fLowerCnt := upload(cookieRetro, "", "lower-count.txt", []byte("lc-01"), "")
	fLowerCntID := fLowerCnt.s("id")
	for i := 2; i <= 10; i++ {
		upload(cookieRetro, "", "lower-count.txt", []byte(fmt.Sprintf("lc-%02d", i)), "overwrite")
	}
	lcVers := d.rows("select id from versions where file=$1 order by seq asc", fLowerCntID)
	if len(lcVers) != 10 {
		t.Fatalf("expected 10 seeded versions for lower-count test, got %d", len(lcVers))
	}
	for i, row := range lcVers {
		// All 10 versions aged 30d..12d ago (every version & its superseded timestamp strictly older than 7d).
		d.rows("update versions set created=now()-make_interval(days => $2) where id=$1", row.s("id"), int64(30-i*2))
	}
	usedBeforeLowerCnt := userUsed("ver-retro")
	storVer = patchStorage(storVer, 2, 7)
	runMaint()
	if cnt := d.one("select count(*) n from versions where file=$1", fLowerCntID).n("n"); cnt != 10 {
		t.Fatalf("lowering maxVersions 10->2 with versionDays=7 must NOT retroactively delete untouched file versions (want 10, got %d)", cnt)
	}
	if got := userUsed("ver-retro"); got != usedBeforeLowerCnt {
		t.Fatalf("lowering maxVersions 10->2 must leave untouched file quota intact (want %d, got %d)", usedBeforeLowerCnt, got)
	}

	// 7b. Keep maxVersions=2, shorten versionDays 30 -> 7 on an untouched file with 8-29d old superseded versions.
	storVer = patchStorage(storVer, 2, 30)
	fShortDays := upload(cookieRetro, "", "shorten-days.txt", []byte("sd-01"), "")
	fShortDaysID := fShortDays.s("id")
	for i := 2; i <= 6; i++ {
		upload(cookieRetro, "", "shorten-days.txt", []byte(fmt.Sprintf("sd-%02d", i)), "overwrite")
	}
	sdVers := d.rows("select id from versions where file=$1 order by seq asc", fShortDaysID)
	if len(sdVers) != 6 {
		t.Fatalf("expected 6 seeded versions for shorten-days test, got %d", len(sdVers))
	}
	// Ages 29d, 24d, 19d, 14d, 9d, 1d -> versions 1..4 created & superseded 9..29 days ago (all within 30d, all > 7d).
	for i, daysAgo := range []int64{29, 24, 19, 14, 9, 1} {
		d.rows("update versions set created=now()-make_interval(days => $2) where id=$1", sdVers[i].s("id"), daysAgo)
	}
	storVer = patchStorage(storVer, 2, 7)
	runMaint()
	if cnt := d.one("select count(*) n from versions where file=$1", fShortDaysID).n("n"); cnt != 6 {
		t.Fatalf("shortening versionDays 30->7 with maxVersions=2 must NOT retroactively delete 8-29d versions (want 6, got %d)", cnt)
	}

	// 7c. First enabling versionDays (0 -> 7) when an untouched legacy file already has > maxVersions old versions.
	storVer = patchStorage(storVer, 6, 0)
	fFirstOn := upload(cookieRetro, "", "first-enable.txt", []byte("fe-01"), "")
	fFirstOnID := fFirstOn.s("id")
	for i := 2; i <= 6; i++ {
		upload(cookieRetro, "", "first-enable.txt", []byte(fmt.Sprintf("fe-%02d", i)), "overwrite")
	}
	feVers := d.rows("select id from versions where file=$1 order by seq asc", fFirstOnID)
	for i, row := range feVers {
		d.rows("update versions set created=now()-make_interval(days => $2) where id=$1", row.s("id"), int64(25-i*2))
	}
	// Lower maxVersions to 2 while versionDays=0, then first enable versionDays=7 -> enabling protection must NOT delete legacy versions.
	storVer = patchStorage(storVer, 2, 0)
	runMaint()
	if cnt := d.one("select count(*) n from versions where file=$1", fFirstOnID).n("n"); cnt != 6 {
		t.Fatalf("lowering maxVersions 6->2 with versionDays=0 must keep 6 versions, got %d", cnt)
	}
	storVer = patchStorage(storVer, 2, 7)
	runMaint()
	if cnt := d.one("select count(*) n from versions where file=$1", fFirstOnID).n("n"); cnt != 6 {
		t.Fatalf("first enabling versionDays 0->7 must NOT retroactively delete legacy versions (want 6, got %d)", cnt)
	}

	// 7d. Disabling versionDays (7 -> 0), trashed folder protection, current-version protection, and subsequent write enforcement.
	folderRec := callDrive("POST", "/api/v1/folders", cookieUser2, strings.NewReader(`{"parentId":"","name":"TrashDir"}`), jsonHdr)
	if folderRec.Code != 200 {
		t.Fatalf("mkdir TrashDir: %d %s", folderRec.Code, folderRec.Body.String())
	}
	trashDirID := decodeJSON(t, folderRec).s("id")
	fTrashed := upload(cookieUser2, trashDirID, "in-trash.txt", []byte("t1"), "")
	fTrashedID := fTrashed.s("id")
	upload(cookieUser2, trashDirID, "in-trash.txt", []byte("t2"), "overwrite")
	upload(cookieUser2, trashDirID, "in-trash.txt", []byte("t3"), "overwrite")
	d.rows("update versions set created=now()-interval '20 days' where file=$1", fTrashedID)
	if r := callDrive("DELETE", "/api/v1/files/"+trashDirID, cookieUser2, nil, nil); r.Code != 204 {
		t.Fatalf("soft-delete TrashDir: %d %s", r.Code, r.Body.String())
	}

	storVer = patchStorage(storVer, 1, 7)
	fSingle := upload(cookieUser2, "", "old-single.txt", []byte("only-v1"), "")
	fSingleID := fSingle.s("id")
	fSingleVerID := fSingle.s("versionId")
	d.rows("update versions set created=now()-interval '30 days' where id=$1", fSingleVerID)

	_ = patchStorage(storVer, 1, 0)
	runMaint()
	if cnt := d.one("select count(*) n from versions where file=$1", fTrashedID).n("n"); cnt != 3 {
		t.Fatalf("maintenance must not prune versions inside trashed folder, got %d", cnt)
	}
	if cur := d.rows("select id from versions where file=$1", fSingleID); len(cur) != 1 || cur[0].s("id") != fSingleVerID {
		t.Fatalf("current version must always survive maintenance, got %v", cur)
	}
	if cnt := d.one("select count(*) n from versions where file=$1", f2ID).n("n"); cnt != 5 {
		t.Fatalf("turning versionDays 7->0 must NOT retroactively sweep untouched file (expected 5), got %d", cnt)
	}
	// Subsequent write on f2 applies current setting (maxVersions=1, versionDays=0) while protecting the new current version.
	f2Final := upload(cookieUser2, "", "union.txt", []byte("after-off-v8"), "overwrite")
	if cur := d.rows("select id from versions where file=$1", f2ID); len(cur) != 1 || cur[0].s("id") != f2Final.s("versionId") {
		t.Fatalf("overwrite after versionDays=0, maxVersions=1 must keep only current version %s, got %v", f2Final.s("versionId"), cur)
	}

	// 8. Verify storageVersionRetention helper handles legacy/missing and malformed configs safely.
	if mv, vd := storageVersionRetention(M{"maxVersions": float64(10), "trashDays": float64(30)}); mv != 10 || vd != 0 {
		t.Fatalf("legacy map without versionDays expected (10,0), got (%d,%d)", mv, vd)
	}
	if mv, vd := storageVersionRetention(M{"maxVersions": float64(0), "versionDays": float64(999)}); mv != 10 || vd != 365 {
		t.Fatalf("clamped storageVersionRetention expected (10,365), got (%d,%d)", mv, vd)
	}
}

func TestUserSpaceQuotaHistoricalVersionsSyncAnd507Guidance(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "spv-super", "superadmin", 64<<20)
	cookieA := seedUserSession(d, "spv-a", "user", 64<<20)
	cookieB := seedUserSession(d, "spv-b", "user", 64<<20)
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
	getSpace := func(cookie string) M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/space", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /space: %d %s", rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	getMeUsed := func(cookie string) int64 {
		t.Helper()
		rec := callDrive("GET", "/api/v1/me", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /me: %d %s", rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).n("used")
	}

	// Enable versionDays=7, maxVersions=2 so we can test expired-but-retained historical versions in /space.
	storGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/storage", cookieSuper, nil, nil))
	storVer := int64(storGet["version"].(float64))
	if r := callDrive("PATCH", "/api/v1/admin/settings/storage", cookieSuper,
		strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"maxVersions":2,"versionDays":7,"trashDays":30}}`, storVer)), jsonHdr); r.Code != 200 {
		t.Fatalf("PATCH storage: %d %s", r.Code, r.Body.String())
	}

	// 1. Create 7 distinct versioned files (proves topVersionedFiles limit > 5, up to 20) + 1 trashed file.
	// Coalesce independent v1 uploads and v2 overwrites through production smallBatcher to avoid sequential fsync stalls.
	type batchUp struct {
		name     string
		payload  []byte
		conflict string
	}
	runBatch := func(jobs []batchUp) []M {
		t.Helper()
		// Keep in-flight requests strictly below serve()'s cap(slots)=16 so smallBatcher
		// coalesces each wave without triggering 503 busy rejections.
		const maxWave = 12
		type prep struct {
			target string
			body   *bytes.Buffer
			ct     string
			job    batchUp
		}
		out := make([]M, len(jobs))
		var errs []string
		for start := 0; start < len(jobs); start += maxWave {
			end := start + maxWave
			if end > len(jobs) {
				end = len(jobs)
			}
			wave := jobs[start:end]
			preps := make([]prep, len(wave))
			for idx, j := range wave {
				body, ct := multipartBody(t, "", j.name, j.payload)
				target := "/api/v1/files"
				if j.conflict != "" {
					target += "?conflict=" + j.conflict
				}
				preps[idx] = prep{target: target, body: body, ct: ct, job: j}
			}
			recs := make([]*httptest.ResponseRecorder, len(preps))
			panics := make([]string, len(preps))
			var wg sync.WaitGroup
			for idx := range preps {
				wg.Add(1)
				go func(k int) {
					defer wg.Done()
					defer func() {
						if v := recover(); v != nil {
							panics[k] = fmt.Sprint(v)
						}
					}()
					p := preps[k]
					recs[k] = callDrive("POST", p.target, cookieA, p.body, map[string]string{"Content-Type": p.ct})
				}(idx)
			}
			wg.Wait()
			for idx := range preps {
				j := preps[idx].job
				if panics[idx] != "" {
					errs = append(errs, fmt.Sprintf("upload %s (%s) panicked: %s", j.name, j.conflict, panics[idx]))
					continue
				}
				rec := recs[idx]
				if rec == nil {
					errs = append(errs, fmt.Sprintf("upload %s (%s) returned nil response", j.name, j.conflict))
					continue
				}
				if rec.Code != 200 {
					errs = append(errs, fmt.Sprintf("upload %s (%s): %d %s", j.name, j.conflict, rec.Code, rec.Body.String()))
					continue
				}
				out[start+idx] = decodeJSON(t, rec)
			}
		}
		if len(errs) > 0 {
			t.Fatalf("upload batch errors (%d): %s", len(errs), strings.Join(errs, "; "))
		}
		return out
	}
	trashPayload := []byte(strings.Repeat("t", 1234))
	v1Jobs := make([]batchUp, 0, 8)
	v2Jobs := make([]batchUp, 0, 7)
	var expectedActive, expectedVersions int64
	for i := 1; i <= 7; i++ {
		name := fmt.Sprintf("ver-doc-%d.txt", i)
		p1 := []byte(strings.Repeat("a", 100*i))
		p2 := []byte(strings.Repeat("b", 200*i))
		v1Jobs = append(v1Jobs, batchUp{name: name, payload: p1})
		v2Jobs = append(v2Jobs, batchUp{name: name, payload: p2, conflict: "overwrite"})
		expectedVersions += int64(len(p1))
		expectedActive += int64(len(p2))
	}
	v1Jobs = append(v1Jobs, batchUp{name: "to-trash.txt", payload: trashPayload})
	v1Res := runBatch(v1Jobs)
	_ = runBatch(v2Jobs)
	fTrash := v1Res[7]

	recentFileID := v1Res[5].s("id")
	recentOldVerID := d.one("select id from versions where file=$1 order by seq asc limit 1", recentFileID).s("id")
	mainFileID := v1Res[6].s("id")
	// Add a 3rd version so mainFile has 2 historical versions; backdate all 3 past versionDays=7.
	p3 := []byte(strings.Repeat("c", 500))
	upload(cookieA, "", "ver-doc-7.txt", p3, "overwrite")
	expectedVersions += 1400
	expectedActive = expectedActive - 1400 + int64(len(p3))
	vers := d.rows("select id from versions where file=$1 order by seq asc", mainFileID)
	mainOldVerID := vers[0].s("id")
	d.rows("update versions set created=now()-interval '20 days' where id=$1", vers[0].s("id"))
	d.rows("update versions set created=now()-interval '15 days' where id=$1", vers[1].s("id"))
	d.rows("update versions set created=now()-interval '10 days' where id=$1", vers[2].s("id"))

	// Run maintenance: expired-but-retained versions stay intact and MUST remain visible in /space & /me.
	d.rows("begin")
	d.runStorageMaintenance()
	d.rows("commit")

	// Soft-delete one separate file into Trash.
	if r := callDrive("DELETE", "/api/v1/files/"+fTrash.s("id"), cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("soft-delete to-trash.txt: %d %s", r.Code, r.Body.String())
	}
	expectedTrash := int64(len(trashPayload))
	expectedUsed := expectedActive + expectedVersions + expectedTrash

	sp1 := getSpace(cookieA)
	if sp1.n("active") != expectedActive || sp1.n("versions") != expectedVersions || sp1.n("trash") != expectedTrash || sp1.n("used") != expectedUsed {
		t.Fatalf("GET /space breakdown mismatch: got active=%d versions=%d trash=%d used=%d; want %d/%d/%d/%d",
			sp1.n("active"), sp1.n("versions"), sp1.n("trash"), sp1.n("used"),
			expectedActive, expectedVersions, expectedTrash, expectedUsed)
	}
	if meUsed := getMeUsed(cookieA); meUsed != expectedUsed {
		t.Fatalf("GET /me used=%d must match GET /space used=%d", meUsed, expectedUsed)
	}
	topVer := sp1["topVersionedFiles"].([]any)
	if len(topVer) != 7 {
		t.Fatalf("expected all 7 versioned files in topVersionedFiles (limit 20), got %d", len(topVer))
	}
	// User B isolation: zero visibility into user A's files/versions.
	spB := getSpace(cookieB)
	if spB.n("used") != 0 || spB.n("versions") != 0 || len(spB["topVersionedFiles"].([]any)) != 0 {
		t.Fatalf("user B /space must stay isolated, got %v", spB)
	}

	// 2. Manual deletion of expired-but-retained historical version immediately frees quota in /space and /me,
	// leaves active untouched, and writes a 'version' change record for SSE/cross-tab sync.
	beforeChangeID := d.one("select coalesce(max(id),0) id from changes where owner=$1", "spv-a").n("id")
	if r := callDrive("DELETE", "/api/v1/files/"+mainFileID+"/versions/"+mainOldVerID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("DELETE historical version expected 204, got %d %s", r.Code, r.Body.String())
	}
	expectedVersions -= 700 // ver-doc-7 v1 size = 100*7
	expectedUsed = expectedActive + expectedVersions + expectedTrash
	sp2 := getSpace(cookieA)
	if sp2.n("active") != expectedActive || sp2.n("versions") != expectedVersions || sp2.n("used") != expectedUsed || getMeUsed(cookieA) != expectedUsed {
		t.Fatalf("after deleting expired historical version: space=%d/%d/%d me=%d want active=%d versions=%d used=%d",
			sp2.n("active"), sp2.n("versions"), sp2.n("used"), getMeUsed(cookieA), expectedActive, expectedVersions, expectedUsed)
	}
	if ch := d.one("select id,action from changes where owner=$1 and file=$2 and id>$3 order by id desc limit 1", "spv-a", mainFileID, beforeChangeID); ch == nil || ch.s("action") != "version" {
		t.Fatalf("manual version delete must record 'version' change for live sync, got %v", ch)
	}

	// 3. Restoring a historical version immediately updates active/versions/used; exceeding quota returns 507 with Space Analysis guidance.
	// Use recentFileID (ver-doc-6, v1=600 B, v2=1200 B, both created now -> within 7d window, so restore adds +600 B net).
	d.rows("update users set quota=$2 where id=$1", "spv-a", expectedUsed+100)
	overRec := callDrive("POST", "/api/v1/files/"+recentFileID+"/versions/"+recentOldVerID+"/restore", cookieA, strings.NewReader(`{}`), jsonHdr)
	if overRec.Code != 507 || !strings.Contains(overRec.Body.String(), "空间分析") {
		t.Fatalf("507 quota on restore must include Space Analysis guidance, got %d %s", overRec.Code, overRec.Body.String())
	}
	d.rows("update users set quota=$2 where id=$1", "spv-a", int64(64<<20))
	if r := callDrive("POST", "/api/v1/files/"+recentFileID+"/versions/"+recentOldVerID+"/restore", cookieA, strings.NewReader(`{}`), jsonHdr); r.Code != 204 {
		t.Fatalf("restore recent historical version expected 204, got %d %s", r.Code, r.Body.String())
	}
	// recentFile old current (1200 B) moves to versions; new restored current is 600 B (+600 B net used).
	expectedActive = expectedActive - 1200 + 600
	expectedVersions = expectedVersions + 1200
	expectedUsed = expectedActive + expectedVersions + expectedTrash
	sp3a := getSpace(cookieA)
	if sp3a.n("active") != expectedActive || sp3a.n("versions") != expectedVersions || sp3a.n("used") != expectedUsed || getMeUsed(cookieA) != expectedUsed {
		t.Fatalf("after restoring recent version: space=%d/%d/%d me=%d want %d/%d/%d",
			sp3a.n("active"), sp3a.n("versions"), sp3a.n("used"), getMeUsed(cookieA), expectedActive, expectedVersions, expectedUsed)
	}

	// Now restore mainFileID's expired v2 (1400 B): c.version prunes expired v2 (-1400 B) while making the restored copy current (+1400 B)
	// and shifting old current v3 (500 B) to versions.
	remMainVers := d.rows("select v.id,b.size from versions v join blobs b on b.id=v.blob where v.file=$1 order by v.seq asc", mainFileID)
	restoreTargetID := remMainVers[0].s("id")       // v2 (1400 B)
	restoreTargetSize := remMainVers[0].n("size")   // 1400 B
	curBeforeRestoreSize := remMainVers[1].n("size") // v3 (500 B)
	if r := callDrive("POST", "/api/v1/files/"+mainFileID+"/versions/"+restoreTargetID+"/restore", cookieA, strings.NewReader(`{}`), jsonHdr); r.Code != 204 {
		t.Fatalf("restore expired historical version expected 204, got %d %s", r.Code, r.Body.String())
	}
	expectedActive = expectedActive - curBeforeRestoreSize + restoreTargetSize
	expectedVersions = expectedVersions + curBeforeRestoreSize - restoreTargetSize
	expectedUsed = expectedActive + expectedVersions + expectedTrash
	sp3 := getSpace(cookieA)
	if sp3.n("active") != expectedActive || sp3.n("versions") != expectedVersions || sp3.n("used") != expectedUsed || getMeUsed(cookieA) != expectedUsed {
		t.Fatalf("after restore of expired version: space active=%d versions=%d used=%d me=%d; want %d/%d/%d",
			sp3.n("active"), sp3.n("versions"), sp3.n("used"), getMeUsed(cookieA),
			expectedActive, expectedVersions, expectedUsed)
	}

	// 4. Empty Trash immediately zeroes trash and reduces used in /space and /me.
	if r := callDrive("DELETE", "/api/v1/trash", cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("DELETE /trash expected 204, got %d %s", r.Code, r.Body.String())
	}
	expectedTrash = 0
	expectedUsed = expectedActive + expectedVersions
	sp4 := getSpace(cookieA)
	if sp4.n("trash") != 0 || sp4.n("used") != expectedUsed || getMeUsed(cookieA) != expectedUsed {
		t.Fatalf("after empty trash: trash=%d used=%d me=%d want 0/%d", sp4.n("trash"), sp4.n("used"), getMeUsed(cookieA), expectedUsed)
	}
}
