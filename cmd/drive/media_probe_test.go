// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMediaProbeUploadQueueVersionIsolationAndDetail(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "mp-a", "user", 64<<20)
	cookieB := seedUserSession(d, "mp-b", "user", 64<<20)
	cookieC := seedUserSession(d, "mp-c", "user", 64<<20)
	cookieTiny := seedUserSession(d, "mp-tiny", "user", 16)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	prevRunner := mediaProbeRunner
	t.Cleanup(func() { mediaProbeRunner = prevRunner })

	// 0. Verify media_001.sql migration registered at storage_revision=21 and backup table ordering.
	if d.one("select v from storage_revision where v=21") == nil {
		t.Fatal("expected storage_revision=21 for media_001.sql")
	}
	verIdx, mmIdx := -1, -1
	for i, tbl := range tables {
		if tbl == "versions" {
			verIdx = i
		}
		if tbl == "media_metadata" {
			mmIdx = i
		}
	}
	if verIdx < 0 || mmIdx != verIdx+1 {
		t.Fatalf("media_metadata must appear directly after versions in backup tables: versions=%d media_metadata=%d", verIdx, mmIdx)
	}

	mkdir := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	uploadMultipart := func(cookie, parentID, name, conflict string, payload []byte) M {
		body, ct := multipartBody(t, parentID, name, payload)
		urlPath := "/api/v1/files"
		if conflict != "" {
			urlPath += "?conflict=" + conflict
		}
		rec := callDrive("POST", urlPath, cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}

	// 1. CR-15 transactional rollback: failed upload (quota exceeded) leaves ZERO probe jobs and ZERO metadata.
	bodyOver, ctOver := multipartBody(t, "", "quota-fail.mp4", bytes.Repeat([]byte{0x01}, 128))
	recOver := callDrive("POST", "/api/v1/files", cookieTiny, bodyOver, map[string]string{"Content-Type": ctOver})
	if recOver.Code != 507 {
		t.Fatalf("over-quota media upload expected 507, got %d %s", recOver.Code, recOver.Body.String())
	}
	if n := d.one("select count(*) n from jobs where kind='probe'").n("n"); n != 0 {
		t.Fatalf("rolled-back upload must leave 0 probe jobs, got %d", n)
	}
	// Also verify explicit transaction rollback after enqueueMediaProbe leaves 0 probe jobs (CR-15).
	d.rows("BEGIN")
	(&request{db: d}).enqueueMediaProbe("rb-file", "rb-ver", "rollback.mp4", 1024)
	d.rows("ROLLBACK")
	if n := d.one("select count(*) n from jobs where id=$1", mediaProbeJobID("rb-file", "rb-ver")).n("n"); n != 0 {
		t.Fatalf("explicit tx rollback after enqueueMediaProbe must leave 0 probe jobs, got %d", n)
	}

	// 2. Non-media upload (.txt) enqueues 0 probe jobs; detail omits mediaInfo.
	txtUp := uploadMultipart(cookieA, "", "notes.txt", "", []byte("plain text"))
	if n := d.one("select count(*) n from jobs where kind='probe'").n("n"); n != 0 {
		t.Fatalf("non-media upload must leave 0 probe jobs, got %d", n)
	}
	txtDetail := decodeJSON(t, callDrive("GET", "/api/v1/files/"+txtUp.s("id"), cookieA, nil, nil))
	if txtDetail.has("mediaInfo") {
		t.Fatalf("non-media detail must not include mediaInfo: %v", txtDetail)
	}

	// 3. Shared folder + tus upload + duplicate complete idempotency (MED-01.1: exactly 1 probe job).
	sharedDir := mkdir(cookieA, "", "MediaShare")
	d.rows("insert into shares(id,file,uid,permission) values('sh-mp-b',$1,'mp-b','read')", sharedDir)

	var sampleMP4 []byte
	hasRealFFmpeg := false
	if _, e1 := exec.LookPath("ffmpeg"); e1 == nil {
		if _, e2 := exec.LookPath("ffprobe"); e2 == nil {
			tmpDir := t.TempDir()
			clipPath := filepath.Join(tmpDir, "clip-v1.mp4")
			ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			cmd := command(ctx, "ffmpeg", "-v", "error",
				"-f", "lavfi", "-i", "color=size=64x48:duration=1:rate=8",
				"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
				"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-ac", "1",
				"-threads", "1", "-movflags", "+faststart", clipPath)
			if out, err := cmd.CombinedOutput(); err == nil {
				if raw, rerr := os.ReadFile(clipPath); rerr == nil && len(raw) > 0 {
					sampleMP4 = raw
					hasRealFFmpeg = true
				}
			} else {
				t.Logf("real ffmpeg clip generation unavailable (%v: %s); falling back to synthetic probe hook", err, string(out))
			}
		}
	}
	if len(sampleMP4) == 0 {
		sampleMP4 = []byte("synthetic-mp4-v1-payload")
	}

	// Upload v1 via tus and repeat POST /uploads/{id}/complete to prove single idempotent probe job.
	tusMeta := "parentId " + base64.StdEncoding.EncodeToString([]byte(sharedDir)) +
		",filename " + base64.StdEncoding.EncodeToString([]byte("demo.mp4"))
	createRec := callDrive("POST", "/api/upload/tus", cookieA, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   fmt.Sprint(len(sampleMP4)),
		"Upload-Metadata": tusMeta,
	})
	if createRec.Code != 201 {
		t.Fatalf("tus create: %d %s", createRec.Code, createRec.Body.String())
	}
	upID := decodeJSON(t, createRec).s("id")
	patchRec := callDrive("PATCH", "/api/upload/tus/"+upID, cookieA, bytes.NewReader(sampleMP4), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	if patchRec.Code != 204 {
		t.Fatalf("tus patch: %d %s", patchRec.Code, patchRec.Body.String())
	}
	fileID := patchRec.Header().Get("Upload-File-Id")
	if fileID == "" {
		t.Fatal("tus completion missing Upload-File-Id")
	}
	// Duplicate complete request via receipt must return same file and must NOT duplicate the probe job.
	dupRec := callDrive("POST", "/api/v1/uploads/"+upID+"/complete", cookieA, nil, nil)
	if dupRec.Code != 200 {
		t.Fatalf("duplicate complete expected 200, got %d %s", dupRec.Code, dupRec.Body.String())
	}
	v1Node := decodeJSON(t, dupRec)
	v1ID := v1Node.s("versionId")
	wantJob1 := mediaProbeJobID(fileID, v1ID)
	// Explicit duplicate enqueue call with same (kind, file, version) also stays idempotent.
	(&request{db: d}).enqueueMediaProbe(fileID, v1ID, "demo.mp4", int64(len(sampleMP4)))

	jobsV1 := d.rows("select id,kind,source,target,status from jobs where kind='probe' and source=$1", fileID)
	if len(jobsV1) != 1 || jobsV1[0].s("id") != wantJob1 || jobsV1[0].s("target") != v1ID || jobsV1[0].s("status") != "queued" {
		t.Fatalf("expected exactly 1 queued probe job %s for (%s,%s), got %v", wantJob1, fileID, v1ID, jobsV1)
	}

	// 4. Opening detail BEFORE probe completes must NOT invoke ffprobe or fabricate zero values.
	probeCalls := 0
	mediaProbeRunner = func(ctx context.Context, src string) M {
		probeCalls++
		if hasRealFFmpeg {
			return probeMediaBackground(ctx, src)
		}
		return M{
			"format": M{"format_name": "mov,mp4,m4a,3gp,3g2,mj2", "duration": "1.000"},
			"streams": []any{
				map[string]any{"codec_type": "video", "codec_name": "h264", "width": float64(64), "height": float64(48)},
				map[string]any{"codec_type": "audio", "codec_name": "aac", "channels": float64(1)},
			},
		}
	}
	preDetail := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fileID, cookieA, nil, nil))
	if preDetail.has("mediaInfo") || probeCalls != 0 {
		t.Fatalf("detail before probe must omit mediaInfo and never run ffprobe (calls=%d): %v", probeCalls, preDetail)
	}

	// 5. Run async background probe worker once -> persists v1 metadata (real ffprobe when available).
	if !runOneMediaProbeJob(d) {
		t.Fatal("expected runOneMediaProbeJob to execute queued v1 probe")
	}
	if probeCalls != 1 {
		t.Fatalf("expected exactly 1 probe execution, got %d", probeCalls)
	}
	t.Logf("MED-01 v1 probe executed (real_ffprobe=%v)", hasRealFFmpeg)
	if st := d.one("select status,done from jobs where id=$1", wantJob1); st == nil || st.s("status") != "done" || st.n("done") != 1 {
		t.Fatalf("v1 probe job expected done/1, got %v", st)
	}
	// Detail reads for owner A and read-only sharee B return v1 mediaInfo with ZERO new probe calls; unauthorized C gets 404.
	for _, tc := range []struct {
		who    string
		cookie string
	}{{"owner", cookieA}, {"sharee", cookieB}} {
		detRec := callDrive("GET", "/api/v1/files/"+fileID, tc.cookie, nil, nil)
		if detRec.Code != 200 {
			t.Fatalf("%s detail failed: %d %s", tc.who, detRec.Code, detRec.Body.String())
		}
		det := decodeJSON(t, detRec)
		miMap, ok := det["mediaInfo"].(map[string]any)
		if !ok {
			t.Fatalf("%s detail missing mediaInfo after v1 probe: %v", tc.who, det)
		}
		mi := M(miMap)
		if mi.s("videoCodec") != "h264" || mi.s("audioCodec") != "aac" || mi.n("width") != 64 || mi.n("height") != 48 || mi.n("durationMs") <= 0 || mi.s("container") == "" {
			t.Fatalf("%s unexpected v1 mediaInfo: %v", tc.who, mi)
		}
		if tracks, ok := mi["audioTracks"].([]any); !ok || len(tracks) < 1 {
			t.Fatalf("%s expected audioTracks in v1 mediaInfo: %v", tc.who, mi)
		}
	}
	if recC := callDrive("GET", "/api/v1/files/"+fileID, cookieC, nil, nil); recC.Code != 404 {
		t.Fatalf("unauthorized user C detail expected 404, got %d", recC.Code)
	}
	if probeCalls != 1 {
		t.Fatalf("detail reads must never trigger ffprobe, got calls=%d", probeCalls)
	}

	// 6. Overwrite with v2: BEFORE v2 probe runs, detail MUST NOT leak v1's 64x48 metadata.
	v2Node := uploadMultipart(cookieA, sharedDir, "demo.mp4", "overwrite", []byte("synthetic-mp4-v2-payload"))
	v2ID := v2Node.s("versionId")
	if v2Node.s("id") != fileID || v2ID == "" || v2ID == v1ID {
		t.Fatalf("overwrite expected same fileID with new versionId: got %v", v2Node)
	}
	wantJob2 := mediaProbeJobID(fileID, v2ID)
	if j2 := d.one("select status from jobs where id=$1", wantJob2); j2 == nil || j2.s("status") != "queued" {
		t.Fatalf("expected queued v2 probe job %s, got %v", wantJob2, j2)
	}
	v2PreDet := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fileID, cookieA, nil, nil))
	if v2PreDet.has("mediaInfo") {
		t.Fatalf("v2 detail before probe must NOT bleed v1 metadata: %v", v2PreDet)
	}

	// Run v2 probe with distinct resolution, duration, multi-audio & embedded subtitle tracks.
	mediaProbeRunner = func(ctx context.Context, src string) M {
		probeCalls++
		return M{
			"format": M{"format_name": "matroska,webm", "duration": "125.4"},
			"streams": []any{
				map[string]any{"codec_type": "video", "codec_name": "hevc", "width": float64(1920), "height": float64(1080)},
				map[string]any{"codec_type": "audio", "codec_name": "opus", "channels": float64(2), "tags": map[string]any{"language": "ja", "title": "Stereo"}},
				map[string]any{"codec_type": "subtitle", "codec_name": "subrip", "tags": map[string]any{"language": "zh", "title": "简体中文"}},
			},
		}
	}
	if !runOneMediaProbeJob(d) {
		t.Fatal("expected runOneMediaProbeJob to execute queued v2 probe")
	}
	v2Det := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fileID, cookieA, nil, nil))
	mi2 := M(v2Det["mediaInfo"].(map[string]any))
	if mi2.s("container") != "matroska,webm" || mi2.s("videoCodec") != "hevc" || mi2.s("audioCodec") != "opus" ||
		mi2.n("width") != 1920 || mi2.n("height") != 1080 || mi2.n("durationMs") != 125400 {
		t.Fatalf("unexpected v2 mediaInfo: %v", mi2)
	}
	if subs, ok := mi2["subtitleTracks"].([]any); !ok || len(subs) != 1 || M(subs[0].(map[string]any)).s("language") != "zh" {
		t.Fatalf("expected embedded subtitle track in v2 mediaInfo: %v", mi2)
	}

	// Restoring historical version v1 propagates v1's exact persisted metadata without running ffprobe.
	callsBeforeRestore := probeCalls
	if r := callDrive("POST", "/api/v1/files/"+fileID+"/versions/"+v1ID+"/restore", cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("restore v1 failed: %d %s", r.Code, r.Body.String())
	}
	restoredDet := decodeJSON(t, callDrive("GET", "/api/v1/files/"+fileID, cookieA, nil, nil))
	miRest := M(restoredDet["mediaInfo"].(map[string]any))
	if miRest.s("videoCodec") != "h264" || miRest.n("width") != 64 || miRest.n("height") != 48 || probeCalls != callsBeforeRestore {
		t.Fatalf("restored v1 detail expected 64x48 h264 with 0 new probes, got %v (calls %d->%d)", miRest, callsBeforeRestore, probeCalls)
	}

	// 7. Probe failure (or 30s timeout) marks job failed, writes ZERO media_metadata, and detail omits mediaInfo.
	badUp := uploadMultipart(cookieA, "", "corrupt.mp4", "", []byte("not-a-valid-video"))
	mediaProbeRunner = func(ctx context.Context, src string) M {
		probeCalls++
		fail(504, "probe_timeout", "媒体探测超时（30 秒）")
		return nil
	}
	if !runOneMediaProbeJob(d) {
		t.Fatal("expected runOneMediaProbeJob to run corrupt.mp4 probe")
	}
	badJob := d.one("select status,error from jobs where id=$1", mediaProbeJobID(badUp.s("id"), badUp.s("versionId")))
	if badJob == nil || badJob.s("status") != "failed" || !strings.Contains(badJob.s("error"), "超时") {
		t.Fatalf("timed-out probe job expected failed with timeout msg, got %v", badJob)
	}
	if d.one("select version_id from media_metadata where version_id=$1", badUp.s("versionId")) != nil {
		t.Fatal("failed probe must NOT write media_metadata")
	}
	badDet := decodeJSON(t, callDrive("GET", "/api/v1/files/"+badUp.s("id"), cookieA, nil, nil))
	if badDet.has("mediaInfo") {
		t.Fatalf("failed probe detail must omit mediaInfo (no fake zeros): %v", badDet)
	}

	// 8. File trashed or purged before probe runs: job cancels cleanly, mediaProbeRunner is NOT invoked, 0 metadata written.
	trUp := uploadMultipart(cookieA, "", "to-trash.mp4", "", []byte("trash-video"))
	if r := callDrive("DELETE", "/api/v1/files/"+trUp.s("id"), cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("trash media file failed: %d", r.Code)
	}
	callsBeforeTrash := probeCalls
	if !runOneMediaProbeJob(d) {
		t.Fatal("expected runOneMediaProbeJob to process trashed file's queued probe")
	}
	trJob := d.one("select status from jobs where id=$1", mediaProbeJobID(trUp.s("id"), trUp.s("versionId")))
	if trJob == nil || trJob.s("status") != "cancelled" || probeCalls != callsBeforeTrash {
		t.Fatalf("trashed file probe expected cancelled without invoking ffprobe, got job=%v calls %d->%d", trJob, callsBeforeTrash, probeCalls)
	}
	if d.one("select version_id from media_metadata where version_id=$1", trUp.s("versionId")) != nil {
		t.Fatal("trashed file probe must NOT write media_metadata")
	}

	// 9. Plain TypeScript .ts file is skipped gracefully as non-MPEG-TS without writing media_metadata or failing.
	tsUp := uploadMultipart(cookieA, "", "module.ts", "", []byte("export const x: number = 1;\n"))
	callsBeforeTS := probeCalls
	if !runOneMediaProbeJob(d) {
		t.Fatal("expected runOneMediaProbeJob to process module.ts job")
	}
	tsJob := d.one("select status,done from jobs where id=$1", mediaProbeJobID(tsUp.s("id"), tsUp.s("versionId")))
	if tsJob == nil || tsJob.s("status") != "done" || tsJob.n("done") != 0 || probeCalls != callsBeforeTS {
		t.Fatalf("TypeScript .ts probe expected done/0 without invoking ffprobe, got job=%v calls %d->%d", tsJob, callsBeforeTS, probeCalls)
	}
	if decodeJSON(t, callDrive("GET", "/api/v1/files/"+tsUp.s("id"), cookieA, nil, nil)).has("mediaInfo") {
		t.Fatal("TypeScript .ts detail must not include mediaInfo")
	}
}

