// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"testing"
	"time"
)

func TestUserTimezonePreferenceValidationAndPersistence(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	usrCookie := seedUserSession(d, "u-tz-1", "user", 64<<20)

	// 1. Reject invalid IANA timezones, "Local", path traversal, and non-string values.
	for _, badTZ := range []any{"Mars/Olympus", "Local", "local", "../etc/passwd", "Asia/NoSuchCity", 12345} {
		if r := callDrive("PATCH", "/api/v1/me", usrCookie, jsonPayload(M{"preferences": M{"timezone": badTZ}}), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "invalid_timezone" {
			t.Fatalf("invalid timezone %v expected 400 invalid_timezone, got %d %s", badTZ, r.Code, r.Body.String())
		}
	}

	// 2. Accept valid IANA timezone while preserving other preferences (language/theme).
	if r := callDrive("PATCH", "/api/v1/me", usrCookie, jsonPayload(M{"preferences": M{"language": "ja", "timezone": "Asia/Tokyo"}}), jsonHdr); r.Code != 200 {
		t.Fatalf("valid timezone save expected 200, got %d %s", r.Code, r.Body.String())
	}
	me1 := decodeJSON(t, callDrive("GET", "/api/v1/me", usrCookie, nil, nil))
	prefs1, _ := me1["preferences"].(map[string]any)
	if M(prefs1).s("timezone") != "Asia/Tokyo" || M(prefs1).s("language") != "ja" {
		t.Fatalf("expected persisted timezone=Asia/Tokyo and language=ja, got %v", prefs1)
	}

	// 3. Switching back to "auto" (or empty string) normalizes to "auto" without disturbing language.
	if r := callDrive("PATCH", "/api/v1/me", usrCookie, jsonPayload(M{"preferences": M{"timezone": ""}}), jsonHdr); r.Code != 200 {
		t.Fatalf("reset timezone to auto expected 200, got %d %s", r.Code, r.Body.String())
	}
	me2 := decodeJSON(t, callDrive("GET", "/api/v1/me", usrCookie, nil, nil))
	prefs2, _ := me2["preferences"].(map[string]any)
	if M(prefs2).s("timezone") != "auto" || M(prefs2).s("language") != "ja" {
		t.Fatalf("expected normalized timezone=auto and preserved language=ja, got %v", prefs2)
	}
}
