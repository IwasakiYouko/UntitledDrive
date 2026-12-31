// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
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

func TestRemoteStagingAccountingLifecycleAndConcurrency(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "stgl-sup", "superadmin", 64<<20)
	aliceCookie := seedUserSession(d, "stgl-alice", "user", 64<<20)
	bobCookie := seedUserSession(d, "stgl-bob", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	prevProfiles := profiles
	prevStagingBudget := remoteStagingBudget
	prevExec := remoteExec
	prevBeforeCommit := copyBeforeCommitHook
	prevStat := statPoolFS
	t.Cleanup(func() {
		profiles = prevProfiles
		remoteStagingBudget = prevStagingBudget
		remoteExec = prevExec
		copyBeforeCommitHook = prevBeforeCommit
		statPoolFS = prevStat
	})

	const wdPool = "stgl-wd"
	const wdPool2 = "stgl-wd2"
	carolCookie := seedUserSession(d, "stgl-carol", "user", 64<<20)
	profiles = map[string]profile{
		"wd-life":  {Driver: "webdav", URL: "https://127.0.0.1:8498/store", User: "u", Secret: "s", Approved: true},
		"wd-life2": {Driver: "webdav", URL: "https://127.0.0.1:8497/store", User: "u", Secret: "s", Approved: true},
	}
	d.addPool(wdPool, "Lifecycle WebDAV", 1<<20, 1)
	d.rows("update pools set driver='webdav',profile='wd-life',endpoint_id=$1 where id=$2", profiles["wd-life"].identity(), wdPool)
	d.addPool(wdPool2, "Lifecycle WebDAV 2", 1<<20, 1)
	d.rows("update pools set driver='webdav',profile='wd-life2',endpoint_id=$1 where id=$2", profiles["wd-life2"].identity(), wdPool2)
	wdMarker := d.one("select marker from pools where id=$1", wdPool).s("marker")

	// Pin stgl-alice strictly to default (source file must stay local), stgl-bob to wdPool, and stgl-carol to wdPool2.
	if r := callDrive("PATCH", "/api/v1/admin/users/stgl-alice", superCookie, strings.NewReader(`{"poolRule":{"poolIds":["default"],"allowOverflow":false}}`), jsonHdr); r.Code != 200 {
		t.Fatalf("pin stgl-alice to default pool: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/users/stgl-bob", superCookie, strings.NewReader(fmt.Sprintf(`{"poolRule":{"poolIds":[%q],"allowOverflow":false}}`, wdPool)), jsonHdr); r.Code != 200 {
		t.Fatalf("pin stgl-bob to remote pool: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/users/stgl-carol", superCookie, strings.NewReader(fmt.Sprintf(`{"poolRule":{"poolIds":[%q],"allowOverflow":false}}`, wdPool2)), jsonHdr); r.Code != 200 {
		t.Fatalf("pin stgl-carol to second remote pool: %d %s", r.Code, r.Body.String())
	}

	getPoolState := func() (M, M) {
		rec := callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /admin/pools: %d %s", rec.Code, rec.Body.String())
		}
		res := decodeJSON(t, rec)
		var wdItem M
		for _, raw := range res["items"].([]any) {
			it := M(raw.(map[string]any))
			if it.s("id") == wdPool {
				wdItem = it
				break
			}
		}
		if wdItem == nil {
			t.Fatalf("remote pool %s missing from /admin/pools", wdPool)
		}
		return wdItem, M(res["summary"].(map[string]any))
	}

	// Create shared folder owned by bob (pinned to wdPool) and writable by alice (on default).
	mkRec := callDrive("POST", "/api/v1/folders", bobCookie, strings.NewReader(`{"parentId":"","name":"BobRemoteShare"}`), jsonHdr)
	if mkRec.Code != 200 {
		t.Fatalf("mkdir BobRemoteShare: %d %s", mkRec.Code, mkRec.Body.String())
	}
	bobFolder := decodeJSON(t, mkRec).s("id")
	d.rows("insert into shares(id,file,uid,permission) values('sh-stgl-b2a',$1,'stgl-alice','write')", bobFolder)

	// Alice uploads a 600 B source file on default pool.
	srcBody, srcCT := multipartBody(t, "", "src600.bin", bytes.Repeat([]byte("A"), 600))
	srcRec := callDrive("POST", "/api/v1/files", aliceCookie, srcBody, map[string]string{"Content-Type": srcCT})
	if srcRec.Code != 200 {
		t.Fatalf("upload src600: %d %s", srcRec.Code, srcRec.Body.String())
	}
	srcFileID := decodeJSON(t, srcRec).s("id")
	if gotPool := d.one("select b.pool from versions v join blobs b on b.id=v.blob where v.file=$1 order by v.created desc limit 1", srcFileID).s("pool"); gotPool != "default" {
		t.Fatalf("src600.bin expected on default pool, got %q", gotPool)
	}

	// Synthetic remote staging budget = 1000 B (shared globally across wdPool and wdPool2).
	remoteStagingBudget = 1000
	if _, sumInit := getPoolState(); jsonInt64(t, sumInit, "remoteStagingUsed") != 0 {
		t.Fatalf("initial remoteStagingUsed expected 0, got %v", sumInit)
	}

	// Stage 1 + Stage 2: Cross-owner copy (600 B) + concurrent tus upload (400 B) share 1000 B budget cleanly.
	cpRec := callDrive("POST", "/api/v1/files/"+srcFileID+"/copy", aliceCookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"conflict":"rename"}`, bobFolder)), jsonHdr)
	if cpRec.Code != 202 {
		t.Fatalf("admit cross-owner copy expected 202, got %d %s", cpRec.Code, cpRec.Body.String())
	}

	copyPaused := make(chan struct{})
	copyRelease := make(chan struct{})
	var pauseOnce sync.Once
	copyBeforeCommitHook = func(item M, tmpRel string) {
		pauseOnce.Do(func() {
			close(copyPaused)
			<-copyRelease
		})
	}
	copyDone := make(chan error, 1)
	go func() {
		wd := connect()
		defer wd.close()
		defer func() {
			if r := recover(); r != nil {
				copyDone <- fmt.Errorf("runCopyJob panic: %v", r)
			}
		}()
		wd.runCopyJob()
		copyDone <- nil
	}()

	select {
	case <-copyPaused:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for copy Phase 2 pause")
	}

	// Copy Phase 1 bound dest_pool=wdPool (copyReserved=600, remoteStagingUsed=600, remaining=400).
	wdItem, sum := getPoolState()
	if jsonInt64(t, wdItem, "copyReserved") != 600 || jsonInt64(t, wdItem, "uploadReserved") != 0 || jsonInt64(t, sum, "remoteStagingUsed") != 600 {
		t.Fatalf("during copy Phase 2 expected copyReserved=600 uploadReserved=0 remoteStagingUsed=600, got item=%v sum=%v", wdItem, sum)
	}

	// Concurrent 400 B tus upload fits remaining 400 B -> total 1000 B (exact budget).
	tus400 := callDrive("POST", "/api/upload/tus", bobCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "400",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "bob400.bin"}),
	})
	if tus400.Code != 201 {
		t.Fatalf("concurrent 400 B tus expected 201, got %d %s", tus400.Code, tus400.Body.String())
	}
	wdItem, sum = getPoolState()
	if jsonInt64(t, wdItem, "copyReserved") != 600 || jsonInt64(t, wdItem, "uploadReserved") != 400 || jsonInt64(t, sum, "remoteStagingUsed") != 1000 {
		t.Fatalf("after concurrent reservation expected copy=600 upload=400 used=1000, got item=%v sum=%v", wdItem, sum)
	}

	// Extra 100 B upload on wdPool AND on second remote pool wdPool2 must both be rejected 503 pool_staging_full + Retry-After (shared global budget, zero over-allocation).
	tusOver := callDrive("POST", "/api/upload/tus", bobCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "100",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "over100.bin"}),
	})
	if tusOver.Code != 503 || decodeJSON(t, tusOver).s("code") != "pool_staging_full" || tusOver.Header().Get("Retry-After") == "" {
		t.Fatalf("excess 100 B tus expected 503 pool_staging_full + Retry-After, got %d hdr=%q %s", tusOver.Code, tusOver.Header().Get("Retry-After"), tusOver.Body.String())
	}
	tusOtherRemote := callDrive("POST", "/api/upload/tus", carolCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "100",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "carol-over100.bin"}),
	})
	if tusOtherRemote.Code != 503 || decodeJSON(t, tusOtherRemote).s("code") != "pool_staging_full" || tusOtherRemote.Header().Get("Retry-After") == "" {
		t.Fatalf("cross-remote-pool 100 B tus under full global budget expected 503 pool_staging_full + Retry-After, got %d hdr=%q %s", tusOtherRemote.Code, tusOtherRemote.Header().Get("Retry-After"), tusOtherRemote.Body.String())
	}

	// Complete 400 B tus upload while copy is still in Phase 2: atomic handoff uploadReserved(400) -> pendingStagingBytes(400), zero double-count.
	patch400 := callDrive("PATCH", tus400.Header().Get("Location"), bobCookie, bytes.NewReader(bytes.Repeat([]byte("B"), 400)), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	if patch400.Code != 204 || patch400.Header().Get("Upload-File-Id") == "" {
		t.Fatalf("tus 400 B complete failed: %d %s", patch400.Code, patch400.Body.String())
	}
	wdItem, sum = getPoolState()
	if jsonInt64(t, wdItem, "uploadReserved") != 0 || jsonInt64(t, wdItem, "copyReserved") != 600 || jsonInt64(t, wdItem, "pending") != 1 || jsonInt64(t, sum, "remoteStagingUsed") != 1000 {
		t.Fatalf("after tus handoff expected upload=0 copy=600 pending=1 used=1000, got item=%v sum=%v", wdItem, sum)
	}

	// Release copy Phase 3 commit while remaining=0 (ownPoolReserved=600 properly excluded): atomic handoff copyReserved(600) -> pendingStagingBytes(600).
	copyBeforeCommitHook = nil
	close(copyRelease)
	if err := <-copyDone; err != nil {
		t.Fatal(err)
	}
	wdItem, sum = getPoolState()
	if jsonInt64(t, wdItem, "copyReserved") != 0 || jsonInt64(t, wdItem, "uploadReserved") != 0 || jsonInt64(t, wdItem, "pending") != 2 || jsonInt64(t, sum, "remoteStagingUsed") != 1000 {
		t.Fatalf("after copy commit handoff expected copy=0 upload=0 pending=2 used=1000, got item=%v sum=%v", wdItem, sum)
	}

	// Stage 4: Failure & retries (attempts 0->1->2->3 failed) + admin manual retry ('failed'->'queued') keep remoteStagingUsed=1000 continuously.
	var mu sync.Mutex
	store := map[string][]byte{"drive-" + wdPool: []byte(wdMarker)}
	failPut := true
	var blockPut bool
	putStarted := make(chan string, 1)
	putRelease := make(chan struct{})

	remoteExec = func(p profile, op, key string, src *os.File, dst io.Writer) (string, int) {
		switch op {
		case "GET":
			mu.Lock()
			data, ok := store[key]
			mu.Unlock()
			if !ok {
				return "404", 0
			}
			_, _ = dst.Write(data)
			return "200", 0
		case "PUT":
			mu.Lock()
			shouldFail := failPut
			shouldBlock := blockPut
			mu.Unlock()
			if shouldBlock {
				select {
				case putStarted <- key:
				default:
				}
				<-putRelease
			}
			if shouldFail {
				return "500", 0
			}
			data, err := io.ReadAll(src)
			if err != nil {
				return "500", 0
			}
			mu.Lock()
			store[key] = data
			mu.Unlock()
			return "201", 0
		default:
			return "204", 0
		}
	}

	runPushOnce := func() error {
		td := connect()
		defer td.close()
		var outErr error
		func() {
			defer func() {
				if r := recover(); r != nil {
					outErr = fmt.Errorf("push panic: %v", r)
				}
			}()
			td.rows("begin")
			td.push()
			td.rows("commit")
		}()
		return outErr
	}

	// Drive one object through 3 consecutive PUT failures -> status='failed'.
	firstObj := d.one("select object from transfers where pool=$1 and status='queued' order by retry_at,object limit 1", wdPool).s("object")
	d.rows("update transfers set retry_at=now()+interval '1 hour' where pool=$1 and object<>$2", wdPool, firstObj)
	for attempt := 1; attempt <= 3; attempt++ {
		d.rows("update transfers set retry_at=now()-interval '1 second' where pool=$1 and object=$2", wdPool, firstObj)
		if err := runPushOnce(); err != nil {
			t.Fatalf("push failure attempt %d: %v", attempt, err)
		}
		_, sum = getPoolState()
		if jsonInt64(t, sum, "remoteStagingUsed") != 1000 {
			t.Fatalf("attempt %d failure must keep remoteStagingUsed=1000, got %d", attempt, jsonInt64(t, sum, "remoteStagingUsed"))
		}
	}
	if st := d.one("select status,attempts from transfers where pool=$1 and object=$2", wdPool, firstObj); st.s("status") != "failed" || st.n("attempts") != 3 {
		t.Fatalf("expected transfer status=failed attempts=3, got %v", st)
	}

	// Admin manual retry ('failed' -> 'queued') keeps remoteStagingUsed=1000 with zero gap.
	// Allow probeRemote inside /retry to succeed during probe, then enable blocking PUT for active transfer test.
	mu.Lock()
	failPut = false
	mu.Unlock()
	retryRec := callDrive("POST", "/api/v1/admin/pools/"+wdPool+"/retry", superCookie, strings.NewReader(`{}`), jsonHdr)
	if retryRec.Code != 204 {
		t.Fatalf("admin pool retry failed: %d %s", retryRec.Code, retryRec.Body.String())
	}
	wdItem, sum = getPoolState()
	if jsonInt64(t, wdItem, "pending") != 2 || jsonInt64(t, wdItem, "failed") != 0 || jsonInt64(t, sum, "remoteStagingUsed") != 1000 {
		t.Fatalf("after admin retry expected pending=2 failed=0 used=1000, got item=%v sum=%v", wdItem, sum)
	}

	// Stage 3 + Stage 5: Active transfer in flight keeps remoteStagingUsed=1000 until COMMIT sets status='done'.
	firstSize := d.one("select size from blobs where id=$1", firstObj).n("size")
	d.rows("update transfers set retry_at=now()-interval '1 second' where pool=$1 and object=$2", wdPool, firstObj)
	d.rows("update transfers set retry_at=now()+interval '1 hour' where pool=$1 and object<>$2", wdPool, firstObj)
	mu.Lock()
	blockPut = true
	mu.Unlock()

	pushDone := make(chan error, 1)
	go func() {
		pushDone <- runPushOnce()
	}()

	select {
	case <-putStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for in-flight PUT")
	}

	// While PUT is actively transferring in flight, remoteStagingUsed MUST still equal 1000 and reject new remote uploads.
	_, sum = getPoolState()
	if jsonInt64(t, sum, "remoteStagingUsed") != 1000 {
		t.Fatalf("while transfer is in flight expected remoteStagingUsed=1000, got %d", jsonInt64(t, sum, "remoteStagingUsed"))
	}
	inFlightReject := callDrive("POST", "/api/upload/tus", bobCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "100",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "inflight-over.bin"}),
	})
	if inFlightReject.Code != 503 || decodeJSON(t, inFlightReject).s("code") != "pool_staging_full" {
		t.Fatalf("in-flight upload exceeding budget expected 503 pool_staging_full, got %d %s", inFlightReject.Code, inFlightReject.Body.String())
	}

	// Release in-flight PUT -> readback verifies -> COMMIT sets status='done' -> remoteStagingUsed drops by exact firstSize.
	mu.Lock()
	blockPut = false
	mu.Unlock()
	close(putRelease)
	if err := <-pushDone; err != nil {
		t.Fatalf("in-flight push completion failed: %v", err)
	}
	expectedAfterDone := 1000 - firstSize
	wdItem, sum = getPoolState()
	if jsonInt64(t, wdItem, "pending") != 1 || jsonInt64(t, sum, "remoteStagingUsed") != expectedAfterDone {
		t.Fatalf("after push COMMIT expected pending=1 remoteStagingUsed=%d, got item=%v sum=%v", expectedAfterDone, wdItem, sum)
	}

	// Stage 5 cancel release: creating a 300 B tus upload adds 300 B, DELETE immediately releases 300 B.
	tusCancel := callDrive("POST", "/api/upload/tus", bobCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "300",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "cancel300.bin"}),
	})
	if tusCancel.Code != 201 {
		t.Fatalf("create cancel300 tus expected 201, got %d %s", tusCancel.Code, tusCancel.Body.String())
	}
	_, sum = getPoolState()
	if jsonInt64(t, sum, "remoteStagingUsed") != expectedAfterDone+300 {
		t.Fatalf("after cancel300 create expected used=%d, got %d", expectedAfterDone+300, jsonInt64(t, sum, "remoteStagingUsed"))
	}
	delRec := callDrive("DELETE", tusCancel.Header().Get("Location"), bobCookie, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	if delRec.Code != 204 {
		t.Fatalf("DELETE tus expected 204, got %d %s", delRec.Code, delRec.Body.String())
	}
	_, sum = getPoolState()
	if jsonInt64(t, sum, "remoteStagingUsed") != expectedAfterDone {
		t.Fatalf("after DELETE tus expected used=%d, got %d", expectedAfterDone, jsonInt64(t, sum, "remoteStagingUsed"))
	}

	// Cross-remote-pool concurrency: bob (wdPool) and carol (wdPool2) race simultaneously for the exact remaining global staging budget (remAvail).
	// Under pg_advisory_xact_lock(915277), strictly one gets 201 and the other gets 503 pool_staging_full + Retry-After (zero over-allocation).
	remAvail := remoteStagingBudget - expectedAfterDone
	type raceOutcome struct {
		cookie string
		code   int
		loc    string
		ra     string
		body   string
	}
	raceStart := make(chan struct{})
	raceCh := make(chan raceOutcome, 2)
	for _, tc := range []struct {
		cookie string
		name   string
	}{
		{bobCookie, "race-wd1.bin"},
		{carolCookie, "race-wd2.bin"},
	} {
		tc := tc
		go func() {
			<-raceStart
			rec := callDrive("POST", "/api/upload/tus", tc.cookie, nil, map[string]string{
				"Tus-Resumable":   "1.0.0",
				"Upload-Length":   strconv.FormatInt(remAvail, 10),
				"Upload-Metadata": tusMeta(map[string]string{"filename": tc.name}),
			})
			raceCh <- raceOutcome{
				cookie: tc.cookie,
				code:   rec.Code,
				loc:    rec.Header().Get("Location"),
				ra:     rec.Header().Get("Retry-After"),
				body:   rec.Body.String(),
			}
		}()
	}
	close(raceStart)
	r1, r2 := <-raceCh, <-raceCh
	var won, lost raceOutcome
	switch {
	case r1.code == 201 && r2.code == 503:
		won, lost = r1, r2
	case r2.code == 201 && r1.code == 503:
		won, lost = r2, r1
	default:
		t.Fatalf("cross-remote-pool concurrent race expected exactly one 201 and one 503, got r1=(%d %s) r2=(%d %s)", r1.code, r1.body, r2.code, r2.body)
	}
	if !strings.Contains(lost.body, `"pool_staging_full"`) || strings.TrimSpace(lost.ra) == "" {
		t.Fatalf("cross-remote-pool loser expected pool_staging_full + Retry-After, got hdr=%q body=%s", lost.ra, lost.body)
	}
	_, sum = getPoolState()
	if jsonInt64(t, sum, "remoteStagingUsed") != remoteStagingBudget {
		t.Fatalf("after cross-remote-pool race expected remoteStagingUsed=%d, got %d", remoteStagingBudget, jsonInt64(t, sum, "remoteStagingUsed"))
	}
	if delWin := callDrive("DELETE", won.loc, won.cookie, nil, map[string]string{"Tus-Resumable": "1.0.0"}); delWin.Code != 204 {
		t.Fatalf("DELETE cross-remote-pool winner expected 204, got %d %s", delWin.Code, delWin.Body.String())
	}
	_, sum = getPoolState()
	if jsonInt64(t, sum, "remoteStagingUsed") != expectedAfterDone {
		t.Fatalf("after releasing cross-remote-pool winner expected used=%d, got %d", expectedAfterDone, jsonInt64(t, sum, "remoteStagingUsed"))
	}

	// Streaming multipart (ContentLength=-1) exceeding remaining staging returns 503 pool_staging_full + Retry-After (not 507 capacity) and leaks 0 bytes.
	streamBuf, streamCT := multipartBody(t, "", "stream-over.bin", bytes.Repeat([]byte("Z"), int(remAvail+100)))
	streamRec := callDrive("POST", "/api/v1/files", bobCookie, struct{ io.Reader }{streamBuf}, map[string]string{"Content-Type": streamCT})
	raStream, raErr := strconv.Atoi(strings.TrimSpace(streamRec.Header().Get("Retry-After")))
	if streamRec.Code != 503 || decodeJSON(t, streamRec).s("code") != "pool_staging_full" || raErr != nil || raStream <= 0 {
		t.Fatalf("streaming multipart over staging expected 503 pool_staging_full + Retry-After>0, got %d hdr=%q %s", streamRec.Code, streamRec.Header().Get("Retry-After"), streamRec.Body.String())
	}
	_, sum = getPoolState()
	if jsonInt64(t, sum, "remoteStagingUsed") != expectedAfterDone {
		t.Fatalf("rejected streaming multipart must not leak remoteStagingUsed, expected %d got %d", expectedAfterDone, jsonInt64(t, sum, "remoteStagingUsed"))
	}

	// Migrate re-queue guard: re-queuing a previously 'done' remote transfer when remote staging is full fails cleanly without exceeding budget.
	remoteStagingBudget = expectedAfterDone // remaining = 0
	srcBlobID := d.one("select blob from versions where file=$1 order by created desc limit 1", srcFileID).s("blob")
	d.rows("insert into replicas(blob,pool) values($1,$2) on conflict do nothing", srcBlobID, wdPool)
	d.rows("update transfers set status='done',remote_name='missing-remote-obj' where pool=$1 and object=$2", wdPool, srcBlobID)
	migJobID := id()
	d.rows("insert into jobs(id,kind,source,target,status,tracked) values($1,'migrate','default',$2,'queued',true)", migJobID, wdPool)
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	migRow := d.one("select status,error from jobs where id=$1", migJobID)
	if migRow.s("status") != "failed" || !strings.Contains(migRow.s("error"), "暂存") {
		t.Fatalf("migrate re-queue under full remote staging expected failed with staging error, got %v", migRow)
	}
	if trSt := d.one("select status from transfers where pool=$1 and object=$2", wdPool, srcBlobID).s("status"); trSt != "done" {
		t.Fatalf("blocked migrate must not flip done transfer back to queued, got %q", trSt)
	}
	_, sum = getPoolState()
	if jsonInt64(t, sum, "remoteStagingUsed") != expectedAfterDone {
		t.Fatalf("blocked migrate must keep remoteStagingUsed=%d, got %d", expectedAfterDone, jsonInt64(t, sum, "remoteStagingUsed"))
	}

	// SMB remote pool with a 'failed' transfer must still count pendingStagingBytes in capacityGroup unwrittenReserved (zero under-count).
	const smbPool = "stgl-smb"
	const smbMount = "/mnt/stgl-fake-smb"
	profiles["smb-life"] = profile{Driver: "smb", Mount: smbMount, Approved: true}
	d.addPool(smbPool, "Lifecycle SMB", 1<<20, 1)
	d.rows("update pools set driver='smb',profile='smb-life',endpoint_id=$1 where id=$2", profiles["smb-life"].identity(), smbPool)
	statPoolFS = func(path string) (fsStats, error) {
		if path == smbMount {
			return fsStats{dev: 901, fsType: 0xff534d42, free: 100 << 20, rawWritable: 2000}, nil
		}
		return fsStats{dev: 900, fsType: 0xef53, free: 100 << 20, rawWritable: 100 << 20}, nil
	}
	const smbBlob = "stgl-smb-failed"
	d.rows("insert into blobs values($1,$2,500,$3)", smbBlob, smbPool, strings.Repeat("c", 64))
	d.rows("update transfers set status='failed',attempts=3 where pool=$1 and object=$2", smbPool, smbBlob)
	_, sum = getPoolState()
	var smbGroup M
	for _, raw := range sum["capacityGroups"].([]any) {
		gm := M(raw.(map[string]any))
		if gm.s("id") == "fs:901" {
			smbGroup = gm
			break
		}
	}
	if smbGroup == nil || jsonInt64(t, smbGroup, "unwrittenReserved") != 500 || jsonInt64(t, smbGroup, "writable") != 1500 {
		t.Fatalf("SMB failed transfer must count in unwrittenReserved=500 writable=1500, got %v", smbGroup)
	}
}

func TestRemoteTransferFailedOver24hAdminVisibility(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "tf24-sup", "superadmin", 64<<20)

	prevProfiles := profiles
	t.Cleanup(func() { profiles = prevProfiles })

	const wdPool = "tf24-wd"
	profiles = map[string]profile{
		"wd-24h": {Driver: "webdav", URL: "https://127.0.0.1:8496/store", User: "u", Secret: "s", Approved: true},
	}
	d.addPool(wdPool, "24h Failure WebDAV", 1<<20, 1)
	d.rows("update pools set driver='webdav',profile='wd-24h',endpoint_id=$1 where id=$2", profiles["wd-24h"].identity(), wdPool)

	// Seed 2 live blobs on wdPool (one failed 25h ago, one failed 2h ago) + 1 orphaned transfer row (blob deleted, 48h ago).
	const staleBlob = "tf24-stale-blob"
	const recentBlob = "tf24-recent-blob"
	const orphanObj = "tf24-orphan-obj"
	d.rows("insert into blobs values($1,$2,300,$3)", staleBlob, wdPool, strings.Repeat("d", 64))
	d.rows("insert into blobs values($1,$2,200,$3)", recentBlob, wdPool, strings.Repeat("e", 64))
	d.rows("insert into files(id,owner,parent,name,kind,author) values('tf24-f1','tf24-sup',null,'stale.bin','file','tf24-sup'),('tf24-f2','tf24-sup',null,'recent.bin','file','tf24-sup')")
	d.rows("insert into versions(id,file,blob,author) values('tf24-v1','tf24-f1',$1,'tf24-sup'),('tf24-v2','tf24-f2',$2,'tf24-sup')", staleBlob, recentBlob)
	d.rows("update transfers set status='failed',attempts=3,updated=now()-interval '25 hours' where pool=$1 and object=$2", wdPool, staleBlob)
	d.rows("update transfers set status='failed',attempts=3,updated=now()-interval '2 hours' where pool=$1 and object=$2", wdPool, recentBlob)
	d.rows("insert into transfers(pool,object,remote_name,status,attempts,updated) values($1,$2,'orph-key','failed',3,now()-interval '48 hours')", wdPool, orphanObj)

	stalePath := filepath.Join(root, "postgres", "bulk", wdPool, staleBlob)
	if err := os.WriteFile(stalePath, bytes.Repeat([]byte("S"), 300), 0600); err != nil {
		t.Fatalf("write stale staging blob: %v", err)
	}

	// 0. Exact 24h boundary vs strictly >24h inside one DB transaction (constant PostgreSQL now()).
	d.rows("begin")
	d.rows("update transfers set status='failed',attempts=3,updated=now()-interval '24 hours' where pool=$1 and object=$2", wdPool, staleBlob)
	_, eqSum, eqEvals := d.snapshotPools()
	eqRow := d.one(`select (p.driver<>'local' and p.status='active' and t.status='failed' and t.updated<now()-interval '24 hours' and exists(select 1 from blobs b where b.id=t.object)) "failedOver24h" from transfers t join pools p on p.id=t.pool where t.pool=$1 and t.object=$2`, wdPool, staleBlob)
	if eqEvals[wdPool].item.n("failedOver24h") != 0 || eqEvals[wdPool].item.s("oldestFailedAt") != "" || eqSum.n("failedTransfersOver24h") != 0 || eqSum.b("remoteTransferFailed24hAlert") || eqSum.s("oldestFailedTransferAt") != "" || eqRow.b("failedOver24h") {
		d.rows("rollback")
		t.Fatalf("exact 24h boundary must NOT trigger >24h alert: item=%v sum=%v row=%v", eqEvals[wdPool].item, eqSum, eqRow)
	}
	d.rows("update transfers set status='failed',attempts=3,updated=now()-interval '24 hours 1 second' where pool=$1 and object=$2", wdPool, staleBlob)
	_, gtSum, gtEvals := d.snapshotPools()
	gtRow := d.one(`select (p.driver<>'local' and p.status='active' and t.status='failed' and t.updated<now()-interval '24 hours' and exists(select 1 from blobs b where b.id=t.object)) "failedOver24h" from transfers t join pools p on p.id=t.pool where t.pool=$1 and t.object=$2`, wdPool, staleBlob)
	if gtEvals[wdPool].item.n("failedOver24h") != 1 || gtEvals[wdPool].item.s("oldestFailedAt") == "" || gtSum.n("failedTransfersOver24h") != 1 || !gtSum.b("remoteTransferFailed24hAlert") || gtSum.s("oldestFailedTransferAt") != gtEvals[wdPool].item.s("oldestFailedAt") || !gtRow.b("failedOver24h") {
		d.rows("rollback")
		t.Fatalf("24h+1s must trigger >24h alert consistently: item=%v sum=%v row=%v", gtEvals[wdPool].item, gtSum, gtRow)
	}
	d.rows("rollback")

	// 1. /admin/pools reports failedOver24h=1 on wdPool (excluding <24h and orphaned rows) and summary alert flags.
	poolsRes := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	var wdItem M
	for _, raw := range poolsRes["items"].([]any) {
		it := M(raw.(map[string]any))
		if it.s("id") == wdPool {
			wdItem = it
			break
		}
	}
	sumMap := M(poolsRes["summary"].(map[string]any))
	if wdItem == nil || jsonInt64(t, wdItem, "failedOver24h") != 1 || wdItem.s("oldestFailedAt") == "" {
		t.Fatalf("expected wdPool failedOver24h=1 with oldestFailedAt, got %v", wdItem)
	}
	if jsonInt64(t, sumMap, "failedTransfersOver24h") != 1 || !sumMap.b("remoteTransferFailed24hAlert") || sumMap.s("oldestFailedTransferAt") != wdItem.s("oldestFailedAt") {
		t.Fatalf("expected summary failedTransfersOver24h=1 remoteTransferFailed24hAlert=true matching oldestFailedAt, got %v", sumMap)
	}

	// 2. /admin/dashboard exposes the exact same poolSummary 24h failure visibility.
	dashRes := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	dashSum := M(dashRes["poolSummary"].(map[string]any))
	if jsonInt64(t, dashSum, "failedTransfersOver24h") != 1 || !dashSum.b("remoteTransferFailed24hAlert") || dashSum.s("oldestFailedTransferAt") != wdItem.s("oldestFailedAt") {
		t.Fatalf("expected dashboard poolSummary 24h failure alert matching oldestFailedAt, got %v", dashSum)
	}

	// 3. /admin/transfers flags failedOver24h=true strictly for the 25h-old live blob row.
	trRes := decodeJSON(t, callDrive("GET", "/api/v1/admin/transfers?poolId="+wdPool, superCookie, nil, nil))
	seen := map[string]bool{}
	for _, raw := range trRes["items"].([]any) {
		it := M(raw.(map[string]any))
		seen[it.s("objectId")] = it.b("failedOver24h")
	}
	if !seen[staleBlob] || seen[recentBlob] || seen[orphanObj] {
		t.Fatalf("expected failedOver24h only for stale live blob, got %v", seen)
	}

	// 3a. Ordinary pool stop (admin-set readonly) must NOT count as continuous remote transfer failure across all 3 views.
	d.rows("update pools set status='readonly' where id=$1", wdPool)
	roPools := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	roSum := M(roPools["summary"].(map[string]any))
	var roItem M
	for _, raw := range roPools["items"].([]any) {
		it := M(raw.(map[string]any))
		if it.s("id") == wdPool {
			roItem = it
			break
		}
	}
	roDashSum := M(decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))["poolSummary"].(map[string]any))
	roTr := decodeJSON(t, callDrive("GET", "/api/v1/admin/transfers?poolId="+wdPool, superCookie, nil, nil))
	roAny := false
	for _, raw := range roTr["items"].([]any) {
		if M(raw.(map[string]any)).b("failedOver24h") {
			roAny = true
		}
	}
	if roItem == nil || jsonInt64(t, roItem, "failedOver24h") != 0 || roItem.s("oldestFailedAt") != "" || jsonInt64(t, roSum, "failedTransfersOver24h") != 0 || roSum.b("remoteTransferFailed24hAlert") || roSum.s("oldestFailedTransferAt") != "" || jsonInt64(t, roDashSum, "failedTransfersOver24h") != 0 || roDashSum.b("remoteTransferFailed24hAlert") || roAny {
		t.Fatalf("readonly pool must not count toward 24h continuous remote failure: item=%v sum=%v dash=%v anyTr=%v", roItem, roSum, roDashSum, roAny)
	}
	d.rows("update pools set status='active' where id=$1", wdPool)

	// 3b. Ordinary local staging stop (missing .drive sentinel) must NOT count toward 24h remote failure and push() must not turn queued transfers into failed.
	const queuedBlob = "tf24-queued-blob"
	d.rows("insert into blobs values($1,$2,128,$3)", queuedBlob, wdPool, strings.Repeat("f", 64))
	d.rows("insert into files(id,owner,parent,name,kind,author) values('tf24-f3','tf24-sup',null,'queued.bin','file','tf24-sup')")
	d.rows("insert into versions(id,file,blob,author) values('tf24-v3','tf24-f3',$1,'tf24-sup')", queuedBlob)
	d.rows("update transfers set status='queued',attempts=0,retry_at=now()-interval '1 second' where pool=$1 and object=$2", wdPool, queuedBlob)

	sentinelPath := filepath.Join(root, "postgres", "bulk", wdPool, ".drive")
	sentinelBackup := sentinelPath + ".bak"
	if err := os.Rename(sentinelPath, sentinelBackup); err != nil {
		t.Fatalf("hide sentinel: %v", err)
	}
	t.Cleanup(func() {
		if _, err := os.Stat(sentinelPath); os.IsNotExist(err) {
			_ = os.Rename(sentinelBackup, sentinelPath)
		}
	})
	d.rows("begin")
	d.push()
	d.rows("commit")
	if qRow := d.one("select status,attempts from transfers where pool=$1 and object=$2", wdPool, queuedBlob); qRow.s("status") != "queued" || qRow.n("attempts") != 0 {
		t.Fatalf("push() on locally offline staging dir must not record remote transfer failure, got %v", qRow)
	}
	offPools := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	offSum := M(offPools["summary"].(map[string]any))
	offDashSum := M(decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))["poolSummary"].(map[string]any))
	offTr := decodeJSON(t, callDrive("GET", "/api/v1/admin/transfers?poolId="+wdPool, superCookie, nil, nil))
	offAny := false
	for _, raw := range offTr["items"].([]any) {
		if M(raw.(map[string]any)).b("failedOver24h") {
			offAny = true
		}
	}
	if jsonInt64(t, offSum, "failedTransfersOver24h") != 0 || offSum.b("remoteTransferFailed24hAlert") || jsonInt64(t, offDashSum, "failedTransfersOver24h") != 0 || offDashSum.b("remoteTransferFailed24hAlert") || offAny {
		t.Fatalf("locally offline staging pool must not count toward 24h remote failure: sum=%v dash=%v anyTr=%v", offSum, offDashSum, offAny)
	}
	if err := os.Rename(sentinelBackup, sentinelPath); err != nil {
		t.Fatalf("restore sentinel: %v", err)
	}

	// 4. POOL-13 invariant: storage maintenance must NEVER delete >24h failed transfer or its local staging file.
	d.rows("begin")
	d.runStorageMaintenance()
	d.rows("commit")
	if st := d.one("select status from transfers where pool=$1 and object=$2", wdPool, staleBlob).s("status"); st != "failed" {
		t.Fatalf("stale failed transfer must remain intact after maintenance, got %q", st)
	}
	if _, err := os.Stat(stalePath); err != nil {
		t.Fatalf("stale staging file must never be deleted after 24h failure: %v", err)
	}

	// 5. Completing the stale transfer clears failedOver24h, oldestFailedAt (<24h recent failure excluded), and remoteTransferFailed24hAlert cleanly.
	d.rows("update transfers set status='done',updated=now() where pool=$1 and object=$2", wdPool, staleBlob)
	afterRes := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	afterSum := M(afterRes["summary"].(map[string]any))
	var afterItem M
	for _, raw := range afterRes["items"].([]any) {
		it := M(raw.(map[string]any))
		if it.s("id") == wdPool {
			afterItem = it
			break
		}
	}
	if afterItem == nil || jsonInt64(t, afterItem, "failedOver24h") != 0 || afterItem.s("oldestFailedAt") != "" || jsonInt64(t, afterSum, "failedTransfersOver24h") != 0 || afterSum.b("remoteTransferFailed24hAlert") || afterSum.s("oldestFailedTransferAt") != "" {
		t.Fatalf("expected 24h alert & oldestFailedAt cleared after stale transfer done, item=%v sum=%v", afterItem, afterSum)
	}

	// 6. Re-failing after recovery starts a fresh failure update timestamp and does not inherit pre-recovery >24h state.
	d.rows("update transfers set status='failed',attempts=3,updated=now() where pool=$1 and object=$2", wdPool, staleBlob)
	reFailSum := M(decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))["summary"].(map[string]any))
	if jsonInt64(t, reFailSum, "failedTransfersOver24h") != 0 || reFailSum.b("remoteTransferFailed24hAlert") {
		t.Fatalf("fresh failure after recovery must not trigger >24h alert, got %v", reFailSum)
	}
}

func TestPoolMigrateAndRetireRequireRecentReauth(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "pr-sup", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	const poolID = "pr-reauth"
	d.addPool(poolID, "Reauth Local Pool", 4096, 1)

	// 1. Expire recent authentication window (>10 min): independent migrate & retire MUST return 403 reauth.
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid='pr-sup'")
	migRec := callDrive("POST", "/api/v1/admin/pools/"+poolID+"/migrate", superCookie, strings.NewReader(`{"targetId":"default"}`), jsonHdr)
	if migRec.Code != 403 || decodeJSON(t, migRec).s("code") != "reauth" {
		t.Fatalf("stale-auth pool migrate expected 403 reauth, got %d %s", migRec.Code, migRec.Body.String())
	}
	if jobsCnt := d.one("select count(*) n from jobs where kind='migrate' and source=$1", poolID).n("n"); jobsCnt != 0 {
		t.Fatalf("rejected migrate must not enqueue job, got %d", jobsCnt)
	}

	delRec := callDrive("DELETE", "/api/v1/admin/pools/"+poolID, superCookie, nil, nil)
	if delRec.Code != 403 || decodeJSON(t, delRec).s("code") != "reauth" {
		t.Fatalf("stale-auth pool retirement expected 403 reauth, got %d %s", delRec.Code, delRec.Body.String())
	}
	if d.one("select id from pools where id=$1", poolID) == nil {
		t.Fatal("rejected stale-auth retirement must preserve pool")
	}

	// 2. Refresh recent auth (<10 min): empty pool shows retire.ready=true and retires cleanly (204).
	d.rows("update sessions set renewed=now() where uid='pr-sup'")
	poolsRes := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	var found M
	for _, raw := range poolsRes["items"].([]any) {
		it := M(raw.(map[string]any))
		if it.s("id") == poolID {
			found = it
			break
		}
	}
	if found == nil || !M(found["retire"].(map[string]any)).b("ready") {
		t.Fatalf("expected empty pool retire.ready=true, got %v", found)
	}
	okDel := callDrive("DELETE", "/api/v1/admin/pools/"+poolID, superCookie, nil, nil)
	if okDel.Code != 204 {
		t.Fatalf("reauthenticated pool retirement expected 204, got %d %s", okDel.Code, okDel.Body.String())
	}
	if d.one("select id from pools where id=$1", poolID) != nil {
		t.Fatal("retired pool row should be removed after 204")
	}
}

func TestPoolFsckCrossPoolPackAndReadonlyRules(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "pf-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "pf-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	const pool2 = "pf-local2"
	d.addPool(pool2, "Local Pool Two", 0, 1)

	// 1. POOL-09: default pool cannot be manually switched to readonly via PATCH /admin/pools/default.
	defRO := callDrive("PATCH", "/api/v1/admin/pools/default", superCookie, strings.NewReader(`{"status":"readonly","reason":"manual test"}`), jsonHdr)
	if defRO.Code != 409 {
		t.Fatalf("PATCH default pool to readonly expected 409 conflict, got %d %s", defRO.Code, defRO.Body.String())
	}
	if st := d.one("select status from pools where id='default'").s("status"); st != "active" {
		t.Fatalf("default pool must remain active after rejected readonly PATCH, got %q", st)
	}

	// Non-default pool rejects invalid control-char reason (400), accepts valid reason (200) and audits pool-status-change.
	badReason := callDrive("PATCH", "/api/v1/admin/pools/"+pool2, superCookie, strings.NewReader(`{"status":"readonly","reason":"bad\nline"}`), jsonHdr)
	if badReason.Code != 400 {
		t.Fatalf("control-char readonly reason expected 400, got %d %s", badReason.Code, badReason.Body.String())
	}
	okRO := callDrive("PATCH", "/api/v1/admin/pools/"+pool2, superCookie, strings.NewReader(`{"status":"readonly","reason":"planned disk inspection"}`), jsonHdr)
	if okRO.Code != 200 {
		t.Fatalf("non-default pool readonly PATCH expected 200, got %d %s", okRO.Code, okRO.Body.String())
	}
	aud := d.one("select summary->>'from' frm, summary->>'to' dst, summary->>'reason' rsn from audit where action='pool-status-change' and target=$1 order by created desc limit 1", pool2)
	if aud == nil || aud.s("frm") != "active" || aud.s("dst") != "readonly" || aud.s("rsn") != "planned disk inspection" {
		t.Fatalf("expected pool-status-change audit with reason, got %v", aud)
	}
	// Restore pool2 to active for POOL-07 checks.
	if actRec := callDrive("PATCH", "/api/v1/admin/pools/"+pool2, superCookie, strings.NewReader(`{"status":"active"}`), jsonHdr); actRec.Code != 200 {
		t.Fatalf("restore pool2 active expected 200, got %d %s", actRec.Code, actRec.Body.String())
	}

	// 2. POOL-07.1: single file with two small packed versions across default and pool2; both versions download intact.
	if r := callDrive("PUT", "/api/v1/admin/pool-rules/user/pf-u", superCookie, strings.NewReader(`{"poolIds":["default"],"allowOverflow":false}`), jsonHdr); r.Code != 200 {
		t.Fatalf("pin pf-u to default: %d %s", r.Code, r.Body.String())
	}
	v1Data := bytes.Repeat([]byte("V1-DEFAULT-"), 30)
	b1, ct1 := multipartBody(t, "", "multi-ver.txt", v1Data)
	up1 := callDrive("POST", "/api/v1/files", userCookie, b1, map[string]string{"Content-Type": ct1})
	if up1.Code != 200 && up1.Code != 201 {
		t.Fatalf("upload v1 expected 200/201, got %d %s", up1.Code, up1.Body.String())
	}
	up1J := decodeJSON(t, up1)
	fileID := up1J.s("id")
	v1ID := up1J.s("versionId")

	if r := callDrive("PUT", "/api/v1/admin/pool-rules/user/pf-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolIds":[%q],"allowOverflow":false}`, pool2)), jsonHdr); r.Code != 200 {
		t.Fatalf("pin pf-u to pool2: %d %s", r.Code, r.Body.String())
	}
	v2Data := bytes.Repeat([]byte("V2-POOLTWO-"), 30)
	b2, ct2 := multipartBody(t, "", "multi-ver.txt", v2Data)
	up2 := callDrive("POST", "/api/v1/files?conflict=overwrite", userCookie, b2, map[string]string{"Content-Type": ct2})
	if up2.Code != 200 && up2.Code != 201 {
		t.Fatalf("overwrite v2 expected 200/201, got %d %s", up2.Code, up2.Body.String())
	}
	v2ID := decodeJSON(t, up2).s("versionId")

	v1Row := d.one("select v.blob,b.pool from versions v join blobs b on b.id=v.blob where v.id=$1", v1ID)
	v2Row := d.one("select v.blob,b.pool from versions v join blobs b on b.id=v.blob where v.id=$1", v2ID)
	if v1Row.s("pool") != "default" || v2Row.s("pool") != pool2 {
		t.Fatalf("expected versions on distinct pools (default & %s), got v1=%v v2=%v", pool2, v1Row, v2Row)
	}
	dl1 := callDrive("GET", "/api/v1/files/"+fileID+"/download?versionId="+v1ID, userCookie, nil, nil)
	dl2 := callDrive("GET", "/api/v1/files/"+fileID+"/download?versionId="+v2ID, userCookie, nil, nil)
	if dl1.Code != 200 || !bytes.Equal(dl1.Body.Bytes(), v1Data) {
		t.Fatalf("v1 cross-pool download mismatch: code=%d len=%d", dl1.Code, dl1.Body.Len())
	}
	if dl2.Code != 200 || !bytes.Equal(dl2.Body.Bytes(), v2Data) {
		t.Fatalf("v2 cross-pool download mismatch: code=%d len=%d", dl2.Code, dl2.Body.Len())
	}

	// Both packed entries exist on their own pools and healthy fsck passes with 0 failures.
	pe1 := d.one("select pack,start_pos,length,crc from pack_entries where pool='default' and blob=$1", v1Row.s("blob"))
	pe2 := d.one("select pack,start_pos,length,crc from pack_entries where pool=$1 and blob=$2", pool2, v2Row.s("blob"))
	if pe1 == nil || pe2 == nil {
		t.Fatalf("expected both small versions packed on their own pools: pe1=%v pe2=%v", pe1, pe2)
	}
	if rep := d.runFsckReport(""); rep.failed != 0 || rep.packViolations != 0 || rep.checked < 2 {
		t.Fatalf("healthy dual-pool fsck expected 0 failures, got %+v", rep)
	}

	// 3. POOL-07.2(a): cross-pool pack entry (pe.pool <> packs.pool) must be detected by fsck (both full & --pool).
	d.rows("insert into pack_entries(pool,blob,pack,start_pos,length,crc) values($1,$2,$3,$4,$5,$6)",
		pool2, v1Row.s("blob"), pe1.s("pack"), int64(9999), int64(10), int64(0))
	if rep := d.runFsckReport(pool2); rep.packViolations == 0 || rep.failed == 0 {
		t.Fatalf("fsck --pool=%s must detect cross-pool pack entry, got %+v", pool2, rep)
	}
	if p, ok := catchProblem(func() { d.runFsck("") }); !ok || p.status != 503 || p.code != "fsck" {
		t.Fatalf("runFsck on cross-pool pack expected 503 fsck, got ok=%v p=%+v", ok, p)
	}
	d.rows("delete from pack_entries where pool=$1 and blob=$2", pool2, v1Row.s("blob"))

	// 4. POOL-07.2(b): same-pool pack entry pointing to a blob living exclusively on another pool must be detected.
	d.rows("insert into pack_entries(pool,blob,pack,start_pos,length,crc) values('default',$1,$2,$3,$4,$5)",
		v2Row.s("blob"), pe1.s("pack"), int64(100), int64(10), int64(0))
	if rep := d.runFsckReport("default"); rep.packViolations != 1 || rep.failed != 1 {
		t.Fatalf("fsck must detect exactly 1 cross-pool pack_entries ref, got %+v", rep)
	}
	d.rows("delete from pack_entries where pool='default' and blob=$1", v2Row.s("blob"))

	// 5. POOL-07.2(c): out-of-bounds pack offset (start_pos + header + length > packs.bytes) must be detected.
	origBytes := d.one("select bytes from packs where id=$1", pe2.s("pack")).n("bytes")
	d.rows("update packs set bytes=$2 where id=$1", pe2.s("pack"), pe2.n("start_pos")+10)
	if rep := d.runFsckReport(pool2); rep.packViolations == 0 || rep.failed == 0 {
		t.Fatalf("fsck must detect out-of-bounds pack offset, got %+v", rep)
	}
	d.rows("update packs set bytes=$2 where id=$1", pe2.s("pack"), origBytes)
	if rep := d.runFsckReport(""); rep.failed != 0 || rep.packViolations != 0 {
		t.Fatalf("fsck after restoring pack metadata expected 0 failures, got %+v", rep)
	}
}

