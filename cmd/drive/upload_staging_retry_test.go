// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestRemoteStagingFullAndSmallBufferRetryAfter(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "stg-sup", "superadmin", 64<<20)
	remCookie := seedUserSession(d, "stg-rem", "user", 64<<20)
	locCookie := seedUserSession(d, "stg-loc", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	prevProfiles := profiles
	prevStagingBudget := remoteStagingBudget
	prevBatchBuf := batchMaxBuffer
	t.Cleanup(func() {
		profiles = prevProfiles
		remoteStagingBudget = prevStagingBudget
		batchMaxBuffer = prevBatchBuf
	})

	const wdPool = "stg-wd"
	const wdName = "Staging WebDAV SecretName"
	profiles = map[string]profile{
		"wd-stg": {Driver: "webdav", URL: "https://127.0.0.1:8499/store", User: "u", Secret: "s", Approved: true},
	}
	d.addPool(wdPool, wdName, 1<<20, 1)
	d.rows("update pools set driver='webdav',profile='wd-stg',endpoint_id=$1 where id=$2", profiles["wd-stg"].identity(), wdPool)

	// Pin remCookie strictly to the remote pool (allowOverflow=false).
	if r := callDrive("PATCH", "/api/v1/admin/users/stg-rem", superCookie, strings.NewReader(fmt.Sprintf(`{"poolRule":{"poolIds":[%q],"allowOverflow":false}}`, wdPool)), jsonHdr); r.Code != 200 {
		t.Fatalf("pin stg-rem to remote pool: %d %s", r.Code, r.Body.String())
	}

	// Seed one queued and one failed pending transfer (600 B + 600 B = 1200 B) occupying remote staging.
	const qBlob = "stg-blob-queued"
	const fBlob = "stg-blob-failed"
	d.rows("insert into blobs values($1,$2,600,$3)", qBlob, wdPool, strings.Repeat("a", 64))
	d.rows("insert into blobs values($1,$2,600,$3)", fBlob, wdPool, strings.Repeat("b", 64))
	d.rows("insert into transfers(pool,object,remote_name,status) values($1,$2,'stg-q','queued') on conflict (pool,object) do update set status=excluded.status", wdPool, qBlob)
	d.rows("insert into transfers(pool,object,remote_name,status) values($1,$2,'stg-f','failed') on conflict (pool,object) do update set status=excluded.status", wdPool, fBlob)
	qPath := filepath.Join(root, "postgres", "bulk", wdPool, qBlob)
	fPath := filepath.Join(root, "postgres", "bulk", wdPool, fBlob)
	if err := os.WriteFile(qPath, bytes.Repeat([]byte("q"), 600), 0600); err != nil {
		t.Fatalf("write queued staging blob: %v", err)
	}
	if err := os.WriteFile(fPath, bytes.Repeat([]byte("f"), 600), 0600); err != nil {
		t.Fatalf("write failed staging blob: %v", err)
	}

	// Set synthetic remote staging budget to 1500 B (1200 B already used, 300 B remaining).
	remoteStagingBudget = 1500

	// 1. POOL-13.3 + CR-01: tus create exceeding remaining staging returns 503 pool_staging_full + Retry-After, without leaking pool details.
	tusFull := callDrive("POST", "/api/upload/tus", remCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "400",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "remote-blocked.bin"}),
	})
	raTus, err := strconv.Atoi(strings.TrimSpace(tusFull.Header().Get("Retry-After")))
	tusBody := decodeJSON(t, tusFull)
	if tusFull.Code != 503 || tusBody.s("code") != "pool_staging_full" || err != nil || raTus <= 0 {
		t.Fatalf("tus remote staging full expected 503 pool_staging_full + Retry-After>0, got %d hdr=%q body=%s", tusFull.Code, tusFull.Header().Get("Retry-After"), tusFull.Body.String())
	}
	if strings.Contains(tusFull.Body.String(), wdName) || strings.Contains(tusFull.Body.String(), wdPool) || strings.Contains(strings.ToLower(tusFull.Body.String()), "webdav") {
		t.Fatalf("pool_staging_full user response leaked pool identity: %s", tusFull.Body.String())
	}

	// 2. Small-file multipart upload to remote pool also returns 503 pool_staging_full + Retry-After via group commit.
	mpBody, mpCT := multipartBody(t, "", "remote-small.txt", bytes.Repeat([]byte("R"), 400))
	mpFull := callDrive("POST", "/api/v1/files", remCookie, mpBody, map[string]string{"Content-Type": mpCT})
	raMP, err := strconv.Atoi(strings.TrimSpace(mpFull.Header().Get("Retry-After")))
	mpResp := decodeJSON(t, mpFull)
	if mpFull.Code != 503 || mpResp.s("code") != "pool_staging_full" || err != nil || raMP <= 0 {
		t.Fatalf("multipart remote staging full expected 503 pool_staging_full + Retry-After>0, got %d hdr=%q body=%s", mpFull.Code, mpFull.Header().Get("Retry-After"), mpFull.Body.String())
	}

	// 3. Local default pool writes remain completely unaffected (both tus and multipart succeed).
	locTus := callDrive("POST", "/api/upload/tus", locCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "500",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "local-ok.bin"}),
	})
	if locTus.Code != 201 {
		t.Fatalf("local tus upload must succeed while remote staging is full, got %d %s", locTus.Code, locTus.Body.String())
	}
	locPatch := callDrive("PATCH", locTus.Header().Get("Location"), locCookie, bytes.NewReader(bytes.Repeat([]byte("L"), 500)), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	if locPatch.Code != 204 || locPatch.Header().Get("Upload-File-Id") == "" {
		t.Fatalf("local tus patch/complete failed: %d %s", locPatch.Code, locPatch.Body.String())
	}
	locMPBody, locMPCT := multipartBody(t, "", "local-small.txt", bytes.Repeat([]byte("M"), 500))
	if locMP := callDrive("POST", "/api/v1/files", locCookie, locMPBody, map[string]string{"Content-Type": locMPCT}); locMP.Code != 200 {
		t.Fatalf("local multipart upload must succeed while remote staging is full, got %d %s", locMP.Code, locMP.Body.String())
	}

	// 4. Pending transfers (queued & failed) and their staging files must remain completely intact.
	if got := d.one("select count(*) n from transfers where pool=$1 and object in ($2,$3) and status in ('queued','failed')", wdPool, qBlob, fBlob).n("n"); got != 2 {
		t.Fatalf("pending remote transfers must never be deleted when staging is full, remaining=%d", got)
	}
	if _, statErr := os.Stat(qPath); statErr != nil {
		t.Fatalf("queued staging file unexpectedly removed: %v", statErr)
	}
	if _, statErr := os.Stat(fPath); statErr != nil {
		t.Fatalf("failed staging file unexpectedly removed: %v", statErr)
	}

	// 5. Admin pool listing reports staging_full when remaining remote staging reaches 0 and exposes remoteStagingUsed/Budget.
	remoteStagingBudget = 1200
	poolsRes := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	var wdItem M
	for _, raw := range poolsRes["items"].([]any) {
		it := M(raw.(map[string]any))
		if it.s("id") == wdPool {
			wdItem = it
			break
		}
	}
	if wdItem == nil || wdItem.s("effectiveStatus") != "full" || wdItem.s("unavailableReason") != "staging_full" || wdItem.b("canWrite") {
		t.Fatalf("expected remote pool effectiveStatus=full unavailableReason=staging_full, got %v", wdItem)
	}
	sumMap := M(poolsRes["summary"].(map[string]any))
	if jsonInt64(t, sumMap, "remoteStagingUsed") != 1200 || jsonInt64(t, sumMap, "remoteStagingBudget") != 1200 {
		t.Fatalf("unexpected remote staging summary: %v", sumMap)
	}

	// 6. Enabling allowOverflow=true lets remCookie overflow to default local pool cleanly while remote staging is full.
	if r := callDrive("PATCH", "/api/v1/admin/users/stg-rem", superCookie, strings.NewReader(fmt.Sprintf(`{"poolRule":{"poolIds":[%q],"allowOverflow":true}}`, wdPool)), jsonHdr); r.Code != 200 {
		t.Fatalf("enable allowOverflow: %d %s", r.Code, r.Body.String())
	}
	ovBody, ovCT := multipartBody(t, "", "overflow-ok.txt", bytes.Repeat([]byte("O"), 400))
	ovRes := callDrive("POST", "/api/v1/files", remCookie, ovBody, map[string]string{"Content-Type": ovCT})
	if ovRes.Code != 200 {
		t.Fatalf("allowOverflow=true expected 200 on default pool, got %d %s", ovRes.Code, ovRes.Body.String())
	}
	ovFileID := decodeJSON(t, ovRes).s("id")
	if gotPool := d.one("select b.pool from versions v join blobs b on b.id=v.blob where v.file=$1 order by v.created desc limit 1", ovFileID).s("pool"); gotPool != "default" {
		t.Fatalf("allowOverflow upload expected default pool, got %q", gotPool)
	}

	// 7. Once staged transfers complete (status='done'), pinned remote pool accepts uploads again.
	if r := callDrive("PATCH", "/api/v1/admin/users/stg-rem", superCookie, strings.NewReader(fmt.Sprintf(`{"poolRule":{"poolIds":[%q],"allowOverflow":false}}`, wdPool)), jsonHdr); r.Code != 200 {
		t.Fatalf("restore allowOverflow=false: %d %s", r.Code, r.Body.String())
	}
	d.rows("update transfers set status='done',remote_name='done-key' where pool=$1 and object in ($2,$3)", wdPool, qBlob, fBlob)
	okAfterDrain := callDrive("POST", "/api/upload/tus", remCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "400",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "remote-resumed.bin"}),
	})
	if okAfterDrain.Code != 201 {
		t.Fatalf("remote tus create after staging drain expected 201, got %d %s", okAfterDrain.Code, okAfterDrain.Body.String())
	}

	// 8. UPL-03 + CR-01: Small-file memory buffer full returns 503 busy with Retry-After header.
	batchMaxBuffer = 600
	bufBody, bufCT := multipartBody(t, "", "buffer-full.txt", bytes.Repeat([]byte("B"), 200))
	bufRes := callDrive("POST", "/api/v1/files", locCookie, bufBody, map[string]string{"Content-Type": bufCT})
	raBuf, err := strconv.Atoi(strings.TrimSpace(bufRes.Header().Get("Retry-After")))
	bufResp := decodeJSON(t, bufRes)
	if bufRes.Code != 503 || bufResp.s("code") != "busy" || err != nil || raBuf <= 0 {
		t.Fatalf("small-file buffer full expected 503 busy + Retry-After>0, got %d hdr=%q body=%s", bufRes.Code, bufRes.Header().Get("Retry-After"), bufRes.Body.String())
	}
}

