// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
)

func TestPublicShareExpired410Missing404AndUnlockPersistence(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieOwner := seedUserSession(d, "u-pub-st", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	body, ct := multipartBody(t, "", "guide.txt", []byte("public-ui-10-content"))
	f := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieOwner, body, map[string]string{"Content-Type": ct}))

	// 1. UI-10.1: Expired share link returns HTTP 410 gone with reason="expired" and exact expired hint.
	expLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieOwner, jsonPayload(M{
		"fileId": f.s("id"),
		"days":   1,
	}), jsonHdr))
	d.rows("update links set expires=now()-interval '1 minute' where id=$1", expLink.s("id"))
	expRec := callDrive("GET", "/api/v1/public/"+expLink.s("token"), "", nil, nil)
	if expRec.Code != 410 {
		t.Fatalf("expired public share expected 410, got %d %s", expRec.Code, expRec.Body.String())
	}
	expJSON := decodeJSON(t, expRec)
	if expJSON.s("code") != "gone" || expJSON.s("reason") != "expired" || !strings.Contains(expJSON.s("message"), "已过期") {
		t.Fatalf("expired public share payload mismatch: %v", expJSON)
	}

	// 2. Revoked link keeps 410 gone without reason="expired"; unknown token returns 404 not_found.
	revLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieOwner, jsonPayload(M{"fileId": f.s("id")}), jsonHdr))
	if r := callDrive("DELETE", "/api/v1/links/"+revLink.s("id"), cookieOwner, nil, nil); r.Code != 204 {
		t.Fatalf("revoke link expected 204, got %d", r.Code)
	}
	revRec := callDrive("GET", "/api/v1/public/"+revLink.s("token"), "", nil, nil)
	if revRec.Code != 410 || decodeJSON(t, revRec).s("code") != "gone" || decodeJSON(t, revRec).s("reason") == "expired" {
		t.Fatalf("revoked link expected 410 gone without reason=expired, got %d %s", revRec.Code, revRec.Body.String())
	}
	missRec := callDrive("GET", "/api/v1/public/nonexistent-token-ui10", "", nil, nil)
	if missRec.Code != 404 || decodeJSON(t, missRec).s("code") != "not_found" {
		t.Fatalf("missing link token expected 404 not_found, got %d %s", missRec.Code, missRec.Body.String())
	}

	// 3. UI-10.5: Password-protected link stays unlocked via link cookie after guest visits legal pages.
	pwLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieOwner, jsonPayload(M{
		"fileId":   f.s("id"),
		"password": "SharePassword123!",
	}), jsonHdr))
	pwTok := pwLink.s("token")
	if locked := callDrive("GET", "/api/v1/public/"+pwTok, "", nil, nil); locked.Code != 403 || decodeJSON(t, locked).s("code") != "password_required" {
		t.Fatalf("locked share expected 403 password_required, got %d %s", locked.Code, locked.Body.String())
	}
	unlockRec := callDrive("POST", "/api/v1/public/"+pwTok+"/unlock", "", jsonPayload(M{"password": "SharePassword123!"}), jsonHdr)
	if unlockRec.Code != 204 {
		t.Fatalf("unlock share expected 204, got %d %s", unlockRec.Code, unlockRec.Body.String())
	}
	linkCookie := ""
	for _, sc := range unlockRec.Result().Cookies() {
		if sc.Name == "link" {
			linkCookie = "link=" + sc.Value
		}
	}
	if linkCookie == "" {
		t.Fatal("unlock did not set link session cookie")
	}
	linkHeaders := map[string]string{"Cookie": linkCookie}
	for _, slug := range []string{"privacy", "terms", "about"} {
		pRec := callDrive("GET", "/api/v1/pages/"+slug, "", nil, linkHeaders)
		if pRec.Code != 200 {
			t.Fatalf("guest legal page %s expected 200, got %d %s", slug, pRec.Code, pRec.Body.String())
		}
		for _, sc := range pRec.Result().Cookies() {
			if sc.Name == "link" {
				t.Fatalf("guest legal page %s unexpectedly modified link cookie: %+v", slug, sc)
			}
		}
	}
	backRec := callDrive("GET", "/api/v1/public/"+pwTok, "", nil, linkHeaders)
	if backRec.Code != 200 {
		t.Fatalf("returning to unlocked share after viewing legal pages expected 200, got %d %s", backRec.Code, backRec.Body.String())
	}
	backJSON := decodeJSON(t, backRec)
	fileObj, _ := backJSON["file"].(map[string]any)
	if fileObj == nil || fileObj["name"] != "guide.txt" {
		t.Fatalf("returning to unlocked share expected file guide.txt, got %v", backJSON)
	}
}
