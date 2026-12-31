// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestHLSPlaybackRenewalAndRevocation(t *testing.T) {
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " missing")
		}
	}
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "hls-a", "user", 64<<20)
	cookieB := seedUserSession(d, "hls-b", "user", 64<<20)

	// Build a tiny valid H.264/MP4 fixture so HLS remux succeeds cleanly.
	tmpMP4 := filepath.Join(t.TempDir(), "clip.mp4")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if out, err := command(ctx, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=size=64x48:duration=0.5:rate=8", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-threads", "1", tmpMP4).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg fixture: %v %s", err, out)
	}
	mp4Bytes, err := os.ReadFile(tmpMP4)
	if err != nil {
		t.Fatal(err)
	}

	folderRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"Media"}`), map[string]string{"Content-Type": "application/json"})
	if folderRec.Code != 200 {
		t.Fatalf("create folder: %d %s", folderRec.Code, folderRec.Body.String())
	}
	folderID := decodeJSON(t, folderRec).s("id")
	upBody, upCT := multipartBody(t, folderID, "clip.mp4", mp4Bytes)
	upRec := callDrive("POST", "/api/v1/files", cookieA, upBody, map[string]string{"Content-Type": upCT})
	if upRec.Code != 200 {
		t.Fatalf("upload mp4: %d %s", upRec.Code, upRec.Body.String())
	}
	fileID := decodeJSON(t, upRec).s("id")
	d.rows("insert into shares(id,file,uid,permission) values('sh-hls',$1,'hls-b','read')", folderID)

	// 1. Sharee obtains HLS playback ticket, fetches playlist & ranged TS segment.
	pb1 := callDrive("GET", "/api/v1/files/"+fileID+"/playback?mode=hls&part=stale", cookieB, nil, nil)
	if pb1.Code != 200 {
		t.Fatalf("playback issue: %d %s", pb1.Code, pb1.Body.String())
	}
	p1 := decodeJSON(t, pb1)
	playURL1 := p1.s("url")
	if !strings.HasPrefix(playURL1, "/api/v1/files/"+fileID+"/preview?") || strings.Contains(playURL1, "part=") || !strings.Contains(playURL1, "ticket=") {
		t.Fatalf("unexpected playback url: %q", playURL1)
	}
	m3u8 := callDrive("GET", playURL1, cookieB, nil, nil)
	if m3u8.Code != 200 || !strings.Contains(m3u8.Header().Get("Content-Type"), "mpegurl") || m3u8.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("m3u8 fetch failed: %d %v %s", m3u8.Code, m3u8.Header(), m3u8.Body.String())
	}
	var streamURI string
	for _, line := range strings.Split(m3u8.Body.String(), "\n") {
		if strings.HasPrefix(line, "/api/v1/files/") && strings.Contains(line, "part=stream") {
			streamURI = strings.TrimSpace(line)
			break
		}
	}
	if streamURI == "" {
		t.Fatalf("missing rewritten stream URI in playlist: %s", m3u8.Body.String())
	}
	seg := callDrive("GET", streamURI, cookieB, nil, map[string]string{"Range": "bytes=0-187"})
	if seg.Code != 206 || seg.Body.Len() != 188 || seg.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("stream segment failed: %d len=%d %v", seg.Code, seg.Body.Len(), seg.Header())
	}

	// 2. Missing, expired, and cross-principal tickets return 403 ticket_expired.
	noTicket := callDrive("GET", "/api/v1/files/"+fileID+"/preview?mode=hls", cookieB, nil, nil)
	if noTicket.Code != 403 || !strings.Contains(noTicket.Body.String(), `"ticket_expired"`) {
		t.Fatalf("expected 403 ticket_expired without ticket, got %d %s", noTicket.Code, noTicket.Body.String())
	}
	sidB := d.one("select id from sessions where uid='hls-b'").s("id")
	blobID := d.one("select blob from tree where id=$1", fileID).s("blob")
	expiredTok := seal(jsonStr(M{
		"file":      fileID,
		"blob":      blobID,
		"principal": "session:" + sidB,
		"expires":   fmt.Sprint(time.Now().Add(-time.Minute).Unix()),
		"mode":      "hls",
	}))
	expRec := callDrive("GET", "/api/v1/files/"+fileID+"/preview?mode=hls&ticket="+url.QueryEscape(expiredTok), cookieB, nil, nil)
	if expRec.Code != 403 || !strings.Contains(expRec.Body.String(), `"ticket_expired"`) {
		t.Fatalf("expected 403 ticket_expired on expired ticket, got %d %s", expRec.Code, expRec.Body.String())
	}
	stolen := callDrive("GET", playURL1, cookieA, nil, nil)
	if stolen.Code != 403 || !strings.Contains(stolen.Body.String(), `"ticket_expired"`) {
		t.Fatalf("expected 403 ticket_expired for another user's ticket, got %d %s", stolen.Code, stolen.Body.String())
	}

	// 3. Renewal succeeds while authorized, then share revocation blocks renewal and existing tickets.
	pb2 := callDrive("GET", "/api/v1/files/"+fileID+"/playback?mode=hls", cookieB, nil, nil)
	if pb2.Code != 200 {
		t.Fatalf("playback renew failed: %d %s", pb2.Code, pb2.Body.String())
	}
	playURL2 := decodeJSON(t, pb2).s("url")
	if check := callDrive("GET", playURL2, cookieB, nil, nil); check.Code != 200 {
		t.Fatalf("renewed playlist failed: %d", check.Code)
	}
	d.rows("delete from shares where id='sh-hls'")
	if revRenew := callDrive("GET", "/api/v1/files/"+fileID+"/playback?mode=hls", cookieB, nil, nil); revRenew.Code != 404 {
		t.Fatalf("expected 404 on renewal after revoke, got %d %s", revRenew.Code, revRenew.Body.String())
	}
	if revPlay := callDrive("GET", playURL2, cookieB, nil, nil); revPlay.Code != 404 {
		t.Fatalf("expected 404 on playlist after revoke, got %d", revPlay.Code)
	}
	if revSeg := callDrive("GET", streamURI, cookieB, nil, map[string]string{"Range": "bytes=0-187"}); revSeg.Code != 404 {
		t.Fatalf("expected 404 on segment after revoke, got %d", revSeg.Code)
	}

	// 4. D45 direct link listing omits URLs, on-demand POST /links/{id}/copy returns web + direct URLs, and public link HLS stops on revocation.
	directRec := callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"direct":true}`, fileID)), map[string]string{"Content-Type": "application/json"})
	if directRec.Code != 200 {
		t.Fatalf("create direct link: %d %s", directRec.Code, directRec.Body.String())
	}
	directLink := decodeJSON(t, directRec)
	directID := directLink.s("id")
	if !strings.Contains(directLink.s("directUrl"), "/d/") {
		t.Fatalf("POST /links missing directUrl: %s", directRec.Body.String())
	}
	linksList := callDrive("GET", "/api/v1/links", cookieA, nil, nil)
	if linksList.Code != 200 || strings.Contains(linksList.Body.String(), `"directUrl"`) || strings.Contains(linksList.Body.String(), `"token"`) {
		t.Fatalf("GET /links must not leak token/directUrl under D45: %d %s", linksList.Code, linksList.Body.String())
	}
	copyRec := callDrive("POST", "/api/v1/links/"+directID+"/copy", cookieA, strings.NewReader(`{}`), map[string]string{"Content-Type": "application/json"})
	if copyRec.Code != 200 || !strings.Contains(copyRec.Body.String(), `"directUrl"`) || !strings.Contains(copyRec.Body.String(), "/d/") {
		t.Fatalf("POST /links/{id}/copy missing directUrl: %d %s", copyRec.Code, copyRec.Body.String())
	}

	pubLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, fileID)), map[string]string{"Content-Type": "application/json"}))
	pubToken, linkID := pubLink.s("token"), pubLink.s("id")
	pubPB := callDrive("GET", "/api/v1/public/"+pubToken+"/playback?mode=hls", "", nil, nil)
	if pubPB.Code != 200 {
		t.Fatalf("public playback issue: %d %s", pubPB.Code, pubPB.Body.String())
	}
	pubURL := decodeJSON(t, pubPB).s("url")
	if pubM3U8 := callDrive("GET", pubURL, "", nil, nil); pubM3U8.Code != 200 {
		t.Fatalf("public m3u8 failed: %d %s", pubM3U8.Code, pubM3U8.Body.String())
	}
	if delLink := callDrive("DELETE", "/api/v1/links/"+linkID, cookieA, nil, nil); delLink.Code != 204 {
		t.Fatalf("revoke link failed: %d", delLink.Code)
	}
	if goneRenew := callDrive("GET", "/api/v1/public/"+pubToken+"/playback?mode=hls", "", nil, nil); goneRenew.Code != 410 {
		t.Fatalf("expected 410 on revoked public renewal, got %d %s", goneRenew.Code, goneRenew.Body.String())
	}
	if gonePlay := callDrive("GET", pubURL, "", nil, nil); gonePlay.Code != 410 {
		t.Fatalf("expected 410 on revoked public ticket, got %d", gonePlay.Code)
	}

	// 5. Password-protected public link keeps strict 10-minute unlock boundary (never auto-extended by HLS renewal).
	pwLinkRec := callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"password":"share-secret-pass"}`, fileID)), map[string]string{"Content-Type": "application/json"})
	if pwLinkRec.Code != 200 {
		t.Fatalf("create password link: %d %s", pwLinkRec.Code, pwLinkRec.Body.String())
	}
	pwLink := decodeJSON(t, pwLinkRec)
	pwToken, pwLinkID := pwLink.s("token"), pwLink.s("id")
	if locked := callDrive("GET", "/api/v1/public/"+pwToken+"/playback?mode=hls", "", nil, nil); locked.Code != 403 || !strings.Contains(locked.Body.String(), `"password_required"`) {
		t.Fatalf("expected 403 password_required before unlock, got %d %s", locked.Code, locked.Body.String())
	}
	unlockRec := callDrive("POST", "/api/v1/public/"+pwToken+"/unlock", "", strings.NewReader(`{"password":"share-secret-pass"}`), map[string]string{"Content-Type": "application/json"})
	if unlockRec.Code != 204 {
		t.Fatalf("unlock failed: %d %s", unlockRec.Code, unlockRec.Body.String())
	}
	var linkCookie string
	for _, ck := range unlockRec.Result().Cookies() {
		if ck.Name == "link" {
			linkCookie = ck.Value
			if ck.MaxAge != 600 {
				t.Fatalf("expected 10-minute (600s) link cookie, got %d", ck.MaxAge)
			}
		}
	}
	if linkCookie == "" {
		t.Fatal("missing link unlock cookie")
	}
	origExp := d.one("select expires from challenges where purpose='unlock' and subject=$1", pwLinkID).s("expires")
	if origExp == "" {
		t.Fatal("missing unlock challenge row")
	}
	linkHdr := map[string]string{"Cookie": "link=" + linkCookie}
	pwPB1 := callDrive("GET", "/api/v1/public/"+pwToken+"/playback?mode=hls", "", nil, linkHdr)
	pwPB2 := callDrive("GET", "/api/v1/public/"+pwToken+"/playback?mode=hls", "", nil, linkHdr)
	if pwPB1.Code != 200 || pwPB2.Code != 200 {
		t.Fatalf("password public HLS issue/renew failed: %d %d", pwPB1.Code, pwPB2.Code)
	}
	for _, ck := range append(pwPB1.Result().Cookies(), pwPB2.Result().Cookies()...) {
		if ck.Name == "link" {
			t.Fatalf("HLS renewal must not re-issue 10-minute link cookie: %+v", ck)
		}
	}
	pwURL := decodeJSON(t, pwPB2).s("url")
	if afterExp := d.one("select expires from challenges where purpose='unlock' and subject=$1", pwLinkID).s("expires"); afterExp != origExp {
		t.Fatalf("HLS renewal must not extend 10-minute unlock challenge: %q -> %q", origExp, afterExp)
	}
	// Once 10-minute unlock expires, both renewal and active HLS ticket must stop with 403 password_required.
	d.rows("update challenges set expires=now()-interval '1 second' where purpose='unlock' and subject=$1", pwLinkID)
	if expRenew := callDrive("GET", "/api/v1/public/"+pwToken+"/playback?mode=hls", "", nil, linkHdr); expRenew.Code != 403 || !strings.Contains(expRenew.Body.String(), `"password_required"`) {
		t.Fatalf("expected 403 password_required on renewal after 10m expiry, got %d %s", expRenew.Code, expRenew.Body.String())
	}
	if expPlay := callDrive("GET", pwURL, "", nil, linkHdr); expPlay.Code != 403 || !strings.Contains(expPlay.Body.String(), `"password_required"`) {
		t.Fatalf("expected 403 password_required on active ticket after 10m expiry, got %d %s", expPlay.Code, expPlay.Body.String())
	}
}

func TestProxyDiagnosticsAuthAndProbes(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	prevToken := token
	token = "setup-diag-fixture-token"
	t.Cleanup(func() { token = prevToken })

	// 1. Pre-install /setup/diagnose requires valid X-Setup-Token; OPTIONS /api/upload/tus exposes tus headers pre-install too.
	tusOpt := callDrive("OPTIONS", "/api/upload/tus", "", nil, nil)
	if tusOpt.Code != 204 || tusOpt.Header().Get("Tus-Resumable") != "1.0.0" || tusOpt.Header().Get("Tus-Version") != "1.0.0" || !strings.Contains(tusOpt.Header().Get("Tus-Extension"), "creation") || !strings.Contains(tusOpt.Header().Get("Tus-Checksum-Algorithm"), "sha1") {
		t.Fatalf("pre-install tus OPTIONS failed: %d %v", tusOpt.Code, tusOpt.Header())
	}
	if noTok := callDrive("GET", "/api/v1/setup/diagnose", "", nil, nil); noTok.Code != 403 {
		t.Fatalf("expected 403 without setup token, got %d", noTok.Code)
	}
	if badTok := callDrive("GET", "/api/v1/setup/diagnose", "", nil, map[string]string{"X-Setup-Token": "wrong"}); badTok.Code != 403 {
		t.Fatalf("expected 403 with wrong setup token, got %d", badTok.Code)
	}

	setupHdr := map[string]string{"X-Setup-Token": token}
	// Headers check detects ambiguous forwarded headers honestly.
	hdrRec := callDrive("GET", "/api/v1/setup/diagnose?check=headers", "", nil, map[string]string{
		"X-Setup-Token":     token,
		"X-Forwarded-For":   "203.0.113.9",
		"X-Forwarded-Proto": "https, http",
	})
	if hdrRec.Code != 200 {
		t.Fatalf("headers diagnose: %d %s", hdrRec.Code, hdrRec.Body.String())
	}
	hm := decodeJSON(t, hdrRec)
	if !hm.b("hasForwarded") || !hm.b("ambiguousForwarded") || hm.b("trustedProxyConfigured") || hm.s("expectedOrigin") != "http://127.0.0.1:8080" {
		t.Fatalf("unexpected headers diagnostic: %v", hm)
	}

	// Cache probe returns distinct nonces.
	c1 := decodeJSON(t, callDrive("GET", "/api/v1/setup/diagnose?check=cache", "", nil, setupHdr)).s("nonce")
	c2 := decodeJSON(t, callDrive("GET", "/api/v1/setup/diagnose?check=cache", "", nil, setupHdr)).s("nonce")
	if c1 == "" || c2 == "" || c1 == c2 {
		t.Fatalf("cache nonces invalid: %q vs %q", c1, c2)
	}

	// Range probe returns 206, exact Content-Range, strong ETag and exact bytes.
	rngRec := callDrive("GET", "/api/v1/setup/diagnose?check=range", "", nil, map[string]string{
		"X-Setup-Token": token,
		"Range":         "bytes=16-47",
	})
	if rngRec.Code != 206 || rngRec.Header().Get("Content-Range") != "bytes 16-47/4096" || rngRec.Header().Get("ETag") != diagnoseRangeETag || !bytes.Equal(rngRec.Body.Bytes(), diagnoseRangeBytes[16:48]) {
		t.Fatalf("range diagnose failed: %d %v len=%d", rngRec.Code, rngRec.Header(), rngRec.Body.Len())
	}

	// Special-character path probe round-trips UTF-8, space, %, #, ? intact.
	pathRec := callDrive("GET", "/api/v1/setup/diagnose/path/%E6%B5%8B%E8%AF%95%20100%25%23%3F", "", nil, setupHdr)
	if pathRec.Code != 200 || decodeJSON(t, pathRec).s("received") != "测试 100%#?" {
		t.Fatalf("path diagnose failed: %d %s", pathRec.Code, pathRec.Body.String())
	}

	// Stream probe returns 3 chunks without X-Accel-Buffering so real proxy buffering is tested.
	strRec := callDrive("GET", "/api/v1/setup/diagnose?check=stream", "", nil, setupHdr)
	if strRec.Code != 200 || strRec.Body.String() != "chunk-0\nchunk-1\nchunk-2\n" || strRec.Header().Get("X-Accel-Buffering") != "" {
		t.Fatalf("stream diagnose failed: %d %v %q", strRec.Code, strRec.Header(), strRec.Body.String())
	}

	// > 1 MiB body probe verifies exact length and SHA-256, and rejects > 2 MiB with 413.
	payload := make([]byte, (1<<20)+(64<<10))
	for i := range payload {
		payload[i] = byte((i*131 + 7) & 0xff)
	}
	wantHash := fmt.Sprintf("%x", sha256.Sum256(payload))
	bodyRec := callDrive("POST", "/api/v1/setup/diagnose?check=body", "", bytes.NewReader(payload), map[string]string{
		"X-Setup-Token": token,
		"Content-Type":  "application/octet-stream",
	})
	if bodyRec.Code != 200 {
		t.Fatalf("body diagnose: %d %s", bodyRec.Code, bodyRec.Body.String())
	}
	bm := decodeJSON(t, bodyRec)
	if got, ok := bm["received"].(float64); !ok || got != float64(len(payload)) || bm.s("sha256") != wantHash {
		t.Fatalf("body diagnose mismatch: %v", bm)
	}
	tooBig := callDrive("POST", "/api/v1/setup/diagnose?check=body", "", bytes.NewReader(make([]byte, (2<<20)+16)), map[string]string{
		"X-Setup-Token": token,
		"Content-Type":  "application/octet-stream",
	})
	if tooBig.Code != 413 {
		t.Fatalf("expected 413 on >2 MiB body diagnose, got %d", tooBig.Code)
	}

	// 2. Post-install: /setup/diagnose is locked out; /admin/diagnose enforces admin role.
	userCookie := seedUserSession(d, "diag-u", "user", 1<<20)
	adminCookie := seedUserSession(d, "diag-a", "admin", 1<<20)
	superCookie := seedUserSession(d, "diag-s", "superadmin", 1<<20)

	if locked := callDrive("GET", "/api/v1/setup/diagnose", "", nil, setupHdr); locked.Code != 403 {
		t.Fatalf("expected 403 on /setup/diagnose after install, got %d", locked.Code)
	}
	if anon := callDrive("GET", "/api/v1/admin/diagnose", "", nil, nil); anon.Code != 401 {
		t.Fatalf("expected 401 on anon /admin/diagnose, got %d", anon.Code)
	}
	if norm := callDrive("GET", "/api/v1/admin/diagnose", userCookie, nil, nil); norm.Code != 403 {
		t.Fatalf("expected 403 on user /admin/diagnose, got %d", norm.Code)
	}
	if adm := callDrive("GET", "/api/v1/admin/diagnose?check=headers", adminCookie, nil, nil); adm.Code != 200 {
		t.Fatalf("admin diagnose failed: %d %s", adm.Code, adm.Body.String())
	}
	small := []byte("admin-body-probe")
	smallHash := fmt.Sprintf("%x", sha256.Sum256(small))
	sup := callDrive("POST", "/api/v1/admin/diagnose?check=body", superCookie, bytes.NewReader(small), map[string]string{"Content-Type": "application/octet-stream"})
	if sup.Code != 200 {
		t.Fatalf("superadmin body diagnose failed: %d %s", sup.Code, sup.Body.String())
	}
	sm := decodeJSON(t, sup)
	if got, ok := sm["received"].(float64); !ok || got != float64(len(small)) || sm.s("sha256") != smallHash {
		t.Fatalf("superadmin body diagnose mismatch: %v", sm)
	}
}

func TestFirstInstallSetupFlowAndGuards(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	prevToken := token
	token = "first-install-setup-token-32bytes"
	t.Cleanup(func() { token = prevToken })
	stateDir := filepath.Join(root, "postgres", "state")
	t.Setenv("DRIVE_STATE", stateDir)
	t.Setenv("DRIVE_BACKUP", "")
	t.Setenv("DRIVE_FEATURE_DEMO", "do-not-leak-switch-value")

	// 0. Verify independent install_001.sql migration registered at storage_revision=5.
	if d.one("select v from storage_revision where v=5") == nil {
		t.Fatal("expected storage_revision 5 for install_001.sql")
	}

	// 1. Pre-install GET /api/v1/setup reports installed=false; public /setup without token or subpath returns real HTTP 404.
	pre := callDrive("GET", "/api/v1/setup", "", nil, nil)
	if pre.Code != 200 || decodeJSON(t, pre).b("installed") {
		t.Fatalf("pre-install GET /api/v1/setup failed: %d %s", pre.Code, pre.Body.String())
	}
	if sub404 := callDrive("GET", "/setup/extra", "", nil, nil); sub404.Code != 404 {
		t.Fatalf("GET /setup/extra expected 404, got %d", sub404.Code)
	}
	if noTok404 := callDrive("GET", "/setup", "", nil, nil); noTok404.Code != 404 {
		t.Fatalf("GET /setup without token expected 404, got %d %s", noTok404.Code, noTok404.Body.String())
	}
	// Verify failure count actually committed in PostgreSQL despite the 404 error response (not rolled back).
	if row := d.one("select failures from login_attempts where subject like 'setup:%'"); row == nil || row.n("failures") != 1 {
		t.Fatalf("expected committed setup failure count=1 after 404, got %v", row)
	}

	// 2. Remaining 9 invalid token attempts across public /setup (404) and /api/v1/setup/check (403) lock peer for 15 minutes (429 limited).
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	for i := range 4 {
		badPub := callDrive("GET", "/setup?token=wrong-token", "", nil, nil)
		if badPub.Code != 404 {
			t.Fatalf("wrong public /setup attempt %d expected 404, got %d %s", i+2, badPub.Code, badPub.Body.String())
		}
	}
	for i := range 5 {
		badRec := callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(`{"token":"wrong-token"}`), jsonHdr)
		if badRec.Code != 403 {
			t.Fatalf("wrong /api/v1/setup/check attempt %d expected 403, got %d %s", i+6, badRec.Code, badRec.Body.String())
		}
	}
	if row := d.one("select failures from login_attempts where subject like 'setup:%'"); row == nil || row.n("failures") != 10 {
		t.Fatalf("expected committed setup failure count=10, got %v", row)
	}
	if lockedPub := callDrive("GET", "/setup?token="+url.QueryEscape(token), "", nil, nil); lockedPub.Code != 429 || decodeJSON(t, lockedPub).s("code") != "limited" {
		t.Fatalf("public /setup during 15m lockout expected 429 limited, got %d %s", lockedPub.Code, lockedPub.Body.String())
	}
	if lockedAPI := callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr); lockedAPI.Code != 429 || decodeJSON(t, lockedAPI).s("code") != "limited" {
		t.Fatalf("API /setup/check during 15m lockout expected 429 limited, got %d %s", lockedAPI.Code, lockedAPI.Body.String())
	}
	d.rows("delete from login_attempts where subject like 'setup:%'")

	// 3. Valid public GET /setup?token=<valid> returns HTTP 200 with internal X-Accel-Redirect and private no-store.
	pubOK := callDrive("GET", "/setup?token="+url.QueryEscape(token), "", nil, nil)
	if pubOK.Code != 200 || pubOK.Header().Get("X-Accel-Redirect") != "/_internal/index.html" || pubOK.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("valid public /setup entry mismatch: %d %v", pubOK.Code, pubOK.Header())
	}

	// 4. Valid POST /setup/check reports structured INS-02/INS-06 environment checks (blocking vs advisory, unknown never shown as pass, no host paths or secret values).
	findCheck := func(cm M, id string) M {
		raw, ok := cm["checks"].([]any)
		if !ok {
			t.Fatalf("missing checks slice in /setup/check: %v", cm)
		}
		for _, item := range raw {
			if m, ok := item.(map[string]any); ok && m["id"] == id {
				return M(m)
			}
		}
		t.Fatalf("missing check %q in %v", id, raw)
		return nil
	}
	chk := callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr)
	if chk.Code != 200 {
		t.Fatalf("POST /setup/check failed: %d %s", chk.Code, chk.Body.String())
	}
	cm := decodeJSON(t, chk)
	if !cm.b("ready") || cm.s("storage") != "ready" || cm.b("backupReady") || cm.b("backupSameDisk") || cm["progress"] != nil {
		t.Fatalf("unexpected /setup/check result without DRIVE_BACKUP: %v", cm)
	}
	if dp, ok := cm["defaultPool"].(map[string]any); !ok || dp["id"] != "default" || dp["sentinelOk"] != true {
		t.Fatalf("unexpected defaultPool summary: %v", cm["defaultPool"])
	}
	if strings.Contains(chk.Body.String(), root) || strings.Contains(chk.Body.String(), "do-not-leak-switch-value") {
		t.Fatalf("/setup/check must not expose host path or env value: %s", chk.Body.String())
	}
	if c := findCheck(cm, "database"); c.s("level") != "blocking" || c.s("status") != "pass" {
		t.Fatalf("unexpected database check: %v", c)
	}
	if c := findCheck(cm, "master_key"); c.s("level") != "blocking" || c.s("status") != "pass" {
		t.Fatalf("unexpected master_key check: %v", c)
	}
	if c := findCheck(cm, "default_sentinel"); c.s("level") != "blocking" || c.s("status") != "pass" {
		t.Fatalf("unexpected default_sentinel check: %v", c)
	}
	if c := findCheck(cm, "storage_separation"); c.s("level") != "advisory" || c.s("status") != "warn" || c.s("code") != "same_fs_as_state" {
		t.Fatalf("expected single-FS advisory warning for state/bulk on same tmpfs: %v", c)
	}
	if c := findCheck(cm, "disk_media_and_benchmark"); c.s("level") != "advisory" || c.s("status") != "unknown" || c.s("code") != "not_executed" {
		t.Fatalf("unexecuted disk media/benchmark check must stay unknown, never pass: %v", c)
	}
	if hp, ok := cm["hardwareProfile"].(map[string]any); !ok {
		t.Fatalf("expected hardwareProfile view in /setup/check: %v", cm)
	} else if bm, ok := hp["benchmark"].(map[string]any); !ok || bm["status"] != "idle" {
		t.Fatalf("ordinary /setup/check must NEVER start disk benchmark, got %v", hp["benchmark"])
	}
	if c := findCheck(cm, "backup_dir"); c.s("level") != "advisory" || c.s("status") != "warn" || c.s("code") != "not_configured" {
		t.Fatalf("unexpected backup_dir check without DRIVE_BACKUP: %v", c)
	}
	if c := findCheck(cm, "env_switches"); c.s("level") != "advisory" || c.s("status") != "warn" || c.s("code") != "ignored_drive_env" {
		t.Fatalf("expected ignored_drive_env warning for DRIVE_FEATURE_DEMO: %v", c)
	}

	// 4b. Blocking environment regressions (.drive sentinel broken or master.key permissions loose) report ready=false + blocking fail and block POST /setup, then recover cleanly on re-check.
	sentinelPath := filepath.Join(root, "postgres", "bulk", "default", ".drive")
	origSentinel, err := os.ReadFile(sentinelPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sentinelPath, []byte("broken-sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	badSentChk := callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr)
	if badSentChk.Code != 200 {
		t.Fatalf("POST /setup/check with broken sentinel should return structured 200 report, got %d %s", badSentChk.Code, badSentChk.Body.String())
	}
	bsm := decodeJSON(t, badSentChk)
	if bsm.b("ready") || bsm.s("storage") != "error" {
		t.Fatalf("expected ready=false storage=error on broken sentinel: %v", bsm)
	}
	if c := findCheck(bsm, "default_sentinel"); c.s("level") != "blocking" || c.s("status") != "fail" || c.s("code") != "sentinel_mismatch" {
		t.Fatalf("expected blocking sentinel_mismatch fail, got %v", c)
	}
	blockedSetup := callDrive("POST", "/api/v1/setup", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"username":"founder","password":"StrongPass#2026!","siteName":"Blocked"}`, token)), jsonHdr)
	if blockedSetup.Code != 503 || d.one("select id from users limit 1") != nil {
		t.Fatalf("POST /setup must block with 503 when default sentinel fails: %d %s", blockedSetup.Code, blockedSetup.Body.String())
	}
	if err := os.WriteFile(sentinelPath, origSentinel, 0600); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(stateDir, "master.key")
	if err := os.Chmod(keyPath, 0644); err != nil {
		t.Fatal(err)
	}
	badKeyChk := decodeJSON(t, callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr))
	if badKeyChk.b("ready") {
		t.Fatalf("expected ready=false when master.key is 0644: %v", badKeyChk)
	}
	if c := findCheck(badKeyChk, "master_key"); c.s("level") != "blocking" || c.s("status") != "fail" || c.s("code") != "permissions" {
		t.Fatalf("expected blocking master_key permissions fail, got %v", c)
	}
	if mkSetup := callDrive("POST", "/api/v1/setup", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"username":"founder","password":"StrongPass#2026!","siteName":"Blocked"}`, token)), jsonHdr); mkSetup.Code != 503 {
		t.Fatalf("POST /setup must block with 503 when master.key permissions are loose: %d %s", mkSetup.Code, mkSetup.Body.String())
	}
	if err := os.Chmod(keyPath, 0600); err != nil {
		t.Fatal(err)
	}
	// Blocking master_key with unset DRIVE_STATE reports unknown and MUST NOT falsely pass ready or POST /setup.
	t.Setenv("DRIVE_STATE", "")
	unkKeyChk := decodeJSON(t, callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr))
	if unkKeyChk.b("ready") {
		t.Fatalf("expected ready=false when blocking master_key is unknown (DRIVE_STATE unset): %v", unkKeyChk)
	}
	if c := findCheck(unkKeyChk, "master_key"); c.s("level") != "blocking" || c.s("status") != "unknown" || c.s("code") != "state_env_unset" {
		t.Fatalf("expected blocking master_key unknown when DRIVE_STATE unset, got %v", c)
	}
	if unkSetup := callDrive("POST", "/api/v1/setup", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"username":"founder","password":"StrongPass#2026!","siteName":"Blocked"}`, token)), jsonHdr); unkSetup.Code != 503 {
		t.Fatalf("POST /setup must block with 503 when blocking master_key is unknown: %d %s", unkSetup.Code, unkSetup.Body.String())
	}
	t.Setenv("DRIVE_STATE", stateDir)
	if healed := decodeJSON(t, callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr)); !healed.b("ready") {
		t.Fatalf("expected ready=true after restoring sentinel, master.key mode, and DRIVE_STATE (advisory unknown/warn must not block): %v", healed)
	}
	// Runtime default pool mount device change (mount_lost) after initial check passed must report ready=false + storage=error + blocking mount_lost even with intact .drive sentinel, block POST /setup with 503 mount without creating a user or clearing token, and recover cleanly once original mount device is restored.
	d.observeLocalPoolsAtStartup()
	t.Cleanup(clearObservedDefaultMount)
	defaultPoolPath := filepath.Join(bulk.Name(), "default")
	origStatPoolFS := statPoolFS
	t.Cleanup(func() { statPoolFS = origStatPoolFS })
	origDefaultFS, err := origStatPoolFS(defaultPoolPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("default_allocatable", func(t *testing.T) {
		defer func() { statPoolFS = origStatPoolFS }()
		const gb = int64(1_000_000_000)
		fs := origDefaultFS
		statPoolFS = func(path string) (fsStats, error) {
			if filepath.Clean(path) == defaultPoolPath {
				return fs, nil
			}
			return origStatPoolFS(path)
		}
		for _, tc := range []struct{ total, free, want int64 }{{5000, 4000, 4290}, {200, 150, 0}} {
			fs.total, fs.reserve, fs.free = tc.total*gb, tc.total*gb/10, tc.free*gb
			fs.rawWritable = fs.free - fs.reserve
			res := decodeJSON(t, callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr))
			pool, ok := res["defaultPool"].(map[string]any)
			if !ok || pool["allocatable"] != float64(tc.want*gb) || pool["free"] != float64(fs.free) || pool["writable"] != float64(fs.rawWritable) {
				t.Fatalf("default capacity for %d GB: %v", tc.total, pool)
			}
		}
	})
	statPoolFS = func(path string) (fsStats, error) {
		fs, err := origStatPoolFS(path)
		if err == nil && filepath.Clean(path) == filepath.Clean(defaultPoolPath) {
			fs.dev = origDefaultFS.dev + 1
		}
		return fs, err
	}
	mountLostChk := callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr)
	if mountLostChk.Code != 200 {
		statPoolFS = origStatPoolFS
		t.Fatalf("POST /setup/check with mount_lost expected 200 structured report, got %d %s", mountLostChk.Code, mountLostChk.Body.String())
	}
	mlm := decodeJSON(t, mountLostChk)
	if mlm.b("ready") || mlm.s("storage") != "error" {
		statPoolFS = origStatPoolFS
		t.Fatalf("expected ready=false storage=error on runtime mount_lost: %v", mlm)
	}
	if dp, ok := mlm["defaultPool"].(map[string]any); !ok || dp["mountStatus"] != "mount_lost" || dp["sentinelOk"] != true {
		statPoolFS = origStatPoolFS
		t.Fatalf("expected defaultPool mountStatus=mount_lost with intact sentinel: %v", mlm["defaultPool"])
	}
	if _, present := mlm["defaultPool"].(map[string]any)["allocatable"]; present {
		t.Fatal("mount_lost must omit allocatable capacity")
	}
	if c := findCheck(mlm, "storage_separation"); c.s("level") != "blocking" || c.s("status") != "fail" || c.s("code") != "mount_lost" {
		statPoolFS = origStatPoolFS
		t.Fatalf("expected blocking storage_separation mount_lost fail, got %v", c)
	}
	mlSetup := callDrive("POST", "/api/v1/setup", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"username":"founder","password":"StrongPass#2026!","siteName":"BlockedMount"}`, token)), jsonHdr)
	statPoolFS = origStatPoolFS
	if mlSetup.Code != 503 || decodeJSON(t, mlSetup).s("code") != "mount" || d.one("select id from users limit 1") != nil || token == "" {
		t.Fatalf("POST /setup on runtime mount_lost must block with 503 mount and preserve clean pre-install state: %d %s", mlSetup.Code, mlSetup.Body.String())
	}
	healedMount := decodeJSON(t, callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr))
	if !healedMount.b("ready") || healedMount.s("storage") != "ready" {
		t.Fatalf("expected ready=true storage=ready after restoring original default pool mount: %v", healedMount)
	}
	if c := findCheck(healedMount, "storage_separation"); c.s("code") == "mount_lost" || c.s("status") == "fail" {
		t.Fatalf("expected mount_lost cleared after restoring original mount, got %v", c)
	}

	// 5. DB checkpoint (install_state): auth required, strict allowlist rejects secrets/admin fields, same valid token resumes across fresh context, stale PUTs never overwrite newer draft, intentional Back-and-edit works, restart invalidates old token, DELETE clears checkpoint.
	if badProg := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(`{"token":"wrong","step":2}`), jsonHdr); badProg.Code != 403 {
		t.Fatalf("PUT /setup/progress with wrong token expected 403, got %d", badProg.Code)
	}
	if badDel := callDrive("DELETE", "/api/v1/setup/progress", "", nil, map[string]string{"X-Setup-Token": "wrong"}); badDel.Code != 403 {
		t.Fatalf("DELETE /setup/progress with wrong token expected 403, got %d", badDel.Code)
	}
	for _, forbidden := range []string{
		fmt.Sprintf(`{"token":%q,"step":2,"password":"secret"}`, token),
		fmt.Sprintf(`{"token":%q,"step":2,"username":"founder"}`, token),
		fmt.Sprintf(`{"token":%q,"step":2,"email":"a@example.com"}`, token),
		fmt.Sprintf(`{"token":%q,"step":6,"siteName":"TooFar"}`, token),
		fmt.Sprintf(`{"token":%q,"step":2,"version":-1}`, token),
	} {
		r := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(forbidden), jsonHdr)
		if r.Code != 400 {
			t.Fatalf("PUT /setup/progress forbidden payload expected 400, got %d %s", r.Code, r.Body.String())
		}
	}
	saveRec := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"step":4,"version":0,"siteName":"Resume Cloud","registration":true,"approval":false,"backup":true,"intervalHours":12,"retainDays":30}`, token)), jsonHdr)
	if saveRec.Code != 200 {
		t.Fatalf("PUT /setup/progress failed: %d %s", saveRec.Code, saveRec.Body.String())
	}
	savedProg := decodeJSON(t, saveRec)
	if savedProg.n("version") != 1 {
		t.Fatalf("expected version=1 after first PUT /setup/progress, got %v", savedProg)
	}
	if strings.Contains(saveRec.Body.String(), token) || strings.Contains(saveRec.Body.String(), "_rev") {
		t.Fatalf("PUT /setup/progress must never echo setup token or internal _rev: %s", saveRec.Body.String())
	}
	stRow := d.one("select token_digest,step,draft::text draft_text,completed_at from install_state where singleton")
	if stRow == nil || stRow.s("token_digest") != digest(token) || stRow.n("step") != 4 || strings.Contains(stRow.s("draft_text"), token) || stRow["completed_at"] != nil {
		t.Fatalf("unexpected install_state row: %v", stRow)
	}
	// Fresh context check with same valid token restores exact DB checkpoint including version.
	resumeChk := decodeJSON(t, callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr))
	rp, ok := resumeChk["progress"].(map[string]any)
	if !ok || rp["step"] != float64(4) || rp["version"] != float64(1) || rp["siteName"] != "Resume Cloud" || rp["registration"] != true || rp["approval"] != false || rp["backup"] != true || rp["intervalHours"] != float64(12) || rp["retainDays"] != float64(30) {
		t.Fatalf("failed to restore DB checkpoint with same valid token: %v", resumeChk["progress"])
	}
	// Delayed stale PUTs (outdated version OR version-less lower-step PUT) must return 409 conflict and NEVER overwrite newer draft or step.
	staleVerRec := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"step":4,"version":0,"siteName":"Stale Overwrite","registration":false,"backup":false}`, token)), jsonHdr)
	if staleVerRec.Code != 409 {
		t.Fatalf("stale version PUT expected 409 conflict, got %d %s", staleVerRec.Code, staleVerRec.Body.String())
	}
	staleLowerRec := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"step":2,"siteName":"Stale Lower","registration":false}`, token)), jsonHdr)
	if staleLowerRec.Code != 409 {
		t.Fatalf("version-less stale lower-step PUT expected 409 conflict, got %d %s", staleLowerRec.Code, staleLowerRec.Body.String())
	}
	afterStale := decodeJSON(t, callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr))
	if ap, ok := afterStale["progress"].(map[string]any); !ok || ap["step"] != float64(4) || ap["version"] != float64(1) || ap["siteName"] != "Resume Cloud" || ap["registration"] != true || ap["backup"] != true {
		t.Fatalf("stale PUT corrupted newer draft or step: %v", afterStale["progress"])
	}
	// Intentional Back-and-edit carrying current version=1 succeeds, keeps monotonic step=4, updates siteName, preserves other fields, and bumps version=2.
	backEditRec := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"step":2,"version":1,"siteName":"Edited Cloud"}`, token)), jsonHdr)
	if backEditRec.Code != 200 {
		t.Fatalf("intentional back-and-edit with current version failed: %d %s", backEditRec.Code, backEditRec.Body.String())
	}
	be := decodeJSON(t, backEditRec)
	if be.n("step") != 4 || be.n("version") != 2 || be.s("siteName") != "Edited Cloud" || !be.b("registration") || !be.b("backup") {
		t.Fatalf("intentional back-and-edit result mismatch: %v", be)
	}
	// Simulate restart with a brand-new token: old token returns 404/403, new token does not inherit old token's checkpoint.
	oldToken := token
	token = "restarted-install-setup-token-new"
	if oldPub := callDrive("GET", "/setup?token="+url.QueryEscape(oldToken), "", nil, nil); oldPub.Code != 404 {
		t.Fatalf("restarted server old token on GET /setup expected 404, got %d", oldPub.Code)
	}
	if oldAPI := callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, oldToken)), jsonHdr); oldAPI.Code != 403 {
		t.Fatalf("restarted server old token on /setup/check expected 403, got %d", oldAPI.Code)
	}
	newChk := decodeJSON(t, callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr))
	if newChk["progress"] != nil {
		t.Fatalf("new token after restart must not inherit old token checkpoint: %v", newChk["progress"])
	}
	// Explicit discard via DELETE /setup/progress clears DB checkpoint and rejects delayed PUT with old version.
	if sr := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"step":3,"version":0,"siteName":"Temp"}`, token)), jsonHdr); sr.Code != 200 {
		t.Fatalf("PUT /setup/progress with new token failed: %d", sr.Code)
	}
	if dr := callDrive("DELETE", "/api/v1/setup/progress", "", nil, map[string]string{"X-Setup-Token": token}); dr.Code != 204 {
		t.Fatalf("DELETE /setup/progress expected 204, got %d %s", dr.Code, dr.Body.String())
	}
	if lateResurrect := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"step":3,"version":1,"siteName":"Zombie"}`, token)), jsonHdr); lateResurrect.Code != 409 {
		t.Fatalf("delayed PUT after DELETE expected 409 conflict, got %d %s", lateResurrect.Code, lateResurrect.Body.String())
	}
	if afterDel := decodeJSON(t, callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr)); afterDel["progress"] != nil {
		t.Fatalf("expected nil progress after DELETE /setup/progress, got %v", afterDel["progress"])
	}

	// Enable isolated 0700 backup dir (same /tmp FS as bulk) -> backupReady=true, backupSameDisk=true, INS-06 advisory warn; save step 5 checkpoint before final submit.
	backupDir := filepath.Join(root, "setup-backup-dir")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_BACKUP", backupDir)
	chk2 := callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr)
	cm2 := decodeJSON(t, chk2)
	if chk2.Code != 200 || !cm2.b("backupReady") || !cm2.b("backupSameDisk") {
		t.Fatalf("POST /setup/check with DRIVE_BACKUP on same FS expected backupReady=true backupSameDisk=true: %d %s", chk2.Code, chk2.Body.String())
	}
	if c := findCheck(cm2, "backup_dir"); c.s("level") != "advisory" || c.s("status") != "warn" || c.s("code") != "same_fs_as_bulk" {
		t.Fatalf("expected same_fs_as_bulk advisory warning for backup_dir on same FS: %v", c)
	}
	if sr := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"step":5,"version":0,"siteName":"Yoko Cloud","backup":true,"intervalHours":12,"retainDays":30}`, token)), jsonHdr); sr.Code != 200 {
		t.Fatalf("save step 5 checkpoint failed: %d", sr.Code)
	}

	// 6. Invalid POST /setup inputs roll back cleanly (no user, site unchanged, token valid, install_state checkpoint preserved for retry).
	for _, badBody := range []string{
		fmt.Sprintf(`{"token":%q,"username":"admin","password":"password123","siteName":"My Drive"}`, token),
		fmt.Sprintf(`{"token":%q,"username":"admin","password":"StrongPass#2026!","siteName":%q}`, token, strings.Repeat("a", 81)),
		fmt.Sprintf(`{"token":%q,"username":"admin","password":"StrongPass#2026!","locale":"fr"}`, token),
	} {
		r := callDrive("POST", "/api/v1/setup", "", strings.NewReader(badBody), jsonHdr)
		if r.Code != 400 {
			t.Fatalf("invalid POST /setup expected 400, got %d %s", r.Code, r.Body.String())
		}
	}
	if d.one("select id from users limit 1") != nil || token == "" {
		t.Fatalf("failed POST /setup must roll back user and preserve token")
	}
	if keep := d.one("select step,completed_at from install_state where singleton"); keep == nil || keep.n("step") != 5 || keep["completed_at"] != nil {
		t.Fatalf("failed POST /setup must preserve install_state checkpoint for retry, got %v", keep)
	}

	// 7. Valid POST /setup atomically creates superadmin without TOTP, updates site, audits setup, clears install_state draft + sets completed_at, and clears in-memory token.
	origToken := token
	setupReq := fmt.Sprintf(`{"token":%q,"username":"founder","password":"StrongPass#2026!","displayName":"Founder","siteName":"Yoko Cloud","locale":"ja"}`, origToken)
	doneRec := callDrive("POST", "/api/v1/setup", "", strings.NewReader(setupReq), jsonHdr)
	if doneRec.Code != 200 {
		t.Fatalf("POST /setup failed: %d %s", doneRec.Code, doneRec.Body.String())
	}
	adminUser := decodeJSON(t, doneRec)
	if adminUser.s("role") != "superadmin" || adminUser.b("totp") {
		t.Fatalf("unexpected created superadmin: %v", adminUser)
	}
	if prefs, ok := adminUser["preferences"].(map[string]any); !ok || len(prefs) != 0 {
		t.Fatalf("newly created superadmin preferences must remain empty (auto language), got %v", adminUser["preferences"])
	}
	if token != "" {
		t.Fatalf("POST /setup must scrub in-memory setup token on commit")
	}
	if d.one("select id from audit where action='setup' and target=$1", adminUser.s("id")) == nil {
		t.Fatalf("expected setup completion audit entry")
	}
	fin := d.one("select token_digest,step,draft::text draft_text,completed_at from install_state where singleton")
	if fin == nil || fin.s("token_digest") != "" || fin.n("step") != 6 || fin.s("draft_text") != "{}" || fin["completed_at"] == nil {
		t.Fatalf("expected install_state cleared and completed_at set atomically, got %v", fin)
	}

	// 8. Post-install: public /setup returns real HTTP 404; internal /api/v1/setup/* endpoints permanently return 403; GET /api/v1/setup reports installed=true.
	post := callDrive("GET", "/api/v1/setup", "", nil, nil)
	pm := decodeJSON(t, post)
	if post.Code != 200 || !pm.b("installed") || pm.s("siteName") != "Yoko Cloud" || pm.s("locale") != "ja" {
		t.Fatalf("post-install GET /api/v1/setup mismatch: %d %v", post.Code, pm)
	}
	if pubAfter := callDrive("GET", "/setup", "", nil, nil); pubAfter.Code != 404 {
		t.Fatalf("post-install GET /setup expected 404, got %d", pubAfter.Code)
	}
	if pubOld := callDrive("GET", "/setup?token="+url.QueryEscape(origToken), "", nil, nil); pubOld.Code != 404 {
		t.Fatalf("post-install GET /setup?token=<old> expected 404, got %d", pubOld.Code)
	}
	if retryChk := callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, origToken)), jsonHdr); retryChk.Code != 403 {
		t.Fatalf("post-install /setup/check expected 403, got %d", retryChk.Code)
	}
	if retryProg := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"step":1}`, origToken)), jsonHdr); retryProg.Code != 403 {
		t.Fatalf("post-install /setup/progress PUT expected 403, got %d", retryProg.Code)
	}
	if retryDel := callDrive("DELETE", "/api/v1/setup/progress", "", nil, map[string]string{"X-Setup-Token": origToken}); retryDel.Code != 403 {
		t.Fatalf("post-install /setup/progress DELETE expected 403, got %d", retryDel.Code)
	}
	if retrySetup := callDrive("POST", "/api/v1/setup", "", strings.NewReader(setupReq), jsonHdr); retrySetup.Code != 403 {
		t.Fatalf("post-install /setup expected 403, got %d", retrySetup.Code)
	}
	if retryDiag := callDrive("GET", "/api/v1/setup/diagnose", "", nil, map[string]string{"X-Setup-Token": origToken}); retryDiag.Code != 403 {
		t.Fatalf("post-install /setup/diagnose expected 403, got %d", retryDiag.Code)
	}

	// 9. Superadmin logs in without 2FA, applies auth & backup settings, and enters drive (/files).
	loginRec := callDrive("POST", "/api/v1/login", "", strings.NewReader(`{"username":"founder","password":"StrongPass#2026!"}`), jsonHdr)
	if loginRec.Code != 200 {
		t.Fatalf("superadmin login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	var sessionCookie string
	for _, ck := range loginRec.Result().Cookies() {
		if ck.Name == "drive" {
			sessionCookie = ck.Value
		}
	}
	if sessionCookie == "" {
		t.Fatalf("expected drive session cookie on superadmin login")
	}
	meRec := callDrive("GET", "/api/v1/me", sessionCookie, nil, nil)
	if meRec.Code != 200 || decodeJSON(t, meRec).s("role") != "superadmin" {
		t.Fatalf("GET /me failed: %d %s", meRec.Code, meRec.Body.String())
	}
	// 9b. Before enabling backups: dashboard & backup settings report enabled=false (for A1/A6 continuous risk banners) and dirReady=true without leaking host paths.
	dashOffRec := callDrive("GET", "/api/v1/admin/dashboard", sessionCookie, nil, nil)
	if dashOffRec.Code != 200 || strings.Contains(dashOffRec.Body.String(), root) {
		t.Fatalf("GET /admin/dashboard failed or leaked host path: %d %s", dashOffRec.Code, dashOffRec.Body.String())
	}
	dashOff := decodeJSON(t, dashOffRec)
	bsOff, ok := dashOff["backupStatus"].(map[string]any)
	if dashOff.b("backup") || dashOff["lastBackup"] != nil || !ok || bsOff["enabled"] != false || bsOff["dirReady"] != true || bsOff["sameDisk"] != true {
		t.Fatalf("expected backup disabled + dirReady=true before enabling backup: %v", dashOff)
	}
	bCfgRec := callDrive("GET", "/api/v1/admin/settings/backup", sessionCookie, nil, nil)
	if bCfgRec.Code != 200 || strings.Contains(bCfgRec.Body.String(), root) {
		t.Fatalf("GET /admin/settings/backup failed or leaked host path: %d %s", bCfgRec.Code, bCfgRec.Body.String())
	}
	bCfg := decodeJSON(t, bCfgRec)
	if bsb, ok := bCfg["backupStatus"].(map[string]any); !ok || bsb["enabled"] != false || bsb["dirReady"] != true || bsb["sameDisk"] != true {
		t.Fatalf("unexpected backupStatus on GET /admin/settings/backup: %v", bCfg)
	}
	// Apply wizard backup schedule: saved settings take effect, yet lastBackup remains nil until a snapshot actually completes.
	bPatch := callDrive("PATCH", "/api/v1/admin/settings/backup", sessionCookie, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"enabled":true,"intervalHours":12,"retainDays":30}}`, bCfg.n("version"))), jsonHdr)
	if bPatch.Code != 200 {
		t.Fatalf("PATCH /admin/settings/backup failed: %d %s", bPatch.Code, bPatch.Body.String())
	}
	dashOn := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", sessionCookie, nil, nil))
	bsOn, ok := dashOn["backupStatus"].(map[string]any)
	if !dashOn.b("backup") || dashOn["lastBackup"] != nil || !ok || bsOn["enabled"] != true || bsOn["intervalHours"] != float64(12) || bsOn["retainDays"] != float64(30) || bsOn["queued"] != float64(0) || bsOn["latest"] != nil {
		t.Fatalf("saved backup schedule must not report a completed snapshot: %v", dashOn)
	}
	// Queue first snapshot: status is queued, dashboard still reports lastBackup=nil (never misreports queued as ready).
	qRec := callDrive("POST", "/api/v1/admin/backup", sessionCookie, strings.NewReader(`{}`), jsonHdr)
	if qRec.Code != 200 {
		t.Fatalf("POST /admin/backup failed: %d %s", qRec.Code, qRec.Body.String())
	}
	qm := decodeJSON(t, qRec)
	if qm.s("id") == "" || qm.s("status") != "queued" {
		t.Fatalf("expected queued first snapshot, got %v", qm)
	}
	dashQueued := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", sessionCookie, nil, nil))
	bsQ, ok := dashQueued["backupStatus"].(map[string]any)
	latestQ, lok := bsQ["latest"].(map[string]any)
	if dashQueued["lastBackup"] != nil || !ok || bsQ["queued"] != float64(1) || !lok || latestQ["id"] != qm.s("id") || latestQ["status"] != "queued" {
		t.Fatalf("queued first snapshot must not be reported as lastBackup ready: %v", dashQueued)
	}
	filesRec := callDrive("GET", "/api/v1/files", sessionCookie, nil, nil)
	if filesRec.Code != 200 {
		t.Fatalf("entering drive GET /files failed: %d %s", filesRec.Code, filesRec.Body.String())
	}
}

func TestHardwareDetectionAndOptionalBenchmark(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	prevToken := token
	token = "hw-bench-setup-token-32bytes"
	t.Cleanup(func() { token = prevToken })
	stateDir := filepath.Join(root, "postgres", "state")
	t.Setenv("DRIVE_STATE", stateDir)
	t.Setenv("FAST_DIR", "")

	// Reset global benchmark state & inject fast deterministic hooks so CI NEVER runs real 60s disk benchmarks.
	prevCPU, prevMem, prevMedia, prevRunner := readCPUCount, readMemInfo, detectBlockMedia, runDiskBenchTarget
	prevTimeout, prevStage, prevSize, prevMin := benchTimeout, benchStageDur, benchFileSize, benchMinFree
	t.Cleanup(func() {
		cancelActiveBenchmark("")
		benchMu.Lock()
		benchState = &benchRunState{status: "idle"}
		benchMu.Unlock()
		readCPUCount, readMemInfo, detectBlockMedia, runDiskBenchTarget = prevCPU, prevMem, prevMedia, prevRunner
		benchTimeout, benchStageDur, benchFileSize, benchMinFree = prevTimeout, prevStage, prevSize, prevMin
	})
	benchMu.Lock()
	benchState = &benchRunState{status: "idle"}
	benchMu.Unlock()
	readCPUCount = func() int { return 2 }
	readMemInfo = func() (int64, int64, string) { return 8 << 30, 4 << 30, "cgroup" }
	detectBlockMedia = func(dir string) (string, string) { return "unknown", "container_or_sysfs_unavailable" }
	benchMinFree = 0

	setupHdr := map[string]string{"X-Setup-Token": token}
	jsonHdr := map[string]string{"Content-Type": "application/json", "X-Setup-Token": token}

	// 1. Auth required on /setup/benchmark; FAST_DIR unset MUST NOT impersonate DRIVE_STATE; container unknown media recommends conservative_fallback.
	if r := callDrive("GET", "/api/v1/setup/benchmark", "", nil, nil); r.Code != 403 {
		t.Fatalf("unauthenticated GET /setup/benchmark expected 403, got %d", r.Code)
	}
	hw0Rec := callDrive("GET", "/api/v1/setup/benchmark", "", nil, setupHdr)
	if hw0Rec.Code != 200 || strings.Contains(hw0Rec.Body.String(), root) {
		t.Fatalf("GET /setup/benchmark failed or leaked host path: %d %s", hw0Rec.Code, hw0Rec.Body.String())
	}
	hw0 := decodeJSON(t, hw0Rec)
	findTarget := func(m M, name string) M {
		for _, item := range m["targets"].([]any) {
			tm := M(item.(map[string]any))
			if tm.s("target") == name {
				return tm
			}
		}
		t.Fatalf("missing target %q in %v", name, m["targets"])
		return nil
	}
	if ft := findTarget(hw0, "fast"); ft.b("configured") || ft.b("ready") || ft.s("reason") != "fast_dir_unset" {
		t.Fatalf("unset FAST_DIR must stay unconfigured (never impersonate DRIVE_STATE): %v", ft)
	}
	if bt := findTarget(hw0, "bulk"); !bt.b("ready") || bt.s("media") != "unknown" {
		t.Fatalf("unexpected BULK_DIR detection with unknown container media: %v", bt)
	}
	if rec := M(hw0["recommended"].(map[string]any)); rec.s("profileId") != profileConservative || rec["maxConcurrentStreams"] != float64(4) {
		t.Fatalf("unbenchmarked unknown media must recommend conservative_fallback (4 streams): %v", rec)
	}
	if bm := M(hw0["benchmark"].(map[string]any)); bm["scratchFileMiB"] != float64(64) || bm["cumulativeWriteCapped"] != false {
		t.Fatalf("benchmark metadata must distinguish scratchFileMiB from uncapped cumulative writes: %v", bm)
	}
	if re, ok := hw0["runtimeEffect"].(map[string]any); !ok || re["iopsSchedulerActive"] != false || re["streamLimiterActive"] != false {
		t.Fatalf("runtimeEffect must honestly report unimplemented IOPS/stream limiters as inactive: %v", hw0["runtimeEffect"])
	}

	// 1b. Pre-existing .bench directory & unrelated files must NEVER be removed on cleanup (zero disk-benchmark I/O via pre-cancelled context).
	{
		existingDir := t.TempDir()
		preBench := filepath.Join(existingDir, ".bench")
		if err := os.Mkdir(preBench, 0700); err != nil {
			t.Fatal(err)
		}
		keepPath := filepath.Join(preBench, "keep.txt")
		if err := os.WriteFile(keepPath, []byte("preserve-me"), 0600); err != nil {
			t.Fatal(err)
		}
		cctx, ccancel := context.WithCancel(t.Context())
		ccancel()
		res, _ := executeDiskBenchTarget(cctx, benchTargetInfo{Target: "fast", Ready: true, dir: existingDir}, "preserve1", nil)
		if !res.CleanupOK {
			t.Fatalf("expected CleanupOK on cancelled scratch run, got %+v", res)
		}
		if _, err := os.Stat(filepath.Join(preBench, "run-preserve1.tmp")); !os.IsNotExist(err) {
			t.Fatalf("expected scratch temp file removed, err=%v", err)
		}
		if b, err := os.ReadFile(keepPath); err != nil || string(b) != "preserve-me" {
			t.Fatalf("pre-existing .bench sibling file must be preserved, err=%v content=%q", err, string(b))
		}
		// Even if pre-existing .bench was empty before the run, it must still remain.
		if err := os.Remove(keepPath); err != nil {
			t.Fatal(err)
		}
		resEmpty, _ := executeDiskBenchTarget(cctx, benchTargetInfo{Target: "fast", Ready: true, dir: existingDir}, "preserve2", nil)
		if !resEmpty.CleanupOK {
			t.Fatalf("expected CleanupOK on pre-existing empty .bench, got %+v", resEmpty)
		}
		if st, err := os.Stat(preBench); err != nil || !st.IsDir() {
			t.Fatalf("pre-existing empty .bench directory must NOT be deleted, err=%v", err)
		}
		// By contrast, a .bench directory created by this run is cleanly removed when empty.
		freshDir := t.TempDir()
		resFresh, _ := executeDiskBenchTarget(cctx, benchTargetInfo{Target: "fast", Ready: true, dir: freshDir}, "fresh1", nil)
		if !resFresh.CleanupOK {
			t.Fatalf("expected CleanupOK on freshly created .bench, got %+v", resFresh)
		}
		if _, err := os.Stat(filepath.Join(freshDir, ".bench")); !os.IsNotExist(err) {
			t.Fatalf("newly created empty .bench directory should be removed after cleanup, err=%v", err)
		}
	}

	t.Run("fast_vs_default_mount", func(t *testing.T) {
		fast, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(fast, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("FAST_DIR", fast)
		prev := statPoolFS
		t.Cleanup(func() { statPoolFS = prev })
		for _, tc := range []struct {
			fastDev uint64
			poolErr error
			want    any
		}{{1, nil, false}, {2, nil, true}, {1, os.ErrPermission, nil}} {
			statPoolFS = func(path string) (fsStats, error) {
				switch path {
				case bulk.Name():
					return fsStats{dev: 1}, nil
				case filepath.Join(bulk.Name(), "default"):
					return fsStats{dev: 2}, tc.poolErr
				case fast:
					return fsStats{dev: tc.fastDev}, nil
				}
				return prev(path)
			}
			view := decodeJSON(t, callDrive("GET", "/api/v1/setup/benchmark", "", nil, setupHdr))
			got, present := findTarget(view, "fast")["sameFsAsBulk"]
			if got != tc.want || present != (tc.want != nil) {
				t.Fatalf("fast dev=%d default error=%v: sameFsAsBulk=%v present=%v, want %v", tc.fastDev, tc.poolErr, got, present, tc.want)
			}
		}
	})

	// 2. FAST_DIR overlapping DRIVE_STATE is explicitly rejected (overlap_state).
	t.Setenv("FAST_DIR", stateDir)
	hwOverlap := decodeJSON(t, callDrive("GET", "/api/v1/setup/benchmark", "", nil, setupHdr))
	if ft := findTarget(hwOverlap, "fast"); !ft.b("configured") || ft.b("ready") || ft.s("reason") != "overlap_state" {
		t.Fatalf("FAST_DIR equal to DRIVE_STATE must be rejected with overlap_state: %v", ft)
	}
	t.Setenv("FAST_DIR", "")

	// 3. Concurrency guard (409 while running) + cancel via DELETE -> conservative fallback + zero residue.
	startedCh := make(chan struct{}, 1)
	releaseCh := make(chan struct{})
	runDiskBenchTarget = func(ctx context.Context, target benchTargetInfo, runID string, onStage func(string)) (benchTargetResult, error) {
		if onStage != nil {
			onStage("rand4k")
		}
		select {
		case startedCh <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return benchTargetResult{Target: target.Target, Status: "cancelled", Reason: "cancelled", Media: target.Media, CleanupOK: true}, ctx.Err()
		case <-releaseCh:
			return benchTargetResult{Target: target.Target, Status: "completed", Media: target.Media, Rand4kWriteIOPS: 95, Rand4kReadIOPS: 110, Seq1mWriteMBs: 120, Seq1mReadMBs: 140, Seq4mWriteMBs: 135, Seq4mReadMBs: 155, DurationMs: 12, CleanupOK: true}, nil
		}
	}
	startRec := callDrive("POST", "/api/v1/setup/benchmark", "", strings.NewReader(`{}`), jsonHdr)
	if startRec.Code != 202 {
		t.Fatalf("POST /setup/benchmark expected 202, got %d %s", startRec.Code, startRec.Body.String())
	}
	<-startedCh
	dupRec := callDrive("POST", "/api/v1/setup/benchmark", "", strings.NewReader(`{}`), jsonHdr)
	if dupRec.Code != 409 || decodeJSON(t, dupRec).s("code") != "benchmark_running" {
		t.Fatalf("concurrent POST /setup/benchmark expected 409 benchmark_running, got %d %s", dupRec.Code, dupRec.Body.String())
	}
	cancelRec := callDrive("DELETE", "/api/v1/setup/benchmark", "", nil, setupHdr)
	if cancelRec.Code != 200 {
		t.Fatalf("DELETE /setup/benchmark expected 200, got %d %s", cancelRec.Code, cancelRec.Body.String())
	}
	afterCancel := decodeJSON(t, callDrive("GET", "/api/v1/setup/benchmark", "", nil, setupHdr))
	if bm := M(afterCancel["benchmark"].(map[string]any)); bm.s("status") != "cancelled" {
		t.Fatalf("expected cancelled status after DELETE, got %v", bm)
	}
	if rec := M(afterCancel["recommended"].(map[string]any)); rec.s("profileId") != profileConservative {
		t.Fatalf("cancelled benchmark must recommend conservative_fallback: %v", rec)
	}

	// 4. Completed benchmark (mocked fast, no real 60s wait) recommends target_2c8g_low_iops and persists on POST /setup.
	close(releaseCh)
	start2 := callDrive("POST", "/api/v1/setup/benchmark", "", strings.NewReader(`{}`), jsonHdr)
	if start2.Code != 202 {
		t.Fatalf("second POST /setup/benchmark expected 202, got %d %s", start2.Code, start2.Body.String())
	}
	benchMu.Lock()
	doneCh := benchState.done
	benchMu.Unlock()
	if doneCh != nil {
		<-doneCh
	}
	afterDone := decodeJSON(t, callDrive("GET", "/api/v1/setup/benchmark", "", nil, setupHdr))
	if bm := M(afterDone["benchmark"].(map[string]any)); bm.s("status") != "completed" {
		t.Fatalf("expected completed benchmark, got %v", bm)
	}
	if rec := M(afterDone["recommended"].(map[string]any)); rec.s("profileId") != profileTarget2C8G || rec["maxConcurrentStreams"] != float64(8) {
		t.Fatalf("completed 2C8G benchmark must recommend target_2c8g_low_iops (8 streams): %v", rec)
	}
	// Checkpoint saves hardwareProfile & benchSkipped; invalid profile rejected with 400.
	if badProf := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"step":3,"version":0,"hardwareProfile":"unapproved_tier"}`, token)), jsonHdr); badProf.Code != 400 {
		t.Fatalf("unapproved hardwareProfile expected 400, got %d", badProf.Code)
	}
	if saveProf := callDrive("PUT", "/api/v1/setup/progress", "", strings.NewReader(fmt.Sprintf(`{"token":%q,"step":3,"version":0,"hardwareProfile":%q,"benchSkipped":false}`, token, profileTarget2C8G)), jsonHdr); saveProf.Code != 200 {
		t.Fatalf("PUT /setup/progress hardwareProfile failed: %d %s", saveProf.Code, saveProf.Body.String())
	}
	// Complete setup -> atomically persists applied hardwareProfile into settings.performance & closes /setup/benchmark.
	setupBody := fmt.Sprintf(`{"token":%q,"username":"founder","password":"StrongPass#2026!","siteName":"Bench Cloud","hardwareProfile":%q}`, token, profileTarget2C8G)
	if doneSetup := callDrive("POST", "/api/v1/setup", "", strings.NewReader(setupBody), jsonHdr); doneSetup.Code != 200 {
		t.Fatalf("POST /setup with hardwareProfile failed: %d %s", doneSetup.Code, doneSetup.Body.String())
	}
	if postBench := callDrive("POST", "/api/v1/setup/benchmark", "", strings.NewReader(`{}`), jsonHdr); postBench.Code != 403 {
		t.Fatalf("post-install POST /setup/benchmark expected 403, got %d", postBench.Code)
	}

	// 5. Post-install A11 permissions: normal admin can GET /admin/hardware but gets 403 on benchmark/profile; superadmin can apply & restore defaults with history.
	superCookie := seedUserSession(d, "hw-super", "superadmin", 64<<20)
	adminCookie := seedUserSession(d, "hw-admin", "admin", 64<<20)
	if r := callDrive("GET", "/api/v1/admin/hardware", adminCookie, nil, nil); r.Code != 200 {
		t.Fatalf("admin GET /admin/hardware expected 200, got %d", r.Code)
	}
	if r := callDrive("POST", "/api/v1/admin/hardware/benchmark", adminCookie, strings.NewReader(`{}`), map[string]string{"Content-Type": "application/json"}); r.Code != 403 {
		t.Fatalf("normal admin POST /admin/hardware/benchmark expected 403, got %d", r.Code)
	}
	if r := callDrive("POST", "/api/v1/admin/hardware/profile", adminCookie, strings.NewReader(`{"profileId":"conservative_fallback"}`), map[string]string{"Content-Type": "application/json"}); r.Code != 403 {
		t.Fatalf("normal admin POST /admin/hardware/profile expected 403, got %d", r.Code)
	}
	hwAdmin := decodeJSON(t, callDrive("GET", "/api/v1/admin/hardware", superCookie, nil, nil))
	if ap, ok := hwAdmin["applied"].(map[string]any); !ok || ap["profileId"] != profileTarget2C8G || ap["source"] != "benchmark" {
		t.Fatalf("expected setup-applied hardwareProfile on A11: %v", hwAdmin["applied"])
	}
	// Customize all 3 existing runtime settings (performance.workers, storage.packMiB, media.transcode), then verify:
	// (a) saving profile with restoreDefaults=false preserves manual runtime values;
	// (b) restoreDefaults=true restores ONLY those 3 existing runtime consumers and writes history for each changed section.
	superJSON := map[string]string{"Content-Type": "application/json"}
	for _, tc := range []struct {
		section string
		values  string
	}{
		{"performance", `{"workers":3}`},
		{"storage", `{"packMiB":8}`},
		{"media", `{"transcode":true}`},
	} {
		cur := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/"+tc.section, superCookie, nil, nil))
		pr := callDrive("PATCH", "/api/v1/admin/settings/"+tc.section, superCookie, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":%s}`, cur.n("version"), tc.values)), superJSON)
		if pr.Code != 200 {
			t.Fatalf("customize %s failed: %d %s", tc.section, pr.Code, pr.Body.String())
		}
	}
	saveOnlyRec := callDrive("POST", "/api/v1/admin/hardware/profile", superCookie, strings.NewReader(`{"profileId":"conservative_fallback","restoreDefaults":false}`), superJSON)
	if saveOnlyRec.Code != 200 {
		t.Fatalf("superadmin save profile failed: %d %s", saveOnlyRec.Code, saveOnlyRec.Body.String())
	}
	saveOnly := decodeJSON(t, saveOnlyRec)
	reSave := M(saveOnly["runtimeEffect"].(map[string]any))
	enfSave := M(reSave["enforced"].(map[string]any))
	if enfSave["workers"] != float64(3) || enfSave["smallFilePackMiB"] != float64(8) || enfSave["transcode"] != true || reSave["iopsSchedulerActive"] != false || reSave["streamLimiterActive"] != false {
		t.Fatalf("restoreDefaults=false must preserve custom runtime settings and report inactive IOPS/stream limiters: %v", reSave)
	}
	profRec := callDrive("POST", "/api/v1/admin/hardware/profile", superCookie, strings.NewReader(`{"profileId":"conservative_fallback","restoreDefaults":true}`), superJSON)
	if profRec.Code != 200 {
		t.Fatalf("superadmin POST /admin/hardware/profile restoreDefaults failed: %d %s", profRec.Code, profRec.Body.String())
	}
	profRes := decodeJSON(t, profRec)
	reRest := M(profRes["runtimeEffect"].(map[string]any))
	enfRest := M(reRest["enforced"].(map[string]any))
	if enfRest["workers"] != float64(1) || enfRest["smallFilePackMiB"] != float64(4) || enfRest["transcode"] != false || reRest["iopsSchedulerActive"] != false || reRest["streamLimiterActive"] != false {
		t.Fatalf("restoreDefaults=true must restore workers/packMiB/transcode to profile defaults without claiming IOPS/stream limiting: %v", reRest)
	}
	for _, sec := range []string{"performance", "storage", "media"} {
		if d.one("select id from history where section=$1 limit 1", sec) == nil {
			t.Fatalf("expected settings history record for %s after restoring hardware profile defaults", sec)
		}
	}
	// Verify no .bench residue exists under BULK_DIR.
	if _, err := os.Stat(filepath.Join(root, "postgres", "bulk", ".bench")); !os.IsNotExist(err) {
		t.Fatalf("expected no .bench residue under BULK_DIR, stat err=%v", err)
	}
}

func TestUserFilesAndShareFlows(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	if d.one("select v from storage_revision where v=6") == nil {
		t.Fatal("expected storage_revision 6 for links_001.sql")
	}
	cookieA := seedUserSession(d, "uf-a", "user", 64<<20)
	cookieB := seedUserSession(d, "uf-b", "user", 64<<20)
	cookieC := seedUserSession(d, "uf-c", "user", 64<<20)
	cookieAdm := seedUserSession(d, "uf-admin", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Per-file activity pagination beyond 500 global changes without breaking global /changes?after=.
	fRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"Collab"}`), jsonHdr)
	if fRec.Code != 200 {
		t.Fatalf("create collab folder: %d %s", fRec.Code, fRec.Body.String())
	}
	collabID := decodeJSON(t, fRec).s("id")
	subRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":"Sub"}`, collabID)), jsonHdr)
	subID := decodeJSON(t, subRec).s("id")
	upBody, upCT := multipartBody(t, collabID, "note.txt", []byte("hello"))
	noteID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieA, upBody, map[string]string{"Content-Type": upCT})).s("id")
	// Seed >510 unrelated changes for owner A before adding fresh file activity.
	d.rows("insert into changes(owner,file,actor,action) select 'uf-a','noise-file','uf-a','edit' from generate_series(1,515)")
	for i := 0; i < 3; i++ {
		d.rows("insert into changes(owner,file,actor,action) values('uf-a',$1,'uf-a','edit')", noteID)
	}
	// Global cursor remains ascending from after=0 capped at 500.
	globalCh := decodeJSON(t, callDrive("GET", "/api/v1/changes?after=0", cookieA, nil, nil))
	if gItems := globalCh["items"].([]any); len(gItems) != 500 {
		t.Fatalf("expected global /changes?after=0 to return 500 items, got %d", len(gItems))
	}
	// Per-file query returns newest activity past #500 and supports before-cursor pagination.
	p1Rec := callDrive("GET", "/api/v1/changes?fileId="+noteID+"&limit=2", cookieA, nil, nil)
	if p1Rec.Code != 200 {
		t.Fatalf("per-file changes page 1: %d %s", p1Rec.Code, p1Rec.Body.String())
	}
	p1 := decodeJSON(t, p1Rec)
	p1Items := p1["items"].([]any)
	if len(p1Items) != 2 || !p1.b("hasMore") || p1.s("nextBefore") == "" {
		t.Fatalf("expected 2 items + hasMore + nextBefore, got %v", p1)
	}
	p2Rec := callDrive("GET", "/api/v1/changes?fileId="+noteID+"&limit=10&before="+url.QueryEscape(p1.s("nextBefore")), cookieA, nil, nil)
	if p2Rec.Code != 200 {
		t.Fatalf("per-file changes page 2: %d %s", p2Rec.Code, p2Rec.Body.String())
	}
	p2 := decodeJSON(t, p2Rec)
	if p2Items := p2["items"].([]any); len(p2Items) != 2 || p2.b("hasMore") {
		t.Fatalf("expected remaining 2 items and hasMore=false, got %v", p2)
	}
	// Unauthorized user C gets 404; authorized read sharee B can query file activity.
	if unauth := callDrive("GET", "/api/v1/changes?fileId="+noteID, cookieC, nil, nil); unauth.Code != 404 {
		t.Fatalf("unauthorized per-file changes expected 404, got %d", unauth.Code)
	}
	d.rows("insert into shares(id,file,uid,permission) values('sh-ro',$1,'uf-b','read')", collabID)
	if roAct := callDrive("GET", "/api/v1/changes?fileId="+noteID+"&limit=5", cookieB, nil, nil); roAct.Code != 200 {
		t.Fatalf("authorized read sharee changes expected 200, got %d %s", roAct.Code, roAct.Body.String())
	}

	// 2. Shared folder browse metadata, read-only denial, and writable intra-share move vs cross-scope denial.
	roBrowse := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+collabID, cookieB, nil, nil))
	curRO := M(roBrowse["current"].(map[string]any))
	if curRO.s("permission") != "read" || curRO.s("shareRootId") != collabID {
		t.Fatalf("expected read current metadata with shareRootId=%s, got %v", collabID, curRO)
	}
	if roMk := callDrive("POST", "/api/v1/folders", cookieB, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":"Nope"}`, collabID)), jsonHdr); roMk.Code != 403 {
		t.Fatalf("read-only share mkdir expected 403, got %d", roMk.Code)
	}
	// Upgrade B to write on Collab.
	d.rows("update shares set permission='write' where id='sh-ro'")
	if mvOK := callDrive("PATCH", "/api/v1/files/"+noteID, cookieB, strings.NewReader(fmt.Sprintf(`{"parentId":%q}`, subID)), jsonHdr); mvOK.Code != 200 {
		t.Fatalf("writable share intra-scope move expected 200, got %d %s", mvOK.Code, mvOK.Body.String())
	}
	if mvCross := callDrive("PATCH", "/api/v1/files/"+noteID, cookieB, strings.NewReader(`{"parentId":""}`), jsonHdr); mvCross.Code != 403 {
		t.Fatalf("cross-scope move to personal root expected 403, got %d", mvCross.Code)
	}
	if mvRoot := callDrive("PATCH", "/api/v1/files/"+collabID, cookieB, strings.NewReader(`{"name":"Hijack"}`), jsonHdr); mvRoot.Code != 403 {
		t.Fatalf("share root rename expected 403, got %d", mvRoot.Code)
	}

	// 3. Partial batch delete + undo restoring only succeeded items + restore name conflict 409 + link stays revoked.
	b1, ct1 := multipartBody(t, "", "keep1.txt", []byte("one"))
	k1 := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieA, b1, map[string]string{"Content-Type": ct1})).s("id")
	b2, ct2 := multipartBody(t, "", "keep2.txt", []byte("two"))
	k2 := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieA, b2, map[string]string{"Content-Type": ct2})).s("id")
	l1 := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, k1)), jsonHdr))
	l1Tok, l1ID := l1.s("token"), l1.s("id")
	delBatch := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"delete","partial":true,"ids":[%q,%q,"nonexistent-id"]}`, k1, k2)), jsonHdr))
	if len(delBatch["succeeded"].([]any)) != 2 || len(delBatch["failed"].([]any)) != 1 || delBatch["revokedLinks"] != float64(1) {
		t.Fatalf("expected 2 succeeded, 1 failed, 1 revokedLink; got %v", delBatch)
	}
	// Ciphertext must be cleared immediately when file is deleted.
	if row := d.one("select token_cipher from links where id=$1", l1ID); row.s("token_cipher") != "" {
		t.Fatalf("expected token_cipher cleared on file delete, got %q", row.s("token_cipher"))
	}
	// Create same-name file keep2.txt to provoke restore conflict on k2 while k1 restores cleanly.
	b2Dup, ct2Dup := multipartBody(t, "", "keep2.txt", []byte("replacement"))
	if r := callDrive("POST", "/api/v1/files", cookieA, b2Dup, map[string]string{"Content-Type": ct2Dup}); r.Code != 200 {
		t.Fatalf("create conflicting keep2.txt: %d %s", r.Code, r.Body.String())
	}
	undoRec := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"restore","partial":true,"ids":[%q,%q]}`, k1, k2)), jsonHdr)
	if undoRec.Code != 200 {
		t.Fatalf("partial undo restore: %d %s", undoRec.Code, undoRec.Body.String())
	}
	undoRes := decodeJSON(t, undoRec)
	if len(undoRes["succeeded"].([]any)) != 1 || len(undoRes["failed"].([]any)) != 1 {
		t.Fatalf("expected k1 restored and k2 conflict-failed, got %v", undoRes)
	}
	if M(undoRes["failed"].([]any)[0].(map[string]any)).s("code") != "conflict" {
		t.Fatalf("expected conflict code on k2 restore, got %v", undoRes["failed"])
	}
	// Link revoked during delete must remain revoked (410) even after k1 is restored via undo.
	if pubGone := callDrive("GET", "/api/v1/public/"+l1Tok, "", nil, nil); pubGone.Code != 410 {
		t.Fatalf("expected revoked link to remain 410 after undo restore, got %d", pubGone.Code)
	}

	// 4. Category alignment, SVG plain-text preview, and TypeScript vs MPEG-TS .ts disambiguation.
	svgB, svgCT := multipartBody(t, "", "icon.svg", []byte(`<svg onload="alert(1)"></svg>`))
	svgID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieA, svgB, map[string]string{"Content-Type": svgCT})).s("id")
	tsTextB, tsTextCT := multipartBody(t, "", "app.ts", []byte("export const answer: number = 42;\n"))
	tsTextID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieA, tsTextB, map[string]string{"Content-Type": tsTextCT})).s("id")
	mpegTS := make([]byte, 564)
	mpegTS[0], mpegTS[188], mpegTS[376] = 0x47, 0x47, 0x47
	tsBinB, tsBinCT := multipartBody(t, "", "clip.ts", mpegTS)
	tsBinID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieA, tsBinB, map[string]string{"Content-Type": tsBinCT})).s("id")
	if prevSVG := callDrive("GET", "/api/v1/files/"+svgID+"/preview", cookieA, nil, nil); prevSVG.Code != 200 || !strings.HasPrefix(prevSVG.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("SVG preview must be text/plain, got %d %q", prevSVG.Code, prevSVG.Header().Get("Content-Type"))
	}
	if dlSVG := callDrive("GET", "/api/v1/files/"+svgID+"/download", cookieA, nil, nil); dlSVG.Code != 200 || !strings.HasPrefix(dlSVG.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("SVG download must be attachment, got %d %q", dlSVG.Code, dlSVG.Header().Get("Content-Disposition"))
	}
	if prevTS := callDrive("GET", "/api/v1/files/"+tsTextID+"/preview", cookieA, nil, nil); prevTS.Code != 200 || !strings.HasPrefix(prevTS.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("TypeScript .ts preview must be text/plain, got %d %q %s", prevTS.Code, prevTS.Header().Get("Content-Type"), prevTS.Body.String())
	}
	if prevBinText := callDrive("GET", "/api/v1/files/"+tsBinID+"/preview?mode=text", cookieA, nil, nil); prevBinText.Code != 200 || !strings.HasPrefix(prevBinText.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("explicit mode=text on .ts must return text/plain, got %d %q", prevBinText.Code, prevBinText.Header().Get("Content-Type"))
	}
	if !looksLikeMPEGTS(bytes.NewReader(mpegTS)) || looksLikeMPEGTS(bytes.NewReader([]byte("export const x = 1;\n"))) {
		t.Fatal("looksLikeMPEGTS failed to distinguish 0x47 MPEG-TS sync packets from TypeScript text")
	}
	docsList := callDrive("GET", "/api/v1/files?view=documents", cookieA, nil, nil)
	if !strings.Contains(docsList.Body.String(), "icon.svg") || !strings.Contains(docsList.Body.String(), "app.ts") {
		t.Fatalf("documents category must include .svg and .ts: %s", docsList.Body.String())
	}
	vidsList := callDrive("GET", "/api/v1/files?view=videos", cookieA, nil, nil)
	if !strings.Contains(vidsList.Body.String(), "clip.ts") {
		t.Fatalf("videos category must include .ts: %s", vidsList.Body.String())
	}

	// 5. Link policy sync, D45 hash/cipher storage + on-demand copy + non-leakage + scoped PATCH.
	me := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieA, nil, nil))
	lp := M(me["linkPolicy"].(map[string]any))
	if lp["defaultDays"] != float64(7) || lp["maxDays"] != float64(90) || lp["allowPermanent"] != false {
		t.Fatalf("GET /me missing expected linkPolicy: %v", lp)
	}
	if permDeny := callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"permanent":true}`, k1)), jsonHdr); permDeny.Code != 403 {
		t.Fatalf("permanent link when disallowed expected 403, got %d", permDeny.Code)
	}
	if badCombo := callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"previewOnly":true,"direct":true}`, k1)), jsonHdr); badCombo.Code != 400 {
		t.Fatalf("previewOnly+direct expected 400, got %d", badCombo.Code)
	}
	dLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"direct":true,"maxDownloads":1,"note":"initial"}`, k1)), jsonHdr))
	dID, dTok := dLink.s("id"), dLink.s("token")
	// Database stores SHA-256 hash in token and non-empty ciphertext in token_cipher (no plaintext!).
	dbLink := d.one("select token,token_cipher from links where id=$1", dID)
	if dbLink.s("token") == dTok || dbLink.s("token") != digest(dTok) || dbLink.s("token_cipher") == "" || strings.Contains(dbLink.s("token_cipher"), dTok) {
		t.Fatalf("D45 DB link storage violated: %v", dbLink)
	}
	// GET /links omits token/url/directUrl and includes policy.
	listLinksRec := callDrive("GET", "/api/v1/links?fileId="+k1, cookieA, nil, nil)
	if listLinksRec.Code != 200 || strings.Contains(listLinksRec.Body.String(), dTok) || strings.Contains(listLinksRec.Body.String(), `"directUrl"`) {
		t.Fatalf("GET /links leaked token/URL: %d %s", listLinksRec.Code, listLinksRec.Body.String())
	}
	// Owner copy succeeds with web + direct URLs and writes audit; non-owner and admin get 404.
	cpOwner := decodeJSON(t, callDrive("POST", "/api/v1/links/"+dID+"/copy", cookieA, strings.NewReader(`{}`), jsonHdr))
	if !strings.HasSuffix(cpOwner.s("url"), "/s/"+dTok) || !strings.Contains(cpOwner.s("directUrl"), "/d/"+dTok+"/") {
		t.Fatalf("owner copy mismatch: %v", cpOwner)
	}
	if d.one("select id from audit where actor='uf-a' and action='link-copy:ok' and target=$1", dID) == nil {
		t.Fatal("expected audit row for link-copy:ok")
	}
	if cpOther := callDrive("POST", "/api/v1/links/"+dID+"/copy", cookieB, strings.NewReader(`{}`), jsonHdr); cpOther.Code != 404 {
		t.Fatalf("non-owner copy expected 404, got %d", cpOther.Code)
	}
	if cpAdm := callDrive("POST", "/api/v1/links/"+dID+"/copy", cookieAdm, strings.NewReader(`{}`), jsonHdr); cpAdm.Code != 404 {
		t.Fatalf("admin copy expected 404 under D45, got %d", cpAdm.Code)
	}
	// Exhaust cap -> copy returns 410 limit; PATCH increases cap -> copy works again!
	if openPub := callDrive("GET", "/api/v1/public/"+dTok, "", nil, nil); openPub.Code != 200 {
		t.Fatalf("first public view expected 200, got %d %s", openPub.Code, openPub.Body.String())
	}
	if cpExhaust := callDrive("POST", "/api/v1/links/"+dID+"/copy", cookieA, strings.NewReader(`{}`), jsonHdr); cpExhaust.Code != 410 {
		t.Fatalf("exhausted link copy expected 410, got %d %s", cpExhaust.Code, cpExhaust.Body.String())
	}
	if patchUp := callDrive("PATCH", "/api/v1/links/"+dID, cookieA, strings.NewReader(`{"maxDownloads":5,"note":"extended"}`), jsonHdr); patchUp.Code != 200 {
		t.Fatalf("PATCH link cap/note expected 200, got %d %s", patchUp.Code, patchUp.Body.String())
	}
	if cpAgain := callDrive("POST", "/api/v1/links/"+dID+"/copy", cookieA, strings.NewReader(`{}`), jsonHdr); cpAgain.Code != 200 {
		t.Fatalf("copy after raising cap expected 200, got %d %s", cpAgain.Code, cpAgain.Body.String())
	}
	// Missing/corrupt ciphertext -> copy returns 422 link_unrecoverable, while public link STILL works!
	d.rows("update links set token_cipher='' where id=$1", dID)
	if cpMiss := callDrive("POST", "/api/v1/links/"+dID+"/copy", cookieA, strings.NewReader(`{}`), jsonHdr); cpMiss.Code != 422 || !strings.Contains(cpMiss.Body.String(), "link_unrecoverable") {
		t.Fatalf("missing ciphertext copy expected 422 link_unrecoverable, got %d %s", cpMiss.Code, cpMiss.Body.String())
	}
	if pubStillOK := callDrive("GET", "/api/v1/public/"+dTok, "", nil, nil); pubStillOK.Code != 200 {
		t.Fatalf("link with missing ciphertext must still work for visitors, got %d", pubStillOK.Code)
	}
	// Revoked link cannot change rules via PATCH and cannot be copied (410).
	if rev := callDrive("DELETE", "/api/v1/links/"+dID, cookieA, nil, nil); rev.Code != 204 {
		t.Fatalf("revoke link expected 204, got %d", rev.Code)
	}
	if patchRev := callDrive("PATCH", "/api/v1/links/"+dID, cookieA, strings.NewReader(`{"maxDownloads":10}`), jsonHdr); patchRev.Code != 410 {
		t.Fatalf("PATCH non-note rule on revoked link expected 410, got %d", patchRev.Code)
	}
	if cpRev := callDrive("POST", "/api/v1/links/"+dID+"/copy", cookieA, strings.NewReader(`{}`), jsonHdr); cpRev.Code != 410 {
		t.Fatalf("copy revoked link expected 410, got %d", cpRev.Code)
	}
}

func TestLegacyLinkUpgradeAndLinkBatchManagement(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "lg-a", "user", 64<<20)
	cookieB := seedUserSession(d, "lg-b", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// Seed files (including one inside a folder that will be trashed so f.deleted IS NULL while t.trashed = true).
	f1B, f1CT := multipartBody(t, "", "report.txt", []byte("report-body"))
	f1ID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieA, f1B, map[string]string{"Content-Type": f1CT})).s("id")
	dirRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"OldDir"}`), jsonHdr)
	dirID := decodeJSON(t, dirRec).s("id")
	childB, childCT := multipartBody(t, dirID, "nested.txt", []byte("nested-body"))
	childID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieA, childB, map[string]string{"Content-Type": childCT})).s("id")
	d.rows("update files set deleted=now(),deleted_by='lg-a' where id=$1", dirID)

	// A. Simulate v5 schema (no token_cipher/hidden_at columns, no storage_revision=6/7) with synthetic plaintext tokens.
	d.rows("alter table links drop column hidden_at")
	d.rows("alter table links drop column token_cipher")
	d.rows("delete from storage_revision where v in (6,7)")
	tokWeb := "SYNTHETICV5WEBDIRECTTOKEN1234567890"
	tokHex64 := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tokExp := "SYNTHETICV5EXPIREDTOKEN1234567890"
	tokRev := "SYNTHETICV5REVOKEDTOKEN1234567890"
	tokTrash := "SYNTHETICV5TRASHEDCHILDTOKEN123456"
	d.rows(`insert into links(id,file,token,password,expires,downloads,cap,preview,direct,note,revoked) values
		('v5-active',$1,$2,'',now()+interval '5 days',0,10,false,true,'v5-active-note',null),
		('v5-hex64',$1,$3,'',now()+interval '5 days',0,0,false,false,'v5-hex64-note',null),
		('v5-expired',$1,$4,'',now()-interval '2 days',0,0,false,false,'v5-exp-note',null),
		('v5-revoked',$1,$5,'',now()+interval '5 days',0,0,false,false,'v5-rev-note',now()-interval '1 hour'),
		('v5-trashed',$6,$7,'',now()+interval '5 days',0,0,false,false,'v5-trash-note',null)`,
		f1ID, tokWeb, tokHex64, tokExp, tokRev, childID, tokTrash)

	// A1. Failure rollback consistency: missing master key (box == nil) must fail & roll back cleanly without leaving v6 or corrupted tokens.
	origBox := box
	box = nil
	d.rows("BEGIN")
	var upgradeErr any
	func() {
		defer func() { upgradeErr = recover() }()
		d.linksSchema()
	}()
	d.rows("ROLLBACK")
	box = origBox
	if upgradeErr == nil {
		t.Fatal("expected linksSchema to fail when box is nil for active v5 links")
	}
	if d.one("select v from storage_revision where v=6") != nil {
		t.Fatal("rolled-back upgrade must not record storage_revision=6")
	}
	if got := d.one("select token from links where id='v5-active'").s("token"); got != tokWeb {
		t.Fatalf("rolled-back upgrade must keep original v5 token untouched, got %q", got)
	}

	// A2. Genuine v5 -> v6/v7 in-place upgrade in transaction.
	d.rows("BEGIN")
	d.linksSchema()
	d.rows("COMMIT")
	if d.one("select v from storage_revision where v=6") == nil || d.one("select v from storage_revision where v=7") == nil {
		t.Fatal("expected storage_revision 6 and 7 after v5->v7 upgrade")
	}
	// Verify all v5 tokens hashed and ciphertexts populated strictly per D45.
	for _, tc := range []struct {
		id, raw    string
		wantCipher bool
		wantRev    bool
	}{
		{"v5-active", tokWeb, true, false},
		{"v5-hex64", tokHex64, true, false},
		{"v5-expired", tokExp, true, false},
		{"v5-revoked", tokRev, false, true},
		{"v5-trashed", tokTrash, false, true},
	} {
		row := d.one("select token,token_cipher,revoked is not null rev from links where id=$1", tc.id)
		if row.s("token") != digest(tc.raw) {
			t.Fatalf("%s expected hashed token %s, got %q", tc.id, digest(tc.raw), row.s("token"))
		}
		if hasCipher := row.s("token_cipher") != ""; hasCipher != tc.wantCipher {
			t.Fatalf("%s cipher presence=%v want=%v", tc.id, hasCipher, tc.wantCipher)
		}
		if row.b("rev") != tc.wantRev {
			t.Fatalf("%s revoked=%v want=%v", tc.id, row.b("rev"), tc.wantRev)
		}
	}

	// A3. Repeated startup must NOT double-hash or alter migrated links.
	d.rows("BEGIN")
	d.linksSchema()
	d.rows("COMMIT")
	if got := d.one("select token from links where id='v5-hex64'").s("token"); got != digest(tokHex64) {
		t.Fatalf("repeated startup double-hashed v5-hex64: %q", got)
	}

	// A4. Upgraded active web + direct & 64-hex links still work at original URLs, copy cleanly, and revoke cleanly.
	if pubWeb := callDrive("GET", "/api/v1/public/"+tokWeb, "", nil, nil); pubWeb.Code != 200 || !strings.Contains(pubWeb.Body.String(), "v5-active-note") {
		t.Fatalf("upgraded v5 web link expected 200 with note, got %d %s", pubWeb.Code, pubWeb.Body.String())
	}
	if pubDir := callDrive("GET", "/d/"+tokWeb+"/report.txt", "", nil, nil); pubDir.Code != 200 || pubDir.Body.String() != "report-body" {
		t.Fatalf("upgraded v5 direct link expected 200, got %d %q", pubDir.Code, pubDir.Body.String())
	}
	cpV5 := decodeJSON(t, callDrive("POST", "/api/v1/links/v5-active/copy", cookieA, strings.NewReader(`{}`), jsonHdr))
	if !strings.HasSuffix(cpV5.s("url"), "/s/"+tokWeb) || !strings.Contains(cpV5.s("directUrl"), "/d/"+tokWeb+"/") {
		t.Fatalf("upgraded v5 copy mismatch: %v", cpV5)
	}
	if pubHex := callDrive("GET", "/api/v1/public/"+tokHex64, "", nil, nil); pubHex.Code != 200 {
		t.Fatalf("upgraded v5 64-hex link expected 200, got %d", pubHex.Code)
	}
	cpHex := decodeJSON(t, callDrive("POST", "/api/v1/links/v5-hex64/copy", cookieA, strings.NewReader(`{}`), jsonHdr))
	if !strings.HasSuffix(cpHex.s("url"), "/s/"+tokHex64) {
		t.Fatalf("upgraded v5 64-hex copy mismatch: %v", cpHex)
	}
	// Expired v5 link stays 410 until extended, then becomes usable & copyable.
	if expPub := callDrive("GET", "/api/v1/public/"+tokExp, "", nil, nil); expPub.Code != 410 {
		t.Fatalf("upgraded expired v5 link expected 410, got %d", expPub.Code)
	}
	if delV5 := callDrive("DELETE", "/api/v1/links/v5-active", cookieA, nil, nil); delV5.Code != 204 {
		t.Fatalf("revoke upgraded v5 link expected 204, got %d", delV5.Code)
	}
	if d.one("select token_cipher from links where id='v5-active'").s("token_cipher") != "" {
		t.Fatal("revoking upgraded v5 link must clear token_cipher")
	}
	if pubAfterRev := callDrive("GET", "/api/v1/public/"+tokWeb, "", nil, nil); pubAfterRev.Code != 410 {
		t.Fatalf("revoked v5 link expected 410, got %d", pubAfterRev.Code)
	}

	// B. DR snapshot verification/restore normalization distinguishes pre-v6 (no token_cipher) vs v6 snapshots.
	bkDir := filepath.Join(t.TempDir(), "bk")
	if err := os.MkdirAll(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_BACKUP", bkDir)
	writeSynthSnap := func(key string, linkRow M) {
		sdir := filepath.Join(bkDir, key)
		if err := os.MkdirAll(sdir, 0700); err != nil {
			t.Fatal(err)
		}
		line := seal(jsonStr(M{"Table": "links", "Row": linkRow})) + "\n"
		if err := os.WriteFile(filepath.Join(sdir, "manifest"), []byte(line), 0600); err != nil {
			t.Fatal(err)
		}
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(line)))
		if err := os.WriteFile(filepath.Join(sdir, "seal"), []byte(seal(key+":"+sum)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeSynthSnap("snapv5", M{"id": "dr-v5", "file": f1ID, "token": "SYNTHETICDRV5PLAIN", "password": "", "downloads": 3, "cap": 5, "preview": false, "direct": true, "note": "", "revoked": nil})
	writeSynthSnap("snapv6", M{"id": "dr-v6", "file": f1ID, "token": digest("SYNTHETICDRV6PLAIN"), "token_cipher": "sealed-blob", "password": "", "downloads": 2, "cap": 5, "preview": false, "direct": true, "note": "", "revoked": nil})
	writeSynthSnap("snapv7", M{"id": "dr-v7", "file": f1ID, "token": digest("SYNTHETICDRV7PLAIN"), "token_cipher": "", "password": "", "downloads": 4, "cap": 5, "preview": false, "direct": false, "note": "", "revoked": nil, "hidden_at": "2026-12-20T00:00:00Z"})
	var gotV5, gotV6, gotV7 M
	inspectSnapshotAssets("snapv5", func(r snapshotRow) { gotV5 = M(decode(r.Row).(map[string]any)) }, "")
	inspectSnapshotAssets("snapv6", func(r snapshotRow) { gotV6 = M(decode(r.Row).(map[string]any)) }, "")
	inspectSnapshotAssets("snapv7", func(r snapshotRow) { gotV7 = M(decode(r.Row).(map[string]any)) }, "")
	if gotV5.s("token") != digest("SYNTHETICDRV5PLAIN") || gotV5.s("token_cipher") != "" || gotV5.s("revoked") == "" || gotV5.n("downloads") != 3 || gotV5.n("cap") != 5 {
		t.Fatalf("DR pre-v6 link normalization mismatch: %v", gotV5)
	}
	if gotV6.s("token") != digest("SYNTHETICDRV6PLAIN") || gotV6.s("token_cipher") != "" || gotV6.s("revoked") == "" || gotV6.n("downloads") != 2 || gotV6.n("cap") != 5 {
		t.Fatalf("DR v6 link normalization mismatch (must not double-hash): %v", gotV6)
	}
	if gotV7.s("token") != digest("SYNTHETICDRV7PLAIN") || gotV7.s("token_cipher") != "" || gotV7.s("revoked") == "" || gotV7.s("hidden_at") != "2026-12-20T00:00:00Z" {
		t.Fatalf("DR v7 link normalization must preserve hidden_at while revoking: %v", gotV7)
	}

	// C. Modify & clear share password via PATCH /links/{id} invalidating prior unlock cookies immediately.
	pwL := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"note":"pw-test"}`, f1ID)), jsonHdr))
	pwID, pwTok := pwL.s("id"), pwL.s("token")
	if r := callDrive("GET", "/api/v1/public/"+pwTok, "", nil, nil); r.Code != 200 {
		t.Fatalf("unprotected link expected 200, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/links/"+pwID, cookieB, strings.NewReader(`{"password":"intruder123"}`), jsonHdr); r.Code != 404 {
		t.Fatalf("non-owner password change expected 404, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/links/"+pwID, cookieA, strings.NewReader(`{"password":"abc"}`), jsonHdr); r.Code != 400 {
		t.Fatalf("too-short password expected 400, got %d", r.Code)
	}
	setPW := decodeJSON(t, callDrive("PATCH", "/api/v1/links/"+pwID, cookieA, strings.NewReader(`{"password":"first-secret-99"}`), jsonHdr))
	if !setPW.b("protected") {
		t.Fatalf("expected protected=true after setting password, got %v", setPW)
	}
	if r := callDrive("GET", "/api/v1/public/"+pwTok, "", nil, nil); r.Code != 403 || !strings.Contains(r.Body.String(), "password_required") {
		t.Fatalf("password-protected link expected 403 password_required, got %d %s", r.Code, r.Body.String())
	}
	u1 := callDrive("POST", "/api/v1/public/"+pwTok+"/unlock", "", strings.NewReader(`{"password":"first-secret-99"}`), jsonHdr)
	if u1.Code != 204 {
		t.Fatalf("unlock with first password failed: %d %s", u1.Code, u1.Body.String())
	}
	var ck1 string
	for _, ck := range u1.Result().Cookies() {
		if ck.Name == "link" {
			ck1 = ck.Value
		}
	}
	if r := callDrive("GET", "/api/v1/public/"+pwTok, "", nil, map[string]string{"Cookie": "link=" + ck1}); r.Code != 200 {
		t.Fatalf("unlocked link expected 200, got %d", r.Code)
	}
	// Rotate password -> prior unlock cookie MUST immediately fail with 403 password_required.
	if r := callDrive("PATCH", "/api/v1/links/"+pwID, cookieA, strings.NewReader(`{"password":"second-secret-88"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("rotate password expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/public/"+pwTok, "", nil, map[string]string{"Cookie": "link=" + ck1}); r.Code != 403 {
		t.Fatalf("stale unlock cookie after password rotation expected 403, got %d", r.Code)
	}
	// Clear password -> public access works without cookie and protected becomes false.
	clrPW := decodeJSON(t, callDrive("PATCH", "/api/v1/links/"+pwID, cookieA, strings.NewReader(`{"clearPassword":true}`), jsonHdr))
	if clrPW.b("protected") {
		t.Fatalf("expected protected=false after clearing password, got %v", clrPW)
	}
	if r := callDrive("GET", "/api/v1/public/"+pwTok, "", nil, nil); r.Code != 200 {
		t.Fatalf("cleared-password link expected 200 without cookie, got %d", r.Code)
	}

	// D. LNK-11 batch extend (per-item maxDays check), batch revoke, & remove inactive history records preserving audit.
	nearMaxExp := time.Now().UTC().Add(88 * 24 * time.Hour).Format(time.RFC3339Nano)
	nearMaxL := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"expiresAt":%q}`, f1ID, nearMaxExp)), jsonHdr))
	nearMaxID := nearMaxL.s("id")
	bFileB, bFileCT := multipartBody(t, "", "other.txt", []byte("b"))
	bFileID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieB, bFileB, map[string]string{"Content-Type": bFileCT})).s("id")
	otherLinkID := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieB, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, bFileID)), jsonHdr)).s("id")

	extRes := decodeJSON(t, callDrive("POST", "/api/v1/links/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"extend","days":7,"ids":[%q,%q,"v5-expired","v5-revoked",%q]}`, pwID, nearMaxID, otherLinkID)), jsonHdr))
	extOK := extRes["succeeded"].([]any)
	extFail := extRes["failed"].([]any)
	if len(extOK) != 2 || len(extFail) != 3 {
		t.Fatalf("batch extend expected 2 succeeded (pwID, v5-expired) and 3 failed, got %v", extRes)
	}
	failCodes := map[string]string{}
	for _, x := range extFail {
		fm := M(x.(map[string]any))
		failCodes[fm.s("id")] = fm.s("code")
	}
	if failCodes[nearMaxID] != "max_days_exceeded" || failCodes["v5-revoked"] != "gone" || failCodes[otherLinkID] != "not_found" {
		t.Fatalf("unexpected batch extend failure codes: %v", failCodes)
	}
	// Extended v5-expired link is now active and copyable again!
	if cpExt := callDrive("POST", "/api/v1/links/v5-expired/copy", cookieA, strings.NewReader(`{}`), jsonHdr); cpExt.Code != 200 || !strings.HasSuffix(decodeJSON(t, cpExt).s("url"), "/s/"+tokExp) {
		t.Fatalf("extended v5-expired copy expected 200 with original token, got %d %s", cpExt.Code, cpExt.Body.String())
	}

	// Remove historical records (user-side hiding): active link MUST fail with link_active;
	// inactive links with visits & monthly traffic disappear from user list and cannot be copied/edited/extended/reactivated,
	// while A3 /admin/links, A1 /admin/dashboard traffic, visits rows, and audit are all preserved!
	cookieAdmin := seedUserSession(d, "lg-admin", "superadmin", 64<<20)
	expStatL := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"note":"has-stats"}`, f1ID)), jsonHdr))
	expStatID, expStatTok := expStatL.s("id"), expStatL.s("token")
	d.rows("update links set expires=now()-interval '2 hours' where id=$1", expStatID)
	d.rows("insert into visits(link,action) values($1,'view'),($1,'download')", expStatID)
	d.rows("insert into traffic(link,month,bytes) values($1,date_trunc('month',now())::date,123456)", expStatID)

	beforeUserList := callDrive("GET", "/api/v1/links", cookieA, nil, nil)
	if !strings.Contains(beforeUserList.Body.String(), expStatID) || !strings.Contains(beforeUserList.Body.String(), "v5-revoked") {
		t.Fatalf("expected inactive links in user list before removal: %s", beforeUserList.Body.String())
	}

	delRecRes := decodeJSON(t, callDrive("POST", "/api/v1/links/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"delete","ids":[%q,"v5-revoked",%q]}`, pwID, expStatID)), jsonHdr))
	if len(delRecRes["succeeded"].([]any)) != 2 || len(delRecRes["failed"].([]any)) != 1 {
		t.Fatalf("batch remove records expected 2 succeeded (v5-revoked, expStatID) and 1 failed (pwID active), got %v", delRecRes)
	}
	if M(delRecRes["failed"].([]any)[0].(map[string]any)).s("code") != "link_active" {
		t.Fatalf("active link remove record expected link_active, got %v", delRecRes["failed"])
	}
	if d.one("select id from links where id=$1 and hidden_at is null", pwID) == nil {
		t.Fatal("active link must remain visible and active after rejected remove-record attempt")
	}
	// User view hides removed records; repeat removal, copy, edit, extend, revoke, visits, and public access are all blocked.
	afterUserList := callDrive("GET", "/api/v1/links", cookieA, nil, nil)
	if strings.Contains(afterUserList.Body.String(), expStatID) || strings.Contains(afterUserList.Body.String(), "v5-revoked") {
		t.Fatalf("removed links must not appear in user GET /links: %s", afterUserList.Body.String())
	}
	if d.one("select token_cipher from links where id=$1", expStatID).s("token_cipher") != "" {
		t.Fatal("removing expired link record must immediately clear token_cipher")
	}
	if r := callDrive("POST", "/api/v1/links/"+expStatID+"/copy", cookieA, strings.NewReader(`{}`), jsonHdr); r.Code != 404 {
		t.Fatalf("removed link copy expected 404, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/links/"+expStatID, cookieA, strings.NewReader(`{"note":"resurrect"}`), jsonHdr); r.Code != 404 {
		t.Fatalf("removed link PATCH expected 404, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/links/"+expStatID+"/visits", cookieA, nil, nil); r.Code != 404 {
		t.Fatalf("removed link user visits expected 404, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/public/"+expStatTok, "", nil, nil); r.Code != 410 {
		t.Fatalf("removed expired link public access expected 410, got %d", r.Code)
	}
	repeatDel := decodeJSON(t, callDrive("POST", "/api/v1/links/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"delete","ids":[%q]}`, expStatID)), jsonHdr))
	if len(repeatDel["succeeded"].([]any)) != 0 || len(repeatDel["failed"].([]any)) != 1 || M(repeatDel["failed"].([]any)[0].(map[string]any)).s("code") != "not_found" {
		t.Fatalf("repeat remove record expected per-item 404 not_found, got %v", repeatDel)
	}
	repeatExt := decodeJSON(t, callDrive("POST", "/api/v1/links/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"extend","days":7,"ids":[%q]}`, expStatID)), jsonHdr))
	if len(repeatExt["succeeded"].([]any)) != 0 || len(repeatExt["failed"].([]any)) != 1 || M(repeatExt["failed"].([]any)[0].(map[string]any)).s("code") != "not_found" {
		t.Fatalf("batch extend on removed link expected per-item 404 not_found, got %v", repeatExt)
	}

	// Admin A3 /admin/links, A1 /admin/dashboard traffic, DB visits/traffic rows, and audit MUST all be preserved!
	if d.one("select count(*) n from visits where link=$1", expStatID).n("n") != 2 {
		t.Fatal("visits rows must NOT be cascade-deleted when user removes link history")
	}
	if d.one("select bytes from traffic where link=$1", expStatID).n("bytes") != 123456 {
		t.Fatal("traffic row must NOT be cascade-deleted when user removes link history")
	}
	a3Links := decodeJSON(t, callDrive("GET", "/api/v1/admin/links", cookieAdmin, nil, nil))
	foundA3 := false
	for _, x := range a3Links["items"].([]any) {
		lm := M(x.(map[string]any))
		if lm.s("id") == expStatID {
			foundA3 = true
			if lm["bytes"] != float64(123456) || lm["visits"] != float64(2) || lm.s("hiddenAt") == "" {
				t.Fatalf("A3 link stats/hiddenAt mismatch after user removal: %v", lm)
			}
		}
	}
	if !foundA3 {
		t.Fatalf("removed link %s missing from A3 GET /admin/links", expStatID)
	}
	a1Dash := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", cookieAdmin, nil, nil))
	if M(a1Dash["traffic"].(map[string]any))["bytes"].(float64) < 123456 {
		t.Fatalf("A1 dashboard monthly traffic must preserve removed link bytes: %v", a1Dash["traffic"])
	}
	if d.one("select count(*) n from audit where actor='lg-a' and action='link-remove-record' and target=$1", expStatID).n("n") != 1 {
		t.Fatal("expected exactly one audit record for link-remove-record (preserved and not duplicated on repeat)")
	}

	// Batch revoke: active pwID revokes & clears ciphertext; already-revoked v5-trashed fails with already_revoked.
	revRes := decodeJSON(t, callDrive("POST", "/api/v1/links/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"revoke","ids":[%q,"v5-trashed"]}`, pwID)), jsonHdr))
	if len(revRes["succeeded"].([]any)) != 1 || len(revRes["failed"].([]any)) != 1 {
		t.Fatalf("batch revoke expected 1 succeeded and 1 failed, got %v", revRes)
	}
	if M(revRes["failed"].([]any)[0].(map[string]any)).s("code") != "already_revoked" {
		t.Fatalf("expected already_revoked code, got %v", revRes["failed"])
	}
	if d.one("select token_cipher from links where id=$1", pwID).s("token_cipher") != "" {
		t.Fatal("batch revoke must clear token_cipher")
	}
}

func TestLinkRetentionCleanupAndAdminVisits(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieUser := seedUserSession(d, "ret-u", "user", 64<<20)
	cookieOther := seedUserSession(d, "ret-o", "user", 64<<20)
	cookieAdmin := seedUserSession(d, "ret-admin", "admin", 64<<20)
	cookieSuper := seedUserSession(d, "ret-super", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	callDriveFrom := func(remoteAddr, method, target, cookie string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:8080"+target, body)
		if remoteAddr != "" {
			req.RemoteAddr = remoteAddr
		}
		if method != "GET" && method != "HEAD" && method != "OPTIONS" {
			if _, explicit := headers["Origin"]; !explicit {
				req.Header.Set("Origin", "http://127.0.0.1:8080")
			}
		}
		for k, v := range headers {
			if k == "Origin" && v == "" {
				continue
			}
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
		}
		rec := httptest.NewRecorder()
		serve(rec, req)
		return rec
	}

	// 1. Verify links_003.sql registered at storage_revision=8 and visits/traffic FKs to links are decoupled.
	if d.one("select v from storage_revision where v=8") == nil {
		t.Fatal("expected storage_revision 8 for links_003.sql")
	}
	if fk := d.one(`select count(*) n from pg_constraint
		where contype='f' and confrelid='drive.links'::regclass
		and conrelid in ('drive.visits'::regclass,'drive.traffic'::regclass)`); fk.n("n") != 0 {
		t.Fatalf("expected 0 FK constraints from visits/traffic to links, got %d", fk.n("n"))
	}
	// Idempotent re-invocation of linksSchema().
	d.rows("BEGIN")
	d.linksSchema()
	d.rows("COMMIT")

	// Seed synthetic files: keep.txt, SharedDir/=SUM(A1).txt, and purge-me.txt.
	fKeepB, fKeepCT := multipartBody(t, "", "keep.txt", []byte("keep-content"))
	fKeepID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieUser, fKeepB, map[string]string{"Content-Type": fKeepCT})).s("id")
	dirID := decodeJSON(t, callDrive("POST", "/api/v1/folders", cookieUser, strings.NewReader(`{"parentId":"","name":"SharedDir"}`), jsonHdr)).s("id")
	fChildB, fChildCT := multipartBody(t, dirID, "=SUM(A1).txt", []byte("formula-safe"))
	fChildID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieUser, fChildB, map[string]string{"Content-Type": fChildCT})).s("id")
	fPurgeB, fPurgeCT := multipartBody(t, "", "purge-me.txt", []byte("purge-content"))
	fPurgeID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieUser, fPurgeB, map[string]string{"Content-Type": fPurgeCT})).s("id")

	// 2. Seed synthetic links across expiry / hidden / extended / permanent-revoked boundaries.
	mkLink := func(fileID, note string) (string, string) {
		r := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"note":%q}`, fileID, note)), jsonHdr))
		return r.s("id"), r.s("token")
	}
	expOldID, _ := mkLink(fKeepID, "exp-old")
	expOldHiddenID, _ := mkLink(fKeepID, "exp-old-hidden")
	expRecentID, _ := mkLink(fKeepID, "exp-recent")
	expRecentHiddenID, _ := mkLink(fKeepID, "exp-recent-hidden")
	expExtID, expExtTok := mkLink(fKeepID, "exp-extended")
	activeID, _ := mkLink(fKeepID, "active-ok")
	permRevID, _ := mkLink(fKeepID, "perm-revoked")

	d.rows("update links set expires=now()-interval '31 days' where id in ($1,$2)", expOldID, expOldHiddenID)
	d.rows("update links set expires=now()-interval '29 days' where id in ($1,$2)", expRecentID, expRecentHiddenID)
	d.rows("update links set created=now()-interval '60 days',expires=now()-interval '25 days' where id=$1", expExtID)
	d.rows("update links set expires=null,revoked=now()-interval '45 days',token_cipher='' where id=$1", permRevID)

	// User hides expOldHidden and expRecentHidden: hiding must NOT reset or extend the 30-day expiry window.
	hideRes := decodeJSON(t, callDrive("POST", "/api/v1/links/batch", cookieUser, strings.NewReader(fmt.Sprintf(`{"action":"delete","ids":[%q,%q]}`, expOldHiddenID, expRecentHiddenID)), jsonHdr))
	if len(hideRes["succeeded"].([]any)) != 2 {
		t.Fatalf("expected 2 hidden links, got %v", hideRes)
	}
	// Extend expExtID via batch extend so its actual expires is in the future (must NOT be mis-deleted).
	extRes := decodeJSON(t, callDrive("POST", "/api/v1/links/batch", cookieUser, strings.NewReader(fmt.Sprintf(`{"action":"extend","days":10,"ids":[%q]}`, expExtID)), jsonHdr))
	if len(extRes["succeeded"].([]any)) != 1 {
		t.Fatalf("expected extended link success, got %v", extRes)
	}

	// Seed synthetic visits of distinct ages on expOldID (which will be purged) and activeID (which stays active),
	// plus monthly traffic for expOldID and expOldHiddenID.
	d.rows(`insert into visits(link,action,file,file_name,owner,ip,agent,created) values
		($1,'view',$2,'keep.txt','ret-u','198.51.100.0/24','Chrome',now()-interval '10 days'),
		($1,'download',$2,'keep.txt','ret-u','198.51.100.0/24','Firefox',now()-interval '60 days'),
		($3,'view',$2,'keep.txt','ret-u','203.0.113.10','Safari',now()-interval '5 days'),
		($3,'view',$2,'keep.txt','ret-u','203.0.113.11','Safari',now()-interval '95 days')`,
		expOldID, fKeepID, activeID)
	d.rows(`insert into traffic(link,month,bytes,owner) values
		($1,date_trunc('month',now())::date,11111,'ret-u'),
		($2,date_trunc('month',now())::date,22222,'ret-u')`,
		expOldID, expOldHiddenID)

	auditBefore := d.one("select count(*) n from audit").n("n")

	// Run scheduled retention cleanup once.
	runCleanup := func() {
		d.rows("BEGIN")
		d.cleanExpiredLinksAndVisits()
		d.rows("COMMIT")
	}
	runCleanup()

	// Assert expired >30d links (both unhidden and user-hidden) were physically cleaned up.
	if d.one("select id from links where id=$1", expOldID) != nil || d.one("select id from links where id=$1", expOldHiddenID) != nil {
		t.Fatal("expired >30d links (hidden or not) must be physically cleaned up from links")
	}
	// Assert <30d expired, extended, active, and permanent-revoked (no unapproved permanent-revoked rule) stay intact.
	for _, keepID := range []string{expRecentID, expRecentHiddenID, expExtID, activeID, permRevID} {
		if d.one("select id from links where id=$1", keepID) == nil {
			t.Fatalf("link %s must NOT be deleted by 30-day expired cleanup", keepID)
		}
	}
	if r := callDrive("GET", "/api/v1/public/"+expExtTok, "", nil, nil); r.Code != 200 {
		t.Fatalf("extended link must remain accessible after cleanup, got %d %s", r.Code, r.Body.String())
	}
	// Assert visits retention is decoupled from links cleanup: 10d & 60d visits for purged expOldID survive; 95d visit on activeID deleted.
	if n := d.one("select count(*) n from visits where link=$1", expOldID).n("n"); n != 2 {
		t.Fatalf("expected 2 in-retention visits (<90d) to survive expired link cleanup, got %d", n)
	}
	if n := d.one("select count(*) n from visits where link=$1", activeID).n("n"); n != 1 {
		t.Fatalf("expected 95d visit on active link deleted leaving 1 (5d) visit, got %d", n)
	}
	// Assert traffic (A1 & A3) and audit survive expired link cleanup.
	if d.one("select coalesce(sum(bytes),0) b from traffic where link in ($1,$2)", expOldID, expOldHiddenID).n("b") != 33333 {
		t.Fatal("traffic rows for cleaned-up expired links must survive")
	}
	if a1 := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", cookieAdmin, nil, nil)); M(a1["traffic"].(map[string]any))["bytes"].(float64) < 33333 {
		t.Fatalf("A1 dashboard monthly traffic lost bytes after expired link cleanup: %v", a1["traffic"])
	}
	if a3 := decodeJSON(t, callDrive("GET", "/api/v1/admin/links", cookieAdmin, nil, nil)); M(a3["trafficSummary"].(map[string]any))["currentMonthBytes"].(float64) < 33333 {
		t.Fatalf("A3 trafficSummary lost bytes after expired link cleanup: %v", a3["trafficSummary"])
	}
	if d.one("select count(*) n from audit").n("n") != auditBefore {
		t.Fatal("independent audit log must remain untouched by link/visit cleanup")
	}

	// Repeated execution idempotency.
	linksSnap := d.one("select count(*) n from links").n("n")
	visitsSnap := d.one("select count(*) n from visits").n("n")
	trafficSnap := d.one("select count(*) n from traffic").n("n")
	runCleanup()
	if d.one("select count(*) n from links").n("n") != linksSnap || d.one("select count(*) n from visits").n("n") != visitsSnap || d.one("select count(*) n from traffic").n("n") != trafficSnap {
		t.Fatal("repeated cleanup execution must be idempotent")
	}

	// 3. Configurable visitDays + truncateIp validation and LEG-03 live privacy retention disclosure.
	cfgRes := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))
	ver := int64(cfgRes["version"].(float64))
	if badDays := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"visitDays":0}}`, ver)), jsonHdr); badDays.Code != 400 {
		t.Fatalf("visitDays=0 expected 400, got %d", badDays.Code)
	}
	if badDaysHi := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"visitDays":366}}`, ver)), jsonHdr); badDaysHi.Code != 400 {
		t.Fatalf("visitDays=366 expected 400, got %d", badDaysHi.Code)
	}
	if badTrunc := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"truncateIp":"yes"}}`, ver)), jsonHdr); badTrunc.Code != 400 {
		t.Fatalf("non-bool truncateIp expected 400, got %d", badTrunc.Code)
	}
	upd := decodeJSON(t, callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"visitDays":30,"truncateIp":true}}`, ver)), jsonHdr))
	ver = int64(upd["version"].(float64))

	priv := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))
	retMap := M(priv["retention"].(map[string]any))
	if retMap["visitDays"] != float64(30) || retMap["expiredLinkDays"] != float64(30) || !retMap.b("truncateVisitIp") || retMap.b("backupEnabled") || retMap.has("backupRetainDays") {
		t.Fatalf("LEG-03 privacy retention mismatch: %v", retMap)
	}
	// With visitDays=30, cleanup deletes the 60d visit on purged expOldID while keeping the 10d visit!
	runCleanup()
	if n := d.one("select count(*) n from visits where link=$1", expOldID).n("n"); n != 1 {
		t.Fatalf("expected 60d visit purged under visitDays=30 leaving 1 (10d) visit, got %d", n)
	}

	// 4. File permanent purge consistency: purging a file cascades to links but MUST NOT delete visits, traffic, or audit.
	purgeLinkID, purgeLinkTok := mkLink(fPurgeID, "for-purge")
	if r := callDriveFrom("198.51.100.55:40000", "GET", "/api/v1/public/"+purgeLinkTok, "", nil, map[string]string{"User-Agent": "Mozilla/5.0 Chrome/130.0"}); r.Code != 200 {
		t.Fatalf("public view on purgeLink expected 200, got %d", r.Code)
	}
	d.rows("insert into traffic(link,month,bytes,owner) values($1,date_trunc('month',now())::date,44444,'ret-u')", purgeLinkID)
	if r := callDrive("DELETE", "/api/v1/files/"+fPurgeID, cookieUser, nil, nil); r.Code != 204 {
		t.Fatalf("soft delete file expected 204, got %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/files/"+fPurgeID+"/purge", cookieUser, nil, nil); r.Code != 204 {
		t.Fatalf("purge file expected 204, got %d", r.Code)
	}
	if d.one("select id from links where id=$1", purgeLinkID) != nil {
		t.Fatal("purging file should remove its link row")
	}
	pvRow := d.one("select file_name,owner,ip from visits where link=$1", purgeLinkID)
	if pvRow == nil || pvRow.s("file_name") != "purge-me.txt" || pvRow.s("owner") != "ret-u" || pvRow.s("ip") != "198.51.100.0/24" {
		t.Fatalf("visit row must survive file purge with metadata and truncated IP, got %v", pvRow)
	}
	if d.one("select bytes from traffic where link=$1", purgeLinkID).n("bytes") != 44444 {
		t.Fatal("traffic row must survive file purge")
	}

	// 5. LNK-08 IP truncation (IPv4 /24, IPv4-mapped IPv6 /24, IPv6 /48), password_failed, child file preview, pagination & CSV export.
	dirL := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"password":"share-pass-42"}`, dirID)), jsonHdr))
	dirLinkID, dirTok := dirL.s("id"), dirL.s("token")

	if badUnlock := callDriveFrom("[2001:db8:cafe:9999:1111::2]:52000", "POST", "/api/v1/public/"+dirTok+"/unlock", "", strings.NewReader(`{"password":"wrong-password"}`), map[string]string{"Content-Type": "application/json", "User-Agent": "Mozilla/5.0 Firefox/131.0"}); badUnlock.Code != 403 {
		t.Fatalf("wrong share password expected 403, got %d", badUnlock.Code)
	}
	pfRow := d.one("select action,ip,agent from visits where link=$1 and action='password_failed'", dirLinkID)
	if pfRow == nil || pfRow.s("ip") != "2001:db8:cafe::/48" || pfRow.s("agent") != "Firefox" {
		t.Fatalf("password_failed visit mismatch: %v", pfRow)
	}
	okUnlock := callDriveFrom("[2001:db8:cafe:9999:1111::2]:52000", "POST", "/api/v1/public/"+dirTok+"/unlock", "", strings.NewReader(`{"password":"share-pass-42"}`), jsonHdr)
	if okUnlock.Code != 204 {
		t.Fatalf("valid share unlock expected 204, got %d %s", okUnlock.Code, okUnlock.Body.String())
	}
	var linkCk string
	for _, ck := range okUnlock.Result().Cookies() {
		if ck.Name == "link" {
			linkCk = ck.Value
		}
	}
	if prev := callDriveFrom("198.51.100.77:51000", "GET", "/api/v1/public/"+dirTok+"/preview?fileId="+fChildID, "", nil, map[string]string{"Cookie": "link=" + linkCk, "User-Agent": "Mozilla/5.0 Chrome/130.0 Safari/537.36"}); prev.Code != 200 {
		t.Fatalf("child preview expected 200, got %d %s", prev.Code, prev.Body.String())
	}
	if mapped := callDriveFrom("[::ffff:198.51.100.88]:51001", "GET", "/api/v1/public/"+dirTok, "", nil, map[string]string{"Cookie": "link=" + linkCk, "User-Agent": "curl/8.7.1"}); mapped.Code != 200 {
		t.Fatalf("mapped ipv4 view expected 200, got %d %s", mapped.Code, mapped.Body.String())
	}
	// Assert LNK-08.1: zero full truncated source IPs stored in DB!
	if leak := d.one("select count(*) n from visits where ip like '%9999%' or ip like '%.77%' or ip like '%.88%' or ip like '%.55%'"); leak.n("n") != 0 {
		t.Fatalf("truncated IP leaked full address in DB: %v", leak)
	}
	// Disable truncateIp and verify untruncated IP is recorded for subsequent visits.
	upd2 := decodeJSON(t, callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"truncateIp":false}}`, ver)), jsonHdr))
	_ = upd2
	if fullRec := callDriveFrom("203.0.113.42:50000", "GET", "/api/v1/public/"+dirTok, "", nil, map[string]string{"Cookie": "link=" + linkCk, "User-Agent": "Mozilla/5.0 Edg/130.0"}); fullRec.Code != 200 {
		t.Fatalf("untruncated public view expected 200, got %d", fullRec.Code)
	}
	if fullRow := d.one("select ip,agent from visits where link=$1 order by id desc limit 1", dirLinkID); fullRow.s("ip") != "203.0.113.42" || fullRow.s("agent") != "Edge" {
		t.Fatalf("untruncated visit IP/agent mismatch: %v", fullRow)
	}

	// A3 GET /admin/visits permissions, cursor pagination, and orphaned-link lookup.
	if r := callDrive("GET", "/api/v1/admin/visits", cookieUser, nil, nil); r.Code != 403 {
		t.Fatalf("regular user /admin/visits expected 403, got %d", r.Code)
	}
	p1 := decodeJSON(t, callDrive("GET", "/api/v1/admin/visits?limit=2", cookieAdmin, nil, nil))
	p1Items := p1["items"].([]any)
	if len(p1Items) != 2 || !p1.b("hasMore") || p1.s("nextBefore") == "" {
		t.Fatalf("unexpected page 1 visits response: %v", p1)
	}
	p2 := decodeJSON(t, callDrive("GET", "/api/v1/admin/visits?limit=2&before="+url.QueryEscape(p1.s("nextBefore")), cookieAdmin, nil, nil))
	p2Items := p2["items"].([]any)
	if len(p2Items) == 0 {
		t.Fatalf("expected non-empty page 2 visits, got %v", p2)
	}
	p1LastID := M(p1Items[len(p1Items)-1].(map[string]any)).s("id")
	p2FirstID := M(p2Items[0].(map[string]any)).s("id")
	if number(p2FirstID) >= number(p1LastID) {
		t.Fatalf("cursor pagination overlap/order error: page1 last=%s page2 first=%s", p1LastID, p2FirstID)
	}
	orphanQ := decodeJSON(t, callDrive("GET", "/api/v1/admin/visits?linkId="+url.QueryEscape(expOldID), cookieAdmin, nil, nil))
	orphanItems := orphanQ["items"].([]any)
	if len(orphanItems) != 1 || M(orphanItems[0].(map[string]any)).s("fileName") != "keep.txt" || M(orphanItems[0].(map[string]any)).s("ownerId") != "ret-u" {
		t.Fatalf("A3 visits for purged expired link mismatch: %v", orphanQ)
	}

	// A3 CSV export permissions, LNK-08.2 UI/CSV consistency, CSV formula injection neutralization, and zero raw token leak.
	if r := callDrive("GET", "/api/v1/admin/visits/export", cookieAdmin, nil, nil); r.Code != 403 {
		t.Fatalf("non-superadmin /admin/visits/export expected 403, got %d", r.Code)
	}
	uiDirVisits := decodeJSON(t, callDrive("GET", "/api/v1/admin/visits?linkId="+url.QueryEscape(dirLinkID)+"&limit=50", cookieSuper, nil, nil))["items"].([]any)
	csvRes := callDrive("GET", "/api/v1/admin/visits/export?linkId="+url.QueryEscape(dirLinkID), cookieSuper, nil, nil)
	if csvRes.Code != 200 || !strings.Contains(csvRes.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("superadmin /admin/visits/export failed: %d %v", csvRes.Code, csvRes.Header())
	}
	if strings.Contains(csvRes.Body.String(), dirTok) {
		t.Fatal("visits CSV export must never contain raw share tokens")
	}
	csvRows, err := csv.NewReader(strings.NewReader(csvRes.Body.String())).ReadAll()
	if err != nil {
		t.Fatalf("parse admin visits csv: %v", err)
	}
	if len(csvRows) != len(uiDirVisits)+1 {
		t.Fatalf("LNK-08.2 CSV row count=%d must match UI count+1=%d", len(csvRows), len(uiDirVisits)+1)
	}
	foundSanitizedFormula := false
	for i, raw := range uiDirVisits {
		um := M(raw.(map[string]any))
		cr := csvRows[i+1]
		if cr[0] != um.s("id") || cr[1] != um.s("linkId") || cr[6] != um.s("action") || cr[7] != um.s("ip") || cr[8] != um.s("agent") {
			t.Fatalf("LNK-08.2 CSV row %d mismatch UI=%v CSV=%v", i, um, cr)
		}
		if um.s("fileName") == "=SUM(A1).txt" {
			if cr[3] != "'=SUM(A1).txt" {
				t.Fatalf("expected CSV formula sanitization '=SUM(A1).txt, got %q", cr[3])
			}
			foundSanitizedFormula = true
		}
	}
	if !foundSanitizedFormula {
		t.Fatal("expected child file =SUM(A1).txt visit in A3 CSV export")
	}

	// Owner /links/{id}/visits and /links/{id}/visits/export permissions and consistency.
	if r := callDrive("GET", "/api/v1/links/"+dirLinkID+"/visits/export", cookieOther, nil, nil); r.Code != 404 {
		t.Fatalf("non-owner link visits export expected 404, got %d", r.Code)
	}
	ownJSON := decodeJSON(t, callDrive("GET", "/api/v1/links/"+dirLinkID+"/visits", cookieUser, nil, nil))["items"].([]any)
	ownCSV := callDrive("GET", "/api/v1/links/"+dirLinkID+"/visits/export", cookieUser, nil, nil)
	if ownCSV.Code != 200 || !strings.Contains(ownCSV.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("owner link visits export failed: %d", ownCSV.Code)
	}
	ownRows, err := csv.NewReader(strings.NewReader(ownCSV.Body.String())).ReadAll()
	if err != nil || len(ownRows) != len(ownJSON)+1 {
		t.Fatalf("owner CSV rows mismatch err=%v csv=%d json=%d", err, len(ownRows), len(ownJSON))
	}

	// 6. Snapshot & restore consistency: orphaned visits/traffic after expired link cleanup & file purge restore cleanly without FK failure,
	// plus backward-compatible legacy snapshot normalization.
	bkDir := filepath.Join(t.TempDir(), "bk-ret")
	if err := os.MkdirAll(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_BACKUP", bkDir)
	d.rows("BEGIN")
	d.snapshot("snapretv8")
	d.rows("COMMIT")
	if inspectSnapshot("snapretv8", nil, "") < 0 {
		t.Fatal("inspectSnapshot failed")
	}
	// Legacy pre-v8 snapshot rows missing new NOT NULL columns normalize cleanly.
	legDir := filepath.Join(bkDir, "snaplegv7")
	if err := os.MkdirAll(legDir, 0700); err != nil {
		t.Fatal(err)
	}
	legManifest := seal(jsonStr(M{"Table": "visits", "Row": M{"id": 1, "link": "old-link", "action": "view", "created": "2026-12-01T00:00:00Z"}})) + "\n" +
		seal(jsonStr(M{"Table": "traffic", "Row": M{"link": "old-link", "month": "2026-12-01", "bytes": 99}})) + "\n" +
		seal(jsonStr(M{"Table": "settings", "Row": M{"section": "links", "version": 1, "vals": M{"defaultDays": 7, "maxDays": 90, "allowPermanent": false}}})) + "\n"
	if err := os.WriteFile(filepath.Join(legDir, "manifest"), []byte(legManifest), 0600); err != nil {
		t.Fatal(err)
	}
	legSum := fmt.Sprintf("%x", sha256.Sum256([]byte(legManifest)))
	if err := os.WriteFile(filepath.Join(legDir, "seal"), []byte(seal("snaplegv7:"+legSum)), 0600); err != nil {
		t.Fatal(err)
	}
	normSeen := map[string]M{}
	inspectSnapshotAssets("snaplegv7", func(r snapshotRow) { normSeen[r.Table] = M(decode(r.Row).(map[string]any)) }, "")
	if normSeen["visits"].s("file_name") != "" || !normSeen["visits"].has("ip") || !normSeen["traffic"].has("owner") || M(normSeen["settings"]["vals"].(map[string]any)).n("visitDays") != 90 {
		t.Fatalf("legacy pre-v8 snapshot normalization mismatch: %v", normSeen)
	}

	// Simulate empty v8 instance and restore snapretv8 containing orphaned visits & traffic.
	d.rows("truncate users, files, blobs, packs, pack_entries, packed_staging, garbage, uploads, upload_receipts, versions, favorites, recent, shares, links, link_ranges, visits, traffic, changes, audit, history, notifications, sessions, challenges, login_attempts, identities, protocol_rules, site_assets, pages, page_versions cascade")
	defaultEntries, err := os.ReadDir(filepath.Join(bulk.Name(), "default"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range defaultEntries {
		if ent.Name() == ".drive" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(bulk.Name(), "default", ent.Name())); err != nil {
			t.Fatal(err)
		}
	}
	d.rows("BEGIN")
	d.restoreSnapshot("snapretv8")
	d.rows("COMMIT")
	if d.one("select id from links where id=$1", expOldID) != nil {
		t.Fatal("cleaned-up expired link must remain absent after restore")
	}
	if d.one("select count(*) n from visits where link=$1", expOldID).n("n") != 1 {
		t.Fatal("orphaned in-retention visit for purged expired link must restore cleanly")
	}
	if d.one("select bytes from traffic where link=$1", expOldID).n("bytes") != 11111 || d.one("select bytes from traffic where link=$1", purgeLinkID).n("bytes") != 44444 {
		t.Fatal("orphaned traffic rows must restore cleanly")
	}
}

func TestSitePagesAndIPTruncationBoundary(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieUser := seedUserSession(d, "pg-u", "user", 64<<20)
	cookieAdmin := seedUserSession(d, "pg-admin", "admin", 64<<20)
	cookieSuper := seedUserSession(d, "pg-super", "superadmin", 64<<20)
	d.rows("update users set email='super-private@example.invalid' where id='pg-super'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	callFrom := func(remoteAddr, method, target, cookie string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:8080"+target, body)
		if remoteAddr != "" {
			req.RemoteAddr = remoteAddr
		}
		if method != "GET" && method != "HEAD" && method != "OPTIONS" {
			req.Header.Set("Origin", "http://127.0.0.1:8080")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
		}
		rec := httptest.NewRecorder()
		serve(rec, req)
		return rec
	}

	// 1. Independent pages_001.sql migration registered at storage_revision=9 and idempotent.
	if d.one("select v from storage_revision where v=9") == nil {
		t.Fatal("expected storage_revision 9 for pages_001.sql")
	}
	d.rows("BEGIN")
	d.pagesSchema()
	d.rows("COMMIT")

	// 2. Empty DB / first install: guest & logged-in user can open privacy/terms/about/operator with HTTP 200 (never 404),
	// never fabricating operator info or leaking admin email, while /pages/source & /source return 404 (D65).
	for _, slug := range []string{"privacy", "terms", "about", "operator"} {
		for _, ck := range []string{"", cookieUser} {
			rec := callDrive("GET", "/api/v1/pages/"+slug, ck, nil, nil)
			if rec.Code != 200 {
				t.Fatalf("empty DB GET /pages/%s (auth=%v) expected 200, got %d %s", slug, ck != "", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "super-private@example.invalid") {
				t.Fatalf("GET /pages/%s leaked admin email: %s", slug, rec.Body.String())
			}
			m := decodeJSON(t, rec)
			if m.b("published") || m["version"] != float64(0) || m.b("operatorConfigured") {
				t.Fatalf("unpublished /pages/%s state mismatch: %v", slug, m)
			}
			if slug == "privacy" {
				ret := M(m["retention"].(map[string]any))
				svc := M(m["services"].(map[string]any))
				if ret["visitDays"] != float64(90) || ret["expiredLinkDays"] != float64(30) || ret.b("backupEnabled") || ret.has("backupRetainDays") {
					t.Fatalf("fresh install privacy retention mismatch: %v", ret)
				}
				if svc.b("emailEnabled") || svc.b("githubConnection") || len(svc["oauthProviders"].([]any)) != 0 || len(svc["remoteStorageTypes"].([]any)) != 0 {
					t.Fatalf("fresh install privacy services should be empty/disabled: %v", svc)
				}
			}
			if slug == "about" {
				fixed := M(m["fixed"].(map[string]any))
				if fixed.s("projectName") != "UntitledDrive" || fixed.s("projectUrl") != "https://github.com/IwasakiYouko/UntitledDrive" || fixed.s("license") != "AGPL-3.0-only" {
					t.Fatalf("about fixed info mismatch: %v", fixed)
				}
				lowerBody := strings.ToLower(rec.Body.String())
				if strings.Contains(lowerBody, "/source") || strings.Contains(lowerBody, "download") {
					t.Fatalf("about response must not contain source download wording (D64/D65): %s", rec.Body.String())
				}
			}
		}
	}
	if r := callDrive("GET", "/api/v1/pages/source", "", nil, nil); r.Code != 404 {
		t.Fatalf("GET /api/v1/pages/source expected 404, got %d", r.Code)
	}
	if r := callDrive("GET", "/source", "", nil, nil); r.Code != 404 {
		t.Fatalf("GET /source expected 404, got %d", r.Code)
	}

	// 3. LEG-03 live services disclosure: remote pool category only (never pool name/profile/endpoint) & SMTP flag.
	d.rows("insert into pools(id,name,driver,status,budget,weight,marker,profile,endpoint_id) values('pool-priv-id','SecretPoolName','s3','active',1048576,1,'mk','secret-profile','secret-ep')")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)
	privLive := callDrive("GET", "/api/v1/pages/privacy", "", nil, nil)
	if privLive.Code != 200 {
		t.Fatalf("live privacy expected 200, got %d", privLive.Code)
	}
	for _, secret := range []string{"SecretPoolName", "pool-priv-id", "secret-profile", "secret-ep"} {
		if strings.Contains(privLive.Body.String(), secret) {
			t.Fatalf("LEG-03.3 privacy page leaked internal pool identifier %q: %s", secret, privLive.Body.String())
		}
	}
	liveSvc := M(decodeJSON(t, privLive)["services"].(map[string]any))
	if !liveSvc.b("emailEnabled") || len(liveSvc["remoteStorageTypes"].([]any)) != 1 || liveSvc["remoteStorageTypes"].([]any)[0] != "s3" {
		t.Fatalf("LEG-03.1 live services disclosure mismatch: %v", liveSvc)
	}

	// POOL-16: U7 reads the same public categories, even when several pools share a driver.
	d.rows("insert into pools(id,name,driver,status,budget,weight,marker,profile,endpoint_id) values('pool-priv-2','SecondPrivatePool','s3','active',1048576,1,'mk2','profile-two','ep-two'),('pool-priv-3','ThirdPrivatePool','sftp','active',1048576,1,'mk3','profile-three','ep-three')")
	settingsPrivacy := callDrive("GET", "/api/v1/pages/privacy", cookieUser, nil, nil)
	if settingsPrivacy.Code != 200 {
		t.Fatalf("U7 privacy disclosure: %d", settingsPrivacy.Code)
	}
	services := M(decodeJSON(t, settingsPrivacy)["services"].(map[string]any))
	types, _ := services["remoteStorageTypes"].([]any)
	if len(types) != 2 || types[0] != "s3" || types[1] != "sftp" {
		t.Fatal("expected one public category per remote driver")
	}
	for _, secret := range []string{"SecondPrivatePool", "ThirdPrivatePool", "pool-priv-", "profile-two", "ep-two", "profile-three", "ep-three"} {
		if strings.Contains(settingsPrivacy.Body.String(), secret) {
			t.Fatal("U7 disclosure exposed private pool details")
		}
	}

	// 4. Admin draft isolation, permissions, version conflict, trilingual fallback (THM-09 / D62), and legacy row preservation.
	if r := callDrive("GET", "/api/v1/admin/pages/privacy", cookieUser, nil, nil); r.Code != 403 {
		t.Fatalf("regular user /admin/pages expected 403, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/pages/privacy", cookieAdmin, strings.NewReader(`{"titles":{"zh":"x"}}`), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin draft save expected 403, got %d", r.Code)
	}
	if r := callDrive("PUT", "/api/v1/admin/pages/privacy", cookieAdmin, strings.NewReader(`{"titles":{"zh":"x"}}`), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin publish expected 403, got %d", r.Code)
	}
	// Superadmin saves unpublished draft: must NOT leak to guest or ordinary admin.
	dSave := callDrive("PATCH", "/api/v1/admin/pages/privacy", cookieSuper, strings.NewReader(`{"titles":{"zh":"隐私草稿"},"bodies":{"zh":"未发布草稿正文"}}`), jsonHdr)
	if dSave.Code != 200 {
		t.Fatalf("superadmin save draft expected 200, got %d %s", dSave.Code, dSave.Body.String())
	}
	if pubDuringDraft := callDrive("GET", "/api/v1/pages/privacy", "", nil, nil); pubDuringDraft.Code != 200 || decodeJSON(t, pubDuringDraft).b("published") || strings.Contains(pubDuringDraft.Body.String(), "未发布草稿正文") {
		t.Fatalf("unpublished draft leaked to public /pages/privacy: %s", pubDuringDraft.Body.String())
	}
	if admDuringDraft := decodeJSON(t, callDrive("GET", "/api/v1/admin/pages/privacy", cookieAdmin, nil, nil)); admDuringDraft["draft"] != nil {
		t.Fatalf("ordinary admin must not see superadmin private draft: %v", admDuringDraft["draft"])
	}
	if disc := callDrive("DELETE", "/api/v1/admin/pages/privacy/draft", cookieSuper, nil, nil); disc.Code != 204 {
		t.Fatalf("discard draft expected 204, got %d", disc.Code)
	}
	// Publish Chinese-only body with trilingual titles -> en & ja fall back to zh with fallback=true (LEG-02.4).
	pub1 := callDrive("PUT", "/api/v1/admin/pages/privacy", cookieSuper, strings.NewReader(`{"titles":{"zh":"隐私政策","en":"Privacy Policy","ja":"プライバシーポリシー"},"bodies":{"zh":"仅中文补充说明"},"version":0,"notify":false}`), jsonHdr)
	if pub1.Code != 200 || decodeJSON(t, pub1)["version"] != float64(1) {
		t.Fatalf("first publish expected v1, got %d %s", pub1.Code, pub1.Body.String())
	}
	enView := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy?lang=en", "", nil, nil))
	if !enView.b("published") || enView.s("title") != "Privacy Policy" || enView.s("body") != "仅中文补充说明" || enView.s("bodyLang") != "zh" || !enView.b("fallback") {
		t.Fatalf("LEG-02.4 en fallback mismatch: %v", enView)
	}
	// Save new draft on v1 + attempt stale version=0 publish -> 409 preserving v1 AND draft.
	if r := callDrive("PATCH", "/api/v1/admin/pages/privacy", cookieSuper, strings.NewReader(`{"titles":{"zh":"隐私政策"},"bodies":{"zh":"仅中文补充说明","ja":"日本語の補足草稿"}}`), jsonHdr); r.Code != 200 {
		t.Fatalf("second draft save expected 200, got %d", r.Code)
	}
	if stale := callDrive("PUT", "/api/v1/admin/pages/privacy", cookieSuper, strings.NewReader(`{"titles":{"zh":"错版本"},"bodies":{"zh":"应失败"},"version":0}`), jsonHdr); stale.Code != 409 {
		t.Fatalf("stale version publish expected 409, got %d %s", stale.Code, stale.Body.String())
	}
	if stillV1 := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy?lang=ja", "", nil, nil)); stillV1["version"] != float64(1) || stillV1.s("body") != "仅中文补充说明" {
		t.Fatalf("failed publish must keep live v1 unchanged: %v", stillV1)
	}
	if admStillDraft := decodeJSON(t, callDrive("GET", "/api/v1/admin/pages/privacy", cookieSuper, nil, nil)); admStillDraft["draft"] == nil {
		t.Fatal("failed publish must preserve saved draft")
	}
	// Publish v2 adding Japanese body -> ja shows Japanese (fallback=false), en keeps Chinese fallback.
	if pub2 := callDrive("PUT", "/api/v1/admin/pages/privacy", cookieSuper, strings.NewReader(`{"titles":{"zh":"隐私政策","en":"Privacy Policy","ja":"プライバシーポリシー"},"bodies":{"zh":"仅中文补充说明","ja":"日本語の補足説明"},"version":1,"notify":false}`), jsonHdr); pub2.Code != 200 {
		t.Fatalf("second publish expected 200, got %d %s", pub2.Code, pub2.Body.String())
	}
	jaV2 := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy?lang=ja", "", nil, nil))
	enV2 := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy?lang=en", "", nil, nil))
	if jaV2.s("body") != "日本語の補足説明" || jaV2.b("fallback") || enV2.s("body") != "仅中文补充说明" || !enV2.b("fallback") {
		t.Fatalf("LEG-02.4 v2 language resolution mismatch ja=%v en=%v", jaV2, enV2)
	}

	// Legacy single-language row compatibility: preserved verbatim and untouched by drafts.
	d.rows(`insert into pages(slug,title,body,version,published,titles,bodies) values('terms','旧服务条款','旧单语言正文',2,true,'{}'::jsonb,'{}'::jsonb)`)
	if r := callDrive("PATCH", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(`{"titles":{"en":"Draft Terms"},"bodies":{"en":"Draft body"}}`), jsonHdr); r.Code != 200 {
		t.Fatalf("draft over legacy terms expected 200, got %d", r.Code)
	}
	legTerms := decodeJSON(t, callDrive("GET", "/api/v1/pages/terms?lang=en", "", nil, nil))
	if !legTerms.b("published") || !legTerms.b("legacy") || legTerms.s("title") != "旧服务条款" || legTerms.s("body") != "旧单语言正文" {
		t.Fatalf("legacy single-language terms must be preserved verbatim: %v", legTerms)
	}

	// Publishing operator updates operatorConfigured=true on /pages/about.
	if r := callDrive("PUT", "/api/v1/admin/pages/operator", cookieSuper, strings.NewReader(`{"titles":{"zh":"站点运营者"},"bodies":{"zh":"联系邮箱：ops@example.invalid"},"notify":false}`), jsonHdr); r.Code != 200 {
		t.Fatalf("publish operator expected 200, got %d", r.Code)
	}
	if !decodeJSON(t, callDrive("GET", "/api/v1/pages/about", "", nil, nil)).b("operatorConfigured") {
		t.Fatal("expected operatorConfigured=true after publishing operator page")
	}

	// Legacy pre-v9 snapshot normalization for pages table.
	bkDir := filepath.Join(t.TempDir(), "bk-pages")
	if err := os.MkdirAll(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_BACKUP", bkDir)
	legSnapDir := filepath.Join(bkDir, "snappagesv8")
	if err := os.MkdirAll(legSnapDir, 0700); err != nil {
		t.Fatal(err)
	}
	legLine := seal(jsonStr(M{"Table": "pages", "Row": M{"slug": "about", "title": "旧关于", "body": "旧正文", "version": 3, "updated": "2026-12-01T00:00:00Z"}})) + "\n"
	if err := os.WriteFile(filepath.Join(legSnapDir, "manifest"), []byte(legLine), 0600); err != nil {
		t.Fatal(err)
	}
	legSum := fmt.Sprintf("%x", sha256.Sum256([]byte(legLine)))
	if err := os.WriteFile(filepath.Join(legSnapDir, "seal"), []byte(seal("snappagesv8:"+legSum)), 0600); err != nil {
		t.Fatal(err)
	}
	var gotPageRow M
	inspectSnapshotAssets("snappagesv8", func(r snapshotRow) { gotPageRow = M(decode(r.Row).(map[string]any)) }, "")
	if !gotPageRow.b("published") || !gotPageRow.has("titles") || !gotPageRow.has("bodies") || gotPageRow["draft"] != nil {
		t.Fatalf("legacy pages snapshot normalization mismatch: %v", gotPageRow)
	}

	// 5. A3 IP truncation boundary: pre-existing full IP preserved (not silently destroyed),
	// new visits after enabling truncateIp store /24 only, and UI/CSV remain row-for-row consistent.
	fB, fCT := multipartBody(t, "", "ip-audit.txt", []byte("audit-ip"))
	fID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieUser, fB, map[string]string{"Content-Type": fCT})).s("id")
	lnk := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, fID)), jsonHdr))
	lnkID, lnkTok := lnk.s("id"), lnk.s("token")

	// Pre-toggle visit (truncateIp=false) records full IP.
	if r := callFrom("203.0.113.99:44444", "GET", "/api/v1/public/"+lnkTok, "", nil, nil); r.Code != 200 {
		t.Fatalf("pre-toggle public view expected 200, got %d", r.Code)
	}
	// Enable truncateIp=true: historical row stays untouched, new visit is truncated to /24.
	lCfg := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"truncateIp":true}}`, int64(lCfg["version"].(float64)))), jsonHdr); r.Code != 200 {
		t.Fatalf("enable truncateIp expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callFrom("198.51.100.66:55555", "GET", "/api/v1/public/"+lnkTok, "", nil, nil); r.Code != 200 {
		t.Fatalf("post-toggle public view expected 200, got %d", r.Code)
	}
	uiRows := decodeJSON(t, callDrive("GET", "/api/v1/admin/visits?linkId="+url.QueryEscape(lnkID)+"&limit=20", cookieSuper, nil, nil))["items"].([]any)
	csvRec := callDrive("GET", "/api/v1/admin/visits/export?linkId="+url.QueryEscape(lnkID), cookieSuper, nil, nil)
	csvRows, err := csv.NewReader(strings.NewReader(csvRec.Body.String())).ReadAll()
	if err != nil || len(uiRows) != 2 || len(csvRows) != 3 {
		t.Fatalf("IP truncation boundary rows mismatch err=%v ui=%d csv=%d", err, len(uiRows), len(csvRows))
	}
	newestUI := M(uiRows[0].(map[string]any))
	oldestUI := M(uiRows[1].(map[string]any))
	if newestUI.s("ip") != "198.51.100.0/24" || oldestUI.s("ip") != "203.0.113.99" {
		t.Fatalf("expected newest truncated /24 and preserved pre-toggle full IP, got newest=%v oldest=%v", newestUI, oldestUI)
	}
	if csvRows[1][7] != newestUI.s("ip") || csvRows[2][7] != oldestUI.s("ip") || strings.Contains(csvRec.Body.String(), lnkTok) {
		t.Fatalf("CSV export mismatch with UI or token leak: %v", csvRows)
	}
}

func TestPersonalVerifyNotificationsAndSpaceAnalysis(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieU1 := seedUserSession(d, "pers-u1", "user", 10<<20)
	cookieU2 := seedUserSession(d, "pers-u2", "user", 10<<20)
	cookieSuper := seedUserSession(d, "pers-super", "superadmin", 64<<20)
	d.rows("update users set password=$1 where id='pers-u1'", passwordOp("ReauthPass-98765!", ""))
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Logged-in email verification: auth + recent-auth enforcement, SMTP check,
	// cross-purpose rejection, /me refresh, audit log, and duplicate-email conflict (no real mail sent).
	if r := callDrive("POST", "/api/v1/email/send", "", strings.NewReader(`{"email":"u1@example.invalid","purpose":"verify"}`), jsonHdr); r.Code != 401 || decodeJSON(t, r).s("code") != "unauthorized" {
		t.Fatalf("unauthenticated verify send expected 401 unauthorized, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/email/verify", "", strings.NewReader(`{"email":"u1@example.invalid","code":"123456"}`), jsonHdr); r.Code != 401 || decodeJSON(t, r).s("code") != "unauthorized" {
		t.Fatalf("unauthenticated email verify expected 401 unauthorized, got %d %s", r.Code, r.Body.String())
	}
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid='pers-u1'")
	meStale := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU1, nil, nil))
	if meStale.b("recentAuth") || meStale.b("emailVerificationAvailable") || meStale.b("verified") || meStale["unreadNotifications"] != float64(0) {
		t.Fatalf("stale /me state mismatch: %v", meStale)
	}
	if r := callDrive("POST", "/api/v1/email/send", cookieU1, strings.NewReader(`{"email":"u1@example.invalid","purpose":"verify"}`), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "reauth" {
		t.Fatalf("stale session verify send expected 403 reauth, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/email/verify", cookieU1, strings.NewReader(`{"email":"u1@example.invalid","code":"123456"}`), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "reauth" {
		t.Fatalf("stale session email verify expected 403 reauth, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/reauth", cookieU1, strings.NewReader(`{"password":"ReauthPass-98765!"}`), jsonHdr); r.Code != 204 {
		t.Fatalf("reauth expected 204, got %d %s", r.Code, r.Body.String())
	}
	meRecent := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU1, nil, nil))
	if !meRecent.b("recentAuth") {
		t.Fatalf("expected recentAuth=true after /reauth: %v", meRecent)
	}
	if r := callDrive("POST", "/api/v1/email/verify", cookieU1, strings.NewReader(`{"email":"u1@example.invalid","code":"123456"}`), jsonHdr); r.Code != 503 || decodeJSON(t, r).s("code") != "smtp" {
		t.Fatalf("smtp disabled verify expected 503 smtp, got %d %s", r.Code, r.Body.String())
	}
	// Enable smtp flag and seed synthetic challenge rows directly (no real SMTP connection).
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)
	if !decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU1, nil, nil)).b("emailVerificationAvailable") {
		t.Fatal("expected emailVerificationAvailable=true when smtp.enabled=true")
	}
	// Cross-purpose challenge ('reset') must NOT satisfy /email/verify.
	d.rows("insert into challenges(digest,purpose,subject,expires) values($1,'reset','pers-u1',now()+interval '10 minutes')", digest("reset:pers-u1:u1@example.invalid:654321"))
	if r := callDrive("POST", "/api/v1/email/verify", cookieU1, strings.NewReader(`{"email":"u1@example.invalid","code":"654321"}`), jsonHdr); r.Code != 403 {
		t.Fatalf("cross-purpose reset code must fail verify with 403, got %d %s", r.Code, r.Body.String())
	}
	d.rows("insert into challenges(digest,purpose,subject,expires) values($1,'verify','pers-u1',now()+interval '10 minutes')", digest("verify:pers-u1:u1@example.invalid:246810"))
	if r := callDrive("POST", "/api/v1/email/verify", cookieU1, strings.NewReader(`{"email":"u1@example.invalid","code":"000000"}`), jsonHdr); r.Code != 403 {
		t.Fatalf("wrong verify code expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/email/verify", cookieU1, strings.NewReader(`{"email":"  U1@Example.Invalid  ","code":"246810"}`), jsonHdr); r.Code != 204 {
		t.Fatalf("valid verify code expected 204, got %d %s", r.Code, r.Body.String())
	}
	meVerified := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU1, nil, nil))
	if !meVerified.b("verified") || meVerified.s("email") != "u1@example.invalid" {
		t.Fatalf("/me must immediately reflect server-verified email, got %v", meVerified)
	}
	if d.one("select id from audit where actor='pers-u1' and action='email-verify' and target='pers-u1'") == nil {
		t.Fatal("expected email-verify audit record")
	}
	// Duplicate verified email for second user returns 409 conflict.
	d.rows("insert into challenges(digest,purpose,subject,expires) values($1,'verify','pers-u2',now()+interval '10 minutes')", digest("verify:pers-u2:u1@example.invalid:112233"))
	if r := callDrive("POST", "/api/v1/email/verify", cookieU2, strings.NewReader(`{"email":"u1@example.invalid","code":"112233"}`), jsonHdr); r.Code != 409 || decodeJSON(t, r).s("code") != "conflict" {
		t.Fatalf("duplicate verified email expected 409 conflict, got %d %s", r.Code, r.Body.String())
	}
	if decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU2, nil, nil)).b("verified") {
		t.Fatal("pers-u2 must remain unverified after duplicate email conflict")
	}

	// 2. Notifications: true unread total (not page-1 length), cursor pagination,
	// site-page publish notification, single/all read sync, and strict account isolation.
	d.rows("insert into notifications(uid,message,seen) values('pers-u1','历史已读消息',true)")
	for i := 1; i <= 5; i++ {
		d.rows("insert into notifications(uid,message,seen) values('pers-u1',$1,false)", fmt.Sprintf("U1 通知 #%d", i))
	}
	for i := 1; i <= 3; i++ {
		d.rows("insert into notifications(uid,message,seen) values('pers-u2',$1,false)", fmt.Sprintf("U2 通知 #%d", i))
	}
	// Site-page publish with notify=true generates an unread in-app notification for all users.
	pubRec := callDrive("PUT", "/api/v1/admin/pages/about", cookieSuper, strings.NewReader(`{"titles":{"zh":"关于站点"},"bodies":{"zh":"测试站内发布通知"},"version":0,"notify":true}`), jsonHdr)
	if pubRec.Code != 200 {
		t.Fatalf("publish about page with notify expected 200, got %d %s", pubRec.Code, pubRec.Body.String())
	}
	if got := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU1, nil, nil))["unreadNotifications"]; got != float64(6) {
		t.Fatalf("u1 /me unreadNotifications expected 6, got %v", got)
	}
	if got := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU2, nil, nil))["unreadNotifications"]; got != float64(4) {
		t.Fatalf("u2 /me unreadNotifications expected 4, got %v", got)
	}
	page1 := decodeJSON(t, callDrive("GET", "/api/v1/notifications?limit=2", cookieU1, nil, nil))
	p1Items := page1["items"].([]any)
	if len(p1Items) != 2 || page1["unread"] != float64(6) || !page1.b("hasMore") || page1.s("nextBefore") == "" {
		t.Fatalf("notifications page 1 mismatch: %v", page1)
	}
	firstItem := M(p1Items[0].(map[string]any))
	if !strings.Contains(firstItem.s("message"), "关于站点 已更新") || firstItem.b("read") {
		t.Fatalf("expected newest notification to be unread page publish notice, got %v", firstItem)
	}
	page2 := decodeJSON(t, callDrive("GET", "/api/v1/notifications?limit=2&before="+url.QueryEscape(page1.s("nextBefore")), cookieU1, nil, nil))
	p2Items := page2["items"].([]any)
	if len(p2Items) != 2 || page2["unread"] != float64(6) || !page2.b("hasMore") {
		t.Fatalf("notifications page 2 mismatch: %v", page2)
	}
	if M(p2Items[0].(map[string]any)).s("id") == firstItem.s("id") || M(p2Items[0].(map[string]any)).s("id") == M(p1Items[1].(map[string]any)).s("id") {
		t.Fatalf("page 2 overlapped with page 1: p1=%v p2=%v", p1Items, p2Items)
	}
	unreadOnly := decodeJSON(t, callDrive("GET", "/api/v1/notifications?unread=true&limit=20", cookieU1, nil, nil))
	if len(unreadOnly["items"].([]any)) != 6 || unreadOnly["unread"] != float64(6) || unreadOnly.b("hasMore") {
		t.Fatalf("unread filter mismatch: %v", unreadOnly)
	}
	// Cross-user mark-read must return 404 and leave u2 untouched.
	u2NotifID := d.one("select id::text id from notifications where uid='pers-u2' order by id desc limit 1").s("id")
	if r := callDrive("PATCH", "/api/v1/notifications/"+u2NotifID, cookieU1, strings.NewReader(`{"read":true}`), jsonHdr); r.Code != 404 {
		t.Fatalf("marking another user's notification expected 404, got %d %s", r.Code, r.Body.String())
	}
	// Mark single notification read -> decrements true total & syncs /me.
	oneRead := callDrive("PATCH", "/api/v1/notifications/"+firstItem.s("id"), cookieU1, strings.NewReader(`{"read":true}`), jsonHdr)
	if oneRead.Code != 200 || decodeJSON(t, oneRead)["unread"] != float64(5) {
		t.Fatalf("single mark read expected 200 unread=5, got %d %s", oneRead.Code, oneRead.Body.String())
	}
	if got := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU1, nil, nil))["unreadNotifications"]; got != float64(5) {
		t.Fatalf("u1 /me unreadNotifications after single read expected 5, got %v", got)
	}
	// Mark all read -> u1 becomes 0 everywhere while u2 stays 4.
	allRead := callDrive("PATCH", "/api/v1/notifications/all", cookieU1, strings.NewReader(`{"read":true}`), jsonHdr)
	if allRead.Code != 200 || decodeJSON(t, allRead)["unread"] != float64(0) {
		t.Fatalf("mark all read expected 200 unread=0, got %d %s", allRead.Code, allRead.Body.String())
	}
	if got := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU1, nil, nil))["unreadNotifications"]; got != float64(0) {
		t.Fatalf("u1 /me unreadNotifications after mark all expected 0, got %v", got)
	}
	emptyUnread := decodeJSON(t, callDrive("GET", "/api/v1/notifications?unread=true&limit=20", cookieU1, nil, nil))
	if len(emptyUnread["items"].([]any)) != 0 || emptyUnread["unread"] != float64(0) {
		t.Fatalf("u1 unread list expected empty after mark all, got %v", emptyUnread)
	}
	if got := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU2, nil, nil))["unreadNotifications"]; got != float64(4) {
		t.Fatalf("u2 unreadNotifications must remain isolated at 4, got %v", got)
	}

	// 3. Space analysis: exact quota reconciliation (active + versions + trash == used,
	// reserved & available) and extension groups distinguishing no-extension, dotfiles, and 0-byte files.
	uploadOne := func(name string, payload []byte, conflictMode string) string {
		body, ct := multipartBody(t, "", name, payload)
		target := "/api/v1/files"
		if conflictMode != "" {
			target += "?conflict=" + conflictMode
		}
		rec := callDrive("POST", target, cookieU1, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s (%s) expected 200, got %d %s", name, conflictMode, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	uploadOne("report.PDF", bytes.Repeat([]byte("a"), 100), "")
	uploadOne("report.PDF", bytes.Repeat([]byte("b"), 250), "overwrite") // active=250, versions=100
	uploadOne("photo.png", bytes.Repeat([]byte("p"), 400), "")
	uploadOne("README", bytes.Repeat([]byte("r"), 80), "")
	uploadOne(".gitignore", bytes.Repeat([]byte("g"), 40), "")
	uploadOne("empty.txt", []byte{}, "")
	zipID := uploadOne("deleted.zip", bytes.Repeat([]byte("z"), 500), "")
	if r := callDrive("DELETE", "/api/v1/files/"+zipID, cookieU1, nil, nil); r.Code != 204 {
		t.Fatalf("soft delete zip expected 204, got %d %s", r.Code, r.Body.String())
	}
	d.rows("insert into uploads(id,uid,owner,parent,name,pool,size,pos,conflict,expires) values('up-space-res','pers-u1','pers-u1','','pending.bin','default',300,0,'fail',now()+interval '1 hour')")

	spRec := callDrive("GET", "/api/v1/space", cookieU1, nil, nil)
	if spRec.Code != 200 {
		t.Fatalf("GET /space expected 200, got %d %s", spRec.Code, spRec.Body.String())
	}
	sp := decodeJSON(t, spRec)
	const wantActive, wantVersions, wantTrash, wantUsed, wantReserved = 770, 100, 500, 1370, 300
	wantAvail := float64((10 << 20) - wantUsed - wantReserved)
	if sp["quota"] != float64(10<<20) || sp["active"] != float64(wantActive) || sp["versions"] != float64(wantVersions) || sp["trash"] != float64(wantTrash) || sp["used"] != float64(wantUsed) || sp["reserved"] != float64(wantReserved) || sp["available"] != wantAvail {
		t.Fatalf("space quota accounting mismatch: %v", sp)
	}
	if sp["active"].(float64)+sp["versions"].(float64)+sp["trash"].(float64) != sp["used"].(float64) {
		t.Fatalf("active + versions + trash must equal used: %v", sp)
	}
	groups := sp["groups"].([]any)
	if len(groups) != 4 {
		t.Fatalf("expected 4 active extension groups (png, pdf, '', txt), got %d: %v", len(groups), groups)
	}
	type wantGroup struct {
		ext   string
		size  float64
		count float64
	}
	expectedGroups := []wantGroup{
		{ext: "png", size: 400, count: 1},
		{ext: "pdf", size: 250, count: 1},
		{ext: "", size: 120, count: 2},
		{ext: "txt", size: 0, count: 1},
	}
	var sumGroups float64
	for i, wg := range expectedGroups {
		gm := M(groups[i].(map[string]any))
		if gm.s("extension") != wg.ext || gm["size"] != wg.size || gm["count"] != wg.count {
			t.Fatalf("group[%d] mismatch: want=%+v got=%v", i, wg, gm)
		}
		sumGroups += gm["size"].(float64)
	}
	if sumGroups != float64(wantActive) {
		t.Fatalf("sum of active extension groups (%v) must equal active (%d)", sumGroups, wantActive)
	}
}

func TestAdminUsersQuotaFoldersAndMediaCache(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "adm2-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "adm2-admin", "admin", 64<<20)
	cookieU1 := seedUserSession(d, "adm2-u1", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Independent space_001.sql migration registered at storage_revision=10 and idempotent.
	if d.one("select v from storage_revision where v=10") == nil {
		t.Fatal("expected storage_revision 10 for space_001.sql")
	}
	d.rows("BEGIN")
	d.spaceSchema()
	d.rows("COMMIT")

	// 2. FILE-12 incremental Top-20 folder usage (upload, overwrite, move, soft-delete, restore, rebuild reconciliation).
	mkFolder := func(parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookieU1, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s expected 200, got %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upFile := func(parentID, name string, data []byte, conflictMode string) string {
		b, ct := multipartBody(t, parentID, name, data)
		target := "/api/v1/files"
		if conflictMode != "" {
			target += "?conflict=" + conflictMode
		}
		rec := callDrive("POST", target, cookieU1, b, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s expected 200, got %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	workID := mkFolder("", "Work")
	reportsID := mkFolder(workID, "Reports")
	mediaID := mkFolder("", "Media")
	_ = mkFolder("", "EmptyDir")
	upFile("", "root.bin", bytes.Repeat([]byte("r"), 1000), "")
	upFile(reportsID, "r1.pdf", bytes.Repeat([]byte("a"), 300), "")
	upFile(reportsID, "r1.pdf", bytes.Repeat([]byte("b"), 500), "overwrite") // active=500, historical version=300
	upFile(workID, "notes.txt", bytes.Repeat([]byte("n"), 200), "")
	upFile(mediaID, "clip.bin", bytes.Repeat([]byte("m"), 900), "")

	checkFolders := func(want []struct {
		id, path string
		size     float64
		count    float64
	}) {
		t.Helper()
		sp := decodeJSON(t, callDrive("GET", "/api/v1/space", cookieU1, nil, nil))
		if sp.s("foldersSource") != "incremental" {
			t.Fatalf("expected foldersSource=incremental, got %v", sp["foldersSource"])
		}
		got := sp["folders"].([]any)
		if len(got) != len(want) {
			t.Fatalf("folders count mismatch: want %d got %d (%v)", len(want), len(got), got)
		}
		for i, w := range want {
			m := M(got[i].(map[string]any))
			if m.s("id") != w.id || m.s("path") != w.path || m["size"] != w.size || m["fileCount"] != w.count {
				t.Fatalf("folder[%d] mismatch: want=%+v got=%v", i, w, m)
			}
		}
	}
	checkFolders([]struct {
		id, path string
		size     float64
		count    float64
	}{
		{mediaID, "Media", 900, 1},
		{workID, "Work", 700, 2},
		{reportsID, "Work/Reports", 500, 1},
	})
	// Move Work/Reports -> Media/Reports: O(depth) ancestor update.
	if r := callDrive("PATCH", "/api/v1/files/"+reportsID, cookieU1, strings.NewReader(fmt.Sprintf(`{"parentId":%q}`, mediaID)), jsonHdr); r.Code != 200 {
		t.Fatalf("move Reports expected 200, got %d %s", r.Code, r.Body.String())
	}
	checkFolders([]struct {
		id, path string
		size     float64
		count    float64
	}{
		{mediaID, "Media", 1400, 2},
		{reportsID, "Media/Reports", 500, 1},
		{workID, "Work", 200, 1},
	})
	// Soft-delete Media -> hides BOTH Media and nested Media/Reports; restore brings both back cleanly.
	if r := callDrive("DELETE", "/api/v1/files/"+mediaID, cookieU1, nil, nil); r.Code != 204 {
		t.Fatalf("soft-delete Media expected 204, got %d %s", r.Code, r.Body.String())
	}
	checkFolders([]struct {
		id, path string
		size     float64
		count    float64
	}{
		{workID, "Work", 200, 1},
	})
	// Rebuild while Media is trashed must preserve Media's internal subtree so restore adds back 1400 accurately.
	d.rows("select rebuild_folder_stats()")
	if r := callDrive("POST", "/api/v1/files/"+mediaID+"/restore", cookieU1, strings.NewReader(`{}`), jsonHdr); r.Code != 200 {
		t.Fatalf("restore Media expected 200, got %d %s", r.Code, r.Body.String())
	}
	checkFolders([]struct {
		id, path string
		size     float64
		count    float64
	}{
		{mediaID, "Media", 1400, 2},
		{reportsID, "Media/Reports", 500, 1},
		{workID, "Work", 200, 1},
	})
	// Full rebuild matches incremental stats identically.
	d.rows("select rebuild_folder_stats()")
	checkFolders([]struct {
		id, path string
		size     float64
		count    float64
	}{
		{mediaID, "Media", 1400, 2},
		{reportsID, "Media/Reports", 500, 1},
		{workID, "Work", 200, 1},
	})

	// 3. A2 server-side pagination, search, status/role filters, pending review permissions/concurrency/audit, and exact quota bytes.
	d.rows("insert into users(id,username,display_name,email,password,role,status,quota) values('pend-1','pend-alpha','Alpha Pending','alpha@example.invalid','invalid','user','pending',1024)")
	d.rows("insert into users(id,username,display_name,email,password,role,status,quota) values('pend-2','pend-beta','Beta Pending','beta@example.invalid','invalid','user','pending',1024)")
	d.rows("insert into users(id,username,display_name,email,password,role,status,quota) values('pend-adm','pend-admin','Pending Admin','padm@example.invalid','invalid','admin','pending',1024)")
	d.rows("insert into users(id,username,display_name,email,password,role,status,quota) values('dis-1','disabled-user','Disabled One','dis@example.invalid','invalid','user','disabled',1024)")

	up1 := decodeJSON(t, callDrive("GET", "/api/v1/admin/users?limit=2&page=1", cookieAdmin, nil, nil))
	up2 := decodeJSON(t, callDrive("GET", "/api/v1/admin/users?limit=2&page=2", cookieAdmin, nil, nil))
	p1Rows, p2Rows := up1["items"].([]any), up2["items"].([]any)
	if len(p1Rows) != 2 || len(p2Rows) != 2 || !up1.b("hasMore") || up1["pendingCount"] != float64(3) || up1["total"] != float64(7) {
		t.Fatalf("users pagination mismatch p1=%v p2=%v", up1, up2)
	}
	if M(p1Rows[0].(map[string]any)).s("id") == M(p2Rows[0].(map[string]any)).s("id") {
		t.Fatalf("page 1 and page 2 overlapped: %v vs %v", p1Rows, p2Rows)
	}
	pendSearch := decodeJSON(t, callDrive("GET", "/api/v1/admin/users?status=pending&q=beta", cookieAdmin, nil, nil))
	psRows := pendSearch["items"].([]any)
	if len(psRows) != 1 || M(psRows[0].(map[string]any)).s("id") != "pend-2" || pendSearch["total"] != float64(1) || pendSearch["pendingCount"] != float64(3) {
		t.Fatalf("pending search mismatch: %v", pendSearch)
	}
	// Role enforcement on approval/rejection.
	if r := callDrive("POST", "/api/v1/admin/users/pend-1/approve", cookieU1, nil, nil); r.Code != 403 {
		t.Fatalf("regular user approve expected 403, got %d", r.Code)
	}
	if r := callDrive("POST", "/api/v1/admin/users/pend-adm/approve", cookieAdmin, nil, nil); r.Code != 403 {
		t.Fatalf("ordinary admin approving pending admin expected 403, got %d", r.Code)
	}
	// Ordinary admin approves pending regular user + writes audit.
	appRec := callDrive("POST", "/api/v1/admin/users/pend-1/approve", cookieAdmin, nil, nil)
	if appRec.Code != 200 || decodeJSON(t, appRec).s("status") != "active" {
		t.Fatalf("approve pend-1 expected 200 active, got %d %s", appRec.Code, appRec.Body.String())
	}
	if d.one("select id from audit where actor='adm2-admin' and action='user-approve' and target='pend-1'") == nil {
		t.Fatal("expected user-approve audit record")
	}
	// Concurrent second review on already-approved user MUST fail with 409 conflict.
	if r := callDrive("POST", "/api/v1/admin/users/pend-1/reject", cookieSuper, nil, nil); r.Code != 409 || decodeJSON(t, r).s("status") != "active" {
		t.Fatalf("concurrent reject on approved user expected 409 with status=active, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/users/pend-1", cookieAdmin, strings.NewReader(`{"status":"disabled","expectedStatus":"pending"}`), jsonHdr); r.Code != 409 {
		t.Fatalf("stale expectedStatus PATCH expected 409, got %d %s", r.Code, r.Body.String())
	}
	// Reject pending regular user -> disabled + audit.
	rejRec := callDrive("POST", "/api/v1/admin/users/pend-2/reject", cookieAdmin, nil, nil)
	if rejRec.Code != 200 || decodeJSON(t, rejRec).s("status") != "disabled" {
		t.Fatalf("reject pend-2 expected 200 disabled, got %d %s", rejRec.Code, rejRec.Body.String())
	}
	if d.one("select id from audit where actor='adm2-admin' and action='user-reject' and target='pend-2'") == nil {
		t.Fatal("expected user-reject audit record")
	}
	// Exact byte quota precision: odd defaultQuota (10 GiB + 1 B), unset vs explicit 0, negative rejection.
	authCfg := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/auth", cookieSuper, nil, nil))
	const oddQuota = int64(10737418241)
	if r := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"defaultQuota":%d}}`, int64(authCfg["version"].(float64)), oddQuota)), jsonHdr); r.Code != 200 {
		t.Fatalf("set odd defaultQuota expected 200, got %d %s", r.Code, r.Body.String())
	}
	uDefRec := callDrive("POST", "/api/v1/admin/users", cookieAdmin, strings.NewReader(`{"username":"q-default","password":"StrongPass-12345!"}`), jsonHdr)
	if uDefRec.Code != 200 || decodeJSON(t, uDefRec)["quota"] != float64(oddQuota) {
		t.Fatalf("create user without quota should inherit exact odd defaultQuota, got %d %s", uDefRec.Code, uDefRec.Body.String())
	}
	uDefID := decodeJSON(t, uDefRec).s("id")
	uZeroRec := callDrive("POST", "/api/v1/admin/users", cookieAdmin, strings.NewReader(`{"username":"q-zero","password":"StrongPass-12345!","quota":0}`), jsonHdr)
	if uZeroRec.Code != 200 || decodeJSON(t, uZeroRec)["quota"] != float64(0) {
		t.Fatalf("create user with explicit quota=0 expected 0, got %d %s", uZeroRec.Code, uZeroRec.Body.String())
	}
	if r := callDrive("POST", "/api/v1/admin/users", cookieAdmin, strings.NewReader(`{"username":"q-neg","password":"StrongPass-12345!","quota":-5}`), jsonHdr); r.Code != 400 {
		t.Fatalf("negative user quota expected 400, got %d %s", r.Code, r.Body.String())
	}
	// Updating displayName only preserves oddQuota byte-for-byte without triggering quota reauth for ordinary admin.
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid='adm2-admin'")
	updName := callDrive("PATCH", "/api/v1/admin/users/"+uDefID, cookieAdmin, strings.NewReader(`{"displayName":"Updated Name"}`), jsonHdr)
	if updName.Code != 200 || decodeJSON(t, updName)["quota"] != float64(oddQuota) {
		t.Fatalf("displayName-only PATCH must preserve exact oddQuota without reauth, got %d %s", updName.Code, updName.Body.String())
	}

	// 4. A7 preview cache measured usage, strict regenerable allowlist, permissions, and in-use protection.
	derivDir := derivatives()
	if err := os.MkdirAll(filepath.Join(derivDir, "tmp-active"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bulk.Name(), "default", "avatars"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile := func(p string, n int) {
		t.Helper()
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), n), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hThumb := digest("c-thumb") + ".jpg"
	hOff := digest("c-off") + ".pdf"
	hMed := digest("c-med") + ".mp4"
	hHlsStem := digest("c-hls")
	hBusyFlock := digest("c-busy-flock") + ".mp4"
	hBusyHlsStem := digest("c-busy-hls")

	writeFile(filepath.Join(derivDir, hThumb), 111)
	writeFile(filepath.Join(derivDir, hOff), 222)
	writeFile(filepath.Join(derivDir, hMed), 333)
	writeFile(filepath.Join(derivDir, hHlsStem+".m3u8"), 44)
	writeFile(filepath.Join(derivDir, hHlsStem+".ts"), 400)
	writeFile(filepath.Join(derivDir, hBusyFlock), 555)
	writeFile(filepath.Join(derivDir, hBusyHlsStem+".m3u8"), 50)
	writeFile(filepath.Join(derivDir, hBusyHlsStem+".ts"), 500)
	// Non-cache / temp / original files that MUST NEVER be deleted.
	tmpWorkFile := filepath.Join(derivDir, "tmp-active", "partial.mp4")
	srcTempFile := filepath.Join(derivDir, ".src-live")
	unknownFile := filepath.Join(derivDir, "unknown-note.txt")
	origSentinelBlob := filepath.Join(bulk.Name(), "default", "orig-user-blob-do-not-touch")
	avatarSentinel := filepath.Join(bulk.Name(), "default", "avatars", "keep-avatar.png")
	writeFile(tmpWorkFile, 99)
	writeFile(srcTempFile, 88)
	writeFile(unknownFile, 77)
	writeFile(origSentinelBlob, 66)
	writeFile(avatarSentinel, 55)

	// Measure: regular user forbidden, ordinary admin & superadmin read exact counts.
	if r := callDrive("GET", "/api/v1/admin/media/cache", cookieU1, nil, nil); r.Code != 403 {
		t.Fatalf("regular user /admin/media/cache expected 403, got %d", r.Code)
	}
	cacheView := decodeJSON(t, callDrive("GET", "/api/v1/admin/media/cache", cookieAdmin, nil, nil))
	const initCacheBytes = 111 + 222 + 333 + 44 + 400 + 555 + 50 + 500
	if cacheView["totalBytes"] != float64(initCacheBytes) || cacheView["totalFiles"] != float64(8) || cacheView["activeTempCount"] != float64(2) || cacheView["otherFiles"] != float64(1) || cacheView.b("imageThumbnailsOnDisk") {
		t.Fatalf("measured media cache mismatch: %v", cacheView)
	}
	if medSet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", cookieAdmin, nil, nil)); M(medSet["cacheUsage"].(map[string]any))["totalBytes"] != float64(initCacheBytes) {
		t.Fatalf("/admin/settings/media cacheUsage mismatch: %v", medSet)
	}
	// Ordinary admin cannot clear cache (403).
	if r := callDrive("POST", "/api/v1/admin/media/cache/clear", cookieAdmin, strings.NewReader(`{"category":"office"}`), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin cache clear expected 403, got %d", r.Code)
	}
	// Superadmin clears 'office' only -> completed, removes only PDF + writes audit.
	clrOff := decodeJSON(t, callDrive("POST", "/api/v1/admin/media/cache/clear", cookieSuper, strings.NewReader(`{"category":"office"}`), jsonHdr))
	if clrOff.s("status") != "completed" || clrOff["removedFiles"] != float64(1) || clrOff["removedBytes"] != float64(222) || clrOff["skippedInUse"] != float64(0) {
		t.Fatalf("office cache clear mismatch: %v", clrOff)
	}
	if d.one("select id from audit where actor='adm2-super' and action='media-cache-clear' and target='office'") == nil {
		t.Fatal("expected media-cache-clear audit record")
	}
	if exists(filepath.Join(derivDir, hOff)) || !exists(filepath.Join(derivDir, hThumb)) {
		t.Fatal("office clear must remove only PDF and leave other categories intact")
	}

	// Simulate active in-use stream (LOCK_SH on hBusyFlock) + active HLS in-use ref (hBusyHlsStem pair).
	heldFile, err := os.Open(filepath.Join(derivDir, hBusyFlock))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(heldFile.Fd()), syscall.LOCK_SH); err != nil {
		heldFile.Close()
		t.Fatal(err)
	}
	relHLS := acquireDerivativeUse(hBusyHlsStem + ".ts")

	clrPartial := decodeJSON(t, callDrive("POST", "/api/v1/admin/media/cache/clear", cookieSuper, strings.NewReader(`{"category":"all"}`), jsonHdr))
	if clrPartial.s("status") != "partial" || clrPartial["removedFiles"] != float64(4) || clrPartial["removedBytes"] != float64(111+333+44+400) || clrPartial["skippedInUse"] != float64(3) {
		t.Fatalf("in-use protected clear expected partial (removed=4, skippedInUse=3), got %v", clrPartial)
	}
	for _, mustKeep := range []string{
		filepath.Join(derivDir, hBusyFlock),
		filepath.Join(derivDir, hBusyHlsStem+".m3u8"),
		filepath.Join(derivDir, hBusyHlsStem+".ts"),
		tmpWorkFile,
		srcTempFile,
		unknownFile,
		origSentinelBlob,
		avatarSentinel,
	} {
		if !exists(mustKeep) {
			t.Fatalf("protected file must not be removed during cache clear: %s", mustKeep)
		}
	}

	// Release active stream & HLS lock -> second clear removes the remaining 3 regenerable files and still leaves non-cache intact.
	heldFile.Close()
	relHLS()
	clrDone := decodeJSON(t, callDrive("POST", "/api/v1/admin/media/cache/clear", cookieSuper, strings.NewReader(`{"category":"all"}`), jsonHdr))
	if clrDone.s("status") != "completed" || clrDone["removedFiles"] != float64(3) || clrDone["removedBytes"] != float64(555+50+500) || clrDone["skippedInUse"] != float64(0) {
		t.Fatalf("post-release clear expected completed (removed=3), got %v", clrDone)
	}
	finalUsage := M(clrDone["usage"].(map[string]any))
	if finalUsage["totalBytes"] != float64(0) || finalUsage["totalFiles"] != float64(0) {
		t.Fatalf("expected 0 clearable cache remaining, got %v", finalUsage)
	}
	for _, mustKeep := range []string{tmpWorkFile, srcTempFile, unknownFile, origSentinelBlob, avatarSentinel} {
		if !exists(mustKeep) {
			t.Fatalf("non-cache or original file must never be removed: %s", mustKeep)
		}
	}
	// Verify user quota usage is completely unaffected by preview cache clearing.
	if spAfter := decodeJSON(t, callDrive("GET", "/api/v1/space", cookieU1, nil, nil)); spAfter["used"] != float64(1000+500+300+200+900) {
		t.Fatalf("user quota used must be unaffected by cache clear, got %v", spAfter["used"])
	}
}

func TestAuditLogAndSettingsHistoryRestore(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "aud-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "aud-admin", "admin", 64<<20)
	_ = seedUserSession(d, "aud-u1", "user", 64<<20)
	d.rows("update users set password=$1 where id='aud-super'", passwordOp("SuperReauth-12345!", ""))
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	callFrom := func(remoteAddr, method, target, cookie string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:8080"+target, body)
		if remoteAddr != "" {
			req.RemoteAddr = remoteAddr
		}
		if method != "GET" && method != "HEAD" && method != "OPTIONS" {
			req.Header.Set("Origin", "http://127.0.0.1:8080")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
		}
		rec := httptest.NewRecorder()
		serve(rec, req)
		return rec
	}

	// 1. Independent audit_001.sql migration registered at storage_revision=11 and idempotent.
	if d.one("select v from storage_revision where v=11") == nil {
		t.Fatal("expected storage_revision 11 for audit_001.sql")
	}
	d.rows("BEGIN")
	d.auditSchema()
	d.rows("COMMIT")

	// 2. Append-only audit enforcement: no admin edit/delete API and DB trigger blocks UPDATE.
	if r := callDrive("DELETE", "/api/v1/admin/audit/1", cookieSuper, nil, nil); r.Code != 400 {
		t.Fatalf("DELETE /admin/audit/1 expected 400, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/audit/1", cookieSuper, strings.NewReader(`{"action":"tamper"}`), jsonHdr); r.Code != 400 {
		t.Fatalf("PATCH /admin/audit/1 expected 400, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/admin/audit", cookieSuper, nil, nil); r.Code != 400 {
		t.Fatalf("DELETE /admin/audit expected 400, got %d %s", r.Code, r.Body.String())
	}
	// Seed a legacy row with empty role/ip/result to confirm unknown fields are preserved honestly.
	legacyAuditID := d.one("insert into audit(actor,action,target) values('aud-u1','legacy-op','legacy-target') returning id::text id").s("id")
	updateBlocked := false
	func() {
		defer func() {
			if recover() != nil {
				updateBlocked = true
			}
		}()
		d.rows("update audit set action='tampered' where id=$1", legacyAuditID)
	}()
	if !updateBlocked {
		t.Fatal("expected DB append-only trigger to reject UPDATE on audit")
	}

	// 3. Failed login records result=failure & direct peer RemoteAddr (ignoring spoofed X-Forwarded-For).
	badLogin := callFrom("203.0.113.42:55555", "POST", "/api/v1/login", "", strings.NewReader(`{"username":"aud-u1","password":"WrongPassword-999!"}`), map[string]string{
		"Content-Type":    "application/json",
		"X-Forwarded-For": "1.2.3.4",
	})
	if badLogin.Code != 401 {
		t.Fatalf("expected 401 on wrong password, got %d %s", badLogin.Code, badLogin.Body.String())
	}
	failAudit := decodeJSON(t, callDrive("GET", "/api/v1/admin/audit?result=failure&limit=10", cookieAdmin, nil, nil))
	failItems := failAudit["items"].([]any)
	if len(failItems) != 1 || M(failItems[0].(map[string]any)).s("ip") != "203.0.113.42" || M(failItems[0].(map[string]any)).s("action") != "authentication-failed" {
		t.Fatalf("expected failure audit with direct peer IP 203.0.113.42 (not spoofed XFF), got %v", failAudit)
	}

	// 4. Audit retention & IP truncation settings (superadmin-only write, bounds 90..1095, privacy live sync, superadmin notice).
	if r := callDrive("GET", "/api/v1/admin/settings/audit", cookieAdmin, nil, nil); r.Code != 200 || M(decodeJSON(t, r)["values"].(map[string]any))["retentionDays"] != float64(365) {
		t.Fatalf("ordinary admin GET /admin/settings/audit expected 200 retentionDays=365, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/audit", cookieAdmin, strings.NewReader(`{"version":1,"values":{"retentionDays":180,"truncateIp":true}}`), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin PATCH /admin/settings/audit expected 403, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/audit", cookieSuper, strings.NewReader(`{"version":1,"values":{"retentionDays":89,"truncateIp":false}}`), jsonHdr); r.Code != 400 {
		t.Fatalf("retentionDays=89 (<90) expected 400, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/audit", cookieSuper, strings.NewReader(`{"version":1,"values":{"retentionDays":1096,"truncateIp":false}}`), jsonHdr); r.Code != 400 {
		t.Fatalf("retentionDays=1096 (>1095) expected 400, got %d", r.Code)
	}
	// Shortening retention 365 -> 180 and enabling truncateIp=true succeeds, notifies superadmin, updates privacy page live.
	audSetRec := callFrom("198.51.100.77:60000", "PATCH", "/api/v1/admin/settings/audit", cookieSuper, strings.NewReader(`{"version":1,"values":{"retentionDays":180,"truncateIp":true}}`), map[string]string{
		"Content-Type":    "application/json",
		"X-Forwarded-For": "9.9.9.9",
	})
	if audSetRec.Code != 200 {
		t.Fatalf("superadmin PATCH /admin/settings/audit expected 200, got %d %s", audSetRec.Code, audSetRec.Body.String())
	}
	if d.one("select id from notifications where uid='aud-super' and message like '%365%180%'") == nil {
		t.Fatal("shortening audit retentionDays must notify active superadmins")
	}
	privRet := M(decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))["retention"].(map[string]any))
	if privRet["auditDays"] != float64(180) || !privRet.b("truncateAuditIp") {
		t.Fatalf("LEG-03.2 privacy page must reflect auditDays=180 and truncateAuditIp=true, got %v", privRet)
	}
	// Post-toggle audit event records truncated /24 direct peer IP (not spoofed XFF), leaving earlier full IP untouched.
	truncHit := callFrom("198.51.100.88:60001", "POST", "/api/v1/login", "", strings.NewReader(`{"username":"aud-u1","password":"WrongPassword-888!"}`), map[string]string{
		"Content-Type":    "application/json",
		"X-Forwarded-For": "8.8.8.8",
	})
	if truncHit.Code != 401 {
		t.Fatalf("second bad login expected 401, got %d", truncHit.Code)
	}
	truncList := decodeJSON(t, callDrive("GET", "/api/v1/admin/audit?ip=198.51.100&limit=10", cookieAdmin, nil, nil))["items"].([]any)
	foundTrunc := false
	for _, raw := range truncList {
		m := M(raw.(map[string]any))
		if m.s("action") == "authentication-failed" && m.s("ip") == "198.51.100.0/24" {
			foundTrunc = true
		}
	}
	if !foundTrunc {
		t.Fatalf("expected truncated /24 IP on new audit record, got %v", truncList)
	}
	// Legacy unknown result filter returns legacy row with empty role/ip/result (never fabricated).
	unkAudit := decodeJSON(t, callDrive("GET", "/api/v1/admin/audit?result=unknown&limit=10", cookieAdmin, nil, nil))["items"].([]any)
	if len(unkAudit) != 1 || M(unkAudit[0].(map[string]any)).s("id") != legacyAuditID || M(unkAudit[0].(map[string]any)).s("role") != "" || M(unkAudit[0].(map[string]any)).s("result") != "" {
		t.Fatalf("legacy unknown audit row mismatch: %v", unkAudit)
	}
	// Cursor pagination across pages is strictly disjoint.
	ap1 := decodeJSON(t, callDrive("GET", "/api/v1/admin/audit?limit=2", cookieAdmin, nil, nil))
	if !ap1.b("hasMore") || ap1.s("nextBefore") == "" {
		t.Fatalf("expected audit page 1 hasMore=true, got %v", ap1)
	}
	ap2 := decodeJSON(t, callDrive("GET", "/api/v1/admin/audit?limit=2&before="+url.QueryEscape(ap1.s("nextBefore")), cookieAdmin, nil, nil))
	if len(ap2["items"].([]any)) == 0 || M(ap2["items"].([]any)[0].(map[string]any)).s("id") == M(ap1["items"].([]any)[1].(map[string]any)).s("id") {
		t.Fatalf("audit page 2 overlapped page 1: p1=%v p2=%v", ap1, ap2)
	}
	// Audit export: ordinary admin forbidden, superadmin gets CSV and logs 'audit-export'.
	if r := callDrive("GET", "/api/v1/admin/audit/export", cookieAdmin, nil, nil); r.Code != 403 {
		t.Fatalf("ordinary admin audit export expected 403, got %d", r.Code)
	}
	expRec := callDrive("GET", "/api/v1/admin/audit/export?result=failure", cookieSuper, nil, nil)
	if expRec.Code != 200 || !strings.Contains(expRec.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("superadmin audit export expected 200 CSV, got %d", expRec.Code)
	}
	expCSV, err := csv.NewReader(strings.NewReader(expRec.Body.String())).ReadAll()
	if err != nil || len(expCSV) < 3 || expCSV[0][0] != "id" || expCSV[0][4] != "ip" || expCSV[0][7] != "result" {
		t.Fatalf("audit CSV structure mismatch err=%v rows=%v", err, expCSV)
	}
	if d.one("select id from audit where actor='aud-super' and action='audit-export' and target='audit.csv'") == nil {
		t.Fatal("ADM-09 audit export must itself write an audit-export record")
	}
	// Scheduled audit expiration cleanup removes >180d synthetic row while keeping <180d row.
	oldAudID := d.one("insert into audit(actor,role,ip,action,target,result,created) values('aud-u1','user','127.0.0.1','expired-ev','t','success',now()-interval '200 days') returning id::text id").s("id")
	keepAudID := d.one("insert into audit(actor,role,ip,action,target,result,created) values('aud-u1','user','127.0.0.1','recent-ev','t','success',now()-interval '100 days') returning id::text id").s("id")
	d.cleanExpiredAudit()
	if d.one("select id from audit where id=$1", oldAudID) != nil {
		t.Fatal("expired audit row (>180d) should be removed by cleanExpiredAudit")
	}
	if d.one("select id from audit where id=$1", keepAudID) == nil {
		t.Fatal("in-retention audit row (<180d) must survive cleanExpiredAudit")
	}

	// 5. A10 non-blind settings history diff preview, legacy no-fabrication, newer-key preservation,
	// sensitive key protection (no leak & no placeholder overwrite), recent-auth, concurrency version check, and invalid-snapshot block.
	if r := callDrive("GET", "/api/v1/admin/history", cookieAdmin, nil, nil); r.Code != 403 {
		t.Fatalf("ordinary admin /admin/history expected 403, got %d", r.Code)
	}
	// Seed a legacy history row for 'links' (after_vals=NULL, missing newer keys visitDays/truncateIp).
	legHistID := d.one(`insert into history(section,actor,version,vals,after_vals,ip) values('links','aud-super',1,'{"defaultDays":7,"maxDays":90,"allowPermanent":false,"monthlyBytes":0,"bytesPerSecond":0,"blockHotlink":false}'::jsonb,null,'') returning id::text id`).s("id")
	// Set live links with newer keys (visitDays=120, truncateIp=true, defaultDays=14) AND a hypothetical DB secret key to verify zero leakage & zero placeholder overwrite.
	d.rows(`update settings set version=3,vals='{"defaultDays":14,"maxDays":90,"allowPermanent":false,"monthlyBytes":0,"bytesPerSecond":0,"blockHotlink":false,"visitDays":120,"truncateIp":true,"secretToken":"real-secret-value-999"}'::jsonb where section='links'`)

	prevRec := callDrive("GET", "/api/v1/admin/history/"+legHistID, cookieSuper, nil, nil)
	if prevRec.Code != 200 {
		t.Fatalf("GET /admin/history/{id} expected 200, got %d %s", prevRec.Code, prevRec.Body.String())
	}
	if strings.Contains(prevRec.Body.String(), "real-secret-value-999") || strings.Contains(prevRec.Body.String(), "secretToken") {
		t.Fatalf("history preview leaked sensitive setting key/value: %s", prevRec.Body.String())
	}
	prev := decodeJSON(t, prevRec)
	if prev.b("afterKnown") || len(prev["changeDiff"].([]any)) != 0 || !prev.b("valid") || prev["currentVersion"] != float64(3) || prev["omittedSensitive"].(float64) < 1 {
		t.Fatalf("legacy history preview metadata mismatch: %v", prev)
	}
	rDiff := prev["restoreDiff"].([]any)
	if len(rDiff) != 1 || M(rDiff[0].(map[string]any)).s("key") != "defaultDays" || M(rDiff[0].(map[string]any))["before"] != float64(14) || M(rDiff[0].(map[string]any))["after"] != float64(7) {
		t.Fatalf("restoreDiff mismatch: %v", rDiff)
	}
	preservedSet := map[string]bool{}
	for _, pk := range prev["preservedKeys"].([]any) {
		preservedSet[fmt.Sprint(pk)] = true
	}
	if !preservedSet["visitDays"] || !preservedSet["truncateIp"] {
		t.Fatalf("newer unrelated keys visitDays & truncateIp must be reported as preservedKeys: %v", prev["preservedKeys"])
	}

	// Stale session -> 403 reauth required for restore.
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid='aud-super'")
	if r := callDrive("POST", "/api/v1/admin/history/"+legHistID+"/restore", cookieSuper, strings.NewReader(`{"expectedVersion":3}`), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "reauth" {
		t.Fatalf("stale session history restore expected 403 reauth, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/reauth", cookieSuper, strings.NewReader(`{"password":"SuperReauth-12345!"}`), jsonHdr); r.Code != 204 {
		t.Fatalf("superadmin reauth expected 204, got %d %s", r.Code, r.Body.String())
	}
	// Stale expectedVersion -> 409 conflict.
	if r := callDrive("POST", "/api/v1/admin/history/"+legHistID+"/restore", cookieSuper, strings.NewReader(`{"expectedVersion":2}`), jsonHdr); r.Code != 409 {
		t.Fatalf("stale expectedVersion restore expected 409, got %d %s", r.Code, r.Body.String())
	}
	// Valid restore: restores defaultDays=7, preserves visitDays=120 & truncateIp=true, keeps real secretToken intact (never overwritten with placeholder!), writes new history with after_vals & settings-restore audit.
	restRec := callDrive("POST", "/api/v1/admin/history/"+legHistID+"/restore", cookieSuper, strings.NewReader(`{"expectedVersion":3}`), jsonHdr)
	if restRec.Code != 200 {
		t.Fatalf("valid history restore expected 200, got %d %s", restRec.Code, restRec.Body.String())
	}
	if strings.Contains(restRec.Body.String(), "real-secret-value-999") || strings.Contains(restRec.Body.String(), "secretToken") {
		t.Fatalf("restore response leaked sensitive setting: %s", restRec.Body.String())
	}
	liveLinks := d.settings("links")
	if liveLinks.n("defaultDays") != 7 || liveLinks.n("visitDays") != 120 || !liveLinks.b("truncateIp") || liveLinks.s("secretToken") != "real-secret-value-999" {
		t.Fatalf("restore must restore defaultDays=7 while preserving newer keys & real server secret untouched: %v", liveLinks)
	}
	// Newly written history entry has after_vals populated and does not leak secret in API or audit export.
	histList := decodeJSON(t, callDrive("GET", "/api/v1/admin/history?section=links&limit=5", cookieSuper, nil, nil))
	hItems := histList["items"].([]any)
	if len(hItems) < 2 || !M(hItems[0].(map[string]any)).b("hasAfter") || M(hItems[0].(map[string]any))["version"] != float64(3) {
		t.Fatalf("expected new history row with hasAfter=true after restore: %v", histList)
	}
	if d.one("select id from audit where actor='aud-super' and action='settings-restore' and target='links'") == nil {
		t.Fatal("expected settings-restore audit entry")
	}
	allExp := callDrive("GET", "/api/v1/admin/audit/export", cookieSuper, nil, nil)
	if strings.Contains(allExp.Body.String(), "real-secret-value-999") {
		t.Fatal("audit CSV export must never leak sensitive values")
	}
	// Invalid old snapshot (ADM-10.1): retentionDays=10 (<90) shows valid=false in preview and fails restore with 400.
	badHistID := d.one(`insert into history(section,actor,version,vals) values('audit','aud-super',1,'{"retentionDays":10,"truncateIp":false}'::jsonb) returning id::text id`).s("id")
	badPrev := decodeJSON(t, callDrive("GET", "/api/v1/admin/history/"+badHistID, cookieSuper, nil, nil))
	if badPrev.b("valid") || badPrev.s("validationError") == "" {
		t.Fatalf("invalid snapshot preview expected valid=false with reason, got %v", badPrev)
	}
	if r := callDrive("POST", "/api/v1/admin/history/"+badHistID+"/restore", cookieSuper, strings.NewReader(`{}`), jsonHdr); r.Code != 400 {
		t.Fatalf("restoring invalid snapshot expected 400, got %d %s", r.Code, r.Body.String())
	}
	if d.auditRetentionDays() != 180 {
		t.Fatalf("failed invalid restore must leave live audit retentionDays=180 unchanged, got %d", d.auditRetentionDays())
	}

	// 6. Legacy pre-v11 snapshot normalization for audit & history rows.
	bkDir := filepath.Join(t.TempDir(), "bk-aud")
	if err := os.MkdirAll(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_BACKUP", bkDir)
	snapDir := filepath.Join(bkDir, "snapaudv10")
	if err := os.MkdirAll(snapDir, 0700); err != nil {
		t.Fatal(err)
	}
	manLines := seal(jsonStr(M{"Table": "audit", "Row": M{"id": 1, "actor": "u", "action": "old", "target": "t", "created": "2026-12-01T00:00:00Z"}})) + "\n" +
		seal(jsonStr(M{"Table": "history", "Row": M{"id": 1, "actor": "u", "section": "auth", "version": 1, "vals": M{"adminIdle": 30}, "created": "2026-12-01T00:00:00Z"}})) + "\n"
	if err := os.WriteFile(filepath.Join(snapDir, "manifest"), []byte(manLines), 0600); err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(manLines)))
	if err := os.WriteFile(filepath.Join(snapDir, "seal"), []byte(seal("snapaudv10:"+sum)), 0600); err != nil {
		t.Fatal(err)
	}
	gotTables := map[string]M{}
	inspectSnapshotAssets("snapaudv10", func(r snapshotRow) { gotTables[r.Table] = M(decode(r.Row).(map[string]any)) }, "")
	if !gotTables["audit"].has("role") || !gotTables["audit"].has("ip") || !gotTables["audit"].has("result") || !gotTables["audit"].has("summary") {
		t.Fatalf("legacy audit snapshot normalization mismatch: %v", gotTables["audit"])
	}
	if !gotTables["history"].has("ip") || !gotTables["history"].has("after_vals") || gotTables["history"]["after_vals"] != nil {
		t.Fatalf("legacy history snapshot normalization mismatch: %v", gotTables["history"])
	}
}

func startMockSMTP(t *testing.T, failData bool) (addr string, closeFn func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				_, _ = c.Write([]byte("220 127.0.0.1 ESMTP mock\r\n"))
				sc := bufio.NewScanner(c)
				inData := false
				for sc.Scan() {
					line := sc.Text()
					if inData {
						if line == "." {
							inData = false
							if failData {
								_, _ = c.Write([]byte("550 simulated delivery failure\r\n"))
							} else {
								_, _ = c.Write([]byte("250 OK\r\n"))
							}
						}
						continue
					}
					up := strings.ToUpper(line)
					switch {
					case strings.HasPrefix(up, "EHLO"), strings.HasPrefix(up, "HELO"):
						_, _ = c.Write([]byte("250 127.0.0.1\r\n"))
					case strings.HasPrefix(up, "MAIL FROM:"), strings.HasPrefix(up, "RCPT TO:"):
						_, _ = c.Write([]byte("250 OK\r\n"))
					case up == "DATA":
						inData = true
						_, _ = c.Write([]byte("354 End data with <CR><LF>.<CR><LF>\r\n"))
					case up == "QUIT":
						_, _ = c.Write([]byte("221 Bye\r\n"))
						return
					default:
						_, _ = c.Write([]byte("250 OK\r\n"))
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }
}

func TestSitePermsProvidersAndSMTP(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "a813-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "a813-admin", "admin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Independent mail_001.sql migration registered at storage_revision=12 and idempotent.
	if d.one("select v from storage_revision where v=12") == nil {
		t.Fatal("expected storage_revision 12 for mail_001.sql")
	}
	d.rows("BEGIN")
	d.mailSchema()
	d.rows("COMMIT")

	// 2. A8 site permissions: ordinary admin edits allowed site copy/customization without overwriting superadmin-only fields.
	siteSuper := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/site", cookieSuper, nil, nil))
	ver := int(siteSuper["version"].(float64))
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"locale":"ja","theme":"dark"}}`, ver)), jsonHdr); r.Code != 200 {
		t.Fatalf("superadmin set locale/theme failed: %d %s", r.Code, r.Body.String())
	}
	siteAdminGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/site", cookieAdmin, nil, nil))
	adminVer := int(siteAdminGet["version"].(float64))
	roKeys := siteAdminGet["readOnlyKeys"].([]any)
	if len(roKeys) != 2 {
		t.Fatalf("ordinary admin expected readOnlyKeys [locale theme], got %v", roKeys)
	}
	// Mixed form attempt by ordinary admin including superadmin-only locale -> 403, nothing saved.
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"siteName":"不应生效","locale":"en"}}`, adminVer)), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin mixed PATCH with locale expected 403, got %d %s", r.Code, r.Body.String())
	}
	if curSite := d.settings("site"); curSite.s("locale") != "ja" || curSite.s("siteName") == "不应生效" {
		t.Fatalf("rejected mixed PATCH must not mutate site settings: %v", curSite)
	}
	// Unknown/injected key rejected 400; invalid primary or >80-rune welcome rejected 400.
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"externalOrigin":"https://evil.example"}}`, adminVer)), jsonHdr); r.Code != 400 {
		t.Fatalf("unknown site key expected 400, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"primary":"red"}}`, adminVer)), jsonHdr); r.Code != 400 {
		t.Fatalf("invalid primary color expected 400, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"welcome":{"zh":"%s"}}}`, adminVer, strings.Repeat("字", 81))), jsonHdr); r.Code != 400 {
		t.Fatalf(">80 rune welcome expected 400, got %d", r.Code)
	}
	// Valid ordinary-admin save updates allowed copy/branding while preserving superadmin-only locale="ja" & theme="dark".
	okSiteBody := fmt.Sprintf(`{"version":%d,"values":{"siteName":"测试云空间","mascot":false,"welcome":{"zh":"欢迎回来","en":"Welcome"},"announcement":{"zh":"维护提示"},"copyright":{"zh":"站点自管"},"primary":"#2F5BD3"}}`, adminVer)
	if r := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, strings.NewReader(okSiteBody), jsonHdr); r.Code != 200 {
		t.Fatalf("ordinary admin allowed A8 PATCH expected 200, got %d %s", r.Code, r.Body.String())
	}
	afterSite := d.settings("site")
	if afterSite.s("siteName") != "测试云空间" || afterSite.b("mascot") || afterSite.s("locale") != "ja" || afterSite.s("theme") != "dark" {
		t.Fatalf("ordinary admin A8 save must preserve locale=ja/theme=dark and apply allowed fields: %v", afterSite)
	}
	// Operator/page publishing and media settings write remain strictly superadmin-only.
	if r := callDrive("PUT", "/api/v1/admin/pages/operator", cookieAdmin, strings.NewReader(`{"titles":{"zh":"运营者"},"bodies":{"zh":"非法越权"}}`), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin PUT /admin/pages/operator expected 403, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/media", cookieAdmin, strings.NewReader(`{"version":1,"values":{"transcode":true}}`), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin PATCH /admin/settings/media expected 403, got %d", r.Code)
	}

	// 3. A12 providers: superadmin-only (ADM-00.1 / ADR 0016 WQ-12), non-sensitive catalog, loopback-only, unverified status, zero secret leak, login sync.
	if r := callDrive("GET", "/api/v1/admin/settings/providers", cookieAdmin, nil, nil); r.Code != 403 {
		t.Fatalf("ordinary admin GET /admin/settings/providers expected 403, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/providers", cookieAdmin, strings.NewReader(`{"version":1,"values":{"enabled":true}}`), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin PATCH /admin/settings/providers expected 403, got %d", r.Code)
	}
	t.Setenv("DRIVE_OAUTH_BASE", "http://127.0.0.1:19991")
	t.Setenv("DRIVE_OAUTH_CLIENT", "oauth-client-secret-id-777")
	t.Setenv("DRIVE_OAUTH_SECRET", "oauth-super-secret-888")
	t.Setenv("DRIVE_OIDC", "")
	provRec := callDrive("GET", "/api/v1/admin/settings/providers", cookieSuper, nil, nil)
	if provRec.Code != 200 {
		t.Fatalf("superadmin GET /admin/settings/providers expected 200, got %d %s", provRec.Code, provRec.Body.String())
	}
	if strings.Contains(provRec.Body.String(), "19991") || strings.Contains(provRec.Body.String(), "oauth-client-secret-id-777") || strings.Contains(provRec.Body.String(), "oauth-super-secret-888") {
		t.Fatalf("providers catalog leaked server credentials/endpoint: %s", provRec.Body.String())
	}
	provJSON := decodeJSON(t, provRec)
	cat := provJSON["providerCatalog"].([]any)
	firstProv := M(cat[0].(map[string]any))
	if firstProv.s("id") != "oauth2" || !firstProv.b("configured") || firstProv.b("enabled") || firstProv.s("verificationStatus") != "unverified" || firstProv.b("externalApproved") {
		t.Fatalf("unexpected generic provider catalog entry: %v", firstProv)
	}
	// Enable providers and confirm GET /site and GET /admin/settings/providers agree.
	if r := callDrive("PATCH", "/api/v1/admin/settings/providers", cookieSuper, strings.NewReader(`{"version":1,"values":{"enabled":true}}`), jsonHdr); r.Code != 200 {
		t.Fatalf("enable providers expected 200, got %d %s", r.Code, r.Body.String())
	}
	pubSite := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	pubProvs := pubSite["providers"].([]any)
	if len(pubProvs) != 1 || M(pubProvs[0].(map[string]any)).s("id") != "oauth2" {
		t.Fatalf("GET /site providers should reflect enabled oauth2, got %v", pubProvs)
	}

	// 4. A13 Generic SMTP: superadmin-only, self-email-only test, honest failure/delivery logs, masked email, pagination, 90d retention.
	for _, ep := range []struct{ method, path string }{
		{"GET", "/api/v1/admin/settings/smtp"},
		{"POST", "/api/v1/admin/smtp/test"},
		{"GET", "/api/v1/admin/smtp/logs"},
	} {
		if r := callDrive(ep.method, ep.path, cookieAdmin, strings.NewReader(`{}`), jsonHdr); r.Code != 403 {
			t.Fatalf("ordinary admin %s %s expected 403, got %d", ep.method, ep.path, r.Code)
		}
	}
	// Superadmin with NO email on own account: third-party email -> 403 self_email_only; empty -> 400 self_email_missing.
	if r := callDrive("POST", "/api/v1/admin/smtp/test", cookieSuper, strings.NewReader(`{"email":"other@example.com"}`), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "self_email_only" {
		t.Fatalf("third-party test email expected 403 self_email_only, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/admin/smtp/test", cookieSuper, strings.NewReader(`{}`), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "self_email_missing" {
		t.Fatalf("missing self email expected 400 self_email_missing, got %d %s", r.Code, r.Body.String())
	}
	// Assign superadmin own account email; third-party email still blocked 403.
	d.rows("update users set email='superadmin@example.com',verified=true where id='a813-super'")
	if r := callDrive("POST", "/api/v1/admin/smtp/test", cookieSuper, strings.NewReader(`{"email":"victim@example.com"}`), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "self_email_only" {
		t.Fatalf("different recipient email expected 403 self_email_only, got %d %s", r.Code, r.Body.String())
	}
	// Unconfigured SMTP -> 503 AND records failed masked log surviving rollback.
	t.Setenv("DRIVE_SMTP", "")
	t.Setenv("DRIVE_FROM", "")
	if r := callDrive("POST", "/api/v1/admin/smtp/test", cookieSuper, strings.NewReader(`{}`), jsonHdr); r.Code != 503 {
		t.Fatalf("unconfigured SMTP test expected 503, got %d", r.Code)
	}
	// Failing loopback mock SMTP -> 503 AND logs failed (never 'sent').
	failAddr, closeFail := startMockSMTP(t, true)
	defer closeFail()
	t.Setenv("DRIVE_SMTP", failAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.com")
	if r := callDrive("POST", "/api/v1/admin/smtp/test", cookieSuper, strings.NewReader(`{}`), jsonHdr); r.Code != 503 {
		t.Fatalf("failing mock SMTP test expected 503, got %d", r.Code)
	}
	// Accepting loopback mock SMTP -> 200 sent with masked recipient + durable sent log + masked audit.
	okAddr, closeOK := startMockSMTP(t, false)
	defer closeOK()
	t.Setenv("DRIVE_SMTP", okAddr)
	okTestRec := callDrive("POST", "/api/v1/admin/smtp/test", cookieSuper, strings.NewReader(`{}`), jsonHdr)
	if okTestRec.Code != 200 {
		t.Fatalf("mock SMTP test expected 200, got %d %s", okTestRec.Code, okTestRec.Body.String())
	}
	okTest := decodeJSON(t, okTestRec)
	if okTest.s("status") != "sent" || okTest.s("recipientMasked") != "su***@example.com" || okTest.s("channel") != "smtp" {
		t.Fatalf("unexpected smtp test response: %v", okTest)
	}
	// Verify mail_logs pagination, filters, masked-only storage (zero full email/body), stats & 90d retention.
	logsPage1 := callDrive("GET", "/api/v1/admin/smtp/logs?limit=2", cookieSuper, nil, nil)
	if logsPage1.Code != 200 {
		t.Fatalf("GET /admin/smtp/logs expected 200, got %d %s", logsPage1.Code, logsPage1.Body.String())
	}
	if strings.Contains(logsPage1.Body.String(), "superadmin@example.com") || strings.Contains(logsPage1.Body.String(), "noreply@example.com") {
		t.Fatalf("mail logs must never expose full emails: %s", logsPage1.Body.String())
	}
	lp1 := decodeJSON(t, logsPage1)
	if lp1["retentionDays"] != float64(90) || !lp1.b("hasMore") || lp1.s("nextBefore") == "" {
		t.Fatalf("expected retentionDays=90 and pagination on mail logs, got %v", lp1)
	}
	lp2 := decodeJSON(t, callDrive("GET", "/api/v1/admin/smtp/logs?limit=2&before="+url.QueryEscape(lp1.s("nextBefore")), cookieSuper, nil, nil))
	if len(lp2["items"].([]any)) == 0 {
		t.Fatalf("expected page 2 of mail logs, got %v", lp2)
	}
	sentOnly := decodeJSON(t, callDrive("GET", "/api/v1/admin/smtp/logs?status=sent&purpose=test", cookieSuper, nil, nil))
	if len(sentOnly["items"].([]any)) != 1 {
		t.Fatalf("expected exactly 1 sent test mail log, got %v", sentOnly)
	}
	// Audit log for smtp-test must store masked email only.
	if d.one("select id from audit where actor='a813-super' and action='smtp-test' and target='su***@example.com'") == nil {
		t.Fatal("expected smtp-test audit record targeting masked email")
	}
	if d.one("select id from audit where target like '%superadmin@example.com%'") != nil {
		t.Fatal("audit table must never store unmasked recipient email for smtp-test")
	}
	// Privacy page discloses mailLogDays=90; cleanExpiredMailLogs removes >90d rows and keeps <90d rows.
	privRet := M(decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))["retention"].(map[string]any))
	if privRet["mailLogDays"] != float64(90) {
		t.Fatalf("privacy retention expected mailLogDays=90, got %v", privRet)
	}
	oldMailID := d.one("insert into mail_logs(recipient_masked,purpose,channel,status,duration_ms,created) values('ol***@example.com','test','smtp','sent',5,now()-interval '95 days') returning id::text id").s("id")
	keepMailID := d.one("insert into mail_logs(recipient_masked,purpose,channel,status,duration_ms,created) values('ke***@example.com','test','smtp','sent',5,now()-interval '30 days') returning id::text id").s("id")
	d.cleanExpiredMailLogs()
	if d.one("select id from mail_logs where id=$1", oldMailID) != nil {
		t.Fatal("expired mail_logs row (>90d) should be removed by cleanExpiredMailLogs")
	}
	if d.one("select id from mail_logs where id=$1", keepMailID) == nil {
		t.Fatal("in-retention mail_logs row (<90d) must survive cleanExpiredMailLogs")
	}
}

func TestSpaceAnalysisAndFileUndoRestore(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "sp-u1", "user", 64<<20)
	cookieB := seedUserSession(d, "sp-u2", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	upload := func(cookie, parentID, name string, payload []byte, conflict string) M {
		body, ct := multipartBody(t, parentID, name, payload)
		q := ""
		if conflict != "" {
			q = "?conflict=" + conflict
		}
		rec := callDrive("POST", "/api/v1/files"+q, cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	mkdir := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	// 1. Space analysis: categories (mutually exclusive), largestFiles top 20, topVersionedFiles, parent/child ancestorListed, reserved isolation.
	parentDir := mkdir(cookieA, "", "Work")
	childDir := mkdir(cookieA, parentDir, "Nested")
	_ = upload(cookieA, "", "photo.png", bytes.Repeat([]byte("i"), 1200), "")
	doc1 := upload(cookieA, parentDir, "report.pdf", bytes.Repeat([]byte("d"), 800), "")
	// Overwrite report.pdf so historical version bytes (800) + active bytes (1500) coexist.
	_ = upload(cookieA, parentDir, "report.pdf", bytes.Repeat([]byte("D"), 1500), "overwrite")
	_ = upload(cookieA, childDir, "movie.mp4", bytes.Repeat([]byte("v"), 2400), "")
	_ = upload(cookieA, childDir, "blob.bin", bytes.Repeat([]byte("o"), 500), "")
	trashedFile := upload(cookieA, "", "old.zip", bytes.Repeat([]byte("z"), 900), "")
	if r := callDrive("DELETE", "/api/v1/files/"+trashedFile.s("id"), cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("trash old.zip: %d", r.Code)
	}
	// Seed an active upload reservation (4096 B) to verify reserved deducts from available without inflating used/categories.
	d.rows("insert into uploads(id,uid,owner,parent,name,pool,size,pos,conflict,expires) values('up-sp-1','sp-u1','sp-u1','','pending.bin','default',4096,0,'',now()+interval '1 hour')")

	spRec := callDrive("GET", "/api/v1/space", cookieA, nil, nil)
	if spRec.Code != 200 {
		t.Fatalf("GET /space expected 200, got %d %s", spRec.Code, spRec.Body.String())
	}
	sp := decodeJSON(t, spRec)
	wantActive := float64(1200 + 1500 + 2400 + 500)
	wantVersions := float64(800)
	wantTrash := float64(900)
	wantUsed := wantActive + wantVersions + wantTrash
	if sp["active"] != wantActive || sp["versions"] != wantVersions || sp["trash"] != wantTrash || sp["used"] != wantUsed || sp["reserved"] != float64(4096) {
		t.Fatalf("space breakdown mismatch: active=%v versions=%v trash=%v used=%v reserved=%v", sp["active"], sp["versions"], sp["trash"], sp["used"], sp["reserved"])
	}
	catSum := float64(0)
	for _, raw := range sp["categories"].([]any) {
		catSum += M(raw.(map[string]any))["size"].(float64)
	}
	if catSum != wantActive {
		t.Fatalf("categories must sum strictly to active (%v) without double-counting, got %v (%v)", wantActive, catSum, sp["categories"])
	}
	folders := sp["folders"].([]any)
	if len(folders) != 2 {
		t.Fatalf("expected 2 ranked folders (Work & Work/Nested), got %v", folders)
	}
	workFolder, nestedFolder := M(folders[0].(map[string]any)), M(folders[1].(map[string]any))
	if workFolder.s("path") != "Work" || workFolder.b("ancestorListed") || nestedFolder.s("path") != "Work/Nested" || !nestedFolder.b("ancestorListed") {
		t.Fatalf("folder parent/child ancestorListed mismatch: %v", folders)
	}
	largest := sp["largestFiles"].([]any)
	if len(largest) != 4 || M(largest[0].(map[string]any)).s("path") != "Work/Nested/movie.mp4" || M(largest[0].(map[string]any))["size"] != float64(2400) {
		t.Fatalf("largestFiles top order/path mismatch: %v", largest)
	}
	topVer := sp["topVersionedFiles"].([]any)
	if len(topVer) != 1 || M(topVer[0].(map[string]any)).s("id") != doc1.s("id") || M(topVer[0].(map[string]any))["versionsBytes"] != float64(800) {
		t.Fatalf("topVersionedFiles mismatch: %v", topVer)
	}

	// 2. Rename + undo + concurrent modification protection (409 modified, never overwrites).
	renTarget := upload(cookieA, "", "alpha.txt", []byte("a"), "")
	ren1Rec := callDrive("PATCH", "/api/v1/files/"+renTarget.s("id"), cookieA, strings.NewReader(fmt.Sprintf(`{"name":"beta.txt","expectedName":"alpha.txt","expectedParentId":"","expectedUpdatedAt":%q,"expectedVersionId":%q}`, renTarget.s("updatedAt"), renTarget.s("versionId"))), jsonHdr)
	if ren1Rec.Code != 200 {
		t.Fatalf("rename alpha->beta failed: %d %s", ren1Rec.Code, ren1Rec.Body.String())
	}
	ren1 := decodeJSON(t, ren1Rec)
	undoRenOK := callDrive("PATCH", "/api/v1/files/"+renTarget.s("id"), cookieA, strings.NewReader(fmt.Sprintf(`{"name":"alpha.txt","expectedName":"beta.txt","expectedParentId":"","expectedUpdatedAt":%q,"expectedVersionId":%q}`, ren1.s("updatedAt"), ren1.s("versionId"))), jsonHdr)
	if undoRenOK.Code != 200 || decodeJSON(t, undoRenOK).s("name") != "alpha.txt" {
		t.Fatalf("undo rename failed: %d %s", undoRenOK.Code, undoRenOK.Body.String())
	}
	ren2 := decodeJSON(t, callDrive("PATCH", "/api/v1/files/"+renTarget.s("id"), cookieA, strings.NewReader(`{"name":"gamma.txt"}`), jsonHdr))
	// Concurrent rename to delta.txt invalidates stale undo guard.
	if r := callDrive("PATCH", "/api/v1/files/"+renTarget.s("id"), cookieA, strings.NewReader(`{"name":"delta.txt"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("concurrent rename failed: %d", r.Code)
	}
	staleUndoRen := callDrive("PATCH", "/api/v1/files/"+renTarget.s("id"), cookieA, strings.NewReader(fmt.Sprintf(`{"name":"alpha.txt","expectedName":"gamma.txt","expectedParentId":"","expectedUpdatedAt":%q,"expectedVersionId":%q}`, ren2.s("updatedAt"), ren2.s("versionId"))), jsonHdr)
	if staleUndoRen.Code != 409 || decodeJSON(t, staleUndoRen).s("code") != "modified" {
		t.Fatalf("stale rename undo expected 409 modified, got %d %s", staleUndoRen.Code, staleUndoRen.Body.String())
	}
	if cur := decodeJSON(t, callDrive("GET", "/api/v1/files/"+renTarget.s("id"), cookieA, nil, nil)); cur.s("name") != "delta.txt" {
		t.Fatalf("stale rename undo must not overwrite concurrent name, got %q", cur.s("name"))
	}

	// 3. Batch move (partial) + succeeded-only undo + deleted original folder + shared folder scope boundary.
	srcDir := mkdir(cookieA, "", "SrcMove")
	dstDir := mkdir(cookieA, "", "DstMove")
	mv1 := upload(cookieA, srcDir, "m1.txt", []byte("1"), "")
	mv2 := upload(cookieA, "", "m2.txt", []byte("2"), "")
	mvBatchRec := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"move","partial":true,"items":[{"id":%q,"parentId":%q,"expectedParentId":%q,"expectedName":"m1.txt"},{"id":%q,"parentId":%q,"expectedParentId":"","expectedName":"m2.txt"},{"id":"missing-id","parentId":%q}]}`, mv1.s("id"), dstDir, srcDir, mv2.s("id"), dstDir, dstDir)), jsonHdr)
	if mvBatchRec.Code != 200 {
		t.Fatalf("partial batch move failed: %d %s", mvBatchRec.Code, mvBatchRec.Body.String())
	}
	mvBatch := decodeJSON(t, mvBatchRec)
	mvResults := mvBatch["results"].([]any)
	if len(mvBatch["succeeded"].([]any)) != 2 || len(mvBatch["failed"].([]any)) != 1 || len(mvResults) != 2 {
		t.Fatalf("partial move expected 2 succeeded, 1 failed, 2 results; got %v", mvBatch)
	}
	// Delete srcDir so undoing mv1 back to srcDir must fail (404), while mv2 undoes cleanly back to root.
	if r := callDrive("DELETE", "/api/v1/files/"+srcDir, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("trash srcDir: %d", r.Code)
	}
	r1, r2 := M(mvResults[0].(map[string]any)), M(mvResults[1].(map[string]any))
	undoMvRec := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"move","partial":true,"items":[{"id":%q,"parentId":%q,"expectedParentId":%q,"expectedName":%q,"expectedUpdatedAt":%q,"expectedVersionId":%q},{"id":%q,"parentId":%q,"expectedParentId":%q,"expectedName":%q,"expectedUpdatedAt":%q,"expectedVersionId":%q}]}`,
		r1.s("id"), r1.s("oldParentId"), r1.s("parentId"), r1.s("name"), r1.s("updatedAt"), r1.s("versionId"),
		r2.s("id"), r2.s("oldParentId"), r2.s("parentId"), r2.s("name"), r2.s("updatedAt"), r2.s("versionId"))), jsonHdr)
	undoMv := decodeJSON(t, undoMvRec)
	if len(undoMv["succeeded"].([]any)) != 1 || len(undoMv["failed"].([]any)) != 1 {
		t.Fatalf("undo move with missing original parent expected 1 succeeded (m2) and 1 failed (m1), got %v", undoMv)
	}
	// Shared writable scope: user B cannot move/undo shared file out to personal root "".
	shRoot := mkdir(cookieA, "", "TeamShare")
	shSub := mkdir(cookieA, shRoot, "SubA")
	shFile := upload(cookieA, shRoot, "shared.txt", []byte("s"), "")
	d.rows("insert into shares(id,file,uid,permission) values('sh-sp-undo',$1,'sp-u2','write')", shRoot)
	shMvOK := callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(fmt.Sprintf(`{"action":"move","partial":true,"items":[{"id":%q,"parentId":%q,"expectedParentId":%q}]}`, shFile.s("id"), shSub, shRoot)), jsonHdr)
	if shMvOK.Code != 200 || len(decodeJSON(t, shMvOK)["succeeded"].([]any)) != 1 {
		t.Fatalf("sharee in-scope move expected success, got %d %s", shMvOK.Code, shMvOK.Body.String())
	}
	shEscape := callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(fmt.Sprintf(`{"action":"move","partial":true,"items":[{"id":%q,"parentId":""}]}`, shFile.s("id"))), jsonHdr)
	if shEscape.Code != 200 || len(decodeJSON(t, shEscape)["failed"].([]any)) != 1 || M(decodeJSON(t, shEscape)["failed"].([]any)[0].(map[string]any))["status"] != float64(403) {
		t.Fatalf("sharee move to personal root must fail 403, got %s", shEscape.Body.String())
	}

	// 4. Trash restore auto-rename (FILE-05), missing-parent fallback vs strict undo delete, and revoked links stay revoked.
	dupOrig := upload(cookieA, parentDir, "dup.txt", []byte("original"), "")
	dupLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, dupOrig.s("id"))), jsonHdr))
	delRes := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"delete","partial":true,"ids":[%q]}`, dupOrig.s("id"))), jsonHdr))
	delMeta := M(delRes["results"].([]any)[0].(map[string]any))
	_ = upload(cookieA, parentDir, "dup.txt", []byte("replacement"), "")
	// Strict undo delete hits 409 conflict without auto-renaming or overwriting.
	strictUndoDel := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"restore","partial":true,"undo":true,"items":[{"id":%q,"expectedParentId":%q,"expectedName":"dup.txt","expectedDeletedAt":%q}]}`, dupOrig.s("id"), parentDir, delMeta.s("deletedAt"))), jsonHdr))
	if len(strictUndoDel["failed"].([]any)) != 1 || M(strictUndoDel["failed"].([]any)[0].(map[string]any)).s("code") != "conflict" {
		t.Fatalf("strict undo delete on name conflict expected 409 conflict, got %v", strictUndoDel)
	}
	// Trash restore rejects overwrite mode (400).
	if r := callDrive("POST", "/api/v1/files/"+dupOrig.s("id")+"/restore", cookieA, strings.NewReader(`{"conflict":"overwrite"}`), jsonHdr); r.Code != 400 {
		t.Fatalf("restore conflict=overwrite expected 400, got %d", r.Code)
	}
	// Trash restore with conflict=rename auto-renames to dup (1).txt while keeping replacement intact and link revoked (410).
	trRest := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(fmt.Sprintf(`{"action":"restore","partial":true,"conflict":"rename","ids":[%q]}`, dupOrig.s("id"))), jsonHdr))
	trItems := trRest["results"].([]any)
	if len(trItems) != 1 || M(trItems[0].(map[string]any)).s("name") != "dup (1).txt" || M(trItems[0].(map[string]any)).s("renamedFrom") != "dup.txt" {
		t.Fatalf("trash restore conflict=rename expected dup (1).txt with renamedFrom, got %v", trRest)
	}
	if pub := callDrive("GET", "/api/v1/public/"+dupLink.s("token"), "", nil, nil); pub.Code != 410 {
		t.Fatalf("revoked link must stay 410 after trash restore, got %d", pub.Code)
	}
	// Missing parent: strict undo delete fails 409 parent_missing; trash restore falls back to shared root for shared file.
	shTrashed := upload(cookieB, shSub, "child.txt", []byte("c"), "")
	delChild := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(fmt.Sprintf(`{"action":"delete","partial":true,"ids":[%q]}`, shTrashed.s("id"))), jsonHdr))
	delChildMeta := M(delChild["results"].([]any)[0].(map[string]any))
	if r := callDrive("DELETE", "/api/v1/files/"+shSub, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("owner delete shSub: %d", r.Code)
	}
	undoMissingPar := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(fmt.Sprintf(`{"action":"restore","partial":true,"undo":true,"items":[{"id":%q,"expectedParentId":%q,"expectedName":"child.txt","expectedDeletedAt":%q}]}`, shTrashed.s("id"), shSub, delChildMeta.s("deletedAt"))), jsonHdr))
	if len(undoMissingPar["failed"].([]any)) != 1 || M(undoMissingPar["failed"].([]any)[0].(map[string]any)).s("code") != "parent_missing" {
		t.Fatalf("strict undo delete with trashed original parent expected 409 parent_missing, got %v", undoMissingPar)
	}
	fbRest := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(fmt.Sprintf(`{"action":"restore","partial":true,"conflict":"rename","ids":[%q]}`, shTrashed.s("id"))), jsonHdr))
	fbItems := fbRest["results"].([]any)
	if len(fbItems) != 1 || M(fbItems[0].(map[string]any)).s("parentId") != shRoot || !M(fbItems[0].(map[string]any)).b("restoredToFallback") {
		t.Fatalf("shared file restore with missing subfolder must fall back to shareRootId (%s), got %v", shRoot, fbRest)
	}
}

func TestU3PreviewCategoriesThumbnailsAndPublicZip(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "u3-user", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(parent, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parent, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(parent, name string, data []byte) M {
		b, ct := multipartBody(t, parent, name, data)
		rec := callDrive("POST", "/api/v1/files", cookieA, b, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	makeTinyPNG := func(w, h int) []byte {
		im := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				im.SetRGBA(x, y, color.RGBA{R: 0x33, G: 0x99, B: 0xcc, A: 0xff})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, im); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	makeBMP24 := func(w, h int, fakeW, fakeH int32) []byte {
		stride := ((w*24 + 31) / 32) * 4
		pixelBytes := stride * h
		fileSize := 54 + pixelBytes
		buf := make([]byte, fileSize)
		buf[0], buf[1] = 'B', 'M'
		binary.LittleEndian.PutUint32(buf[2:6], uint32(fileSize))
		binary.LittleEndian.PutUint32(buf[10:14], 54)
		binary.LittleEndian.PutUint32(buf[14:18], 40)
		hdrW, hdrH := int32(w), int32(h)
		if fakeW != 0 {
			hdrW, hdrH = fakeW, fakeH
		}
		binary.LittleEndian.PutUint32(buf[18:22], uint32(hdrW))
		binary.LittleEndian.PutUint32(buf[22:26], uint32(hdrH))
		binary.LittleEndian.PutUint16(buf[26:28], 1)
		binary.LittleEndian.PutUint16(buf[28:30], 24)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				off := 54 + y*stride + x*3
				buf[off], buf[off+1], buf[off+2] = 0x20, 0x80, 0xe0
			}
		}
		return buf
	}
	makeWebPHeader := func(w, h int) []byte {
		buf := make([]byte, 30)
		copy(buf[0:4], "RIFF")
		binary.LittleEndian.PutUint32(buf[4:8], 22)
		copy(buf[8:12], "WEBP")
		copy(buf[12:16], "VP8X")
		binary.LittleEndian.PutUint32(buf[16:20], 10)
		wm1, hm1 := uint32(w-1), uint32(h-1)
		buf[24], buf[25], buf[26] = byte(wm1), byte(wm1>>8), byte(wm1>>16)
		buf[27], buf[28], buf[29] = byte(hm1), byte(hm1>>8), byte(hm1>>16)
		return buf
	}
	makeBox := func(typ string, payload []byte) []byte {
		out := make([]byte, 8+len(payload))
		binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
		copy(out[4:8], typ)
		copy(out[8:], payload)
		return out
	}
	makeAVIF := func(brand string, w, h uint32) []byte {
		ftypPayload := append([]byte(brand), 0, 0, 0, 0)
		ftypPayload = append(ftypPayload, []byte("mif1")...)
		ispePayload := make([]byte, 12)
		binary.BigEndian.PutUint32(ispePayload[4:8], w)
		binary.BigEndian.PutUint32(ispePayload[8:12], h)
		ipco := makeBox("ipco", makeBox("ispe", ispePayload))
		iprp := makeBox("iprp", ipco)
		meta := makeBox("meta", append([]byte{0, 0, 0, 0}, iprp...))
		return append(makeBox("ftyp", ftypPayload), meta...)
	}
	makeTestZip := func() []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		add := func(name, content string) {
			hdr := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)}
			hdr.SetMode(0644)
			w, err := zw.CreateHeader(hdr)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		add("docs/hello.txt", "hello-inside-zip")
		add("readme.md", "# Readme")
		add("../evil.txt", "escape")
		add("/abs.txt", "absolute")
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	// 1. Space analysis category alignment: view=other and view=archives match GET /space categories.
	pngBytes := makeTinyPNG(16, 12)
	pngFile := upload("", "photo.png", pngBytes)
	mp4File := upload("", "clip.mp4", bytes.Repeat([]byte("v"), 500))
	_ = upload("", "song.mp3", bytes.Repeat([]byte("a"), 200))
	_ = upload("", "notes.txt", []byte("hello"))
	_ = upload("", "code.ts", []byte("export const x = 1\n"))
	zipBytes := makeTestZip()
	pubDir := mkdir("", "PubDir")
	pubZip := upload(pubDir, "bundle.zip", zipBytes)
	outsideZip := upload("", "outside.tar", bytes.Repeat([]byte("t"), 128))
	_ = upload("", "firmware.bin", bytes.Repeat([]byte("b"), 320))
	_ = upload("", "README", bytes.Repeat([]byte("r"), 90))
	_ = upload("", ".gitignore", bytes.Repeat([]byte("g"), 40))

	sp := decodeJSON(t, callDrive("GET", "/api/v1/space", cookieA, nil, nil))
	catCounts := map[string]float64{}
	for _, raw := range sp["categories"].([]any) {
		cm := M(raw.(map[string]any))
		catCounts[cm.s("category")] = cm["count"].(float64)
	}
	if catCounts["other"] != float64(3) || catCounts["archives"] != float64(2) {
		t.Fatalf("unexpected space categories counts: %v", catCounts)
	}
	otherRes := decodeJSON(t, callDrive("GET", "/api/v1/files?view=other", cookieA, nil, nil))
	otherItems := otherRes["items"].([]any)
	if len(otherItems) != 3 {
		t.Fatalf("view=other expected 3 items, got %d: %v", len(otherItems), otherItems)
	}
	otherNames := map[string]bool{}
	for _, raw := range otherItems {
		otherNames[M(raw.(map[string]any)).s("name")] = true
	}
	for _, want := range []string{"firmware.bin", "README", ".gitignore"} {
		if !otherNames[want] {
			t.Fatalf("view=other missing %q, got %v", want, otherNames)
		}
	}
	archRes := decodeJSON(t, callDrive("GET", "/api/v1/files?view=archives", cookieA, nil, nil))
	if len(archRes["items"].([]any)) != 2 {
		t.Fatalf("view=archives expected 2 items, got %v", archRes["items"])
	}

	// 2. Thumbnails: PNG stdlib, BMP pure-Go direct, WebP/AVIF pre-decode dimension bounds & constrained ffmpeg path, SVG rejection.
	origThumbFFmpeg := thumbFFmpeg
	defer func() { thumbFFmpeg = origThumbFFmpeg }()
	ffmpegCalls := 0
	var lastFmt, lastPath string
	thumbFFmpeg = func(ctx context.Context, format string, raw []byte, filePath string) ([]byte, error) {
		ffmpegCalls++
		lastFmt = format
		lastPath = filePath
		return pngBytes, nil
	}

	// PNG thumbnail -> 200 image/jpeg without ffmpeg.
	pngThumb := callDrive("GET", "/api/v1/files/"+pngFile.s("id")+"/thumbnail", cookieA, nil, nil)
	if pngThumb.Code != 200 || pngThumb.Header().Get("Content-Type") != "image/jpeg" || ffmpegCalls != 0 {
		t.Fatalf("PNG thumbnail failed: code=%d ct=%q ffmpegCalls=%d", pngThumb.Code, pngThumb.Header().Get("Content-Type"), ffmpegCalls)
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(pngThumb.Body.Bytes())); err != nil {
		t.Fatalf("PNG thumbnail invalid JPEG: %v", err)
	}

	// Valid 24-bit BI_RGB BMP -> pure-Go direct thumbnail without invoking ffmpeg.
	bmpFile := upload("", "sample.bmp", makeBMP24(24, 16, 0, 0))
	bmpThumb := callDrive("GET", "/api/v1/files/"+bmpFile.s("id")+"/thumbnail", cookieA, nil, nil)
	if bmpThumb.Code != 200 || bmpThumb.Header().Get("Content-Type") != "image/jpeg" || ffmpegCalls != 0 {
		t.Fatalf("BMP direct thumbnail failed: code=%d ct=%q ffmpegCalls=%d body=%s", bmpThumb.Code, bmpThumb.Header().Get("Content-Type"), ffmpegCalls, bmpThumb.Body.String())
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(bmpThumb.Body.Bytes())); err != nil || cfg.Width != 24 || cfg.Height != 16 {
		t.Fatalf("BMP thumbnail decode mismatch: cfg=%+v err=%v", cfg, err)
	}

	// Oversized declared dimensions (>8000x8000) in BMP, WebP, AVIF must fail 400 BEFORE ffmpeg.
	bigBMP := upload("", "huge.bmp", makeBMP24(4, 4, 10000, 10000))
	bigWebP := upload("", "huge.webp", makeWebPHeader(10000, 10000))
	bigAVIF := upload("", "huge.avif", makeAVIF("avif", 10000, 10000))
	fakeAVIF := upload("", "fake.avif", makeAVIF("isom", 64, 48))
	svgFile := upload("", "vector.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	for _, tc := range []struct {
		name string
		id   string
		code int
	}{
		{"huge.bmp", bigBMP.s("id"), 400},
		{"huge.webp", bigWebP.s("id"), 400},
		{"huge.avif", bigAVIF.s("id"), 400},
		{"fake.avif", fakeAVIF.s("id"), 415},
		{"vector.svg", svgFile.s("id"), 415},
	} {
		rec := callDrive("GET", "/api/v1/files/"+tc.id+"/thumbnail", cookieA, nil, nil)
		if rec.Code != tc.code {
			t.Fatalf("thumbnail %s expected %d, got %d %s", tc.name, tc.code, rec.Code, rec.Body.String())
		}
	}
	if ffmpegCalls != 0 {
		t.Fatalf("oversized/unsupported thumbnails must not invoke ffmpeg, got %d calls", ffmpegCalls)
	}

	// Valid WebP & AVIF use constrained ffmpeg path and return valid JPEG.
	okWebP := upload("", "ok.webp", makeWebPHeader(64, 48))
	webpThumb := callDrive("GET", "/api/v1/files/"+okWebP.s("id")+"/thumbnail", cookieA, nil, nil)
	if webpThumb.Code != 200 || lastFmt != "webp" || lastPath != "" {
		t.Fatalf("WebP thumbnail failed: code=%d fmt=%q path=%q body=%s", webpThumb.Code, lastFmt, lastPath, webpThumb.Body.String())
	}
	okAVIF := upload("", "ok.avif", makeAVIF("avif", 64, 48))
	avifThumb := callDrive("GET", "/api/v1/files/"+okAVIF.s("id")+"/thumbnail", cookieA, nil, nil)
	if avifThumb.Code != 200 || lastFmt != "avif" || lastPath == "" {
		t.Fatalf("AVIF thumbnail failed: code=%d fmt=%q path=%q body=%s", avifThumb.Code, lastFmt, lastPath, avifThumb.Body.String())
	}
	// Missing ffmpeg -> 503 thumbnail_unavailable; decode error -> 415 unsupported.
	thumbFFmpeg = func(ctx context.Context, format string, raw []byte, filePath string) ([]byte, error) {
		return nil, errThumbFFmpegMissing
	}
	if rec := callDrive("GET", "/api/v1/files/"+okWebP.s("id")+"/thumbnail", cookieA, nil, nil); rec.Code != 503 || decodeJSON(t, rec).s("code") != "thumbnail_unavailable" {
		t.Fatalf("missing ffmpeg thumbnail expected 503 thumbnail_unavailable, got %d %s", rec.Code, rec.Body.String())
	}
	thumbFFmpeg = func(ctx context.Context, format string, raw []byte, filePath string) ([]byte, error) {
		return nil, errors.New("decode failed")
	}
	if rec := callDrive("GET", "/api/v1/files/"+okAVIF.s("id")+"/thumbnail", cookieA, nil, nil); rec.Code != 415 {
		t.Fatalf("failed ffmpeg thumbnail expected 415, got %d %s", rec.Code, rec.Body.String())
	}

	// 3. Non-native HLS playback mode validation, cached derivative fast path, and HEAD auth recheck.
	if badMode := callDrive("GET", "/api/v1/files/"+mp4File.s("id")+"/preview?mode=bogus", cookieA, nil, nil); badMode.Code != 400 {
		t.Fatalf("invalid playback mode expected 400, got %d %s", badMode.Code, badMode.Body.String())
	}
	mp4Row := d.one("select hash from tree where id=$1", mp4File.s("id"))
	mediaCfg := d.settings("media")
	remuxHash := digest(mp4Row.s("hash") + "remux" + mediaCfg.s("height") + ".mp4")
	must(os.MkdirAll(derivatives(), 0700))
	must(os.WriteFile(filepath.Join(derivatives(), remuxHash+".mp4"), []byte("synthetic-mp4-remux-data"), 0600))
	// Cached remux serves GET and HEAD without running ffprobe.
	remuxGet := callDrive("GET", "/api/v1/files/"+mp4File.s("id")+"/preview?mode=remux", cookieA, nil, nil)
	if remuxGet.Code != 200 || remuxGet.Header().Get("Content-Type") != "video/mp4" || remuxGet.Body.String() != "synthetic-mp4-remux-data" {
		t.Fatalf("cached remux GET failed: code=%d ct=%q body=%q", remuxGet.Code, remuxGet.Header().Get("Content-Type"), remuxGet.Body.String())
	}
	mp4Link := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"maxDownloads":1}`, mp4File.s("id"))), jsonHdr))
	mp4Tok, mp4LinkID := mp4Link.s("token"), mp4Link.s("id")
	if r := callDrive("GET", "/api/v1/public/"+mp4Tok, "", nil, nil); r.Code != 200 {
		t.Fatalf("open mp4 share expected 200, got %d", r.Code)
	}
	visitsBefore := d.one("select count(*) n from visits where link=$1", mp4LinkID).n("n")
	headOK := callDrive("HEAD", "/api/v1/public/"+mp4Tok+"/preview?mode=remux", "", nil, nil)
	if headOK.Code != 200 {
		t.Fatalf("HEAD public remux expected 200, got %d", headOK.Code)
	}
	if d.one("select downloads from links where id=$1", mp4LinkID).n("downloads") != 1 || d.one("select count(*) n from visits where link=$1", mp4LinkID).n("n") != visitsBefore {
		t.Fatalf("HEAD auth recheck must not increment downloads or visits")
	}
	if r := callDrive("DELETE", "/api/v1/links/"+mp4LinkID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("revoke mp4 link expected 204, got %d", r.Code)
	}
	if headRevoked := callDrive("HEAD", "/api/v1/public/"+mp4Tok+"/preview?mode=remux", "", nil, nil); headRevoked.Code != 410 {
		t.Fatalf("HEAD auth recheck after revoke expected 410, got %d", headRevoked.Code)
	}

	// 4. Public share ZIP directory-only preview (DOC-06 / DOC-07.2 / DOC-09 / LNK-05 / LNK-10).
	poLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"previewOnly":true}`, pubDir)), jsonHdr))
	poTok, poID := poLink.s("token"), poLink.s("id")
	poArch := callDrive("GET", "/api/v1/public/"+poTok+"/archive?fileId="+pubZip.s("id"), "", nil, nil)
	if poArch.Code != 200 {
		t.Fatalf("previewOnly public ZIP archive list expected 200, got %d %s", poArch.Code, poArch.Body.String())
	}
	poItems := decodeJSON(t, poArch)["items"].([]any)
	if len(poItems) != 2 {
		t.Fatalf("public ZIP archive expected 2 safe entries (blocking ../ and /abs), got %v", poItems)
	}
	entryNames := map[string]bool{}
	for _, raw := range poItems {
		em := M(raw.(map[string]any))
		entryNames[em.s("name")] = true
		if em.s("modifiedAt") == "" {
			t.Fatalf("expected modifiedAt on archive entry: %v", em)
		}
	}
	if !entryNames["docs/hello.txt"] || !entryNames["readme.md"] || entryNames["../evil.txt"] || entryNames["/abs.txt"] {
		t.Fatalf("unexpected public ZIP entries: %v", entryNames)
	}
	if d.one("select count(*) n from visits where link=$1 and action='preview'", poID).n("n") != 1 {
		t.Fatalf("public ZIP archive preview must record action='preview' visit")
	}
	// previewOnly blocks full download and single-entry extraction; out-of-subtree fileId returns 404.
	if r := callDrive("GET", "/api/v1/public/"+poTok+"/download?fileId="+pubZip.s("id"), "", nil, nil); r.Code != 403 {
		t.Fatalf("previewOnly download expected 403, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/public/"+poTok+"/download?fileId="+pubZip.s("id")+"&entry=readme.md", "", nil, nil); r.Code != 403 {
		t.Fatalf("previewOnly entry download expected 403, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/public/"+poTok+"/archive?fileId="+pubZip.s("id")+"&entry=readme.md", "", nil, nil); r.Code != 403 {
		t.Fatalf("public archive with entry param expected 403, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/public/"+poTok+"/archive?fileId="+outsideZip.s("id"), "", nil, nil); r.Code != 404 {
		t.Fatalf("public archive outside shared folder expected 404, got %d", r.Code)
	}

	// Password-protected regular share with maxDownloads=1: password, single-entry block, cap, revoke, expiry.
	pwZipLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"password":"secret99","maxDownloads":1}`, pubZip.s("id"))), jsonHdr))
	pwTok, pwID := pwZipLink.s("token"), pwZipLink.s("id")
	if locked := callDrive("GET", "/api/v1/public/"+pwTok+"/archive", "", nil, nil); locked.Code != 403 || decodeJSON(t, locked).s("code") != "password_required" {
		t.Fatalf("locked public ZIP archive expected 403 password_required, got %d %s", locked.Code, locked.Body.String())
	}
	unlk := callDrive("POST", "/api/v1/public/"+pwTok+"/unlock", "", strings.NewReader(`{"password":"secret99"}`), jsonHdr)
	if unlk.Code != 204 {
		t.Fatalf("unlock zip link expected 204, got %d %s", unlk.Code, unlk.Body.String())
	}
	var linkCookie string
	for _, ck := range unlk.Result().Cookies() {
		if ck.Name == "link" {
			linkCookie = ck.Name + "=" + ck.Value
		}
	}
	if linkCookie == "" {
		t.Fatal("missing link unlock cookie")
	}
	// Visitor 1 opens share page (consumes 1/1), receives visitor cookie, then previews ZIP directory without double-counting.
	view1 := callDrive("GET", "/api/v1/public/"+pwTok, "", nil, map[string]string{"Cookie": linkCookie})
	if view1.Code != 200 {
		t.Fatalf("visitor 1 open expected 200, got %d %s", view1.Code, view1.Body.String())
	}
	var visitorCookie string
	for _, ck := range view1.Result().Cookies() {
		if ck.Name == "visitor" {
			visitorCookie = ck.Name + "=" + ck.Value
		}
	}
	if visitorCookie == "" {
		t.Fatal("missing visitor cookie")
	}
	archSameVisitor := callDrive("GET", "/api/v1/public/"+pwTok+"/archive", "", nil, map[string]string{"Cookie": linkCookie + "; " + visitorCookie})
	if archSameVisitor.Code != 200 {
		t.Fatalf("same visitor ZIP archive after opening cap=1 link expected 200, got %d %s", archSameVisitor.Code, archSameVisitor.Body.String())
	}
	if d.one("select downloads from links where id=$1", pwID).n("downloads") != 1 {
		t.Fatalf("same visitor ZIP archive must not double-count downloads")
	}
	// Even on non-previewOnly public share, single-entry extraction stays forbidden (403).
	if entryPublic := callDrive("GET", "/api/v1/public/"+pwTok+"/download?entry=readme.md", "", nil, map[string]string{"Cookie": linkCookie + "; " + visitorCookie}); entryPublic.Code != 403 {
		t.Fatalf("non-previewOnly public single-entry download must stay 403, got %d", entryPublic.Code)
	}
	// Visitor 2 (no visitor cookie) calling /archive directly must hit 410 limit.
	if archOtherVisitor := callDrive("GET", "/api/v1/public/"+pwTok+"/archive", "", nil, map[string]string{"Cookie": linkCookie}); archOtherVisitor.Code != 410 || decodeJSON(t, archOtherVisitor).s("code") != "limit" {
		t.Fatalf("second visitor on exhausted cap=1 ZIP archive expected 410 limit, got %d %s", archOtherVisitor.Code, archOtherVisitor.Body.String())
	}
	// Revoked & expired links reject /archive with 410 gone.
	if r := callDrive("DELETE", "/api/v1/links/"+pwID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("revoke pwZipLink: %d", r.Code)
	}
	if revArch := callDrive("GET", "/api/v1/public/"+pwTok+"/archive", "", nil, map[string]string{"Cookie": linkCookie + "; " + visitorCookie}); revArch.Code != 410 {
		t.Fatalf("revoked public ZIP archive expected 410, got %d", revArch.Code)
	}
	expLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, pubZip.s("id"))), jsonHdr))
	d.rows("update links set expires=now()-interval '1 minute' where id=$1", expLink.s("id"))
	if expArch := callDrive("GET", "/api/v1/public/"+expLink.s("token")+"/archive", "", nil, nil); expArch.Code != 410 {
		t.Fatalf("expired public ZIP archive expected 410, got %d", expArch.Code)
	}
}

func TestOfficePreviewRuntimeStatusAndFallback(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "off-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "off-admin", "admin", 64<<20)
	cookieUser := seedUserSession(d, "off-user", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	origProbe := probeOfficeEnv
	origRun := runOfficeCommand
	defer func() {
		probeOfficeEnv = origProbe
		runOfficeCommand = origRun
	}()

	// 1. Distinguish admin toggle (default office=true) vs runtime status across all env states.
	probeOfficeEnv = func() officeEnvProbe {
		return officeEnvProbe{goos: "linux", euid: 999, sofficeExists: false, bwrapPath: false, prlimitPath: true, usernsState: "unverified"}
	}
	medAdmin := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", cookieAdmin, nil, nil))
	stMissing := M(medAdmin["officeStatus"].(map[string]any))
	if !stMissing.b("settingEnabled") || stMissing.s("runtimeStatus") != "unavailable" || stMissing.s("reason") != "missing_tools" || stMissing.b("verified") || stMissing.b("binariesPresent") {
		t.Fatalf("missing tools officeStatus mismatch: %v", stMissing)
	}
	if M(medAdmin["values"].(map[string]any))["officeMaxBytes"] != float64(defaultOfficeMaxBytes) {
		t.Fatalf("expected default officeMaxBytes=100MiB, got %v", medAdmin["values"])
	}

	probeOfficeEnv = func() officeEnvProbe {
		return officeEnvProbe{goos: "linux", euid: 0, sofficeExists: true, bwrapPath: true, prlimitPath: true, usernsState: "unverified"}
	}
	stRoot := M(decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", cookieSuper, nil, nil))["officeStatus"].(map[string]any))
	if stRoot.s("runtimeStatus") != "unavailable" || stRoot.s("reason") != "running_as_root" || stRoot.b("nonRoot") || stRoot.b("verified") {
		t.Fatalf("root officeStatus mismatch: %v", stRoot)
	}

	probeOfficeEnv = func() officeEnvProbe {
		return officeEnvProbe{goos: "linux", euid: 999, sofficeExists: true, bwrapPath: true, prlimitPath: true, usernsState: "disabled"}
	}
	stUserns := M(decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", cookieSuper, nil, nil))["officeStatus"].(map[string]any))
	if stUserns.s("runtimeStatus") != "unavailable" || stUserns.s("reason") != "isolation_unavailable" || stUserns.b("verified") {
		t.Fatalf("disabled userns officeStatus mismatch: %v", stUserns)
	}

	// Binary presence alone must NEVER report verified or available: stays runtimeStatus=unverified, verified=false.
	probeOfficeEnv = func() officeEnvProbe {
		return officeEnvProbe{goos: "linux", euid: 999, sofficeExists: true, bwrapPath: true, prlimitPath: true, usernsState: "restricted_by_apparmor"}
	}
	stPresent := M(decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", cookieSuper, nil, nil))["officeStatus"].(map[string]any))
	if stPresent.s("runtimeStatus") != "unverified" || !stPresent.b("binariesPresent") || stPresent.b("verified") || stPresent.s("usernsCheck") != "restricted_by_apparmor" {
		t.Fatalf("binaries-present officeStatus must remain unverified (verified=false): %v", stPresent)
	}
	hwView := decodeJSON(t, callDrive("GET", "/api/v1/admin/hardware", cookieAdmin, nil, nil))
	if M(hwView["officeStatus"].(map[string]any)).s("runtimeStatus") != "unverified" {
		t.Fatalf("/admin/hardware officeStatus mismatch: %v", hwView["officeStatus"])
	}

	// 2. A7 media policy validation for officeMaxBytes (1 MiB..256 MiB) and ordinary admin read-only guard.
	medVer := int64(medAdmin["version"].(float64))
	if r := callDrive("PATCH", "/api/v1/admin/settings/media", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"officeMaxBytes":1024}}`, medVer)), jsonHdr); r.Code != 400 {
		t.Fatalf("officeMaxBytes below 1 MiB expected 400, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/media", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"officeMaxBytes":%d}}`, medVer, 300<<20)), jsonHdr); r.Code != 400 {
		t.Fatalf("officeMaxBytes above 256 MiB expected 400, got %d %s", r.Code, r.Body.String())
	}
	set1MiB := callDrive("PATCH", "/api/v1/admin/settings/media", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"officeMaxBytes":%d}}`, medVer, 1<<20)), jsonHdr)
	if set1MiB.Code != 200 {
		t.Fatalf("set officeMaxBytes=1MiB expected 200, got %d %s", set1MiB.Code, set1MiB.Body.String())
	}
	medVer = int64(decodeJSON(t, set1MiB)["version"].(float64))

	// 3. Upload synthetic .docx files and test every Office preview error code + previewOnly download block.
	uploadDoc := func(name string, payload []byte) string {
		b, ct := multipartBody(t, "", name, payload)
		rec := callDrive("POST", "/api/v1/files", cookieUser, b, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	smallDocID := uploadDoc("report.docx", []byte("PK\x03\x04synthetic-docx-body"))
	bigDocID := uploadDoc("oversize.docx", bytes.Repeat([]byte("x"), (1<<20)+64))
	poLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"previewOnly":true}`, smallDocID)), jsonHdr))
	poTok := poLink.s("token")

	cmdCalls := 0
	runOfficeCommand = func(ctx context.Context, args []string) error {
		cmdCalls++
		return errors.New("should not run")
	}

	// Oversized file -> 413 office_too_large (with maxBytes) before running command, zero server internals leaked.
	if rec := callDrive("GET", "/api/v1/files/"+bigDocID+"/preview", cookieUser, nil, nil); rec.Code != 413 || decodeJSON(t, rec).s("code") != "office_too_large" || decodeJSON(t, rec).n("maxBytes") != 1<<20 || cmdCalls != 0 {
		t.Fatalf("oversize office preview expected 413 office_too_large with maxBytes=1MiB without cmd, got %d %s calls=%d", rec.Code, rec.Body.String(), cmdCalls)
	}

	// Missing tools -> 503 office_unavailable; /site & /public expose non-sensitive officePreview state without leaking host paths or internal IDs;
	// previewOnly share stays 503 JSON (no raw bytes) and download stays 403; failed preview rolls back without consuming maxDownloads or visits.
	probeOfficeEnv = func() officeEnvProbe {
		return officeEnvProbe{goos: "linux", euid: 999, sofficeExists: false, bwrapPath: false, prlimitPath: true, usernsState: "unverified"}
	}
	assertNoInternalOfficeLeak := func(label, body string) {
		lower := strings.ToLower(body)
		for _, secret := range []string{"/usr/bin/soffice", "bwrap", "prlimit", "sec10", "adr0006", "unapprovedscope", "userns"} {
			if strings.Contains(lower, secret) {
				t.Fatalf("%s leaked internal token %q: %s", label, secret, body)
			}
		}
	}
	siteUnavailRec := callDrive("GET", "/api/v1/site", "", nil, nil)
	assertNoInternalOfficeLeak("GET /site", siteUnavailRec.Body.String())
	siteOff := M(decodeJSON(t, siteUnavailRec)["officePreview"].(map[string]any))
	if !siteOff.b("enabled") || siteOff.s("state") != "unavailable" || siteOff.n("maxBytes") != 1<<20 {
		t.Fatalf("GET /site officePreview mismatch when tools missing: %v", siteOff)
	}
	capLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"maxDownloads":1}`, smallDocID)), jsonHdr))
	capTok, capLinkID := capLink.s("token"), capLink.s("id")
	if rec := callDrive("GET", "/api/v1/files/"+smallDocID+"/preview", cookieUser, nil, nil); rec.Code != 503 || decodeJSON(t, rec).s("code") != "office_unavailable" {
		t.Fatalf("missing tools preview expected 503 office_unavailable, got %d %s", rec.Code, rec.Body.String())
	} else {
		assertNoInternalOfficeLeak("GET /files/preview unavailable", rec.Body.String())
	}
	if rec := callDrive("GET", "/api/v1/public/"+poTok+"/preview", "", nil, nil); rec.Code != 503 || decodeJSON(t, rec).s("code") != "office_unavailable" || strings.Contains(rec.Body.String(), "synthetic-docx-body") {
		t.Fatalf("previewOnly missing tools expected 503 office_unavailable JSON without raw bytes, got %d %s", rec.Code, rec.Body.String())
	} else {
		assertNoInternalOfficeLeak("GET /public/preview unavailable", rec.Body.String())
	}
	// Direct failed Office preview on cap=1 link must roll back cleanly: downloads=0 and visits=0.
	if rec := callDrive("GET", "/api/v1/public/"+capTok+"/preview", "", nil, nil); rec.Code != 503 || decodeJSON(t, rec).s("code") != "office_unavailable" {
		t.Fatalf("cap=1 missing tools direct preview expected 503 office_unavailable, got %d %s", rec.Code, rec.Body.String())
	}
	if dl := d.one("select downloads from links where id=$1", capLinkID).n("downloads"); dl != 0 {
		t.Fatalf("failed office preview must not consume maxDownloads, got downloads=%d", dl)
	}
	if vc := d.one("select count(*) n from visits where link=$1", capLinkID).n("n"); vc != 0 {
		t.Fatalf("failed office preview must not commit visit row, got visits=%d", vc)
	}
	if rec := callDrive("GET", "/api/v1/public/"+poTok+"/download", "", nil, nil); rec.Code != 403 {
		t.Fatalf("previewOnly download must stay 403 when office preview fails, got %d", rec.Code)
	}

	// Running as root -> 503 office_isolation (never misleading 403, no internal leakage).
	probeOfficeEnv = func() officeEnvProbe {
		return officeEnvProbe{goos: "linux", euid: 0, sofficeExists: true, bwrapPath: true, prlimitPath: true, usernsState: "unverified"}
	}
	if rec := callDrive("GET", "/api/v1/files/"+smallDocID+"/preview", cookieUser, nil, nil); rec.Code != 503 || decodeJSON(t, rec).s("code") != "office_isolation" {
		t.Fatalf("root office preview expected 503 office_isolation, got %d %s", rec.Code, rec.Body.String())
	} else {
		assertNoInternalOfficeLeak("GET /files/preview isolation", rec.Body.String())
	}
	if cmdCalls != 0 {
		t.Fatalf("pre-checks failed but runOfficeCommand was called %d times", cmdCalls)
	}

	// Enable isolated probe and test timeout (504), failure (503), invalid PDF output (503), and valid PDF (200).
	probeOfficeEnv = func() officeEnvProbe {
		return officeEnvProbe{goos: "linux", euid: 999, sofficeExists: true, bwrapPath: true, prlimitPath: true, usernsState: "unverified"}
	}
	runOfficeCommand = func(ctx context.Context, args []string) error {
		cmdCalls++
		return context.DeadlineExceeded
	}
	if rec := callDrive("GET", "/api/v1/files/"+smallDocID+"/preview", cookieUser, nil, nil); rec.Code != 504 || decodeJSON(t, rec).s("code") != "office_timeout" {
		t.Fatalf("timeout office preview expected 504 office_timeout, got %d %s", rec.Code, rec.Body.String())
	}

	runOfficeCommand = func(ctx context.Context, args []string) error {
		cmdCalls++
		return errors.New("bwrap userns denied")
	}
	if rec := callDrive("GET", "/api/v1/files/"+smallDocID+"/preview", cookieUser, nil, nil); rec.Code != 503 || decodeJSON(t, rec).s("code") != "office_conversion_failed" {
		t.Fatalf("failed office preview expected 503 office_conversion_failed, got %d %s", rec.Code, rec.Body.String())
	} else {
		assertNoInternalOfficeLeak("GET /files/preview conversion_failed", rec.Body.String())
	}

	findBindOut := func(args []string) string {
		for i := 0; i+2 < len(args); i++ {
			if args[i] == "--bind" && args[i+2] == "/out" {
				return args[i+1]
			}
		}
		t.Fatalf("missing --bind <out> /out in office args: %v", args)
		return ""
	}
	runOfficeCommand = func(ctx context.Context, args []string) error {
		cmdCalls++
		return os.WriteFile(filepath.Join(findBindOut(args), "source.pdf"), []byte("not-a-pdf"), 0600)
	}
	if rec := callDrive("GET", "/api/v1/files/"+smallDocID+"/preview", cookieUser, nil, nil); rec.Code != 503 || decodeJSON(t, rec).s("code") != "office_invalid_output" {
		t.Fatalf("invalid PDF output expected 503 office_invalid_output, got %d %s", rec.Code, rec.Body.String())
	}

	runOfficeCommand = func(ctx context.Context, args []string) error {
		cmdCalls++
		joined := strings.Join(args, " ")
		for _, mustHave := range []string{"--as=1073741824", "--cpu=60", "--unshare-all", "--cap-drop ALL", "--remount-ro /"} {
			if !strings.Contains(joined, mustHave) {
				t.Fatalf("office isolation flag %q missing in %q", mustHave, joined)
			}
		}
		return os.WriteFile(filepath.Join(findBindOut(args), "source.pdf"), []byte("%PDF-1.4\n%synthetic\n"), 0600)
	}
	okPDF := callDrive("GET", "/api/v1/files/"+smallDocID+"/preview", cookieUser, nil, nil)
	if okPDF.Code != 200 || okPDF.Header().Get("Content-Type") != "application/pdf" || !strings.HasPrefix(okPDF.Body.String(), "%PDF-") {
		t.Fatalf("valid office preview expected 200 application/pdf, got %d ct=%q body=%q", okPDF.Code, okPDF.Header().Get("Content-Type"), okPDF.Body.String())
	}
	// previewOnly public share serves cached PDF inline while download remains 403.
	pubPDF := callDrive("GET", "/api/v1/public/"+poTok+"/preview", "", nil, nil)
	if pubPDF.Code != 200 || pubPDF.Header().Get("Content-Type") != "application/pdf" || pubPDF.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("previewOnly public office PDF expected 200 private no-store, got %d %v", pubPDF.Code, pubPDF.Header())
	}
	if rec := callDrive("GET", "/api/v1/public/"+poTok+"/download", "", nil, nil); rec.Code != 403 {
		t.Fatalf("previewOnly download must stay 403 after cached PDF exists, got %d", rec.Code)
	}
	// Public cap=1 link: opening share page consumes 1/1 + sets visitor cookie; same visitor preview does NOT double-count;
	// second visitor calling /preview directly cannot bypass cap (410 limit).
	capView := callDrive("GET", "/api/v1/public/"+capTok, "", nil, nil)
	if capView.Code != 200 {
		t.Fatalf("cap=1 public open expected 200, got %d %s", capView.Code, capView.Body.String())
	}
	assertNoInternalOfficeLeak("GET /public/{token}", capView.Body.String())
	pubOff := M(decodeJSON(t, capView)["officePreview"].(map[string]any))
	if !pubOff.b("enabled") || pubOff.s("state") != "unverified" || pubOff.n("maxBytes") != 1<<20 {
		t.Fatalf("GET /public/{token} officePreview mismatch when binaries present: %v", pubOff)
	}
	var visCookie string
	for _, ck := range capView.Result().Cookies() {
		if ck.Name == "visitor" {
			visCookie = ck.Name + "=" + ck.Value
		}
	}
	if visCookie == "" {
		t.Fatal("missing visitor cookie on cap=1 public view")
	}
	if samePrev := callDrive("GET", "/api/v1/public/"+capTok+"/preview", "", nil, map[string]string{"Cookie": visCookie}); samePrev.Code != 200 || samePrev.Header().Get("Content-Type") != "application/pdf" {
		t.Fatalf("same visitor office preview within 1h window expected 200 PDF, got %d %s", samePrev.Code, samePrev.Body.String())
	}
	if dl := d.one("select downloads from links where id=$1", capLinkID).n("downloads"); dl != 1 {
		t.Fatalf("same visitor office preview must not double-count maxDownloads, got %d", dl)
	}
	if otherPrev := callDrive("GET", "/api/v1/public/"+capTok+"/preview", "", nil, nil); otherPrev.Code != 410 || decodeJSON(t, otherPrev).s("code") != "limit" {
		t.Fatalf("second visitor direct /preview on exhausted cap=1 link expected 410 limit, got %d %s", otherPrev.Code, otherPrev.Body.String())
	}

	// 4. Disabling media.office in A7 takes effect immediately (even with cached PDF) and reflects settingEnabled=false + officePreview.state=disabled.
	offPatch := callDrive("PATCH", "/api/v1/admin/settings/media", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"office":false}}`, medVer)), jsonHdr)
	if offPatch.Code != 200 {
		t.Fatalf("disable office expected 200, got %d %s", offPatch.Code, offPatch.Body.String())
	}
	if rec := callDrive("GET", "/api/v1/files/"+smallDocID+"/preview", cookieUser, nil, nil); rec.Code != 503 || decodeJSON(t, rec).s("code") != "office_disabled" {
		t.Fatalf("disabled office preview expected 503 office_disabled, got %d %s", rec.Code, rec.Body.String())
	}
	siteDis := M(decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))["officePreview"].(map[string]any))
	if siteDis.b("enabled") || siteDis.s("state") != "disabled" {
		t.Fatalf("GET /site officePreview expected disabled after toggle off, got %v", siteDis)
	}
	stOff := M(decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", cookieAdmin, nil, nil))["officeStatus"].(map[string]any))
	if stOff.b("settingEnabled") {
		t.Fatalf("officeStatus settingEnabled expected false after disable, got %v", stOff)
	}
}

func syntheticTOTPCode(t *testing.T, secret string, step int64) string {
	t.Helper()
	key, err := base32.StdEncoding.DecodeString(secret)
	if err != nil || len(key) == 0 {
		t.Fatalf("invalid base32 totp secret: %v", err)
	}
	h := hmac.New(sha1.New, key)
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(step)))
	s := h.Sum(nil)
	n := binary.BigEndian.Uint32(s[s[19]&15:]) & 0x7fffffff
	return fmt.Sprintf("%06d", n%1000000)
}

func TestShareQRAndTotpRecoveryManagement(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	synthPass := "SynthTotpPass#2026!"
	cookieU := seedUserSession(d, "qr-totp-u", "admin", 64<<20)
	d.rows("update users set password=$2 where id=$1", "qr-totp-u", passwordOp(synthPass, ""))

	// 1. Before TOTP is enabled: /me reports totp=false, recoveryCodesRemaining=0; POST /totp/recovery -> 409.
	me0 := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU, nil, nil))
	if me0.b("totp") || me0["recoveryCodesRemaining"] != float64(0) || me0.has("recovery") {
		t.Fatalf("unexpected initial /me totp fields: %v", me0)
	}
	if rec := callDrive("POST", "/api/v1/totp/recovery", cookieU, strings.NewReader(`{}`), jsonHdr); rec.Code != 409 || decodeJSON(t, rec).s("code") != "totp_not_enabled" {
		t.Fatalf("regenerate before totp enabled expected 409 totp_not_enabled, got %d %s", rec.Code, rec.Body.String())
	}

	// 2. Recent auth required for /totp/start; once renewed, returns valid Base32 secret & otpauth URI.
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid='qr-totp-u'")
	if rec := callDrive("POST", "/api/v1/totp/start", cookieU, strings.NewReader(`{}`), jsonHdr); rec.Code != 403 || decodeJSON(t, rec).s("code") != "reauth" {
		t.Fatalf("stale session /totp/start expected 403 reauth, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := callDrive("POST", "/api/v1/reauth", cookieU, strings.NewReader(fmt.Sprintf(`{"password":%q}`, synthPass)), jsonHdr); rec.Code != 204 {
		t.Fatalf("reauth expected 204, got %d %s", rec.Code, rec.Body.String())
	}
	startRec := callDrive("POST", "/api/v1/totp/start", cookieU, strings.NewReader(`{}`), jsonHdr)
	if startRec.Code != 200 || startRec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("/totp/start expected 200 private no-store, got %d %v", startRec.Code, startRec.Header())
	}
	startData := decodeJSON(t, startRec)
	secret := startData.s("secret")
	uri := startData.s("uri")
	if len(secret) != 32 {
		t.Fatalf("expected 32-char Base32 secret, got len=%d", len(secret))
	}
	if decKey, err := base32.StdEncoding.DecodeString(secret); err != nil || len(decKey) != 20 {
		t.Fatalf("expected 20-byte decoded TOTP key, got len=%d err=%v", len(decKey), err)
	}
	parsedURI, err := url.Parse(uri)
	if err != nil || parsedURI.Scheme != "otpauth" || parsedURI.Host != "totp" || parsedURI.Query().Get("secret") != secret || parsedURI.Query().Get("issuer") != "UntitledDrive" || parsedURI.Query().Get("digits") != "6" || parsedURI.Query().Get("period") != "30" {
		t.Fatalf("invalid otpauth URI: %q err=%v", uri, err)
	}

	// Wrong 6-digit code fails cleanly and rolls back challenge deletion so user can retry.
	goodCode := syntheticTOTPCode(t, secret, time.Now().Unix()/30)
	badCode := "000000"
	if badCode == goodCode {
		badCode = "999999"
	}
	if rec := callDrive("POST", "/api/v1/totp/confirm", cookieU, strings.NewReader(fmt.Sprintf(`{"code":%q}`, badCode)), jsonHdr); rec.Code != 403 {
		t.Fatalf("wrong totp confirm code expected 403, got %d", rec.Code)
	}
	confirmRec := callDrive("POST", "/api/v1/totp/confirm", cookieU, strings.NewReader(fmt.Sprintf(`{"code":%q}`, goodCode)), jsonHdr)
	if confirmRec.Code != 200 || confirmRec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("/totp/confirm expected 200 private no-store, got %d %s", confirmRec.Code, confirmRec.Body.String())
	}
	confirmData := decodeJSON(t, confirmRec)
	if confirmData["remaining"] != float64(10) {
		t.Fatalf("expected remaining=10 on confirm, got %v", confirmData["remaining"])
	}
	rawInitial, ok := confirmData["recoveryCodes"].([]any)
	if !ok || len(rawInitial) != 10 {
		t.Fatalf("expected 10 recovery codes, got %v", confirmData["recoveryCodes"])
	}
	initialCodes := make([]string, len(rawInitial))
	for i, v := range rawInitial {
		s, _ := v.(string)
		if len(s) != 11 || s[5] != '-' {
			t.Fatalf("expected XXXXX-XXXXX grouped recovery code, got len=%d", len(s))
		}
		initialCodes[i] = s
	}

	// DB must store sealed TOTP secret (never plaintext) and hashed recovery codes only (never plaintext).
	dbRow := d.one("select totp,recovery::text rec from users where id='qr-totp-u'")
	if dbRow.s("totp") == "" || dbRow.s("totp") == secret || strings.Contains(dbRow.s("rec"), initialCodes[0]) || strings.Contains(dbRow.s("rec"), strings.ReplaceAll(initialCodes[0], "-", "")) {
		t.Fatalf("database leaked plaintext totp secret or recovery code")
	}
	if d.one("select id from audit where actor='qr-totp-u' and action='totp-enable'") == nil {
		t.Fatalf("expected totp-enable audit entry")
	}
	if d.one("select id from notifications where uid='qr-totp-u' and message like '%二次验证%'") == nil {
		t.Fatalf("expected totp enable security notification")
	}
	me1 := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU, nil, nil))
	if !me1.b("totp") || me1["recoveryCodesRemaining"] != float64(10) || me1.has("recovery") || me1.has("recoveryCodes") {
		t.Fatalf("unexpected /me after totp confirm: %v", me1)
	}
	if rec := callDrive("POST", "/api/v1/totp/start", cookieU, strings.NewReader(`{}`), jsonHdr); rec.Code != 409 {
		t.Fatalf("re-starting totp while enabled expected 409, got %d", rec.Code)
	}

	// 3. Regenerating recovery codes requires recent auth, replaces all old codes, and writes audit + notification.
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid='qr-totp-u'")
	if rec := callDrive("POST", "/api/v1/totp/recovery", cookieU, strings.NewReader(`{}`), jsonHdr); rec.Code != 403 || decodeJSON(t, rec).s("code") != "reauth" {
		t.Fatalf("stale session /totp/recovery expected 403 reauth, got %d %s", rec.Code, rec.Body.String())
	}
	// Reauth using initialCodes[0] consumes 1 code -> remaining becomes 9; reusing initialCodes[0] fails.
	if rec := callDrive("POST", "/api/v1/reauth", cookieU, strings.NewReader(fmt.Sprintf(`{"password":%q,"code":%q}`, synthPass, initialCodes[0])), jsonHdr); rec.Code != 204 {
		t.Fatalf("reauth with recovery code expected 204, got %d %s", rec.Code, rec.Body.String())
	}
	if meAfterReauth := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU, nil, nil)); meAfterReauth["recoveryCodesRemaining"] != float64(9) {
		t.Fatalf("expected recoveryCodesRemaining=9 after reauth consumption, got %v", meAfterReauth["recoveryCodesRemaining"])
	}
	if rec := callDrive("POST", "/api/v1/reauth", cookieU, strings.NewReader(fmt.Sprintf(`{"password":%q,"code":%q}`, synthPass, initialCodes[0])), jsonHdr); rec.Code != 403 {
		t.Fatalf("reusing consumed recovery code expected 403, got %d", rec.Code)
	}
	regenRec := callDrive("POST", "/api/v1/totp/recovery", cookieU, strings.NewReader(`{}`), jsonHdr)
	if regenRec.Code != 200 || regenRec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("/totp/recovery expected 200 private no-store, got %d %s", regenRec.Code, regenRec.Body.String())
	}
	regenData := decodeJSON(t, regenRec)
	rawNew, ok := regenData["recoveryCodes"].([]any)
	if !ok || len(rawNew) != 10 || regenData["remaining"] != float64(10) {
		t.Fatalf("expected 10 regenerated recovery codes, got %v", regenData)
	}
	newCode0, _ := rawNew[0].(string)
	if d.one("select id from audit where actor='qr-totp-u' and action='totp-recovery-regenerate'") == nil {
		t.Fatalf("expected totp-recovery-regenerate audit entry")
	}

	// Login 2FA challenge: old unused code from initial set is rejected; new code (normalized lowercase without hyphen) succeeds once and decrements remaining to 9.
	loginRec := callDrive("POST", "/api/v1/login", "", strings.NewReader(fmt.Sprintf(`{"username":"qr-totp-u","password":%q}`, synthPass)), jsonHdr)
	if loginRec.Code != 202 {
		t.Fatalf("login with totp enabled expected 202, got %d %s", loginRec.Code, loginRec.Body.String())
	}
	chID := decodeJSON(t, loginRec).s("challengeId")
	if rec := callDrive("POST", "/api/v1/login/totp", "", strings.NewReader(fmt.Sprintf(`{"challengeId":%q,"code":%q}`, chID, initialCodes[1])), jsonHdr); rec.Code != 403 {
		t.Fatalf("invalidated old recovery code expected 403, got %d", rec.Code)
	}
	normInput := strings.ToLower(strings.ReplaceAll(newCode0, "-", ""))
	okLoginTotp := callDrive("POST", "/api/v1/login/totp", "", strings.NewReader(fmt.Sprintf(`{"challengeId":%q,"code":%q}`, chID, normInput)), jsonHdr)
	if okLoginTotp.Code != 200 {
		t.Fatalf("login/totp with regenerated recovery code expected 200, got %d %s", okLoginTotp.Code, okLoginTotp.Body.String())
	}
	loginUser := decodeJSON(t, okLoginTotp)
	if !loginUser.b("recoveryUsed") || loginUser["recoveryCodesRemaining"] != float64(9) {
		t.Fatalf("expected recoveryUsed=true and recoveryCodesRemaining=9, got %v", loginUser)
	}
	// Reusing the same new recovery code on a fresh login challenge must be rejected.
	loginRec2 := callDrive("POST", "/api/v1/login", "", strings.NewReader(fmt.Sprintf(`{"username":"qr-totp-u","password":%q}`, synthPass)), jsonHdr)
	if loginRec2.Code != 202 {
		t.Fatalf("second login expected 202, got %d", loginRec2.Code)
	}
	chID2 := decodeJSON(t, loginRec2).s("challengeId")
	if rec := callDrive("POST", "/api/v1/login/totp", "", strings.NewReader(fmt.Sprintf(`{"challengeId":%q,"code":%q}`, chID2, newCode0)), jsonHdr); rec.Code != 403 {
		t.Fatalf("second use of same recovery code expected 403, got %d", rec.Code)
	}

	// 4. Disabling TOTP requires recent auth and works voluntarily for admin (D67), clearing recovery count to 0.
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid='qr-totp-u'")
	if rec := callDrive("DELETE", "/api/v1/totp", cookieU, nil, nil); rec.Code != 403 || decodeJSON(t, rec).s("code") != "reauth" {
		t.Fatalf("stale DELETE /totp expected 403 reauth, got %d %s", rec.Code, rec.Body.String())
	}
	newCode1, _ := rawNew[1].(string)
	if rec := callDrive("POST", "/api/v1/reauth", cookieU, strings.NewReader(fmt.Sprintf(`{"password":%q,"code":%q}`, synthPass, newCode1)), jsonHdr); rec.Code != 204 {
		t.Fatalf("reauth before disable expected 204, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := callDrive("DELETE", "/api/v1/totp", cookieU, nil, nil); rec.Code != 204 {
		t.Fatalf("DELETE /totp expected 204, got %d %s", rec.Code, rec.Body.String())
	}
	meOff := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU, nil, nil))
	if meOff.b("totp") || meOff["recoveryCodesRemaining"] != float64(0) {
		t.Fatalf("expected totp=false and recoveryCodesRemaining=0 after disable, got %v", meOff)
	}
	if d.one("select id from audit where actor='qr-totp-u' and action='totp-disable'") == nil {
		t.Fatalf("expected totp-disable audit entry")
	}
	// Login after disabling TOTP succeeds directly with 200 (no 2FA challenge).
	if rec := callDrive("POST", "/api/v1/login", "", strings.NewReader(fmt.Sprintf(`{"username":"qr-totp-u","password":%q}`, synthPass)), jsonHdr); rec.Code != 200 {
		t.Fatalf("login after disabling totp expected 200, got %d %s", rec.Code, rec.Body.String())
	}

	// 5. Share QR contract: created web URL & direct URL are distinct, never contain password, and revoked link copy fails 410.
	upBody, upCT := multipartBody(t, "", "qr-demo.txt", []byte("synthetic share qr payload"))
	upRec := callDrive("POST", "/api/v1/files", cookieU, upBody, map[string]string{"Content-Type": upCT})
	if upRec.Code != 200 {
		t.Fatalf("upload qr-demo.txt expected 200, got %d %s", upRec.Code, upRec.Body.String())
	}
	fileID := decodeJSON(t, upRec).s("id")
	sharePass := "ShareSecret99"
	linkRec := callDrive("POST", "/api/v1/links", cookieU, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"password":%q,"direct":true,"previewOnly":false}`, fileID, sharePass)), jsonHdr)
	if linkRec.Code != 200 {
		t.Fatalf("POST /links expected 200, got %d %s", linkRec.Code, linkRec.Body.String())
	}
	linkData := decodeJSON(t, linkRec)
	linkID := linkData.s("id")
	webURL := linkData.s("url")
	directURL := linkData.s("directUrl")
	if !strings.Contains(webURL, "/s/") || !strings.Contains(directURL, "/d/") || webURL == directURL {
		t.Fatalf("expected distinct web (/s/) and direct (/d/) URLs, got web=%q direct=%q", webURL, directURL)
	}
	if strings.Contains(webURL, sharePass) || strings.Contains(directURL, sharePass) {
		t.Fatalf("share URLs must never include share password")
	}
	copyRec := callDrive("POST", "/api/v1/links/"+linkID+"/copy", cookieU, strings.NewReader(`{}`), jsonHdr)
	if copyRec.Code != 200 || copyRec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("POST /links/{id}/copy expected 200 private no-store, got %d %v", copyRec.Code, copyRec.Header())
	}
	copyData := decodeJSON(t, copyRec)
	if copyData.s("url") != webURL || copyData.s("directUrl") != directURL {
		t.Fatalf("on-demand copy URL mismatch: got %v want web=%q direct=%q", copyData, webURL, directURL)
	}
	if rec := callDrive("DELETE", "/api/v1/links/"+linkID, cookieU, nil, nil); rec.Code != 204 {
		t.Fatalf("DELETE /links/{id} expected 204, got %d", rec.Code)
	}
	revokedCopy := callDrive("POST", "/api/v1/links/"+linkID+"/copy", cookieU, strings.NewReader(`{}`), jsonHdr)
	if revokedCopy.Code != 410 || decodeJSON(t, revokedCopy).has("url") {
		t.Fatalf("revoked link copy expected 410 without url, got %d %s", revokedCopy.Code, revokedCopy.Body.String())
	}
}

func TestTotpRotateAuthenticator(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	synthPass := "SynthRotatePass#2026!"
	cookieMain := seedUserSession(d, "rot-u", "user", 64<<20)
	d.rows("update users set password=$2 where id=$1", "rot-u", passwordOp(synthPass, ""))

	// 1. Before TOTP is enabled: rotate start & confirm reject with 409 totp_not_enabled.
	if rec := callDrive("POST", "/api/v1/totp/rotate/start", cookieMain, strings.NewReader(`{}`), jsonHdr); rec.Code != 409 || decodeJSON(t, rec).s("code") != "totp_not_enabled" {
		t.Fatalf("rotate/start without totp expected 409 totp_not_enabled, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := callDrive("POST", "/api/v1/totp/rotate/confirm", cookieMain, strings.NewReader(`{"code":"123456"}`), jsonHdr); rec.Code != 409 || decodeJSON(t, rec).s("code") != "totp_not_enabled" {
		t.Fatalf("rotate/confirm without totp expected 409 totp_not_enabled, got %d %s", rec.Code, rec.Body.String())
	}

	// Enable initial TOTP at step s0 (valid across s0 and s0+1 even if a 30s boundary ticks).
	start0 := decodeJSON(t, callDrive("POST", "/api/v1/totp/start", cookieMain, strings.NewReader(`{}`), jsonHdr))
	oldSecret := start0.s("secret")
	s0 := time.Now().Unix() / 30
	oldInitCode := syntheticTOTPCode(t, oldSecret, s0)
	confirm0 := decodeJSON(t, callDrive("POST", "/api/v1/totp/confirm", cookieMain, strings.NewReader(fmt.Sprintf(`{"code":%q}`, oldInitCode)), jsonHdr))
	rawRecovery, _ := confirm0["recoveryCodes"].([]any)
	if len(rawRecovery) != 10 {
		t.Fatalf("expected 10 initial recovery codes, got %d", len(rawRecovery))
	}
	savedRecoveryCode, _ := rawRecovery[0].(string)
	reauthRecoveryCode, _ := rawRecovery[1].(string)

	// Seed a second active session to verify other sessions are revoked upon confirmed rotation.
	otherTok := id()
	d.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'rot-u','password','other-dev',now()+interval '1 hour')", id(), digest(otherTok))
	cookieOther := seal(otherTok)

	// 2. Stale recentAuth blocks rotate/start with 403 reauth.
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid='rot-u'")
	if rec := callDrive("POST", "/api/v1/totp/rotate/start", cookieMain, strings.NewReader(`{}`), jsonHdr); rec.Code != 403 || decodeJSON(t, rec).s("code") != "reauth" {
		t.Fatalf("stale rotate/start expected 403 reauth, got %d %s", rec.Code, rec.Body.String())
	}
	// Reauth using password + one recovery code -> remaining becomes 9 (preserved intact across rotation).
	if rec := callDrive("POST", "/api/v1/reauth", cookieMain, strings.NewReader(fmt.Sprintf(`{"password":%q,"code":%q}`, synthPass, reauthRecoveryCode)), jsonHdr); rec.Code != 204 {
		t.Fatalf("reauth expected 204, got %d %s", rec.Code, rec.Body.String())
	}
	preRotateRecoveryJSON := d.one("select recovery::text r from users where id='rot-u'").s("r")

	// 3. Start rotation: pending challenge does NOT replace old secret; cancelling leaves old secret intact.
	rot1Rec := callDrive("POST", "/api/v1/totp/rotate/start", cookieMain, strings.NewReader(`{}`), jsonHdr)
	if rot1Rec.Code != 200 || rot1Rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("rotate/start expected 200 private no-store, got %d %v", rot1Rec.Code, rot1Rec.Header())
	}
	rot1 := decodeJSON(t, rot1Rec)
	cancelSecret := rot1.s("secret")
	if len(cancelSecret) != 32 || cancelSecret == oldSecret || !strings.Contains(rot1.s("uri"), "secret="+cancelSecret) {
		t.Fatalf("invalid rotate/start payload")
	}
	if unseal(d.one("select totp from users where id='rot-u'").s("totp")) != oldSecret {
		t.Fatalf("users.totp must stay old secret before confirmation")
	}
	// Cancel via DELETE /totp/rotate -> confirm must reject with 410 totp_rotate_expired; old secret untouched.
	if rec := callDrive("DELETE", "/api/v1/totp/rotate", cookieMain, nil, nil); rec.Code != 204 {
		t.Fatalf("DELETE /totp/rotate expected 204, got %d", rec.Code)
	}
	if rec := callDrive("POST", "/api/v1/totp/rotate/confirm", cookieMain, strings.NewReader(fmt.Sprintf(`{"code":%q}`, syntheticTOTPCode(t, cancelSecret, time.Now().Unix()/30))), jsonHdr); rec.Code != 410 || decodeJSON(t, rec).s("code") != "totp_rotate_expired" {
		t.Fatalf("confirm after cancel expected 410 totp_rotate_expired, got %d %s", rec.Code, rec.Body.String())
	}
	if unseal(d.one("select totp from users where id='rot-u'").s("totp")) != oldSecret {
		t.Fatalf("users.totp changed after cancelled rotation")
	}

	// 4. Start second rotation; before confirm, unconfirmed new secret fails login while old secret still succeeds.
	rot2 := decodeJSON(t, callDrive("POST", "/api/v1/totp/rotate/start", cookieMain, strings.NewReader(`{}`), jsonHdr))
	newSecret := rot2.s("secret")
	if newSecret == oldSecret {
		t.Fatalf("new rotated secret must differ from old secret")
	}
	preLogin := callDrive("POST", "/api/v1/login", "", strings.NewReader(fmt.Sprintf(`{"username":"rot-u","password":%q}`, synthPass)), jsonHdr)
	if preLogin.Code != 202 {
		t.Fatalf("pre-confirm login expected 202, got %d", preLogin.Code)
	}
	preCh := decodeJSON(t, preLogin).s("challengeId")
	sPre := time.Now().Unix() / 30
	if rec := callDrive("POST", "/api/v1/login/totp", "", strings.NewReader(fmt.Sprintf(`{"challengeId":%q,"code":%q}`, preCh, syntheticTOTPCode(t, newSecret, sPre))), jsonHdr); rec.Code != 403 {
		t.Fatalf("unconfirmed new secret must be rejected at login, got %d", rec.Code)
	}
	oldLiveStep := s0 + 1
	if sPre > oldLiveStep {
		oldLiveStep = sPre
	}
	if rec := callDrive("POST", "/api/v1/login/totp", "", strings.NewReader(fmt.Sprintf(`{"challengeId":%q,"code":%q}`, preCh, syntheticTOTPCode(t, oldSecret, oldLiveStep))), jsonHdr); rec.Code != 200 {
		t.Fatalf("old authenticator must remain valid before rotate confirmation, got %d %s", rec.Code, rec.Body.String())
	}

	// Wrong code at rotate/confirm fails 403 and rolls back challenge deletion so valid code still works.
	sRot := time.Now().Unix() / 30
	newCodeConfirm := syntheticTOTPCode(t, newSecret, sRot)
	badCode := "000000"
	if badCode == newCodeConfirm || badCode == syntheticTOTPCode(t, newSecret, sRot+1) || badCode == syntheticTOTPCode(t, newSecret, sRot-1) {
		badCode = "999999"
	}
	if rec := callDrive("POST", "/api/v1/totp/rotate/confirm", cookieMain, strings.NewReader(fmt.Sprintf(`{"code":%q}`, badCode)), jsonHdr); rec.Code != 403 {
		t.Fatalf("wrong code at rotate/confirm expected 403, got %d", rec.Code)
	}
	if unseal(d.one("select totp from users where id='rot-u'").s("totp")) != oldSecret {
		t.Fatalf("failed rotate/confirm must not modify users.totp")
	}

	// Timeout check: simulate expired challenge -> 410 totp_rotate_expired, then restore expiry to complete valid confirm.
	d.rows("update challenges set expires=now()-interval '1 minute' where subject='rot-u' and purpose='totp-rotate'")
	if rec := callDrive("POST", "/api/v1/totp/rotate/confirm", cookieMain, strings.NewReader(fmt.Sprintf(`{"code":%q}`, newCodeConfirm)), jsonHdr); rec.Code != 410 || decodeJSON(t, rec).s("code") != "totp_rotate_expired" {
		t.Fatalf("expired rotate/confirm expected 410 totp_rotate_expired, got %d %s", rec.Code, rec.Body.String())
	}
	d.rows("update challenges set expires=now()+interval '10 minutes' where subject='rot-u' and purpose='totp-rotate'")

	// Stale recentAuth blocks rotate/confirm with 403 reauth without modifying users.totp.
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid='rot-u'")
	if rec := callDrive("POST", "/api/v1/totp/rotate/confirm", cookieMain, strings.NewReader(fmt.Sprintf(`{"code":%q}`, newCodeConfirm)), jsonHdr); rec.Code != 403 || decodeJSON(t, rec).s("code") != "reauth" {
		t.Fatalf("stale rotate/confirm expected 403 reauth, got %d %s", rec.Code, rec.Body.String())
	}
	d.rows("update sessions set renewed=now() where uid='rot-u'")

	// 5. Confirm rotation with valid NEW authenticator code at sRot (valid at sRot and sRot+1).
	okRotRec := callDrive("POST", "/api/v1/totp/rotate/confirm", cookieMain, strings.NewReader(fmt.Sprintf(`{"code":%q}`, newCodeConfirm)), jsonHdr)
	if okRotRec.Code != 200 || okRotRec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("rotate/confirm expected 200 private no-store, got %d %s", okRotRec.Code, okRotRec.Body.String())
	}
	okRot := decodeJSON(t, okRotRec)
	if !okRot.b("totp") || okRot["recoveryCodesRemaining"] != float64(9) {
		t.Fatalf("unexpected rotate/confirm body: %v", okRot)
	}
	// Verify DB swapped totp (encrypted, not plaintext), preserved recovery hashes verbatim, revoked other session, logged audit + notification.
	afterRow := d.one("select totp,recovery::text r from users where id='rot-u'")
	if afterRow.s("totp") == newSecret || unseal(afterRow.s("totp")) != newSecret {
		t.Fatalf("expected users.totp sealed with new secret")
	}
	if afterRow.s("r") != preRotateRecoveryJSON {
		t.Fatalf("expected unused recovery codes to be preserved across authenticator switch")
	}
	if rec := callDrive("GET", "/api/v1/me", cookieOther, nil, nil); rec.Code != 401 {
		t.Fatalf("other session expected 401 after totp rotation, got %d", rec.Code)
	}
	if rec := callDrive("GET", "/api/v1/me", cookieMain, nil, nil); rec.Code != 200 {
		t.Fatalf("current session must remain active after totp rotation, got %d", rec.Code)
	}
	if d.one("select id from audit where actor='rot-u' and action='totp-rotate'") == nil {
		t.Fatalf("expected totp-rotate audit entry")
	}
	if d.one("select id from notifications where uid='rot-u' and message like '%更换%二次验证器%'") == nil {
		t.Fatalf("expected totp-rotate security notification")
	}

	// 6. Post-rotation login: old secret rejected, replayed confirm code rejected, new secret at next step succeeds, preserved recovery code still works.
	postLogin := callDrive("POST", "/api/v1/login", "", strings.NewReader(fmt.Sprintf(`{"username":"rot-u","password":%q}`, synthPass)), jsonHdr)
	if postLogin.Code != 202 {
		t.Fatalf("post-rotate login expected 202, got %d", postLogin.Code)
	}
	postCh := decodeJSON(t, postLogin).s("challengeId")
	sPost := time.Now().Unix() / 30
	if rec := callDrive("POST", "/api/v1/login/totp", "", strings.NewReader(fmt.Sprintf(`{"challengeId":%q,"code":%q}`, postCh, syntheticTOTPCode(t, oldSecret, sPost))), jsonHdr); rec.Code != 403 {
		t.Fatalf("old authenticator code must be rejected after rotation, got %d", rec.Code)
	}
	if rec := callDrive("POST", "/api/v1/login/totp", "", strings.NewReader(fmt.Sprintf(`{"challengeId":%q,"code":%q}`, postCh, newCodeConfirm)), jsonHdr); rec.Code != 403 {
		t.Fatalf("replayed confirm step code must be rejected after rotation, got %d", rec.Code)
	}
	if rec := callDrive("POST", "/api/v1/login/totp", "", strings.NewReader(fmt.Sprintf(`{"challengeId":%q,"code":%q}`, postCh, syntheticTOTPCode(t, newSecret, sPost+1))), jsonHdr); rec.Code != 200 {
		t.Fatalf("new authenticator code expected 200 after rotation, got %d %s", rec.Code, rec.Body.String())
	}
	// Existing unused recovery code remains valid after authenticator rotation (remaining 9 -> 8).
	postLogin2 := callDrive("POST", "/api/v1/login", "", strings.NewReader(fmt.Sprintf(`{"username":"rot-u","password":%q}`, synthPass)), jsonHdr)
	if postLogin2.Code != 202 {
		t.Fatalf("second post-rotate login expected 202, got %d", postLogin2.Code)
	}
	recLogin := callDrive("POST", "/api/v1/login/totp", "", strings.NewReader(fmt.Sprintf(`{"challengeId":%q,"code":%q}`, decodeJSON(t, postLogin2).s("challengeId"), savedRecoveryCode)), jsonHdr)
	if recLogin.Code != 200 || decodeJSON(t, recLogin)["recoveryCodesRemaining"] != float64(8) {
		t.Fatalf("preserved recovery code expected 200 with remaining=8, got %d %s", recLogin.Code, recLogin.Body.String())
	}
}

func TestLinkRoleExceptionsRemindersLockoutAndA3Stats(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Verify links_004.sql migration registered at storage_revision=13 and idempotent.
	if d.one("select v from storage_revision where v=13") == nil {
		t.Fatal("expected storage_revision=13 for links_004.sql")
	}
	d.linksSchema()
	if d.settings("links").n("remindDays") != 1 {
		t.Fatalf("expected factory default remindDays=1, got %v", d.settings("links")["remindDays"])
	}

	cookieSuper := seedUserSession(d, "lnk-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "lnk-admin", "admin", 64<<20)
	cookieUser := seedUserSession(d, "lnk-user", "user", 64<<20)

	upU, ctU := multipartBody(t, "", "user-doc.txt", []byte("synthetic user share payload"))
	uFileID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieUser, upU, map[string]string{"Content-Type": ctU})).s("id")
	upA, ctA := multipartBody(t, "", "admin-doc.txt", []byte("synthetic admin share payload"))
	aFileID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieAdmin, upA, map[string]string{"Content-Type": ctA})).s("id")

	// 2. Role exceptions (LNK-03 / ADM-03): site maxDays=30 allowPermanent=false; admin roleException maxDays=90 allowPermanent=true.
	curCfg := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))
	patch1 := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"values":{"defaultDays":7,"maxDays":30,"allowPermanent":false,"remindDays":1,"roleExceptions":{"admin":{"maxDays":90,"allowPermanent":true}}}}`,
		int64(curCfg["version"].(float64)),
	)), jsonHdr)
	if patch1.Code != 200 {
		t.Fatalf("save roleExceptions expected 200, got %d %s", patch1.Code, patch1.Body.String())
	}
	vAfter1 := int64(decodeJSON(t, patch1)["version"].(float64))

	// Regular user is bound by global 30d / non-permanent; admin gets role exception (90d + permanent).
	userMePol := M(decodeJSON(t, callDrive("GET", "/api/v1/me", cookieUser, nil, nil))["linkPolicy"].(map[string]any))
	adminMePol := M(decodeJSON(t, callDrive("GET", "/api/v1/me", cookieAdmin, nil, nil))["linkPolicy"].(map[string]any))
	if userMePol["maxDays"] != float64(30) || userMePol.b("allowPermanent") || userMePol.b("roleException") {
		t.Fatalf("unexpected regular user linkPolicy: %v", userMePol)
	}
	if adminMePol["maxDays"] != float64(90) || !adminMePol.b("allowPermanent") || !adminMePol.b("roleException") {
		t.Fatalf("unexpected admin linkPolicy: %v", adminMePol)
	}
	if r := callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"permanent":true}`, uFileID)), jsonHdr); r.Code != 403 {
		t.Fatalf("user permanent link expected 403, got %d", r.Code)
	}
	exp60 := time.Now().UTC().Add(60 * 24 * time.Hour).Format(time.RFC3339)
	if r := callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"expiresAt":%q}`, uFileID, exp60)), jsonHdr); r.Code != 400 {
		t.Fatalf("user 60d link expected 400, got %d", r.Code)
	}
	exp25 := time.Now().UTC().Add(25 * 24 * time.Hour).Format(time.RFC3339)
	uLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"expiresAt":%q}`, uFileID, exp25)), jsonHdr))
	uLinkID := uLink.s("id")
	aPermRec := callDrive("POST", "/api/v1/links", cookieAdmin, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"permanent":true}`, aFileID)), jsonHdr)
	if aPermRec.Code != 200 {
		t.Fatalf("admin permanent link under roleException expected 200, got %d %s", aPermRec.Code, aPermRec.Body.String())
	}
	aPermID := decodeJSON(t, aPermRec).s("id")
	a60Rec := callDrive("POST", "/api/v1/links", cookieAdmin, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"expiresAt":%q}`, aFileID, exp60)), jsonHdr)
	if a60Rec.Code != 200 {
		t.Fatalf("admin 60d link under roleException expected 200, got %d %s", a60Rec.Code, a60Rec.Body.String())
	}
	a60ID := decodeJSON(t, a60Rec).s("id")

	// 3. Tightening without shortenExisting preserves existing links; with shortenExisting=true shortens exceeding links per owner role and notifies owners.
	patchNoShort := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"values":{"defaultDays":7,"maxDays":10,"allowPermanent":false,"remindDays":1,"roleExceptions":{"admin":{"maxDays":45,"allowPermanent":false}}}}`,
		vAfter1,
	)), jsonHdr)
	if patchNoShort.Code != 200 {
		t.Fatalf("tighten without shortenExisting expected 200, got %d %s", patchNoShort.Code, patchNoShort.Body.String())
	}
	vAfter2 := int64(decodeJSON(t, patchNoShort)["version"].(float64))
	if d.one("select expires from links where id=$1", aPermID).s("expires") != "" {
		t.Fatal("default tighten without shortenExisting must not alter existing permanent link")
	}
	patchShort := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"shortenExisting":true,"values":{"defaultDays":7,"maxDays":10,"allowPermanent":false,"remindDays":1,"roleExceptions":{"admin":{"maxDays":45,"allowPermanent":false}}}}`,
		vAfter2,
	)), jsonHdr)
	if patchShort.Code != 200 {
		t.Fatalf("tighten with shortenExisting expected 200, got %d %s", patchShort.Code, patchShort.Body.String())
	}
	shortData := decodeJSON(t, patchShort)
	if shortData["shortenedCount"] != float64(3) || shortData["ownersNotified"] != float64(2) {
		t.Fatalf("expected shortenedCount=3 ownersNotified=2, got %v", shortData)
	}
	if d.settings("links").has("shortenExisting") {
		t.Fatal("one-shot shortenExisting must not be persisted into settings.vals")
	}
	uExpNew, _ := time.Parse(time.RFC3339Nano, d.one("select expires from links where id=$1", uLinkID).s("expires"))
	aPermNew, _ := time.Parse(time.RFC3339Nano, d.one("select expires from links where id=$1", aPermID).s("expires"))
	a60New, _ := time.Parse(time.RFC3339Nano, d.one("select expires from links where id=$1", a60ID).s("expires"))
	nowCheck := time.Now().UTC()
	if uExpNew.After(nowCheck.Add(10*24*time.Hour+time.Minute)) || aPermNew.IsZero() || aPermNew.After(nowCheck.Add(45*24*time.Hour+time.Minute)) || a60New.After(nowCheck.Add(45*24*time.Hour+time.Minute)) {
		t.Fatalf("shortened expiries out of role bounds: user=%v adminPerm=%v admin60=%v", uExpNew, aPermNew, a60New)
	}
	if d.one("select id from notifications where uid='lnk-user' and message like '%收紧%'") == nil || d.one("select id from notifications where uid='lnk-admin' and message like '%收紧%'") == nil {
		t.Fatal("expected in-app shortening notifications for both owners")
	}
	if d.one("select id from audit where action='links-tighten-existing'") == nil {
		t.Fatal("expected links-tighten-existing audit entry")
	}

	// 4. Expiry reminder deduplication & re-arming after extend (LNK-03 / LNK-03.3).
	d.rows("delete from notifications where uid='lnk-user'")
	d.rows("update links set expires=now()+interval '12 hours',reminded_for=null where id=$1", uLinkID)
	if sent1 := d.sendLinkExpiryReminders(); sent1 != 1 {
		t.Fatalf("first reminder pass expected 1, got %d", sent1)
	}
	if sent2 := d.sendLinkExpiryReminders(); sent2 != 0 {
		t.Fatalf("second reminder pass must deduplicate to 0, got %d", sent2)
	}
	if d.one("select count(*) n from notifications where uid='lnk-user' and message like '%到期%'").n("n") != 1 {
		t.Fatal("expected exactly 1 expiry reminder notification after 2 worker passes")
	}
	// Extend link -> clears reminded_for; once the extended expiry enters the <1d window again, reminds once more.
	extRec := callDrive("POST", "/api/v1/links/batch", cookieUser, strings.NewReader(fmt.Sprintf(`{"action":"extend","ids":[%q],"days":3}`, uLinkID)), jsonHdr)
	if extRec.Code != 200 || len(decodeJSON(t, extRec)["succeeded"].([]any)) != 1 {
		t.Fatalf("extend link expected 200 succeeded=1, got %d %s", extRec.Code, extRec.Body.String())
	}
	if d.one("select reminded_for from links where id=$1", uLinkID).s("reminded_for") != "" {
		t.Fatal("extending link must clear reminded_for so future expiry reminds again")
	}
	d.rows("update links set expires=now()+interval '10 hours' where id=$1", uLinkID)
	if sent3 := d.sendLinkExpiryReminders(); sent3 != 1 {
		t.Fatalf("re-armed reminder pass expected 1, got %d", sent3)
	}

	// 5. Share password per-IP lockout (423 share_locked), captcha after 5 failures, owner notification, forged X-Forwarded-For immunity, and visitor isolation (LNK-04.1 / LNK-04.2).
	sharePW := "LockoutPass#42"
	pwLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"password":%q}`, uFileID, sharePW)), jsonHdr))
	pwLinkID := pwLink.s("id")
	pwTok := pwLink.s("token")

	callFrom := func(remote, method, target, cookie string, body io.Reader, hdrs map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:8080"+target, body)
		req.RemoteAddr = remote
		if method != "GET" && method != "HEAD" && method != "OPTIONS" {
			req.Header.Set("Origin", "http://127.0.0.1:8080")
		}
		for k, v := range hdrs {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "link", Value: cookie})
		}
		rec := httptest.NewRecorder()
		serve(rec, req)
		return rec
	}

	// Visitor V1 unlocks first and keeps 10-minute unlock cookie.
	v1Unlock := callFrom("203.0.113.50:40001", "POST", "/api/v1/public/"+pwTok+"/unlock", "", strings.NewReader(fmt.Sprintf(`{"password":%q}`, sharePW)), jsonHdr)
	if v1Unlock.Code != 204 {
		t.Fatalf("V1 unlock expected 204, got %d %s", v1Unlock.Code, v1Unlock.Body.String())
	}
	var v1Cookie string
	for _, ck := range v1Unlock.Result().Cookies() {
		if ck.Name == "link" {
			v1Cookie = ck.Value
		}
	}
	if v1Cookie == "" {
		t.Fatal("expected link unlock cookie for V1")
	}

	d.rows("delete from notifications where uid='lnk-user'")
	// Attacker IP fails 5 times without captcha (forging X-Forwarded-For on every request).
	for i := 1; i <= 5; i++ {
		r := callFrom("198.51.100.77:50001", "POST", "/api/v1/public/"+pwTok+"/unlock", "", strings.NewReader(`{"password":"wrong-password"}`), map[string]string{
			"Content-Type":    "application/json",
			"X-Forwarded-For": fmt.Sprintf("10.0.0.%d", i),
		})
		if r.Code != 403 || decodeJSON(t, r).s("code") == "challenge_required" {
			t.Fatalf("attempt %d expected plain 403 forbidden, got %d %s", i, r.Code, r.Body.String())
		}
	}
	// Attempt 6 without captcha must demand challenge_required even with a new forged X-Forwarded-For.
	r6NoCap := callFrom("198.51.100.77:50002", "POST", "/api/v1/public/"+pwTok+"/unlock", "", strings.NewReader(`{"password":"wrong-password"}`), map[string]string{
		"Content-Type":    "application/json",
		"X-Forwarded-For": "10.9.9.9",
	})
	if r6NoCap.Code != 403 || decodeJSON(t, r6NoCap).s("code") != "challenge_required" {
		t.Fatalf("attempt 6 without captcha expected 403 challenge_required, got %d %s", r6NoCap.Code, r6NoCap.Body.String())
	}
	// Attempts 6..20 with valid synthetic image captcha + wrong password reach 20 failures -> lock 15 min & notify owner once.
	for i := 6; i <= 20; i++ {
		nonce := fmt.Sprintf("synth-unlock-nonce-%d", i)
		ans := "ABCD"
		d.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'image','unlock',$2,now()+interval '2 minutes')", digest(nonce), digest(nonce+ans))
		r := callFrom("198.51.100.77:50003", "POST", "/api/v1/public/"+pwTok+"/unlock", "", strings.NewReader(fmt.Sprintf(`{"password":"wrong-password","nonce":%q,"answer":%q}`, nonce, ans)), map[string]string{
			"Content-Type":    "application/json",
			"X-Forwarded-For": fmt.Sprintf("10.1.0.%d", i),
		})
		if r.Code != 403 {
			t.Fatalf("attempt %d expected 403, got %d %s", i, r.Code, r.Body.String())
		}
	}
	// Attempt 21 from same attacker IP returns HTTP 423 share_locked with Retry-After and does not duplicate owner notice.
	r21 := callFrom("198.51.100.77:50099", "POST", "/api/v1/public/"+pwTok+"/unlock", "", strings.NewReader(`{"password":"wrong-password"}`), map[string]string{
		"Content-Type":    "application/json",
		"X-Forwarded-For": "10.2.3.4",
	})
	if r21.Code != 423 || r21.Header().Get("Retry-After") == "" {
		t.Fatalf("attempt 21 expected 423 with Retry-After, got %d hdr=%v body=%s", r21.Code, r21.Header(), r21.Body.String())
	}
	r21Data := decodeJSON(t, r21)
	if r21Data.s("code") != "share_locked" || r21Data["retryAfterSeconds"].(float64) <= 0 {
		t.Fatalf("unexpected 423 payload: %v", r21Data)
	}
	if d.one("select count(*) n from notifications where uid='lnk-user' and message like '%暂时锁定%'").n("n") != 1 {
		t.Fatal("expected exactly 1 share password lock notification to link owner")
	}
	if d.one("select id from audit where action='share-password-lock' and target=$1", pwLinkID) == nil {
		t.Fatal("expected share-password-lock audit entry")
	}
	// Already-verified visitor V1 and unrelated IP V2 remain completely unaffected by attacker's IP lock.
	if r := callFrom("203.0.113.50:40009", "GET", "/api/v1/public/"+pwTok, v1Cookie, nil, nil); r.Code != 200 {
		t.Fatalf("already-verified visitor expected 200 despite attacker lockout, got %d", r.Code)
	}
	if r := callFrom("203.0.113.88:50002", "POST", "/api/v1/public/"+pwTok+"/unlock", "", strings.NewReader(fmt.Sprintf(`{"password":%q}`, sharePW)), jsonHdr); r.Code != 204 {
		t.Fatalf("unrelated visitor IP expected 204 unlock, got %d %s", r.Code, r.Body.String())
	}

	// 6. A3 per-minute access peak aggregation, honest offline geo unknown status, and CSV consistency (LNK-08).
	peakM1 := "2026-12-27T10:15:10Z"
	peakM2 := "2026-12-27T10:16:05Z"
	for i := 0; i < 4; i++ {
		d.rows("insert into visits(link,action,file,file_name,owner,ip,agent,created) values($1,'view',$2,'user-doc.txt','lnk-user','203.0.113.10','Firefox',$3::timestamptz)", uLinkID, uFileID, peakM1)
	}
	d.rows("insert into visits(link,action,file,file_name,owner,ip,agent,created) values($1,'download',$2,'user-doc.txt','lnk-user','203.0.113.11','Chrome',$3::timestamptz)", uLinkID, uFileID, peakM2)

	visRes := decodeJSON(t, callDrive("GET", "/api/v1/admin/visits?linkId="+url.QueryEscape(uLinkID)+"&limit=50", cookieAdmin, nil, nil))
	pk := M(visRes["peakSummary"].(map[string]any))
	gs := M(visRes["geoStatus"].(map[string]any))
	gList := visRes["geoSummary"].([]any)
	if pk["totalVisits"] != float64(5) || pk.s("peakMinute") != "2026-12-27T10:15:00Z" || pk["peakCount"] != float64(4) || pk.b("writeSideCoalescingEnabled") {
		t.Fatalf("unexpected A3 peakSummary: %v", pk)
	}
	if gs.b("available") || gs.s("source") != "none" || len(gList) != 1 || M(gList[0].(map[string]any)).s("region") != "unknown" || M(gList[0].(map[string]any))["count"] != float64(5) {
		t.Fatalf("unexpected A3 geoStatus/geoSummary: gs=%v list=%v", gs, gList)
	}
	visItems := visRes["items"].([]any)
	for _, raw := range visItems {
		if M(raw.(map[string]any)).s("region") != "unknown" {
			t.Fatalf("expected region=unknown on visit row, got %v", raw)
		}
	}
	csvRec := callDrive("GET", "/api/v1/admin/visits/export?linkId="+url.QueryEscape(uLinkID), cookieSuper, nil, nil)
	csvRows, err := csv.NewReader(strings.NewReader(csvRec.Body.String())).ReadAll()
	if err != nil || len(csvRows) != 6 || csvRows[0][10] != "region" || csvRows[1][10] != "unknown" {
		t.Fatalf("unexpected admin visits CSV region column err=%v rows=%v", err, csvRows)
	}
	ownVisits := decodeJSON(t, callDrive("GET", "/api/v1/links/"+uLinkID+"/visits", cookieUser, nil, nil))
	ownGeo := M(ownVisits["geoStatus"].(map[string]any))
	if ownGeo.b("available") || ownGeo.s("source") != "none" || ownGeo.s("reason") != "no_admitted_offline_geoip_db" {
		t.Fatalf("unexpected owner visits geoStatus: %v", ownGeo)
	}
	for _, raw := range ownVisits["items"].([]any) {
		if M(raw.(map[string]any)).s("region") != "unknown" {
			t.Fatalf("expected region=unknown on owner visit row, got %v", raw)
		}
	}
	ownCSV := callDrive("GET", "/api/v1/links/"+uLinkID+"/visits/export", cookieUser, nil, nil)
	ownRows, err := csv.NewReader(strings.NewReader(ownCSV.Body.String())).ReadAll()
	if err != nil || len(ownRows) != 6 || ownRows[0][7] != "region" || ownRows[1][7] != "unknown" {
		t.Fatalf("unexpected owner visits CSV region column err=%v rows=%v", err, ownRows)
	}

	// 7. AUTH-06 U7 GET /sessions offline geo missing-DB degradation & self-only permission isolation (no extra IP logging).
	if r := callDrive("GET", "/api/v1/sessions", "", nil, nil); r.Code != 401 {
		t.Fatalf("unauthenticated GET /sessions expected 401, got %d", r.Code)
	}
	sessRes := decodeJSON(t, callDrive("GET", "/api/v1/sessions", cookieUser, nil, nil))
	sessGeo := M(sessRes["geoStatus"].(map[string]any))
	if sessGeo.b("available") || sessGeo.s("source") != "none" || sessGeo.s("reason") != "no_admitted_offline_geoip_db" {
		t.Fatalf("unexpected GET /sessions geoStatus: %v", sessGeo)
	}
	sessItems := sessRes["items"].([]any)
	if len(sessItems) != 1 {
		t.Fatalf("GET /sessions must return only caller's active sessions (expected 1, got %d): %v", len(sessItems), sessItems)
	}
	sessRow := M(sessItems[0].(map[string]any))
	if !sessRow.b("current") || sessRow.s("region") != "unknown" || sessRow.has("ip") {
		t.Fatalf("unexpected GET /sessions row (expected current=true, region=unknown, no extra ip): %v", sessRow)
	}
}

func TestTrustedLocalProxyVisitorIsolationAndStats(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	cookieSuper := seedUserSession(d, "px-super", "superadmin", 64<<20)
	cookieUser := seedUserSession(d, "px-user", "user", 64<<20)
	up, ct := multipartBody(t, "", "proxy-doc.txt", []byte("synthetic proxy visitor payload"))
	fileID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieUser, up, map[string]string{"Content-Type": ct})).s("id")

	pubLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, fileID)), jsonHdr))
	pubLinkID, pubTok := pubLink.s("id"), pubLink.s("token")
	sharePW := "ProxyLock#2026"
	pwLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"password":%q}`, fileID, sharePW)), jsonHdr))
	pwLinkID, pwTok := pwLink.s("id"), pwLink.s("token")

	callAs := func(remote, method, target, sessCookie, linkCookie string, body io.Reader, xff []string, extra map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:8080"+target, body)
		req.RemoteAddr = remote
		if method != "GET" && method != "HEAD" && method != "OPTIONS" {
			req.Header.Set("Origin", "http://127.0.0.1:8080")
		}
		for _, v := range xff {
			req.Header.Add("X-Forwarded-For", v)
		}
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		if sessCookie != "" {
			req.AddCookie(&http.Cookie{Name: "drive", Value: sessCookie})
		}
		if linkCookie != "" {
			req.AddCookie(&http.Cookie{Name: "link", Value: linkCookie})
		}
		rec := httptest.NewRecorder()
		serve(rec, req)
		return rec
	}

	// 1. Default direct mode (DRIVE_TRUST_LOCAL_PROXY unset): ignore X-Forwarded-For even from loopback.
	t.Setenv("DRIVE_TRUST_LOCAL_PROXY", "")
	diagOff := decodeJSON(t, callAs("127.0.0.1:41001", "GET", "/api/v1/admin/diagnose?check=headers", cookieSuper, "", nil, []string{"198.51.100.9"}, nil))
	if diagOff.s("remoteAddr") != "127.0.0.1" || diagOff.s("clientIp") != "127.0.0.1" || diagOff.b("trustedProxyConfigured") || diagOff.s("trustedProxyScope") != "none" || diagOff.b("clientIpFromProxy") {
		t.Fatalf("direct default diagnose mismatch: %v", diagOff)
	}
	if r := callAs("127.0.0.1:41001", "GET", "/api/v1/public/"+pubTok, "", "", nil, []string{"198.51.100.9"}, nil); r.Code != 200 {
		t.Fatalf("direct default public view expected 200, got %d", r.Code)
	}

	// 2. Enable in-stack loopback proxy trust (DRIVE_TRUST_LOCAL_PROXY=1).
	t.Setenv("DRIVE_TRUST_LOCAL_PROXY", "1")
	for _, name := range ignoredEnvSwitches() {
		if name == "DRIVE_TRUST_LOCAL_PROXY" {
			t.Fatal("DRIVE_TRUST_LOCAL_PROXY must be recognized in knownDriveEnv")
		}
	}
	diagOn := decodeJSON(t, callAs("127.0.0.1:41002", "GET", "/api/v1/admin/diagnose?check=headers", cookieSuper, "", nil, []string{"203.0.113.10"}, nil))
	if diagOn.s("remoteAddr") != "127.0.0.1" || diagOn.s("clientIp") != "203.0.113.10" || !diagOn.b("trustedProxyConfigured") || diagOn.s("trustedProxyScope") != "local_loopback_only" || !diagOn.b("clientIpFromProxy") || diagOn.b("ambiguousForwarded") || diagOn.b("forwardedForInvalid") {
		t.Fatalf("trusted local proxy diagnose mismatch: %v", diagOn)
	}

	// 3. Same-proxy visitor isolation & exact LNK-04 timing (failure #20 activates lock + 403; attempt #21 first returns 423 + wait time).
	d.rows("delete from notifications where uid='px-user'")
	for i := 1; i <= 5; i++ {
		r := callAs("127.0.0.1:42001", "POST", "/api/v1/public/"+pwTok+"/unlock", "", "", strings.NewReader(`{"password":"wrong"}`), []string{"198.51.100.20"}, jsonHdr)
		if r.Code != 403 || decodeJSON(t, r).s("code") == "challenge_required" {
			t.Fatalf("proxied attempt %d expected plain 403, got %d %s", i, r.Code, r.Body.String())
		}
	}
	r6 := callAs("127.0.0.1:42002", "POST", "/api/v1/public/"+pwTok+"/unlock", "", "", strings.NewReader(`{"password":"wrong"}`), []string{"198.51.100.20"}, jsonHdr)
	if r6.Code != 403 || decodeJSON(t, r6).s("code") != "challenge_required" {
		t.Fatalf("proxied attempt 6 without captcha expected 403 challenge_required, got %d %s", r6.Code, r6.Body.String())
	}
	for i := 6; i <= 20; i++ {
		nonce := fmt.Sprintf("px-unlock-nonce-%d", i)
		ans := "WXYZ"
		d.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'image','unlock',$2,now()+interval '2 minutes')", digest(nonce), digest(nonce+ans))
		r := callAs("127.0.0.1:42003", "POST", "/api/v1/public/"+pwTok+"/unlock", "", "", strings.NewReader(fmt.Sprintf(`{"password":"wrong","nonce":%q,"answer":%q}`, nonce, ans)), []string{"198.51.100.20"}, jsonHdr)
		if r.Code != 403 {
			t.Fatalf("proxied attempt %d expected 403 (lock activates on 20th; 423 starts at 21st), got %d %s", i, r.Code, r.Body.String())
		}
	}
	if d.one("select count(*) n from notifications where uid='px-user' and message like '%暂时锁定%'").n("n") != 1 {
		t.Fatal("expected single owner notification upon 20th failure lock activation")
	}
	if d.one("select count(*) n from audit where action='share-password-lock' and target=$1", pwLinkID).n("n") != 1 {
		t.Fatal("expected share-password-lock audit entry upon 20th failure")
	}
	r21 := callAs("127.0.0.1:42004", "POST", "/api/v1/public/"+pwTok+"/unlock", "", "", strings.NewReader(`{"password":"wrong"}`), []string{"198.51.100.20"}, jsonHdr)
	if r21.Code != 423 || r21.Header().Get("Retry-After") == "" {
		t.Fatalf("proxied attempt 21 expected 423 with Retry-After, got %d hdr=%v body=%s", r21.Code, r21.Header(), r21.Body.String())
	}
	r21Data := decodeJSON(t, r21)
	sec, ok := r21Data["retryAfterSeconds"].(float64)
	if r21Data.s("code") != "share_locked" || !ok || sec < 1 || sec > 900 {
		t.Fatalf("unexpected proxied 423 payload: %v", r21Data)
	}
	if d.one("select count(*) n from notifications where uid='px-user' and message like '%暂时锁定%'").n("n") != 1 {
		t.Fatal("attempt 21 must not duplicate owner lock notification")
	}
	// Distinct visitor behind SAME 127.0.0.1 proxy (both another subnet and same /24 IPv4 LAN, plus IPv6 via ::1) remain unlocked.
	for _, xffIP := range []string{"203.0.113.10", "198.51.100.21"} {
		if r := callAs("127.0.0.1:42005", "POST", "/api/v1/public/"+pwTok+"/unlock", "", "", strings.NewReader(fmt.Sprintf(`{"password":%q}`, sharePW)), []string{xffIP}, jsonHdr); r.Code != 204 {
			t.Fatalf("unrelated visitor %s behind same proxy expected 204 unlock, got %d %s", xffIP, r.Code, r.Body.String())
		}
	}
	if r := callAs("[::1]:42006", "POST", "/api/v1/public/"+pwTok+"/unlock", "", "", strings.NewReader(fmt.Sprintf(`{"password":%q}`, sharePW)), []string{"2001:db8:abcd:1234::5"}, jsonHdr); r.Code != 204 {
		t.Fatalf("IPv6 visitor via ::1 proxy expected 204 unlock, got %d %s", r.Code, r.Body.String())
	}

	// 4. A3 visit logs, IP truncation, CSV consistency, and rejection of external/multi-value X-Forwarded-For.
	if r := callAs("127.0.0.1:41002", "GET", "/api/v1/public/"+pubTok, "", "", nil, []string{"203.0.113.10"}, nil); r.Code != 200 {
		t.Fatalf("proxied pre-truncation view expected 200, got %d", r.Code)
	}
	linkCfg := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"truncateIp":true}}`, int64(linkCfg["version"].(float64)))), jsonHdr); r.Code != 200 {
		t.Fatalf("enable links.truncateIp expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callAs("127.0.0.1:41003", "GET", "/api/v1/public/"+pubTok, "", "", nil, []string{"203.0.113.55"}, nil); r.Code != 200 {
		t.Fatalf("proxied truncated IPv4 view expected 200, got %d", r.Code)
	}
	if r := callAs("[::1]:41004", "GET", "/api/v1/public/"+pubTok, "", "", nil, []string{"2001:db8:abcd:1234::5"}, nil); r.Code != 200 {
		t.Fatalf("proxied truncated IPv6 view expected 200, got %d", r.Code)
	}
	// Non-loopback external peer MUST NOT be trusted even when DRIVE_TRUST_LOCAL_PROXY=1.
	diagExt := decodeJSON(t, callAs("192.0.2.5:50001", "GET", "/api/v1/admin/diagnose?check=headers", cookieSuper, "", nil, []string{"10.0.0.99"}, nil))
	if diagExt.s("clientIp") != "192.0.2.5" || diagExt.b("clientIpFromProxy") {
		t.Fatalf("external non-loopback peer must not be trusted: %v", diagExt)
	}
	if r := callAs("192.0.2.5:50001", "GET", "/api/v1/public/"+pubTok, "", "", nil, []string{"10.0.0.99"}, nil); r.Code != 200 {
		t.Fatalf("external peer view expected 200, got %d", r.Code)
	}
	// Comma-chained and multi-line X-Forwarded-For from loopback MUST be rejected (fall back to 127.0.0.1).
	diagComma := decodeJSON(t, callAs("127.0.0.1:50002", "GET", "/api/v1/admin/diagnose?check=headers", cookieSuper, "", nil, []string{"10.0.0.88, 203.0.113.99"}, nil))
	if diagComma.s("clientIp") != "127.0.0.1" || diagComma.b("clientIpFromProxy") || !diagComma.b("forwardedForInvalid") || !diagComma.b("ambiguousForwarded") {
		t.Fatalf("comma-chained XFF must fall back to loopback peer and flag invalid: %v", diagComma)
	}
	diagMulti := decodeJSON(t, callAs("127.0.0.1:50003", "GET", "/api/v1/admin/diagnose?check=headers", cookieSuper, "", nil, []string{"10.0.0.77", "203.0.113.77"}, nil))
	if diagMulti.s("clientIp") != "127.0.0.1" || diagMulti.b("clientIpFromProxy") || !diagMulti.b("forwardedForInvalid") || !diagMulti.b("ambiguousForwarded") {
		t.Fatalf("multi-header XFF must fall back to loopback peer and flag invalid: %v", diagMulti)
	}
	if r := callAs("127.0.0.1:50002", "GET", "/api/v1/public/"+pubTok, "", "", nil, []string{"10.0.0.88, 203.0.113.99"}, nil); r.Code != 200 {
		t.Fatalf("comma-chained XFF view expected 200, got %d", r.Code)
	}

	visItems := decodeJSON(t, callDrive("GET", "/api/v1/admin/visits?linkId="+url.QueryEscape(pubLinkID)+"&limit=20", cookieSuper, nil, nil))["items"].([]any)
	wantIPs := []string{"127.0.0.0/24", "192.0.2.0/24", "2001:db8:abcd::/48", "203.0.113.0/24", "203.0.113.10", "127.0.0.1"}
	if len(visItems) != len(wantIPs) {
		t.Fatalf("expected %d visits on pubLink, got %d: %v", len(wantIPs), len(visItems), visItems)
	}
	csvRec := callDrive("GET", "/api/v1/admin/visits/export?linkId="+url.QueryEscape(pubLinkID), cookieSuper, nil, nil)
	csvRows, err := csv.NewReader(strings.NewReader(csvRec.Body.String())).ReadAll()
	if err != nil || len(csvRows) != len(wantIPs)+1 {
		t.Fatalf("proxy visits CSV mismatch err=%v rows=%d", err, len(csvRows))
	}
	for i, want := range wantIPs {
		got := M(visItems[i].(map[string]any)).s("ip")
		if got != want || csvRows[i+1][7] != want {
			t.Fatalf("visit[%d] expected IP %q in UI and CSV, got ui=%q csv=%q", i, want, got, csvRows[i+1][7])
		}
	}

	// 5. Audit IP under trusted local proxy respects audit.truncateIp (use fresh /24 subnet unaffected by step 3 peer count).
	audCfg := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/audit", cookieSuper, nil, nil))
	if r := callAs("127.0.0.1:41010", "PATCH", "/api/v1/admin/settings/audit", cookieSuper, "", strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"truncateIp":true}}`, int64(audCfg["version"].(float64)))), []string{"203.0.113.33"}, jsonHdr); r.Code != 200 {
		t.Fatalf("enable audit.truncateIp expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callAs("127.0.0.1:41011", "POST", "/api/v1/login", "", "", strings.NewReader(`{"username":"px-user","password":"WrongPassword-123!"}`), []string{"203.0.113.44"}, jsonHdr); r.Code != 401 {
		t.Fatalf("proxied failed login expected 401, got %d %s", r.Code, r.Body.String())
	}
	audItems := decodeJSON(t, callDrive("GET", "/api/v1/admin/audit?action=authentication-failed&limit=5", cookieSuper, nil, nil))["items"].([]any)
	if len(audItems) == 0 || M(audItems[0].(map[string]any)).s("ip") != "203.0.113.0/24" {
		t.Fatalf("expected truncated proxied audit IP 203.0.113.0/24, got %v", audItems)
	}
}

func TestLegalScheduledPublishHistoryAndTermsConsent(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Verify pages_002.sql migration registered at storage_revision=14 and idempotent.
	if d.one("select v from storage_revision where v=14") == nil {
		t.Fatal("expected storage_revision=14 for pages_002.sql")
	}
	d.rows("BEGIN")
	d.pagesSchema()
	d.rows("COMMIT")

	cookieSuper := seedUserSession(d, "leg-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "leg-admin", "admin", 64<<20)
	cookieLegacy := seedUserSession(d, "leg-legacy", "user", 64<<20)

	// Legacy & admin-created accounts must keep acceptedTermsVersion unset (never inferred).
	adminMade := decodeJSON(t, callDrive("POST", "/api/v1/admin/users", cookieSuper, strings.NewReader(`{"username":"leg-adm-user","password":"ValidPass#2026","role":"user"}`), jsonHdr))
	if adminMade.has("acceptedTermsVersion") || adminMade.has("acceptedTermsAt") {
		t.Fatalf("admin-created user must not fabricate terms consent: %v", adminMade)
	}
	legMe := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieLegacy, nil, nil))
	if legMe.has("acceptedTermsVersion") || legMe.has("acceptedTermsAt") {
		t.Fatalf("legacy user must not infer terms consent: %v", legMe)
	}

	// Enable public registration without approval to test public + invite signup consent recording.
	authCfg := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/auth", cookieSuper, nil, nil))
	if r := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"registration":true,"approval":false}}`, int64(authCfg["version"].(float64)))), jsonHdr); r.Code != 200 {
		t.Fatalf("enable registration expected 200, got %d %s", r.Code, r.Body.String())
	}
	regUser := func(username, invite, termsLang string, termsVer int64) M {
		nonce := "reg-nonce-" + username
		ans := "ABCD"
		d.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'image','register',$2,now()+interval '2 minutes')", digest(nonce), digest(nonce+ans))
		payload := M{"username": username, "password": "ValidPass#2026", "nonce": nonce, "answer": ans, "termsLang": termsLang, "termsVersion": termsVer}
		if invite != "" {
			payload["invite"] = invite
		}
		rec := callDrive("POST", "/api/v1/register", "", strings.NewReader(jsonStr(payload)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("register %s expected 200, got %d %s", username, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}

	// 2. Public registration before formal terms publish records version=0 (built-in generic notice) + actual time + language.
	uV0 := regUser("reg-v0", "", "ja", 0)
	if !uV0.has("acceptedTermsVersion") || uV0["acceptedTermsVersion"] != float64(0) || uV0.s("acceptedTermsLang") != "ja" || uV0.s("acceptedTermsAt") == "" {
		t.Fatalf("pre-publish signup consent mismatch: %v", uV0)
	}

	// 3. Immediate publish of terms v1 -> immutable page_versions row -> public history & invite registration records v1.
	pub1 := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(`{"titles":{"zh":"服务条款","en":"Terms of Service"},"bodies":{"zh":"第一版条款正文","en":"Terms v1 body"},"version":0,"notify":false}`), jsonHdr)
	if pub1.Code != 200 || decodeJSON(t, pub1)["version"] != float64(1) {
		t.Fatalf("publish terms v1 expected 200 v1, got %d %s", pub1.Code, pub1.Body.String())
	}
	// Published page_versions row must be immutable at DB trigger level.
	mutBlocked := false
	func() {
		defer func() {
			if recover() != nil {
				mutBlocked = true
			}
		}()
		d.rows("update page_versions set body='tampered' where slug='terms' and version=1")
	}()
	if !mutBlocked {
		t.Fatal("expected DB immutability trigger to block UPDATE on published page_versions")
	}
	// about/operator do not expose public version history or accept scheduled effectiveAt.
	if r := callDrive("GET", "/api/v1/pages/about/history", "", nil, nil); r.Code != 404 {
		t.Fatalf("about/history expected 404, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/pages/operator/history", "", nil, nil); r.Code != 404 {
		t.Fatalf("operator/history expected 404, got %d", r.Code)
	}
	futureISO := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	if r := callDrive("PUT", "/api/v1/admin/pages/about", cookieSuper, strings.NewReader(fmt.Sprintf(`{"titles":{"zh":"关于"},"bodies":{"zh":"正文"},"version":0,"effectiveAt":%q}`, futureISO)), jsonHdr); r.Code != 400 {
		t.Fatalf("scheduling about expected 400, got %d", r.Code)
	}
	if r := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(`{"titles":{"zh":"条款"},"bodies":{"zh":"过去时间"},"version":1,"effectiveAt":"2020-01-01T00:00:00Z"}`), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "invalid_effective_at" {
		t.Fatalf("past effectiveAt expected 400 invalid_effective_at, got %d %s", r.Code, r.Body.String())
	}

	// Invite registration records currently effective v1.
	invTok := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, strings.NewReader(`{}`), jsonHdr)).s("token")
	uV1 := regUser("reg-v1", invTok, "en", 1)
	if uV1["acceptedTermsVersion"] != float64(1) || uV1.s("acceptedTermsLang") != "en" || uV1.s("acceptedTermsAt") == "" {
		t.Fatalf("invite signup during v1 expected acceptedTermsVersion=1, got %v", uV1)
	}

	// 4. Schedule future terms v2: zero leak on public/history/ordinary-admin, live v1 preserved, signup still records v1 & actual time.
	d.rows("delete from notifications")
	schedBody := fmt.Sprintf(`{"titles":{"zh":"服务条款 v2","en":"Terms v2"},"bodies":{"zh":"FUTURE_V2_SECRET_ZH","en":"FUTURE_V2_SECRET_EN"},"version":1,"notify":true,"effectiveAt":%q}`, futureISO)
	sc1 := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(schedBody), jsonHdr)
	if sc1.Code != 200 {
		t.Fatalf("schedule terms v2 expected 200, got %d %s", sc1.Code, sc1.Body.String())
	}
	sc1Data := decodeJSON(t, sc1)
	if sc1Data["version"] != float64(1) || sc1Data["scheduled"] == nil || M(sc1Data["scheduled"].(map[string]any))["version"] != float64(2) {
		t.Fatalf("scheduled admin view mismatch: %v", sc1Data)
	}
	// Public /pages/terms shows live v1 + upcoming date ONLY (zero unreleased text).
	pubWhileSched := callDrive("GET", "/api/v1/pages/terms", "", nil, nil)
	if pubWhileSched.Code != 200 || strings.Contains(pubWhileSched.Body.String(), "FUTURE_V2_SECRET") {
		t.Fatalf("public /pages/terms leaked scheduled body: %d %s", pubWhileSched.Code, pubWhileSched.Body.String())
	}
	pubWhileData := decodeJSON(t, pubWhileSched)
	if pubWhileData["version"] != float64(1) || pubWhileData["upcoming"] == nil || M(pubWhileData["upcoming"].(map[string]any))["version"] != float64(2) {
		t.Fatalf("public upcoming metadata mismatch: %v", pubWhileData)
	}
	// Public history & version endpoint MUST NOT leak scheduled v2.
	histWhile := callDrive("GET", "/api/v1/pages/terms/history", "", nil, nil)
	if histWhile.Code != 200 || strings.Contains(histWhile.Body.String(), "FUTURE_V2_SECRET") || len(decodeJSON(t, histWhile)["items"].([]any)) != 1 {
		t.Fatalf("public history leaked scheduled version: %d %s", histWhile.Code, histWhile.Body.String())
	}
	if r := callDrive("GET", "/api/v1/pages/terms/versions/2", "", nil, nil); r.Code != 404 {
		t.Fatalf("unreleased scheduled version 2 expected 404, got %d %s", r.Code, r.Body.String())
	}
	// Ordinary admin MUST NOT see unreleased scheduled body.
	admWhile := callDrive("GET", "/api/v1/admin/pages/terms", cookieAdmin, nil, nil)
	if admWhile.Code != 200 || strings.Contains(admWhile.Body.String(), "FUTURE_V2_SECRET") || decodeJSON(t, admWhile)["scheduled"] != nil {
		t.Fatalf("ordinary admin must not see unreleased scheduled body: %s", admWhile.Body.String())
	}
	if d.one("select count(*) n from notifications where message like '%新版本已生效%'").n("n") != 0 {
		t.Fatal("scheduling future version must not notify users before effective time")
	}
	// Duplicate schedule or immediate publish while scheduled returns 409 scheduled_exists.
	if r := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(`{"titles":{"zh":"冲突"},"bodies":{"zh":"冲突"},"version":1}`), jsonHdr); r.Code != 409 || decodeJSON(t, r).s("code") != "scheduled_exists" {
		t.Fatalf("publish while scheduled expected 409 scheduled_exists, got %d %s", r.Code, r.Body.String())
	}
	// Registration while v2 is scheduled still records v1 AND actual signup time (before scheduled effectiveAt).
	uDuringSched := regUser("reg-during-sched", "", "zh", 1)
	if uDuringSched["acceptedTermsVersion"] != float64(1) {
		t.Fatalf("signup during pending v2 must record effective v1, got %v", uDuringSched)
	}
	accAt, err := time.Parse(time.RFC3339Nano, uDuringSched.s("acceptedTermsAt"))
	schedAt, err2 := time.Parse(time.RFC3339, futureISO)
	if err != nil || err2 != nil || !accAt.Before(schedAt) {
		t.Fatalf("acceptedTermsAt must record actual signup time (not future effectiveAt): acc=%v sched=%v err=%v/%v", accAt, schedAt, err, err2)
	}

	// Cancel schedule (ordinary admin forbidden; superadmin succeeds -> 204), then reschedule v2 cleanly with no version gap.
	if r := callDrive("DELETE", "/api/v1/admin/pages/terms/schedule", cookieAdmin, nil, nil); r.Code != 403 {
		t.Fatalf("ordinary admin cancel schedule expected 403, got %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/admin/pages/terms/schedule", cookieSuper, nil, nil); r.Code != 204 {
		t.Fatalf("superadmin cancel schedule expected 204, got %d %s", r.Code, r.Body.String())
	}
	if decodeJSON(t, callDrive("GET", "/api/v1/pages/terms", "", nil, nil)).has("upcoming") {
		t.Fatal("cancelled schedule must clear public upcoming banner")
	}
	if r := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(schedBody), jsonHdr); r.Code != 200 || M(decodeJSON(t, r)["scheduled"].(map[string]any))["version"] != float64(2) {
		t.Fatalf("reschedule after cancel expected clean v2, got %d %s", r.Code, r.Body.String())
	}
	// Save a newer unpublished private draft for v3; activating v2 must preserve it without leaking publicly.
	if r := callDrive("PATCH", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(`{"titles":{"zh":"v3草稿"},"bodies":{"zh":"PRIVATE_V3_DRAFT"}}`), jsonHdr); r.Code != 200 {
		t.Fatalf("draft while scheduled expected 200, got %d", r.Code)
	}

	// 5. Simulate reaching scheduled effective_at -> automatic activation, single notification, immutable history [v2, v1], no forced re-consent.
	d.rows("update page_versions set effective_at=now()-interval '2 seconds' where slug='terms' and state='scheduled'")
	pubAfterDue := callDrive("GET", "/api/v1/pages/terms?lang=en", "", nil, nil)
	if pubAfterDue.Code != 200 || strings.Contains(pubAfterDue.Body.String(), "PRIVATE_V3_DRAFT") {
		t.Fatalf("activated /pages/terms failed or leaked private draft: %d %s", pubAfterDue.Code, pubAfterDue.Body.String())
	}
	afterData := decodeJSON(t, pubAfterDue)
	if afterData["version"] != float64(2) || afterData.s("body") != "FUTURE_V2_SECRET_EN" || afterData.has("upcoming") || afterData["historyCount"] != float64(2) {
		t.Fatalf("scheduled activation mismatch: %v", afterData)
	}
	// Repeated worker activation is strictly idempotent (zero duplicate notifications).
	d.rows("BEGIN")
	d.rows("select pg_advisory_xact_lock(915277)")
	if extraAct := d.activateDueScheduledPages(); extraAct != 0 {
		t.Fatalf("expected 0 extra activations on second pass, got %d", extraAct)
	}
	d.rows("COMMIT")
	if d.one("select count(*) n from notifications where uid=$1 and message like '%新版本已生效%'", uV1.s("id")).n("n") != 1 {
		t.Fatal("expected exactly 1 in-app activation notification for existing user")
	}
	if decodeJSON(t, callDrive("GET", "/api/v1/admin/pages/terms", cookieSuper, nil, nil))["draft"] == nil {
		t.Fatal("activating scheduled v2 must preserve newer private v3 draft")
	}
	// Public history now lists [v2, v1], and v1 remains verbatim accessible.
	histAfter := decodeJSON(t, callDrive("GET", "/api/v1/pages/terms/history", "", nil, nil))["items"].([]any)
	if len(histAfter) != 2 || M(histAfter[0].(map[string]any))["version"] != float64(2) || M(histAfter[1].(map[string]any))["version"] != float64(1) {
		t.Fatalf("unexpected public history after v2 activation: %v", histAfter)
	}
	v1Arch := decodeJSON(t, callDrive("GET", "/api/v1/pages/terms/versions/1?lang=zh", "", nil, nil))
	if v1Arch["version"] != float64(1) || v1Arch.s("body") != "第一版条款正文" || v1Arch.b("isCurrent") {
		t.Fatalf("archived v1 mismatch: %v", v1Arch)
	}
	// Existing v1 user keeps acceptedTermsVersion=1 and can still log in freely (no forced re-consent or account lock).
	loginV1 := callDrive("POST", "/api/v1/login", "", strings.NewReader(`{"username":"reg-v1","password":"ValidPass#2026"}`), jsonHdr)
	if loginV1.Code != 200 || decodeJSON(t, loginV1)["acceptedTermsVersion"] != float64(1) {
		t.Fatalf("existing v1 user login must remain unobstructed with original version=1, got %d %s", loginV1.Code, loginV1.Body.String())
	}
	// New user registering after v2 activation records acceptedTermsVersion=2.
	uV2 := regUser("reg-v2", "", "zh", 2)
	if uV2["acceptedTermsVersion"] != float64(2) || uV2.s("acceptedTermsLang") != "zh" {
		t.Fatalf("post-v2 signup expected acceptedTermsVersion=2, got %v", uV2)
	}

	// 6. Snapshot & restore preserves page_versions and accepted_terms_* faithfully without fabricating legacy consent.
	bkDir := filepath.Join(t.TempDir(), "bk-legv14")
	if err := os.MkdirAll(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_BACKUP", bkDir)
	d.rows("BEGIN")
	d.snapshot("snaplegv14")
	d.rows("COMMIT")
	if inspectSnapshot("snaplegv14", nil, "") < 0 {
		t.Fatal("inspectSnapshot snaplegv14 failed")
	}
	// Legacy pre-v14 user snapshot row missing accepted_terms_* normalizes accepted_terms_lang="" without inferring version.
	legSnap := filepath.Join(bkDir, "snapuserv13")
	if err := os.MkdirAll(legSnap, 0700); err != nil {
		t.Fatal(err)
	}
	legUserLine := seal(jsonStr(M{"Table": "users", "Row": M{"id": "old-u1", "username": "old-u1", "display_name": "Old", "email": "", "verified": false, "password": "x", "role": "user", "status": "active", "quota": 1024, "preferences": M{}, "totp": "", "last_step": -1, "recovery": []any{}, "created": "2026-12-01T00:00:00Z"}})) + "\n"
	if err := os.WriteFile(filepath.Join(legSnap, "manifest"), []byte(legUserLine), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legSnap, "seal"), []byte(seal("snapuserv13:"+fmt.Sprintf("%x", sha256.Sum256([]byte(legUserLine))))), 0600); err != nil {
		t.Fatal(err)
	}
	var normUser M
	inspectSnapshotAssets("snapuserv13", func(r snapshotRow) { normUser = M(decode(r.Row).(map[string]any)) }, "")
	if !normUser.has("accepted_terms_lang") || normUser.s("accepted_terms_lang") != "" || normUser.has("accepted_terms_version") {
		t.Fatalf("legacy user snapshot normalization must keep accepted_terms_version absent and lang empty: %v", normUser)
	}

	// Restore snaplegv14 into simulated empty DB and verify page_versions + users consent fidelity.
	d.rows("truncate users, files, blobs, packs, pack_entries, packed_staging, garbage, uploads, upload_receipts, versions, favorites, recent, shares, links, link_ranges, visits, traffic, changes, audit, history, notifications, sessions, challenges, login_attempts, identities, protocol_rules, site_assets, pages, page_versions cascade")
	d.rows("BEGIN")
	d.restoreSnapshot("snaplegv14")
	d.rows("COMMIT")
	if d.one("select count(*) n from page_versions where slug='terms' and state='published'").n("n") != 2 {
		t.Fatal("restored snapshot must retain both immutable published terms versions")
	}
	if d.one("select accepted_terms_version from users where id='leg-legacy'").has("accepted_terms_version") {
		t.Fatal("restored legacy user must still have NULL accepted_terms_version")
	}
	if d.one("select accepted_terms_version from users where username='reg-v2'").n("accepted_terms_version") != 2 {
		t.Fatal("restored reg-v2 user must preserve accepted_terms_version=2")
	}
}

func TestRegisterTermsVersionChangeConsistency(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	cookieSuper := seedUserSession(d, "tvc-super", "superadmin", 64<<20)
	setPublicReg := func(enabled bool) {
		cfg := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/auth", cookieSuper, nil, nil))
		body := fmt.Sprintf(`{"version":%d,"values":{"registration":%v,"approval":false}}`, int64(cfg["version"].(float64)), enabled)
		if r := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, strings.NewReader(body), jsonHdr); r.Code != 200 {
			t.Fatalf("set registration=%v expected 200, got %d %s", enabled, r.Code, r.Body.String())
		}
	}
	setPublicReg(true)

	seedCaptcha := func(tag string) (string, string) {
		nonce := "tvc-nonce-" + tag
		ans := "WXYZ"
		d.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'image','register',$2,now()+interval '2 minutes')", digest(nonce), digest(nonce+ans))
		return nonce, ans
	}
	postRegister := func(payload M, withCaptcha string) *httptest.ResponseRecorder {
		p := M{}
		for k, v := range payload {
			p[k] = v
		}
		if withCaptcha != "" {
			nonce, ans := seedCaptcha(withCaptcha)
			p["nonce"] = nonce
			p["answer"] = ans
		}
		return callDrive("POST", "/api/v1/register", "", strings.NewReader(jsonStr(p)), jsonHdr)
	}

	// 1. Pre-publish baseline: GET /site exposes termsVersion=0; malformed/missing termsVersion rejected without creating user.
	if s := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil)); s["termsVersion"] != float64(0) {
		t.Fatalf("GET /site pre-publish expected termsVersion=0, got %v", s["termsVersion"])
	}
	for _, badBody := range []string{
		`{"username":"bad-neg","password":"ValidPass#2026","termsVersion":-1}`,
		`{"username":"bad-str","password":"ValidPass#2026","termsVersion":"0"}`,
		`{"username":"bad-null","password":"ValidPass#2026","termsVersion":null}`,
	} {
		if r := callDrive("POST", "/api/v1/register", "", strings.NewReader(badBody), jsonHdr); r.Code != 400 {
			t.Fatalf("malformed termsVersion %s expected 400, got %d %s", badBody, r.Code, r.Body.String())
		}
	}
	if r := postRegister(M{"username": "missing-ver", "password": "ValidPass#2026", "termsLang": "zh"}, "miss-ver"); r.Code != 409 {
		t.Fatalf("omitted termsVersion expected 409 terms_updated, got %d %s", r.Code, r.Body.String())
	} else {
		body := decodeJSON(t, r)
		if body.s("code") != "terms_updated" || body["currentTermsVersion"] != float64(0) || body.has("submittedTermsVersion") {
			t.Fatalf("omitted termsVersion body mismatch: %v", body)
		}
	}
	if d.one("select id from users where username='missing-ver'") != nil {
		t.Fatal("omitted termsVersion must not create user")
	}

	// 2. Immediate publish v0 -> v1 during open public registration form: stale termsVersion=0 rejected both pre-captcha and post-captcha.
	if r := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(`{"titles":{"zh":"服务条款 v1","en":"Terms v1"},"bodies":{"zh":"条款一","en":"Terms one"},"version":0,"notify":false}`), jsonHdr); r.Code != 200 {
		t.Fatalf("publish terms v1 expected 200, got %d %s", r.Code, r.Body.String())
	}
	if s := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil)); s["termsVersion"] != float64(1) {
		t.Fatalf("GET /site after v1 expected termsVersion=1, got %v", s["termsVersion"])
	}
	// Pre-captcha check (no nonce) fails fast with 409 terms_updated so user does not waste captcha on stale terms.
	if r := postRegister(M{"username": "pub-v0-stale", "password": "ValidPass#2026", "termsVersion": 0, "termsLang": "en"}, ""); r.Code != 409 {
		t.Fatalf("pre-captcha stale v0 expected 409, got %d %s", r.Code, r.Body.String())
	} else if b := decodeJSON(t, r); b.s("code") != "terms_updated" || b["currentTermsVersion"] != float64(1) || b["submittedTermsVersion"] != float64(0) || b.s("effectiveAt") == "" {
		t.Fatalf("pre-captcha stale v0 response mismatch: %v", b)
	}
	// Post-captcha in-transaction check rejects stale v0 and creates no user.
	if r := postRegister(M{"username": "pub-v0-stale", "password": "ValidPass#2026", "termsVersion": 0, "termsLang": "en"}, "v0-stale"); r.Code != 409 {
		t.Fatalf("post-captcha stale v0 expected 409, got %d %s", r.Code, r.Body.String())
	} else if b := decodeJSON(t, r); b.s("code") != "terms_updated" || b["currentTermsVersion"] != float64(1) || b["submittedTermsVersion"] != float64(0) {
		t.Fatalf("post-captcha stale v0 response mismatch: %v", b)
	}
	if d.one("select id from users where username='pub-v0-stale'") != nil {
		t.Fatal("stale v0 registration must not create user")
	}
	// Explicit resubmission with confirmed termsVersion=1 succeeds.
	okV1 := postRegister(M{"username": "pub-v0-stale", "password": "ValidPass#2026", "termsVersion": 1, "termsLang": "en"}, "v1-ok")
	if okV1.Code != 200 {
		t.Fatalf("confirmed v1 registration expected 200, got %d %s", okV1.Code, okV1.Body.String())
	}
	if u := decodeJSON(t, okV1); u["acceptedTermsVersion"] != float64(1) || u.s("acceptedTermsLang") != "en" {
		t.Fatalf("confirmed v1 user consent mismatch: %v", u)
	}

	// 3. Scheduled v2: cannot be accepted early while still future; once effective_at <= now() (even before worker activates it),
	// submitting stale termsVersion=1 is rejected atomically without creating user or leaking duplicate notifications.
	futureISO := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	schedV2 := fmt.Sprintf(`{"titles":{"zh":"服务条款 v2"},"bodies":{"zh":"定时新版条款 v2"},"version":1,"notify":true,"effectiveAt":%q}`, futureISO)
	if r := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(schedV2), jsonHdr); r.Code != 200 {
		t.Fatalf("schedule v2 expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := postRegister(M{"username": "early-v2", "password": "ValidPass#2026", "termsVersion": 2, "termsLang": "zh"}, "early-v2"); r.Code != 409 {
		t.Fatalf("accepting future scheduled v2 early expected 409, got %d %s", r.Code, r.Body.String())
	} else if b := decodeJSON(t, r); b.s("code") != "terms_updated" || b["currentTermsVersion"] != float64(1) || b["submittedTermsVersion"] != float64(2) {
		t.Fatalf("future v2 mismatch response: %v", b)
	}
	d.rows("delete from notifications")
	d.rows("update page_versions set effective_at=now()-interval '2 seconds' where slug='terms' and state='scheduled'")
	// Submit with v1 right after scheduled v2 became due (worker has NOT run yet).
	if r := postRegister(M{"username": "pub-sched-race", "password": "ValidPass#2026", "termsVersion": 1, "termsLang": "zh"}, "sched-v1"); r.Code != 409 {
		t.Fatalf("stale v1 after due scheduled v2 expected 409, got %d %s", r.Code, r.Body.String())
	} else if b := decodeJSON(t, r); b.s("code") != "terms_updated" || b["currentTermsVersion"] != float64(2) || b["submittedTermsVersion"] != float64(1) {
		t.Fatalf("due scheduled v2 rejection mismatch: %v", b)
	}
	if d.one("select id from users where username='pub-sched-race'") != nil {
		t.Fatal("stale v1 after due scheduled v2 must not create user")
	}
	if d.one("select count(*) n from notifications where message like '%新版本已生效%'").n("n") != 0 {
		t.Fatal("rolled-back 409 registration must not commit premature activation notifications")
	}
	// Visitor views new terms (GET /pages/terms activates v2) and explicitly resubmits with termsVersion=2.
	if p2 := decodeJSON(t, callDrive("GET", "/api/v1/pages/terms", "", nil, nil)); p2["version"] != float64(2) {
		t.Fatalf("GET /pages/terms after due expected v2, got %v", p2)
	}
	okV2 := postRegister(M{"username": "pub-sched-race", "password": "ValidPass#2026", "termsVersion": 2, "termsLang": "zh"}, "sched-v2-ok")
	if okV2.Code != 200 || decodeJSON(t, okV2)["acceptedTermsVersion"] != float64(2) {
		t.Fatalf("resubmit with confirmed v2 expected 200 v2, got %d %s", okV2.Code, okV2.Body.String())
	}

	// 4. Invite registration with public registration closed:
	// (a) closed public registration still returns 403 even with stale termsVersion & no captcha;
	// (b) immediate publish v2 -> v3 rejects stale invite submit with 409 WITHOUT consuming invite token, allowing retry with v3;
	// (c) due scheduled v3 -> v4 rejects stale invite submit with 409 WITHOUT consuming invite token, and retry with v4 atomically activates v4 + creates user + consumes invite.
	setPublicReg(false)
	if r := postRegister(M{"username": "closed-pub", "password": "ValidPass#2026", "termsVersion": 0}, ""); r.Code != 403 {
		t.Fatalf("closed public registration with stale termsVersion expected 403, got %d %s", r.Code, r.Body.String())
	}

	invImmediate := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, strings.NewReader(`{}`), jsonHdr)).s("token")
	if r := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(`{"titles":{"zh":"服务条款 v3"},"bodies":{"zh":"立即发布 v3"},"version":2,"notify":false}`), jsonHdr); r.Code != 200 {
		t.Fatalf("publish terms v3 expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := postRegister(M{"username": "inv-imm-user", "password": "ValidPass#2026", "invite": invImmediate, "termsVersion": 2, "termsLang": "ja"}, "inv-imm-stale"); r.Code != 409 {
		t.Fatalf("invite submit with stale v2 after immediate v3 expected 409, got %d %s", r.Code, r.Body.String())
	} else if b := decodeJSON(t, r); b.s("code") != "terms_updated" || b["currentTermsVersion"] != float64(3) || b["submittedTermsVersion"] != float64(2) {
		t.Fatalf("invite immediate v3 mismatch response: %v", b)
	}
	if d.one("select id from users where username='inv-imm-user'") != nil {
		t.Fatal("stale invite submit must not create user")
	}
	if d.one("select subject from challenges where digest=$1 and purpose='invite'", digest(invImmediate)) == nil {
		t.Fatal("409 terms_updated must roll back and preserve single-use invite token")
	}
	okInvV3 := postRegister(M{"username": "inv-imm-user", "password": "ValidPass#2026", "invite": invImmediate, "termsVersion": 3, "termsLang": "ja"}, "inv-imm-ok")
	if okInvV3.Code != 200 {
		t.Fatalf("invite retry with confirmed v3 expected 200, got %d %s", okInvV3.Code, okInvV3.Body.String())
	}
	if u := decodeJSON(t, okInvV3); u["acceptedTermsVersion"] != float64(3) || u.s("acceptedTermsLang") != "ja" {
		t.Fatalf("invite confirmed v3 consent mismatch: %v", u)
	}
	if d.one("select subject from challenges where digest=$1 and purpose='invite'", digest(invImmediate)) != nil {
		t.Fatal("successful invite signup must consume invite token")
	}

	invSched := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, strings.NewReader(`{}`), jsonHdr)).s("token")
	schedV4 := fmt.Sprintf(`{"titles":{"zh":"服务条款 v4"},"bodies":{"zh":"定时发布 v4"},"version":3,"notify":false,"effectiveAt":%q}`, futureISO)
	if r := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(schedV4), jsonHdr); r.Code != 200 {
		t.Fatalf("schedule terms v4 expected 200, got %d %s", r.Code, r.Body.String())
	}
	d.rows("update page_versions set effective_at=now()-interval '2 seconds' where slug='terms' and state='scheduled'")
	if r := postRegister(M{"username": "inv-sched-user", "password": "ValidPass#2026", "invite": invSched, "termsVersion": 3, "termsLang": "en"}, "inv-sched-stale"); r.Code != 409 {
		t.Fatalf("invite submit with stale v3 after due scheduled v4 expected 409, got %d %s", r.Code, r.Body.String())
	} else if b := decodeJSON(t, r); b.s("code") != "terms_updated" || b["currentTermsVersion"] != float64(4) || b["submittedTermsVersion"] != float64(3) {
		t.Fatalf("invite scheduled v4 mismatch response: %v", b)
	}
	if d.one("select subject from challenges where digest=$1 and purpose='invite'", digest(invSched)) == nil {
		t.Fatal("409 on due scheduled v4 must preserve invite token")
	}
	// Retry directly with confirmed termsVersion=4 atomically activates due v4, consumes invite, and creates user with v4.
	okInvV4 := postRegister(M{"username": "inv-sched-user", "password": "ValidPass#2026", "invite": invSched, "termsVersion": 4, "termsLang": "en"}, "inv-sched-ok")
	if okInvV4.Code != 200 {
		t.Fatalf("invite retry with confirmed v4 expected 200, got %d %s", okInvV4.Code, okInvV4.Body.String())
	}
	if u := decodeJSON(t, okInvV4); u["acceptedTermsVersion"] != float64(4) || u.s("acceptedTermsLang") != "en" {
		t.Fatalf("invite confirmed v4 consent mismatch: %v", u)
	}
	if d.one("select version from pages where slug='terms'").n("version") != 4 {
		t.Fatal("atomic invite registration retry must commit due scheduled v4 activation")
	}
	if d.one("select subject from challenges where digest=$1 and purpose='invite'", digest(invSched)) != nil {
		t.Fatal("successful scheduled v4 invite signup must consume invite token")
	}
}

func TestAboutPageAndPerformanceSettingsClosure(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	cookieSuper := seedUserSession(d, "cls-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "cls-admin", "admin", 64<<20)

	// 1. About page fixed info: official GitHub URL only, AGPL-3.0-only, offline flags false, no source/download wording,
	// and UPD-03 per-language non-substitution (missing en keeps built-in instead of falling back to zh).
	pubAbout := callDrive("PUT", "/api/v1/admin/pages/about", cookieSuper, strings.NewReader(`{"titles":{"zh":"关于测试站"},"bodies":{"zh":"仅中文关于正文，联系{contact}。"},"version":0,"notify":false}`), jsonHdr)
	if pubAbout.Code != 200 {
		t.Fatalf("publish zh-only about expected 200, got %d %s", pubAbout.Code, pubAbout.Body.String())
	}
	zhAboutRec := callDrive("GET", "/api/v1/pages/about?lang=zh", "", nil, nil)
	if zhAboutRec.Code != 200 {
		t.Fatalf("GET /pages/about?lang=zh expected 200, got %d", zhAboutRec.Code)
	}
	lowerZh := strings.ToLower(zhAboutRec.Body.String())
	if strings.Contains(lowerZh, "/source") || strings.Contains(lowerZh, "download") {
		t.Fatalf("about response must not contain source/download wording: %s", zhAboutRec.Body.String())
	}
	zhAbout := decodeJSON(t, zhAboutRec)
	fixed := M(zhAbout["fixed"].(map[string]any))
	if fixed.s("projectUrl") != "https://github.com/IwasakiYouko/UntitledDrive" || fixed.s("license") != "AGPL-3.0-only" || fixed.b("repoSyncEnabled") || fixed.b("autoUpdateEnabled") {
		t.Fatalf("about fixed info mismatch: %v", fixed)
	}
	if zhAbout.s("body") != "仅中文关于正文，联系{contact}。" || zhAbout.s("bodyLang") != "zh" {
		t.Fatalf("zh about body mismatch: %v", zhAbout)
	}
	enAbout := decodeJSON(t, callDrive("GET", "/api/v1/pages/about?lang=en", "", nil, nil))
	if enAbout.s("body") != "" || enAbout.s("bodyLang") != "" || enAbout.b("fallback") {
		t.Fatalf("UPD-03 about en must not substitute zh text when en is unpublished: %v", enAbout)
	}

	// 2. Redundant settings/hardware section does not exist (404), A11 /admin/hardware stays active,
	// and PATCH /admin/settings/performance rejects invalid incoming key "hardware" while preserving
	// existing hardwareProfile and legacy stored fields through save & A10 history restore.
	if r := callDrive("GET", "/api/v1/admin/settings/hardware", cookieSuper, nil, nil); r.Code != 404 {
		t.Fatalf("GET /admin/settings/hardware expected 404, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/hardware", cookieSuper, strings.NewReader(`{"version":1,"values":{"workers":2}}`), jsonHdr); r.Code != 404 {
		t.Fatalf("PATCH /admin/settings/hardware expected 404, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/admin/hardware", cookieAdmin, nil, nil); r.Code != 200 {
		t.Fatalf("GET /admin/hardware for admin expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/admin/settings/performance", cookieAdmin, nil, nil); r.Code != 403 {
		t.Fatalf("GET /admin/settings/performance for ordinary admin expected 403, got %d", r.Code)
	}

	// Seed a legacy extra field + valid hardwareProfile into settings.performance to prove compatibility without deleting existing data.
	d.rows(`update settings set vals=vals||'{"legacyCustomNote":"keep-me","hardwareProfile":{"profileId":"conservative_fallback"}}'::jsonb where section='performance'`)
	perfCur := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/performance", cookieSuper, nil, nil))
	perfVer := int64(perfCur["version"].(float64))

	if r := callDrive("PATCH", "/api/v1/admin/settings/performance", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"workers":2,"hardware":"bogus"}}`, perfVer)), jsonHdr); r.Code != 400 {
		t.Fatalf("PATCH /admin/settings/performance with invalid key 'hardware' expected 400, got %d %s", r.Code, r.Body.String())
	}
	okPerf := callDrive("PATCH", "/api/v1/admin/settings/performance", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"workers":3}}`, perfVer)), jsonHdr)
	if okPerf.Code != 200 {
		t.Fatalf("PATCH /admin/settings/performance valid workers expected 200, got %d %s", okPerf.Code, okPerf.Body.String())
	}
	savedVals := M(decodeJSON(t, okPerf)["values"].(map[string]any))
	if savedVals["workers"] != float64(3) || savedVals.s("legacyCustomNote") != "keep-me" || savedVals["hardwareProfile"] == nil {
		t.Fatalf("valid performance save must preserve hardwareProfile and legacy keys: %v", savedVals)
	}

	// Verify A10 settings history diff & restore for performance keeps legacy fields intact and passes validation.
	histList := decodeJSON(t, callDrive("GET", "/api/v1/admin/history?section=performance&limit=5", cookieSuper, nil, nil))["items"].([]any)
	if len(histList) == 0 {
		t.Fatal("expected performance history entry after PATCH")
	}
	hid := M(histList[0].(map[string]any)).s("id")
	hPrev := decodeJSON(t, callDrive("GET", "/api/v1/admin/history/"+hid, cookieSuper, nil, nil))
	if !hPrev.b("valid") || hPrev["currentVersion"] != float64(perfVer+1) {
		t.Fatalf("performance history preview expected valid=true, got %v", hPrev)
	}
	resPerf := callDrive("POST", "/api/v1/admin/history/"+hid+"/restore", cookieSuper, strings.NewReader(fmt.Sprintf(`{"expectedVersion":%d}`, perfVer+1)), jsonHdr)
	if resPerf.Code != 200 {
		t.Fatalf("performance history restore expected 200, got %d %s", resPerf.Code, resPerf.Body.String())
	}
	restoredVals := M(decodeJSON(t, resPerf)["values"].(map[string]any))
	if restoredVals["workers"] != float64(1) || restoredVals.s("legacyCustomNote") != "keep-me" || restoredVals["hardwareProfile"] == nil {
		t.Fatalf("restored performance settings must preserve legacy data and hardwareProfile: %v", restoredVals)
	}
}

type testSSEFrame struct {
	event string
	id    string
	data  string
}

func startSSEClient(t *testing.T, srvURL, path, cookie, lastEventID string) (<-chan testSSEFrame, *http.Response, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, "GET", srvURL+path, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
	}
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	ch := make(chan testSSEFrame, 32)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		var cur testSSEFrame
		for sc.Scan() {
			line := sc.Text()
			if line == "" {
				if cur.event != "" || cur.data != "" || cur.id != "" {
					ch <- cur
					cur = testSSEFrame{}
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			if v, ok := strings.CutPrefix(line, "event:"); ok {
				cur.event = strings.TrimSpace(v)
			} else if v, ok := strings.CutPrefix(line, "id:"); ok {
				cur.id = strings.TrimSpace(v)
			} else if v, ok := strings.CutPrefix(line, "data:"); ok {
				if cur.data != "" {
					cur.data += "\n"
				}
				cur.data += strings.TrimSpace(v)
			}
		}
	}()
	return ch, resp, cancel
}

func readSSEFrame(t *testing.T, ch <-chan testSSEFrame, timeout time.Duration) (testSSEFrame, bool) {
	t.Helper()
	select {
	case f, ok := <-ch:
		return f, ok
	case <-time.After(timeout):
		return testSSEFrame{}, false
	}
}

func TestNotificationRealtimeStreamAndIsolation(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)

	cookieSuper := seedUserSession(d, "ntf-super", "superadmin", 64<<20)
	cookieA := seedUserSession(d, "ntf-a", "user", 64<<20)
	cookieB := seedUserSession(d, "ntf-b", "user", 64<<20)
	cookieAdmin := seedUserSession(d, "ntf-adm", "admin", 64<<20)
	d.rows("update users set email='ntf-a@example.test',verified=true where id='ntf-a'")
	d.rows("update users set email='ntf-b@example.test',verified=true where id='ntf-b'")

	// 1. Unauthenticated / cross-site / non-GET requests rejected without opening SSE stream.
	if r := callDrive("GET", "/api/v1/notifications/stream", "", nil, nil); r.Code != 401 {
		t.Fatalf("unauthenticated SSE expected 401, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/notifications/stream", cookieA, nil, map[string]string{"Sec-Fetch-Site": "cross-site"}); r.Code != 403 {
		t.Fatalf("cross-site SSE expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/notifications/stream", cookieA, strings.NewReader(`{}`), jsonHdr); r.Code != 405 {
		t.Fatalf("POST SSE expected 405, got %d %s", r.Code, r.Body.String())
	}

	// 2. Open concurrent SSE streams for A and B; verify headers, no slots/DB tx held, and sessions.seen unchanged.
	d.rows("update sessions set seen=now()-interval '5 minutes' where uid='ntf-adm'")
	admSeenBefore := d.one("select seen from sessions where uid='ntf-adm'").s("seen")

	chA, respA, cancelA := startSSEClient(t, srv.URL, "/api/v1/notifications/stream", cookieA, "")
	defer cancelA()
	if respA.StatusCode != 200 || !strings.HasPrefix(respA.Header.Get("Content-Type"), "text/event-stream") || respA.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("unexpected SSE headers for A: status=%d ct=%q xab=%q", respA.StatusCode, respA.Header.Get("Content-Type"), respA.Header.Get("X-Accel-Buffering"))
	}
	readyA, ok := readSSEFrame(t, chA, 3*time.Second)
	if !ok || readyA.event != "ready" {
		t.Fatalf("expected ready event for A, got ok=%v frame=%+v", ok, readyA)
	}
	readyAMap := M(decode([]byte(readyA.data)).(map[string]any))
	if readyAMap.s("uid") != "ntf-a" || readyAMap.s("role") != "user" || readyAMap.n("unread") != 0 {
		t.Fatalf("ready payload mismatch for A: %v", readyAMap)
	}

	chB, respB, cancelB := startSSEClient(t, srv.URL, "/api/v1/notifications/stream", cookieB, "")
	defer cancelB()
	if respB.StatusCode != 200 {
		t.Fatalf("SSE for B expected 200, got %d", respB.StatusCode)
	}
	if _, ok := readSSEFrame(t, chB, 3*time.Second); !ok {
		t.Fatal("expected ready event for B")
	}

	chAdm, respAdm, cancelAdm := startSSEClient(t, srv.URL, "/api/v1/notifications/stream", cookieAdmin, "")
	defer cancelAdm()
	if respAdm.StatusCode != 200 {
		t.Fatalf("SSE for admin expected 200, got %d", respAdm.StatusCode)
	}
	if _, ok := readSSEFrame(t, chAdm, 3*time.Second); !ok {
		t.Fatal("expected ready event for admin")
	}
	admSeenAfter := d.one("select seen from sessions where uid='ntf-adm'").s("seen")
	if admSeenAfter != admSeenBefore {
		t.Fatalf("SSE auth must not bump sessions.seen (preserves adminIdle): before=%s after=%s", admSeenBefore, admSeenAfter)
	}
	if len(slots) != 0 {
		t.Fatalf("open SSE streams must not hold global request slots, got len(slots)=%d", len(slots))
	}

	// 3. Post-commit notification push (UI-09.1): B shares folder with A; A receives metadata-only signal
	// (ZERO sensitive message body in SSE), B receives nothing.
	folderRec := callDrive("POST", "/api/v1/folders", cookieB, strings.NewReader(`{"parentId":"","name":"sse-shared-dir"}`), jsonHdr)
	if folderRec.Code != 200 {
		t.Fatalf("create folder expected 200, got %d %s", folderRec.Code, folderRec.Body.String())
	}
	folderID := decodeJSON(t, folderRec).s("id")
	shareRec := callDrive("POST", "/api/v1/shares", cookieB, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"ntf-a@example.test","permission":"read"}`, folderID)), jsonHdr)
	if shareRec.Code != 200 {
		t.Fatalf("share folder expected 200, got %d %s", shareRec.Code, shareRec.Body.String())
	}
	evA, ok := readSSEFrame(t, chA, 3*time.Second)
	if !ok || evA.event != "notification" {
		t.Fatalf("expected notification SSE event for A, got ok=%v frame=%+v", ok, evA)
	}
	if strings.Contains(evA.data, "共享") || strings.Contains(evA.data, "sse-shared-dir") {
		t.Fatalf("SSE payload must never contain notification body or folder names: %s", evA.data)
	}
	evAMap := M(decode([]byte(evA.data)).(map[string]any))
	if evAMap.s("uid") != "ntf-a" || evAMap.s("reason") != "new" || evAMap.s("latestId") == "" {
		t.Fatalf("unexpected notification sync payload for A: %v", evAMap)
	}
	if leakB, gotLeak := readSSEFrame(t, chB, 200*time.Millisecond); gotLeak {
		t.Fatalf("cross-account SSE leak to B: %+v", leakB)
	}

	// 4. Rolled-back transaction must NEVER push phantom SSE notifications.
	tx := connect()
	tx.rows("BEGIN")
	tx.notify("ntf-a", "回滚测试绝不应推送")
	tx.rows("ROLLBACK")
	tx.discardNotifications()
	tx.close()
	if phantom, got := readSSEFrame(t, chA, 200*time.Millisecond); got {
		t.Fatalf("rolled-back tx pushed phantom SSE event: %+v", phantom)
	}

	// 5. Marking read pushes authoritative unread sync to open streams of the same user.
	readRec := callDrive("PATCH", "/api/v1/notifications/"+evAMap.s("latestId"), cookieA, strings.NewReader(`{"read":true}`), jsonHdr)
	if readRec.Code != 200 {
		t.Fatalf("PATCH /notifications/{id} expected 200, got %d %s", readRec.Code, readRec.Body.String())
	}
	readEv, ok := readSSEFrame(t, chA, 3*time.Second)
	if !ok || readEv.event != "notification" {
		t.Fatalf("expected read sync event for A, got ok=%v frame=%+v", ok, readEv)
	}
	if rm := M(decode([]byte(readEv.data)).(map[string]any)); rm.s("reason") != "read" || rm.n("unread") != 0 {
		t.Fatalf("unexpected read sync payload: %v", rm)
	}

	// 6. Reconnect catch-up via Last-Event-ID reports missed=true when a notification arrives while disconnected.
	prevID := evAMap.s("latestId")
	cancelA()
	time.Sleep(50 * time.Millisecond)
	d2 := connect()
	d2.rows("BEGIN")
	d2.notify("ntf-a", "断线期间新增通知")
	d2.rows("COMMIT")
	d2.flushNotifications()
	d2.close()

	chA2, respA2, cancelA2 := startSSEClient(t, srv.URL, "/api/v1/notifications/stream", cookieA, prevID)
	defer cancelA2()
	if respA2.StatusCode != 200 {
		t.Fatalf("reconnected SSE for A expected 200, got %d", respA2.StatusCode)
	}
	readyA2, ok := readSSEFrame(t, chA2, 3*time.Second)
	if !ok || readyA2.event != "ready" {
		t.Fatalf("expected ready on reconnect, got ok=%v frame=%+v", ok, readyA2)
	}
	if r2 := M(decode([]byte(readyA2.data)).(map[string]any)); !r2.b("missed") || r2.n("unread") != 1 {
		t.Fatalf("reconnect ready expected missed=true unread=1, got %v", r2)
	}

	// 7. Logout evicts A's open stream; role change evicts admin's open stream immediately (no cross-account/stale role).
	if r := callDrive("POST", "/api/v1/logout", cookieA, strings.NewReader(`{}`), jsonHdr); r.Code != 204 {
		t.Fatalf("logout A expected 204, got %d", r.Code)
	}
	evictA, ok := readSSEFrame(t, chA2, 3*time.Second)
	if !ok || evictA.event != "auth_invalid" {
		t.Fatalf("logout must evict SSE with auth_invalid, got ok=%v frame=%+v", ok, evictA)
	}

	if r := callDrive("PATCH", "/api/v1/admin/users/ntf-adm", cookieSuper, strings.NewReader(`{"role":"user"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("role change for ntf-adm expected 200, got %d %s", r.Code, r.Body.String())
	}
	evictAdm, ok := readSSEFrame(t, chAdm, 3*time.Second)
	if !ok || evictAdm.event != "auth_invalid" {
		t.Fatalf("role change must evict SSE with auth_invalid, got ok=%v frame=%+v", ok, evictAdm)
	}

	// 8. 90-day notification retention cleanup removes expired rows while keeping current rows.
	d.rows("insert into notifications(uid,message,created) values('ntf-b','expired-91d',now()-interval '91 days')")
	d.rows("insert into notifications(uid,message,created) values('ntf-b','fresh-1d',now()-interval '1 day')")
	d.cleanExpiredNotifications()
	if d.one("select count(*) n from notifications where uid='ntf-b' and message='expired-91d'").n("n") != 0 {
		t.Fatal("expected 91-day-old notification to be cleaned")
	}
	if d.one("select count(*) n from notifications where uid='ntf-b' and message='fresh-1d'").n("n") != 1 {
		t.Fatal("expected 1-day-old notification to be retained")
	}
}

func TestLegalBuiltinUpdateNoticeAndDiff(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Independent pages_003.sql migration registered at storage_revision=15 and idempotent.
	if d.one("select v from storage_revision where v=15") == nil {
		t.Fatal("expected storage_revision=15 for pages_003.sql")
	}
	d.storageSchema()

	cookieSuper := seedUserSession(d, "legb-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "legb-admin", "admin", 64<<20)
	cookieUser := seedUserSession(d, "legb-user", "user", 64<<20)
	d.rows("truncate pages, page_versions, page_builtin_state restart identity cascade")
	d.rows("delete from notifications")
	d.syncBuiltinLegalPages(true)

	// 2. Fresh/unpublished site: zero builtin update notice on A8/A1 and zero notifications.
	for _, slug := range []string{"privacy", "terms"} {
		view := decodeJSON(t, callDrive("GET", "/api/v1/admin/pages/"+slug, cookieSuper, nil, nil))
		if view["builtinUpdate"] != nil {
			t.Fatalf("fresh unpublished %s must not raise builtinUpdate: %v", slug, view["builtinUpdate"])
		}
	}
	dashFresh := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", cookieSuper, nil, nil))
	if lu, ok := dashFresh["legalBuiltinUpdates"].([]any); !ok || len(lu) != 0 {
		t.Fatalf("fresh dashboard expected empty legalBuiltinUpdates, got %v", dashFresh["legalBuiltinUpdates"])
	}
	if d.one("select count(*) n from notifications where message like '%默认正文%'").n("n") != 0 {
		t.Fatal("fresh install must not emit builtin legal update notifications")
	}

	// 3. Publish privacy v1 & terms v1 on current built-in copy; save private draft on privacy,
	// schedule terms v2, and record user consent accepted_terms_version=1.
	if r := callDrive("PUT", "/api/v1/admin/pages/privacy", cookieSuper, strings.NewReader(`{"titles":{"zh":"隐私政策 v1","en":"Privacy v1"},"bodies":{"zh":"运营者补充说明 v1","en":"Operator note v1"},"version":0,"notify":false}`), jsonHdr); r.Code != 200 {
		t.Fatalf("publish privacy v1 expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(`{"titles":{"zh":"服务条款 v1","en":"Terms v1"},"bodies":{"zh":"站长自定义服务条款 v1","en":"Custom Terms v1"},"version":0,"notify":false}`), jsonHdr); r.Code != 200 {
		t.Fatalf("publish terms v1 expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/pages/privacy", cookieSuper, strings.NewReader(`{"titles":{"zh":"隐私草稿"},"bodies":{"zh":"私有未发布草稿内容"}}`), jsonHdr); r.Code != 200 {
		t.Fatalf("save privacy draft expected 200, got %d %s", r.Code, r.Body.String())
	}
	futureISO := time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)
	if r := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(fmt.Sprintf(`{"titles":{"zh":"服务条款 v2 定时"},"bodies":{"zh":"计划生效条款 v2"},"version":1,"notify":false,"effectiveAt":%q}`, futureISO)), jsonHdr); r.Code != 200 {
		t.Fatalf("schedule terms v2 expected 200, got %d %s", r.Code, r.Body.String())
	}
	d.rows("update users set accepted_terms_version=1,accepted_terms_at=now(),accepted_terms_lang='zh' where id='legb-user'")

	// Same built-in copy on restart produces zero notices or notifications.
	d.syncBuiltinLegalPages(true)
	if d.one("select count(*) n from notifications where message like '%默认正文%'").n("n") != 0 {
		t.Fatal("restart with unchanged built-in legal copy must not notify")
	}

	origPrivPub := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy?lang=zh", "", nil, nil))
	origPrivBuiltinZh := M(origPrivPub["builtinBodies"].(map[string]any)).s("zh")
	origTermsPub := decodeJSON(t, callDrive("GET", "/api/v1/pages/terms?lang=zh", "", nil, nil))

	// 4. Simulate a future software upgrade with revised built-in legal text (synthetic provider swap).
	prevProvider := builtinLegalBodiesProvider
	defer func() { builtinLegalBodiesProvider = prevProvider }()
	builtinLegalBodiesProvider = func(slug string) M {
		base := prevProvider(slug)
		if slug == "privacy" {
			base["zh"] = base.s("zh") + "\n- 合成测试新增隐私条款说明。"
			base["en"] = base.s("en") + "\n- Synthetic test added privacy clause."
		}
		if slug == "terms" {
			base["zh"] = base.s("zh") + "\n- 合成测试新增条款说明。"
			base["en"] = base.s("en") + "\n- Synthetic test added terms clause."
		}
		return base
	}

	// Run upgrade sync twice to verify strict per-revision deduplication.
	d.rows("BEGIN")
	d.syncBuiltinLegalPages(true)
	d.rows("COMMIT")
	d.rows("BEGIN")
	d.syncBuiltinLegalPages(true)
	d.rows("COMMIT")

	// 5. LEG-05.2 invariants: live published pages verbatim unchanged, draft & schedule & consent untouched.
	afterPrivPub := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy?lang=zh", "", nil, nil))
	if afterPrivPub.s("body") != "运营者补充说明 v1" || M(afterPrivPub["builtinBodies"].(map[string]any)).s("zh") != origPrivBuiltinZh {
		t.Fatalf("upgrade must leave published privacy verbatim unchanged: %v", afterPrivPub)
	}
	afterTermsPub := decodeJSON(t, callDrive("GET", "/api/v1/pages/terms?lang=zh", "", nil, nil))
	if afterTermsPub.s("body") != origTermsPub.s("body") || afterTermsPub["version"] != float64(1) {
		t.Fatalf("upgrade must leave published terms verbatim unchanged: %v", afterTermsPub)
	}
	if d.one("select accepted_terms_version from users where id='legb-user'").n("accepted_terms_version") != 1 {
		t.Fatal("upgrade must never alter users.accepted_terms_version")
	}

	// Superadmin-only & deduplicated notifications (exactly 2 total: 1 privacy + 1 terms for superadmin only).
	if n := d.one("select count(*) n from notifications where uid='legb-super' and message like '%默认正文%'").n("n"); n != 2 {
		t.Fatalf("expected 2 deduplicated builtin update notifications for superadmin, got %d", n)
	}
	if n := d.one("select count(*) n from notifications where uid in ('legb-admin','legb-user') and message like '%默认正文%'").n("n"); n != 0 {
		t.Fatalf("ordinary admin and user must not receive builtin update notifications, got %d", n)
	}

	// Dashboard & A8 show builtinUpdate ONLY to superadmin, never to ordinary admin or user.
	dashSuper := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", cookieSuper, nil, nil))
	if lu, ok := dashSuper["legalBuiltinUpdates"].([]any); !ok || len(lu) != 2 {
		t.Fatalf("superadmin dashboard expected 2 legalBuiltinUpdates, got %v", dashSuper["legalBuiltinUpdates"])
	}
	dashAdmin := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", cookieAdmin, nil, nil))
	if dashAdmin["legalBuiltinUpdates"] != nil {
		t.Fatalf("ordinary admin dashboard must not expose legalBuiltinUpdates: %v", dashAdmin["legalBuiltinUpdates"])
	}
	privAdminView := decodeJSON(t, callDrive("GET", "/api/v1/admin/pages/privacy", cookieAdmin, nil, nil))
	if privAdminView["builtinUpdate"] != nil {
		t.Fatalf("ordinary admin must not see builtinUpdate: %v", privAdminView["builtinUpdate"])
	}
	if r := callDrive("GET", "/api/v1/admin/pages/privacy", cookieUser, nil, nil); r.Code != 403 {
		t.Fatalf("regular user /admin/pages expected 403, got %d", r.Code)
	}

	privSuperView := decodeJSON(t, callDrive("GET", "/api/v1/admin/pages/privacy", cookieSuper, nil, nil))
	buPriv := M(privSuperView["builtinUpdate"].(map[string]any))
	if !buPriv.b("available") || buPriv.s("currentRevision") == "" {
		t.Fatalf("superadmin privacy builtinUpdate missing: %v", privSuperView)
	}
	if privSuperView["draft"] == nil {
		t.Fatal("upgrade must preserve existing private draft on privacy")
	}
	diffZh := M(buPriv["diff"].(map[string]any))["zh"].([]any)
	foundAdd := false
	for _, raw := range diffZh {
		if M(raw.(map[string]any)).s("op") == "add" && strings.Contains(M(raw.(map[string]any)).s("line"), "合成测试新增隐私条款说明") {
			foundAdd = true
		}
	}
	if !foundAdd {
		t.Fatalf("expected offline diff to contain added zh line, got %v", diffZh)
	}

	// Ordinary admin cannot acknowledge builtin updates (403).
	if r := callDrive("POST", "/api/v1/admin/pages/terms/builtin-ack", cookieAdmin, strings.NewReader(`{"revision":"x","action":"keep"}`), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin builtin-ack expected 403, got %d", r.Code)
	}

	// 6. Keep current text on terms: stale revision returns 409; valid revision dismisses notice
	// while keeping live v1, scheduled v2, and accepted_terms_version=1 intact.
	termsSuperView := decodeJSON(t, callDrive("GET", "/api/v1/admin/pages/terms", cookieSuper, nil, nil))
	buTerms := M(termsSuperView["builtinUpdate"].(map[string]any))
	termsRev := buTerms.s("currentRevision")
	if r := callDrive("POST", "/api/v1/admin/pages/terms/builtin-ack", cookieSuper, strings.NewReader(`{"revision":"builtin-stale0000000","action":"keep"}`), jsonHdr); r.Code != 409 {
		t.Fatalf("stale builtin-ack revision expected 409, got %d %s", r.Code, r.Body.String())
	}
	ackRec := callDrive("POST", "/api/v1/admin/pages/terms/builtin-ack", cookieSuper, strings.NewReader(fmt.Sprintf(`{"revision":%q,"action":"keep"}`, termsRev)), jsonHdr)
	if ackRec.Code != 200 {
		t.Fatalf("valid terms builtin-ack expected 200, got %d %s", ackRec.Code, ackRec.Body.String())
	}
	ackView := decodeJSON(t, ackRec)
	if ackView["builtinUpdate"] != nil || ackView["scheduled"] == nil {
		t.Fatalf("terms keep-current expected builtinUpdate=nil and scheduled preserved, got %v", ackView)
	}
	if d.one("select action from audit where action='page-builtin-keep' and target='terms'") == nil {
		t.Fatal("expected page-builtin-keep audit entry")
	}

	// 7. Privacy publish without adoptBuiltinRevision keeps old built-in copy & notice;
	// publish WITH adoptBuiltinRevision updates live builtinBodies and dismisses notice.
	if r := callDrive("PUT", "/api/v1/admin/pages/privacy", cookieSuper, strings.NewReader(`{"titles":{"zh":"隐私政策 v2"},"bodies":{"zh":"运营者补充说明 v2"},"version":1,"notify":false}`), jsonHdr); r.Code != 200 {
		t.Fatalf("privacy publish v2 without adopt expected 200, got %d %s", r.Code, r.Body.String())
	} else if v2 := decodeJSON(t, r); v2["builtinUpdate"] == nil || M(v2["builtinBodies"].(map[string]any)).s("zh") != origPrivBuiltinZh {
		t.Fatalf("publish without adoptBuiltinRevision must keep old builtin copy and notice: %v", v2)
	}
	privRev := buPriv.s("currentRevision")
	if r := callDrive("PUT", "/api/v1/admin/pages/privacy", cookieSuper, strings.NewReader(fmt.Sprintf(`{"titles":{"zh":"隐私政策 v3"},"bodies":{"zh":"运营者补充说明 v3"},"version":2,"notify":false,"adoptBuiltinRevision":%q}`, privRev)), jsonHdr); r.Code != 200 {
		t.Fatalf("privacy publish v3 with adoptBuiltinRevision expected 200, got %d %s", r.Code, r.Body.String())
	} else if v3 := decodeJSON(t, r); v3["builtinUpdate"] != nil || !strings.Contains(M(v3["builtinBodies"].(map[string]any)).s("zh"), "合成测试新增隐私条款说明") {
		t.Fatalf("publish with adoptBuiltinRevision expected updated builtinBodies and dismissed notice: %v", v3)
	}
	// Historical v1 retains original built-in snapshot verbatim.
	histV1 := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy/versions/1?lang=zh", "", nil, nil))
	if M(histV1["builtinBodies"].(map[string]any)).s("zh") != origPrivBuiltinZh {
		t.Fatalf("historical privacy v1 must retain original builtinBodies: %v", histV1)
	}
}

func TestFileTreeRealtimeSyncAndCursorIsolation(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)

	cookieA := seedUserSession(d, "ft-a", "user", 64<<20)
	cookieB := seedUserSession(d, "ft-b", "user", 64<<20)
	cookieC := seedUserSession(d, "ft-c", "user", 64<<20)
	d.rows("update users set email='ft-a@example.test',verified=true where id='ft-a'")
	d.rows("update users set email='ft-b@example.test',verified=true where id='ft-b'")
	d.rows("update users set email='ft-c@example.test',verified=true where id='ft-c'")
	d.rows("delete from changes")

	// 1. Single unified SSE stream (?files=1) for A, B, C; no slot leak and sessions.seen untouched.
	d.rows("update sessions set seen=now()-interval '5 minutes' where uid='ft-a'")
	seenBefore := d.one("select seen from sessions where uid='ft-a'").s("seen")

	chA, respA, cancelA := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieA, "")
	defer cancelA()
	if respA.StatusCode != 200 || respA.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("unexpected SSE response for A: %d %q", respA.StatusCode, respA.Header.Get("X-Accel-Buffering"))
	}
	readyA, ok := readSSEFrame(t, chA, 3*time.Second)
	if !ok || readyA.event != "ready" {
		t.Fatalf("expected ready event for A, got ok=%v frame=%+v", ok, readyA)
	}
	readyAMap := M(decode([]byte(readyA.data)).(map[string]any))
	if readyAMap.s("uid") != "ft-a" || readyAMap.s("latestChangeId") != "0" || readyAMap.b("changesMissed") || readyAMap.b("changesResync") {
		t.Fatalf("unexpected ready payload for A: %v", readyAMap)
	}

	chB, _, cancelB := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieB, "")
	defer cancelB()
	if f, ok := readSSEFrame(t, chB, 3*time.Second); !ok || f.event != "ready" {
		t.Fatalf("expected ready for B, got ok=%v frame=%+v", ok, f)
	}
	chC, _, cancelC := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieC, "")
	defer cancelC()
	if f, ok := readSSEFrame(t, chC, 3*time.Second); !ok || f.event != "ready" {
		t.Fatalf("expected ready for C, got ok=%v frame=%+v", ok, f)
	}
	if seenAfter := d.one("select seen from sessions where uid='ft-a'").s("seen"); seenAfter != seenBefore {
		t.Fatalf("unified SSE must not bump sessions.seen: before=%s after=%s", seenBefore, seenAfter)
	}
	if len(slots) != 0 {
		t.Fatalf("open SSE streams must not hold slots, got %d", len(slots))
	}

	// 2. Owner A creates private & shared folders; A receives metadata-only event: files (no filename leak, empty SSE id); B & C receive nothing.
	privRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"private-vault-dir"}`), jsonHdr)
	if privRec.Code != 200 {
		t.Fatalf("create private folder expected 200, got %d %s", privRec.Code, privRec.Body.String())
	}
	privID := decodeJSON(t, privRec).s("id")
	evA1, ok := readSSEFrame(t, chA, 3*time.Second)
	if !ok || evA1.event != "files" || evA1.id != "" {
		t.Fatalf("expected event: files with empty SSE id for A, got ok=%v frame=%+v", ok, evA1)
	}
	if strings.Contains(evA1.data, "private-vault-dir") || strings.Contains(evA1.data, privID) {
		t.Fatalf("SSE files payload must never leak folder name or id: %s", evA1.data)
	}
	evA1Map := M(decode([]byte(evA1.data)).(map[string]any))
	if evA1Map.s("uid") != "ft-a" || evA1Map.s("reason") != "change" || evA1Map.s("latestChangeId") == "" {
		t.Fatalf("unexpected files sync payload for A: %v", evA1Map)
	}
	if leak, got := readSSEFrame(t, chB, 150*time.Millisecond); got {
		t.Fatalf("private folder creation leaked SSE to B: %+v", leak)
	}
	if leak, got := readSSEFrame(t, chC, 150*time.Millisecond); got {
		t.Fatalf("private folder creation leaked SSE to C: %+v", leak)
	}

	sharedRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"team-alpha-secret"}`), jsonHdr)
	if sharedRec.Code != 200 {
		t.Fatalf("create shared folder expected 200, got %d %s", sharedRec.Code, sharedRec.Body.String())
	}
	sharedID := decodeJSON(t, sharedRec).s("id")
	if _, ok := readSSEFrame(t, chA, 3*time.Second); !ok {
		t.Fatal("expected files sync for A on shared folder create")
	}

	// 3. Share grant pushes notification + files(reason=share) to B without leaking folder name; C gets nothing.
	shareRec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"ft-b@example.test","permission":"read"}`, sharedID)), jsonHdr)
	if shareRec.Code != 200 {
		t.Fatalf("share folder expected 200, got %d %s", shareRec.Code, shareRec.Body.String())
	}
	shareID := decodeJSON(t, shareRec).s("id")
	if _, ok := readSSEFrame(t, chA, 3*time.Second); !ok {
		t.Fatal("expected files sync for A on share grant")
	}
	bNotif, ok := readSSEFrame(t, chB, 3*time.Second)
	if !ok || bNotif.event != "notification" {
		t.Fatalf("expected notification for B on share grant, got ok=%v frame=%+v", ok, bNotif)
	}
	bShareEv, ok := readSSEFrame(t, chB, 3*time.Second)
	if !ok || bShareEv.event != "files" {
		t.Fatalf("expected files event for B on share grant, got ok=%v frame=%+v", ok, bShareEv)
	}
	if strings.Contains(bShareEv.data, "team-alpha-secret") || strings.Contains(bShareEv.data, sharedID) {
		t.Fatalf("share SSE must not leak folder name or id: %s", bShareEv.data)
	}
	bShareMap := M(decode([]byte(bShareEv.data)).(map[string]any))
	if bShareMap.s("reason") != "share" || bShareMap.s("latestChangeId") == "" {
		t.Fatalf("unexpected share sync payload for B: %v", bShareMap)
	}
	bCursor := bShareMap.s("latestChangeId")
	if leak, got := readSSEFrame(t, chC, 150*time.Millisecond); got {
		t.Fatalf("share grant leaked SSE to C: %+v", leak)
	}

	// 4. Permission update + child create + rename inside shared folder sync to B; favorite stays private to A; move out of shared folder sends opaque revoke/resync to B.
	if r := callDrive("PATCH", "/api/v1/shares/"+shareID, cookieA, strings.NewReader(`{"permission":"write"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("update share permission expected 200, got %d %s", r.Code, r.Body.String())
	}
	if _, ok := readSSEFrame(t, chA, 3*time.Second); !ok {
		t.Fatal("expected files sync for A on share update")
	}
	bPermEv, ok := readSSEFrame(t, chB, 3*time.Second)
	if !ok || bPermEv.event != "files" || M(decode([]byte(bPermEv.data)).(map[string]any)).s("reason") != "share" {
		t.Fatalf("expected share update files event for B, got ok=%v frame=%+v", ok, bPermEv)
	}

	childRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":"inside-shared-doc"}`, sharedID)), jsonHdr)
	if childRec.Code != 200 {
		t.Fatalf("create child in shared folder expected 200, got %d %s", childRec.Code, childRec.Body.String())
	}
	childID := decodeJSON(t, childRec).s("id")
	if _, ok := readSSEFrame(t, chA, 3*time.Second); !ok {
		t.Fatal("expected files sync for A on child create")
	}
	bChildEv, ok := readSSEFrame(t, chB, 3*time.Second)
	if !ok || bChildEv.event != "files" || strings.Contains(bChildEv.data, "inside-shared-doc") {
		t.Fatalf("expected sanitized files event for B on child create, got ok=%v frame=%+v", ok, bChildEv)
	}

	// Verify GET /changes?after= returns authorized shared events for B and ZERO for unrelated C.
	bChanges := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(bCursor), cookieB, nil, nil))
	if bChanges.b("resync") || len(bChanges["items"].([]any)) < 2 {
		t.Fatalf("expected B /changes delta to include share-update and child create, got %v", bChanges)
	}
	cChanges := decodeJSON(t, callDrive("GET", "/api/v1/changes?after=0", cookieC, nil, nil))
	if len(cChanges["items"].([]any)) != 0 {
		t.Fatalf("unrelated user C must see zero changes from A, got %v", cChanges)
	}

	// Favorite is strictly per-user: A receives reason=favorite, B receives nothing.
	if r := callDrive("PATCH", "/api/v1/files/"+childID, cookieA, strings.NewReader(`{"favorite":true}`), jsonHdr); r.Code != 200 {
		t.Fatalf("favorite expected 200, got %d %s", r.Code, r.Body.String())
	}
	aFavEv, ok := readSSEFrame(t, chA, 3*time.Second)
	if !ok || aFavEv.event != "files" || M(decode([]byte(aFavEv.data)).(map[string]any)).s("reason") != "favorite" {
		t.Fatalf("expected favorite sync for A, got ok=%v frame=%+v", ok, aFavEv)
	}
	if leak, got := readSSEFrame(t, chB, 150*time.Millisecond); got {
		t.Fatalf("owner favorite must not push SSE to sharee B: %+v", leak)
	}

	// Move child OUT of shared folder into A's private folder: B receives revoke/resync without leaking private destination.
	if r := callDrive("PATCH", "/api/v1/files/"+childID, cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q}`, privID)), jsonHdr); r.Code != 200 {
		t.Fatalf("move out of shared folder expected 200, got %d %s", r.Code, r.Body.String())
	}
	if _, ok := readSSEFrame(t, chA, 3*time.Second); !ok {
		t.Fatal("expected files sync for A on move")
	}
	bMoveOutEv, ok := readSSEFrame(t, chB, 3*time.Second)
	if !ok || bMoveOutEv.event != "files" {
		t.Fatalf("expected revoke/resync files event for B on move out, got ok=%v frame=%+v", ok, bMoveOutEv)
	}
	bMoveOutMap := M(decode([]byte(bMoveOutEv.data)).(map[string]any))
	if bMoveOutMap.s("reason") != "revoke" || !bMoveOutMap.b("resync") || strings.Contains(bMoveOutEv.data, privID) {
		t.Fatalf("unexpected move-out payload for B: %v", bMoveOutMap)
	}

	// 5. Rolled-back transaction & failed batch savepoint must NEVER push phantom event: files.
	tx := connect()
	tx.rows("BEGIN")
	tx.queueFileChange("ft-a", 999999, "change", false)
	tx.rows("ROLLBACK")
	tx.discardNotifications()
	tx.close()
	if phantom, got := readSSEFrame(t, chA, 150*time.Millisecond); got {
		t.Fatalf("rolled-back tx pushed phantom file event: %+v", phantom)
	}
	if r := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(`{"action":"delete","partial":true,"ids":["nonexistent-node-id"]}`), jsonHdr); r.Code != 200 {
		t.Fatalf("partial batch with missing id expected 200, got %d %s", r.Code, r.Body.String())
	}
	if phantom, got := readSSEFrame(t, chA, 150*time.Millisecond); got {
		t.Fatalf("failed batch savepoint pushed phantom file event: %+v", phantom)
	}

	// 6. Share revocation (FILE-13.3): B receives revoke/resync once with opaque share-revoked cursor marker;
	// subsequent edits in that folder push ZERO SSE events to B and are invisible in B's GET /changes.
	bBeforeRevoke := bMoveOutMap.s("latestChangeId")
	if r := callDrive("DELETE", "/api/v1/shares/"+shareID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("revoke share expected 204, got %d %s", r.Code, r.Body.String())
	}
	if _, ok := readSSEFrame(t, chA, 3*time.Second); !ok {
		t.Fatal("expected files sync for A on share revoke")
	}
	bRevEv, ok := readSSEFrame(t, chB, 3*time.Second)
	if !ok || bRevEv.event != "files" {
		t.Fatalf("expected revoke files event for B, got ok=%v frame=%+v", ok, bRevEv)
	}
	bRevMap := M(decode([]byte(bRevEv.data)).(map[string]any))
	if bRevMap.s("reason") != "revoke" || !bRevMap.b("resync") || strings.Contains(bRevEv.data, sharedID) {
		t.Fatalf("unexpected revoke payload for B: %v", bRevMap)
	}
	bRevDelta := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(bBeforeRevoke), cookieB, nil, nil))
	bRevItems := bRevDelta["items"].([]any)
	foundOpaqueRevoke := false
	for _, raw := range bRevItems {
		item := M(raw.(map[string]any))
		if item.s("action") == "share-revoked" && item.s("fileId") == "" {
			foundOpaqueRevoke = true
		}
		if item.s("fileId") == sharedID {
			t.Fatalf("revoked sharee must not see revoked folder id in /changes: %v", item)
		}
	}
	if !foundOpaqueRevoke {
		t.Fatalf("expected opaque share-revoked cursor entry for B, got %v", bRevDelta)
	}
	bAfterRevoke := bRevDelta.s("cursor")

	// Owner creates another folder inside the previously shared folder: B must receive NOTHING.
	postRevRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":"post-revoke-private"}`, sharedID)), jsonHdr)
	if postRevRec.Code != 200 {
		t.Fatalf("post-revoke create expected 200, got %d %s", postRevRec.Code, postRevRec.Body.String())
	}
	aPostEv, ok := readSSEFrame(t, chA, 3*time.Second)
	if !ok || aPostEv.event != "files" {
		t.Fatalf("expected files sync for A after post-revoke create, got ok=%v frame=%+v", ok, aPostEv)
	}
	if leak, got := readSSEFrame(t, chB, 200*time.Millisecond); got {
		t.Fatalf("FILE-13.3 violation: revoked sharee B received subsequent event: %+v", leak)
	}
	bPostChanges := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(bAfterRevoke), cookieB, nil, nil))
	if len(bPostChanges["items"].([]any)) != 0 {
		t.Fatalf("FILE-13.3 violation: revoked sharee B saw subsequent changes: %v", bPostChanges)
	}

	// 7. Reconnect catch-up (?files=1&afterChange=), >30d pruning + expired cursor resync, and logout eviction.
	aPrevCursor := M(decode([]byte(aPostEv.data)).(map[string]any)).s("latestChangeId")
	cancelA()
	time.Sleep(50 * time.Millisecond)

	missedRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"created-while-offline"}`), jsonHdr)
	if missedRec.Code != 200 {
		t.Fatalf("offline create expected 200, got %d %s", missedRec.Code, missedRec.Body.String())
	}
	chA2, _, cancelA2 := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1&afterChange="+url.QueryEscape(aPrevCursor), cookieA, "")
	defer cancelA2()
	readyA2, ok := readSSEFrame(t, chA2, 3*time.Second)
	if !ok || readyA2.event != "ready" {
		t.Fatalf("expected ready on A reconnect, got ok=%v frame=%+v", ok, readyA2)
	}
	rA2 := M(decode([]byte(readyA2.data)).(map[string]any))
	if !rA2.b("changesMissed") || rA2.b("changesResync") {
		t.Fatalf("reconnect expected changesMissed=true changesResync=false, got %v", rA2)
	}
	aMissed := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(aPrevCursor), cookieA, nil, nil))
	if aMissed.b("resync") || len(aMissed["items"].([]any)) != 1 {
		t.Fatalf("expected 1 missed change for A, got %v", aMissed)
	}

	// Prune changes older than 30 days and verify expired/out-of-range cursors require resync.
	oldestID := d.one("select min(id) id from changes").s("id")
	d.rows("update changes set created=now()-interval '31 days' where id<=$1", aPrevCursor)
	d.cleanExpiredChanges()
	if d.one("select count(*) n from changes where id=$1", oldestID).n("n") != 0 {
		t.Fatal("expected >30d change rows to be pruned by cleanExpiredChanges")
	}
	if d.one("select count(*) n from changes").n("n") < 1 {
		t.Fatal("expected recent change rows to remain after cleanExpiredChanges")
	}
	expiredCh := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(oldestID), cookieA, nil, nil))
	if !expiredCh.b("resync") || len(expiredCh["items"].([]any)) != 0 || expiredCh.s("cursor") == "" {
		t.Fatalf("expired pruned cursor expected resync=true with reset cursor, got %v", expiredCh)
	}
	futureCh := decodeJSON(t, callDrive("GET", "/api/v1/changes?after=999999999", cookieA, nil, nil))
	if !futureCh.b("resync") {
		t.Fatalf("out-of-range future cursor expected resync=true, got %v", futureCh)
	}
	if badAfter := callDrive("GET", "/api/v1/changes?after=-1", cookieA, nil, nil); badAfter.Code != 400 {
		t.Fatalf("negative after expected 400, got %d", badAfter.Code)
	}
	chA3, _, cancelA3 := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1&afterChange="+url.QueryEscape(oldestID), cookieA, "")
	defer cancelA3()
	readyA3, ok := readSSEFrame(t, chA3, 3*time.Second)
	if !ok || readyA3.event != "ready" {
		t.Fatalf("expected ready on expired cursor reconnect, got ok=%v frame=%+v", ok, readyA3)
	}
	if rA3 := M(decode([]byte(readyA3.data)).(map[string]any)); !rA3.b("changesResync") || !rA3.b("changesMissed") {
		t.Fatalf("expired cursor reconnect expected changesResync=true changesMissed=true, got %v", rA3)
	}

	// Logout immediately evicts unified ?files=1 SSE stream with auth_invalid.
	if r := callDrive("POST", "/api/v1/logout", cookieA, strings.NewReader(`{}`), jsonHdr); r.Code != 204 {
		t.Fatalf("logout A expected 204, got %d", r.Code)
	}
	evictA, ok := readSSEFrame(t, chA3, 3*time.Second)
	if !ok || evictA.event != "auth_invalid" {
		t.Fatalf("logout must evict ?files=1 SSE with auth_invalid, got ok=%v frame=%+v", ok, evictA)
	}
}

func TestFileTreeWritePeakCoalescingAndIsolation(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)

	setWriteHook := func(fn func(sub *notifSubscriber, ev notifEvent)) {
		notifStreamWriteHookMu.Lock()
		notifStreamWriteHook = fn
		notifStreamWriteHookMu.Unlock()
	}
	defer setWriteHook(nil)

	cookieA := seedUserSession(d, "wp-a", "user", 64<<20)
	cookieB := seedUserSession(d, "wp-b", "user", 64<<20)
	cookieC := seedUserSession(d, "wp-c", "user", 64<<20)
	d.rows("update users set email='wp-a@example.test',verified=true where id='wp-a'")
	d.rows("update users set email='wp-b@example.test',verified=true where id='wp-b'")
	d.rows("update users set email='wp-c@example.test',verified=true where id='wp-c'")
	d.rows("delete from changes")

	mkFolder := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("create folder %q expected 200, got %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	// Pre-seed shared folder (A -> B) and B's own folders before opening SSE streams.
	sharedID := mkFolder(cookieA, "", "wp-shared")
	shareRec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"wp-b@example.test","permission":"write"}`, sharedID)), jsonHdr)
	if shareRec.Code != 200 {
		t.Fatalf("seed share A->B expected 200, got %d %s", shareRec.Code, shareRec.Body.String())
	}
	shareID := decodeJSON(t, shareRec).s("id")
	bOwnID := mkFolder(cookieB, "", "wp-b-own")
	bShareToAID := mkFolder(cookieB, "", "wp-b-to-a")

	chA, _, cancelA := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieA, "")
	defer cancelA()
	if f, ok := readSSEFrame(t, chA, 3*time.Second); !ok || f.event != "ready" {
		t.Fatalf("expected ready for A, got ok=%v frame=%+v", ok, f)
	}
	chB, _, cancelB := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieB, "")
	defer cancelB()
	if f, ok := readSSEFrame(t, chB, 3*time.Second); !ok || f.event != "ready" {
		t.Fatalf("expected ready for B, got ok=%v frame=%+v", ok, f)
	}
	chC, _, cancelC := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieC, "")
	defer cancelC()
	if f, ok := readSSEFrame(t, chC, 3*time.Second); !ok || f.event != "ready" {
		t.Fatalf("expected ready for C, got ok=%v frame=%+v", ok, f)
	}

	// 1. Low-frequency single write delivers immediately without artificial delay or coalesced tag.
	tLow := time.Now()
	lowID := mkFolder(cookieA, "", "wp-low-freq")
	lowEv, ok := readSSEFrame(t, chA, 2*time.Second)
	if !ok || lowEv.event != "files" || lowEv.id != "" {
		t.Fatalf("low-frequency write expected immediate event: files, got ok=%v frame=%+v", ok, lowEv)
	}
	if time.Since(tLow) >= 2*time.Second {
		t.Fatalf("low-frequency write exceeded FILE-13.2 2s latency: %v", time.Since(tLow))
	}
	lowMap := M(decode([]byte(lowEv.data)).(map[string]any))
	if lowMap.s("reason") != "change" || lowMap.has("coalesced") || strings.Contains(lowEv.data, "wp-low-freq") || strings.Contains(lowEv.data, lowID) {
		t.Fatalf("unexpected low-frequency files payload: %v", lowMap)
	}
	if leak, got := readSSEFrame(t, chB, 120*time.Millisecond); got {
		t.Fatalf("private write by A must not push SSE to B: %+v", leak)
	}

	// 2. Single-transaction batch mutation coalesces 6 deletes into 1 event: files while keeping all 6 ordered changes.
	batchIDs := make([]string, 0, 6)
	for i := 1; i <= 6; i++ {
		batchIDs = append(batchIDs, mkFolder(cookieA, "", fmt.Sprintf("wp-batch-%d", i)))
		if ev, ok := readSSEFrame(t, chA, 2*time.Second); !ok || ev.event != "files" {
			t.Fatalf("expected files event for batch seed %d, got ok=%v frame=%+v", i, ok, ev)
		}
	}
	aBeforeBatch := decodeJSON(t, callDrive("GET", "/api/v1/changes?after=0", cookieA, nil, nil)).s("latest")
	quotedIDs := make([]string, len(batchIDs))
	for i, fid := range batchIDs {
		quotedIDs[i] = fmt.Sprintf("%q", fid)
	}
	batchRec := callDrive("POST", "/api/v1/files/batch", cookieA, strings.NewReader(`{"action":"delete","ids":[`+strings.Join(quotedIDs, ",")+`]}`), jsonHdr)
	if batchRec.Code != 204 {
		t.Fatalf("batch delete expected 204, got %d %s", batchRec.Code, batchRec.Body.String())
	}
	batchEv, ok := readSSEFrame(t, chA, 2*time.Second)
	if !ok || batchEv.event != "files" {
		t.Fatalf("expected 1 coalesced event: files for batch delete, got ok=%v frame=%+v", ok, batchEv)
	}
	batchMap := M(decode([]byte(batchEv.data)).(map[string]any))
	if batchMap.n("coalesced") != 6 {
		t.Fatalf("expected coalesced=6 for 6-item batch delete, got %v", batchMap)
	}
	if extra, got := readSSEFrame(t, chA, 150*time.Millisecond); got {
		t.Fatalf("6-item batch delete emitted redundant extra SSE frame: %+v", extra)
	}
	batchChanges := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(aBeforeBatch), cookieA, nil, nil))
	batchItems := batchChanges["items"].([]any)
	if len(batchItems) != 6 || batchChanges.s("cursor") != batchMap.s("latestChangeId") {
		t.Fatalf("expected 6 ordered change rows matching cursor %s, got %v", batchMap.s("latestChangeId"), batchChanges)
	}

	// 3. Cross-transaction write-peak backpressure coalescing + priority preservation + notification isolation + permission filtering.
	aBeforeBurst := decodeJSON(t, callDrive("GET", "/api/v1/changes?after=0", cookieA, nil, nil)).s("latest")
	bBeforeBurst := decodeJSON(t, callDrive("GET", "/api/v1/changes?after=0", cookieB, nil, nil)).s("latest")

	releaseBurst := make(chan struct{})
	var closeBurstOnce sync.Once
	closeBurst := func() { closeBurstOnce.Do(func() { close(releaseBurst) }) }
	defer closeBurst()

	aEntered := make(chan struct{})
	bEntered := make(chan struct{})
	var aEnterOnce, bEnterOnce sync.Once
	setWriteHook(func(sub *notifSubscriber, ev notifEvent) {
		if ev.event != "files" {
			return
		}
		if sub.uid == "wp-a" {
			entered := false
			aEnterOnce.Do(func() {
				entered = true
				close(aEntered)
			})
			if entered {
				<-releaseBurst
			}
		} else if sub.uid == "wp-b" {
			entered := false
			bEnterOnce.Do(func() {
				entered = true
				close(bEntered)
			})
			if entered {
				<-releaseBurst
			}
		}
	})

	// Trigger write puts both A and B writers deterministically mid-flush.
	triggerID := mkFolder(cookieA, sharedID, "wp-peak-trigger")
	select {
	case <-aEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for A SSE writer to enter backpressure hook")
	}
	select {
	case <-bEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for B SSE writer to enter backpressure hook")
	}

	// Commit 9 sequential transactions while both writers are busy:
	// - 5 folder creates in sharedID (A & B visible)
	// - B shares bShareToAID with A (real notification + share file event for A; share file event for B)
	// - A revokes B's share on sharedID (revoke/resync for B & A)
	// - B favorites bOwnID (low-priority favorite for B after revoke — must NEVER downgrade revoke/resync!)
	// - A creates post-revoke folder in sharedID (A only — FILE-13.3: B must NEVER receive it)
	peakNames := []string{"wp-peak-trigger"}
	for i := 1; i <= 5; i++ {
		nm := fmt.Sprintf("wp-peak-%d", i)
		peakNames = append(peakNames, nm)
		mkFolder(cookieA, sharedID, nm)
	}
	if r := callDrive("POST", "/api/v1/shares", cookieB, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"wp-a@example.test","permission":"read"}`, bShareToAID)), jsonHdr); r.Code != 200 {
		t.Fatalf("share B->A expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/shares/"+shareID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("revoke share A->B expected 204, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/files/"+bOwnID, cookieB, strings.NewReader(`{"favorite":true}`), jsonHdr); r.Code != 200 {
		t.Fatalf("favorite by B expected 200, got %d %s", r.Code, r.Body.String())
	}
	postRevID := mkFolder(cookieA, sharedID, "wp-post-revoke-secret")
	peakNames = append(peakNames, "wp-post-revoke-secret")

	setWriteHook(nil)
	closeBurst()

	// Drain A's SSE output: expect 1 trigger files frame + 1 isolated notification frame + 1 coalesced files frame (total 2 files frames for 9 writes).
	aFilesFrames := 0
	aNotifFrames := 0
	var aCoalescedMap M
	for i := 0; i < 3; i++ {
		f, ok := readSSEFrame(t, chA, 3*time.Second)
		if !ok {
			t.Fatalf("A expected frame %d/3, got EOF/timeout (files=%d notif=%d)", i+1, aFilesFrames, aNotifFrames)
		}
		switch f.event {
		case "notification":
			aNotifFrames++
		case "files":
			aFilesFrames++
			m := M(decode([]byte(f.data)).(map[string]any))
			if aFilesFrames == 2 {
				aCoalescedMap = m
			}
		default:
			t.Fatalf("unexpected SSE event for A: %+v", f)
		}
	}
	if aNotifFrames != 1 || aFilesFrames != 2 {
		t.Fatalf("A expected 1 preserved notification + 2 files frames (1 trigger + 1 coalesced), got notif=%d files=%d", aNotifFrames, aFilesFrames)
	}
	if extra, got := readSSEFrame(t, chA, 150*time.Millisecond); got {
		t.Fatalf("A received uncoalesced extra frame after burst: %+v", extra)
	}
	if aCoalescedMap.n("coalesced") != 8 || aCoalescedMap.s("reason") != "revoke" || !aCoalescedMap.b("resync") {
		t.Fatalf("A coalesced files frame expected coalesced=8 reason=revoke resync=true, got %v", aCoalescedMap)
	}

	// Drain B's SSE output: expect 1 trigger files frame + 1 coalesced files frame preserving reason=revoke & resync=true despite later favorite.
	bTrig, ok := readSSEFrame(t, chB, 3*time.Second)
	if !ok || bTrig.event != "files" {
		t.Fatalf("B expected trigger files frame, got ok=%v frame=%+v", ok, bTrig)
	}
	bCoal, ok := readSSEFrame(t, chB, 3*time.Second)
	if !ok || bCoal.event != "files" {
		t.Fatalf("B expected 1 coalesced files frame, got ok=%v frame=%+v", ok, bCoal)
	}
	if extra, got := readSSEFrame(t, chB, 150*time.Millisecond); got {
		t.Fatalf("B received extra uncoalesced or post-revoke frame: %+v", extra)
	}
	if strings.Contains(bCoal.data, "wp-post-revoke-secret") || strings.Contains(bCoal.data, postRevID) || strings.Contains(bCoal.data, sharedID) {
		t.Fatalf("B coalesced payload leaked folder metadata: %s", bCoal.data)
	}
	bCoalMap := M(decode([]byte(bCoal.data)).(map[string]any))
	if bCoalMap.s("reason") != "revoke" || !bCoalMap.b("resync") || bCoalMap.n("coalesced") < 8 {
		t.Fatalf("B coalesced frame must preserve revoke+resync across later favorite and coalesce burst, got %v", bCoalMap)
	}

	// Unrelated user C receives ZERO frames and ZERO changes.
	if leak, got := readSSEFrame(t, chC, 150*time.Millisecond); got {
		t.Fatalf("unrelated user C received SSE event during burst: %+v", leak)
	}
	cChanges := decodeJSON(t, callDrive("GET", "/api/v1/changes?after=0", cookieC, nil, nil))
	if len(cChanges["items"].([]any)) != 0 {
		t.Fatalf("unrelated user C must see 0 changes, got %v", cChanges)
	}

	// Verify ordered cursor catch-up and final file-tree consistency for A and B.
	aDelta := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(aBeforeBurst), cookieA, nil, nil))
	if aDelta.b("resync") || aDelta.s("cursor") != aCoalescedMap.s("latestChangeId") {
		t.Fatalf("A delta cursor mismatch: coalesced=%s delta=%v", aCoalescedMap.s("latestChangeId"), aDelta)
	}
	aItems := aDelta["items"].([]any)
	var prevID int64
	seenCreated := map[string]bool{}
	for _, raw := range aItems {
		it := M(raw.(map[string]any))
		cid, err := strconv.ParseInt(it.s("id"), 10, 64)
		if err != nil || cid <= prevID {
			t.Fatalf("A changes must be strictly ascending: prev=%d cur=%v", prevID, it)
		}
		prevID = cid
		if it.s("action") == "create" {
			seenCreated[it.s("fileId")] = true
		}
	}
	if !seenCreated[triggerID] || !seenCreated[postRevID] || len(seenCreated) != 7 {
		t.Fatalf("A missed committed creates in ordered catch-up: len=%d map=%v", len(seenCreated), seenCreated)
	}
	aTree := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(sharedID), cookieA, nil, nil))
	aTreeNames := map[string]bool{}
	for _, raw := range aTree["items"].([]any) {
		aTreeNames[M(raw.(map[string]any)).s("name")] = true
	}
	if len(aTreeNames) != len(peakNames) {
		t.Fatalf("A final shared folder tree mismatch: want %d got %v", len(peakNames), aTreeNames)
	}
	for _, nm := range peakNames {
		if !aTreeNames[nm] {
			t.Fatalf("A final tree missing %q: %v", nm, aTreeNames)
		}
	}

	bDelta := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(bBeforeBurst), cookieB, nil, nil))
	if bDelta.b("resync") || bDelta.s("cursor") != bCoalMap.s("latestChangeId") {
		t.Fatalf("B delta cursor mismatch: coalesced=%s delta=%v", bCoalMap.s("latestChangeId"), bDelta)
	}
	var bPrevID int64
	foundBRevoke, foundBFav := false, false
	for _, raw := range bDelta["items"].([]any) {
		it := M(raw.(map[string]any))
		cid, err := strconv.ParseInt(it.s("id"), 10, 64)
		if err != nil || cid <= bPrevID {
			t.Fatalf("B changes must be strictly ascending: prev=%d cur=%v", bPrevID, it)
		}
		bPrevID = cid
		if it.s("fileId") == postRevID || it.s("fileId") == sharedID {
			t.Fatalf("FILE-13.3 violation: revoked sharee B saw revoked/post-revoke fileId: %v", it)
		}
		if it.s("action") == "share-revoked" && it.s("fileId") == "" {
			foundBRevoke = true
		}
		if it.s("action") == "favorite" {
			foundBFav = true
		}
	}
	if !foundBRevoke || !foundBFav {
		t.Fatalf("B ordered catch-up missing share-revoked or favorite: %v", bDelta)
	}
	if r := callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(sharedID), cookieB, nil, nil); r.Code != 404 {
		t.Fatalf("revoked sharee B browsing sharedID expected 404, got %d", r.Code)
	}

	// 4. Auth eviction under write burst preempts queued files frames and closes stream immediately.
	releaseEvict := make(chan struct{})
	var closeEvictOnce sync.Once
	closeEvict := func() { closeEvictOnce.Do(func() { close(releaseEvict) }) }
	defer closeEvict()

	aEvictEntered := make(chan struct{})
	var aEvictOnce sync.Once
	setWriteHook(func(sub *notifSubscriber, ev notifEvent) {
		if sub.uid == "wp-a" && ev.event == "files" {
			entered := false
			aEvictOnce.Do(func() {
				entered = true
				close(aEvictEntered)
			})
			if entered {
				<-releaseEvict
			}
		}
	})
	mkFolder(cookieA, "", "wp-evict-trigger")
	select {
	case <-aEvictEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for A writer to enter eviction hook")
	}
	for i := 1; i <= 4; i++ {
		mkFolder(cookieA, "", fmt.Sprintf("wp-evict-burst-%d", i))
	}
	if r := callDrive("POST", "/api/v1/logout", cookieA, strings.NewReader(`{}`), jsonHdr); r.Code != 204 {
		t.Fatalf("logout A expected 204, got %d %s", r.Code, r.Body.String())
	}
	setWriteHook(nil)
	closeEvict()

	// Expect trigger files frame from before logout, then IMMEDIATELY auth_invalid and stream EOF (no queued burst files frame).
	evTrig, ok := readSSEFrame(t, chA, 3*time.Second)
	if !ok || evTrig.event != "files" {
		t.Fatalf("expected pre-logout trigger files frame, got ok=%v frame=%+v", ok, evTrig)
	}
	evAuth, ok := readSSEFrame(t, chA, 3*time.Second)
	if !ok || evAuth.event != "auth_invalid" {
		t.Fatalf("auth_invalid must preempt queued burst files frames, got ok=%v frame=%+v", ok, evAuth)
	}
	if extra, got := readSSEFrame(t, chA, 300*time.Millisecond); got {
		t.Fatalf("evicted stream must close immediately without extra frames, got %+v", extra)
	}
}

func TestTranscodeRetryAndVersionConsistency(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieUser := seedUserSession(d, "tx-user", "user", 64<<20)
	cookieSuper := seedUserSession(d, "tx-super", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	d.rows(`update settings set vals=vals||'{"transcode":true,"height":1080}'::jsonb where section='media'`)

	origRunner := transcodeRunner
	t.Cleanup(func() { transcodeRunner = origRunner })

	upload := func(name string, data []byte, overwrite bool) M {
		b, ct := multipartBody(t, "", name, data)
		u := "/api/v1/files"
		if overwrite {
			u += "?conflict=overwrite"
		}
		rec := callDrive("POST", u, cookieUser, b, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s overwrite=%v failed: %d %s", name, overwrite, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	findJob := func(jobID string) M {
		rec := callDrive("GET", "/api/v1/admin/jobs", cookieSuper, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /admin/jobs failed: %d %s", rec.Code, rec.Body.String())
		}
		items, _ := decodeJSON(t, rec)["items"].([]any)
		for _, raw := range items {
			m := M(raw.(map[string]any))
			if m.s("id") == jobID {
				return m
			}
		}
		t.Fatalf("job %s not found in /admin/jobs", jobID)
		return nil
	}

	// 1. Upload v1 and queue transcode; explicit versionId matches v1 and /admin/jobs reports sourceState=current.
	v1Bytes := []byte("synthetic-hevc-stream-v1-payload")
	v1 := upload("clip.mkv", v1Bytes, false)
	fileID, v1ID := v1.s("id"), v1.s("versionId")
	q1Rec := callDrive("GET", "/api/v1/files/"+fileID+"/preview?mode=transcode", cookieUser, nil, nil)
	if q1Rec.Code != 503 {
		t.Fatalf("v1 transcode enqueue expected 503, got %d %s", q1Rec.Code, q1Rec.Body.String())
	}
	q1 := decodeJSON(t, q1Rec)
	v1Job := q1.s("jobId")
	if q1.s("code") != "transcoding" || q1.s("status") != "queued" || q1.s("versionId") != v1ID || v1Job == "" {
		t.Fatalf("unexpected v1 queue payload: %v", q1)
	}
	j1Cur := findJob(v1Job)
	if j1Cur.s("sourceState") != "current" || j1Cur.s("fileName") != "clip.mkv" || j1Cur.s("versionId") != v1ID || j1Cur.s("ownerUsername") != "tx-user" {
		t.Fatalf("expected v1 job attributed as current version, got %v", j1Cur)
	}

	// 2. Upload v2 (same filename, different content) while v1 remains historical; fail and retry v1's old job.
	v2Bytes := []byte("synthetic-hevc-stream-v2-different-payload")
	v2 := upload("clip.mkv", v2Bytes, true)
	v2ID := v2.s("versionId")
	if v2ID == "" || v2ID == v1ID {
		t.Fatalf("expected distinct v2 versionId, got v1=%q v2=%q", v1ID, v2ID)
	}
	transcodeRunner = func(ctx context.Context, input, output, mode string, height int64) {
		fail(500, "conversion", "合成临时转码错误")
	}
	if !runOneTranscodeJob(d) {
		t.Fatal("expected worker to process v1Job")
	}
	j1Hist := findJob(v1Job)
	if j1Hist.s("status") != "failed" || j1Hist.s("sourceState") != "historical" || j1Hist.s("versionId") != v1ID || j1Hist.s("currentVersionId") != v2ID || !j1Hist.b("canRetry") {
		t.Fatalf("expected failed v1Job attributed as retryable historical version, got %v", j1Hist)
	}
	// /resume must not bypass /retry on a failed job.
	if badResume := callDrive("POST", "/api/v1/admin/jobs/"+v1Job+"/resume", cookieSuper, strings.NewReader("{}"), jsonHdr); badResume.Code != 409 {
		t.Fatalf("resume on failed job expected 409, got %d %s", badResume.Code, badResume.Body.String())
	}
	if retV1 := callDrive("POST", "/api/v1/admin/jobs/"+v1Job+"/retry", cookieSuper, strings.NewReader("{}"), jsonHdr); retV1.Code != 200 || decodeJSON(t, retV1).s("status") != "queued" {
		t.Fatalf("retry historical v1Job expected 200 queued, got %d %s", retV1.Code, retV1.Body.String())
	}
	transcodeRunner = func(ctx context.Context, input, output, mode string, height int64) {
		must(os.WriteFile(output, []byte("v1-transcoded-mp4-output"), 0600))
	}
	if !runOneTranscodeJob(d) {
		t.Fatal("expected worker to complete retried v1Job")
	}
	// Retried v1 output serves explicit ?versionId=v1 ONLY and NEVER replaces current v2 preview.
	histPrev := callDrive("GET", "/api/v1/files/"+fileID+"/preview?versionId="+v1ID+"&mode=transcode", cookieUser, nil, nil)
	if histPrev.Code != 200 || histPrev.Body.String() != "v1-transcoded-mp4-output" {
		t.Fatalf("historical v1 preview expected 200 v1 output, got %d %q", histPrev.Code, histPrev.Body.String())
	}
	curPrev := callDrive("GET", "/api/v1/files/"+fileID+"/preview?mode=transcode", cookieUser, nil, nil)
	if curPrev.Code != 503 {
		t.Fatalf("current v2 preview must not serve v1 output, expected 503 transcoding, got %d %q", curPrev.Code, curPrev.Body.String())
	}
	q2 := decodeJSON(t, curPrev)
	v2Job := q2.s("jobId")
	if q2.s("code") != "transcoding" || q2.s("status") != "queued" || q2.s("versionId") != v2ID || v2Job == "" || v2Job == v1Job {
		t.Fatalf("unexpected v2 queue payload: %v", q2)
	}

	// 3. Mid-execution source removal (trashing file while v2Job is running): worker must discard output and fail.
	v2Hash := digest(digest(string(v2Bytes)) + "transcode1080")
	transcodeRunner = func(ctx context.Context, input, output, mode string, height int64) {
		must(os.WriteFile(output, []byte("v2-should-be-discarded"), 0600))
		if delRec := callDrive("DELETE", "/api/v1/files/"+fileID, cookieUser, nil, nil); delRec.Code != 204 {
			t.Fatalf("mid-transcode trash failed: %d %s", delRec.Code, delRec.Body.String())
		}
	}
	if !runOneTranscodeJob(d) {
		t.Fatal("expected worker to process v2Job")
	}
	if exists(filepath.Join(derivatives(), v2Hash+".mp4")) {
		t.Fatal("mid-run trashed file must not leave derivative output on disk")
	}
	j2Trash := findJob(v2Job)
	if j2Trash.s("status") != "failed" || j2Trash.s("sourceState") != "trashed" || j2Trash.b("canRetry") || j2Trash.s("retryBlockedReason") != "source_trashed" || !strings.Contains(j2Trash.s("error"), "转码期间") {
		t.Fatalf("expected mid-run trashed job failed & non-retryable, got %v", j2Trash)
	}
	if retTrash := callDrive("POST", "/api/v1/admin/jobs/"+v2Job+"/retry", cookieSuper, strings.NewReader("{}"), jsonHdr); retTrash.Code != 409 || decodeJSON(t, retTrash).s("code") != "transcode_source_trashed" {
		t.Fatalf("retry trashed job expected 409 transcode_source_trashed, got %d %s", retTrash.Code, retTrash.Body.String())
	}

	// 4. Restore file, remove historical version v1, verify explicit v1 returns 404 and missing-source retry is rejected.
	if restRec := callDrive("POST", "/api/v1/files/"+fileID+"/restore", cookieUser, strings.NewReader("{}"), jsonHdr); restRec.Code != 200 {
		t.Fatalf("restore file expected 200, got %d %s", restRec.Code, restRec.Body.String())
	}
	if delVer := callDrive("DELETE", "/api/v1/files/"+fileID+"/versions/"+v1ID, cookieUser, nil, nil); delVer.Code != 204 {
		t.Fatalf("delete historical v1 expected 204, got %d %s", delVer.Code, delVer.Body.String())
	}
	if gonePrev := callDrive("GET", "/api/v1/files/"+fileID+"/preview?versionId="+v1ID+"&mode=transcode", cookieUser, nil, nil); gonePrev.Code != 404 {
		t.Fatalf("deleted historical version preview expected 404, got %d", gonePrev.Code)
	}
	// Simulate v1Job being failed after v1 was removed -> retry must be rejected with transcode_source_missing.
	d.rows("update jobs set status='failed',error='原文件版本已移除' where id=$1", v1Job)
	j1Miss := findJob(v1Job)
	if j1Miss.s("sourceState") != "missing" || j1Miss.b("canRetry") || j1Miss.s("retryBlockedReason") != "source_missing" {
		t.Fatalf("expected removed-version job marked missing & non-retryable, got %v", j1Miss)
	}
	if retMiss := callDrive("POST", "/api/v1/admin/jobs/"+v1Job+"/retry", cookieSuper, strings.NewReader("{}"), jsonHdr); retMiss.Code != 409 || decodeJSON(t, retMiss).s("code") != "transcode_source_missing" {
		t.Fatalf("retry missing-source job expected 409 transcode_source_missing, got %d %s", retMiss.Code, retMiss.Body.String())
	}

	// 5. Still-live failed job (v2Job after restore) is NOT auto-requeued on preview GET (returns failed + jobError),
	// whereas a stale-source failed job or cancelled job IS cleanly rebound & re-queued when a live blob with identical content is requested.
	liveFailRec := callDrive("GET", "/api/v1/files/"+fileID+"/preview?mode=transcode", cookieUser, nil, nil)
	liveFail := decodeJSON(t, liveFailRec)
	if liveFailRec.Code != 503 || liveFail.s("status") != "failed" || liveFail.s("versionId") != v2ID || liveFail.s("jobError") == "" {
		t.Fatalf("still-live failed job expected 503 status=failed with jobError, got %d %v", liveFailRec.Code, liveFail)
	}
	// Remove cached v1 derivative and re-upload identical v1 bytes as a new live file -> stale failed v1Job rebounds to new live blob and queues.
	v1Hash := digest(digest(string(v1Bytes)) + "transcode1080")
	_ = os.Remove(filepath.Join(derivatives(), v1Hash+".mp4"))
	reup := upload("reupload.mkv", v1Bytes, false)
	reupID, reupVer := reup.s("id"), reup.s("versionId")
	reupBlob := d.one("select blob from tree where id=$1", reupID).s("blob")
	qReup := decodeJSON(t, callDrive("GET", "/api/v1/files/"+reupID+"/preview?mode=transcode", cookieUser, nil, nil))
	if qReup.s("jobId") != v1Job || qReup.s("status") != "queued" || qReup.s("versionId") != reupVer {
		t.Fatalf("stale-source failed job must rebind and re-queue for new live blob, got %v", qReup)
	}
	if gotSrc := d.one("select source from jobs where id=$1", v1Job).s("source"); gotSrc != reupBlob {
		t.Fatalf("v1Job source not rebound to live blob: got %q want %q", gotSrc, reupBlob)
	}
	// Cancelling and previewing again must also recover from cancelled without permanent deadlock.
	if canRec := callDrive("POST", "/api/v1/admin/jobs/"+v1Job+"/cancel", cookieSuper, strings.NewReader("{}"), jsonHdr); canRec.Code != 200 {
		t.Fatalf("cancel v1Job expected 200, got %d %s", canRec.Code, canRec.Body.String())
	}
	qAfterCancel := decodeJSON(t, callDrive("GET", "/api/v1/files/"+reupID+"/preview?mode=transcode", cookieUser, nil, nil))
	if qAfterCancel.s("jobId") != v1Job || qAfterCancel.s("status") != "queued" {
		t.Fatalf("cancelled transcode job must re-queue on explicit preview request, got %v", qAfterCancel)
	}

	// 6. Changing media.height invalidates old job ID (configObsolete=true -> 409 transcode_obsolete on retry).
	d.rows(`update settings set vals=vals||'{"height":480}'::jsonb where section='media'`)
	j2Obs := findJob(v2Job)
	if !j2Obs.b("configObsolete") || j2Obs.b("canRetry") || j2Obs.s("retryBlockedReason") != "config_obsolete" {
		t.Fatalf("expected height-changed v2Job marked configObsolete, got %v", j2Obs)
	}
	if retObs := callDrive("POST", "/api/v1/admin/jobs/"+v2Job+"/retry", cookieSuper, strings.NewReader("{}"), jsonHdr); retObs.Code != 409 || decodeJSON(t, retObs).s("code") != "transcode_obsolete" {
		t.Fatalf("retry height-obsolete job expected 409 transcode_obsolete, got %d %s", retObs.Code, retObs.Body.String())
	}
}

func TestLegacyEmptyTargetTranscodeSlotAccounting(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "leg-a", "user", 64<<20)
	cookieB := seedUserSession(d, "leg-b", "user", 64<<20)
	cookieSuper := seedUserSession(d, "leg-super", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	d.rows(`update settings set vals=vals||'{"transcode":true,"height":1080}'::jsonb where section='media'`)

	uidB := d.one("select id from users where username='leg-b'").s("id")
	uploadFor := func(cookie, name string, data []byte) M {
		b, ct := multipartBody(t, "", name, data)
		rec := callDrive("POST", "/api/v1/files", cookie, b, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}

	// 1. Single-owner legacy active job (target='') counts toward owner A's 10-slot cap,
	// does NOT count toward B, and never mutates jobs.target.
	soleFile := uploadFor(cookieA, "sole.mkv", []byte("legacy-sole-a-bytes"))
	soleRow := d.one("select blob,hash from tree where id=$1", soleFile.s("id"))
	soleLegacyID := "media-" + digest(soleRow.s("hash")+"transcode1080")
	d.rows("insert into jobs(id,kind,source,target,status) values($1,'transcode',$2,'','queued')", soleLegacyID, soleRow.s("blob"))

	// Non-active single-owner legacy jobs (paused/failed/done/cancelled) and unreferenced orphan legacy job must NOT consume A's slots.
	solePausedFile := uploadFor(cookieA, "sole-paused.mkv", []byte("legacy-sole-paused-bytes"))
	solePausedRow := d.one("select blob,hash from tree where id=$1", solePausedFile.s("id"))
	solePausedID := "media-" + digest(solePausedRow.s("hash")+"transcode1080")
	d.rows("insert into jobs(id,kind,source,target,status) values($1,'transcode',$2,'','paused')", solePausedID, solePausedRow.s("blob"))

	soleFailedFile := uploadFor(cookieA, "sole-failed.mkv", []byte("legacy-sole-failed-bytes"))
	soleFailedRow := d.one("select blob,hash from tree where id=$1", soleFailedFile.s("id"))
	soleFailedID := "media-" + digest(soleFailedRow.s("hash")+"transcode1080")
	d.rows("insert into jobs(id,kind,source,target,status) values($1,'transcode',$2,'','failed')", soleFailedID, soleFailedRow.s("blob"))

	d.rows("insert into jobs(id,kind,source,target,status) values('media-orphan-legacy','transcode','no-such-blob','','queued')")

	// Ambiguous multi-owner legacy active job (shared blob referenced by both A and B) must NOT be charged to A or B.
	sharedFileA := uploadFor(cookieA, "shared-blob.mkv", []byte("legacy-shared-ab-bytes"))
	sharedRow := d.one("select blob,hash from tree where id=$1", sharedFileA.s("id"))
	sharedFileBID := id()
	d.rows("insert into files(id,owner,parent,name,kind,author) values($1,$2,null,'shared-copy.mkv','file',$2)", sharedFileBID, uidB)
	d.rows("insert into versions(id,file,blob,author) values($1,$2,$3,$4)", id(), sharedFileBID, sharedRow.s("blob"), uidB)
	sharedLegacyID := "media-" + digest(sharedRow.s("hash")+"transcode1080")
	d.rows("insert into jobs(id,kind,source,target,status) values($1,'transcode',$2,'','queued')", sharedLegacyID, sharedRow.s("blob"))

	// Also insert a second shared legacy job (failed) where A's copy is trashed while B's copy is live:
	// because A still has a trashed reference, owner remains ambiguous and must not be guessed/charged to B.
	trashSharedA := uploadFor(cookieA, "trash-shared.mkv", []byte("legacy-trash-shared-ab-bytes"))
	trashSharedRow := d.one("select blob,hash from tree where id=$1", trashSharedA.s("id"))
	trashSharedBID := id()
	d.rows("insert into files(id,owner,parent,name,kind,author) values($1,$2,null,'trash-shared-b.mkv','file',$2)", trashSharedBID, uidB)
	d.rows("insert into versions(id,file,blob,author) values($1,$2,$3,$4)", id(), trashSharedBID, trashSharedRow.s("blob"), uidB)
	if delRec := callDrive("DELETE", "/api/v1/files/"+trashSharedA.s("id"), cookieA, nil, nil); delRec.Code != 204 {
		t.Fatalf("trash shared A expected 204, got %d", delRec.Code)
	}
	trashSharedLegacyID := "media-" + digest(trashSharedRow.s("hash")+"transcode1080")
	d.rows("insert into jobs(id,kind,source,target,status) values($1,'transcode',$2,'','running')", trashSharedLegacyID, trashSharedRow.s("blob"))

	// Fill 9 owned active jobs for A -> together with 1 uniquely-owned legacy job (soleLegacyID), A is at 10/10.
	ownedJobIDs := make([]string, 0, 9)
	for i := range 9 {
		f := uploadFor(cookieA, fmt.Sprintf("a-%d.mkv", i), []byte(fmt.Sprintf("owned-a-payload-%d", i)))
		rec := callDrive("GET", "/api/v1/files/"+f.s("id")+"/preview?mode=transcode", cookieA, nil, nil)
		if rec.Code != 503 {
			t.Fatalf("owned A job %d expected 503 queued, got %d %s", i, rec.Code, rec.Body.String())
		}
		ownedJobIDs = append(ownedJobIDs, decodeJSON(t, rec).s("jobId"))
	}

	// 10th owned job for A must be rejected with 429 busy (soleLegacyID counted; shared/orphan/paused/failed not over-counted).
	tenthA := uploadFor(cookieA, "a-tenth.mkv", []byte("owned-a-payload-tenth"))
	if overRec := callDrive("GET", "/api/v1/files/"+tenthA.s("id")+"/preview?mode=transcode", cookieA, nil, nil); overRec.Code != 429 || decodeJSON(t, overRec).s("code") != "busy" {
		t.Fatalf("10th owned job with 1 active single-owner legacy job expected 429 busy, got %d %s", overRec.Code, overRec.Body.String())
	}

	// Admin retry and resume of A's other single-owner legacy jobs must also be blocked by A's 10/10 cap.
	if rFail := callDrive("POST", "/api/v1/admin/jobs/"+soleFailedID+"/retry", cookieSuper, strings.NewReader("{}"), jsonHdr); rFail.Code != 429 || decodeJSON(t, rFail).s("code") != "busy" {
		t.Fatalf("retry single-owner legacy failed job at 10/10 expected 429 busy, got %d %s", rFail.Code, rFail.Body.String())
	}
	if rPause := callDrive("POST", "/api/v1/admin/jobs/"+solePausedID+"/resume", cookieSuper, strings.NewReader("{}"), jsonHdr); rPause.Code != 429 || decodeJSON(t, rPause).s("code") != "busy" {
		t.Fatalf("resume single-owner legacy paused job at 10/10 expected 429 busy, got %d %s", rPause.Code, rPause.Body.String())
	}

	// B must still get full 10 owned slots (neither A's sole legacy job nor the two ambiguous multi-owner legacy jobs block B).
	for i := range 10 {
		fb := uploadFor(cookieB, fmt.Sprintf("b-%d.mkv", i), []byte(fmt.Sprintf("owned-b-payload-%d", i)))
		rec := callDrive("GET", "/api/v1/files/"+fb.s("id")+"/preview?mode=transcode", cookieB, nil, nil)
		if rec.Code != 503 {
			t.Fatalf("B job %d expected 503 queued (not blocked by A or ambiguous legacy jobs), got %d %s", i, rec.Code, rec.Body.String())
		}
	}
	eleventhB := uploadFor(cookieB, "b-11.mkv", []byte("owned-b-payload-11"))
	if overB := callDrive("GET", "/api/v1/files/"+eleventhB.s("id")+"/preview?mode=transcode", cookieB, nil, nil); overB.Code != 429 || decodeJSON(t, overB).s("code") != "busy" {
		t.Fatalf("B 11th job expected 429 busy, got %d %s", overB.Code, overB.Body.String())
	}

	// Free 1 slot for A by pausing an owned job -> retrying A's single-owner failed legacy job now succeeds (keeping target='').
	if pRec := callDrive("POST", "/api/v1/admin/jobs/"+ownedJobIDs[0]+"/pause", cookieSuper, strings.NewReader("{}"), jsonHdr); pRec.Code != 200 {
		t.Fatalf("pause owned A job expected 200, got %d %s", pRec.Code, pRec.Body.String())
	}
	if okRetry := callDrive("POST", "/api/v1/admin/jobs/"+soleFailedID+"/retry", cookieSuper, strings.NewReader("{}"), jsonHdr); okRetry.Code != 200 || decodeJSON(t, okRetry).s("status") != "queued" {
		t.Fatalf("retry single-owner legacy job after freeing slot expected 200 queued, got %d %s", okRetry.Code, okRetry.Body.String())
	}
	// Now A is back to 10/10 -> resuming solePausedID is blocked again.
	if rPause2 := callDrive("POST", "/api/v1/admin/jobs/"+solePausedID+"/resume", cookieSuper, strings.NewReader("{}"), jsonHdr); rPause2.Code != 429 || decodeJSON(t, rPause2).s("code") != "busy" {
		t.Fatalf("resume single-owner legacy job back at 10/10 expected 429 busy, got %d %s", rPause2.Code, rPause2.Body.String())
	}

	// Retrying an ambiguous multi-owner legacy job is NOT falsely blocked even though both A and B are at 10/10.
	d.rows("update jobs set status='failed' where id=$1", sharedLegacyID)
	if okShared := callDrive("POST", "/api/v1/admin/jobs/"+sharedLegacyID+"/retry", cookieSuper, strings.NewReader("{}"), jsonHdr); okShared.Code != 200 || decodeJSON(t, okShared).s("status") != "queued" {
		t.Fatalf("ambiguous multi-owner legacy job must not be falsely blocked on retry, got %d %s", okShared.Code, okShared.Body.String())
	}

	// Verify jobs.target remained '' for all legacy jobs and no spurious ownership rewrite occurred.
	for _, legID := range []string{soleLegacyID, soleFailedID, solePausedID, sharedLegacyID, trashSharedLegacyID} {
		if got := d.one("select target from jobs where id=$1", legID).s("target"); got != "" {
			t.Fatalf("legacy job %s target mutated to %q (want empty)", legID, got)
		}
	}
}

func TestNonHLSPlaybackSignedTicketAndHeadErrors(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "pb-a", "user", 64<<20)
	cookieB := seedUserSession(d, "pb-b", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	folderRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"Videos"}`), jsonHdr)
	if folderRec.Code != 200 {
		t.Fatalf("mkdir failed: %d %s", folderRec.Code, folderRec.Body.String())
	}
	folderID := decodeJSON(t, folderRec).s("id")
	upload := func(name string, data []byte, overwrite bool) M {
		b, ct := multipartBody(t, folderID, name, data)
		u := "/api/v1/files"
		if overwrite {
			u += "?conflict=overwrite"
		}
		rec := callDrive("POST", u, cookieA, b, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}

	v1Data := []byte("0123456789abcdef-direct-mp4-v1-bytes")
	v1 := upload("demo.mp4", v1Data, false)
	fileID, v1ID := v1.s("id"), v1.s("versionId")
	d.rows("insert into shares(id,file,uid,permission) values('sh-nonhls',$1,(select id from users where username='pb-b'),'read')", folderID)

	// 1. Direct Range playback (mode="") issues 10-minute signed ticket URL and validates GET Range + HEAD.
	pbDirect := callDrive("GET", "/api/v1/files/"+fileID+"/playback", cookieB, nil, nil)
	if pbDirect.Code != 200 {
		t.Fatalf("direct playback ticket expected 200, got %d %s", pbDirect.Code, pbDirect.Body.String())
	}
	directURL := decodeJSON(t, pbDirect).s("url")
	if !strings.HasPrefix(directURL, "/api/v1/files/"+fileID+"/preview?") || !strings.Contains(directURL, "ticket=") || strings.Contains(directURL, "mode=") {
		t.Fatalf("unexpected direct signed playback URL: %q", directURL)
	}
	rangeRec := callDrive("GET", directURL, cookieB, nil, map[string]string{"Range": "bytes=0-15"})
	if rangeRec.Code != 206 || rangeRec.Body.String() != "0123456789abcdef" {
		t.Fatalf("signed direct Range expected 206 first 16 bytes, got %d %q", rangeRec.Code, rangeRec.Body.String())
	}
	if headOK := callDrive("HEAD", directURL, cookieB, nil, nil); headOK.Code != 200 {
		t.Fatalf("signed direct HEAD expected 200, got %d", headOK.Code)
	}

	// 2. Explicit mode=remux + cached derivative works with signed ticket and rejects cross-mode/cross-user/expired on GET and HEAD with X-Playback-Error.
	v1Hash := d.one("select hash from tree where id=$1", fileID).s("hash")
	remuxKey := digest(v1Hash + "remux" + d.settings("media").s("height") + ".mp4")
	must(os.MkdirAll(derivatives(), 0700))
	must(os.WriteFile(filepath.Join(derivatives(), remuxKey+".mp4"), []byte("synthetic-remux-mp4-v1"), 0600))

	pbRemux := callDrive("GET", "/api/v1/files/"+fileID+"/playback?mode=remux&versionId="+url.QueryEscape(v1ID), cookieB, nil, nil)
	if pbRemux.Code != 200 {
		t.Fatalf("remux playback ticket expected 200, got %d %s", pbRemux.Code, pbRemux.Body.String())
	}
	remuxURL := decodeJSON(t, pbRemux).s("url")
	if !strings.Contains(remuxURL, "mode=remux") || !strings.Contains(remuxURL, "versionId="+v1ID) || !strings.Contains(remuxURL, "ticket=") {
		t.Fatalf("remux signed URL must preserve mode & versionId: %q", remuxURL)
	}
	if got := callDrive("GET", remuxURL, cookieB, nil, nil); got.Code != 200 || got.Body.String() != "synthetic-remux-mp4-v1" {
		t.Fatalf("signed remux GET expected 200 cached mp4, got %d %q", got.Code, got.Body.String())
	}
	// Cross-user ticket rejected on HEAD with X-Playback-Error: ticket_expired.
	if crossHead := callDrive("HEAD", remuxURL, cookieA, nil, nil); crossHead.Code != 403 || crossHead.Header().Get("X-Playback-Error") != "ticket_expired" {
		t.Fatalf("cross-user HEAD expected 403 X-Playback-Error=ticket_expired, got %d %q", crossHead.Code, crossHead.Header().Get("X-Playback-Error"))
	}
	// Cross-mode misuse (remux ticket used on mode=audio) rejected on HEAD with X-Playback-Error: ticket_expired.
	wrongModeURL := strings.Replace(remuxURL, "mode=remux", "mode=audio", 1)
	if wrongHead := callDrive("HEAD", wrongModeURL, cookieB, nil, nil); wrongHead.Code != 403 || wrongHead.Header().Get("X-Playback-Error") != "ticket_expired" {
		t.Fatalf("cross-mode HEAD expected 403 X-Playback-Error=ticket_expired, got %d %q", wrongHead.Code, wrongHead.Header().Get("X-Playback-Error"))
	}

	// 3. Overwriting file invalidates current-version direct ticket (blob mismatch -> 403 ticket_expired on HEAD),
	// while explicit ?versionId=v1 ticket stays valid until share revocation.
	_ = upload("demo.mp4", []byte("0123456789abcdef-direct-mp4-v2-updated"), true)
	if staleHead := callDrive("HEAD", directURL, cookieB, nil, nil); staleHead.Code != 403 || staleHead.Header().Get("X-Playback-Error") != "ticket_expired" {
		t.Fatalf("current-version ticket after overwrite expected 403 X-Playback-Error=ticket_expired, got %d %q", staleHead.Code, staleHead.Header().Get("X-Playback-Error"))
	}
	if histHead := callDrive("HEAD", remuxURL, cookieB, nil, nil); histHead.Code != 200 {
		t.Fatalf("explicit historical version ticket must stay valid after overwrite, got %d", histHead.Code)
	}

	// 4. Revoking share immediately returns 404 on renewal and signed HEAD/GET.
	d.rows("delete from shares where id='sh-nonhls'")
	if revPb := callDrive("GET", "/api/v1/files/"+fileID+"/playback?mode=remux", cookieB, nil, nil); revPb.Code != 404 {
		t.Fatalf("revoked share playback renewal expected 404, got %d", revPb.Code)
	}
	if revHead := callDrive("HEAD", remuxURL, cookieB, nil, nil); revHead.Code != 404 {
		t.Fatalf("revoked share signed HEAD expected 404, got %d", revHead.Code)
	}

	// 5. Public password-protected share non-HLS signed playback does not charge maxDownloads,
	// and expired unlock returns 403 with X-Playback-Error: password_required on HEAD.
	linkRec := callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"password":"pass-1234","maxDownloads":1}`, fileID)), jsonHdr)
	if linkRec.Code != 200 {
		t.Fatalf("create password link expected 200, got %d %s", linkRec.Code, linkRec.Body.String())
	}
	lk := decodeJSON(t, linkRec)
	tok, lkID := lk.s("token"), lk.s("id")
	unlockRec := callDrive("POST", "/api/v1/public/"+tok+"/unlock", "", strings.NewReader(`{"password":"pass-1234"}`), jsonHdr)
	if unlockRec.Code != 204 {
		t.Fatalf("unlock share expected 204, got %d %s", unlockRec.Code, unlockRec.Body.String())
	}
	var linkCookie string
	for _, ck := range unlockRec.Result().Cookies() {
		if ck.Name == "link" {
			linkCookie = ck.Name + "=" + ck.Value
		}
	}
	if linkCookie == "" {
		t.Fatal("missing link unlock cookie")
	}
	pubPb := callDrive("GET", "/api/v1/public/"+tok+"/playback?fileId="+url.QueryEscape(fileID), "", nil, map[string]string{"Cookie": linkCookie})
	if pubPb.Code != 200 {
		t.Fatalf("public non-HLS playback ticket expected 200, got %d %s", pubPb.Code, pubPb.Body.String())
	}
	pubURL := decodeJSON(t, pubPb).s("url")
	if d.one("select downloads from links where id=$1", lkID).n("downloads") != 0 {
		t.Fatal("GET /public/{token}/playback must not consume maxDownloads")
	}
	if pubHead := callDrive("HEAD", pubURL, "", nil, map[string]string{"Cookie": linkCookie}); pubHead.Code != 200 {
		t.Fatalf("public signed HEAD expected 200, got %d", pubHead.Code)
	}
	// Expire password unlock challenge -> HEAD must surface X-Playback-Error: password_required for non-HLS recheck.
	d.rows("update challenges set expires=now()-interval '1 minute' where purpose='unlock' and subject=$1", lkID)
	if expUnlockHead := callDrive("HEAD", pubURL, "", nil, map[string]string{"Cookie": linkCookie}); expUnlockHead.Code != 403 || expUnlockHead.Header().Get("X-Playback-Error") != "password_required" {
		t.Fatalf("expired share unlock HEAD expected 403 X-Playback-Error=password_required, got %d %q", expUnlockHead.Code, expUnlockHead.Header().Get("X-Playback-Error"))
	}
}

func TestSubtitlesDiscoveryConversionAndScopeIsolation(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "sub-a", "user", 64<<20)
	cookieB := seedUserSession(d, "sub-b", "user", 64<<20)
	cookieC := seedUserSession(d, "sub-c", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(parent, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parent, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(parent, name string, data []byte) M {
		b, ct := multipartBody(t, parent, name, data)
		rec := callDrive("POST", "/api/v1/files", cookieA, b, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}

	dirID := mkdir("", "MovieDir")
	otherDirID := mkdir("", "OtherDir")
	video := upload(dirID, "episode.mp4", []byte("synthetic-mp4-video"))
	vidID := video.s("id")

	// GBK-encoded SRT ("中文字幕" = D6 D0 CE C4 D7 D6 C4 BB, "你好" = C4 E3 BA C3) + HTML/script injection attempt.
	gbkSRT := append([]byte("1\r\n00:00:01,500 --> 00:00:04,25\r\n<i>"), []byte{0xD6, 0xD0, 0xCE, 0xC4, 0xD7, 0xD6, 0xC4, 0xBB}...)
	gbkSRT = append(gbkSRT, []byte("</i> <script>alert(1)</script> & ")...)
	gbkSRT = append(gbkSRT, []byte{0xC4, 0xE3, 0xBA, 0xC3}...)
	gbkSRT = append(gbkSRT, []byte("\r\n\r\n")...)
	subSRT := upload(dirID, "episode.srt", gbkSRT)

	// UTF-8 BOM VTT with language tag + malicious STYLE block and HTML tag that must be stripped/escaped.
	utf8VTT := append([]byte{0xEF, 0xBB, 0xBF}, []byte("WEBVTT\n\nSTYLE\n::cue { background: url(https://evil.invalid); }\n\nNOTE ignore me\n\n00:00:02.000 --> 00:00:05.000\n<img src=x onerror=alert(1)> Hello & 日本語\n")...)
	subVTT := upload(dirID, "episode.ja.vtt", utf8VTT)

	// Unrelated sibling files and outside-directory subtitle that must NEVER match.
	otherSRT := upload(dirID, "episode2.srt", []byte("1\n00:00:01,000 --> 00:00:02,000\nOther\n"))
	secretTxt := upload(dirID, "secret.txt", []byte("private notes"))
	outsideSRT := upload(otherDirID, "episode.srt", []byte("1\n00:00:01,000 --> 00:00:02,000\nOutside\n"))
	badSRT := upload(dirID, "episode.bad.srt", []byte("not a valid subtitle file"))

	// 1. Owner discovers only matched same-directory .srt/.vtt subtitles, exact match sorted first.
	listRec := callDrive("GET", "/api/v1/files/"+vidID+"/subtitles", cookieA, nil, nil)
	if listRec.Code != 200 {
		t.Fatalf("owner subtitles list expected 200, got %d %s", listRec.Code, listRec.Body.String())
	}
	items := decodeJSON(t, listRec)["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("expected 3 matched subtitles (episode.srt, episode.bad.srt, episode.ja.vtt), got %d: %v", len(items), items)
	}
	if M(items[0].(map[string]any)).s("id") != subSRT.s("id") {
		t.Fatalf("expected exact same-stem episode.srt sorted first, got %v", items[0])
	}

	// 2. GBK SRT -> UTF-8 WebVTT conversion preserves Chinese text and neutralizes script tags.
	srtRec := callDrive("GET", "/api/v1/files/"+vidID+"/subtitle?subtitleId="+url.QueryEscape(subSRT.s("id")), cookieA, nil, nil)
	if srtRec.Code != 200 || srtRec.Header().Get("Content-Type") != "text/vtt; charset=utf-8" || srtRec.Header().Get("X-Subtitle-Encoding") != "gbk" {
		t.Fatalf("GBK SRT convert failed: code=%d ct=%q enc=%q body=%q", srtRec.Code, srtRec.Header().Get("Content-Type"), srtRec.Header().Get("X-Subtitle-Encoding"), srtRec.Body.String())
	}
	srtBody := srtRec.Body.String()
	if !strings.HasPrefix(srtBody, "WEBVTT\n\n") || !strings.Contains(srtBody, "00:00:01.500 --> 00:00:04.250") || !strings.Contains(srtBody, "中文字幕") || !strings.Contains(srtBody, "你好") || strings.Contains(srtBody, "<script>") || !strings.Contains(srtBody, "&lt;script&gt;") {
		t.Fatalf("unexpected converted VTT body: %q", srtBody)
	}

	// 3. UTF-8 VTT strips STYLE/NOTE blocks and escapes raw HTML tags safely.
	vttRec := callDrive("GET", "/api/v1/files/"+vidID+"/subtitle?subtitleId="+url.QueryEscape(subVTT.s("id")), cookieA, nil, nil)
	if vttRec.Code != 200 || vttRec.Header().Get("X-Subtitle-Encoding") != "utf-8" {
		t.Fatalf("UTF-8 VTT fetch failed: %d %q", vttRec.Code, vttRec.Body.String())
	}
	vttBody := vttRec.Body.String()
	if strings.Contains(vttBody, "STYLE") || strings.Contains(vttBody, "evil.invalid") || strings.Contains(vttBody, "<img") || !strings.Contains(vttBody, "&lt;img") || !strings.Contains(vttBody, "日本語") {
		t.Fatalf("VTT sanitization failed: %q", vttBody)
	}

	// 4. Reject non-matching sibling, unrelated text file, outside-dir subtitle, self-ID, and malformed subtitle (415).
	for _, badID := range []string{otherSRT.s("id"), secretTxt.s("id"), outsideSRT.s("id"), vidID} {
		if r := callDrive("GET", "/api/v1/files/"+vidID+"/subtitle?subtitleId="+url.QueryEscape(badID), cookieA, nil, nil); r.Code != 404 {
			t.Fatalf("non-matching subtitleId %s expected 404, got %d %s", badID, r.Code, r.Body.String())
		}
	}
	if badFmt := callDrive("GET", "/api/v1/files/"+vidID+"/subtitle?subtitleId="+url.QueryEscape(badSRT.s("id")), cookieA, nil, nil); badFmt.Code != 415 {
		t.Fatalf("malformed subtitle expected 415, got %d %s", badFmt.Code, badFmt.Body.String())
	}

	// 5. In-site share boundaries: single-file share to B exposes NO sibling subtitles; folder share to C allows access until revoked.
	d.rows("insert into shares(id,file,uid,permission) values('sh-single-sub',$1,(select id from users where username='sub-b'),'read')", vidID)
	d.rows("insert into shares(id,file,uid,permission) values('sh-folder-sub',$1,(select id from users where username='sub-c'),'read')", dirID)

	bList := decodeJSON(t, callDrive("GET", "/api/v1/files/"+vidID+"/subtitles", cookieB, nil, nil))["items"].([]any)
	if len(bList) != 0 {
		t.Fatalf("single-file in-site share must not expose sibling subtitles, got %v", bList)
	}
	if bFetch := callDrive("GET", "/api/v1/files/"+vidID+"/subtitle?subtitleId="+url.QueryEscape(subSRT.s("id")), cookieB, nil, nil); bFetch.Code != 404 {
		t.Fatalf("single-file sharee subtitle fetch expected 404, got %d", bFetch.Code)
	}
	cList := decodeJSON(t, callDrive("GET", "/api/v1/files/"+vidID+"/subtitles", cookieC, nil, nil))["items"].([]any)
	if len(cList) != 3 {
		t.Fatalf("folder sharee expected 3 subtitles, got %v", cList)
	}
	if cFetch := callDrive("GET", "/api/v1/files/"+vidID+"/subtitle?subtitleId="+url.QueryEscape(subSRT.s("id")), cookieC, nil, nil); cFetch.Code != 200 {
		t.Fatalf("folder sharee subtitle fetch expected 200, got %d", cFetch.Code)
	}
	// Revoke folder share -> immediately 404.
	d.rows("delete from shares where id='sh-folder-sub'")
	if cRev := callDrive("GET", "/api/v1/files/"+vidID+"/subtitle?subtitleId="+url.QueryEscape(subSRT.s("id")), cookieC, nil, nil); cRev.Code != 404 {
		t.Fatalf("revoked folder sharee subtitle fetch expected 404, got %d", cRev.Code)
	}

	// 6. Public SINGLE-FILE link must NEVER expose sibling subtitles or filenames; public FOLDER link allows matched subtitles inside folder without charging maxDownloads.
	singleLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, vidID)), jsonHdr))
	singleTok := singleLink.s("token")
	singleSubList := callDrive("GET", "/api/v1/public/"+singleTok+"/subtitles", "", nil, nil)
	if singleSubList.Code != 200 || len(decodeJSON(t, singleSubList)["items"].([]any)) != 0 {
		t.Fatalf("public single-file link must return empty subtitle list, got %d %s", singleSubList.Code, singleSubList.Body.String())
	}
	if singleSubFetch := callDrive("GET", "/api/v1/public/"+singleTok+"/subtitle?subtitleId="+url.QueryEscape(subSRT.s("id")), "", nil, nil); singleSubFetch.Code != 404 {
		t.Fatalf("public single-file link must reject sibling subtitle fetch with 404, got %d", singleSubFetch.Code)
	}

	folderLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"password":"sub-pass","maxDownloads":1}`, dirID)), jsonHdr))
	folderTok, folderLinkID := folderLink.s("token"), folderLink.s("id")
	if lockedSub := callDrive("GET", "/api/v1/public/"+folderTok+"/subtitles?fileId="+url.QueryEscape(vidID), "", nil, nil); lockedSub.Code != 403 {
		t.Fatalf("locked public folder subtitles expected 403, got %d", lockedSub.Code)
	}
	unlk := callDrive("POST", "/api/v1/public/"+folderTok+"/unlock", "", strings.NewReader(`{"password":"sub-pass"}`), jsonHdr)
	if unlk.Code != 204 {
		t.Fatalf("unlock folder link expected 204, got %d", unlk.Code)
	}
	var lkCookie string
	for _, ck := range unlk.Result().Cookies() {
		if ck.Name == "link" {
			lkCookie = ck.Name + "=" + ck.Value
		}
	}
	pubSubList := callDrive("GET", "/api/v1/public/"+folderTok+"/subtitles?fileId="+url.QueryEscape(vidID), "", nil, map[string]string{"Cookie": lkCookie})
	if pubSubList.Code != 200 || len(decodeJSON(t, pubSubList)["items"].([]any)) != 3 {
		t.Fatalf("public folder link subtitles expected 3 items, got %d %s", pubSubList.Code, pubSubList.Body.String())
	}
	pubSubFetch := callDrive("GET", "/api/v1/public/"+folderTok+"/subtitle?fileId="+url.QueryEscape(vidID)+"&subtitleId="+url.QueryEscape(subSRT.s("id")), "", nil, map[string]string{"Cookie": lkCookie})
	if pubSubFetch.Code != 200 || !strings.Contains(pubSubFetch.Body.String(), "中文字幕") {
		t.Fatalf("public folder subtitle fetch failed: %d %q", pubSubFetch.Code, pubSubFetch.Body.String())
	}
	if pubOutside := callDrive("GET", "/api/v1/public/"+folderTok+"/subtitle?fileId="+url.QueryEscape(vidID)+"&subtitleId="+url.QueryEscape(outsideSRT.s("id")), "", nil, map[string]string{"Cookie": lkCookie}); pubOutside.Code != 404 {
		t.Fatalf("public folder link outside-dir subtitle expected 404, got %d", pubOutside.Code)
	}
	if d.one("select downloads from links where id=$1", folderLinkID).n("downloads") != 0 {
		t.Fatal("public subtitle listing/fetch must not consume maxDownloads")
	}
}

func TestOfficialRepoAboutSyncAndVersionNotice(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "repo-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "repo-admin", "admin", 64<<20)
	cookieUser := seedUserSession(d, "repo-user", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Verify storage_revision=16 migration is registered and idempotent, and default state is offline.
	if d.one("select v from storage_revision where v=16") == nil {
		t.Fatal("expected storage_revision=16 for repo_sync_001.sql")
	}
	d.repoSyncSchema()

	// Outbound allowlist & SSRF guard checks (UPD-02).
	for _, badURL := range []string{
		"http://api.github.com/repos/IwasakiYouko/UntitledDrive",
		"https://evil.example/repos/IwasakiYouko/UntitledDrive",
		"https://127.0.0.1/repos/IwasakiYouko/UntitledDrive",
		"https://user:pass@api.github.com/repos/IwasakiYouko/UntitledDrive",
		"https://api.github.com:8443/repos/IwasakiYouko/UntitledDrive",
	} {
		if _, err := validateGitHubAPIURL(badURL); err == nil {
			t.Fatalf("expected outbound URL %q to be rejected", badURL)
		}
	}
	for _, badIP := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "::1", "fc00::1"} {
		if isPublicGlobalIP(net.ParseIP(badIP)) {
			t.Fatalf("expected non-public IP %s to be blocked", badIP)
		}
	}

	// Deterministic clock & synthetic GitHub API stub (zero real outbound traffic).
	origFetch, origClock := repoHTTPFetch, repoClock
	origVer, origBuild := appVersion, appBuild
	defer func() {
		repoHTTPFetch = origFetch
		repoClock = origClock
		appVersion = origVer
		appBuild = origBuild
	}()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	repoClock = func() time.Time { return now }
	appVersion = "v1.0.0"
	appBuild = "build-100"

	var fetchedPaths []string
	var repoResp repoHTTPResponse
	var branchResp repoHTTPResponse
	var aboutResp repoHTTPResponse
	var relResp repoHTTPResponse

	makeRepoOK := func() repoHTTPResponse {
		return repoHTTPResponse{
			StatusCode: 200,
			ETag:       `"etag-repo-1"`,
			Body: []byte(jsonStr(M{
				"id":             officialRepoID,
				"full_name":      officialRepoFullName,
				"private":        false,
				"visibility":     "public",
				"default_branch": "main",
				"owner":          M{"id": officialOwnerID, "login": "IwasakiYouko"},
			})),
		}
	}
	makeAboutResp := func(md string, etag string) repoHTTPResponse {
		return repoHTTPResponse{
			StatusCode: 200,
			ETag:       etag,
			Body: []byte(jsonStr(M{
				"type":     "file",
				"name":     "ABOUT.md",
				"path":     "ABOUT.md",
				"size":     len(md),
				"encoding": "base64",
				"content":  base64.StdEncoding.EncodeToString([]byte(md)),
			})),
		}
	}
	repoResp = makeRepoOK()
	branchResp = repoHTTPResponse{StatusCode: 200, Body: []byte(`{"commit":{"sha":"1111111111111111111111111111111111111111"}}`)}
	aboutResp = makeAboutResp("# 关于 {site}\n\n纯中文仓库说明，请联系{contact}。\n\n```md\n<!-- lang:ko -->\n```\n", `"etag-about-1"`)
	relResp = repoHTTPResponse{
		StatusCode: 200,
		ETag:       `"etag-rel-1"`,
		Body: []byte(jsonStr([]M{
			{"tag_name": "v2.0.0", "name": "Draft", "draft": true, "prerelease": false, "published_at": "2026-12-27T00:00:00Z", "body": "draft"},
			{"tag_name": "v1.9.0", "name": "Pre", "draft": false, "prerelease": true, "published_at": "2026-12-27T00:00:00Z", "body": "pre"},
			{"tag_name": "release-999", "name": "BadTag", "draft": false, "prerelease": false, "published_at": "2026-12-27T00:00:00Z", "body": "bad"},
			{"tag_name": "v1.1.9", "name": "Old Patch Published Later", "draft": false, "prerelease": false, "published_at": "2026-12-28T00:00:00Z", "body": "old"},
			{"tag_name": "v1.2.0", "name": "Stable 1.2.0", "draft": false, "prerelease": false, "published_at": "2026-12-26T00:00:00Z", "body": "## Highlights\n- Safe release notes\n<script>alert(1)</script>"},
		})),
	}

	repoHTTPFetch = func(_ context.Context, apiPath, etag string, _ int64) (repoHTTPResponse, error) {
		fetchedPaths = append(fetchedPaths, apiPath)
		switch {
		case apiPath == "/repos/"+officialRepoFullName:
			if etag != "" && etag == repoResp.ETag {
				return repoHTTPResponse{StatusCode: 304, NotModified: true, ETag: etag}, nil
			}
			return repoResp, nil
		case strings.HasPrefix(apiPath, "/repos/"+officialRepoFullName+"/branches/"):
			return branchResp, nil
		case strings.HasPrefix(apiPath, "/repos/"+officialRepoFullName+"/contents/ABOUT.md"):
			if etag != "" && etag == aboutResp.ETag {
				return repoHTTPResponse{StatusCode: 304, NotModified: true, ETag: etag}, nil
			}
			return aboutResp, nil
		case strings.HasPrefix(apiPath, "/repos/"+officialRepoFullName+"/releases"):
			if etag != "" && etag == relResp.ETag {
				return repoHTTPResponse{StatusCode: 304, NotModified: true, ETag: etag}, nil
			}
			return relResp, nil
		default:
			t.Fatalf("unexpected outbound GitHub API path: %s", apiPath)
			return repoHTTPResponse{}, nil
		}
	}

	// 2. Default state is offline (privacy.services.githubConnection == false), viewing /about & /admin/repo makes zero outbound calls.
	privDef := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))
	if M(privDef["services"].(map[string]any)).b("githubConnection") {
		t.Fatal("default privacy githubConnection should be false while schedules are off")
	}
	adminRead := callDrive("GET", "/api/v1/admin/repo", cookieAdmin, nil, nil)
	if adminRead.Code != 200 || !decodeJSON(t, adminRead).b("readOnly") {
		t.Fatalf("regular admin GET /admin/repo expected 200 readOnly=true, got %d %s", adminRead.Code, adminRead.Body.String())
	}
	if len(fetchedPaths) != 0 {
		t.Fatalf("read-only page/admin views must not contact GitHub, saw %v", fetchedPaths)
	}

	// 3. Regular admin mutations -> 403; source-override parameters -> 400 with zero outbound traffic (UPD-01.1 / UPD-01.3).
	for _, ep := range []string{"/api/v1/admin/repo/verify", "/api/v1/admin/repo/about/refresh", "/api/v1/admin/repo/updates/check"} {
		if r := callDrive("POST", ep, cookieAdmin, strings.NewReader(`{}`), jsonHdr); r.Code != 403 {
			t.Fatalf("regular admin POST %s expected 403, got %d", ep, r.Code)
		}
	}
	if r := callDrive("POST", "/api/v1/admin/repo/about/refresh?repoUrl=https://evil.example/x", cookieSuper, strings.NewReader(`{}`), jsonHdr); r.Code != 400 {
		t.Fatalf("query repoUrl override expected 400, got %d", r.Code)
	}
	if r := callDrive("POST", "/api/v1/admin/repo/updates/check", cookieSuper, strings.NewReader(`{"branch":"evil","ignoreSignature":true}`), jsonHdr); r.Code != 400 {
		t.Fatalf("body override expected 400, got %d", r.Code)
	}
	if len(fetchedPaths) != 0 {
		t.Fatalf("rejected requests must not hit GitHub, saw %v", fetchedPaths)
	}

	// 4. Parse validation: duplicate marker & unsupported lang:ko block file with line numbers; unknown {var} blocks only that language.
	dupParse := parseAboutMarkdown([]byte("# 中文\n\n<!-- lang:en -->\n\nEn\n\n<!-- lang:en -->\n\nDup\n"))
	if dupParse.FileError == "" || dupParse.FileErrorLine != 7 {
		t.Fatalf("expected duplicate lang:en error at line 7, got %+v", dupParse)
	}
	koParse := parseAboutMarkdown([]byte("# 中文\n\n<!-- lang:ko -->\n\nKorean\n"))
	if koParse.FileError == "" || koParse.FileErrorLine != 3 {
		t.Fatalf("expected unsupported lang:ko error at line 3, got %+v", koParse)
	}
	varParse := parseAboutMarkdown([]byte("# 中文\n\n正常 {site}\n\n<!-- lang:ja -->\n\nこんにちは {site}\n\n<!-- lang:en -->\n\nBad {secret_token}\n"))
	if varParse.FileError != "" || varParse.Languages["zh"].Status != "ready" || varParse.Languages["ja"].Status != "ready" || varParse.Languages["en"].Status != "error" || varParse.Languages["en"].ErrorLine != 11 {
		t.Fatalf("expected en-only error at line 11 while zh/ja stay ready, got %+v", varParse)
	}

	// 5. Refresh pure-zh ABOUT.md (with fenced <!-- lang:ko --> ignored), verify live /about unchanged until published, then publish zh only.
	ref1 := callDrive("POST", "/api/v1/admin/repo/about/refresh", cookieSuper, strings.NewReader(`{}`), jsonHdr)
	if ref1.Code != 200 {
		t.Fatalf("about refresh expected 200, got %d %s", ref1.Code, ref1.Body.String())
	}
	if decodeJSON(t, callDrive("GET", "/api/v1/pages/about?lang=zh", "", nil, nil)).b("published") {
		t.Fatal("pending ABOUT.md refresh must not publish automatically")
	}
	// Dedupe within 60s: second click makes no extra outbound fetch.
	beforeDedupe := len(fetchedPaths)
	ref1Dup := decodeJSON(t, callDrive("POST", "/api/v1/admin/repo/about/refresh", cookieSuper, strings.NewReader(`{}`), jsonHdr))
	if !M(ref1Dup["actionResult"].(map[string]any)).b("deduped") || len(fetchedPaths) != beforeDedupe {
		t.Fatalf("expected 60s dedupe on repeat refresh, actionResult=%v", ref1Dup["actionResult"])
	}
	// Publish zh (en/ja missing in file -> rejected if requested).
	if badPub := callDrive("POST", "/api/v1/admin/repo/about/publish", cookieSuper, strings.NewReader(`{"languages":["en"]}`), jsonHdr); badPub.Code != 400 {
		t.Fatalf("publishing missing en language expected 400, got %d", badPub.Code)
	}
	pub1 := callDrive("POST", "/api/v1/admin/repo/about/publish", cookieSuper, strings.NewReader(`{"languages":["zh"],"commit":"1111111111111111111111111111111111111111"}`), jsonHdr)
	if pub1.Code != 200 {
		t.Fatalf("publish zh expected 200, got %d %s", pub1.Code, pub1.Body.String())
	}

	// 6. Role-scoped /pages/about visibility (LEG-06): visitor sees NO version/build/updateSummary; user sees version; superadmin sees cached updateSummary.
	visAbout := decodeJSON(t, callDrive("GET", "/api/v1/pages/about?lang=zh", "", nil, nil))
	visFixed := M(visAbout["fixed"].(map[string]any))
	if visFixed.has("version") || visFixed.has("build") || visFixed.has("updateSummary") {
		t.Fatalf("visitor /pages/about must not expose version/build/updateSummary: %v", visFixed)
	}
	if !strings.Contains(visAbout.s("body"), "纯中文仓库说明") {
		t.Fatalf("expected published zh ABOUT.md body, got %q", visAbout.s("body"))
	}
	visEn := decodeJSON(t, callDrive("GET", "/api/v1/pages/about?lang=en", "", nil, nil))
	if visEn.s("body") != "" {
		t.Fatalf("unpublished en About must not substitute zh text, got %q", visEn.s("body"))
	}
	usrFixed := M(decodeJSON(t, callDrive("GET", "/api/v1/pages/about", cookieUser, nil, nil))["fixed"].(map[string]any))
	if usrFixed.s("version") != "v1.0.0" || usrFixed.has("updateSummary") {
		t.Fatalf("authenticated user should see version only without updateSummary: %v", usrFixed)
	}

	// 7. Update check picks highest stable SemVer v1.2.0 (ignoring drafts/prereleases/v1.1.9), blocks download pending X-27, notifies superadmin once.
	updRec := callDrive("POST", "/api/v1/admin/repo/updates/check", cookieSuper, strings.NewReader(`{}`), jsonHdr)
	if updRec.Code != 200 {
		t.Fatalf("updates check expected 200, got %d %s", updRec.Code, updRec.Body.String())
	}
	updView := M(decodeJSON(t, updRec)["updates"].(map[string]any))
	latestRel := M(updView["latest"].(map[string]any))
	if updView.s("status") != "available" || latestRel.s("tag") != "v1.2.0" || latestRel.b("canDownload") || latestRel.s("downloadBlockedCode") != "signing_key_pending_x27" {
		t.Fatalf("unexpected update check result: status=%s latest=%v", updView.s("status"), latestRel)
	}
	supFixed := M(decodeJSON(t, callDrive("GET", "/api/v1/pages/about", cookieSuper, nil, nil))["fixed"].(map[string]any))
	supUpd := M(supFixed["updateSummary"].(map[string]any))
	if supUpd.s("status") != "available" || supUpd.s("latestTag") != "v1.2.0" {
		t.Fatalf("superadmin /pages/about should see cached updateSummary: %v", supUpd)
	}

	// 8. Enabling schedule updates privacy.services.githubConnection to true.
	if r := callDrive("PATCH", "/api/v1/admin/repo/schedules", cookieSuper, strings.NewReader(`{"aboutCheckSchedule":"daily","updateCheckSchedule":"weekly"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("enable schedules expected 200, got %d %s", r.Code, r.Body.String())
	}
	privOn := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))
	if !M(privOn["services"].(map[string]any)).b("githubConnection") {
		t.Fatal("privacy githubConnection should be true when scheduled check is enabled")
	}

	// 9. Identity mismatch (changed repo ID) locks down BOTH refresh & update check, disables schedules, preserves live /about, allows offline restore-builtin, and recovers only after re-verify.
	now = now.Add(2 * time.Minute)
	repoResp = repoHTTPResponse{
		StatusCode: 200,
		ETag:       `"etag-repo-evil"`,
		Body: []byte(jsonStr(M{
			"id":             int64(999999999),
			"full_name":      officialRepoFullName,
			"private":        false,
			"visibility":     "public",
			"default_branch": "main",
			"owner":          M{"id": officialOwnerID, "login": "IwasakiYouko"},
		})),
	}
	misRec := decodeJSON(t, callDrive("POST", "/api/v1/admin/repo/about/refresh", cookieSuper, strings.NewReader(`{}`), jsonHdr))
	if M(misRec["identity"].(map[string]any)).s("status") != "mismatch" {
		t.Fatalf("expected identity mismatch, got %v", misRec["identity"])
	}
	if M(misRec["about"].(map[string]any)).s("schedule") != "off" || M(misRec["updates"].(map[string]any)).s("schedule") != "off" {
		t.Fatalf("identity mismatch must force both schedules off: %v %v", misRec["about"], misRec["updates"])
	}
	// Live published zh About stays intact during mismatch.
	if !strings.Contains(decodeJSON(t, callDrive("GET", "/api/v1/pages/about?lang=zh", "", nil, nil)).s("body"), "纯中文仓库说明") {
		t.Fatal("identity mismatch must preserve already-published About content")
	}
	// Subsequent refresh & update check blocked with 409 repo_mismatch.
	if r := callDrive("POST", "/api/v1/admin/repo/about/refresh", cookieSuper, strings.NewReader(`{}`), jsonHdr); r.Code != 409 {
		t.Fatalf("refresh during mismatch expected 409, got %d", r.Code)
	}
	if r := callDrive("POST", "/api/v1/admin/repo/updates/check", cookieSuper, strings.NewReader(`{}`), jsonHdr); r.Code != 409 {
		t.Fatalf("update check during mismatch expected 409, got %d", r.Code)
	}
	// Offline restore-builtin works even during mismatch (UPD-08) and is reversible via rollback.
	beforeOffline := len(fetchedPaths)
	if r := callDrive("POST", "/api/v1/admin/repo/about/restore-builtin", cookieSuper, strings.NewReader(`{"lang":"zh"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("offline restore-builtin expected 200, got %d %s", r.Code, r.Body.String())
	}
	if len(fetchedPaths) != beforeOffline || decodeJSON(t, callDrive("GET", "/api/v1/pages/about?lang=zh", "", nil, nil)).b("published") {
		t.Fatal("restore-builtin must run offline and revert live zh About to built-in")
	}
	if r := callDrive("POST", "/api/v1/admin/repo/about/rollback", cookieSuper, strings.NewReader(`{"lang":"zh"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("offline rollback expected 200, got %d %s", r.Code, r.Body.String())
	}
	if !strings.Contains(decodeJSON(t, callDrive("GET", "/api/v1/pages/about?lang=zh", "", nil, nil)).s("body"), "纯中文仓库说明") {
		t.Fatal("rollback after restore-builtin must restore previous published zh About content")
	}
	// Recover after repo identity returns to official values and superadmin clicks re-verify.
	now = now.Add(2 * time.Minute)
	repoResp = makeRepoOK()
	verRec := decodeJSON(t, callDrive("POST", "/api/v1/admin/repo/verify", cookieSuper, strings.NewReader(`{}`), jsonHdr))
	if M(verRec["identity"].(map[string]any)).s("status") != "verified" {
		t.Fatalf("re-verify after restoration expected verified, got %v", verRec["identity"])
	}

	// 10. Rate limit (429 Retry-After) sets cooldown window and blocks repeat requests with 429 without hitting upstream.
	now = now.Add(2 * time.Minute)
	relResp = repoHTTPResponse{StatusCode: 429, RetryAfter: "180", Body: []byte(`{"message":"API rate limit exceeded"}`)}
	rl1 := decodeJSON(t, callDrive("POST", "/api/v1/admin/repo/updates/check", cookieSuper, strings.NewReader(`{}`), jsonHdr))
	if M(rl1["updates"].(map[string]any)).s("status") != "rate_limited" {
		t.Fatalf("expected rate_limited status, got %v", rl1["updates"])
	}
	beforeRL := len(fetchedPaths)
	rl2 := callDrive("POST", "/api/v1/admin/repo/updates/check", cookieSuper, strings.NewReader(`{}`), jsonHdr)
	if rl2.Code != 429 || len(fetchedPaths) != beforeRL {
		t.Fatalf("cooldown repeat check expected 429 with zero upstream call, got %d (calls delta %d)", rl2.Code, len(fetchedPaths)-beforeRL)
	}
	// Ensure README.md / about.md were never fetched at any point.
	for _, p := range fetchedPaths {
		if strings.Contains(strings.ToLower(p), "readme") || strings.Contains(p, "/about.md") || strings.Contains(p, "/About.md") {
			t.Fatalf("forbidden repository path fetched: %s", p)
		}
	}
}

func TestUserLinkExceptionsAndBundleThrottling(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "lp-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "lp-admin", "admin", 64<<20)
	cookieUser := seedUserSession(d, "lp-user", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	adminUID := d.one("select id from users where username='lp-admin'").s("id")
	userUID := d.one("select id from users where username='lp-user'").s("id")

	// 1. Verify links_005.sql registered at storage_revision=17 and idempotent.
	if d.one("select v from storage_revision where v=17") == nil {
		t.Fatal("expected storage_revision=17 for links_005.sql")
	}
	d.linksSchema()

	// 2. Configure site default (maxDays=30, allowPermanent=false) + admin role exception (maxDays=90, allowPermanent=true).
	linksVer := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"values":{"defaultDays":7,"maxDays":30,"allowPermanent":false,"remindDays":1,"roleExceptions":{"admin":{"maxDays":90,"allowPermanent":true}}}}`,
		linksVer)), jsonHdr); r.Code != 200 {
		t.Fatalf("configure site/role links policy failed: %d %s", r.Code, r.Body.String())
	}

	// Regular admin cannot edit per-user linkPolicy (403); invalid override key/range rejected with 400.
	if r := callDrive("PATCH", "/api/v1/admin/users/"+userUID, cookieAdmin, strings.NewReader(`{"linkPolicy":{"maxDays":180}}`), jsonHdr); r.Code != 403 {
		t.Fatalf("regular admin PATCH user linkPolicy expected 403, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/users/"+userUID, cookieSuper, strings.NewReader(`{"linkPolicy":{"maxDays":9999}}`), jsonHdr); r.Code != 400 {
		t.Fatalf("out-of-range user linkPolicy maxDays expected 400, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/users/"+userUID, cookieSuper, strings.NewReader(`{"linkPolicy":{"unknownKey":true}}`), jsonHdr); r.Code != 400 {
		t.Fatalf("unknown user linkPolicy key expected 400, got %d", r.Code)
	}

	// 3. Precedence test (user > role > site):
	//    a) Regular user gets per-user override maxDays=180 & allowPermanent=true.
	//    b) Admin (role has maxDays=90, allowPermanent=true) gets partial per-user override maxDays=15 ONLY -> inherits allowPermanent=true from role!
	if r := callDrive("PATCH", "/api/v1/admin/users/"+userUID, cookieSuper, strings.NewReader(`{"linkPolicy":{"maxDays":180,"allowPermanent":true}}`), jsonHdr); r.Code != 200 {
		t.Fatalf("set user linkPolicy failed: %d %s", r.Code, r.Body.String())
	}
	uView := decodeJSON(t, callDrive("GET", "/api/v1/admin/users/"+userUID, cookieAdmin, nil, nil))
	uEff := M(uView["effectiveLinkPolicy"].(map[string]any))
	uSrc := M(uEff["sources"].(map[string]any))
	if uEff.n("maxDays") != 180 || !uEff.b("allowPermanent") || !uEff.b("userException") || uSrc.s("maxDays") != "user" || uSrc.s("allowPermanent") != "user" {
		t.Fatalf("unexpected user effectiveLinkPolicy: %v", uEff)
	}

	if r := callDrive("PATCH", "/api/v1/admin/users/"+adminUID, cookieSuper, strings.NewReader(`{"linkPolicy":{"maxDays":15}}`), jsonHdr); r.Code != 200 {
		t.Fatalf("set partial admin linkPolicy failed: %d %s", r.Code, r.Body.String())
	}
	aMe := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieAdmin, nil, nil))
	aPol := M(aMe["linkPolicy"].(map[string]any))
	aSrc := M(aPol["sources"].(map[string]any))
	if aPol.n("maxDays") != 15 || !aPol.b("allowPermanent") || !aPol.b("userException") || !aPol.b("roleException") || aSrc.s("maxDays") != "user" || aSrc.s("allowPermanent") != "role" {
		t.Fatalf("expected partial override (maxDays from user=15, allowPermanent from role=true), got %v", aPol)
	}

	// Upload files for user & admin and verify actual link creation enforcement.
	mkFile := func(cookie, parent, name string, data []byte) string {
		b, ct := multipartBody(t, parent, name, data)
		r := callDrive("POST", "/api/v1/files", cookie, b, map[string]string{"Content-Type": ct})
		if r.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}
	userFileID := mkFile(cookieUser, "", "u-doc.txt", []byte("user-share-content"))
	adminFileID := mkFile(cookieAdmin, "", "a-doc.txt", []byte("admin-share-content"))

	// Regular user can now create permanent link & 120-day link thanks to per-user exception.
	permLink := callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"permanent":true}`, userFileID)), jsonHdr)
	if permLink.Code != 200 {
		t.Fatalf("user with per-user allowPermanent=true should create permanent link, got %d %s", permLink.Code, permLink.Body.String())
	}
	permLinkID := decodeJSON(t, permLink).s("id")
	d120 := time.Now().UTC().Add(120 * 24 * time.Hour).Format(time.RFC3339Nano)
	longLink := callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"expiresAt":%q}`, userFileID, d120)), jsonHdr)
	if longLink.Code != 200 {
		t.Fatalf("user with per-user maxDays=180 should create 120d link, got %d %s", longLink.Code, longLink.Body.String())
	}
	// Admin overridden to maxDays=15 cannot create 30-day link (400), even though role allows 90d.
	d30 := time.Now().UTC().Add(30 * 24 * time.Hour).Format(time.RFC3339Nano)
	if r := callDrive("POST", "/api/v1/links", cookieAdmin, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"expiresAt":%q}`, adminFileID, d30)), jsonHdr); r.Code != 400 {
		t.Fatalf("admin overridden to maxDays=15 creating 30d link expected 400, got %d", r.Code)
	}

	// 4. Global shortenExisting respects per-user exception (user's permanent & 120d links stay untouched).
	linksVer = decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"shortenExisting":true,"values":{"defaultDays":7,"maxDays":20,"allowPermanent":false,"remindDays":1,"roleExceptions":{"admin":{"maxDays":90,"allowPermanent":true}}}}`,
		linksVer)), jsonHdr); r.Code != 200 {
		t.Fatalf("global shortenExisting failed: %d %s", r.Code, r.Body.String())
	}
	if d.one("select expires from links where id=$1", permLinkID).s("expires") != "" {
		t.Fatal("global tighten must not shorten a user's permanent link protected by per-user exception")
	}

	// Tightening that specific user's override with shortenExisting=true shortens ONLY that user's active links.
	tightUser := callDrive("PATCH", "/api/v1/admin/users/"+userUID, cookieSuper, strings.NewReader(`{"linkPolicy":{"maxDays":10,"allowPermanent":false},"shortenExisting":true}`), jsonHdr)
	if tightUser.Code != 200 || decodeJSON(t, tightUser).n("shortenedCount") != 2 {
		t.Fatalf("per-user tighten expected 2 shortened links, got %d %s", tightUser.Code, tightUser.Body.String())
	}
	if d.one("select expires from links where id=$1", permLinkID).s("expires") == "" {
		t.Fatal("per-user tighten with shortenExisting=true should have set expiry on user's permanent link")
	}

	// 5. Restore inherit (linkPolicy: null) immediately reverts admin back to role exception (90d, permanent=true) and user back to site default (20d, permanent=false).
	if r := callDrive("PATCH", "/api/v1/admin/users/"+adminUID, cookieSuper, strings.NewReader(`{"linkPolicy":null}`), jsonHdr); r.Code != 200 {
		t.Fatalf("restore admin inherit failed: %d %s", r.Code, r.Body.String())
	}
	aRestored := M(decodeJSON(t, callDrive("GET", "/api/v1/me", cookieAdmin, nil, nil))["linkPolicy"].(map[string]any))
	if aRestored.n("maxDays") != 90 || !aRestored.b("allowPermanent") || aRestored.b("userException") || !aRestored.b("roleException") {
		t.Fatalf("admin restore inherit expected role policy (90d/perm), got %v", aRestored)
	}
	if r := callDrive("PATCH", "/api/v1/admin/users/"+userUID, cookieSuper, strings.NewReader(`{"linkPolicy":{}}`), jsonHdr); r.Code != 200 {
		t.Fatalf("restore user inherit failed: %d %s", r.Code, r.Body.String())
	}
	uRestored := M(decodeJSON(t, callDrive("GET", "/api/v1/me", cookieUser, nil, nil))["linkPolicy"].(map[string]any))
	if uRestored.n("maxDays") != 20 || uRestored.b("allowPermanent") || uRestored.b("userException") {
		t.Fatalf("user restore inherit expected site default (20d/no-perm), got %v", uRestored)
	}

	// 6. Folder ZIP bundle actual output, throttling (bytesPerSecond), traffic/maxDownloads accounting, limits, and abort slot release.
	mkFolder := func(cookie, parent, name string) string {
		r := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parent, name)), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("mkdir %s failed: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}
	dirID := mkFolder(cookieUser, "", "中文资料包")
	subDirID := mkFolder(cookieUser, dirID, "子目录")
	payload1 := bytes.Repeat([]byte("A"), 24*1024)
	payload2 := bytes.Repeat([]byte("中"), 8*1024) // 24 KiB UTF-8
	mkFile(cookieUser, dirID, "alpha.bin", payload1)
	mkFile(cookieUser, subDirID, "说明.txt", payload2)

	// Enable share link speed limit = 160 KiB/s (~49.5 KiB ZIP takes ~305ms cleanly in CI without flakiness).
	const limitBytesPerSec int64 = 163840
	linksVer = decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"values":{"defaultDays":7,"maxDays":20,"allowPermanent":false,"remindDays":1,"bytesPerSecond":%d,"monthlyBytes":0}}`,
		linksVer, limitBytesPerSec)), jsonHdr); r.Code != 200 {
		t.Fatalf("set bytesPerSecond failed: %d %s", r.Code, r.Body.String())
	}

	folderLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"maxDownloads":3}`, dirID)), jsonHdr))
	tok, lid := folderLink.s("token"), folderLink.s("id")

	t0 := time.Now()
	zipRec := callDrive("GET", "/api/v1/public/"+tok+"/download", "", nil, nil)
	elapsed := time.Since(t0)
	if zipRec.Code != 200 || zipRec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("public folder bundle expected 200 zip, got %d ct=%q body=%q", zipRec.Code, zipRec.Header().Get("Content-Type"), zipRec.Body.String())
	}
	zipBytes := zipRec.Body.Len()
	if zipBytes <= len(payload1)+len(payload2) {
		t.Fatalf("expected streamed ZIP size > raw payload bytes (%d), got %d", len(payload1)+len(payload2), zipBytes)
	}
	measuredRate := float64(zipBytes) / elapsed.Seconds()
	expectedDur := time.Duration(float64(zipBytes) / float64(limitBytesPerSec) * float64(time.Second))
	t.Logf("throttled ZIP output: bytes=%d elapsed=%v expected=%v measuredRate=%.1f B/s limit=%d B/s", zipBytes, elapsed, expectedDur, measuredRate, limitBytesPerSec)
	if measuredRate > float64(limitBytesPerSec)*1.05 || elapsed < expectedDur*85/100 {
		t.Fatalf("throttled ZIP output exceeded configured limit: bytes=%d elapsed=%v measuredRate=%.1f B/s limit=%d B/s", zipBytes, elapsed, measuredRate, limitBytesPerSec)
	}
	if measuredRate < float64(limitBytesPerSec)*0.25 {
		t.Fatalf("throttled ZIP output stalled far below expected rate: bytes=%d elapsed=%v measuredRate=%.1f B/s limit=%d B/s", zipBytes, elapsed, measuredRate, limitBytesPerSec)
	}
	assertValidFolderZIP := func(body []byte, label string) {
		zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			t.Fatalf("%s: invalid streamed ZIP archive: %v", label, err)
		}
		gotFiles := map[string][]byte{}
		for _, zf := range zr.File {
			if strings.HasSuffix(zf.Name, "/") {
				continue
			}
			rc, err := zf.Open()
			if err != nil {
				t.Fatalf("%s: open zip entry %s: %v", label, zf.Name, err)
			}
			data, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatalf("%s: read zip entry %s: %v", label, zf.Name, err)
			}
			gotFiles[zf.Name] = data
		}
		if !bytes.Equal(gotFiles["中文资料包/alpha.bin"], payload1) || !bytes.Equal(gotFiles["中文资料包/子目录/说明.txt"], payload2) {
			t.Fatalf("%s: unexpected ZIP entries or content: keys=%d", label, len(gotFiles))
		}
	}
	assertValidFolderZIP(zipRec.Body.Bytes(), "throttled public bundle")
	if d.one("select downloads from links where id=$1", lid).n("downloads") != 1 {
		t.Fatal("public folder bundle download must charge maxDownloads exactly once")
	}
	if billed := d.one("select coalesce(sum(bytes),0) b from traffic where link=$1", lid).n("b"); billed < int64(len(payload1)+len(payload2)) {
		t.Fatalf("expected traffic billing >= payload bytes, got %d", billed)
	}

	// 7. Verify B1.20 LNK-09 A3-configurable bundle limits: legacy defaults (100,000 files / 50 GB decimal),
	//    superadmin-only permission, invalid value rejection (400), live effect across auth/public/HEAD/queue with dynamic 413 message & history.
	if r := callDrive("GET", "/api/v1/admin/settings/links", cookieAdmin, nil, nil); r.Code != 403 {
		t.Fatalf("regular admin GET /admin/settings/links expected 403, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieAdmin, strings.NewReader(`{"version":1,"values":{"bundleMaxFiles":500}}`), jsonHdr); r.Code != 403 {
		t.Fatalf("regular admin PATCH /admin/settings/links expected 403, got %d", r.Code)
	}
	linksGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))
	linksVals := M(linksGet["values"].(map[string]any))
	if linksVals.n("bundleMaxFiles") != 100000 || linksVals.n("bundleMaxBytes") != 50*1000*1000*1000 {
		t.Fatalf("legacy settings.links expected default bundle limits 100000 / 50GB, got %v", linksVals)
	}
	for _, badBody := range []string{
		fmt.Sprintf(`{"version":%d,"values":{"bundleMaxFiles":0}}`, linksGet.n("version")),
		fmt.Sprintf(`{"version":%d,"values":{"bundleMaxFiles":-1}}`, linksGet.n("version")),
		fmt.Sprintf(`{"version":%d,"values":{"bundleMaxFiles":"10"}}`, linksGet.n("version")),
		fmt.Sprintf(`{"version":%d,"values":{"bundleMaxFiles":1.5}}`, linksGet.n("version")),
		fmt.Sprintf(`{"version":%d,"values":{"bundleMaxFiles":null}}`, linksGet.n("version")),
		fmt.Sprintf(`{"version":%d,"values":{"bundleMaxBytes":0}}`, linksGet.n("version")),
		fmt.Sprintf(`{"version":%d,"values":{"bundleMaxBytes":-5}}`, linksGet.n("version")),
		fmt.Sprintf(`{"version":%d,"values":{"bundleMaxBytes":"100"}}`, linksGet.n("version")),
		fmt.Sprintf(`{"version":%d,"values":{"bundleMaxBytes":null}}`, linksGet.n("version")),
	} {
		if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(badBody), jsonHdr); r.Code != 400 {
			t.Fatalf("invalid bundle limit %s expected 400, got %d %s", badBody, r.Code, r.Body.String())
		}
	}
	patchBundleLimits := func(maxF, maxB int64) {
		t.Helper()
		ver := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
		if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
			`{"version":%d,"values":{"bundleMaxFiles":%d,"bundleMaxBytes":%d}}`, ver, maxF, maxB)), jsonHdr); r.Code != 200 {
			t.Fatalf("PATCH bundle limits (%d, %d) failed: %d %s", maxF, maxB, r.Code, r.Body.String())
		}
	}
	patchBundleLimits(1, 50*1000*1000*1000)
	overFilesRec := callDrive("GET", "/api/v1/files/"+dirID+"/download", cookieUser, nil, nil)
	overHeadRec := callDrive("HEAD", "/api/v1/files/"+dirID+"/download", cookieUser, nil, nil)
	overQueueRec := callDrive("GET", "/api/v1/files/"+dirID+"/download?queue=1", cookieUser, nil, nil)
	overPubFilesRec := callDrive("GET", "/api/v1/public/"+tok+"/download", "", nil, nil)
	if overFilesRec.Code != 413 || overHeadRec.Code != 413 || overQueueRec.Code != 413 || overPubFilesRec.Code != 413 {
		t.Fatalf("configured bundleMaxFiles=1 expected 413 across direct/HEAD/queue/public, got %d/%d/%d/%d", overFilesRec.Code, overHeadRec.Code, overQueueRec.Code, overPubFilesRec.Code)
	}
	overFilesJSON := decodeJSON(t, overFilesRec)
	if overFilesJSON.n("maxFiles") != 1 || overFilesJSON.n("fileCount") != 2 || !strings.Contains(overFilesJSON.s("message"), "最多 1 个文件") {
		t.Fatalf("413 response must include live configured maxFiles=1 and dynamic message: %v", overFilesJSON)
	}
	if dl := d.one("select downloads from links where id=$1", lid).n("downloads"); dl != 1 {
		t.Fatalf("413 rejected public bundle must not charge downloads (expected 1, got %d)", dl)
	}

	patchBundleLimits(100000, 1024)
	overBytesRec := callDrive("GET", "/api/v1/files/"+dirID+"/download", cookieUser, nil, nil)
	overPubBytesRec := callDrive("GET", "/api/v1/public/"+tok+"/download", "", nil, nil)
	if overBytesRec.Code != 413 || overPubBytesRec.Code != 413 {
		t.Fatalf("configured bundleMaxBytes=1024 expected 413 on auth/public, got %d / %d", overBytesRec.Code, overPubBytesRec.Code)
	}
	overBytesJSON := decodeJSON(t, overBytesRec)
	if overBytesJSON.n("maxBytes") != 1024 || !strings.Contains(overBytesJSON.s("message"), "1.02 KB") {
		t.Fatalf("413 response must include live configured maxBytes=1024 and dynamic message: %v", overBytesJSON)
	}
	if d.one("select id from history where section='links' order by id desc limit 1") == nil {
		t.Fatal("expected settings history record for A3 bundle limit change")
	}
	// Restore defaults -> HEAD immediately returns 200 again without restart.
	patchBundleLimits(100000, 50*1000*1000*1000)
	if okHead := callDrive("HEAD", "/api/v1/files/"+dirID+"/download", cookieUser, nil, nil); okHead.Code != 200 {
		t.Fatalf("HEAD after restoring default bundle limits expected 200, got %d", okHead.Code)
	}

	// 8. LNK-09 / LNK-09.3 FIFO queueing with live position display, zero DB tx/row-lock/slots held while queued,
	//    cancel-in-queue + position shift, predecessor abort -> auto-promotion, pre-output permission/quota re-check,
	//    exact single download charge, unclaimed ticket release, and zero slot leaks.
	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)

	setSpeed := func(bps int64) {
		v := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
		if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
			`{"version":%d,"values":{"defaultDays":7,"maxDays":20,"allowPermanent":false,"remindDays":1,"bytesPerSecond":%d,"monthlyBytes":0}}`,
			v, bps)), jsonHdr); r.Code != 200 {
			t.Fatalf("set bytesPerSecond=%d failed: %d %s", bps, r.Code, r.Body.String())
		}
	}
	waitBundleState := func(wantActive, wantQueue int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			bundleMu.Lock()
			ga, gq := bundleActive, len(bundleQueue)
			bundleMu.Unlock()
			if ga == wantActive && gq == wantQueue {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		bundleMu.Lock()
		ga, gq := bundleActive, len(bundleQueue)
		bundleMu.Unlock()
		t.Fatalf("timed out waiting for bundle state active=%d queue=%d (got active=%d queue=%d)", wantActive, wantQueue, ga, gq)
	}
	waitSSEEvent := func(ch <-chan testSSEFrame, want string, timeout time.Duration) M {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for {
			rem := time.Until(deadline)
			if rem <= 0 {
				t.Fatalf("timed out waiting for SSE event %q", want)
			}
			fr, ok := readSSEFrame(t, ch, rem)
			if !ok {
				t.Fatalf("SSE stream closed or timed out before event %q", want)
			}
			if fr.event == want {
				return M(decode([]byte(fr.data)).(map[string]any))
			}
			if fr.event == "error" && want != "error" {
				t.Fatalf("unexpected SSE error while waiting for %q: %s", want, fr.data)
			}
		}
	}
	httpGetSync := func(path, cookie string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, b
	}
	waitSlots := func(want int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if len(slots) == want {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for len(slots)=%d (got %d)", want, len(slots))
	}
	waitDownloads := func(linkID string, want int64) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if d.one("select downloads from links where id=$1", linkID).n("downloads") == want {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		got := d.one("select downloads from links where id=$1", linkID).n("downloads")
		t.Fatalf("timed out waiting for link %s downloads=%d (got %d)", linkID, want, got)
	}
	type streamRes struct {
		status int
		body   []byte
	}
	startSlowPublicHTTP := func(linkTok string) (context.CancelFunc, <-chan streamRes) {
		ctx, cancel := context.WithCancel(context.Background())
		out := make(chan streamRes, 1)
		go func() {
			defer close(out)
			req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/public/"+linkTok+"/download", nil)
			if err != nil {
				return
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			var buf bytes.Buffer
			_, _ = io.Copy(&buf, resp.Body)
			resp.Body.Close()
			out <- streamRes{status: resp.StatusCode, body: buf.Bytes()}
		}()
		return cancel, out
	}
	mkFolderLink := func(capCount int) (string, string) {
		body := fmt.Sprintf(`{"fileId":%q}`, dirID)
		if capCount > 0 {
			body = fmt.Sprintf(`{"fileId":%q,"maxDownloads":%d}`, dirID, capCount)
		}
		r := callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(body), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("create folder link failed: %d %s", r.Code, r.Body.String())
		}
		m := decodeJSON(t, r)
		return m.s("id"), m.s("token")
	}

	// 8a. Per-requester cap (1): same visitor 2nd request queues with reason="requester" without blocking other users,
	//     then auto-promotes on cancel and charges downloads exactly once (2 -> 3).
	setSpeed(8192)
	cancelSlow1, doneSlow1 := startSlowPublicHTTP(tok)
	waitBundleState(1, 0)
	waitDownloads(lid, 2)

	chSame, respSame, cancelSame := startSSEClient(t, srv.URL, "/api/v1/public/"+tok+"/download?queue=1", "", "")
	defer cancelSame()
	if respSame.StatusCode != 200 || !strings.HasPrefix(respSame.Header.Get("Content-Type"), "text/event-stream") || respSame.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("unexpected bundle queue SSE headers: %d ct=%q xab=%q", respSame.StatusCode, respSame.Header.Get("Content-Type"), respSame.Header.Get("X-Accel-Buffering"))
	}
	infoSame := waitSSEEvent(chSame, "info", 3*time.Second)
	if infoSame.n("fileCount") != 2 || infoSame.n("totalBytes") != int64(len(payload1)+len(payload2)) {
		t.Fatalf("unexpected bundle info event: %v", infoSame)
	}
	qSame := waitSSEEvent(chSame, "queue", 3*time.Second)
	if qSame.n("position") != 1 || qSame.n("activeGlobal") != 1 || qSame.n("maxGlobal") != 3 || qSame.s("reason") != "requester" {
		t.Fatalf("expected requester queue position 1 with activeGlobal=1, got %v", qSame)
	}
	if dl := d.one("select downloads from links where id=$1", lid).n("downloads"); dl != 2 {
		t.Fatalf("queued request must not charge downloads before actual output (expected 2, got %d)", dl)
	}
	// Different user bypasses requester-blocked waiter cleanly (no head-of-line blocking).
	if st, b := httpGetSync("/api/v1/files/"+dirID+"/download", cookieUser); st != 200 {
		t.Fatalf("distinct user bundle while another requester is queued expected 200, got %d", st)
	} else {
		assertValidFolderZIP(b, "distinct user no-HOL bundle")
	}
	// Abort 1st slow stream -> incomplete ZIP (no fake Central Directory) + auto-promote 2nd same-visitor request.
	cancelSlow1()
	resSlow1 := <-doneSlow1
	if _, err := zip.NewReader(bytes.NewReader(resSlow1.body), int64(len(resSlow1.body))); err == nil {
		t.Fatal("aborted ZIP stream must not emit a valid Central Directory")
	}
	readySame := waitSSEEvent(chSame, "ready", 3*time.Second)
	ticketSame := readySame.s("ticket")
	if ticketSame == "" {
		t.Fatalf("expected non-empty bundle ticket on promotion: %v", readySame)
	}
	setSpeed(0)
	stSame, zipSame := httpGetSync("/api/v1/public/"+tok+"/download?bundleTicket="+url.QueryEscape(ticketSame), "")
	if stSame != 200 {
		t.Fatalf("promoted same-visitor bundle ticket claim expected 200, got %d %s", stSame, string(zipSame))
	}
	assertValidFolderZIP(zipSame, "promoted same-visitor bundle")
	_ = waitSSEEvent(chSame, "started", 3*time.Second)
	if dl := d.one("select downloads from links where id=$1", lid).n("downloads"); dl != 3 {
		t.Fatalf("promoted public bundle expected exact single charge (downloads=3), got %d", dl)
	}
	waitBundleState(0, 0)

	// 8b. Global cap (3) saturation -> 4th/5th/6th queue with live positions (LNK-09.3), zero DB tx/slots held while queued,
	//     cancel in queue shifts positions & charges 0, predecessor abort auto-promotes 4th, ticket theft rejected (409),
	//     and pre-output re-check rejects revoked 6th (event: error 410) without leaking slot.
	setSpeed(8192)
	_, tokA := mkFolderLink(0)
	_, tokB := mkFolderLink(0)
	_, tokC := mkFolderLink(0)
	idD, tokD := mkFolderLink(1)
	idE, tokE := mkFolderLink(1)

	cA, dA := startSlowPublicHTTP(tokA)
	cB, dB := startSlowPublicHTTP(tokB)
	cC, dC := startSlowPublicHTTP(tokC)
	defer func() {
		cA()
		cB()
		cC()
		<-dA
		<-dB
		<-dC
	}()
	waitBundleState(3, 0)

	// 4th compliant request enters global queue at position 1.
	ch4, resp4, cancel4 := startSSEClient(t, srv.URL, "/api/v1/files/"+dirID+"/download?queue=1", cookieUser, "")
	defer cancel4()
	if resp4.StatusCode != 200 {
		t.Fatalf("4th compliant request expected 200 SSE queue, got %d", resp4.StatusCode)
	}
	_ = waitSSEEvent(ch4, "info", 3*time.Second)
	q4 := waitSSEEvent(ch4, "queue", 3*time.Second)
	if q4.n("position") != 1 || q4.n("queueLength") != 1 || q4.n("activeGlobal") != 3 || q4.s("reason") != "global" {
		t.Fatalf("4th global request expected position 1/1 global, got %v", q4)
	}

	// 5th (lD) & 6th (lE) enter global queue at positions 2 & 3.
	chD, respD, cancelD := startSSEClient(t, srv.URL, "/api/v1/public/"+tokD+"/download?queue=1", "", "")
	defer cancelD()
	if respD.StatusCode != 200 {
		t.Fatalf("5th queued request expected 200 SSE, got %d", respD.StatusCode)
	}
	_ = waitSSEEvent(chD, "info", 3*time.Second)
	qD := waitSSEEvent(chD, "queue", 3*time.Second)
	if qD.n("position") != 2 || qD.n("queueLength") != 2 {
		t.Fatalf("5th global request expected position 2/2, got %v", qD)
	}
	chE, respE, cancelE := startSSEClient(t, srv.URL, "/api/v1/public/"+tokE+"/download?queue=1", "", "")
	defer cancelE()
	if respE.StatusCode != 200 {
		t.Fatalf("6th queued request expected 200 SSE, got %d", respE.StatusCode)
	}
	_ = waitSSEEvent(chE, "info", 3*time.Second)
	qE := waitSSEEvent(chE, "queue", 3*time.Second)
	if qE.n("position") != 3 || qE.n("queueLength") != 3 {
		t.Fatalf("6th global request expected position 3/3, got %v", qE)
	}

	// Verify queued waiters hold ZERO global HTTP slots and ZERO DB row locks on links.
	waitSlots(3)
	if patchQueued := callDrive("PATCH", "/api/v1/links/"+idD, cookieUser, strings.NewReader(`{"note":"unlocked-while-queued"}`), jsonHdr); patchQueued.Code != 200 {
		t.Fatalf("PATCH queued link row expected immediate 200 (no DB row lock held), got %d %s", patchQueued.Code, patchQueued.Body.String())
	}
	if dlD := d.one("select downloads from links where id=$1", idD).n("downloads"); dlD != 0 {
		t.Fatalf("queued link lD must not be charged before output, got %d", dlD)
	}

	// Cancel 5th (lD) while queued -> zero downloads charge, 6th (lE) shifts from position 3 -> 2.
	cancelD()
	waitBundleState(3, 2)
	if dlD := d.one("select downloads from links where id=$1", idD).n("downloads"); dlD != 0 {
		t.Fatalf("cancelled queued link lD must have 0 downloads charged, got %d", dlD)
	}
	qEShift := waitSSEEvent(chE, "queue", 3*time.Second)
	if qEShift.n("position") != 2 || qEShift.n("queueLength") != 2 {
		t.Fatalf("6th waiter expected shifted position 2/2 after 5th cancelled, got %v", qEShift)
	}

	// Revoke 6th link (lE) while queued; abort 1st active stream (lA) -> 4th auto-promotes.
	if revE := callDrive("DELETE", "/api/v1/links/"+idE, cookieUser, nil, nil); revE.Code != 204 {
		t.Fatalf("revoke queued link lE failed: %d", revE.Code)
	}
	cA()
	resA := <-dA
	if _, err := zip.NewReader(bytes.NewReader(resA.body), int64(len(resA.body))); err == nil {
		t.Fatal("aborted lA stream must not emit valid Central Directory")
	}
	ready4 := waitSSEEvent(ch4, "ready", 3*time.Second)
	ticket4 := ready4.s("ticket")
	if ticket4 == "" {
		t.Fatalf("4th waiter expected bundleTicket on promotion, got %v", ready4)
	}
	// Mismatched caller cannot steal 4th's ticket (409 without consuming valid ticket).
	if stBad, _ := httpGetSync("/api/v1/files/"+dirID+"/download?bundleTicket="+url.QueryEscape(ticket4), cookieAdmin); stBad != 409 {
		t.Fatalf("mismatched caller claiming another user's bundleTicket expected 409, got %d", stBad)
	}
	// 4th claims its ticket -> 200 valid ZIP -> 4th finishes & releases slot -> revoked lE promotes & fails pre-output re-check (410).
	st4, zip4 := httpGetSync("/api/v1/files/"+dirID+"/download?bundleTicket="+url.QueryEscape(ticket4), cookieUser)
	if st4 != 200 {
		t.Fatalf("4th promoted user bundle claim expected 200, got %d %s", st4, string(zip4))
	}
	assertValidFolderZIP(zip4, "4th promoted global bundle")
	_ = waitSSEEvent(ch4, "started", 3*time.Second)
	errE := waitSSEEvent(chE, "error", 3*time.Second)
	if errE.n("status") != 410 || errE.s("code") != "gone" {
		t.Fatalf("revoked queued link lE expected pre-output error 410 gone, got %v", errE)
	}
	if dlE := d.one("select downloads from links where id=$1", idE).n("downloads"); dlE != 0 {
		t.Fatalf("revoked queued link lE must not charge downloads, got %d", dlE)
	}
	waitBundleState(2, 0)

	// 8c. Direct non-SSE GET queueing (no ?queue=1), Phase-2 quota re-check on promotion, and unclaimed SSE ticket release.
	_, tokF := mkFolderLink(0)
	idG, tokG := mkFolderLink(1)
	_, tokH := mkFolderLink(1)
	_, tokI := mkFolderLink(0)

	cF, dF := startSlowPublicHTTP(tokF)
	defer func() {
		cF()
		<-dF
	}()
	waitBundleState(3, 0)

	// Queue two direct non-SSE GET downloads (lG & lH) and one SSE waiter (lI).
	cG, dG := startSlowPublicHTTP(tokG)
	defer cG()
	waitBundleState(3, 1)
	cH, dH := startSlowPublicHTTP(tokH)
	defer cH()
	waitBundleState(3, 2)
	waitSlots(3)
	if dlG := d.one("select downloads from links where id=$1", idG).n("downloads"); dlG != 0 {
		t.Fatalf("direct queued GET lG must not charge downloads while waiting, got %d", dlG)
	}
	// Exhaust lH's maxDownloads=1 via public page view while lH is waiting in queue.
	if vH := callDrive("GET", "/api/v1/public/"+tokH, "", nil, nil); vH.Code != 200 {
		t.Fatalf("view lH to exhaust cap while queued failed: %d %s", vH.Code, vH.Body.String())
	}
	chI, respI, cancelI := startSSEClient(t, srv.URL, "/api/v1/public/"+tokI+"/download?queue=1", "", "")
	defer cancelI()
	if respI.StatusCode != 200 {
		t.Fatalf("lI SSE waiter expected 200, got %d", respI.StatusCode)
	}
	_ = waitSSEEvent(chI, "info", 3*time.Second)
	qI := waitSSEEvent(chI, "queue", 3*time.Second)
	if qI.n("position") != 3 || qI.n("queueLength") != 3 {
		t.Fatalf("lI expected position 3/3 behind direct queued GETs, got %v", qI)
	}

	// Speed=0 for newly promoted streams; cancel lB -> lG succeeds (downloads=1) -> lH fails Phase-2 re-check (410) -> lI receives ready ticket.
	setSpeed(0)
	cB()
	<-dB
	resG := <-dG
	if resG.status != 200 {
		t.Fatalf("direct queued GET lG expected 200 after auto-promotion, got %d %s", resG.status, string(resG.body))
	}
	assertValidFolderZIP(resG.body, "direct queued promoted lG")
	if dlG := d.one("select downloads from links where id=$1", idG).n("downloads"); dlG != 1 {
		t.Fatalf("direct queued GET lG expected exact single charge downloads=1, got %d", dlG)
	}
	resH := <-dH
	if resH.status != 410 {
		t.Fatalf("direct queued GET lH with exhausted cap expected 410 on Phase-2 re-check, got %d %s", resH.status, string(resH.body))
	}
	readyI := waitSSEEvent(chI, "ready", 3*time.Second)
	ticketI := readyI.s("ticket")
	if ticketI == "" {
		t.Fatalf("lI expected ticket on promotion, got %v", readyI)
	}
	// Cancel lI SSE BEFORE claiming ticketI -> unclaimed slot must be released immediately & ticket invalidated.
	cancelI()
	waitBundleState(2, 0)
	if stRev, _ := httpGetSync("/api/v1/public/"+tokI+"/download?bundleTicket="+url.QueryEscape(ticketI), ""); stRev != 409 {
		t.Fatalf("cancelled unclaimed bundleTicket expected 409, got %d", stRev)
	}

	// 8d. Mid-queue A3 limit tightening: queued SSE & direct GET requests re-check live A3 limits on promotion,
	//     reject with 413 carrying the new limit, charge 0 downloads, and immediately release slots.
	setSpeed(8192)
	_, tokJ := mkFolderLink(0)
	idK, tokK := mkFolderLink(1)
	idL, tokL := mkFolderLink(1)
	cJ, dJ := startSlowPublicHTTP(tokJ)
	defer func() {
		cJ()
		<-dJ
	}()
	waitBundleState(3, 0)

	chK, respK, cancelK := startSSEClient(t, srv.URL, "/api/v1/public/"+tokK+"/download?queue=1", "", "")
	defer cancelK()
	if respK.StatusCode != 200 {
		t.Fatalf("lK SSE waiter expected 200, got %d", respK.StatusCode)
	}
	infoK := waitSSEEvent(chK, "info", 3*time.Second)
	if infoK.n("maxFiles") != 100000 || infoK.n("maxBytes") != 50*1000*1000*1000 {
		t.Fatalf("SSE info event expected live default limits 100000/50GB, got %v", infoK)
	}
	_ = waitSSEEvent(chK, "queue", 3*time.Second)

	cL, dL := startSlowPublicHTTP(tokL)
	defer cL()
	waitBundleState(3, 2)

	// Tighten bundleMaxBytes in A3 below folder size while both lK and lL are waiting in queue.
	patchBundleLimits(100000, 1024)
	cJ()
	<-dJ

	errK := waitSSEEvent(chK, "error", 3*time.Second)
	if errK.n("status") != 413 || errK.s("code") != "too_large" || errK.n("maxBytes") != 1024 {
		t.Fatalf("queued SSE waiter lK after mid-queue A3 tightening expected 413 too_large maxBytes=1024, got %v", errK)
	}
	resL := <-dL
	if resL.status != 413 || !strings.Contains(string(resL.body), `"maxBytes":1024`) {
		t.Fatalf("queued direct GET lL after mid-queue A3 tightening expected 413 maxBytes=1024, got %d %s", resL.status, string(resL.body))
	}
	if d.one("select downloads from links where id=$1", idK).n("downloads") != 0 || d.one("select downloads from links where id=$1", idL).n("downloads") != 0 {
		t.Fatal("mid-queue A3 413 rejection must not charge downloads on lK or lL")
	}
	waitBundleState(2, 0)
	patchBundleLimits(100000, 50*1000*1000*1000)

	// Cancel remaining active streams and verify zero leaks across active, keys, queue, and tickets.
	cC()
	cF()
	<-dC
	<-dF
	waitBundleState(0, 0)
	bundleMu.Lock()
	leakedActive := bundleActive
	leakedKeys := len(bundleByKey)
	leakedQueue := len(bundleQueue)
	leakedTickets := len(bundleTickets)
	bundleMu.Unlock()
	if leakedActive != 0 || leakedKeys != 0 || leakedQueue != 0 || leakedTickets != 0 {
		t.Fatalf("bundle coordinator leaked state: active=%d keys=%d queue=%d tickets=%d", leakedActive, leakedKeys, leakedQueue, leakedTickets)
	}
}

func TestAdminAuthForceUserTotpPolicy(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	synthPass := "SynthA4TotpPass#2026!"

	cookieSuper := seedUserSession(d, "a4-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "a4-admin", "admin", 64<<20)
	cookieExist := seedUserSession(d, "a4-user-exist", "user", 64<<20)
	cookieTotpU := seedUserSession(d, "a4-user-totp", "user", 64<<20)
	_ = seedUserSession(d, "a4-user-fresh", "user", 64<<20)
	d.rows("delete from sessions where uid='a4-user-fresh'")
	for _, uid := range []string{"a4-super", "a4-admin", "a4-user-exist", "a4-user-totp", "a4-user-fresh"} {
		d.rows("update users set password=$2 where id=$1", uid, passwordOp(synthPass, ""))
	}

	extractDriveCookie := func(rec *httptest.ResponseRecorder) string {
		for _, ck := range rec.Result().Cookies() {
			if ck.Name == "drive" && ck.Value != "" {
				return ck.Value
			}
		}
		return ""
	}
	enrollTotp := func(cookie string) (M, *httptest.ResponseRecorder) {
		stRec := callDrive("POST", "/api/v1/totp/start", cookie, strings.NewReader(`{}`), jsonHdr)
		if stRec.Code != 200 {
			t.Fatalf("/totp/start expected 200, got %d %s", stRec.Code, stRec.Body.String())
		}
		sec := decodeJSON(t, stRec).s("secret")
		code := syntheticTOTPCode(t, sec, time.Now().Unix()/30)
		cfRec := callDrive("POST", "/api/v1/totp/confirm", cookie, strings.NewReader(fmt.Sprintf(`{"code":%q}`, code)), jsonHdr)
		if cfRec.Code != 200 {
			t.Fatalf("/totp/confirm expected 200, got %d %s", cfRec.Code, cfRec.Body.String())
		}
		return decodeJSON(t, cfRec), cfRec
	}

	// Pre-enroll TOTP for a4-user-totp before policy is turned on.
	enrollTotp(cookieTotpU)

	// 1. Legacy compatibility (missing requireUserTotp defaults to false), role boundary, and validation (D67 forbids admin-forced keys).
	d.rows("update settings set vals=vals-'requireUserTotp' where section='auth'")
	authGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/auth", cookieSuper, nil, nil))
	authVals := M(authGet["values"].(map[string]any))
	if authVals.b("requireUserTotp") || !authVals.has("requireUserTotp") {
		t.Fatalf("legacy auth settings expected requireUserTotp=false default, got %v", authVals)
	}
	authVer := authGet.n("version")
	if rec := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieAdmin, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"requireUserTotp":true}}`, authVer)), jsonHdr); rec.Code != 403 {
		t.Fatalf("regular admin PATCH /admin/settings/auth expected 403, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"requireUserTotp":"yes"}}`, authVer)), jsonHdr); rec.Code != 400 {
		t.Fatalf("non-bool requireUserTotp expected 400, got %d %s", rec.Code, rec.Body.String())
	}
	for _, forbiddenKey := range []string{"requireAdminTotp", "forceAdminTotp", "requireAllTotp"} {
		body := fmt.Sprintf(`{"version":%d,"values":{%q:true}}`, authVer, forbiddenKey)
		if rec := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, strings.NewReader(body), jsonHdr); rec.Code != 400 {
			t.Fatalf("forbidden admin-forcing key %s expected 400 (D67), got %d %s", forbiddenKey, rec.Code, rec.Body.String())
		}
	}

	// 2. Superadmin enables requireUserTotp=true (immediate save + history + audit).
	enRec := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"requireUserTotp":true}}`, authVer)), jsonHdr)
	if enRec.Code != 200 {
		t.Fatalf("enable requireUserTotp expected 200, got %d %s", enRec.Code, enRec.Body.String())
	}
	enData := decodeJSON(t, enRec)
	authVer = enData.n("version")
	if !M(enData["values"].(map[string]any)).b("requireUserTotp") {
		t.Fatalf("expected requireUserTotp=true after PATCH, got %v", enData)
	}
	histList := decodeJSON(t, callDrive("GET", "/api/v1/admin/history?section=auth&limit=5", cookieSuper, nil, nil))
	histItems, _ := histList["items"].([]any)
	if len(histItems) == 0 {
		t.Fatalf("expected auth settings history entry after enabling requireUserTotp")
	}
	if d.one("select id from audit where actor='a4-super' and action='settings-update' and target='auth' and summary->'changedKeys' ? 'requireUserTotp'") == nil {
		t.Fatalf("expected settings-update audit entry for auth with requireUserTotp in changedKeys")
	}

	// Existing standard-user session is NOT forcibly cut off (ADR 0013 TQ-04 remains pending), while /me reports totpRequired=true, totpSetupRequired=false.
	meExist := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieExist, nil, nil))
	if meExist.b("totp") || !meExist.b("totpRequired") || meExist.b("totpSetupRequired") {
		t.Fatalf("existing user session expected totp=false totpRequired=true totpSetupRequired=false, got %v", meExist)
	}
	if rec := callDrive("GET", "/api/v1/files", cookieExist, nil, nil); rec.Code != 200 {
		t.Fatalf("existing user session must not be cut off (TQ-04 pending), expected 200, got %d %s", rec.Code, rec.Body.String())
	}

	// Enabled standard user cannot self-disable TOTP while requireUserTotp is true (AUTH-05), but rotate stays available.
	meTotpU := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieTotpU, nil, nil))
	if !meTotpU.b("totp") || !meTotpU.b("totpRequired") || meTotpU.b("totpSetupRequired") {
		t.Fatalf("enabled user /me expected totp=true totpRequired=true totpSetupRequired=false, got %v", meTotpU)
	}
	if rec := callDrive("DELETE", "/api/v1/totp", cookieTotpU, nil, nil); rec.Code != 403 || decodeJSON(t, rec).s("code") != "totp_required" {
		t.Fatalf("standard user DELETE /totp while enforced expected 403 totp_required, got %d %s", rec.Code, rec.Body.String())
	}
	if rotStart := callDrive("POST", "/api/v1/totp/rotate/start", cookieTotpU, strings.NewReader(`{}`), jsonHdr); rotStart.Code != 200 {
		t.Fatalf("standard user /totp/rotate/start while enforced expected 200, got %d %s", rotStart.Code, rotStart.Body.String())
	}
	_ = callDrive("DELETE", "/api/v1/totp/rotate", cookieTotpU, nil, nil)

	// 3. D67 admin & superadmin exemption: neither is forced on login, and both can freely disable TOTP.
	for _, roleUser := range []string{"a4-admin", "a4-super"} {
		loginRec := callDrive("POST", "/api/v1/login", "", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, roleUser, synthPass)), jsonHdr)
		if loginRec.Code != 200 {
			t.Fatalf("%s login expected 200, got %d %s", roleUser, loginRec.Code, loginRec.Body.String())
		}
		loginData := decodeJSON(t, loginRec)
		if loginData.b("totpRequired") || loginData.b("totpSetupRequired") {
			t.Fatalf("D67 violation: %s must never be constrained by requireUserTotp, got %v", roleUser, loginData)
		}
		ck := extractDriveCookie(loginRec)
		if ck == "" {
			t.Fatalf("%s login missing drive cookie", roleUser)
		}
		if dash := callDrive("GET", "/api/v1/admin/dashboard", ck, nil, nil); dash.Code != 200 {
			t.Fatalf("%s dashboard expected 200 without 2FA, got %d %s", roleUser, dash.Code, dash.Body.String())
		}
		if roleUser == "a4-admin" {
			enrollTotp(ck)
			if delRec := callDrive("DELETE", "/api/v1/totp", ck, nil, nil); delRec.Code != 204 {
				t.Fatalf("D67 violation: admin must be able to disable TOTP while requireUserTotp=true, got %d %s", delRec.Code, delRec.Body.String())
			}
		}
	}

	// 4. ADM-04.3: Non-TOTP standard user logging in after enabling enters a restricted setup session.
	freshLogin := callDrive("POST", "/api/v1/login", "", strings.NewReader(fmt.Sprintf(`{"username":"a4-user-fresh","password":%q}`, synthPass)), jsonHdr)
	if freshLogin.Code != 200 {
		t.Fatalf("fresh user login expected 200, got %d %s", freshLogin.Code, freshLogin.Body.String())
	}
	freshLoginData := decodeJSON(t, freshLogin)
	if freshLoginData.b("totp") || !freshLoginData.b("totpRequired") || !freshLoginData.b("totpSetupRequired") {
		t.Fatalf("fresh non-TOTP user login expected totp=false totpRequired=true totpSetupRequired=true, got %v", freshLoginData)
	}
	cookieRestricted := extractDriveCookie(freshLogin)
	if cookieRestricted == "" {
		t.Fatalf("fresh user login missing restricted cookie")
	}
	for _, blocked := range []struct {
		method string
		path   string
		body   string
	}{
		{"GET", "/api/v1/files", ""},
		{"GET", "/api/v1/sessions", ""},
		{"GET", "/api/v1/uploads", ""},
		{"GET", "/api/v1/identities", ""},
		{"GET", "/api/v1/notifications", ""},
		{"GET", "/api/v1/notifications/stream", ""},
		{"POST", "/api/v1/email/verify", `{"email":"synth@example.invalid","code":"000000"}`},
		{"PATCH", "/api/v1/me", `{"displayName":"BlockedRename"}`},
	} {
		var rdr io.Reader
		var hdr map[string]string
		if blocked.body != "" {
			rdr = strings.NewReader(blocked.body)
			hdr = jsonHdr
		}
		rec := callDrive(blocked.method, blocked.path, cookieRestricted, rdr, hdr)
		if rec.Code != 403 || decodeJSON(t, rec).s("code") != "totp_setup_required" {
			t.Fatalf("restricted session %s %s expected 403 totp_setup_required, got %d %s", blocked.method, blocked.path, rec.Code, rec.Body.String())
		}
	}
	// Allowed setup endpoints: GET /me and PATCH /me preferences-only.
	meRestr := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieRestricted, nil, nil))
	if !meRestr.b("totpRequired") || !meRestr.b("totpSetupRequired") {
		t.Fatalf("restricted /me expected totpRequired=true totpSetupRequired=true, got %v", meRestr)
	}
	if rec := callDrive("PATCH", "/api/v1/me", cookieRestricted, strings.NewReader(`{"preferences":{"theme":"dark"}}`), jsonHdr); rec.Code != 200 {
		t.Fatalf("restricted PATCH /me preferences expected 200, got %d %s", rec.Code, rec.Body.String())
	}

	// Completing TOTP enrollment rotates the session cookie, clears totpSetupRequired, and unlocks normal access.
	cfData, cfRec := enrollTotp(cookieRestricted)
	if !cfData.b("totp") || cfData.b("totpSetupRequired") || cfData["remaining"] != float64(10) {
		t.Fatalf("restricted /totp/confirm expected totp=true totpSetupRequired=false remaining=10, got %v", cfData)
	}
	cookieUpgraded := extractDriveCookie(cfRec)
	if cookieUpgraded == "" || cookieUpgraded == cookieRestricted {
		t.Fatalf("expected rotated session cookie after restricted TOTP enrollment")
	}
	if oldMe := callDrive("GET", "/api/v1/me", cookieRestricted, nil, nil); oldMe.Code != 401 {
		t.Fatalf("old restricted cookie must be revoked after upgrade, expected 401, got %d", oldMe.Code)
	}
	newMe := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieUpgraded, nil, nil))
	if !newMe.b("totp") || !newMe.b("totpRequired") || newMe.b("totpSetupRequired") {
		t.Fatalf("upgraded /me expected totp=true totpRequired=true totpSetupRequired=false, got %v", newMe)
	}
	if rec := callDrive("GET", "/api/v1/files", cookieUpgraded, nil, nil); rec.Code != 200 {
		t.Fatalf("upgraded session GET /files expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := callDrive("DELETE", "/api/v1/totp", cookieUpgraded, nil, nil); rec.Code != 403 || decodeJSON(t, rec).s("code") != "totp_required" {
		t.Fatalf("upgraded user DELETE /totp while still enforced expected 403 totp_required, got %d %s", rec.Code, rec.Body.String())
	}

	// 5. Turning OFF requireUserTotp notifies superadmins (ADM-04.2), never disables users' existing TOTP (AUTH-12.4),
	//    immediately lifts pending restricted sessions, and re-allows voluntary DELETE /totp.
	existLogin2 := callDrive("POST", "/api/v1/login", "", strings.NewReader(fmt.Sprintf(`{"username":"a4-user-exist","password":%q}`, synthPass)), jsonHdr)
	if existLogin2.Code != 200 || !decodeJSON(t, existLogin2).b("totpSetupRequired") {
		t.Fatalf("a4-user-exist re-login expected 200 totpSetupRequired=true, got %d %s", existLogin2.Code, existLogin2.Body.String())
	}
	cookieExistRestr := extractDriveCookie(existLogin2)
	if rec := callDrive("GET", "/api/v1/files", cookieExistRestr, nil, nil); rec.Code != 403 || decodeJSON(t, rec).s("code") != "totp_setup_required" {
		t.Fatalf("a4-user-exist restricted session expected 403 totp_setup_required, got %d", rec.Code)
	}

	disRec := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"requireUserTotp":false}}`, authVer)), jsonHdr)
	if disRec.Code != 200 {
		t.Fatalf("disable requireUserTotp expected 200, got %d %s", disRec.Code, disRec.Body.String())
	}
	if d.one("select id from notifications where uid='a4-super' and message like '%普通用户强制开启二次验证%'") == nil {
		t.Fatalf("disabling requireUserTotp expected superadmin security notification (ADM-04.2)")
	}
	// Existing TOTP & recovery codes remain untouched.
	meFreshAfterOff := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieUpgraded, nil, nil))
	if !meFreshAfterOff.b("totp") || meFreshAfterOff.b("totpRequired") || meFreshAfterOff["recoveryCodesRemaining"] != float64(10) {
		t.Fatalf("AUTH-12.4 violation: disabling policy must keep existing user TOTP & 10 recovery codes, got %v", meFreshAfterOff)
	}
	// Pending restricted session is unblocked immediately.
	if rec := callDrive("GET", "/api/v1/files", cookieExistRestr, nil, nil); rec.Code != 200 {
		t.Fatalf("pending restricted session expected immediate unblock after policy off, got %d %s", rec.Code, rec.Body.String())
	}
	// Voluntary DELETE /totp is now allowed again.
	if rec := callDrive("DELETE", "/api/v1/totp", cookieUpgraded, nil, nil); rec.Code != 204 {
		t.Fatalf("voluntary DELETE /totp after policy off expected 204, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestOAuthFirstLoginAutoRegisterAndWelcome(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	synthPass := "SynthOAuthRegPass#2026!"

	// Synthetic loopback OAuth2 provider (127.0.0.1 only; zero external network or real accounts).
	mockUsers := map[string]M{
		"code-blocked":   {"sub": "sub-blocked", "name": "Blocked User", "email": "existing-local@example.invalid", "picture": "https://example.invalid/avatar.png"},
		"code-bound-u":   {"sub": "sub-bound-u", "name": "Bound User"},
		"code-bound-adm": {"sub": "sub-bound-adm", "name": "Bound Admin"},
		"code-inv":       {"sub": "sub-inv-1", "name": "Alice Synth", "email": "existing-local@example.invalid", "picture": "https://example.invalid/avatar.png"},
		"code-dup":       {"sub": "sub-dup-1", "name": "Dup Synth"},
		"code-pend":      {"sub": "sub-pend-1", "name": "Pending Synth"},
		"code-2fa":       {"sub": "sub-2fa-1", "name": "TwoFA Synth"},
		"code-cancel":    {"sub": "sub-cancel-1", "name": "Cancel Synth"},
	}
	mockIDP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			code := r.FormValue("code")
			if _, ok := mockUsers[code]; !ok {
				w.WriteHeader(400)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, fmt.Sprintf(`{"access_token":"tok-%s","token_type":"Bearer"}`, code))
		case "/userinfo":
			auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer tok-")
			info, ok := mockUsers[auth]
			if !ok {
				w.WriteHeader(401)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, jsonStr(info))
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockIDP.Close()

	t.Setenv("DRIVE_OIDC", "")
	t.Setenv("DRIVE_OAUTH_BASE", mockIDP.URL)
	t.Setenv("DRIVE_OAUTH_CLIENT", "synth-oauth-client")
	t.Setenv("DRIVE_OAUTH_SECRET", "synth-oauth-secret")
	t.Setenv("DRIVE_OAUTH_SUB", "sub")

	cookieSuper := seedUserSession(d, "oa-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "oa-admin", "admin", 64<<20)
	cookieLocal := seedUserSession(d, "oa-existing-local", "user", 64<<20)
	cookieBoundU := seedUserSession(d, "oa-bound-user", "user", 64<<20)
	cookiePromoted := seedUserSession(d, "oa-promoted-adm", "user", 64<<20)
	d.rows("update users set email='existing-local@example.invalid',verified=true where id='oa-existing-local'")
	for _, uid := range []string{"oa-super", "oa-admin", "oa-existing-local", "oa-bound-user", "oa-promoted-adm"} {
		d.rows("update users set password=$2 where id=$1", uid, passwordOp(synthPass, ""))
	}
	_ = cookieLocal

	cookieVal := func(rec *httptest.ResponseRecorder, name string) string {
		for _, ck := range rec.Result().Cookies() {
			if ck.Name == name && ck.Value != "" {
				return ck.Value
			}
		}
		return ""
	}
	patchAuth := func(vals M) M {
		g := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/auth", cookieSuper, nil, nil))
		rec := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, strings.NewReader(jsonStr(M{"version": g.n("version"), "values": vals})), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("PATCH /admin/settings/auth %v expected 200, got %d %s", vals, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	runOAuth := func(code, bindCookie, invite, accept string) (*httptest.ResponseRecorder, string) {
		body := M{"bind": bindCookie != ""}
		if invite != "" {
			body["invite"] = invite
		}
		stRec := callDrive("POST", "/api/v1/auth/oauth2/start", bindCookie, strings.NewReader(jsonStr(body)), jsonHdr)
		if stRec.Code != 200 {
			t.Fatalf("/auth/oauth2/start expected 200, got %d %s", stRec.Code, stRec.Body.String())
		}
		authURL, err := url.Parse(decodeJSON(t, stRec).s("url"))
		if err != nil {
			t.Fatalf("invalid oauth start url: %v", err)
		}
		state := authURL.Query().Get("state")
		oauthCk := cookieVal(stRec, "oauth")
		if state == "" || oauthCk == "" {
			t.Fatalf("missing state or oauth cookie from /start")
		}
		hdr := map[string]string{"Cookie": "oauth=" + oauthCk}
		if accept != "" {
			hdr["Accept"] = accept
		}
		cbRec := callDrive("GET", "/api/v1/auth/oauth2/callback?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(code), bindCookie, nil, hdr)
		return cbRec, cookieVal(cbRec, "oauth_reg")
	}
	seedRegCaptcha := func(tag string) (string, string) {
		nonce := "oa-reg-nonce-" + tag
		ans := "WXYZ"
		d.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'image','register',$2,now()+interval '2 minutes')", digest(nonce), digest(nonce+ans))
		return nonce, ans
	}
	postComplete := func(regCk string, payload M, captchaTag string) *httptest.ResponseRecorder {
		p := M{}
		for k, v := range payload {
			p[k] = v
		}
		if captchaTag != "" {
			n, a := seedRegCaptcha(captchaTag)
			p["nonce"] = n
			p["answer"] = a
		}
		hdr := map[string]string{"Content-Type": "application/json", "Cookie": "oauth_reg=" + regCk}
		return callDrive("POST", "/api/v1/auth/complete", "", strings.NewReader(jsonStr(p)), hdr)
	}

	// 1. Legacy default, permission boundary, validation, and invite-only protection (D18/D29/IDP-06).
	d.rows("update settings set vals=vals-'oauthAutoRegister' where section='auth'")
	authGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/auth", cookieSuper, nil, nil))
	authVals := M(authGet["values"].(map[string]any))
	if authVals.b("oauthAutoRegister") || !authVals.has("oauthAutoRegister") {
		t.Fatalf("legacy auth settings expected oauthAutoRegister=false default, got %v", authVals)
	}
	authVer := authGet.n("version")
	if rec := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieAdmin, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"oauthAutoRegister":true}}`, authVer)), jsonHdr); rec.Code != 403 {
		t.Fatalf("regular admin PATCH oauthAutoRegister expected 403, got %d", rec.Code)
	}
	if rec := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"oauthAutoRegister":"yes"}}`, authVer)), jsonHdr); rec.Code != 400 {
		t.Fatalf("non-bool oauthAutoRegister expected 400, got %d", rec.Code)
	}
	for _, badKey := range []string{"allowAdminOAuth", "oauthAutoMerge"} {
		if rec := callDrive("PATCH", "/api/v1/admin/settings/auth", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{%q:true}}`, authVer, badKey)), jsonHdr); rec.Code != 400 {
			t.Fatalf("forbidden key %s expected 400, got %d", badKey, rec.Code)
		}
	}

	// Enable providers globally and turn on oauthAutoRegister while registration=false.
	provGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/providers", cookieSuper, nil, nil))
	if rec := callDrive("PATCH", "/api/v1/admin/settings/providers", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"enabled":true}}`, provGet.n("version"))), jsonHdr); rec.Code != 200 {
		t.Fatalf("enable providers expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	patchAuth(M{"registration": false, "oauthAutoRegister": true})
	if d.one("select id from notifications where uid='oa-super' and message like '%第三方首次登录自动建号%'") == nil {
		t.Fatal("enabling oauthAutoRegister expected superadmin security notification (ADM-04.2)")
	}
	if site := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil)); site.b("oauthAutoRegister") {
		t.Fatalf("GET /site must report oauthAutoRegister=false when registration=false, got %v", site["oauthAutoRegister"])
	}
	if cb, _ := runOAuth("code-blocked", "", "", ""); cb.Code != 403 || decodeJSON(t, cb).s("code") != "unbound" {
		t.Fatalf("unbound login with registration=false must stay 403 unbound, got %d %s", cb.Code, cb.Body.String())
	}

	// 2. Existing bound standard user (with TOTP) & bound promoted admin preserve exact behavior.
	if bRec, _ := runOAuth("code-bound-u", cookieBoundU, "", ""); bRec.Code != 200 || decodeJSON(t, bRec).s("provider") != "oauth2" {
		t.Fatalf("bind oa-bound-user expected 200, got %d %s", bRec.Code, bRec.Body.String())
	}
	// Enable TOTP on oa-bound-user -> OAuth login must return 202 challengeId.
	stT := decodeJSON(t, callDrive("POST", "/api/v1/totp/start", cookieBoundU, strings.NewReader(`{}`), jsonHdr))
	if cfT := callDrive("POST", "/api/v1/totp/confirm", cookieBoundU, strings.NewReader(fmt.Sprintf(`{"code":%q}`, syntheticTOTPCode(t, stT.s("secret"), time.Now().Unix()/30))), jsonHdr); cfT.Code != 200 {
		t.Fatalf("confirm TOTP on oa-bound-user failed: %d %s", cfT.Code, cfT.Body.String())
	}
	if cbBound, _ := runOAuth("code-bound-u", "", "", ""); cbBound.Code != 202 || decodeJSON(t, cbBound).s("challengeId") == "" {
		t.Fatalf("bound TOTP user OAuth login expected 202 challengeId, got %d %s", cbBound.Code, cbBound.Body.String())
	}
	// Bind oa-promoted-adm then promote to admin -> OAuth login must return 403 admin_local_only (never auto-register!).
	if bAdm, _ := runOAuth("code-bound-adm", cookiePromoted, "", ""); bAdm.Code != 200 {
		t.Fatalf("bind oa-promoted-adm expected 200, got %d %s", bAdm.Code, bAdm.Body.String())
	}
	d.rows("update users set role='admin' where id='oa-promoted-adm'")
	if cbAdm, _ := runOAuth("code-bound-adm", "", "", ""); cbAdm.Code != 403 || decodeJSON(t, cbAdm).s("code") != "admin_local_only" {
		t.Fatalf("bound admin OAuth login expected 403 admin_local_only, got %d %s", cbAdm.Code, cbAdm.Body.String())
	}

	// 3. Invite-only mode (registration=false) third-party registration, welcome screen, terms consistency, and non-merge.
	if pub := callDrive("PUT", "/api/v1/admin/pages/terms", cookieSuper, strings.NewReader(`{"titles":{"zh":"服务条款 v1","en":"Terms v1"},"bodies":{"zh":"条款内容","en":"Terms body"},"version":0,"notify":false}`), jsonHdr); pub.Code != 200 {
		t.Fatalf("publish terms v1 expected 200, got %d %s", pub.Code, pub.Body.String())
	}
	invTok := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, strings.NewReader(`{}`), jsonHdr)).s("token")
	if invTok == "" {
		t.Fatal("missing invite token")
	}
	// Already logged-in user rejected 409 already_signed_in; invalid invite rejected 404.
	if rec := callDrive("POST", "/api/v1/auth/oauth2/start", cookieSuper, strings.NewReader(jsonStr(M{"bind": false, "invite": invTok})), jsonHdr); rec.Code != 409 || decodeJSON(t, rec).s("code") != "already_signed_in" {
		t.Fatalf("logged-in invite oauth start expected 409 already_signed_in, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := callDrive("POST", "/api/v1/auth/oauth2/start", "", strings.NewReader(`{"bind":false,"invite":"bad-invite-token"}`), jsonHdr); rec.Code != 404 {
		t.Fatalf("invalid invite oauth start expected 404, got %d %s", rec.Code, rec.Body.String())
	}
	// Direct HTML browser callback redirects 303 -> /#/oauth-welcome with oauth_reg cookie.
	cbInv, regInv := runOAuth("code-inv", "", invTok, "text/html,application/xhtml+xml")
	if cbInv.Code != 303 || !strings.HasSuffix(cbInv.Header().Get("Location"), "/#/oauth-welcome") || regInv == "" {
		t.Fatalf("HTML unbound invited callback expected 303 -> /#/oauth-welcome + oauth_reg cookie, got %d loc=%q reg=%q", cbInv.Code, cbInv.Header().Get("Location"), regInv)
	}
	pendRec := callDrive("GET", "/api/v1/auth/pending", "", nil, map[string]string{"Cookie": "oauth_reg=" + regInv})
	if pendRec.Code != 200 {
		t.Fatalf("GET /auth/pending expected 200, got %d %s", pendRec.Code, pendRec.Body.String())
	}
	pendData := decodeJSON(t, pendRec)
	if pendData.s("provider") != "oauth2" || !pendData.b("invited") || pendData.b("approvalRequired") || pendData.s("nickname") != "Alice Synth" || pendData.s("suggestedUsername") != "Alice_Synth" || pendData["termsVersion"] != float64(1) {
		t.Fatalf("unexpected /auth/pending payload: %v", pendData)
	}
	if strings.Contains(pendRec.Body.String(), "sub-inv-1") || strings.Contains(pendRec.Body.String(), invTok) || strings.Contains(pendRec.Body.String(), "existing-local@example.invalid") {
		t.Fatalf("/auth/pending leaked sensitive sub, invite token, or third-party email: %s", pendRec.Body.String())
	}
	// Stale termsVersion -> 409 terms_updated (preserves invite & ticket).
	if rec := postComplete(regInv, M{"username": "alice_oauth", "termsVersion": 0, "termsLang": "en"}, ""); rec.Code != 409 || decodeJSON(t, rec).s("code") != "terms_updated" {
		t.Fatalf("stale termsVersion on /auth/complete expected 409 terms_updated, got %d %s", rec.Code, rec.Body.String())
	}
	// Missing captcha -> 403 challenge_required (preserves invite & ticket).
	if rec := postComplete(regInv, M{"username": "alice_oauth", "termsVersion": 1, "termsLang": "en"}, ""); rec.Code != 403 || decodeJSON(t, rec).s("code") != "challenge_required" {
		t.Fatalf("missing captcha on /auth/complete expected 403 challenge_required, got %d %s", rec.Code, rec.Body.String())
	}
	// Same username as existing local user -> 409 conflict (never merges, preserves invite & ticket).
	if rec := postComplete(regInv, M{"username": "oa-existing-local", "termsVersion": 1, "termsLang": "en"}, "same-name"); rec.Code != 409 || decodeJSON(t, rec).s("code") != "conflict" {
		t.Fatalf("same-name collision on /auth/complete expected 409 conflict, got %d %s", rec.Code, rec.Body.String())
	}
	// Valid completion creates passwordless user, records terms v1/en, binds identity, consumes invite, and signs in.
	okInv := postComplete(regInv, M{"username": "alice_oauth", "displayName": "Alice Synth", "termsVersion": 1, "termsLang": "en"}, "inv-ok")
	if okInv.Code != 200 {
		t.Fatalf("valid invited /auth/complete expected 200, got %d %s", okInv.Code, okInv.Body.String())
	}
	aliceData := decodeJSON(t, okInv)
	cookieAlice := cookieVal(okInv, "drive")
	if cookieAlice == "" || aliceData.s("username") != "alice_oauth" || aliceData.s("email") != "" || aliceData.b("verified") || aliceData.b("hasAvatar") || aliceData["acceptedTermsVersion"] != float64(1) || aliceData.s("acceptedTermsLang") != "en" {
		t.Fatalf("unexpected invited oauth user: %v", aliceData)
	}
	if pwRow := d.one("select password from users where id=$1", aliceData.s("id")); pwRow == nil || pwRow.s("password") != "" {
		t.Fatalf("third-party created account must start passwordless, got %v", pwRow)
	}
	if d.one("select subject from challenges where digest=$1 and purpose='invite'", digest(invTok)) != nil {
		t.Fatal("invite token must be consumed after successful oauth registration")
	}
	if d.one("select id from audit where target=$1 and action='oauth-register'", aliceData.s("id")) == nil {
		t.Fatal("expected oauth-register audit entry")
	}
	// Passwordless account cannot unlink its last identity (IDP-08).
	if rec := callDrive("DELETE", "/api/v1/identities/oauth2", cookieAlice, nil, nil); rec.Code != 409 || decodeJSON(t, rec).s("code") != "last_login_method" {
		t.Fatalf("unlinking sole login method on passwordless account expected 409 last_login_method, got %d %s", rec.Code, rec.Body.String())
	}
	// Subsequent OAuth login for sub-inv-1 signs straight into alice_oauth with zero duplicate accounts.
	if cbAgain, _ := runOAuth("code-inv", "", "", ""); cbAgain.Code != 200 || decodeJSON(t, cbAgain).s("id") != aliceData.s("id") {
		t.Fatalf("re-login with already-registered oauth identity expected existing alice_oauth, got %d %s", cbAgain.Code, cbAgain.Body.String())
	}

	// 4. Public registration ON + oauthAutoRegister ON: duplicate pending tickets for same identity create only 1 user.
	patchAuth(M{"registration": true, "approval": false, "oauthAutoRegister": true})
	if site := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil)); !site.b("oauthAutoRegister") {
		t.Fatalf("GET /site expected oauthAutoRegister=true when registration & oauthAutoRegister both true")
	}
	cbDup1, regDup1 := runOAuth("code-dup", "", "", "")
	cbDup2, regDup2 := runOAuth("code-dup", "", "", "")
	if cbDup1.Code != 200 || cbDup2.Code != 200 || regDup1 == "" || regDup2 == "" {
		t.Fatalf("duplicate pending callbacks expected 200 + tickets, got %d/%d", cbDup1.Code, cbDup2.Code)
	}
	firstDup := postComplete(regDup1, M{"username": "dup_first", "termsVersion": 1, "termsLang": "zh"}, "dup1")
	if firstDup.Code != 200 {
		t.Fatalf("first duplicate completion expected 200, got %d %s", firstDup.Code, firstDup.Body.String())
	}
	firstDupID := decodeJSON(t, firstDup).s("id")
	secondDup := postComplete(regDup2, M{"username": "dup_second", "termsVersion": 1, "termsLang": "zh"}, "dup2")
	if secondDup.Code != 200 || decodeJSON(t, secondDup).s("id") != firstDupID {
		t.Fatalf("second duplicate completion must sign into first user without creating duplicate, got %d %s", secondDup.Code, secondDup.Body.String())
	}
	if d.one("select id from users where username='dup_second'") != nil {
		t.Fatal("duplicate oauth completion must never create a second account")
	}

	// 5. Public registration with approval=true creates pending account; after approval user can sign in via OAuth.
	patchAuth(M{"registration": true, "approval": true, "oauthAutoRegister": true})
	cbPend, regPend := runOAuth("code-pend", "", "", "")
	if cbPend.Code != 200 || !decodeJSON(t, cbPend).b("approvalRequired") || regPend == "" {
		t.Fatalf("pending-approval oauth callback expected approvalRequired=true, got %d %s", cbPend.Code, cbPend.Body.String())
	}
	donePend := postComplete(regPend, M{"username": "pend_oauth", "termsVersion": 1, "termsLang": "zh"}, "pend1")
	if donePend.Code != 200 || decodeJSON(t, donePend).s("status") != "pending" || cookieVal(donePend, "drive") != "" {
		t.Fatalf("approval-required /auth/complete expected status=pending with no session cookie, got %d %s", donePend.Code, donePend.Body.String())
	}
	pendUID := M(decodeJSON(t, donePend)["user"].(map[string]any)).s("id")
	if cbWhilePend, _ := runOAuth("code-pend", "", "", ""); cbWhilePend.Code != 403 {
		t.Fatalf("pending bound account OAuth login expected 403, got %d %s", cbWhilePend.Code, cbWhilePend.Body.String())
	}
	if apRec := callDrive("POST", "/api/v1/admin/users/"+pendUID+"/approve", cookieSuper, strings.NewReader(`{}`), jsonHdr); apRec.Code != 200 {
		t.Fatalf("approve pending oauth user failed: %d %s", apRec.Code, apRec.Body.String())
	}
	if cbAfterAp, _ := runOAuth("code-pend", "", "", ""); cbAfterAp.Code != 200 || decodeJSON(t, cbAfterAp).s("id") != pendUID {
		t.Fatalf("approved oauth user login expected 200, got %d %s", cbAfterAp.Code, cbAfterAp.Body.String())
	}

	// 6. Seamless handoff with A4 requireUserTotp=true: newly created passwordless user enters totpSetupRequired and completes 2FA binding.
	patchAuth(M{"registration": true, "approval": false, "oauthAutoRegister": true, "requireUserTotp": true})
	cb2FA, reg2FA := runOAuth("code-2fa", "", "", "")
	if cb2FA.Code != 200 || !decodeJSON(t, cb2FA).b("requireUserTotp") || reg2FA == "" {
		t.Fatalf("requireUserTotp oauth callback expected requireUserTotp=true, got %d %s", cb2FA.Code, cb2FA.Body.String())
	}
	done2FA := postComplete(reg2FA, M{"username": "totp_oauth", "termsVersion": 1, "termsLang": "ja"}, "2fa1")
	if done2FA.Code != 200 {
		t.Fatalf("2FA-enforced /auth/complete expected 200, got %d %s", done2FA.Code, done2FA.Body.String())
	}
	done2FAData := decodeJSON(t, done2FA)
	ck2FARestr := cookieVal(done2FA, "drive")
	if !done2FAData.b("totpRequired") || !done2FAData.b("totpSetupRequired") || ck2FARestr == "" {
		t.Fatalf("expected totpRequired=true totpSetupRequired=true on new oauth user, got %v", done2FAData)
	}
	if rec := callDrive("GET", "/api/v1/files", ck2FARestr, nil, nil); rec.Code != 403 || decodeJSON(t, rec).s("code") != "totp_setup_required" {
		t.Fatalf("restricted new oauth user GET /files expected 403 totp_setup_required, got %d %s", rec.Code, rec.Body.String())
	}
	st2 := decodeJSON(t, callDrive("POST", "/api/v1/totp/start", ck2FARestr, strings.NewReader(`{}`), jsonHdr))
	cf2Rec := callDrive("POST", "/api/v1/totp/confirm", ck2FARestr, strings.NewReader(fmt.Sprintf(`{"code":%q}`, syntheticTOTPCode(t, st2.s("secret"), time.Now().Unix()/30))), jsonHdr)
	if cf2Rec.Code != 200 {
		t.Fatalf("new passwordless oauth user /totp/confirm expected 200, got %d %s", cf2Rec.Code, cf2Rec.Body.String())
	}
	ck2FAUp := cookieVal(cf2Rec, "drive")
	if ck2FAUp == "" || ck2FAUp == ck2FARestr {
		t.Fatal("expected rotated session cookie after oauth user completed mandatory 2FA setup")
	}
	if rec := callDrive("GET", "/api/v1/files", ck2FAUp, nil, nil); rec.Code != 200 {
		t.Fatalf("upgraded oauth user GET /files expected 200, got %d %s", rec.Code, rec.Body.String())
	}

	// 7. DELETE /api/v1/auth/pending cancels pending registration cleanly.
	_, regCancel := runOAuth("code-cancel", "", "", "")
	if regCancel == "" {
		t.Fatal("missing oauth_reg cookie for cancel test")
	}
	if rec := callDrive("DELETE", "/api/v1/auth/pending", "", nil, map[string]string{"Cookie": "oauth_reg=" + regCancel}); rec.Code != 204 {
		t.Fatalf("DELETE /auth/pending expected 204, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := callDrive("GET", "/api/v1/auth/pending", "", nil, map[string]string{"Cookie": "oauth_reg=" + regCancel}); rec.Code != 410 || decodeJSON(t, rec).s("code") != "oauth_register_expired" {
		t.Fatalf("GET /auth/pending after cancel expected 410 oauth_register_expired, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestA12QuickLoginEnvFilteringAndCatalog(t *testing.T) {
	origVendors := vendors
	t.Cleanup(func() { vendors = origVendors })

	// 1. Incomplete generic OAuth env (missing client) must be omitted cleanly without panicking (D35 / IDP-09).
	t.Setenv("DRIVE_OAUTH_BASE", "http://127.0.0.1:19995")
	t.Setenv("DRIVE_OAUTH_CLIENT", "")
	t.Setenv("DRIVE_OIDC", "")
	vendors = map[string]vendor{}
	if got := providerOptions("Mozilla/5.0 (X11; Linux x86_64)"); len(got) != 0 {
		t.Fatalf("incomplete oauth config expected 0 providers, got %v", got)
	}

	// 2. Full synthetic provider set: verify catalog environments & UA filtering/ordering (IDP-09 / ADM-12.1).
	t.Setenv("DRIVE_OAUTH_BASE", "https://127.0.0.1:19995")
	t.Setenv("DRIVE_OAUTH_CLIENT", "synth-client")
	t.Setenv("DRIVE_OIDC", "1")
	vendors = map[string]vendor{
		"wechat":    {Base: "https://127.0.0.1:19996", Client: "wx", Secret: "sec"},
		"wechat-in": {Base: "https://127.0.0.1:19996", Client: "wxin", Secret: "sec"},
		"qq":        {Base: "https://127.0.0.1:19997", Client: "qq", Secret: "sec"},
		"alipay":    {Base: "https://127.0.0.1:19998", Client: "ali", PrivateKey: "k", PublicKey: "p"},
		"apple":     {Base: "https://127.0.0.1:19999", Client: "ap", Team: "T", KeyID: "K", PrivateKey: "k"},
	}

	cat := providerCatalog(true)
	byID := map[string]M{}
	for _, entry := range cat {
		byID[entry.s("id")] = entry
		if entry.s("verificationStatus") != "unverified" || entry.b("externalApproved") {
			t.Fatalf("provider %s must remain unverified/not externalApproved: %v", entry.s("id"), entry)
		}
	}
	wxEnvs, _ := byID["wechat"]["environments"].([]string)
	if len(wxEnvs) != 1 || wxEnvs[0] != "desktop" {
		t.Fatalf("wechat QR must be desktop-only in A12 catalog (IDP-09), got %v", wxEnvs)
	}
	wxInEnvs, _ := byID["wechat-in"]["environments"].([]string)
	if len(wxInEnvs) != 1 || wxInEnvs[0] != "wechat_in" {
		t.Fatalf("wechat-in must be wechat_in-only in A12 catalog, got %v", wxInEnvs)
	}

	idsOf := func(rows []M) []string {
		out := make([]string, len(rows))
		for i, r := range rows {
			out[i] = r.s("id")
		}
		return out
	}
	same := func(a, b []string) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}

	// Desktop Linux/Windows: shows oidc + wechat + qq + alipay + apple (no wechat-in).
	if got := idsOf(providerOptions("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")); !same(got, []string{"oidc", "wechat", "qq", "alipay", "apple"}) {
		t.Fatalf("desktop Windows providers mismatch: %v", got)
	}
	// Mobile Android browser: hides both wechat QR and wechat-in (IDP-09 L5).
	if got := idsOf(providerOptions("Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 Mobile Safari/537.36")); !same(got, []string{"oidc", "qq", "alipay", "apple"}) {
		t.Fatalf("mobile Android providers must hide wechat QR & wechat-in: %v", got)
	}
	// Mobile iPhone Safari: hides wechat QR & wechat-in AND puts apple first (IDP-09).
	if got := idsOf(providerOptions("Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1")); !same(got, []string{"apple", "oidc", "qq", "alipay"}) {
		t.Fatalf("iPhone providers must hide wechat QR and prioritize apple first: %v", got)
	}
	// Desktop macOS Safari: keeps wechat QR AND puts apple first (IDP-09).
	if got := idsOf(providerOptions("Mozilla/5.0 (Macintosh; Intel Mac OS X 14_7) AppleWebKit/605.1.15 Safari/605.1.15")); !same(got, []string{"apple", "oidc", "wechat", "qq", "alipay"}) {
		t.Fatalf("macOS desktop providers must keep wechat QR and prioritize apple first: %v", got)
	}
	// WeChat in-app browser (Android): hides wechat QR, shows wechat-in (IDP-09 L7).
	if got := idsOf(providerOptions("Mozilla/5.0 (Linux; Android 14; Mobile) AppleWebKit/537.36 MicroMessenger/8.0.50")); !same(got, []string{"oidc", "wechat-in", "qq", "alipay", "apple"}) {
		t.Fatalf("WeChat in-app providers mismatch: %v", got)
	}
	// Only wechat QR configured on mobile browser -> 0 providers (IDP-09 L6).
	t.Setenv("DRIVE_OAUTH_BASE", "")
	vendors = map[string]vendor{"wechat": {Base: "https://127.0.0.1:19996", Client: "wx", Secret: "sec"}}
	if got := providerOptions("Mozilla/5.0 (Linux; Android 14; Pixel 8) Mobile Safari/537.36"); len(got) != 0 {
		t.Fatalf("wechat-only on mobile browser expected 0 providers (L6), got %v", got)
	}
}

func TestBatchDeleteCrossDevicePreconditions(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	cookie := seedUserSession(d, "bd-u1", "user", 64<<20)

	mkFolder := func(parent, name string) M {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(jsonStr(M{"parentId": parent, "name": name})), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("create folder %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}

	destDir := mkFolder("", "dest-dir")
	itemRenamed := mkFolder("", "alpha-dir")
	itemMoved := mkFolder("", "beta-dir")
	itemReplaced := mkFolder("", "gamma-dir")
	itemUnchanged := mkFolder("", "delta-dir")
	itemLegacy := mkFolder("", "legacy-dir")

	// Simulate Device B concurrent mutations before Device A confirms batch trash:
	// 1) Rename alpha-dir -> alpha-renamed.
	if r := callDrive("PATCH", "/api/v1/files/"+itemRenamed.s("id"), cookie, strings.NewReader(`{"name":"alpha-renamed"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("device B rename failed: %d %s", r.Code, r.Body.String())
	}
	// 2) Move beta-dir into dest-dir.
	if r := callDrive("PATCH", "/api/v1/files/"+itemMoved.s("id"), cookie, strings.NewReader(jsonStr(M{"parentId": destDir.s("id")})), jsonHdr); r.Code != 200 {
		t.Fatalf("device B move failed: %d %s", r.Code, r.Body.String())
	}
	// 3) Trash gamma-dir (old ID) and create a brand-new same-name gamma-dir (new ID).
	if r := callDrive("DELETE", "/api/v1/files/"+itemReplaced.s("id"), cookie, nil, nil); r.Code != 200 && r.Code != 204 {
		t.Fatalf("device B delete failed: %d %s", r.Code, r.Body.String())
	}
	itemSameNameNew := mkFolder("", "gamma-dir")
	if itemSameNameNew.s("id") == itemReplaced.s("id") {
		t.Fatalf("expected distinct ID for newly created same-name folder")
	}

	// Device A submits batch delete using its pre-refresh snapshot (exact IDs + expected guards).
	specOf := func(f M) M {
		return M{
			"id":                f.s("id"),
			"expectedParentId":  f.s("parentId"),
			"expectedName":      f.s("name"),
			"expectedUpdatedAt": f.s("updatedAt"),
			"expectedVersionId": f.s("versionId"),
		}
	}
	rec := callDrive("POST", "/api/v1/files/batch", cookie, strings.NewReader(jsonStr(M{
		"action":  "delete",
		"partial": true,
		"items":   []M{specOf(itemRenamed), specOf(itemMoved), specOf(itemReplaced), specOf(itemUnchanged)},
	})), jsonHdr)
	if rec.Code != 200 {
		t.Fatalf("guarded batch delete expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	res := decodeJSON(t, rec)
	okRaw, _ := res["succeeded"].([]any)
	if len(okRaw) != 1 || fmt.Sprint(okRaw[0]) != itemUnchanged.s("id") {
		t.Fatalf("expected only unchanged item %s to succeed, got %v", itemUnchanged.s("id"), okRaw)
	}
	failRaw, _ := res["failed"].([]any)
	if len(failRaw) != 3 {
		t.Fatalf("expected 3 stale items in failed, got %v", failRaw)
	}
	failByID := map[string]M{}
	for _, x := range failRaw {
		fm := M(x.(map[string]any))
		failByID[fm.s("id")] = fm
	}
	if failByID[itemRenamed.s("id")].s("code") != "modified" || failByID[itemMoved.s("id")].s("code") != "modified" {
		t.Fatalf("renamed/moved items must fail with code=modified, got %v", failByID)
	}
	if failByID[itemReplaced.s("id")].s("code") != "not_found" {
		t.Fatalf("already-trashed old ID must fail with code=not_found, got %v", failByID)
	}

	// Verify renamed, moved, and newly added same-name items remain live (not trashed), while unchanged item is trashed.
	for _, keepID := range []string{itemRenamed.s("id"), itemMoved.s("id"), itemSameNameNew.s("id")} {
		if row := d.one("select deleted from files where id=$1", keepID); row == nil || row.s("deleted") != "" {
			t.Fatalf("item %s must remain active (untrashed), got %v", keepID, row)
		}
	}
	if row := d.one("select deleted from files where id=$1", itemUnchanged.s("id")); row == nil || row.s("deleted") == "" {
		t.Fatalf("unchanged item %s must be trashed, got %v", itemUnchanged.s("id"), row)
	}

	// Legacy ids-only batch delete (without expected* guards) remains backwards-compatible.
	legRec := callDrive("POST", "/api/v1/files/batch", cookie, strings.NewReader(jsonStr(M{
		"action":  "delete",
		"partial": true,
		"ids":     []string{itemLegacy.s("id")},
	})), jsonHdr)
	if legRec.Code != 200 {
		t.Fatalf("legacy ids-only batch delete failed: %d %s", legRec.Code, legRec.Body.String())
	}
	if row := d.one("select deleted from files where id=$1", itemLegacy.s("id")); row == nil || row.s("deleted") == "" {
		t.Fatalf("legacy item %s expected trashed, got %v", itemLegacy.s("id"), row)
	}
}

func TestTrashRestoreAndPurgeStaleConfirm(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	cookie := seedUserSession(d, "tr-u1", "user", 64<<20)

	upload := func(path, name string, data []byte) M {
		b, ct := multipartBody(t, "", name, data)
		rec := callDrive("POST", path, cookie, b, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s (%s) failed: %d %s", name, path, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	trashItemByID := func(fileID string) M {
		rec := callDrive("GET", "/api/v1/files?view=trash", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("list trash failed: %d %s", rec.Code, rec.Body.String())
		}
		listRes := decodeJSON(t, rec)
		items, _ := listRes["items"].([]any)
		for _, raw := range items {
			im := M(raw.(map[string]any))
			if im.s("id") == fileID {
				return im
			}
		}
		return nil
	}
	guardSpec := func(f M) M {
		return M{
			"id":                f.s("id"),
			"expectedParentId":  f.s("parentId"),
			"expectedName":      f.s("name"),
			"expectedDeletedAt": f.s("deletedAt"),
			"expectedUpdatedAt": f.s("updatedAt"),
			"expectedVersionId": f.s("versionId"),
		}
	}

	f1 := upload("/api/v1/files", "contract.txt", []byte("v1-original"))
	f2 := upload("/api/v1/files", "sibling.txt", []byte("v1-sibling"))
	f3 := upload("/api/v1/files", "legacy.txt", []byte("v1-legacy"))
	f1ID, f2ID, f3ID := f1.s("id"), f2.s("id"), f3.s("id")

	// Move all three files into Trash (round 1).
	if r := callDrive("POST", "/api/v1/files/batch", cookie, strings.NewReader(jsonStr(M{
		"action": "delete", "partial": true, "ids": []string{f1ID, f2ID, f3ID},
	})), jsonHdr); r.Code != 200 {
		t.Fatalf("initial trash failed: %d %s", r.Code, r.Body.String())
	}

	// Device A snapshots round-1 trash state before opening confirm modal.
	staleF1 := trashItemByID(f1ID)
	staleF2 := trashItemByID(f2ID)
	if staleF1 == nil || staleF2 == nil || staleF1.s("deletedAt") == "" {
		t.Fatalf("expected round-1 trash items with deletedAt, got f1=%v f2=%v", staleF1, staleF2)
	}

	// Device B restores f1, overwrites content (v2) on same ID, and moves f1 back to Trash (round 2).
	if r := callDrive("POST", "/api/v1/files/"+f1ID+"/restore", cookie, nil, nil); r.Code != 200 {
		t.Fatalf("device B restore failed: %d %s", r.Code, r.Body.String())
	}
	updatedF1 := upload("/api/v1/files?conflict=overwrite", "contract.txt", []byte("v2-updated-body"))
	if updatedF1.s("id") != f1ID || updatedF1.s("versionId") == staleF1.s("versionId") {
		t.Fatalf("expected same ID %s with new versionId, got %v vs old %v", f1ID, updatedF1, staleF1)
	}
	if r := callDrive("DELETE", "/api/v1/files/"+f1ID, cookie, nil, nil); r.Code != 200 && r.Code != 204 {
		t.Fatalf("device B re-trash failed: %d %s", r.Code, r.Body.String())
	}

	// 1. Device A stale restore confirm must fail with 409 modified and leave round-2 f1 in Trash.
	staleRestoreRec := callDrive("POST", "/api/v1/files/batch", cookie, strings.NewReader(jsonStr(M{
		"action": "restore", "partial": true, "conflict": "rename", "items": []M{guardSpec(staleF1)},
	})), jsonHdr)
	if staleRestoreRec.Code != 200 {
		t.Fatalf("stale restore batch expected 200 partial envelope, got %d %s", staleRestoreRec.Code, staleRestoreRec.Body.String())
	}
	staleRestoreRes := decodeJSON(t, staleRestoreRec)
	if okList, _ := staleRestoreRes["succeeded"].([]any); len(okList) != 0 {
		t.Fatalf("stale restore must not succeed, got %v", staleRestoreRes)
	}
	if failList, _ := staleRestoreRes["failed"].([]any); len(failList) != 1 || M(failList[0].(map[string]any)).s("code") != "modified" {
		t.Fatalf("stale restore expected 1 modified failure, got %v", staleRestoreRes)
	}
	if r := d.one("select deleted, version_id from tree where id=$1", f1ID); r == nil || r.s("deleted") == "" || r.s("version_id") != updatedF1.s("versionId") {
		t.Fatalf("round-2 f1 must stay in trash with v2 intact after stale restore, got %v", r)
	}

	// 2. Device A stale purge confirm (mixed stale f1 + unchanged f2): f2 purges, f1 fails modified & keeps v2 in Trash.
	stalePurgeRec := callDrive("POST", "/api/v1/files/batch", cookie, strings.NewReader(jsonStr(M{
		"action": "purge", "partial": true, "items": []M{guardSpec(staleF1), guardSpec(staleF2)},
	})), jsonHdr)
	if stalePurgeRec.Code != 200 {
		t.Fatalf("stale purge batch expected 200 partial envelope, got %d %s", stalePurgeRec.Code, stalePurgeRec.Body.String())
	}
	stalePurgeRes := decodeJSON(t, stalePurgeRec)
	if okList, _ := stalePurgeRes["succeeded"].([]any); len(okList) != 1 || fmt.Sprint(okList[0]) != f2ID {
		t.Fatalf("expected only unchanged f2 purged, got %v", stalePurgeRes)
	}
	if failList, _ := stalePurgeRes["failed"].([]any); len(failList) != 1 || M(failList[0].(map[string]any)).s("id") != f1ID || M(failList[0].(map[string]any)).s("code") != "modified" {
		t.Fatalf("expected stale f1 rejected as modified, got %v", stalePurgeRes)
	}
	if d.one("select id from files where id=$1", f2ID) != nil {
		t.Fatalf("unchanged f2 should be permanently deleted")
	}
	freshF1 := trashItemByID(f1ID)
	if freshF1 == nil || freshF1.s("versionId") != updatedF1.s("versionId") || freshF1.s("deletedAt") == staleF1.s("deletedAt") {
		t.Fatalf("f1 must remain in trash with v2 and round-2 deletedAt, got %v", freshF1)
	}

	// 3. Fresh restore confirm after refresh succeeds and serves exact v2 bytes.
	freshRestoreRec := callDrive("POST", "/api/v1/files/batch", cookie, strings.NewReader(jsonStr(M{
		"action": "restore", "partial": true, "conflict": "rename", "items": []M{guardSpec(freshF1)},
	})), jsonHdr)
	if freshRestoreRec.Code != 200 {
		t.Fatalf("fresh restore failed: %d %s", freshRestoreRec.Code, freshRestoreRec.Body.String())
	}
	if okList, _ := decodeJSON(t, freshRestoreRec)["succeeded"].([]any); len(okList) != 1 || fmt.Sprint(okList[0]) != f1ID {
		t.Fatalf("fresh restore expected f1 succeeded, got %s", freshRestoreRec.Body.String())
	}
	dlRec := callDrive("GET", "/api/v1/files/"+f1ID+"/download", cookie, nil, nil)
	if dlRec.Code != 200 || dlRec.Body.String() != "v2-updated-body" {
		t.Fatalf("restored f1 content mismatch: code=%d body=%q", dlRec.Code, dlRec.Body.String())
	}

	// 4. Re-trash f1, refresh, and fresh purge confirm succeeds; legacy ids-only purge also stays compatible.
	if r := callDrive("DELETE", "/api/v1/files/"+f1ID, cookie, nil, nil); r.Code != 200 && r.Code != 204 {
		t.Fatalf("re-trash f1 failed: %d %s", r.Code, r.Body.String())
	}
	round3F1 := trashItemByID(f1ID)
	if round3F1 == nil {
		t.Fatalf("expected round-3 f1 in trash")
	}
	freshPurgeRec := callDrive("POST", "/api/v1/files/batch", cookie, strings.NewReader(jsonStr(M{
		"action": "purge", "partial": true, "items": []M{guardSpec(round3F1)},
	})), jsonHdr)
	if freshPurgeRec.Code != 200 {
		t.Fatalf("fresh purge failed: %d %s", freshPurgeRec.Code, freshPurgeRec.Body.String())
	}
	if okList, _ := decodeJSON(t, freshPurgeRec)["succeeded"].([]any); len(okList) != 1 || fmt.Sprint(okList[0]) != f1ID {
		t.Fatalf("fresh purge expected f1 succeeded, got %s", freshPurgeRec.Body.String())
	}
	if d.one("select id from files where id=$1", f1ID) != nil {
		t.Fatalf("f1 expected permanently deleted after fresh confirm")
	}
	legPurgeRec := callDrive("POST", "/api/v1/files/batch", cookie, strings.NewReader(jsonStr(M{
		"action": "purge", "ids": []string{f3ID},
	})), jsonHdr)
	if legPurgeRec.Code != 200 && legPurgeRec.Code != 204 {
		t.Fatalf("legacy ids-only batch purge failed: %d %s", legPurgeRec.Code, legPurgeRec.Body.String())
	}
	if d.one("select id from files where id=$1", f3ID) != nil {
		t.Fatalf("legacy f3 expected permanently deleted")
	}
}

type sseFlushErrWriter struct {
	header        http.Header
	deadlineCalls []time.Time
	flushErr      error
}

func (w *sseFlushErrWriter) Header() http.Header         { return w.header }
func (w *sseFlushErrWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *sseFlushErrWriter) WriteHeader(int)             {}
func (w *sseFlushErrWriter) Flush()                      {}
func (w *sseFlushErrWriter) FlushError() error           { return w.flushErr }
func (w *sseFlushErrWriter) SetWriteDeadline(t time.Time) error {
	w.deadlineCalls = append(w.deadlineCalls, t)
	return nil
}

func TestFileTreeSlowDeviceBackpressureAndRecovery(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Direct verification: writeSSEEvent applies & clears per-write deadline and propagates FlushError (never silently swallows stalled/broken socket errors).
	fwFail := &sseFlushErrWriter{header: http.Header{}, flushErr: os.ErrDeadlineExceeded}
	if writeSSEEvent(fwFail, fwFail, notifEvent{event: "files", data: `{"type":"sync"}`}) {
		t.Fatal("writeSSEEvent must return false when FlushError fails/times out")
	}
	if len(fwFail.deadlineCalls) != 2 || fwFail.deadlineCalls[0].IsZero() || !fwFail.deadlineCalls[1].IsZero() {
		t.Fatalf("expected set+clear write deadline calls on failure, got %v", fwFail.deadlineCalls)
	}
	fwOK := &sseFlushErrWriter{header: http.Header{}}
	if !writeSSEEvent(fwOK, fwOK, notifEvent{event: "files", data: `{"type":"sync"}`}) {
		t.Fatal("writeSSEEvent expected true when FlushError succeeds")
	}
	if len(fwOK.deadlineCalls) != 2 || fwOK.deadlineCalls[0].IsZero() || !fwOK.deadlineCalls[1].IsZero() {
		t.Fatalf("expected set+clear write deadline calls on success, got %v", fwOK.deadlineCalls)
	}

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)

	setWriteHook := func(fn func(sub *notifSubscriber, ev notifEvent)) {
		notifStreamWriteHookMu.Lock()
		notifStreamWriteHook = fn
		notifStreamWriteHookMu.Unlock()
	}
	defer setWriteHook(nil)

	cookieA1 := seedUserSession(d, "sd-a", "user", 64<<20)
	tokA2 := id()
	sidA2 := id()
	d.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'sd-a','password','device-2',now()+interval '1 hour')", sidA2, digest(tokA2))
	cookieA2 := seal(tokA2)
	sidA1 := d.one("select id from sessions where uid='sd-a' and id<>$1", sidA2).s("id")

	cookieB := seedUserSession(d, "sd-b", "user", 64<<20)
	d.rows("update users set email='sd-a@example.test',verified=true where id='sd-a'")
	d.rows("update users set email='sd-b@example.test',verified=true where id='sd-b'")
	d.rows("delete from changes")

	mkFolder := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("create folder %q failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	sharedID := mkFolder(cookieA1, "", "sd-shared")
	if r := callDrive("POST", "/api/v1/shares", cookieA1, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"sd-b@example.test","permission":"write"}`, sharedID)), jsonHdr); r.Code != 200 {
		t.Fatalf("share A->B failed: %d %s", r.Code, r.Body.String())
	}

	// Open 3 concurrent streams: slow Device A1 (same user), healthy Device A2 (same user), healthy Device B (sharee).
	chA1, _, cancelA1 := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieA1, "")
	defer cancelA1()
	readyA1, ok := readSSEFrame(t, chA1, 3*time.Second)
	if !ok || readyA1.event != "ready" {
		t.Fatalf("expected ready for A1, got ok=%v frame=%+v", ok, readyA1)
	}
	a1Cursor := M(decode([]byte(readyA1.data)).(map[string]any)).s("latestChangeId")

	chA2, _, cancelA2 := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieA2, "")
	defer cancelA2()
	if f, ok := readSSEFrame(t, chA2, 3*time.Second); !ok || f.event != "ready" {
		t.Fatalf("expected ready for A2, got ok=%v frame=%+v", ok, f)
	}

	chB, _, cancelB := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1", cookieB, "")
	defer cancelB()
	if f, ok := readSSEFrame(t, chB, 3*time.Second); !ok || f.event != "ready" {
		t.Fatalf("expected ready for B, got ok=%v frame=%+v", ok, f)
	}

	// 2. Stall ONLY Device A1; verify Device A2 (same account) and Device B keep receiving live updates without blocking, and A1 backlog stays O(1).
	releaseA1 := make(chan struct{})
	var closeA1Once sync.Once
	closeA1 := func() { closeA1Once.Do(func() { close(releaseA1) }) }
	defer closeA1()

	a1Stalled := make(chan struct{})
	var a1Once sync.Once
	var stalledSub *notifSubscriber
	setWriteHook(func(sub *notifSubscriber, ev notifEvent) {
		if sub.sid == sidA1 && ev.event == "files" {
			entered := false
			a1Once.Do(func() {
				entered = true
				stalledSub = sub
				close(a1Stalled)
			})
			if entered {
				<-releaseA1
			}
		}
	})

	mkFolder(cookieA2, sharedID, "sd-trigger")
	select {
	case <-a1Stalled:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for A1 to stall in write hook")
	}
	// Healthy devices A2 and B receive trigger immediately while A1 is blocked.
	if ev, ok := readSSEFrame(t, chA2, 2*time.Second); !ok || ev.event != "files" {
		t.Fatalf("healthy A2 blocked by stalled A1 on trigger: ok=%v frame=%+v", ok, ev)
	}
	if ev, ok := readSSEFrame(t, chB, 2*time.Second); !ok || ev.event != "files" {
		t.Fatalf("healthy B blocked by stalled A1 on trigger: ok=%v frame=%+v", ok, ev)
	}

	// Commit 6 more writes while A1 remains completely stalled; A2 and B must receive all updates live.
	const burstN = 6
	for i := 1; i <= burstN; i++ {
		mkFolder(cookieA2, sharedID, fmt.Sprintf("sd-live-%d", i))
		if ev, ok := readSSEFrame(t, chA2, 2*time.Second); !ok || ev.event != "files" {
			t.Fatalf("healthy A2 stalled at write %d while A1 paused: ok=%v frame=%+v", i, ok, ev)
		}
		if ev, ok := readSSEFrame(t, chB, 2*time.Second); !ok || ev.event != "files" {
			t.Fatalf("healthy B stalled at write %d while A1 paused: ok=%v frame=%+v", i, ok, ev)
		}
	}

	// Inspect A1's pending slot: bounded single coalesced changeSignal holding all 6 burst changes.
	var pending changeSignal
	var hasPending bool
	stalledSub.mu.Lock()
	if stalledSub.filesPending != nil {
		pending = *stalledSub.filesPending
		hasPending = true
	}
	stalledSub.mu.Unlock()
	if !hasPending || pending.coalesced != burstN {
		t.Fatalf("stalled A1 expected single O(1) bounded slot with coalesced=%d, got has=%v %+v", burstN, hasPending, pending)
	}
	latestBeforeResume := decodeJSON(t, callDrive("GET", "/api/v1/changes?after=0", cookieA1, nil, nil)).s("latest")
	if strconv.FormatInt(pending.changeID, 10) != latestBeforeResume {
		t.Fatalf("stalled A1 slot cursor mismatch: slot=%d latest=%s", pending.changeID, latestBeforeResume)
	}

	// 3. Resume A1 on same connection: receives trigger + 1 coalesced frame (bounded), catches up to latest state.
	setWriteHook(nil)
	closeA1()
	if ev, ok := readSSEFrame(t, chA1, 3*time.Second); !ok || ev.event != "files" {
		t.Fatalf("resumed A1 expected trigger frame, got ok=%v frame=%+v", ok, ev)
	}
	a1Coal, ok := readSSEFrame(t, chA1, 3*time.Second)
	if !ok || a1Coal.event != "files" {
		t.Fatalf("resumed A1 expected 1 coalesced frame, got ok=%v frame=%+v", ok, a1Coal)
	}
	a1CoalMap := M(decode([]byte(a1Coal.data)).(map[string]any))
	if a1CoalMap.n("coalesced") != burstN || a1CoalMap.s("latestChangeId") != latestBeforeResume {
		t.Fatalf("resumed A1 coalesced payload mismatch: want coalesced=%d cursor=%s got %v", burstN, latestBeforeResume, a1CoalMap)
	}
	if extra, got := readSSEFrame(t, chA1, 150*time.Millisecond); got {
		t.Fatalf("resumed A1 received uncoalesced extra frame: %+v", extra)
	}
	a1Catchup := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(a1Cursor), cookieA1, nil, nil))
	if a1Catchup.s("cursor") != latestBeforeResume || len(a1Catchup["items"].([]any)) < burstN+1 {
		t.Fatalf("resumed A1 ordered catch-up mismatch: %v", a1Catchup)
	}
	a1Cursor = a1Catchup.s("cursor")

	// 4. Disconnect A1 cleanly, verify hub unsubscribes A1 without affecting A2, commit offline writes, reconnect A1 with afterChange -> catches up to exact final tree.
	cancelA1()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		notifHub.mu.Lock()
		cnt := len(notifHub.byUser["sd-a"])
		notifHub.mu.Unlock()
		if cnt == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	notifHub.mu.Lock()
	afterDropCnt := len(notifHub.byUser["sd-a"])
	notifHub.mu.Unlock()
	if afterDropCnt != 1 {
		t.Fatalf("expected disconnected A1 unsubscribed leaving only A2 (1 stream), got %d", afterDropCnt)
	}

	mkFolder(cookieA2, sharedID, "sd-offline-1")
	mkFolder(cookieA2, sharedID, "sd-offline-2")
	for i := 0; i < 2; i++ {
		if ev, ok := readSSEFrame(t, chA2, 2*time.Second); !ok || ev.event != "files" {
			t.Fatalf("healthy A2 missed offline write %d: ok=%v frame=%+v", i+1, ok, ev)
		}
	}

	chA1Re, _, cancelA1Re := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1&afterChange="+url.QueryEscape(a1Cursor), cookieA1, "")
	defer cancelA1Re()
	reReady, ok := readSSEFrame(t, chA1Re, 3*time.Second)
	if !ok || reReady.event != "ready" {
		t.Fatalf("reconnected A1 expected ready, got ok=%v frame=%+v", ok, reReady)
	}
	reMap := M(decode([]byte(reReady.data)).(map[string]any))
	if !reMap.b("changesMissed") || reMap.b("changesResync") {
		t.Fatalf("reconnected A1 expected changesMissed=true changesResync=false, got %v", reMap)
	}
	reDelta := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(a1Cursor), cookieA1, nil, nil))
	if reDelta.s("cursor") != reMap.s("latestChangeId") || len(reDelta["items"].([]any)) != 2 {
		t.Fatalf("reconnected A1 expected 2 offline changes matching cursor %s, got %v", reMap.s("latestChangeId"), reDelta)
	}
	finalTree := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(sharedID), cookieA1, nil, nil))
	if items, _ := finalTree["items"].([]any); len(items) != 1+burstN+2 {
		t.Fatalf("reconnected A1 final tree expected %d items, got %d", 1+burstN+2, len(items))
	}
}

func TestPlaybackTicketVersionIdAndPublicVersionIsolation(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	cookie := seedUserSession(d, "pbv-a", "user", 64<<20)

	folderRec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(`{"parentId":"","name":"Clips"}`), jsonHdr)
	if folderRec.Code != 200 {
		t.Fatalf("create folder: %d %s", folderRec.Code, folderRec.Body.String())
	}
	folderID := decodeJSON(t, folderRec).s("id")

	v1Bytes := bytes.Repeat([]byte("A"), 4096)
	upBody1, upCT1 := multipartBody(t, folderID, "demo.mp4", v1Bytes)
	up1 := callDrive("POST", "/api/v1/files", cookie, upBody1, map[string]string{"Content-Type": upCT1})
	if up1.Code != 200 {
		t.Fatalf("upload v1: %d %s", up1.Code, up1.Body.String())
	}
	f1 := decodeJSON(t, up1)
	fileID, v1ID := f1.s("id"), f1.s("versionId")
	if fileID == "" || v1ID == "" {
		t.Fatalf("expected non-empty fileID and v1 versionId, got %v", f1)
	}

	fileLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookie, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, fileID)), jsonHdr))
	folderLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookie, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, folderID)), jsonHdr))
	fileTok, folderTok := fileLink.s("token"), folderLink.s("token")

	// Simulate completed HEVC metadata only for v1. Neither the name nor the file ID identifies a codec.
	d.rows("insert into media_metadata(version_id,file_id,blob_id,video_codec) select id,file,blob,'hevc' from versions where id=$1", v1ID)

	// 1. Both logged-in playback and public file/folder listings & playback expose v1 versionId.
	pb1 := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fileID+"/playback", cookie, nil, nil))
	if pb1.s("versionId") != v1ID {
		t.Fatalf("logged-in playback v1 versionId=%q want %q", pb1.s("versionId"), v1ID)
	}
	playURL1 := pb1.s("url")
	if r := callDrive("HEAD", playURL1, cookie, nil, nil); r.Code != 200 {
		t.Fatalf("v1 HEAD preview failed: %d", r.Code)
	}

	pubFile1 := decodeJSON(t, callDrive("GET", "/api/v1/public/"+fileTok, "", nil, nil))
	if M(pubFile1["file"].(map[string]any)).s("versionId") != v1ID {
		t.Fatalf("public file v1 versionId mismatch: %v", pubFile1["file"])
	}
	pubFolder1 := decodeJSON(t, callDrive("GET", "/api/v1/public/"+folderTok, "", nil, nil))
	if items, _ := pubFolder1["items"].([]any); len(items) != 1 || M(items[0].(map[string]any)).s("versionId") != v1ID {
		t.Fatalf("public folder item v1 versionId mismatch: %v", pubFolder1["items"])
	}
	pubPB1 := decodeJSON(t, callDrive("GET", "/api/v1/public/"+fileTok+"/playback", "", nil, nil))
	if pubPB1.s("versionId") != v1ID {
		t.Fatalf("public playback v1 versionId=%q want %q", pubPB1.s("versionId"), v1ID)
	}
	pubPlayURL1 := pubPB1.s("url")
	folderPB := decodeJSON(t, callDrive("GET", "/api/v1/public/"+folderTok+"/playback?fileId="+url.QueryEscape(fileID), "", nil, nil))
	if pb1.s("directVideoCodec") != "hevc" || pubPB1.s("directVideoCodec") != "hevc" || folderPB.s("directVideoCodec") != "hevc" {
		t.Fatal("expected HEVC hint for the same direct version in private and public playback")
	}
	converted := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fileID+"/playback?mode=transcode", cookie, nil, nil))
	if converted.s("versionId") != v1ID || converted["directVideoCodec"] != nil {
		t.Fatal("converted playback must not advertise the source codec")
	}

	// 2. Replace same file with a shorter v2: old v1 tickets fail with 403 ticket_expired,
	// current playback & public listings advance to v2, while pinned historical ?versionId=v1 stays on v1.
	v2Bytes := bytes.Repeat([]byte("B"), 512)
	upBody2, upCT2 := multipartBody(t, folderID, "demo.mp4", v2Bytes)
	up2 := callDrive("POST", "/api/v1/files?conflict=overwrite", cookie, upBody2, map[string]string{"Content-Type": upCT2})
	if up2.Code != 200 {
		t.Fatalf("upload shorter v2: %d %s", up2.Code, up2.Body.String())
	}
	v2ID := decodeJSON(t, up2).s("versionId")
	if v2ID == "" || v2ID == v1ID {
		t.Fatalf("expected distinct v2 versionId, got v1=%q v2=%q", v1ID, v2ID)
	}

	if r := callDrive("HEAD", playURL1, cookie, nil, nil); r.Code != 403 || r.Header().Get("X-Playback-Error") != "ticket_expired" {
		t.Fatalf("stale v1 logged-in ticket expected 403 ticket_expired, got %d %q", r.Code, r.Header().Get("X-Playback-Error"))
	}
	if r := callDrive("HEAD", pubPlayURL1, "", nil, nil); r.Code != 403 || r.Header().Get("X-Playback-Error") != "ticket_expired" {
		t.Fatalf("stale v1 public ticket expected 403 ticket_expired, got %d %q", r.Code, r.Header().Get("X-Playback-Error"))
	}

	pb2 := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fileID+"/playback", cookie, nil, nil))
	if pb2.s("versionId") != v2ID {
		t.Fatalf("renewed logged-in playback expected v2 %q, got %q", v2ID, pb2.s("versionId"))
	}
	if r := callDrive("GET", pb2.s("url"), cookie, nil, nil); r.Code != 200 || r.Body.Len() != len(v2Bytes) {
		t.Fatalf("v2 playback body mismatch: code=%d len=%d", r.Code, r.Body.Len())
	}

	pinnedPB1 := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fileID+"/playback?versionId="+url.QueryEscape(v1ID), cookie, nil, nil))
	if pinnedPB1.s("versionId") != v1ID {
		t.Fatalf("pinned historical playback expected v1 %q, got %q", v1ID, pinnedPB1.s("versionId"))
	}
	if r := callDrive("GET", pinnedPB1.s("url"), cookie, nil, nil); r.Code != 200 || r.Body.Len() != len(v1Bytes) {
		t.Fatalf("pinned historical playback body mismatch: code=%d len=%d", r.Code, r.Body.Len())
	}

	pubFile2 := decodeJSON(t, callDrive("GET", "/api/v1/public/"+fileTok, "", nil, nil))
	if M(pubFile2["file"].(map[string]any)).s("versionId") != v2ID {
		t.Fatalf("public file v2 versionId mismatch: %v", pubFile2["file"])
	}
	pubFolder2 := decodeJSON(t, callDrive("GET", "/api/v1/public/"+folderTok, "", nil, nil))
	if items, _ := pubFolder2["items"].([]any); len(items) != 1 || M(items[0].(map[string]any)).s("versionId") != v2ID {
		t.Fatalf("public folder item v2 versionId mismatch: %v", pubFolder2["items"])
	}
	pubPB2 := decodeJSON(t, callDrive("GET", "/api/v1/public/"+fileTok+"/playback", "", nil, nil))
	if pinnedPB1.s("directVideoCodec") != "hevc" || pb2["directVideoCodec"] != nil || pubPB2["directVideoCodec"] != nil {
		t.Fatal("only pinned v1 may retain the HEVC hint while v2 is unprobed")
	}
	if pubPB2.s("versionId") != v2ID {
		t.Fatalf("public playback v2 versionId=%q want %q", pubPB2.s("versionId"), v2ID)
	}
	if r := callDrive("GET", pubPB2.s("url"), "", nil, nil); r.Code != 200 || r.Body.Len() != len(v2Bytes) {
		t.Fatalf("public v2 playback body mismatch: code=%d len=%d", r.Code, r.Body.Len())
	}
}

func TestMediaCacheOverBudgetOversizedAndPostPlaybackReclaim(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	cachePrunePending.Store(false)
	defer cachePrunePending.Store(false)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	superCookie := seedUserSession(d, "mcov-admin", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "mcov-user", "user", 64<<20)

	// Set media.cacheBytes = 1000 B with transcode & office enabled.
	medGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", superCookie, nil, nil))
	if r := callDrive("PATCH", "/api/v1/admin/settings/media", superCookie, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"transcode":true,"office":true,"height":720,"cacheBytes":1000}}`, int(medGet.n("version")))), jsonHdr); r.Code != 200 {
		t.Fatalf("patch media settings: %d %s", r.Code, r.Body.String())
	}

	upload := func(name string, content []byte) M {
		body, ct := multipartBody(t, "", name, content)
		rec := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}

	keepFile := upload("keep.mp4", []byte("keep-source"))
	bigTransFile := upload("big.mp4", []byte("big-transcode-source"))
	bigDocFile := upload("big.docx", []byte("PK\x03\x04synthetic-docx"))
	oldPlayFile := upload("old.mp4", []byte("old-playing-source"))
	newPlayFile := upload("new.mp4", []byte("new-playing-source"))

	rowByID := func(fid string) M {
		return require(d.one("select id,name,kind,size,hash,blob,pool,version_id \"versionId\" from tree where id=$1", fid))
	}
	keepRow := rowByID(keepFile.s("id"))
	bigTransRow := rowByID(bigTransFile.s("id"))
	oldRow := rowByID(oldPlayFile.s("id"))
	newRow := rowByID(newPlayFile.s("id"))

	derivDir := ensureDefaultDerivativesDir()
	keepName := digest(keepRow.s("hash")+"transcode720") + ".mp4"
	keepPath := filepath.Join(derivDir, keepName)
	if err := os.WriteFile(keepPath, bytes.Repeat([]byte("K"), 400), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. Single background transcode output > cacheBytes (1500 > 1000) fails cleanly, cleans tmp, preserves existing cache.
	if r := callDrive("GET", "/api/v1/files/"+bigTransFile.s("id")+"/preview?mode=transcode", userCookie, nil, nil); r.Code != 503 {
		t.Fatalf("queue oversized transcode expected 503, got %d %s", r.Code, r.Body.String())
	}
	origTrans := transcodeRunner
	defer func() { transcodeRunner = origTrans }()
	var oversizeTmp string
	transcodeRunner = func(ctx context.Context, input, output, mode string, height int64) {
		oversizeTmp = output
		if err := os.WriteFile(output, bytes.Repeat([]byte("X"), 1500), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if !runOneTranscodeJob(d) {
		t.Fatal("expected runOneTranscodeJob to execute oversized transcode")
	}
	bigTransName := digest(bigTransRow.s("hash")+"transcode720") + ".mp4"
	if exists(filepath.Join(derivDir, bigTransName)) || (oversizeTmp != "" && exists(oversizeTmp)) {
		t.Fatalf("oversized transcode must not publish or leak tmp: target=%v tmp=%q", exists(filepath.Join(derivDir, bigTransName)), oversizeTmp)
	}
	if job := d.one("select status,error from jobs where kind='transcode' and source=$1", bigTransRow.s("blob")); job == nil || job.s("status") != "failed" || !strings.Contains(job.s("error"), "预览缓存上限") {
		t.Fatalf("oversized transcode job expected failed with cache limit message, got %v", job)
	}
	if !exists(keepPath) {
		t.Fatal("rejected oversized transcode must not evict existing valid cache")
	}

	// 2. Single on-demand c.derived output > cacheBytes (1500 > 1000) returns 413, cleans tmp, preserves existing cache.
	origProbe := probeOfficeEnv
	origOfficeRun := runOfficeCommand
	defer func() {
		probeOfficeEnv = origProbe
		runOfficeCommand = origOfficeRun
	}()
	probeOfficeEnv = func() officeEnvProbe {
		return officeEnvProbe{goos: "linux", euid: 999, sofficeExists: true, bwrapPath: true, prlimitPath: true, usernsState: "unverified"}
	}
	runOfficeCommand = func(ctx context.Context, args []string) error {
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "--bind" && i+2 < len(args) && args[i+2] == "/out" {
				pdf := append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte("P"), 1491)...)
				return os.WriteFile(filepath.Join(args[i+1], "source.pdf"), pdf, 0600)
			}
		}
		return errors.New("missing /out bind")
	}
	if r := callDrive("GET", "/api/v1/files/"+bigDocFile.s("id")+"/preview", userCookie, nil, nil); r.Code != 413 || !strings.Contains(r.Body.String(), `"conversion"`) {
		t.Fatalf("oversized on-demand derived expected 413 conversion, got %d %s", r.Code, r.Body.String())
	}
	if !exists(keepPath) {
		t.Fatal("rejected oversized derived output must not evict existing valid cache")
	}
	_ = os.Remove(keepPath)

	// 3. Active playing files fill cache > budget (600 + 600 = 1200 > 1000): both preserved while active,
	// admin usage accurately reports cached bytes, in-use bytes, temp bytes, and unrecognized bytes.
	oldName := digest(oldRow.s("hash")+"transcode720") + ".mp4"
	newName := digest(newRow.s("hash")+"transcode720") + ".mp4"
	oldPath := filepath.Join(derivDir, oldName)
	newPath := filepath.Join(derivDir, newName)
	if err := os.WriteFile(oldPath, bytes.Repeat([]byte("O"), 600), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, bytes.Repeat([]byte("N"), 600), 0600); err != nil {
		t.Fatal(err)
	}
	tOld := time.Now().Add(-10 * time.Minute)
	tNew := time.Now().Add(-1 * time.Minute)
	_ = os.Chtimes(oldPath, tOld, tOld)
	_ = os.Chtimes(newPath, tNew, tNew)

	tmpDir := filepath.Join(derivDir, "tmp-active-test")
	if err := os.MkdirAll(tmpDir, 0700); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)
	if err := os.WriteFile(filepath.Join(tmpDir, "work.bin"), bytes.Repeat([]byte("T"), 123), 0600); err != nil {
		t.Fatal(err)
	}
	otherPath := filepath.Join(derivDir, "notes.txt")
	if err := os.WriteFile(otherPath, bytes.Repeat([]byte("Z"), 45), 0600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(otherPath)

	// Hold old.mp4 via c.derived (real playback stream path) and new.mp4 via shared lock + use count.
	reqOld := &request{
		db:     d,
		r:      httptest.NewRequest("GET", "/api/v1/files/"+oldPlayFile.s("id")+"/preview?mode=transcode", nil),
		w:      httptest.NewRecorder(),
		method: "GET",
		status: 200,
		uid:    "mcov-user",
		sid:    "mcov-sid",
		role:   "user",
	}
	reqOld.derived(oldRow, d.open(oldRow), "transcode", ".mp4", "video/mp4", d.settings("media"))
	// Reset oldPath mtime older than newPath so old.mp4 is deterministically the LRU candidate.
	_ = os.Chtimes(oldPath, tOld, tOld)

	relNewUse := acquireDerivativeUse(newName)
	newFH, err := openDerivativeShared(newPath)
	if err != nil {
		relNewUse()
		t.Fatal(err)
	}
	newClosed := false
	releaseNew := func() {
		if !newClosed {
			newClosed = true
			_ = newFH.Close()
			relNewUse()
		}
	}
	defer releaseNew()

	cachePrune(derivDir, 1000)
	if !exists(oldPath) || !exists(newPath) || !cachePrunePending.Load() {
		t.Fatalf("active files must survive over-budget prune and arm pending reclaim: old=%v new=%v pending=%v", exists(oldPath), exists(newPath), cachePrunePending.Load())
	}

	usageOver := decodeJSON(t, callDrive("GET", "/api/v1/admin/media/cache", superCookie, nil, nil))
	if usageOver.n("totalBytes") != 1200 || usageOver.n("totalFiles") != 2 || usageOver.n("inUseBytes") != 1200 || usageOver.n("inUseFiles") != 2 || !usageOver.b("overBudget") || usageOver.n("activeTempCount") != 1 || usageOver.n("activeTempBytes") != 123 || usageOver.n("otherFiles") != 1 || usageOver.n("otherBytes") != 45 {
		t.Fatalf("admin cache usage mismatch while active over-budget: %v", usageOver)
	}

	// 4. Finish old.mp4 playback -> post-release hook automatically reclaims idle old.mp4 while preserving active new.mp4.
	for i := len(reqOld.onExit) - 1; i >= 0; i-- {
		reqOld.onExit[i]()
	}
	if exists(oldPath) || !exists(newPath) || cachePrunePending.Load() {
		t.Fatalf("post-playback release must reclaim idle old.mp4 and keep active new.mp4: old=%v new=%v pending=%v", exists(oldPath), exists(newPath), cachePrunePending.Load())
	}
	usageAfterOld := decodeJSON(t, callDrive("GET", "/api/v1/admin/media/cache", superCookie, nil, nil))
	if usageAfterOld.n("totalBytes") != 600 || usageAfterOld.n("totalFiles") != 1 || usageAfterOld.n("inUseBytes") != 600 || usageAfterOld.n("inUseFiles") != 1 || usageAfterOld.b("overBudget") {
		t.Fatalf("admin cache usage mismatch after old.mp4 release: %v", usageAfterOld)
	}

	// 5. Admin lowers cacheBytes to 300 while new.mp4 (600 B) is active -> preserved while playing;
	// read-only default pool refuses deletion; once writable and playback ends, worker path reclaims it to 0 B.
	medGet2 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", superCookie, nil, nil))
	if r := callDrive("PATCH", "/api/v1/admin/settings/media", superCookie, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"transcode":true,"office":true,"height":720,"cacheBytes":300}}`, int(medGet2.n("version")))), jsonHdr); r.Code != 200 {
		t.Fatalf("lower cacheBytes: %d %s", r.Code, r.Body.String())
	}
	if !exists(newPath) || !cachePrunePending.Load() {
		t.Fatalf("lowering cacheBytes must keep active new.mp4 and arm pending reclaim: new=%v pending=%v", exists(newPath), cachePrunePending.Load())
	}
	releaseNew()
	d.rows("update pools set status='readonly' where id='default'")
	d.pruneMediaCacheIfWritable()
	if !exists(newPath) {
		t.Fatal("read-only default pool must never delete cached derivatives during prune")
	}
	d.rows("update pools set status='active' where id='default'")
	d.pruneMediaCacheIfWritable()
	if exists(newPath) || cachePrunePending.Load() {
		t.Fatalf("writable worker prune after release must reclaim idle new.mp4: exists=%v pending=%v", exists(newPath), cachePrunePending.Load())
	}
	usageFinal := decodeJSON(t, callDrive("GET", "/api/v1/admin/media/cache", superCookie, nil, nil))
	if usageFinal.n("totalBytes") != 0 || usageFinal.n("totalFiles") != 0 || usageFinal.b("overBudget") {
		t.Fatalf("final admin cache usage expected 0 B, got %v", usageFinal)
	}
}

func TestMediaCacheCategoryLimitsNinetyPercentAndLegacyCompat(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	cachePrunePending.Store(false)
	defer cachePrunePending.Store(false)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	superCookie := seedUserSession(d, "mc90-admin", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "mc90-user", "user", 64<<20)

	// 1. Legacy settings row (missing 4 category keys) exposes MED-09 defaults while preserving old cacheBytes.
	d.rows(`update settings set vals='{"transcode":false,"office":true,"cacheBytes":1000,"height":720}'::jsonb where section='media'`)
	medLeg := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", superCookie, nil, nil))
	legVals := M(medLeg["values"].(map[string]any))
	if legVals.n("cacheBytes") != 1000 || legVals.n("thumbnailCacheBytes") != defaultThumbnailCacheBytes || legVals.n("officeCacheBytes") != defaultOfficeCacheBytes || legVals.n("hlsCacheBytes") != defaultHLSCacheBytes || legVals.n("tmpCacheBytes") != defaultTmpCacheBytes {
		t.Fatalf("legacy media defaults mismatch: %v", legVals)
	}

	derivDir := ensureDefaultDerivativesDir()
	mkFile := func(name string, sz int, age time.Duration) string {
		p := filepath.Join(derivDir, name)
		if err := os.WriteFile(p, bytes.Repeat([]byte("D"), sz), 0600); err != nil {
			t.Fatal(err)
		}
		ts := time.Now().Add(-age)
		_ = os.Chtimes(p, ts, ts)
		return p
	}

	// Legacy global 90% cap (900 B) MUST NOT be relaxed by larger 30/30/100 GB category defaults.
	legThumb := mkFile(digest("leg-thumb")+".jpg", 500, 15*time.Minute)
	legOffice := mkFile(digest("leg-office")+".pdf", 500, 5*time.Minute)
	d.pruneMediaCacheIfWritable()
	if exists(legThumb) || !exists(legOffice) {
		t.Fatalf("legacy cacheBytes=1000 (90%%=900) must evict oldest thumb and keep newer office: thumb=%v office=%v", exists(legThumb), exists(legOffice))
	}
	_ = os.Remove(legOffice)

	// 2. Configure explicit 4-category limits (1000 B each -> 90% trigger = 900 B) with generous total cacheBytes=10000.
	if r := callDrive("PATCH", "/api/v1/admin/settings/media", superCookie, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"values":{"transcode":false,"office":true,"height":720,"cacheBytes":10000,"thumbnailCacheBytes":1000,"officeCacheBytes":1000,"hlsCacheBytes":1000,"tmpCacheBytes":1000}}`,
		int(medLeg.n("version")))), jsonHdr); r.Code != 200 {
		t.Fatalf("patch 4-category limits: %d %s", r.Code, r.Body.String())
	}

	// Exact 90% boundary (office = 450 + 450 = 900 <= 900) MUST NOT evict anything.
	offA := mkFile(digest("off-a")+".pdf", 450, 20*time.Minute)
	offB := mkFile(digest("off-b")+".pdf", 450, 10*time.Minute)
	oldThumb := mkFile(digest("old-thumb")+".jpg", 400, 60*time.Minute)
	hlsStem := digest("old-hls")
	hlsM3U8 := mkFile(hlsStem+".m3u8", 100, 50*time.Minute)
	hlsTS := mkFile(hlsStem+".ts", 300, 50*time.Minute)
	medMP4 := mkFile(digest("med-mp4")+".mp4", 300, 5*time.Minute)

	d.pruneMediaCacheIfWritable()
	if !exists(offA) || !exists(offB) || !exists(oldThumb) || !exists(hlsM3U8) || !exists(hlsTS) || !exists(medMP4) {
		t.Fatalf("exact 90%% boundary must not evict any file")
	}

	// Push office to 1000 B (> 900 B): evicts ONLY oldest office (offA, 450 B) -> stops at 550 B <= 900 B;
	// older thumbnail (-60m) and older HLS (-50m) in other categories MUST remain untouched.
	offC := mkFile(digest("off-c")+".pdf", 100, 1*time.Minute)
	d.pruneMediaCacheIfWritable()
	if exists(offA) || !exists(offB) || !exists(offC) {
		t.Fatalf("office >90%% must minimally evict only oldest offA: offA=%v offB=%v offC=%v", exists(offA), exists(offB), exists(offC))
	}
	if !exists(oldThumb) || !exists(hlsM3U8) || !exists(hlsTS) || !exists(medMP4) {
		t.Fatalf("office eviction must never delete other categories: thumb=%v hls=%v/%v mp4=%v", exists(oldThumb), exists(hlsM3U8), exists(hlsTS), exists(medMP4))
	}

	// 3. HLS + media share hlsCacheBytes (1000 B, 90% = 900 B); active HLS pair is protected while idle media.mp4 is evicted.
	relHLS := acquireDerivativeUse(hlsStem+".m3u8", hlsStem+".ts")
	hlsFH, err := openDerivativeShared(hlsTS)
	if err != nil {
		relHLS()
		t.Fatal(err)
	}
	defer func() {
		_ = hlsFH.Close()
		relHLS()
	}()
	medMP4New := mkFile(digest("med-mp4-new")+".mp4", 300, 30*time.Second)
	// hls bucket = old_hls(400, active) + medMP4(300, -5m) + medMP4New(300, -30s) = 1000 > 900.
	d.pruneMediaCacheIfWritable()
	if !exists(hlsM3U8) || !exists(hlsTS) || exists(medMP4) || !exists(medMP4New) {
		t.Fatalf("hls >90%% must protect active pair and evict idle medMP4: m3u8=%v ts=%v oldMP4=%v newMP4=%v", exists(hlsM3U8), exists(hlsTS), exists(medMP4), exists(medMP4New))
	}

	// 4. Both A7 (/admin/media/cache) and A11 (/admin/hardware) report exact matching 4-bucket occupancy.
	checkBuckets := func(label string, usage M) {
		t.Helper()
		buckets := M(usage["buckets"].(map[string]any))
		bThumb := M(buckets["thumbnail"].(map[string]any))
		bOff := M(buckets["office"].(map[string]any))
		bHLS := M(buckets["hls"].(map[string]any))
		bTmp := M(buckets["tmp"].(map[string]any))
		if bThumb.n("bytes") != 400 || bThumb.n("limit") != 1000 || bThumb.n("triggerBytes") != 900 {
			t.Fatalf("%s thumbnail bucket mismatch: %v", label, bThumb)
		}
		if bOff.n("bytes") != 550 || bOff.n("limit") != 1000 || bOff.n("triggerBytes") != 900 {
			t.Fatalf("%s office bucket mismatch: %v", label, bOff)
		}
		if bHLS.n("bytes") != 700 || bHLS.n("hlsBytes") != 400 || bHLS.n("mediaBytes") != 300 || bHLS.n("inUseBytes") != 400 || bHLS.n("limit") != 1000 || bHLS.n("triggerBytes") != 900 {
			t.Fatalf("%s hls bucket mismatch: %v", label, bHLS)
		}
		if bTmp.n("limit") != 1000 || bTmp.n("triggerBytes") != 900 {
			t.Fatalf("%s tmp bucket mismatch: %v", label, bTmp)
		}
	}
	checkBuckets("A7 /admin/media/cache", decodeJSON(t, callDrive("GET", "/api/v1/admin/media/cache", superCookie, nil, nil)))
	hwResp := decodeJSON(t, callDrive("GET", "/api/v1/admin/hardware", superCookie, nil, nil))
	checkBuckets("A11 /admin/hardware", M(hwResp["cacheUsage"].(map[string]any)))

	// 5. tmp/ limit rejects single oversized temp output cleanly without evicting existing caches.
	medCur := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", superCookie, nil, nil))
	if r := callDrive("PATCH", "/api/v1/admin/settings/media", superCookie, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"values":{"transcode":false,"office":true,"height":720,"cacheBytes":10000,"thumbnailCacheBytes":10000,"officeCacheBytes":10000,"hlsCacheBytes":10000,"tmpCacheBytes":500}}`,
		int(medCur.n("version")))), jsonHdr); r.Code != 200 {
		t.Fatalf("patch tmp limit: %d %s", r.Code, r.Body.String())
	}
	body, ct := multipartBody(t, "", "tmp-cap.docx", []byte("PK\x03\x04tmp-test"))
	upRec := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
	if upRec.Code != 200 {
		t.Fatalf("upload tmp-cap.docx: %d %s", upRec.Code, upRec.Body.String())
	}
	docID := decodeJSON(t, upRec).s("id")

	origProbe := probeOfficeEnv
	origRun := runOfficeCommand
	defer func() {
		probeOfficeEnv = origProbe
		runOfficeCommand = origRun
	}()
	probeOfficeEnv = func() officeEnvProbe {
		return officeEnvProbe{goos: "linux", euid: 999, sofficeExists: true, bwrapPath: true, prlimitPath: true, usernsState: "unverified"}
	}
	runOfficeCommand = func(ctx context.Context, args []string) error {
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "--bind" && i+2 < len(args) && args[i+2] == "/out" {
				pdf := append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte("T"), 591)...)
				return os.WriteFile(filepath.Join(args[i+1], "source.pdf"), pdf, 0600)
			}
		}
		return errors.New("missing /out bind")
	}
	if r := callDrive("GET", "/api/v1/files/"+docID+"/preview", userCookie, nil, nil); r.Code != 413 || !strings.Contains(r.Body.String(), "tmp/") {
		t.Fatalf("output > tmpCacheBytes expected 413 mentioning tmp/, got %d %s", r.Code, r.Body.String())
	}
	if !exists(offB) || !exists(oldThumb) || !exists(hlsTS) {
		t.Fatal("tmp/ limit rejection must not touch existing caches")
	}
}

func TestConversionInFlightTempLimitAbortAndIsolation(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	cachePrunePending.Store(false)
	defer cachePrunePending.Store(false)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	superCookie := seedUserSession(d, "inflight-admin", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "inflight-user", "user", 64<<20)

	medCur := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", superCookie, nil, nil))
	if r := callDrive("PATCH", "/api/v1/admin/settings/media", superCookie, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"values":{"transcode":true,"office":true,"height":720,"cacheBytes":50000,"thumbnailCacheBytes":50000,"officeCacheBytes":50000,"hlsCacheBytes":50000,"tmpCacheBytes":1000}}`,
		int(medCur.n("version")))), jsonHdr); r.Code != 200 {
		t.Fatalf("patch media settings: %d %s", r.Code, r.Body.String())
	}

	derivDir := ensureDefaultDerivativesDir()
	keepCache := filepath.Join(derivDir, strings.Repeat("c", 64)+".mp4")
	if err := os.WriteFile(keepCache, bytes.Repeat([]byte("K"), 300), 0600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(keepCache)

	// Simulate another concurrent active task's HDD temp workspace (400 B -> 600 B headroom left of 1000 B).
	otherTaskDir := filepath.Join(derivDir, "tmp-other-active")
	if err := os.MkdirAll(otherTaskDir, 0700); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(otherTaskDir)
	otherFile := filepath.Join(otherTaskDir, "active.part")
	otherPayload := bytes.Repeat([]byte("A"), 400)
	if err := os.WriteFile(otherFile, otherPayload, 0600); err != nil {
		t.Fatal(err)
	}

	// Verify helper injects HDD TMPDIR so child processes never fall back to SSD /tmp.
	cmdCheck := commandWithTmpDir(context.Background(), otherTaskDir, "true")
	foundTmpDir := false
	for _, kv := range cmdCheck.Env {
		if kv == "TMPDIR="+otherTaskDir {
			foundTmpDir = true
			break
		}
	}
	if !foundTmpDir {
		t.Fatalf("commandWithTmpDir must set TMPDIR=%s, got env=%v", otherTaskDir, cmdCheck.Env)
	}

	upload := func(name string, payload []byte) M {
		body, ct := multipartBody(t, "", name, payload)
		rec := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	assertIsolated := func(stage string) {
		gotOther, err := os.ReadFile(otherFile)
		if err != nil || !bytes.Equal(gotOther, otherPayload) {
			t.Fatalf("%s must preserve other active task temp file: err=%v len=%d", stage, err, len(gotOther))
		}
		if !exists(keepCache) {
			t.Fatalf("%s must preserve existing published cache", stage)
		}
		entries, err := os.ReadDir(derivDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			name := e.Name()
			if name == filepath.Base(otherTaskDir) || name == filepath.Base(keepCache) {
				continue
			}
			if strings.HasPrefix(name, "tmp-") || strings.HasPrefix(name, ".src-") {
				t.Fatalf("%s leaked temp entry %q", stage, name)
			}
		}
	}

	origPoll := tempBudgetPollInterval
	tempBudgetPollInterval = 10 * time.Millisecond
	defer func() { tempBudgetPollInterval = origPoll }()

	// 1. Bounded source staging (packed blob 700 B > 600 B remaining HDD temp headroom) aborts cleanly.
	packedFile := upload("packed-over-tmp.bin", bytes.Repeat([]byte("S"), 700))
	packedRow := d.one("select id,pool,blob,hash,size from tree where id=$1", packedFile.s("id"))
	if d.one("select blob from pack_entries where pool='default' and blob=$1", packedRow.s("blob")) == nil {
		t.Fatalf("expected small file in pack_entries: %v", packedRow)
	}
	var gotDetail problemDetail
	var gotDetailOK bool
	func() {
		defer func() {
			if x := recover(); x != nil {
				gotDetail, gotDetailOK = x.(problemDetail)
			}
		}()
		_, clean := d.materialize(packedRow)
		clean()
	}()
	if !gotDetailOK || gotDetail.status != 413 || gotDetail.code != "conversion" || gotDetail.extra.s("reason") != "tmp_limit_exceeded" || gotDetail.extra.n("limitBytes") != 1000 || !strings.Contains(gotDetail.msg, "tmp/") {
		t.Fatalf("materialize > tmp headroom expected 413 tmp_limit_exceeded, got ok=%v detail=%+v", gotDetailOK, gotDetail)
	}
	// Also verify mid-stream bounded copy stops immediately at headroom+1 rather than copying a full large stream.
	streamProbe, err := os.CreateTemp(derivDir, ".src-*")
	if err != nil {
		t.Fatal(err)
	}
	streamProbePath := streamProbe.Name()
	streamN, streamHit, streamErr := copyWithinTempBudget(streamProbe, bytes.NewReader(bytes.Repeat([]byte("Q"), 5000)), derivDir, 1000, 600)
	_ = streamProbe.Close()
	_ = os.Remove(streamProbePath)
	if streamErr != nil || (!streamHit && streamN <= 600) || streamN > 601 {
		t.Fatalf("copyWithinTempBudget must stop promptly at headroom+1 (<=601), got n=%d hit=%v err=%v", streamN, streamHit, streamErr)
	}
	assertIsolated("materialize")

	// 2. Growing background transcode is aborted mid-flight before finishing, cleans only its own HDD work dir + .src-*,
	// preserves other active task & cache, and exposes structured tmp_limit_exceeded to both preview and admin jobs.
	vidFile := upload("grow-transcode.mkv", bytes.Repeat([]byte("V"), 50))
	vidRow := d.one("select id,pool,blob,hash,size from tree where id=$1", vidFile.s("id"))
	if r := callDrive("GET", "/api/v1/files/"+vidFile.s("id")+"/preview?mode=transcode", userCookie, nil, nil); r.Code != 503 {
		t.Fatalf("queue transcode expected 503, got %d %s", r.Code, r.Body.String())
	}
	origTrans := transcodeRunner
	defer func() { transcodeRunner = origTrans }()
	var transWorkDir string
	abortedTrans := false
	transChunks := 0
	transcodeRunner = func(ctx context.Context, input, output, mode string, height int64) {
		transWorkDir = filepath.Dir(output)
		if filepath.Dir(transWorkDir) != derivDir || !strings.HasPrefix(filepath.Base(transWorkDir), "tmp-") {
			t.Fatalf("transcode output must stay in HDD derivatives/tmp-*, got %q", output)
		}
		fOut, err := os.OpenFile(output, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer fOut.Close()
		for i := 0; i < 60; i++ {
			select {
			case <-ctx.Done():
				abortedTrans = true
				return
			default:
			}
			if _, err := fOut.Write(bytes.Repeat([]byte("G"), 200)); err != nil {
				t.Fatal(err)
			}
			transChunks++
			select {
			case <-ctx.Done():
				abortedTrans = true
				return
			case <-time.After(25 * time.Millisecond):
			}
		}
	}
	if !runOneTranscodeJob(d) {
		t.Fatal("expected runOneTranscodeJob to pick queued transcode job")
	}
	if !abortedTrans || transChunks >= 40 {
		t.Fatalf("expected transcode to abort mid-flight well before 60 chunks, aborted=%v chunks=%d", abortedTrans, transChunks)
	}
	if exists(transWorkDir) || exists(filepath.Join(derivDir, digest(vidRow.s("hash")+"transcode720")+".mp4")) {
		t.Fatalf("aborted transcode leaked work dir or published derivative: work=%q", transWorkDir)
	}
	assertIsolated("in-flight transcode")

	prevFail := callDrive("GET", "/api/v1/files/"+vidFile.s("id")+"/preview?mode=transcode", userCookie, nil, nil)
	prevBody := decodeJSON(t, prevFail)
	if prevFail.Code != 503 || prevBody.s("code") != "transcoding" || prevBody.s("status") != "failed" || prevBody.s("jobErrorReason") != "tmp_limit_exceeded" || !strings.Contains(prevBody.s("jobError"), "tmp/") {
		t.Fatalf("preview failed transcode expected jobErrorReason=tmp_limit_exceeded, got %d %v", prevFail.Code, prevBody)
	}
	jobsResp := decodeJSON(t, callDrive("GET", "/api/v1/admin/jobs", superCookie, nil, nil))
	foundJobReason := ""
	for _, raw := range jobsResp["items"].([]any) {
		jm := M(raw.(map[string]any))
		if jm.s("kind") == "transcode" && jm.s("source") == vidRow.s("blob") {
			foundJobReason = jm.s("errorReason")
		}
	}
	if foundJobReason != "tmp_limit_exceeded" {
		t.Fatalf("GET /admin/jobs expected errorReason=tmp_limit_exceeded, got %q", foundJobReason)
	}

	// 3. Growing Office preview is aborted mid-flight with capped prlimit --fsize and structured 413 tmp_limit_exceeded.
	docFile := upload("grow-office.docx", []byte("PK\x03\x04tiny-doc-payload"))
	origProbe := probeOfficeEnv
	origOfficeRun := runOfficeCommand
	defer func() {
		probeOfficeEnv = origProbe
		runOfficeCommand = origOfficeRun
	}()
	probeOfficeEnv = func() officeEnvProbe {
		return officeEnvProbe{goos: "linux", euid: 999, sofficeExists: true, bwrapPath: true, prlimitPath: true, usernsState: "unverified"}
	}
	abortedOffice := false
	officeChunks := 0
	var seenFsize int64
	runOfficeCommand = func(ctx context.Context, args []string) error {
		outDir := ""
		for i := 0; i < len(args); i++ {
			if strings.HasPrefix(args[i], "--fsize=") {
				seenFsize, _ = strconv.ParseInt(strings.TrimPrefix(args[i], "--fsize="), 10, 64)
			}
			if args[i] == "--bind" && i+2 < len(args) && args[i+2] == "/out" {
				outDir = args[i+1]
			}
		}
		if outDir == "" || filepath.Dir(filepath.Dir(outDir)) != derivDir {
			t.Fatalf("office /out bind must stay under HDD derivatives/tmp-*, got %q", outDir)
		}
		fOut, err := os.OpenFile(filepath.Join(outDir, "source.pdf"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			return err
		}
		defer fOut.Close()
		if _, err := fOut.Write([]byte("%PDF-1.7\n")); err != nil {
			return err
		}
		for i := 0; i < 60; i++ {
			select {
			case <-ctx.Done():
				abortedOffice = true
				return ctx.Err()
			default:
			}
			if _, err := fOut.Write(bytes.Repeat([]byte("P"), 200)); err != nil {
				return err
			}
			officeChunks++
			select {
			case <-ctx.Done():
				abortedOffice = true
				return ctx.Err()
			case <-time.After(25 * time.Millisecond):
			}
		}
		return nil
	}
	offRec := callDrive("GET", "/api/v1/files/"+docFile.s("id")+"/preview", userCookie, nil, nil)
	offBody := decodeJSON(t, offRec)
	if offRec.Code != 413 || offBody.s("code") != "conversion" || offBody.s("reason") != "tmp_limit_exceeded" || offBody.n("limitBytes") != 1000 || !strings.Contains(offBody.s("message"), "tmp/") {
		t.Fatalf("in-flight oversized office preview expected 413 tmp_limit_exceeded, got %d %v", offRec.Code, offBody)
	}
	if !abortedOffice || officeChunks >= 40 {
		t.Fatalf("expected office conversion to abort mid-flight well before 60 chunks, aborted=%v chunks=%d", abortedOffice, officeChunks)
	}
	if seenFsize <= 0 || seenFsize > 1000+65536 {
		t.Fatalf("expected prlimit --fsize capped near remaining tmp headroom, got %d", seenFsize)
	}
	assertIsolated("in-flight office")
}

func TestBundleQueueDisconnectHandoffAuthAndPublic(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	cookieSuper := seedUserSession(d, "bq-super", "superadmin", 64<<20)
	cookieU1 := seedUserSession(d, "bq-u1", "user", 64<<20)
	cookieU2 := seedUserSession(d, "bq-u2", "user", 64<<20)
	cookieU3 := seedUserSession(d, "bq-u3", "user", 64<<20)

	mkFolderWithFiles := func(cookie, folderName string, payloadA, payloadB []byte) (dirID, fileAID string) {
		fr := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":"","name":%q}`, folderName)), jsonHdr)
		if fr.Code != 200 {
			t.Fatalf("create folder %s: %d %s", folderName, fr.Code, fr.Body.String())
		}
		dirID = decodeJSON(t, fr).s("id")
		for idx, item := range []struct {
			name string
			data []byte
		}{{"a.bin", payloadA}, {"b.bin", payloadB}} {
			body, ct := multipartBody(t, dirID, item.name, item.data)
			up := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
			if up.Code != 200 {
				t.Fatalf("upload %s/%s: %d %s", folderName, item.name, up.Code, up.Body.String())
			}
			if idx == 0 {
				fileAID = decodeJSON(t, up).s("id")
			}
		}
		return dirID, fileAID
	}

	dir1, u1FileA := mkFolderWithFiles(cookieU1, "auth-pack-1", bytes.Repeat([]byte("1"), 65536), bytes.Repeat([]byte("2"), 65536))
	dir2, _ := mkFolderWithFiles(cookieU2, "auth-pack-2", []byte("u2-alpha"), []byte("u2-beta"))
	dir3, _ := mkFolderWithFiles(cookieU3, "auth-pack-3", []byte("u3-alpha"), []byte("u3-beta"))

	mkLink := func(capCount int) (string, string) {
		body := fmt.Sprintf(`{"fileId":%q}`, dir1)
		if capCount > 0 {
			body = fmt.Sprintf(`{"fileId":%q,"maxDownloads":%d}`, dir1, capCount)
		}
		r := callDrive("POST", "/api/v1/links", cookieU1, strings.NewReader(body), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("create link: %d %s", r.Code, r.Body.String())
		}
		m := decodeJSON(t, r)
		return m.s("id"), m.s("token")
	}
	setSpeed := func(bps int64) {
		cur := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))
		r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"bytesPerSecond":%d}}`, int(cur.n("version")), bps)), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("set bytesPerSecond=%d: %d %s", bps, r.Code, r.Body.String())
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	origOrigin := os.Getenv("DRIVE_ORIGIN")
	_ = os.Setenv("DRIVE_ORIGIN", srv.URL)
	defer os.Setenv("DRIVE_ORIGIN", origOrigin)

	type streamOut struct {
		status int
		body   []byte
	}
	startHTTPStream := func(reqPath, cookie string) (context.CancelFunc, <-chan streamOut) {
		ctx, cancel := context.WithCancel(context.Background())
		out := make(chan streamOut, 1)
		go func() {
			defer close(out)
			req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+reqPath, nil)
			if err != nil {
				return
			}
			if cookie != "" {
				req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			var buf bytes.Buffer
			_, _ = io.Copy(&buf, resp.Body)
			resp.Body.Close()
			out <- streamOut{status: resp.StatusCode, body: buf.Bytes()}
		}()
		return cancel, out
	}
	httpGetSync := func(reqPath, cookie string) (int, []byte) {
		req, err := http.NewRequest("GET", srv.URL+reqPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", reqPath, err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read %s: %v", reqPath, err)
		}
		return resp.StatusCode, b
	}
	waitBundleState := func(wantActive, wantQueued int) {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			bundleMu.Lock()
			a, q := bundleActive, len(bundleQueue)
			bundleMu.Unlock()
			if a == wantActive && q == wantQueued {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		bundleMu.Lock()
		a, q := bundleActive, len(bundleQueue)
		bundleMu.Unlock()
		t.Fatalf("bundle state mismatch: got active=%d queued=%d, want active=%d queued=%d", a, q, wantActive, wantQueued)
	}
	waitSSE := func(ch <-chan testSSEFrame, want string) M {
		deadline := time.After(4 * time.Second)
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					t.Fatalf("SSE closed before %q", want)
				}
				if ev.event == want {
					return M(decode([]byte(ev.data)).(map[string]any))
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE event %q", want)
			}
		}
	}
	assertValidZIP := func(b []byte, label string) {
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatalf("%s expected valid ZIP, err=%v len=%d", label, err, len(b))
		}
		files := 0
		for _, zf := range zr.File {
			if !strings.HasSuffix(zf.Name, "/") {
				files++
			}
		}
		if files != 2 {
			t.Fatalf("%s expected 2 files in ZIP, got %d", label, files)
		}
	}
	linkCounts := func(lid string) (downloads, visits int64) {
		downloads = d.one("select downloads from links where id=$1", lid).n("downloads")
		visits = d.one("select count(*) n from visits where link=$1 and action='download'", lid).n("n")
		return downloads, visits
	}

	// Hook pauses only authenticated u1's active stream inside c.after() until client disconnects.
	origHook := beforeBundleFileCopy
	defer func() { beforeBundleFileCopy = origHook }()
	u1InStream := make(chan struct{}, 2)
	beforeBundleFileCopy = func(ctx context.Context, isPublic bool, fileID string) {
		if !isPublic && fileID == u1FileA {
			select {
			case u1InStream <- struct{}{}:
			default:
			}
			<-ctx.Done()
		}
	}

	idA, tokA := mkLink(0)
	idB, tokB := mkLink(0)
	idC, tokC := mkLink(1)
	idD, tokD := mkLink(1)
	idE, tokE := mkLink(0)
	idF, tokF := mkLink(0)

	waitDownloads := func(lid string, want int64) {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if dl, _ := linkCounts(lid); dl == want {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		dl, vis := linkCounts(lid)
		t.Fatalf("timed out waiting for link %s downloads=%d (got dl=%d vis=%d)", lid, want, dl, vis)
	}

	// Saturate all 3 global slots: 1 authenticated stream (u1) + 2 slow public streams (lA, lB).
	setSpeed(8192)
	cancelU1, doneU1 := startHTTPStream("/api/v1/files/"+dir1+"/download", cookieU1)
	select {
	case <-u1InStream:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for authenticated u1 stream to enter c.after")
	}
	cancelA, doneA := startHTTPStream("/api/v1/public/"+tokA+"/download", "")
	cancelB, doneB := startHTTPStream("/api/v1/public/"+tokB+"/download", "")
	defer func() {
		cancelU1()
		cancelA()
		cancelB()
		<-doneU1
		<-doneA
		<-doneB
	}()
	waitBundleState(3, 0)
	waitDownloads(idA, 1)
	waitDownloads(idB, 1)

	// 1. Active cancel & page-close while queued (auth SSE, public direct GET, auth SSE, public SSE):
	//    cancelling/closing pos 1 (u2 auth SSE) & pos 2 (lC public direct GET) shifts pos 3/4 -> pos 1/2 with 0 charges.
	chU2, respU2, cancelU2 := startSSEClient(t, srv.URL, "/api/v1/files/"+dir2+"/download?queue=1", cookieU2, "")
	defer cancelU2()
	if respU2.StatusCode != 200 {
		t.Fatalf("u2 auth SSE expected 200, got %d", respU2.StatusCode)
	}
	_ = waitSSE(chU2, "info")
	if q := waitSSE(chU2, "queue"); q.n("position") != 1 || q.n("queueLength") != 1 {
		t.Fatalf("u2 expected pos 1/1, got %v", q)
	}

	cancelDirectC, doneDirectC := startHTTPStream("/api/v1/public/"+tokC+"/download", "")
	defer cancelDirectC()
	waitBundleState(3, 2)

	chU3, respU3, cancelU3 := startSSEClient(t, srv.URL, "/api/v1/files/"+dir3+"/download?queue=1", cookieU3, "")
	defer cancelU3()
	if respU3.StatusCode != 200 {
		t.Fatalf("u3 auth SSE expected 200, got %d", respU3.StatusCode)
	}
	_ = waitSSE(chU3, "info")
	if q := waitSSE(chU3, "queue"); q.n("position") != 3 || q.n("queueLength") != 3 {
		t.Fatalf("u3 expected pos 3/3, got %v", q)
	}

	chD, respD, cancelD := startSSEClient(t, srv.URL, "/api/v1/public/"+tokD+"/download?queue=1", "", "")
	defer cancelD()
	if respD.StatusCode != 200 {
		t.Fatalf("lD public SSE expected 200, got %d", respD.StatusCode)
	}
	_ = waitSSE(chD, "info")
	if q := waitSSE(chD, "queue"); q.n("position") != 4 || q.n("queueLength") != 4 {
		t.Fatalf("lD expected pos 4/4, got %v", q)
	}

	// Disconnect u2 (auth SSE active cancel) and lC (public direct GET page-close while waiting).
	cancelU2()
	cancelDirectC()
	<-doneDirectC
	waitBundleState(3, 2)
	if dlC, visC := linkCounts(idC); dlC != 0 || visC != 0 {
		t.Fatalf("disconnected queued public direct GET lC must charge 0 downloads & 0 visits, got dl=%d vis=%d", dlC, visC)
	}
	// Drain queue position updates on u3 and lD until they reflect 1/2 and 2/2.
	waitPos := func(ch <-chan testSSEFrame, wantPos, wantLen int64, label string) {
		deadline := time.After(4 * time.Second)
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					t.Fatalf("%s SSE closed waiting for pos %d/%d", label, wantPos, wantLen)
				}
				if ev.event == "queue" {
					q := M(decode([]byte(ev.data)).(map[string]any))
					if q.n("position") == wantPos && q.n("queueLength") == wantLen {
						return
					}
				}
			case <-deadline:
				t.Fatalf("%s timed out waiting for pos %d/%d", label, wantPos, wantLen)
			}
		}
	}
	waitPos(chU3, 1, 2, "u3")
	waitPos(chD, 2, 2, "lD")

	// 2. Client disconnects AFTER obtaining a slot via event: ready (unclaimed bundleTicket):
	//    both auth (u3) and public (lD) release slot immediately, invalidate ticket (409), charge 0,
	//    and auto-promote the next queued waiter who completes a valid ZIP download.
	cancelA()
	<-doneA
	readyU3 := waitSSE(chU3, "ready")
	tkU3 := readyU3.s("ticket")
	if tkU3 == "" {
		t.Fatalf("u3 expected ready ticket, got %v", readyU3)
	}
	// Disconnect u3 BEFORE claiming tkU3 -> lD (public SSE behind u3) must immediately promote.
	cancelU3()
	readyD := waitSSE(chD, "ready")
	tkD := readyD.s("ticket")
	if tkD == "" {
		t.Fatalf("lD expected promotion after u3 unclaimed disconnect, got %v", readyD)
	}
	if stBad, _ := httpGetSync("/api/v1/files/"+dir3+"/download?bundleTicket="+url.QueryEscape(tkU3), cookieU3); stBad != 409 {
		t.Fatalf("revoked unclaimed auth ticket expected 409, got %d", stBad)
	}

	// Enqueue u2 (auth SSE) behind lD while lD holds unclaimed tkD, then disconnect lD before claim.
	chU2Next, respU2Next, cancelU2Next := startSSEClient(t, srv.URL, "/api/v1/files/"+dir2+"/download?queue=1", cookieU2, "")
	defer cancelU2Next()
	if respU2Next.StatusCode != 200 {
		t.Fatalf("u2 next SSE expected 200, got %d", respU2Next.StatusCode)
	}
	_ = waitSSE(chU2Next, "info")
	_ = waitSSE(chU2Next, "queue")
	waitBundleState(3, 1)

	cancelD()
	readyU2Next := waitSSE(chU2Next, "ready")
	tkU2Next := readyU2Next.s("ticket")
	if tkU2Next == "" {
		t.Fatalf("u2 expected promotion after lD unclaimed disconnect, got %v", readyU2Next)
	}
	if dlD, visD := linkCounts(idD); dlD != 0 || visD != 0 {
		t.Fatalf("unclaimed public ticket disconnect lD must charge 0 downloads & 0 visits, got dl=%d vis=%d", dlD, visD)
	}
	if stBadD, _ := httpGetSync("/api/v1/public/"+tokD+"/download?bundleTicket="+url.QueryEscape(tkD), ""); stBadD != 409 {
		t.Fatalf("revoked unclaimed public ticket expected 409, got %d", stBadD)
	}
	stU2, zipU2 := httpGetSync("/api/v1/files/"+dir2+"/download?bundleTicket="+url.QueryEscape(tkU2Next), cookieU2)
	if stU2 != 200 {
		t.Fatalf("u2 promoted after unclaimed public disconnect expected 200, got %d %s", stU2, string(zipU2))
	}
	assertValidZIP(zipU2, "u2 promoted after unclaimed public ticket disconnect")
	_ = waitSSE(chU2Next, "started")
	waitBundleState(2, 0)

	// 3a. Authenticated stream u1 disconnects mid-stream -> queued public lD promotes, downloads valid ZIP, charges exact 1 download.
	cancelE, doneE := startHTTPStream("/api/v1/public/"+tokE+"/download", "")
	defer func() {
		cancelE()
		<-doneE
	}()
	waitBundleState(3, 0)
	waitDownloads(idE, 1)

	chD2, respD2, cancelD2 := startSSEClient(t, srv.URL, "/api/v1/public/"+tokD+"/download?queue=1", "", "")
	defer cancelD2()
	if respD2.StatusCode != 200 {
		t.Fatalf("lD2 SSE expected 200, got %d", respD2.StatusCode)
	}
	_ = waitSSE(chD2, "info")
	_ = waitSSE(chD2, "queue")
	waitBundleState(3, 1)

	setSpeed(0)
	cancelU1()
	resU1 := <-doneU1
	if _, err := zip.NewReader(bytes.NewReader(resU1.body), int64(len(resU1.body))); err == nil {
		t.Fatal("disconnected auth u1 ZIP stream must not emit a valid Central Directory")
	}
	readyD2 := waitSSE(chD2, "ready")
	stD2, zipD2 := httpGetSync("/api/v1/public/"+tokD+"/download?bundleTicket="+url.QueryEscape(readyD2.s("ticket")), "")
	if stD2 != 200 {
		t.Fatalf("public lD2 promoted after auth u1 mid-stream disconnect expected 200, got %d %s", stD2, string(zipD2))
	}
	assertValidZIP(zipD2, "public lD2 promoted after auth mid-stream disconnect")
	_ = waitSSE(chD2, "started")
	if dlD, visD := linkCounts(idD); dlD != 1 || visD != 1 {
		t.Fatalf("public lD2 expected exact 1 download & 1 visit after successful promoted download, got dl=%d vis=%d", dlD, visD)
	}
	waitBundleState(2, 0)

	// 3b. Re-saturate 3rd slot with slow public lF, queue auth u3, then disconnect public lB mid-stream ->
	//     auth u3 auto-promotes & downloads valid ZIP while lB retains its existing 1 started charge (unchanged policy).
	setSpeed(8192)
	cancelF, doneF := startHTTPStream("/api/v1/public/"+tokF+"/download", "")
	defer func() {
		cancelF()
		<-doneF
	}()
	waitBundleState(3, 0)
	waitDownloads(idF, 1)

	chU3Next, respU3Next, cancelU3Next := startSSEClient(t, srv.URL, "/api/v1/files/"+dir3+"/download?queue=1", cookieU3, "")
	defer cancelU3Next()
	if respU3Next.StatusCode != 200 {
		t.Fatalf("u3 next SSE expected 200, got %d", respU3Next.StatusCode)
	}
	_ = waitSSE(chU3Next, "info")
	_ = waitSSE(chU3Next, "queue")
	waitBundleState(3, 1)

	setSpeed(0)
	cancelB()
	resB := <-doneB
	if _, err := zip.NewReader(bytes.NewReader(resB.body), int64(len(resB.body))); err == nil {
		t.Fatal("disconnected public lB ZIP stream must not emit a valid Central Directory")
	}
	if dlB, _ := linkCounts(idB); dlB != 1 {
		t.Fatalf("started public lB stream expected existing single download charge (1), got %d", dlB)
	}
	if dlA, _ := linkCounts(idA); dlA != 1 {
		t.Fatalf("started public lA stream expected existing single download charge (1), got %d", dlA)
	}
	readyU3Next := waitSSE(chU3Next, "ready")
	stU3, zipU3 := httpGetSync("/api/v1/files/"+dir3+"/download?bundleTicket="+url.QueryEscape(readyU3Next.s("ticket")), cookieU3)
	if stU3 != 200 {
		t.Fatalf("auth u3 promoted after public lB mid-stream disconnect expected 200, got %d %s", stU3, string(zipU3))
	}
	assertValidZIP(zipU3, "auth u3 promoted after public mid-stream disconnect")
	_ = waitSSE(chU3Next, "started")

	cancelE()
	cancelF()
	<-doneE
	<-doneF
	waitBundleState(0, 0)
	bundleMu.Lock()
	la, lk, lq, lt := bundleActive, len(bundleByKey), len(bundleQueue), len(bundleTickets)
	bundleMu.Unlock()
	if la != 0 || lk != 0 || lq != 0 || lt != 0 {
		t.Fatalf("bundle coordinator leaked state after disconnect handoffs: active=%d keys=%d queue=%d tickets=%d", la, lk, lq, lt)
	}
}

func TestNestedBundleExactBoundaryAndEarlyStopTraversal(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	cookieSuper := seedUserSession(d, "nb-super", "superadmin", 64<<20)
	cookieUser := seedUserSession(d, "nb-user", "user", 64<<20)

	mkDir := func(parentID, name string) string {
		r := callDrive("POST", "/api/v1/folders", cookieUser, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("create folder %s: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}
	mkFile := func(parentID, name string, sz int) string {
		body, ct := multipartBody(t, parentID, name, bytes.Repeat([]byte("z"), sz))
		r := callDrive("POST", "/api/v1/files", cookieUser, body, map[string]string{"Content-Type": ct})
		if r.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}
	setLimits := func(maxF, maxB int64) {
		cur := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))
		r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
			`{"version":%d,"values":{"bundleMaxFiles":%d,"bundleMaxBytes":%d}}`, int(cur.n("version")), maxF, maxB)), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("patch bundle limits (%d,%d): %d %s", maxF, maxB, r.Code, r.Body.String())
		}
	}
	assertZipFiles := func(raw []byte, wantEntries []string, label string) {
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatalf("%s expected valid ZIP, err=%v len=%d", label, err, len(raw))
		}
		got := map[string]bool{}
		for _, f := range zr.File {
			if !strings.HasSuffix(f.Name, "/") {
				got[f.Name] = true
			}
		}
		if len(got) != len(wantEntries) {
			t.Fatalf("%s expected %d files (%v), got %v", label, len(wantEntries), wantEntries, got)
		}
		for _, w := range wantEntries {
			if !got[w] {
				t.Fatalf("%s missing entry %q in %v", label, w, got)
			}
		}
	}

	// Build nested tree: root -> sub1 (2 files: 30B+30B) -> sub1-deep (1 file: 40B), plus trashed subfolder (2 files: 500B each).
	// Exact live totals: 3 files, 100 bytes.
	rootID := mkDir("", "nested-root")
	sub1ID := mkDir(rootID, "sub1")
	mkFile(sub1ID, "a1.txt", 30)
	mkFile(sub1ID, "a2.txt", 30)
	sub1DeepID := mkDir(sub1ID, "deep1")
	mkFile(sub1DeepID, "d1.txt", 40)

	trashedSub := mkDir(rootID, "trashed-sub")
	mkFile(trashedSub, "t1.txt", 500)
	mkFile(trashedSub, "t2.txt", 500)
	if delRec := callDrive("DELETE", "/api/v1/files/"+trashedSub, cookieUser, nil, nil); delRec.Code != 204 {
		t.Fatalf("trash subfolder: %d %s", delRec.Code, delRec.Body.String())
	}

	linkResp := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieUser, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"maxDownloads":5}`, rootID)), jsonHdr))
	lid, tok := linkResp.s("id"), linkResp.s("token")

	// 1. Exact boundary (maxFiles=3, maxBytes=100): auth GET/HEAD and public GET all succeed, excluding trashed subtree.
	setLimits(3, 100)
	wantExact := []string{"nested-root/sub1/a1.txt", "nested-root/sub1/a2.txt", "nested-root/sub1/deep1/d1.txt"}
	if r := callDrive("HEAD", "/api/v1/files/"+rootID+"/download", cookieUser, nil, nil); r.Code != 200 {
		t.Fatalf("exact boundary auth HEAD expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/files/"+rootID+"/download", cookieUser, nil, nil); r.Code != 200 {
		t.Fatalf("exact boundary auth GET expected 200, got %d %s", r.Code, r.Body.String())
	} else {
		assertZipFiles(r.Body.Bytes(), wantExact, "exact boundary auth ZIP")
	}
	if r := callDrive("GET", "/api/v1/public/"+tok+"/download", "", nil, nil); r.Code != 200 {
		t.Fatalf("exact boundary public GET expected 200, got %d %s", r.Code, r.Body.String())
	} else {
		assertZipFiles(r.Body.Bytes(), wantExact, "exact boundary public ZIP")
	}
	if dl := d.one("select downloads from links where id=$1", lid).n("downloads"); dl != 1 {
		t.Fatalf("exact boundary public download expected downloads=1, got %d", dl)
	}

	// Expand into a 9-live-folder nested tree (root + 4 level-1 subdirs + 4 level-2 deep subdirs):
	// Level-1 alone has 7 files & 261 bytes (any 2 level-1 dirs >= 101 B; any 3 level-1 dirs >= 4 files),
	// so regardless of random ID order, BFS MUST stop early well before visiting all 9 folders.
	sub2ID := mkDir(rootID, "sub2")
	mkFile(sub2ID, "b1.txt", 41)
	sub2DeepID := mkDir(sub2ID, "deep2")
	mkFile(sub2DeepID, "d2.txt", 40)

	sub3ID := mkDir(rootID, "sub3")
	mkFile(sub3ID, "c1.txt", 40)
	mkFile(sub3ID, "c2.txt", 40)
	sub3DeepID := mkDir(sub3ID, "deep3")
	mkFile(sub3DeepID, "d3.txt", 40)

	sub4ID := mkDir(rootID, "sub4")
	mkFile(sub4ID, "e1.txt", 40)
	mkFile(sub4ID, "e2.txt", 40)
	sub4DeepID := mkDir(sub4ID, "deep4")
	mkFile(sub4DeepID, "d4.txt", 40)

	var lastScan bundleScanResult
	origScanHook := onBundleScanResult
	defer func() { onBundleScanResult = origScanHook }()
	onBundleScanResult = func(rid string, res bundleScanResult) {
		if rid == rootID {
			lastScan = res
		}
	}

	// 2. Exceed bytes by >=1 (maxFiles=10, maxBytes=100): auth ?queue=1 / HEAD and public ?queue=1 / GET
	//    all stop traversal early (<9 folders), reject 413 too_large with limitExceeded="bytes" & stoppedEarly=true,
	//    leave queue/slots clean, and charge 0 downloads/visits on public share.
	setLimits(10, 100)
	for _, tc := range []struct {
		label, method, path, cookie string
	}{
		{"auth queue over-bytes", "GET", "/api/v1/files/" + rootID + "/download?queue=1", cookieUser},
		{"auth HEAD over-bytes", "HEAD", "/api/v1/files/" + rootID + "/download", cookieUser},
		{"public queue over-bytes", "GET", "/api/v1/public/" + tok + "/download?queue=1", ""},
		{"public GET over-bytes", "GET", "/api/v1/public/" + tok + "/download", ""},
	} {
		lastScan = bundleScanResult{}
		rec := callDrive(tc.method, tc.path, tc.cookie, nil, nil)
		if rec.Code != 413 {
			t.Fatalf("%s expected 413, got %d %s", tc.label, rec.Code, rec.Body.String())
		}
		if lastScan.exceeded != "bytes" || !lastScan.stoppedEarly || lastScan.visitedFolders >= 9 {
			t.Fatalf("%s expected early-stop on bytes before scanning all 9 folders, got %+v", tc.label, lastScan)
		}
		if tc.method != "HEAD" {
			m := decodeJSON(t, rec)
			if m.s("code") != "too_large" || m.s("limitExceeded") != "bytes" || !m.b("stoppedEarly") || m.n("maxBytes") != 100 || m.n("totalBytes") <= 100 {
				t.Fatalf("%s unexpected 413 payload: %v", tc.label, m)
			}
		}
	}
	if dl := d.one("select downloads from links where id=$1", lid).n("downloads"); dl != 1 {
		t.Fatalf("413 over-bytes public rejections must not charge downloads (expected 1, got %d)", dl)
	}

	// 3. Exceed files by 1 (maxFiles=3, maxBytes=10000): stops at exact file #4 (<9 folders),
	//    while downloading nested subfolder sub1 (3 files / 100 B) via public ?fileId still succeeds (200) and charges +1.
	setLimits(3, 10000)
	for _, tc := range []struct {
		label, path, cookie string
	}{
		{"auth queue over-files", "/api/v1/files/" + rootID + "/download?queue=1", cookieUser},
		{"public queue over-files", "/api/v1/public/" + tok + "/download?queue=1", ""},
		{"public GET over-files", "/api/v1/public/" + tok + "/download", ""},
	} {
		lastScan = bundleScanResult{}
		rec := callDrive("GET", tc.path, tc.cookie, nil, nil)
		if rec.Code != 413 {
			t.Fatalf("%s expected 413, got %d %s", tc.label, rec.Code, rec.Body.String())
		}
		m := decodeJSON(t, rec)
		if m.s("code") != "too_large" || m.s("limitExceeded") != "files" || !m.b("stoppedEarly") || m.n("fileCount") != 4 || m.n("maxFiles") != 3 {
			t.Fatalf("%s unexpected 413 over-files payload: %v", tc.label, m)
		}
		if lastScan.exceeded != "files" || !lastScan.stoppedEarly || lastScan.visitedFolders >= 9 {
			t.Fatalf("%s expected early-stop on files before scanning all 9 folders, got %+v", tc.label, lastScan)
		}
	}
	if dl := d.one("select downloads from links where id=$1", lid).n("downloads"); dl != 1 {
		t.Fatalf("413 over-files public rejections must not charge downloads (expected 1, got %d)", dl)
	}
	bundleMu.Lock()
	la, lq := bundleActive, len(bundleQueue)
	bundleMu.Unlock()
	if la != 0 || lq != 0 {
		t.Fatalf("413 preflight rejections must not enter queue or occupy slots: active=%d queue=%d", la, lq)
	}

	// Nested subfolder sub1 (3 live files, 100 B) still fits exact limit (3 files / 100 B) and downloads cleanly.
	setLimits(3, 100)
	subRec := callDrive("GET", "/api/v1/public/"+tok+"/download?fileId="+sub1ID, "", nil, nil)
	if subRec.Code != 200 {
		t.Fatalf("nested subfolder sub1 at exact limit expected 200, got %d %s", subRec.Code, subRec.Body.String())
	}
	assertZipFiles(subRec.Body.Bytes(), []string{"sub1/a1.txt", "sub1/a2.txt", "sub1/deep1/d1.txt"}, "public nested subfolder exact limit")
	if dl := d.one("select downloads from links where id=$1", lid).n("downloads"); dl != 2 {
		t.Fatalf("successful nested subfolder public download expected downloads=2, got %d", dl)
	}
}

func TestBundleQueueConcurrentGrowthAndFinalManifestLimit(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	cookieSuper := seedUserSession(d, "bg-super", "superadmin", 64<<20)
	cookieU1 := seedUserSession(d, "bg-u1", "user", 64<<20)
	cookieU2 := seedUserSession(d, "bg-u2", "user", 64<<20)

	mkDir := func(cookie, parentID, name string) string {
		r := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("create folder %s: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}
	uploadFile := func(cookie, parentID, name string, payload []byte, conflict string) string {
		body, ct := multipartBody(t, parentID, name, payload)
		u := "/api/v1/files"
		if conflict != "" {
			u += "?conflict=" + conflict
		}
		r := callDrive("POST", u, cookie, body, map[string]string{"Content-Type": ct})
		if r.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}
	mkLink := func(dirID string) (string, string) {
		r := callDrive("POST", "/api/v1/links", cookieU1, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"maxDownloads":5}`, dirID)), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("create link: %d %s", r.Code, r.Body.String())
		}
		m := decodeJSON(t, r)
		return m.s("id"), m.s("token")
	}
	patchLinks := func(maxF, maxB, bps int64) {
		cur := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))
		r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
			`{"version":%d,"values":{"bundleMaxFiles":%d,"bundleMaxBytes":%d,"bytesPerSecond":%d}}`,
			int(cur.n("version")), maxF, maxB, bps)), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("patch links: %d %s", r.Code, r.Body.String())
		}
	}

	// Blocker folder (131 KiB) for holding global slots under 8192 B/s throttle.
	blkDir := mkDir(cookieU1, "", "blk-dir")
	uploadFile(cookieU1, blkDir, "b1.bin", bytes.Repeat([]byte("B"), 65536), "")
	uploadFile(cookieU1, blkDir, "b2.bin", bytes.Repeat([]byte("C"), 65536), "")

	// Target growable folder (initially 2 files, 80 B) and u2's clean folder (1 file, 20 B).
	growDir := mkDir(cookieU1, "", "grow-dir")
	uploadFile(cookieU1, growDir, "f1.txt", bytes.Repeat([]byte("1"), 40), "")
	uploadFile(cookieU1, growDir, "f2.txt", bytes.Repeat([]byte("2"), 40), "")
	okDir := mkDir(cookieU2, "", "ok-dir")
	uploadFile(cookieU2, okDir, "ok.txt", bytes.Repeat([]byte("O"), 20), "")

	idBlk1, tokBlk1 := mkLink(blkDir)
	idBlk2, tokBlk2 := mkLink(blkDir)
	idBlk3, tokBlk3 := mkLink(blkDir)
	idBlk4, tokBlk4 := mkLink(blkDir)
	idGrowSSE, tokGrowSSE := mkLink(growDir)
	idGrowDirect, tokGrowDirect := mkLink(growDir)
	idGrowRace, tokGrowRace := mkLink(growDir)

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	origOrigin := os.Getenv("DRIVE_ORIGIN")
	_ = os.Setenv("DRIVE_ORIGIN", srv.URL)
	defer os.Setenv("DRIVE_ORIGIN", origOrigin)

	type streamOut struct {
		status int
		body   []byte
	}
	startHTTPStream := func(reqPath string) (context.CancelFunc, <-chan streamOut) {
		ctx, cancel := context.WithCancel(context.Background())
		out := make(chan streamOut, 1)
		go func() {
			defer close(out)
			req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+reqPath, nil)
			if err != nil {
				return
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			var buf bytes.Buffer
			_, _ = io.Copy(&buf, resp.Body)
			resp.Body.Close()
			out <- streamOut{status: resp.StatusCode, body: buf.Bytes()}
		}()
		return cancel, out
	}
	httpGetSync := func(reqPath, cookie string) (int, []byte) {
		req, err := http.NewRequest("GET", srv.URL+reqPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", reqPath, err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read %s: %v", reqPath, err)
		}
		return resp.StatusCode, b
	}
	waitBundleState := func(wantActive, wantQueued int) {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			bundleMu.Lock()
			a, q := bundleActive, len(bundleQueue)
			bundleMu.Unlock()
			if a == wantActive && q == wantQueued {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		bundleMu.Lock()
		a, q := bundleActive, len(bundleQueue)
		bundleMu.Unlock()
		t.Fatalf("bundle state mismatch: got active=%d queued=%d, want active=%d queued=%d", a, q, wantActive, wantQueued)
	}
	waitDownloads := func(lid string, want int64) {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if d.one("select downloads from links where id=$1", lid).n("downloads") == want {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for link %s downloads=%d", lid, want)
	}
	linkCounts := func(lid string) (int64, int64) {
		dl := d.one("select downloads from links where id=$1", lid).n("downloads")
		vis := d.one("select count(*) n from visits where link=$1 and action='download'", lid).n("n")
		return dl, vis
	}
	waitSSE := func(ch <-chan testSSEFrame, want string) M {
		deadline := time.After(4 * time.Second)
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					t.Fatalf("SSE closed before %q", want)
				}
				if ev.event == want {
					return M(decode([]byte(ev.data)).(map[string]any))
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE event %q", want)
			}
		}
	}
	assertOkZIP := func(raw []byte, label string) {
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatalf("%s expected valid ZIP, err=%v len=%d", label, err, len(raw))
		}
		found := false
		for _, f := range zr.File {
			if f.Name == "ok-dir/ok.txt" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s missing ok-dir/ok.txt in ZIP", label)
		}
	}

	// Start 3 slow blockers (200 KiB limit while starting blockers, then tighten).
	patchLinks(100, 200000, 8192)
	c1, d1 := startHTTPStream("/api/v1/public/" + tokBlk1 + "/download")
	c2, d2 := startHTTPStream("/api/v1/public/" + tokBlk2 + "/download")
	c3, d3 := startHTTPStream("/api/v1/public/" + tokBlk3 + "/download")
	defer func() {
		c1()
		c2()
		c3()
		<-d1
		<-d2
		<-d3
	}()
	waitBundleState(3, 0)
	waitDownloads(idBlk1, 1)
	waitDownloads(idBlk2, 1)
	waitDownloads(idBlk3, 1)

	// 1a. Concurrent file additions while queued (maxFiles=3, maxBytes=10000):
	//     both SSE waiter (lGrowSSE) and direct GET waiter (lGrowDirect) fail 413 with 0 charges & auto-promote u2.
	patchLinks(3, 10000, 8192)
	chGrow1, respGrow1, cancelGrow1 := startSSEClient(t, srv.URL, "/api/v1/public/"+tokGrowSSE+"/download?queue=1", "", "")
	defer cancelGrow1()
	if respGrow1.StatusCode != 200 {
		t.Fatalf("lGrowSSE expected 200 SSE, got %d", respGrow1.StatusCode)
	}
	_ = waitSSE(chGrow1, "info")
	_ = waitSSE(chGrow1, "queue")

	cDirect, dDirect := startHTTPStream("/api/v1/public/" + tokGrowDirect + "/download")
	defer cDirect()
	waitBundleState(3, 2)

	chU2A, respU2A, cancelU2A := startSSEClient(t, srv.URL, "/api/v1/files/"+okDir+"/download?queue=1", cookieU2, "")
	defer cancelU2A()
	if respU2A.StatusCode != 200 {
		t.Fatalf("u2A SSE expected 200, got %d", respU2A.StatusCode)
	}
	_ = waitSSE(chU2A, "info")
	_ = waitSSE(chU2A, "queue")
	waitBundleState(3, 3)

	// Another device adds 2 files while all 3 waiters are queued -> growDir now has 4 files > maxFiles=3.
	f3ID := uploadFile(cookieU1, growDir, "f3.txt", bytes.Repeat([]byte("3"), 10), "")
	f4ID := uploadFile(cookieU1, growDir, "f4.txt", bytes.Repeat([]byte("4"), 10), "")

	c1()
	<-d1
	errGrow1 := waitSSE(chGrow1, "error")
	if errGrow1.n("status") != 413 || errGrow1.s("code") != "too_large" || errGrow1.s("limitExceeded") != "files" {
		t.Fatalf("queued SSE after concurrent file additions expected 413 files, got %v", errGrow1)
	}
	resDirect := <-dDirect
	if resDirect.status != 413 || !strings.Contains(string(resDirect.body), `"limitExceeded":"files"`) {
		t.Fatalf("queued direct GET after concurrent file additions expected 413 files, got %d %s", resDirect.status, string(resDirect.body))
	}
	readyU2A := waitSSE(chU2A, "ready")
	stU2A, zipU2A := httpGetSync("/api/v1/files/"+okDir+"/download?bundleTicket="+url.QueryEscape(readyU2A.s("ticket")), cookieU2)
	if stU2A != 200 {
		t.Fatalf("u2A promoted after concurrent-add 413 expected 200, got %d %s", stU2A, string(zipU2A))
	}
	assertOkZIP(zipU2A, "u2A promoted after concurrent-add 413")
	_ = waitSSE(chU2A, "started")
	if dl, vis := linkCounts(idGrowSSE); dl != 0 || vis != 0 {
		t.Fatalf("lGrowSSE rejected on concurrent add must have 0 charges, got dl=%d vis=%d", dl, vis)
	}
	if dl, vis := linkCounts(idGrowDirect); dl != 0 || vis != 0 {
		t.Fatalf("lGrowDirect rejected on concurrent add must have 0 charges, got dl=%d vis=%d", dl, vis)
	}
	waitBundleState(2, 0)

	// Clean f3/f4 back to 2 files (80 B).
	if r := callDrive("DELETE", "/api/v1/files/"+f3ID, cookieU1, nil, nil); r.Code != 204 {
		t.Fatalf("delete f3: %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/files/"+f4ID, cookieU1, nil, nil); r.Code != 204 {
		t.Fatalf("delete f4: %d", r.Code)
	}

	// 1b. Concurrent larger version upload while queued (maxFiles=10, maxBytes=100):
	//     Phase-2 preflight catches 110 B > 100 B, charges 0, and promotes u2.
	patchLinks(100, 200000, 8192)
	c4, d4 := startHTTPStream("/api/v1/public/" + tokBlk4 + "/download")
	defer func() {
		c4()
		<-d4
	}()
	waitBundleState(3, 0)
	waitDownloads(idBlk4, 1)

	patchLinks(10, 100, 8192)
	chGrow2, respGrow2, cancelGrow2 := startSSEClient(t, srv.URL, "/api/v1/public/"+tokGrowSSE+"/download?queue=1", "", "")
	defer cancelGrow2()
	if respGrow2.StatusCode != 200 {
		t.Fatalf("lGrowSSE (1b) expected 200, got %d", respGrow2.StatusCode)
	}
	_ = waitSSE(chGrow2, "info")
	_ = waitSSE(chGrow2, "queue")

	chU2B, respU2B, cancelU2B := startSSEClient(t, srv.URL, "/api/v1/files/"+okDir+"/download?queue=1", cookieU2, "")
	defer cancelU2B()
	if respU2B.StatusCode != 200 {
		t.Fatalf("u2B SSE expected 200, got %d", respU2B.StatusCode)
	}
	_ = waitSSE(chU2B, "info")
	_ = waitSSE(chU2B, "queue")
	waitBundleState(3, 2)

	// Overwrite f1.txt (40 B -> 70 B): growDir becomes 110 B > 100 B.
	uploadFile(cookieU1, growDir, "f1.txt", bytes.Repeat([]byte("L"), 70), "overwrite")

	c4()
	<-d4
	errGrow2 := waitSSE(chGrow2, "error")
	if errGrow2.n("status") != 413 || errGrow2.s("code") != "too_large" || errGrow2.s("limitExceeded") != "bytes" {
		t.Fatalf("queued SSE after larger version upload expected 413 bytes, got %v", errGrow2)
	}
	readyU2B := waitSSE(chU2B, "ready")
	stU2B, zipU2B := httpGetSync("/api/v1/files/"+okDir+"/download?bundleTicket="+url.QueryEscape(readyU2B.s("ticket")), cookieU2)
	if stU2B != 200 {
		t.Fatalf("u2B promoted after larger-version 413 expected 200, got %d %s", stU2B, string(zipU2B))
	}
	assertOkZIP(zipU2B, "u2B promoted after larger-version 413")
	_ = waitSSE(chU2B, "started")
	if dl, vis := linkCounts(idGrowSSE); dl != 0 || vis != 0 {
		t.Fatalf("lGrowSSE rejected on larger version must have 0 charges, got dl=%d vis=%d", dl, vis)
	}
	waitBundleState(2, 0)

	// 2. Final manifest race: after event: ready AND after c.bundle's scanBundleLimits passes (80 B <= 100 B),
	//    another device commits a larger version (110 B > 100 B) right before c.bundle queries the final ZIP rows.
	//    c.bundle MUST reject 413 before COMMIT (0 downloads/visits), release slot, and auto-promote queued u2.
	uploadFile(cookieU1, growDir, "f1.txt", bytes.Repeat([]byte("1"), 40), "overwrite")

	chRace, respRace, cancelRace := startSSEClient(t, srv.URL, "/api/v1/public/"+tokGrowRace+"/download?queue=1", "", "")
	defer cancelRace()
	if respRace.StatusCode != 200 {
		t.Fatalf("lGrowRace SSE expected 200, got %d", respRace.StatusCode)
	}
	_ = waitSSE(chRace, "info")
	readyRace := waitSSE(chRace, "ready")
	tkRace := readyRace.s("ticket")
	if tkRace == "" {
		t.Fatalf("lGrowRace expected ready ticket, got %v", readyRace)
	}
	waitBundleState(3, 0)

	chU2C, respU2C, cancelU2C := startSSEClient(t, srv.URL, "/api/v1/files/"+okDir+"/download?queue=1", cookieU2, "")
	defer cancelU2C()
	if respU2C.StatusCode != 200 {
		t.Fatalf("u2C SSE expected 200, got %d", respU2C.StatusCode)
	}
	_ = waitSSE(chU2C, "info")
	_ = waitSSE(chU2C, "queue")
	waitBundleState(3, 1)

	raceBuf, raceCT := multipartBody(t, growDir, "f1.txt", bytes.Repeat([]byte("R"), 70))
	raceBytes := append([]byte(nil), raceBuf.Bytes()...)
	origManifestHook := beforeBundleManifestQuery
	defer func() { beforeBundleManifestQuery = origManifestHook }()
	injected := false
	var injectErr error
	beforeBundleManifestQuery = func(rid string) {
		if rid == growDir && !injected {
			injected = true
			r := callDrive("POST", "/api/v1/files?conflict=overwrite", cookieU1, bytes.NewReader(raceBytes), map[string]string{"Content-Type": raceCT})
			if r.Code != 200 {
				injectErr = fmt.Errorf("concurrent overwrite in hook failed: %d %s", r.Code, r.Body.String())
			}
		}
	}

	stRace, bodyRace := httpGetSync("/api/v1/public/"+tokGrowRace+"/download?bundleTicket="+url.QueryEscape(tkRace), "")
	if injectErr != nil {
		t.Fatal(injectErr)
	}
	if stRace != 413 || !strings.Contains(string(bodyRace), `"limitExceeded":"bytes"`) {
		t.Fatalf("final manifest race after larger version expected 413 bytes, got %d %s", stRace, string(bodyRace))
	}
	if !injected {
		t.Fatal("expected beforeBundleManifestQuery hook to fire")
	}
	if dl, vis := linkCounts(idGrowRace); dl != 0 || vis != 0 {
		t.Fatalf("final manifest 413 rollback must charge 0 downloads & 0 visits, got dl=%d vis=%d", dl, vis)
	}
	readyU2C := waitSSE(chU2C, "ready")
	stU2C, zipU2C := httpGetSync("/api/v1/files/"+okDir+"/download?bundleTicket="+url.QueryEscape(readyU2C.s("ticket")), cookieU2)
	if stU2C != 200 {
		t.Fatalf("u2C promoted after final-manifest 413 expected 200, got %d %s", stU2C, string(zipU2C))
	}
	assertOkZIP(zipU2C, "u2C promoted after final-manifest 413")
	_ = waitSSE(chU2C, "started")

	c2()
	c3()
	<-d2
	<-d3
	waitBundleState(0, 0)
	bundleMu.Lock()
	la, lk, lq, lt := bundleActive, len(bundleByKey), len(bundleQueue), len(bundleTickets)
	bundleMu.Unlock()
	if la != 0 || lk != 0 || lq != 0 || lt != 0 {
		t.Fatalf("bundle coordinator leaked state: active=%d keys=%d queue=%d tickets=%d", la, lk, lq, lt)
	}
}

func TestAdminShareCreationRestrictionScopeAndPrecedence(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "adm03-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "adm03-admin", "admin", 64<<20)
	cookieU1 := seedUserSession(d, "adm03-u1", "user", 64<<20)
	cookieU2 := seedUserSession(d, "adm03-u2", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	u1ID := d.one("select id from users where username='adm03-u1'").s("id")
	u2ID := d.one("select id from users where username='adm03-u2'").s("id")
	d.rows("update users set email='adm03-u2@example.test', verified=true where id=$1", u2ID)

	// 1. Default compatibility: settings.links exposes allowCreate=true even when omitted from raw DB JSONB;
	// /me, /links, and /admin/users expose allowCreate=true with sources.allowCreate="site".
	cfgGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))
	cfgVals := M(cfgGet["values"].(map[string]any))
	if !cfgVals.b("allowCreate") {
		t.Fatalf("expected default settings.links.allowCreate=true, got %v", cfgVals["allowCreate"])
	}
	u1Me := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU1, nil, nil))
	u1Pol := M(u1Me["linkPolicy"].(map[string]any))
	u1Src := M(u1Pol["sources"].(map[string]any))
	if !u1Pol.b("allowCreate") || u1Src.s("allowCreate") != "site" || u1Pol.b("userException") {
		t.Fatalf("unexpected default /me linkPolicy: %v", u1Pol)
	}

	// Seed synthetic files and folders for u1 & u2, and create an existing active link for u1 before restricting.
	mkFile := func(cookie, name string, data []byte) string {
		b, ct := multipartBody(t, "", name, data)
		r := callDrive("POST", "/api/v1/files", cookie, b, map[string]string{"Content-Type": ct})
		if r.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}
	mkFolder := func(cookie, name string) string {
		r := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":"","name":%q}`, name)), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("mkdir %s failed: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}
	u1File := mkFile(cookieU1, "existing.txt", []byte("existing-public-link-content"))
	u1Dir := mkFolder(cookieU1, "team-folder")
	u2File := mkFile(cookieU2, "u2-doc.txt", []byte("u2-share-content"))

	existingCreate := callDrive("POST", "/api/v1/links", cookieU1, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"note":"keep-me"}`, u1File)), jsonHdr)
	if existingCreate.Code != 200 {
		t.Fatalf("create initial link failed: %d %s", existingCreate.Code, existingCreate.Body.String())
	}
	existingLink := decodeJSON(t, existingCreate)
	existingID := existingLink.s("id")
	existingTok := existingLink.s("token")

	// 2. Validation and preserved permission boundary (superadmin-only until WQ-07/YQ-03 decided; no role-level allowCreate).
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieAdmin, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"allowCreate":false}}`, cfgGet.n("version"))), jsonHdr); r.Code != 403 {
		t.Fatalf("regular admin PATCH /admin/settings/links expected 403, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/users/"+u1ID, cookieAdmin, strings.NewReader(`{"linkPolicy":{"allowCreate":false}}`), jsonHdr); r.Code != 403 {
		t.Fatalf("regular admin PATCH /admin/users linkPolicy expected 403, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"allowCreate":"no"}}`, cfgGet.n("version"))), jsonHdr); r.Code != 400 {
		t.Fatalf("non-bool settings.links.allowCreate expected 400, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"roleExceptions":{"admin":{"allowCreate":false}}}}`, cfgGet.n("version"))), jsonHdr); r.Code != 400 {
		t.Fatalf("roleExceptions.allowCreate expected 400 (undecided role rule not invented), got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/users/"+u1ID, cookieSuper, strings.NewReader(`{"linkPolicy":{"allowCreate":"no"}}`), jsonHdr); r.Code != 400 {
		t.Fatalf("non-bool user linkPolicy.allowCreate expected 400, got %d", r.Code)
	}

	// 3. Per-user restriction (u1 allowCreate=false while site is true):
	//    blocks u1 POST /links (403 link_create_disabled scope=user), leaves u2 unaffected,
	//    preserves u1's existing active link (public access, copy, edit, extend), and preserves SHR-01 in-site folder sharing.
	if r := callDrive("PATCH", "/api/v1/admin/users/"+u1ID, cookieSuper, strings.NewReader(`{"linkPolicy":{"allowCreate":false}}`), jsonHdr); r.Code != 200 {
		t.Fatalf("restrict u1 allowCreate failed: %d %s", r.Code, r.Body.String())
	}
	u1AdminView := decodeJSON(t, callDrive("GET", "/api/v1/admin/users/"+u1ID, cookieAdmin, nil, nil))
	u1Eff := M(u1AdminView["effectiveLinkPolicy"].(map[string]any))
	u1EffSrc := M(u1Eff["sources"].(map[string]any))
	if u1Eff.b("allowCreate") || !u1Eff.b("userException") || u1EffSrc.s("allowCreate") != "user" {
		t.Fatalf("expected u1 effectiveLinkPolicy allowCreate=false from user, got %v", u1Eff)
	}

	u1Denied := callDrive("POST", "/api/v1/links", cookieU1, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, u1File)), jsonHdr)
	if u1Denied.Code != 403 {
		t.Fatalf("restricted u1 POST /links expected 403, got %d %s", u1Denied.Code, u1Denied.Body.String())
	}
	u1Err := decodeJSON(t, u1Denied)
	if u1Err.s("code") != "link_create_disabled" || u1Err.s("scope") != "user" {
		t.Fatalf("expected code=link_create_disabled scope=user, got %v", u1Err)
	}
	// u2 unaffected by u1's per-user restriction.
	if r := callDrive("POST", "/api/v1/links", cookieU2, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, u2File)), jsonHdr); r.Code != 200 {
		t.Fatalf("unrestricted u2 POST /links expected 200, got %d %s", r.Code, r.Body.String())
	}
	// Existing link remains accessible, copyable (§4.5.2), editable, and extendable.
	if r := callDrive("GET", "/api/v1/public/"+existingTok, "", nil, nil); r.Code != 200 {
		t.Fatalf("existing public link must remain accessible after creation disabled, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/links/"+existingID+"/copy", cookieU1, strings.NewReader(`{}`), jsonHdr); r.Code != 200 {
		t.Fatalf("existing link must remain copyable after creation disabled (§4.5.2), got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/links/"+existingID, cookieU1, strings.NewReader(`{"note":"still-editable"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("existing link edit expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/links/batch", cookieU1, strings.NewReader(fmt.Sprintf(`{"action":"extend","ids":[%q],"days":3}`, existingID)), jsonHdr); r.Code != 200 {
		t.Fatalf("existing link extend expected 200, got %d %s", r.Code, r.Body.String())
	}
	// SHR-01 in-site folder sharing remains completely unaffected!
	inSiteShare := callDrive("POST", "/api/v1/shares", cookieU1, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"adm03-u2@example.test","permission":"read"}`, u1Dir)), jsonHdr)
	if inSiteShare.Code != 200 {
		t.Fatalf("SHR-01 in-site folder sharing must remain allowed when link creation disabled, got %d %s", inSiteShare.Code, inSiteShare.Body.String())
	}

	// 4. Site-wide disable (settings.links.allowCreate=false) + per-user allow exception (u2 allowCreate=true):
	//    restore u1 inherit -> u1 gets 403 scope=site; u2 exception overrides site false -> POST /links succeeds!
	if r := callDrive("PATCH", "/api/v1/admin/users/"+u1ID, cookieSuper, strings.NewReader(`{"linkPolicy":null}`), jsonHdr); r.Code != 200 {
		t.Fatalf("restore u1 inherit failed: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/users/"+u2ID, cookieSuper, strings.NewReader(`{"linkPolicy":{"allowCreate":true}}`), jsonHdr); r.Code != 200 {
		t.Fatalf("grant u2 allowCreate=true exception failed: %d %s", r.Code, r.Body.String())
	}
	ver := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
	siteOff := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"allowCreate":false}}`, ver)), jsonHdr)
	if siteOff.Code != 200 {
		t.Fatalf("disable site allowCreate failed: %d %s", siteOff.Code, siteOff.Body.String())
	}
	if M(decodeJSON(t, siteOff)["values"].(map[string]any)).b("allowCreate") {
		t.Fatal("expected PATCH response values.allowCreate=false")
	}

	u1SiteDenied := callDrive("POST", "/api/v1/links", cookieU1, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, u1File)), jsonHdr)
	if u1SiteDenied.Code != 403 {
		t.Fatalf("u1 under site allowCreate=false expected 403, got %d %s", u1SiteDenied.Code, u1SiteDenied.Body.String())
	}
	u1SiteErr := decodeJSON(t, u1SiteDenied)
	if u1SiteErr.s("code") != "link_create_disabled" || u1SiteErr.s("scope") != "site" {
		t.Fatalf("expected code=link_create_disabled scope=site, got %v", u1SiteErr)
	}
	// GET /links returns policy reflecting allowCreate=false & sources.allowCreate="site" alongside existing links.
	u1LinksResp := decodeJSON(t, callDrive("GET", "/api/v1/links", cookieU1, nil, nil))
	u1LinksPol := M(u1LinksResp["policy"].(map[string]any))
	if u1LinksPol.b("allowCreate") || M(u1LinksPol["sources"].(map[string]any)).s("allowCreate") != "site" {
		t.Fatalf("unexpected GET /links policy under site disable: %v", u1LinksPol)
	}
	// Existing link still valid under site-wide disable, and owner can still explicitly revoke it.
	if r := callDrive("GET", "/api/v1/public/"+existingTok, "", nil, nil); r.Code != 200 {
		t.Fatalf("existing link must stay valid under site-wide disable, got %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/links/"+existingID, cookieU1, nil, nil); r.Code != 204 {
		t.Fatalf("owner must still be able to revoke existing link under site-wide disable, got %d %s", r.Code, r.Body.String())
	}
	// u2 with per-user allowCreate=true overrides site-wide disable!
	u2Me := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieU2, nil, nil))
	u2Pol := M(u2Me["linkPolicy"].(map[string]any))
	if !u2Pol.b("allowCreate") || !u2Pol.b("userException") || M(u2Pol["sources"].(map[string]any)).s("allowCreate") != "user" {
		t.Fatalf("expected u2 allowCreate=true from user overriding site=false, got %v", u2Pol)
	}
	if r := callDrive("POST", "/api/v1/links", cookieU2, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, u2File)), jsonHdr); r.Code != 200 {
		t.Fatalf("u2 with allowCreate=true override expected 200 under site disable, got %d %s", r.Code, r.Body.String())
	}

	// 5. History records allowCreate change, and re-enabling site allowCreate restores creation for u1 immediately.
	hist := decodeJSON(t, callDrive("GET", "/api/v1/admin/history?section=links&limit=1", cookieSuper, nil, nil))
	histItems, _ := hist["items"].([]any)
	if len(histItems) == 0 {
		t.Fatal("expected links settings history entry")
	}
	changedKeys, _ := M(histItems[0].(map[string]any))["changedKeys"].([]any)
	foundAllowCreate := false
	for _, k := range changedKeys {
		if fmt.Sprint(k) == "allowCreate" {
			foundAllowCreate = true
			break
		}
	}
	if !foundAllowCreate {
		t.Fatalf("expected allowCreate in links history changedKeys, got %v", changedKeys)
	}

	ver = decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"allowCreate":true}}`, ver)), jsonHdr); r.Code != 200 {
		t.Fatalf("re-enable site allowCreate failed: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/links", cookieU1, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, u1File)), jsonHdr); r.Code != 200 {
		t.Fatalf("u1 should be able to create link again after site allowCreate=true, got %d %s", r.Code, r.Body.String())
	}
}

func TestPublicLinkSiteThrottlingAndOwnerMonthlyLimit(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "lnk07-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "lnk07-admin", "admin", 64<<20)
	cookieU1 := seedUserSession(d, "lnk07-u1", "user", 64<<20)
	cookieU2 := seedUserSession(d, "lnk07-u2", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Verify links_006.sql registered at storage_revision=18 and idempotent.
	if d.one("select v from storage_revision where v=18") == nil {
		t.Fatal("expected storage_revision=18 for links_006.sql")
	}
	d.linksSchema()
	cfgGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))

	mkFile := func(cookie, parent, name string, data []byte) string {
		b, ct := multipartBody(t, parent, name, data)
		r := callDrive("POST", "/api/v1/files", cookie, b, map[string]string{"Content-Type": ct})
		if r.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}
	mkFolder := func(cookie, name string) string {
		r := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":"","name":%q}`, name)), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("mkdir %s failed: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}

	payload40k := bytes.Repeat([]byte("S"), 40000)
	payloadU2 := bytes.Repeat([]byte("M"), 24000)
	f1 := mkFile(cookieU1, "", "single-40k.bin", payload40k)
	dir1 := mkFolder(cookieU1, "bundle-dir")
	mkFile(cookieU1, dir1, "a.bin", bytes.Repeat([]byte("A"), 20000))
	mkFile(cookieU1, dir1, "b.bin", bytes.Repeat([]byte("B"), 20000))
	u2File := mkFile(cookieU2, "", "u2-24k.bin", payloadU2)

	l1 := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieU1, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"direct":true,"maxDownloads":5}`, f1)), jsonHdr))
	lDir := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieU1, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"maxDownloads":5}`, dir1)), jsonHdr))

	// 2. Preserved permission/validation boundaries; undecided per-link speed override and over-quota throttle are not enabled.
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieAdmin, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"bytesPerSecond":100000}}`, cfgGet.n("version"))), jsonHdr); r.Code != 403 {
		t.Fatalf("regular admin PATCH /admin/settings/links expected 403, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"bytesPerSecond":-1}}`, cfgGet.n("version"))), jsonHdr); r.Code != 400 {
		t.Fatalf("negative bytesPerSecond expected 400, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"monthlyAction":"throttle"}}`, cfgGet.n("version"))), jsonHdr); r.Code != 400 {
		t.Fatalf("undecided monthlyAction=throttle must be rejected with 400, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/links/"+l1.s("id"), cookieSuper, strings.NewReader(`{"bytesPerSecond":100000}`), jsonHdr); r.Code == 200 {
		t.Fatalf("undecided per-link speed endpoint must not succeed, got %d %s", r.Code, r.Body.String())
	}

	// 3. Site-wide speed limit (settings.links.bytesPerSecond=100000 B/s) throttles public direct single-file
	//    and public folder ZIP bundle, sets X-Accel-Buffering: no, and leaves authenticated downloads unaffected.
	ver := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"values":{"bytesPerSecond":100000,"monthlyBytes":0}}`, ver)), jsonHdr); r.Code != 200 {
		t.Fatalf("set site bytesPerSecond failed: %d %s", r.Code, r.Body.String())
	}

	t0 := time.Now()
	dRec := callDrive("GET", "/d/"+l1.s("token")+"/single-40k.bin", "", nil, nil)
	dElapsed := time.Since(t0)
	if dRec.Code != 200 || !bytes.Equal(dRec.Body.Bytes(), payload40k) {
		t.Fatalf("throttled direct link download failed: code=%d len=%d", dRec.Code, dRec.Body.Len())
	}
	if dRec.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("throttled direct link expected X-Accel-Buffering: no, got %q", dRec.Header().Get("X-Accel-Buffering"))
	}
	dRate := float64(len(payload40k)) / dElapsed.Seconds()
	t.Logf("site-wide direct throttle: bytes=%d elapsed=%v rate=%.1f B/s limit=100000 B/s", len(payload40k), dElapsed, dRate)
	if dRate > 110000 || dRate < 20000 {
		t.Fatalf("site-wide direct throttle out of bounds: rate=%.1f B/s elapsed=%v", dRate, dElapsed)
	}
	if d.one("select downloads from links where id=$1", l1.s("id")).n("downloads") != 1 {
		t.Fatal("direct link download must charge maxDownloads once")
	}

	tZip := time.Now()
	zRec := callDrive("GET", "/api/v1/public/"+lDir.s("token")+"/download", "", nil, nil)
	zElapsed := time.Since(tZip)
	if zRec.Code != 200 || zRec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("throttled folder ZIP failed: %d %s", zRec.Code, zRec.Body.String())
	}
	if zRec.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("throttled folder ZIP expected X-Accel-Buffering: no, got %q", zRec.Header().Get("X-Accel-Buffering"))
	}
	zRate := float64(zRec.Body.Len()) / zElapsed.Seconds()
	t.Logf("site-wide ZIP throttle: bytes=%d elapsed=%v rate=%.1f B/s limit=100000 B/s", zRec.Body.Len(), zElapsed, zRate)
	if zRate > 110000 || zRate < 20000 {
		t.Fatalf("site-wide ZIP throttle out of bounds: rate=%.1f B/s elapsed=%v", zRate, zElapsed)
	}
	if zr, err := zip.NewReader(bytes.NewReader(zRec.Body.Bytes()), int64(zRec.Body.Len())); err != nil || len(zr.File) < 2 {
		t.Fatalf("throttled folder ZIP invalid: err=%v entries=%d", err, len(zr.File))
	}

	// 4. Per-owner monthly traffic accounting (LNK-07) + existing 429 reject behavior:
	//    u1 already accumulated >80 KB across l1 and lDir. With monthlyBytes=50000, a brand-new u1 link l3
	//    (0 bytes on l3 itself) is rejected with 429 traffic (0 downloads charged) and folder preflight rejects 429,
	//    while u2 (different owner) and u1's own authenticated download remain unaffected.
	l3 := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieU1, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"maxDownloads":5}`, f1)), jsonHdr))
	ver = decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"values":{"bytesPerSecond":0,"monthlyBytes":50000}}`, ver)), jsonHdr); r.Code != 200 {
		t.Fatalf("set monthlyBytes=50000 failed: %d %s", r.Code, r.Body.String())
	}

	rej := callDrive("GET", "/api/v1/public/"+l3.s("token")+"/download", "", nil, nil)
	if rej.Code != 429 || !strings.Contains(rej.Body.String(), `"traffic"`) {
		t.Fatalf("owner-level monthly reject on brand-new l3 expected 429 traffic, got %d %s", rej.Code, rej.Body.String())
	}
	if d.one("select downloads from links where id=$1", l3.s("id")).n("downloads") != 0 {
		t.Fatal("rejected 429 traffic download must not increment maxDownloads")
	}
	if r := callDrive("GET", "/api/v1/public/"+lDir.s("token")+"/download?queue=1", "", nil, nil); r.Code != 429 {
		t.Fatalf("folder bundle preflight under monthlyBytes expected 429, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/files/"+f1+"/download", cookieU1, nil, nil); r.Code != 200 || !bytes.Equal(r.Body.Bytes(), payload40k) {
		t.Fatalf("authenticated personal download must be unaffected by share monthly limit, got %d", r.Code)
	}

	// Owner u2 has independent monthly quota (0 -> 24 KB <= 50 KB succeeds; second download +24 KB -> 48 KB succeeds; third blocked mid-stream without exceeding 50 KB).
	u2Link := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieU2, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"maxDownloads":5}`, u2File)), jsonHdr))
	for i := 1; i <= 2; i++ {
		if r := callDrive("GET", "/api/v1/public/"+u2Link.s("token")+"/download", "", nil, nil); r.Code != 200 || !bytes.Equal(r.Body.Bytes(), payloadU2) {
			t.Fatalf("u2 download #%d within monthlyBytes expected 200, got %d len=%d", i, r.Code, r.Body.Len())
		}
	}
	u2Link2 := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieU2, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"maxDownloads":5}`, u2File)), jsonHdr))
	_ = callDrive("GET", "/api/v1/public/"+u2Link2.s("token")+"/download", "", nil, nil)
	u2ID := d.one("select id from users where username='lnk07-u2'").s("id")
	if usedU2 := d.one("select coalesce(sum(bytes),0) b from traffic where owner=$1", u2ID).n("b"); usedU2 > 50000 {
		t.Fatalf("owner u2 monthly traffic must not exceed monthlyBytes=50000, got %d", usedU2)
	}
}

// TestPublicLinkSiteThrottleOneMBPerSecLoopback verifies B1.20 LNK-07.1 site-wide per-connection
// throttling at 1 MB/s (±10%) over local HTTP loopback for both public single-file and public
// folder ZIP downloads. Note: loopback HTTP validates in-process pacing and content integrity only;
// it is not a substitute for real reverse-proxy (Nginx/Apache/Caddy) or live-network testing.
func TestPublicLinkSiteThrottleOneMBPerSecLoopback(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "lnk071-super", "superadmin", 64<<20)
	cookieU1 := seedUserSession(d, "lnk071-u1", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// Matches existing A3 UI decimal MB/s conversion in web/src/admin.ts
	// (createByteControl with perSecond:true, unitSystem:'decimal', byteUnitFactors.MB = 1000000n).
	const (
		targetBytesPerSec int64   = 1000000
		minAllowedRate    float64 = float64(targetBytesPerSec) * 0.90
		maxAllowedRate    float64 = float64(targetBytesPerSec) * 1.10
	)

	makePattern := func(size int, mul, add byte) []byte {
		out := make([]byte, size)
		for i := range out {
			out[i] = byte((byte(i)*mul + add) ^ byte(i>>8))
		}
		return out
	}
	mkFile := func(cookie, parent, name string, data []byte) string {
		t.Helper()
		b, ct := multipartBody(t, parent, name, data)
		r := callDrive("POST", "/api/v1/files", cookie, b, map[string]string{"Content-Type": ct})
		if r.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}
	mkFolder := func(cookie, parent, name string) string {
		t.Helper()
		r := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parent, name)), jsonHdr)
		if r.Code != 200 {
			t.Fatalf("mkdir %s failed: %d %s", name, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}

	// Modest synthetic payloads (~2.0 MB each, ~2.0s transfer at 1,000,000 B/s) avoid small-file
	// burst/setup-overhead distortion without performing a heavy stress test.
	singlePayload := makePattern(2000000, 37, 13)
	singleWantSHA := sha256.Sum256(singlePayload)
	part1 := makePattern(700000, 41, 3)
	part2 := makePattern(700000, 43, 7)
	part3 := makePattern(550000, 47, 11)

	singleFileID := mkFile(cookieU1, "", "lnk071-2mb.bin", singlePayload)
	dirID := mkFolder(cookieU1, "", "lnk071-bundle")
	subDirID := mkFolder(cookieU1, dirID, "nested")
	mkFile(cookieU1, dirID, "part1.bin", part1)
	mkFile(cookieU1, dirID, "part2.bin", part2)
	mkFile(cookieU1, subDirID, "part3.bin", part3)

	singleLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieU1, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"maxDownloads":3}`, singleFileID)), jsonHdr))
	folderLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieU1, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"maxDownloads":3}`, dirID)), jsonHdr))

	cfgVer := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil)).n("version")
	if r := callDrive("PATCH", "/api/v1/admin/settings/links", cookieSuper, strings.NewReader(fmt.Sprintf(
		`{"version":%d,"values":{"bytesPerSecond":%d,"monthlyBytes":0}}`, cfgVer, targetBytesPerSec)), jsonHdr); r.Code != 200 {
		t.Fatalf("set site bytesPerSecond=%d failed: %d %s", targetBytesPerSec, r.Code, r.Body.String())
	}
	cfgAfter := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", cookieSuper, nil, nil))
	if vals, ok := cfgAfter["values"].(map[string]any); !ok || M(vals).n("bytesPerSecond") != targetBytesPerSec {
		t.Fatalf("unexpected persisted bytesPerSecond: %v", cfgAfter)
	}

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)

	// Disable transparent gzip negotiation so response body length equals exact wire body bytes.
	client := &http.Client{
		Transport: &http.Transport{DisableCompression: true},
		Timeout:   20 * time.Second,
	}
	defer client.CloseIdleConnections()

	downloadLoopback := func(reqPath string) (*http.Response, []byte, time.Duration) {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+reqPath, nil)
		if err != nil {
			t.Fatalf("new request %s: %v", reqPath, err)
		}
		t0 := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("loopback GET %s: %v", reqPath, err)
		}
		body, readErr := io.ReadAll(resp.Body)
		closeErr := resp.Body.Close()
		elapsed := time.Since(t0)
		if readErr != nil {
			t.Fatalf("read body %s: %v", reqPath, readErr)
		}
		if closeErr != nil {
			t.Fatalf("close body %s: %v", reqPath, closeErr)
		}
		return resp, body, elapsed
	}
	assertRateWithinTenPct := func(label string, bodyLen int, elapsed time.Duration) {
		t.Helper()
		if elapsed <= 0 {
			t.Fatalf("%s: non-positive elapsed duration %v", label, elapsed)
		}
		avgBps := float64(bodyLen) / elapsed.Seconds()
		devPct := (avgBps - float64(targetBytesPerSec)) / float64(targetBytesPerSec) * 100
		t.Logf("LNK-07.1 loopback %s: configured=%d B/s (1 MB/s decimal UI) bodyBytes=%d elapsed=%v avgRate=%.1f B/s deviation=%+.2f%%",
			label, targetBytesPerSec, bodyLen, elapsed, avgBps, devPct)
		if avgBps < minAllowedRate || avgBps > maxAllowedRate {
			t.Fatalf("LNK-07.1 loopback %s rate outside ±10%% [%.0f, %.0f] B/s: configured=%d B/s bodyBytes=%d elapsed=%v avgRate=%.1f B/s deviation=%+.2f%%",
				label, minAllowedRate, maxAllowedRate, targetBytesPerSec, bodyLen, elapsed, avgBps, devPct)
		}
	}
	waitTrafficBilled := func(linkID string, want int64) int64 {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		var got int64
		for time.Now().Before(deadline) {
			got = d.one("select coalesce(sum(bytes),0) b from traffic where link=$1", linkID).n("b")
			if got == want {
				return got
			}
			time.Sleep(10 * time.Millisecond)
		}
		return got
	}

	// 1. Public single-file download over loopback HTTP at 1,000,000 B/s (1 MB/s decimal).
	sResp, sBody, sElapsed := downloadLoopback("/api/v1/public/" + singleLink.s("token") + "/download")
	if sResp.StatusCode != 200 {
		t.Fatalf("public single-file download expected 200, got %d body=%q", sResp.StatusCode, string(sBody[:min(len(sBody), 256)]))
	}
	if sResp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("public single-file throttle expected X-Accel-Buffering: no, got %q", sResp.Header.Get("X-Accel-Buffering"))
	}
	if ce := sResp.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("public single-file loopback expected uncompressed body, got Content-Encoding=%q", ce)
	}
	if len(sBody) != len(singlePayload) || sha256.Sum256(sBody) != singleWantSHA || !bytes.Equal(sBody, singlePayload) {
		t.Fatalf("public single-file content mismatch: got %d bytes want %d bytes", len(sBody), len(singlePayload))
	}
	assertRateWithinTenPct("public-single-file", len(sBody), sElapsed)
	if dl := d.one("select downloads from links where id=$1", singleLink.s("id")).n("downloads"); dl != 1 {
		t.Fatalf("public single-file expected downloads=1, got %d", dl)
	}
	if billed := waitTrafficBilled(singleLink.s("id"), int64(len(sBody))); billed != int64(len(sBody)) {
		t.Fatalf("public single-file expected traffic=%d, got %d", len(sBody), billed)
	}

	// 2. Public folder ZIP bundle download over loopback HTTP at 1,000,000 B/s (1 MB/s decimal).
	zResp, zBody, zElapsed := downloadLoopback("/api/v1/public/" + folderLink.s("token") + "/download")
	if zResp.StatusCode != 200 || zResp.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("public folder ZIP expected 200 application/zip, got %d ct=%q body=%q", zResp.StatusCode, zResp.Header.Get("Content-Type"), string(zBody[:min(len(zBody), 256)]))
	}
	if zResp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("public folder ZIP throttle expected X-Accel-Buffering: no, got %q", zResp.Header.Get("X-Accel-Buffering"))
	}
	if ce := zResp.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("public folder ZIP loopback expected uncompressed body, got Content-Encoding=%q", ce)
	}
	rawTotal := len(part1) + len(part2) + len(part3)
	if len(zBody) <= rawTotal {
		t.Fatalf("public folder ZIP body %d bytes must exceed raw payload total %d bytes", len(zBody), rawTotal)
	}
	assertRateWithinTenPct("public-folder-zip", len(zBody), zElapsed)

	zr, err := zip.NewReader(bytes.NewReader(zBody), int64(len(zBody)))
	if err != nil {
		t.Fatalf("public folder ZIP invalid archive: %v", err)
	}
	wantFiles := map[string][]byte{
		"lnk071-bundle/part1.bin":        part1,
		"lnk071-bundle/part2.bin":        part2,
		"lnk071-bundle/nested/part3.bin": part3,
	}
	gotFiles := map[string][]byte{}
	for _, zf := range zr.File {
		if strings.HasSuffix(zf.Name, "/") {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			t.Fatalf("open ZIP entry %s: %v", zf.Name, err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("read ZIP entry %s: %v", zf.Name, err)
		}
		gotFiles[zf.Name] = data
	}
	if len(gotFiles) != len(wantFiles) {
		t.Fatalf("public folder ZIP entry count mismatch: got %d want %d", len(gotFiles), len(wantFiles))
	}
	for name, want := range wantFiles {
		got, ok := gotFiles[name]
		if !ok || len(got) != len(want) || sha256.Sum256(got) != sha256.Sum256(want) || !bytes.Equal(got, want) {
			t.Fatalf("public folder ZIP entry %s content integrity mismatch (present=%v gotLen=%d wantLen=%d)", name, ok, len(got), len(want))
		}
	}
	if dl := d.one("select downloads from links where id=$1", folderLink.s("id")).n("downloads"); dl != 1 {
		t.Fatalf("public folder ZIP expected downloads=1, got %d", dl)
	}
	if billed := waitTrafficBilled(folderLink.s("id"), int64(len(zBody))); billed != int64(len(zBody)) {
		t.Fatalf("public folder ZIP expected traffic=%d, got %d", len(zBody), billed)
	}
	bundleMu.Lock()
	ga, gq := bundleActive, len(bundleQueue)
	bundleMu.Unlock()
	if ga != 0 || gq != 0 {
		t.Fatalf("public folder ZIP leaked bundle slot after completion: active=%d queue=%d", ga, gq)
	}
}

func TestTranscodeCacheEvictionRequeuesAndVersionInvalidation(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	cookieUser := seedUserSession(d, "tce-u", "user", 64<<20)
	cookieSuper := seedUserSession(d, "tce-sup", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	d.rows(`update settings set vals=vals||'{"transcode":true,"height":720}'::jsonb where section='media'`)

	origRunner := transcodeRunner
	t.Cleanup(func() { transcodeRunner = origRunner })
	transcodeRunner = func(ctx context.Context, input, output, mode string, height int64) {
		must(os.WriteFile(output, []byte(fmt.Sprintf("mp4-%dp-%s", height, filepath.Base(input))), 0600))
	}

	b1, ct1 := multipartBody(t, "", "ep1.mkv", []byte("episode1-hevc-v1-bytes"))
	up1 := callDrive("POST", "/api/v1/files", cookieUser, b1, map[string]string{"Content-Type": ct1})
	if up1.Code != 200 {
		t.Fatalf("upload v1: %d %s", up1.Code, up1.Body.String())
	}
	f1 := decodeJSON(t, up1)
	fileID, v1ID := f1.s("id"), f1.s("versionId")

	// 1. Enqueue & finish v1 transcode (720p cap per playback.go) -> 200 cache hit.
	q1 := callDrive("GET", "/api/v1/files/"+fileID+"/preview?mode=transcode", cookieUser, nil, nil)
	if q1.Code != 503 || decodeJSON(t, q1).s("status") != "queued" {
		t.Fatalf("initial v1 transcode expected 503 queued, got %d %s", q1.Code, q1.Body.String())
	}
	if !runOneTranscodeJob(d) {
		t.Fatal("expected transcode worker to process v1")
	}
	hit1 := callDrive("GET", "/api/v1/files/"+fileID+"/preview?mode=transcode", cookieUser, nil, nil)
	if hit1.Code != 200 || !strings.HasPrefix(hit1.Body.String(), "mp4-720p-") {
		t.Fatalf("v1 transcode cache hit failed: %d %q", hit1.Code, hit1.Body.String())
	}

	// 2. Evict media cache (clearMediaCache) -> direct derived() call (simulating TOCTOU miss) MUST re-queue
	//    via queueVideo (returning jobId + status=queued + versionId) instead of panicking with bare 503!
	if clr := callDrive("POST", "/api/v1/admin/media/cache/clear", cookieSuper, strings.NewReader(`{"category":"media"}`), jsonHdr); clr.Code != 200 {
		t.Fatalf("clear media cache: %d %s", clr.Code, clr.Body.String())
	}
	rowV1 := d.one(`select t.id,t.name,t.blob,t.pool,t.hash,t.size,t.version_id "versionId" from tree t where t.id=$1`, fileID)
	reqMiss := &request{
		db:     d,
		r:      httptest.NewRequest("GET", "/api/v1/files/"+fileID+"/preview?mode=transcode", nil),
		w:      httptest.NewRecorder(),
		method: "GET",
		status: 200,
		uid:    "tce-u",
		sid:    "tce-sid",
		role:   "user",
	}
	resAny := reqMiss.derived(rowV1, d.open(rowV1), "transcode", ".mp4", "video/mp4", d.settings("media"))
	resMap, ok := resAny.(M)
	if !ok || reqMiss.status != 503 || resMap.s("code") != "transcoding" || resMap.s("status") != "queued" || resMap.s("jobId") == "" || resMap.s("versionId") != v1ID {
		t.Fatalf("derived() transcode cache miss must atomically re-queue, got status=%d res=%#v", reqMiss.status, resAny)
	}
	if !runOneTranscodeJob(d) {
		t.Fatal("expected transcode worker to rebuild evicted v1")
	}
	hitAfterEvict := callDrive("GET", "/api/v1/files/"+fileID+"/preview?mode=transcode", cookieUser, nil, nil)
	if hitAfterEvict.Code != 200 || !strings.HasPrefix(hitAfterEvict.Body.String(), "mp4-720p-") {
		t.Fatalf("rebuilt v1 preview expected 200 mp4-720p, got %d %q", hitAfterEvict.Code, hitAfterEvict.Body.String())
	}

	// 3. Changing media.height (720 -> 480) invalidates the cached 720p key and queues a new 480p transcode.
	d.rows(`update settings set vals=vals||'{"height":480}'::jsonb where section='media'`)
	q480 := callDrive("GET", "/api/v1/files/"+fileID+"/preview?mode=transcode", cookieUser, nil, nil)
	if q480.Code != 503 {
		t.Fatalf("after height change expected 503 queued for 480p, got %d %q", q480.Code, q480.Body.String())
	}
	q480Body := decodeJSON(t, q480)
	if q480Body.s("status") != "queued" || q480Body.s("jobId") == resMap.s("jobId") {
		t.Fatalf("height change must queue a distinct 480p job, got %v", q480Body)
	}
	if !runOneTranscodeJob(d) {
		t.Fatal("expected worker to build 480p derivative")
	}
	hit480 := callDrive("GET", "/api/v1/files/"+fileID+"/preview?mode=transcode", cookieUser, nil, nil)
	if hit480.Code != 200 || !strings.HasPrefix(hit480.Body.String(), "mp4-480p-") {
		t.Fatalf("480p preview mismatch: %d %q", hit480.Code, hit480.Body.String())
	}
}