func TestFileListUnavailableMarkingAndReplicaFailover(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "fu-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "fu-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	prevProfiles := profiles
	prevExec := remoteExec
	t.Cleanup(func() {
		profiles = prevProfiles
		remoteExec = prevExec
	})

	const (
		poolRO         = "fu-ro"
		poolOff        = "fu-off"
		poolRem        = "fu-rem"
		poolRemUnauth  = "fu-rem-unauth"
		roName         = "SecretReadonlyPoolName"
		offName        = "SecretOfflinePoolName"
		remName        = "SecretRemotePoolName"
		remUnauthName  = "SecretUnauthRemotePoolName"
		remURL         = "https://127.0.0.1:8498/secret-endpoint"
		remUnauthURL   = "https://127.0.0.1:8499/secret-unauth"
	)
	profiles = map[string]profile{
		"fu-wd":        {Driver: "webdav", URL: remURL, User: "u", Secret: "s", Approved: true},
		"fu-wd-unauth": {Driver: "webdav", URL: remUnauthURL, User: "u", Secret: "s", Approved: false},
	}
	d.addPool(poolRO, roName, 0, 1)
	d.addPool(poolOff, offName, 0, 1)
	d.addPool(poolRem, remName, 1<<20, 1)
	d.rows("update pools set driver='webdav',profile='fu-wd',endpoint_id=$1 where id=$2", profiles["fu-wd"].identity(), poolRem)
	remMarker := d.one("select marker from pools where id=$1", poolRem).s("marker")
	remoteObjects := map[string][]byte{
		"drive-" + poolRem: []byte(remMarker),
	}
	remoteExec = func(p profile, op, key string, src *os.File, dst io.Writer) (string, int) {
		if op == "GET" {
			if data, ok := remoteObjects[key]; ok {
				_, _ = dst.Write(data)
				return "200", 0
			}
		}
		return "404", 22
	}

	// Create a shared folder to test both GET /files pagination and GET /public/{token}.
	mkDir := callDrive("POST", "/api/v1/folders", userCookie, strings.NewReader(`{"parentId":"","name":"pub-box"}`), jsonHdr)
	if mkDir.Code != 200 && mkDir.Code != 201 {
		t.Fatalf("create folder: %d %s", mkDir.Code, mkDir.Body.String())
	}
	dirID := decodeJSON(t, mkDir).s("id")

	uploadPinned := func(pid, name, content string) (fileID, blobID string) {
		t.Helper()
		if r := callDrive("PUT", "/api/v1/admin/pool-rules/user/fu-u", superCookie,
			strings.NewReader(fmt.Sprintf(`{"poolIds":[%q],"allowOverflow":false}`, pid)), jsonHdr); r.Code != 200 {
			t.Fatalf("pin fu-u to %s: %d %s", pid, r.Code, r.Body.String())
		}
		body, ct := multipartBody(t, dirID, name, []byte(content))
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 && up.Code != 201 {
			t.Fatalf("upload %s on %s: %d %s", name, pid, up.Code, up.Body.String())
		}
		fid := decodeJSON(t, up).s("id")
		bid := d.one("select blob from tree where id=$1", fid).s("blob")
		return fid, bid
	}

	fDefID, _ := uploadPinned("default", "01-default.txt", "default-content")
	fROID, _ := uploadPinned(poolRO, "02-readonly.txt", "readonly-content")
	fRepID, bRep := uploadPinned(poolOff, "03-replicated.txt", "replicated-content")
	fRemRepID, bRemRep := uploadPinned(poolOff, "04-remote-replica.txt", "remote-replica-content")
	fUnavailID, bUnavail := uploadPinned(poolOff, "05-unavailable.txt", "unavailable-content")
	fRemStageID, _ := uploadPinned(poolRem, "06-remote-staged.txt", "remote-staged-content")
	fRemEvictID, bRemEvict := uploadPinned(poolRem, "07-remote-evicted.txt", "remote-evicted-content")
	// Simulate fRemEvictID already synced remotely and evicted from local staging.
	d.rows("update transfers set status='done',updated=now() where pool=$1 and object=$2", poolRem, bRemEvict)
	evictRemoteKey := d.one("select remote_name from transfers where pool=$1 and object=$2", poolRem, bRemEvict).s("remote_name")
	remoteObjects[evictRemoteKey] = []byte("remote-evicted-content")
	if err := bulk.Remove(poolRem + "/" + bRemEvict); err != nil {
		t.Fatalf("evict local staging for fRemEvictID: %v", err)
	}

	// Switch poolRO to readonly: readable files MUST NOT be marked unavailable (POOL-09).
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+poolRO, superCookie, strings.NewReader(`{"status":"readonly","reason":"audit check"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("set poolRO readonly: %d %s", r.Code, r.Body.String())
	}

	// Seed verified local replica on default (with real bytes so actual failover download succeeds),
	// and lagging (queued) remote replica on poolRem for fRemRepID (trigger replicate_remote auto-enqueues transfers as queued).
	if err := os.WriteFile(filepath.Join(bulk.Name(), "default", bRep), []byte("replicated-content"), 0600); err != nil {
		t.Fatalf("write verified local replica bytes on default: %v", err)
	}
	d.rows("insert into replicas(blob,pool) values($1,'default')", bRep)
	d.rows("insert into replicas(blob,pool) values($1,$2)", bRemRep, poolRem)
	trRep := d.one("select status,remote_name from transfers where pool=$1 and object=$2", poolRem, bRemRep)
	if trRep == nil || trRep.s("status") != "queued" || trRep.s("remote_name") == "" {
		t.Fatalf("expected trigger replicate_remote to enqueue queued transfer for remote replica, got %v", trRep)
	}
	remoteObjects[trRep.s("remote_name")] = []byte("remote-replica-content")

	// Share folder publicly (LNK-01 / POOL-16).
	lnkRec := callDrive("POST", "/api/v1/links", userCookie, strings.NewReader(jsonStr(M{"fileId": dirID})), jsonHdr)
	if lnkRec.Code != 200 && lnkRec.Code != 201 {
		t.Fatalf("create public link: %d %s", lnkRec.Code, lnkRec.Body.String())
	}
	pubTok := decodeJSON(t, lnkRec).s("token")

	// Also seed a second shared folder whose direct file is on poolOff while a subdirectory
	// holds a readable file on default, verifying subdir ZIP stays readable during outage
	// while whole-folder ZIP (direct + ?queue=1 preflight) fails 503 all-or-nothing.
	mkSubBox := callDrive("POST", "/api/v1/folders", userCookie, strings.NewReader(`{"parentId":"","name":"pub-sub-box"}`), jsonHdr)
	if mkSubBox.Code != 200 && mkSubBox.Code != 201 {
		t.Fatalf("create pub-sub-box: %d %s", mkSubBox.Code, mkSubBox.Body.String())
	}
	subBoxID := decodeJSON(t, mkSubBox).s("id")
	mkSubOK := callDrive("POST", "/api/v1/folders", userCookie, strings.NewReader(jsonStr(M{"parentId": subBoxID, "name": "sub-ok"})), jsonHdr)
	if mkSubOK.Code != 200 && mkSubOK.Code != 201 {
		t.Fatalf("create sub-ok: %d %s", mkSubOK.Code, mkSubOK.Body.String())
	}
	subOKID := decodeJSON(t, mkSubOK).s("id")
	uploadInDir := func(pid, targetDir, name, content string) string {
		t.Helper()
		if r := callDrive("PUT", "/api/v1/admin/pool-rules/user/fu-u", superCookie,
			strings.NewReader(fmt.Sprintf(`{"poolIds":[%q],"allowOverflow":false}`, pid)), jsonHdr); r.Code != 200 {
			t.Fatalf("pin fu-u to %s: %d %s", pid, r.Code, r.Body.String())
		}
		body, ct := multipartBody(t, targetDir, name, []byte(content))
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 && up.Code != 201 {
			t.Fatalf("upload %s on %s: %d %s", name, pid, up.Code, up.Body.String())
		}
		return decodeJSON(t, up).s("id")
	}
	fDirectOffID := uploadInDir(poolOff, subBoxID, "only-direct-off.txt", "direct-off-content")
	_ = uploadInDir("default", subOKID, "sub-healthy.txt", "sub-healthy-content")
	lnkSubRec := callDrive("POST", "/api/v1/links", userCookie, strings.NewReader(jsonStr(M{"fileId": subBoxID})), jsonHdr)
	if lnkSubRec.Code != 200 && lnkSubRec.Code != 201 {
		t.Fatalf("create pub-sub-box link: %d %s", lnkSubRec.Code, lnkSubRec.Body.String())
	}
	pubSubTok := decodeJSON(t, lnkSubRec).s("token")
	readZipEntries := func(label string, raw []byte) map[string]string {
		t.Helper()
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatalf("%s invalid zip: %v", label, err)
		}
		out := make(map[string]string, len(zr.File))
		for _, zf := range zr.File {
			if zf.FileInfo().IsDir() {
				continue
			}
			rc, err := zf.Open()
			if err != nil {
				t.Fatalf("%s open zip entry %s: %v", label, zf.Name, err)
			}
			data, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatalf("%s read zip entry %s: %v", label, zf.Name, err)
			}
			out[zf.Name] = string(data)
		}
		return out
	}

	assertNoPoolLeak := func(label, raw string) {
		t.Helper()
		for _, secret := range []string{poolRO, poolOff, poolRem, poolRemUnauth, roName, offName, remName, remUnauthName, remURL, remUnauthURL, `"pool"`, `"blob"`, `"poolId"`, `"poolName"`} {
			if strings.Contains(raw, secret) {
				t.Fatalf("%s leaked internal pool detail %q in body: %s", label, secret, raw)
			}
		}
	}

	// 1. Before outage: all 5 files readable (including readonly poolRO); no unavailable flags or pool leaks.
	preRec := callDrive("GET", "/api/v1/files?parentId="+dirID+"&limit=10", userCookie, nil, nil)
	if preRec.Code != 200 {
		t.Fatalf("pre-outage browse: %d %s", preRec.Code, preRec.Body.String())
	}
	assertNoPoolLeak("pre-outage browse", preRec.Body.String())
	for _, raw := range decodeJSON(t, preRec)["items"].([]any) {
		it := M(raw.(map[string]any))
		if it.b("unavailable") {
			t.Fatalf("healthy/readonly item %s must not be marked unavailable: %v", it.s("name"), it)
		}
	}

	// 2. Take poolOff offline by removing its .drive sentinel (preserve bytes to restore cleanly).
	sentBytes, err := bulk.ReadFile(poolOff + "/.drive")
	if err != nil {
		t.Fatalf("read poolOff sentinel: %v", err)
	}
	if err := bulk.Remove(poolOff + "/.drive"); err != nil {
		t.Fatalf("remove poolOff sentinel: %v", err)
	}
	t.Cleanup(func() {
		if _, statErr := bulk.Lstat(poolOff + "/.drive"); os.IsNotExist(statErr) {
			_ = os.WriteFile(filepath.Join(bulk.Name(), poolOff, ".drive"), sentBytes, 0600)
		}
	})

	// Paginate 2 items per page (POOL-16 + FILE-01 cursor pagination unaffected).
	gotByID := map[string]M{}
	cursor := ""
	pages := 0
	for {
		pages++
		if pages > 10 {
			t.Fatal("pagination loop exceeded bound")
		}
		path := "/api/v1/files?parentId=" + dirID + "&limit=2&sort=name&order=asc"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		rec := callDrive("GET", path, userCookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("outage browse page %d: %d %s", pages, rec.Code, rec.Body.String())
		}
		assertNoPoolLeak(fmt.Sprintf("outage browse page %d", pages), rec.Body.String())
		res := decodeJSON(t, rec)
		for _, raw := range res["items"].([]any) {
			it := M(raw.(map[string]any))
			gotByID[it.s("id")] = it
		}
		if !res.b("hasMore") {
			break
		}
		cursor = res.s("nextCursor")
		if cursor == "" {
			t.Fatalf("page %d reported hasMore=true without nextCursor", pages)
		}
	}
	if len(gotByID) != 7 || pages != 4 {
		t.Fatalf("expected 7 items across 4 pages (2+2+2+1), got %d items in %d pages", len(gotByID), pages)
	}
	if gotByID[fDefID].b("unavailable") {
		t.Fatalf("default pool file must stay available: %v", gotByID[fDefID])
	}
	if gotByID[fROID].b("unavailable") {
		t.Fatalf("readonly pool file must stay readable (not unavailable): %v", gotByID[fROID])
	}
	if gotByID[fRepID].b("unavailable") {
		t.Fatalf("file with verified local replica on healthy default must stay readable: %v", gotByID[fRepID])
	}
	if !gotByID[fRemRepID].b("unavailable") {
		t.Fatalf("file with only lagging/unconfirmed remote replica must be marked unavailable: %v", gotByID[fRemRepID])
	}
	if !gotByID[fUnavailID].b("unavailable") {
		t.Fatalf("file on offline pool with no replica must be marked unavailable: %v", gotByID[fUnavailID])
	}
	if gotByID[fRemStageID].b("unavailable") || gotByID[fRemEvictID].b("unavailable") {
		t.Fatalf("files on online remote pool must stay available before halt: staged=%v evicted=%v", gotByID[fRemStageID], gotByID[fRemEvictID])
	}
	// Verify actual read path parity: readonly pool and verified local replica download 200 with exact bytes; lagging remote replica & unavailable fail 503.
	if dlRO := callDrive("GET", "/api/v1/files/"+fROID+"/download", userCookie, nil, nil); dlRO.Code != 200 || dlRO.Body.String() != "readonly-content" {
		t.Fatalf("readonly pool download expected 200 readonly-content, got %d %q", dlRO.Code, dlRO.Body.String())
	}
	if dlRep := callDrive("GET", "/api/v1/files/"+fRepID+"/download", userCookie, nil, nil); dlRep.Code != 200 || dlRep.Body.String() != "replicated-content" {
		t.Fatalf("verified local replica failover download expected 200 replicated-content, got %d %q", dlRep.Code, dlRep.Body.String())
	}
	if dlLag := callDrive("GET", "/api/v1/files/"+fRemRepID+"/download", userCookie, nil, nil); dlLag.Code != 503 {
		t.Fatalf("lagging remote replica download expected 503, got %d %s", dlLag.Code, dlLag.Body.String())
	}
	if dlUnavail := callDrive("GET", "/api/v1/files/"+fUnavailID+"/download", userCookie, nil, nil); dlUnavail.Code != 503 {
		t.Fatalf("unavailable file download expected 503, got %d %s", dlUnavail.Code, dlUnavail.Body.String())
	}

	// File detail, version list, and public share listing all reflect unavailable without leaking pool details.
	detRec := callDrive("GET", "/api/v1/files/"+fUnavailID, userCookie, nil, nil)
	if detRec.Code != 200 || !decodeJSON(t, detRec).b("unavailable") {
		t.Fatalf("detail of unavailable file expected 200 unavailable=true, got %d %s", detRec.Code, detRec.Body.String())
	}
	assertNoPoolLeak("file detail", detRec.Body.String())

	verRec := callDrive("GET", "/api/v1/files/"+fUnavailID+"/versions", userCookie, nil, nil)
	if verRec.Code != 200 {
		t.Fatalf("versions of unavailable file: %d %s", verRec.Code, verRec.Body.String())
	}
	assertNoPoolLeak("file versions", verRec.Body.String())
	verItems := decodeJSON(t, verRec)["items"].([]any)
	if len(verItems) == 0 || !M(verItems[0].(map[string]any)).b("unavailable") {
		t.Fatalf("version row on offline pool expected unavailable=true, got %v", verItems)
	}

	pubRec := callDrive("GET", "/api/v1/public/"+pubTok, "", nil, nil)
	if pubRec.Code != 200 {
		t.Fatalf("public share browse during non-default outage: %d %s", pubRec.Code, pubRec.Body.String())
	}
	assertNoPoolLeak("public share browse", pubRec.Body.String())
	pubByID := map[string]M{}
	for _, raw := range decodeJSON(t, pubRec)["items"].([]any) {
		it := M(raw.(map[string]any))
		pubByID[it.s("id")] = it
	}
	if pubByID[fROID].b("unavailable") || pubByID[fRepID].b("unavailable") || !pubByID[fUnavailID].b("unavailable") || !pubByID[fRemRepID].b("unavailable") {
		t.Fatalf("public share availability mismatch: ro=%v rep=%v remRep=%v unavail=%v",
			pubByID[fROID].b("unavailable"), pubByID[fRepID].b("unavailable"), pubByID[fRemRepID].b("unavailable"), pubByID[fUnavailID].b("unavailable"))
	}
	// Public share actual download byte parity during outage: readonly & local replica 200 exact bytes; unavailable 503.
	if pubRO := callDrive("GET", "/api/v1/public/"+pubTok+"/download?fileId="+fROID, "", nil, nil); pubRO.Code != 200 || pubRO.Body.String() != "readonly-content" {
		t.Fatalf("public readonly download expected 200 readonly-content, got %d %q", pubRO.Code, pubRO.Body.String())
	}
	if pubRep := callDrive("GET", "/api/v1/public/"+pubTok+"/download?fileId="+fRepID, "", nil, nil); pubRep.Code != 200 || pubRep.Body.String() != "replicated-content" {
		t.Fatalf("public local-replica failover download expected 200 replicated-content, got %d %q", pubRep.Code, pubRep.Body.String())
	}
	if pubUn := callDrive("GET", "/api/v1/public/"+pubTok+"/download?fileId="+fUnavailID, "", nil, nil); pubUn.Code != 503 {
		t.Fatalf("public unavailable download expected 503, got %d %s", pubUn.Code, pubUn.Body.String())
	}
	// Mixed public folder ZIP (available + unavailable items): both direct ZIP and ?queue=1 preflight
	// fail 503 all-or-nothing without leaking pool details or falsely emitting ready/started.
	if pubMixZip := callDrive("GET", "/api/v1/public/"+pubTok+"/download", "", nil, nil); pubMixZip.Code != 503 {
		t.Fatalf("mixed public folder direct ZIP expected 503 all-or-nothing, got %d %s", pubMixZip.Code, pubMixZip.Body.String())
	} else {
		assertNoPoolLeak("mixed public folder direct ZIP", pubMixZip.Body.String())
	}
	if pubMixQ := callDrive("GET", "/api/v1/public/"+pubTok+"/download?queue=1", "", nil, map[string]string{"Accept": "text/event-stream"}); pubMixQ.Code != 503 || decodeJSON(t, pubMixQ).s("code") != "pool_unavailable" {
		t.Fatalf("mixed public folder ?queue=1 preflight expected 503 pool_unavailable, got %d %s", pubMixQ.Code, pubMixQ.Body.String())
	} else {
		assertNoPoolLeak("mixed public folder ?queue=1 preflight", pubMixQ.Body.String())
	}
	// Folder with unavailable direct file + readable subdirectory: listing exposes subdir as folder
	// (not unavailable), subdir ZIP succeeds 200 with exact bytes, while whole-root ZIP fails 503.
	pubSubBrowse := callDrive("GET", "/api/v1/public/"+pubSubTok, "", nil, nil)
	if pubSubBrowse.Code != 200 {
		t.Fatalf("pub-sub-box browse: %d %s", pubSubBrowse.Code, pubSubBrowse.Body.String())
	}
	assertNoPoolLeak("pub-sub-box browse", pubSubBrowse.Body.String())
	pubSubByID := map[string]M{}
	for _, raw := range decodeJSON(t, pubSubBrowse)["items"].([]any) {
		it := M(raw.(map[string]any))
		pubSubByID[it.s("id")] = it
	}
	if !pubSubByID[fDirectOffID].b("unavailable") || pubSubByID[subOKID].s("kind") != "folder" || pubSubByID[subOKID].b("unavailable") {
		t.Fatalf("pub-sub-box availability mismatch: direct=%v sub=%v", pubSubByID[fDirectOffID], pubSubByID[subOKID])
	}
	subZip := callDrive("GET", "/api/v1/public/"+pubSubTok+"/download?fileId="+subOKID, "", nil, nil)
	if subZip.Code != 200 {
		t.Fatalf("readable subdir ZIP during outage expected 200, got %d %s", subZip.Code, subZip.Body.String())
	}
	subZipFiles := readZipEntries("readable subdir ZIP during outage", subZip.Body.Bytes())
	if subZipFiles["sub-ok/sub-healthy.txt"] != "sub-healthy-content" || len(subZipFiles) != 1 {
		t.Fatalf("readable subdir ZIP entries mismatch: %v", subZipFiles)
	}
	if rootZipFail := callDrive("GET", "/api/v1/public/"+pubSubTok+"/download?queue=1", "", nil, map[string]string{"Accept": "text/event-stream"}); rootZipFail.Code != 503 || decodeJSON(t, rootZipFail).s("code") != "pool_unavailable" {
		t.Fatalf("pub-sub-box root ?queue=1 preflight expected 503 pool_unavailable, got %d %s", rootZipFail.Code, rootZipFail.Body.String())
	} else {
		assertNoPoolLeak("pub-sub-box root ?queue=1", rootZipFail.Body.String())
	}

	// Metadata rename still works while file content pool is offline (POOL-08).
	renRec := callDrive("PATCH", "/api/v1/files/"+fUnavailID, userCookie, strings.NewReader(`{"name":"05-unavailable-renamed.txt"}`), jsonHdr)
	if renRec.Code != 200 {
		t.Fatalf("rename unavailable file expected 200, got %d %s", renRec.Code, renRec.Body.String())
	}

	// 3. Confirm remote replica (transfers.status='done') -> fRemRepID clears unavailable on detail/list/public AND reads back exact bytes via mock remoteExec.
	d.rows("update transfers set status='done',updated=now() where pool=$1 and object=$2", poolRem, bRemRep)
	remDoneDet := callDrive("GET", "/api/v1/files/"+fRemRepID, userCookie, nil, nil)
	if remDoneDet.Code != 200 || decodeJSON(t, remDoneDet).b("unavailable") {
		t.Fatalf("confirmed remote replica must clear unavailable flag, got %d %s", remDoneDet.Code, remDoneDet.Body.String())
	}
	if dlRemRep := callDrive("GET", "/api/v1/files/"+fRemRepID+"/download", userCookie, nil, nil); dlRemRep.Code != 200 || dlRemRep.Body.String() != "remote-replica-content" {
		t.Fatalf("confirmed remote replica failover download expected 200 remote-replica-content, got %d %q", dlRemRep.Code, dlRemRep.Body.String())
	}
	if pubRemRep := callDrive("GET", "/api/v1/public/"+pubTok+"/download?fileId="+fRemRepID, "", nil, nil); pubRemRep.Code != 200 || pubRemRep.Body.String() != "remote-replica-content" {
		t.Fatalf("public confirmed remote replica failover download expected 200 remote-replica-content, got %d %q", pubRemRep.Code, pubRemRep.Body.String())
	}

	// 4. Primary remote pool halted (POOL-13.2 local staging vs evicted):
	//    fRemStageID stays available & downloads 200 from local staging; fRemEvictID is marked unavailable & downloads 503.
	d.rows("insert into remote_health(endpoint,halted,reason) values($1,true,'authorization') on conflict(endpoint) do update set halted=true,reason='authorization',updated=now()", profiles["fu-wd"].identity())
	stDet := callDrive("GET", "/api/v1/files/"+fRemStageID, userCookie, nil, nil)
	if stDet.Code != 200 || decodeJSON(t, stDet).b("unavailable") {
		t.Fatalf("halted primary remote file with local staging must stay available, got %d %s", stDet.Code, stDet.Body.String())
	}
	if dlSt := callDrive("GET", "/api/v1/files/"+fRemStageID+"/download", userCookie, nil, nil); dlSt.Code != 200 || dlSt.Body.String() != "remote-staged-content" {
		t.Fatalf("halted primary remote local staging download expected 200, got %d %q", dlSt.Code, dlSt.Body.String())
	}
	evDet := callDrive("GET", "/api/v1/files/"+fRemEvictID, userCookie, nil, nil)
	if evDet.Code != 200 || !decodeJSON(t, evDet).b("unavailable") {
		t.Fatalf("halted primary remote file without local staging must be marked unavailable, got %d %s", evDet.Code, evDet.Body.String())
	}
	if dlEv := callDrive("GET", "/api/v1/files/"+fRemEvictID+"/download", userCookie, nil, nil); dlEv.Code != 503 {
		t.Fatalf("halted primary remote evicted file download expected 503, got %d %s", dlEv.Code, dlEv.Body.String())
	}

	// 5. Unauthorized remote replica WITH local staging bytes on disk must NOT clear unavailable (parity with d.open replicaAuthorized gate).
	d.addPool(poolRemUnauth, remUnauthName, 1<<20, 1)
	d.rows("update pools set driver='webdav',profile='fu-wd-unauth',endpoint_id=$1 where id=$2", profiles["fu-wd-unauth"].identity(), poolRemUnauth)
	if err := os.WriteFile(filepath.Join(bulk.Name(), poolRemUnauth, bUnavail), []byte("unavailable-content"), 0600); err != nil {
		t.Fatalf("write staging bytes on unauthorized remote replica pool: %v", err)
	}
	d.rows("insert into replicas(blob,pool) values($1,$2)", bUnavail, poolRemUnauth)
	unauthRepDet := callDrive("GET", "/api/v1/files/"+fUnavailID, userCookie, nil, nil)
	if unauthRepDet.Code != 200 || !decodeJSON(t, unauthRepDet).b("unavailable") {
		t.Fatalf("unauthorized remote replica with local staging must stay unavailable, got %d %s", unauthRepDet.Code, unauthRepDet.Body.String())
	}
	if dlUnauth := callDrive("GET", "/api/v1/files/"+fUnavailID+"/download", userCookie, nil, nil); dlUnauth.Code != 503 {
		t.Fatalf("unauthorized remote replica failover download must fail 503, got %d %s", dlUnauth.Code, dlUnauth.Body.String())
	}

	// 6. Restore poolOff sentinel & unhalt poolRem -> refresh on list/detail/versions/public clears all unavailable flags AND downloads return exact bytes.
	if err := os.WriteFile(filepath.Join(bulk.Name(), poolOff, ".drive"), sentBytes, 0600); err != nil {
		t.Fatalf("restore poolOff sentinel: %v", err)
	}
	d.rows("update remote_health set halted=false,reason='',updated=now() where endpoint=$1", profiles["fu-wd"].identity())

	postList := callDrive("GET", "/api/v1/files?parentId="+dirID+"&limit=20", userCookie, nil, nil)
	if postList.Code != 200 {
		t.Fatalf("post-recovery list refresh: %d %s", postList.Code, postList.Body.String())
	}
	assertNoPoolLeak("post-recovery list", postList.Body.String())
	postItems := decodeJSON(t, postList)["items"].([]any)
	if len(postItems) != 7 {
		t.Fatalf("post-recovery list expected 7 items, got %d", len(postItems))
	}
	for _, raw := range postItems {
		it := M(raw.(map[string]any))
		if it.b("unavailable") {
			t.Fatalf("post-recovery list item %s must clear unavailable flag: %v", it.s("name"), it)
		}
	}

	postDet := callDrive("GET", "/api/v1/files/"+fUnavailID, userCookie, nil, nil)
	if postDet.Code != 200 || decodeJSON(t, postDet).b("unavailable") {
		t.Fatalf("restored pool must clear unavailable flag on detail, got %d %s", postDet.Code, postDet.Body.String())
	}
	postVer := callDrive("GET", "/api/v1/files/"+fUnavailID+"/versions", userCookie, nil, nil)
	if postVer.Code != 200 {
		t.Fatalf("post-recovery versions: %d %s", postVer.Code, postVer.Body.String())
	}
	for _, raw := range decodeJSON(t, postVer)["items"].([]any) {
		if M(raw.(map[string]any)).b("unavailable") {
			t.Fatalf("post-recovery version must clear unavailable flag: %v", raw)
		}
	}
	postPub := callDrive("GET", "/api/v1/public/"+pubTok, "", nil, nil)
	if postPub.Code != 200 {
		t.Fatalf("post-recovery public share refresh: %d %s", postPub.Code, postPub.Body.String())
	}
	assertNoPoolLeak("post-recovery public share", postPub.Body.String())
	for _, raw := range decodeJSON(t, postPub)["items"].([]any) {
		if M(raw.(map[string]any)).b("unavailable") {
			t.Fatalf("post-recovery public item must clear unavailable flag: %v", raw)
		}
	}

	if dlRec := callDrive("GET", "/api/v1/files/"+fUnavailID+"/download", userCookie, nil, nil); dlRec.Code != 200 || dlRec.Body.String() != "unavailable-content" {
		t.Fatalf("post-recovery local pool download expected 200 unavailable-content, got %d %q", dlRec.Code, dlRec.Body.String())
	}
	if dlPubRec := callDrive("GET", "/api/v1/public/"+pubTok+"/download?fileId="+fUnavailID, "", nil, nil); dlPubRec.Code != 200 || dlPubRec.Body.String() != "unavailable-content" {
		t.Fatalf("post-recovery public download expected 200 unavailable-content, got %d %q", dlPubRec.Code, dlPubRec.Body.String())
	}
	if dlRemRec := callDrive("GET", "/api/v1/files/"+fRemEvictID+"/download", userCookie, nil, nil); dlRemRec.Code != 200 || dlRemRec.Body.String() != "remote-evicted-content" {
		t.Fatalf("post-recovery unhalted remote fetch expected 200 remote-evicted-content, got %d %q", dlRemRec.Code, dlRemRec.Body.String())
	}
	postSubZip := callDrive("GET", "/api/v1/public/"+pubSubTok+"/download", "", nil, nil)
	if postSubZip.Code != 200 {
		t.Fatalf("post-recovery pub-sub-box ZIP expected 200, got %d %s", postSubZip.Code, postSubZip.Body.String())
	}
	postSubFiles := readZipEntries("post-recovery pub-sub-box ZIP", postSubZip.Body.Bytes())
	if postSubFiles["pub-sub-box/only-direct-off.txt"] != "direct-off-content" || postSubFiles["pub-sub-box/sub-ok/sub-healthy.txt"] != "sub-healthy-content" || len(postSubFiles) != 2 {
		t.Fatalf("post-recovery pub-sub-box ZIP entries mismatch: %v", postSubFiles)
	}
}

type shortBlobReader struct {
	blobReader
	remain int64
}

func (s *shortBlobReader) Read(p []byte) (int, error) {
	if s.remain <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > s.remain {
		p = p[:s.remain]
	}
	n, err := s.blobReader.Read(p)
	s.remain -= int64(n)
	return n, err
}

type corruptBlobReader struct {
	blobReader
	flipped bool
}

func (c *corruptBlobReader) Read(p []byte) (int, error) {
	n, err := c.blobReader.Read(p)
	if n > 0 && !c.flipped {
		p[0] ^= 0xff
		c.flipped = true
	}
	return n, err
}

func TestPublicFolderBundleMidStreamFailuresAndAbort(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "bm-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "bm-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// Pool name sorts after "default" so bundle(f)'s pool-sorted manifest streams
	// the 8 KiB file on "default" first (flushing HTTP 200 headers over TCP), then
	// streams the second file on "zz-bm-off" mid-response.
	const poolOff = "zz-bm-off"
	const offName = "SecretMidStreamOfflinePool"
	d.addPool(poolOff, offName, 0, 1)

	mkDir := callDrive("POST", "/api/v1/folders", userCookie, strings.NewReader(`{"parentId":"","name":"bmid"}`), jsonHdr)
	if mkDir.Code != 200 && mkDir.Code != 201 {
		t.Fatalf("create bmid folder: %d %s", mkDir.Code, mkDir.Body.String())
	}
	dirID := decodeJSON(t, mkDir).s("id")

	uploadTo := func(pid, name string, data []byte) string {
		t.Helper()
		if r := callDrive("PUT", "/api/v1/admin/pool-rules/user/bm-u", superCookie,
			strings.NewReader(fmt.Sprintf(`{"poolIds":[%q],"allowOverflow":false}`, pid)), jsonHdr); r.Code != 200 {
			t.Fatalf("pin bm-u to %s: %d %s", pid, r.Code, r.Body.String())
		}
		body, ct := multipartBody(t, dirID, name, data)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 && up.Code != 201 {
			t.Fatalf("upload %s on %s: %d %s", name, pid, up.Code, up.Body.String())
		}
		return decodeJSON(t, up).s("id")
	}
	payload1 := bytes.Repeat([]byte("A"), 16384)
	payload2 := bytes.Repeat([]byte("B"), 64)
	_ = uploadTo("default", "01-default.bin", payload1)
	f2ID := uploadTo(poolOff, "02-second.bin", payload2)

	lnkRec := callDrive("POST", "/api/v1/links", userCookie, strings.NewReader(jsonStr(M{"fileId": dirID})), jsonHdr)
	if lnkRec.Code != 200 && lnkRec.Code != 201 {
		t.Fatalf("create public link: %d %s", lnkRec.Code, lnkRec.Body.String())
	}
	lnkObj := decodeJSON(t, lnkRec)
	linkID := lnkObj.s("id")
	pubTok := lnkObj.s("token")

	sentBytes, err := bulk.ReadFile(poolOff + "/.drive")
	if err != nil {
		t.Fatalf("read %s sentinel: %v", poolOff, err)
	}
	restoreSentinel := func() {
		if _, statErr := bulk.Lstat(poolOff + "/.drive"); os.IsNotExist(statErr) {
			_ = os.WriteFile(filepath.Join(bulk.Name(), poolOff, ".drive"), sentBytes, 0600)
		}
	}
	t.Cleanup(restoreSentinel)

	origManifestHook := beforeBundleManifestQuery
	origFileHook := beforeBundleFileCopy
	origOpenHook := afterBundleOpenFile
	t.Cleanup(func() {
		beforeBundleManifestQuery = origManifestHook
		beforeBundleFileCopy = origFileHook
		afterBundleOpenFile = origOpenHook
		d.rows(`update settings set vals=vals || '{"monthlyBytes":0}'::jsonb where section='links'`)
	})

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

	assertBundleSlotsIdle := func(label string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			bundleMu.Lock()
			a, tks := bundleActive, len(bundleTickets)
			bundleMu.Unlock()
			if a == 0 && tks == 0 {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		bundleMu.Lock()
		a, tks := bundleActive, len(bundleTickets)
		bundleMu.Unlock()
		t.Fatalf("%s expected idle bundle slots, got active=%d tickets=%d", label, a, tks)
	}

	assertNoLeak := func(label, raw string) {
		t.Helper()
		for _, secret := range []string{poolOff, offName, `"pool"`, `"blob"`} {
			if strings.Contains(raw, secret) {
				t.Fatalf("%s leaked internal pool detail %q: %s", label, secret, raw)
			}
		}
	}

	// Measure baseline healthy ZIP length & verify exact bytes first.
	baseResp, err := client.Get(srv.URL + "/api/v1/public/" + pubTok + "/download")
	if err != nil {
		t.Fatalf("baseline ZIP GET failed: %v", err)
	}
	baseZIP, err := io.ReadAll(baseResp.Body)
	_ = baseResp.Body.Close()
	if err != nil || baseResp.StatusCode != 200 {
		t.Fatalf("baseline ZIP expected 200 clean EOF, got status=%d err=%v", baseResp.StatusCode, err)
	}
	fullZipLen := len(baseZIP)
	if zr, zerr := zip.NewReader(bytes.NewReader(baseZIP), int64(fullZipLen)); zerr != nil || len(zr.File) != 3 {
		t.Fatalf("baseline ZIP invalid (len=%d err=%v)", fullZipLen, zerr)
	}
	assertBundleSlotsIdle("baseline")

	// 1. HEAD parity during non-default pool outage returns 503 pool_unavailable (not 200).
	if err := bulk.Remove(poolOff + "/.drive"); err != nil {
		t.Fatalf("remove sentinel for HEAD check: %v", err)
	}
	headRec := callDrive("HEAD", "/api/v1/public/"+pubTok+"/download", "", nil, nil)
	if headRec.Code != 503 {
		t.Fatalf("HEAD public folder ZIP during outage expected 503, got %d", headRec.Code)
	}
	restoreSentinel()

	// 2. Post-preflight / pre-200 open failure: ?queue=1 issues ready ticket, then pool goes
	//    offline before bundle(f) opens files -> HTTP 503 JSON, 0 downloads/visits charged,
	//    SSE emitted started at claim (distinct from completion), and slot released cleanly.
	dlBefore := d.one("select downloads from links where id=$1", linkID).n("downloads")
	visBefore := d.one("select count(*) n from visits where link=$1 and action='download'", linkID).n("n")
	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, "GET", srv.URL+"/api/v1/public/"+pubTok+"/download?queue=1", nil)
	if err != nil {
		t.Fatalf("build SSE request: %v", err)
	}
	sseReq.Header.Set("Accept", "text/event-stream")
	sseResp, err := client.Do(sseReq)
	if err != nil || sseResp.StatusCode != 200 {
		t.Fatalf("SSE preflight expected 200, got resp=%v err=%v", sseResp, err)
	}
	defer sseResp.Body.Close()

	evCh := make(chan [2]string, 8)
	go func() {
		defer close(evCh)
		sc := bufio.NewScanner(sseResp.Body)
		var evName string
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "event:") {
				evName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				evCh <- [2]string{evName, strings.TrimSpace(strings.TrimPrefix(line, "data:"))}
			}
		}
	}()
	var ticket string
	waitUntil := time.After(4 * time.Second)
	for ticket == "" {
		select {
		case ev, ok := <-evCh:
			if !ok {
				t.Fatal("SSE closed before ready event")
			}
			if ev[0] == "ready" {
				ticket = M(decode([]byte(ev[1])).(map[string]any)).s("ticket")
			}
		case <-waitUntil:
			t.Fatal("timed out waiting for SSE ready event")
		}
	}

	removedInManifest := false
	beforeBundleManifestQuery = func(rid string) {
		if rid == dirID && !removedInManifest {
			removedInManifest = true
			_ = bulk.Remove(poolOff + "/.drive")
		}
	}
	claimResp, err := client.Get(srv.URL + "/api/v1/public/" + pubTok + "/download?bundleTicket=" + url.QueryEscape(ticket))
	beforeBundleManifestQuery = nil
	if err != nil {
		t.Fatalf("post-preflight claim GET failed: %v", err)
	}
	claimBody, _ := io.ReadAll(claimResp.Body)
	_ = claimResp.Body.Close()
	if claimResp.StatusCode != 503 {
		t.Fatalf("post-preflight pre-200 open failure expected 503 JSON, got %d %s", claimResp.StatusCode, string(claimBody))
	}
	assertNoLeak("post-preflight 503", string(claimBody))
	if dlAfter := d.one("select downloads from links where id=$1", linkID).n("downloads"); dlAfter != dlBefore {
		t.Fatalf("pre-200 503 rollback must not increment downloads (before=%d after=%d)", dlBefore, dlAfter)
	}
	if visAfter := d.one("select count(*) n from visits where link=$1 and action='download'", linkID).n("n"); visAfter != visBefore {
		t.Fatalf("pre-200 503 rollback must not record download visit (before=%d after=%d)", visBefore, visAfter)
	}
	sawStarted := false
	startedTimer := time.After(3 * time.Second)
	for !sawStarted {
		select {
		case ev, ok := <-evCh:
			if !ok {
				t.Fatal("SSE closed before started event")
			}
			if ev[0] == "started" {
				sawStarted = true
			}
		case <-startedTimer:
			t.Fatal("timed out waiting for SSE started event on ticket claim")
		}
	}
	sseCancel()
	restoreSentinel()
	assertBundleSlotsIdle("post-preflight 503")

	assertMidStreamAbort := func(label string) {
		t.Helper()
		resp, err := client.Get(srv.URL + "/api/v1/public/" + pubTok + "/download")
		if err != nil {
			t.Fatalf("%s GET failed before headers: %v", label, err)
		}
		partial, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/zip" {
			t.Fatalf("%s expected 200 application/zip before mid-stream failure, got %d %q", label, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		if readErr == nil {
			t.Fatalf("%s expected HTTP transport abort error (no clean chunked EOF), got nil (len=%d)", label, len(partial))
		}
		if len(partial) == 0 {
			t.Fatalf("%s expected partial bytes flushed before abort", label)
		}
		if _, zerr := zip.NewReader(bytes.NewReader(partial), int64(len(partial))); zerr == nil {
			t.Fatalf("%s partial aborted response must NOT parse as a valid ZIP archive", label)
		}
		assertBundleSlotsIdle(label)
	}

	// 3. Post-200 mid-stream open failure: file #1 flushes under 200 ZIP, then pool goes offline before file #2 opens.
	beforeBundleFileCopy = func(_ context.Context, isPublic bool, fileID string) {
		if isPublic && fileID == f2ID {
			_ = bulk.Remove(poolOff + "/.drive")
		}
	}
	assertMidStreamAbort("post-200 mid-stream open failure")
	beforeBundleFileCopy = nil
	restoreSentinel()

	// 4. Post-200 mid-stream true short read: file #2 yields only half its declared bytes + io.EOF.
	afterBundleOpenFile = func(fileID string, src blobReader) blobReader {
		if fileID == f2ID {
			return &shortBlobReader{blobReader: src, remain: int64(len(payload2) / 2)}
		}
		return src
	}
	assertMidStreamAbort("post-200 mid-stream short read")
	afterBundleOpenFile = nil

	// 5. Post-200 mid-stream same-size byte corruption: file #2 returns same length with flipped byte (SHA-256 mismatch).
	afterBundleOpenFile = func(fileID string, src blobReader) blobReader {
		if fileID == f2ID {
			return &corruptBlobReader{blobReader: src}
		}
		return src
	}
	assertMidStreamAbort("post-200 mid-stream byte corruption")
	afterBundleOpenFile = nil

	// 6. Post-200 z.Close() write failure: monthlyBytes allows file bodies through, then rejects
	//    Central Directory / EOCD write inside z.Close().
	usedTraffic := d.one("select coalesce(sum(bytes),0) n from traffic where owner='bm-u'").n("n")
	capBytes := usedTraffic + int64(fullZipLen) - 30
	d.rows(fmt.Sprintf(`update settings set vals=vals || '{"monthlyBytes":%d}'::jsonb where section='links'`, capBytes))
	assertMidStreamAbort("post-200 z.Close write failure")
	d.rows(`update settings set vals=vals || '{"monthlyBytes":0}'::jsonb where section='links'`)

	// 7. Recovery: healthy download returns 200, clean EOF, and exact bytes for both files.
	recResp, err := client.Get(srv.URL + "/api/v1/public/" + pubTok + "/download")
	if err != nil {
		t.Fatalf("recovery ZIP GET failed: %v", err)
	}
	recZIP, err := io.ReadAll(recResp.Body)
	_ = recResp.Body.Close()
	if err != nil || recResp.StatusCode != 200 {
		t.Fatalf("recovery ZIP expected 200 clean EOF, got status=%d err=%v", recResp.StatusCode, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(recZIP), int64(len(recZIP)))
	if err != nil {
		t.Fatalf("recovery ZIP invalid: %v", err)
	}
	gotEntries := map[string][]byte{}
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			t.Fatalf("open recovery entry %s: %v", zf.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read recovery entry %s: %v", zf.Name, err)
		}
		gotEntries[zf.Name] = data
	}
	if len(gotEntries) != 2 || !bytes.Equal(gotEntries["bmid/01-default.bin"], payload1) || !bytes.Equal(gotEntries["bmid/02-second.bin"], payload2) {
		t.Fatalf("recovery ZIP contents mismatch: keys=%d len1=%d len2=%d", len(gotEntries), len(gotEntries["bmid/01-default.bin"]), len(gotEntries["bmid/02-second.bin"]))
	}
	assertBundleSlotsIdle("recovery")
}

type countingBlobReader struct {
	blobReader
	readBytes int64
}

func (c *countingBlobReader) Read(p []byte) (int, error) {
	n, err := c.blobReader.Read(p)
	c.readBytes += int64(n)
	return n, err
}

type failAfterBlobReader struct {
	blobReader
	remain int64
	err    error
}

func (f *failAfterBlobReader) Read(p []byte) (int, error) {
	if f.remain <= 0 {
		return 0, f.err
	}
	if int64(len(p)) > f.remain {
		p = p[:f.remain]
	}
	n, err := f.blobReader.Read(p)
	f.remain -= int64(n)
	return n, err
}

type corruptAtOffsetBlobReader struct {
	blobReader
	pos       int64
	corruptAt int64
}

func (c *corruptAtOffsetBlobReader) Seek(offset int64, whence int) (int64, error) {
	p, err := c.blobReader.Seek(offset, whence)
	if err == nil {
		c.pos = p
	}
	return p, err
}

func (c *corruptAtOffsetBlobReader) Read(p []byte) (int, error) {
	n, err := c.blobReader.Read(p)
	if n > 0 && c.corruptAt >= c.pos && c.corruptAt < c.pos+int64(n) {
		p[c.corruptAt-c.pos] ^= 0xff
	}
	c.pos += int64(n)
	return n, err
}

func TestSingleFileDownloadShortReadRangeZeroByteAndIntegrity(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "sf-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "sf-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	const poolOff = "zz-sf-off"
	d.addPool(poolOff, "SecretSingleFilePool", 0, 1)

	uploadTo := func(pid, name string, data []byte) string {
		t.Helper()
		if r := callDrive("PUT", "/api/v1/admin/pool-rules/user/sf-u", superCookie,
			strings.NewReader(fmt.Sprintf(`{"poolIds":[%q],"allowOverflow":false}`, pid)), jsonHdr); r.Code != 200 {
			t.Fatalf("pin sf-u to %s: %d %s", pid, r.Code, r.Body.String())
		}
		body, ct := multipartBody(t, "", name, data)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 && up.Code != 201 {
			t.Fatalf("upload %s on %s: %d %s", name, pid, up.Code, up.Body.String())
		}
		return decodeJSON(t, up).s("id")
	}

	// 40 KiB exceeds io.CopyN's 32 KiB buffer so full 200 & large-Range 206 flush headers + initial bytes before mid-stream faults.
	payload := make([]byte, 40960)
	for i := range payload {
		payload[i] = byte((i*37 + 11) & 0xff)
	}
	fMainID := uploadTo(poolOff, "stream-40k.bin", payload)
	fZeroID := uploadTo("default", "empty-0b.txt", nil)

	mkLink := func(fid string) (string, string) {
		t.Helper()
		r := callDrive("POST", "/api/v1/links", userCookie, strings.NewReader(jsonStr(M{"fileId": fid})), jsonHdr)
		if r.Code != 200 && r.Code != 201 {
			t.Fatalf("create link for %s: %d %s", fid, r.Code, r.Body.String())
		}
		obj := decodeJSON(t, r)
		return obj.s("id"), obj.s("token")
	}
	mainLinkID, mainTok := mkLink(fMainID)
	_, zeroTok := mkLink(fZeroID)

	sentBytes, err := bulk.ReadFile(poolOff + "/.drive")
	if err != nil {
		t.Fatalf("read %s sentinel: %v", poolOff, err)
	}
	restoreSentinel := func() {
		if _, statErr := bulk.Lstat(poolOff + "/.drive"); os.IsNotExist(statErr) {
			_ = os.WriteFile(filepath.Join(bulk.Name(), poolOff, ".drive"), sentBytes, 0600)
		}
	}
	t.Cleanup(restoreSentinel)

	origHook := afterFileStreamOpen
	t.Cleanup(func() { afterFileStreamOpen = origHook })

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

	doReq := func(method, path, cookie, rng string) (*http.Response, []byte, error) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, nil)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
		}
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		data, rerr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, data, rerr
	}

	// 1. Pre-response open failure: pool offline returns 503 JSON for both in-site and public, and public rolls back downloads/visits.
	dlBefore := d.one("select downloads from links where id=$1", mainLinkID).n("downloads")
	visBefore := d.one("select count(*) n from visits where link=$1 and action='download'", mainLinkID).n("n")
	if err := bulk.Remove(poolOff + "/.drive"); err != nil {
		t.Fatalf("remove sentinel: %v", err)
	}
	for _, tc := range []struct {
		label, path, cookie string
	}{
		{"in-site pre-response 503", "/api/v1/files/" + fMainID + "/download", userCookie},
		{"public pre-response 503", "/api/v1/public/" + mainTok + "/download", ""},
	} {
		resp, body, rerr := doReq("GET", tc.path, tc.cookie, "")
		if rerr != nil || resp.StatusCode != 503 {
			t.Fatalf("%s expected 503 JSON, got status=%v err=%v body=%s", tc.label, resp, rerr, string(body))
		}
	}
	if dlAfter := d.one("select downloads from links where id=$1", mainLinkID).n("downloads"); dlAfter != dlBefore {
		t.Fatalf("pre-response 503 must roll back downloads (before=%d after=%d)", dlBefore, dlAfter)
	}
	if visAfter := d.one("select count(*) n from visits where link=$1 and action='download'", mainLinkID).n("n"); visAfter != visBefore {
		t.Fatalf("pre-response 503 must roll back download visits (before=%d after=%d)", visBefore, visAfter)
	}
	restoreSentinel()

	// 2. HEAD reads 0 file bytes and returns exact Content-Length + ETag (both in-site and public).
	for _, tc := range []struct {
		label, path, cookie string
	}{
		{"in-site HEAD", "/api/v1/files/" + fMainID + "/download", userCookie},
		{"public HEAD", "/api/v1/public/" + mainTok + "/download", ""},
	} {
		var counter *countingBlobReader
		afterFileStreamOpen = func(fid string, src blobReader) blobReader {
			if fid == fMainID {
				counter = &countingBlobReader{blobReader: src}
				return counter
			}
			return src
		}
		resp, body, rerr := doReq("HEAD", tc.path, tc.cookie, "")
		afterFileStreamOpen = nil
		if rerr != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Length") != strconv.Itoa(len(payload)) || len(body) != 0 {
			t.Fatalf("%s expected 200 CL=%d empty body, got status=%d cl=%q len=%d err=%v", tc.label, len(payload), resp.StatusCode, resp.Header.Get("Content-Length"), len(body), rerr)
		}
		if counter == nil || counter.readBytes != 0 {
			t.Fatalf("%s must read 0 file bytes, got %+v", tc.label, counter)
		}
	}

	// 3. Zero-byte file: normal GET and Range: bytes=0-0 both return 200 CL=0 cleanly on in-site and public.
	for _, tc := range []struct {
		label, path, cookie, rng string
	}{
		{"in-site 0-byte GET", "/api/v1/files/" + fZeroID + "/download", userCookie, ""},
		{"in-site 0-byte Range", "/api/v1/files/" + fZeroID + "/download", userCookie, "bytes=0-0"},
		{"public 0-byte GET", "/api/v1/public/" + zeroTok + "/download", "", ""},
		{"public 0-byte Range", "/api/v1/public/" + zeroTok + "/download", "", "bytes=0-0"},
	} {
		resp, body, rerr := doReq("GET", tc.path, tc.cookie, tc.rng)
		if rerr != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Length") != "0" || len(body) != 0 {
			t.Fatalf("%s expected 200 CL=0 empty body, got status=%d cl=%q len=%d err=%v", tc.label, resp.StatusCode, resp.Header.Get("Content-Length"), len(body), rerr)
		}
	}

	// 4. Valid Range 206 reads ONLY the requested slice (never full-file reads or whole-file hash checks),
	//    even when bytes outside the slice would mismatch the whole-file hash.
	for _, tc := range []struct {
		label, path, cookie string
	}{
		{"in-site Range 206", "/api/v1/files/" + fMainID + "/download", userCookie},
		{"public Range 206", "/api/v1/public/" + mainTok + "/download", ""},
	} {
		var counter *countingBlobReader
		afterFileStreamOpen = func(fid string, src blobReader) blobReader {
			if fid == fMainID {
				counter = &countingBlobReader{blobReader: &corruptAtOffsetBlobReader{blobReader: src, corruptAt: 35000}}
				return counter
			}
			return src
		}
		resp, body, rerr := doReq("GET", tc.path, tc.cookie, "bytes=100-199")
		afterFileStreamOpen = nil
		if rerr != nil || resp.StatusCode != 206 || resp.Header.Get("Content-Range") != "bytes 100-199/40960" || !bytes.Equal(body, payload[100:200]) {
			t.Fatalf("%s expected 206 exact 100-byte slice, got status=%d cr=%q len=%d err=%v", tc.label, resp.StatusCode, resp.Header.Get("Content-Range"), len(body), rerr)
		}
		if counter == nil || counter.readBytes != 100 {
			t.Fatalf("%s must read only 100 slice bytes (no extra full read), got %+v", tc.label, counter)
		}
	}

	// 5. Post-response mid-stream faults on BOTH full 200 and large Range 206 (in-site and public):
	//    short read, read error, and full-200 tail byte corruption all abort the HTTP stream instead of clean EOF.
	for _, tc := range []struct {
		label, path, cookie, rng string
		wantStatus               int
		wrap                     func(blobReader) blobReader
	}{
		{
			label: "in-site full-200 short read", path: "/api/v1/files/" + fMainID + "/download", cookie: userCookie, wantStatus: 200,
			wrap: func(s blobReader) blobReader { return &shortBlobReader{blobReader: s, remain: 33000} },
		},
		{
			label: "public full-200 short read", path: "/api/v1/public/" + mainTok + "/download", cookie: "", wantStatus: 200,
			wrap: func(s blobReader) blobReader { return &shortBlobReader{blobReader: s, remain: 33000} },
		},
		{
			label: "public full-200 mid-stream read error", path: "/api/v1/public/" + mainTok + "/download", cookie: "", wantStatus: 200,
			wrap: func(s blobReader) blobReader {
				return &failAfterBlobReader{blobReader: s, remain: 33000, err: errors.New("injected disk read error")}
			},
		},
		{
			label: "public full-200 same-size tail corruption", path: "/api/v1/public/" + mainTok + "/download", cookie: "", wantStatus: 200,
			wrap: func(s blobReader) blobReader { return &corruptAtOffsetBlobReader{blobReader: s, corruptAt: 35000} },
		},
		{
			label: "in-site full-200 same-size tail corruption", path: "/api/v1/files/" + fMainID + "/download", cookie: userCookie, wantStatus: 200,
			wrap: func(s blobReader) blobReader { return &corruptAtOffsetBlobReader{blobReader: s, corruptAt: 35000} },
		},
		{
			label: "public Range-206 short read inside slice", path: "/api/v1/public/" + mainTok + "/download", cookie: "", rng: "bytes=0-36863", wantStatus: 206,
			wrap: func(s blobReader) blobReader { return &shortBlobReader{blobReader: s, remain: 33000} },
		},
	} {
		afterFileStreamOpen = func(fid string, src blobReader) blobReader {
			if fid == fMainID {
				return tc.wrap(src)
			}
			return src
		}
		resp, body, rerr := doReq("GET", tc.path, tc.cookie, tc.rng)
		afterFileStreamOpen = nil
		if resp == nil || resp.StatusCode != tc.wantStatus {
			t.Fatalf("%s expected status %d before mid-stream abort, got resp=%v err=%v", tc.label, tc.wantStatus, resp, rerr)
		}
		if rerr == nil {
			t.Fatalf("%s expected client transport error on mid-stream fault, got clean EOF (len=%d)", tc.label, len(body))
		}
		if len(body) >= len(payload) {
			t.Fatalf("%s aborted response must not deliver full %d bytes, got %d", tc.label, len(payload), len(body))
		}
	}

	// 6. Healthy full 200 downloads succeed cleanly with exact bytes on both in-site and public paths.
	for _, tc := range []struct {
		label, path, cookie string
	}{
		{"in-site healthy full-200", "/api/v1/files/" + fMainID + "/download", userCookie},
		{"public healthy full-200", "/api/v1/public/" + mainTok + "/download", ""},
	} {
		resp, body, rerr := doReq("GET", tc.path, tc.cookie, "")
		if rerr != nil || resp.StatusCode != 200 || !bytes.Equal(body, payload) {
			t.Fatalf("%s expected 200 exact 40 KiB payload, got status=%d len=%d err=%v", tc.label, resp.StatusCode, len(body), rerr)
		}
	}
}

type countingReadSeeker struct {
	io.ReadSeeker
	readBytes int64
}

func (c *countingReadSeeker) Read(p []byte) (int, error) {
	n, err := c.ReadSeeker.Read(p)
	c.readBytes += int64(n)
	return n, err
}

type shortReadSeeker struct {
	io.ReadSeeker
	remain int64
}

func (s *shortReadSeeker) Read(p []byte) (int, error) {
	if s.remain <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > s.remain {
		p = p[:s.remain]
	}
	n, err := s.ReadSeeker.Read(p)
	s.remain -= int64(n)
	return n, err
}

type failAfterReadSeeker struct {
	io.ReadSeeker
	remain int64
	err    error
}

func (f *failAfterReadSeeker) Read(p []byte) (int, error) {
	if f.remain <= 0 {
		return 0, f.err
	}
	if int64(len(p)) > f.remain {
		p = p[:f.remain]
	}
	n, err := f.ReadSeeker.Read(p)
	f.remain -= int64(n)
	return n, err
}

func TestPlaybackHLSAndDerivedStreamShortReadRangeAndAbort(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	userCookie := seedUserSession(d, "pb-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	d.rows(`update settings set vals=vals || '{"office":true}'::jsonb where section='media'`)

	upload := func(name string, data []byte) string {
		t.Helper()
		body, ct := multipartBody(t, "", name, data)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 && up.Code != 201 {
			t.Fatalf("upload %s: %d %s", name, up.Code, up.Body.String())
		}
		return decodeJSON(t, up).s("id")
	}

	vidSrc := []byte("synthetic-mkv-source-for-cached-hls-and-remux")
	docSrc := []byte("synthetic-docx-source-for-cached-office-pdf")
	vidID := upload("clip.mkv", vidSrc)
	docID := upload("report.docx", docSrc)

	mkLink := func(fid string) string {
		t.Helper()
		r := callDrive("POST", "/api/v1/links", userCookie, strings.NewReader(jsonStr(M{"fileId": fid})), jsonHdr)
		if r.Code != 200 && r.Code != 201 {
			t.Fatalf("create link for %s: %d %s", fid, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("token")
	}
	vidTok := mkLink(vidID)
	docTok := mkLink(docID)

	vidHash := d.one("select hash from tree where id=$1", vidID).s("hash")
	docHash := d.one("select hash from tree where id=$1", docID).s("hash")
	mediaCfg := d.settings("media")

	hlsHash := digest(vidHash + "hls")
	remuxHash := digest(vidHash + "remux" + mediaCfg.s("height") + ".mkv")
	officeHash := digest(docHash + "office" + mediaCfg.s("height") + ".docx")

	// 40 KiB exceeds io.CopyN's 32 KiB buffer so full 200 & large-Range 206 flush headers + initial bytes before mid-stream faults.
	tsPayload := make([]byte, 40960)
	mp4Payload := make([]byte, 40960)
	pdfPayload := make([]byte, 40960)
	for i := range tsPayload {
		tsPayload[i] = byte((i*17 + 3) & 0xff)
		mp4Payload[i] = byte((i*29 + 7) & 0xff)
		pdfPayload[i] = byte((i*41 + 13) & 0xff)
	}
	m3u8Raw := "#EXTM3U\n#EXT-X-VERSION:4\n#EXT-X-TARGETDURATION:6\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:6.000000,\n#EXT-X-BYTERANGE:40960@0\nstream.ts\n#EXT-X-ENDLIST\n"

	derivDir := ensureDefaultDerivativesDir()
	trackedDerivNames := []string{hlsHash + ".m3u8", hlsHash + ".ts", remuxHash + ".mp4", officeHash + ".pdf"}

	origHook := afterDerivativeStreamOpen
	t.Cleanup(func() { afterDerivativeStreamOpen = origHook })

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

	doReq := func(method, path, cookie string, hdr map[string]string) (*http.Response, []byte, error) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, nil)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
		}
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		data, rerr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, data, rerr
	}

	assertMediaSlotsIdle := func(label string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			fg := mediaFGStreaming.Load()
			active := ""
			for _, name := range trackedDerivNames {
				if isDerivativeActive(name) {
					active = name
					break
				}
			}
			if fg == 0 && active == "" {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s leaked media playback slots: mediaFGStreaming=%d activeDeriv=%q", label, fg, active)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	getPlaybackURL := func(path, cookie string) string {
		t.Helper()
		resp, body, err := doReq("GET", path, cookie, nil)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("playback ticket %s expected 200, got resp=%v err=%v body=%s", path, resp, err, string(body))
		}
		var out M
		if err := json.Unmarshal(body, &out); err != nil || out.s("url") == "" {
			t.Fatalf("playback ticket %s invalid JSON: %v %s", path, err, string(body))
		}
		return out.s("url")
	}

	inSiteHLSURL := getPlaybackURL("/api/v1/files/"+vidID+"/playback?mode=hls", userCookie)
	publicHLSURL := getPlaybackURL("/api/v1/public/"+vidTok+"/playback?mode=hls", "")

	// 1. Pre-response errors: missing HLS ticket returns 403 ticket_expired; missing cached .ts returns 404.
	if resp, body, err := doReq("GET", "/api/v1/files/"+vidID+"/preview?mode=hls", userCookie, nil); err != nil || resp.StatusCode != 403 || resp.Header.Get("X-Playback-Error") != "ticket_expired" {
		t.Fatalf("missing HLS ticket expected 403 ticket_expired, got resp=%v err=%v body=%s", resp, err, string(body))
	}
	if resp, body, err := doReq("GET", inSiteHLSURL+"&part=stream", userCookie, nil); err != nil || resp.StatusCode != 404 {
		t.Fatalf("missing cached HLS .ts expected 404, got resp=%v err=%v body=%s", resp, err, string(body))
	}
	assertMediaSlotsIdle("missing cached .ts 404")

	// Seed synthetic cached derivatives so no external ffmpeg/soffice processes are ever invoked.
	if err := os.WriteFile(filepath.Join(derivDir, hlsHash+".m3u8"), []byte(m3u8Raw), 0600); err != nil {
		t.Fatalf("write cached m3u8: %v", err)
	}
	if err := os.WriteFile(filepath.Join(derivDir, hlsHash+".ts"), tsPayload, 0600); err != nil {
		t.Fatalf("write cached ts: %v", err)
	}
	if err := os.WriteFile(filepath.Join(derivDir, remuxHash+".mp4"), mp4Payload, 0600); err != nil {
		t.Fatalf("write cached remux mp4: %v", err)
	}
	if err := os.WriteFile(filepath.Join(derivDir, officeHash+".pdf"), pdfPayload, 0600); err != nil {
		t.Fatalf("write cached office pdf: %v", err)
	}

	// 2. HLS .m3u8 playlist: HEAD returns 200 + exact Content-Length + empty body; GET returns exact rewritten playlist;
	//    public .m3u8 respects monthlyBytes via c.guarded and aborts instead of returning empty 200.
	var inSiteTSURL, publicTSURL string
	var publicM3U8Len int64
	for _, tc := range []struct {
		label, url, cookie string
		destTS             *string
		destLen            *int64
	}{
		{"in-site HLS m3u8", inSiteHLSURL, userCookie, &inSiteTSURL, nil},
		{"public HLS m3u8", publicHLSURL, "", &publicTSURL, &publicM3U8Len},
	} {
		getResp, getBody, getErr := doReq("GET", tc.url, tc.cookie, nil)
		if getErr != nil || getResp.StatusCode != 200 || getResp.Header.Get("Content-Type") != "application/vnd.apple.mpegurl" {
			t.Fatalf("%s GET expected 200 m3u8, got resp=%v err=%v", tc.label, getResp, getErr)
		}
		if getResp.Header.Get("Content-Length") != strconv.Itoa(len(getBody)) {
			t.Fatalf("%s GET expected Content-Length=%d, got %q", tc.label, len(getBody), getResp.Header.Get("Content-Length"))
		}
		if tc.destLen != nil {
			*tc.destLen = int64(len(getBody))
		}
		var foundURI string
		for _, ln := range strings.Split(string(getBody), "\n") {
			if strings.Contains(ln, "part=stream") {
				foundURI = strings.TrimSpace(ln)
				break
			}
		}
		if foundURI == "" {
			t.Fatalf("%s GET missing rewritten part=stream URI in %q", tc.label, string(getBody))
		}
		*tc.destTS = foundURI

		headResp, headBody, headErr := doReq("HEAD", tc.url, tc.cookie, nil)
		if headErr != nil || headResp.StatusCode != 200 || headResp.Header.Get("Content-Length") != strconv.Itoa(len(getBody)) || len(headBody) != 0 {
			t.Fatalf("%s HEAD expected 200 CL=%d empty body, got resp=%v len=%d err=%v", tc.label, len(getBody), headResp, len(headBody), headErr)
		}
	}

	var usedTraffic int64
	for deadline := time.Now().Add(2 * time.Second); ; {
		usedTraffic = d.one("select coalesce(sum(bytes),0) n from traffic where owner='pb-u'").n("n")
		if usedTraffic >= publicM3U8Len || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if usedTraffic < publicM3U8Len {
		t.Fatalf("public HLS m3u8 GET must bill traffic via c.guarded (got=%d want>=%d)", usedTraffic, publicM3U8Len)
	}
	d.rows(fmt.Sprintf(`update settings set vals=vals || '{"monthlyBytes":%d}'::jsonb where section='links'`, usedTraffic+10))
	if resp, body, err := doReq("GET", publicHLSURL, "", nil); err == nil {
		t.Fatalf("public HLS m3u8 exceeding monthlyBytes must abort via guarded writer, got status=%d len=%d", resp.StatusCode, len(body))
	}
	d.rows(`update settings set vals=vals || '{"monthlyBytes":0}'::jsonb where section='links'`)

	remuxInSite := "/api/v1/files/" + vidID + "/preview?mode=remux"
	remuxPublic := "/api/v1/public/" + vidTok + "/preview?mode=remux"
	officeInSite := "/api/v1/files/" + docID + "/preview"
	officePublic := "/api/v1/public/" + docTok + "/preview"

	// 3. HEAD reads 0 bytes and valid Range 206 reads ONLY the requested slice (never full-file reads or hashing)
	//    across HLS .ts byte-range, derived remux .mp4, and derived office .pdf.
	for _, tc := range []struct {
		label, path, cookie, mode, rng, wantCR string
		wantSlice                              []byte
		wantLen                                int64
	}{
		{"in-site HLS .ts Range 206", inSiteTSURL, userCookie, "hls", "bytes=200-399", "bytes 200-399/40960", tsPayload[200:400], 200},
		{"public HLS .ts Range 206", publicTSURL, "", "hls", "bytes=200-399", "bytes 200-399/40960", tsPayload[200:400], 200},
		{"in-site remux .mp4 Range 206", remuxInSite, userCookie, "remux", "bytes=512-1023", "bytes 512-1023/40960", mp4Payload[512:1024], 512},
		{"public remux .mp4 Range 206", remuxPublic, "", "remux", "bytes=512-1023", "bytes 512-1023/40960", mp4Payload[512:1024], 512},
		{"in-site office .pdf Range 206", officeInSite, userCookie, "office", "bytes=512-1023", "bytes 512-1023/40960", pdfPayload[512:1024], 512},
		{"public office .pdf Range 206", officePublic, "", "office", "bytes=512-1023", "bytes 512-1023/40960", pdfPayload[512:1024], 512},
	} {
		var headCounter *countingReadSeeker
		afterDerivativeStreamOpen = func(mode, _ string, rs io.ReadSeeker) io.ReadSeeker {
			if mode == tc.mode {
				headCounter = &countingReadSeeker{ReadSeeker: rs}
				return headCounter
			}
			return rs
		}
		hResp, hBody, hErr := doReq("HEAD", tc.path, tc.cookie, nil)
		afterDerivativeStreamOpen = nil
		if hErr != nil || hResp.StatusCode != 200 || hResp.Header.Get("Content-Length") != "40960" || len(hBody) != 0 {
			t.Fatalf("%s HEAD expected 200 CL=40960 empty body, got resp=%v len=%d err=%v", tc.label, hResp, len(hBody), hErr)
		}
		if headCounter == nil || headCounter.readBytes != 0 {
			t.Fatalf("%s HEAD must read 0 derivative bytes, got %+v", tc.label, headCounter)
		}

		var rngCounter *countingReadSeeker
		afterDerivativeStreamOpen = func(mode, _ string, rs io.ReadSeeker) io.ReadSeeker {
			if mode == tc.mode {
				rngCounter = &countingReadSeeker{ReadSeeker: rs}
				return rngCounter
			}
			return rs
		}
		rResp, rBody, rErr := doReq("GET", tc.path, tc.cookie, map[string]string{"Range": tc.rng})
		afterDerivativeStreamOpen = nil
		if rErr != nil || rResp.StatusCode != 206 || rResp.Header.Get("Content-Range") != tc.wantCR || !bytes.Equal(rBody, tc.wantSlice) {
			t.Fatalf("%s expected 206 exact slice, got resp=%v len=%d err=%v", tc.label, rResp, len(rBody), rErr)
		}
		if rngCounter == nil || rngCounter.readBytes != tc.wantLen {
			t.Fatalf("%s must read exactly %d bytes (no extra full read), got %+v", tc.label, tc.wantLen, rngCounter)
		}
		assertMediaSlotsIdle(tc.label)
	}

	// 4. Conditional ETag 304 Not Modified on derived preview reads 0 bytes and never triggers false abort.
	if resp, body, err := doReq("GET", remuxInSite, userCookie, map[string]string{"If-None-Match": fmt.Sprintf("%q", remuxHash)}); err != nil || resp.StatusCode != 304 || len(body) != 0 {
		t.Fatalf("derived remux If-None-Match expected 304 empty body, got resp=%v len=%d err=%v", resp, len(body), err)
	}
	assertMediaSlotsIdle("derived 304")

	// 5. Post-response mid-stream short read & read error on full 200 and large Range 206 across HLS .ts, remux .mp4, and office .pdf:
	//    every fault aborts the HTTP stream (client sees transport error, not clean EOF) and releases all playback/derivative slots.
	for _, tc := range []struct {
		label, path, cookie, mode, rng string
		wantStatus                     int
		wantMaxBytes                   int
		wrap                           func(io.ReadSeeker) io.ReadSeeker
	}{
		{
			label: "in-site HLS .ts full-200 short read", path: inSiteTSURL, cookie: userCookie, mode: "hls", wantStatus: 200, wantMaxBytes: 40960,
			wrap: func(rs io.ReadSeeker) io.ReadSeeker { return &shortReadSeeker{ReadSeeker: rs, remain: 33000} },
		},
		{
			label: "public HLS .ts Range-206 short read", path: publicTSURL, cookie: "", mode: "hls", rng: "bytes=0-36863", wantStatus: 206, wantMaxBytes: 36864,
			wrap: func(rs io.ReadSeeker) io.ReadSeeker { return &shortReadSeeker{ReadSeeker: rs, remain: 33000} },
		},
		{
			label: "public HLS .ts Range-206 read error", path: publicTSURL, cookie: "", mode: "hls", rng: "bytes=0-36863", wantStatus: 206, wantMaxBytes: 36864,
			wrap: func(rs io.ReadSeeker) io.ReadSeeker {
				return &failAfterReadSeeker{ReadSeeker: rs, remain: 33000, err: errors.New("injected hls ts read error")}
			},
		},
		{
			label: "in-site remux .mp4 full-200 short read", path: remuxInSite, cookie: userCookie, mode: "remux", wantStatus: 200, wantMaxBytes: 40960,
			wrap: func(rs io.ReadSeeker) io.ReadSeeker { return &shortReadSeeker{ReadSeeker: rs, remain: 33000} },
		},
		{
			label: "public remux .mp4 Range-206 read error", path: remuxPublic, cookie: "", mode: "remux", rng: "bytes=0-36863", wantStatus: 206, wantMaxBytes: 36864,
			wrap: func(rs io.ReadSeeker) io.ReadSeeker {
				return &failAfterReadSeeker{ReadSeeker: rs, remain: 33000, err: errors.New("injected remux read error")}
			},
		},
		{
			label: "in-site office .pdf full-200 short read", path: officeInSite, cookie: userCookie, mode: "office", wantStatus: 200, wantMaxBytes: 40960,
			wrap: func(rs io.ReadSeeker) io.ReadSeeker { return &shortReadSeeker{ReadSeeker: rs, remain: 33000} },
		},
		{
			label: "public office .pdf Range-206 short read", path: officePublic, cookie: "", mode: "office", rng: "bytes=0-36863", wantStatus: 206, wantMaxBytes: 36864,
			wrap: func(rs io.ReadSeeker) io.ReadSeeker { return &shortReadSeeker{ReadSeeker: rs, remain: 33000} },
		},
	} {
		afterDerivativeStreamOpen = func(mode, _ string, rs io.ReadSeeker) io.ReadSeeker {
			if mode == tc.mode {
				return tc.wrap(rs)
			}
			return rs
		}
		var hdr map[string]string
		if tc.rng != "" {
			hdr = map[string]string{"Range": tc.rng}
		}
		resp, body, rerr := doReq("GET", tc.path, tc.cookie, hdr)
		afterDerivativeStreamOpen = nil
		if resp == nil || resp.StatusCode != tc.wantStatus {
			t.Fatalf("%s expected status %d before mid-stream abort, got resp=%v err=%v", tc.label, tc.wantStatus, resp, rerr)
		}
		if rerr == nil {
			t.Fatalf("%s expected client transport error on mid-stream fault, got clean EOF (len=%d)", tc.label, len(body))
		}
		if len(body) >= tc.wantMaxBytes {
			t.Fatalf("%s aborted response must not deliver full %d bytes, got %d", tc.label, tc.wantMaxBytes, len(body))
		}
		assertMediaSlotsIdle(tc.label)
	}

	// 6. Healthy full-200 recovery returns exact 40 KiB bytes across HLS .ts, remux .mp4, and office .pdf.
	for _, tc := range []struct {
		label, path, cookie string
		want                []byte
	}{
		{"in-site HLS .ts healthy 200", inSiteTSURL, userCookie, tsPayload},
		{"public HLS .ts healthy 200", publicTSURL, "", tsPayload},
		{"in-site remux .mp4 healthy 200", remuxInSite, userCookie, mp4Payload},
		{"public remux .mp4 healthy 200", remuxPublic, "", mp4Payload},
		{"in-site office .pdf healthy 200", officeInSite, userCookie, pdfPayload},
		{"public office .pdf healthy 200", officePublic, "", pdfPayload},
	} {
		resp, body, rerr := doReq("GET", tc.path, tc.cookie, nil)
		if rerr != nil || resp.StatusCode != 200 || !bytes.Equal(body, tc.want) {
			t.Fatalf("%s expected 200 exact 40 KiB payload, got resp=%v len=%d err=%v", tc.label, resp, len(body), rerr)
		}
		assertMediaSlotsIdle(tc.label)
	}
}

func TestSubtitleAndZipEntryDirectOutputShortReadAndGuard(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	userCookie := seedUserSession(d, "subg-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkDir := callDrive("POST", "/api/v1/folders", userCookie, strings.NewReader(`{"parentId":"","name":"MediaSubDir"}`), jsonHdr)
	if mkDir.Code != 200 && mkDir.Code != 201 {
		t.Fatalf("mkdir MediaSubDir: %d %s", mkDir.Code, mkDir.Body.String())
	}
	dirID := decodeJSON(t, mkDir).s("id")

	upload := func(parent, name string, data []byte) string {
		t.Helper()
		body, ct := multipartBody(t, parent, name, data)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 && up.Code != 201 {
			t.Fatalf("upload %s: %d %s", name, up.Code, up.Body.String())
		}
		return decodeJSON(t, up).s("id")
	}

	vidID := upload(dirID, "demo.mp4", []byte("synthetic-mp4"))
	srtRaw := []byte("1\r\n00:00:01,000 --> 00:00:03,500\r\nHello subtitle guard\r\n\r\n")
	subID := upload(dirID, "demo.srt", srtRaw)

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	entryData := []byte("zip-entry-content-with-exact-length")
	ew, err := zw.Create("notes/hello.txt")
	if err != nil {
		t.Fatalf("zip create entry: %v", err)
	}
	if _, err := ew.Write(entryData); err != nil {
		t.Fatalf("zip write entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	zipID := upload(dirID, "pack.zip", zipBuf.Bytes())

	lkRec := callDrive("POST", "/api/v1/links", userCookie, strings.NewReader(jsonStr(M{"fileId": dirID})), jsonHdr)
	if lkRec.Code != 200 && lkRec.Code != 201 {
		t.Fatalf("create folder link: %d %s", lkRec.Code, lkRec.Body.String())
	}
	folderTok := decodeJSON(t, lkRec).s("token")

	origHook := afterFileStreamOpen
	t.Cleanup(func() { afterFileStreamOpen = origHook })

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

	doReq := func(method, p, cookie string) (*http.Response, []byte, error) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+p, nil)
		if err != nil {
			t.Fatalf("new req %s %s: %v", method, p, err)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		data, rerr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, data, rerr
	}

	inSiteSub := "/api/v1/files/" + vidID + "/subtitle?subtitleId=" + url.QueryEscape(subID)
	publicSub := "/api/v1/public/" + folderTok + "/subtitle?fileId=" + url.QueryEscape(vidID) + "&subtitleId=" + url.QueryEscape(subID)

	// 1. Pre-header short read and same-size corruption on subtitle blob return 503 storage (both in-site and public).
	for _, tc := range []struct {
		label, path, cookie string
		wrap                func(blobReader) blobReader
	}{
		{"in-site subtitle short read", inSiteSub, userCookie, func(s blobReader) blobReader { return &shortBlobReader{blobReader: s, remain: int64(len(srtRaw) / 2)} }},
		{"public subtitle short read", publicSub, "", func(s blobReader) blobReader { return &shortBlobReader{blobReader: s, remain: int64(len(srtRaw) / 2)} }},
		{"in-site subtitle same-size corruption", inSiteSub, userCookie, func(s blobReader) blobReader { return &corruptBlobReader{blobReader: s} }},
		{"public subtitle same-size corruption", publicSub, "", func(s blobReader) blobReader { return &corruptBlobReader{blobReader: s} }},
	} {
		afterFileStreamOpen = func(fid string, src blobReader) blobReader {
			if fid == subID {
				return tc.wrap(src)
			}
			return src
		}
		resp, body, rerr := doReq("GET", tc.path, tc.cookie)
		afterFileStreamOpen = nil
		if rerr != nil || resp.StatusCode != 503 {
			t.Fatalf("%s expected 503 storage, got resp=%v err=%v body=%s", tc.label, resp, rerr, string(body))
		}
	}

	// 2. Healthy subtitle HEAD + GET return exact Content-Length & WebVTT, and public subtitle bills traffic + aborts on monthlyBytes cutoff.
	var pubSubLen int64
	for _, tc := range []struct {
		label, path, cookie string
		destLen             *int64
	}{
		{"in-site subtitle", inSiteSub, userCookie, nil},
		{"public subtitle", publicSub, "", &pubSubLen},
	} {
		resp, body, err := doReq("GET", tc.path, tc.cookie)
		if err != nil || resp.StatusCode != 200 || !strings.HasPrefix(string(body), "WEBVTT\n\n") || !strings.Contains(string(body), "Hello subtitle guard") {
			t.Fatalf("%s GET expected 200 VTT, got resp=%v err=%v body=%q", tc.label, resp, err, string(body))
		}
		if resp.Header.Get("Content-Length") != strconv.Itoa(len(body)) {
			t.Fatalf("%s GET expected CL=%d, got %q", tc.label, len(body), resp.Header.Get("Content-Length"))
		}
		if tc.destLen != nil {
			*tc.destLen = int64(len(body))
		}
		hResp, hBody, hErr := doReq("HEAD", tc.path, tc.cookie)
		if hErr != nil || hResp.StatusCode != 200 || hResp.Header.Get("Content-Length") != strconv.Itoa(len(body)) || len(hBody) != 0 {
			t.Fatalf("%s HEAD expected 200 CL=%d empty body, got resp=%v len=%d err=%v", tc.label, len(body), hResp, len(hBody), hErr)
		}
	}

	var usedTraffic int64
	for deadline := time.Now().Add(2 * time.Second); ; {
		usedTraffic = d.one("select coalesce(sum(bytes),0) n from traffic where owner='subg-u'").n("n")
		if usedTraffic >= pubSubLen || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if usedTraffic < pubSubLen {
		t.Fatalf("public subtitle GET must bill traffic via c.guarded (got=%d want>=%d)", usedTraffic, pubSubLen)
	}
	d.rows(fmt.Sprintf(`update settings set vals=vals || '{"monthlyBytes":%d}'::jsonb where section='links'`, usedTraffic+5))
	if resp, body, err := doReq("GET", publicSub, ""); err == nil {
		t.Fatalf("public subtitle exceeding monthlyBytes must abort via guarded writer, got status=%d len=%d", resp.StatusCode, len(body))
	}
	d.rows(`update settings set vals=vals || '{"monthlyBytes":0}'::jsonb where section='links'`)

	// 3. In-site ZIP entry direct download sets exact Content-Length and supports HEAD + GET cleanly.
	zipEntryPath := "/api/v1/files/" + zipID + "/preview?entry=" + url.QueryEscape("notes/hello.txt")
	zhResp, zhBody, zhErr := doReq("HEAD", zipEntryPath, userCookie)
	if zhErr != nil || zhResp.StatusCode != 200 || zhResp.Header.Get("Content-Length") != strconv.Itoa(len(entryData)) || len(zhBody) != 0 {
		t.Fatalf("ZIP entry HEAD expected 200 CL=%d empty body, got resp=%v len=%d err=%v", len(entryData), zhResp, len(zhBody), zhErr)
	}
	zgResp, zgBody, zgErr := doReq("GET", zipEntryPath, userCookie)
	if zgErr != nil || zgResp.StatusCode != 200 || zgResp.Header.Get("Content-Length") != strconv.Itoa(len(entryData)) || !bytes.Equal(zgBody, entryData) {
		t.Fatalf("ZIP entry GET expected 200 exact bytes, got resp=%v len=%d err=%v", zgResp, len(zgBody), zgErr)
	}
}

func TestMultiBundleUniqueClaimFailAndMidStreamShareRevokeSlotRelease(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "mbu-a", "user", 64<<20)
	cookieB := seedUserSession(d, "mbu-b", "user", 64<<20)
	d.rows("update users set display_name='共享主甲',email='mbu-a@example.test',verified=true where id='mbu-a'")
	d.rows("update users set display_name='多选乙',email='mbu-b@example.test',verified=true where id='mbu-b'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name string, data []byte) string {
		t.Helper()
		buf, ct := multipartBody(t, parentID, name, data)
		rec := callDrive("POST", "/api/v1/files", cookie, buf, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	shareFolder := func(folderID, email, perm string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":%q,"permission":%q}`, folderID, email, perm)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("share %s: %d %s", folderID, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	assertBundleIdle := func(label string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			bundleMu.Lock()
			act, keys, qlen, tks := bundleActive, len(bundleByKey), len(bundleQueue), len(bundleTickets)
			bundleMu.Unlock()
			if act == 0 && keys == 0 && qlen == 0 && tks == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s leaked bundle slots: active=%d keys=%d queue=%d tickets=%d", label, act, keys, qlen, tks)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// Two 40 KiB files in separate shared roots so file #1 flushes 200 ZIP headers + bytes before file #2 is checked.
	p1 := make([]byte, 40960)
	p2 := make([]byte, 40960)
	for i := range p1 {
		p1[i] = byte((i*19 + 5) & 0xff)
		p2[i] = byte((i*23 + 9) & 0xff)
	}
	dir1 := mkdir(cookieA, "", "MBShare1")
	dir2 := mkdir(cookieA, "", "MBShare2")
	f1ID := upload(cookieA, dir1, "one-40k.bin", p1)
	f2ID := upload(cookieA, dir2, "two-40k.bin", p2)
	sh1ID := shareFolder(dir1, "mbu-b@example.test", "read")
	sh2ID := shareFolder(dir2, "mbu-b@example.test", "read")

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

	// 1. Multi-select SSE ticket claimed AFTER one selected root was revoked between ready and claim -> 404 + zero slot leak.
	qBody := fmt.Sprintf(`{"ids":[%q,%q]}`, f1ID, f2ID)
	qCtx, qCancel := context.WithCancel(context.Background())
	defer qCancel()
	qReq, err := http.NewRequestWithContext(qCtx, "POST", srv.URL+"/api/v1/files/download?queue=1", strings.NewReader(qBody))
	if err != nil {
		t.Fatalf("new SSE req: %v", err)
	}
	qReq.Header.Set("Origin", srv.URL)
	qReq.Header.Set("Content-Type", "application/json")
	qReq.Header.Set("Accept", "text/event-stream")
	qReq.AddCookie(&http.Cookie{Name: "drive", Value: cookieB})
	sseResp, err := client.Do(qReq)
	if err != nil || sseResp.StatusCode != 200 {
		t.Fatalf("multi SSE expected 200, got resp=%v err=%v", sseResp, err)
	}
	ticketCh := make(chan string, 1)
	sseDone := make(chan struct{})
	go func() {
		defer close(sseDone)
		defer sseResp.Body.Close()
		sc := bufio.NewScanner(sseResp.Body)
		var curEvent string
		for sc.Scan() {
			ln := sc.Text()
			if strings.HasPrefix(ln, "event:") {
				curEvent = strings.TrimSpace(strings.TrimPrefix(ln, "event:"))
			} else if strings.HasPrefix(ln, "data:") && curEvent == "ready" {
				var out M
				if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(ln, "data:"))), &out) == nil && out.s("ticket") != "" {
					ticketCh <- out.s("ticket")
					<-qCtx.Done()
					return
				}
			}
		}
	}()
	var ticket string
	select {
	case ticket = <-ticketCh:
	case <-time.After(5 * time.Second):
		qCancel()
		<-sseDone
		t.Fatal("timed out waiting for multi-bundle ready ticket")
	}
	// Revoke Share2 before B claims the ticket -> claim must return 404 and release slot via c.onExit.
	if r := callDrive("DELETE", "/api/v1/shares/"+sh2ID, cookieA, nil, nil); r.Code != 204 {
		qCancel()
		<-sseDone
		t.Fatalf("revoke sh2 before claim: %d", r.Code)
	}
	claimReq, _ := http.NewRequest("GET", srv.URL+"/api/v1/files/download?bundleTicket="+url.QueryEscape(ticket), nil)
	claimReq.AddCookie(&http.Cookie{Name: "drive", Value: cookieB})
	claimResp, err := client.Do(claimReq)
	if err != nil {
		qCancel()
		<-sseDone
		t.Fatalf("claim request transport error: %v", err)
	}
	_, _ = io.ReadAll(claimResp.Body)
	_ = claimResp.Body.Close()
	qCancel()
	<-sseDone
	if claimResp.StatusCode != 404 {
		t.Fatalf("claiming multi-bundle ticket after share revocation expected 404, got %d", claimResp.StatusCode)
	}
	assertBundleIdle("claimed multi-ticket 404")

	// Re-grant Share2 for mid-stream revocation test.
	sh2ID = shareFolder(dir2, "mbu-b@example.test", "read")

	// 2. Post-200 mid-stream share revocation on root #2 after root #1 flushes 40 KiB -> client sees transport error (aborted ZIP) + zero slot leak.
	origHook := beforeBundleFileCopy
	t.Cleanup(func() { beforeBundleFileCopy = origHook })
	var revokedOnce sync.Once
	revokedShare := ""
	beforeBundleFileCopy = func(_ context.Context, isPublic bool, fileID string) {
		if !isPublic && (fileID == f1ID || fileID == f2ID) {
			revokedOnce.Do(func() {
				if fileID == f1ID {
					revokedShare = sh2ID
					d.rows("delete from shares where id=$1", sh2ID)
				} else {
					revokedShare = sh1ID
					d.rows("delete from shares where id=$1", sh1ID)
				}
			})
		}
	}
	dlReq, _ := http.NewRequest("POST", srv.URL+"/api/v1/files/download", strings.NewReader(qBody))
	dlReq.Header.Set("Origin", srv.URL)
	dlReq.Header.Set("Content-Type", "application/json")
	dlReq.AddCookie(&http.Cookie{Name: "drive", Value: cookieB})
	dlResp, err := client.Do(dlReq)
	if err != nil {
		t.Fatalf("mid-stream multiBundle initial response failed: %v", err)
	}
	dlBody, dlReadErr := io.ReadAll(dlResp.Body)
	_ = dlResp.Body.Close()
	beforeBundleFileCopy = nil
	if dlResp.StatusCode != 200 {
		t.Fatalf("mid-stream multiBundle expected 200 before abort, got %d", dlResp.StatusCode)
	}
	if dlReadErr == nil {
		if _, zerr := zip.NewReader(bytes.NewReader(dlBody), int64(len(dlBody))); zerr == nil {
			t.Fatalf("mid-stream revoked multiBundle must abort instead of producing valid truncated ZIP (%d bytes)", len(dlBody))
		}
		t.Fatalf("mid-stream revoked multiBundle expected client transport error, got clean EOF (%d bytes)", len(dlBody))
	}
	assertBundleIdle("mid-stream share revoke abort")

	// 3. Recovery after re-granting revoked share returns 200 clean ZIP with both exact 40 KiB files and zero slot leak.
	if revokedShare == sh1ID {
		_ = shareFolder(dir1, "mbu-b@example.test", "read")
	} else {
		_ = shareFolder(dir2, "mbu-b@example.test", "read")
	}
	recReq, _ := http.NewRequest("POST", srv.URL+"/api/v1/files/download", strings.NewReader(qBody))
	recReq.Header.Set("Origin", srv.URL)
	recReq.Header.Set("Content-Type", "application/json")
	recReq.AddCookie(&http.Cookie{Name: "drive", Value: cookieB})
	recResp, err := client.Do(recReq)
	if err != nil {
		t.Fatalf("recovery multiBundle failed: %v", err)
	}
	recBody, recErr := io.ReadAll(recResp.Body)
	_ = recResp.Body.Close()
	if recErr != nil || recResp.StatusCode != 200 {
		t.Fatalf("recovery multiBundle expected 200 clean EOF, got status=%d err=%v", recResp.StatusCode, recErr)
	}
	zr, err := zip.NewReader(bytes.NewReader(recBody), int64(len(recBody)))
	if err != nil || len(zr.File) != 2 {
		t.Fatalf("recovery multiBundle invalid ZIP: err=%v files=%d", err, len(zr.File))
	}
	assertBundleIdle("recovery multiBundle")
}

