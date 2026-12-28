// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestFileMoveAndCopyConflictStrategies(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "mc-a", "user", 64<<20)
	cookieB := seedUserSession(d, "mc-b", "user", 64<<20)
	cookieTight := seedUserSession(d, "mc-tight", "user", 40)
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
	readBytes := func(cookie, fileID string) string {
		rec := callDrive("GET", "/api/v1/files/"+fileID+"/download", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("download %s: %d %s", fileID, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	// 1. FILE-04.1: Moving or copying a folder into itself or a descendant returns 400 invalid_target;
	// pure rename rejects conflict/undo; copy rejects undo; undo rejects rename/skip/overwrite; invalid conflict returns 400.
	parentDir := mkdir(cookieA, "", "Parent")
	childDir := mkdir(cookieA, parentDir, "Child")
	grandDir := mkdir(cookieA, childDir, "Grand")

	if r := callDrive("PATCH", "/api/v1/files/"+parentDir, cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q}`, parentDir)), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "invalid_target" {
		t.Fatalf("move folder into itself expected 400 invalid_target, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/files/"+parentDir, cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q}`, grandDir)), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "invalid_target" {
		t.Fatalf("move folder into descendant expected 400 invalid_target, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/files/"+parentDir+"/copy", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"conflict":"rename"}`, childDir)), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "invalid_target" {
		t.Fatalf("copy folder into descendant expected 400 invalid_target, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/files/"+childDir, cookieA, strings.NewReader(`{"name":"ChildRenamed","conflict":"rename"}`), jsonHdr); r.Code != 400 {
		t.Fatalf("pure rename with conflict expected 400, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/files/"+childDir, cookieA, strings.NewReader(`{"name":"ChildRenamed","undo":true}`), jsonHdr); r.Code != 400 {
		t.Fatalf("pure rename with undo expected 400, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/files/"+childDir+"/copy", cookieA, strings.NewReader(`{"parentId":"","undo":true}`), jsonHdr); r.Code != 400 {
		t.Fatalf("copy with undo expected 400, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/files/"+childDir, cookieA, strings.NewReader(`{"parentId":"","undo":true,"conflict":"rename"}`), jsonHdr); r.Code != 400 {
		t.Fatalf("move undo combined with conflict=rename expected 400, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/files/"+childDir+"/copy", cookieA, strings.NewReader(`{"parentId":"","conflict":"merge"}`), jsonHdr); r.Code != 400 {
		t.Fatalf("unknown conflict mode expected 400, got %d %s", r.Code, r.Body.String())
	}

	// 2. Copy strategies: rename (same folder, dotfiles, folders with dots), skip, overwrite (new version), folder/type mismatch 409, self-overwrite 400, and partial batch results.
	srcDir := mkdir(cookieA, "", "Src")
	dstDir := mkdir(cookieA, "", "Dst")
	srcDoc := upload(cookieA, srcDir, "report.txt", []byte("NEW-CONTENT-1234"))
	dstDoc := upload(cookieA, dstDir, "report.txt", []byte("OLD-V1"))
	dotFile := upload(cookieA, srcDir, ".env", []byte("SECRET=0"))
	verDir := mkdir(cookieA, srcDir, "v1.0")
	_ = upload(cookieA, verDir, "inside.txt", []byte("INNER"))
	dstVerDir := mkdir(cookieA, dstDir, "v1.0")
	_ = dstVerDir

	// Pure rename & in-place rename (same parentId) with omitted conflict still return 409 (FILE-03.1).
	if r := callDrive("PATCH", "/api/v1/files/"+dotFile.s("id"), cookieA, strings.NewReader(`{"name":"report.txt"}`), jsonHdr); r.Code != 409 {
		t.Fatalf("pure rename collision expected 409, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/files/"+dotFile.s("id"), cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":"report.txt"}`, srcDir)), jsonHdr); r.Code != 409 {
		t.Fatalf("in-place rename with same parentId expected 409, got %d %s", r.Code, r.Body.String())
	}
	// Explicit conflict=fail returns 409; omitted conflict on copy defaults to auto-rename per FILE-04!
	if r := callDrive("POST", "/api/v1/files/"+srcDoc.s("id")+"/copy", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"conflict":"fail"}`, dstDir)), jsonHdr); r.Code != 409 {
		t.Fatalf("copy with conflict=fail expected 409, got %d %s", r.Code, r.Body.String())
	}
	// Copy into same folder with omitted conflict defaults to rename -> report (1).txt; dotfile produces .env (1).
	cpSame := callDrive("POST", "/api/v1/files/"+srcDoc.s("id")+"/copy", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q}`, srcDir)), jsonHdr)
	if cpSame.Code != 200 {
		t.Fatalf("copy same folder default rename: %d %s", cpSame.Code, cpSame.Body.String())
	}
	cpSameObj := decodeJSON(t, cpSame)
	if cpSameObj.s("name") != "report (1).txt" || cpSameObj.s("renamedFrom") != "report.txt" || readBytes(cookieA, cpSameObj.s("id")) != "NEW-CONTENT-1234" {
		t.Fatalf("unexpected same-folder default copy rename result: %v", cpSameObj)
	}
	cpDot := callDrive("POST", "/api/v1/files/"+dotFile.s("id")+"/copy", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"conflict":"rename"}`, srcDir)), jsonHdr)
	if cpDot.Code != 200 || decodeJSON(t, cpDot).s("name") != ".env (1)" {
		t.Fatalf("dotfile copy rename expected .env (1), got %d %s", cpDot.Code, cpDot.Body.String())
	}
	// Copy folder named v1.0 onto existing v1.0 with rename becomes v1.0 (1) and preserves children.
	cpDir := callDrive("POST", "/api/v1/files/"+verDir+"/copy", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"conflict":"rename"}`, dstDir)), jsonHdr)
	if cpDir.Code != 200 {
		t.Fatalf("folder copy rename: %d %s", cpDir.Code, cpDir.Body.String())
	}
	cpDirObj := decodeJSON(t, cpDir)
	if cpDirObj.s("name") != "v1.0 (1)" || cpDirObj.s("renamedFrom") != "v1.0" {
		t.Fatalf("folder copy rename expected v1.0 (1), got %v", cpDirObj)
	}
	if childCnt := d.one("select count(*) n from files where parent=$1 and name='inside.txt' and deleted is null", cpDirObj.s("id")).n("n"); childCnt != 1 {
		t.Fatalf("copied folder should preserve child inside.txt, got count=%d", childCnt)
	}

	// Copy with skip leaves destination and quota untouched.
	usedBeforeSkip := d.user("mc-a").n("used")
	cpSkip := callDrive("POST", "/api/v1/files/"+srcDoc.s("id")+"/copy", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"conflict":"skip"}`, dstDir)), jsonHdr)
	if cpSkip.Code != 200 {
		t.Fatalf("copy skip: %d %s", cpSkip.Code, cpSkip.Body.String())
	}
	cpSkipObj := decodeJSON(t, cpSkip)
	if !cpSkipObj.b("skipped") || cpSkipObj.s("conflictWith") != dstDoc.s("id") {
		t.Fatalf("copy skip expected skipped=true conflictWith=%s, got %v", dstDoc.s("id"), cpSkipObj)
	}
	if readBytes(cookieA, dstDoc.s("id")) != "OLD-V1" || d.user("mc-a").n("used") != usedBeforeSkip {
		t.Fatalf("copy skip must not alter destination or quota")
	}

	// Copy self-overwrite rejected with 400 invalid_target.
	if r := callDrive("POST", "/api/v1/files/"+srcDoc.s("id")+"/copy", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"conflict":"overwrite"}`, srcDir)), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "invalid_target" {
		t.Fatalf("copy self-overwrite expected 400 invalid_target, got %d %s", r.Code, r.Body.String())
	}

	// Partial batch copy with overwrite: file overwrites target creating v2, same-name folder fails 409, missing ID fails 404.
	cpBatchRec := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"copy","partial":true,"conflict":"overwrite","parentId":%q,"ids":[%q,%q,"no-such-id"]}`, dstDir, srcDoc.s("id"), verDir)), jsonHdr)
	if cpBatchRec.Code != 200 {
		t.Fatalf("partial batch copy overwrite: %d %s", cpBatchRec.Code, cpBatchRec.Body.String())
	}
	cpBatch := decodeJSON(t, cpBatchRec)
	cpSucc, cpFail, cpRes := cpBatch["succeeded"].([]any), cpBatch["failed"].([]any), cpBatch["results"].([]any)
	if len(cpSucc) != 1 || len(cpFail) != 2 || len(cpRes) != 1 {
		t.Fatalf("batch copy expected 1 succeeded, 2 failed, 1 result; got %v", cpBatch)
	}
	cpMeta := M(cpRes[0].(map[string]any))
	if !cpMeta.b("overwritten") || cpMeta.s("id") != dstDoc.s("id") || cpMeta.s("sourceId") != srcDoc.s("id") {
		t.Fatalf("unexpected batch copy overwrite meta: %v", cpMeta)
	}
	if readBytes(cookieA, dstDoc.s("id")) != "NEW-CONTENT-1234" || readBytes(cookieA, srcDoc.s("id")) != "NEW-CONTENT-1234" {
		t.Fatalf("copy overwrite must update destination while keeping source intact")
	}
	if vCnt := d.one("select count(*) n from versions where file=$1", dstDoc.s("id")).n("n"); vCnt != 2 {
		t.Fatalf("copy overwrite expected 2 versions on destination, got %d", vCnt)
	}
	if M(cpFail[0].(map[string]any))["status"] != float64(409) || M(cpFail[1].(map[string]any))["status"] != float64(404) {
		t.Fatalf("expected 409 for folder overwrite and 404 for missing ID, got %v", cpFail)
	}

	// 3. Move strategies: rename (+ undo back to original name), skip, and overwrite (tight quota, link revocation, folder_stats exact).
	mvSrc := mkdir(cookieTight, "", "MoveSrc")
	mvDst := mkdir(cookieTight, "", "MoveDst")
	fSrc1 := upload(cookieTight, mvSrc, "a.txt", []byte("0123456789")) // 10 B
	fDst1 := upload(cookieTight, mvDst, "a.txt", []byte("0123456789")) // 10 B
	fSrc2 := upload(cookieTight, mvSrc, "b.txt", []byte("ABCDEFGHIJKL")) // 12 B
	fDst2 := upload(cookieTight, mvDst, "b.txt", []byte("klmnopqr"))     // 8 B
	// Quota is 40 B and used is now 40 B (100% full!).
	if used := d.user("mc-tight").n("used"); used != 40 {
		t.Fatalf("tight user expected used=40, got %d", used)
	}
	// Copy at full quota must fail 507 quota without leaking nodes.
	if r := callDrive("POST", "/api/v1/files/"+fSrc1.s("id")+"/copy", cookieTight, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"conflict":"rename"}`, mvDst)), jsonHdr); r.Code != 507 || decodeJSON(t, r).s("code") != "quota" {
		t.Fatalf("copy over quota expected 507 quota, got %d %s", r.Code, r.Body.String())
	}

	// Move fSrc1 with conflict=skip keeps fSrc1 in mvSrc and fDst1 unchanged.
	mvSkipRec := callDrive("POST", "/api/v1/files/batch", cookieTight, strings.NewReader(fmt.Sprintf(`{"action":"move","partial":true,"conflict":"skip","items":[{"id":%q,"parentId":%q,"expectedParentId":%q}]}`, fSrc1.s("id"), mvDst, mvSrc)), jsonHdr)
	mvSkipRes := decodeJSON(t, mvSkipRec)["results"].([]any)
	if len(mvSkipRes) != 1 || !M(mvSkipRes[0].(map[string]any)).b("skipped") {
		t.Fatalf("move skip expected skipped=true, got %s", mvSkipRec.Body.String())
	}
	if cur := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fSrc1.s("id"), cookieTight, nil, nil)); cur.s("parentId") != mvSrc {
		t.Fatalf("skipped move must leave source in mvSrc, got %v", cur)
	}

	// Move fSrc1 with omitted conflict defaults to rename (FILE-04) -> a (1).txt!
	// First verify undo:true stops safely with 409 when a colliding a.txt appears in mvSrc (neither overwrites nor silently renames).
	mvRenRec := callDrive("POST", "/api/v1/files/batch", cookieTight, strings.NewReader(fmt.Sprintf(`{"action":"move","partial":true,"items":[{"id":%q,"parentId":%q,"expectedParentId":%q,"expectedName":"a.txt"}]}`, fSrc1.s("id"), mvDst, mvSrc)), jsonHdr)
	mvRenMeta := M(decodeJSON(t, mvRenRec)["results"].([]any)[0].(map[string]any))
	if mvRenMeta.s("name") != "a (1).txt" || mvRenMeta.s("renamedFrom") != "a.txt" || mvRenMeta.s("parentId") != mvDst {
		t.Fatalf("default move rename expected a (1).txt with renamedFrom=a.txt, got %v", mvRenMeta)
	}
	blockerFolder := mkdir(cookieTight, mvSrc, "a.txt")
	undoConflictRec := callDrive("POST", "/api/v1/files/batch", cookieTight, strings.NewReader(fmt.Sprintf(`{"action":"move","partial":true,"undo":true,"items":[{"id":%q,"parentId":%q,"name":%q,"expectedParentId":%q,"expectedName":%q,"expectedUpdatedAt":%q,"expectedVersionId":%q}]}`,
		mvRenMeta.s("id"), mvRenMeta.s("oldParentId"), mvRenMeta.s("renamedFrom"), mvRenMeta.s("parentId"), mvRenMeta.s("name"), mvRenMeta.s("updatedAt"), mvRenMeta.s("versionId"))), jsonHdr)
	undoConflict := decodeJSON(t, undoConflictRec)
	if len(undoConflict["succeeded"].([]any)) != 0 || len(undoConflict["failed"].([]any)) != 1 || M(undoConflict["failed"].([]any)[0].(map[string]any)).s("code") != "conflict" {
		t.Fatalf("move undo on name collision must fail 409 conflict without renaming or overwriting, got %v", undoConflict)
	}
	if cur := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fSrc1.s("id"), cookieTight, nil, nil)); cur.s("parentId") != mvDst || cur.s("name") != "a (1).txt" {
		t.Fatalf("failed move undo must leave moved file untouched in mvDst, got %v", cur)
	}
	if blk := decodeJSON(t, callDrive("GET", "/api/v1/files/"+blockerFolder, cookieTight, nil, nil)); blk.s("kind") != "folder" || blk.s("name") != "a.txt" {
		t.Fatalf("failed move undo must leave colliding item in mvSrc untouched, got %v", blk)
	}
	// Remove blocker folder -> undo:true succeeds and restores a.txt cleanly to mvSrc.
	if r := callDrive("DELETE", "/api/v1/files/"+blockerFolder, cookieTight, nil, nil); r.Code != 204 {
		t.Fatalf("remove blocker folder: %d", r.Code)
	}
	undoRenRec := callDrive("POST", "/api/v1/files/batch", cookieTight, strings.NewReader(fmt.Sprintf(`{"action":"move","partial":true,"undo":true,"items":[{"id":%q,"parentId":%q,"name":%q,"expectedParentId":%q,"expectedName":%q,"expectedUpdatedAt":%q,"expectedVersionId":%q}]}`,
		mvRenMeta.s("id"), mvRenMeta.s("oldParentId"), mvRenMeta.s("renamedFrom"), mvRenMeta.s("parentId"), mvRenMeta.s("name"), mvRenMeta.s("updatedAt"), mvRenMeta.s("versionId"))), jsonHdr)
	if len(decodeJSON(t, undoRenRec)["succeeded"].([]any)) != 1 {
		t.Fatalf("undo auto-renamed move failed: %s", undoRenRec.Body.String())
	}
	if cur := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fSrc1.s("id"), cookieTight, nil, nil)); cur.s("parentId") != mvSrc || cur.s("name") != "a.txt" {
		t.Fatalf("undo auto-renamed move expected a.txt in mvSrc, got %v", cur)
	}

	// Move fSrc2 onto fDst2 with conflict=overwrite at 100% full quota:
	// source link revoked, target link stays valid with new content, target has 2 versions, source removed, folder_stats exact!
	srcLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieTight, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, fSrc2.s("id"))), jsonHdr))
	dstLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieTight, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, fDst2.s("id"))), jsonHdr))
	mvOvrRec := callDrive("POST", "/api/v1/files/batch", cookieTight, strings.NewReader(fmt.Sprintf(`{"action":"move","partial":true,"conflict":"overwrite","items":[{"id":%q,"parentId":%q,"expectedParentId":%q,"expectedName":"b.txt"}]}`, fSrc2.s("id"), mvDst, mvSrc)), jsonHdr)
	if mvOvrRec.Code != 200 {
		t.Fatalf("move overwrite at full quota failed: %d %s", mvOvrRec.Code, mvOvrRec.Body.String())
	}
	mvOvr := decodeJSON(t, mvOvrRec)
	if mvOvr["revokedLinks"] != float64(1) {
		t.Fatalf("move overwrite expected revokedLinks=1, got %v", mvOvr)
	}
	ovrMeta := M(mvOvr["results"].([]any)[0].(map[string]any))
	if !ovrMeta.b("overwritten") || ovrMeta.s("id") != fDst2.s("id") || ovrMeta.s("sourceId") != fSrc2.s("id") {
		t.Fatalf("unexpected move overwrite meta: %v", ovrMeta)
	}
	if r := callDrive("GET", "/api/v1/files/"+fSrc2.s("id"), cookieTight, nil, nil); r.Code != 404 {
		t.Fatalf("overwritten source file should be removed, got %d", r.Code)
	}
	if readBytes(cookieTight, fDst2.s("id")) != "ABCDEFGHIJKL" {
		t.Fatalf("destination file expected overwritten content ABCDEFGHIJKL")
	}
	if vCnt := d.one("select count(*) n from versions where file=$1", fDst2.s("id")).n("n"); vCnt != 2 {
		t.Fatalf("destination file expected 2 versions after move overwrite, got %d", vCnt)
	}
	if d.user("mc-tight").n("used") != 40 {
		t.Fatalf("move overwrite net quota should remain 40 B, got %d", d.user("mc-tight").n("used"))
	}
	if pubSrc := callDrive("GET", "/api/v1/public/"+srcLink.s("token"), "", nil, nil); pubSrc.Code != 404 && pubSrc.Code != 410 {
		t.Fatalf("source share link must no longer be active after move overwrite, got %d", pubSrc.Code)
	}
	if pubDst := callDrive("GET", "/api/v1/public/"+dstLink.s("token")+"/download", "", nil, nil); pubDst.Code != 200 || pubDst.Body.String() != "ABCDEFGHIJKL" {
		t.Fatalf("destination share link must stay active with new content, got %d %q", pubDst.Code, pubDst.Body.String())
	}
	srcStats := d.one("select bytes,file_count from folder_stats where folder=$1", mvSrc)
	dstStats := d.one("select bytes,file_count from folder_stats where folder=$1", mvDst)
	if srcStats.n("bytes") != 10 || srcStats.n("file_count") != 1 || dstStats.n("bytes") != 22 || dstStats.n("file_count") != 2 {
		t.Fatalf("folder_stats mismatch after move overwrite: src=%v dst=%v", srcStats, dstStats)
	}
	_ = fDst1

	// 4. Shared scope boundary still rejects cross-scope move with 403 even when conflict=rename is passed.
	shRoot := mkdir(cookieA, "", "SharedScope")
	shFile := upload(cookieA, shRoot, "team.txt", []byte("team"))
	d.rows("insert into shares(id,file,uid,permission) values('sh-mc-b',$1,'mc-b','write')", shRoot)
	if r := callDrive("PATCH", "/api/v1/files/"+shFile.s("id"), cookieB, strings.NewReader(`{"parentId":"","conflict":"rename"}`), jsonHdr); r.Code != 403 {
		t.Fatalf("sharee cross-scope move with conflict=rename must still fail 403, got %d %s", r.Code, r.Body.String())
	}
}