func TestMediaProbeYieldsToForegroundPlayback(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "mp-fg", "user", 64<<20)

	prevRunner := mediaProbeRunner
	t.Cleanup(func() { mediaProbeRunner = prevRunner })

	uploadMP4 := func(name string, payload []byte) M {
		body, ct := multipartBody(t, "", name, payload)
		rec := callDrive("POST", "/api/v1/files", cookieA, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}

	p1 := uploadMP4("fg-yield-1.mp4", []byte("packed-mp4-one"))
	p2 := uploadMP4("fg-yield-2.mp4", []byte("packed-mp4-two"))
	j1 := mediaProbeJobID(p1.s("id"), p1.s("versionId"))
	j2 := mediaProbeJobID(p2.s("id"), p2.s("versionId"))

	var probeCalls atomic.Int64
	mediaProbeRunner = func(ctx context.Context, src string) M {
		probeCalls.Add(1)
		return M{
			"format": M{"format_name": "mov,mp4,m4a,3gp,3g2,mj2", "duration": "2.0"},
			"streams": []any{
				M{"codec_type": "video", "codec_name": "h264", "width": float64(64), "height": float64(48)},
			},
		}
	}

	// 1. Active foreground playback stream makes background videoWorker yield BEFORE claiming DB jobs
	// or calling d.materialize (zero .src-* staging files and zero ffprobe invocations).
	releaseStream := acquireForegroundPlaybackStream()
	runVideoWorkerTick(d)
	if probeCalls.Load() != 0 {
		releaseStream()
		t.Fatalf("background probe must not run while foreground playback streams, got calls=%d", probeCalls.Load())
	}
	for _, jid := range []string{j1, j2} {
		if st := d.one("select status from jobs where id=$1", jid).s("status"); st != "queued" {
			releaseStream()
			t.Fatalf("job %s must remain queued while foreground streams, got %q", jid, st)
		}
	}
	if entries, err := os.ReadDir(derivatives()); err == nil {
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), ".src-") {
				releaseStream()
				t.Fatalf("background probe must not stage %s while foreground playback is active", ent.Name())
			}
		}
	}
	releaseStream()

	// 2. Waiting foreground converter request preempts continuous videoWorker probe queue after the
	// in-flight probe finishes (zero starvation: foreground acquires slot before p2 runs).
	inProbe1 := make(chan struct{})
	allowProbe1Finish := make(chan struct{})
	fgGotSlot := make(chan struct{})
	releaseFGCh := make(chan struct{})
	workerDone := make(chan struct{})
	fgDone := make(chan struct{})

	mediaProbeRunner = func(ctx context.Context, src string) M {
		n := probeCalls.Add(1)
		if n == 1 {
			close(inProbe1)
			<-allowProbe1Finish
		}
		return M{
			"format": M{"format_name": "mov,mp4,m4a,3gp,3g2,mj2", "duration": "2.0"},
			"streams": []any{
				M{"codec_type": "video", "codec_name": "h264", "width": float64(64), "height": float64(48)},
			},
		}
	}

	go func() {
		defer close(workerDone)
		dw := connect()
		defer dw.close()
		runVideoWorkerTick(dw)
	}()

	select {
	case <-inProbe1:
	case <-time.After(5 * time.Second):
		close(allowProbe1Finish)
		<-workerDone
		t.Fatal("timed out waiting for probe 1 to enter runner")
	}

	var fgAcquired atomic.Bool
	go func() {
		defer close(fgDone)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		rel, ok := acquireForegroundConverter(ctx)
		if ok {
			fgAcquired.Store(true)
			close(fgGotSlot)
			<-releaseFGCh
			rel()
		}
	}()

	deadline := time.Now().Add(3 * time.Second)
	for !foregroundPlaybackBusy() && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if !foregroundPlaybackBusy() {
		close(allowProbe1Finish)
		close(releaseFGCh)
		<-workerDone
		<-fgDone
		t.Fatal("waiting foreground converter must mark foregroundPlaybackBusy()=true")
	}

	// Let probe 1 complete; worker MUST yield immediately and hand converter to foreground without running p2.
	close(allowProbe1Finish)
	select {
	case <-fgGotSlot:
	case <-time.After(5 * time.Second):
		close(releaseFGCh)
		<-workerDone
		<-fgDone
		t.Fatal("foreground converter was starved and did not acquire slot after probe 1 finished")
	}
	select {
	case <-workerDone:
	case <-time.After(5 * time.Second):
		close(releaseFGCh)
		<-fgDone
		t.Fatal("videoWorker did not yield after probe 1 when foreground acquired converter")
	}
	if !fgAcquired.Load() || probeCalls.Load() != 1 {
		close(releaseFGCh)
		<-fgDone
		t.Fatalf("expected foreground acquisition with exactly 1 probe executed, acquired=%v calls=%d", fgAcquired.Load(), probeCalls.Load())
	}
	if st1 := d.one("select status from jobs where id=$1", j1).s("status"); st1 != "done" {
		close(releaseFGCh)
		<-fgDone
		t.Fatalf("probe 1 expected done, got %q", st1)
	}
	if st2 := d.one("select status from jobs where id=$1", j2).s("status"); st2 != "queued" {
		close(releaseFGCh)
		<-fgDone
		t.Fatalf("probe 2 must stay queued while foreground holds slot, got %q", st2)
	}

	// Release foreground slot -> subsequent idle worker tick drains p2 cleanly.
	close(releaseFGCh)
	<-fgDone
	runVideoWorkerTick(d)
	if probeCalls.Load() != 2 || d.one("select status from jobs where id=$1", j2).s("status") != "done" {
		t.Fatalf("expected probe 2 to complete once foreground idle, calls=%d status=%q", probeCalls.Load(), d.one("select status from jobs where id=$1", j2).s("status"))
	}

	// 3. Direct Range foreground media preview releases foreground stream counter cleanly.
	recPrev := callDrive("GET", "/api/v1/files/"+p1.s("id")+"/preview", cookieA, nil, nil)
	if recPrev.Code != 200 {
		t.Fatalf("direct mp4 preview expected 200, got %d %s", recPrev.Code, recPrev.Body.String())
	}
	if foregroundPlaybackBusy() || mediaFGStreaming.Load() != 0 {
		t.Fatalf("foreground playback stream counter leaked after preview exit: busy=%v streaming=%d", foregroundPlaybackBusy(), mediaFGStreaming.Load())
	}
}

