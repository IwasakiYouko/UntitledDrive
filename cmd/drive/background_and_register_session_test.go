// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"
)

func encodePNGDataURL(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.RGBA{R: 32, G: 64, B: 128, A: 255}})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png %dx%d: %v", w, h, err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func makeFakeHeaderPNG(w, h uint32, animated bool) string {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	writeChunk := func(typ string, data []byte) {
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(data)))
		buf.Write(hdr[:])
		buf.WriteString(typ)
		buf.Write(data)
		h := crc32.NewIEEE()
		_, _ = h.Write([]byte(typ))
		_, _ = h.Write(data)
		binary.BigEndian.PutUint32(hdr[:], h.Sum32())
		buf.Write(hdr[:])
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // RGB
	writeChunk("IHDR", ihdr)
	if animated {
		writeChunk("acTL", make([]byte, 8))
	}
	writeChunk("IDAT", []byte{0x78, 0x9c, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01})
	writeChunk("IEND", nil)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestLoginBackgroundStrictValidationAndRegisterSessionAutoLogin(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	cookieAdmin := seedUserSession(d, "u-bg-adm", "admin", 64<<20)
	cookieSuper := seedUserSession(d, "u-bg-sup", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	getVer := func() int64 {
		return decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/site", cookieAdmin, nil, nil)).n("version")
	}

	// 1. THM-10.3: Reject forged SVG, animated PNG (APNG), animated WebP, corrupt bytes, <1280px wide, and >8000px wide.
	forgedSVG := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	corruptPNG := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'})
	tooNarrow := encodePNGDataURL(t, 640, 480)
	tooLarge := makeFakeHeaderPNG(8001, 4000, false)
	apng := makeFakeHeaderPNG(1280, 720, true)

	animWebp := make([]byte, 30)
	copy(animWebp[0:4], "RIFF")
	binary.LittleEndian.PutUint32(animWebp[4:8], 22)
	copy(animWebp[8:12], "WEBP")
	copy(animWebp[12:16], "VP8X")
	binary.LittleEndian.PutUint32(animWebp[16:20], 10)
	animWebp[20] = 0x02 // animation flag bit
	animWebp[24], animWebp[25] = 0xFF, 0x04
	animWebp[27], animWebp[28] = 0xCF, 0x02
	animWebpURL := "data:image/webp;base64," + base64.StdEncoding.EncodeToString(animWebp)

	ver := getVer()
	for name, badBG := range map[string]string{
		"svg":        forgedSVG,
		"corruptPNG": corruptPNG,
		"tooNarrow":  tooNarrow,
		"tooLarge":   tooLarge,
		"apng":       apng,
		"animWebp":   animWebpURL,
	} {
		rec := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, jsonPayload(M{"version": ver, "values": M{"background": badBG}}), jsonHdr)
		if rec.Code != 400 {
			t.Fatalf("bad login background %s expected 400, got %d %s", name, rec.Code, rec.Body.String())
		}
	}

	// Valid static 1280x720 PNG succeeds and appears on GET /site.
	goodBG := encodePNGDataURL(t, 1280, 720)
	if rec := callDrive("PATCH", "/api/v1/admin/settings/site", cookieAdmin, jsonPayload(M{"version": ver, "values": M{"background": goodBG}}), jsonHdr); rec.Code != 200 {
		t.Fatalf("valid 1280x720 PNG background expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	if got := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil)).s("background"); got != goodBG {
		t.Fatalf("GET /site background did not match saved valid PNG")
	}

	// 2. ACC-02 / ACC-02.3: Active invite registration auto-signs in with a fresh session cookie (no spurious new-device alert).
	inv := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{}), jsonHdr))
	seedRegisterProof(d, "reg-autologin-1")
	regRec := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username":     "autologin_u1",
		"email":        "autologin1@example.test",
		"password":     "AutoLogin-Strong-2026!",
		"invite":       inv.s("token"),
		"nonce":        "reg-autologin-1",
		"answer":       "0",
		"termsVersion": 0,
	}), jsonHdr)
	if regRec.Code != 200 {
		t.Fatalf("active invite register expected 200, got %d %s", regRec.Code, regRec.Body.String())
	}
	regUser := decodeJSON(t, regRec)
	newCookie := ""
	for _, sc := range regRec.Result().Cookies() {
		if sc.Name == "drive" && sc.Value != "" {
			newCookie = "drive=" + sc.Value
		}
	}
	if newCookie == "" {
		t.Fatal("ACC-02 active registration must set fresh drive session cookie")
	}
	meRec := callDrive("GET", "/api/v1/me", newCookie, nil, nil)
	if meRec.Code != 200 || decodeJSON(t, meRec).s("id") != regUser.s("id") {
		t.Fatalf("auto-logged-in session GET /me failed: code=%d body=%s", meRec.Code, meRec.Body.String())
	}
	if n := d.one("select count(*) n from notifications where uid=$1 and message like '%新设备登录%'", regUser.s("id")).n("n"); n != 0 {
		t.Fatalf("fresh registration must not trigger spurious new-device login notification, got %d", n)
	}
}
