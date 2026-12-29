// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestFileRenamePreservesUpdatedAtAndShareLinks(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookie := seedUserSession(d, "u-ren-f3", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	body1, ct1 := multipartBody(t, "", "original.txt", []byte("hello-file-03"))
	f1 := decodeJSON(t, callDrive("POST", "/api/v1/files", cookie, body1, map[string]string{"Content-Type": ct1}))
	body2, ct2 := multipartBody(t, "", "existing.txt", []byte("other"))
	_ = decodeJSON(t, callDrive("POST", "/api/v1/files", cookie, body2, map[string]string{"Content-Type": ct2}))

	// Backdate updated timestamp by 2 hours so any accidental clock_timestamp() overwrite is immediately caught.
	d.rows("update files set updated='2025-01-02T03:04:05Z' where id=$1", f1.s("id"))
	before := decodeJSON(t, callDrive("GET", "/api/v1/files/"+f1.s("id"), cookie, nil, nil))
	origUpdated := before.s("updatedAt")
	origVer := before.s("versionId")

	// Create a public share link with direct download enabled before renaming (FILE-03.2).
	lnkRec := callDrive("POST", "/api/v1/links", cookie, jsonPayload(M{
		"fileId": f1.s("id"),
		"direct": true,
	}), jsonHdr)
	if lnkRec.Code != 200 {
		t.Fatalf("create link expected 200, got %d %s", lnkRec.Code, lnkRec.Body.String())
	}
	lnk := decodeJSON(t, lnkRec)
	tok := lnk.s("token")

	// 1. FILE-03.1: renaming to an existing sibling name returns 409 conflict.
	if dup := callDrive("PATCH", "/api/v1/files/"+f1.s("id"), cookie,
		strings.NewReader(`{"name":"existing.txt"}`),
		map[string]string{"Content-Type": "application/json", "If-Match": `"` + origVer + `"`}); dup.Code != 409 || decodeJSON(t, dup).s("code") != "conflict" {
		t.Fatalf("duplicate rename expected 409 conflict, got %d %s", dup.Code, dup.Body.String())
	}

	// 2. FILE-03: stale If-Match returns 409 modified.
	if stale := callDrive("PATCH", "/api/v1/files/"+f1.s("id"), cookie,
		strings.NewReader(`{"name":"renamed.txt"}`),
		map[string]string{"Content-Type": "application/json", "If-Match": `"stale-version"`}); stale.Code != 409 || decodeJSON(t, stale).s("code") != "modified" {
		t.Fatalf("stale If-Match rename expected 409 modified, got %d %s", stale.Code, stale.Body.String())
	}

	// 3. FILE-03: valid rename updates name while preserving updatedAt identically.
	renRec := callDrive("PATCH", "/api/v1/files/"+f1.s("id"), cookie,
		strings.NewReader(fmt.Sprintf(`{"name":"renamed-report.txt","expectedName":"original.txt","expectedParentId":"","expectedUpdatedAt":%q,"expectedVersionId":%q}`, origUpdated, origVer)),
		map[string]string{"Content-Type": "application/json", "If-Match": `"` + origVer + `"`})
	if renRec.Code != 200 {
		t.Fatalf("valid rename expected 200, got %d %s", renRec.Code, renRec.Body.String())
	}
	after := decodeJSON(t, renRec)
	if after.s("name") != "renamed-report.txt" {
		t.Fatalf("expected renamed-report.txt, got %q", after.s("name"))
	}
	if after.s("updatedAt") != origUpdated {
		t.Fatalf("FILE-03 rename must preserve updatedAt=%q, got %q", origUpdated, after.s("updatedAt"))
	}

	// 4. FILE-03.2: public share link and direct token remain valid and serve the updated name.
	pubRec := callDrive("GET", "/api/v1/public/"+tok, "", nil, nil)
	if pubRec.Code != 200 {
		t.Fatalf("public share after rename expected 200, got %d %s", pubRec.Code, pubRec.Body.String())
	}
	pubFile := M(decodeJSON(t, pubRec)["file"].(map[string]any))
	if pubFile.s("name") != "renamed-report.txt" {
		t.Fatalf("public share expected renamed-report.txt, got %q", pubFile.s("name"))
	}
	dirRec := callDrive("GET", "/d/"+tok, "", nil, nil)
	if dirRec.Code != 200 || dirRec.Body.String() != "hello-file-03" || !strings.Contains(dirRec.Header().Get("Content-Disposition"), "renamed-report.txt") {
		t.Fatalf("direct download after rename failed: code=%d cd=%q body=%q", dirRec.Code, dirRec.Header().Get("Content-Disposition"), dirRec.Body.String())
	}
}
