// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCrossOwnerAsyncCopyQuotaReservationAndLifecycle(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	if d.one("select v from storage_revision where v=24") == nil {
		t.Fatal("expected storage_revision=24 for copy_001.sql")
	}

	superCookie := seedUserSession(d, "co-sup", "superadmin", 64<<20)
	cookieA := seedUserSession(d, "co-a", "user", 64<<20)
	cookieB := seedUserSession(d, "co-b", "user", 1000)
	cookieC := seedUserSession(d, "co-c", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name string, payload []byte) M {
		body, ct := multipartBody(t, parentID, name, payload)
		rec := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	getSpace := func(cookie string) M {
		rec := callDrive("GET", "/api/v1/space", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /space: %d %s", rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	getChanges := func(cookie, after string) M {
		path := "/api/v1/changes"
		if after != "" {
			path += "?after=" + after
		}
		rec := callDrive("GET", path, cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	parseCursor := func(raw string) int64 {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			t.Fatalf("invalid changes cursor %q: %v", raw, err)
		}
		return v
	}
	runCopyTick := func() bool {
		wd := connect()
		defer wd.close()
		return wd.runCopyJob()
	}

	// Seed shared folders in both directions:
	// - TeamB owned by co-b, shared with co-a (write)
	// - ShareFromA owned by co-a, shared with co-b (read)
	teamB := mkdir(cookieB, "", "TeamB")
	d.rows("insert into shares(id,file,uid,permission) values('sh-co-b2a',$1,'co-a','write')", teamB)

	shareFromA := mkdir(cookieA, "", "ShareFromA")
	d.rows("insert into shares(id,file,uid,permission) values('sh-co-a2b',$1,'co-b','read')", shareFromA)

	own1Payload := bytes.Repeat([]byte("A"), 300)
	own2Payload := bytes.Repeat([]byte("B"), 400)
	own3Payload := bytes.Repeat([]byte("C"), 400)
	nestedPayload := bytes.Repeat([]byte("N"), 200)
	sharedPayload := bytes.Repeat([]byte("S"), 300)

	own1 := upload(cookieA, "", "own1.txt", own1Payload)
	own2 := upload(cookieA, "", "own2.txt", own2Payload)
	own3 := upload(cookieA, "", "own3.txt", own3Payload)
	subA := mkdir(cookieA, "", "SubA")
	_ = upload(cookieA, subA, "nested.txt", nestedPayload)
	sharedA1 := upload(cookieA, shareFromA, "shared_a1.txt", sharedPayload)

	// 1. Whole-batch 507 preflight: 300 + 400 + 400 = 1100 B > co-b quota 1000 B -> reject 507 with zero reservation and zero jobs.
	overBody := fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q,%q,%q]}`, teamB, own1.s("id"), own2.s("id"), own3.s("id"))
	overRec := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(overBody), jsonHdr)
	if overRec.Code != 507 || decodeJSON(t, overRec).s("code") != "quota" {
		t.Fatalf("whole-batch cross-owner over-quota expected 507 quota, got %d %s", overRec.Code, overRec.Body.String())
	}
	if strings.Contains(overRec.Body.String(), "1000") {
		t.Fatalf("cross-owner 507 message must not leak owner quota figures: %s", overRec.Body.String())
	}
	if cnt := d.one("select count(*) n from jobs where kind='copy'").n("n"); cnt != 0 {
		t.Fatalf("507 preflight must not create copy jobs, got %d", cnt)
	}
	spB := getSpace(cookieB)
	if spB.n("used") != 0 || spB.n("reserved") != 0 || spB.n("copyReserved") != 0 || spB.n("available") != 1000 {
		t.Fatalf("unexpected co-b space after 507 preflight: %v", spB)
	}

	// 2. Concurrent admission under tight destination quota (1000 B): two simultaneous 700 B batches -> exactly 1 admitted, 1 rejected 507.
	batch700 := fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q,%q]}`, teamB, own1.s("id"), own2.s("id"))
	start := make(chan struct{})
	resCh := make(chan *httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			resCh <- callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(batch700), jsonHdr)
		}()
	}
	close(start)
	wg.Wait()
	close(resCh)

	var okCnt, quotaCnt int
	var firstJobID string
	for rec := range resCh {
		body := decodeJSON(t, rec)
		switch rec.Code {
		case 200:
			okCnt++
			cjs, ok := body["copyJobs"].([]any)
			if !ok || len(cjs) != 1 {
				t.Fatalf("admitted cross-owner batch expected 1 copyJob, got %v", body)
			}
			cj := M(cjs[0].(map[string]any))
			firstJobID = cj.s("id")
			if cj.n("reservedBytes") != 700 || cj.n("totalItems") != 2 {
				t.Fatalf("unexpected admitted copyJob payload: %v", cj)
			}
		case 507:
			if body.s("code") != "quota" {
				t.Fatalf("expected 507 quota on concurrent overflow, got %v", body)
			}
			quotaCnt++
		default:
			t.Fatalf("unexpected concurrent copy status %d: %v", rec.Code, body)
		}
	}
	if okCnt != 1 || quotaCnt != 1 || firstJobID == "" {
		t.Fatalf("concurrent 2x700B into 1000B quota expected 1x200 + 1x507, got ok=%d quota=%d job=%q", okCnt, quotaCnt, firstJobID)
	}

	// Verify destination owner reservation visible in GET /space, source owner untouched, and destination folder shows copying state.
	spB = getSpace(cookieB)
	if spB.n("used") != 0 || spB.n("reserved") != 700 || spB.n("uploadReserved") != 0 || spB.n("copyReserved") != 700 || spB.n("available") != 300 {
		t.Fatalf("co-b space expected used=0 reserved=700 copyReserved=700 available=300, got %v", spB)
	}
	if spA := getSpace(cookieA); spA.n("reserved") != 0 || spA.n("copyReserved") != 0 {
		t.Fatalf("source actor co-a must not have destination reservation charged: %v", spA)
	}
	for _, viewer := range []string{cookieA, cookieB} {
		listRec := callDrive("GET", "/api/v1/files?parentId="+teamB, viewer, nil, nil)
		if listRec.Code != 200 {
			t.Fatalf("GET /files TeamB: %d %s", listRec.Code, listRec.Body.String())
		}
		cjList, ok := decodeJSON(t, listRec)["copyJobs"].([]any)
		if !ok || len(cjList) != 1 {
			t.Fatalf("expected 1 active copyJob banner in TeamB listing, got %s", listRec.Body.String())
		}
		cj0 := M(cjList[0].(map[string]any))
		if cj0.s("id") != firstJobID || cj0.n("reservedBytes") != 700 || cj0.n("remainingItems") != 2 || !cj0.b("canCancel") {
			t.Fatalf("unexpected folder copyJob summary: %v", cj0)
		}
	}

	// Competing upload into co-b quota (350 B > remaining 300 B available) must be blocked with 507 quota!
	upBody, upCT := multipartBody(t, teamB, "compete.bin", bytes.Repeat([]byte("X"), 350))
	if compRec := callDrive("POST", "/api/v1/files", cookieA, upBody, map[string]string{"Content-Type": upCT}); compRec.Code != 507 || decodeJSON(t, compRec).s("code") != "quota" {
		t.Fatalf("competing upload against active copy reservation expected 507 quota, got %d %s", compRec.Code, compRec.Body.String())
	}

	// 3. Per-item settlement, duplicate execution idempotency (no double-billing), and GLB-16 / FILE-04.2 physical isolation.
	if more := runCopyTick(); !more {
		t.Fatal("expected more copy work after 1st of 2 items")
	}
	spB = getSpace(cookieB)
	if spB.n("used") != 300 || spB.n("reserved") != 400 || spB.n("copyReserved") != 400 || spB.n("available") != 300 {
		t.Fatalf("after 1st item settled expected used=300 reserved=400 available=300, got %v", spB)
	}

	curABeforeDone := getChanges(cookieA, "").s("latest")
	curBBeforeDone := getChanges(cookieB, "").s("latest")
	if more := runCopyTick(); more {
		t.Fatal("expected no remaining copy work after 2nd item finalized job")
	}
	doneChangesA := getChanges(cookieA, curABeforeDone)
	doneChangesB := getChanges(cookieB, curBBeforeDone)
	if parseCursor(doneChangesA.s("latest")) <= parseCursor(curABeforeDone) || parseCursor(doneChangesB.s("latest")) <= parseCursor(curBBeforeDone) {
		t.Fatalf("FILE-13 copy completion must advance reconnect /changes cursor for both sharee and owner (a:%s->%s b:%s->%s)",
			curABeforeDone, doneChangesA.s("latest"), curBBeforeDone, doneChangesB.s("latest"))
	}
	spB = getSpace(cookieB)
	if spB.n("used") != 700 || spB.n("reserved") != 0 || spB.n("copyReserved") != 0 || spB.n("available") != 300 {
		t.Fatalf("after 2nd item settled expected used=700 reserved=0 available=300, got %v", spB)
	}
	if st := d.one("select status,done from jobs where id=$1", firstJobID); st.s("status") != "done" || st.n("done") != 2 {
		t.Fatalf("expected job done with done=2, got %v", st)
	}
	// Duplicate execution must be a no-op with zero double-billing and zero duplicate files.
	if runCopyTick() {
		t.Fatal("duplicate runCopyTick after completion should return false")
	}
	if spB2 := getSpace(cookieB); spB2.n("used") != 700 || spB2.n("reserved") != 0 {
		t.Fatalf("duplicate runCopyTick must not double-bill: %v", spB2)
	}
	if listAfter := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+teamB, cookieB, nil, nil)); listAfter.has("copyJobs") {
		t.Fatalf("completed copyJob should disappear from folder copyJobs banner: %v", listAfter["copyJobs"])
	}

	// GLB-16 & FILE-04.2: copied own1.txt has a distinct blob ID; overwriting source leaves copy bytes & SHA-256 unchanged!
	srcOwn1Row := d.one("select blob,hash from tree where id=$1", own1.s("id"))
	dstOwn1Row := d.one("select id,blob,hash from tree where owner='co-b' and parent=$1 and name='own1.txt' and not trashed", teamB)
	if dstOwn1Row == nil || dstOwn1Row.s("blob") == "" || dstOwn1Row.s("blob") == srcOwn1Row.s("blob") {
		t.Fatalf("GLB-16 violation: cross-owner copy must create distinct blob ID (src=%v dst=%v)", srcOwn1Row, dstOwn1Row)
	}
	wantOwn1Hash := fmt.Sprintf("%x", sha256.Sum256(own1Payload))
	// Overwrite co-a's own1.txt with mutated payload.
	mutBody, mutCT := multipartBody(t, "", "own1.txt", []byte("MUTATED-SOURCE-PAYLOAD-AFTER-COPY"))
	if mutRec := callDrive("POST", "/api/v1/files?conflict=overwrite", cookieA, mutBody, map[string]string{"Content-Type": mutCT}); mutRec.Code != 200 {
		t.Fatalf("overwrite source own1.txt: %d %s", mutRec.Code, mutRec.Body.String())
	}
	dlCopy := callDrive("GET", "/api/v1/files/"+dstOwn1Row.s("id")+"/download", cookieB, nil, nil)
	if dlCopy.Code != 200 || !bytes.Equal(dlCopy.Body.Bytes(), own1Payload) || fmt.Sprintf("%x", sha256.Sum256(dlCopy.Body.Bytes())) != wantOwn1Hash {
		t.Fatalf("FILE-04.2 violation: copy content/hash changed after modifying source (code=%d len=%d)", dlCopy.Code, dlCopy.Body.Len())
	}

	// Reverse direction: sharee co-b copies co-a's read-only shared file (300 B) into co-b root via POST /files/{id}/copy -> 202 async + distinct blob!
	revRec := callDrive("POST", "/api/v1/files/"+sharedA1.s("id")+"/copy", cookieB, strings.NewReader(`{"parentId":"","conflict":"rename"}`), jsonHdr)
	if revRec.Code != 202 {
		t.Fatalf("reverse cross-owner single copy expected 202, got %d %s", revRec.Code, revRec.Body.String())
	}
	revObj := decodeJSON(t, revRec)
	if !revObj.b("async") || revObj.s("status") != "copying" || revObj.n("reservedBytes") != 300 {
		t.Fatalf("unexpected reverse copy 202 payload: %v", revObj)
	}
	if spB = getSpace(cookieB); spB.n("used") != 700 || spB.n("reserved") != 300 || spB.n("available") != 0 {
		t.Fatalf("expected co-b quota 700 used + 300 reserved = 1000, got %v", spB)
	}
	_ = runCopyTick()
	if spB = getSpace(cookieB); spB.n("used") != 1000 || spB.n("reserved") != 0 || spB.n("available") != 0 {
		t.Fatalf("expected co-b quota 1000 used + 0 reserved after reverse copy, got %v", spB)
	}
	srcSharedBlob := d.one("select blob from tree where id=$1", sharedA1.s("id")).s("blob")
	dstSharedRow := d.one("select id,blob from tree where owner='co-b' and parent is null and name='shared_a1.txt' and not trashed")
	if dstSharedRow == nil || dstSharedRow.s("blob") == "" || dstSharedRow.s("blob") == srcSharedBlob {
		t.Fatalf("reverse cross-owner copy must not reuse owner blob (src=%q dst=%v)", srcSharedBlob, dstSharedRow)
	}

	// 4. Partial batch failure mid-write: succeeded items stay committed, temp file cleaned up, unused reservation released, A1 /admin/jobs visible, and retry re-checks quota without double-billing!
	d.rows("update users set quota=2000 where id='co-b'") // used=1000, available=1000
	partBody := fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q,%q]}`, teamB, subA, own3.s("id"))
	partRec := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(partBody), jsonHdr)
	if partRec.Code != 200 {
		t.Fatalf("queue partial-failure test batch: %d %s", partRec.Code, partRec.Body.String())
	}
	partJobs := decodeJSON(t, partRec)["copyJobs"].([]any)
	partJobID := M(partJobs[0].(map[string]any)).s("id")
	if spB = getSpace(cookieB); spB.n("reserved") != 600 || spB.n("available") != 400 {
		t.Fatalf("expected 600 B reserved (200 nested + 400 own3), got %v", spB)
	}

	var capturedTmp string
	copyItemWriteHook = func(item M, tmpRel string) {
		if item.s("src_id") == own3.s("id") {
			capturedTmp = tmpRel
			fail(500, "storage", "synthetic mid-copy write failure")
		}
	}
	defer func() { copyItemWriteHook = nil }()

	// Process all 3 planned items: SubA (folder) -> nested.txt (200 B) -> own3.txt (400 B fails mid-write).
	for i := 0; i < 4; i++ {
		if !runCopyTick() {
			break
		}
	}
	copyItemWriteHook = nil

	if capturedTmp == "" {
		t.Fatal("expected copyItemWriteHook to capture temp file for own3.txt")
	}
	if _, err := bulk.Lstat(capturedTmp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed copy item temp file %q must be cleaned up, lstat err=%v", capturedTmp, err)
	}
	// SubA + nested.txt succeeded and MUST remain committed; own3.txt failed and released its 400 B reservation!
	if d.one("select id from tree where owner='co-b' and name='nested.txt' and not trashed") == nil {
		t.Fatal("partial failure must not roll back already-succeeded nested.txt")
	}
	spB = getSpace(cookieB)
	if spB.n("used") != 1200 || spB.n("reserved") != 0 || spB.n("copyReserved") != 0 || spB.n("available") != 800 {
		t.Fatalf("after partial failure expected used=1200 reserved=0 available=800, got %v", spB)
	}

	// Verify A1 GET /admin/jobs exposes failed cross-owner copy job cleanly.
	jobsRec := callDrive("GET", "/api/v1/admin/jobs", superCookie, nil, nil)
	if jobsRec.Code != 200 {
		t.Fatalf("GET /admin/jobs: %d %s", jobsRec.Code, jobsRec.Body.String())
	}
	var foundJob M
	for _, raw := range decodeJSON(t, jobsRec)["items"].([]any) {
		jm := M(raw.(map[string]any))
		if jm.s("id") == partJobID {
			foundJob = jm
			break
		}
	}
	if foundJob == nil || foundJob.s("kind") != "copy" || foundJob.s("status") != "failed" ||
		foundJob.n("doneItems") != 2 || foundJob.n("failedItems") != 1 || foundJob.n("reservedBytes") != 0 || !foundJob.b("canRetry") {
		t.Fatalf("unexpected A1 /admin/jobs entry for failed copy job: %v", foundJob)
	}

	// Retry under tightened quota (1300 < 1200 + 400) must reject 507 quota without reserving or changing status.
	d.rows("update users set quota=1300 where id='co-b'")
	if rLow := callDrive("POST", "/api/v1/admin/jobs/"+partJobID+"/retry", superCookie, strings.NewReader(`{}`), jsonHdr); rLow.Code != 507 || decodeJSON(t, rLow).s("code") != "quota" {
		t.Fatalf("retry copy job over quota expected 507 quota, got %d %s", rLow.Code, rLow.Body.String())
	}
	if d.copyReservedQuota("co-b") != 0 {
		t.Fatalf("rejected retry must hold 0 reserved, got %d", d.copyReservedQuota("co-b"))
	}

	// Restore quota to 2000 and retry: only re-reserves 400 B for failed own3.txt, never re-runs or double-bills nested.txt!
	d.rows("update users set quota=2000 where id='co-b'")
	retRec := callDrive("POST", "/api/v1/admin/jobs/"+partJobID+"/retry", superCookie, strings.NewReader(`{}`), jsonHdr)
	if retRec.Code != 200 {
		t.Fatalf("retry failed copy job: %d %s", retRec.Code, retRec.Body.String())
	}
	retJob := decodeJSON(t, retRec)
	if retJob.s("status") != "queued" || retJob.n("reservedBytes") != 400 || retJob.n("remaining") != 1 {
		t.Fatalf("retry expected status=queued reservedBytes=400 remaining=1, got %v", retJob)
	}
	_ = runCopyTick()
	spB = getSpace(cookieB)
	if spB.n("used") != 1600 || spB.n("reserved") != 0 || spB.n("available") != 400 {
		t.Fatalf("after retry completion expected used=1600 (no double-bill) reserved=0, got %v", spB)
	}
	if nestedCnt := d.one("select count(*) n from tree where owner='co-b' and name='nested.txt' and not trashed").n("n"); nestedCnt != 1 {
		t.Fatalf("retry must not duplicate already-completed nested.txt, got count=%d", nestedCnt)
	}

	// 5. Mid-flight cancellation preserves already-copied items and immediately releases remaining reservation; unrelated user cannot cancel.
	d.rows("update users set quota=3000 where id='co-b'") // used=1600, available=1400
	canBody := fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q,%q]}`, teamB, own2.s("id"), own3.s("id"))
	canAdmit := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(canBody), jsonHdr)
	if canAdmit.Code != 200 {
		t.Fatalf("queue cancel-test batch: %d %s", canAdmit.Code, canAdmit.Body.String())
	}
	canJobID := M(decodeJSON(t, canAdmit)["copyJobs"].([]any)[0].(map[string]any)).s("id")
	if d.copyReservedQuota("co-b") != 800 {
		t.Fatalf("expected 800 B reserved before cancel test tick, got %d", d.copyReservedQuota("co-b"))
	}
	// Complete item 1 (own2, 400 B), leaving item 2 (own3, 400 B) queued.
	if !runCopyTick() {
		t.Fatal("expected remaining item after 1st cancel-test tick")
	}
	if spB = getSpace(cookieB); spB.n("used") != 2000 || spB.n("reserved") != 400 {
		t.Fatalf("before cancel expected used=2000 reserved=400, got %v", spB)
	}
	// Unrelated third user co-c must receive 404.
	if unauthCan := callDrive("POST", "/api/v1/files/copy-jobs/"+canJobID+"/cancel", cookieC, strings.NewReader(`{}`), jsonHdr); unauthCan.Code != 404 {
		t.Fatalf("unrelated user cancel expected 404, got %d %s", unauthCan.Code, unauthCan.Body.String())
	}
	// Destination owner co-b cancels mid-flight: releases 400 B immediately while preserving item 1,
	// and advances FILE-13 /changes cursor for both owner and write sharee (without leaking to unrelated users
	// or polluting folder activity history).
	curABeforeCan := getChanges(cookieA, "").s("latest")
	curBBeforeCan := getChanges(cookieB, "").s("latest")
	curCBeforeCan := getChanges(cookieC, "").s("latest")
	canRec := callDrive("POST", "/api/v1/files/copy-jobs/"+canJobID+"/cancel", cookieB, strings.NewReader(`{}`), jsonHdr)
	if canRec.Code != 200 {
		t.Fatalf("owner cancel copy job: %d %s", canRec.Code, canRec.Body.String())
	}
	canObj := decodeJSON(t, canRec)
	if canObj.s("status") != "cancelled" || canObj.n("releasedBytes") != 400 || canObj.n("doneItems") != 1 {
		t.Fatalf("unexpected cancel response: %v", canObj)
	}
	canChangesA := getChanges(cookieA, curABeforeCan)
	canChangesB := getChanges(cookieB, curBBeforeCan)
	canChangesC := getChanges(cookieC, curCBeforeCan)
	if parseCursor(canChangesA.s("latest")) <= parseCursor(curABeforeCan) || len(canChangesA["items"].([]any)) == 0 {
		t.Fatalf("FILE-13 copy cancel must advance reconnect /changes cursor for sharee co-a (before=%s resp=%v)", curABeforeCan, canChangesA)
	}
	if parseCursor(canChangesB.s("latest")) <= parseCursor(curBBeforeCan) || len(canChangesB["items"].([]any)) == 0 {
		t.Fatalf("FILE-13 copy cancel must advance reconnect /changes cursor for owner co-b (before=%s resp=%v)", curBBeforeCan, canChangesB)
	}
	if parseCursor(canChangesC.s("latest")) != parseCursor(curCBeforeCan) || len(canChangesC["items"].([]any)) != 0 {
		t.Fatalf("FILE-13 copy cancel must not leak change cursor to unrelated user co-c (before=%s resp=%v)", curCBeforeCan, canChangesC)
	}
	actRec := callDrive("GET", "/api/v1/changes?fileId="+teamB, cookieB, nil, nil)
	if actRec.Code != 200 {
		t.Fatalf("GET folder activity /changes?fileId=teamB: %d %s", actRec.Code, actRec.Body.String())
	}
	for _, raw := range decodeJSON(t, actRec)["items"].([]any) {
		if M(raw.(map[string]any)).s("action") == "copy-job" {
			t.Fatalf("internal copy-job sync marker must not pollute folder activity drawer: %v", raw)
		}
	}
	if spB = getSpace(cookieB); spB.n("used") != 2000 || spB.n("reserved") != 0 || spB.n("copyReserved") != 0 || spB.n("available") != 1000 {
		t.Fatalf("after cancel expected used=2000 reserved=0 available=1000, got %v", spB)
	}
	if runCopyTick() {
		t.Fatal("cancelled job must not execute remaining items")
	}
	if spB = getSpace(cookieB); spB.n("used") != 2000 || spB.n("reserved") != 0 {
		t.Fatalf("post-cancel worker tick must leave used=2000 reserved=0, got %v", spB)
	}
}

