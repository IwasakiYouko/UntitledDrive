// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/assets_001.sql
var assetsMigration string

const (
	maxAssetUploadBytes = 2 << 20
	maxAssetDim         = 8000
	maxAssetPixels      = 24000000
	avatarPixelSize     = 256
)

var (
	siteLogoSizes   = []int{256, 64, 32, 180}
	assetIDPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
	prefBlockedKeys = regexp.MustCompile(`(?i)avatar|logo|icon|image|photo|picture|background`)
)

func (d *db) assetSchema() {
	if d.one("select v from storage_revision where v=3") == nil {
		d.rows(assetsMigration)
		d.rows("insert into storage_revision values(3)")
	}
}

var ianaTimezoneRe = regexp.MustCompile(`^(?:UTC|Etc/GMT(?:[+-][0-9]{1,2})?|[A-Za-z][A-Za-z0-9_+-]{0,20}(?:/[A-Za-z0-9_+-]{1,32}){1,2})$`)

func validateTimezonePref(raw any) string {
	if raw == nil {
		return "auto"
	}
	s, ok := raw.(string)
	if !ok {
		fail(400, "invalid_timezone", "时区须为标准 IANA 时区名称或 auto")
	}
	tz := strings.TrimSpace(s)
	if tz == "" || tz == "auto" {
		return "auto"
	}
	if len(tz) > 64 || strings.EqualFold(tz, "local") || strings.Contains(tz, "..") || !ianaTimezoneRe.MatchString(tz) {
		fail(400, "invalid_timezone", "时区名称无效，请使用标准 IANA 时区（如 Asia/Shanghai、UTC）")
	}
	if _, err := time.LoadLocation(tz); err != nil {
		fail(400, "invalid_timezone", "未识别的 IANA 时区名称，请检查后重试")
	}
	return tz
}

const guestLangCookieName = "drive_lang"
const guestLangCookieMaxAge = 365 * 24 * 3600

func normalizeGuestLangCookieValue(raw string) string {
	switch strings.TrimSpace(raw) {
	case "zh", "zh-CN":
		return "zh-CN"
	case "en":
		return "en"
	case "ja":
		return "ja"
	default:
		return ""
	}
}

func readGuestLangCookie(r *http.Request) string {
	if r == nil {
		return ""
	}
	ck, err := r.Cookie(guestLangCookieName)
	if err != nil {
		return ""
	}
	return normalizeGuestLangCookieValue(ck.Value)
}

func setGuestLangCookie(w http.ResponseWriter, raw string) {
	if w == nil {
		return
	}
	norm := normalizeGuestLangCookieValue(raw)
	if norm == "" {
		http.SetCookie(w, &http.Cookie{
			Name:     guestLangCookieName,
			Value:    "",
			Path:     "/",
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     guestLangCookieName,
		Value:    norm,
		Path:     "/",
		SameSite: http.SameSiteLaxMode,
		MaxAge:   guestLangCookieMaxAge,
	})
}

func validateLanguagePref(raw any) string {
	s, ok := raw.(string)
	if !ok {
		fail(400, "invalid", "界面语言参数格式无效")
	}
	s = strings.TrimSpace(s)
	switch s {
	case "auto", "zh", "zh-CN", "en", "ja":
		return s
	default:
		fail(400, "invalid", "仅支持自动、简体中文、English 或 日本語")
		return ""
	}
}

func validatePreferences(v map[string]any) {
	if len(v) > 32 {
		bad()
	}
	for k, raw := range v {
		if len(k) == 0 || len(k) > 64 || prefBlockedKeys.MatchString(k) {
			bad()
		}
		if k == "timezone" {
			v[k] = validateTimezonePref(raw)
			continue
		}
		if k == "language" {
			v[k] = validateLanguagePref(raw)
			continue
		}
		if k == "notifSecurity" {
			b, ok := raw.(bool)
			if !ok || !b {
				bad()
			}
			continue
		}
		if k == "notifShare" || k == "notifLink" || k == "notifAdmin" {
			if _, ok := raw.(bool); !ok {
				bad()
			}
			continue
		}
		switch x := raw.(type) {
		case string:
			if len(x) > 256 || strings.HasPrefix(strings.ToLower(strings.TrimSpace(x)), "data:") {
				bad()
			}
		case bool, float64, json.Number, nil:
		case []any:
			if len(x) > 32 {
				bad()
			}
			for _, elem := range x {
				s, ok := elem.(string)
				if !ok || len(s) > 64 || strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "data:") {
					bad()
				}
			}
		default:
			bad()
		}
	}
	if len(jsonStr(v)) > 4096 {
		bad()
	}
}

