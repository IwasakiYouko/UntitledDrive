// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestSearchScopeAndTypeFilterContract(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "srch-typ-a", "user", 64<<20)
	cookieB := seedUserSession(d, "srch-typ-b", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name string, payload []byte) string {
		body, ct := multipartBody(t, parentID, name, payload)
		rec := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	idsOf := func(t *testing.T, urlPath string) map[string]bool {
		t.Helper()
		rec := callDrive("GET", urlPath, cookieA, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET %s expected 200, got %d %s", urlPath, rec.Code, rec.Body.String())
		}
		out := map[string]bool{}
		for _, raw := range decodeJSON(t, rec)["items"].([]any) {
			out[M(raw.(map[string]any)).s("id")] = true
		}
		return out
	}

	// Build scoped subtree + outside root + private unshared item owned by B.
	proj := mkdir(cookieA, "", "ProjectRoot")
	subFolder := mkdir(cookieA, proj, "alpha-folder")
	imgID := upload(cookieA, proj, "alpha-pic.png", []byte("img"))
	vidID := upload(cookieA, subFolder, "alpha-clip.mp4", []byte("vid"))
	audID := upload(cookieA, subFolder, "alpha-song.mp3", []byte("aud"))
	docID := upload(cookieA, proj, "alpha-note.md", []byte("doc"))
	zipID := upload(cookieA, proj, "alpha-pack.zip", []byte("zip"))
	othID := upload(cookieA, subFolder, "alpha-data.bin", []byte("oth"))
	outsideImg := upload(cookieA, "", "alpha-outside.jpg", []byte("out"))
	_ = upload(cookieB, "", "alpha-secret-b.png", []byte("secret"))

	// 1. All 7 FILE-09 type filters applied at DB query level across all visible items.
	wantAll := map[string][]string{
		"folder": {subFolder},
		"image":  {imgID, outsideImg},
		"video":  {vidID},
		"audio":  {audID},
		"doc":    {docID},
		"zip":    {zipID},
		"other":  {othID},
	}
	for typ, want := range wantAll {
		got := idsOf(t, "/api/v1/files?q=alpha&type="+typ)
		if len(got) != len(want) {
			t.Fatalf("type=%s expected %d items (%v), got %v", typ, len(want), want, got)
		}
		for _, id := range want {
			if !got[id] {
				t.Fatalf("type=%s missing expected id %s (got %v)", typ, id, got)
			}
		}
	}

	// 2. Folder scope (current folder & subfolders) excludes outside matches and self.
	scopedImg := idsOf(t, "/api/v1/files?q=alpha&type=image&parentId="+proj)
	if len(scopedImg) != 1 || !scopedImg[imgID] || scopedImg[outsideImg] {
		t.Fatalf("scoped image search expected only %s, got %v", imgID, scopedImg)
	}
	scopedAll := idsOf(t, "/api/v1/files?q=alpha&parentId="+proj)
	if len(scopedAll) != 7 || scopedAll[proj] || scopedAll[outsideImg] {
		t.Fatalf("scoped search expected 7 descendants, got %v", scopedAll)
	}

	// 3. Server-side type filter applies BEFORE the result cap (simulated with searchMaxResults=2),
	// so typed items are not dropped when more than searchMaxResults other items match q.
	prevMax := searchMaxResults
	searchMaxResults = 2
	defer func() { searchMaxResults = prevMax }()
	cappedAll := idsOf(t, "/api/v1/files?q=alpha")
	if len(cappedAll) != 2 {
		t.Fatalf("expected capped unfiltered search to return 2, got %d", len(cappedAll))
	}
	for typ, want := range map[string]string{
		"folder": subFolder,
		"video":  vidID,
		"audio":  audID,
		"doc":    docID,
		"zip":    zipID,
		"other":  othID,
	} {
		got := idsOf(t, "/api/v1/files?q=alpha&type="+typ)
		if len(got) != 1 || !got[want] {
			t.Fatalf("capped search with server-side type=%s expected [%s], got %v", typ, want, got)
		}
	}

	// 4. Invalid type parameter returns 400; unauthorized parentId returns 404.
	if rec := callDrive("GET", "/api/v1/files?q=alpha&type=bogus", cookieA, nil, nil); rec.Code != 400 {
		t.Fatalf("invalid search type expected 400, got %d %s", rec.Code, rec.Body.String())
	}
	otherDir := mkdir(cookieB, "", "SecretB")
	if rec := callDrive("GET", "/api/v1/files?q=alpha&parentId="+otherDir, cookieA, nil, nil); rec.Code != 404 {
		t.Fatalf("unauthorized parentId expected 404, got %d %s", rec.Code, rec.Body.String())
	}
}
