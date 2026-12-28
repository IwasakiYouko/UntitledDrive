// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func makeAssetMultipart(t *testing.T, field, filename string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, w.FormDataContentType()
}

func makePNGWithText(t *testing.T, w, h int, secret string) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{R: 180, G: 60, B: 115, A: 220})
		}
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	if secret == "" {
		return raw.Bytes()
	}
	// Inject a valid PNG tEXt chunk right before IEND (last 12 bytes) to verify server re-encoding strips metadata.
	b := raw.Bytes()
	payload := append([]byte("Comment\x00"), []byte(secret)...)
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(payload)))
	chunk.WriteString("tEXt")
	chunk.Write(payload)
	_ = binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(append([]byte("tEXt"), payload...)))
	out := make([]byte, 0, len(b)+chunk.Len())
	out = append(out, b[:len(b)-12]...)
	out = append(out, chunk.Bytes()...)
	out = append(out, b[len(b)-12:]...)
	return out
}

func makeJPEGWithComment(t *testing.T, w, h int, comment string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: 47, G: 91, B: 211, A: 255})
		}
	}
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	b := raw.Bytes()
	// Insert a JPEG COM marker (0xFF 0xFE) right after SOI (0xFF 0xD8).
	var com bytes.Buffer
	com.Write([]byte{0xff, 0xfe})
	_ = binary.Write(&com, binary.BigEndian, uint16(len(comment)+2))
	com.WriteString(comment)
	out := make([]byte, 0, len(b)+com.Len())
	out = append(out, b[:2]...)
	out = append(out, com.Bytes()...)
	out = append(out, b[2:]...)
	return out
}

func makeOversizedPNGHeader(w, h uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	_ = binary.Write(&buf, binary.BigEndian, uint32(13))
	var ihdr bytes.Buffer
	ihdr.WriteString("IHDR")
	_ = binary.Write(&ihdr, binary.BigEndian, w)
	_ = binary.Write(&ihdr, binary.BigEndian, h)
	ihdr.Write([]byte{8, 6, 0, 0, 0})
	buf.Write(ihdr.Bytes())
	_ = binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(ihdr.Bytes()))
	return buf.Bytes()
}