func TestShareeBatchRestoreFallbackReDeleteAndStaleGuard(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "sbr-a", "user", 64<<20)
	cookieB := seedUserSession(d, "sbr-b", "user", 64<<20)
	d.rows("update users set display_name='主甲',email='sbr-a@example.test',verified=true where id='sbr-a'")
	d.rows("update users set display_name='协作乙',email='sbr-b@example.test',verified=true where id='sbr-b'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name, body string) string {
		t.Helper()
		buf, ct := multipartBody(t, parentID, name, []byte(body))
		rec := callDrive("POST", "/api/v1/files", cookie, buf, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	teamDocs := mkdir(cookieA, "", "TeamBatchTrash")
	subA := mkdir(cookieA, teamDocs, "SubA")
	f1ID := upload(cookieA, subA, "f1.txt", "f1-bytes")
	f2ID := upload(cookieA, subA, "f2.txt", "f2-bytes")
	f3ID := upload(cookieA, subA, "f3.txt", "f3-bytes")
	ownerOnlyID := upload(cookieA, teamDocs, "owner-only.txt", "owner-only-bytes")

	if r := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"sbr-b@example.test","permission":"write"}`, teamDocs)), jsonHdr); r.Code != 200 {
		t.Fatalf("share TeamBatchTrash to B: %d %s", r.Code, r.Body.String())
	}

	// B deletes f1, f2, f3; A deletes owner-only.txt while SubA is still live.
	for _, fid := range []string{f1ID, f2ID, f3ID} {
		if r := callDrive("DELETE", "/api/v1/files/"+fid, cookieB, nil, nil); r.Code != 204 {
			t.Fatalf("B delete %s: %d", fid, r.Code)
		}
	}
	if r := callDrive("DELETE", "/api/v1/files/"+ownerOnlyID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("A delete %s: %d", ownerOnlyID, r.Code)
	}

	trashMap := func(cookie, scope string) map[string]M {
		t.Helper()
		q := "/api/v1/files?view=trash"
		if scope != "" {
			q += "&parentId=" + url.QueryEscape(scope)
		}
		rec := callDrive("GET", q, cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("trash list %s: %d %s", q, rec.Code, rec.Body.String())
		}
		out := map[string]M{}
		for _, raw := range decodeJSON(t, rec)["items"].([]any) {
			it := M(raw.(map[string]any))
			out[it.s("id")] = it
		}
		return out
	}

	// Capture B's scoped trash snapshot while SubA is live: B sees f1..f3 (deletedBySelf) and never A's owner-only.txt.
	bTrash := trashMap(cookieB, teamDocs)
	f1Trash, f2Trash, f3Trash := bTrash[f1ID], bTrash[f2ID], bTrash[f3ID]
	if f1Trash == nil || f2Trash == nil || f3Trash == nil || bTrash[ownerOnlyID] != nil {
		t.Fatalf("B scoped trash expected f1..f3 only, got %v", bTrash)
	}
	if f1Trash.s("parentId") != subA || !f1Trash.b("deletedBySelf") {
		t.Fatalf("B scoped trash f1 expected parentId=%s deletedBySelf=true, got %v", subA, f1Trash)
	}

	// A concurrently trashes SubA before B submits restore; under current rls_001.sql (pending EQ-09),
	// GET /files?view=trash hides descendants of a deleted intermediate folder, while B's already-loaded
	// restore request exercises fallback-to-share-root on POST /api/v1/files/batch.
	if r := callDrive("DELETE", "/api/v1/files/"+subA, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("A delete %s: %d", subA, r.Code)
	}
	if hiddenUnderRLS := trashMap(cookieB, teamDocs); len(hiddenUnderRLS) != 0 {
		t.Fatalf("current rls_001.sql hides items under trashed SubA from scoped trash list, got %v", hiddenUnderRLS)
	}

	// 1. Mixed partial batch restore: f1 succeeds with fallback to TeamBatchTrash, owner-only fails 404, f2 with stale deletedAt fails 409 modified.
	batchBody := jsonStr(M{
		"action":   "restore",
		"partial":  true,
		"conflict": "rename",
		"items": []M{
			{"id": f1ID, "expectedParentId": f1Trash.s("parentId"), "expectedName": f1Trash.s("name"), "expectedDeletedAt": f1Trash.s("deletedAt"), "expectedUpdatedAt": f1Trash.s("updatedAt"), "expectedVersionId": f1Trash.s("versionId")},
			{"id": ownerOnlyID},
			{"id": f2ID, "expectedParentId": f2Trash.s("parentId"), "expectedName": f2Trash.s("name"), "expectedDeletedAt": "2000-01-01T00:00:00Z", "expectedUpdatedAt": f2Trash.s("updatedAt"), "expectedVersionId": f2Trash.s("versionId")},
		},
	})
	brRec := callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(batchBody), jsonHdr)
	if brRec.Code != 200 {
		t.Fatalf("mixed batch restore failed: %d %s", brRec.Code, brRec.Body.String())
	}
	br := decodeJSON(t, brRec)
	succ := br["succeeded"].([]any)
	resArr := br["results"].([]any)
	failedArr := br["failed"].([]any)
	if len(succ) != 1 || fmt.Sprint(succ[0]) != f1ID || len(resArr) != 1 || len(failedArr) != 2 {
		t.Fatalf("unexpected mixed batch restore outcome: %v", br)
	}
	f1Res := M(resArr[0].(map[string]any))
	if f1Res.s("parentId") != teamDocs || !f1Res.b("restoredToFallback") {
		t.Fatalf("f1 expected fallback restore to TeamBatchTrash, got %v", f1Res)
	}
	failCodes := map[string]string{}
	for _, raw := range failedArr {
		fm := M(raw.(map[string]any))
		failCodes[fm.s("id")] = fm.s("code")
	}
	if failCodes[ownerOnlyID] != "not_found" || failCodes[f2ID] != "modified" {
		t.Fatalf("unexpected per-item failure codes: %v", failCodes)
	}
	f1DB := d.one("select case when deleted is null then '' else 'del' end del,coalesce(parent,'') p,coalesce(deleted_by,'') db from files where id=$1", f1ID)
	if f1DB.s("del") != "" || f1DB.s("p") != teamDocs || f1DB.s("db") != "" {
		t.Fatalf("restored f1 expected live under TeamBatchTrash with cleared deleted_by, got %v", f1DB)
	}
	for _, remainID := range []string{f2ID, f3ID} {
		row := d.one("select case when deleted is null then '' else 'del' end del,coalesce(deleted_by,'') db from files where id=$1", remainID)
		if row.s("del") != "del" || row.s("db") != "sbr-b" {
			t.Fatalf("unrestored %s must remain trashed with deleted_by=sbr-b, got %v", remainID, row)
		}
	}
	liveRec := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(teamDocs), cookieB, nil, nil)
	if liveRec.Code != 200 {
		t.Fatalf("list TeamBatchTrash after fallback restore: %d %s", liveRec.Code, liveRec.Body.String())
	}
	foundLiveF1 := false
	for _, raw := range decodeJSON(t, liveRec)["items"].([]any) {
		if M(raw.(map[string]any)).s("id") == f1ID {
			foundLiveF1 = true
			break
		}
	}
	if !foundLiveF1 {
		t.Fatalf("restored f1 must be visible in TeamBatchTrash listing")
	}

	// 2. B immediately re-deletes restored f1 (at fallback parent TeamBatchTrash) via guarded batch delete, then undoes delete, then re-deletes again.
	delBody := jsonStr(M{
		"action":  "delete",
		"partial": true,
		"items": []M{
			{"id": f1ID, "expectedParentId": f1Res.s("parentId"), "expectedName": f1Res.s("name"), "expectedUpdatedAt": f1Res.s("updatedAt"), "expectedVersionId": f1Res.s("versionId")},
		},
	})
	delRec := callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(delBody), jsonHdr)
	if delRec.Code != 200 {
		t.Fatalf("B re-delete f1 failed: %d %s", delRec.Code, delRec.Body.String())
	}
	delRes := decodeJSON(t, delRec)["results"].([]any)
	if len(delRes) != 1 {
		t.Fatalf("B re-delete expected 1 result, got %v", delRes)
	}
	delMeta := M(delRes[0].(map[string]any))
	if delMeta.s("parentId") != teamDocs || delMeta.s("deletedAt") == "" || delMeta.s("deletedAt") == f1Trash.s("deletedAt") {
		t.Fatalf("re-delete meta expected parent=%s and fresh deletedAt, got %v", teamDocs, delMeta)
	}
	bReDelTrash := trashMap(cookieB, teamDocs)
	if bReDelTrash[f1ID] == nil || bReDelTrash[f1ID].s("parentId") != teamDocs || !bReDelTrash[f1ID].b("deletedBySelf") {
		t.Fatalf("B scoped trash must list re-deleted f1 under live TeamBatchTrash with deletedBySelf=true, got %v", bReDelTrash[f1ID])
	}
	aTrash := trashMap(cookieA, "")
	if aTrash[f1ID] == nil || aTrash[f1ID].s("deletedByName") != "协作乙" || !aTrash[f1ID].b("deletedByOther") {
		t.Fatalf("owner trash must attribute re-deleted f1 to 协作乙, got %v", aTrash[f1ID])
	}

	// Undo restore via delete meta succeeds and clears deleted_by.
	undoBody := jsonStr(M{
		"action":  "restore",
		"partial": true,
		"undo":    true,
		"items": []M{
			{"id": f1ID, "expectedParentId": delMeta.s("parentId"), "expectedName": delMeta.s("name"), "expectedDeletedAt": delMeta.s("deletedAt"), "expectedVersionId": delMeta.s("versionId")},
		},
	})
	undoRec := callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(undoBody), jsonHdr)
	if undoRec.Code != 200 || len(decodeJSON(t, undoRec)["succeeded"].([]any)) != 1 {
		t.Fatalf("B undo restore f1 failed: %d %s", undoRec.Code, undoRec.Body.String())
	}
	// Third delete + stale undo replay must fail 409 modified.
	if r := callDrive("DELETE", "/api/v1/files/"+f1ID, cookieB, nil, nil); r.Code != 204 {
		t.Fatalf("B third delete f1 failed: %d", r.Code)
	}
	staleReplay := callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(undoBody), jsonHdr)
	if staleReplay.Code != 200 {
		t.Fatalf("stale undo batch expected 200 partial envelope, got %d", staleReplay.Code)
	}
	staleFailed := decodeJSON(t, staleReplay)["failed"].([]any)
	if len(staleFailed) != 1 || M(staleFailed[0].(map[string]any)).s("code") != "modified" {
		t.Fatalf("replaying stale deletedAt guard after re-delete expected code=modified, got %v", staleFailed)
	}

	// 3. Undo-mode restore on f3 while SubA is trashed must fail 409 parent_missing (no silent fallback in undo mode),
	//    whereas normal trash restore (conflict=rename) succeeds with restoredToFallback=true.
	undoMissingBody := jsonStr(M{
		"action":  "restore",
		"partial": true,
		"undo":    true,
		"items": []M{
			{"id": f3ID, "expectedParentId": f3Trash.s("parentId"), "expectedName": f3Trash.s("name"), "expectedDeletedAt": f3Trash.s("deletedAt"), "expectedVersionId": f3Trash.s("versionId")},
		},
	})
	umRec := callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(undoMissingBody), jsonHdr)
	umFailed := decodeJSON(t, umRec)["failed"].([]any)
	if len(umFailed) != 1 || M(umFailed[0].(map[string]any)).s("code") != "parent_missing" {
		t.Fatalf("undo restore with trashed parent expected parent_missing, got %v", umFailed)
	}
	normF3Body := jsonStr(M{
		"action":   "restore",
		"partial":  true,
		"conflict": "rename",
		"items": []M{
			{"id": f3ID, "expectedParentId": f3Trash.s("parentId"), "expectedName": f3Trash.s("name"), "expectedDeletedAt": f3Trash.s("deletedAt"), "expectedUpdatedAt": f3Trash.s("updatedAt"), "expectedVersionId": f3Trash.s("versionId")},
		},
	})
	nf3Rec := callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(normF3Body), jsonHdr)
	nf3Res := decodeJSON(t, nf3Rec)["results"].([]any)
	if len(nf3Res) != 1 || !M(nf3Res[0].(map[string]any)).b("restoredToFallback") || M(nf3Res[0].(map[string]any)).s("parentId") != teamDocs {
		t.Fatalf("normal trash restore of f3 expected fallback to TeamBatchTrash, got %v", nf3Res)
	}
	f3DB := d.one("select case when deleted is null then '' else 'del' end del,coalesce(parent,'') p,coalesce(deleted_by,'') db from files where id=$1", f3ID)
	if f3DB.s("del") != "" || f3DB.s("p") != teamDocs || f3DB.s("db") != "" {
		t.Fatalf("restored f3 expected live under TeamBatchTrash with cleared deleted_by, got %v", f3DB)
	}
}

type countingReadAtBlobReader struct {
	blobReader
	readAtBytes int64
}

func (c *countingReadAtBlobReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.blobReader.ReadAt(p, off)
	c.readAtBytes += int64(n)
	return n, err
}

type shortReadAtBlobReader struct {
	blobReader
}

func (s *shortReadAtBlobReader) ReadAt(p []byte, off int64) (int, error) {
	if len(p) <= 1 {
		return 0, io.EOF
	}
	n, _ := s.blobReader.ReadAt(p[:len(p)/2], off)
	return n, io.EOF
}

type failReadAtBlobReader struct {
	blobReader
	err error
}

func (f *failReadAtBlobReader) ReadAt(_ []byte, _ int64) (int, error) {
	return 0, f.err
}

func TestArchiveListingReadInterruptionEmptyZipAndNoFullRead(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookie := seedUserSession(d, "arch-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	upload := func(name string, data []byte) string {
		t.Helper()
		buf, ct := multipartBody(t, "", name, data)
		rec := callDrive("POST", "/api/v1/files", cookie, buf, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	mkLink := func(fid string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/links", cookie, strings.NewReader(jsonStr(M{"fileId": fid})), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("create link %s: %d %s", fid, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("token")
	}

	// 1. Legitimate empty ZIP (22-byte EOCD, 0 entries).
	var emptyBuf bytes.Buffer
	ew := zip.NewWriter(&emptyBuf)
	if err := ew.Close(); err != nil {
		t.Fatalf("close empty zip: %v", err)
	}
	emptyID := upload("empty.zip", emptyBuf.Bytes())
	emptyTok := mkLink(emptyID)

	// 2. Large valid ZIP with 64 KiB Store payload so listing entries must read only EOCD + Central Directory, never full payload.
	var bigBuf bytes.Buffer
	bw := zip.NewWriter(&bigBuf)
	hdr := &zip.FileHeader{Name: "docs/big-payload.bin", Method: zip.Store}
	hdr.SetMode(0644)
	w, err := bw.CreateHeader(hdr)
	if err != nil {
		t.Fatalf("create big zip entry: %v", err)
	}
	bigPayload := make([]byte, 65536)
	for i := range bigPayload {
		bigPayload[i] = byte((i*31 + 7) & 0xff)
	}
	if _, err := w.Write(bigPayload); err != nil {
		t.Fatalf("write big zip entry: %v", err)
	}
	if err := bw.Close(); err != nil {
		t.Fatalf("close big zip: %v", err)
	}
	bigID := upload("big.zip", bigBuf.Bytes())
	bigTok := mkLink(bigID)

	// 3. Genuine invalid / non-ZIP file.
	badID := upload("not-a-zip.zip", []byte("plain text that is definitely not a zip archive"))
	badTok := mkLink(badID)

	origHook := afterFileStreamOpen
	t.Cleanup(func() { afterFileStreamOpen = origHook })

	// Legitimate empty ZIP returns 200 items:[] on both in-site and public endpoints.
	for _, tc := range []struct {
		label, path, ck string
	}{
		{"in-site empty zip", "/api/v1/files/" + emptyID + "/archive", cookie},
		{"public empty zip", "/api/v1/public/" + emptyTok + "/archive", ""},
	} {
		rec := callDrive("GET", tc.path, tc.ck, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("%s expected 200, got %d %s", tc.label, rec.Code, rec.Body.String())
		}
		items, ok := decodeJSON(t, rec)["items"].([]any)
		if !ok || len(items) != 0 {
			t.Fatalf("%s expected empty items array, got %s", tc.label, rec.Body.String())
		}
	}

	// Listing big.zip reads ONLY EOCD + Central Directory (far below 64 KiB payload) on both in-site and public.
	for _, tc := range []struct {
		label, path, ck string
	}{
		{"in-site big zip listing", "/api/v1/files/" + bigID + "/archive", cookie},
		{"public big zip listing", "/api/v1/public/" + bigTok + "/archive", ""},
	} {
		var counter *countingReadAtBlobReader
		afterFileStreamOpen = func(fid string, src blobReader) blobReader {
			if fid == bigID {
				counter = &countingReadAtBlobReader{blobReader: src}
				return counter
			}
			return src
		}
		rec := callDrive("GET", tc.path, tc.ck, nil, nil)
		afterFileStreamOpen = nil
		if rec.Code != 200 {
			t.Fatalf("%s expected 200, got %d %s", tc.label, rec.Code, rec.Body.String())
		}
		items := decodeJSON(t, rec)["items"].([]any)
		if len(items) != 1 || M(items[0].(map[string]any)).s("name") != "docs/big-payload.bin" {
			t.Fatalf("%s unexpected items: %v", tc.label, items)
		}
		if counter == nil || counter.readAtBytes == 0 || counter.readAtBytes >= int64(len(bigPayload)) {
			t.Fatalf("%s must not read full 64 KiB file to list directory (readAtBytes=%+v)", tc.label, counter)
		}
	}

	// Storage short read & ReadAt I/O error return 503 archive_read_interrupted (NEVER 200 empty or 400 invalid) on both in-site and public.
	for _, tc := range []struct {
		label, path, ck string
		wrap            func(blobReader) blobReader
	}{
		{"in-site short ReadAt", "/api/v1/files/" + bigID + "/archive", cookie, func(s blobReader) blobReader { return &shortReadAtBlobReader{blobReader: s} }},
		{"public short ReadAt", "/api/v1/public/" + bigTok + "/archive", "", func(s blobReader) blobReader { return &shortReadAtBlobReader{blobReader: s} }},
		{"in-site ReadAt EIO", "/api/v1/files/" + bigID + "/archive", cookie, func(s blobReader) blobReader { return &failReadAtBlobReader{blobReader: s, err: errors.New("injected disk EIO")} }},
		{"public ReadAt EIO", "/api/v1/public/" + bigTok + "/archive", "", func(s blobReader) blobReader { return &failReadAtBlobReader{blobReader: s, err: errors.New("injected disk EIO")} }},
	} {
		afterFileStreamOpen = func(fid string, src blobReader) blobReader {
			if fid == bigID {
				return tc.wrap(src)
			}
			return src
		}
		rec := callDrive("GET", tc.path, tc.ck, nil, nil)
		afterFileStreamOpen = nil
		if rec.Code != 503 || decodeJSON(t, rec).s("code") != "archive_read_interrupted" {
			t.Fatalf("%s expected 503 archive_read_interrupted, got %d %s", tc.label, rec.Code, rec.Body.String())
		}
	}

	// Genuine non-ZIP file returns 400 invalid_archive on both in-site and public (distinct from 503 read interruption & 200 empty).
	for _, tc := range []struct {
		label, path, ck string
	}{
		{"in-site invalid zip", "/api/v1/files/" + badID + "/archive", cookie},
		{"public invalid zip", "/api/v1/public/" + badTok + "/archive", ""},
	} {
		rec := callDrive("GET", tc.path, tc.ck, nil, nil)
		if rec.Code != 400 || decodeJSON(t, rec).s("code") != "invalid_archive" {
			t.Fatalf("%s expected 400 invalid_archive, got %d %s", tc.label, rec.Code, rec.Body.String())
		}
	}
}

type countingStreamBlobReader struct {
	blobReader
	readBytes int64
	failAfter int64
	failErr   error
	shortCut  bool
	flipByte  bool
}

func (r *countingStreamBlobReader) Read(p []byte) (int, error) {
	if r.failAfter >= 0 && r.readBytes >= r.failAfter {
		if r.shortCut {
			return 0, io.EOF
		}
		return 0, r.failErr
	}
	req := p
	if r.failAfter >= 0 && r.readBytes+int64(len(req)) > r.failAfter {
		req = p[:r.failAfter-r.readBytes]
	}
	n, err := r.blobReader.Read(req)
	if r.flipByte && n > 0 && r.readBytes == 0 {
		req[0] ^= 0x01
	}
	r.readBytes += int64(n)
	if err == nil && r.failAfter >= 0 && r.readBytes >= r.failAfter {
		if r.shortCut {
			return n, io.EOF
		}
		return n, r.failErr
	}
	return n, err
}

func TestTextPreviewCapZeroByteAndMidStreamInterruption(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookie := seedUserSession(d, "txtprev-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	upload := func(name string, payload []byte) string {
		t.Helper()
		buf, ct := multipartBody(t, "", name, payload)
		rec := callDrive("POST", "/api/v1/files", cookie, buf, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	mkLink := func(fid string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/links", cookie, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, fid)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("link %s: %d %s", fid, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("token")
	}

	// 1. Oversized text file (600 KiB > 512 KiB preview cap), small CSV, and 0-byte Markdown file.
	bigPayload := bytes.Repeat([]byte("line-0123456789abcdef\n"), 28000) // 616,000 B > 524,288 B
	bigID := upload("large.log", bigPayload)
	bigTok := mkLink(bigID)

	smallPayload := []byte("colA,colB\n1,hello\n2,world\n")
	smallID := upload("data.csv", smallPayload)
	smallTok := mkLink(smallID)

	emptyID := upload("empty.md", []byte{})
	emptyTok := mkLink(emptyID)

	origHook := afterFileStreamOpen
	t.Cleanup(func() { afterFileStreamOpen = origHook })

	rangeHdr := map[string]string{"Range": "bytes=0-524287"}

	// Normal preview length cap (Range and non-Range) must read ONLY 524,288 bytes (never full 616,000 B) and set X-Preview-Truncated=1.
	for _, tc := range []struct {
		label, path, ck string
		hdr             map[string]string
		wantCode        int
	}{
		{"in-site ranged cap", "/api/v1/files/" + bigID + "/preview", cookie, rangeHdr, 206},
		{"public ranged cap", "/api/v1/public/" + bigTok + "/preview", "", rangeHdr, 206},
		{"public uncapped-req bounded", "/api/v1/public/" + bigTok + "/preview", "", nil, 200},
	} {
		var counter *countingStreamBlobReader
		afterFileStreamOpen = func(fid string, src blobReader) blobReader {
			if fid == bigID {
				counter = &countingStreamBlobReader{blobReader: src, failAfter: -1}
				return counter
			}
			return src
		}
		rec := callDrive("GET", tc.path, tc.ck, nil, tc.hdr)
		afterFileStreamOpen = nil
		if rec.Code != tc.wantCode {
			t.Fatalf("%s expected %d, got %d %s", tc.label, tc.wantCode, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("X-Preview-Truncated") != "1" || rec.Header().Get("X-Preview-Total-Bytes") != strconv.Itoa(len(bigPayload)) {
			t.Fatalf("%s unexpected truncation headers: trunc=%q total=%q", tc.label, rec.Header().Get("X-Preview-Truncated"), rec.Header().Get("X-Preview-Total-Bytes"))
		}
		if rec.Body.Len() != 524288 || !bytes.Equal(rec.Body.Bytes(), bigPayload[:524288]) {
			t.Fatalf("%s body mismatch: len=%d", tc.label, rec.Body.Len())
		}
		if counter == nil || counter.readBytes != 524288 {
			t.Fatalf("%s must read exactly 524288 bytes without reading full file, got %+v", tc.label, counter)
		}
	}

	// Mid-stream I/O error and short read inside preview window return 503 preview_read_interrupted (NEVER 200/206 partial text).
	for _, tc := range []struct {
		label, fid, path, ck string
		hdr                  map[string]string
		failAfter            int64
		shortCut             bool
	}{
		{"in-site big EIO mid-window", bigID, "/api/v1/files/" + bigID + "/preview", cookie, rangeHdr, 4096, false},
		{"public big short-read mid-window", bigID, "/api/v1/public/" + bigTok + "/preview", "", rangeHdr, 8192, true},
		{"public big no-range EIO", bigID, "/api/v1/public/" + bigTok + "/preview", "", nil, 1024, false},
		{"public small short-read", smallID, "/api/v1/public/" + smallTok + "/preview", "", rangeHdr, 10, true},
	} {
		afterFileStreamOpen = func(fid string, src blobReader) blobReader {
			if fid == tc.fid {
				return &countingStreamBlobReader{blobReader: src, failAfter: tc.failAfter, failErr: errors.New("injected read error"), shortCut: tc.shortCut}
			}
			return src
		}
		rec := callDrive("GET", tc.path, tc.ck, nil, tc.hdr)
		afterFileStreamOpen = nil
		if rec.Code != 503 || decodeJSON(t, rec).s("code") != "preview_read_interrupted" {
			t.Fatalf("%s expected 503 preview_read_interrupted, got %d %s", tc.label, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("X-Preview-Truncated") != "" {
			t.Fatalf("%s failed preview must not emit X-Preview-Truncated, got %q", tc.label, rec.Header().Get("X-Preview-Truncated"))
		}
	}

	// Complete small CSV preview: normal 206 with X-Preview-Truncated=0; HEAD reads 0 bytes; flipped byte triggers 503 corrupt.
	{
		var headCounter *countingStreamBlobReader
		afterFileStreamOpen = func(fid string, src blobReader) blobReader {
			if fid == smallID {
				headCounter = &countingStreamBlobReader{blobReader: src, failAfter: -1}
				return headCounter
			}
			return src
		}
		hRec := callDrive("HEAD", "/api/v1/public/"+smallTok+"/preview", "", nil, rangeHdr)
		afterFileStreamOpen = nil
		if hRec.Code != 206 || hRec.Header().Get("X-Preview-Truncated") != "0" || hRec.Body.Len() != 0 {
			t.Fatalf("public small HEAD expected 206 trunc=0, got %d trunc=%q len=%d", hRec.Code, hRec.Header().Get("X-Preview-Truncated"), hRec.Body.Len())
		}
		if headCounter == nil || headCounter.readBytes != 0 {
			t.Fatalf("HEAD preview must read 0 bytes, got %+v", headCounter)
		}

		gRec := callDrive("GET", "/api/v1/public/"+smallTok+"/preview", "", nil, rangeHdr)
		if gRec.Code != 206 || gRec.Header().Get("X-Preview-Truncated") != "0" || !bytes.Equal(gRec.Body.Bytes(), smallPayload) {
			t.Fatalf("public small GET expected 206 trunc=0 full payload, got %d trunc=%q", gRec.Code, gRec.Header().Get("X-Preview-Truncated"))
		}

		afterFileStreamOpen = func(fid string, src blobReader) blobReader {
			if fid == smallID {
				return &countingStreamBlobReader{blobReader: src, failAfter: -1, flipByte: true}
			}
			return src
		}
		cRec := callDrive("GET", "/api/v1/public/"+smallTok+"/preview", "", nil, rangeHdr)
		afterFileStreamOpen = nil
		if cRec.Code != 503 || decodeJSON(t, cRec).s("code") != "corrupt" {
			t.Fatalf("corrupt small text preview expected 503 corrupt, got %d %s", cRec.Code, cRec.Body.String())
		}
	}

	// 0-byte Markdown preview & download with Range: bytes=0-524287 both return 200 CL=0
	// (matching Go net/http.ServeContent and TestSingleFileDownloadShortReadRangeZeroByteAndIntegrity),
	// whereas a non-zero file with an out-of-bounds Range on /download returns 416.
	for _, tc := range []struct{ label, path, ck string }{
		{"in-site empty md preview", "/api/v1/files/" + emptyID + "/preview", cookie},
		{"public empty md preview", "/api/v1/public/" + emptyTok + "/preview", ""},
	} {
		rec := callDrive("GET", tc.path, tc.ck, nil, rangeHdr)
		if rec.Code != 200 || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != "0" || rec.Header().Get("X-Preview-Truncated") != "0" || rec.Header().Get("X-Preview-Total-Bytes") != "0" {
			t.Fatalf("%s expected 200 empty trunc=0, got %d cl=%q len=%d trunc=%q", tc.label, rec.Code, rec.Header().Get("Content-Length"), rec.Body.Len(), rec.Header().Get("X-Preview-Truncated"))
		}
	}
	for _, tc := range []struct{ label, path, ck string }{
		{"in-site empty md download ranged", "/api/v1/files/" + emptyID + "/download", cookie},
		{"public empty md download ranged", "/api/v1/public/" + emptyTok + "/download", ""},
	} {
		dlZero := callDrive("GET", tc.path, tc.ck, nil, rangeHdr)
		if dlZero.Code != 200 || dlZero.Body.Len() != 0 || dlZero.Header().Get("Content-Length") != "0" {
			t.Fatalf("%s expected 200 CL=0, got %d cl=%q len=%d", tc.label, dlZero.Code, dlZero.Header().Get("Content-Length"), dlZero.Body.Len())
		}
	}
	if dl416 := callDrive("GET", "/api/v1/public/"+smallTok+"/download", "", nil, map[string]string{"Range": "bytes=999-1000"}); dl416.Code != 416 {
		t.Fatalf("non-zero /download with out-of-bounds Range expected 416, got %d", dl416.Code)
	}
}

// POOL-13.2: move persisted deadlines instead of sleeping. Separate PostgreSQL
// connections simulate worker restarts and overlapping claims, not process kills.
func TestRemoteStagingNetworkRecovery(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const pid, obj, owner = "net-pool", "net-blob", "net-owner"
	seedUserSession(d, owner, "user", 64<<20)
	prevProfiles, prevExec := profiles, remoteExec
	t.Cleanup(func() { profiles, remoteExec = prevProfiles, prevExec })
	p := profile{Driver: "s3", URL: "https://127.0.0.1:8495/synthetic", Region: "test", Approved: true}
	profiles = map[string]profile{"net": p}
	d.addPool(pid, "Synthetic", 1<<20, 1)
	d.rows("update pools set driver='s3',profile='net',endpoint_id=$1 where id=$2", p.identity(), pid)
	marker := d.one("select marker from pools where id=$1", pid).s("marker")
	data := []byte("durable staged payload")
	size := int64(len(data))
	d.rows("insert into blobs values($1,$2,$3,$4)", obj, pid, size, digest(string(data)))
	d.rows("insert into files(id,owner,name,kind,author) values('net-file',$1,'net.bin','file',$1)", owner)
	d.rows("insert into versions(id,file,blob,author) values('net-version','net-file',$1,$2)", obj, owner)
	path := pid + "/" + obj
	f, err := bulk.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	state := func() M {
		return d.one("select * from transfers where pool=$1 and object=$2", pid, obj)
	}
	key := state().s("remote_name")
	offline, lostReply := true, true
	var curlOutput string
	var curlExit int
	var stored []byte
	var writes, calls, fetchCalls int
	remoteExec = func(got profile, op, name string, src *os.File, dst io.Writer) (string, int) {
		calls++
		if got != p {
			t.Fatal("transfer changed destination")
		}
		if op == "GET" && name == "drive-"+pid {
			_, _ = io.WriteString(dst, marker)
			return "200", 0
		}
		if op == "GET" && name == "fetch-key" {
			fetchCalls++
			return "000\nRecv failure: Connection reset by peer", 56
		}
		if name != key {
			t.Fatalf("unexpected object for %s", op)
		}
		if offline {
			return "000", 7
		}
		if curlOutput != "" {
			return curlOutput, curlExit
		}
		if op == "GET" {
			if stored == nil {
				return "404", 22
			}
			_, _ = dst.Write(stored)
			return "200", 0
		}
		if op != "PUT" {
			t.Fatalf("unexpected operation %s", op)
		}
		writes++
		var err error
		stored, err = io.ReadAll(src)
		if err != nil {
			t.Fatal(err)
		}
		if lostReply {
			lostReply = false
			return "000", 28
		}
		return "201", 0
	}
	check := func(staging int64) {
		t.Helper()
		_, sum, _ := d.snapshotPools()
		if sum.n("remoteStagingUsed") != staging || d.user(owner).n("used") != size ||
			d.one("select count(*) n from versions where file='net-file'").n("n") != 1 ||
			d.one("select pool from blobs where id=$1", obj).s("pool") != pid {
			t.Fatal("staging, billing, version count or ownership changed unexpectedly")
		}
		if staging != 0 {
			r := d.open(M{"pool": pid, "blob": obj})
			got, err := io.ReadAll(r)
			r.Close()
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal("pending file unreadable")
			}
		}
	}
	tick := func() {
		t.Helper()
		w := connect()
		defer w.close()
		w.rows("begin")
		release := w.push()
		w.rows("commit")
		if release != nil {
			release()
		}
	}
	advance := func(seconds int64) {
		d.rows("update transfers set retry_at=retry_at-make_interval(secs=>$3::int),updated=updated-make_interval(secs=>$3::int) where pool=$1 and object=$2", pid, obj, seconds)
	}
	// The simulated clock advances 30 minutes. Use each actual jittered
	// deadline, and verify that early ticks do not contact the endpoint.
	var elapsed, attempts int64
	for elapsed < 1800 {
		tick()
		attempts++
		s := state()
		if s.s("status") != "queued" || s.n("attempts") != attempts {
			t.Fatalf("network interruption stopped at attempt %d", attempts)
		}
		delay := d.one("select ceil(extract(epoch from retry_at-now()))::bigint n from transfers where pool=$1 and object=$2", pid, obj).n("n")
		if delay <= 0 || delay > min(attempts, int64(3))*30+20 {
			t.Fatalf("unexpected retry delay %d", delay)
		}
		before := calls
		tick()
		check(size)
		if calls != before {
			t.Fatal("early retry or remote read while staged")
		}
		step := min(delay, 1800-elapsed)
		advance(step)
		elapsed += step
	}
	if attempts <= 3 || writes != 0 {
		t.Fatal("outage did not exercise extended backoff")
	}
	offline = false
	// Only the curl process is stubbed. Exercise the real credential guard,
	// HTTP classification and persisted retries after the old attempt limit.
	for _, fault := range []struct {
		output string
		exit   int
	}{
		{"429\nThe requested URL returned error: 429", 22},
		{"000\nEmpty reply from server", 52},
		{"000\nRecv failure: Connection reset by peer", 56},
		{"000\nOpenSSL SSL_connect: Connection reset by peer in connection to synthetic:443", 35},
		{"500", 22}, {"502", 22}, {"503", 22}, {"504", 22}, {"522", 22}, {"524", 22},
	} {
		advance(110)
		firstFailure := state().s("updated")
		curlOutput, curlExit = fault.output, fault.exit
		tick()
		attempts++
		s := state()
		if s.s("status") != "queued" || s.n("attempts") != attempts || s.s("updated") != firstFailure ||
			s.s("remote_name") != key || writes != 0 || d.one("select from remote_health where endpoint=$1 and halted", p.identity()) != nil {
			t.Fatalf("mixed interruption changed queue, ownership or alert at attempt %d", attempts)
		}
		before := calls
		tick()
		check(size)
		if calls != before {
			t.Fatal("mixed interruption bypassed backoff")
		}
	}
	advance(110)
	// A permanent HTTP failure must still stop. Roll back this branch only.
	curlOutput, curlExit = "501", 22
	d.rows("begin")
	if d.push() != nil || state().s("status") != "failed" {
		t.Fatal("permanent HTTP error did not stop")
	}
	advance(110)
	after501 := calls
	if d.push() != nil || calls != after501 || state().n("attempts") != attempts+1 || state().s("status") != "failed" {
		t.Fatal("scheduler reclaimed a permanent failure after its deadline")
	}
	d.rows("rollback")
	curlOutput, curlExit = "", 0

	// A GET of another object on the same endpoint fails once. The original
	// staged object must still be claimable by the next worker.
	d.rows("insert into blobs values('fetch-blob',$1,$2,$3)", pid, size, digest(string(data)))
	d.rows("update transfers set status='done',remote_name='fetch-key' where pool=$1 and object='fetch-blob'", pid)
	pr, caught := catchProblem(func() { d.fetch(pid, "fetch-blob") })
	if !caught || pr.status != 503 || pr.code != "remote" || fetchCalls != 1 || d.one("select from remote_health where endpoint=$1 and halted", p.identity()) != nil {
		t.Fatal("fetch reset retried, masked the error or halted the shared endpoint")
	}
	tick() // remote stored the object but the PUT response timed out
	if writes != 1 || state().s("status") != "queued" {
		t.Fatal("lost response was not retained for verification")
	}
	check(size)
	advance(110)

	// A paused pool must remain untouched. Age the same row to verify the
	// separate continuous-failure alert without a real 24-hour wait.
	d.rows("update pools set status='readonly' where id=$1", pid)
	before := calls
	tick()
	if calls != before {
		t.Fatal("worker ignored readonly pool")
	}
	d.rows("update pools set status='active' where id=$1", pid)
	d.rows("begin")
	advance(24 * 3600)
	_, sum, _ := d.snapshotPools()
	d.rows("rollback")
	if !sum.b("remoteTransferFailed24hAlert") {
		t.Fatal("continuous network failures lost the 24h alert")
	}

	// A mismatched readback must never release the staged bytes. Roll back
	// this isolated fault so the real pending row keeps its original state.
	stored[0] ^= 1
	d.rows("begin")
	release := d.push()
	failed := state().s("status") == "failed"
	d.rows("rollback")
	stored[0] ^= 1
	if release != nil || !failed {
		t.Fatal("corrupt readback accepted or retried indefinitely")
	}
	check(size)

	// Simulate disconnection after verification but before COMMIT. Another
	// worker must skip the locked row, then reconcile it after rollback.
	func() {
		w := connect()
		defer w.close()
		w.rows("begin")
		if w.push() == nil {
			t.Fatal("worker did not verify existing remote object")
		}
		before := calls
		tick()
		if calls != before {
			t.Fatal("second worker claimed locked transfer")
		}
		check(size)
		w.rows("rollback")
	}()
	check(size)
	tick()
	tick()
	if state().s("status") != "done" || writes != 1 || !bytes.Equal(stored, data) {
		t.Fatal("recovery duplicated or lost the object")
	}
	if _, err := bulk.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("verified staging not released: %v", err)
	}
	check(0)
	_, sum, _ = d.snapshotPools()
	if sum.b("remoteTransferFailed24hAlert") {
		t.Fatal("alert survived verified completion")
	}
}

func TestStagingCredentialAndTLSStops(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	prev := remoteExec
	t.Cleanup(func() { remoteExec = prev })
	for i, fault := range []struct {
		output string
		exit   int
	}{
		{"000", 35},
		{"000\nOpenSSL SSL_connect: SSL_ERROR_SYSCALL", 35},
		{"000\nTLS alert handshake failure", 35},
		{"000\nSSL certificate problem", 60},
		{"000\nOpenSSL SSL_read: TLS alert certificate required", 56},
		{"401\nRecv failure: Connection reset by peer", 56},
		{"403", 22},
		{"503", 90},
	} {
		p := profile{Driver: "s3", URL: fmt.Sprintf("https://127.0.0.1:8495/stop%d", i), Region: "test", Approved: true}
		calls := 0
		remoteExec = func(profile, string, string, *os.File, io.Writer) (string, int) {
			calls++
			return fault.output, fault.exit
		}
		for range 2 {
			pr, caught := catchProblem(func() { p.stagingRequest("GET", "synthetic", nil, io.Discard) })
			if !caught || pr.code != "authorization_required" || calls != 1 {
				t.Fatalf("guard case %d failed to halt or contacted a halted endpoint", i)
			}
		}
		if !d.one("select halted from remote_health where endpoint=$1", p.identity()).b("halted") {
			t.Fatalf("guard case %d did not persist the pause", i)
		}
	}
}
