// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestFileWriteConflictIfMatchAndConflictCopy(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "f7-a", "user", 64<<20)
	d.rows("update users set display_name=$2 where id=$1", "f7-a", "阳子测试")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	shaHex := func(b []byte) string {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}
	uploadMP := func(parentID, name string, payload []byte, conflict, ifMatch string) (int, M, string) {
		t.Helper()
		body, ct := multipartBody(t, parentID, name, payload)
		target := "/api/v1/files"
		if conflict != "" {
			target += "?conflict=" + conflict
		}
		hdrs := map[string]string{"Content-Type": ct}
		if ifMatch != "" {
			hdrs["If-Match"] = `"` + ifMatch + `"`
		}
		rec := callDrive("POST", target, cookieA, body, hdrs)
		var out M
		if rec.Body.Len() > 0 {
			out = decodeJSON(t, rec)
		}
		return rec.Code, out, rec.Body.String()
	}
	downloadBytes := func(fileID string) []byte {
		t.Helper()
		rec := callDrive("GET", "/api/v1/files/"+fileID+"/download", cookieA, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("download %s: %d %s", fileID, rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}

	// 1. Seed initial file report.txt (v1) and folder Docs; verify 409 returns conflictVersionId & conflictKind.
	v1Data := []byte("report-version-1-initial-content")
	code, v1Node, raw := uploadMP("", "report.txt", v1Data, "", "")
	if code != 200 {
		t.Fatalf("seed report.txt failed: %d %s", code, raw)
	}
	fileID := v1Node.s("id")
	v1Ver := v1Node.s("versionId")
	if fileID == "" || v1Ver == "" {
		t.Fatalf("missing id/versionId on initial upload: %v", v1Node)
	}

	code409, body409, raw409 := uploadMP("", "report.txt", []byte("dup"), "", "")
	if code409 != 409 || body409.s("conflictId") != fileID || body409.s("conflictKind") != "file" || body409.s("conflictVersionId") != v1Ver {
		t.Fatalf("expected 409 with conflictId/conflictKind/conflictVersionId, got %d %s", code409, raw409)
	}
	mkFolder := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"Docs"}`), jsonHdr)
	if mkFolder.Code != 200 {
		t.Fatalf("mkdir Docs: %d %s", mkFolder.Code, mkFolder.Body.String())
	}
	folderID := decodeJSON(t, mkFolder).s("id")
	codeFolder409, bodyFolder409, rawFolder409 := uploadMP("", "Docs", []byte("file-vs-folder"), "", "")
	if codeFolder409 != 409 || bodyFolder409.s("conflictId") != folderID || bodyFolder409.s("conflictKind") != "folder" {
		t.Fatalf("expected 409 conflictKind=folder, got %d %s", codeFolder409, rawFolder409)
	}

	// 2. FILE-07.1 Multipart overwrite from two tabs holding the same If-Match (v1):
	// Tab A overwrites cleanly (v1 -> v2); Tab B does NOT overwrite v2 and saves a conflict copy with complete content.
	tabAData := []byte("tab-A-updated-report-content-v2")
	tabBData := []byte("tab-B-concurrent-report-content-preserved")
	tabCData := []byte("tab-C-second-concurrent-conflict-copy")

	codeA, nodeA, rawA := uploadMP("", "report.txt", tabAData, "overwrite", v1Ver)
	if codeA != 200 || nodeA.s("id") != fileID || nodeA.b("conflictCopy") {
		t.Fatalf("Tab A matching If-Match expected clean overwrite on %s, got %d %s", fileID, codeA, rawA)
	}
	v2Ver := nodeA.s("versionId")
	if v2Ver == "" || v2Ver == v1Ver {
		t.Fatalf("Tab A overwrite expected new versionId != %s, got %v", v1Ver, nodeA)
	}

	codeB, nodeB, rawB := uploadMP("", "report.txt", tabBData, "overwrite", v1Ver)
	if codeB != 200 || !nodeB.b("conflictCopy") || nodeB.s("id") == fileID || nodeB.s("conflictOriginalId") != fileID || nodeB.s("conflictOriginalName") != "report.txt" {
		t.Fatalf("Tab B stale If-Match overwrite must create conflict copy, got %d %s", codeB, rawB)
	}
	ccPattern := regexp.MustCompile(`^report \(冲突副本 阳子测试 \d{4}-\d{2}-\d{2} \d{4}\)\.txt$`)
	if !ccPattern.MatchString(nodeB.s("name")) {
		t.Fatalf("unexpected FILE-07 conflict copy filename %q", nodeB.s("name"))
	}
	// Verify BOTH contents are completely intact!
	if got := downloadBytes(fileID); shaHex(got) != shaHex(tabAData) {
		t.Fatalf("original report.txt must keep Tab A content; got %q", string(got))
	}
	if got := downloadBytes(nodeB.s("id")); shaHex(got) != shaHex(tabBData) {
		t.Fatalf("conflict copy must hold Tab B content; got %q", string(got))
	}

	// Second stale overwrite in the same minute auto-deduplicates to a distinct conflict copy name.
	codeC, nodeC, rawC := uploadMP("", "report.txt", tabCData, "overwrite", v1Ver)
	if codeC != 200 || !nodeC.b("conflictCopy") || nodeC.s("id") == fileID || nodeC.s("id") == nodeB.s("id") || nodeC.s("name") == nodeB.s("name") {
		t.Fatalf("Tab C second conflict copy must deduplicate cleanly, got %d %s", codeC, rawC)
	}
	if got := downloadBytes(nodeC.s("id")); shaHex(got) != shaHex(tabCData) {
		t.Fatalf("second conflict copy content mismatch; got %q", string(got))
	}

	// 3. FILE-07.1 tus resumable overwrite from two tabs holding v2:
	// Both start tus sessions with conflict=overwrite & If-Match=v2; Tab A finishes first (v2 -> v3),
	// Tab B finishes second and saves a conflict copy with Upload-Conflict-Copy & Upload-Conflict-Name headers.
	tusA := []byte("tus-tab-A-content-v3-wins")
	tusB := []byte("tus-tab-B-content-saved-as-conflict-copy")
	createTus := func(payload []byte, conflict, ifMatch string) (int, string, M) {
		t.Helper()
		metaMap := map[string]string{"filename": "report.txt", "parentId": ""}
		if conflict != "" {
			metaMap["conflict"] = conflict
		}
		if ifMatch != "" {
			metaMap["ifMatch"] = ifMatch
		}
		hdrs := map[string]string{
			"Tus-Resumable":   "1.0.0",
			"Upload-Length":   fmt.Sprintf("%d", len(payload)),
			"Upload-Metadata": tusMeta(metaMap),
		}
		if ifMatch != "" {
			hdrs["If-Match"] = `"` + ifMatch + `"`
		}
		rec := callDrive("POST", "/api/upload/tus", cookieA, nil, hdrs)
		var out M
		if rec.Body.Len() > 0 {
			out = decodeJSON(t, rec)
		}
		return rec.Code, rec.Header().Get("Location"), out
	}

	cTA, locTA, _ := createTus(tusA, "overwrite", v2Ver)
	if cTA != 201 || locTA == "" {
		t.Fatalf("tus Tab A create failed: %d %s", cTA, locTA)
	}
	cTB, locTB, _ := createTus(tusB, "overwrite", v2Ver)
	if cTB != 201 || locTB == "" {
		t.Fatalf("tus Tab B create failed: %d %s", cTB, locTB)
	}

	patchTA := callDrive("PATCH", locTA, cookieA, bytes.NewReader(tusA), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	if patchTA.Code != 204 || patchTA.Header().Get("Upload-File-Id") != fileID || patchTA.Header().Get("Upload-Conflict-Copy") != "" {
		t.Fatalf("tus Tab A expected clean overwrite on %s, got %d %v", fileID, patchTA.Code, patchTA.Header())
	}
	v3Ver := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fileID, cookieA, nil, nil)).s("versionId")

	patchTB := callDrive("PATCH", locTB, cookieA, bytes.NewReader(tusB), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	ccTusID := patchTB.Header().Get("Upload-File-Id")
	ccTusNameEsc := patchTB.Header().Get("Upload-Conflict-Name")
	ccTusName, err := url.PathUnescape(ccTusNameEsc)
	if err != nil {
		t.Fatalf("unescape Upload-Conflict-Name %q: %v", ccTusNameEsc, err)
	}
	if patchTB.Code != 204 || ccTusID == "" || ccTusID == fileID || patchTB.Header().Get("Upload-Conflict-Copy") != "1" || !strings.Contains(ccTusName, "冲突副本 阳子测试") {
		t.Fatalf("tus Tab B stale If-Match must save conflict copy with headers, got %d %v", patchTB.Code, patchTB.Header())
	}
	if got := downloadBytes(fileID); shaHex(got) != shaHex(tusA) {
		t.Fatalf("original report.txt must keep tus Tab A content; got %q", string(got))
	}
	if got := downloadBytes(ccTusID); shaHex(got) != shaHex(tusB) {
		t.Fatalf("tus conflict copy must keep Tab B content; got %q", string(got))
	}

	// 4. Strict HTTP If-Match WITHOUT conflict=overwrite preserves 412 version semantics on both multipart and tus.
	strictMPCode, _, strictMPRaw := uploadMP("", "report.txt", []byte("strict-mp"), "", v1Ver)
	if strictMPCode != 412 {
		t.Fatalf("strict multipart If-Match without conflict=overwrite expected 412, got %d %s", strictMPCode, strictMPRaw)
	}
	strictTusRec := callDrive("POST", "/api/upload/tus", cookieA, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "0",
		"If-Match":        `"` + v1Ver + `"`,
		"Upload-Metadata": tusMeta(map[string]string{"filename": "report.txt", "parentId": ""}),
	})
	if strictTusRec.Code != 412 {
		t.Fatalf("strict tus If-Match without conflict=overwrite expected 412, got %d %s", strictTusRec.Code, strictTusRec.Body.String())
	}

	// 5. Rename & Move with stale If-Match return 409 modified; matching v3 succeeds.
	staleRename := callDrive("PATCH", "/api/v1/files/"+fileID, cookieA, strings.NewReader(`{"name":"renamed.txt"}`), map[string]string{
		"Content-Type": "application/json",
		"If-Match":     `"` + v1Ver + `"`,
	})
	if staleRename.Code != 409 {
		t.Fatalf("rename with stale If-Match expected 409, got %d %s", staleRename.Code, staleRename.Body.String())
	}
	staleMove := callDrive("PATCH", "/api/v1/files/"+fileID, cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q}`, folderID)), map[string]string{
		"Content-Type": "application/json",
		"If-Match":     `"` + v1Ver + `"`,
	})
	if staleMove.Code != 409 {
		t.Fatalf("move with stale If-Match expected 409, got %d %s", staleMove.Code, staleMove.Body.String())
	}
	okRename := callDrive("PATCH", "/api/v1/files/"+fileID, cookieA, strings.NewReader(`{"name":"report-final.txt"}`), map[string]string{
		"Content-Type": "application/json",
		"If-Match":     `"` + v3Ver + `"`,
	})
	if okRename.Code != 200 || decodeJSON(t, okRename).s("name") != "report-final.txt" {
		t.Fatalf("rename with current If-Match expected 200, got %d %s", okRename.Code, okRename.Body.String())
	}

	// 6. Quota enforcement on conflict copy leaves original intact and rejects with 507 quota.
	curUsed := d.user("f7-a").n("used")
	d.rows("update users set quota=$2 where id=$1", "f7-a", curUsed+5)
	overCode, _, overRaw := uploadMP("", "report-final.txt", bytes.Repeat([]byte("Q"), 64), "overwrite", v1Ver)
	if overCode != 507 {
		t.Fatalf("over-quota conflict copy expected 507, got %d %s", overCode, overRaw)
	}
	d.rows("update users set quota=$2 where id=$1", "f7-a", int64(64<<20))

	// 7. Filename edge cases: leading-dot, no-extension, unsafe actor chars, >255B stem truncation.
	fixedTime := time.Date(2026, 12, 28, 17, 45, 0, 0, time.UTC)
	if got := conflictCopyName(".env", "A/B\\C", fixedTime, 0); got != ".env (冲突副本 A B C 2026-12-28 1745)" {
		t.Fatalf("unexpected leading-dot conflict copy name: %q", got)
	}
	if got := conflictCopyName("Makefile", "///", fixedTime, 0); got != "Makefile (冲突副本 用户 2026-12-28 1745)" {
		t.Fatalf("unexpected fallback-actor conflict copy name: %q", got)
	}
	longName := strings.Repeat("文档", 100) + ".pdf"
	longCC := conflictCopyName(longName, "阳子", fixedTime, 0)
	if len(longCC) > 255 || !strings.HasSuffix(longCC, ".pdf") {
		t.Fatalf("long conflict copy name exceeded 255B or lost extension: len=%d %q", len(longCC), longCC)
	}
	// Multibyte stem smaller than 1 rune when ext consumes ~248B: must never emit leading space or >255B.
	extEdge := "😀." + strings.Repeat("a", 247)
	if got := safeRenameNode(extEdge, "file", 1); len(got) > 255 || !utf8.ValidString(got) || nameOK(got) != got {
		t.Fatalf("safeRenameNode multibyte ext-edge invalid: len=%d %q", len(got), got)
	}
	if got := conflictCopyName(extEdge, "阳子", fixedTime, 0); len(got) > 255 || !utf8.ValidString(got) || nameOK(got) != got {
		t.Fatalf("conflictCopyName multibyte ext-edge invalid: len=%d %q", len(got), got)
	}
	exact255 := strings.Repeat("中", 85)
	if nameOK(exact255) != exact255 {
		t.Fatalf("exact 255 UTF-8 byte CJK name must pass nameOK")
	}
	over256 := strings.Repeat("中", 84) + ".txt"
	if r := callDrive("POST", "/api/v1/folders", cookieA, jsonPayload(M{"parentId": "", "name": over256}), jsonHdr); r.Code != 400 {
		t.Fatalf("256 UTF-8 byte CJK+ext folder name expected 400 (no silent truncation), got %d %s", r.Code, r.Body.String())
	}
}

