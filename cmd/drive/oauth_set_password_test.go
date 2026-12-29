// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"testing"
	"time"
)

func TestThirdPartyAccountFirstSetPassword(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-oauth-pw','oauthpw','OAuth User','',false,'','user',$1)", int64(64<<20))
	d.rows("insert into identities(provider,subject,uid) values('oauth2','sub-oauth-pw','u-oauth-pw')")
	tokCur := id()
	tokOther := id()
	d.rows("insert into sessions(id,digest,uid,agent,method,created,seen,renewed,expires) values('s-opw-cur',$1,'u-oauth-pw','test-cur','oauth2',now()-interval '1 hour',now(),now()-interval '15 minutes',now()+interval '7 days')", digest(tokCur))
	d.rows("insert into sessions(id,digest,uid,agent,method,created,seen,renewed,expires) values('s-opw-oth',$1,'u-oauth-pw','test-oth','oauth2',now()-interval '1 hour',now(),now(),now()+interval '7 days')", digest(tokOther))
	cookieCur := seal(tokCur)
	cookieOther := seal(tokOther)

	// 1. GET /me reports hasPassword=false for third-party passwordless account.
	me0 := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieCur, nil, nil))
	if me0.b("hasPassword") {
		t.Fatalf("passwordless oauth account expected hasPassword=false, got %v", me0)
	}

	// 2. Expired recent-auth window blocks first set-password with 403 reauth;
	//    /reauth without password or TOTP returns 403 reauth_method_required.
	if r := callDrive("POST", "/api/v1/me/password", cookieCur, jsonPayload(M{"newPassword": "OAuthFirstPwd!2026"}), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "reauth" {
		t.Fatalf("stale recentAuth expected 403 reauth, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/reauth", cookieCur, jsonPayload(M{}), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "reauth_method_required" {
		t.Fatalf("passwordless reauth without TOTP expected 403 reauth_method_required, got %d %s", r.Code, r.Body.String())
	}

	// 3. With TOTP enabled, passwordless user refreshes CR-06 recent auth via POST /reauth using TOTP code only.
	secret := "JBSWY3DPEHPK3PXP"
	d.rows("update users set totp=$2,last_step=-1 where id=$1", "u-oauth-pw", seal(secret))
	step := time.Now().Unix() / 30
	if r := callDrive("POST", "/api/v1/reauth", cookieCur, jsonPayload(M{"code": syntheticTOTPCode(t, secret, step-1)}), jsonHdr); r.Code != 204 {
		t.Fatalf("passwordless TOTP /reauth expected 204, got %d %s", r.Code, r.Body.String())
	}

	// 4. ACC-12.2: Passwordless account without email cannot set local password (400 email_required).
	if r := callDrive("POST", "/api/v1/me/password", cookieCur, jsonPayload(M{"newPassword": "OAuthFirstPwd!2026"}), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "email_required" {
		t.Fatalf("ACC-12.2 passwordless without email expected 400 email_required, got %d %s", r.Code, r.Body.String())
	}

	// 5. After adding email, first set-password succeeds, rotates current session, revokes other sessions,
	//    audits password-set, notifies user, and allows email + password sign-in (ACC-07.2).
	d.rows("update users set email='oauthpw@example.test',verified=true where id='u-oauth-pw'")
	setResp := callDrive("POST", "/api/v1/me/password", cookieCur, jsonPayload(M{"newPassword": "OAuthFirstPwd!2026"}), jsonHdr)
	if setResp.Code != 204 {
		t.Fatalf("ACC-07.2 first set-password expected 204, got %d %s", setResp.Code, setResp.Body.String())
	}
	rotCookie := extractDriveCookie(setResp)
	if rotCookie == "" || rotCookie == cookieCur {
		t.Fatalf("expected rotated drive cookie after setting password, got %q", rotCookie)
	}
	if r := callDrive("GET", "/api/v1/me", cookieOther, nil, nil); r.Code != 401 {
		t.Fatalf("other device session must be revoked after setting password, got %d", r.Code)
	}
	me1 := decodeJSON(t, callDrive("GET", "/api/v1/me", rotCookie, nil, nil))
	if !me1.b("hasPassword") {
		t.Fatalf("expected hasPassword=true after setting password, got %v", me1)
	}
	if d.one("select id from audit where actor='u-oauth-pw' and action='password-set'") == nil {
		t.Fatal("expected password-set audit record")
	}
	if d.one("select id from notifications where uid='u-oauth-pw' and message like '%本地密码%'") == nil {
		t.Fatal("expected security notification after setting password")
	}

	// 6. ACC-07.2: Can now sign in with email + newly set password (+ TOTP).
	l1 := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "oauthpw@example.test", "password": "OAuthFirstPwd!2026"}), jsonHdr)
	if l1.Code != 202 {
		t.Fatalf("email+password login with TOTP expected 202 challenge, got %d %s", l1.Code, l1.Body.String())
	}
	cid := decodeJSON(t, l1).s("challengeId")
	l2 := callDrive("POST", "/api/v1/login/totp", "", jsonPayload(M{"challengeId": cid, "code": syntheticTOTPCode(t, secret, step)}), jsonHdr)
	if l2.Code != 200 || extractDriveCookie(l2) == "" {
		t.Fatalf("ACC-07.2 email+password+TOTP login expected 200, got %d %s", l2.Code, l2.Body.String())
	}

	// 7. Once a password exists, POST /me/password without current password must be rejected with 403 invalid_password.
	if r := callDrive("POST", "/api/v1/me/password", rotCookie, jsonPayload(M{"newPassword": "AnotherStrong!2026"}), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "invalid_password" {
		t.Fatalf("subsequent password change without current password expected 403 invalid_password, got %d %s", r.Code, r.Body.String())
	}
}