func TestAudioEmbeddedCoverMetadataAndNoVideoMisclassification(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "mp-audio", "user", 64<<20)

	prevRunner := mediaProbeRunner
	t.Cleanup(func() { mediaProbeRunner = prevRunner })

	// 1. Minimal synthetic ffprobe payload: MP3 with attached_pic cover + format tags.
	withCover := M{
		"format": M{
			"format_name": "mp3",
			"duration":    "183.500",
			"tags": M{
				"title":  "Night Walk",
				"artist": "Unit Artist",
				"album":  "First Album",
			},
		},
		"streams": []any{
			map[string]any{"index": float64(0), "codec_type": "audio", "codec_name": "mp3", "channels": float64(2)},
			map[string]any{
				"index":       float64(1),
				"codec_type":  "video",
				"codec_name":  "mjpeg",
				"width":       float64(300),
				"height":      float64(300),
				"disposition": map[string]any{"attached_pic": float64(1)},
			},
		},
	}
	if vid, aud := codecs(withCover); vid != "" || aud != "mp3" {
		t.Fatalf("codecs(withCover) misclassified attached_pic as video: video=%q audio=%q", vid, aud)
	}
	parsedCover, ok := parseMediaProbeInfo(withCover)
	if !ok || parsedCover.videoCodec != "" || parsedCover.width != 0 || parsedCover.height != 0 ||
		parsedCover.audioCodec != "mp3" || parsedCover.durationMs != 183500 || len(parsedCover.audioTracks) != 1 {
		t.Fatalf("parseMediaProbeInfo(withCover) unexpected result: ok=%v %+v", ok, parsedCover)
	}
	amCover := extractAudioMeta(withCover)
	if amCover.s("title") != "Night Walk" || amCover.s("artist") != "Unit Artist" ||
		amCover.s("album") != "First Album" || !amCover.b("hasCover") {
		t.Fatalf("extractAudioMeta(withCover) unexpected: %v", amCover)
	}
	if idx, cw, ch, found := findAudioCoverStream(withCover); !found || idx != 1 || cw != 300 || ch != 300 {
		t.Fatalf("findAudioCoverStream(withCover) unexpected: idx=%d w=%d h=%d found=%v", idx, cw, ch, found)
	}
	if bkt := derivativeModeBucket("cover"); bkt != "thumbnail" {
		t.Fatalf("derivativeModeBucket(cover) expected thumbnail, got %q", bkt)
	}

	// End-to-end background probe -> media_metadata -> GET /files/{id} omits videoCodec/width/height.
	uploadFile := func(name string, payload []byte) M {
		body, ct := multipartBody(t, "", name, payload)
		rec := callDrive("POST", "/api/v1/files", cookieA, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	synMP3 := uploadFile("cover-track.mp3", []byte("synthetic-mp3-with-attached-pic"))
	mediaProbeRunner = func(ctx context.Context, src string) M { return withCover }
	if !runOneMediaProbeJob(d) {
		t.Fatal("expected runOneMediaProbeJob to execute synthetic mp3 probe")
	}
	detMP3 := decodeJSON(t, callDrive("GET", "/api/v1/files/"+synMP3.s("id"), cookieA, nil, nil))
	miMap, ok := detMP3["mediaInfo"].(map[string]any)
	if !ok {
		t.Fatalf("cover-track.mp3 detail missing mediaInfo: %v", detMP3)
	}
	miMP3 := M(miMap)
	if miMP3.s("audioCodec") != "mp3" || miMP3.n("durationMs") != 183500 ||
		miMP3.has("videoCodec") || miMP3.has("width") || miMP3.has("height") {
		t.Fatalf("cover-track.mp3 mediaInfo must not classify attached_pic as video: %v", miMP3)
	}

	// 2. Ogg/Vorbis stream-tag fallback (TITLE/ALBUM_ARTIST/ALBUM) + oversized cover guard (>8000x8000).
	oggBomb := M{
		"format": M{"format_name": "ogg", "duration": "42.0"},
		"streams": []any{
			map[string]any{
				"index": float64(0), "codec_type": "audio", "codec_name": "vorbis", "channels": float64(2),
				"tags": map[string]any{"TITLE": "Stream Title", "ALBUM_ARTIST": "Album Artist", "ALBUM": "Stream Album"},
			},
			map[string]any{
				"index": float64(1), "codec_type": "video", "codec_name": "png",
				"width": float64(9000), "height": float64(9000),
				"disposition": map[string]any{"attached_pic": float64(1)},
			},
		},
	}
	if vid, aud := codecs(oggBomb); vid != "" || aud != "vorbis" {
		t.Fatalf("codecs(oggBomb) unexpected: video=%q audio=%q", vid, aud)
	}
	amBomb := extractAudioMeta(oggBomb)
	if amBomb.s("title") != "Stream Title" || amBomb.s("artist") != "Album Artist" ||
		amBomb.s("album") != "Stream Album" || amBomb.b("hasCover") {
		t.Fatalf("extractAudioMeta(oggBomb) expected tags with hasCover=false (oversized guard), got %v", amBomb)
	}

	// 3. No-cover audio fallback.
	noCover := M{
		"format": M{
			"format_name": "flac",
			"duration":    "95.0",
			"tags":        M{"title": "Solo Track"},
		},
		"streams": []any{
			map[string]any{"index": float64(0), "codec_type": "audio", "codec_name": "flac", "channels": float64(2)},
		},
	}
	if vid, aud := codecs(noCover); vid != "" || aud != "flac" {
		t.Fatalf("codecs(noCover) unexpected: video=%q audio=%q", vid, aud)
	}
	parsedNoCover, ok := parseMediaProbeInfo(noCover)
	if !ok || parsedNoCover.videoCodec != "" || parsedNoCover.width != 0 || parsedNoCover.height != 0 || parsedNoCover.audioCodec != "flac" {
		t.Fatalf("parseMediaProbeInfo(noCover) unexpected: ok=%v %+v", ok, parsedNoCover)
	}
	amNoCover := extractAudioMeta(noCover)
	if amNoCover.s("title") != "Solo Track" || amNoCover.has("artist") || amNoCover.has("album") || amNoCover.b("hasCover") {
		t.Fatalf("extractAudioMeta(noCover) unexpected: %v", amNoCover)
	}
	if _, _, _, found := findAudioCoverStream(noCover); found {
		t.Fatal("findAudioCoverStream(noCover) expected found=false")
	}

	// 4. Real ffprobe/ffmpeg cover extraction & no-cover 404 via existing isolated fixture (no committed media samples).
	if _, e1 := exec.LookPath("ffmpeg"); e1 != nil {
		t.Log("ffmpeg not installed; skipping real JPEG cover extraction sub-check")
		return
	}
	if _, e2 := exec.LookPath("ffprobe"); e2 != nil {
		t.Log("ffprobe not installed; skipping real JPEG cover extraction sub-check")
		return
	}
	tmpDir := t.TempDir()
	coverSrc := filepath.Join(tmpDir, "cover.jpg")
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 216, G: 101, B: 152, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode synthetic cover jpg: %v", err)
	}
	if err := os.WriteFile(coverSrc, jpgBuf.Bytes(), 0600); err != nil {
		t.Fatalf("write synthetic cover jpg: %v", err)
	}
	m4aWithCover := filepath.Join(tmpDir, "with-cover.m4a")
	m4aNoCover := filepath.Join(tmpDir, "no-cover.m4a")
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	if out, err := command(ctx, "ffmpeg", "-v", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-i", coverSrc,
		"-map", "0:a:0", "-map", "1:v:0",
		"-c:a", "aac", "-ac", "1", "-c:v", "copy", "-disposition:v:0", "attached_pic",
		"-metadata", "title=Night Walk", "-metadata", "artist=Unit Artist", "-metadata", "album=First Album",
		"-threads", "1", m4aWithCover).CombinedOutput(); err != nil {
		t.Fatalf("synthesize m4a with cover failed: %v (%s)", err, string(out))
	}
	if out, err := command(ctx, "ffmpeg", "-v", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-c:a", "aac", "-ac", "1",
		"-metadata", "title=Plain Audio",
		"-threads", "1", m4aNoCover).CombinedOutput(); err != nil {
		t.Fatalf("synthesize m4a without cover failed: %v (%s)", err, string(out))
	}
	rawWithCover, err := os.ReadFile(m4aWithCover)
	if err != nil || len(rawWithCover) == 0 {
		t.Fatalf("read with-cover.m4a: %v len=%d", err, len(rawWithCover))
	}
	rawNoCover, err := os.ReadFile(m4aNoCover)
	if err != nil || len(rawNoCover) == 0 {
		t.Fatalf("read no-cover.m4a: %v len=%d", err, len(rawNoCover))
	}

	upCover := uploadFile("with-cover.m4a", rawWithCover)

	// Run real background probe on with-cover.m4a BEFORE uploading no-cover.m4a so job selection is deterministic.
	mediaProbeRunner = probeMediaBackground
	if !runOneMediaProbeJob(d) {
		t.Fatal("expected runOneMediaProbeJob to run real ffprobe on with-cover.m4a")
	}
	upPlain := uploadFile("no-cover.m4a", rawNoCover)
	detReal := decodeJSON(t, callDrive("GET", "/api/v1/files/"+upCover.s("id"), cookieA, nil, nil))
	miRealMap, ok := detReal["mediaInfo"].(map[string]any)
	if !ok {
		t.Fatalf("with-cover.m4a detail missing mediaInfo: %v", detReal)
	}
	miReal := M(miRealMap)
	if miReal.s("audioCodec") != "aac" || miReal.has("videoCodec") || miReal.has("width") || miReal.has("height") {
		t.Fatalf("real with-cover.m4a mediaInfo misclassified attached_pic: %v", miReal)
	}

	// GET /files/{id}/media returns audioMeta tags + hasCover=true.
	medRec := callDrive("GET", "/api/v1/files/"+upCover.s("id")+"/media", cookieA, nil, nil)
	if medRec.Code != 200 {
		t.Fatalf("GET /media with-cover.m4a: %d %s", medRec.Code, medRec.Body.String())
	}
	medJSON := decodeJSON(t, medRec)
	amRealMap, ok := medJSON["audioMeta"].(map[string]any)
	if !ok {
		t.Fatalf("GET /media with-cover.m4a missing audioMeta: %v", medJSON)
	}
	amReal := M(amRealMap)
	if amReal.s("title") != "Night Walk" || amReal.s("artist") != "Unit Artist" ||
		amReal.s("album") != "First Album" || !amReal.b("hasCover") {
		t.Fatalf("GET /media with-cover.m4a unexpected audioMeta: %v", amReal)
	}

	// GET /files/{id}/thumbnail extracts a real JPEG cover (NOT audio/mp4 transcode).
	thumbRec := callDrive("GET", "/api/v1/files/"+upCover.s("id")+"/thumbnail", cookieA, nil, nil)
	if thumbRec.Code != 200 {
		t.Fatalf("GET /thumbnail with-cover.m4a expected 200, got %d %s", thumbRec.Code, thumbRec.Body.String())
	}
	if ct := thumbRec.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("GET /thumbnail with-cover.m4a expected Content-Type image/jpeg (not audio transcode), got %q", ct)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(thumbRec.Body.Bytes()))
	if err != nil {
		t.Fatalf("GET /thumbnail with-cover.m4a returned invalid JPEG: %v", err)
	}
	if b := decoded.Bounds(); b.Dx() != 32 || b.Dy() != 32 {
		t.Fatalf("GET /thumbnail with-cover.m4a unexpected JPEG dims: %dx%d", b.Dx(), b.Dy())
	}

	// No-cover .m4a: /media returns hasCover=false and /thumbnail returns 404 no_cover (NOT audio/mp4 transcode).
	medPlainRec := callDrive("GET", "/api/v1/files/"+upPlain.s("id")+"/media", cookieA, nil, nil)
	if medPlainRec.Code != 200 {
		t.Fatalf("GET /media no-cover.m4a: %d %s", medPlainRec.Code, medPlainRec.Body.String())
	}
	amPlainMap, ok := decodeJSON(t, medPlainRec)["audioMeta"].(map[string]any)
	if !ok {
		t.Fatalf("GET /media no-cover.m4a missing audioMeta")
	}
	amPlain := M(amPlainMap)
	if amPlain.s("title") != "Plain Audio" || amPlain.b("hasCover") {
		t.Fatalf("GET /media no-cover.m4a unexpected audioMeta: %v", amPlain)
	}
	thumbPlainRec := callDrive("GET", "/api/v1/files/"+upPlain.s("id")+"/thumbnail", cookieA, nil, nil)
	if thumbPlainRec.Code != 404 {
		t.Fatalf("GET /thumbnail no-cover.m4a expected 404 no_cover (not audio transcode), got %d ct=%q body=%s",
			thumbPlainRec.Code, thumbPlainRec.Header().Get("Content-Type"), thumbPlainRec.Body.String())
	}
	if code := decodeJSON(t, thumbPlainRec).s("code"); code != "no_cover" {
		t.Fatalf("GET /thumbnail no-cover.m4a expected code=no_cover, got %q", code)
	}
	if entries, err := os.ReadDir(derivatives()); err == nil {
		for _, ent := range entries {
			if strings.HasSuffix(ent.Name(), ".m4a") {
				t.Fatalf("audio /thumbnail must never produce .m4a audio transcode derivative: found %s", ent.Name())
			}
		}
	}
}

