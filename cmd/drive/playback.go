// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

func derivatives() string { return filepath.Join(bulk.Name(), "default", "derivatives") }
func (c *request) playback(f M, op string) (bool, any) {
	if op != "playback" && op != "preview" {
		return false, nil
	}
	q := c.r.URL.Query()
	mode := q.Get("mode")
	token := q.Get("ticket")
	principal := "session:" + c.sid
	if c.link != "" {
		principal = "link:" + c.link
	}
	if op == "playback" {
		q.Del("part")
		q.Del("ticket")
		until := time.Now().Add(10 * time.Minute)
		q.Set("ticket", seal(jsonStr(M{"file": f.s("id"), "blob": f.s("blob"), "principal": principal, "expires": fmt.Sprint(until.Unix()), "mode": mode})))
		resp := M{"url": strings.TrimSuffix(c.r.URL.Path, "/playback") + "/preview?" + q.Encode(), "expiresAt": until.UTC()}
		if ver := f.s("versionId"); ver != "" {
			resp["versionId"] = ver
			// Only report the codec of this exact version when the player receives the original.
			ext := strings.ToLower(filepath.Ext(f.s("name")))
			if mode == "" && videoExt.MatchString(ext) && directMediaPreview(ext) {
				if c.one(`select version_id from media_metadata where version_id=$1 and file_id=$2 and blob_id=$3
					and lower(video_codec) in ('hevc','h265')`, ver, f.s("id"), f.s("blob")) != nil {
					resp["directVideoCodec"] = "hevc"
				}
			}
		}
		return true, resp
	}
	if token != "" {
		var claim M
		if json.Unmarshal([]byte(unseal(token)), &claim) != nil || claim.s("file") != f.s("id") || claim.s("blob") != f.s("blob") || claim.s("principal") != principal || claim.s("mode") != mode || claim.n("expires") <= time.Now().Unix() {
			c.w.Header().Set("X-Playback-Error", "ticket_expired")
			fail(403, "ticket_expired", "播放凭证已失效")
		}
	}
	if mode != "hls" {
		return false, nil
	}
	if token == "" {
		c.w.Header().Set("X-Playback-Error", "ticket_expired")
		fail(403, "ticket_expired", "缺少播放凭证")
	}
	c.checkPool("default", false)
	hash := digest(f.s("hash") + "hls")
	dir := derivatives()
	base := filepath.Join(dir, hash)
	hlsNames := []string{hash + ".m3u8", hash + ".ts"}
	if q.Get("part") == "stream" {
		releaseUse := acquireDerivativeUse(hlsNames...)
		file, e := openDerivativeShared(base + ".ts")
		if e != nil {
			releaseUse()
			if os.IsNotExist(e) {
				missing()
			}
			must(e)
		}
		releaseFG := acquireForegroundPlaybackStream()
		var cleanOnce sync.Once
		cleanup := func() {
			cleanOnce.Do(func() {
				_ = file.Close()
				releaseUse()
				releaseFG()
				pruneMediaCacheAfterRelease()
			})
		}
		c.onExit = append(c.onExit, cleanup)
		if c.defaultPoolWritable() {
			now := time.Now()
			_ = os.Chtimes(base+".ts", now, now)
			_ = os.Chtimes(base+".m3u8", now, now)
		}
		c.w.Header().Set("Content-Type", "video/mp2t")
		c.w.Header().Set("X-Accel-Buffering", "no")
		c.after = func() {
			defer cleanup()
			var rs io.ReadSeeker = file
			if afterDerivativeStreamOpen != nil {
				rs = afterDerivativeStreamOpen("hls", "stream.ts", rs)
			}
			c.serveGuardedReadSeeker(c.w, f.s("id"), "stream.ts", time.Time{}, rs)
		}
		return true, nil
	}
	releaseUse := acquireDerivativeUse(hlsNames...)
	defer releaseUse()
	readCachedHLS := func() ([]byte, bool) {
		tsFile, errTS := openDerivativeShared(base + ".ts")
		if errTS != nil {
			return nil, false
		}
		defer tsFile.Close()
		m3u8File, errM := openDerivativeShared(base + ".m3u8")
		if errM != nil {
			return nil, false
		}
		defer m3u8File.Close()
		data, errR := io.ReadAll(m3u8File)
		if errR != nil {
			return nil, false
		}
		return data, true
	}
	data, ok := readCachedHLS()
	if ok && c.defaultPoolWritable() {
		now := time.Now()
		_ = os.Chtimes(base+".m3u8", now, now)
		_ = os.Chtimes(base+".ts", now, now)
	}
	if !ok {
		ctx, cancel := context.WithTimeout(c.r.Context(), 10*time.Minute)
		defer cancel()
		releaseSlot, acquired := acquireForegroundConverter(ctx)
		if !acquired {
			fail(503, "busy", "转换繁忙")
		}
		defer releaseSlot()
		data, ok = readCachedHLS()
		if !ok {
			c.checkPool("default", true)
			dir = ensureDefaultDerivativesDir()
			lim := effectiveMediaCacheLimits(c.settings("media"))
			checkTmpBudgetBeforeWork(dir, lim.tmp)
			inPath, cleanSrc := c.materialize(f)
			defer cleanSrc()
			work, e := os.MkdirTemp(dir, "tmp-")
			must(e)
			defer os.RemoveAll(work)
			stagedSrc := ""
			if isStagedTempFile(dir, inPath) {
				stagedSrc = inPath
			}
			hlsOutputs := []string{filepath.Join(work, "stream.ts"), filepath.Join(work, "index.m3u8")}
			mon := startTempBudgetMonitor(ctx, dir, work, stagedSrc, hlsOutputs, lim.tmp, effectiveOutputLimit(lim, "hls"))
			runMonitored(mon, "HLS 输出超出预览缓存上限", func() {
				hls(mon.ctx, inPath, work)
			})
			tsSt, e := os.Stat(filepath.Join(work, "stream.ts"))
			must(e)
			m3u8St, e := os.Stat(filepath.Join(work, "index.m3u8"))
			must(e)
			hlsBytes := tsSt.Size() + m3u8St.Size()
			if tsSt.Size() <= 0 || m3u8St.Size() <= 0 || hlsBytes >= 4294967296 {
				fail(413, "conversion", "HLS 输出超出限制")
			}
			if hlsBytes > lim.tmp || measureActiveTempBytes(dir) > lim.tmp {
				failTempLimit(lim.tmp)
			}
			if outLim := effectiveOutputLimit(lim, "hls"); hlsBytes > outLim {
				failCacheLimit(outLim, "HLS 输出超出预览缓存上限")
			}
			tsFile, e := publishDerivativeAndHoldShared(filepath.Join(work, "stream.ts"), base+".ts")
			must(e)
			defer tsFile.Close()
			m3u8File, e := publishDerivativeAndHoldShared(filepath.Join(work, "index.m3u8"), base+".m3u8")
			must(e)
			defer m3u8File.Close()
			data, e = io.ReadAll(m3u8File)
			must(e)
			cachePruneWithLimits(dir, lim)
		} else if c.defaultPoolWritable() {
			now := time.Now()
			_ = os.Chtimes(base+".m3u8", now, now)
			_ = os.Chtimes(base+".ts", now, now)
		}
	}
	q.Set("part", "stream")
	uri := c.r.URL.Path + "?" + q.Encode()
	body := strings.ReplaceAll(string(data), "\nstream.ts", "\n"+uri)
	payload := []byte(body)
	c.w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	c.w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	c.w.Header().Set("X-Accel-Buffering", "no")
	c.after = func() { c.serveGuardedBytes(c.w, f.s("id"), payload) }
	return true, nil
}
func exists(p string) bool { _, e := os.Stat(p); return e == nil }
func hls(ctx context.Context, input, work string) {
	cmd := commandWithTmpDir(ctx, work, "ffmpeg", "-v", "error", "-nostdin", "-protocol_whitelist", "file,pipe", "-format_whitelist", "mov,matroska,webm,avi,mpegts", "-i", input, "-map", "0:v:0", "-map", "0:a:0?", "-threads", "1", "-c:v", "copy", "-c:a", "aac", "-hls_time", "6", "-hls_playlist_type", "vod", "-hls_flags", "single_file", "-hls_segment_filename", "stream.ts", "index.m3u8")
	cmd.Dir = work
	if cmd.Run() != nil {
		fail(415, "hls", "该媒体无法转封装为 HLS")
	}
}
var transcodeRunner = convertMedia