func TestCrossOwnerCopyInFlightCancelNoGlobalLockAndCrashRecovery(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	t.Cleanup(clearObservedDefaultMount)

	savedChunkSize := copyChunkSize
	copyChunkSize = 1024
	defer func() {
		copyChunkSize = savedChunkSize
		copyChunkHook = nil
		copyItemWriteHook = nil
		copyBeforeCommitHook = nil
	}()

	superCookie := seedUserSession(d, "ci-sup", "superadmin", 64<<20)
	cookieA := seedUserSession(d, "ci-a", "user", 64<<20)
	cookieB := seedUserSession(d, "ci-b", "user", 6000)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name string, payload []byte) M {
		body, ct := multipartBody(t, parentID, name, payload)
		rec := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	getSpace := func(cookie string) M {
		rec := callDrive("GET", "/api/v1/space", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /space: %d %s", rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	runCopyTick := func() bool {
		wd := connect()
		defer wd.close()
		return wd.runCopyJob()
	}

	teamB := mkdir(cookieB, "", "TeamB")
	d.rows("insert into shares(id,file,uid,permission) values('sh-ci-b2a',$1,'ci-a','write')", teamB)

	bigPayload := bytes.Repeat([]byte("K"), 4096) // 4 chunks at copyChunkSize=1024
	bigHash := fmt.Sprintf("%x", sha256.Sum256(bigPayload))
	bigFile := upload(cookieA, "", "big4k.bin", bigPayload)
	f1 := upload(cookieA, "", "f1.txt", bytes.Repeat([]byte("1"), 300))
	f2 := upload(cookieA, "", "f2.txt", bytes.Repeat([]byte("2"), 400))

	// A. Mid-file cancel while disk copy is in progress + unrelated upload must NOT block on global write lock 915277.
	admitA := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q]}`, teamB, bigFile.s("id"))), jsonHdr)
	if admitA.Code != 200 {
		t.Fatalf("admit big4k.bin copy: %d %s", admitA.Code, admitA.Body.String())
	}
	jobA := M(decodeJSON(t, admitA)["copyJobs"].([]any)[0].(map[string]any)).s("id")

	enteredChunk1 := make(chan struct{})
	releaseChunk1 := make(chan struct{})
	workerDoneA := make(chan struct{})
	var chunksA int
	var tmpA string
	copyChunkHook = func(item M, tmpRel string, written int64) {
		chunksA++
		if chunksA == 1 {
			tmpA = tmpRel
			close(enteredChunk1)
			<-releaseChunk1
		}
	}
	go func() {
		defer close(workerDoneA)
		_ = runCopyTick()
	}()

	select {
	case <-enteredChunk1:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for copy worker to enter chunk 1")
	}

	// While worker is actively copying chunk 1 on disk:
	// 1) Folder listing still shows active copying banner (status='running').
	listRunning := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+teamB, cookieB, nil, nil))
	cjRunning, ok := listRunning["copyJobs"].([]any)
	if !ok || len(cjRunning) != 1 || M(cjRunning[0].(map[string]any)).s("status") != "running" {
		t.Fatalf("expected running copyJob banner during disk copy, got %v", listRunning["copyJobs"])
	}

	// 2) Unrelated upload must succeed immediately without waiting for the in-flight disk copy (proves 915277 not held).
	unrelBody, unrelCT := multipartBody(t, "", "unrelated.txt", bytes.Repeat([]byte("U"), 200))
	unrelatedDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		unrelatedDone <- callDrive("POST", "/api/v1/files", cookieB, unrelBody, map[string]string{"Content-Type": unrelCT})
	}()
	select {
	case unrelRec := <-unrelatedDone:
		if unrelRec.Code != 200 {
			close(releaseChunk1)
			t.Fatalf("unrelated upload during disk copy expected 200, got %d %s", unrelRec.Code, unrelRec.Body.String())
		}
	case <-time.After(5 * time.Second):
		close(releaseChunk1)
		t.Fatal("unrelated upload blocked while cross-owner disk copy was in progress (global write lock held!)")
	}

	// 3) Mid-file cancel must succeed immediately and release the 4096 B reservation without waiting for the rest of big4k.bin.
	cancelDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		cancelDone <- callDrive("POST", "/api/v1/files/copy-jobs/"+jobA+"/cancel", cookieB, strings.NewReader(`{}`), jsonHdr)
	}()
	var cancelResA M
	select {
	case canRec := <-cancelDone:
		if canRec.Code != 200 {
			close(releaseChunk1)
			t.Fatalf("in-flight cancel expected 200, got %d %s", canRec.Code, canRec.Body.String())
		}
		cancelResA = decodeJSON(t, canRec)
	case <-time.After(5 * time.Second):
		close(releaseChunk1)
		t.Fatal("mid-file cancel blocked while disk copy was in progress")
	}
	if cancelResA.s("status") != "cancelled" || cancelResA.n("releasedBytes") != 4096 || cancelResA.n("doneItems") != 0 {
		t.Fatalf("unexpected mid-file cancel payload: %v", cancelResA)
	}
	if sp := getSpace(cookieB); sp.n("used") != 200 || sp.n("reserved") != 0 || sp.n("copyReserved") != 0 {
		t.Fatalf("after mid-file cancel expected used=200 reserved=0, got %v", sp)
	}

	close(releaseChunk1)
	<-workerDoneA
	copyChunkHook = nil

	if chunksA != 1 {
		t.Fatalf("mid-file cancel should abort right after chunk 1 without reading chunks 2..4, got chunks=%d", chunksA)
	}
	if tmpA == "" {
		t.Fatal("expected captured temp path during chunk 1")
	}
	if _, err := bulk.Lstat(tmpA); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("aborted mid-file copy temp %q must be removed, err=%v", tmpA, err)
	}
	if d.one("select id from tree where owner='ci-b' and parent=$1 and name='big4k.bin' and not trashed", teamB) != nil {
		t.Fatal("cancelled mid-file copy must not publish destination file")
	}

	// B. Cancel racing after Fdatasync but right before Phase 3 commit must discard temp file and never commit destination file.
	admitB := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q]}`, teamB, bigFile.s("id"))), jsonHdr)
	if admitB.Code != 200 {
		t.Fatalf("admit pre-commit cancel copy: %d %s", admitB.Code, admitB.Body.String())
	}
	jobB := M(decodeJSON(t, admitB)["copyJobs"].([]any)[0].(map[string]any)).s("id")

	reachedPreCommit := make(chan struct{})
	releasePreCommit := make(chan struct{})
	workerDoneB := make(chan struct{})
	var tmpB string
	copyBeforeCommitHook = func(item M, tmpRel string) {
		tmpB = tmpRel
		close(reachedPreCommit)
		<-releasePreCommit
	}
	go func() {
		defer close(workerDoneB)
		_ = runCopyTick()
	}()
	select {
	case <-reachedPreCommit:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for pre-commit hook")
	}
	if canB := callDrive("POST", "/api/v1/files/copy-jobs/"+jobB+"/cancel", cookieA, strings.NewReader(`{}`), jsonHdr); canB.Code != 200 || decodeJSON(t, canB).n("releasedBytes") != 4096 {
		close(releasePreCommit)
		t.Fatalf("pre-commit cancel failed: %d %s", canB.Code, canB.Body.String())
	}
	close(releasePreCommit)
	<-workerDoneB
	copyBeforeCommitHook = nil

	if _, err := bulk.Lstat(tmpB); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pre-commit cancelled temp %q must be removed, err=%v", tmpB, err)
	}
	if d.one("select id from tree where owner='ci-b' and parent=$1 and name='big4k.bin' and not trashed", teamB) != nil {
		t.Fatal("pre-commit cancelled copy must not publish destination file")
	}
	if sp := getSpace(cookieB); sp.n("used") != 200 || sp.n("reserved") != 0 {
		t.Fatalf("after pre-commit cancel expected used=200 reserved=0, got %v", sp)
	}

	// C. Mid-file pause keeps reservation and aborts disk I/O; resume completes cleanly once without double-billing.
	admitC := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q]}`, teamB, bigFile.s("id"))), jsonHdr)
	if admitC.Code != 200 {
		t.Fatalf("admit pause-resume copy: %d %s", admitC.Code, admitC.Body.String())
	}
	jobC := M(decodeJSON(t, admitC)["copyJobs"].([]any)[0].(map[string]any)).s("id")

	enteredPause := make(chan struct{})
	releasePause := make(chan struct{})
	workerDoneC := make(chan struct{})
	var chunksC int
	var tmpC string
	copyChunkHook = func(item M, tmpRel string, written int64) {
		chunksC++
		if chunksC == 1 {
			tmpC = tmpRel
			close(enteredPause)
			<-releasePause
		}
	}
	go func() {
		defer close(workerDoneC)
		_ = runCopyTick()
	}()
	select {
	case <-enteredPause:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for pause chunk 1")
	}
	if pRec := callDrive("POST", "/api/v1/admin/jobs/"+jobC+"/pause", superCookie, strings.NewReader(`{}`), jsonHdr); pRec.Code != 200 || decodeJSON(t, pRec).s("status") != "paused" {
		close(releasePause)
		t.Fatalf("mid-file pause failed: %d %s", pRec.Code, pRec.Body.String())
	}
	close(releasePause)
	<-workerDoneC
	copyChunkHook = nil

	if chunksC != 1 {
		t.Fatalf("mid-file pause should abort after chunk 1, got chunks=%d", chunksC)
	}
	if _, err := bulk.Lstat(tmpC); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("paused mid-file temp %q must be removed, err=%v", tmpC, err)
	}
	if sp := getSpace(cookieB); sp.n("used") != 200 || sp.n("reserved") != 4096 {
		t.Fatalf("paused copy must preserve reservation (4096) and not bill used, got %v", sp)
	}
	if rRec := callDrive("POST", "/api/v1/admin/jobs/"+jobC+"/resume", superCookie, strings.NewReader(`{}`), jsonHdr); rRec.Code != 200 || decodeJSON(t, rRec).s("status") != "queued" {
		t.Fatalf("resume paused copy failed: %d %s", rRec.Code, rRec.Body.String())
	}
	_ = runCopyTick()
	if sp := getSpace(cookieB); sp.n("used") != 4296 || sp.n("reserved") != 0 {
		t.Fatalf("after pause+resume completion expected used=4296 reserved=0, got %v", sp)
	}
	dstBig := d.one("select id,hash from tree where owner='ci-b' and parent=$1 and name='big4k.bin' and not trashed", teamB)
	if dstBig == nil || dstBig.s("hash") != bigHash {
		t.Fatalf("resumed big4k.bin missing or hash mismatch: %v", dstBig)
	}

	// D. Crash/restart recovery:
	// - 2-item batch where f1 (300 B) already committed & settled, and crash happened while f2 (400 B) was status='running'.
	// - Plus a synthetic stranded running item under an already-cancelled job (must never permanently leak reservation).
	admitD := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q,%q]}`, teamB, f1.s("id"), f2.s("id"))), jsonHdr)
	if admitD.Code != 200 {
		t.Fatalf("admit crash-recovery batch: %d %s", admitD.Code, admitD.Body.String())
	}
	jobD := M(decodeJSON(t, admitD)["copyJobs"].([]any)[0].(map[string]any)).s("id")
	// Commit item 1 (f1, 300 B).
	if !runCopyTick() {
		t.Fatal("expected f2 remaining after f1 committed")
	}
	if sp := getSpace(cookieB); sp.n("used") != 4596 || sp.n("reserved") != 400 {
		t.Fatalf("after f1 expected used=4596 reserved=400, got %v", sp)
	}

	// Simulate abrupt crash right after Phase 1 marked jobD & f2 as 'running' (before Phase 3 committed).
	d.rows("update jobs set status='running' where id=$1", jobD)
	d.rows("update copy_items set status='running' where job=$1 and src_id=$2", jobD, f2.s("id"))

	// Also seed a stranded unsettled running item under an already-cancelled job.
	d.rows("insert into jobs(id,kind,source,target,status,tracked) values('orphan-can-job','copy','ci-a','ci-b','cancelled',true)")
	d.rows("insert into copy_jobs(job,actor,dest_owner,dest_parent,conflict,total_items,total_bytes) values('orphan-can-job','ci-a','ci-b',$1,'rename',1,111)", teamB)
	d.rows("insert into copy_items(id,job,seq,root_src_id,src_id,src_owner,src_parent,kind,src_name,dest_parent,dest_name,dest_owner,reserved_bytes,settled,status) values('orphan-can-item','orphan-can-job',0,$1,$1,'ci-a','','file','ghost.txt',$2,'ghost.txt','ci-b',111,false,'running')", f2.s("id"), teamB)

	// Simulate service restart via real runStartupBootstrap.
	runStartupBootstrap(filepath.Join(root, "postgres", "state"))

	// Terminal orphan must be settled immediately with 0 reserved; active stranded jobD+f2 must be re-queued with 400 B reserved.
	if orp := d.one("select status,settled,reserved_bytes from copy_items where id='orphan-can-item'"); orp.s("status") != "cancelled" || !orp.b("settled") || orp.n("reserved_bytes") != 0 {
		t.Fatalf("startup recovery must settle terminal-job orphan item, got %v", orp)
	}
	if jd := d.one("select status from jobs where id=$1", jobD); jd.s("status") != "queued" {
		t.Fatalf("startup recovery expected jobD status=queued, got %v", jd)
	}
	if f2Item := d.one("select status,settled,reserved_bytes from copy_items where job=$1 and src_id=$2", jobD, f2.s("id")); f2Item.s("status") != "queued" || f2Item.b("settled") || f2Item.n("reserved_bytes") != 400 {
		t.Fatalf("startup recovery expected f2 requeued with 400 B reserved, got %v", f2Item)
	}
	if f1Item := d.one("select status,settled,reserved_bytes from copy_items where job=$1 and src_id=$2", jobD, f1.s("id")); f1Item.s("status") != "done" || !f1Item.b("settled") || f1Item.n("reserved_bytes") != 0 {
		t.Fatalf("startup recovery must not touch already-settled f1, got %v", f1Item)
	}

	// Next worker tick resumes ONLY f2 without duplicating or double-billing f1!
	if runCopyTick() {
		t.Fatal("expected no remaining copy work after recovered f2 completed")
	}
	if sp := getSpace(cookieB); sp.n("used") != 4996 || sp.n("reserved") != 0 || sp.n("copyReserved") != 0 {
		t.Fatalf("after crash recovery completion expected used=4996 reserved=0, got %v", sp)
	}
	if cntF1 := d.one("select count(*) n from tree where owner='ci-b' and parent=$1 and name like 'f1%' and not trashed", teamB).n("n"); cntF1 != 1 {
		t.Fatalf("crash recovery must not duplicate already-settled f1, got count=%d", cntF1)
	}
	if cntF2 := d.one("select count(*) n from tree where owner='ci-b' and parent=$1 and name='f2.txt' and not trashed", teamB).n("n"); cntF2 != 1 {
		t.Fatalf("crash recovery must complete f2 exactly once, got count=%d", cntF2)
	}
}

