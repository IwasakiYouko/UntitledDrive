// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"testing"
)

func TestObs06PrivacyPageDynamicRetentionAndAccountDeleteWait(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "obs6-sup", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	getRet := func(t *testing.T) M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/pages/privacy", "", nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /pages/privacy expected 200, got %d %s", rec.Code, rec.Body.String())
		}
		body := decodeJSON(t, rec)
		rm, ok := body["retention"].(map[string]any)
		if !ok {
			t.Fatalf("missing retention in /pages/privacy: %v", body)
		}
		return M(rm)
	}

	// 1. Default live retention values include accountDeleteWaitDays=7, sessionDays=7, sessionShortHours=24,
	//    adminIdleMinutes=30, notificationDays=90, and omit backupRetainDays while backup is disabled.
	r0 := getRet(t)
	if r0.n("accountDeleteWaitDays") != 7 || r0.n("sessionDays") != 7 || r0.n("sessionShortHours") != 24 ||
		r0.n("adminIdleMinutes") != 30 || r0.n("notificationDays") != 90 || r0.b("backupEnabled") || r0.has("backupRetainDays") {
		t.Fatalf("unexpected default privacy retention: %v", r0)
	}

	// 2. Updating storage, links, and auth settings reflects immediately in GET /pages/privacy without republishing.
	storVer := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/storage", cookieSuper, nil, nil)).n("version")
	if rec := callDrive("PATCH", "/api/v1/admin/settings/storage", cookieSuper, jsonPayload(M{
		"version": storVer,
		"values":  M{"trashDays": 45, "maxVersions": 15, "versionDays": 14},
	}), jsonHdr); rec.Code != 200 {
		t.Fatalf("PATCH storage expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	authVer := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/auth", cookieSuper, nil, nil)).n("version")
	if rec := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, jsonPayload(M{
		"version": authVer,
		"values":  M{"adminIdle": 45},
	}), jsonHdr); rec.Code != 200 {
		t.Fatalf("PATCH auth expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	linksVer := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
	if rec := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, jsonPayload(M{
		"version": linksVer,
		"values":  M{"visitDays": 60, "truncateIp": true},
	}), jsonHdr); rec.Code != 200 {
		t.Fatalf("PATCH links expected 200, got %d %s", rec.Code, rec.Body.String())
	}

	r1 := getRet(t)
	if r1.n("trashDays") != 45 || r1.n("maxVersions") != 15 || r1.n("versionDays") != 14 ||
		r1.n("adminIdleMinutes") != 45 || r1.n("visitDays") != 60 || !r1.b("truncateVisitIp") ||
		r1.n("accountDeleteWaitDays") != 7 {
		t.Fatalf("privacy retention did not reflect live setting changes: %v", r1)
	}

	// 3. When backup is enabled, backupRetainDays appears; when disabled again, it disappears (LEG-03.2).
	d.rows(`update settings set vals=vals||'{"enabled":true,"retainDays":21}'::jsonb where section='backup'`)
	r2 := getRet(t)
	if !r2.b("backupEnabled") || r2.n("backupRetainDays") != 21 {
		t.Fatalf("expected backupRetainDays=21 when backup enabled, got %v", r2)
	}
	d.rows(`update settings set vals=vals||'{"enabled":false}'::jsonb where section='backup'`)
	r3 := getRet(t)
	if r3.b("backupEnabled") || r3.has("backupRetainDays") {
		t.Fatalf("expected backupRetainDays omitted when backup disabled, got %v", r3)
	}
}