func TestPoolNoSingleFitVsCapacityBoundary(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "fit-sup", "superadmin", 64<<20)
	siteCookie := seedUserSession(d, "fit-site", "user", 64<<20)
	pinCookie := seedUserSession(d, "fit-pin", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	prevStat := statPoolFS
	t.Cleanup(func() { statPoolFS = prevStat })

	const poolB = "fit-b"
	const poolBName = "Fit Pool SecretName"
	d.addPool(poolB, poolBName, 4096, 1)
	d.rows("update pools set budget=4096 where id='default'")

	// Distinct filesystems: default (4096 writable, dev=301) + fit-b (4096 writable, dev=302) = 8192 combined, neither >= 6000.
	defaultWritable := int64(1 << 20)
	statPoolFS = func(path string) (fsStats, error) {
		if filepath.Base(path) == poolB {
			return fsStats{dev: 302, free: 100 << 20, rawWritable: 1 << 20}, nil
		}
		return fsStats{dev: 301, free: 100 << 20, rawWritable: defaultWritable}, nil
	}

	// 1. POOL-06.2: multi-pool combined writable (8192) >= 6000, no single pool fits -> 507 pool_no_single_fit, zero uploads created, zero pool leak.
	tusSplit := callDrive("POST", "/api/upload/tus", siteCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "6000",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "split-6000.bin"}),
	})
	tusSplitBody := decodeJSON(t, tusSplit)
	if tusSplit.Code != 507 || tusSplitBody.s("code") != "pool_no_single_fit" {
		t.Fatalf("multi-pool split tus expected 507 pool_no_single_fit, got %d %s", tusSplit.Code, tusSplit.Body.String())
	}
	if strings.Contains(tusSplit.Body.String(), poolB) || strings.Contains(tusSplit.Body.String(), poolBName) {
		t.Fatalf("pool_no_single_fit leaked pool identity: %s", tusSplit.Body.String())
	}
	if got := d.one("select count(*) n from uploads where uid='fit-site'").n("n"); got != 0 {
		t.Fatalf("rejected pool_no_single_fit must not create upload session, got %d", got)
	}

	mpSplitBody, mpSplitCT := multipartBody(t, "", "split-6000.txt", bytes.Repeat([]byte("S"), 6000))
	mpSplit := callDrive("POST", "/api/v1/files", siteCookie, mpSplitBody, map[string]string{"Content-Type": mpSplitCT})
	if mpSplit.Code != 507 || decodeJSON(t, mpSplit).s("code") != "pool_no_single_fit" {
		t.Fatalf("multi-pool split multipart expected 507 pool_no_single_fit, got %d %s", mpSplit.Code, mpSplit.Body.String())
	}

	// 2. Total combined writable (8192) < 9000 -> preserves 507 capacity.
	tusOverAll := callDrive("POST", "/api/upload/tus", siteCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "9000",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "over-all-9000.bin"}),
	})
	if tusOverAll.Code != 507 || decodeJSON(t, tusOverAll).s("code") != "capacity" {
		t.Fatalf("upload exceeding combined multi-pool writable expected 507 capacity, got %d %s", tusOverAll.Code, tusOverAll.Body.String())
	}

	// 3. Pinned single pool with allowOverflow=false stays 507 capacity (never counts unallowed default pool).
	if r := callDrive("PATCH", "/api/v1/admin/users/fit-pin", superCookie, strings.NewReader(fmt.Sprintf(`{"poolRule":{"poolIds":[%q],"allowOverflow":false}}`, poolB)), jsonHdr); r.Code != 200 {
		t.Fatalf("pin fit-pin to fit-b: %d %s", r.Code, r.Body.String())
	}
	pinBody, pinCT := multipartBody(t, "", "pin-6000.txt", bytes.Repeat([]byte("P"), 6000))
	pinRes := callDrive("POST", "/api/v1/files", pinCookie, pinBody, map[string]string{"Content-Type": pinCT})
	if pinRes.Code != 507 || decodeJSON(t, pinRes).s("code") != "capacity" {
		t.Fatalf("pinned single pool without overflow expected 507 capacity, got %d %s", pinRes.Code, pinRes.Body.String())
	}

	// 4. Pinned pool with allowOverflow=true considers both fit-b and site default -> 507 pool_no_single_fit.
	if r := callDrive("PATCH", "/api/v1/admin/users/fit-pin", superCookie, strings.NewReader(fmt.Sprintf(`{"poolRule":{"poolIds":[%q],"allowOverflow":true}}`, poolB)), jsonHdr); r.Code != 200 {
		t.Fatalf("enable allowOverflow for fit-pin: %d %s", r.Code, r.Body.String())
	}
	pinOvBody, pinOvCT := multipartBody(t, "", "pin-ov-6000.txt", bytes.Repeat([]byte("O"), 6000))
	pinOvRes := callDrive("POST", "/api/v1/files", pinCookie, pinOvBody, map[string]string{"Content-Type": pinOvCT})
	if pinOvRes.Code != 507 || decodeJSON(t, pinOvRes).s("code") != "pool_no_single_fit" {
		t.Fatalf("pinned pool with allowOverflow and combined 8192>=6000 expected 507 pool_no_single_fit, got %d %s", pinOvRes.Code, pinOvRes.Body.String())
	}

	// 5. Same-FS capacity group clamping: default (4096) + fit-c (4096) sharing dev=301 with rawWritable=5000 < 6000 must NOT double-count -> 507 capacity.
	const poolC = "fit-c"
	d.addPool(poolC, "Fit Same FS Pool", 4096, 1)
	d.rows("update pools set status='readonly' where id=$1", poolB)
	defaultWritable = 5000
	sameFSRes := callDrive("POST", "/api/upload/tus", siteCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "6000",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "same-fs-6000.bin"}),
	})
	if sameFSRes.Code != 507 || decodeJSON(t, sameFSRes).s("code") != "capacity" {
		t.Fatalf("same-FS clamped writable (5000<6000) expected 507 capacity, got %d %s", sameFSRes.Code, sameFSRes.Body.String())
	}
}
