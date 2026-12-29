// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestSiteAnnouncementVisibilityScheduleAndDismissal(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	cookieAdmin := seedUserSession(d, "u-ann-adm", "admin", 64<<20)
	cookieUser := seedUserSession(d, "u-ann-usr", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	getSiteVer := func() int64 {
		rec := callDrive("GET", "/api/v1/admin/settings/site", cookieAdmin, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /admin/settings/site expected 200, got %d %s", rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).n("version")
	}

	// 1. Validation: enabled with empty text -> 400; invalid level/scope -> 400; end <= start -> 400.
	ver := getSiteVer()
	now := time.Now().UTC()
	for _, badVals := range []M{
		{"announcementEnabled": true, "announcement": M{"zh": "", "en": "", "ja": ""}},
		{"announcementEnabled": true, "announcement": M{"zh": "维护"}, "announcementLevel": "urgent"},
		{"announcementEnabled": true, "announcement": M{"zh": "维护"}, "announcementScope": "everyone"},
		{
			"announcementEnabled": true,
			"announcement":        M{"zh": "维护"},
			"announcementStart":   now.Add(2 * time.Hour).Format(time.RFC3339),
			"announcementEnd":     now.Add(1 * time.Hour).Format(time.RFC3339),
		},
	} {
		rec := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, jsonPayload(M{"version": ver, "values": badVals}), jsonHdr)
		if rec.Code != 400 {
			t.Fatalf("bad announcement payload %v expected 400, got %d %s", badVals, rec.Code, rec.Body.String())
		}
	}

	// 2. THM-12.4: Enabled with scope=logged_in -> hidden from unauthenticated GET /site, visible to logged-in users.
	rec := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, jsonPayload(M{
		"version": ver,
		"values": M{
			"announcementEnabled": true,
			"announcementLevel":   "info",
			"announcementScope":   "logged_in",
			"announcement":        M{"zh": "仅内部用户可见的维护通知", "en": "Signed-in maintenance notice"},
			"announcementStart":   now.Add(-1 * time.Hour).Format(time.RFC3339),
			"announcementEnd":     now.Add(2 * time.Hour).Format(time.RFC3339),
		},
	}), jsonHdr)
	if rec.Code != 200 {
		t.Fatalf("save logged_in announcement expected 200, got %d %s", rec.Code, rec.Body.String())
	}

	guestSiteRec := callDrive("GET", "/api/v1/site", "", nil, nil)
	if guestSiteRec.Code != 200 {
		t.Fatalf("guest GET /site expected 200, got %d", guestSiteRec.Code)
	}
	if strings.Contains(guestSiteRec.Body.String(), "仅内部用户可见") || strings.Contains(guestSiteRec.Body.String(), "Signed-in maintenance") {
		t.Fatalf("logged_in announcement leaked to unauthenticated GET /site: %s", guestSiteRec.Body.String())
	}
	guestSite := decodeJSON(t, guestSiteRec)
	if guestSite.has("announcement") || guestSite.has("announcementMeta") {
		t.Fatalf("unauthenticated GET /site must omit announcement fields when scope=logged_in: %v", guestSite)
	}

	userSiteRec := callDrive("GET", "/api/v1/site", cookieUser, nil, nil)
	if userSiteRec.Code != 200 {
		t.Fatalf("user GET /site expected 200, got %d", userSiteRec.Code)
	}
	userSite := decodeJSON(t, userSiteRec)
	meta1, _ := userSite["announcementMeta"].(map[string]any)
	hash1 := fmt.Sprint(meta1["hash"])
	if !userSite.has("announcement") || fmt.Sprint(meta1["level"]) != "info" || hash1 == "" {
		t.Fatalf("authenticated GET /site missing active announcement/meta: %v", userSite)
	}

	// 3. THM-12.2: Account-level dismissal persists via PATCH /me -> GET /me; changing level rotates hash.
	if r := callDrive("PATCH", "/api/v1/me", cookieUser, jsonPayload(M{"preferences": M{"dismissedAnnouncement": hash1}}), jsonHdr); r.Code != 200 {
		t.Fatalf("PATCH /me dismissedAnnouncement expected 200, got %d %s", r.Code, r.Body.String())
	}
	meAfter := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieUser, nil, nil))
	prefsMap, _ := meAfter["preferences"].(map[string]any)
	if fmt.Sprint(prefsMap["dismissedAnnouncement"]) != hash1 {
		t.Fatalf("expected persisted dismissedAnnouncement=%q, got %v", hash1, prefsMap)
	}

	// Upgrade level to important & scope to public: guest now sees it, and hash changes so dismissed users see it again.
	ver = getSiteVer()
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, jsonPayload(M{
		"version": ver,
		"values": M{
			"announcementLevel": "important",
			"announcementScope": "public",
		},
	}), jsonHdr); r.Code != 200 {
		t.Fatalf("switch announcement to public/important expected 200, got %d %s", r.Code, r.Body.String())
	}
	pubSite := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	meta2, _ := pubSite["announcementMeta"].(map[string]any)
	hash2 := fmt.Sprint(meta2["hash"])
	if !pubSite.has("announcement") || fmt.Sprint(meta2["level"]) != "important" || hash2 == "" || hash2 == hash1 {
		t.Fatalf("public important announcement expected new hash != %q, got %v", hash1, pubSite)
	}

	// 4. Server-time schedule window: future window hides announcement; expired window hides announcement.
	ver = getSiteVer()
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, jsonPayload(M{
		"version": ver,
		"values": M{
			"announcementStart": now.Add(1 * time.Hour).Format(time.RFC3339),
			"announcementEnd":   now.Add(2 * time.Hour).Format(time.RFC3339),
		},
	}), jsonHdr); r.Code != 200 {
		t.Fatalf("set future schedule expected 200, got %d %s", r.Code, r.Body.String())
	}
	if s := decodeJSON(t, callDrive("GET", "/api/v1/site", cookieUser, nil, nil)); s.has("announcement") {
		t.Fatalf("future announcement must not appear before server start time: %v", s)
	}

	ver = getSiteVer()
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, jsonPayload(M{
		"version": ver,
		"values": M{
			"announcementStart": now.Add(-2 * time.Hour).Format(time.RFC3339),
			"announcementEnd":   now.Add(-1 * time.Hour).Format(time.RFC3339),
		},
	}), jsonHdr); r.Code != 200 {
		t.Fatalf("set expired schedule expected 200, got %d %s", r.Code, r.Body.String())
	}
	if s := decodeJSON(t, callDrive("GET", "/api/v1/site", cookieUser, nil, nil)); s.has("announcement") {
		t.Fatalf("expired announcement must not appear after server end time: %v", s)
	}
}
