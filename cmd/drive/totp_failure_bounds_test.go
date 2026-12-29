// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestTotpLoginAndEnrollmentFiveFailureBounds(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	const rawPass = "StrongT0tp!Pass#99"
	uHash := passwordOp(rawPass, "")
	d.rows("insert into users(id,username,display_name,password,email,verified,role,status,quota) values('u-tfb','u-tfb','TOTP User',$1,'tfb@example.test',true,'user','active',$2)",
		uHash, int64(64<<20))
	sessTok := id()
	sessID := id()
	d.rows("insert into sessions(id,digest,uid,method,agent,renewed,expires) values($1,$2,'u-tfb','password','test',now(),now()+interval '1 hour')",
		sessID, digest(sessTok))
	uCookie := seal(sessTok)

	// 1. AUTH-03: 5 wrong codes during /totp/confirm regenerates enrollment secret.
	stRec := callDrive("POST", "/api/v1/totp/start", uCookie, nil, nil)
	if stRec.Code != 200 {
		t.Fatalf("/totp/start expected 200, got %d %s", stRec.Code, stRec.Body.String())
	}
	secret1 := decodeJSON(t, stRec).s("secret")
	badCode := "000000"
	curStep := time.Now().Unix() / 30
	if badCode == syntheticTOTPCode(t, secret1, curStep) || badCode == syntheticTOTPCode(t, secret1, curStep-1) || badCode == syntheticTOTPCode(t, secret1, curStep+1) {
		badCode = "999999"
	}
	for i := 1; i <= 4; i++ {
		rec := callDrive("POST", "/api/v1/totp/confirm", uCookie, jsonPayload(M{"code": badCode}), jsonHdr)
		if rec.Code != 403 {
			t.Fatalf("enroll wrong code #%d expected 403, got %d %s", i, rec.Code, rec.Body.String())
		}
		if gotRem := decodeJSON(t, rec).n("attemptsRemaining"); gotRem != int64(5-i) {
			t.Fatalf("enroll wrong code #%d expected attemptsRemaining=%d, got %d", i, 5-i, gotRem)
		}
	}
	rec5 := callDrive("POST", "/api/v1/totp/confirm", uCookie, jsonPayload(M{"code": badCode}), jsonHdr)
	if rec5.Code != 403 {
		t.Fatalf("enroll 5th wrong code expected 403 totp_secret_regenerated, got %d %s", rec5.Code, rec5.Body.String())
	}
	d5 := decodeJSON(t, rec5)
	secret2 := d5.s("secret")
	if d5.s("code") != "totp_secret_regenerated" || !d5.b("regenerated") || secret2 == "" || secret2 == secret1 || !strings.HasPrefix(d5.s("uri"), "otpauth://totp/") {
		t.Fatalf("expected regenerated secret/uri different from %s, got %v", secret1, d5)
	}
	// Old secret1 code must be rejected; new secret2 code must succeed.
	if oldRec := callDrive("POST", "/api/v1/totp/confirm", uCookie, jsonPayload(M{"code": syntheticTOTPCode(t, secret1, curStep)}), jsonHdr); oldRec.Code != 403 {
		t.Fatalf("old secret1 code after regeneration expected 403, got %d %s", oldRec.Code, oldRec.Body.String())
	}
	if okRec := callDrive("POST", "/api/v1/totp/confirm", uCookie, jsonPayload(M{"code": syntheticTOTPCode(t, secret2, curStep)}), jsonHdr); okRec.Code != 200 {
		t.Fatalf("new secret2 code expected 200, got %d %s", okRec.Code, okRec.Body.String())
	}

	// Reset in-memory per-minute OTP rate bucket before testing AUTH-04 login 5-failure invalidation.
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	// 2. AUTH-04: 5 consecutive wrong codes on /login/totp invalidates challenge and records into AUTH-02.
	login1 := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "u-tfb", "password": rawPass}), jsonHdr)
	if login1.Code != 202 {
		t.Fatalf("first-factor login expected 202 challenge, got %d %s", login1.Code, login1.Body.String())
	}
	ch1 := decodeJSON(t, login1).s("challengeId")
	badLoginCode := "000000"
	loginStep := time.Now().Unix() / 30
	if badLoginCode == syntheticTOTPCode(t, secret2, loginStep) || badLoginCode == syntheticTOTPCode(t, secret2, loginStep-1) || badLoginCode == syntheticTOTPCode(t, secret2, loginStep+1) {
		badLoginCode = "999999"
	}
	for i := 1; i <= 4; i++ {
		rec := callDrive("POST", "/api/v1/login/totp", "", jsonPayload(M{"challengeId": ch1, "code": badLoginCode}), jsonHdr)
		if rec.Code != 403 {
			t.Fatalf("login/totp wrong code #%d expected 403, got %d %s", i, rec.Code, rec.Body.String())
		}
		if gotRem := decodeJSON(t, rec).n("attemptsRemaining"); gotRem != int64(5-i) {
			t.Fatalf("login/totp wrong code #%d expected attemptsRemaining=%d, got %d", i, 5-i, gotRem)
		}
	}
	invRec := callDrive("POST", "/api/v1/login/totp", "", jsonPayload(M{"challengeId": ch1, "code": badLoginCode}), jsonHdr)
	if invRec.Code != 403 || decodeJSON(t, invRec).s("code") != "totp_challenge_invalidated" {
		t.Fatalf("5th wrong login/totp expected 403 totp_challenge_invalidated, got %d %s", invRec.Code, invRec.Body.String())
	}
	// Challenge ch1 is now dead: even a valid TOTP code must be rejected with 410 totp_challenge_expired.
	if deadRec := callDrive("POST", "/api/v1/login/totp", "", jsonPayload(M{"challengeId": ch1, "code": syntheticTOTPCode(t, secret2, loginStep+1)}), jsonHdr); deadRec.Code != 410 || decodeJSON(t, deadRec).s("code") != "totp_challenge_expired" {
		t.Fatalf("invalidated challenge ch1 expected 410 totp_challenge_expired, got %d %s", deadRec.Code, deadRec.Body.String())
	}
	// AUTH-02 login_attempts counter and authentication-failed audit must be recorded.
	if att := d.one("select failures from login_attempts where subject='u-tfb'"); att == nil || att.n("failures") < 1 {
		t.Fatalf("expected AUTH-02 login_attempts failure recorded for u-tfb, got %v", att)
	}
	if aud := d.one("select id from audit where action='authentication-failed' and target='u-tfb' order by id desc limit 1"); aud == nil {
		t.Fatal("expected authentication-failed audit record for u-tfb")
	}

	// 3. Expired challenge returns 410 totp_challenge_expired; fresh login succeeds with valid next-step code.
	login2 := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "u-tfb", "password": rawPass}), jsonHdr)
	if login2.Code != 202 {
		t.Fatalf("second first-factor login expected 202, got %d %s", login2.Code, login2.Body.String())
	}
	ch2 := decodeJSON(t, login2).s("challengeId")
	d.rows("update challenges set expires=now()-interval '1 minute' where digest=$1 and purpose='totp'", digest(ch2))
	if expRec := callDrive("POST", "/api/v1/login/totp", "", jsonPayload(M{"challengeId": ch2, "code": syntheticTOTPCode(t, secret2, loginStep+1)}), jsonHdr); expRec.Code != 410 || decodeJSON(t, expRec).s("code") != "totp_challenge_expired" {
		t.Fatalf("expired challenge ch2 expected 410 totp_challenge_expired, got %d %s", expRec.Code, expRec.Body.String())
	}

	login3 := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "u-tfb", "password": rawPass}), jsonHdr)
	if login3.Code != 202 {
		t.Fatalf("third first-factor login expected 202, got %d %s", login3.Code, login3.Body.String())
	}
	ch3 := decodeJSON(t, login3).s("challengeId")
	if okLogin := callDrive("POST", "/api/v1/login/totp", "", jsonPayload(M{"challengeId": ch3, "code": syntheticTOTPCode(t, secret2, time.Now().Unix()/30+1)}), jsonHdr); okLogin.Code != 200 {
		t.Fatalf("fresh challenge ch3 with valid code expected 200, got %d %s", okLogin.Code, okLogin.Body.String())
	}
}