func TestVideoPosterThumbnailAtTenPercentAndFallback(t *testing.T) {
	// 1. Deterministic seek offset calculation: any positive known duration seeks to 10% (no 1s threshold).
	if got := videoPosterSeekSeconds(0); got != 0 {
		t.Fatalf("videoPosterSeekSeconds(0) = %v, want 0", got)
	}
	if got := videoPosterSeekSeconds(-500); got != 0 {
		t.Fatalf("videoPosterSeekSeconds(-500) = %v, want 0", got)
	}
	if got := videoPosterSeekSeconds(250); got != 0.025 {
		t.Fatalf("videoPosterSeekSeconds(250) = %v, want 0.025", got)
	}
	if got := videoPosterSeekSeconds(800); got != 0.08 {
		t.Fatalf("videoPosterSeekSeconds(800) = %v, want 0.08", got)
	}
	if got := videoPosterSeekSeconds(10000); got != 1.0 {
		t.Fatalf("videoPosterSeekSeconds(10000) = %v, want 1.0", got)
	}
	if got := videoPosterSeekSeconds(125000); got != 12.5 {
		t.Fatalf("videoPosterSeekSeconds(125000) = %v, want 12.5", got)
	}

	if _, e1 := exec.LookPath("ffmpeg"); e1 != nil {
		t.Skip("ffmpeg missing")
	}
	if _, e2 := exec.LookPath("ffprobe"); e2 != nil {
		t.Skip("ffprobe missing")
	}

	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "mp-poster", "user", 64<<20)

	prevRunner := mediaProbeRunner
	t.Cleanup(func() { mediaProbeRunner = prevRunner })

	// Synthesize:
	// (a) 10s 64x48 H.264 MP4 (0..0.5s RED, 0.5..10.0s BLUE so 10%=1.0s is BLUE) + 128x128 GREEN attached_pic;
	// (b) 0.8s (<1s) 64x48 H.264 MP4 (0..0.04s RED, 0.04..0.80s BLUE, all-intra so 10%=0.08s is BLUE) + 128x128 GREEN attached_pic.
	tmpDir := t.TempDir()
	greenCoverPath := filepath.Join(tmpDir, "green-cover.jpg")
	greenImg := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			greenImg.SetRGBA(x, y, color.RGBA{R: 32, G: 208, B: 32, A: 255})
		}
	}
	var gBuf bytes.Buffer
	if err := jpeg.Encode(&gBuf, greenImg, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode green cover: %v", err)
	}
	if err := os.WriteFile(greenCoverPath, gBuf.Bytes(), 0600); err != nil {
		t.Fatalf("write green cover: %v", err)
	}
	videoPath := filepath.Join(tmpDir, "tenpct.mp4")
	shortVideoPath := filepath.Join(tmpDir, "short.mp4")
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	if out, err := command(ctx, "ffmpeg", "-v", "error",
		"-f", "lavfi", "-i", "color=c=0xE02020:size=64x48:duration=0.5:rate=4",
		"-f", "lavfi", "-i", "color=c=0x2040E0:size=64x48:duration=9.5:rate=4",
		"-i", greenCoverPath,
		"-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0[v]",
		"-map", "[v]", "-map", "2:v:0",
		"-c:v:0", "libx264", "-preset", "ultrafast", "-g", "4", "-pix_fmt", "yuv420p",
		"-c:v:1", "copy", "-disposition:v:1", "attached_pic",
		"-threads", "1", "-movflags", "+faststart", videoPath).CombinedOutput(); err != nil {
		t.Fatalf("synthesize tenpct.mp4 failed: %v (%s)", err, string(out))
	}
	if out, err := command(ctx, "ffmpeg", "-v", "error",
		"-f", "lavfi", "-i", "color=c=0xE02020:size=64x48:duration=0.04:rate=25",
		"-f", "lavfi", "-i", "color=c=0x2040E0:size=64x48:duration=0.76:rate=25",
		"-i", greenCoverPath,
		"-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0[v]",
		"-map", "[v]", "-map", "2:v:0",
		"-c:v:0", "libx264", "-preset", "ultrafast", "-g", "1", "-pix_fmt", "yuv420p",
		"-c:v:1", "copy", "-disposition:v:1", "attached_pic",
		"-threads", "1", "-movflags", "+faststart", shortVideoPath).CombinedOutput(); err != nil {
		t.Fatalf("synthesize short.mp4 failed: %v (%s)", err, string(out))
	}
	rawVideo, err := os.ReadFile(videoPath)
	if err != nil || len(rawVideo) == 0 {
		t.Fatalf("read tenpct.mp4: %v len=%d", err, len(rawVideo))
	}
	rawShort, err := os.ReadFile(shortVideoPath)
	if err != nil || len(rawShort) == 0 {
		t.Fatalf("read short.mp4: %v len=%d", err, len(rawShort))
	}

	uploadVid := func(name string, payload []byte) M {
		body, ct := multipartBody(t, "", name, payload)
		rec := callDrive("POST", "/api/v1/files", cookieA, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	centerRGB := func(raw []byte) (r, g, b uint8, w, h int) {
		decoded, derr := jpeg.Decode(bytes.NewReader(raw))
		if derr != nil {
			t.Fatalf("decode JPEG thumbnail failed: %v", derr)
		}
		bnd := decoded.Bounds()
		c := color.RGBAModel.Convert(decoded.At(bnd.Min.X+bnd.Dx()/2, bnd.Min.Y+bnd.Dy()/2)).(color.RGBA)
		return c.R, c.G, c.B, bnd.Dx(), bnd.Dy()
	}

	// 2. Same file & same version: BEFORE media_metadata probe -> missing duration MUST NOT run ffprobe and falls
	// back to frame 0 (RED 320x240, ignoring GREEN cover). AFTER probe populates duration_ms -> next request on the
	// EXACT SAME file/version (no rename, no cache clear) produces the 10% frame (BLUE 320x240) with a new ETag
	// while leaving the old cached fallback file intact for existing LRU eviction.
	upNode := uploadVid("tenpct.mp4", rawVideo)
	if d.one("select version_id from media_metadata where file_id=$1", upNode.s("id")) != nil {
		t.Fatal("tenpct.mp4 must have no media_metadata row before probe runs")
	}
	preThumbRec := callDrive("GET", "/api/v1/files/"+upNode.s("id")+"/thumbnail", cookieA, nil, nil)
	if preThumbRec.Code != 200 {
		t.Fatalf("GET /thumbnail unprobed tenpct.mp4 expected 200, got %d %s", preThumbRec.Code, preThumbRec.Body.String())
	}
	if hct := preThumbRec.Header().Get("Content-Type"); hct != "image/jpeg" {
		t.Fatalf("GET /thumbnail unprobed tenpct.mp4 expected image/jpeg, got %q", hct)
	}
	ur, ug, ub, uw, uh := centerRGB(preThumbRec.Body.Bytes())
	if uw != 320 || uh != 240 {
		t.Fatalf("unprobed missing-duration fallback expected 320x240 (not square attached_pic), got %dx%d rgb=(%d,%d,%d)", uw, uh, ur, ug, ub)
	}
	if !(int(ur) > int(ub)+60 && int(ur) > int(ug)+60) {
		t.Fatalf("unprobed missing-duration fallback must NOT probe duration (got non-RED frame): rgb=(%d,%d,%d)", ur, ug, ub)
	}
	etagBefore := preThumbRec.Header().Get("ETag")
	oldPosterPath := filepath.Join(derivatives(), strings.Trim(etagBefore, `"`)+".jpg")
	if etagBefore == "" || !exists(oldPosterPath) {
		t.Fatalf("expected cached fallback poster at %s (etag=%q)", oldPosterPath, etagBefore)
	}

	mediaProbeRunner = probeMediaBackground
	if !runOneMediaProbeJob(d) {
		t.Fatal("expected runOneMediaProbeJob to probe tenpct.mp4")
	}
	thumbRec := callDrive("GET", "/api/v1/files/"+upNode.s("id")+"/thumbnail", cookieA, nil, nil)
	if thumbRec.Code != 200 {
		t.Fatalf("GET /thumbnail probed tenpct.mp4 expected 200, got %d %s", thumbRec.Code, thumbRec.Body.String())
	}
	if hct := thumbRec.Header().Get("Content-Type"); hct != "image/jpeg" {
		t.Fatalf("GET /thumbnail probed tenpct.mp4 expected image/jpeg, got %q", hct)
	}
	if etagAfter := thumbRec.Header().Get("ETag"); etagAfter == "" || etagAfter == etagBefore {
		t.Fatalf("probed 10%% poster expected distinct ETag from fallback: before=%q after=%q", etagBefore, etagAfter)
	}
	if !exists(oldPosterPath) {
		t.Fatalf("probed 10%% poster must not delete prior cached file %s", oldPosterPath)
	}
	r, g, b, w, h := centerRGB(thumbRec.Body.Bytes())
	if w != 320 || h != 240 {
		t.Fatalf("10%% video poster expected 320x240 (4:3 video, not square attached_pic), got %dx%d rgb=(%d,%d,%d)", w, h, r, g, b)
	}
	if !(int(b) > int(r)+60 && int(b) > int(g)+60) {
		t.Fatalf("10%% video poster after probe expected BLUE frame at 1.0s (not stale cached RED or cover GREEN), got rgb=(%d,%d,%d)", r, g, b)
	}

	// 3. Sub-1s video (~800ms) with known media_metadata.duration_ms -> still seeks to 10% (~0.08s BLUE, not RED or GREEN).
	upShort := uploadVid("short.mp4", rawShort)
	if !runOneMediaProbeJob(d) {
		t.Fatal("expected runOneMediaProbeJob to probe short.mp4")
	}
	shortMeta := d.one("select duration_ms from media_metadata where file_id=$1", upShort.s("id"))
	if shortMeta == nil || shortMeta.n("duration_ms") <= 0 || shortMeta.n("duration_ms") >= 1000 {
		t.Fatalf("short.mp4 expected known duration_ms in (0, 1000), got %v", shortMeta)
	}
	shortThumbRec := callDrive("GET", "/api/v1/files/"+upShort.s("id")+"/thumbnail", cookieA, nil, nil)
	if shortThumbRec.Code != 200 {
		t.Fatalf("GET /thumbnail short.mp4 expected 200, got %d %s", shortThumbRec.Code, shortThumbRec.Body.String())
	}
	if hct := shortThumbRec.Header().Get("Content-Type"); hct != "image/jpeg" {
		t.Fatalf("GET /thumbnail short.mp4 expected image/jpeg, got %q", hct)
	}
	sr, sg, sb, sw, sh := centerRGB(shortThumbRec.Body.Bytes())
	if sw != 320 || sh != 240 {
		t.Fatalf("sub-1s video poster expected 320x240 (not square attached_pic), got %dx%d rgb=(%d,%d,%d)", sw, sh, sr, sg, sb)
	}
	if !(int(sb) > int(sr)+60 && int(sb) > int(sg)+60) {
		t.Fatalf("sub-1s video poster expected BLUE frame at 10%% (~0.08s, not frame-0 RED or cover GREEN), got rgb=(%d,%d,%d)", sr, sg, sb)
	}

	// 4. Fallback when seek target is unseekable / past EOF still succeeds with real video frame (not GREEN cover).
	pastEOFPath := filepath.Join(tmpDir, "fallback-past-eof.jpg")
	convertVideoPoster(ctx, videoPath, pastEOFPath, 9999999)
	peBytes, err := os.ReadFile(pastEOFPath)
	if err != nil {
		t.Fatalf("read fallback-past-eof.jpg: %v", err)
	}
	pr, pg, pb, pw, ph := centerRGB(peBytes)
	if pw != 320 || ph != 240 || (int(pg) > int(pr)+40 && int(pg) > int(pb)+40) {
		t.Fatalf("past-EOF fallback expected 320x240 non-cover video frame, got %dx%d rgb=(%d,%d,%d)", pw, ph, pr, pg, pb)
	}
}