func TestCrossOwnerCopyMultiPoolReadonlyRetireAndBudgetSettlement(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	if d.one("select v from storage_revision where v=25") == nil {
		t.Fatal("expected storage_revision=25 for copy_002.sql")
	}

	savedChunkSize := copyChunkSize
	copyChunkSize = 1024
	defer func() {
		copyChunkSize = savedChunkSize
		copyChunkHook = nil
		copyItemWriteHook = nil
		copyBeforeCommitHook = nil
	}()

	superCookie := seedUserSession(d, "mp-sup", "superadmin", 64<<20)
	cookieA := seedUserSession(d, "mp-a", "user", 64<<20)
	cookieB := seedUserSession(d, "mp-b", "user", 64<<20)
	cookiePinB := seedUserSession(d, "mp-pinb", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name string, payload []byte) M {
		body, ct := multipartBody(t, parentID, name, payload)
		rec := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	getSpace := func(cookie string) M {
		rec := callDrive("GET", "/api/v1/space", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /space: %d %s", rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	findPool := func(pid string) M {
		rec := callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /admin/pools: %d %s", rec.Code, rec.Body.String())
		}
		for _, raw := range decodeJSON(t, rec)["items"].([]any) {
			pm := M(raw.(map[string]any))
			if pm.s("id") == pid {
				return pm
			}
		}
		t.Fatalf("pool %q not found in GET /admin/pools", pid)
		return nil
	}
	hasBlocker := func(retire M, want string) bool {
		arr, _ := retire["blockers"].([]any)
		for _, b := range arr {
			if fmt.Sprint(b) == want {
				return true
			}
		}
		return false
	}
	setUserPool := func(uid, pid string) {
		body := fmt.Sprintf(`{"poolIds":[%q],"allowOverflow":false}`, pid)
		rec := callDrive("PUT", "/api/v1/admin/pool-rules/user/"+uid, superCookie, strings.NewReader(body), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("pin user %s -> %s: %d %s", uid, pid, rec.Code, rec.Body.String())
		}
	}
	clearUserPool := func(uid string) {
		rec := callDrive("PUT", "/api/v1/admin/pool-rules/user/"+uid, superCookie, strings.NewReader(`{"poolIds":[]}`), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("unpin user %s: %d %s", uid, rec.Code, rec.Body.String())
		}
	}
	runCopyTick := func() bool {
		wd := connect()
		defer wd.close()
		return wd.runCopyJob()
	}

	// Create local poolB (budget=5000 B) and pin mp-b & mp-pinb to poolB (allowOverflow=false).
	pBRec := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"PoolB","driver":"local","budget":5000,"weightMode":"manual","weight":1}`), jsonHdr)
	if pBRec.Code != 200 {
		t.Fatalf("create poolB: %d %s", pBRec.Code, pBRec.Body.String())
	}
	poolB := decodeJSON(t, pBRec).s("id")
	setUserPool("mp-a", "default")
	setUserPool("mp-b", poolB)
	setUserPool("mp-pinb", poolB)

	teamB := mkdir(cookieB, "", "TeamB")
	d.rows("insert into shares(id,file,uid,permission) values('sh-mp-b2a',$1,'mp-a','write')", teamB)

	bigPayload := bytes.Repeat([]byte("M"), 4096) // 4 chunks at copyChunkSize=1024
	bigHash := fmt.Sprintf("%x", sha256.Sum256(bigPayload))
	bigFile := upload(cookieA, "", "multi4k.bin", bigPayload)

	// 1. Mid-write pool rule change + pool budget accounting + pool retire blocked + commits strictly to actual written poolB.
	admit1 := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q]}`, teamB, bigFile.s("id"))), jsonHdr)
	if admit1.Code != 200 {
		t.Fatalf("admit multi4k copy 1: %d %s", admit1.Code, admit1.Body.String())
	}

	entered1 := make(chan struct{})
	release1 := make(chan struct{})
	done1 := make(chan struct{})
	var chunks1 int
	copyChunkHook = func(item M, tmpRel string, written int64) {
		chunks1++
		if chunks1 == 1 {
			close(entered1)
			<-release1
		}
	}
	go func() {
		defer close(done1)
		_ = runCopyTick()
	}()
	select {
	case <-entered1:
	case <-done1:
		t.Fatalf("copy worker exited before poolB chunk 1: jobs=%v items=%v",
			d.rows("select id,status,error from jobs where kind='copy'"),
			d.rows("select id,status,dest_pool,error from copy_items"))
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for poolB chunk 1")
	}

	// Verify poolB reports reserved=4096 (uploadReserved=0, copyReserved=4096) and blocks a competing 2000 B upload (5000 - 4096 = 904 < 2000).
	pBInfo := findPool(poolB)
	if pBInfo.n("reserved") != 4096 || pBInfo.n("uploadReserved") != 0 || pBInfo.n("copyReserved") != 4096 {
		close(release1)
		t.Fatalf("poolB expected reserved=4096 uploadReserved=0 copyReserved=4096 during in-flight copy, got %v", pBInfo)
	}
	// Verify simultaneous upload (300 B) + active copy (4096 B) sum cleanly without double-counting on both /admin/pools and /admin/dashboard!
	tusCreate := callDrive("POST", "/api/upload/tus", cookiePinB, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "300",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "tiny300.bin"}),
	})
	if tusCreate.Code != 201 {
		close(release1)
		t.Fatalf("tus 300B create during copy: %d %s", tusCreate.Code, tusCreate.Body.String())
	}
	tusLoc := tusCreate.Header().Get("Location")
	pBBoth := findPool(poolB)
	if pBBoth.n("uploadReserved") != 300 || pBBoth.n("copyReserved") != 4096 || pBBoth.n("reserved") != 4396 {
		close(release1)
		t.Fatalf("poolB simultaneous upload+copy expected uploadReserved=300 copyReserved=4096 reserved=4396, got %v", pBBoth)
	}
	dashRec := callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil)
	if dashRec.Code != 200 {
		close(release1)
		t.Fatalf("GET /admin/dashboard: %d %s", dashRec.Code, dashRec.Body.String())
	}
	var dashPoolB M
	for _, raw := range decodeJSON(t, dashRec)["pools"].([]any) {
		pm := M(raw.(map[string]any))
		if pm.s("id") == poolB {
			dashPoolB = pm
			break
		}
	}
	if dashPoolB == nil || dashPoolB.n("uploadReserved") != 300 || dashPoolB.n("copyReserved") != 4096 || dashPoolB.n("reserved") != 4396 {
		close(release1)
		t.Fatalf("dashboard poolB expected uploadReserved=300 copyReserved=4096 reserved=4396, got %v", dashPoolB)
	}
	if tusDel := callDrive("DELETE", tusLoc, cookiePinB, nil, map[string]string{"Tus-Resumable": "1.0.0"}); tusDel.Code != 204 {
		close(release1)
		t.Fatalf("cancel tiny300 tus upload: %d %s", tusDel.Code, tusDel.Body.String())
	}
	compBody, compCT := multipartBody(t, "", "overbudget.bin", bytes.Repeat([]byte("O"), 2000))
	if compRec := callDrive("POST", "/api/v1/files", cookiePinB, compBody, map[string]string{"Content-Type": compCT}); compRec.Code != 507 || decodeJSON(t, compRec).s("code") != "capacity" {
		close(release1)
		t.Fatalf("competing upload against in-flight copy pool budget expected 507 capacity, got %d %s", compRec.Code, compRec.Body.String())
	}

	// Remove all user pins from poolB so ONLY the in-flight copy references poolB; DELETE poolB MUST still fail 409 active_jobs!
	setUserPool("mp-b", "default")
	clearUserPool("mp-pinb")
	pBRetire := M(findPool(poolB)["retire"].(map[string]any))
	if pBRetire.b("ready") || pBRetire.n("activeJobs") != 1 || pBRetire.n("activePoolJobs") != 0 || pBRetire.n("activeCopyItems") != 1 || pBRetire.n("activeCopyWriting") != 1 || pBRetire.n("activeCopyCleaning") != 0 || !hasBlocker(pBRetire, "active_jobs") {
		close(release1)
		t.Fatalf("poolB retire check expected active_jobs with activeCopyWriting=1 activeCopyCleaning=0 activePoolJobs=0, got %v", pBRetire)
	}
	if delRec := callDrive("DELETE", "/api/v1/admin/pools/"+poolB, superCookie, nil, nil); delRec.Code != 409 {
		close(release1)
		t.Fatalf("retiring poolB during in-flight copy expected 409, got %d %s", delRec.Code, delRec.Body.String())
	} else {
		delRet := M(decodeJSON(t, delRec)["retire"].(map[string]any))
		if !hasBlocker(delRet, "active_jobs") || delRet.n("activeJobs") != 1 || delRet.n("activePoolJobs") != 0 || delRet.n("activeCopyWriting") != 1 || delRet.n("activeCopyCleaning") != 0 {
			close(release1)
			t.Fatalf("409 retire response unexpected breakdown: %s", delRec.Body.String())
		}
	}

	close(release1)
	<-done1
	copyChunkHook = nil

	// Even though mp-b was re-pinned to default mid-write, committed blob MUST be registered on poolB (actual written pool)!
	dst1 := d.one("select id,blob,pool,hash from tree where owner='mp-b' and parent=$1 and name='multi4k.bin' and not trashed", teamB)
	if dst1 == nil || dst1.s("pool") != poolB || dst1.s("hash") != bigHash {
		t.Fatalf("committed copy must register on actual written pool %q (never default), got %v", poolB, dst1)
	}
	if dl := callDrive("GET", "/api/v1/files/"+dst1.s("id")+"/download", cookieB, nil, nil); dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), bigPayload) {
		t.Fatalf("download committed poolB copy failed: code=%d len=%d", dl.Code, dl.Body.Len())
	}
	if sp := getSpace(cookieB); sp.n("used") != 4096 || sp.n("reserved") != 0 {
		t.Fatalf("after poolB commit expected used=4096 reserved=0, got %v", sp)
	}
	if pBAfter := findPool(poolB); pBAfter.n("used") != 4096 || pBAfter.n("reserved") != 0 || pBAfter.n("uploadReserved") != 0 || pBAfter.n("copyReserved") != 0 {
		t.Fatalf("after poolB commit expected poolB used=4096 reserved/uploadReserved/copyReserved=0, got %v", pBAfter)
	} else if rAfter := M(pBAfter["retire"].(map[string]any)); rAfter.n("activeJobs") != 0 || rAfter.n("activeCopyItems") != 0 || rAfter.n("activeCopyWriting") != 0 || rAfter.n("activeCopyCleaning") != 0 {
		t.Fatalf("after poolB commit expected zero active job/copy retire counters, got %v", rAfter)
	}

	// 2. Pool switched to readonly (停写) mid-write (chunk 1) AND right before Phase 3 commit:
	// must abort/reject cleanly without failing over to default, clean temp file, and release both user & pool reservations.
	if patchCap := callDrive("PATCH", "/api/v1/admin/pools/"+poolB, superCookie, strings.NewReader(`{"budget":10000}`), jsonHdr); patchCap.Code != 200 {
		t.Fatalf("raise poolB budget: %d %s", patchCap.Code, patchCap.Body.String())
	}
	setUserPool("mp-b", poolB)

	// 2a: readonly during chunk 1 -> aborts immediately after chunk 1, cleans tmp, settles failed & 0 reserved.
	admit2a := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q]}`, teamB, bigFile.s("id"))), jsonHdr)
	if admit2a.Code != 200 {
		t.Fatalf("admit readonly-mid copy: %d %s", admit2a.Code, admit2a.Body.String())
	}
	job2a := M(decodeJSON(t, admit2a)["copyJobs"].([]any)[0].(map[string]any)).s("id")

	entered2a := make(chan struct{})
	release2a := make(chan struct{})
	done2a := make(chan struct{})
	var chunks2a int
	var tmp2a string
	copyChunkHook = func(item M, tmpRel string, written int64) {
		chunks2a++
		if chunks2a == 1 {
			tmp2a = tmpRel
			close(entered2a)
			<-release2a
		}
	}
	go func() {
		defer close(done2a)
		_ = runCopyTick()
	}()
	select {
	case <-entered2a:
	case <-done2a:
		t.Fatalf("copy worker exited before readonly-mid chunk 1: jobs=%v items=%v",
			d.rows("select id,status,error from jobs where id=$1", job2a),
			d.rows("select id,status,dest_pool,error from copy_items where job=$1", job2a))
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for readonly-mid chunk 1")
	}
	if roRec := callDrive("PATCH", "/api/v1/admin/pools/"+poolB, superCookie, strings.NewReader(`{"status":"readonly"}`), jsonHdr); roRec.Code != 200 {
		close(release2a)
		t.Fatalf("set poolB readonly mid-copy: %d %s", roRec.Code, roRec.Body.String())
	}
	close(release2a)
	<-done2a
	copyChunkHook = nil

	if chunks2a != 1 {
		t.Fatalf("readonly mid-write must abort right after chunk 1, got chunks=%d", chunks2a)
	}
	if _, err := bulk.Lstat(tmp2a); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("readonly-aborted temp %q must be removed, err=%v", tmp2a, err)
	}
	if j2a := d.one("select status from jobs where id=$1", job2a); j2a.s("status") != "failed" {
		t.Fatalf("readonly-aborted job expected status=failed, got %v", j2a)
	}
	if sp := getSpace(cookieB); sp.n("used") != 4096 || sp.n("reserved") != 0 {
		t.Fatalf("after readonly mid-write expected used=4096 reserved=0, got %v", sp)
	}
	if pBAfter := findPool(poolB); pBAfter.n("used") != 4096 || pBAfter.n("reserved") != 0 {
		t.Fatalf("after readonly mid-write expected poolB used=4096 reserved=0, got %v", pBAfter)
	}
	if defBlobs := d.one("select count(*) n from tree where owner='mp-b' and pool='default' and not trashed").n("n"); defBlobs != 0 {
		t.Fatalf("readonly poolB must never silently fail over copy to default, got %d blobs on default", defBlobs)
	}

	// 2b: readonly racing right before Phase 3 commit -> rejects commit, cleans tmp, zero blobs added, 0 reserved.
	if actRec := callDrive("PATCH", "/api/v1/admin/pools/"+poolB, superCookie, strings.NewReader(`{"status":"active"}`), jsonHdr); actRec.Code != 200 {
		t.Fatalf("reactivate poolB: %d %s", actRec.Code, actRec.Body.String())
	}
	admit2b := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q]}`, teamB, bigFile.s("id"))), jsonHdr)
	if admit2b.Code != 200 {
		t.Fatalf("admit readonly-precommit copy: %d %s", admit2b.Code, admit2b.Body.String())
	}
	job2b := M(decodeJSON(t, admit2b)["copyJobs"].([]any)[0].(map[string]any)).s("id")

	reached2b := make(chan struct{})
	release2b := make(chan struct{})
	done2b := make(chan struct{})
	var tmp2b string
	copyBeforeCommitHook = func(item M, tmpRel string) {
		tmp2b = tmpRel
		close(reached2b)
		<-release2b
	}
	go func() {
		defer close(done2b)
		_ = runCopyTick()
	}()
	select {
	case <-reached2b:
	case <-done2b:
		t.Fatalf("copy worker exited before readonly pre-commit hook: jobs=%v items=%v",
			d.rows("select id,status,error from jobs where id=$1", job2b),
			d.rows("select id,status,dest_pool,error from copy_items where job=$1", job2b))
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for readonly pre-commit hook")
	}
	if roRec := callDrive("PATCH", "/api/v1/admin/pools/"+poolB, superCookie, strings.NewReader(`{"status":"readonly"}`), jsonHdr); roRec.Code != 200 {
		close(release2b)
		t.Fatalf("set poolB readonly pre-commit: %d %s", roRec.Code, roRec.Body.String())
	}
	close(release2b)
	<-done2b
	copyBeforeCommitHook = nil

	if _, err := bulk.Lstat(tmp2b); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pre-commit readonly temp %q must be removed, err=%v", tmp2b, err)
	}
	if j2b := d.one("select status from jobs where id=$1", job2b); j2b.s("status") != "failed" {
		t.Fatalf("pre-commit readonly job expected status=failed, got %v", j2b)
	}
	if sp := getSpace(cookieB); sp.n("used") != 4096 || sp.n("reserved") != 0 {
		t.Fatalf("after pre-commit readonly expected used=4096 reserved=0, got %v", sp)
	}
	if pBAfter := findPool(poolB); pBAfter.n("used") != 4096 || pBAfter.n("reserved") != 0 {
		t.Fatalf("after pre-commit readonly expected poolB used=4096 reserved=0, got %v", pBAfter)
	}

	// 3. Mid-file cancel on empty poolC still blocks DELETE poolC while temp file is open, then allows clean 204 retire once cleaned.
	pCRec := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"PoolC","driver":"local","budget":6000,"weightMode":"manual","weight":1}`), jsonHdr)
	if pCRec.Code != 200 {
		t.Fatalf("create poolC: %d %s", pCRec.Code, pCRec.Body.String())
	}
	poolC := decodeJSON(t, pCRec).s("id")
	setUserPool("mp-b", poolC)

	admit3 := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q]}`, teamB, bigFile.s("id"))), jsonHdr)
	if admit3.Code != 200 {
		t.Fatalf("admit poolC cancel copy: %d %s", admit3.Code, admit3.Body.String())
	}
	job3 := M(decodeJSON(t, admit3)["copyJobs"].([]any)[0].(map[string]any)).s("id")

	entered3 := make(chan struct{})
	release3 := make(chan struct{})
	done3 := make(chan struct{})
	var chunks3 int
	var tmp3 string
	copyChunkHook = func(item M, tmpRel string, written int64) {
		chunks3++
		if chunks3 == 1 {
			tmp3 = tmpRel
			close(entered3)
			<-release3
		}
	}
	go func() {
		defer close(done3)
		_ = runCopyTick()
	}()
	select {
	case <-entered3:
	case <-done3:
		t.Fatalf("copy worker exited before poolC chunk 1: jobs=%v items=%v",
			d.rows("select id,status,error from jobs where id=$1", job3),
			d.rows("select id,status,dest_pool,error from copy_items where job=$1", job3))
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for poolC chunk 1")
	}

	// Unpin mp-b from poolC and cancel job3 while chunk 1 still holds tmp3 open on poolC.
	clearUserPool("mp-b")
	if can3 := callDrive("POST", "/api/v1/files/copy-jobs/"+job3+"/cancel", cookieB, strings.NewReader(`{}`), jsonHdr); can3.Code != 200 || decodeJSON(t, can3).n("releasedBytes") != 4096 {
		close(release3)
		t.Fatalf("cancel poolC copy failed: %d %s", can3.Code, can3.Body.String())
	}
	// Quota & pool write reservation released immediately, yet GET /admin/pools & DELETE poolC MUST distinguish activeCopyCleaning=1 (writing=0) until worker closes & unlinks tmp3!
	if sp := getSpace(cookieB); sp.n("reserved") != 0 {
		close(release3)
		t.Fatalf("after cancel expected user reserved=0 immediately, got %v", sp)
	}
	pCCleaning := findPool(poolC)
	pCCleanRet := M(pCCleaning["retire"].(map[string]any))
	if pCCleaning.n("reserved") != 0 || pCCleaning.n("uploadReserved") != 0 || pCCleaning.n("copyReserved") != 0 || pCCleanRet.b("ready") || pCCleanRet.n("activeJobs") != 1 || pCCleanRet.n("activePoolJobs") != 0 || pCCleanRet.n("activeCopyItems") != 1 || pCCleanRet.n("activeCopyWriting") != 0 || pCCleanRet.n("activeCopyCleaning") != 1 || !hasBlocker(pCCleanRet, "active_jobs") {
		close(release3)
		t.Fatalf("poolC during post-cancel cleanup expected reserved=0 and activeCopyWriting=0 activeCopyCleaning=1, got pool=%v", pCCleaning)
	}
	if delDuringCleanup := callDrive("DELETE", "/api/v1/admin/pools/"+poolC, superCookie, nil, nil); delDuringCleanup.Code != 409 {
		close(release3)
		t.Fatalf("retiring poolC while cancelled copy still holds open temp file expected 409, got %d %s", delDuringCleanup.Code, delDuringCleanup.Body.String())
	} else {
		delCleanRet := M(decodeJSON(t, delDuringCleanup)["retire"].(map[string]any))
		if !hasBlocker(delCleanRet, "active_jobs") || delCleanRet.n("activeJobs") != 1 || delCleanRet.n("activeCopyWriting") != 0 || delCleanRet.n("activeCopyCleaning") != 1 {
			close(release3)
			t.Fatalf("409 during cleanup unexpected retire breakdown: %s", delDuringCleanup.Body.String())
		}
	}

	close(release3)
	<-done3
	copyChunkHook = nil

	if _, err := bulk.Lstat(tmp3); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled poolC temp %q must be removed, err=%v", tmp3, err)
	}
	pCReady := M(findPool(poolC)["retire"].(map[string]any))
	if !pCReady.b("ready") || pCReady.n("activeJobs") != 0 || pCReady.n("activeCopyItems") != 0 || pCReady.n("activeCopyWriting") != 0 || pCReady.n("activeCopyCleaning") != 0 {
		t.Fatalf("poolC after cleanup expected ready=true and all active counters=0, got %v", pCReady)
	}
	if delAfter := callDrive("DELETE", "/api/v1/admin/pools/"+poolC, superCookie, nil, nil); delAfter.Code != 204 {
		t.Fatalf("retiring empty poolC after copy cleanup expected 204, got %d %s", delAfter.Code, delAfter.Body.String())
	}
}

