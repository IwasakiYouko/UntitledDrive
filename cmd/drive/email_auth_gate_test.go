// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func seedSceneProof(d *db, scene, nonce string) {
	d.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'pow',$2,'0',now()+interval '5 minutes')", digest(nonce), scene)
}

func TestForgotPasswordAndEmailLoginGating(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-eg-ver','egver','EG Ver','ver@example.test',true,'invalid','user',$1)", int64(64<<20))
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-eg-unv','egunv','EG Unv','unv@example.test',false,'invalid','user',$1)", int64(64<<20))
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-eg-adm','egadm','EG Adm','adm@example.test',true,'invalid','admin',$1)", int64(64<<20))

	// 1. AUTH-07.2 & AUTH-08.2: With SMTP disabled, GET /site reports emailReset=false & emailLogin=false;
	//    self-service reset & email-login endpoints return 404, while admin reset-token still works.
	siteOff := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	if siteOff.b("emailReset") || siteOff.b("emailLogin") {
		t.Fatalf("SMTP disabled expected emailReset=false emailLogin=false, got %v", siteOff)
	}
	if r := callDrive("POST", "/api/v1/email/send", "", jsonPayload(M{"email": "ver@example.test", "purpose": "reset"}), jsonHdr); r.Code != 404 {
		t.Fatalf("AUTH-07.2 POST /email/send (reset) with SMTP off expected 404, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/reset", "", jsonPayload(M{"email": "ver@example.test", "code": "000000", "password": "NewStrongPwd!2026"}), jsonHdr); r.Code != 404 {
		t.Fatalf("AUTH-07.2 POST /reset (no token) with SMTP off expected 404, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/login/code", "", jsonPayload(M{"email": "ver@example.test", "code": "000000"}), jsonHdr); r.Code != 404 {
		t.Fatalf("AUTH-08.2 POST /login/code with SMTP off expected 404, got %d %s", r.Code, r.Body.String())
	}
	adminTok := id()
	d.rows("insert into challenges(digest,purpose,subject,expires) values($1,'reset-token','u-eg-ver',now()+interval '15 minutes')", digest(adminTok))
	if r := callDrive("POST", "/api/v1/reset", "", jsonPayload(M{"token": adminTok, "password": "AdminTokPwd!2026"}), jsonHdr); r.Code != 204 {
		t.Fatalf("admin-issued reset token must still work with SMTP off, got %d %s", r.Code, r.Body.String())
	}

	// 2. Enable SMTP (keep emailLogin=false): emailReset=true, emailLogin=false; /login/code -> 404;
	//    AUTH-07.1 verified/unverified/nonexistent emails all return 204, only verified receives mail.
	smtpAddr, gotMails := startFakeLoopbackSMTP(t)
	t.Setenv("DRIVE_SMTP", smtpAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.test")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)

	siteMailOn := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	if !siteMailOn.b("emailReset") || siteMailOn.b("emailLogin") {
		t.Fatalf("SMTP on + emailLogin off expected emailReset=true emailLogin=false, got %v", siteMailOn)
	}
	if r := callDrive("POST", "/api/v1/login/code", "", jsonPayload(M{"email": "ver@example.test", "code": "000000"}), jsonHdr); r.Code != 404 {
		t.Fatalf("AUTH-08.2 POST /login/code with emailLogin=false expected 404, got %d %s", r.Code, r.Body.String())
	}
	for i, em := range []string{"ver@example.test", "unv@example.test", "nobody@example.test"} {
		nonce := "eg-rst-" + string(rune('a'+i))
		seedSceneProof(d, "email", nonce)
		if r := callDrive("POST", "/api/v1/email/send", "", jsonPayload(M{"email": em, "purpose": "reset", "nonce": nonce, "answer": "0"}), jsonHdr); r.Code != 204 {
			t.Fatalf("AUTH-07.1 /email/send reset for %s expected uniform 204, got %d %s", em, r.Code, r.Body.String())
		}
	}
	mails := gotMails()
	if len(mails) != 1 || !strings.Contains(mails[0].rcpt, "ver@example.test") {
		t.Fatalf("AUTH-07.1 only verified email may receive reset OTP, got %+v", mails)
	}
	// Extract 6-digit OTP and verify cross-purpose rejection + real password reset.
	mCode := regexp.MustCompile(`\b([0-9]{6})\b`).FindStringSubmatch(mails[0].body)
	if len(mCode) < 2 {
		t.Fatalf("failed to extract 6-digit code from %q", mails[0].body)
	}
	otpCode := mCode[1]

	// 3. Enable emailLogin=true: AUTH-08.3 admin rejected, cross-purpose reset OTP rejected on /login/code,
	//    and verified user succeeds with login OTP.
	d.rows(`update settings set vals=vals||'{"emailLogin":true}'::jsonb where section='auth'`)
	if !decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil)).b("emailLogin") {
		t.Fatalf("expected GET /site emailLogin=true when both SMTP and emailLogin enabled")
	}
	if r := callDrive("POST", "/api/v1/login/code", "", jsonPayload(M{"email": "ver@example.test", "code": otpCode}), jsonHdr); r.Code != 403 {
		t.Fatalf("AUTH-07.3 reset OTP must not work on /login/code, got %d", r.Code)
	}
	seedSceneProof(d, "reset", "eg-rst-apply")
	if r := callDrive("POST", "/api/v1/reset", "", jsonPayload(M{"email": "ver@example.test", "code": otpCode, "password": "ResetOtpPwd!2026", "nonce": "eg-rst-apply", "answer": "0"}), jsonHdr); r.Code != 204 {
		t.Fatalf("AUTH-07.1 reset OTP on /reset expected 204, got %d %s", r.Code, r.Body.String())
	}
	afterReset := gotMails()
	if len(afterReset) != 2 || afterReset[1].rcpt != "<ver@example.test>" ||
		!strings.Contains(extractPlainTextPart(t, afterReset[1].body), "您的账号密码已重设") {
		t.Fatal("OTP-06.1 expected one password reset notice for the verified user")
	}
	seedSceneProof(d, "email", "eg-adm-login")
	if r := callDrive("POST", "/api/v1/email/send", "", jsonPayload(M{"email": "adm@example.test", "purpose": "login", "nonce": "eg-adm-login", "answer": "0"}), jsonHdr); r.Code != 204 {
		t.Fatalf("admin email login send expected uniform 204 without sending mail, got %d", r.Code)
	}
	if len(gotMails()) != len(afterReset) {
		t.Fatal("AUTH-08.3 admin login request must not send any additional email")
	}
	d.rows("insert into challenges(digest,purpose,subject,expires) values($1,'login','u-eg-adm',now()+interval '10 minutes')", digest("login:u-eg-adm:adm@example.test:222222"))
	if r := callDrive("POST", "/api/v1/login/code", "", jsonPayload(M{"email": "adm@example.test", "code": "222222"}), jsonHdr); r.Code != 403 {
		t.Fatalf("AUTH-08.3 admin /login/code expected 403, got %d", r.Code)
	}
	d.rows("insert into challenges(digest,purpose,subject,expires) values($1,'login','u-eg-ver',now()+interval '10 minutes')", digest("login:u-eg-ver:ver@example.test:333333"))
	seedSceneProof(d, "reset", "eg-cross-login")
	if r := callDrive("POST", "/api/v1/reset", "", jsonPayload(M{"email": "ver@example.test", "code": "333333", "password": "CrossOtpPwd!2026", "nonce": "eg-cross-login", "answer": "0"}), jsonHdr); r.Code != 403 {
		t.Fatalf("AUTH-07.3 login OTP must not work on /reset, got %d", r.Code)
	}
	if r := callDrive("POST", "/api/v1/login/code", "", jsonPayload(M{"email": "ver@example.test", "code": "333333"}), jsonHdr); r.Code != 200 {
		t.Fatalf("verified user /login/code expected 200, got %d %s", r.Code, r.Body.String())
	}
}
