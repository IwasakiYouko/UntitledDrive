// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestCrossOwnerAsyncCopyQuotaReservationAndLifecycle(t *testing.T) {
	_, d := setupDriveFixture(t)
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
	runCopyTick := func() bool {
		wd := connect()
		defer wd.close()
		wd.rows("begin")
		wd.rows("select pg_advisory_xact_lock(915277)")
		more := wd.runCopyJob()
		wd.rows("commit")
		wd.flushNotifications()
		return more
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
	type concRes struct {
		code int
		body M
	}
	resCh := make(chan concRes, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			rec := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(batch700), jsonHdr)
			resCh <- concRes{code: rec.Code, body: decodeJSON(t, rec)}
		}()
	}
	close(start)
	wg.Wait()
	close(resCh)

	var okCnt, quotaCnt int
	var firstJobID string
	for cr := range resCh {
		switch cr.code {
		case 200:
			okCnt++
			cjs, ok := cr.body["copyJobs"].([]any)
			if !ok || len(cjs) != 1 {
				t.Fatalf("admitted cross-owner batch expected 1 copyJob, got %v", cr.body)
			}
			cj := M(cjs[0].(map[string]any))
			firstJobID = cj.s("id")
			if cj.n("reservedBytes") != 700 || cj.n("totalItems") != 2 {
				t.Fatalf("unexpected admitted copyJob payload: %v", cj)
			}
		case 507:
			if cr.body.s("code") != "quota" {
				t.Fatalf("expected 507 quota on concurrent overflow, got %v", cr.body)
			}
			quotaCnt++
		default:
			t.Fatalf("unexpected concurrent copy status %d: %v", cr.code, cr.body)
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

	if more := runCopyTick(); more {
		t.Fatal("expected no remaining copy work after 2nd item finalized job")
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
	// Destination owner co-b cancels mid-flight: releases 400 B immediately while preserving item 1!
	canRec := callDrive("POST", "/api/v1/files/copy-jobs/"+canJobID+"/cancel", cookieB, strings.NewReader(`{}`), jsonHdr)
	if canRec.Code != 200 {
		t.Fatalf("owner cancel copy job: %d %s", canRec.Code, canRec.Body.String())
	}
	canObj := decodeJSON(t, canRec)
	if canObj.s("status") != "cancelled" || canObj.n("releasedBytes") != 400 || canObj.n("doneItems") != 1 {
		t.Fatalf("unexpected cancel response: %v", canObj)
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
