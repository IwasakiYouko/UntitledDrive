// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
		return true, M{"url": strings.TrimSuffix(c.r.URL.Path, "/playback") + "/preview?" + q.Encode(), "expiresAt": until.UTC()}
	}
	if token != "" {
		var claim M
		if json.Unmarshal([]byte(unseal(token)), &claim) != nil || claim.s("file") != f.s("id") || claim.s("blob") != f.s("blob") || claim.s("principal") != principal || claim.s("mode") != mode || claim.n("expires") <= time.Now().Unix() {
			fail(403, "ticket_expired", "播放凭证已失效")
		}
	}
	if mode != "hls" {
		return false, nil
	}
	if token == "" {
		fail(403, "ticket_expired", "缺少播放凭证")
	}
	c.checkPool("default", true)
	hash := digest(f.s("hash") + "hls")
	dir := derivatives()
	must(os.MkdirAll(dir, 0700))
	base := filepath.Join(dir, hash)
	hlsNames := []string{hash + ".m3u8", hash + ".ts"}
	if q.Get("part") == "stream" {
		releaseUse := acquireDerivativeUse(hlsNames...)
		file, e := os.Open(base + ".ts")
		if e != nil {
			releaseUse()
			missing()
		}
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_SH)
		c.rollback = append(c.rollback, func() { file.Close(); releaseUse() })
		c.w.Header().Set("Content-Type", "video/mp2t")
		c.w.Header().Set("X-Accel-Buffering", "no")
		c.after = func() {
			defer releaseUse()
			defer file.Close()
			http.ServeContent(c.guarded(c.w, f.s("id")), c.r, "stream.ts", time.Time{}, file)
		}
		return true, nil
	}
	converter <- struct{}{}
	defer func() { <-converter }()
	releaseUse := acquireDerivativeUse(hlsNames...)
	defer releaseUse()
	if _, e := os.Stat(base + ".m3u8"); os.IsNotExist(e) || !exists(base+".ts") {
		inPath, cleanup := c.materialize(f)
		defer cleanup()
		work, e := os.MkdirTemp(dir, "tmp-")
		must(e)
		defer os.RemoveAll(work)
		ctx, cancel := context.WithTimeout(c.r.Context(), 10*time.Minute)
		defer cancel()
		hls(ctx, inPath, work)
		must(os.Rename(filepath.Join(work, "stream.ts"), base+".ts"))
		must(os.Rename(filepath.Join(work, "index.m3u8"), base+".m3u8"))
	}
	data, e := os.ReadFile(base + ".m3u8")
	must(e)
	q.Set("part", "stream")
	uri := c.r.URL.Path + "?" + q.Encode()
	body := strings.ReplaceAll(string(data), "\nstream.ts", "\n"+uri)
	c.w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	c.w.Header().Set("X-Accel-Buffering", "no")
	c.after = func() { c.w.Write([]byte(body)) }
	return true, nil
}
func exists(p string) bool { _, e := os.Stat(p); return e == nil }
func hls(ctx context.Context, input, work string) {
	cmd := command(ctx, "ffmpeg", "-v", "error", "-nostdin", "-protocol_whitelist", "file,pipe", "-format_whitelist", "mov,matroska,webm,avi,mpegts", "-i", input, "-map", "0:v:0", "-map", "0:a:0?", "-threads", "1", "-c:v", "copy", "-c:a", "aac", "-hls_time", "6", "-hls_playlist_type", "vod", "-hls_flags", "single_file", "-hls_segment_filename", "stream.ts", "index.m3u8")
	cmd.Dir = work
	if cmd.Run() != nil {
		fail(415, "hls", "该媒体无法转封装为 HLS")
	}
}
// Queue slots belong to the file owner. The output cache remains content-addressed.
func videoJobID(owner, hash string) string {
	if owner == "" {
		return "media-" + hash // Legacy jobs were queued with an empty target.
	}
	return "media-" + digest(owner+":"+hash)
}

func (c *request) checkVideoSlot(owner, key string) {
	c.rows("select pg_advisory_xact_lock(hashtextextended($1,734))", owner)
	// A repeated request for an active job does not consume another slot.
	if c.one("select count(*) n from jobs where kind='transcode' and target=$1 and id<>$2 and status in ('running','queued')", owner, key).n("n") >= 10 {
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
	j := require(c.one(`insert into jobs(id,kind,source,target) values($1,'transcode',$2,$3)
		on conflict(id) do update set status=case when jobs.status='done' then 'queued' else jobs.status end,
		source=case when jobs.status='done' then excluded.source else jobs.source end
		where jobs.kind=excluded.kind and jobs.target=excluded.target returning status`, key, f.s("blob"), owner))
	c.status = 503
	c.w.Header().Set("Retry-After", "5")
	return M{"code": "transcoding", "message": "正在后台准备视频，请稍后重试", "jobId": key, "status": j.s("status")}
}
func videoWorker() {
	for {
		time.Sleep(2 * time.Second)
		func() {
			defer func() { recover() }()
			d := connect()
			defer d.close()
			if !d.one("select pg_try_advisory_lock(915281) ok").b("ok") {
				return
			}
			j := d.one("update jobs set status='running',updated=now() where id=(select id from jobs where kind='transcode' and status in ('queued','running') order by created limit 1 for update skip locked) returning *")
			if j == nil {
				return
			}
			defer func() {
				if recover() != nil {
					d.rows("update jobs set status='failed',error='视频转换失败',updated=now() where id=$1 and status='running'", j.s("id"))
				}
			}()
			cfg := d.settings("media")
			if !cfg.b("transcode") {
				deny()
			}
			b := require(d.one("select b.id blob,b.hash,b.pool,b.size from blobs b join versions v on v.blob=b.id join tree t on v.file=t.id where b.id=$1 and not t.trashed and ($2='' or t.owner=$2) limit 1", j.s("source"), j.s("target")))
			hash := digest(b.s("hash") + "transcode" + cfg.s("height"))
			if j.s("id") != videoJobID(j.s("target"), hash) {
				conflict()
			}
			d.checkPool("default", true)
			inPath, cleanup := d.materialize(b)
			defer cleanup()
			converter <- struct{}{}
			defer func() { <-converter }()
			releaseUse := acquireDerivativeUse(hash + ".mp4")
			defer releaseUse()
			dir := derivatives()
			must(os.MkdirAll(dir, 0700))
			tmp := filepath.Join(dir, "tmp-"+id()+".mp4")
			defer os.Remove(tmp)
			ctx, stop := context.WithTimeout(context.Background(), 2*time.Hour)
			defer stop()
			convertMedia(ctx, inPath, tmp, "transcode", min(cfg.n("height"), 720))
			st, e := os.Stat(tmp)
			must(e)
			if st.Size() <= 0 || st.Size() >= 4294967296 || st.Size() > cfg.n("cacheBytes") {
				conflict()
			}
			if d.one("select id from jobs where id=$1 and status='running'", j.s("id")) == nil {
				return
			}
			must(os.Rename(tmp, filepath.Join(dir, hash+".mp4")))
			cachePrune(dir, cfg.n("cacheBytes"))
			d.rows("update jobs set status='done',updated=now(),done=1,error='' where id=$1 and status='running'", j.s("id"))
		}()
	}
}
