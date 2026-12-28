// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestFileWriteConflictIfMatchAndConflictCopy(t *testing.T) {
	_, d := setupDriveFixture(t)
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
}
