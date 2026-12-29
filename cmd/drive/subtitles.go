// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const maxSubtitleBytes = 5 << 20

var (
	srtTimingRe   = regexp.MustCompile(`^\s*(\d{1,3}):(\d{2}):(\d{2})[,.](\d{1,3})\s*-->\s*(\d{1,3}):(\d{2}):(\d{2})[,.](\d{1,3})(?:\s.*)?$`)
	vttTimingRe   = regexp.MustCompile(`^\s*(?:(\d{1,3}):)?(\d{2}):(\d{2})\.(\d{3})\s*-->\s*(?:(\d{1,3}):)?(\d{2}):(\d{2})\.(\d{3})(?:\s.*)?$`)
	srtInlineRe   = regexp.MustCompile(`(?i)</?(?:i|b|u|font(?:\s+[^>]*)?)>`)
	assOverrideRe = regexp.MustCompile(`\{\\[^}]*\}`)
	digitsOnlyRe  = regexp.MustCompile(`^\d+$`)
)

func matchSubtitleName(videoName, subName string) (label, format string, ok bool) {
	subExt := strings.ToLower(path.Ext(subName))
	if subExt != ".vtt" && subExt != ".srt" {
		return "", "", false
	}
	videoBase := strings.TrimSuffix(videoName, path.Ext(videoName))
	videoStem := strings.ToLower(videoBase)
	subBase := strings.TrimSuffix(subName, path.Ext(subName))
	subStem := strings.ToLower(subBase)
	if videoStem == "" {
		return "", "", false
	}
	if subStem == videoStem {
		return "", strings.TrimPrefix(subExt, "."), true
	}
	if strings.HasPrefix(subStem, videoStem+".") {
		suffix := ""
		if len(subBase) > len(videoBase)+1 && strings.EqualFold(subBase[:len(videoBase)], videoBase) && subBase[len(videoBase)] == '.' {
			suffix = strings.TrimSpace(subBase[len(videoBase)+1:])
		} else {
			suffix = strings.TrimSpace(subStem[len(videoStem)+1:])
		}
		if suffix != "" {
			return suffix, strings.TrimPrefix(subExt, "."), true
		}
	}
	return "", "", false
}

func filterMatchedSubtitles(videoID, videoName string, rows []M) []M {
	type matched struct {
		exact bool
		lower string
		item  M
	}
	var found []matched
	for _, r := range rows {
		if r.s("id") == videoID {
			continue
		}
		name := r.s("name")
		label, format, ok := matchSubtitleName(videoName, name)
		if !ok {
			continue
		}
		found = append(found, matched{
			exact: label == "",
			lower: strings.ToLower(name),
			item: M{
				"id":        r.s("id"),
				"name":      name,
				"label":     label,
				"format":    format,
				"size":      r.n("size"),
				"updatedAt": r["updatedAt"],
			},
		})
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].exact != found[j].exact {
			return found[i].exact
		}
		return found[i].lower < found[j].lower
	})
	out := make([]M, 0, len(found))
	for _, m := range found {
		out = append(out, m.item)
	}
	return out
}

func (c *request) fileSubtitles(f M, op string) any {
	if f.s("kind") != "file" {
		bad()
	}
	if op == "subtitles" {
		rows := c.rows(visible+` and not t.trashed and t.kind='file' and t.owner=$2 and coalesce(t.parent,'')=$3 and (lower(t.name) like '%.vtt' or lower(t.name) like '%.srt') order by lower(t.name) limit 200`, c.uid, f.s("ownerId"), f.s("parentId"))
		return list(filterMatchedSubtitles(f.s("id"), f.s("name"), rows))
	}
	subID := c.q("subtitleId")
	if subID == "" {
		bad()
	}
	if subID == f.s("id") {
		missing()
	}
	sub := c.node(subID, false)
	if sub.s("kind") != "file" || sub.s("ownerId") != f.s("ownerId") || sub.s("parentId") != f.s("parentId") {
		missing()
	}
	_, format, ok := matchSubtitleName(f.s("name"), sub.s("name"))
	if !ok {
		missing()
	}
	return c.serveSubtitle(sub, format)
}