func readAssetUpload(c *request) []byte {
	if !strings.HasPrefix(c.r.Header.Get("Content-Type"), "multipart/form-data") {
		bad()
	}
	c.r.Body = http.MaxBytesReader(c.w, c.r.Body, maxAssetUploadBytes+65536)
	reader, err := c.r.MultipartReader()
	if err != nil {
		bad()
	}
	var raw []byte
	found := false
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				fail(413, "too_large", "图片大小不能超过 2 MB")
			}
			bad()
		}
		if part.FormName() != "file" {
			part.Close()
			bad()
		}
		if found {
			part.Close()
			bad()
		}
		found = true
		data, err := io.ReadAll(io.LimitReader(part, maxAssetUploadBytes+1))
		part.Close()
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				fail(413, "too_large", "图片大小不能超过 2 MB")
			}
			bad()
		}
		if len(data) > maxAssetUploadBytes {
			fail(413, "too_large", "图片大小不能超过 2 MB")
		}
		raw = data
	}
	if !found || len(raw) == 0 {
		bad()
	}
	return raw
}

func checkAssetDimensions(w, h int) {
	if w <= 0 || h <= 0 || w > maxAssetDim || h > maxAssetDim || int64(w)*int64(h) > maxAssetPixels {
		fail(400, "invalid", "图片尺寸超出限制（最大 8000×8000）")
	}
}

func webpDimensions(raw []byte) (int, int, bool) {
	if len(raw) < 25 || string(raw[:4]) != "RIFF" || string(raw[8:12]) != "WEBP" {
		return 0, 0, false
	}
	switch string(raw[12:16]) {
	case "VP8 ":
		if len(raw) < 30 || raw[20]&1 != 0 || raw[23] != 0x9d || raw[24] != 0x01 || raw[25] != 0x2a {
			return 0, 0, false
		}
		w := int(binary.LittleEndian.Uint16(raw[26:28]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(raw[28:30]) & 0x3fff)
		return w, h, true
	case "VP8L":
		if len(raw) < 25 || raw[20] != 0x2f {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(raw[21:25])
		w := int(bits&0x3fff) + 1
		h := int((bits>>14)&0x3fff) + 1
		return w, h, true
	case "VP8X":
		if len(raw) < 30 {
			return 0, 0, false
		}
		w := (int(raw[24]) | int(raw[25])<<8 | int(raw[26])<<16) + 1
		h := (int(raw[27]) | int(raw[28])<<8 | int(raw[29])<<16) + 1
		return w, h, true
	default:
		return 0, 0, false
	}
}

func decodeWebPWithFFmpeg(raw []byte) image.Image {
	w, h, ok := webpDimensions(raw)
	if !ok {
		fail(415, "unsupported", "仅支持 PNG、JPEG 或 WebP 图片")
	}
	checkAssetDimensions(w, h)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		fail(415, "unsupported", "服务器暂不支持直接解析 WebP，请上传 PNG 或 JPEG")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := command(ctx, "ffmpeg", "-v", "error", "-nostdin", "-protocol_whitelist", "pipe", "-f", "webp_pipe", "-threads", "1", "-i", "pipe:0", "-frames:v", "1", "-map_metadata", "-1", "-f", "image2pipe", "-vcodec", "png", "pipe:1")
	cmd.Stdin = bytes.NewReader(raw)
	var out bytes.Buffer
	cmd.Stdout = &boundedWriter{&out, 16 << 20}
	if cmd.Run() != nil || out.Len() == 0 {
		fail(400, "invalid", "无法解析图片内容")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(out.Bytes()))
	if err != nil {
		fail(400, "invalid", "无法解析图片内容")
	}
	checkAssetDimensions(cfg.Width, cfg.Height)
	img, err := png.Decode(bytes.NewReader(out.Bytes()))
	if err != nil {
		fail(400, "invalid", "无法解析图片内容")
	}
	return img
}

func decodeAssetImage(raw []byte) image.Image {
	switch {
	case bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			fail(400, "invalid", "无法解析图片内容")
		}
		checkAssetDimensions(cfg.Width, cfg.Height)
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			fail(400, "invalid", "无法解析图片内容")
		}
		return img
	case len(raw) >= 3 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff:
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			fail(400, "invalid", "无法解析图片内容")
		}
		checkAssetDimensions(cfg.Width, cfg.Height)
		img, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			fail(400, "invalid", "无法解析图片内容")
		}
		return img
	case len(raw) >= 12 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP":
		return decodeWebPWithFFmpeg(raw)
	default:
		fail(415, "unsupported", "仅支持 PNG、JPEG 或 WebP 图片")
		return nil
	}
}

