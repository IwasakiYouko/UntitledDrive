// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestPublicRegistrationDomainWhitelistAndApprovalFlow(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	superCookie := seedUserSession(d, "u-reg-sup", "superadmin", 64<<20)
	d.rows("update users set email='regsup@example.test',verified=true where id='u-reg-sup'")

	// 1. ACC-03.1: With public registration disabled, /register without invite is rejected.
	seedSceneProof(d, "register", "reg-off")
	if r := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username": "closeduser", "email": "closed@corp.test", "password": "ValidRegPwd!2026",
		"termsVersion": 0, "nonce": "reg-off", "answer": "0",
	}), jsonHdr); r.Code != 403 {
		t.Fatalf("ACC-03.1 closed public registration expected 403, got %d %s", r.Code, r.Body.String())
	}

	// 2. A4 auth settings reject invalid emailDomains (wildcards/full emails) and accept normalized list.
	authCfg := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/auth", superCookie, nil, nil))
	ver := authCfg.n("version")
	vals, _ := authCfg["values"].(map[string]any)
	vals["registration"] = true
	vals["approval"] = true
	vals["emailDomains"] = []string{"*.corp.test"}
	if r := callDrive("PATCH", "/api/v1/admin/settings/auth", superCookie, jsonPayload(M{"version": ver, "values": vals}), jsonHdr); r.Code != 400 {
		t.Fatalf("wildcard emailDomains expected 400, got %d %s", r.Code, r.Body.String())
	}
	vals["emailDomains"] = []string{"@Corp.Test", "partner.test", "corp.test"}
	saved := callDrive("PATCH", "/api/v1/admin/settings/auth", superCookie, jsonPayload(M{"version": ver, "values": vals}), jsonHdr)
	if saved.Code != 200 {
		t.Fatalf("valid emailDomains expected 200, got %d %s", saved.Code, saved.Body.String())
	}
	savedVals, _ := decodeJSON(t, saved)["values"].(map[string]any)
	gotDoms := extractAllowedEmailDomains(savedVals)
	if len(gotDoms) != 2 || gotDoms[0] != "corp.test" || gotDoms[1] != "partner.test" {
		t.Fatalf("expected deduplicated lowercase emailDomains [corp.test partner.test], got %v", gotDoms)
	}

	// 3. Public registration enforces whitelist (non-whitelisted & empty email rejected); invite bypasses public whitelist.
	seedSceneProof(d, "register", "reg-bad-dom")
	if r := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username": "outside1", "email": "outside@other.test", "password": "ValidRegPwd!2026",
		"termsVersion": 0, "nonce": "reg-bad-dom", "answer": "0",
	}), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "email_domain_not_allowed" {
		t.Fatalf("non-whitelisted domain expected 403 email_domain_not_allowed, got %d %s", r.Code, r.Body.String())
	}
	seedSceneProof(d, "register", "reg-empty-em")
	if r := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username": "noemail1", "email": "", "password": "ValidRegPwd!2026",
		"termsVersion": 0, "nonce": "reg-empty-em", "answer": "0",
	}), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "email_domain_not_allowed" {
		t.Fatalf("empty email with whitelist expected 403 email_domain_not_allowed, got %d %s", r.Code, r.Body.String())
	}

	invResp := callDrive("POST", "/api/v1/admin/invites", superCookie, jsonPayload(M{"maxUses": 1, "domain": "invited-only.test"}), jsonHdr)
	if invResp.Code != 200 {
		t.Fatalf("create invite expected 200, got %d %s", invResp.Code, invResp.Body.String())
	}
	invTok := decodeJSON(t, invResp).s("token")
	seedSceneProof(d, "register", "reg-inv-ok")
	if r := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username": "invguest", "email": "guest@invited-only.test", "password": "ValidRegPwd!2026",
		"invite": invTok, "termsVersion": 0, "nonce": "reg-inv-ok", "answer": "0",
	}), jsonHdr); r.Code != 200 || decodeJSON(t, r).s("status") != "active" {
		t.Fatalf("invited user must follow invite constraint not public whitelist, got %d %s", r.Code, r.Body.String())
	}

	// 4. Allowed domain public registration enters pending state, blocks login/upload, and notifies admins.
	seedSceneProof(d, "register", "reg-ok-pend")
	regOK := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username": "pendcorp", "email": "Alice@Corp.Test", "password": "ValidRegPwd!2026",
		"termsVersion": 0, "nonce": "reg-ok-pend", "answer": "0",
	}), jsonHdr)
	if regOK.Code != 200 {
		t.Fatalf("whitelisted public registration expected 200, got %d %s", regOK.Code, regOK.Body.String())
	}
	pendUser := decodeJSON(t, regOK)
	pendUID := pendUser.s("id")
	if pendUser.s("status") != "pending" {
		t.Fatalf("expected status=pending, got %v", pendUser)
	}
	if d.one("select id from notifications where uid='u-reg-sup' and message like '%pendcorp%'") == nil {
		t.Fatal("superadmin must receive notification for pending registration")
	}
	// Pending account password login returns 403 account_pending without issuing cookie.
	loginPend := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "pendcorp", "password": "ValidRegPwd!2026"}), jsonHdr)
	if loginPend.Code != 403 || decodeJSON(t, loginPend).s("code") != "account_pending" || extractDriveCookie(loginPend) != "" {
		t.Fatalf("pending login expected 403 account_pending without cookie, got %d %s", loginPend.Code, loginPend.Body.String())
	}

	// 5. ACC-03.3: Admin approves pending user -> active + in-app notification + best-effort email when SMTP enabled.
	smtpAddr, gotMails := startFakeLoopbackSMTP(t)
	t.Setenv("DRIVE_SMTP", smtpAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.test")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)

	appResp := callDrive("POST", "/api/v1/admin/users/"+pendUID+"/approve", superCookie, jsonPayload(M{}), jsonHdr)
	if appResp.Code != 200 || decodeJSON(t, appResp).s("status") != "active" {
		t.Fatalf("approve pending user expected 200 active, got %d %s", appResp.Code, appResp.Body.String())
	}
	if d.one("select id from notifications where uid=$1 and message like '%审核%'", pendUID) == nil {
		t.Fatal("ACC-03.3 approved user must receive in-app notification")
	}
	mails := gotMails()
	if len(mails) != 1 || !strings.Contains(mails[0].rcpt, "alice@corp.test") {
		t.Fatalf("ACC-03.3 approved user must receive approval email when SMTP enabled, got %+v", mails)
	}
	// Now approved user can log in normally.
	loginActive := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "pendcorp", "password": "ValidRegPwd!2026"}), jsonHdr)
	if loginActive.Code != 200 || extractDriveCookie(loginActive) == "" {
		t.Fatalf("approved user login expected 200 with cookie, got %d %s", loginActive.Code, loginActive.Body.String())
	}

	// 6. AUTH-01 L452: Disabled account returns uniform 401 credentials on wrong password, 403 account_disabled ONLY after correct password.
	d.rows("update users set status='disabled' where id=$1", pendUID)
	if r := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "pendcorp", "password": "WrongPassword!999"}), jsonHdr); r.Code != 401 || decodeJSON(t, r).s("code") != "credentials" {
		t.Fatalf("disabled account wrong password expected 401 credentials, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "pendcorp", "password": "ValidRegPwd!2026"}), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "account_disabled" {
		t.Fatalf("disabled account right password expected 403 account_disabled, got %d %s", r.Code, r.Body.String())
	}
}
