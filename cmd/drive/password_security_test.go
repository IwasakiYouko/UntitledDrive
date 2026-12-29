// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func extractDriveCookie(rec *httptest.ResponseRecorder) string {
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == "drive" {
			return ck.Value
		}
	}
	return ""
}

func jsonPayload(v any) *bytes.Reader {
	b, _ := json.Marshal(v)
	return bytes.NewReader(b)
}

func TestPasswordChangeAndResetSecurityLifecycle(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	oldPwd := "InitialStrong!2026"
	newPwd := "RotatedStrong!2027"
	resetPwd := "AdminResetPwd!2028"

	d.rows("insert into users(id,username,display_name,password,role,quota) values($1,$2,$3,$4,'user',$5)",
		"u-pw", "alicepw", "Alice PW", passwordOp(oldPwd, ""), int64(64<<20))
	tok1 := id()
	tok2 := id()
	d.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,$3,'password','dev-1',now()+interval '1 hour')", id(), digest(tok1), "u-pw")
	d.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,$3,'password','dev-2',now()+interval '1 hour')", id(), digest(tok2), "u-pw")
	cookieDev1 := seal(tok1)
	cookieDev2 := seal(tok2)

	cookieSuper := seedUserSession(d, "u-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "u-admin", "admin", 64<<20)
	_ = seedUserSession(d, "u-admin2", "admin", 64<<20)

	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Wrong current password -> 403 invalid_password and increments AUTH-02 login_attempts.
	badCur := callDrive("POST", "/api/v1/me/password", cookieDev1,
		jsonPayload(M{"password": "WrongPassword!999", "newPassword": newPwd}), jsonHdr)
	if badCur.Code != 403 || decodeJSON(t, badCur).s("code") != "invalid_password" {
		t.Fatalf("wrong current password expected 403 invalid_password, got %d %s", badCur.Code, badCur.Body.String())
	}
	if att := d.one("select failures from login_attempts where subject=$1", "u-pw"); att == nil || att.n("failures") != 1 {
		t.Fatalf("wrong current password must increment AUTH-02 login_attempts, got %v", att)
	}

	// 2. Same new password as current -> 400 password_same; existing sessions remain intact.
	sameRec := callDrive("POST", "/api/v1/me/password", cookieDev1,
		jsonPayload(M{"password": oldPwd, "newPassword": oldPwd}), jsonHdr)
	if sameRec.Code != 400 || decodeJSON(t, sameRec).s("code") != "password_same" {
		t.Fatalf("same password expected 400 password_same, got %d %s", sameRec.Code, sameRec.Body.String())
	}
	if meStill := callDrive("GET", "/api/v1/me", cookieDev2, nil, nil); meStill.Code != 200 {
		t.Fatalf("rejected same-password change must keep sessions alive, got %d", meStill.Code)
	}

	// 3. Valid password change: rotates current session ID/cookie, revokes old current & other sessions,
	//    writes password-change audit + security notification, clears login_attempts.
	chg := callDrive("POST", "/api/v1/me/password", cookieDev1,
		jsonPayload(M{"password": oldPwd, "newPassword": newPwd}), jsonHdr)
	if chg.Code != 204 {
		t.Fatalf("valid password change expected 204, got %d %s", chg.Code, chg.Body.String())
	}
	rotatedCookie := extractDriveCookie(chg)
	if rotatedCookie == "" || rotatedCookie == cookieDev1 {
		t.Fatalf("expected rotated non-empty drive cookie differing from old session")
	}
	if oldCheck := callDrive("GET", "/api/v1/me", cookieDev1, nil, nil); oldCheck.Code != 401 {
		t.Fatalf("old current session cookie must be invalidated after rotation, got %d", oldCheck.Code)
	}
	if dev2Check := callDrive("GET", "/api/v1/me", cookieDev2, nil, nil); dev2Check.Code != 401 {
		t.Fatalf("other device session must be revoked after password change, got %d", dev2Check.Code)
	}
	if curCheck := callDrive("GET", "/api/v1/me", rotatedCookie, nil, nil); curCheck.Code != 200 {
		t.Fatalf("rotated current session must remain signed in, got %d %s", curCheck.Code, curCheck.Body.String())
	}
	sessRes := callDrive("GET", "/api/v1/sessions", rotatedCookie, nil, nil)
	if sessRes.Code != 200 {
		t.Fatalf("GET /sessions after password change failed: %d %s", sessRes.Code, sessRes.Body.String())
	}
	sessItems, _ := decodeJSON(t, sessRes)["items"].([]any)
	if len(sessItems) != 1 {
		t.Fatalf("expected exactly 1 rotated session remaining, got %d", len(sessItems))
	}
	if d.one("select id from audit where action='password-change' and target=$1", "u-pw") == nil {
		t.Fatalf("expected password-change audit record")
	}
	if d.one("select id from notifications where uid=$1 and message like '%密码已修改%'", "u-pw") == nil {
		t.Fatalf("expected security notification for password change")
	}
	if d.one("select failures from login_attempts where subject=$1", "u-pw") != nil {
		t.Fatalf("expected login_attempts cleared after successful password change")
	}

	// Verify old password fails login and new password succeeds.
	if badLogin := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "alicepw", "password": oldPwd}), jsonHdr); badLogin.Code != 401 {
		t.Fatalf("old password login must fail 401, got %d", badLogin.Code)
	}
	goodLogin := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "alicepw", "password": newPwd}), jsonHdr)
	if goodLogin.Code != 200 {
		t.Fatalf("new password login expected 200, got %d %s", goodLogin.Code, goodLogin.Body.String())
	}

	// 4. AUTH-09 admin reset link: role hierarchy, >200-char reason rejected, superseding old link,
	//    15-minute expiry, audit with reason, single-use 410 on reuse/superseded, revokes all sessions.
	if forbid := callDrive("POST", "/api/v1/admin/users/u-admin2/reset", cookieAdmin, jsonPayload(M{"reason": "test"}), jsonHdr); forbid.Code != 403 {
		t.Fatalf("ordinary admin issuing reset for admin expected 403, got %d %s", forbid.Code, forbid.Body.String())
	}
	if tooLong := callDrive("POST", "/api/v1/admin/users/u-pw/reset", cookieSuper, jsonPayload(M{"reason": strings.Repeat("因", 201)}), jsonHdr); tooLong.Code != 400 {
		t.Fatalf("reason > 200 runes expected 400, got %d %s", tooLong.Code, tooLong.Body.String())
	}
	iss1 := callDrive("POST", "/api/v1/admin/users/u-pw/reset", cookieSuper, jsonPayload(M{"reason": "核实身份后协助重置"}), jsonHdr)
	if iss1.Code != 200 {
		t.Fatalf("superadmin issue reset link #1 expected 200, got %d %s", iss1.Code, iss1.Body.String())
	}
	b1 := decodeJSON(t, iss1)
	tokReset1 := b1.s("token")
	if tokReset1 == "" || b1.n("expiresIn") != 900 {
		t.Fatalf("unexpected reset link #1 response: %v", b1)
	}
	if d.one("select id from audit where actor='u-super' and action='password-reset-issue' and target='u-pw' and summary->>'reason'='核实身份后协助重置'") == nil {
		t.Fatalf("expected password-reset-issue audit record with actor and reason")
	}

	// Issuing link #2 supersedes link #1.
	iss2 := callDrive("POST", "/api/v1/admin/users/u-pw/reset", cookieSuper, jsonPayload(M{"reason": "重新签发"}), jsonHdr)
	if iss2.Code != 200 {
		t.Fatalf("superadmin issue reset link #2 expected 200, got %d %s", iss2.Code, iss2.Body.String())
	}
	tokReset2 := decodeJSON(t, iss2).s("token")
	if sup := callDrive("POST", "/api/v1/reset", "", jsonPayload(M{"token": tokReset1, "password": resetPwd}), jsonHdr); sup.Code != 410 || decodeJSON(t, sup).s("code") != "reset_link_expired" {
		t.Fatalf("superseded reset token expected 410 reset_link_expired, got %d %s", sup.Code, sup.Body.String())
	}

	// Using link #2 succeeds, revokes all sessions (including rotatedCookie), writes audit & notification.
	okReset := callDrive("POST", "/api/v1/reset", "", jsonPayload(M{"token": tokReset2, "password": resetPwd}), jsonHdr)
	if okReset.Code != 204 {
		t.Fatalf("valid reset token expected 204, got %d %s", okReset.Code, okReset.Body.String())
	}
	if afterReset := callDrive("GET", "/api/v1/me", rotatedCookie, nil, nil); afterReset.Code != 401 {
		t.Fatalf("all sessions must be revoked after password reset, got %d", afterReset.Code)
	}
	if reuse := callDrive("POST", "/api/v1/reset", "", jsonPayload(M{"token": tokReset2, "password": resetPwd + "X"}), jsonHdr); reuse.Code != 410 || decodeJSON(t, reuse).s("code") != "reset_link_expired" {
		t.Fatalf("reused reset token expected 410 reset_link_expired, got %d %s", reuse.Code, reuse.Body.String())
	}
	if d.one("select id from audit where action='password-reset' and target='u-pw'") == nil {
		t.Fatalf("expected password-reset audit record")
	}
	if d.one("select id from notifications where uid='u-pw' and message like '%密码已重置%'") == nil {
		t.Fatalf("expected security notification for password reset")
	}
	if resetLogin := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "alicepw", "password": resetPwd}), jsonHdr); resetLogin.Code != 200 {
		t.Fatalf("login with reset password expected 200, got %d %s", resetLogin.Code, resetLogin.Body.String())
	}
}
