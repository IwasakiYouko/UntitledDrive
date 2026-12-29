// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestAdminIdleTimeoutCodeAndCleanup(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	d.rows(`update settings set vals=vals||'{"adminIdle":15}'::jsonb where section='auth'`)
	supTok := seedUserSession(d, "u-idle-sup", "superadmin", 64<<20)
	admTok := seedUserSession(d, "u-idle-adm", "admin", 64<<20)
	usrTok := seedUserSession(d, "u-idle-usr", "user", 64<<20)

	// 1. GET /me exposes adminIdleMinutes for admin/superadmin only.
	meSup := decodeJSON(t, callDrive("GET", "/api/v1/me", supTok, nil, nil))
	meAdm := decodeJSON(t, callDrive("GET", "/api/v1/me", admTok, nil, nil))
	meUsr := decodeJSON(t, callDrive("GET", "/api/v1/me", usrTok, nil, nil))
	if meSup.n("adminIdleMinutes") != 15 || meAdm.n("adminIdleMinutes") != 15 {
		t.Fatalf("admin/superadmin GET /me expected adminIdleMinutes=15, got sup=%v adm=%v", meSup["adminIdleMinutes"], meAdm["adminIdleMinutes"])
	}
	if meUsr.has("adminIdleMinutes") {
		t.Fatalf("standard user GET /me must not expose adminIdleMinutes, got %v", meUsr["adminIdleMinutes"])
	}

	// 2. Age all sessions' seen timestamp past 15 minutes (expires remains valid for days).
	d.rows("update sessions set seen=now()-interval '16 minutes' where uid in ('u-idle-sup','u-idle-adm','u-idle-usr')")

	// Standard user is NOT affected by admin idle timeout.
	if r := callDrive("GET", "/api/v1/me", usrTok, nil, nil); r.Code != 200 {
		t.Fatalf("standard user session must remain active past adminIdle, got %d %s", r.Code, r.Body.String())
	}

	// Admin receives 401 admin_idle_expired + idleMinutes=15, Set-Cookie clears drive, and DB row is deleted.
	admResp := callDrive("GET", "/api/v1/admin/dashboard", admTok, nil, nil)
	admBody := decodeJSON(t, admResp)
	if admResp.Code != 401 || admBody.s("code") != "admin_idle_expired" || admBody.n("idleMinutes") != 15 {
		t.Fatalf("idle-expired admin expected 401 admin_idle_expired (idleMinutes=15), got %d %v", admResp.Code, admBody)
	}
	if sc := admResp.Header().Get("Set-Cookie"); !strings.Contains(sc, "drive=") || !strings.Contains(sc, "Max-Age=0") {
		t.Fatalf("idle-expired admin response expected clearing Set-Cookie, got %q", sc)
	}
	if d.one("select id from sessions where uid='u-idle-adm'") != nil {
		t.Fatal("idle-expired admin session row must be deleted from sessions")
	}

	// Raising adminIdle to 120 must NOT resurrect the already-deleted admin session.
	d.rows(`update settings set vals=vals||'{"adminIdle":120}'::jsonb where section='auth'`)
	if r := callDrive("GET", "/api/v1/admin/dashboard", admTok, nil, nil); r.Code != 401 || decodeJSON(t, r).s("code") != "unauthorized" {
		t.Fatalf("deleted admin session must stay rejected after raising adminIdle, got %d %s", r.Code, r.Body.String())
	}

	// Superadmin also respects current adminIdle (120m): still active at 16m, expires past 121m.
	if r := callDrive("GET", "/api/v1/admin/dashboard", supTok, nil, nil); r.Code != 200 {
		t.Fatalf("superadmin within raised 120m adminIdle expected 200, got %d %s", r.Code, r.Body.String())
	}
	d.rows("update sessions set seen=now()-interval '121 minutes' where uid='u-idle-sup'")
	supResp := callDrive("GET", "/api/v1/admin/dashboard", supTok, nil, nil)
	supBody := decodeJSON(t, supResp)
	if supResp.Code != 401 || supBody.s("code") != "admin_idle_expired" || supBody.n("idleMinutes") != 120 {
		t.Fatalf("idle-expired superadmin expected 401 admin_idle_expired (idleMinutes=120), got %d %v", supResp.Code, supBody)
	}
}
