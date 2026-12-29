// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewDeviceLoginSecurityNotification(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	smtpAddr, gotMails := startFakeLoopbackSMTP(t)
	t.Setenv("DRIVE_TRUST_LOCAL_PROXY", "1")
	t.Setenv("DRIVE_SMTP", smtpAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.test")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)

	pwd := "NewDeviceStrong!2026"
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-ndev','ndevuser','NDev User','ndev@example.test',true,$1,'user',$2)",
		passwordOp(pwd, ""), int64(64<<20))

	doLogin := func(ua, xff string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/login", jsonPayload(M{"username": "ndevuser", "password": pwd}))
		req.RemoteAddr = "127.0.0.1:41001"
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", ua)
		req.Header.Set("X-Forwarded-For", xff)
		rec := httptest.NewRecorder()
		serve(rec, req)
		return rec
	}

	chromeWin := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	firefoxLinux := "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0"

	// 1. First login from Chrome/Windows on 198.51.100.0/24 -> new device notification + audit + email.
	if r := doLogin(chromeWin, "198.51.100.10"); r.Code != 200 {
		t.Fatalf("login #1 expected 200, got %d %s", r.Code, r.Body.String())
	}
	if n := d.one("select count(*) n from notifications where uid='u-ndev' and message like '%新设备登录%Chrome / Windows%'").n("n"); n != 1 {
		t.Fatalf("login #1 expected 1 Chrome/Windows new-device notification, got %d", n)
	}
	if n := d.one("select count(*) n from audit where actor='u-ndev' and action='login-new-device'").n("n"); n != 1 {
		t.Fatalf("login #1 expected 1 login-new-device audit, got %d", n)
	}
	if len(gotMails()) != 1 || !strings.Contains(gotMails()[0].rcpt, "ndev@example.test") || !strings.Contains(gotMails()[0].body, "Chrome / Windows") {
		t.Fatalf("login #1 expected 1 security email, got %+v", gotMails())
	}

	// 2. Second login from SAME Chrome/Windows and SAME /24 subnet (.88) -> NO duplicate notification.
	if r := doLogin(chromeWin, "198.51.100.88"); r.Code != 200 {
		t.Fatalf("login #2 expected 200, got %d %s", r.Code, r.Body.String())
	}
	if n := d.one("select count(*) n from notifications where uid='u-ndev'").n("n"); n != 1 {
		t.Fatalf("same (browser, os, /24) must not duplicate notification, got %d", n)
	}

	// 3. Third login from DIFFERENT /24 subnet (203.0.113.10) -> NEW device notification.
	if r := doLogin(chromeWin, "203.0.113.10"); r.Code != 200 {
		t.Fatalf("login #3 expected 200, got %d %s", r.Code, r.Body.String())
	}
	if n := d.one("select count(*) n from notifications where uid='u-ndev'").n("n"); n != 2 {
		t.Fatalf("different /24 subnet expected 2 total notifications, got %d", n)
	}

	// 4. Fourth login from DIFFERENT browser/OS (Firefox/Linux) on 198.51.100.10 -> NEW device notification.
	if r := doLogin(firefoxLinux, "198.51.100.10"); r.Code != 200 {
		t.Fatalf("login #4 expected 200, got %d %s", r.Code, r.Body.String())
	}
	if n := d.one("select count(*) n from notifications where uid='u-ndev' and message like '%Firefox / Linux%'").n("n"); n != 1 {
		t.Fatalf("Firefox/Linux login expected 1 notification, got %d", n)
	}
	if n := d.one("select count(*) n from known_devices where uid='u-ndev'").n("n"); n != 3 {
		t.Fatalf("expected 3 distinct known_devices fingerprints, got %d", n)
	}
	// Privacy check: known_devices must never store raw IP addresses.
	if d.one("select 1 x from known_devices where fingerprint like '%198.51%' or fingerprint like '%203.0%'") != nil {
		t.Fatalf("known_devices fingerprint must be hashed, never raw IP")
	}
}