func TestMultiPoolExceptionHandlingCopyStagingAndJobState(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	bulkRoot := filepath.Join(root, "postgres", "bulk")
	superCookie := seedUserSession(d, "mpe-sup", "superadmin", 64<<20)
	cookieA := seedUserSession(d, "mpe-a", "user", 64<<20)
	cookieB := seedUserSession(d, "mpe-b", "user", 64<<20)
	cookiePin := seedUserSession(d, "mpe-pin", "user", 64<<20)
	cookieLow := seedUserSession(d, "mpe-low", "user", 1024)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	prevStat := statPoolFS
	prevChunk := copyChunkSize
	t.Cleanup(func() {
		statPoolFS = prevStat
		copyChunkSize = prevChunk
		copyChunkHook = nil
		copyItemWriteHook = nil
		copyBeforeCommitHook = nil
	})
	copyChunkSize = 1024

	// Create two unlimited-budget (budget=0) local pools on synthetic separate devices:
	// poolSrc for source files, poolDst for target writes.
	const (
		poolSrc = "mpe-src"
		poolDst = "mpe-dst"
	)
	d.addPool(poolSrc, "MPE Source Pool", 0, 1)
	d.addPool(poolDst, "MPE Dest Pool", 0, 1)

	dstRawWritable := int64(5000)
	statPoolFS = func(path string) (fsStats, error) {
		switch filepath.Base(path) {
		case poolSrc:
			return fsStats{dev: 301, free: 50 << 20, rawWritable: 40 << 20}, nil
		case poolDst:
			return fsStats{dev: 302, free: dstRawWritable + (10 << 20), rawWritable: dstRawWritable}, nil
		default:
			return fsStats{dev: 101, free: 50 << 20, rawWritable: 40 << 20}, nil
		}
	}

	setUserPool := func(uid, pid string) {
		t.Helper()
		rec := callDrive("PATCH", "/api/v1/admin/users/"+uid, superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, pid)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("pin %s to %s: %d %s", uid, pid, rec.Code, rec.Body.String())
		}
	}
	getSpace := func(cookie string) M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/space", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /space: %d %s", rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	findPool := func(pid string) M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /admin/pools: %d %s", rec.Code, rec.Body.String())
		}
		return findPoolItem(t, decodeJSON(t, rec), pid)
	}
	runCopyTick := func() bool {
		wd := connect()
		defer wd.close()
		return wd.runCopyJob()
	}

	setUserPool("mpe-a", poolSrc)
	setUserPool("mpe-b", poolDst)
	setUserPool("mpe-pin", poolDst)
	setUserPool("mpe-low", poolDst)

	mkB := callDrive("POST", "/api/v1/folders", cookieB, strings.NewReader(`{"parentId":"","name":"InboxB"}`), jsonHdr)
	if mkB.Code != 200 {
		t.Fatalf("mkdir InboxB: %d %s", mkB.Code, mkB.Body.String())
	}
	inboxB := decodeJSON(t, mkB).s("id")
	d.rows("insert into shares(id,file,uid,permission) values('sh-mpe-b2a',$1,'mpe-a','write')", inboxB)

	payload4k := bytes.Repeat([]byte("MPE-4K-DATA-0123"), 256) // 4096 bytes
	upBody, upCT := multipartBody(t, "", "src4k.bin", payload4k)
	upRec := callDrive("POST", "/api/v1/files", cookieA, upBody, map[string]string{"Content-Type": upCT})
	if upRec.Code != 200 {
		t.Fatalf("upload src4k: %d %s", upRec.Code, upRec.Body.String())
	}
	srcFileID := decodeJSON(t, upRec).s("id")

	// 1. Cross-owner copy admission preflight: readonly, offline, and insufficient pool capacity
	//    must reject immediately with zero jobs created and zero user quota reserved.
	if ro := callDrive("PATCH", "/api/v1/admin/pools/"+poolDst, superCookie, strings.NewReader(`{"status":"readonly"}`), jsonHdr); ro.Code != 200 {
		t.Fatalf("set poolDst readonly: %d %s", ro.Code, ro.Body.String())
	}
	copyBatchBody := fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q]}`, inboxB, srcFileID)
	if roBatch := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(copyBatchBody), jsonHdr); roBatch.Code != 503 || decodeJSON(t, roBatch).s("code") != "pool_unavailable" {
		t.Fatalf("batch copy to readonly pool expected 503 pool_unavailable, got %d %s", roBatch.Code, roBatch.Body.String())
	}
	if roSingle := callDrive("POST", "/api/v1/files/"+srcFileID+"/copy", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"conflict":"rename"}`, inboxB)), jsonHdr); roSingle.Code != 503 || decodeJSON(t, roSingle).s("code") != "pool_unavailable" {
		t.Fatalf("single copy to readonly pool expected 503 pool_unavailable, got %d %s", roSingle.Code, roSingle.Body.String())
	}
	if cnt := d.one("select count(*) n from jobs where kind='copy'").n("n"); cnt != 0 {
		t.Fatalf("rejected readonly copy must create 0 jobs, got %d", cnt)
	}
	if sp := getSpace(cookieB); sp.n("reserved") != 0 {
		t.Fatalf("rejected readonly copy must reserve 0 bytes, got %v", sp)
	}

	if act := callDrive("PATCH", "/api/v1/admin/pools/"+poolDst, superCookie, strings.NewReader(`{"status":"active"}`), jsonHdr); act.Code != 200 {
		t.Fatalf("reactivate poolDst: %d %s", act.Code, act.Body.String())
	}
	dstSentinel := filepath.Join(bulkRoot, poolDst, ".drive")
	origDstMarker, err := os.ReadFile(dstSentinel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dstSentinel); err != nil {
		t.Fatal(err)
	}
	offBatch := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(copyBatchBody), jsonHdr)
	if err := os.WriteFile(dstSentinel, origDstMarker, 0600); err != nil {
		t.Fatal(err)
	}
	if offBatch.Code != 503 || decodeJSON(t, offBatch).s("code") != "pool_unavailable" {
		t.Fatalf("batch copy to offline pool expected 503 pool_unavailable, got %d %s", offBatch.Code, offBatch.Body.String())
	}

	dstRawWritable = 2048
	if capBatch := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(copyBatchBody), jsonHdr); capBatch.Code != 507 || decodeJSON(t, capBatch).s("code") != "capacity" {
		t.Fatalf("batch copy exceeding pool writable expected 507 capacity, got %d %s", capBatch.Code, capBatch.Body.String())
	}
	if cnt := d.one("select count(*) n from jobs where kind='copy'").n("n"); cnt != 0 {
		t.Fatalf("rejected capacity copy must create 0 jobs, got %d", cnt)
	}

	// 2. Unlimited-budget (budget=0) pool filesystem capacity MUST deduct active copyReserved
	//    so competing uploads see reduced writable space and return 507 capacity while copy writes.
	dstRawWritable = 5000
	admit := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(copyBatchBody), jsonHdr)
	if admit.Code != 200 {
		t.Fatalf("admit copy on active poolDst: %d %s", admit.Code, admit.Body.String())
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	var chunks int
	copyChunkHook = func(item M, tmpRel string, written int64) {
		chunks++
		if chunks == 1 {
			close(entered)
			<-release
		}
	}
	go func() {
		defer close(done)
		_ = runCopyTick()
	}()
	select {
	case <-entered:
	case <-done:
		t.Fatal("copy worker exited before chunk 1")
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for copy chunk 1")
	}

	// With budget=0 and rawWritable=5000, active copyReserved=4096 leaves writable=904 on poolDst!
	dstItem := findPool(poolDst)
	if dstItem.n("copyReserved") != 4096 || dstItem.n("writable") != 904 {
		close(release)
		t.Fatalf("unlimited-budget poolDst during active 4096B copy expected copyReserved=4096 writable=904, got %v", dstItem)
	}
	compB, compCT := multipartBody(t, "", "compete-fs.bin", bytes.Repeat([]byte("C"), 1500))
	if compRec := callDrive("POST", "/api/v1/files", cookiePin, compB, map[string]string{"Content-Type": compCT}); compRec.Code != 507 || decodeJSON(t, compRec).s("code") != "capacity" {
		close(release)
		t.Fatalf("competing upload against unlimited-budget active copy expected 507 capacity, got %d %s", compRec.Code, compRec.Body.String())
	}
	close(release)
	<-done
	copyChunkHook = nil

	if dstAfter := findPool(poolDst); dstAfter.n("copyReserved") != 0 || dstAfter.n("writable") != 5000 {
		t.Fatalf("after copy finish expected copyReserved=0 writable=5000, got %v", dstAfter)
	}

	// 3. Streaming multipart (ContentLength<=0 -> c.multipart()) distinguishes 507 quota vs 507 capacity (never 413 too_large).
	//    mpe-low has quota=1024 and poolDst writable=5000 -> 1500B streaming multipart must return 507 quota.
	qBody, qCT := multipartBody(t, "", "stream-quota.bin", bytes.Repeat([]byte("Q"), 1500))
	if qRec := callDrive("POST", "/api/v1/files", cookieLow, io.NopCloser(qBody), map[string]string{"Content-Type": qCT}); qRec.Code != 507 || decodeJSON(t, qRec).s("code") != "quota" {
		t.Fatalf("streaming multipart over user quota expected 507 quota, got %d %s", qRec.Code, qRec.Body.String())
	}
	//    mpe-pin has quota=64MiB and poolDst writable=2048 -> 3000B streaming multipart must return 507 capacity.
	dstRawWritable = 2048
	cBody, cCT := multipartBody(t, "", "stream-cap.bin", bytes.Repeat([]byte("P"), 3000))
	if cRec := callDrive("POST", "/api/v1/files", cookiePin, io.NopCloser(cBody), map[string]string{"Content-Type": cCT}); cRec.Code != 507 || decodeJSON(t, cRec).s("code") != "capacity" {
		t.Fatalf("streaming multipart over pool capacity expected 507 capacity, got %d %s", cRec.Code, cRec.Body.String())
	}
	dstRawWritable = 5000

	// 4. Source pool offline mid-copy fails with source-pool error (never blaming target pool), releases reservation,
	//    and retry preflight rejects while target pool is readonly then succeeds once active.
	admitSrcOff := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(copyBatchBody), jsonHdr)
	if admitSrcOff.Code != 200 {
		t.Fatalf("admit src-offline copy: %d %s", admitSrcOff.Code, admitSrcOff.Body.String())
	}
	srcOffJobID := M(decodeJSON(t, admitSrcOff)["copyJobs"].([]any)[0].(map[string]any)).s("id")

	srcSentinel := filepath.Join(bulkRoot, poolSrc, ".drive")
	origSrcMarker, err := os.ReadFile(srcSentinel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(srcSentinel); err != nil {
		t.Fatal(err)
	}
	_ = runCopyTick()
	if err := os.WriteFile(srcSentinel, origSrcMarker, 0600); err != nil {
		t.Fatal(err)
	}

	jSrcFail := d.one("select status,error from jobs where id=$1", srcOffJobID)
	if jSrcFail.s("status") != "failed" || !strings.Contains(jSrcFail.s("error"), "源存储池暂不可用") {
		t.Fatalf("source pool outage during copy expected source-pool failure message, got %v", jSrcFail)
	}
	if sp := getSpace(cookieB); sp.n("reserved") != 0 {
		t.Fatalf("source-offline copy failure must release reservation, got %v", sp)
	}

	// Retry copy job while poolDst is readonly -> rejected 503 pool_unavailable with 0 reservation; reactivate -> retry succeeds!
	if ro := callDrive("PATCH", "/api/v1/admin/pools/"+poolDst, superCookie, strings.NewReader(`{"status":"readonly"}`), jsonHdr); ro.Code != 200 {
		t.Fatalf("set poolDst readonly before retry: %d", ro.Code)
	}
	if retRO := callDrive("POST", "/api/v1/admin/jobs/"+srcOffJobID+"/retry", superCookie, strings.NewReader(`{}`), jsonHdr); retRO.Code != 503 || decodeJSON(t, retRO).s("code") != "pool_unavailable" {
		t.Fatalf("retry copy job while target readonly expected 503 pool_unavailable, got %d %s", retRO.Code, retRO.Body.String())
	}
	if d.copyReservedQuota("mpe-b") != 0 {
		t.Fatalf("rejected copy retry must hold 0 reserved, got %d", d.copyReservedQuota("mpe-b"))
	}
	if act := callDrive("PATCH", "/api/v1/admin/pools/"+poolDst, superCookie, strings.NewReader(`{"status":"active"}`), jsonHdr); act.Code != 200 {
		t.Fatalf("reactivate poolDst before retry: %d", act.Code)
	}
	if retOK := callDrive("POST", "/api/v1/admin/jobs/"+srcOffJobID+"/retry", superCookie, strings.NewReader(`{}`), jsonHdr); retOK.Code != 200 || decodeJSON(t, retOK).s("status") != "queued" {
		t.Fatalf("retry copy job after pool recovery failed: %d %s", retOK.Code, retOK.Body.String())
	}
	_ = runCopyTick()
	if jDone := d.one("select status from jobs where id=$1", srcOffJobID); jDone.s("status") != "done" {
		t.Fatalf("retried copy job expected done, got %v", jDone)
	}

	// 5. Pausing a failed migrate job must return 409 conflict without wiping its error or flipping status to paused.
	migRec := callDrive("POST", "/api/v1/admin/pools/"+poolSrc+"/migrate", superCookie, strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, poolDst)), jsonHdr)
	if migRec.Code != 200 {
		t.Fatalf("create migrate job: %d %s", migRec.Code, migRec.Body.String())
	}
	migID := decodeJSON(t, migRec).s("id")
	if ro := callDrive("PATCH", "/api/v1/admin/pools/"+poolDst, superCookie, strings.NewReader(`{"status":"readonly"}`), jsonHdr); ro.Code != 200 {
		t.Fatalf("set poolDst readonly for migrate fail: %d", ro.Code)
	}
	d.rows("begin")
	d.runJob()
	d.rows("commit")
	jMigFail := d.one("select status,error from jobs where id=$1", migID)
	if jMigFail.s("status") != "failed" || jMigFail.s("error") == "" {
		t.Fatalf("expected failed migrate job, got %v", jMigFail)
	}
	if pauseFail := callDrive("POST", "/api/v1/admin/jobs/"+migID+"/pause", superCookie, strings.NewReader(`{}`), jsonHdr); pauseFail.Code != 409 {
		t.Fatalf("pausing a failed migrate job expected 409 conflict, got %d %s", pauseFail.Code, pauseFail.Body.String())
	}
	jMigStill := d.one("select status,error from jobs where id=$1", migID)
	if jMigStill.s("status") != "failed" || jMigStill.s("error") != jMigFail.s("error") {
		t.Fatalf("409 pause must preserve failed status & error, got %v", jMigStill)
	}
}

