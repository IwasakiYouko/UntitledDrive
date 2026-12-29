// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"testing"
)

func TestLanguagePreferenceValidationAndAdminModificationForbidden(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieUser := seedUserSession(d, "u-lang-usr", "user", 64<<20)
	cookieAdmin := seedUserSession(d, "u-lang-adm", "admin", 64<<20)
	cookieSuper := seedUserSession(d, "u-lang-sup", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. LANG-03.5: Valid language preferences ("auto", "zh", "zh-CN", "en", "ja") succeed on PATCH /me.
	for _, validLang := range []string{"ja", "en", "zh", "zh-CN", "auto"} {
		rec := callDrive("PATCH", "/api/v1/me", cookieUser, jsonPayload(M{"preferences": M{"language": validLang}}), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("PATCH /me valid language %q expected 200, got %d %s", validLang, rec.Code, rec.Body.String())
		}
		prefs, _ := decodeJSON(t, rec)["preferences"].(map[string]any)
		if M(prefs).s("language") != validLang {
			t.Fatalf("PATCH /me language %q did not persist: %v", validLang, prefs)
		}
	}

	// Set user's language to "ja" before checking invalid values and admin isolation.
	if r := callDrive("PATCH", "/api/v1/me", cookieUser, jsonPayload(M{"preferences": M{"language": "ja"}}), jsonHdr); r.Code != 200 {
		t.Fatalf("set user language to ja expected 200, got %d", r.Code)
	}

	// 2. LANG-03.5: Disallowed language values rejected with 400 on PATCH /me.
	for _, badVal := range []any{"fr", "ko-KR", "de", "", 123} {
		rec := callDrive("PATCH", "/api/v1/me", cookieUser, jsonPayload(M{"preferences": M{"language": badVal}}), jsonHdr)
		if rec.Code != 400 {
			t.Fatalf("PATCH /me invalid language %#v expected 400, got %d %s", badVal, rec.Code, rec.Body.String())
		}
	}

	// 3. LANG-03.5: Neither admin nor superadmin can modify another user's language or preferences (403).
	for actorName, actorCookie := range map[string]string{
		"admin":      cookieAdmin,
		"superadmin": cookieSuper,
	} {
		for _, payload := range []M{
			{"language": "en"},
			{"preferences": M{"language": "en"}},
		} {
			rec := callDrive("PATCH", "/api/v1/admin/users/u-lang-usr", actorCookie, jsonPayload(payload), jsonHdr)
			if rec.Code != 403 {
				t.Fatalf("%s PATCH /admin/users with %v expected 403, got %d %s", actorName, payload, rec.Code, rec.Body.String())
			}
		}
	}

	// Verify target user's language stayed "ja".
	me := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieUser, nil, nil))
	prefs, _ := me["preferences"].(map[string]any)
	if M(prefs).s("language") != "ja" {
		t.Fatalf("target user language should remain ja after rejected admin attempts, got %v", prefs)
	}
}
