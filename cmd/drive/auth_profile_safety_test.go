// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestAdminClearTotpNoticeLockCountdownAndDisplayNameBounds(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	smtpAddr, gotMails := startFakeLoopbackSMTP(t)
	t.Setenv("DRIVE_SMTP", smtpAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.test")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)

	supCookie := seedUserSession(d, "u-ap-sup", "superadmin", 64<<20)
	usrCookie := seedUserSession(d, "u-ap-usr", "user", 64<<20)
	d.rows("update users set email='apusr@example.test',verified=true,password=$2,totp=$3,last_step=99 where id=$1", "u-ap-usr", passwordOp("ApStrong!2026", ""), seal("JBSWY3DPEHPK3PXP"))

	// 1. ACC-05: displayName enforces 1..40 Unicode runes and rejects control characters.
	if r := callDrive("PATCH", "/api/v1/me", usrCookie, jsonPayload(M{"displayName": "   "}), jsonHdr); r.Code != 400 {
		t.Fatalf("empty/whitespace displayName expected 400, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/me", usrCookie, jsonPayload(M{"displayName": strings.Repeat("云", 41)}), jsonHdr); r.Code != 400 {
		t.Fatalf("41-rune displayName expected 400, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/me", usrCookie, jsonPayload(M{"displayName": "Bad\nName"}), jsonHdr); r.Code != 400 {
		t.Fatalf("control-char displayName expected 400, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/me", usrCookie, jsonPayload(M{"displayName": strings.Repeat("云", 40)}), jsonHdr); r.Code != 200 {
		t.Fatalf("40-rune displayName expected 200, got %d %s", r.Code, r.Body.String())
	}

	// 2. AUTH-05.2: Superadmin clear-totp clears totp & last_step, invalidates sessions, writes audit,
	//    notifies user in-app, and sends security email when SMTP enabled.
	if r := callDrive("POST", "/api/v1/admin/users/u-ap-usr/clear-totp", supCookie, jsonPayload(M{}), jsonHdr); r.Code != 204 {
		t.Fatalf("AUTH-05.2 clear-totp expected 204, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/me", usrCookie, nil, nil); r.Code != 401 {
		t.Fatalf("AUTH-05.2 cleared-totp user session must be invalidated, got %d", r.Code)
	}
	row := d.one("select totp,last_step from users where id='u-ap-usr'")
	if row.s("totp") != "" || row.n("last_step") != -1 {
		t.Fatalf("AUTH-05.2 expected cleared totp and last_step=-1, got %v", row)
	}
	if d.one("select id from audit where actor='u-ap-sup' and action='admin-clear-totp' and target='u-ap-usr'") == nil {
		t.Fatal("expected admin-clear-totp audit record")
	}
	if d.one("select id from notifications where uid='u-ap-usr' and message like '%二次验证%'") == nil {
		t.Fatal("AUTH-05.2 user must receive in-app notification after admin clears TOTP")
	}
	mails := gotMails()
	if len(mails) != 1 || !strings.Contains(mails[0].rcpt, "apusr@example.test") {
		t.Fatalf("AUTH-05.2 expected security email on clear-totp, got %+v", mails)
	}

	// 3. AUTH-02: Locked account reports remaining minutes and Retry-After even when correct password is submitted.
	d.rows("insert into login_attempts(subject,failures,until_at,next_at) values('u-ap-usr',10,now()+interval '12 minutes',now()+interval '12 minutes') on conflict(subject) do update set failures=10,until_at=excluded.until_at,next_at=excluded.next_at")
	locked := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "u-ap-usr", "password": "ApStrong!2026"}), jsonHdr)
	lockedBody := decodeJSON(t, locked)
	if locked.Code != 429 || lockedBody.s("code") != "locked" || lockedBody.n("retryAfterMinutes") < 1 || locked.Header().Get("Retry-After") == "" || !strings.Contains(lockedBody.s("message"), "分钟") {
		t.Fatalf("AUTH-02 locked login expected 429 with remaining minutes & Retry-After, got %d hdr=%q body=%v", locked.Code, locked.Header().Get("Retry-After"), lockedBody)
	}
	tok2 := id()
	d.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'u-ap-usr','password','test',now()+interval '1 hour')", id(), digest(tok2))
	pwLocked := callDrive("POST", "/api/v1/me/password", seal(tok2), jsonPayload(M{"password": "ApStrong!2026", "newPassword": "NewApStrong!2026"}), jsonHdr)
	pwLockedBody := decodeJSON(t, pwLocked)
	if pwLocked.Code != 429 || pwLockedBody.s("code") != "locked" || pwLockedBody.n("retryAfterMinutes") < 1 || pwLocked.Header().Get("Retry-After") == "" || !strings.Contains(pwLockedBody.s("message"), "分钟") {
		t.Fatalf("UI-06 locked /me/password expected 429 with remaining minutes & Retry-After, got %d hdr=%q body=%v", pwLocked.Code, pwLocked.Header().Get("Retry-After"), pwLockedBody)
	}
}