func lookupTranscodeSource(d *db, blobID, owner string) M {
	if blobID == "" {
		return nil
	}
	return d.one("select b.id blob,b.hash,b.pool,b.size from blobs b join versions v on v.blob=b.id join tree t on v.file=t.id where b.id=$1 and not t.trashed and ($2='' or t.owner=$2) limit 1", blobID, owner)
}

func lookupTrashedTranscodeSource(d *db, blobID, owner string) M {
	if blobID == "" {
		return nil
	}
	return d.one(`select t.id "fileId",t.name "fileName",v.id "versionId",b.hash "blobHash"
		from blobs b join versions v on v.blob=b.id join tree t on v.file=t.id
		where b.id=$1 and t.trashed and ($2='' or t.owner=$2) order by v.seq desc limit 1`, blobID, owner)
}

func (c *request) validateTranscodeRetry(job M) {
	cfg := c.settings("media")
	if !cfg.b("transcode") {
		fail(415, "transcode_disabled", "管理员尚未开启完整转码")
	}
	b := lookupTranscodeSource(c.db, job.s("source"), job.s("target"))
	if b == nil {
		if lookupTrashedTranscodeSource(c.db, job.s("source"), job.s("target")) != nil {
			fail(409, "transcode_source_trashed", "原文件已移入回收站，请先还原后再重试转码")
		}
		fail(409, "transcode_source_missing", "原文件版本已移除或不存在，无法重试该旧转码任务；若已上传新版本，请直接预览最新文件")
	}
	hash := digest(b.s("hash") + "transcode" + cfg.s("height"))
	if job.s("id") != videoJobID(job.s("target"), hash) {
		fail(409, "transcode_obsolete", "转码分辨率设置已变更，旧任务已失效，请取消旧任务并从最新预览重新触发")
	}
}

