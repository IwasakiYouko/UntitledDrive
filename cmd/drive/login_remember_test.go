// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func findDriveHTTPCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == "drive" {
			return ck
		}
	}
	return nil
}

func TestLoginRememberMeSessionCookie(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	pwd := "RememberMe!2026Strong"
	newPwd := "RememberMe!2027Strong"
	d.rows("insert into users(id,username,display_name,password,role,quota) values('u-rem','remuser','Rem User',$1,'user',$2)",
		passwordOp(pwd, ""), int64(64<<20))

	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Omitted remember -> backward-compatible persistent 7-day cookie.
	rDef := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "remuser", "password": pwd}), jsonHdr)
	if rDef.Code != 200 {
		t.Fatalf("default login expected 200, got %d %s", rDef.Code, rDef.Body.String())
	}
	ckDef := findDriveHTTPCookie(rDef)
	if ckDef == nil || ckDef.MaxAge != 604800 {
		t.Fatalf("omitted remember expected MaxAge=604800, got %+v", ckDef)
	}

	// 2. remember=true -> persistent 7-day cookie.
	rTrue := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "remuser", "password": pwd, "remember": true}), jsonHdr)
	if rTrue.Code != 200 {
		t.Fatalf("remember=true login expected 200, got %d %s", rTrue.Code, rTrue.Body.String())
	}
	if ck := findDriveHTTPCookie(rTrue); ck == nil || ck.MaxAge != 604800 {
		t.Fatalf("remember=true expected MaxAge=604800, got %+v", ck)
	}

	// 3. remember=false -> browser session cookie (MaxAge=0, zero Expires) with <=24h server expiry.
	rSess := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "remuser", "password": pwd, "remember": false}), jsonHdr)
	if rSess.Code != 200 {
		t.Fatalf("remember=false login expected 200, got %d %s", rSess.Code, rSess.Body.String())
	}
	ckSess := findDriveHTTPCookie(rSess)
	if ckSess == nil || ckSess.MaxAge != 0 || !ckSess.Expires.IsZero() {
		t.Fatalf("remember=false expected session cookie (MaxAge=0, Expires zero), got %+v", ckSess)
	}
	if me := callDrive("GET", "/api/v1/me", ckSess.Value, nil, nil); me.Code != 200 {
		t.Fatalf("session-only cookie GET /me expected 200, got %d", me.Code)
	}
	if d.one("select id from sessions where uid='u-rem' and expires<=now()+interval '25 hours'") == nil {
		t.Fatalf("remember=false expected <=24h server session expiry")
	}

	// 4. Password rotation from a non-remembered session preserves session-only cookie (MaxAge=0).
	chg := callDrive("POST", "/api/v1/me/password", ckSess.Value, jsonPayload(M{"password": pwd, "newPassword": newPwd}), jsonHdr)
	if chg.Code != 204 {
		t.Fatalf("password change from session-only login expected 204, got %d %s", chg.Code, chg.Body.String())
	}
	if ckRot := findDriveHTTPCookie(chg); ckRot == nil || ckRot.MaxAge != 0 || !ckRot.Expires.IsZero() {
		t.Fatalf("rotated cookie from session-only login must remain MaxAge=0, got %+v", ckRot)
	}

	// 5. remember=false preserved across TOTP 2-step login (using recovery code).
	recCode := "REMCOV1234"
	d.rows("update users set totp='JBSWY3DPEHPK3PXP',recovery=$1::jsonb where id='u-rem'", jsonStr([]string{digest(recCode)}))
	step1 := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "remuser", "password": newPwd, "remember": false}), jsonHdr)
	if step1.Code != 202 {
		t.Fatalf("TOTP login step1 expected 202, got %d %s", step1.Code, step1.Body.String())
	}
	cid := decodeJSON(t, step1).s("challengeId")
	step2 := callDrive("POST", "/api/v1/login/totp", "", jsonPayload(M{"challengeId": cid, "code": recCode}), jsonHdr)
	if step2.Code != 200 {
		t.Fatalf("TOTP login step2 expected 200, got %d %s", step2.Code, step2.Body.String())
	}
	if ck2 := findDriveHTTPCookie(step2); ck2 == nil || ck2.MaxAge != 0 || !ck2.Expires.IsZero() {
		t.Fatalf("remember=false across TOTP expected session cookie (MaxAge=0), got %+v", ck2)
	}
	if d.one("select id from sessions where uid='u-rem' and method='password' and expires<=now()+interval '25 hours'") == nil {
		t.Fatalf("TOTP remember=false must preserve method='password' and <=24h expiry")
	}
}