func unpremultiply(r, g, b, a uint64) color.NRGBA {
	if a == 0 {
		return color.NRGBA{}
	}
	return color.NRGBA{
		R: uint8(min(uint64(255), (r*255+a/2)/a)),
		G: uint8(min(uint64(255), (g*255+a/2)/a)),
		B: uint8(min(uint64(255), (b*255+a/2)/a)),
		A: uint8(min(uint64(255), (a*255+32767)/65535)),
	}
}

func renderSquarePNG(src image.Image, size int) []byte {
	b := src.Bounds()
	bw, bh := b.Dx(), b.Dy()
	side := min(bw, bh)
	if side <= 0 {
		bad()
	}
	ox := b.Min.X + (bw-side)/2
	oy := b.Min.Y + (bh-side)/2
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	if side == size {
		for y := range size {
			for x := range size {
				r, g, bl, a := src.At(ox+x, oy+y).RGBA()
				dst.SetNRGBA(x, y, unpremultiply(uint64(r), uint64(g), uint64(bl), uint64(a)))
			}
		}
	} else if side > size {
		for y := range size {
			y0 := oy + y*side/size
			y1 := oy + (y+1)*side/size
			if y1 <= y0 {
				y1 = y0 + 1
			}
			for x := range size {
				x0 := ox + x*side/size
				x1 := ox + (x+1)*side/size
				if x1 <= x0 {
					x1 = x0 + 1
				}
				var sr, sg, sb, sa, n uint64
				for sy := y0; sy < y1; sy++ {
					for sx := x0; sx < x1; sx++ {
						r, g, bl, a := src.At(sx, sy).RGBA()
						sr += uint64(r)
						sg += uint64(g)
						sb += uint64(bl)
						sa += uint64(a)
						n++
					}
				}
				dst.SetNRGBA(x, y, unpremultiply(sr/n, sg/n, sb/n, sa/n))
			}
		}
	} else {
		for y := range size {
			fy := (float64(y)+0.5)*float64(side)/float64(size) - 0.5
			if fy < 0 {
				fy = 0
			}
			y0 := int(fy)
			y1 := min(y0+1, side-1)
			wy := fy - float64(y0)
			for x := range size {
				fx := (float64(x)+0.5)*float64(side)/float64(size) - 0.5
				if fx < 0 {
					fx = 0
				}
				x0 := int(fx)
				x1 := min(x0+1, side-1)
				wx := fx - float64(x0)
				r00, g00, b00, a00 := src.At(ox+x0, oy+y0).RGBA()
				r10, g10, b10, a10 := src.At(ox+x1, oy+y0).RGBA()
				r01, g01, b01, a01 := src.At(ox+x0, oy+y1).RGBA()
				r11, g11, b11, a11 := src.At(ox+x1, oy+y1).RGBA()
				w00 := (1 - wx) * (1 - wy)
				w10 := wx * (1 - wy)
				w01 := (1 - wx) * wy
				w11 := wx * wy
				r := uint64(float64(r00)*w00 + float64(r10)*w10 + float64(r01)*w01 + float64(r11)*w11 + 0.5)
				g := uint64(float64(g00)*w00 + float64(g10)*w10 + float64(g01)*w01 + float64(g11)*w11 + 0.5)
				bl := uint64(float64(b00)*w00 + float64(b10)*w10 + float64(b01)*w01 + float64(b11)*w11 + 0.5)
				a := uint64(float64(a00)*w00 + float64(a10)*w10 + float64(a01)*w01 + float64(a11)*w11 + 0.5)
				dst.SetNRGBA(x, y, unpremultiply(r, g, bl, a))
			}
		}
	}
	var buf bytes.Buffer
	must((&png.Encoder{CompressionLevel: png.DefaultCompression}).Encode(&buf, dst))
	return buf.Bytes()
}