func transcodeFailureMessage(v any) string {
	var p problem
	switch x := v.(type) {
	case problem:
		p = x
	case problemDetail:
		p = x.problem
	default:
		return "视频转换失败"
	}
	switch p.code {
	case "transcode_disabled", "transcode_source_missing", "transcode_source_trashed", "transcode_obsolete":
		if p.msg != "" {
			return p.msg
		}
	case "readonly":
		return "默认存储池当前只读，无法写入转码缓存"
	case "offline", "mount":
		return "默认存储池不可用或挂载异常，无法继续转码"
	case "conversion":
		if p.msg != "" {
			return p.msg
		}
	}
	return "视频转换失败"
}

// Queue slots belong to the file owner. The output cache remains content-addressed.
func videoJobID(owner, hash string) string {
	if owner == "" {
		return "media-" + hash // Legacy jobs were queued with an empty target.
	}
	return "media-" + digest(owner+":"+hash)
}

// uniqueLegacyTranscodeOwner returns the sole owner of a legacy (target='')
// transcode job's source blob only when at least one non-trashed version exists
// and every file referencing that blob (live or trashed) belongs to that same owner.
// Ambiguous multi-owner or unreferenced legacy blobs return "" without guessing.
func uniqueLegacyTranscodeOwner(d *db, blobID string) string {
	if blobID == "" {
		return ""
	}
	r := d.one(`select case
			when count(distinct f.owner)=1 and bool_or(not t.trashed) then min(f.owner)
			else ''
		end owner
		from versions v
		join files f on v.file=f.id
		join tree t on t.id=f.id
		where v.blob=$1`, blobID)
	if r == nil {
		return ""
	}
	return r.s("owner")
}

