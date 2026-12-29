// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"testing"
)

func TestCustomPrimaryThemeWCAGContrastBlackCapAndSiteAPI(t *testing.T) {
	// 1. THM-14.1: Verify >= 12 diverse primary colors (pure white, pure black, pure yellow, mid-grey,
	// danger-adjacent red, neon green/cyan/magenta, deep navy, sakura, azure, amber) across all 3 modes.
	samples := []struct {
		hex        string
		wantDanger bool
	}{
		{"#FFFFFF", false}, // pure white
		{"#000000", false}, // pure black
		{"#FFFF00", false}, // pure yellow
		{"#808080", false}, // mid grey
		{"#DC2626", true},  // danger-adjacent red
		{"#B53A09", true},  // danger-adjacent rust red
		{"#00FF00", false}, // neon green
		{"#00FFFF", false}, // neon cyan
		{"#FF00FF", false}, // magenta
		{"#0A192F", false}, // deep navy
		{"#B23F73", false}, // sakura primary
		{"#2F5BD3", false}, // azure primary
		{"#F59E0B", false}, // amber
		{"#FFBF00", false}, // gold-amber (previously <4.5 on light hover #FFF0F6)
	}

	lightBg := rgbColor{0xFF, 0xF8, 0xFB}
	lightSurface := rgbColor{0xFF, 0xFF, 0xFF}
	lightSunken := rgbColor{0xFF, 0xF3, 0xF8}
	lightHoverSurf := rgbColor{0xFF, 0xF0, 0xF6}
	darkSurface := rgbColor{0x24, 0x1A, 0x21}
	darkHoverSurf := rgbColor{0x2E, 0x1F, 0x28}
	darkSelected := rgbColor{0x3A, 0x22, 0x30}
	blackBg := rgbColor{0x00, 0x00, 0x00}
	blackHoverSurf := rgbColor{0x14, 0x14, 0x14}
	blackOverlay := rgbColor{0x16, 0x16, 0x16}
	blackText := rgbColor{0xED, 0xED, 0xED}

	for _, tc := range samples {
		pt, failedPair := computeCustomPrimaryTheme(tc.hex)
		if failedPair != "" || pt == nil {
			t.Fatalf("color %s failed WCAG derivation: %s", tc.hex, failedPair)
		}
		if pt.b("dangerClose") != tc.wantDanger {
			t.Fatalf("color %s dangerClose=%v want %v", tc.hex, pt.b("dangerClose"), tc.wantDanger)
		}
		lightM := M(pt["light"].(M))
		darkM := M(pt["dark"].(M))
		blackM := M(pt["black"].(M))

		lp, ok := parseHexRGB(lightM.s("primary"))
		lh, _ := parseHexRGB(lightM.s("hover"))
		lpr, _ := parseHexRGB(lightM.s("press"))
		lop, _ := parseHexRGB(lightM.s("onPrimary"))
		lsel, _ := parseHexRGB(lightM.s("selected"))
		if !ok || contrastRatio(lp, lightBg) < 4.5 || contrastRatio(lp, lightSurface) < 4.5 || contrastRatio(lp, lightSunken) < 4.5 || contrastRatio(lp, lightHoverSurf) < 4.5 || contrastRatio(lp, lsel) < 4.5 || contrastRatio(lp, lop) < 4.5 || contrastRatio(lh, lightHoverSurf) < 4.5 || contrastRatio(lh, lop) < 4.5 || contrastRatio(lpr, lightHoverSurf) < 4.5 || contrastRatio(lpr, lop) < 4.5 {
			t.Fatalf("color %s light mode contrast below 4.5:1: %v", tc.hex, lightM)
		}

		dp, ok := parseHexRGB(darkM.s("primary"))
		dh, _ := parseHexRGB(darkM.s("hover"))
		dpr, _ := parseHexRGB(darkM.s("press"))
		dop, _ := parseHexRGB(darkM.s("onPrimary"))
		if !ok || contrastRatio(dp, darkSurface) < 4.5 || contrastRatio(dp, darkHoverSurf) < 4.5 || contrastRatio(dp, darkSelected) < 4.5 || contrastRatio(dp, dop) < 4.5 || contrastRatio(dh, darkSelected) < 4.5 || contrastRatio(dh, dop) < 4.5 || contrastRatio(dpr, darkSelected) < 4.5 || contrastRatio(dpr, dop) < 4.5 {
			t.Fatalf("color %s dark mode contrast below 4.5:1: %v", tc.hex, darkM)
		}

		bp, ok := parseHexRGB(blackM.s("primary"))
		bh, _ := parseHexRGB(blackM.s("hover"))
		bpr, _ := parseHexRGB(blackM.s("press"))
		bop, _ := parseHexRGB(blackM.s("onPrimary"))
		bsel, okSel := parseHexRGB(blackM.s("selected"))
		// THM-14.2: every black-mode fill surface MUST be <= #161616 on every channel.
		if !ok || !okSel || bsel.R > 0x16 || bsel.G > 0x16 || bsel.B > 0x16 {
			t.Fatalf("color %s black mode selected exceeded #161616 cap: %v", tc.hex, blackM)
		}
		if contrastRatio(bp, blackBg) < 4.5 || contrastRatio(bp, blackHoverSurf) < 4.5 || contrastRatio(bp, blackOverlay) < 4.5 || contrastRatio(bp, bsel) < 4.5 || contrastRatio(bp, bop) < 4.5 || contrastRatio(bh, blackOverlay) < 4.5 || contrastRatio(bh, bop) < 4.5 || contrastRatio(bpr, blackOverlay) < 4.5 || contrastRatio(bpr, bop) < 4.5 || contrastRatio(blackText, bsel) < 4.5 {
			t.Fatalf("color %s black mode contrast below 4.5:1: %v", tc.hex, blackM)
		}
	}

	// 2. End-to-end A8 PATCH /admin/settings/site -> GET /site server-side recomputation & disabling.
	_, d := setupSharedDriveFixture(t)
	cookieAdmin := seedUserSession(d, "u-thm14-adm", "admin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	ver := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/site", cookieAdmin, nil, nil)).n("version")
	// Reject invalid primary hex or forged primaryTheme field.
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, jsonPayload(M{"version": ver, "values": M{"primary": "#FFF"}}), jsonHdr); r.Code != 400 {
		t.Fatalf("short hex primary expected 400, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, jsonPayload(M{"version": ver, "values": M{"primary": "#FFFF00", "primaryTheme": M{"light": M{"primary": "#FFFF00"}}}}), jsonHdr); r.Code != 400 {
		t.Fatalf("forged client primaryTheme key expected 400, got %d %s", r.Code, r.Body.String())
	}

	// Valid save with pure yellow #FFFF00 -> server recomputes AA-compliant primaryTheme on GET /site.
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, jsonPayload(M{"version": ver, "values": M{"primary": "#ffff00"}}), jsonHdr); r.Code != 200 {
		t.Fatalf("save #ffff00 primary expected 200, got %d %s", r.Code, r.Body.String())
	}
	siteOn := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	ptMap, _ := siteOn["primaryTheme"].(map[string]any)
	lightOut, _ := ptMap["light"].(map[string]any)
	blackOut, _ := ptMap["black"].(map[string]any)
	if siteOn.s("primary") != "#FFFF00" || fmt.Sprint(ptMap["chosen"]) != "#FFFF00" || fmt.Sprint(lightOut["primary"]) == "#FFFF00" || fmt.Sprint(blackOut["selected"]) == "" {
		t.Fatalf("GET /site missing server-recomputed AA primaryTheme for #FFFF00: %v", siteOn)
	}

	// Disable custom color (primary="") -> primaryTheme removed from GET /site while preserving user scheme preference.
	ver2 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/site", cookieAdmin, nil, nil)).n("version")
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, jsonPayload(M{"version": ver2, "values": M{"primary": ""}}), jsonHdr); r.Code != 200 {
		t.Fatalf("disable primary expected 200, got %d %s", r.Code, r.Body.String())
	}
	siteOff := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	if siteOff.has("primaryTheme") || siteOff.s("primary") != "" {
		t.Fatalf("disabling primary must clear primaryTheme on GET /site: %v", siteOff)
	}
}
