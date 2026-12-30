// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"math"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
)

//go:embed migrations/media_001.sql
var mediaMetaMigration string

const (
	mediaProbeTimeout   = 30 * time.Second
	mediaProbeMaxTracks = 32
)

var mediaProbeRunner = probeMediaBackground

func isMediaProbeCandidate(name string, size int64) bool {
	if size <= 0 {
		return false
	}
	ext := strings.ToLower(path.Ext(name))
	return videoExt.MatchString(ext) || audioExt.MatchString(ext)
}

// mediaProbeJobID computes the deterministic MED-01.1 idempotency key:
// (task kind + file ID + version ID).
func mediaProbeJobID(fileID, versionID string) string {
	return "probe-" + digest("probe:"+fileID+":"+versionID)
}

// enqueueMediaProbe enqueues a single idempotent MED-01 probe job inside
// the caller's upload-completion transaction (CR-15). Transaction rollback
// automatically discards the job.
func (c *request) enqueueMediaProbe(fileID, versionID, name string, size int64) {
	if fileID == "" || versionID == "" || !isMediaProbeCandidate(name, size) {
		return
	}
	c.rows(`insert into jobs(id,kind,source,target) values($1,'probe',$2,$3) on conflict (id) do nothing`,
		mediaProbeJobID(fileID, versionID), fileID, versionID)
}

// copyMediaMetadata propagates already-persisted media metadata across pure
// metadata operations (copy, move-overwrite, version restore) strictly when
// both version_id and blob_id match, without reading disk or running ffprobe.
func (c *request) copyMediaMetadata(srcVersionID, dstFileID, dstVersionID, dstBlobID string) {
	if srcVersionID == "" || dstFileID == "" || dstVersionID == "" || dstBlobID == "" {
		return
	}
	c.rows(`insert into media_metadata(version_id,file_id,blob_id,container,video_codec,audio_codec,duration_ms,width,height,audio_tracks,subtitle_tracks,probed_at)
		select $2,$3,$4,container,video_codec,audio_codec,duration_ms,width,height,audio_tracks,subtitle_tracks,probed_at
		from media_metadata where version_id=$1 and blob_id=$4
		on conflict (version_id) do nothing`,
		srcVersionID, dstVersionID, dstFileID, dstBlobID)
}

// copyMediaMetadataForBlob propagates already-persisted media metadata across
// verified cross-owner physical copies where the destination has a distinct
// blob_id with identical verified content.
func (c *request) copyMediaMetadataForBlob(srcVersionID, srcBlobID, dstFileID, dstVersionID, dstBlobID string) bool {
	if srcVersionID == "" || srcBlobID == "" || dstFileID == "" || dstVersionID == "" || dstBlobID == "" {
		return false
	}
	return c.one(`insert into media_metadata(version_id,file_id,blob_id,container,video_codec,audio_codec,duration_ms,width,height,audio_tracks,subtitle_tracks,probed_at)
		select $3,$4,$5,container,video_codec,audio_codec,duration_ms,width,height,audio_tracks,subtitle_tracks,probed_at
		from media_metadata where version_id=$1 and blob_id=$2
		on conflict (version_id) do nothing
		returning version_id`,
		srcVersionID, srcBlobID, dstVersionID, dstFileID, dstBlobID) != nil
}

type parsedMediaMeta struct {
	container      string
	videoCodec     string
	audioCodec     string
	durationMs     int64
	width          int64
	height         int64
	audioTracks    []M
	subtitleTracks []M
}

func sanitizeMediaText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			continue
		}
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

func parsePositiveProbeInt(raw any, maxVal int64) int64 {
	if raw == nil {
		return 0
	}
	var n int64
	switch v := raw.(type) {
	case int:
		n = int64(v)
	case int64:
		n = v
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v <= 0 || v > float64(maxVal) {
			return 0
		}
		n = int64(v)
	case json.Number:
		parsed, err := v.Int64()
		if err != nil {
			return 0
		}
		n = parsed
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return 0
		}
		n = parsed
	default:
		return 0
	}
	if n <= 0 || n > maxVal {
		return 0
	}
	return n
}

