// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestFolderCursorPaginationTiesShareAndAudioTail(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "pg-a", "user", 64<<20)
	cookieB := seedUserSession(d, "pg-b", "user", 64<<20)
	cookieC := seedUserSession(d, "pg-c", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	// Build a shared root under a private ancestor to also assert share-boundary isolation across pages.
	secretParent := mkdir(cookieA, "", "PrivateAncestor")
	dirID := mkdir(cookieA, secretParent, "AlbumDir")
	otherDirID := mkdir(cookieA, "", "OtherDir")

	// Seed synthetic metadata rows (no heavy disk writes):
	// 3 subfolders + 197 files = 200 items initially, with many identical size (1024) and updatedAt ties.
	d.rows("insert into blobs(id,pool,size,hash) values('pg-blob-1024','default',1024,repeat('a',64)),('pg-blob-2048','default',2048,repeat('b',64)),('pg-blob-512','default',512,repeat('c',64))")
	const tieTS = "2026-06-01T12:00:00.123456Z"
	const olderTS = "2026-05-01T08:00:00.000001Z"
	const newerTS = "2026-07-01T18:30:00.654321Z"

	for i := 1; i <= 3; i++ {
		fid := fmt.Sprintf("pg-sub-%02d", i)
		nm := fmt.Sprintf("Sub-%02d", i)
		ts := tieTS
		if i == 1 {
			ts = olderTS
		} else if i == 3 {
			ts = newerTS
		}
		d.rows("insert into files(id,owner,parent,name,kind,author,created,updated) values($1,'pg-a',$2,$3,'folder','pg-a',$4::timestamptz,$4::timestamptz)", fid, dirID, nm, ts)
	}
	for i := 1; i <= 197; i++ {
		fid := fmt.Sprintf("pg-file-%03d", i)
		nm := fmt.Sprintf("item-%03d.txt", i)
		if i == 1 {
			nm = "a-first-track.mp3"
		}
		blob := "pg-blob-1024"
		ts := tieTS
		if i%40 == 0 {
			blob = "pg-blob-2048"
			ts = newerTS
		} else if i%35 == 0 {
			blob = "pg-blob-512"
			ts = olderTS
		}
		d.rows("insert into files(id,owner,parent,name,kind,author,created,updated) values($1,'pg-a',$2,$3,'file','pg-a',$4::timestamptz,$4::timestamptz)", fid, dirID, nm, ts)
		d.rows("insert into versions(id,file,blob,author,created) values($1,$2,$3,'pg-a',$4::timestamptz)", "pg-ver-"+fid, fid, blob, ts)
	}

	// 1. Exact 200 items: single bounded page, hasMore=false, no nextCursor, changeCursor present.
	r200 := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID), cookieA, nil, nil)
	if r200.Code != 200 {
		t.Fatalf("200-item folder browse failed: %d %s", r200.Code, r200.Body.String())
	}
	if strings.Contains(r200.Body.String(), `"_sortName"`) {
		t.Fatal("internal _sortName leaked in JSON response")
	}
	m200 := decodeJSON(t, r200)
	items200 := m200["items"].([]any)
	if len(items200) != 200 {
		t.Fatalf("expected 200 items, got %d", len(items200))
	}
	if m200["hasMore"] != false {
		t.Fatalf("expected hasMore=false for 200 items, got %v", m200["hasMore"])
	}
	if m200.s("nextCursor") != "" {
		t.Fatalf("expected empty nextCursor for 200 items, got %q", m200.s("nextCursor"))
	}
	if m200.s("changeCursor") == "" {
		t.Fatal("expected changeCursor on folder listing")
	}

	// 2. Add item #201 as an audio file that sorts onto Page 2 under name asc.
	d.rows("insert into files(id,owner,parent,name,kind,author,created,updated) values('pg-audio-tail','pg-a',$1,'z-tail-track.mp3','file','pg-a',$2::timestamptz,$2::timestamptz)", dirID, tieTS)
	d.rows("insert into versions(id,file,blob,author,created) values('pg-ver-tail','pg-audio-tail','pg-blob-1024','pg-a',$1::timestamptz)", tieTS)

	p1Rec := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc", cookieA, nil, nil)
	if p1Rec.Code != 200 {
		t.Fatalf("201-item page 1 failed: %d %s", p1Rec.Code, p1Rec.Body.String())
	}
	p1 := decodeJSON(t, p1Rec)
	p1Items := p1["items"].([]any)
	if len(p1Items) != 200 || p1["hasMore"] != true {
		t.Fatalf("expected 200 items & hasMore=true on page 1, got len=%d hasMore=%v", len(p1Items), p1["hasMore"])
	}
	cur1 := p1.s("nextCursor")
	if cur1 == "" || cur1 == p1.s("changeCursor") {
		t.Fatalf("expected distinct non-empty nextCursor vs changeCursor, got next=%q change=%q", cur1, p1.s("changeCursor"))
	}
	// Folders must strictly precede files on page 1.
	for i := 0; i < 3; i++ {
		if M(p1Items[i].(map[string]any)).s("kind") != "folder" {
			t.Fatalf("expected folder at index %d, got %v", i, p1Items[i])
		}
	}
	if M(p1Items[3].(map[string]any)).s("name") != "a-first-track.mp3" {
		t.Fatalf("expected a-first-track.mp3 right after folders, got %v", p1Items[3])
	}

	p2Rec := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&cursor="+url.QueryEscape(cur1), cookieA, nil, nil)
	if p2Rec.Code != 200 {
		t.Fatalf("201-item page 2 failed: %d %s", p2Rec.Code, p2Rec.Body.String())
	}
	p2 := decodeJSON(t, p2Rec)
	p2Items := p2["items"].([]any)
	if len(p2Items) != 1 || p2["hasMore"] != false || p2.s("nextCursor") != "" {
		t.Fatalf("expected 1 item & hasMore=false on page 2, got len=%d hasMore=%v next=%q", len(p2Items), p2["hasMore"], p2.s("nextCursor"))
	}
	if M(p2Items[0].(map[string]any)).s("name") != "z-tail-track.mp3" {
		t.Fatalf("expected z-tail-track.mp3 on page 2, got %v", p2Items[0])
	}

	// 3. Cross-page stability across ALL 6 (sort, order) combinations with tied sizes & timestamps (limit=60 -> 4 pages).
	walkAll := func(cookie, targetDir, sortKey, orderDir string, lim int) []M {
		t.Helper()
		var all []M
		seen := map[string]bool{}
		cursor := ""
		for page := 0; page < 10; page++ {
			q := fmt.Sprintf("/api/v1/files?parentId=%s&sort=%s&order=%s&limit=%d", url.QueryEscape(targetDir), sortKey, orderDir, lim)
			if cursor != "" {
				q += "&cursor=" + url.QueryEscape(cursor)
			}
			rec := callDrive("GET", q, cookie, nil, nil)
			if rec.Code != 200 {
				t.Fatalf("walk %s/%s page %d failed: %d %s", sortKey, orderDir, page, rec.Code, rec.Body.String())
			}
			res := decodeJSON(t, rec)
			batch := res["items"].([]any)
			if len(batch) > lim {
				t.Fatalf("walk %s/%s page %d exceeded limit %d: got %d", sortKey, orderDir, page, lim, len(batch))
			}
			for _, raw := range batch {
				it := M(raw.(map[string]any))
				fid := it.s("id")
				if seen[fid] {
					t.Fatalf("duplicate item %s across pages for %s/%s", fid, sortKey, orderDir)
				}
				seen[fid] = true
				all = append(all, it)
			}
			if res["hasMore"] != true {
				if res.s("nextCursor") != "" {
					t.Fatalf("unexpected nextCursor when hasMore=false for %s/%s", sortKey, orderDir)
				}
				break
			}
			cursor = res.s("nextCursor")
			if cursor == "" {
				t.Fatalf("missing nextCursor when hasMore=true for %s/%s", sortKey, orderDir)
			}
		}
		return all
	}

	for _, tc := range [][2]string{
		{"name", "asc"}, {"name", "desc"},
		{"size", "asc"}, {"size", "desc"},
		{"updatedAt", "asc"}, {"updatedAt", "desc"},
	} {
		got := walkAll(cookieA, dirID, tc[0], tc[1], 60)
		if len(got) != 201 {
			t.Fatalf("sort=%s order=%s expected 201 unique items, got %d", tc[0], tc[1], len(got))
		}
		// Folders MUST precede files in every sort/order combination.
		seenFile := false
		for i, it := range got {
			if it.s("kind") == "folder" {
				if seenFile {
					t.Fatalf("sort=%s order=%s placed folder %s after file at index %d", tc[0], tc[1], it.s("name"), i)
				}
			} else {
				seenFile = true
			}
		}
		// Verify primary sort monotonicity & deterministic tie order among files.
		for i := 4; i < len(got); i++ {
			prev, cur := got[i-1], got[i]
			switch tc[0] {
			case "name":
				a, b := strings.ToLower(prev.s("name")), strings.ToLower(cur.s("name"))
				if (tc[1] == "asc" && a > b) || (tc[1] == "desc" && a < b) {
					t.Fatalf("name/%s out of order at %d: %q vs %q", tc[1], i, a, b)
				}
			case "size":
				a, b := prev.n("size"), cur.n("size")
				if (tc[1] == "asc" && a > b) || (tc[1] == "desc" && a < b) {
					t.Fatalf("size/%s out of order at %d: %d vs %d", tc[1], i, a, b)
				}
				if a == b {
					na, nb := strings.ToLower(prev.s("name")), strings.ToLower(cur.s("name"))
					if na > nb || (na == nb && prev.s("id") >= cur.s("id")) {
						t.Fatalf("size/%s tie order broken at %d: (%q,%s) vs (%q,%s)", tc[1], i, na, prev.s("id"), nb, cur.s("id"))
					}
				}
			case "updatedAt":
				ta, ea := time.Parse(time.RFC3339Nano, prev.s("updatedAt"))
				tb, eb := time.Parse(time.RFC3339Nano, cur.s("updatedAt"))
				if ea != nil || eb != nil {
					t.Fatalf("updatedAt parse error at %d: %v / %v", i, ea, eb)
				}
				if (tc[1] == "asc" && ta.After(tb)) || (tc[1] == "desc" && ta.Before(tb)) {
					t.Fatalf("updatedAt/%s out of order at %d: %q vs %q", tc[1], i, prev.s("updatedAt"), cur.s("updatedAt"))
				}
				if ta.Equal(tb) {
					na, nb := strings.ToLower(prev.s("name")), strings.ToLower(cur.s("name"))
					if na > nb || (na == nb && prev.s("id") >= cur.s("id")) {
						t.Fatalf("updatedAt/%s tie order broken at %d: (%q,%s) vs (%q,%s)", tc[1], i, na, prev.s("id"), nb, cur.s("id"))
					}
				}
			}
		}
	}

	// 4. Cursor, type & limit validation (400 on cross-sort, cross-folder, corrupt cursor, invalid type, or out-of-range limit).
	// Also verify seeding type=audio and filter=... directly from an unfiltered page cursor skips arbitrary non-audio / non-matching pages in one bounded query.
	audioTailRec := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&type=audio&cursor="+url.QueryEscape(cur1), cookieA, nil, nil)
	if audioTailRec.Code != 200 {
		t.Fatalf("audio tail from unfiltered cursor failed: %d %s", audioTailRec.Code, audioTailRec.Body.String())
	}
	audioTail := decodeJSON(t, audioTailRec)
	audioTailItems := audioTail["items"].([]any)
	if len(audioTailItems) != 1 || M(audioTailItems[0].(map[string]any)).s("name") != "z-tail-track.mp3" || audioTail["hasMore"] != false {
		t.Fatalf("expected single z-tail-track.mp3 from audio tail, got %v", audioTail)
	}
	// Seed filtered continuation across >5 non-matching pages (limit=10 on page 1 -> 19 pages before z-tail-track.mp3).
	p1Small := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&limit=10", cookieA, nil, nil))
	smallCur := p1Small.s("nextCursor")
	filtTailRec := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&filter=z-tail&cursor="+url.QueryEscape(smallCur), cookieA, nil, nil)
	if filtTailRec.Code != 200 {
		t.Fatalf("filtered tail from small page 1 cursor failed: %d %s", filtTailRec.Code, filtTailRec.Body.String())
	}
	filtTail := decodeJSON(t, filtTailRec)
	filtTailItems := filtTail["items"].([]any)
	if len(filtTailItems) != 1 || M(filtTailItems[0].(map[string]any)).s("name") != "z-tail-track.mp3" || filtTail["hasMore"] != false {
		t.Fatalf("expected single z-tail-track.mp3 from filtered tail across 19 pages, got %v", filtTail)
	}
	audioAcross19Rec := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&type=audio&cursor="+url.QueryEscape(smallCur), cookieA, nil, nil)
	if audioAcross19Rec.Code != 200 {
		t.Fatalf("audio tail across 19 non-audio pages failed: %d %s", audioAcross19Rec.Code, audioAcross19Rec.Body.String())
	}
	audioAcross19 := decodeJSON(t, audioAcross19Rec)
	if items19 := audioAcross19["items"].([]any); len(items19) != 1 || M(items19[0].(map[string]any)).s("name") != "z-tail-track.mp3" {
		t.Fatalf("expected z-tail-track.mp3 in one bounded query across 19 non-audio pages, got %v", audioAcross19)
	}
	// Combined type=audio + filter narrowing from an unfiltered cursor returns the matching tail track in one bounded query.
	audioFiltRec := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&type=audio&filter=z-tail&cursor="+url.QueryEscape(smallCur), cookieA, nil, nil)
	if audioFiltRec.Code != 200 {
		t.Fatalf("combined audio+filter tail failed: %d %s", audioFiltRec.Code, audioFiltRec.Body.String())
	}
	if itemsAF := decodeJSON(t, audioFiltRec)["items"].([]any); len(itemsAF) != 1 || M(itemsAF[0].(map[string]any)).s("name") != "z-tail-track.mp3" {
		t.Fatalf("expected z-tail-track.mp3 for combined audio+filter tail, got %v", itemsAF)
	}
	// Narrowing a filtered cursor to type=audio with the same filter succeeds; widening or switching filter returns 400.
	filtPage1 := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&filter=track&limit=1", cookieA, nil, nil))
	filtCur := filtPage1.s("nextCursor")
	if filtCur == "" {
		t.Fatal("expected nextCursor when limit=1 on 2 matching 'track' items")
	}
	filtToAudioRec := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&type=audio&filter=track&cursor="+url.QueryEscape(filtCur), cookieA, nil, nil)
	if filtToAudioRec.Code != 200 {
		t.Fatalf("narrowing filtered cursor to audio failed: %d %s", filtToAudioRec.Code, filtToAudioRec.Body.String())
	}
	if itemsFA := decodeJSON(t, filtToAudioRec)["items"].([]any); len(itemsFA) != 1 || M(itemsFA[0].(map[string]any)).s("name") != "z-tail-track.mp3" {
		t.Fatalf("expected z-tail-track.mp3 when narrowing filtered cursor to audio, got %v", itemsFA)
	}
	// Narrowed cursor (type=audio) MUST be rejected when widened back to unfiltered listing.
	audP1 := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&type=audio&limit=1", cookieA, nil, nil))
	audCur := audP1.s("nextCursor")
	if audCur == "" {
		t.Fatal("expected nextCursor when limit=1 on 2 audio files")
	}

	badPaths := []string{
		"/api/v1/files?parentId=" + url.QueryEscape(dirID) + "&sort=size&order=desc&cursor=" + url.QueryEscape(cur1),
		"/api/v1/files?parentId=" + url.QueryEscape(otherDirID) + "&sort=name&order=asc&cursor=" + url.QueryEscape(cur1),
		"/api/v1/files?parentId=" + url.QueryEscape(dirID) + "&sort=name&order=asc&cursor=" + url.QueryEscape(audCur),
		"/api/v1/files?parentId=" + url.QueryEscape(dirID) + "&sort=name&order=asc&cursor=" + url.QueryEscape(filtCur),
		"/api/v1/files?parentId=" + url.QueryEscape(dirID) + "&sort=name&order=asc&filter=other&cursor=" + url.QueryEscape(filtCur),
		"/api/v1/files?parentId=" + url.QueryEscape(dirID) + "&filter=" + strings.Repeat("a", 256),
		"/api/v1/files?parentId=" + url.QueryEscape(dirID) + "&type=video",
		"/api/v1/files?parentId=" + url.QueryEscape(dirID) + "&cursor=not-valid-base64!!!",
		"/api/v1/files?parentId=" + url.QueryEscape(dirID) + "&limit=0",
		"/api/v1/files?parentId=" + url.QueryEscape(dirID) + "&limit=201",
	}
	for _, p := range badPaths {
		if rec := callDrive("GET", p, cookieA, nil, nil); rec.Code != 400 {
			t.Fatalf("expected 400 for %s, got %d %s", p, rec.Code, rec.Body.String())
		}
	}

	// 5. Shared folder permission across pages + unauthorized & post-revoke cursor rejection.
	d.rows("insert into shares(id,file,uid,permission) values('sh-pg-b',$1,'pg-b','read')", dirID)
	bP1Rec := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc", cookieB, nil, nil)
	if bP1Rec.Code != 200 {
		t.Fatalf("sharee page 1 failed: %d %s", bP1Rec.Code, bP1Rec.Body.String())
	}
	if strings.Contains(bP1Rec.Body.String(), "PrivateAncestor") || strings.Contains(bP1Rec.Body.String(), secretParent) {
		t.Fatal("sharee page 1 leaked ancestor above share root")
	}
	bP1 := decodeJSON(t, bP1Rec)
	bCur := bP1.s("nextCursor")
	if len(bP1["items"].([]any)) != 200 || bP1["hasMore"] != true || bCur == "" {
		t.Fatalf("sharee page 1 unexpected: len=%d hasMore=%v", len(bP1["items"].([]any)), bP1["hasMore"])
	}
	bP2Rec := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&cursor="+url.QueryEscape(bCur), cookieB, nil, nil)
	if bP2Rec.Code != 200 {
		t.Fatalf("sharee page 2 failed: %d %s", bP2Rec.Code, bP2Rec.Body.String())
	}
	bP2 := decodeJSON(t, bP2Rec)
	bP2Items := bP2["items"].([]any)
	if len(bP2Items) != 1 || M(bP2Items[0].(map[string]any)).s("name") != "z-tail-track.mp3" || bP2["hasMore"] != false {
		t.Fatalf("sharee page 2 expected z-tail-track.mp3 tail, got %v", bP2)
	}
	// Unauthorized user C cannot use sharee B's cursor.
	if recC := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&cursor="+url.QueryEscape(bCur), cookieC, nil, nil); recC.Code != 404 {
		t.Fatalf("unauthorized user C expected 404 with valid cursor, got %d", recC.Code)
	}
	// Revoking share immediately blocks subsequent page fetches even with a previously valid cursor.
	d.rows("delete from shares where id='sh-pg-b'")
	if recRev := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(dirID)+"&sort=name&order=asc&cursor="+url.QueryEscape(bCur), cookieB, nil, nil); recRev.Code != 404 {
		t.Fatalf("revoked sharee B expected 404 on next page, got %d", recRev.Code)
	}
}
