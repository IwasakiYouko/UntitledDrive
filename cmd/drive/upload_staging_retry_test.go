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