func (c *request) publicSubtitles(f M, root, op string) any {
	if f.s("kind") != "file" {
		bad()
	}
	// Single-file share links must never expose sibling files or filenames in the parent directory.
	if root == f.s("id") {
		if op == "subtitles" {
			return list([]M{})
		}
		missing()
	}
	parentRow := c.one("select coalesce(parent,'') parent from files where id=$1", f.s("id"))
	parent := parentRow.s("parent")
	if parent == "" {
		if op == "subtitles" {
			return list([]M{})
		}
		missing()
	}
	if op == "subtitles" {
		rows := c.rows(`select id,name,coalesce(size,0) size,updated "updatedAt"
			from tree
			where parent=$1 and $2=any(ids) and not trashed and kind='file'
			and (lower(name) like '%.vtt' or lower(name) like '%.srt')
			order by lower(name) limit 200`, parent, root)
		return list(filterMatchedSubtitles(f.s("id"), f.s("name"), rows))
	}
	subID := c.q("subtitleId")
	if subID == "" {
		bad()
	}
	if subID == f.s("id") {
		missing()
	}
	sub := require(c.one(`select id,name,kind,coalesce(size,0) size,updated "updatedAt",blob,pool,hash
		from tree
		where id=$1 and parent=$2 and $3=any(ids) and not trashed and kind='file'`, subID, parent, root))
	_, format, ok := matchSubtitleName(f.s("name"), sub.s("name"))
	if !ok {
		missing()
	}
	return c.serveSubtitle(sub, format)
}

func decodeSubtitleText(raw []byte) (string, string) {
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		trimmed := raw[3:]
		if utf8.Valid(trimmed) {
			return string(trimmed), "utf-8"
		}
	}
	if len(raw) >= 2 && ((raw[0] == 0xFF && raw[1] == 0xFE) || (raw[0] == 0xFE && raw[1] == 0xFF)) {
		little := raw[0] == 0xFF
		body := raw[2:]
		if len(body)%2 == 0 {
			u16 := make([]uint16, len(body)/2)
			for i := range u16 {
				if little {
					u16[i] = binary.LittleEndian.Uint16(body[i*2:])
				} else {
					u16[i] = binary.BigEndian.Uint16(body[i*2:])
				}
			}
			return string(utf16.Decode(u16)), "utf-16"
		}
	}
	if utf8.Valid(raw) {
		return string(raw), "utf-8"
	}
	for _, enc := range []string{"GB18030", "GBK"} {
		decoded, rc := iconvDecodeToUTF8(enc, raw)
		if rc == 0 && utf8.ValidString(decoded) {
			return decoded, "gbk"
		}
	}
	fail(415, "unsupported", "无法识别字幕编码（支持 UTF-8 与 GBK）")
	return "", ""
}

func sanitizeCueLine(line string) string {
	line = assOverrideRe.ReplaceAllString(line, "")
	line = srtInlineRe.ReplaceAllString(line, "")
	var b strings.Builder
	b.Grow(len(line))
	for _, r := range line {
		if r == 0 || (r < 0x20 && r != '\t') {
			continue
		}
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func normalizeSubtitleText(s string) string {
	s = strings.TrimPrefix(s, "\uFEFF")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

func padHours(h string) string {
	if len(h) == 1 {
		return "0" + h
	}
	return h
}

func padMillis(ms string) string {
	for len(ms) < 3 {
		ms += "0"
	}
	if len(ms) > 3 {
		ms = ms[:3]
	}
	return ms
}

func srtToWebVTT(text string) string {
	lines := strings.Split(normalizeSubtitleText(text), "\n")
	var out strings.Builder
	out.WriteString("WEBVTT\n\n")
	cues := 0
	for i := 0; i < len(lines); {
		for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			i++
		}
		if i >= len(lines) {
			break
		}
		if digitsOnlyRe.MatchString(strings.TrimSpace(lines[i])) && i+1 < len(lines) && srtTimingRe.MatchString(lines[i+1]) {
			i++
		}
		m := srtTimingRe.FindStringSubmatch(lines[i])
		if m == nil {
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
				i++
			}
			continue
		}
		timing := fmt.Sprintf("%s:%s:%s.%s --> %s:%s:%s.%s",
			padHours(m[1]), m[2], m[3], padMillis(m[4]),
			padHours(m[5]), m[6], m[7], padMillis(m[8]),
		)
		i++
		var payload []string
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			cleaned := sanitizeCueLine(lines[i])
			if strings.TrimSpace(cleaned) != "" {
				payload = append(payload, cleaned)
			}
			i++
		}
		if len(payload) > 0 {
			out.WriteString(timing)
			out.WriteByte('\n')
			out.WriteString(strings.Join(payload, "\n"))
			out.WriteString("\n\n")
			cues++
		}
	}
	if cues == 0 {
		fail(415, "unsupported", "字幕文件格式无效")
	}
	return out.String()
}