func (c *request) checkVideoSlot(owner, key string) {
	c.rows("select pg_advisory_xact_lock(hashtextextended($1,734))", owner)
	// A repeated request for an active job does not consume another slot.
	// Legacy target='' jobs are counted only when unambiguously attributable to owner
	// (at least one live non-trashed version for owner and no reference owned by anyone else).
	if c.one(`select count(*) n from jobs j
		where j.kind='transcode' and j.id<>$2 and j.status in ('running','queued')
		and (
			j.target=$1
			or (
				j.target=''
				and exists(
					select 1 from versions v join tree t on v.file=t.id
					where v.blob=j.source and not t.trashed and t.owner=$1
				)
				and not exists(
					select 1 from versions v join files f on v.file=f.id
					where v.blob=j.source and f.owner<>$1
				)
			)
		)`, owner, key).n("n") >= 10 {
		fail(429, "busy", "转码队列已满")
	}
}

func (c *request) queueVideo(f, cfg M) M {
	owner := require(c.one("select owner from files where id=$1", f.s("id"))).s("owner")
	if owner == "" {
		conflict()
	}
	hash := digest(f.s("hash") + "transcode" + cfg.s("height"))
	key := videoJobID(owner, hash)
	c.checkVideoSlot(owner, key)
	blobID := f.s("blob")
	existing := c.one("select id,kind,source,target,status,error from jobs where id=$1", key)
	var j M
	if existing == nil {
		j = require(c.one(`insert into jobs(id,kind,source,target) values($1,'transcode',$2,$3) returning status,error`, key, blobID, owner))
	} else {
		if existing.s("kind") != "transcode" || existing.s("target") != owner {
			conflict()
		}
		st := existing.s("status")
		oldLive := existing.s("source") == blobID || lookupTranscodeSource(c.db, existing.s("source"), owner) != nil
		switch {
		case st == "done" || st == "cancelled" || (st == "failed" && !oldLive):
			j = require(c.one(`update jobs set status='queued',source=$2,error='',updated=now() where id=$1 and kind='transcode' and target=$3 returning status,error`, key, blobID, owner))
		case (st == "queued" || st == "paused") && !oldLive:
			j = require(c.one(`update jobs set source=$2,updated=now() where id=$1 and kind='transcode' and target=$3 returning status,error`, key, blobID, owner))
		default:
			j = existing
		}
	}
	c.status = 503
	c.w.Header().Set("Retry-After", "5")
	resp := M{"code": "transcoding", "message": "正在后台准备视频，请稍后重试", "jobId": key, "status": j.s("status")}
	if ver := f.s("versionId"); ver != "" {
		resp["versionId"] = ver
	}
	if j.s("status") == "failed" && j.s("error") != "" {
		resp["jobError"] = j.s("error")
		if r := transcodeErrorReason(j.s("error")); r != "" {
			resp["jobErrorReason"] = r
		}
	}
	return resp
}

