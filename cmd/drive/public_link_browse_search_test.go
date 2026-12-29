// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPublicLinkSharerNameSortSearchAndBoundary(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	ownerCookie := seedUserSession(d, "pub-own", "user", 64<<20)
	d.rows("update users set display_name='Alice Display',email='secret-owner@example.test',verified=true where id='pub-own'")

	// Create shared root folder inside a private parent folder, plus an outside sibling file.
	privParentID := decodeJSON(t, callDrive("POST", "/api/v1/folders", ownerCookie, jsonPayload(M{"name": "PrivateParent"}), jsonHdr)).s("id")
	outBody, outCT := multipartBody(t, privParentID, "outside_match.txt", []byte("secret-outside"))
	outFileID := decodeJSON(t, callDrive("POST", "/api/v1/files", ownerCookie, outBody, map[string]string{"Content-Type": outCT})).s("id")

	rootDirID := decodeJSON(t, callDrive("POST", "/api/v1/folders", ownerCookie, jsonPayload(M{"parentId": privParentID, "name": "ShareRoot"}), jsonHdr)).s("id")
	subDirID := decodeJSON(t, callDrive("POST", "/api/v1/folders", ownerCookie, jsonPayload(M{"parentId": rootDirID, "name": "SubDir"}), jsonHdr)).s("id")

	for _, f := range []struct {
		parent, name, body string
	}{
		{rootDirID, "zebra.txt", "z"},
		{rootDirID, "apple.txt", "a"},
		{rootDirID, "match_root.txt", "mr"},
		{subDirID, "nested_match.txt", "nm"},
	} {
		b, ct := multipartBody(t, f.parent, f.name, []byte(f.body))
		if r := callDrive("POST", "/api/v1/files", ownerCookie, b, map[string]string{"Content-Type": ct}); r.Code != 200 {
			t.Fatalf("upload %s expected 200, got %d %s", f.name, r.Code, r.Body.String())
		}
	}

	linkRec := callDrive("POST", "/api/v1/links", ownerCookie, jsonPayload(M{"fileId": rootDirID, "note": "public notes"}), jsonHdr)
	if linkRec.Code != 200 {
		t.Fatalf("create link expected 200, got %d %s", linkRec.Code, linkRec.Body.String())
	}
	tok := decodeJSON(t, linkRec).s("token")

	// 1. Root listing returns sharerName (only display name, no email/ownerId/private parent) and folder-first ASC name order.
	pubAsc := callDrive("GET", "/api/v1/public/"+tok, "", nil, nil)
	if pubAsc.Code != 200 {
		t.Fatalf("public GET expected 200, got %d %s", pubAsc.Code, pubAsc.Body.String())
	}
	rawBody := pubAsc.Body.String()
	if strings.Contains(rawBody, "secret-owner@example.test") || strings.Contains(rawBody, "pub-own") || strings.Contains(rawBody, "PrivateParent") {
		t.Fatalf("public share leaked private owner info or ancestor folder: %s", rawBody)
	}
	dataAsc := decodeJSON(t, pubAsc)
	if dataAsc.s("sharerName") != "Alice Display" {
		t.Fatalf("expected sharerName='Alice Display', got %q", dataAsc.s("sharerName"))
	}
	ascItems, _ := dataAsc["items"].([]any)
	wantAsc := []string{"SubDir", "apple.txt", "match_root.txt", "zebra.txt"}
	if len(ascItems) != len(wantAsc) {
		t.Fatalf("expected %d root items, got %d (%v)", len(wantAsc), len(ascItems), ascItems)
	}
	for i, want := range wantAsc {
		if got := M(ascItems[i].(map[string]any)).s("name"); got != want {
			t.Fatalf("ASC item[%d] expected %q, got %q", i, want, got)
		}
	}

	// 2. ?order=desc reverses names while keeping folders first.
	dataDesc := decodeJSON(t, callDrive("GET", "/api/v1/public/"+tok+"?order=desc", "", nil, nil))
	descItems, _ := dataDesc["items"].([]any)
	wantDesc := []string{"SubDir", "zebra.txt", "match_root.txt", "apple.txt"}
	for i, want := range wantDesc {
		if got := M(descItems[i].(map[string]any)).s("name"); got != want {
			t.Fatalf("DESC item[%d] expected %q, got %q", i, want, got)
		}
	}

	// 3. ?q=match searches recursively inside link root, returns relative path without ancestors above link root, and never exposes outside files.
	searchRec := callDrive("GET", "/api/v1/public/"+tok+"?q="+url.QueryEscape("match"), "", nil, nil)
	if searchRec.Code != 200 {
		t.Fatalf("public search expected 200, got %d %s", searchRec.Code, searchRec.Body.String())
	}
	if strings.Contains(searchRec.Body.String(), "outside_match.txt") || strings.Contains(searchRec.Body.String(), "PrivateParent") {
		t.Fatalf("public search leaked outside file or private ancestor: %s", searchRec.Body.String())
	}
	sItems, _ := decodeJSON(t, searchRec)["items"].([]any)
	if len(sItems) != 2 {
		t.Fatalf("expected 2 matches inside link root, got %d (%v)", len(sItems), sItems)
	}
	m0 := M(sItems[0].(map[string]any))
	m1 := M(sItems[1].(map[string]any))
	if m0.s("name") != "match_root.txt" || m0.s("path") != "" || m1.s("name") != "nested_match.txt" || m1.s("path") != "SubDir" {
		t.Fatalf("unexpected search results/paths: %v, %v", m0, m1)
	}

	// 4. LNK-10.1 boundary: forged parentId or fileId outside link root strictly returns 404; >100-rune query returns 400.
	if r := callDrive("GET", "/api/v1/public/"+tok+"?parentId="+privParentID, "", nil, nil); r.Code != 404 {
		t.Fatalf("forged outside parentId expected 404, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/public/"+tok+"?parentId="+privParentID+"&q=outside", "", nil, nil); r.Code != 404 {
		t.Fatalf("forged outside parentId+q expected 404, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/public/"+tok+"/download?fileId="+outFileID, "", nil, nil); r.Code != 404 {
		t.Fatalf("forged outside fileId download expected 404, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/public/"+tok+"?q="+strings.Repeat("a", 101), "", nil, nil); r.Code != 400 {
		t.Fatalf("overlong search query (>100 runes) expected 400, got %d", r.Code)
	}
}
