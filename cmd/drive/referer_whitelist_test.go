// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPublicLinkRefererWhitelistSingleDirectZipAndAuthIsolation(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "ref-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "ref-admin", "admin", 64<<20)
	cookieOwner := seedUserSession(d, "ref-owner", "user", 64<<20)
	cookieSharee := seedUserSession(d, "ref-sharee", "user", 64<<20)
	d.rows("update users set display_name='分享主',email='ref-owner@example.test',verified=true where id='ref-owner'")
	d.rows("update users set display_name='只读成员',email='ref-sharee@example.test',verified=true where id='ref-sharee'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name, body string) string {
		t.Helper()
		buf, ct := multipartBody(t, parentID, name, []byte(body))
		rec := callDrive("POST", "/api/v1/files", cookie, buf, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	patchLinks := func(valsJSON string) *httptest.ResponseRecorder {
		t.Helper()
		ver := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
		body := fmt.Sprintf(`{"version":%d,"values":%s}`, ver, valsJSON)
		return callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(body), jsonHdr)
	}

	singleID := upload(cookieOwner, "", "doc.txt", "single-file-payload")
	dirID := mkdir(cookieOwner, "", "PubDir")
	sharedFileID := upload(cookieOwner, dirID, "inside.txt", "folder-item-payload")

	// Share PubDir read-only with sharee to verify logged-in shared downloads stay unaffected.
	if r := callDrive("POST", "/api/v1/shares", cookieOwner, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"ref-sharee@example.test","permission":"read"}`, dirID)), jsonHdr); r.Code != 200 {
		t.Fatalf("create in-site share failed: %d %s", r.Code, r.Body.String())
	}

	// Create public links: one file link with direct=true, one folder link.
	fileLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieOwner, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"direct":true}`, singleID)), jsonHdr))
	fileTok, fileLinkID := fileLink.s("token"), fileLink.s("id")
	dirLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieOwner, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, dirID)), jsonHdr))
	dirTok, dirLinkID := dirLink.s("token"), dirLink.s("id")
	if fileTok == "" || dirTok == "" {
		t.Fatalf("expected public tokens, got file=%v dir=%v", fileLink, dirLink)
	}

	// 1. Factory default: blockHotlink=false, refererWhitelist=[] -> external Referer allowed everywhere.
	initCfg := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))
	initVals := M(initCfg["values"].(map[string]any))
	if initVals.b("blockHotlink") {
		t.Fatalf("expected default blockHotlink=false, got %v", initVals)
	}
	if wl, ok := initVals["refererWhitelist"].([]any); !ok || len(wl) != 0 {
		t.Fatalf("expected default empty refererWhitelist array, got %#v", initVals["refererWhitelist"])
	}
	extHdr := map[string]string{"Referer": "https://external.example/page"}
	if r := callDrive("GET", "/api/v1/public/"+fileTok+"/download", "", nil, extHdr); r.Code != 200 || r.Body.String() != "single-file-payload" {
		t.Fatalf("default single download expected 200, got %d %q", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/d/"+fileTok+"/doc.txt", "", nil, extHdr); r.Code != 200 || r.Body.String() != "single-file-payload" {
		t.Fatalf("default direct link expected 200, got %d %q", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/public/"+dirTok+"/download", "", nil, extHdr); r.Code != 200 {
		t.Fatalf("default public folder ZIP expected 200, got %d %s", r.Code, r.Body.String())
	} else if got := readZIPMap(t, r.Body.Bytes()); string(got["PubDir/inside.txt"]) != "folder-item-payload" {
		t.Fatalf("default public folder ZIP content mismatch: %v", got)
	}

	// 2. Permission boundary & strict whitelist validation (no wildcards, paths, bare hosts, credentials, non-http(s)).
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieAdmin, strings.NewReader(`{"version":1,"values":{"refererWhitelist":["https://partner.example.com"]}}`), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin PATCH links expected 403, got %d", r.Code)
	}
	invalidPayloads := []string{
		`{"refererWhitelist":["https://*.example.com"]}`,
		`{"refererWhitelist":["partner.example.com"]}`,
		`{"refererWhitelist":[".partner.example.com"]}`,
		`{"refererWhitelist":["https://partner.example.com/subpath"]}`,
		`{"refererWhitelist":["https://partner.example.com?a=1"]}`,
		`{"refererWhitelist":["https://partner.example.com#top"]}`,
		`{"refererWhitelist":["https://user@partner.example.com"]}`,
		`{"refererWhitelist":["javascript:alert(1)"]}`,
		`{"refererWhitelist":["https://partner.example.com:"]}`,
		`{"refererWhitelist":["https://partner.example.com:70000"]}`,
		`{"refererWhitelist":"https://partner.example.com"}`,
		`{"refererWhitelist":[123]}`,
		`{"blockHotlink":"yes"}`,
	}
	for _, p := range invalidPayloads {
		if r := patchLinks(p); r.Code != 400 {
			t.Fatalf("invalid links payload %s expected 400, got %d %s", p, r.Code, r.Body.String())
		}
	}

	// Valid entries normalize lowercase, strip default ports and trailing "/", support IPv6, and deduplicate.
	saveRec := patchLinks(`{"blockHotlink":false,"refererWhitelist":["HTTPS://Partner.Example.COM:443/","http://127.0.0.1:5173","https://[::1]:443","https://partner.example.com"]}`)
	if saveRec.Code != 200 {
		t.Fatalf("save valid refererWhitelist failed: %d %s", saveRec.Code, saveRec.Body.String())
	}
	savedVals := M(decodeJSON(t, saveRec)["values"].(map[string]any))
	gotWL := savedVals["refererWhitelist"].([]any)
	wantWL := []string{"https://partner.example.com", "http://127.0.0.1:5173", "https://[::1]"}
	if len(gotWL) != len(wantWL) {
		t.Fatalf("normalized refererWhitelist length mismatch: got %v want %v", gotWL, wantWL)
	}
	for i, w := range wantWL {
		if fmt.Sprint(gotWL[i]) != w {
			t.Fatalf("normalized refererWhitelist[%d]=%v want %s", i, gotWL[i], w)
		}
	}

	// 3. Active whitelist enforcement (blockHotlink=false, refererWhitelist non-empty):
	// Allowed: empty Referer (B1.20 LNK-07 default), self origin, and exact whitelisted origins.
	allowedRefs := []string{
		"",
		"http://127.0.0.1:8080/s/" + fileTok,
		"https://partner.example.com/post/42?src=1",
		"HTTPS://PARTNER.EXAMPLE.COM:443/embed",
		"http://127.0.0.1:5173/app",
		"https://[::1]/view",
	}
	for _, ref := range allowedRefs {
		hdr := map[string]string{}
		if ref != "" {
			hdr["Referer"] = ref
		}
		if r := callDrive("GET", "/api/v1/public/"+fileTok+"/download", "", nil, hdr); r.Code != 200 || r.Body.String() != "single-file-payload" {
			t.Fatalf("allowed Referer %q on public single download expected 200, got %d %s", ref, r.Code, r.Body.String())
		}
		if r := callDrive("GET", "/d/"+fileTok+"/doc.txt", "", nil, hdr); r.Code != 200 || r.Body.String() != "single-file-payload" {
			t.Fatalf("allowed Referer %q on direct link expected 200, got %d %s", ref, r.Code, r.Body.String())
		}
		if r := callDrive("GET", "/api/v1/public/"+dirTok+"/download", "", nil, hdr); r.Code != 200 {
			t.Fatalf("allowed Referer %q on public folder ZIP expected 200, got %d %s", ref, r.Code, r.Body.String())
		} else if got := readZIPMap(t, r.Body.Bytes()); string(got["PubDir/inside.txt"]) != "folder-item-payload" {
			t.Fatalf("allowed Referer %q public folder ZIP mismatch: %v", ref, got)
		}
	}

	// Disallowed: non-whitelisted, subdomain (no implicit subdomain match), wrong scheme/port, spoofs, malformed.
	fileDownloadsBefore := d.one("select downloads from links where id=$1", fileLinkID).n("downloads")
	fileVisitsBefore := d.one("select count(*) c from visits where link=$1", fileLinkID).n("c")
	dirDownloadsBefore := d.one("select downloads from links where id=$1", dirLinkID).n("downloads")
	dirVisitsBefore := d.one("select count(*) c from visits where link=$1", dirLinkID).n("c")

	blockedRefs := []string{
		"https://evil.example/hotlink",
		"https://sub.partner.example.com/page",
		"http://partner.example.com/page",
		"https://partner.example.com:8443/page",
		"https://partner.example.com.evil.com/page",
		"https://partner.example.com@evil.com/page",
		"javascript:alert(1)",
		"   ",
	}
	for _, ref := range blockedRefs {
		hdr := map[string]string{"Referer": ref}
		for _, tc := range []struct{ method, path string }{
			{"GET", "/api/v1/public/" + fileTok + "/download"},
			{"HEAD", "/api/v1/public/" + fileTok + "/download"},
			{"GET", "/d/" + fileTok + "/doc.txt"},
			{"HEAD", "/d/" + fileTok + "/doc.txt"},
			{"GET", "/api/v1/public/" + dirTok + "/download"},
			{"HEAD", "/api/v1/public/" + dirTok + "/download"},
			{"GET", "/api/v1/public/" + dirTok + "/download?queue=1"},
		} {
			r := callDrive(tc.method, tc.path, "", nil, hdr)
			if r.Code != 403 {
				t.Fatalf("blocked Referer %q on %s %s expected 403, got %d %s", ref, tc.method, tc.path, r.Code, r.Body.String())
			}
			if tc.method != "HEAD" {
				if code := decodeJSON(t, r).s("code"); code != "referer_forbidden" {
					t.Fatalf("blocked Referer %q on %s %s expected code=referer_forbidden, got %q", ref, tc.method, tc.path, code)
				}
			}
		}
	}
	// Rejected requests must NOT consume downloads count or record visits.
	if got := d.one("select downloads from links where id=$1", fileLinkID).n("downloads"); got != fileDownloadsBefore {
		t.Fatalf("blocked file requests mutated downloads: before=%d after=%d", fileDownloadsBefore, got)
	}
	if got := d.one("select count(*) c from visits where link=$1", fileLinkID).n("c"); got != fileVisitsBefore {
		t.Fatalf("blocked file requests recorded visits: before=%d after=%d", fileVisitsBefore, got)
	}
	if got := d.one("select downloads from links where id=$1", dirLinkID).n("downloads"); got != dirDownloadsBefore {
		t.Fatalf("blocked folder ZIP requests mutated downloads: before=%d after=%d", dirDownloadsBefore, got)
	}
	if got := d.one("select count(*) c from visits where link=$1", dirLinkID).n("c"); got != dirVisitsBefore {
		t.Fatalf("blocked folder ZIP requests recorded visits: before=%d after=%d", dirVisitsBefore, got)
	}

	// 4. Public folder ZIP SSE (?queue=1 -> ready -> ?bundleTicket=):
	// First verify allowed partner Referer completes end-to-end; then verify mid-handoff whitelist tightening rejects 403 and releases slot.
	openPublicZipTicket := func(ref string) (string, context.CancelFunc, <-chan struct{}) {
		t.Helper()
		qCtx, qCancel := context.WithCancel(context.Background())
		qReq := httptest.NewRequest("GET", "http://127.0.0.1:8080/api/v1/public/"+dirTok+"/download?queue=1", nil).WithContext(qCtx)
		qReq.Header.Set("Accept", "text/event-stream")
		if ref != "" {
			qReq.Header.Set("Referer", ref)
		}
		pw := newMultiSSERecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			serve(pw, qReq)
		}()
		var tk string
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			for _, ev := range parseSSEEvents(pw.snapshot()) {
				if ev.Event == "ready" {
					tk = M(decode([]byte(ev.Data)).(map[string]any)).s("ticket")
				}
			}
			if tk != "" {
				return tk, qCancel, done
			}
			time.Sleep(15 * time.Millisecond)
		}
		qCancel()
		<-done
		t.Fatalf("expected SSE ready ticket for Referer %q, got %s", ref, pw.snapshot())
		return "", nil, nil
	}

	tkOK, cancelOK, doneOK := openPublicZipTicket("https://partner.example.com/share-embed")
	claimOK := callDrive("GET", "/api/v1/public/"+dirTok+"/download?bundleTicket="+tkOK, "", nil, map[string]string{"Referer": "https://partner.example.com/share-embed"})
	cancelOK()
	<-doneOK
	if claimOK.Code != 200 {
		t.Fatalf("whitelisted SSE ticket claim expected 200, got %d %s", claimOK.Code, claimOK.Body.String())
	}
	if got := readZIPMap(t, claimOK.Body.Bytes()); string(got["PubDir/inside.txt"]) != "folder-item-payload" {
		t.Fatalf("whitelisted SSE ZIP content mismatch: %v", got)
	}

	// Acquire ticket while partner is allowed, then tighten whitelist before claim -> claim must 403 and release slot cleanly.
	tkTight, cancelTight, doneTight := openPublicZipTicket("https://partner.example.com/share-embed")
	if r := patchLinks(`{"blockHotlink":true,"refererWhitelist":["https://other.example.com"]}`); r.Code != 200 {
		cancelTight()
		<-doneTight
		t.Fatalf("tighten refererWhitelist failed: %d %s", r.Code, r.Body.String())
	}
	dirDLBeforeTight := d.one("select downloads from links where id=$1", dirLinkID).n("downloads")
	claimTight := callDrive("GET", "/api/v1/public/"+dirTok+"/download?bundleTicket="+tkTight, "", nil, map[string]string{"Referer": "https://partner.example.com/share-embed"})
	cancelTight()
	<-doneTight
	if claimTight.Code != 403 || decodeJSON(t, claimTight).s("code") != "referer_forbidden" {
		t.Fatalf("tightened ticket claim expected 403 referer_forbidden, got %d %s", claimTight.Code, claimTight.Body.String())
	}
	if got := d.one("select downloads from links where id=$1", dirLinkID).n("downloads"); got != dirDLBeforeTight {
		t.Fatalf("rejected ticket claim must not increment downloads: before=%d after=%d", dirDLBeforeTight, got)
	}
	// Slot released cleanly -> immediate subsequent empty-Referer ZIP succeeds.
	if r := callDrive("GET", "/api/v1/public/"+dirTok+"/download", "", nil, nil); r.Code != 200 {
		t.Fatalf("subsequent empty-Referer ZIP after rejected claim expected 200 (slot must be free), got %d %s", r.Code, r.Body.String())
	}

	// 5. Authenticated logged-in users (owner & read-only sharee) are completely unaffected even with external Referer.
	evilHdr := map[string]string{"Referer": "https://evil.example/page"}
	if r := callDrive("GET", "/api/v1/files/"+singleID+"/download", cookieOwner, nil, evilHdr); r.Code != 200 || r.Body.String() != "single-file-payload" {
		t.Fatalf("owner personal file download must ignore public Referer whitelist, got %d %q", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/files/"+dirID+"/download", cookieOwner, nil, evilHdr); r.Code != 200 {
		t.Fatalf("owner personal folder ZIP must ignore public Referer whitelist, got %d %s", r.Code, r.Body.String())
	} else if got := readZIPMap(t, r.Body.Bytes()); string(got["PubDir/inside.txt"]) != "folder-item-payload" {
		t.Fatalf("owner personal folder ZIP content mismatch: %v", got)
	}
	if r := callDrive("GET", "/api/v1/files/"+sharedFileID+"/download", cookieSharee, nil, evilHdr); r.Code != 200 || r.Body.String() != "folder-item-payload" {
		t.Fatalf("sharee shared file download must ignore public Referer whitelist, got %d %q", r.Code, r.Body.String())
	}
	multiHdr := map[string]string{"Content-Type": "application/json", "Referer": "https://evil.example/page"}
	if r := callDrive("POST", "/api/v1/files/download", cookieSharee, strings.NewReader(fmt.Sprintf(`{"ids":[%q]}`, sharedFileID)), multiHdr); r.Code != 200 {
		t.Fatalf("sharee multi-select ZIP must ignore public Referer whitelist, got %d %s", r.Code, r.Body.String())
	} else if got := readZIPMap(t, r.Body.Bytes()); string(got["inside.txt"]) != "folder-item-payload" {
		t.Fatalf("sharee multi-select ZIP content mismatch: %v", got)
	}

	// 6. Legacy blockHotlink=true with empty refererWhitelist=[]: empty & self allowed, external 403.
	if r := patchLinks(`{"blockHotlink":true,"refererWhitelist":[]}`); r.Code != 200 {
		t.Fatalf("set legacy blockHotlink=true failed: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/public/"+fileTok+"/download", "", nil, nil); r.Code != 200 {
		t.Fatalf("legacy blockHotlink empty Referer expected 200, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/public/"+fileTok+"/download", "", nil, map[string]string{"Referer": "http://127.0.0.1:8080/s/" + fileTok}); r.Code != 200 {
		t.Fatalf("legacy blockHotlink self origin expected 200, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/public/"+fileTok+"/download", "", nil, map[string]string{"Referer": "https://partner.example.com/page"}); r.Code != 403 || decodeJSON(t, r).s("code") != "referer_forbidden" {
		t.Fatalf("legacy blockHotlink external Referer expected 403 referer_forbidden, got %d %s", r.Code, r.Body.String())
	}

	// 7. Disabling both restores open default immediately.
	if r := patchLinks(`{"blockHotlink":false,"refererWhitelist":[]}`); r.Code != 200 {
		t.Fatalf("disable Referer restriction failed: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/d/"+fileTok+"/doc.txt", "", nil, evilHdr); r.Code != 200 || r.Body.String() != "single-file-payload" {
		t.Fatalf("restored unrestricted direct link expected 200, got %d %q", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/public/"+dirTok+"/download", "", nil, evilHdr); r.Code != 200 {
		t.Fatalf("restored unrestricted public folder ZIP expected 200, got %d %s", r.Code, r.Body.String())
	}
}