func sanitizeWebVTT(text string) string {
	lines := strings.Split(normalizeSubtitleText(text), "\n")
	if len(lines) == 0 {
		fail(415, "unsupported", "字幕文件格式无效")
	}
	first := strings.TrimSpace(lines[0])
	if first != "WEBVTT" && !strings.HasPrefix(first, "WEBVTT ") && !strings.HasPrefix(first, "WEBVTT\t") {
		fail(415, "unsupported", "字幕文件格式无效")
	}
	var out strings.Builder
	out.WriteString("WEBVTT\n\n")
	cues := 0
	i := 1
	// Skip optional header metadata lines until the first blank line.
	for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
		i++
	}
	for i < len(lines) {
		for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			i++
		}
		if i >= len(lines) {
			break
		}
		blockStart := i
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			i++
		}
		block := lines[blockStart:i]
		head := strings.TrimSpace(block[0])
		// Strip STYLE, REGION, and NOTE blocks to prevent CSS or markup injection.
		if head == "STYLE" || strings.HasPrefix(head, "STYLE ") ||
			head == "REGION" || strings.HasPrefix(head, "REGION ") ||
			head == "NOTE" || strings.HasPrefix(head, "NOTE ") || strings.HasPrefix(head, "NOTE\t") {
			continue
		}
		timingIdx := 0
		if !vttTimingRe.MatchString(block[0]) {
			if len(block) >= 2 && vttTimingRe.MatchString(block[1]) {
				timingIdx = 1
			} else {
				continue
			}
		}
		m := vttTimingRe.FindStringSubmatch(block[timingIdx])
		if m == nil {
			continue
		}
		startH := "00"
		if m[1] != "" {
			startH = padHours(m[1])
		}
		endH := "00"
		if m[5] != "" {
			endH = padHours(m[5])
		}
		timing := fmt.Sprintf("%s:%s:%s.%s --> %s:%s:%s.%s", startH, m[2], m[3], m[4], endH, m[6], m[7], m[8])
		var payload []string
		for _, ln := range block[timingIdx+1:] {
			cleaned := sanitizeCueLine(ln)
			if strings.TrimSpace(cleaned) != "" {
				payload = append(payload, cleaned)
			}
		}
		if len(payload) > 0 {
			out.WriteString(timing)
			out.WriteByte('\n')
			out.WriteString(strings.Join(payload, "\n"))
			out.WriteString("\n\n")
			cues++
		}
	}
	if cues == 0 {
		fail(415, "unsupported", "字幕文件格式无效")
	}
	return out.String()
}

func convertSubtitleToVTT(raw []byte, format string) (string, string) {
	text, enc := decodeSubtitleText(raw)
	switch format {
	case "srt":
		return srtToWebVTT(text), enc
	case "vtt":
		return sanitizeWebVTT(text), enc
	default:
		fail(415, "unsupported", "仅支持 VTT 与 SRT 字幕")
		return "", ""
	}
}

func (c *request) serveSubtitle(sub M, format string) any {
	src := c.open(sub)
	if afterFileStreamOpen != nil {
		src = afterFileStreamOpen(sub.s("id"), src)
	}
	defer src.Close()
	if src.Size() > maxSubtitleBytes {
		fail(413, "too_large", "字幕文件超出 5 MiB 大小限制")
	}
	raw, err := io.ReadAll(io.LimitReader(src, maxSubtitleBytes+1))
	must(err)
	if int64(len(raw)) > maxSubtitleBytes {
		fail(413, "too_large", "字幕文件超出 5 MiB 大小限制")
	}
	if int64(len(raw)) != src.Size() {
		fail(503, "storage", "字幕文件读取不完整")
	}
	if expected := sub.s("hash"); expected != "" && fmt.Sprintf("%x", sha256.Sum256(raw)) != expected {
		log.Printf("ALARM subtitle integrity mismatch request_id=%s", c.reqID)
		fail(503, "storage", "字幕文件校验失败")
	}
	vtt, enc := convertSubtitleToVTT(raw, format)
	payload := []byte(vtt)
	c.w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	c.w.Header().Set("Content-Disposition", "inline")
	c.w.Header().Set("X-Subtitle-Encoding", enc)
	c.w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	c.after = func() { c.serveGuardedBytes(c.w, sub.s("id"), payload) }
	return nil
}
