// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestAdm04MinPasswordLengthShareByNameAndEmailResetToggle(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	cookieSuper := seedUserSession(d, "u-a4-sup", "superadmin", 64<<20)
	cookieOwner := seedUserSession(d, "u-a4-own", "user", 64<<20)
	_ = seedUserSession(d, "u-a4-target", "user", 64<<20)
	d.rows("update users set email='target-a4@example.test',verified=true where id='u-a4-target'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Default auth settings expose minPasswordLength=10, shareByName=false, emailReset=true.
	authGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/auth", cookieSuper, nil, nil))
	vals, _ := authGet["values"].(map[string]any)
	if M(vals).n("minPasswordLength") != 10 || M(vals).b("shareByName") || !M(vals).b("emailReset") {
		t.Fatalf("unexpected default auth settings: %v", authGet)
	}
	ver := authGet.n("version")

	// 2. Reject invalid minPasswordLength (<10, >64, fractional, string), non-bool shareByName/emailReset,
	// and confirm real secret/password keys remain strictly blocked by sensitiveSettingKeyPattern.
	for _, badPatch := range []M{
		{"minPasswordLength": 9},
		{"minPasswordLength": 65},
		{"minPasswordLength": 12.5},
		{"minPasswordLength": "16"},
		{"password": "must-never-be-stored"},
		{"shareByName": "yes"},
		{"emailReset": "no"},
	} {
		if r := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, jsonPayload(M{"version": ver, "values": badPatch}), jsonHdr); r.Code != 400 {
			t.Fatalf("bad auth patch %v expected 400, got %d %s", badPatch, r.Code, r.Body.String())
		}
	}

	// 3. Raise minPasswordLength to 14 -> exposed on GET /site and enforced on register + password change.
	save1 := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, jsonPayload(M{"version": ver, "values": M{"minPasswordLength": 14}}), jsonHdr)
	if save1.Code != 200 {
		t.Fatalf("raise minPasswordLength=14 expected 200, got %d %s", save1.Code, save1.Body.String())
	}
	ver = decodeJSON(t, save1).n("version")
	if got := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil)).n("minPasswordLength"); got != 14 {
		t.Fatalf("GET /site minPasswordLength expected 14, got %d", got)
	}

	inv := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{"maxUses": 2}), jsonHdr))
	seedRegisterProof(d, "a4-pw-short")
	if r := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username":     "a4_short_pw",
		"email":        "a4short@example.test",
		"password":     "TwelveChars!", // 12 < 14
		"invite":       inv.s("token"),
		"nonce":        "a4-pw-short",
		"answer":       "0",
		"termsVersion": 0,
	}), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "password" {
		t.Fatalf("12-char password with min=14 expected 400 password, got %d %s", r.Code, r.Body.String())
	}
	seedRegisterProof(d, "a4-pw-ok")
	regOK := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username":     "a4_ok_pw",
		"email":        "a4ok@example.test",
		"password":     "FourteenChars!", // 14 >= 14
		"invite":       inv.s("token"),
		"nonce":        "a4-pw-ok",
		"answer":       "0",
		"termsVersion": 0,
	}), jsonHdr)
	if regOK.Code != 200 {
		t.Fatalf("14-char password with min=14 expected 200, got %d %s", regOK.Code, regOK.Body.String())
	}

	// 4. ADM-04 / SHR-01 shareByName: off blocks username lookup (allows verified email); on allows username lookup.
	dir := decodeJSON(t, callDrive("POST", "/api/v1/folders", cookieOwner, jsonPayload(M{"name": "a4-share-dir"}), jsonHdr))
	if r := callDrive("POST", "/api/v1/shares", cookieOwner, jsonPayload(M{"fileId": dir.s("id"), "username": "u-a4-target", "permission": "read"}), jsonHdr); r.Code != 404 {
		t.Fatalf("shareByName=false sharing by username expected 404, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/shares", cookieOwner, jsonPayload(M{"fileId": dir.s("id"), "email": "target-a4@example.test", "permission": "read"}), jsonHdr); r.Code != 200 {
		t.Fatalf("shareByName=false sharing by verified email expected 200, got %d %s", r.Code, r.Body.String())
	}
	save2 := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, jsonPayload(M{"version": ver, "values": M{"shareByName": true}}), jsonHdr)
	if save2.Code != 200 {
		t.Fatalf("enable shareByName expected 200, got %d %s", save2.Code, save2.Body.String())
	}
	ver = decodeJSON(t, save2).n("version")
	if !decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil)).b("shareByName") {
		t.Fatal("GET /site shareByName expected true")
	}
	if r := callDrive("POST", "/api/v1/shares", cookieOwner, jsonPayload(M{"fileId": dir.s("id"), "username": "u-a4-target", "permission": "write"}), jsonHdr); r.Code != 200 {
		t.Fatalf("shareByName=true sharing by username expected 200, got %d %s", r.Code, r.Body.String())
	}

	// 5. ADM-04.1: With SMTP on, disabling emailReset hides GET /site emailReset and rejects self-service /email/send reset (404),
	// while admin-issued one-time reset link still works.
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)
	if !decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil)).b("emailReset") {
		t.Fatal("GET /site emailReset expected true when SMTP enabled & emailReset=true")
	}
	save3 := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, jsonPayload(M{"version": ver, "values": M{"emailReset": false}}), jsonHdr)
	if save3.Code != 200 {
		t.Fatalf("disable emailReset expected 200, got %d %s", save3.Code, save3.Body.String())
	}
	if decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil)).b("emailReset") {
		t.Fatal("ADM-04.1 GET /site emailReset must be false when disabled")
	}
	seedSceneProof(d, "email", "a4-reset-off")
	if r := callDrive("POST", "/api/v1/email/send", "", jsonPayload(M{"email": "target-a4@example.test", "purpose": "reset", "nonce": "a4-reset-off", "answer": "0"}), jsonHdr); r.Code != 404 {
		t.Fatalf("ADM-04.1 /email/send reset when emailReset=false expected 404, got %d %s", r.Code, r.Body.String())
	}
	// Admin one-time reset link still succeeds (and obeys minPasswordLength=14).
	d.rows("update sessions set renewed=now() where uid='u-a4-sup'")
	rstRec := callDrive("POST", "/api/v1/admin/users/u-a4-target/reset", cookieSuper, jsonPayload(M{"reason": "adm04 test"}), jsonHdr)
	if rstRec.Code != 200 {
		t.Fatalf("issue admin reset link expected 200, got %d %s", rstRec.Code, rstRec.Body.String())
	}
	rst := decodeJSON(t, rstRec)
	rstTok := rst.s("token")
	if rstTok == "" {
		_, rstTok, _ = strings.Cut(rst.s("url"), "token=")
	}
	if r := callDrive("POST", "/api/v1/reset", "", jsonPayload(M{"token": rstTok, "password": "AdminResetPass14!"}), jsonHdr); r.Code != 204 {
		t.Fatalf("admin one-time reset link when emailReset=false expected 204, got %d %s", r.Code, r.Body.String())
	}
}