func TestCrossOwnerCopyMidJobReservationReleaseNotificationAndGuard(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	var clockMu sync.Mutex
	fakeNow := time.Date(2026, 12, 29, 23, 0, 0, 0, time.UTC)
	origNow := copyProgressNotifyNow
	origInterval := copyProgressNotifyInterval
	origChunkHook := copyChunkHook
	copyProgressNotifyNow = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return fakeNow
	}
	copyProgressNotifyInterval = time.Second
	advanceClock := func(delta time.Duration) {
		clockMu.Lock()
		fakeNow = fakeNow.Add(delta)
		clockMu.Unlock()
	}
	resetThrottleMaps := func() {
		activeCopyMu.Lock()
		copyProgressNotifyLast = map[string]time.Time{}
		copyProgressNotifyPending = map[string]bool{}
		activeCopyMu.Unlock()
	}
	resetThrottleMaps()
	t.Cleanup(func() {
		copyProgressNotifyNow = origNow
		copyProgressNotifyInterval = origInterval
		copyChunkHook = origChunkHook
		resetThrottleMaps()
	})

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)

	cookieA := seedUserSession(d, "cmn-a", "user", 64<<20)
	cookieB := seedUserSession(d, "cmn-b", "user", 3000)
	cookieC := seedUserSession(d, "cmn-c", "user", 64<<20)
	d.rows("delete from changes")

	mkdir := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name string, payload []byte) M {
		body, ct := multipartBody(t, parentID, name, payload)
		rec := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	getSpace := func(cookie string) M {
		rec := callDrive("GET", "/api/v1/space", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /space: %d %s", rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	getChanges := func(cookie, after string) M {
		path := "/api/v1/changes"
		if after != "" {
			path += "?after=" + after
		}
		rec := callDrive("GET", path, cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	runCopyTick := func() bool {
		wd := connect()
		defer wd.close()
		return wd.runCopyJob()
	}
	drainSSE := func(ch <-chan testSSEFrame) {
		for {
			if _, ok := readSSEFrame(t, ch, 80*time.Millisecond); !ok {
				return
			}
		}
	}

	teamB := mkdir(cookieB, "", "TeamB-Mid")
	d.rows("insert into shares(id,file,uid,permission) values('sh-cmn-b2a',$1,'cmn-a','write')", teamB)

	f1 := upload(cookieA, "", "skip1.txt", bytes.Repeat([]byte("1"), 300))
	f2 := upload(cookieA, "", "skip2.txt", bytes.Repeat([]byte("2"), 400))
	f3 := upload(cookieA, "", "skip3.txt", bytes.Repeat([]byte("3"), 500))
	f4 := upload(cookieA, "", "keep4.txt", bytes.Repeat([]byte("4"), 600))

	chA, _, cancelA := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieA, "")
	defer cancelA()
	if f, ok := readSSEFrame(t, chA, 3*time.Second); !ok || f.event != "ready" {
		t.Fatalf("expected ready for cmn-a, got ok=%v frame=%+v", ok, f)
	}
	chB, _, cancelB := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieB, "")
	defer cancelB()
	if f, ok := readSSEFrame(t, chB, 3*time.Second); !ok || f.event != "ready" {
		t.Fatalf("expected ready for cmn-b, got ok=%v frame=%+v", ok, f)
	}
	chC, _, cancelC := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieC, "")
	defer cancelC()
	if f, ok := readSSEFrame(t, chC, 3*time.Second); !ok || f.event != "ready" {
		t.Fatalf("expected ready for cmn-c, got ok=%v frame=%+v", ok, f)
	}

	// 1. Mid-job skip releases reservation -> immediate SSE & /changes before terminal state;
	// rapid subsequent skips within 1s cooldown are throttled (no storm); unrelated user receives nothing.
	batchSkip := fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"skip","parentId":%q,"ids":[%q,%q,%q,%q]}`,
		teamB, f1.s("id"), f2.s("id"), f3.s("id"), f4.s("id"))
	enqRec := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(batchSkip), jsonHdr)
	if enqRec.Code != 200 {
		t.Fatalf("enqueue skip batch: %d %s", enqRec.Code, enqRec.Body.String())
	}
	job1 := M(decodeJSON(t, enqRec)["copyJobs"].([]any)[0].(map[string]any)).s("id")
	if evA, ok := readSSEFrame(t, chA, 2*time.Second); !ok || evA.event != "files" {
		t.Fatalf("expected enqueue files SSE for cmn-a, got ok=%v frame=%+v", ok, evA)
	}
	if evB, ok := readSSEFrame(t, chB, 2*time.Second); !ok || evB.event != "files" {
		t.Fatalf("expected enqueue files SSE for cmn-b, got ok=%v frame=%+v", ok, evB)
	}
	if leak, ok := readSSEFrame(t, chC, 120*time.Millisecond); ok {
		t.Fatalf("unrelated user cmn-c leaked SSE on enqueue: %+v", leak)
	}

	// Seed colliding names so f1, f2, f3 skip in Phase 1 while f4 remains queued.
	_ = upload(cookieB, teamB, "skip1.txt", bytes.Repeat([]byte("x"), 10))
	_ = upload(cookieB, teamB, "skip2.txt", bytes.Repeat([]byte("y"), 10))
	_ = upload(cookieB, teamB, "skip3.txt", bytes.Repeat([]byte("z"), 10))
	drainSSE(chA)
	drainSSE(chB)
	drainSSE(chC)

	curA0 := getChanges(cookieA, "").s("latest")
	curB0 := getChanges(cookieB, "").s("latest")
	curC0 := getChanges(cookieC, "").s("latest")

	// Tick 1: f1 (300 B) skipped while f2/f3/f4 remain queued -> immediate mid-job notification!
	if !runCopyTick() {
		t.Fatal("expected more copy items after tick 1 skip")
	}
	if sp := getSpace(cookieB); sp.n("copyReserved") != 1500 || sp.n("reserved") != 1500 || sp.n("available") != 3000-30-1500 {
		t.Fatalf("after tick 1 skip expected copyReserved=1500, got %v", sp)
	}
	evA1, ok := readSSEFrame(t, chA, 2*time.Second)
	if !ok || evA1.event != "files" {
		t.Fatalf("expected immediate mid-job SSE for active sharee cmn-a, got ok=%v frame=%+v", ok, evA1)
	}
	evB1, ok := readSSEFrame(t, chB, 2*time.Second)
	if !ok || evB1.event != "files" {
		t.Fatalf("expected immediate mid-job SSE for destOwner cmn-b, got ok=%v frame=%+v", ok, evB1)
	}
	for _, raw := range []string{evA1.data, evB1.data} {
		if strings.Contains(raw, "skip1.txt") || strings.Contains(raw, job1) || strings.Contains(raw, "1500") || strings.Contains(raw, "3000") {
			t.Fatalf("SSE files payload must not leak filename, jobId, or quota figures: %s", raw)
		}
	}
	if leak, ok := readSSEFrame(t, chC, 120*time.Millisecond); ok {
		t.Fatalf("unrelated user cmn-c leaked SSE on mid-job skip: %+v", leak)
	}
	chB1 := getChanges(cookieB, curB0)
	chA1 := getChanges(cookieA, curA0)
	if len(chB1["items"].([]any)) != 1 || M(chB1["items"].([]any)[0].(map[string]any)).s("action") != "copy-job" {
		t.Fatalf("expected 1 copy-job change row for cmn-b after tick 1 skip, got %v", chB1)
	}
	if len(chA1["items"].([]any)) != 1 || getChanges(cookieC, curC0).s("latest") != curC0 {
		t.Fatalf("expected 1 change for cmn-a and 0 for cmn-c, got a=%v c=%v", chA1, getChanges(cookieC, curC0))
	}
	// copy-job must stay hidden from file activity drawer.
	actRec := callDrive("GET", "/api/v1/changes?fileId="+teamB, cookieB, nil, nil)
	if actRec.Code != 200 {
		t.Fatalf("GET /changes?fileId=TeamB: %d %s", actRec.Code, actRec.Body.String())
	}
	for _, raw := range decodeJSON(t, actRec)["items"].([]any) {
		if M(raw.(map[string]any)).s("action") == "copy-job" {
			t.Fatalf("copy-job must not appear in folder activity drawer: %v", raw)
		}
	}

	// Tick 2 & Tick 3 within 1s cooldown: f2 (400 B) and f3 (500 B) release reservations in /space
	// without emitting a per-item change/SSE storm!
	curB1 := chB1.s("latest")
	advanceClock(100 * time.Millisecond)
	if !runCopyTick() {
		t.Fatal("expected more copy items after tick 2 skip")
	}
	advanceClock(100 * time.Millisecond)
	if !runCopyTick() {
		t.Fatal("expected more copy items after tick 3 skip")
	}
	if sp := getSpace(cookieB); sp.n("copyReserved") != 600 || sp.n("available") != 3000-30-600 {
		t.Fatalf("after ticks 2-3 expected copyReserved=600, got %v", sp)
	}
	if chBurst := getChanges(cookieB, curB1); len(chBurst["items"].([]any)) != 0 {
		t.Fatalf("rapid consecutive skips inside cooldown must not emit per-item change storm, got %v", chBurst)
	}
	if ev, ok := readSSEFrame(t, chB, 120*time.Millisecond); ok {
		t.Fatalf("rapid skips inside cooldown must not emit SSE burst for cmn-b: %+v", ev)
	}
	if ev, ok := readSSEFrame(t, chA, 120*time.Millisecond); ok {
		t.Fatalf("rapid skips inside cooldown must not emit SSE burst for cmn-a: %+v", ev)
	}
	if !hasPendingCopyProgressNotify(job1) {
		t.Fatal("expected deferred progress notify flag set during cooldown")
	}

	// Tick 4 (final item f4 succeeds within cooldown): terminal finalize emits exactly 1 copy-job row
	// (no duplicate) and clears throttle map state.
	advanceClock(100 * time.Millisecond)
	if runCopyTick() {
		t.Fatal("expected job1 finished on tick 4")
	}
	if sp := getSpace(cookieB); sp.n("copyReserved") != 0 || sp.n("used") != 630 {
		t.Fatalf("after job1 terminal expected used=630 copyReserved=0, got %v", sp)
	}
	copyJobRows := 0
	for _, raw := range getChanges(cookieB, curB1)["items"].([]any) {
		if M(raw.(map[string]any)).s("action") == "copy-job" {
			copyJobRows++
		}
	}
	if copyJobRows != 1 {
		t.Fatalf("terminal completion must emit exactly 1 copy-job row (no duplicate), got %d", copyJobRows)
	}
	activeCopyMu.Lock()
	_, hasLast := copyProgressNotifyLast[job1]
	_, hasPend := copyProgressNotifyPending[job1]
	activeCopyMu.Unlock()
	if hasLast || hasPend {
		t.Fatalf("terminal job must clean up throttle state, got last=%v pending=%v", hasLast, hasPend)
	}
	drainSSE(chA)
	drainSSE(chB)
	drainSSE(chC)

	// 2. Mid-job Phase 2 failure notifies immediately; after share revocation, mid-job Phase 1 failure
	// still notifies destOwner while revoked actor & unrelated user receive nothing.
	bad1 := upload(cookieA, "", "bad1.txt", bytes.Repeat([]byte("E"), 300))
	mid2 := upload(cookieA, "", "mid2.txt", bytes.Repeat([]byte("M"), 400))
	last3 := upload(cookieA, "", "last3.txt", bytes.Repeat([]byte("L"), 500))
	batchFail := fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q,%q,%q]}`,
		teamB, bad1.s("id"), mid2.s("id"), last3.s("id"))
	enqFail := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(batchFail), jsonHdr)
	if enqFail.Code != 200 {
		t.Fatalf("enqueue fail batch: %d %s", enqFail.Code, enqFail.Body.String())
	}
	job2 := M(decodeJSON(t, enqFail)["copyJobs"].([]any)[0].(map[string]any)).s("id")
	drainSSE(chA)
	drainSSE(chB)
	drainSSE(chC)

	// Force Phase 2 disk-phase failure on bad1 (independent of small-file packing) while mid2 & last3 remain queued.
	copyChunkHook = func(item M, _ string, _ int64) {
		if item.s("src_id") == bad1.s("id") {
			fail(500, "corrupt", "模拟阶段2读取校验失败")
		}
	}
	curA2 := getChanges(cookieA, "").s("latest")
	curB2 := getChanges(cookieB, "").s("latest")
	if !runCopyTick() {
		t.Fatal("expected mid2 & last3 remaining after bad1 Phase 2 failure")
	}
	copyChunkHook = nil
	if sp := getSpace(cookieB); sp.n("copyReserved") != 900 {
		t.Fatalf("after bad1 Phase 2 failure expected copyReserved=900, got %v", sp)
	}
	if evB2, ok := readSSEFrame(t, chB, 2*time.Second); !ok || evB2.event != "files" {
		t.Fatalf("expected immediate SSE for destOwner cmn-b on Phase 2 failure, got ok=%v frame=%+v", ok, evB2)
	}
	if evA2, ok := readSSEFrame(t, chA, 2*time.Second); !ok || evA2.event != "files" {
		t.Fatalf("expected immediate SSE for active sharee cmn-a on Phase 2 failure, got ok=%v frame=%+v", ok, evA2)
	}
	if leak, ok := readSSEFrame(t, chC, 120*time.Millisecond); ok {
		t.Fatalf("unrelated cmn-c leaked SSE on Phase 2 failure: %+v", leak)
	}
	if len(getChanges(cookieB, curB2)["items"].([]any)) != 1 || len(getChanges(cookieA, curA2)["items"].([]any)) != 1 {
		t.Fatalf("expected 1 mid-job failure change row for cmn-b and cmn-a")
	}

	// Revoke cmn-a's share to TeamB; advance clock past cooldown so mid2 Phase 1 failure emits mid-job notify.
	revRec := callDrive("DELETE", "/api/v1/shares/sh-cmn-b2a", cookieB, nil, nil)
	if revRec.Code != 204 {
		t.Fatalf("revoke sh-cmn-b2a expected 204, got %d %s", revRec.Code, revRec.Body.String())
	}
	drainSSE(chA)
	drainSSE(chB)
	drainSSE(chC)
	advanceClock(2 * time.Second)
	curA3 := getChanges(cookieA, "").s("latest")
	curB3 := getChanges(cookieB, "").s("latest")
	curC3 := getChanges(cookieC, "").s("latest")
	if !runCopyTick() {
		t.Fatal("expected last3 remaining after mid2 Phase 1 failure")
	}
	if sp := getSpace(cookieB); sp.n("copyReserved") != 500 {
		t.Fatalf("after mid2 failure expected copyReserved=500, got %v", sp)
	}
	if evB3, ok := readSSEFrame(t, chB, 2*time.Second); !ok || evB3.event != "files" {
		t.Fatalf("destOwner cmn-b must still receive SSE after actor share revoked, got ok=%v frame=%+v", ok, evB3)
	}
	if leakA, ok := readSSEFrame(t, chA, 150*time.Millisecond); ok {
		t.Fatalf("revoked actor cmn-a must not receive mid-job SSE: %+v", leakA)
	}
	if leakC, ok := readSSEFrame(t, chC, 120*time.Millisecond); ok {
		t.Fatalf("unrelated cmn-c must not receive mid-job SSE: %+v", leakC)
	}
	if len(getChanges(cookieB, curB3)["items"].([]any)) != 1 {
		t.Fatalf("expected 1 mid-job change row for destOwner cmn-b")
	}
	if getChanges(cookieA, curA3).s("latest") != curA3 || getChanges(cookieC, curC3).s("latest") != curC3 {
		t.Fatalf("revoked actor & unrelated user must not see mid-job change in /changes")
	}
	// Terminal tick 3 (inside cooldown) must still finalize unthrottled and clean up throttle state.
	advanceClock(100 * time.Millisecond)
	if runCopyTick() {
		t.Fatal("expected job2 finalized on tick 3")
	}
	if sp := getSpace(cookieB); sp.n("copyReserved") != 0 {
		t.Fatalf("after job2 terminal expected copyReserved=0, got %v", sp)
	}
	activeCopyMu.Lock()
	_, hasLast2 := copyProgressNotifyLast[job2]
	_, hasPend2 := copyProgressNotifyPending[job2]
	activeCopyMu.Unlock()
	if hasLast2 || hasPend2 {
		t.Fatalf("terminal job2 must clean up throttle state, got last=%v pending=%v", hasLast2, hasPend2)
	}
	drainSSE(chA)
	drainSSE(chB)
	drainSSE(chC)

	// 3. Rollback safety: uncommitted mid-job notify discarded on rollback emits 0 DB rows, 0 SSE,
	// and does not pollute throttle state; stale failRunningCopyItem after cancel emits 0 duplicates.
	curB4 := getChanges(cookieB, "").s("latest")
	rbDB := connect()
	defer rbDB.close()
	rbDB.rows("BEGIN")
	rbDB.notifyCopyProgress("cmn-b", teamB, "cmn-a")
	if len(rbDB.pendingChanges) == 0 {
		t.Fatal("expected pendingChanges queued before rollback")
	}
	rbDB.discardNotifications()
	if !rbDB.rollbackExplicit() {
		t.Fatal("expected explicit rollback to succeed")
	}
	rbDB.flushNotifications()
	if leakB, ok := readSSEFrame(t, chB, 120*time.Millisecond); ok {
		t.Fatalf("rolled-back tx must not emit SSE: %+v", leakB)
	}
	if len(getChanges(cookieB, curB4)["items"].([]any)) != 0 {
		t.Fatalf("rolled-back tx must not commit changes rows")
	}
	if !shouldEmitCopyProgressNotify("rb-job", fakeNow) {
		t.Fatal("rolled-back tx must not pollute throttle state")
	}

	// Stale failRunningCopyItem on already-cancelled job must emit 0 duplicate notifications.
	d.rows("insert into shares(id,file,uid,permission) values('sh-cmn-b2a-2',$1,'cmn-a','write')", teamB)
	canSrc := upload(cookieA, "", "cancel-race.txt", bytes.Repeat([]byte("R"), 200))
	enqCan := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(
		fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q]}`, teamB, canSrc.s("id")),
	), jsonHdr)
	if enqCan.Code != 200 {
		t.Fatalf("enqueue cancel-race batch: %d %s", enqCan.Code, enqCan.Body.String())
	}
	jobCan := M(decodeJSON(t, enqCan)["copyJobs"].([]any)[0].(map[string]any)).s("id")
	canItem := d.one("select id from copy_items where job=$1", jobCan)
	if canRec := callDrive("POST", "/api/v1/files/copy-jobs/"+jobCan+"/cancel", cookieB, strings.NewReader(`{}`), jsonHdr); canRec.Code != 200 {
		t.Fatalf("cancel jobCan: %d %s", canRec.Code, canRec.Body.String())
	}
	drainSSE(chA)
	drainSSE(chB)
	curB5 := getChanges(cookieB, "").s("latest")
	wd := connect()
	defer wd.close()
	wd.failRunningCopyItem(&claimedCopyWork{
		jobID:         jobCan,
		actor:         "cmn-a",
		destOwner:     "cmn-b",
		jobDestParent: teamB,
		item:          M{"id": canItem.s("id")},
	}, "stale worker error")
	if len(getChanges(cookieB, curB5)["items"].([]any)) != 0 {
		t.Fatalf("stale failRunningCopyItem after cancel must not emit duplicate change rows")
	}
	if leakB, ok := readSSEFrame(t, chB, 120*time.Millisecond); ok {
		t.Fatalf("stale failRunningCopyItem after cancel must not emit duplicate SSE: %+v", leakB)
	}
}

func TestCrossOwnerCopyPartialAndFailedFinalizeReconnectConsistency(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	origWriteHook := copyItemWriteHook
	t.Cleanup(func() {
		copyItemWriteHook = origWriteHook
	})

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)

	cookieA := seedUserSession(d, "cpf-a", "user", 64<<20)
	cookieB := seedUserSession(d, "cpf-b", "user", 2000)
	cookieC := seedUserSession(d, "cpf-c", "user", 64<<20)

	mkdir := func(t *testing.T, cookie, parentID, name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(t *testing.T, cookie, parentID, name string, payload []byte) M {
		t.Helper()
		body, ct := multipartBody(t, parentID, name, payload)
		rec := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	getSpace := func(t *testing.T, cookie string) M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/space", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /space: %d %s", rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	getFiles := func(t *testing.T, cookie, parentID string) M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/files?parentId="+parentID, cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /files?parentId=%s: %d %s", parentID, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	getChanges := func(t *testing.T, cookie, after string) M {
		t.Helper()
		path := "/api/v1/changes"
		if after != "" {
			path += "?after=" + after
		}
		rec := callDrive("GET", path, cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	parseCursor := func(t *testing.T, raw string) int64 {
		t.Helper()
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			t.Fatalf("invalid cursor %q: %v", raw, err)
		}
		return v
	}
	listNames := func(list M) map[string]int {
		out := map[string]int{}
		for _, raw := range list["items"].([]any) {
			out[M(raw.(map[string]any)).s("name")]++
		}
		return out
	}
	runCopyTick := func() bool {
		wd := connect()
		defer wd.close()
		return wd.runCopyJob()
	}
	readReady := func(t *testing.T, cookie, afterChange string) M {
		t.Helper()
		ch, _, cancel := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1&afterChange="+afterChange, cookie, "")
		defer func() {
			cancel()
			for range ch {
			}
		}()
		frame, ok := readSSEFrame(t, ch, 3*time.Second)
		if !ok || frame.event != "ready" {
			t.Fatalf("expected SSE ready (afterChange=%q), got ok=%v frame=%+v", afterChange, ok, frame)
		}
		return M(decode([]byte(frame.data)).(map[string]any))
	}

	t.Run("partial_success_finalize_and_reconnect_reads", func(t *testing.T) {
		teamB := mkdir(t, cookieB, "", "TeamB-Partial")
		d.rows("insert into shares(id,file,uid,permission) values('sh-cpf-b2a-p',$1,'cpf-a','write')", teamB)
		d.rows("delete from changes")
		ok1Payload := bytes.Repeat([]byte("P"), 300)
		fail2Payload := bytes.Repeat([]byte("F"), 400)
		ok1 := upload(t, cookieA, "", "ok1.txt", ok1Payload)
		fail2 := upload(t, cookieA, "", "fail2.txt", fail2Payload)

		// Independent baseline before queueing (no reliance on sibling subtest order).
		sp0 := getSpace(t, cookieB)
		if sp0.n("reserved") != 0 || sp0.n("copyReserved") != 0 || sp0.n("available") < 700 {
			t.Fatalf("baseline cpf-b space expected reserved=0 copyReserved=0 available>=700, got %v", sp0)
		}
		baseUsed, baseAvail := sp0.n("used"), sp0.n("available")
		if list0 := getFiles(t, cookieB, teamB); len(list0["items"].([]any)) != 0 || list0.has("copyJobs") {
			t.Fatalf("baseline TeamB-Partial expected empty without copyJobs, got %v", list0)
		}

		// Queue 2-item cross-owner batch (300 B + 400 B = 700 B reserved).
		batchBody := fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q,%q]}`, teamB, ok1.s("id"), fail2.s("id"))
		admitRec := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(batchBody), jsonHdr)
		if admitRec.Code != 200 {
			t.Fatalf("enqueue partial batch: %d %s", admitRec.Code, admitRec.Body.String())
		}
		jobID := M(decodeJSON(t, admitRec)["copyJobs"].([]any)[0].(map[string]any)).s("id")

		// Verify queued state before client disconnects.
		if spQ := getSpace(t, cookieB); spQ.n("used") != baseUsed || spQ.n("reserved") != 700 || spQ.n("copyReserved") != 700 || spQ.n("available") != baseAvail-700 {
			t.Fatalf("queued space expected used=%d reserved=700 copyReserved=700 available=%d, got %v", baseUsed, baseAvail-700, spQ)
		}
		listQB := getFiles(t, cookieB, teamB)
		listQA := getFiles(t, cookieA, teamB)
		for _, pair := range []struct {
			who  string
			list M
		}{{"owner", listQB}, {"sharee", listQA}} {
			cjs, ok := pair.list["copyJobs"].([]any)
			if !ok || len(cjs) != 1 {
				t.Fatalf("%s queued TeamB-Partial expected 1 active copyJob, got %v", pair.who, pair.list["copyJobs"])
			}
			cj := M(cjs[0].(map[string]any))
			if cj.s("id") != jobID || cj.n("remainingItems") != 2 || cj.n("reservedBytes") != 700 {
				t.Fatalf("%s unexpected queued copyJob summary: %v", pair.who, cj)
			}
		}
		queuedCurB := listQB.s("changeCursor")
		queuedCurA := listQA.s("changeCursor")
		queuedCurC := getChanges(t, cookieC, "").s("latest")

		// Client is offline while background worker executes item 1 (succeeds) and item 2 (fails mid-write).
		var failedTmp string
		copyItemWriteHook = func(item M, tmpRel string) {
			if item.s("src_id") == fail2.s("id") {
				failedTmp = tmpRel
				fail(500, "storage", "synthetic partial failure on fail2")
			}
		}
		if !runCopyTick() {
			t.Fatal("expected fail2 remaining after ok1 committed")
		}
		if spMid := getSpace(t, cookieB); spMid.n("used") != baseUsed+300 || spMid.n("reserved") != 400 || spMid.n("copyReserved") != 400 || spMid.n("available") != baseAvail-700 {
			t.Fatalf("mid-job space expected used=%d reserved=400 copyReserved=400 available=%d, got %v", baseUsed+300, baseAvail-700, spMid)
		}
		if runCopyTick() {
			t.Fatal("expected partial-failure job finalized after fail2 failed")
		}
		copyItemWriteHook = nil

		if failedTmp == "" {
			t.Fatal("expected copyItemWriteHook to run on fail2")
		}
		if _, err := bulk.Lstat(failedTmp); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("failed copy temp %q must be removed, lstat err=%v", failedTmp, err)
		}
		if jRow := d.one("select status,done,error from jobs where id=$1", jobID); jRow.s("status") != "failed" || jRow.n("done") != 1 || jRow.s("error") == "" {
			t.Fatalf("expected finalized partial job status=failed done=1 with error, got %v", jRow)
		}
		if unsettled := d.one("select count(*) n from copy_items where job=$1 and (not settled or reserved_bytes<>0)", jobID).n("n"); unsettled != 0 {
			t.Fatalf("all copy_items must be settled with 0 reserved after partial finalize, found %d unsettled", unsettled)
		}

		// Reconnect: SSE ready + /changes catch-up for both owner & active sharee (zero leak to unrelated user).
		readyB := readReady(t, cookieB, queuedCurB)
		if !readyB.b("changesMissed") || readyB.b("changesResync") || parseCursor(t, readyB.s("latestChangeId")) <= parseCursor(t, queuedCurB) {
			t.Fatalf("owner reconnect ready expected changesMissed=true advanced cursor (>%s), got %v", queuedCurB, readyB)
		}
		readyA := readReady(t, cookieA, queuedCurA)
		if !readyA.b("changesMissed") || readyA.b("changesResync") || parseCursor(t, readyA.s("latestChangeId")) <= parseCursor(t, queuedCurA) {
			t.Fatalf("sharee reconnect ready expected changesMissed=true advanced cursor (>%s), got %v", queuedCurA, readyA)
		}
		deltaB := getChanges(t, cookieB, queuedCurB)
		deltaA := getChanges(t, cookieA, queuedCurA)
		deltaC := getChanges(t, cookieC, queuedCurC)
		if deltaB.b("resync") || len(deltaB["items"].([]any)) == 0 || deltaB.s("cursor") != readyB.s("latestChangeId") {
			t.Fatalf("owner reconnect /changes mismatch: ready=%v delta=%v", readyB, deltaB)
		}
		if deltaA.b("resync") || len(deltaA["items"].([]any)) == 0 || deltaA.s("cursor") != readyA.s("latestChangeId") {
			t.Fatalf("sharee reconnect /changes mismatch: ready=%v delta=%v", readyA, deltaA)
		}
		if len(deltaC["items"].([]any)) != 0 || deltaC.s("latest") != queuedCurC {
			t.Fatalf("unrelated user cpf-c leaked changes on partial finalize: before=%s delta=%v", queuedCurC, deltaC)
		}

		// Reconnect folder listing & quota assertions: active copyJobs gone, ONLY ok1 present, quota settled to +300/0.
		for _, pair := range []struct {
			who    string
			cookie string
			wantC  string
		}{{"owner", cookieB, readyB.s("latestChangeId")}, {"sharee", cookieA, readyA.s("latestChangeId")}} {
			listAfter := getFiles(t, pair.cookie, teamB)
			if listAfter.has("copyJobs") {
				t.Fatalf("%s TeamB-Partial must clear active copyJobs after partial finalize, got %v", pair.who, listAfter["copyJobs"])
			}
			names := listNames(listAfter)
			if len(names) != 1 || names["ok1.txt"] != 1 || names["fail2.txt"] != 0 {
				t.Fatalf("%s TeamB-Partial expected only ok1.txt after partial finalize, got %v", pair.who, names)
			}
			if listAfter.s("changeCursor") != pair.wantC {
				t.Fatalf("%s TeamB-Partial changeCursor=%q want %q", pair.who, listAfter.s("changeCursor"), pair.wantC)
			}
			if pair.who == "owner" {
				dstID := M(listAfter["items"].([]any)[0].(map[string]any)).s("id")
				dl := callDrive("GET", "/api/v1/files/"+dstID+"/download", cookieB, nil, nil)
				if dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), ok1Payload) {
					t.Fatalf("download partial-success ok1.txt failed: code=%d len=%d", dl.Code, dl.Body.Len())
				}
			}
		}
		spAfter := getSpace(t, cookieB)
		if spAfter.n("used") != baseUsed+300 || spAfter.n("reserved") != 0 || spAfter.n("copyReserved") != 0 || spAfter.n("available") != baseAvail-300 {
			t.Fatalf("after partial finalize expected used=%d reserved=0 copyReserved=0 available=%d, got %v", baseUsed+300, baseAvail-300, spAfter)
		}
		if spA := getSpace(t, cookieA); spA.n("reserved") != 0 || spA.n("copyReserved") != 0 {
			t.Fatalf("source actor cpf-a expected 0 reserved after partial finalize, got %v", spA)
		}

		// Repeat reconnect reads & duplicate worker tick must not double-count quota, duplicate files, or resurrect copyJobs.
		finalCurB := readyB.s("latestChangeId")
		if runCopyTick() {
			t.Fatal("duplicate runCopyTick after partial finalize must return false")
		}
		for i := 0; i < 2; i++ {
			listRep := getFiles(t, cookieB, teamB)
			if listRep.has("copyJobs") || len(listRep["items"].([]any)) != 1 {
				t.Fatalf("repeat GET /files #%d expected 1 item and no copyJobs, got %v", i+1, listRep)
			}
			spRep := getSpace(t, cookieB)
			if spRep.n("used") != baseUsed+300 || spRep.n("reserved") != 0 || spRep.n("copyReserved") != 0 || spRep.n("available") != baseAvail-300 {
				t.Fatalf("repeat GET /space #%d drifted quota: %v", i+1, spRep)
			}
			chRep := getChanges(t, cookieB, finalCurB)
			if chRep.b("resync") || len(chRep["items"].([]any)) != 0 || chRep.s("cursor") != finalCurB {
				t.Fatalf("repeat GET /changes #%d expected empty unchanged delta, got %v", i+1, chRep)
			}
		}
		if readyRep := readReady(t, cookieB, finalCurB); readyRep.b("changesMissed") || readyRep.b("changesResync") || readyRep.s("latestChangeId") != finalCurB {
			t.Fatalf("repeat SSE reconnect at settled cursor expected unchanged ready, got %v", readyRep)
		}
	})

	t.Run("all_failed_finalize_and_reconnect_reads", func(t *testing.T) {
		// Self-contained destination folder & pre-existing file so this subtest runs identically standalone or in sequence.
		teamB := mkdir(t, cookieB, "", "TeamB-AllFail")
		d.rows("insert into shares(id,file,uid,permission) values('sh-cpf-b2a-f',$1,'cpf-a','write')", teamB)
		_ = upload(t, cookieB, teamB, "keep.txt", bytes.Repeat([]byte("K"), 100))
		d.rows("delete from changes")
		err1 := upload(t, cookieA, "", "err1.txt", bytes.Repeat([]byte("X"), 250))
		err2 := upload(t, cookieA, "", "err2.txt", bytes.Repeat([]byte("Y"), 350))

		sp0 := getSpace(t, cookieB)
		if sp0.n("reserved") != 0 || sp0.n("copyReserved") != 0 || sp0.n("used") < 100 || sp0.n("available") < 600 {
			t.Fatalf("baseline before all-failed expected reserved=0 used>=100 available>=600, got %v", sp0)
		}
		baseUsed, baseAvail := sp0.n("used"), sp0.n("available")

		batchBody := fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"rename","parentId":%q,"ids":[%q,%q]}`, teamB, err1.s("id"), err2.s("id"))
		admitRec := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(batchBody), jsonHdr)
		if admitRec.Code != 200 {
			t.Fatalf("enqueue all-failed batch: %d %s", admitRec.Code, admitRec.Body.String())
		}
		jobID := M(decodeJSON(t, admitRec)["copyJobs"].([]any)[0].(map[string]any)).s("id")

		if spQ := getSpace(t, cookieB); spQ.n("used") != baseUsed || spQ.n("reserved") != 600 || spQ.n("copyReserved") != 600 || spQ.n("available") != baseAvail-600 {
			t.Fatalf("queued all-failed space expected used=%d reserved=600 copyReserved=600 available=%d, got %v", baseUsed, baseAvail-600, spQ)
		}
		listQB := getFiles(t, cookieB, teamB)
		if cjs, ok := listQB["copyJobs"].([]any); !ok || len(cjs) != 1 || M(cjs[0].(map[string]any)).s("id") != jobID {
			t.Fatalf("queued TeamB-AllFail expected active all-failed job %q, got %v", jobID, listQB["copyJobs"])
		}
		queuedCurB := listQB.s("changeCursor")
		queuedCurC := getChanges(t, cookieC, "").s("latest")

		// Fail both items during offline disk write.
		capturedTmps := map[string]string{}
		copyItemWriteHook = func(item M, tmpRel string) {
			capturedTmps[item.s("src_id")] = tmpRel
			fail(500, "storage", "synthetic all-failed write error")
		}
		if !runCopyTick() {
			t.Fatal("expected err2 remaining after err1 failed")
		}
		if spMid := getSpace(t, cookieB); spMid.n("used") != baseUsed || spMid.n("reserved") != 350 || spMid.n("copyReserved") != 350 || spMid.n("available") != baseAvail-350 {
			t.Fatalf("after err1 failed expected used=%d reserved=350 available=%d, got %v", baseUsed, baseAvail-350, spMid)
		}
		if runCopyTick() {
			t.Fatal("expected all-failed job finalized after err2 failed")
		}
		copyItemWriteHook = nil

		if len(capturedTmps) != 2 {
			t.Fatalf("expected temp paths captured for both failed items, got %v", capturedTmps)
		}
		for sid, p := range capturedTmps {
			if _, err := bulk.Lstat(p); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failed item %s temp %q must be cleaned up, lstat err=%v", sid, p, err)
			}
		}
		if jRow := d.one("select status,done,error from jobs where id=$1", jobID); jRow.s("status") != "failed" || jRow.n("done") != 0 || jRow.s("error") == "" {
			t.Fatalf("expected all-failed job status=failed done=0 with error, got %v", jRow)
		}

		// Reconnect SSE ready + /changes + /files + /space assertions.
		readyB := readReady(t, cookieB, queuedCurB)
		if !readyB.b("changesMissed") || readyB.b("changesResync") || parseCursor(t, readyB.s("latestChangeId")) <= parseCursor(t, queuedCurB) {
			t.Fatalf("owner reconnect ready after all-failed expected changesMissed=true (>%s), got %v", queuedCurB, readyB)
		}
		deltaB := getChanges(t, cookieB, queuedCurB)
		if deltaB.b("resync") || len(deltaB["items"].([]any)) == 0 || deltaB.s("cursor") != readyB.s("latestChangeId") {
			t.Fatalf("owner reconnect /changes after all-failed mismatch: ready=%v delta=%v", readyB, deltaB)
		}
		if deltaC := getChanges(t, cookieC, queuedCurC); len(deltaC["items"].([]any)) != 0 || deltaC.s("latest") != queuedCurC {
			t.Fatalf("unrelated user cpf-c leaked changes on all-failed finalize: %v", deltaC)
		}

		listAfter := getFiles(t, cookieB, teamB)
		if listAfter.has("copyJobs") {
			t.Fatalf("TeamB-AllFail must clear active copyJobs after all-failed finalize, got %v", listAfter["copyJobs"])
		}
		names := listNames(listAfter)
		if len(names) != 1 || names["keep.txt"] != 1 || names["err1.txt"] != 0 || names["err2.txt"] != 0 {
			t.Fatalf("TeamB-AllFail after all-failed must contain zero new items (only pre-existing keep.txt), got %v", names)
		}
		spAfter := getSpace(t, cookieB)
		if spAfter.n("used") != baseUsed || spAfter.n("reserved") != 0 || spAfter.n("copyReserved") != 0 || spAfter.n("available") != baseAvail {
			t.Fatalf("after all-failed expected used=%d reserved=0 copyReserved=0 available=%d, got %v", baseUsed, baseAvail, spAfter)
		}

		// Repeat reconnect reads & duplicate worker tick must stay idempotent.
		finalCurB := readyB.s("latestChangeId")
		if runCopyTick() {
			t.Fatal("duplicate runCopyTick after all-failed finalize must return false")
		}
		for i := 0; i < 2; i++ {
			listRep := getFiles(t, cookieB, teamB)
			if listRep.has("copyJobs") || len(listRep["items"].([]any)) != 1 {
				t.Fatalf("repeat GET /files #%d after all-failed drifted: %v", i+1, listRep)
			}
			spRep := getSpace(t, cookieB)
			if spRep.n("used") != baseUsed || spRep.n("reserved") != 0 || spRep.n("copyReserved") != 0 || spRep.n("available") != baseAvail {
				t.Fatalf("repeat GET /space #%d after all-failed drifted: %v", i+1, spRep)
			}
			chRep := getChanges(t, cookieB, finalCurB)
			if chRep.b("resync") || len(chRep["items"].([]any)) != 0 || chRep.s("cursor") != finalCurB {
				t.Fatalf("repeat GET /changes #%d after all-failed drifted: %v", i+1, chRep)
			}
		}
	})

	if len(slots) != 0 {
		t.Fatalf("expected 0 held slots after copy finalize reconnect test, got %d", len(slots))
	}
}