func (c *request) writeBulkAsset(dir, name string, data []byte) string {
	c.checkPool("default", true)
	relDir := "default/" + dir
	if err := bulk.Mkdir(relDir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		must(err)
	}
	rel := relDir + "/" + name
	tmp := relDir + "/.tmp-" + id()
	f, err := bulk.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = bulk.Remove(tmp)
		must(err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = bulk.Remove(tmp)
		must(err)
	}
	must(f.Close())
	if err := bulk.Rename(tmp, rel); err != nil {
		_ = bulk.Remove(tmp)
		must(err)
	}
	syncDirRel(relDir)
	c.rollback = append(c.rollback, func() {
		_ = bulk.Remove(rel)
	})
	return rel
}

func removeBulkAsset(rel string) {
	if rel != "" {
		_ = bulk.Remove(rel)
	}
}

func avatarRel(assetID string) string {
	if !assetIDPattern.MatchString(assetID) {
		return ""
	}
	return "default/avatars/" + assetID + ".png"
}

func siteLogoRel(assetID string, size int) string {
	if !assetIDPattern.MatchString(assetID) {
		return ""
	}
	return fmt.Sprintf("default/brand/%s-%d.png", assetID, size)
}

func (c *request) defaultAssetCleanupGuard() func() bool {
	p := c.one("select status,marker from pools where id='default'")
	if p == nil || p.s("status") != "active" {
		return func() bool { return false }
	}
	marker := p.s("marker")
	return func() bool {
		return poolDirMatchesForCleanup("default", "local", marker)
	}
}

func (c *request) scheduleRemoveAvatar(assetID string) {
	if rel := avatarRel(assetID); rel != "" {
		canClean := c.defaultAssetCleanupGuard()
		c.onCommit = append(c.onCommit, func() {
			if !canClean() {
				return
			}
			removeBulkAsset(rel)
		})
	}
}

func (c *request) scheduleRemoveSiteLogo(assetID string) {
	if !assetIDPattern.MatchString(assetID) {
		return
	}
	canClean := c.defaultAssetCleanupGuard()
	c.onCommit = append(c.onCommit, func() {
		if !canClean() {
			return
		}
		for _, sz := range siteLogoSizes {
			removeBulkAsset(siteLogoRel(assetID, sz))
		}
	})
}

func (c *request) servePNG(data []byte, cacheControl string) any {
	c.w.Header().Set("Content-Type", "image/png")
	c.w.Header().Set("Content-Disposition", "inline")
	c.w.Header().Set("Cache-Control", cacheControl)
	c.w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	c.after = func() {
		c.w.WriteHeader(http.StatusOK)
		if c.r.Method != "HEAD" {
			_, _ = c.w.Write(data)
		}
	}
	return nil
}

func (c *request) putMyAvatar() any {
	raw := readAssetUpload(c)
	img := decodeAssetImage(raw)
	encoded := renderSquarePNG(img, avatarPixelSize)
	oldID := c.one("select avatar_id from users where id=$1", c.uid).s("avatar_id")
	newID := id()
	c.writeBulkAsset("avatars", newID+".png", encoded)
	c.rows("update users set avatar_id=$2,avatar_updated=now() where id=$1", c.uid, newID)
	c.audit("avatar-set", c.uid)
	if oldID != "" && oldID != newID {
		c.scheduleRemoveAvatar(oldID)
	}
	return sanitizeSelfUser(c.user(c.uid))
}

func (c *request) deleteMyAvatar() any {
	oldID := c.one("select avatar_id from users where id=$1", c.uid).s("avatar_id")
	if oldID != "" {
		c.checkPool("default", true)
		c.rows("update users set avatar_id='',avatar_updated=null where id=$1", c.uid)
		c.audit("avatar-clear", c.uid)
		c.scheduleRemoveAvatar(oldID)
	}
	return nil
}

func (c *request) clearUserAvatar(uid string) any {
	oldID := c.one("select avatar_id from users where id=$1", uid).s("avatar_id")
	if oldID != "" {
		c.checkPool("default", true)
		c.rows("update users set avatar_id='',avatar_updated=null where id=$1", uid)
		c.scheduleRemoveAvatar(oldID)
	}
	return nil
}