func runOneTranscodeJob(d *db) (ran bool) {
	releaseSlot, ok := tryAcquireBackgroundConverter()
	if !ok {
		return false
	}
	defer releaseSlot()
	if !d.one("select pg_try_advisory_lock(915281) ok").b("ok") {
		return false
	}
	defer func() {
		defer func() { recover() }()
		d.rows("select pg_advisory_unlock(915281)")
	}()
	j := d.one("update jobs set status='running',updated=now() where id=(select id from jobs where kind='transcode' and status in ('queued','running') order by created limit 1 for update skip locked) returning *")
	if j == nil {
		return false
	}
	ran = true
	defer func() {
		if v := recover(); v != nil {
			d.rows("update jobs set status='failed',error=$2,updated=now() where id=$1 and status='running' and source=$3", j.s("id"), transcodeFailureMessage(v), j.s("source"))
		}
	}()
	cfg := d.settings("media")
	if !cfg.b("transcode") {
		fail(415, "transcode_disabled", "管理员已关闭完整转码，任务已停止")
	}
	b := lookupTranscodeSource(d, j.s("source"), j.s("target"))
	if b == nil {
		fail(404, "transcode_source_missing", "原文件版本已移除或移入回收站，无法继续转码")
	}
	hash := digest(b.s("hash") + "transcode" + cfg.s("height"))
	if j.s("id") != videoJobID(j.s("target"), hash) {
		fail(409, "transcode_obsolete", "转码分辨率设置已变更，旧任务已失效，请从最新预览重新触发")
	}
	d.checkPool("default", true)
	lim := effectiveMediaCacheLimits(cfg)
	dir := ensureDefaultDerivativesDir()
	checkTmpBudgetBeforeWork(dir, lim.tmp)
	inPath, cleanup := d.materialize(b)
	defer cleanup()
	releaseUse := acquireDerivativeUse(hash + ".mp4")
	defer releaseUse()
	work, err := os.MkdirTemp(dir, "tmp-")
	must(err)
	defer os.RemoveAll(work)
	tmp := filepath.Join(work, "output.mp4")
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Hour)
	defer stop()
	stagedSrc := ""
	if isStagedTempFile(dir, inPath) {
		stagedSrc = inPath
	}
	mon := startTempBudgetMonitor(ctx, dir, work, stagedSrc, []string{tmp}, lim.tmp, effectiveOutputLimit(lim, "hls"))
	runMonitored(mon, "转码输出超出预览缓存上限", func() {
		transcodeRunner(mon.ctx, inPath, tmp, "transcode", min(cfg.n("height"), 720))
	})
	st, e := os.Stat(tmp)
	must(e)
	if st.Size() <= 0 || st.Size() >= 4294967296 {
		failCacheLimit(effectiveOutputLimit(lim, "hls"), "转码输出超出预览缓存上限")
	}
	if st.Size() > lim.tmp || measureActiveTempBytes(dir) > lim.tmp {
		failTempLimit(lim.tmp)
	}
	if outLim := effectiveOutputLimit(lim, "hls"); st.Size() > outLim {
		failCacheLimit(outLim, "转码输出超出预览缓存上限")
	}
	if d.one("select id from jobs where id=$1 and status='running' and source=$2", j.s("id"), j.s("source")) == nil {
		return true
	}
	cfgNow := d.settings("media")
	if !cfgNow.b("transcode") {
		fail(415, "transcode_disabled", "转码期间管理员已关闭完整转码，已中止写入结果")
	}
	bNow := lookupTranscodeSource(d, j.s("source"), j.s("target"))
	if bNow == nil {
		fail(404, "transcode_source_missing", "转码期间原文件版本已移除或移入回收站，已中止写入结果")
	}
	hashNow := digest(bNow.s("hash") + "transcode" + cfgNow.s("height"))
	if hashNow != hash || j.s("id") != videoJobID(j.s("target"), hashNow) {
		fail(409, "transcode_obsolete", "转码期间分辨率设置已变更，旧任务已失效，已中止写入结果")
	}
	limNow := effectiveMediaCacheLimits(cfgNow)
	if st.Size() > limNow.tmp || measureActiveTempBytes(dir) > limNow.tmp {
		failTempLimit(limNow.tmp)
	}
	if outLimNow := effectiveOutputLimit(limNow, "hls"); st.Size() > outLimNow {
		failCacheLimit(outLimNow, "转码输出超出预览缓存上限")
	}
	d.checkPool("default", true)
	pubFile, err := publishDerivativeAndHoldShared(tmp, filepath.Join(dir, hash+".mp4"))
	must(err)
	defer pubFile.Close()
	cachePruneWithLimits(dir, limNow)
	d.rows("update jobs set status='done',updated=now(),done=1,error='' where id=$1 and status='running' and source=$2", j.s("id"), j.s("source"))
	return true
}

func runVideoWorkerTick(d *db) {
	for i := 0; i < 8 && !foregroundPlaybackBusy() && runOneMediaProbeJob(d); i++ {
	}
	if !foregroundPlaybackBusy() {
		runOneTranscodeJob(d)
	}
}

func videoWorker() {
	for {
		time.Sleep(2 * time.Second)
		func() {
			defer func() { recover() }()
			d := connect()
			defer d.close()
			runVideoWorkerTick(d)
		}()
	}
}