func TestAssetValidationAndReencodeUnit(t *testing.T) {
	// PNG with injected tEXt metadata must re-encode cleanly to 256x256 without retaining metadata.
	srcPNG := makePNGWithText(t, 320, 180, "RAW-PRIVATE-EXIF-MARKER")
	decoded := decodeAssetImage(srcPNG)
	out := renderSquarePNG(decoded, 256)
	if bytes.Contains(out, []byte("RAW-PRIVATE-EXIF-MARKER")) {
		t.Fatal("re-encoded PNG leaked original metadata")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 256 || cfg.Height != 256 {
		t.Fatalf("expected 256x256 PNG, got %+v err=%v", cfg, err)
	}

	// WebP header parser must parse VP8L / VP8X dimensions without invoking external tools.
	vp8x := make([]byte, 30)
	copy(vp8x[0:4], "RIFF")
	copy(vp8x[8:12], "WEBP")
	copy(vp8x[12:16], "VP8X")
	// 8001 - 1 = 8000 = 0x001f40; 100 - 1 = 99 = 0x000063
	vp8x[24], vp8x[25], vp8x[26] = 0x40, 0x1f, 0x00
	vp8x[27], vp8x[28], vp8x[29] = 0x63, 0x00, 0x00
	w, h, ok := webpDimensions(vp8x)
	if !ok || w != 8001 || h != 100 {
		t.Fatalf("unexpected VP8X dimensions: %dx%d ok=%v", w, h, ok)
	}
}

func TestPersonalAvatarFlowAndSecurity(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "av-a", "user", 64<<20)
	cookieB := seedUserSession(d, "av-b", "user", 64<<20)
	cookieC := seedUserSession(d, "av-c", "user", 64<<20)
	cookieAdmin := seedUserSession(d, "av-adm", "admin", 64<<20)
	cookieSuper := seedUserSession(d, "av-sup", "superadmin", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	// Compatibility check: schema_version remains {1,2,3,4} and storage_revision includes 3.
	if v := d.one("select array_agg(v order by v)::text versions from schema_version").s("versions"); v != "{1,2,3,4}" {
		t.Fatalf("unexpected schema_version: %s", v)
	}
	if d.one("select v from storage_revision where v=3") == nil {
		t.Fatal("expected storage_revision 3 for assets migration")
	}

	// Unauthenticated requests are rejected with 401.
	if rec := callDrive("GET", "/api/v1/me/avatar", "", nil, nil); rec.Code != 401 {
		t.Fatalf("expected 401 for unauthenticated /me/avatar, got %d", rec.Code)
	}
	if rec := callDrive("GET", "/api/v1/users/av-a/avatar", "", nil, nil); rec.Code != 401 {
		t.Fatalf("expected 401 for unauthenticated /users/av-a/avatar, got %d", rec.Code)
	}

	// Same-origin write protection: missing Origin rejected with 403.
	jpgBytes := makeJPEGWithComment(t, 320, 160, "PERSONAL-ORIGINAL-MARKER")
	bodyNoOrig, ctNoOrig := makeAssetMultipart(t, "file", "me.jpg", jpgBytes)
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieA, bodyNoOrig, map[string]string{"Content-Type": ctNoOrig, "Origin": ""}); rec.Code != 403 {
		t.Fatalf("expected 403 without Origin, got %d %s", rec.Code, rec.Body.String())
	}

	// Preferences must reject image / avatar / data: stuffing while keeping normal UI preferences working.
	if rec := callDrive("PATCH", "/api/v1/me", cookieA, strings.NewReader(`{"preferences":{"avatar":"data:image/png;base64,AAAA"}}`), map[string]string{"Content-Type": "application/json"}); rec.Code != 400 {
		t.Fatalf("expected 400 stuffing avatar in preferences, got %d", rec.Code)
	}
	if rec := callDrive("PATCH", "/api/v1/me", cookieA, strings.NewReader(`{"preferences":{"language":"ja","columns":["size","updatedAt"]}}`), map[string]string{"Content-Type": "application/json"}); rec.Code != 200 {
		t.Fatalf("expected 200 for normal preferences, got %d %s", rec.Code, rec.Body.String())
	}

	// External URL JSON payload must be rejected.
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieA, strings.NewReader(`{"url":"https://evil.example/avatar.png"}`), map[string]string{"Content-Type": "application/json"}); rec.Code != 400 {
		t.Fatalf("expected 400 for JSON external URL, got %d", rec.Code)
	}

	// SVG disguised as .png must be rejected with 415.
	svgBody, svgCT := makeAssetMultipart(t, "file", "avatar.png", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieA, svgBody, map[string]string{"Content-Type": svgCT}); rec.Code != 415 {
		t.Fatalf("expected 415 for SVG upload, got %d %s", rec.Code, rec.Body.String())
	}

	// GIF must be rejected with 415 (not in PNG/JPEG/WebP allowlist).
	gifBody, gifCT := makeAssetMultipart(t, "file", "a.gif", []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;"))
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieA, gifBody, map[string]string{"Content-Type": gifCT}); rec.Code != 415 {
		t.Fatalf("expected 415 for GIF upload, got %d", rec.Code)
	}

	// Oversized upload (> 2 MiB) must be rejected with 413.
	bigBody, bigCT := makeAssetMultipart(t, "file", "huge.png", bytes.Repeat([]byte{0}, (2<<20)+1024))
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieA, bigBody, map[string]string{"Content-Type": bigCT}); rec.Code != 413 {
		t.Fatalf("expected 413 for >2 MiB upload, got %d %s", rec.Code, rec.Body.String())
	}

	// Oversized declared pixel dimension (8001x1) rejected before pixel allocation with 400.
	dimBody, dimCT := makeAssetMultipart(t, "file", "bomb.png", makeOversizedPNGHeader(8001, 1))
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieA, dimBody, map[string]string{"Content-Type": dimCT}); rec.Code != 400 {
		t.Fatalf("expected 400 for 8001x1 declared PNG, got %d %s", rec.Code, rec.Body.String())
	}

	// Valid JPEG upload succeeds, stores re-encoded 256x256 PNG under BULK_DIR/default/avatars/, strips original comment.
	upBody, upCT := makeAssetMultipart(t, "file", "photo.jpg", jpgBytes)
	upRec := callDrive("PUT", "/api/v1/me/avatar", cookieA, upBody, map[string]string{"Content-Type": upCT})
	if upRec.Code != 200 {
		t.Fatalf("upload avatar failed: %d %s", upRec.Code, upRec.Body.String())
	}
	uA := decodeJSON(t, upRec)
	if !uA.b("hasAvatar") || !strings.HasPrefix(uA.s("avatarUrl"), "/api/v1/users/av-a/avatar?v=") {
		t.Fatalf("unexpected avatar fields in response: %v", uA)
	}
	firstID := d.one("select avatar_id from users where id='av-a'").s("avatar_id")
	firstPath := filepath.Join(bulkRoot, "default", "avatars", firstID+".png")
	diskBytes, err := os.ReadFile(firstPath)
	if err != nil {
		t.Fatalf("expected avatar file in BULK_DIR: %v", err)
	}
	if bytes.Contains(diskBytes, []byte("PERSONAL-ORIGINAL-MARKER")) {
		t.Fatal("raw original JPEG comment leaked to stored avatar")
	}

	// Self read returns 256x256 PNG with private/no-store + nosniff + sandbox CSP.
	selfRec := callDrive("GET", "/api/v1/me/avatar", cookieA, nil, nil)
	if selfRec.Code != 200 || selfRec.Header().Get("Content-Type") != "image/png" || selfRec.Header().Get("Cache-Control") != "private, no-store" || selfRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected self avatar response: %d %v", selfRec.Code, selfRec.Header())
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(selfRec.Body.Bytes()))
	if err != nil || cfg.Width != 256 || cfg.Height != 256 {
		t.Fatalf("expected 256x256 PNG response, got %+v err=%v", cfg, err)
	}

	// Visibility: unrelated user av-c gets 404; av-b gets 404 before share, 200 after share; admin gets 200.
	if rec := callDrive("GET", "/api/v1/users/av-a/avatar", cookieC, nil, nil); rec.Code != 404 {
		t.Fatalf("expected 404 for unrelated user, got %d", rec.Code)
	}
	if rec := callDrive("GET", "/api/v1/users/av-a/avatar", cookieB, nil, nil); rec.Code != 404 {
		t.Fatalf("expected 404 before share, got %d", rec.Code)
	}
	folderRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"Team"}`), map[string]string{"Content-Type": "application/json"})
	if folderRec.Code != 200 {
		t.Fatalf("create folder: %d", folderRec.Code)
	}
	d.rows("insert into shares(id,file,uid,permission) values('sh-av',$1,'av-b','read')", decodeJSON(t, folderRec).s("id"))
	if rec := callDrive("GET", "/api/v1/users/av-a/avatar", cookieB, nil, nil); rec.Code != 200 {
		t.Fatalf("expected 200 for share peer, got %d", rec.Code)
	}
	sharesRec := callDrive("GET", "/api/v1/shares", cookieB, nil, nil)
	if sharesRec.Code != 200 || !strings.Contains(sharesRec.Body.String(), "/api/v1/users/av-a/avatar?v="+firstID) {
		t.Fatalf("expected ownerAvatarUrl in /shares, got %d %s", sharesRec.Code, sharesRec.Body.String())
	}
	if rec := callDrive("GET", "/api/v1/users/av-a/avatar", cookieAdmin, nil, nil); rec.Code != 200 {
		t.Fatalf("expected 200 for admin, got %d", rec.Code)
	}

	// Replace avatar removes superseded file; invalid follow-up upload preserves current avatar.
	badFollow, badFollowCT := makeAssetMultipart(t, "file", "bad.png", []byte("not-a-png"))
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieA, badFollow, map[string]string{"Content-Type": badFollowCT}); rec.Code != 415 {
		t.Fatalf("expected 415 for invalid replacement, got %d", rec.Code)
	}
	if d.one("select avatar_id from users where id='av-a'").s("avatar_id") != firstID {
		t.Fatal("failed replacement must preserve existing avatar")
	}
	png2 := makePNGWithText(t, 128, 128, "SECOND-SECRET")
	repBody, repCT := makeAssetMultipart(t, "file", "second.png", png2)
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieA, repBody, map[string]string{"Content-Type": repCT}); rec.Code != 200 {
		t.Fatalf("replace avatar failed: %d %s", rec.Code, rec.Body.String())
	}
	secondID := d.one("select avatar_id from users where id='av-a'").s("avatar_id")
	if secondID == firstID {
		t.Fatal("expected new avatar_id on replace")
	}
	if _, err := os.Stat(firstPath); !os.IsNotExist(err) {
		t.Fatalf("expected superseded avatar file removed, stat err=%v", err)
	}

	// Self DELETE removes avatar and restores initial-letter state.
	if rec := callDrive("DELETE", "/api/v1/me/avatar", cookieA, nil, nil); rec.Code != 204 {
		t.Fatalf("delete own avatar: %d %s", rec.Code, rec.Body.String())
	}
	if rec := callDrive("GET", "/api/v1/me/avatar", cookieA, nil, nil); rec.Code != 404 {
		t.Fatalf("expected 404 after deleting avatar, got %d", rec.Code)
	}
	meAfter := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieA, nil, nil))
	if meAfter.b("hasAvatar") || meAfter.s("avatarUrl") != "" {
		t.Fatalf("expected cleared avatar state in /me, got %v", meAfter)
	}
	if _, err := os.Stat(filepath.Join(bulkRoot, "default", "avatars", secondID+".png")); !os.IsNotExist(err) {
		t.Fatalf("expected deleted avatar file removed from disk")
	}

	// Admin can clear a normal user's avatar, but cannot clear a superadmin's avatar.
	reUpBody, reUpCT := makeAssetMultipart(t, "file", "again.png", png2)
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieA, reUpBody, map[string]string{"Content-Type": reUpCT}); rec.Code != 200 {
		t.Fatalf("re-upload av-a: %d", rec.Code)
	}
	supUpBody, supUpCT := makeAssetMultipart(t, "file", "sup.png", png2)
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieSuper, supUpBody, map[string]string{"Content-Type": supUpCT}); rec.Code != 200 {
		t.Fatalf("upload av-sup: %d", rec.Code)
	}
	if rec := callDrive("DELETE", "/api/v1/admin/users/av-a/avatar", cookieAdmin, nil, nil); rec.Code != 204 {
		t.Fatalf("admin clear normal user avatar: %d %s", rec.Code, rec.Body.String())
	}
	if d.one("select avatar_id from users where id='av-a'").s("avatar_id") != "" {
		t.Fatal("expected av-a avatar cleared by admin")
	}
	if rec := callDrive("DELETE", "/api/v1/admin/users/av-sup/avatar", cookieAdmin, nil, nil); rec.Code != 403 {
		t.Fatalf("expected 403 when ordinary admin clears superadmin avatar, got %d", rec.Code)
	}
}

func TestSiteLogoSuperadminAndReset(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	cookieUser := seedUserSession(d, "lg-u", "user", 64<<20)
	cookieAdmin := seedUserSession(d, "lg-adm", "admin", 64<<20)
	cookieSuper := seedUserSession(d, "lg-sup", "superadmin", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	// Initially default brand: customLogo=false and /site/logo returns 404.
	siteBefore := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	if siteBefore.b("customLogo") || siteBefore.s("logoUrl") != "" {
		t.Fatalf("expected default brand before upload, got %v", siteBefore)
	}
	if rec := callDrive("GET", "/api/v1/site/logo", "", nil, nil); rec.Code != 404 {
		t.Fatalf("expected 404 before custom logo set, got %d", rec.Code)
	}

	// Regular user and ordinary admin cannot set or delete site logo (superadmin only).
	logoPNG := makePNGWithText(t, 300, 200, "SITE-LOGO-RAW-META")
	for _, tc := range []struct {
		name, cookie string
	}{{"user", cookieUser}, {"admin", cookieAdmin}} {
		b, ct := makeAssetMultipart(t, "file", "logo.png", logoPNG)
		if rec := callDrive("PUT", "/api/v1/admin/site/logo", tc.cookie, b, map[string]string{"Content-Type": ct}); rec.Code != 403 {
			t.Fatalf("expected 403 for %s PUT site logo, got %d", tc.name, rec.Code)
		}
		if rec := callDrive("DELETE", "/api/v1/admin/site/logo", tc.cookie, nil, nil); rec.Code != 403 {
			t.Fatalf("expected 403 for %s DELETE site logo, got %d", tc.name, rec.Code)
		}
	}

	// Generic PATCH /admin/settings/site must reject injected logoUrl / external URL fields.
	siteCfg := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/site", cookieSuper, nil, nil))
	injectPayload := `{"version":` + siteCfg.s("version") + `,"values":{"siteName":"阳子云空间","logoUrl":"https://evil.example/x.svg"}}`
	if rec := callDrive("PATCH", "/api/v1/admin/settings/site", cookieSuper, strings.NewReader(injectPayload), map[string]string{"Content-Type": "application/json"}); rec.Code != 400 {
		t.Fatalf("expected 400 injecting logoUrl in site settings, got %d %s", rec.Code, rec.Body.String())
	}

	// Superadmin SVG upload rejected; valid PNG succeeds and generates 256/64/32/180 PNGs.
	svgBody, svgCT := makeAssetMultipart(t, "file", "logo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	if rec := callDrive("PUT", "/api/v1/admin/site/logo", cookieSuper, svgBody, map[string]string{"Content-Type": svgCT}); rec.Code != 415 {
		t.Fatalf("expected 415 for SVG logo, got %d", rec.Code)
	}
	upBody, upCT := makeAssetMultipart(t, "file", "logo.png", logoPNG)
	upRec := callDrive("PUT", "/api/v1/admin/site/logo", cookieSuper, upBody, map[string]string{"Content-Type": upCT})
	if upRec.Code != 200 {
		t.Fatalf("superadmin PUT site logo failed: %d %s", upRec.Code, upRec.Body.String())
	}
	res := decodeJSON(t, upRec)
	if !res.b("customLogo") || !strings.HasPrefix(res.s("logoUrl"), "/api/v1/site/logo?size=256&v=") || !strings.HasPrefix(res.s("faviconUrl"), "/api/v1/site/logo?size=32&v=") {
		t.Fatalf("unexpected site logo payload: %v", res)
	}
	assetID := d.one("select asset_id from site_assets where kind='logo'").s("asset_id")

	// Public unauthenticated /site and /site/logo serve re-encoded PNGs for all sizes without raw metadata.
	sitePublic := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	if !sitePublic.b("customLogo") || sitePublic.s("logoUrl") != res.s("logoUrl") {
		t.Fatalf("public /site did not reflect custom logo: %v", sitePublic)
	}
	for _, sz := range []int{256, 64, 32, 180} {
		rec := callDrive("GET", "/api/v1/site/logo?size="+strconv.Itoa(sz)+"&v="+assetID, "", nil, nil)
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("public site logo size %d failed: %d %v", sz, rec.Code, rec.Header())
		}
		if bytes.Contains(rec.Body.Bytes(), []byte("SITE-LOGO-RAW-META")) {
			t.Fatalf("site logo size %d leaked raw metadata", sz)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
		if err != nil || cfg.Width != sz || cfg.Height != sz {
			t.Fatalf("expected %dx%d PNG, got %+v err=%v", sz, sz, cfg, err)
		}
	}
	if rec := callDrive("GET", "/api/v1/site/logo?size=999", "", nil, nil); rec.Code != 400 {
		t.Fatalf("expected 400 for invalid logo size, got %d", rec.Code)
	}

	// Superadmin DELETE restores default brand and removes files from BULK_DIR/default/brand/.
	if rec := callDrive("DELETE", "/api/v1/admin/site/logo", cookieSuper, nil, nil); rec.Code != 204 {
		t.Fatalf("delete site logo failed: %d %s", rec.Code, rec.Body.String())
	}
	siteAfter := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	if siteAfter.b("customLogo") || siteAfter.s("logoUrl") != "" {
		t.Fatalf("expected default brand restored, got %v", siteAfter)
	}
	if rec := callDrive("GET", "/api/v1/site/logo", "", nil, nil); rec.Code != 404 {
		t.Fatalf("expected 404 after restoring default brand, got %d", rec.Code)
	}
	for _, sz := range siteLogoSizes {
		if _, err := os.Stat(filepath.Join(bulkRoot, "default", "brand", assetID+"-"+strconv.Itoa(sz)+".png")); !os.IsNotExist(err) {
			t.Fatalf("expected brand file %d removed after reset", sz)
		}
	}
}

func catchProblem(fn func()) (p problem, panicked bool) {
	defer func() {
		if x := recover(); x != nil {
			panicked = true
			if pr, ok := x.(problem); ok {
				p = pr
			} else {
				p = problem{500, "panic", fmt.Sprint(x)}
			}
		}
	}()
	fn()
	return problem{}, false
}

func copySnapshotDir(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(dst, 0700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		b, err := os.ReadFile(filepath.Join(src, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, entry.Name()), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func initEmptyInstanceWithKey(t *testing.T, admin *db, root, name string, keyBytes []byte) {
	t.Helper()
	admin.rows("create database " + name)
	stateDir := filepath.Join(root, name, "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(stateDir, "master.key")
	if err := os.WriteFile(keyPath, keyBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(keyPath, 0600); err != nil {
		t.Fatal(err)
	}
	regressionStart(t, root, name, "startup")
}

func TestAvatarAndSiteLogoBackupVerifyRestore(t *testing.T) {
	root, d := setupDriveFixture(t)
	cookieSuper := seedUserSession(d, "bk-sup", "superadmin", 64<<20)
	_ = seedUserSession(d, "bk-plain", "user", 64<<20)

	stateDir := filepath.Join(root, "postgres", "state")
	keyBytes, err := os.ReadFile(filepath.Join(stateDir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(root, "backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_STATE", stateDir)
	t.Setenv("DRIVE_BACKUP", backupDir)

	// Seed avatar (for bk-sup only), custom site logo, and a normal file blob.
	avBody, avCT := makeAssetMultipart(t, "file", "sup.jpg", makeJPEGWithComment(t, 280, 200, "BK-AVATAR-RAW"))
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieSuper, avBody, map[string]string{"Content-Type": avCT}); rec.Code != 200 {
		t.Fatalf("upload avatar: %d %s", rec.Code, rec.Body.String())
	}
	avatarID := d.one("select avatar_id from users where id='bk-sup'").s("avatar_id")
	origAvatarBytes := callDrive("GET", "/api/v1/me/avatar", cookieSuper, nil, nil).Body.Bytes()

	lgBody, lgCT := makeAssetMultipart(t, "file", "logo.png", makePNGWithText(t, 300, 300, "BK-LOGO-RAW"))
	if rec := callDrive("PUT", "/api/v1/admin/site/logo", cookieSuper, lgBody, map[string]string{"Content-Type": lgCT}); rec.Code != 200 {
		t.Fatalf("upload site logo: %d %s", rec.Code, rec.Body.String())
	}
	logoID := d.one("select asset_id from site_assets where kind='logo'").s("asset_id")
	origLogo32 := callDrive("GET", "/api/v1/site/logo?size=32", "", nil, nil).Body.Bytes()
	origLogo256 := callDrive("GET", "/api/v1/site/logo?size=256", "", nil, nil).Body.Bytes()

	fileBody, fileCT := multipartBody(t, "", "note.txt", []byte("backup-content-check"))
	if rec := callDrive("POST", "/api/v1/files", cookieSuper, fileBody, map[string]string{"Content-Type": fileCT}); rec.Code != 200 {
		t.Fatalf("upload file: %d %s", rec.Code, rec.Body.String())
	}

	// Create logical snapshot and verify via admin verify endpoint.
	d.rows("begin isolation level repeatable read")
	snapSize := d.snapshot("snap1")
	d.rows("commit")
	d.rows("insert into snapshots(id,status,size) values('snap1','ready',$1)", snapSize)
	vRec := callDrive("POST", "/api/v1/admin/backup/snap1/verify", cookieSuper, nil, nil)
	if vRec.Code != 200 {
		t.Fatalf("verify snap1 failed: %d %s", vRec.Code, vRec.Body.String())
	}
	vm := decodeJSON(t, vRec)
	if !vm.b("verified") || vm.n("size") != snapSize {
		t.Fatalf("unexpected verify result: %v (want size %d)", vm, snapSize)
	}

	// Replace & delete live avatar and reset live site logo -> snap1 must remain independently verifiable and restorable.
	avBody2, avCT2 := makeAssetMultipart(t, "file", "sup2.png", makePNGWithText(t, 128, 128, ""))
	if rec := callDrive("PUT", "/api/v1/me/avatar", cookieSuper, avBody2, map[string]string{"Content-Type": avCT2}); rec.Code != 200 {
		t.Fatalf("replace avatar: %d", rec.Code)
	}
	if rec := callDrive("DELETE", "/api/v1/me/avatar", cookieSuper, nil, nil); rec.Code != 204 {
		t.Fatalf("delete avatar: %d", rec.Code)
	}
	if rec := callDrive("DELETE", "/api/v1/admin/site/logo", cookieSuper, nil, nil); rec.Code != 204 {
		t.Fatalf("reset site logo: %d", rec.Code)
	}
	if rec := callDrive("POST", "/api/v1/admin/backup/snap1/verify", cookieSuper, nil, nil); rec.Code != 200 {
		t.Fatalf("snap1 must stay verifiable after live removal: %d %s", rec.Code, rec.Body.String())
	}

	// Missing avatar asset in snapshot must fail verification (never falsely verified).
	copySnapshotDir(t, filepath.Join(backupDir, "snap1"), filepath.Join(backupDir, "snapmiss"))
	// Re-seal manifest for snapmiss key, then remove the avatar file.
	manifestBytes, err := os.ReadFile(filepath.Join(backupDir, "snapmiss", "manifest"))
	if err != nil {
		t.Fatal(err)
	}
	mHash := fmt.Sprintf("%x", sha256.Sum256(manifestBytes))
	if err := os.WriteFile(filepath.Join(backupDir, "snapmiss", "seal"), []byte(seal("snapmiss:"+mHash)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(backupDir, "snapmiss", "asset-avatar-"+avatarID+".png")); err != nil {
		t.Fatal(err)
	}
	if p, ok := catchProblem(func() { inspectSnapshot("snapmiss", nil, "") }); !ok || p.status != 503 {
		t.Fatalf("expected 503 for missing avatar in snapshot, got ok=%v problem=%+v", ok, p)
	}
	if rec := callDrive("POST", "/api/v1/admin/backup/snapmiss/verify", cookieSuper, nil, nil); rec.Code != 503 {
		t.Fatalf("expected HTTP 503 verifying snapmiss, got %d %s", rec.Code, rec.Body.String())
	}

	// Corrupted site logo asset in snapshot must fail verification with 503 integrity.
	copySnapshotDir(t, filepath.Join(backupDir, "snap1"), filepath.Join(backupDir, "snapbad"))
	if err := os.WriteFile(filepath.Join(backupDir, "snapbad", "seal"), []byte(seal("snapbad:"+mHash)), 0600); err != nil {
		t.Fatal(err)
	}
	badBrandPath := filepath.Join(backupDir, "snapbad", fmt.Sprintf("asset-brand-%s-32.png", logoID))
	badBytes, err := os.ReadFile(badBrandPath)
	if err != nil {
		t.Fatal(err)
	}
	badBytes[len(badBytes)-1] ^= 0xff
	if err := os.WriteFile(badBrandPath, badBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if p, ok := catchProblem(func() { inspectSnapshot("snapbad", nil, "") }); !ok || p.code != "integrity" {
		t.Fatalf("expected integrity error for corrupted site logo, got ok=%v problem=%+v", ok, p)
	}
	if rec := callDrive("POST", "/api/v1/admin/backup/snapbad/verify", cookieSuper, nil, nil); rec.Code != 503 {
		t.Fatalf("expected HTTP 503 verifying snapbad, got %d %s", rec.Code, rec.Body.String())
	}

	// Prepare fresh empty instance "restored1" and verify failed corrupted restore leaves it clean.
	initEmptyInstanceWithKey(t, d, root, "restored1", keyBytes)
	origBulk := bulk
	r1Bulk, err := os.OpenRoot(filepath.Join(root, "restored1", "bulk"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		r1Bulk.Close()
		bulk = origBulk
	}()
	bulk = r1Bulk
	t.Setenv("DRIVE_PG_DATABASE", "restored1")
	t.Setenv("DRIVE_STATE", filepath.Join(root, "restored1", "state"))
	d1 := connect()
	defer d1.close()

	d1.rows("begin")
	if p, ok := catchProblem(func() { d1.restoreSnapshot("snapbad") }); !ok || p.code != "integrity" {
		t.Fatalf("expected corrupted restore failure, got ok=%v problem=%+v", ok, p)
	}
	d1.rows("rollback")
	if d1.one("select id from users limit 1") != nil || d1.one("select kind from site_assets limit 1") != nil {
		t.Fatal("failed restore leaked DB rows into target instance")
	}
	if _, err := os.Stat(filepath.Join(root, "restored1", "bulk", "default", "avatars", avatarID+".png")); !os.IsNotExist(err) {
		t.Fatal("failed restore leaked avatar file into target BULK_DIR")
	}

	// Restore valid snap1 into fresh empty instance "restored1" and verify avatar, site logo, and non-empty guard.
	d1.rows("begin")
	d1.restoreSnapshot("snap1")
	d1.rows("commit")

	// Re-create a session on restored1 for bk-sup (sessions are intentionally not replayed by restore).
	tok1 := id()
	d1.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'bk-sup','password','test',now()+interval '1 hour')", id(), digest(tok1))
	cookieSupRestored := seal(tok1)
	tokPlain := id()
	d1.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'bk-plain','password','test',now()+interval '1 hour')", id(), digest(tokPlain))
	cookiePlainRestored := seal(tokPlain)

	gotAv := callDrive("GET", "/api/v1/me/avatar", cookieSupRestored, nil, nil)
	if gotAv.Code != 200 || !bytes.Equal(gotAv.Body.Bytes(), origAvatarBytes) {
		t.Fatalf("restored avatar mismatch: code=%d len=%d want=%d", gotAv.Code, gotAv.Body.Len(), len(origAvatarBytes))
	}
	if rec := callDrive("GET", "/api/v1/me/avatar", cookiePlainRestored, nil, nil); rec.Code != 404 {
		t.Fatalf("expected 404 for user without avatar after restore, got %d", rec.Code)
	}
	restoredSite := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	if !restoredSite.b("customLogo") || !strings.HasPrefix(restoredSite.s("logoUrl"), "/api/v1/site/logo?size=256&v="+logoID) {
		t.Fatalf("restored /site missing custom logo: %v", restoredSite)
	}
	if got32 := callDrive("GET", "/api/v1/site/logo?size=32", "", nil, nil); got32.Code != 200 || !bytes.Equal(got32.Body.Bytes(), origLogo32) {
		t.Fatalf("restored logo 32 mismatch: code=%d", got32.Code)
	}
	if got256 := callDrive("GET", "/api/v1/site/logo?size=256", "", nil, nil); got256.Code != 200 || !bytes.Equal(got256.Body.Bytes(), origLogo256) {
		t.Fatalf("restored logo 256 mismatch: code=%d", got256.Code)
	}
	if rec := callDrive("GET", "/api/v1/files", cookieSupRestored, nil, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "note.txt") {
		t.Fatalf("restored file listing missing note.txt: %d %s", rec.Code, rec.Body.String())
	}

	// Non-empty guard: restoring again onto restored1 must fail 409 without disturbing existing data.
	d1.rows("begin")
	if p, ok := catchProblem(func() { d1.restoreSnapshot("snap1") }); !ok || p.status != 409 || p.code != "nonempty" {
		t.Fatalf("expected 409 nonempty on non-empty target, got ok=%v problem=%+v", ok, p)
	}
	d1.rows("rollback")
	if gotAv2 := callDrive("GET", "/api/v1/me/avatar", cookieSupRestored, nil, nil); gotAv2.Code != 200 || !bytes.Equal(gotAv2.Body.Bytes(), origAvatarBytes) {
		t.Fatalf("existing avatar damaged after rejected restore: code=%d", gotAv2.Code)
	}

	// Backward compatibility: legacy snapshot without avatar_id, site_assets, or _asset verifies and restores cleanly.
	legacyDir := filepath.Join(backupDir, "snaplegacy")
	if err := os.MkdirAll(legacyDir, 0700); err != nil {
		t.Fatal(err)
	}
	var legacyManifest bytes.Buffer
	for _, row := range []snapshotRow{
		{Table: "settings", Row: json.RawMessage(`{"section":"site","version":1,"vals":{"siteName":"LegacySite","locale":"zh-CN","theme":"system"}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"auth","version":1,"vals":{"registration":false,"approval":true,"emailLogin":false,"adminIdle":30,"defaultQuota":10737418240}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"providers","version":1,"vals":{"enabled":false,"providers":[]}}`)},
		{Table: "settings", Row: json.RawMessage(`{"section":"smtp","version":1,"vals":{"enabled":false}}`)},
		{Table: "users", Row: json.RawMessage(`{"id":"leg-sup","username":"legsup","display_name":"Legacy Admin","email":"","verified":false,"password":"invalid","role":"superadmin","status":"active","quota":0,"pool":null,"preferences":{},"totp":"","last_step":-1,"recovery":[],"created":"2026-01-01T00:00:00Z"}`)},
	} {
		fmt.Fprintln(&legacyManifest, seal(jsonStr(row)))
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "manifest"), legacyManifest.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	legHash := fmt.Sprintf("%x", sha256.Sum256(legacyManifest.Bytes()))
	if err := os.WriteFile(filepath.Join(legacyDir, "seal"), []byte(seal("snaplegacy:"+legHash)), 0600); err != nil {
		t.Fatal(err)
	}
	if gotSize := inspectSnapshot("snaplegacy", nil, ""); gotSize != 0 {
		t.Fatalf("expected 0 content bytes for legacy snapshot, got %d", gotSize)
	}
	initEmptyInstanceWithKey(t, d, root, "restored2", keyBytes)
	r2Bulk, err := os.OpenRoot(filepath.Join(root, "restored2", "bulk"))
	if err != nil {
		t.Fatal(err)
	}
	defer r2Bulk.Close()
	bulk = r2Bulk
	t.Setenv("DRIVE_PG_DATABASE", "restored2")
	t.Setenv("DRIVE_STATE", filepath.Join(root, "restored2", "state"))
	d2 := connect()
	defer d2.close()
	d2.rows("begin")
	d2.restoreSnapshot("snaplegacy")
	d2.rows("commit")
	legUser := d2.one("select id,avatar_id from users where id='leg-sup'")
	if legUser == nil || legUser.s("avatar_id") != "" {
		t.Fatalf("unexpected legacy restored user: %v", legUser)
	}
	legSite := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	if legSite.b("customLogo") || legSite.s("siteName") != "LegacySite" {
		t.Fatalf("unexpected legacy restored site: %v", legSite)
	}
}

func TestPackedSmallFilesAndCrossDeviceRestore(t *testing.T) {
	root, d := setupDriveFixture(t)
	cookieSuper := seedUserSession(d, "pk-sup", "superadmin", 64<<20)
	cookieU2 := seedUserSession(d, "pk-u2", "user", 64<<20)

	stateDir := filepath.Join(root, "postgres", "state")
	keyBytes, err := os.ReadFile(filepath.Join(stateDir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(root, "backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_STATE", stateDir)
	t.Setenv("DRIVE_BACKUP", backupDir)

	type sampleFile struct {
		name, cookie, pool string
		data               []byte
		fileID, blobID     string
		hash               string
	}
	uploadSample := func(s *sampleFile) {
		b, ct := multipartBody(t, "", s.name, s.data)
		rec := callDrive("POST", "/api/v1/files", s.cookie, b, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", s.name, rec.Code, rec.Body.String())
		}
		s.fileID = decodeJSON(t, rec).s("id")
		row := d.one("select v.blob,b.pool,b.size,b.hash from versions v join blobs b on b.id=v.blob where v.file=$1 order by v.seq desc limit 1", s.fileID)
		if row == nil || row.s("pool") != s.pool || row.n("size") != int64(len(s.data)) {
			t.Fatalf("unexpected blob metadata for %s: %v", s.name, row)
		}
		s.blobID = row.s("blob")
		s.hash = row.s("hash")
		wantHash := fmt.Sprintf("%x", sha256.Sum256(s.data))
		if s.hash != wantHash {
			t.Fatalf("hash mismatch for %s: got %s want %s", s.name, s.hash, wantHash)
		}
	}

	// Upload 3 small files while default is the sole pool so all 3 deterministically co-pack on default.
	samples := []sampleFile{
		{name: "p1.txt", cookie: cookieSuper, pool: "default", data: []byte("first-packed-small-file-payload-123")},
		{name: "p2.empty", cookie: cookieSuper, pool: "default", data: []byte{}},
		{name: "p3.bin", cookie: cookieSuper, pool: "default", data: bytes.Repeat([]byte("PACK3-DATA-"), 120)},
	}
	for i := range samples {
		uploadSample(&samples[i])
	}

	// Create a second local pool and pin pk-u2 to it so packed small files span both default and non-default pools.
	mk := callDrive("POST", "/api/v1/admin/pools", cookieSuper, strings.NewReader(`{"name":"Pool Two","driver":"local","budget":0,"weight":1}`), map[string]string{"Content-Type": "application/json"})
	if mk.Code != 200 {
		t.Fatalf("create pool2: %d %s", mk.Code, mk.Body.String())
	}
	pool2ID := decodeJSON(t, mk).s("id")
	if pin := callDrive("PATCH", "/api/v1/admin/users/pk-u2", cookieSuper, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, pool2ID)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("pin pk-u2: %d %s", pin.Code, pin.Body.String())
	}
	pool2Samples := []sampleFile{
		{name: "q1.txt", cookie: cookieU2, pool: pool2ID, data: []byte("pool2-packed-alpha")},
		{name: "q2.txt", cookie: cookieU2, pool: pool2ID, data: bytes.Repeat([]byte("POOL2-BETA-"), 40)},
	}
	for i := range pool2Samples {
		uploadSample(&pool2Samples[i])
	}
	samples = append(samples, pool2Samples...)

	// Verify all 3 default-pool small files share one pack with monotonic offsets and exact lengths.
	defEntries := d.rows("select blob,pack,start_pos,length from pack_entries where pool='default' order by start_pos")
	if len(defEntries) != 3 {
		t.Fatalf("expected 3 packed entries on default, got %d", len(defEntries))
	}
	defPackID := defEntries[0].s("pack")
	var expectOffset int64
	for i, e := range defEntries {
		if e.s("pack") != defPackID || e.n("start_pos") != expectOffset {
			t.Fatalf("unexpected pack layout at %d: %v (want pack=%s offset=%d)", i, e, defPackID, expectOffset)
		}
		expectOffset += packHeaderSize + e.n("length")
	}
	p2Entries := d.rows("select blob,pack,start_pos,length from pack_entries where pool=$1 order by start_pos", pool2ID)
	if len(p2Entries) != 2 || p2Entries[0].s("pack") != p2Entries[1].s("pack") {
		t.Fatalf("expected 2 co-packed entries on pool2, got %v", p2Entries)
	}
	pool2PackID := p2Entries[0].s("pack")

	// Inaccessible non-default pool (missing sentinel, no replica) must fail snapshot loudly, never silently omit.
	srcBulkRoot := filepath.Join(root, "postgres", "bulk")
	pool2Sentinel := filepath.Join(srcBulkRoot, pool2ID, ".drive")
	sentinelBytes, err := os.ReadFile(pool2Sentinel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(pool2Sentinel); err != nil {
		t.Fatal(err)
	}
	d.rows("begin isolation level repeatable read")
	if p, ok := catchProblem(func() { d.snapshot("snapoffline") }); !ok || p.code != "offline" {
		t.Fatalf("expected offline failure during snapshot, got ok=%v problem=%+v", ok, p)
	}
	d.rows("rollback")
	if _, err := os.Stat(filepath.Join(backupDir, "snapoffline")); !os.IsNotExist(err) {
		t.Fatal("failed snapshot must not publish snapshot directory")
	}
	if err := os.WriteFile(pool2Sentinel, sentinelBytes, 0600); err != nil {
		t.Fatal(err)
	}

	// Corrupted packed payload byte must fail snapshot loudly with corrupt error.
	defPackPath := filepath.Join(srcBulkRoot, "default", "packs", defPackID)
	defPackOrig, err := os.ReadFile(defPackPath)
	if err != nil {
		t.Fatal(err)
	}
	defPackBad := append([]byte(nil), defPackOrig...)
	defPackBad[packHeaderSize] ^= 0xff
	if err := os.WriteFile(defPackPath, defPackBad, 0600); err != nil {
		t.Fatal(err)
	}
	d.rows("begin isolation level repeatable read")
	if p, ok := catchProblem(func() { d.snapshot("snapcorrupt") }); !ok || p.code != "corrupt" {
		t.Fatalf("expected corrupt failure during snapshot, got ok=%v problem=%+v", ok, p)
	}
	d.rows("rollback")
	if err := os.WriteFile(defPackPath, defPackOrig, 0600); err != nil {
		t.Fatal(err)
	}

	// Valid snapshot captures all 5 packed small files cleanly.
	d.rows("begin isolation level repeatable read")
	snapSize := d.snapshot("snappack")
	d.rows("commit")
	d.rows("insert into snapshots(id,status,size) values('snappack','ready',$1)", snapSize)

	// Delete original pack files on the source instance -> snapshot verify & restore must remain completely independent.
	if err := os.Remove(defPackPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(srcBulkRoot, pool2ID, "packs", pool2PackID)); err != nil {
		t.Fatal(err)
	}
	if rec := callDrive("POST", "/api/v1/admin/backup/snappack/verify", cookieSuper, nil, nil); rec.Code != 200 {
		t.Fatalf("verify snappack after removing source packs: %d %s", rec.Code, rec.Body.String())
	}

	// Prepare fresh empty instance "dstpack" and verify target pool readonly, sentinel, no-clobber, and EXDEV fallback.
	initEmptyInstanceWithKey(t, d, root, "dstpack", keyBytes)
	origBulk := bulk
	dstBulkRoot := filepath.Join(root, "dstpack", "bulk")
	dstBulk, err := os.OpenRoot(dstBulkRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		dstBulk.Close()
		bulk = origBulk
	}()
	bulk = dstBulk
	t.Setenv("DRIVE_PG_DATABASE", "dstpack")
	t.Setenv("DRIVE_STATE", filepath.Join(root, "dstpack", "state"))
	dDst := connect()
	defer dDst.close()

	// Target pool readonly protection.
	dDst.rows("update pools set status='readonly' where id='default'")
	dDst.rows("begin")
	if p, ok := catchProblem(func() { dDst.restoreSnapshot("snappack") }); !ok || p.code != "readonly" {
		t.Fatalf("expected readonly failure on restore, got ok=%v problem=%+v", ok, p)
	}
	dDst.rows("rollback")
	dDst.rows("update pools set status='active' where id='default'")

	// Target pool identity sentinel protection.
	dstSentinelPath := filepath.Join(dstBulkRoot, "default", ".drive")
	dstSentinelOrig, err := os.ReadFile(dstSentinelPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dstSentinelPath, []byte("wrong-sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	dDst.rows("begin")
	if p, ok := catchProblem(func() { dDst.restoreSnapshot("snappack") }); !ok || p.code != "offline" {
		t.Fatalf("expected offline failure on mismatched sentinel, got ok=%v problem=%+v", ok, p)
	}
	dDst.rows("rollback")
	if err := os.WriteFile(dstSentinelPath, dstSentinelOrig, 0600); err != nil {
		t.Fatal(err)
	}

	// Simulate cross-filesystem hardlink EXDEV during restore.
	origLink := linkFile
	linkFile = func(oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.EXDEV}
	}
	defer func() { linkFile = origLink }()

	// Pre-existing file at the last target blob path must never be overwritten, and failed restore cleans only newly created files.
	keepBlob := samples[len(samples)-1].blobID
	keepPath := filepath.Join(dstBulkRoot, "default", keepBlob)
	if err := os.WriteFile(keepPath, []byte("KEEP-EXISTING-DATA"), 0600); err != nil {
		t.Fatal(err)
	}
	dDst.rows("begin")
	if p, ok := catchProblem(func() { dDst.restoreSnapshot("snappack") }); !ok || p.status != 503 {
		t.Fatalf("expected failure when target file already exists, got ok=%v problem=%+v", ok, p)
	}
	dDst.rows("rollback")
	kept, err := os.ReadFile(keepPath)
	if err != nil || string(kept) != "KEEP-EXISTING-DATA" {
		t.Fatalf("pre-existing file overwritten or removed on failed restore: %q err=%v", string(kept), err)
	}
	for _, s := range samples {
		if s.blobID == keepBlob {
			continue
		}
		if _, err := os.Stat(filepath.Join(dstBulkRoot, "default", s.blobID)); !os.IsNotExist(err) {
			t.Fatalf("failed restore left newly created blob %s behind", s.blobID)
		}
	}
	if err := os.Remove(keepPath); err != nil {
		t.Fatal(err)
	}

	// Full cross-device (EXDEV) restore into empty dstpack succeeds cleanly.
	dDst.rows("begin")
	dDst.restoreSnapshot("snappack")
	dDst.rows("commit")

	// Confirm no leftover .restore-* or .install-* temp entries exist in default pool.
	entries, err := os.ReadDir(filepath.Join(dstBulkRoot, "default"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".restore-") || strings.HasPrefix(ent.Name(), ".install-") {
			t.Fatalf("unexpected temp entry left after restore: %s", ent.Name())
		}
	}
	if dDst.one("select id from packs limit 1") != nil || dDst.one("select blob from pack_entries limit 1") != nil {
		t.Fatal("restored instance must not depend on stale packs/pack_entries metadata")
	}

	// Re-create sessions on dstpack and verify all 5 formerly packed files via verifyBlob, full download, and Range read.
	tokSup := id()
	dDst.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'pk-sup','password','test',now()+interval '1 hour')", id(), digest(tokSup))
	cookieSupDst := seal(tokSup)
	tokU2 := id()
	dDst.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'pk-u2','password','test',now()+interval '1 hour')", id(), digest(tokU2))
	cookieU2Dst := seal(tokU2)

	for _, s := range samples {
		bRow := dDst.one("select pool,size,hash from blobs where id=$1", s.blobID)
		if bRow == nil || bRow.s("pool") != "default" || bRow.n("size") != int64(len(s.data)) || bRow.s("hash") != s.hash {
			t.Fatalf("restored blob row mismatch for %s: %v", s.name, bRow)
		}
		if !dDst.verifyBlob("default", s.blobID, s.hash, int64(len(s.data))) {
			t.Fatalf("verifyBlob failed after restore for %s", s.name)
		}
		ck := cookieSupDst
		if s.cookie == cookieU2 {
			ck = cookieU2Dst
		}
		dl := callDrive("GET", "/api/v1/files/"+s.fileID+"/download", ck, nil, nil)
		if dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), s.data) {
			t.Fatalf("download mismatch for %s: code=%d len=%d want=%d", s.name, dl.Code, dl.Body.Len(), len(s.data))
		}
	}
	// Verify Range read on formerly packed p3.bin.
	rng := callDrive("GET", "/api/v1/files/"+samples[2].fileID+"/download", cookieSupDst, nil, map[string]string{"Range": "bytes=10-49"})
	if rng.Code != 206 || !bytes.Equal(rng.Body.Bytes(), samples[2].data[10:50]) {
		t.Fatalf("range download mismatch on restored packed file: code=%d got=%q", rng.Code, rng.Body.String())
	}
}