func (c *request) canViewUserAvatar(targetUID string) bool {
	if targetUID == "" {
		return false
	}
	if targetUID == c.uid || c.role == "admin" || c.role == "superadmin" {
		return true
	}
	return c.one(`select 1 ok from shares s join tree t on t.id=s.file join users o on o.id=t.owner join users g on g.id=s.uid where not t.trashed and o.status='active' and g.status='active' and ((t.owner=$1 and s.uid=$2) or (t.owner=$2 and s.uid=$1)) limit 1`, c.uid, targetUID) != nil
}

func (c *request) getUserAvatar(targetUID string) any {
	if !c.canViewUserAvatar(targetUID) {
		missing()
	}
	row := c.one("select avatar_id from users where id=$1", targetUID)
	if row == nil {
		missing()
	}
	rel := avatarRel(row.s("avatar_id"))
	if rel == "" {
		missing()
	}
	c.checkPool("default", false)
	data, err := bulk.ReadFile(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			missing()
		}
		must(err)
	}
	return c.servePNG(data, "private, no-store")
}

func (c *request) userAssets(p []string) any {
	if c.method == "GET" && p[1] != "" && p[2] == "avatar" && p[3] == "" {
		return c.getUserAvatar(p[1])
	}
	missing()
	return nil
}

func (d *db) siteLogoFields(assetID string) M {
	if !assetIDPattern.MatchString(assetID) {
		return M{"customLogo": false}
	}
	return M{
		"customLogo":   true,
		"logoUrl":      "/api/v1/site/logo?size=256&v=" + assetID,
		"faviconUrl":   "/api/v1/site/logo?size=32&v=" + assetID,
		"touchIconUrl": "/api/v1/site/logo?size=180&v=" + assetID,
	}
}

func (c *request) attachSiteLogo(site M) {
	delete(site, "logo")
	delete(site, "logoUrl")
	delete(site, "faviconUrl")
	delete(site, "touchIconUrl")
	delete(site, "customLogo")
	row := c.one("select asset_id from site_assets where kind='logo'")
	assetID := ""
	if row != nil {
		assetID = row.s("asset_id")
	}
	for k, v := range c.siteLogoFields(assetID) {
		site[k] = v
	}
}

func (c *request) getSiteLogo() any {
	size := 256
	if s := c.q("size"); s != "" {
		switch s {
		case "32":
			size = 32
		case "64":
			size = 64
		case "180":
			size = 180
		case "256":
			size = 256
		default:
			bad()
		}
	}
	row := c.one("select asset_id from site_assets where kind='logo'")
	if row == nil {
		missing()
	}
	assetID := row.s("asset_id")
	rel := siteLogoRel(assetID, size)
	if rel == "" {
		missing()
	}
	c.checkPool("default", false)
	data, err := bulk.ReadFile(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			missing()
		}
		must(err)
	}
	cc := "no-cache"
	if c.q("v") == assetID {
		cc = "public, max-age=300"
	}
	return c.servePNG(data, cc)
}

func (c *request) putSiteLogo() any {
	c.super()
	raw := readAssetUpload(c)
	img := decodeAssetImage(raw)
	oldRow := c.one("select asset_id from site_assets where kind='logo'")
	oldID := ""
	if oldRow != nil {
		oldID = oldRow.s("asset_id")
	}
	newID := id()
	for _, sz := range siteLogoSizes {
		c.writeBulkAsset("brand", fmt.Sprintf("%s-%d.png", newID, sz), renderSquarePNG(img, sz))
	}
	c.rows("insert into site_assets(kind,asset_id,updated) values('logo',$1,now()) on conflict(kind) do update set asset_id=excluded.asset_id,updated=now()", newID)
	if oldID != "" && oldID != newID {
		c.scheduleRemoveSiteLogo(oldID)
	}
	return c.siteLogoFields(newID)
}

func (c *request) deleteSiteLogo() any {
	c.super()
	row := c.one("select asset_id from site_assets where kind='logo'")
	if row != nil {
		c.checkPool("default", true)
		c.rows("delete from site_assets where kind='logo'")
		c.scheduleRemoveSiteLogo(row.s("asset_id"))
	}
	return nil
}