func parseNonNegativeProbeInt(raw any, maxVal int64) (int64, bool) {
	if raw == nil {
		return 0, false
	}
	var n int64
	switch v := raw.(type) {
	case int:
		n = int64(v)
	case int64:
		n = v
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v < 0 || v > float64(maxVal) {
			return 0, false
		}
		n = int64(v)
	case json.Number:
		parsed, err := v.Int64()
		if err != nil {
			return 0, false
		}
		n = parsed
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return 0, false
		}
		n = parsed
	default:
		return 0, false
	}
	if n < 0 || n > maxVal {
		return 0, false
	}
	return n, true
}

func asProbeMap(raw any) (M, bool) {
	switch v := raw.(type) {
	case M:
		if v == nil {
			return nil, false
		}
		return v, true
	case map[string]any:
		if v == nil {
			return nil, false
		}
		return M(v), true
	default:
		return nil, false
	}
}

func parseMediaProbeInfo(info M) (parsedMediaMeta, bool) {
	out := parsedMediaMeta{
		audioTracks:    []M{},
		subtitleTracks: []M{},
	}
	if info == nil {
		return out, false
	}
	if fm, ok := asProbeMap(info["format"]); ok {
		out.container = sanitizeMediaText(fm.s("format_name"), 128)
		if durStr := strings.TrimSpace(fm.s("duration")); durStr != "" {
			if sec, err := strconv.ParseFloat(durStr, 64); err == nil && !math.IsNaN(sec) && !math.IsInf(sec, 0) && sec > 0 && sec <= 86400*365 {
				ms := int64(math.Round(sec * 1000))
				if ms < 1 {
					ms = 1
				}
				out.durationMs = ms
			}
		}
	}
	streams, _ := info["streams"].([]any)
	for _, raw := range streams {
		sm, ok := asProbeMap(raw)
		if !ok {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(sm.s("codec_type")))
		codec := sanitizeMediaText(sm.s("codec_name"), 64)
		var langTag, titleTag string
		if tm, ok := asProbeMap(sm["tags"]); ok {
			if l := sanitizeMediaText(tm.s("language"), 32); l != "" && !strings.EqualFold(l, "und") {
				langTag = l
			}
			titleTag = sanitizeMediaText(tm.s("title"), 64)
		}
		switch kind {
		case "video":
			if isAttachedPicStream(sm) {
				continue
			}
			if out.videoCodec == "" && codec != "" {
				out.videoCodec = codec
			}
			if out.width == 0 && out.height == 0 {
				w := parsePositiveProbeInt(sm["width"], 65535)
				h := parsePositiveProbeInt(sm["height"], 65535)
				if w > 0 && h > 0 {
					out.width = w
					out.height = h
				}
			}
		case "audio":
			if out.audioCodec == "" && codec != "" {
				out.audioCodec = codec
			}
			if len(out.audioTracks) < mediaProbeMaxTracks {
				tr := M{}
				if codec != "" {
					tr["codec"] = codec
				}
				if ch := parsePositiveProbeInt(sm["channels"], 64); ch > 0 {
					tr["channels"] = ch
				}
				if langTag != "" {
					tr["language"] = langTag
				}
				if titleTag != "" {
					tr["title"] = titleTag
				}
				if len(tr) > 0 {
					out.audioTracks = append(out.audioTracks, tr)
				}
			}
		case "subtitle":
			if len(out.subtitleTracks) < mediaProbeMaxTracks {
				tr := M{}
				if codec != "" {
					tr["codec"] = codec
				}
				if langTag != "" {
					tr["language"] = langTag
				}
				if titleTag != "" {
					tr["title"] = titleTag
				}
				if len(tr) > 0 {
					out.subtitleTracks = append(out.subtitleTracks, tr)
				}
			}
		}
	}
	hasAny := out.container != "" ||
		out.videoCodec != "" ||
		out.audioCodec != "" ||
		out.durationMs > 0 ||
		(out.width > 0 && out.height > 0) ||
		len(out.audioTracks) > 0 ||
		len(out.subtitleTracks) > 0
	return out, hasAny
}

