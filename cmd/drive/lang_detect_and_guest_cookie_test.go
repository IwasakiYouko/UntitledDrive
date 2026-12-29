// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
)

func TestAcceptLanguageWeightsAndGuestLanguageCookieIsolation(t *testing.T) {
	// 1. LANG-02.1, LANG-02.2, LANG-02.3: Pure RFC 9110 Accept-Language q-weight parsing & fallback.
	cases := []struct {
		header   string
		fallback string
		want     string
	}{
		{"ja-JP, en-US, zh-CN", "zh-CN", "ja"},
		{"fr-FR, ja, en", "zh-CN", "ja"},
		{"en-GB, zh-CN", "zh-CN", "en"},
		{"zh-TW, en", "en", "zh-CN"},
		{"zh-Hant-HK;q=0.9, en;q=0.9", "en", "zh-CN"},
		{"ja;q=0, en;q=0.5, zh;q=0.8", "ja", "zh-CN"},
		{"ja;q=0, en;q=0.4", "ja", "en"},
		{"ja;q=0.000, ko-KR;q=0.9", "en", "en"},
		{"ko-KR, fr", "en", "en"},
		{"ko-KR, fr", "", "zh-CN"},
		{"", "ja", "ja"},
		{"*", "en", "en"},
		{";;;q=abc, en;q=1.5, ja;q=-0.1, zh??;q=0.9", "ja", "ja"},
		{"en;q=0.5, JA-jp;q=0.9", "zh-CN", "ja"},
	}
	for _, tc := range cases {
		if got := detectedSiteLocale(tc.header, tc.fallback); got != tc.want {
			t.Fatalf("detectedSiteLocale(%q, %q) = %q, want %q", tc.header, tc.fallback, got, tc.want)
		}
	}

	// 2. End-to-end GET /site & GET /pages/privacy Vary headers + Accept-Language negotiation.
	_, d := setupSharedDriveFixture(t)
	cookieUser := seedUserSession(d, "u-lang2-usr", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	siteRec := callDrive("GET", "/api/v1/site", "", nil, map[string]string{"Accept-Language": "ja;q=0, en;q=0.5, zh;q=0.8"})
	if siteRec.Code != 200 {
		t.Fatalf("GET /site expected 200, got %d %s", siteRec.Code, siteRec.Body.String())
	}
	if decodeJSON(t, siteRec).s("detectedLanguage") != "zh-CN" {
		t.Fatalf("LANG-02.3 GET /site detectedLanguage mismatch: %s", siteRec.Body.String())
	}
	varySite := strings.ToLower(strings.Join(siteRec.Header().Values("Vary"), ","))
	if !strings.Contains(varySite, "accept-language") || !strings.Contains(varySite, "cookie") {
		t.Fatalf("GET /site missing Vary Accept-Language/Cookie: %v", siteRec.Header().Values("Vary"))
	}

	pageRec := callDrive("GET", "/api/v1/pages/privacy", "", nil, map[string]string{"Accept-Language": "en-GB, zh-CN"})
	if pageRec.Code != 200 {
		t.Fatalf("GET /pages/privacy expected 200, got %d", pageRec.Code)
	}
	varyPage := strings.ToLower(strings.Join(pageRec.Header().Values("Vary"), ","))
	if !strings.Contains(varyPage, "accept-language") || !strings.Contains(varyPage, "cookie") {
		t.Fatalf("GET /pages/privacy missing Vary Accept-Language/Cookie: %v", pageRec.Header().Values("Vary"))
	}

	// 3. LANG-03: Guest functional cookie via POST /site/language (1-year sliding, rejects unsupported, clears on auto).
	if r := callDrive("POST", "/api/v1/site/language", "", jsonPayload(M{"language": "fr"}), jsonHdr); r.Code != 400 {
		t.Fatalf("POST /site/language unsupported lang expected 400, got %d", r.Code)
	}
	setRec := callDrive("POST", "/api/v1/site/language", "", jsonPayload(M{"language": "ja"}), jsonHdr)
	if setRec.Code != 200 {
		t.Fatalf("POST /site/language ja expected 200, got %d %s", setRec.Code, setRec.Body.String())
	}
	var setCkVal string
	var setMaxAge int
	for _, sc := range setRec.Result().Cookies() {
		if sc.Name == "drive_lang" {
			setCkVal = sc.Value
			setMaxAge = sc.MaxAge
		}
	}
	if setCkVal != "ja" || setMaxAge != 365*24*3600 {
		t.Fatalf("expected 1-year drive_lang=ja cookie, got val=%q maxAge=%d", setCkVal, setMaxAge)
	}

	// Guest GET /site with drive_lang=ja slides the 1-year expiry and reports guestLanguage=ja.
	slideRec := callDrive("GET", "/api/v1/site", "", nil, map[string]string{"Cookie": "drive_lang=ja", "Accept-Language": "en-US"})
	if slideRec.Code != 200 || decodeJSON(t, slideRec).s("guestLanguage") != "ja" {
		t.Fatalf("guest GET /site with drive_lang=ja mismatch: %d %s", slideRec.Code, slideRec.Body.String())
	}
	renewed := false
	for _, sc := range slideRec.Result().Cookies() {
		if sc.Name == "drive_lang" && sc.Value == "ja" && sc.MaxAge == 365*24*3600 {
			renewed = true
		}
	}
	if !renewed {
		t.Fatalf("expected guest GET /site to slide 1-year drive_lang cookie")
	}

	// Clearing guest language via auto emits MaxAge<0.
	clrRec := callDrive("POST", "/api/v1/site/language", "", jsonPayload(M{"language": "auto"}), jsonHdr)
	if clrRec.Code != 200 {
		t.Fatalf("POST /site/language auto expected 200, got %d", clrRec.Code)
	}
	cleared := false
	for _, sc := range clrRec.Result().Cookies() {
		if sc.Name == "drive_lang" && sc.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("expected auto to clear drive_lang cookie")
	}

	// 4. LANG-03.2: Logged-in user with guest drive_lang cookie does NOT copy guest language into account or emit guestLanguage.
	if r := callDrive("PATCH", "/api/v1/me", cookieUser, jsonPayload(M{"preferences": M{"language": "auto"}}), jsonHdr); r.Code != 200 {
		t.Fatalf("set user language auto failed: %d", r.Code)
	}
	loggedSite := callDrive("GET", "/api/v1/site", cookieUser, nil, map[string]string{"Cookie": "drive_lang=en"})
	if loggedSite.Code != 200 || decodeJSON(t, loggedSite).has("guestLanguage") {
		t.Fatalf("logged-in GET /site must not bind guestLanguage: %s", loggedSite.Body.String())
	}
	mePrefs, _ := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieUser, nil, nil))["preferences"].(map[string]any)
	if M(mePrefs).s("language") != "auto" {
		t.Fatalf("logged-in user preference must remain auto (isolated from guest cookie), got %v", mePrefs)
	}
}