func TestTusConflictCopyReceiptRecoveryAndNoFilenameGuessing(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "f7r-a", "user", 64<<20)
	d.rows("update users set display_name=$2 where id=$1", "f7r-a", "阳子测试")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	shaHex := func(b []byte) string {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}
	downloadBytes := func(fileID string) []byte {
		t.Helper()
		rec := callDrive("GET", "/api/v1/files/"+fileID+"/download", cookieA, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("download %s: %d %s", fileID, rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	createTus := func(name string, payload []byte, conflict, ifMatch string) (string, string) {
		t.Helper()
		metaMap := map[string]string{"filename": name, "parentId": ""}
		if conflict != "" {
			metaMap["conflict"] = conflict
		}
		if ifMatch != "" {
			metaMap["ifMatch"] = ifMatch
		}
		hdrs := map[string]string{
			"Tus-Resumable":   "1.0.0",
			"Upload-Length":   fmt.Sprintf("%d", len(payload)),
			"Upload-Metadata": tusMeta(metaMap),
		}
		if ifMatch != "" {
			hdrs["If-Match"] = `"` + ifMatch + `"`
		}
		rec := callDrive("POST", "/api/upload/tus", cookieA, nil, hdrs)
		if rec.Code != 201 {
			t.Fatalf("create tus %q failed: %d %s", name, rec.Code, rec.Body.String())
		}
		loc := rec.Header().Get("Location")
		id := decodeJSON(t, rec).s("id")
		if loc == "" || id == "" {
			t.Fatalf("create tus missing loc/id: loc=%q id=%q", loc, id)
		}
		return loc, id
	}

	// Seed report.txt (V1) via multipart.
	v1Body, v1CT := multipartBody(t, "", "report.txt", []byte("receipt-v1-initial"))
	v1Rec := callDrive("POST", "/api/v1/files", cookieA, v1Body, map[string]string{"Content-Type": v1CT})
	if v1Rec.Code != 200 {
		t.Fatalf("seed report.txt: %d %s", v1Rec.Code, v1Rec.Body.String())
	}
	v1Node := decodeJSON(t, v1Rec)
	origID, v1Ver := v1Node.s("id"), v1Node.s("versionId")

	// 1. Sequential simulation of lost final tus PATCH response after mid-upload overwrite:
	// Both Tab A and Tab B hold If-Match=V1 with conflict=overwrite. Tab A commits V1->V2 first;
	// Tab B's final PATCH commits a conflict copy on server, then client recovers strictly from upload_receipts.
	tusAData := []byte("tus-tab-A-wins-v2-body")
	tusBData := []byte("tus-tab-B-lost-response-conflict-copy-body")
	locA, _ := createTus("report.txt", tusAData, "overwrite", v1Ver)
	locB, idB := createTus("report.txt", tusBData, "overwrite", v1Ver)

	patchA := callDrive("PATCH", locA, cookieA, bytes.NewReader(tusAData), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	if patchA.Code != 204 || patchA.Header().Get("Upload-File-Id") != origID || patchA.Header().Get("Upload-Conflict-Copy") != "" {
		t.Fatalf("Tab A overwrite failed: %d %v", patchA.Code, patchA.Header())
	}
	v2Ver := decodeJSON(t, callDrive("GET", "/api/v1/files/"+origID, cookieA, nil, nil)).s("versionId")

	// Tab B sends two chunks; final chunk commits on server and client simulates losing the 204 response.
	split := len(tusBData) / 2
	pB1 := callDrive("PATCH", locB, cookieA, bytes.NewReader(tusBData[:split]), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	if pB1.Code != 204 || pB1.Header().Get("Upload-File-Id") != "" {
		t.Fatalf("Tab B chunk 1 failed: %d %v", pB1.Code, pB1.Header())
	}
	pB2 := callDrive("PATCH", locB, cookieA, bytes.NewReader(tusBData[split:]), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": fmt.Sprintf("%d", split),
		"Content-Type":  "application/offset+octet-stream",
	})
	if pB2.Code != 204 {
		t.Fatalf("Tab B final chunk failed: %d %s", pB2.Code, pB2.Body.String())
	}

	// Verify authoritative persistence in upload_receipts (not guessed from filename).
	rcptRow := d.one("select file, conflict_copy, conflict_original_name, conflict_original_id from upload_receipts where id=$1", idB)
	if rcptRow == nil || !rcptRow.b("conflict_copy") || rcptRow.s("file") == "" || rcptRow.s("file") == origID ||
		rcptRow.s("conflict_original_name") != "report.txt" || rcptRow.s("conflict_original_id") != origID {
		t.Fatalf("upload_receipts missing authoritative conflict_copy metadata: %v", rcptRow)
	}
	ccID := rcptRow.s("file")
	ccName := d.one("select name from files where id=$1", ccID).s("name")
	if !strings.Contains(ccName, "冲突副本 阳子测试") {
		t.Fatalf("unexpected saved conflict copy name: %q", ccName)
	}

	// Recovery path A: HEAD /api/upload/tus/{id} (reconnect / auto-retry alignOffset).
	headRec := callDrive("HEAD", locB, cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	headName, err := url.PathUnescape(headRec.Header().Get("Upload-Conflict-Name"))
	if err != nil {
		t.Fatalf("unescape HEAD Upload-Conflict-Name: %v", err)
	}
	if headRec.Code != 200 ||
		headRec.Header().Get("Upload-Offset") != fmt.Sprintf("%d", len(tusBData)) ||
		headRec.Header().Get("Upload-Length") != fmt.Sprintf("%d", len(tusBData)) ||
		headRec.Header().Get("Upload-File-Id") != ccID ||
		headRec.Header().Get("Upload-Conflict-Copy") != "1" ||
		headName != ccName {
		t.Fatalf("HEAD receipt recovery mismatch: code=%d hdr=%v gotName=%q wantName=%q", headRec.Code, headRec.Header(), headName, ccName)
	}

	// Recovery path B: GET /api/upload/tus/{id} & GET /api/v1/uploads/{id} (page refresh / proxy fallback / cancel-verify).
	for _, target := range []string{locB, "/api/v1/uploads/" + idB} {
		hdrs := map[string]string{}
		if strings.HasPrefix(target, "/api/upload/tus/") {
			hdrs["Tus-Resumable"] = "1.0.0"
		}
		getRec := callDrive("GET", target, cookieA, nil, hdrs)
		if getRec.Code != 200 {
			t.Fatalf("GET receipt %s failed: %d %s", target, getRec.Code, getRec.Body.String())
		}
		getData := decodeJSON(t, getRec)
		getHdrName, err := url.PathUnescape(getRec.Header().Get("Upload-Conflict-Name"))
		if err != nil {
			t.Fatalf("unescape GET Upload-Conflict-Name on %s: %v", target, err)
		}
		if getRec.Header().Get("Upload-File-Id") != ccID ||
			getRec.Header().Get("Upload-Conflict-Copy") != "1" ||
			getHdrName != ccName ||
			getData.s("fileId") != ccID ||
			getData.n("offset") != int64(len(tusBData)) ||
			!getData.b("conflictCopy") ||
			getData.s("name") != ccName ||
			getData.s("conflictOriginalName") != "report.txt" ||
			getData.s("conflictOriginalId") != origID {
			t.Fatalf("GET receipt %s mismatch: hdr=%v body=%v", target, getRec.Header(), getData)
		}
	}

	// Recovery path C: Idempotent 0-byte PATCH at final offset returns 204 with authoritative headers.
	patchReplay := callDrive("PATCH", locB, cookieA, nil, map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": fmt.Sprintf("%d", len(tusBData)),
		"Content-Type":  "application/offset+octet-stream",
	})
	replayName, err := url.PathUnescape(patchReplay.Header().Get("Upload-Conflict-Name"))
	if err != nil {
		t.Fatalf("unescape replay PATCH Upload-Conflict-Name: %v", err)
	}
	if patchReplay.Code != 204 ||
		patchReplay.Header().Get("Upload-File-Id") != ccID ||
		patchReplay.Header().Get("Upload-Conflict-Copy") != "1" ||
		replayName != ccName {
		t.Fatalf("idempotent 0-byte PATCH receipt mismatch: code=%d hdr=%v", patchReplay.Code, patchReplay.Header())
	}

	// Recovery path D: Idempotent POST /api/v1/uploads/{id}/complete returns conflictCopy JSON & headers.
	compReplay := callDrive("POST", "/api/v1/uploads/"+idB+"/complete", cookieA, strings.NewReader("{}"), jsonHdr)
	if compReplay.Code != 200 {
		t.Fatalf("idempotent POST /complete failed: %d %s", compReplay.Code, compReplay.Body.String())
	}
	compData := decodeJSON(t, compReplay)
	if compReplay.Header().Get("Upload-File-Id") != ccID ||
		compReplay.Header().Get("Upload-Conflict-Copy") != "1" ||
		compData.s("id") != ccID ||
		compData.s("name") != ccName ||
		!compData.b("conflictCopy") ||
		compData.s("conflictOriginalName") != "report.txt" ||
		compData.s("conflictOriginalId") != origID {
		t.Fatalf("idempotent POST /complete mismatch: hdr=%v body=%v", compReplay.Header(), compData)
	}

	// Recovery path E: DELETE on completed receipt returns 409 WITHOUT leaking Upload-File-* or Upload-Conflict-* headers.
	delCompleted := callDrive("DELETE", locB, cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	if delCompleted.Code != 409 ||
		delCompleted.Header().Get("Upload-File-Id") != "" ||
		delCompleted.Header().Get("Upload-File-Name") != "" ||
		delCompleted.Header().Get("Upload-Conflict-Copy") != "" ||
		delCompleted.Header().Get("Upload-Conflict-Name") != "" {
		t.Fatalf("DELETE completed receipt expected clean 409 without leaked headers, got %d hdr=%v", delCompleted.Code, delCompleted.Header())
	}

	// Both files exist with exact content and zero duplicates.
	if n := d.one("select count(*) n from files where owner='f7r-a' and deleted is null").n("n"); n != 2 {
		t.Fatalf("expected exactly 2 live files (original + conflict copy), got %d", n)
	}
	if got := downloadBytes(origID); shaHex(got) != shaHex(tusAData) {
		t.Fatalf("original report.txt altered: got %q", string(got))
	}
	if got := downloadBytes(ccID); shaHex(got) != shaHex(tusBData) {
		t.Fatalf("conflict copy content altered: got %q", string(got))
	}

	// 2. Legacy non-tus /api/v1/uploads/{id}/complete conflict copy receipt recovery.
	legData := []byte("legacy-resumable-stale-if-match-conflict-copy")
	legCreate := callDrive("POST", "/api/v1/uploads", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":"","name":"report.txt","size":%d,"conflict":"overwrite","ifMatch":%q}`, len(legData), v1Ver)), jsonHdr)
	if legCreate.Code != 200 {
		t.Fatalf("legacy create failed: %d %s", legCreate.Code, legCreate.Body.String())
	}
	legID := decodeJSON(t, legCreate).s("id")
	if lp := callDrive("PATCH", "/api/v1/uploads/"+legID, cookieA, bytes.NewReader(legData), map[string]string{
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	}); lp.Code != 204 {
		t.Fatalf("legacy patch failed: %d %s", lp.Code, lp.Body.String())
	}
	legComp1 := callDrive("POST", "/api/v1/uploads/"+legID+"/complete", cookieA, strings.NewReader("{}"), jsonHdr)
	legComp2 := callDrive("POST", "/api/v1/uploads/"+legID+"/complete", cookieA, strings.NewReader("{}"), jsonHdr)
	if legComp1.Code != 200 || legComp2.Code != 200 {
		t.Fatalf("legacy complete / replay failed: %d / %d", legComp1.Code, legComp2.Code)
	}
	lc1, lc2 := decodeJSON(t, legComp1), decodeJSON(t, legComp2)
	if !lc1.b("conflictCopy") || !lc2.b("conflictCopy") || lc1.s("id") != lc2.s("id") || lc1.s("id") == origID ||
		legComp1.Header().Get("Upload-Conflict-Copy") != "1" || legComp2.Header().Get("Upload-Conflict-Copy") != "1" {
		t.Fatalf("legacy conflict copy complete/replay mismatch: c1=%v c2=%v h1=%v h2=%v", lc1, lc2, legComp1.Header(), legComp2.Header())
	}

	// 3. Negative control (no filename guessing): uploading a brand-new file whose literal name contains
	// "(冲突副本 ...)" MUST store conflict_copy=false and NEVER return conflict-copy flags on receipt recovery.
	lookalikeName := "notes (冲突副本 阳子测试 2026-12-28 1200).txt"
	lookalikeData := []byte("user-authored-file-with-conflict-like-name")
	locLook, idLook := createTus(lookalikeName, lookalikeData, "", "")
	pLook := callDrive("PATCH", locLook, cookieA, bytes.NewReader(lookalikeData), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	lookID := pLook.Header().Get("Upload-File-Id")
	if pLook.Code != 204 || lookID == "" || pLook.Header().Get("Upload-Conflict-Copy") != "" || pLook.Header().Get("Upload-Conflict-Name") != "" {
		t.Fatalf("lookalike fresh file must not be marked conflict copy on PATCH: code=%d hdr=%v", pLook.Code, pLook.Header())
	}
	if d.one("select conflict_copy from upload_receipts where id=$1", idLook).b("conflict_copy") {
		t.Fatal("lookalike fresh file stored conflict_copy=true in upload_receipts")
	}
	headLook := callDrive("HEAD", locLook, cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	if headLook.Code != 200 || headLook.Header().Get("Upload-File-Id") != lookID || headLook.Header().Get("Upload-Conflict-Copy") != "" || headLook.Header().Get("Upload-Conflict-Name") != "" {
		t.Fatalf("lookalike HEAD receipt falsely flagged conflict copy: %d hdr=%v", headLook.Code, headLook.Header())
	}
	getLook := callDrive("GET", locLook, cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	getLookData := decodeJSON(t, getLook)
	lookHdrName, err := url.PathUnescape(getLook.Header().Get("Upload-File-Name"))
	if err != nil {
		t.Fatalf("unescape lookalike Upload-File-Name: %v", err)
	}
	if getLook.Code != 200 || getLookData.b("conflictCopy") || getLookData.s("fileId") != lookID ||
		getLookData.s("name") != lookalikeName || getLookData.s("parentId") != "" || lookHdrName != lookalikeName ||
		getLook.Header().Get("Upload-Conflict-Copy") != "" {
		t.Fatalf("lookalike GET receipt mismatch: %d body=%v hdr=%v", getLook.Code, getLookData, getLook.Header())
	}
	compLook := callDrive("POST", "/api/v1/uploads/"+idLook+"/complete", cookieA, strings.NewReader("{}"), jsonHdr)
	compLookData := decodeJSON(t, compLook)
	if compLook.Code != 200 || compLookData.b("conflictCopy") || compLook.Header().Get("Upload-Conflict-Copy") != "" {
		t.Fatalf("lookalike POST /complete receipt falsely flagged conflict copy: %d body=%v hdr=%v", compLook.Code, compLookData, compLook.Header())
	}

	// 4. Clean matching overwrite via tus keeps conflict_copy=false on receipt recovery.
	cleanOverData := []byte("clean-matching-v2-to-v3-overwrite")
	locClean, idClean := createTus("report.txt", cleanOverData, "overwrite", v2Ver)
	pClean := callDrive("PATCH", locClean, cookieA, bytes.NewReader(cleanOverData), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	if pClean.Code != 204 || pClean.Header().Get("Upload-File-Id") != origID || pClean.Header().Get("Upload-Conflict-Copy") != "" {
		t.Fatalf("clean matching overwrite failed: %d hdr=%v", pClean.Code, pClean.Header())
	}
	getClean := callDrive("GET", "/api/v1/uploads/"+idClean, cookieA, nil, nil)
	getCleanData := decodeJSON(t, getClean)
	if getClean.Code != 200 || getCleanData.s("fileId") != origID || getCleanData.s("name") != "report.txt" || getCleanData.s("parentId") != "" || getCleanData.b("conflictCopy") || getClean.Header().Get("Upload-Conflict-Copy") != "" {
		t.Fatalf("clean matching overwrite receipt mismatch: %d body=%v hdr=%v", getClean.Code, getCleanData, getClean.Header())
	}

	// 5. Auto-renamed tus upload (conflict=rename) in subfolder: receipt returns actual saved filename & parentId
	// without duplicate version or double quota across repeated HEAD/GET/0-byte PATCH/POST /complete replays.
	mkSub := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"SubDocs"}`), jsonHdr)
	if mkSub.Code != 200 {
		t.Fatalf("mkdir SubDocs: %d %s", mkSub.Code, mkSub.Body.String())
	}
	subID := decodeJSON(t, mkSub).s("id")
	subSeedBody, subSeedCT := multipartBody(t, subID, "plan.txt", []byte("existing-plan-in-subfolder"))
	if sr := callDrive("POST", "/api/v1/files", cookieA, subSeedBody, map[string]string{"Content-Type": subSeedCT}); sr.Code != 200 {
		t.Fatalf("seed SubDocs/plan.txt: %d %s", sr.Code, sr.Body.String())
	}
	renData := []byte("auto-renamed-tus-payload-after-lost-response")
	renCreate := callDrive("POST", "/api/upload/tus", cookieA, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   fmt.Sprintf("%d", len(renData)),
		"Upload-Metadata": tusMeta(map[string]string{"filename": "plan.txt", "parentId": subID, "conflict": "rename"}),
	})
	if renCreate.Code != 201 {
		t.Fatalf("rename tus create failed: %d %s", renCreate.Code, renCreate.Body.String())
	}
	renLoc := renCreate.Header().Get("Location")
	renUpID := decodeJSON(t, renCreate).s("id")
	renPatch := callDrive("PATCH", renLoc, cookieA, bytes.NewReader(renData), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	renFileID := renPatch.Header().Get("Upload-File-Id")
	renPatchName, err := url.PathUnescape(renPatch.Header().Get("Upload-File-Name"))
	if err != nil {
		t.Fatalf("unescape rename Upload-File-Name: %v", err)
	}
	if renPatch.Code != 204 || renFileID == "" || renPatchName != "plan (1).txt" || renPatch.Header().Get("Upload-Conflict-Copy") != "" {
		t.Fatalf("auto-rename PATCH mismatch: code=%d hdr=%v name=%q", renPatch.Code, renPatch.Header(), renPatchName)
	}
	usedAfterRen := d.user("f7r-a").n("used")
	for _, target := range []string{renLoc, "/api/v1/uploads/" + renUpID} {
		hdrs := map[string]string{}
		if strings.HasPrefix(target, "/api/upload/tus/") {
			hdrs["Tus-Resumable"] = "1.0.0"
		}
		gr := callDrive("GET", target, cookieA, nil, hdrs)
		if gr.Code != 200 {
			t.Fatalf("GET auto-rename receipt %s: %d %s", target, gr.Code, gr.Body.String())
		}
		gd := decodeJSON(t, gr)
		hdrName, err := url.PathUnescape(gr.Header().Get("Upload-File-Name"))
		if err != nil {
			t.Fatalf("unescape GET Upload-File-Name on %s: %v", target, err)
		}
		if gd.s("fileId") != renFileID || gd.s("name") != "plan (1).txt" || gd.s("parentId") != subID || gd.b("conflictCopy") || hdrName != "plan (1).txt" {
			t.Fatalf("GET auto-rename receipt %s mismatch: body=%v hdr=%v", target, gd, gr.Header())
		}
	}
	if rp := callDrive("PATCH", renLoc, cookieA, nil, map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": fmt.Sprintf("%d", len(renData)),
		"Content-Type":  "application/offset+octet-stream",
	}); rp.Code != 204 || rp.Header().Get("Upload-File-Id") != renFileID {
		t.Fatalf("0-byte PATCH replay on renamed receipt failed: %d hdr=%v", rp.Code, rp.Header())
	}
	if rc := callDrive("POST", "/api/v1/uploads/"+renUpID+"/complete", cookieA, strings.NewReader("{}"), jsonHdr); rc.Code != 200 || decodeJSON(t, rc).s("id") != renFileID {
		t.Fatalf("POST /complete replay on renamed receipt failed: %d %s", rc.Code, rc.Body.String())
	}
	if vCnt := d.one("select count(*) n from versions where file=$1", renFileID).n("n"); vCnt != 1 {
		t.Fatalf("expected exactly 1 version on renamed file after receipt replays, got %d", vCnt)
	}
	if gotUsed := d.user("f7r-a").n("used"); gotUsed != usedAfterRen {
		t.Fatalf("quota changed across receipt replays: before=%d after=%d", usedAfterRen, gotUsed)
	}

	// 6. Shared-folder upload receipt scopes parentId/shareRootId safely (never exposing ancestor above share root)
	// and remains recoverable via GET even after another user overwrites the file to a newer version (POST /complete -> 409).
	cookieB := seedUserSession(d, "f7r-b", "user", 64<<20)
	mkPriv := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"PrivateAncestor"}`), jsonHdr)
	if mkPriv.Code != 200 {
		t.Fatalf("mkdir PrivateAncestor: %d %s", mkPriv.Code, mkPriv.Body.String())
	}
	privID := decodeJSON(t, mkPriv).s("id")
	mkShared := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":"SharedTeam"}`, privID)), jsonHdr)
	if mkShared.Code != 200 {
		t.Fatalf("mkdir SharedTeam: %d %s", mkShared.Code, mkShared.Body.String())
	}
	sharedID := decodeJSON(t, mkShared).s("id")
	d.rows("insert into shares(id,file,uid,permission) values('sh-f7r',$1,'f7r-b','write')", sharedID)

	shPayload := []byte("sharee-upload-lost-response-body")
	shCreate := callDrive("POST", "/api/upload/tus", cookieB, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   fmt.Sprintf("%d", len(shPayload)),
		"Upload-Metadata": tusMeta(map[string]string{"filename": "team-note.txt", "parentId": sharedID}),
	})
	if shCreate.Code != 201 {
		t.Fatalf("sharee tus create: %d %s", shCreate.Code, shCreate.Body.String())
	}
	shLoc := shCreate.Header().Get("Location")
	shUpID := decodeJSON(t, shCreate).s("id")
	shPatch := callDrive("PATCH", shLoc, cookieB, bytes.NewReader(shPayload), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	shFileID := shPatch.Header().Get("Upload-File-Id")
	if shPatch.Code != 204 || shFileID == "" {
		t.Fatalf("sharee tus patch: %d hdr=%v", shPatch.Code, shPatch.Header())
	}
	// Owner overwrites team-note.txt to a newer version before sharee recovers the receipt.
	owBody, owCT := multipartBody(t, sharedID, "team-note.txt", []byte("owner-newer-version-after-sharee-upload"))
	if owRec := callDrive("POST", "/api/v1/files?conflict=overwrite", cookieA, owBody, map[string]string{"Content-Type": owCT}); owRec.Code != 200 {
		t.Fatalf("owner overwrite team-note.txt: %d %s", owRec.Code, owRec.Body.String())
	}
	ownerUsedAfterOW := d.user("f7r-a").n("used")
	if staleComp := callDrive("POST", "/api/v1/uploads/"+shUpID+"/complete", cookieB, strings.NewReader("{}"), jsonHdr); staleComp.Code != 409 {
		t.Fatalf("expected 409 on POST /complete after newer version, got %d %s", staleComp.Code, staleComp.Body.String())
	}
	shGet := callDrive("GET", shLoc, cookieB, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	if shGet.Code != 200 {
		t.Fatalf("sharee GET receipt after newer version failed: %d %s", shGet.Code, shGet.Body.String())
	}
	shGetData := decodeJSON(t, shGet)
	if shGetData.s("fileId") != shFileID || shGetData.s("name") != "team-note.txt" || shGetData.s("parentId") != sharedID || shGetData.s("shareRootId") != sharedID || strings.Contains(shGet.Body.String(), privID) || strings.Contains(shGet.Body.String(), "PrivateAncestor") {
		t.Fatalf("sharee GET receipt scope/data mismatch: body=%v raw=%s", shGetData, shGet.Body.String())
	}
	if d.user("f7r-a").n("used") != ownerUsedAfterOW {
		t.Fatalf("owner quota changed on sharee receipt recovery: before=%d after=%d", ownerUsedAfterOW, d.user("f7r-a").n("used"))
	}

	// 7. Upload-File-Name wire encoding & single-decode contract across direct PATCH, HEAD, GET JSON, and POST /complete
	// for CJK (zh/ja), spaces, literal '+', literal '%2F', and 4-byte UTF-8 emoji.
	specialName := "测试 仕様書 a+b note%2F2026 📄🎉.txt"
	specialData := []byte("special-filename-wire-roundtrip")
	specLoc, specUpID := createTus(specialName, specialData, "", "")
	specPatch := callDrive("PATCH", specLoc, cookieA, bytes.NewReader(specialData), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	specFileID := specPatch.Header().Get("Upload-File-Id")
	specWire := specPatch.Header().Get("Upload-File-Name")
	wantWire := url.PathEscape(specialName)
	if specPatch.Code != 204 || specFileID == "" || specWire != wantWire ||
		!strings.Contains(specWire, "%20") || !strings.Contains(specWire, "a+b") || !strings.Contains(specWire, "note%252F2026") ||
		specPatch.Header().Get("Upload-Conflict-Copy") != "" {
		t.Fatalf("special filename PATCH wire mismatch: code=%d wire=%q want=%q hdr=%v", specPatch.Code, specWire, wantWire, specPatch.Header())
	}
	specHead := callDrive("HEAD", specLoc, cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	if specHead.Code != 200 || specHead.Header().Get("Upload-File-Id") != specFileID || specHead.Header().Get("Upload-File-Name") != wantWire {
		t.Fatalf("special filename HEAD mismatch: code=%d hdr=%v", specHead.Code, specHead.Header())
	}
	if decoded, err := url.PathUnescape(specHead.Header().Get("Upload-File-Name")); err != nil || decoded != specialName {
		t.Fatalf("special filename single-decode mismatch: err=%v decoded=%q want=%q", err, decoded, specialName)
	}
	for _, target := range []string{specLoc, "/api/v1/uploads/" + specUpID} {
		hdrs := map[string]string{}
		if strings.HasPrefix(target, "/api/upload/tus/") {
			hdrs["Tus-Resumable"] = "1.0.0"
		}
		gr := callDrive("GET", target, cookieA, nil, hdrs)
		gd := decodeJSON(t, gr)
		if gr.Code != 200 || gr.Header().Get("Upload-File-Name") != wantWire || gd.s("fileId") != specFileID || gd.s("name") != specialName || gd.b("conflictCopy") {
			t.Fatalf("special filename GET %s mismatch: code=%d hdr=%v body=%v", target, gr.Code, gr.Header(), gd)
		}
	}
	specComp := callDrive("POST", "/api/v1/uploads/"+specUpID+"/complete", cookieA, strings.NewReader("{}"), jsonHdr)
	specCompData := decodeJSON(t, specComp)
	if specComp.Code != 200 || specComp.Header().Get("Upload-File-Name") != wantWire || specCompData.s("id") != specFileID || specCompData.s("name") != specialName || specCompData.b("conflictCopy") {
		t.Fatalf("special filename POST /complete mismatch: code=%d hdr=%v body=%v", specComp.Code, specComp.Header(), specCompData)
	}
}

type syncHookReader struct {
	r      io.Reader
	onRead func()
	once   sync.Once
}

func (s *syncHookReader) Read(p []byte) (int, error) {
	if s.onRead != nil {
		s.once.Do(s.onRead)
	}
	return s.r.Read(p)
}

func TestFileWriteConflictConcurrentOverwrite(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "f7c-a", "user", 64<<20)
	d.rows("update users set display_name=$2 where id=$1", "f7c-a", "阳子测试")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	shaHex := func(b []byte) string {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}
	downloadBytes := func(fileID string) []byte {
		t.Helper()
		rec := callDrive("GET", "/api/v1/files/"+fileID+"/download", cookieA, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("download %s: %d %s", fileID, rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	callDriveWithLen := func(method, target string, body io.Reader, contentLen int64, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:8080"+target, body)
		req.ContentLength = contentLen
		if method != "GET" && method != "HEAD" && method != "OPTIONS" {
			if _, explicit := headers["Origin"]; !explicit {
				req.Header.Set("Origin", "http://127.0.0.1:8080")
			}
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		req.AddCookie(&http.Cookie{Name: "drive", Value: cookieA})
		rec := httptest.NewRecorder()
		serve(rec, req)
		return rec
	}

	// 1. Real HTTP concurrency on multipart overwrite (smallBatcher + production advisory lock):
	// Two independent POST /api/v1/files?conflict=overwrite requests carrying the same If-Match (V1)
	// synchronize inside serve()/batchUpload() before enqueuing so both requests genuinely overlap.
	t.Run("multipart_concurrent_overwrite", func(t *testing.T) {
		v1Buf, v1CT := multipartBody(t, "", "report.txt", []byte("concurrent-mp-initial-v1"))
		v1Rec := callDrive("POST", "/api/v1/files", cookieA, v1Buf, map[string]string{"Content-Type": v1CT})
		if v1Rec.Code != 200 {
			t.Fatalf("seed report.txt failed: %d %s", v1Rec.Code, v1Rec.Body.String())
		}
		v1Node := decodeJSON(t, v1Rec)
		origID, v1Ver := v1Node.s("id"), v1Node.s("versionId")

		payloads := [][]byte{
			[]byte("concurrent-mp-branch-alpha-001-complete"),
			[]byte("concurrent-mp-branch-beta-002-distinct-complete"),
		}
		rawBodies := make([][]byte, 2)
		cts := make([]string, 2)
		for i := 0; i < 2; i++ {
			buf, ct := multipartBody(t, "", "report.txt", payloads[i])
			rawBodies[i] = append([]byte(nil), buf.Bytes()...)
			cts[i] = ct
		}

		entered := make(chan struct{}, 2)
		release := make(chan struct{})
		var releaseOnce sync.Once
		unlock := func() { releaseOnce.Do(func() { close(release) }) }
		defer unlock()

		recs := make([]*httptest.ResponseRecorder, 2)
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				sr := &syncHookReader{
					r: bytes.NewReader(rawBodies[idx]),
					onRead: func() {
						entered <- struct{}{}
						<-release
					},
				}
				recs[idx] = callDriveWithLen("POST", "/api/v1/files?conflict=overwrite", sr, int64(len(rawBodies[idx])), map[string]string{
					"Content-Type": cts[idx],
					"If-Match":     `"` + v1Ver + `"`,
				})
			}(i)
		}

		for k := 0; k < 2; k++ {
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				unlock()
				wg.Wait()
				t.Fatalf("timed out waiting for both multipart overwrite requests to overlap (%d/2 entered)", k)
			}
		}
		unlock()
		wg.Wait()

		nodes := make([]M, 2)
		winnerIdx, ccIdx := -1, -1
		for i := 0; i < 2; i++ {
			if recs[i].Code != 200 {
				t.Fatalf("concurrent multipart request %d failed: %d %s", i, recs[i].Code, recs[i].Body.String())
			}
			nodes[i] = decodeJSON(t, recs[i])
			if nodes[i].b("conflictCopy") {
				if ccIdx != -1 {
					t.Fatalf("expected exactly one conflict copy, got two: %v and %v", nodes[ccIdx], nodes[i])
				}
				ccIdx = i
			} else {
				if winnerIdx != -1 {
					t.Fatalf("expected exactly one in-place overwrite winner, got two: %v and %v", nodes[winnerIdx], nodes[i])
				}
				winnerIdx = i
			}
		}
		if winnerIdx < 0 || ccIdx < 0 {
			t.Fatalf("expected 1 winner + 1 conflict copy, got winnerIdx=%d ccIdx=%d nodes=%v", winnerIdx, ccIdx, nodes)
		}

		winNode, ccNode := nodes[winnerIdx], nodes[ccIdx]
		if winNode.s("id") != origID || winNode.s("name") != "report.txt" || winNode.s("versionId") == "" || winNode.s("versionId") == v1Ver {
			t.Fatalf("winner node mismatch: origID=%s v1Ver=%s got=%v", origID, v1Ver, winNode)
		}
		ccID, ccName := ccNode.s("id"), ccNode.s("name")
		ccPattern := regexp.MustCompile(`^report \(冲突副本 阳子测试 \d{4}-\d{2}-\d{2} \d{4}\)\.txt$`)
		if ccID == "" || ccID == origID || ccNode.s("conflictOriginalId") != origID || ccNode.s("conflictOriginalName") != "report.txt" || !ccPattern.MatchString(ccName) {
			t.Fatalf("conflict copy node mismatch: origID=%s got=%v", origID, ccNode)
		}
		if liveN := d.one("select count(*) n from files where owner='f7c-a' and parent is null and kind='file' and deleted is null").n("n"); liveN != 2 {
			t.Fatalf("expected exactly 2 live files (original + 1 conflict copy), got %d", liveN)
		}
		if got := downloadBytes(origID); shaHex(got) != shaHex(payloads[winnerIdx]) {
			t.Fatalf("original file bytes mismatch winner payload[%d]: got=%q want=%q", winnerIdx, string(got), string(payloads[winnerIdx]))
		}
		if got := downloadBytes(ccID); shaHex(got) != shaHex(payloads[ccIdx]) {
			t.Fatalf("conflict copy bytes mismatch loser payload[%d]: got=%q want=%q", ccIdx, string(got), string(payloads[ccIdx]))
		}
		if vCnt := d.one("select count(*) n from versions where file=$1", origID).n("n"); vCnt != 2 {
			t.Fatalf("original file expected 2 versions (v1 + winner v2), got %d", vCnt)
		}
		if vCnt := d.one("select count(*) n from versions where file=$1", ccID).n("n"); vCnt != 1 {
			t.Fatalf("conflict copy expected 1 version, got %d", vCnt)
		}
	})

	// 2. Real HTTP concurrency on tus overwrite (production advisory lock 915277 contention):
	// Two independent tus sessions holding the same If-Match (V1) submit their final PATCH concurrently;
	// whichever request acquires pg_advisory_xact_lock(915277) first pauses at its body reader until
	// pg_locks confirms the second request is actively waiting on lock 915277 (proving true overlap without presupposing winner).
	t.Run("tus_concurrent_overwrite", func(t *testing.T) {
		mkDir := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"TusConcurrent"}`), jsonHdr)
		if mkDir.Code != 200 {
			t.Fatalf("mkdir TusConcurrent: %d %s", mkDir.Code, mkDir.Body.String())
		}
		subID := decodeJSON(t, mkDir).s("id")

		v1Buf, v1CT := multipartBody(t, subID, "tus-report.txt", []byte("concurrent-tus-initial-v1"))
		v1Rec := callDrive("POST", "/api/v1/files", cookieA, v1Buf, map[string]string{"Content-Type": v1CT})
		if v1Rec.Code != 200 {
			t.Fatalf("seed tus-report.txt failed: %d %s", v1Rec.Code, v1Rec.Body.String())
		}
		v1Node := decodeJSON(t, v1Rec)
		origID, v1Ver := v1Node.s("id"), v1Node.s("versionId")

		payloads := [][]byte{
			[]byte("concurrent-tus-branch-alpha-001-complete"),
			[]byte("concurrent-tus-branch-beta-002-distinct-complete"),
		}
		locs := make([]string, 2)
		for i := 0; i < 2; i++ {
			createRec := callDrive("POST", "/api/upload/tus", cookieA, nil, map[string]string{
				"Tus-Resumable": "1.0.0",
				"Upload-Length": fmt.Sprintf("%d", len(payloads[i])),
				"If-Match":      `"` + v1Ver + `"`,
				"Upload-Metadata": tusMeta(map[string]string{
					"filename": "tus-report.txt",
					"parentId": subID,
					"conflict": "overwrite",
					"ifMatch":  v1Ver,
				}),
			})
			if createRec.Code != 201 {
				t.Fatalf("create tus %d failed: %d %s", i, createRec.Code, createRec.Body.String())
			}
			locs[i] = createRec.Header().Get("Location")
		}

		ready := make(chan struct{}, 2)
		start := make(chan struct{})
		winnerInBody := make(chan struct{}, 1)
		releaseWinner := make(chan struct{})
		var firstHolder sync.Once
		var releaseOnce sync.Once
		unlockWinner := func() { releaseOnce.Do(func() { close(releaseWinner) }) }
		defer unlockWinner()

		recs := make([]*httptest.ResponseRecorder, 2)
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				sr := &syncHookReader{
					r: bytes.NewReader(payloads[idx]),
					onRead: func() {
						firstHolder.Do(func() {
							winnerInBody <- struct{}{}
							<-releaseWinner
						})
					},
				}
				ready <- struct{}{}
				<-start
				recs[idx] = callDriveWithLen("PATCH", locs[idx], sr, int64(len(payloads[idx])), map[string]string{
					"Tus-Resumable": "1.0.0",
					"Upload-Offset": "0",
					"Content-Type":  "application/offset+octet-stream",
				})
			}(i)
		}

		<-ready
		<-ready
		close(start)

		select {
		case <-winnerInBody:
		case <-time.After(3 * time.Second):
			unlockWinner()
			wg.Wait()
			t.Fatal("timed out waiting for first tus PATCH to enter body read under production lock")
		}

		sawContention := false
		deadline := time.Now().Add(3 * time.Second)
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for !sawContention && time.Now().Before(deadline) {
			row := d.one("select count(*) n from pg_catalog.pg_locks where database=(select oid from pg_catalog.pg_database where datname=current_database()) and locktype='advisory' and classid=0::oid and objid=915277::oid and objsubid=1 and not granted")
			if row != nil && row.n("n") >= 1 {
				sawContention = true
				break
			}
			<-ticker.C
		}
		unlockWinner()
		wg.Wait()

		if !sawContention {
			t.Fatal("second concurrent tus PATCH was not observed contending on production advisory lock 915277")
		}

		winnerIdx, ccIdx := -1, -1
		for i := 0; i < 2; i++ {
			if recs[i].Code != 204 {
				t.Fatalf("concurrent tus PATCH %d failed: %d %s", i, recs[i].Code, recs[i].Body.String())
			}
			if recs[i].Header().Get("Upload-Conflict-Copy") == "1" {
				if ccIdx != -1 {
					t.Fatalf("expected exactly one tus conflict copy, got two: hdr0=%v hdr1=%v", recs[0].Header(), recs[1].Header())
				}
				ccIdx = i
			} else {
				if winnerIdx != -1 {
					t.Fatalf("expected exactly one tus overwrite winner, got two: hdr0=%v hdr1=%v", recs[0].Header(), recs[1].Header())
				}
				winnerIdx = i
			}
		}
		if winnerIdx < 0 || ccIdx < 0 {
			t.Fatalf("expected 1 tus winner + 1 conflict copy, got winnerIdx=%d ccIdx=%d", winnerIdx, ccIdx)
		}

		winHdr, ccHdr := recs[winnerIdx].Header(), recs[ccIdx].Header()
		if winHdr.Get("Upload-File-Id") != origID || winHdr.Get("Upload-Conflict-Copy") != "" || winHdr.Get("Upload-Conflict-Name") != "" {
			t.Fatalf("tus winner headers mismatch: origID=%s hdr=%v", origID, winHdr)
		}
		ccID := ccHdr.Get("Upload-File-Id")
		ccName, err := url.PathUnescape(ccHdr.Get("Upload-Conflict-Name"))
		if err != nil {
			t.Fatalf("unescape tus conflict copy name: %v", err)
		}
		ccPattern := regexp.MustCompile(`^tus-report \(冲突副本 阳子测试 \d{4}-\d{2}-\d{2} \d{4}\)\.txt$`)
		if ccID == "" || ccID == origID || !ccPattern.MatchString(ccName) {
			t.Fatalf("tus conflict copy headers mismatch: origID=%s ccID=%s ccName=%q hdr=%v", origID, ccID, ccName, ccHdr)
		}
		if dbName := d.one("select name from files where id=$1", ccID).s("name"); dbName != ccName {
			t.Fatalf("tus conflict copy header name %q != DB name %q", ccName, dbName)
		}
		if liveN := d.one("select count(*) n from files where owner='f7c-a' and parent=$1 and kind='file' and deleted is null", subID).n("n"); liveN != 2 {
			t.Fatalf("expected exactly 2 live files in TusConcurrent (original + 1 conflict copy), got %d", liveN)
		}
		if got := downloadBytes(origID); shaHex(got) != shaHex(payloads[winnerIdx]) {
			t.Fatalf("tus original bytes mismatch winner payload[%d]: got=%q want=%q", winnerIdx, string(got), string(payloads[winnerIdx]))
		}
		if got := downloadBytes(ccID); shaHex(got) != shaHex(payloads[ccIdx]) {
			t.Fatalf("tus conflict copy bytes mismatch loser payload[%d]: got=%q want=%q", ccIdx, string(got), string(payloads[ccIdx]))
		}

		// Verify completion receipts match each request's actual outcome.
		winRcpt := decodeJSON(t, callDrive("GET", locs[winnerIdx], cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"}))
		if winRcpt.s("fileId") != origID || winRcpt.b("conflictCopy") {
			t.Fatalf("winner receipt mismatch: %v", winRcpt)
		}
		ccRcpt := decodeJSON(t, callDrive("GET", locs[ccIdx], cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"}))
		if ccRcpt.s("fileId") != ccID || !ccRcpt.b("conflictCopy") || ccRcpt.s("name") != ccName || ccRcpt.s("conflictOriginalId") != origID || ccRcpt.s("conflictOriginalName") != "tus-report.txt" {
			t.Fatalf("conflict copy receipt mismatch: %v", ccRcpt)
		}
	})
}