func formatMediaMetadataForAPI(mm M) M {
	if mm == nil {
		return nil
	}
	info := M{}
	if v := mm.s("container"); v != "" {
		info["container"] = v
	}
	if v := mm.s("videoCodec"); v != "" {
		info["videoCodec"] = v
	}
	if v := mm.s("audioCodec"); v != "" {
		info["audioCodec"] = v
	}
	if d := mm.n("durationMs"); d > 0 {
		info["durationMs"] = d
	}
	if w, h := mm.n("width"), mm.n("height"); w > 0 && h > 0 {
		info["width"] = w
		info["height"] = h
	}
	if at, ok := mm["audioTracks"].([]any); ok && len(at) > 0 {
		info["audioTracks"] = at
	}
	if st, ok := mm["subtitleTracks"].([]any); ok && len(st) > 0 {
		info["subtitleTracks"] = st
	}
	if len(info) == 0 {
		return nil
	}
	if p := mm.s("probedAt"); p != "" {
		info["probedAt"] = p
	}
	return info
}

func mediaProbeFailureMessage(v any) string {
	var p problem
	switch x := v.(type) {
	case problem:
		p = x
	case problemDetail:
		p = x.problem
	default:
		return "媒体探测失败"
	}
	switch p.code {
	case "probe", "probe_timeout":
		if p.msg != "" {
			return p.msg
		}
	case "offline", "mount", "storage", "remote":
		return "源文件所在存储暂不可用，无法执行媒体探测"
	}
	return "媒体探测失败"
}

func lookupMediaProbeTarget(d *db, fileID, versionID string) M {
	if fileID == "" || versionID == "" {
		return nil
	}
	return d.one(`select f.id "fileId",f.name,f.owner,v.id "versionId",v.blob,
		b.pool,b.size,b.hash,coalesce(t.trashed,f.deleted is not null) trashed,
		coalesce(t.version_id,'') "currentVersionId"
		from versions v
		join files f on f.id=v.file
		join blobs b on b.id=v.blob
		left join tree t on t.id=f.id
		where v.id=$1 and f.id=$2`, versionID, fileID)
}

func (c *request) validateProbeRetry(job M) {
	src := lookupMediaProbeTarget(c.db, job.s("source"), job.s("target"))
	if src == nil {
		fail(409, "probe_source_missing", "原文件版本已移除或不存在，无法重试媒体探测")
	}
	if src.b("trashed") {
		fail(409, "probe_source_trashed", "原文件已移入回收站，请先还原后再重试媒体探测")
	}
}

func (d *db) fillProbeJob(j M, userNames map[string]string) {
	if j == nil || j.s("kind") != "probe" {
		return
	}
	fileID, versionID := j.s("source"), j.s("target")
	j["fileId"] = fileID
	j["versionId"] = versionID
	src := lookupMediaProbeTarget(d, fileID, versionID)
	sourceState := "missing"
	if src != nil {
		j["fileName"] = src.s("name")
		if owner := src.s("owner"); owner != "" {
			if userNames != nil {
				if uname := userNames[owner]; uname != "" {
					j["ownerUsername"] = uname
				}
			} else if u := d.one("select username from users where id=$1", owner); u != nil && u.s("username") != "" {
				j["ownerUsername"] = u.s("username")
			}
		}
		if curVer := src.s("currentVersionId"); curVer != "" {
			j["currentVersionId"] = curVer
		}
		switch {
		case src.b("trashed"):
			sourceState = "trashed"
		case src.s("currentVersionId") == versionID:
			sourceState = "current"
		default:
			sourceState = "historical"
		}
	}
	j["sourceState"] = sourceState
	st := j.s("status")
	if st == "failed" || st == "paused" {
		blocked := ""
		switch sourceState {
		case "trashed":
			blocked = "source_trashed"
		case "missing":
			blocked = "source_missing"
		}
		j["canRetry"] = blocked == ""
		if blocked != "" {
			j["retryBlockedReason"] = blocked
		}
	}
}

func runOneMediaProbeJob(d *db) (ran bool) {
	releaseSlot, ok := tryAcquireBackgroundConverter()
	if !ok {
		return false
	}
	defer releaseSlot()
	if !d.one("select pg_try_advisory_lock(915282) ok").b("ok") {
		return false
	}
	defer func() {
		defer func() { recover() }()
		d.rows("select pg_advisory_unlock(915282)")
	}()
	j := d.one("update jobs set status='running',updated=now() where id=(select id from jobs where kind='probe' and status in ('queued','running') order by created limit 1 for update skip locked) returning *")
	if j == nil {
		return false
	}
	ran = true
	inTx := false
	defer func() {
		if v := recover(); v != nil {
			if inTx {
				_ = d.rollbackExplicit()
			}
			d.rows("update jobs set status='failed',error=$2,updated=now() where id=$1 and status='running' and source=$3 and target=$4",
				j.s("id"), mediaProbeFailureMessage(v), j.s("source"), j.s("target"))
		}
	}()
	fileID, versionID := j.s("source"), j.s("target")
	src := lookupMediaProbeTarget(d, fileID, versionID)
	if src == nil {
		d.rows("update jobs set status='cancelled',error=$2,updated=now() where id=$1 and status='running' and source=$3 and target=$4",
			j.s("id"), "原文件版本已移除，已跳过媒体探测", fileID, versionID)
		return true
	}
	if src.b("trashed") {
		d.rows("update jobs set status='cancelled',error=$2,updated=now() where id=$1 and status='running' and source=$3 and target=$4",
			j.s("id"), "原文件已移入回收站，已跳过媒体探测", fileID, versionID)
		return true
	}
	blobID := src.s("blob")
	if d.one("select version_id from media_metadata where version_id=$1 and file_id=$2 and blob_id=$3", versionID, fileID, blobID) != nil {
		d.rows("update jobs set status='done',done=1,error='',updated=now() where id=$1 and status='running' and source=$2 and target=$3",
			j.s("id"), fileID, versionID)
		return true
	}
	if strings.ToLower(path.Ext(src.s("name"))) == ".ts" {
		r := d.open(src)
		isTS := looksLikeMPEGTS(r)
		_ = r.Close()
		if !isTS {
			d.rows("update jobs set status='done',done=0,error='',updated=now() where id=$1 and status='running' and source=$2 and target=$3",
				j.s("id"), fileID, versionID)
			return true
		}
	}
	inPath, cleanup := d.materialize(src)
	defer cleanup()
	ctx, stop := context.WithTimeout(context.Background(), mediaProbeTimeout)
	defer stop()
	info := mediaProbeRunner(ctx, inPath)
	parsed, ok := parseMediaProbeInfo(info)
	if !ok {
		fail(415, "probe", "未能读取有效的媒体信息")
	}
	audioJSON, err := json.Marshal(parsed.audioTracks)
	must(err)
	subJSON, err := json.Marshal(parsed.subtitleTracks)
	must(err)

	d.rows("BEGIN")
	inTx = true
	if d.one("select id from jobs where id=$1 and status='running' and source=$2 and target=$3 for update", j.s("id"), fileID, versionID) == nil {
		d.rows("ROLLBACK")
		inTx = false
		return true
	}
	srcNow := lookupMediaProbeTarget(d, fileID, versionID)
	if srcNow == nil || srcNow.s("blob") != blobID || srcNow.b("trashed") {
		d.rows("update jobs set status='cancelled',error=$2,updated=now() where id=$1 and status='running' and source=$3 and target=$4",
			j.s("id"), "探测期间原文件版本已移除或移入回收站，已放弃写入", fileID, versionID)
		d.rows("COMMIT")
		inTx = false
		return true
	}
	d.rows(`insert into media_metadata(version_id,file_id,blob_id,container,video_codec,audio_codec,duration_ms,width,height,audio_tracks,subtitle_tracks,probed_at)
		values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11::jsonb,now())
		on conflict (version_id) do nothing`,
		versionID, fileID, blobID, parsed.container, parsed.videoCodec, parsed.audioCodec,
		parsed.durationMs, parsed.width, parsed.height, string(audioJSON), string(subJSON))
	d.rows("update jobs set status='done',done=1,error='',updated=now() where id=$1 and status='running' and source=$2 and target=$3",
		j.s("id"), fileID, versionID)
	d.rows("COMMIT")
	inTx = false
	return true
}
