// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	defaultOfficeMaxBytes      = int64(100 << 20)
	minOfficeMaxBytes          = int64(1 << 20)
	maxOfficeMaxBytes          = int64(256 << 20)
	officeMemoryLimitBytes     = int64(1073741824)
	officeTimeoutSeconds       = 60
	defaultThumbnailCacheBytes = int64(30000000000)  // MED-09: 30 GB (decimal)
	defaultOfficeCacheBytes    = int64(30000000000)  // MED-09: 30 GB (decimal)
	defaultHLSCacheBytes       = int64(100000000000) // MED-09: 100 GB (decimal; HLS + media playback derivatives)
	defaultTmpCacheBytes       = int64(50000000000)  // MED-09: 50 GB (decimal; tmp/ processing workspace)
)

type mediaCacheLimits struct {
	total     int64
	thumbnail int64
	office    int64
	hls       int64
	tmp       int64
}

func parseNonNegativeSettingInt(raw any) (int64, bool) {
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
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v < 0 || v > float64(maxSafeSettingInt) {
			return 0, false
		}
		n = int64(v)
	case json.Number:
		parsed, err := v.Int64()
		if err != nil {
			return 0, false
		}
		n = parsed
	default:
		return 0, false
	}
	if n < 0 || n > maxSafeSettingInt {
		return 0, false
	}
	return n, true
}

func effectiveMediaCacheLimits(cfg M) mediaCacheLimits {
	lim := mediaCacheLimits{
		total:     0,
		thumbnail: defaultThumbnailCacheBytes,
		office:    defaultOfficeCacheBytes,
		hls:       defaultHLSCacheBytes,
		tmp:       defaultTmpCacheBytes,
	}
	if cfg == nil {
		return lim
	}
	if n := cfg.n("cacheBytes"); n > 0 {
		lim.total = n
	}
	if cfg.has("thumbnailCacheBytes") {
		if n, ok := parseNonNegativeSettingInt(cfg["thumbnailCacheBytes"]); ok {
			lim.thumbnail = n
		}
	}
	if cfg.has("officeCacheBytes") {
		if n, ok := parseNonNegativeSettingInt(cfg["officeCacheBytes"]); ok {
			lim.office = n
		}
	}
	if cfg.has("hlsCacheBytes") {
		if n, ok := parseNonNegativeSettingInt(cfg["hlsCacheBytes"]); ok {
			lim.hls = n
		}
	}
	if cfg.has("tmpCacheBytes") {
		if n, ok := parseNonNegativeSettingInt(cfg["tmpCacheBytes"]); ok {
			lim.tmp = n
		}
	}
	return lim
}

func (l mediaCacheLimits) bucketLimit(bucket string) int64 {
	switch bucket {
	case "thumbnail":
		return l.thumbnail
	case "office":
		return l.office
	case "hls":
		return l.hls
	case "tmp":
		return l.tmp
	default:
		return l.total
	}
}

// MED-09: trigger LRU eviction when occupancy strictly exceeds 90% of the limit,
// stopping as soon as occupancy returns to <= 90% (minimal necessary reclamation,
// without introducing an unapproved lower stop-watermark).
func cacheEvictTrigger(limit int64) int64 {
	if limit <= 0 {
		return 0
	}
	return (limit/10)*9 + ((limit%10)*9)/10
}

func logicalCacheBucket(cat string) string {
	switch cat {
	case "thumbnail":
		return "thumbnail"
	case "office":
		return "office"
	case "media", "hls":
		return "hls"
	default:
		return ""
	}
}

func derivativeModeBucket(mode string) string {
	switch mode {
	case "poster", "cover":
		return "thumbnail"
	case "office":
		return "office"
	default:
		return "hls"
	}
}

func measureActiveTempBytes(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "tmp-") || strings.HasPrefix(name, ".src-") {
			total += measureSubtreeBytes(filepath.Join(dir, name))
		}
	}
	return total
}

func failTempLimit(limit int64) {
	failExtra(413, "conversion", "临时处理目录占用超出 tmp/ 缓存上限，当前转换已中止并释放临时文件", M{
		"reason":     "tmp_limit_exceeded",
		"limitBytes": limit,
	})
}

func failCacheLimit(limit int64, msg string) {
	if msg == "" {
		msg = "预览输出超出预览缓存上限"
	}
	failExtra(413, "conversion", msg, M{
		"reason":     "cache_limit_exceeded",
		"limitBytes": limit,
	})
}

func transcodeErrorReason(errMsg string) string {
	switch {
	case strings.Contains(errMsg, "tmp/"):
		return "tmp_limit_exceeded"
	case strings.Contains(errMsg, "预览缓存上限"):
		return "cache_limit_exceeded"
	default:
		return ""
	}
}

func effectiveOutputLimit(lim mediaCacheLimits, bucket string) int64 {
	bl := lim.bucketLimit(bucket)
	if lim.total < bl {
		return lim.total
	}
	return bl
}

func isStagedTempFile(derivDir, p string) bool {
	if derivDir == "" || p == "" {
		return false
	}
	return filepath.Dir(p) == derivDir && strings.HasPrefix(filepath.Base(p), ".src-")
}

func checkTmpBudgetBeforeWork(dir string, tmpLimit int64) {
	if tmpLimit <= 0 || measureActiveTempBytes(dir) >= tmpLimit {
		failTempLimit(tmpLimit)
	}
}

func copyWithinTempBudget(dst io.Writer, src io.Reader, dir string, limTmp, maxCopy int64) (written int64, budgetExceeded bool, err error) {
	if maxCopy < 0 {
		return 0, true, nil
	}
	checkStep := int64(4 << 20)
	if limTmp > 0 && limTmp/8 < checkStep {
		checkStep = max(int64(32<<10), limTmp/8)
	}
	var sinceCheck int64
	buf := make([]byte, 32<<10)
	for {
		rem := (maxCopy + 1) - written
		if rem <= 0 {
			break
		}
		readBuf := buf
		if rem < int64(len(readBuf)) {
			readBuf = readBuf[:rem]
		}
		nr, rerr := src.Read(readBuf)
		if nr > 0 {
			nw, werr := dst.Write(readBuf[:nr])
			written += int64(nw)
			sinceCheck += int64(nw)
			if werr != nil {
				return written, false, werr
			}
			if nw != nr {
				return written, false, io.ErrShortWrite
			}
			if written > maxCopy {
				return written, false, nil
			}
			if dir != "" && limTmp > 0 && sinceCheck >= checkStep {
				sinceCheck = 0
				if measureActiveTempBytes(dir) > limTmp {
					return written, true, nil
				}
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return written, false, rerr
		}
	}
	if dir != "" && limTmp > 0 && measureActiveTempBytes(dir) > limTmp {
		return written, true, nil
	}
	return written, false, nil
}

const (
	budgetOK         int32 = 0
	budgetTmpLimit   int32 = 1
	budgetCacheLimit int32 = 2
)

var tempBudgetPollInterval = 250 * time.Millisecond

type tempBudgetMonitor struct {
	ctx           context.Context
	cancel        context.CancelFunc
	derivDir      string
	taskWorkDir   string
	stagedSrcPath string
	outputPaths   []string
	tmpLimit      int64
	outputLimit   int64
	exceeded      atomic.Int32
	stopCh        chan struct{}
	doneCh        chan struct{}
	stopOnce      sync.Once
}

func startTempBudgetMonitor(parent context.Context, derivDir, taskWorkDir, stagedSrcPath string, outputPaths []string, tmpLimit, outputLimit int64) *tempBudgetMonitor {
	ctx, cancel := context.WithCancel(parent)
	m := &tempBudgetMonitor{
		ctx:           ctx,
		cancel:        cancel,
		derivDir:      derivDir,
		taskWorkDir:   taskWorkDir,
		stagedSrcPath: stagedSrcPath,
		outputPaths:   outputPaths,
		tmpLimit:      tmpLimit,
		outputLimit:   outputLimit,
		stopCh:        make(chan struct{}),
		doneCh:        make(chan struct{}),
	}
	if m.checkOnce() {
		close(m.doneCh)
		return m
	}
	interval := tempBudgetPollInterval
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	go func() {
		defer close(m.doneCh)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-m.stopCh:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if m.checkOnce() {
					return
				}
			}
		}
	}()
	return m
}

func (m *tempBudgetMonitor) checkOnce() bool {
	if m.tmpLimit <= 0 {
		if m.exceeded.CompareAndSwap(budgetOK, budgetTmpLimit) {
			m.cancel()
		}
		return true
	}
	var taskTmp int64
	if m.taskWorkDir != "" {
		taskTmp += measureSubtreeBytes(m.taskWorkDir)
	}
	if m.stagedSrcPath != "" {
		taskTmp += measureSubtreeBytes(m.stagedSrcPath)
	}
	if taskTmp > m.tmpLimit || (m.derivDir != "" && measureActiveTempBytes(m.derivDir) > m.tmpLimit) {
		if m.exceeded.CompareAndSwap(budgetOK, budgetTmpLimit) {
			m.cancel()
		}
		return true
	}
	if m.outputLimit >= 0 && len(m.outputPaths) > 0 {
		var outBytes int64
		for _, p := range m.outputPaths {
			if p != "" {
				outBytes += measureSubtreeBytes(p)
			}
		}
		if outBytes > m.outputLimit {
			if m.exceeded.CompareAndSwap(budgetOK, budgetCacheLimit) {
				m.cancel()
			}
			return true
		}
	}
	return false
}

func (m *tempBudgetMonitor) stop() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
		<-m.doneCh
		m.cancel()
	})
}

func (m *tempBudgetMonitor) failIfExceeded(cacheMsg string) {
	switch m.exceeded.Load() {
	case budgetTmpLimit:
		failTempLimit(m.tmpLimit)
	case budgetCacheLimit:
		failCacheLimit(m.outputLimit, cacheMsg)
	}
}

func runMonitored(mon *tempBudgetMonitor, cacheMsg string, fn func()) {
	var caught any
	func() {
		defer func() {
			if v := recover(); v != nil {
				caught = v
			}
		}()
		fn()
	}()
	mon.stop()
	mon.failIfExceeded(cacheMsg)
	if caught != nil {
		panic(caught)
	}
}

func applyDefaultMediaCacheSettings(raw map[string]any, cfg M) {
	if raw == nil {
		return
	}
	lim := effectiveMediaCacheLimits(cfg)
	if _, ok := raw["thumbnailCacheBytes"]; !ok {
		raw["thumbnailCacheBytes"] = lim.thumbnail
	}
	if _, ok := raw["officeCacheBytes"]; !ok {
		raw["officeCacheBytes"] = lim.office
	}
	if _, ok := raw["hlsCacheBytes"]; !ok {
		raw["hlsCacheBytes"] = lim.hls
	}
	if _, ok := raw["tmpCacheBytes"]; !ok {
		raw["tmpCacheBytes"] = lim.tmp
	}
}

var officeExt = regexp.MustCompile(`^\.(docx?|pptx?|xlsx?|odt|ods|odp|rtf)$`)
var videoExt = regexp.MustCompile(`^\.(mp4|mov|mkv|m4v|webm|avi|ts)$`)
var audioExt = regexp.MustCompile(`^\.(aac|m4a|flac|mp3|wav|ogg)$`)
var (
	converter        = make(chan struct{}, 1)
	mediaFGWaitMu    sync.Mutex
	mediaFGWaiting   int64
	mediaFGStreaming atomic.Int64
)

func foregroundPlaybackBusy() bool {
	if mediaFGStreaming.Load() > 0 {
		return true
	}
	mediaFGWaitMu.Lock()
	busy := mediaFGWaiting > 0
	mediaFGWaitMu.Unlock()
	return busy
}

func acquireForegroundPlaybackStream() func() {
	mediaFGStreaming.Add(1)
	var once sync.Once
	return func() {
		once.Do(func() {
			mediaFGStreaming.Add(-1)
		})
	}
}

func acquireForegroundConverter(ctx context.Context) (func(), bool) {
	mediaFGWaitMu.Lock()
	mediaFGWaiting++
	mediaFGWaitMu.Unlock()
	defer func() {
		mediaFGWaitMu.Lock()
		mediaFGWaiting--
		mediaFGWaitMu.Unlock()
	}()
	select {
	case converter <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() { <-converter })
		}, true
	case <-ctx.Done():
		return nil, false
	}
}

func tryAcquireBackgroundConverter() (func(), bool) {
	if mediaFGStreaming.Load() > 0 {
		return nil, false
	}
	mediaFGWaitMu.Lock()
	if mediaFGWaiting > 0 {
		mediaFGWaitMu.Unlock()
		return nil, false
	}
	select {
	case converter <- struct{}{}:
		mediaFGWaitMu.Unlock()
		var once sync.Once
		return func() {
			once.Do(func() { <-converter })
		}, true
	default:
		mediaFGWaitMu.Unlock()
		return nil, false
	}
}

type officeEnvProbe struct {
	goos          string
	euid          int
	sofficeExists bool
	bwrapPath     bool
	prlimitPath   bool
	usernsState   string // "disabled" | "restricted_by_apparmor" | "unverified"
}

var (
	probeOfficeEnv   = osProbeOfficeEnv
	runOfficeCommand = defaultRunOfficeCommand
)

func officeMaxBytes(cfg M) int64 {
	if cfg != nil && cfg.has("officeMaxBytes") {
		n := cfg.n("officeMaxBytes")
		if n >= minOfficeMaxBytes && n <= maxOfficeMaxBytes {
			return n
		}
	}
	return defaultOfficeMaxBytes
}

func readSysctlTrim(p string) (string, bool) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func osProbeOfficeEnv() officeEnvProbe {
	st, serr := os.Stat("/usr/bin/soffice")
	sofficeOK := serr == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0
	_, berr := exec.LookPath("bwrap")
	_, perr := exec.LookPath("prlimit")
	userns := "unverified"
	if v, ok := readSysctlTrim("/proc/sys/user/max_user_namespaces"); ok && v == "0" {
		userns = "disabled"
	} else if v, ok := readSysctlTrim("/proc/sys/kernel/unprivileged_userns_clone"); ok && v == "0" {
		userns = "disabled"
	} else if v, ok := readSysctlTrim("/proc/sys/kernel/apparmor_restrict_unprivileged_userns"); ok && v == "1" {
		userns = "restricted_by_apparmor"
	}
	return officeEnvProbe{
		goos:          runtime.GOOS,
		euid:          os.Geteuid(),
		sofficeExists: sofficeOK,
		bwrapPath:     berr == nil,
		prlimitPath:   perr == nil,
		usernsState:   userns,
	}
}

func officeRuntimeStatus(enabled bool, maxBytes int64) M {
	if maxBytes < minOfficeMaxBytes || maxBytes > maxOfficeMaxBytes {
		maxBytes = defaultOfficeMaxBytes
	}
	p := probeOfficeEnv()
	missing := []string{}
	if !p.sofficeExists {
		missing = append(missing, "/usr/bin/soffice")
	}
	if !p.bwrapPath {
		missing = append(missing, "bwrap")
	}
	if !p.prlimitPath {
		missing = append(missing, "prlimit")
	}
	userns := p.usernsState
	if userns == "" {
		userns = "unverified"
	}
	runtimeState := "unverified"
	reason := "not_verified"
	switch {
	case p.goos != "linux":
		runtimeState = "unavailable"
		reason = "unsupported_os"
	case p.euid == 0:
		runtimeState = "unavailable"
		reason = "running_as_root"
	case len(missing) > 0:
		runtimeState = "unavailable"
		reason = "missing_tools"
	case userns == "disabled":
		runtimeState = "unavailable"
		reason = "isolation_unavailable"
	}
	return M{
		"settingEnabled":   enabled,
		"runtimeStatus":    runtimeState,
		"verified":         false,
		"binariesPresent":  len(missing) == 0,
		"nonRoot":          p.euid != 0,
		"supportedOs":      p.goos == "linux",
		"missingTools":     missing,
		"reason":           reason,
		"usernsCheck":      userns,
		"isolation":        "bwrap+prlimit",
		"maxBytes":         maxBytes,
		"timeoutSeconds":   officeTimeoutSeconds,
		"memoryLimitBytes": officeMemoryLimitBytes,
		"concurrency":      1,
		"unapprovedScope":  "libreoffice_sec10_adr0006",
	}
}

func officePublicAvailability(cfg M) M {
	maxB := officeMaxBytes(cfg)
	if cfg == nil || !cfg.b("office") {
		return M{"enabled": false, "state": "disabled", "maxBytes": maxB}
	}
	st := officeRuntimeStatus(true, maxB)
	state := "unverified"
	if st.s("runtimeStatus") == "unavailable" {
		state = "unavailable"
	}
	return M{"enabled": true, "state": state, "maxBytes": maxB}
}

func checkOfficeIsolationReady() {
	p := probeOfficeEnv()
	if p.goos != "linux" {
		fail(503, "office_isolation", "当前站点暂不支持 Office 文档在线预览")
	}
	if p.euid == 0 {
		fail(503, "office_isolation", "当前站点暂不支持 Office 文档在线预览")
	}
	if !p.sofficeExists || !p.bwrapPath || !p.prlimitPath {
		fail(503, "office_unavailable", "当前站点暂不支持 Office 文档在线预览")
	}
	if p.usernsState == "disabled" {
		fail(503, "office_isolation", "当前站点暂不支持 Office 文档在线预览")
	}
}

func defaultRunOfficeCommand(ctx context.Context, args []string) error {
	tmpDir := ""
	for i := 0; i+2 < len(args); i++ {
		if args[i] == "--bind" && args[i+2] == "/out" {
			tmpDir = filepath.Dir(args[i+1])
			break
		}
	}
	return commandWithTmpDir(ctx, tmpDir, "prlimit", args...).Run()
}

func command(ctx context.Context, bin string, args ...string) *exec.Cmd {
	return commandWithTmpDir(ctx, "", bin, args...)
}

func commandWithTmpDir(ctx context.Context, tmpDir, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	env := []string{"LC_ALL=C", "HOME=/nonexistent", "PATH=/usr/bin:/bin", "OPENBLAS_NUM_THREADS=1"}
	if tmpDir != "" {
		env = append(env, "TMPDIR="+tmpDir)
	}
	cmd.Env = env
	return cmd
}
func runFFprobe(ctx context.Context, src string, background bool) M {
	args := []string{"-v", "error", "-protocol_whitelist", "file,pipe", "-format_whitelist", "mov,matroska,webm,mp3,flac,wav,aac,ogg,avi,mpegts", "-show_entries", "stream=index,codec_type,codec_name,width,height,channels:stream_disposition=attached_pic:stream_tags=language,title,artist,album,album_artist,albumartist,TITLE,ARTIST,ALBUM,ALBUM_ARTIST,ALBUMARTIST,Title,Artist,Album,AlbumArtist:format=duration,format_name:format_tags=title,artist,album,album_artist,albumartist,TITLE,ARTIST,ALBUM,ALBUM_ARTIST,ALBUMARTIST,Title,Artist,Album,AlbumArtist", "-of", "json", src}
	var cmd *exec.Cmd
	if background {
		if _, err := exec.LookPath("nice"); err == nil {
			cmd = command(ctx, "nice", append([]string{"-n", "19", "ffprobe"}, args...)...)
		}
	}
	if cmd == nil {
		cmd = command(ctx, "ffprobe", args...)
	}
	var out bytes.Buffer
	cmd.Stdout = &boundedWriter{&out, 1 << 20}
	if cmd.Run() != nil {
		if ctx.Err() == context.DeadlineExceeded {
			fail(504, "probe_timeout", "媒体探测超时（30 秒）")
		}
		fail(415, "probe", "无法识别媒体或未安装 ffprobe")
	}
	var info M
	if json.Unmarshal(out.Bytes(), &info) != nil {
		bad()
	}
	return info
}
func probeMedia(ctx context.Context, src string) M {
	return runFFprobe(ctx, src, false)
}
func probeMediaBackground(ctx context.Context, src string) M {
	return runFFprobe(ctx, src, true)
}
func isAttachedPicStream(sm M) bool {
	if sm == nil || !strings.EqualFold(strings.TrimSpace(sm.s("codec_type")), "video") {
		return false
	}
	disp, ok := asProbeMap(sm["disposition"])
	if !ok {
		return false
	}
	return parsePositiveProbeInt(disp["attached_pic"], 1) == 1
}
func isAllowedCoverCodec(codec string) bool {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "mjpeg", "png", "webp", "bmp", "gif":
		return true
	default:
		return false
	}
}
func findAudioCoverStream(info M) (streamIndex int64, width int, height int, ok bool) {
	if info == nil {
		return 0, 0, 0, false
	}
	streams, _ := info["streams"].([]any)
	for _, raw := range streams {
		sm, sok := asProbeMap(raw)
		if !sok || !isAttachedPicStream(sm) || !isAllowedCoverCodec(sm.s("codec_name")) {
			continue
		}
		idx, iok := parseNonNegativeProbeInt(sm["index"], 64)
		if !iok {
			continue
		}
		w := parsePositiveProbeInt(sm["width"], 1<<30)
		h := parsePositiveProbeInt(sm["height"], 1<<30)
		if w <= 0 || h <= 0 {
			continue
		}
		return idx, int(w), int(h), true
	}
	return 0, 0, 0, false
}
func lookupProbeTagCI(tags M, keys ...string) string {
	if tags == nil {
		return ""
	}
	for _, want := range keys {
		for k, raw := range tags {
			if strings.EqualFold(strings.TrimSpace(k), want) {
				if s, ok := raw.(string); ok {
					if clean := sanitizeMediaText(s, 200); clean != "" {
						return clean
					}
				}
			}
		}
	}
	return ""
}
func extractAudioMeta(info M) M {
	var title, artist, album string
	if info != nil {
		if fm, ok := asProbeMap(info["format"]); ok {
			if tm, tok := asProbeMap(fm["tags"]); tok {
				title = lookupProbeTagCI(tm, "title")
				artist = lookupProbeTagCI(tm, "artist", "album_artist", "albumartist")
				album = lookupProbeTagCI(tm, "album")
			}
		}
		if title == "" || artist == "" || album == "" {
			streams, _ := info["streams"].([]any)
			for _, raw := range streams {
				sm, ok := asProbeMap(raw)
				if !ok || !strings.EqualFold(strings.TrimSpace(sm.s("codec_type")), "audio") {
					continue
				}
				tm, tok := asProbeMap(sm["tags"])
				if !tok {
					continue
				}
				if title == "" {
					title = lookupProbeTagCI(tm, "title")
				}
				if artist == "" {
					artist = lookupProbeTagCI(tm, "artist", "album_artist", "albumartist")
				}
				if album == "" {
					album = lookupProbeTagCI(tm, "album")
				}
				if title != "" && artist != "" && album != "" {
					break
				}
			}
		}
	}
	_, cw, ch, foundCover := findAudioCoverStream(info)
	hasCover := foundCover && cw > 0 && ch > 0 && cw <= maxThumbWidth && ch <= maxThumbHeight && int64(cw)*int64(ch) <= maxThumbPixels
	out := M{"hasCover": hasCover}
	if title != "" {
		out["title"] = title
	}
	if artist != "" {
		out["artist"] = artist
	}
	if album != "" {
		out["album"] = album
	}
	return out
}
func codecs(info M) (video, audio string) {
	streams, _ := info["streams"].([]any)
	for _, x := range streams {
		m, ok := asProbeMap(x)
		if !ok {
			continue
		}
		switch m.s("codec_type") {
		case "video":
			if isAttachedPicStream(m) {
				continue
			}
			if video == "" {
				video = m.s("codec_name")
			}
		case "audio":
			if audio == "" {
				audio = m.s("codec_name")
			}
		}
	}
	return
}
func convertAudioCover(ctx context.Context, src, dest string, streamIndex int64) {
	scaleFilter := fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease,format=yuvj420p", thumbMaxSide, thumbMaxSide)
	args := []string{
		"-v", "error", "-nostdin",
		"-protocol_whitelist", "file,pipe",
		"-format_whitelist", "mov,matroska,webm,mp3,flac,wav,aac,ogg,avi,mpegts",
		"-threads", "1", "-i", src,
		"-map_metadata", "-1", "-map_chapters", "-1",
		"-an", "-sn", "-dn",
		"-map", fmt.Sprintf("0:%d", streamIndex),
		"-frames:v", "1",
		"-threads", "1", "-filter_threads", "1",
		"-vf", scaleFilter,
		"-q:v", "3",
		"-fs", "16777216",
		dest,
	}
	cmd := commandWithTmpDir(ctx, filepath.Dir(dest), "ffmpeg", args...)
	if cmd.Run() != nil {
		fail(415, "conversion", "内嵌封面提取失败或超时")
	}
}
func videoPosterSeekSeconds(durationMs int64) float64 {
	if durationMs < 1000 {
		return 0
	}
	return float64(durationMs) / 10000.0
}
func probeVideoDurationMs(ctx context.Context, src string) (durMs int64) {
	if ctx.Err() != nil {
		return 0
	}
	defer func() {
		if v := recover(); v != nil {
			if ctx.Err() != nil {
				panic(v)
			}
			durMs = 0
		}
	}()
	probeCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	parsed, ok := parseMediaProbeInfo(probeMedia(probeCtx, src))
	if !ok || parsed.durationMs <= 0 {
		return 0
	}
	return parsed.durationMs
}
func convertVideoPoster(ctx context.Context, src, dest string, durationMs int64) {
	runAttempt := func(seekSec float64) bool {
		_ = os.Remove(dest)
		args := []string{
			"-v", "error", "-nostdin",
			"-protocol_whitelist", "file,pipe",
			"-format_whitelist", "mov,matroska,webm,mp3,flac,wav,aac,ogg,avi,mpegts",
			"-threads", "1",
		}
		if seekSec > 0 {
			args = append(args, "-ss", fmt.Sprintf("%.3f", seekSec))
		}
		args = append(args,
			"-i", src,
			"-map_metadata", "-1", "-map_chapters", "-1",
			"-map", "0:V:0",
			"-an", "-sn", "-dn",
			"-threads", "1", "-filter_threads", "1",
			"-frames:v", "1",
			"-vf", "scale=320:-2",
			"-q:v", "4",
			"-fs", "16777216",
			dest,
		)
		cmd := commandWithTmpDir(ctx, filepath.Dir(dest), "ffmpeg", args...)
		if cmd.Run() != nil {
			return false
		}
		st, err := os.Stat(dest)
		return err == nil && st.Mode().IsRegular() && st.Size() > 0
	}
	seekSec := videoPosterSeekSeconds(durationMs)
	if seekSec > 0 {
		if runAttempt(seekSec) {
			return
		}
		if ctx.Err() != nil {
			fail(415, "conversion", "媒体转换失败或超时")
		}
	}
	if !runAttempt(0) {
		fail(415, "conversion", "媒体转换失败或超时")
	}
}
func convertMedia(ctx context.Context, src, dest, mode string, height int64) {
	if mode == "poster" {
		convertVideoPoster(ctx, src, dest, 0)
		return
	}
	args := []string{"-v", "error", "-nostdin", "-protocol_whitelist", "file,pipe", "-format_whitelist", "mov,matroska,webm,mp3,flac,wav,aac,ogg,avi,mpegts", "-threads", "1", "-i", src, "-map_metadata", "-1", "-map_chapters", "-1", "-sn", "-dn", "-threads", "1", "-filter_threads", "1"}
	switch mode {
	case "audio":
		args = append(args, "-vn", "-c:a", "aac", "-b:a", "160k", "-movflags", "+faststart")
	case "remux", "audio-track", "transcode":
		args = append(args, "-map", "0:v:0", "-map", "0:a:0?", "-movflags", "+faststart")
		if mode == "transcode" {
			args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-vf", fmt.Sprintf("scale=-2:trunc(min(ih\\,%d)/2)*2", height))
		} else {
			args = append(args, "-c:v", "copy")
		}
		if mode == "remux" {
			args = append(args, "-c:a", "copy")
		} else {
			args = append(args, "-c:a", "aac", "-ac", "2")
		}
	default:
		bad()
	}
	args = append(args, "-fs", "4294967296", dest)
	tmpDir := filepath.Dir(dest)
	cmd := commandWithTmpDir(ctx, tmpDir, "ffmpeg", args...)
	if mode == "transcode" {
		cmd = commandWithTmpDir(ctx, tmpDir, "nice", append([]string{"-n", "19", "ffmpeg"}, args...)...)
	}
	if cmd.Run() != nil {
		fail(415, "conversion", "媒体转换失败或超时")
	}
}
func officeArgs(input, out string) []string {
	return []string{"--unshare-all", "--die-with-parent", "--new-session", "--cap-drop", "ALL", "--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64", "--ro-bind-try", "/etc/fonts", "/etc/fonts", "--ro-bind-try", "/etc/ld.so.cache", "/etc/ld.so.cache", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--ro-bind", input, "/input/" + filepath.Base(input), "--bind", out, "/out", "--chdir", "/tmp", "--setenv", "HOME", "/tmp", "--remount-ro", "/", "/usr/bin/soffice", "-env:UserInstallation=file:///tmp/lo", "--headless", "--norestore", "--nologo", "--nodefault", "--convert-to", "pdf", "--outdir", "/out", "/input/" + filepath.Base(input)}
}
func officePDF(ctx context.Context, src io.Reader, ext, dir string, maxBytes int64, derivDir string, lim mediaCacheLimits) string {
	checkOfficeIsolationReady()
	if maxBytes < minOfficeMaxBytes || maxBytes > maxOfficeMaxBytes {
		maxBytes = defaultOfficeMaxBytes
	}
	used := measureActiveTempBytes(derivDir)
	if lim.tmp <= 0 || used >= lim.tmp {
		failTempLimit(lim.tmp)
	}
	tmpAvail := lim.tmp - used
	copyCap := maxBytes
	limitedByTmp := false
	if tmpAvail < copyCap {
		copyCap = tmpAvail
		limitedByTmp = true
	}
	input := filepath.Join(dir, "source"+ext)
	out := filepath.Join(dir, "out")
	must(os.Mkdir(out, 0700))
	file, e := os.OpenFile(input, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	n, budgetHit, copyErr := copyWithinTempBudget(file, src, derivDir, lim.tmp, copyCap)
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(input)
		if copyErr != nil {
			must(copyErr)
		}
		must(closeErr)
	}
	if n > maxBytes {
		os.Remove(input)
		failExtra(413, "office_too_large", fmt.Sprintf("该文档超过在线预览大小上限（%d MiB），请下载查看", maxBytes>>20), M{"maxBytes": maxBytes})
	}
	if budgetHit || (limitedByTmp && n > tmpAvail) || measureActiveTempBytes(derivDir) > lim.tmp {
		os.Remove(input)
		failTempLimit(lim.tmp)
	}
	rem := lim.tmp - measureActiveTempBytes(derivDir)
	if rem <= 0 {
		failTempLimit(lim.tmp)
	}
	fsize := int64(536870912)
	if rem+65536 < fsize {
		fsize = rem + 65536
	}
	args := append([]string{"--as=1073741824", "--cpu=60", fmt.Sprintf("--fsize=%d", fsize), "--nofile=256", "--", "bwrap"}, officeArgs(input, out)...)
	outLimit := effectiveOutputLimit(lim, "office")
	mon := startTempBudgetMonitor(ctx, derivDir, dir, "", []string{out}, lim.tmp, outLimit)
	err := runOfficeCommand(mon.ctx, args)
	mon.stop()
	mon.failIfExceeded("预览输出超出预览缓存上限")
	if err != nil {
		if measureActiveTempBytes(derivDir) > lim.tmp {
			failTempLimit(lim.tmp)
		}
		if outLimit >= 0 && measureSubtreeBytes(out) > outLimit {
			failCacheLimit(outLimit, "预览输出超出预览缓存上限")
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			fail(504, "office_timeout", "文档预览生成超时，请稍后重试或下载查看")
		}
		fail(503, "office_conversion_failed", "无法生成该文档的在线预览，文档可能受密码保护或格式暂不支持")
	}
	dest := filepath.Join(out, "source.pdf")
	st, e := os.Lstat(dest)
	if e != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		fail(503, "office_invalid_output", "未能生成有效的文档预览，请稍后重试或下载查看")
	}
	pdf, e := os.Open(dest)
	if e != nil {
		fail(503, "office_invalid_output", "未能生成有效的文档预览，请稍后重试或下载查看")
	}
	defer pdf.Close()
	var header [5]byte
	if _, e = io.ReadFull(pdf, header[:]); e != nil || string(header[:]) != "%PDF-" {
		fail(503, "office_invalid_output", "未能生成有效的文档预览，请稍后重试或下载查看")
	}
	return dest
}
var derivativeCachePattern = regexp.MustCompile(`^[0-9a-f]{64}\.(jpg|pdf|m4a|mp4|m3u8|ts)$`)

var (
	derivativeUseMu   sync.Mutex
	derivativeInUse   = map[string]int{}
	cachePrunePending atomic.Bool
)

func derivativeCategory(name string) (cat string, stem string, ok bool) {
	m := derivativeCachePattern.FindStringSubmatch(name)
	if len(m) != 2 {
		return "", "", false
	}
	stem = name[:64]
	switch m[1] {
	case "jpg":
		return "thumbnail", stem, true
	case "pdf":
		return "office", stem, true
	case "mp4", "m4a":
		return "media", stem, true
	case "m3u8", "ts":
		return "hls", stem, true
	}
	return "", "", false
}

func acquireDerivativeUse(names ...string) func() {
	derivativeUseMu.Lock()
	for _, n := range names {
		if n != "" {
			derivativeInUse[n]++
		}
	}
	derivativeUseMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			derivativeUseMu.Lock()
			for _, n := range names {
				if n == "" {
					continue
				}
				if derivativeInUse[n] <= 1 {
					delete(derivativeInUse, n)
				} else {
					derivativeInUse[n]--
				}
			}
			derivativeUseMu.Unlock()
		})
	}
}

func isDerivativeActive(name string) bool {
	derivativeUseMu.Lock()
	n := derivativeInUse[name]
	derivativeUseMu.Unlock()
	return n > 0
}

func snapshotActiveDerivatives() map[string]bool {
	derivativeUseMu.Lock()
	active := make(map[string]bool, len(derivativeInUse))
	for k, n := range derivativeInUse {
		if n > 0 {
			active[k] = true
		}
	}
	derivativeUseMu.Unlock()
	return active
}

func measureSubtreeBytes(p string) int64 {
	st, err := os.Lstat(p)
	if err != nil {
		return 0
	}
	if st.Mode().IsRegular() {
		return st.Size()
	}
	if !st.IsDir() {
		return 0
	}
	var total int64
	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d == nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func flockFile(fd, how int) error {
	for {
		err := syscall.Flock(fd, how)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

// openDerivativeShared opens a derivative file and acquires LOCK_SH on the live
// directory entry, retrying if a concurrent unlink/rename replaced the inode
// between Open and Flock.
func openDerivativeShared(p string) (*os.File, error) {
	for range 3 {
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		if err := flockFile(int(f.Fd()), syscall.LOCK_SH); err != nil {
			_ = f.Close()
			return nil, err
		}
		fst, err1 := f.Stat()
		pst, err2 := os.Lstat(p)
		if err1 == nil && err2 == nil && fst.Mode().IsRegular() && os.SameFile(fst, pst) {
			return f, nil
		}
		_ = f.Close()
		if errors.Is(err2, os.ErrNotExist) {
			return nil, err2
		}
	}
	return nil, os.ErrNotExist
}

// publishDerivativeAndHoldShared acquires LOCK_SH on the staged file BEFORE
// publishing it via atomic Rename under derivativeUseMu, so neither same-process
// nor cross-process flock-based cleaners can delete a freshly published file.
// Callers must close the returned *os.File to release LOCK_SH.
func publishDerivativeAndHoldShared(tmpPath, dstPath string) (*os.File, error) {
	f, err := os.Open(tmpPath)
	if err != nil {
		return nil, err
	}
	if err := flockFile(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	derivativeUseMu.Lock()
	err = os.Rename(tmpPath, dstPath)
	derivativeUseMu.Unlock()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (d *db) defaultPoolWritable() bool {
	p := d.one("select status from pools where id='default'")
	return p != nil && p.s("status") == "active"
}

func lockUnusedDerivative(root *os.Root, name string) (f *os.File, info os.FileInfo, busy bool, ok bool) {
	if isDerivativeActive(name) {
		return nil, nil, true, false
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, false, false
	}
	st, err := file.Stat()
	if err != nil || !st.Mode().IsRegular() {
		_ = file.Close()
		return nil, nil, false, false
	}
	if isDerivativeActive(name) {
		_ = file.Close()
		return nil, nil, true, false
	}
	if err := flockFile(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, nil, true, false
		}
		return nil, nil, false, false
	}
	return file, st, false, true
}

var beforeDerivativeRemove func(names []string)

func removeDerivativeGroupIfUnused(root *os.Root, names []string) (removedFiles int64, removedBytes int64, skippedInUse int64) {
	type held struct {
		name string
		f    *os.File
		info os.FileInfo
	}
	var locked []held
	releaseAll := func() {
		for _, h := range locked {
			_ = h.f.Close()
		}
	}
	for _, n := range names {
		f, info, busy, ok := lockUnusedDerivative(root, n)
		if busy {
			releaseAll()
			return 0, 0, int64(len(names))
		}
		if ok {
			locked = append(locked, held{name: n, f: f, info: info})
		}
	}
	defer releaseAll()
	if len(locked) == 0 {
		return 0, 0, 0
	}
	if beforeDerivativeRemove != nil {
		beforeDerivativeRemove(names)
	}
	derivativeUseMu.Lock()
	defer derivativeUseMu.Unlock()
	for _, n := range names {
		if derivativeInUse[n] > 0 {
			return 0, 0, int64(len(names))
		}
	}
	for _, h := range locked {
		cur, err := root.Lstat(h.name)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return 0, 0, int64(len(names))
		}
		if !os.SameFile(h.info, cur) {
			return 0, 0, int64(len(names))
		}
	}
	for _, h := range locked {
		cur, err := root.Lstat(h.name)
		if err != nil || !os.SameFile(h.info, cur) {
			continue
		}
		if root.Remove(h.name) == nil {
			removedFiles++
			removedBytes += h.info.Size()
		}
	}
	return removedFiles, removedBytes, 0
}

func measureMediaCache(budget int64) M {
	return measureMediaCacheWithLimits(M{"cacheBytes": budget})
}

func measureMediaCacheSafe(cfg M) (res M) {
	defer func() {
		if recover() != nil {
			res = nil
		}
	}()
	return measureMediaCacheWithLimits(cfg)
}

func measureMediaCacheWithLimits(cfg M) M {
	lim := effectiveMediaCacheLimits(cfg)
	cats := map[string]M{
		"thumbnail": {"bytes": int64(0), "files": int64(0)},
		"office":    {"bytes": int64(0), "files": int64(0)},
		"media":     {"bytes": int64(0), "files": int64(0)},
		"hls":       {"bytes": int64(0), "files": int64(0)},
	}
	dir := derivatives()
	buildBuckets := func(tb, tf, tiB, tiF, ob, of, oiB, oiF, hb, hf, mb, mf, hiB, hiF, tmpB, tmpC int64) M {
		hlsGroupBytes := hb + mb
		hlsGroupFiles := hf + mf
		return M{
			"thumbnail": M{
				"bytes": tb, "files": tf, "inUseBytes": tiB, "inUseFiles": tiF,
				"limit": lim.thumbnail, "triggerBytes": cacheEvictTrigger(lim.thumbnail),
				"overTrigger": tb > cacheEvictTrigger(lim.thumbnail), "overLimit": tb > lim.thumbnail,
			},
			"office": M{
				"bytes": ob, "files": of, "inUseBytes": oiB, "inUseFiles": oiF,
				"limit": lim.office, "triggerBytes": cacheEvictTrigger(lim.office),
				"overTrigger": ob > cacheEvictTrigger(lim.office), "overLimit": ob > lim.office,
			},
			"hls": M{
				"bytes": hlsGroupBytes, "files": hlsGroupFiles, "inUseBytes": hiB, "inUseFiles": hiF,
				"hlsBytes": hb, "hlsFiles": hf, "mediaBytes": mb, "mediaFiles": mf,
				"limit": lim.hls, "triggerBytes": cacheEvictTrigger(lim.hls),
				"overTrigger": hlsGroupBytes > cacheEvictTrigger(lim.hls), "overLimit": hlsGroupBytes > lim.hls,
			},
			"tmp": M{
				"bytes": tmpB, "entries": tmpC,
				"limit": lim.tmp, "triggerBytes": cacheEvictTrigger(lim.tmp),
				"overTrigger": tmpB > cacheEvictTrigger(lim.tmp), "overLimit": tmpB > lim.tmp,
			},
		}
	}
	out := M{
		"exists":                false,
		"budget":                lim.total,
		"triggerBytes":          cacheEvictTrigger(lim.total),
		"totalBytes":            int64(0),
		"totalFiles":            int64(0),
		"inUseBytes":            int64(0),
		"inUseFiles":            int64(0),
		"overTrigger":           false,
		"overBudget":            false,
		"limits":                M{"total": lim.total, "thumbnail": lim.thumbnail, "office": lim.office, "hls": lim.hls, "tmp": lim.tmp},
		"buckets":               buildBuckets(0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0),
		"categories":            cats,
		"activeTempCount":       int64(0),
		"activeTempBytes":       int64(0),
		"otherFiles":            int64(0),
		"otherBytes":            int64(0),
		"imageThumbnailsOnDisk": false,
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return out
		}
		must(err)
	}
	out["exists"] = true
	activeMap := snapshotActiveDerivatives()
	var totalBytes, totalFiles, inUseBytes, inUseFiles, tempCount, tempBytes, otherCount, otherBytes int64
	var thumbInUseB, thumbInUseF, officeInUseB, officeInUseF, hlsInUseB, hlsInUseF int64
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "tmp-") || strings.HasPrefix(name, ".src-") {
			tempCount++
			tempBytes += measureSubtreeBytes(filepath.Join(dir, name))
			continue
		}
		if !entry.Type().IsRegular() {
			otherCount++
			continue
		}
		cat, _, ok := derivativeCategory(name)
		if !ok {
			otherCount++
			if st, err := entry.Info(); err == nil && st.Mode().IsRegular() {
				otherBytes += st.Size()
			}
			continue
		}
		st, err := entry.Info()
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		sz := st.Size()
		totalBytes += sz
		totalFiles++
		if activeMap[name] {
			inUseBytes += sz
			inUseFiles++
			switch logicalCacheBucket(cat) {
			case "thumbnail":
				thumbInUseB += sz
				thumbInUseF++
			case "office":
				officeInUseB += sz
				officeInUseF++
			case "hls":
				hlsInUseB += sz
				hlsInUseF++
			}
		}
		cMap := cats[cat]
		cMap["bytes"] = cMap["bytes"].(int64) + sz
		cMap["files"] = cMap["files"].(int64) + 1
	}
	tb, tf := cats["thumbnail"]["bytes"].(int64), cats["thumbnail"]["files"].(int64)
	ob, of := cats["office"]["bytes"].(int64), cats["office"]["files"].(int64)
	hb, hf := cats["hls"]["bytes"].(int64), cats["hls"]["files"].(int64)
	mb, mf := cats["media"]["bytes"].(int64), cats["media"]["files"].(int64)
	hlsGroupBytes := hb + mb
	out["totalBytes"] = totalBytes
	out["totalFiles"] = totalFiles
	out["inUseBytes"] = inUseBytes
	out["inUseFiles"] = inUseFiles
	out["overTrigger"] = totalBytes > cacheEvictTrigger(lim.total) ||
		tb > cacheEvictTrigger(lim.thumbnail) ||
		ob > cacheEvictTrigger(lim.office) ||
		hlsGroupBytes > cacheEvictTrigger(lim.hls)
	out["overBudget"] = totalBytes > lim.total ||
		tb > lim.thumbnail ||
		ob > lim.office ||
		hlsGroupBytes > lim.hls ||
		tempBytes > lim.tmp
	out["buckets"] = buildBuckets(tb, tf, thumbInUseB, thumbInUseF, ob, of, officeInUseB, officeInUseF, hb, hf, mb, mf, hlsInUseB, hlsInUseF, tempBytes, tempCount)
	out["activeTempCount"] = tempCount
	out["activeTempBytes"] = tempBytes
	out["otherFiles"] = otherCount
	out["otherBytes"] = otherBytes
	return out
}

func clearMediaCache(category string, budget int64) M {
	return clearMediaCacheWithLimits(category, M{"cacheBytes": budget})
}

func clearMediaCacheWithLimits(category string, cfg M) M {
	switch category {
	case "all", "thumbnail", "office", "media", "hls":
	default:
		bad()
	}
	dir := derivatives()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return M{
				"category":     category,
				"status":       "completed",
				"removedFiles": int64(0),
				"removedBytes": int64(0),
				"skippedInUse": int64(0),
				"usage":        measureMediaCacheWithLimits(cfg),
			}
		}
		must(err)
	}
	root, err := os.OpenRoot(dir)
	must(err)
	defer root.Close()

	var singles []string
	hlsPairs := map[string][]string{}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		name := entry.Name()
		cat, stem, ok := derivativeCategory(name)
		if !ok {
			continue
		}
		if category != "all" && cat != category {
			continue
		}
		if cat == "hls" {
			hlsPairs[stem] = append(hlsPairs[stem], name)
		} else {
			singles = append(singles, name)
		}
	}
	var removedFiles, removedBytes, skippedInUse int64
	for _, name := range singles {
		rf, rb, sk := removeDerivativeGroupIfUnused(root, []string{name})
		removedFiles += rf
		removedBytes += rb
		skippedInUse += sk
	}
	for _, group := range hlsPairs {
		rf, rb, sk := removeDerivativeGroupIfUnused(root, group)
		removedFiles += rf
		removedBytes += rb
		skippedInUse += sk
	}
	status := "completed"
	if skippedInUse > 0 {
		status = "partial"
	}
	usage := measureMediaCacheWithLimits(cfg)
	cachePrunePending.Store(usage.b("overTrigger"))
	return M{
		"category":     category,
		"status":       status,
		"removedFiles": removedFiles,
		"removedBytes": removedBytes,
		"skippedInUse": skippedInUse,
		"usage":        usage,
	}
}

func cachePrune(dir string, budget int64) {
	cachePruneWithLimits(dir, effectiveMediaCacheLimits(M{"cacheBytes": budget}))
}

func cachePruneWithLimits(dir string, lim mediaCacheLimits) {
	entries, e := os.ReadDir(dir)
	if e != nil {
		if os.IsNotExist(e) {
			cachePrunePending.Store(false)
			return
		}
		must(e)
	}
	root, e := os.OpenRoot(dir)
	must(e)
	defer root.Close()
	type cacheCandidate struct {
		bucket  string
		names   []string
		modTime time.Time
		removed bool
	}
	var total int64
	bucketBytes := map[string]int64{
		"thumbnail": 0,
		"office":    0,
		"hls":       0,
	}
	var candidates []*cacheCandidate
	hlsByStem := map[string]*cacheCandidate{}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		cat, stem, ok := derivativeCategory(entry.Name())
		if !ok {
			continue
		}
		bucket := logicalCacheBucket(cat)
		if bucket == "" {
			continue
		}
		st, e := entry.Info()
		if e == nil && st.Mode().IsRegular() {
			sz := st.Size()
			total += sz
			bucketBytes[bucket] += sz
			if cat == "hls" {
				grp := hlsByStem[stem]
				if grp == nil {
					grp = &cacheCandidate{bucket: "hls", modTime: st.ModTime()}
					hlsByStem[stem] = grp
				} else if st.ModTime().After(grp.modTime) {
					grp.modTime = st.ModTime()
				}
				grp.names = append(grp.names, st.Name())
			} else {
				candidates = append(candidates, &cacheCandidate{bucket: bucket, names: []string{st.Name()}, modTime: st.ModTime()})
			}
		}
	}
	for _, grp := range hlsByStem {
		candidates = append(candidates, grp)
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].modTime.Before(candidates[j].modTime) })

	// Phase 1 (MED-09): isolate per-category LRU eviction when a category exceeds 90% of its limit;
	// stop immediately at <= 90% and never touch entries from other categories.
	for _, bucket := range []string{"thumbnail", "office", "hls"} {
		trig := cacheEvictTrigger(lim.bucketLimit(bucket))
		if bucketBytes[bucket] <= trig {
			continue
		}
		for _, cand := range candidates {
			if bucketBytes[bucket] <= trig {
				break
			}
			if cand.removed || cand.bucket != bucket {
				continue
			}
			rf, rb, _ := removeDerivativeGroupIfUnused(root, cand.names)
			if rf > 0 {
				cand.removed = true
				bucketBytes[bucket] -= rb
				total -= rb
			}
		}
	}

	// Phase 2 (legacy compatibility): enforce overall media.cacheBytes at 90% without relaxing old limits.
	totalTrig := cacheEvictTrigger(lim.total)
	if total > totalTrig {
		for _, cand := range candidates {
			if total <= totalTrig {
				break
			}
			if cand.removed {
				continue
			}
			rf, rb, _ := removeDerivativeGroupIfUnused(root, cand.names)
			if rf > 0 {
				cand.removed = true
				bucketBytes[cand.bucket] -= rb
				total -= rb
			}
		}
	}

	stillOver := total > totalTrig ||
		bucketBytes["thumbnail"] > cacheEvictTrigger(lim.thumbnail) ||
		bucketBytes["office"] > cacheEvictTrigger(lim.office) ||
		bucketBytes["hls"] > cacheEvictTrigger(lim.hls)
	cachePrunePending.Store(stillOver)
}

func (d *db) pruneMediaCacheIfWritable() {
	defer func() { recover() }()
	if d == nil || !d.defaultPoolWritable() {
		return
	}
	d.checkPool("default", true)
	cachePruneWithLimits(derivatives(), effectiveMediaCacheLimits(d.settings("media")))
}

func pruneMediaCacheAfterRelease() {
	if !cachePrunePending.Load() {
		return
	}
	defer func() { recover() }()
	d := connect()
	defer d.close()
	d.pruneMediaCacheIfWritable()
}
func (c *request) derived(f M, src blobReader, mode, extension, typ string, settings M) any {
	defer src.Close()
	c.checkPool("default", false)
	dir := filepath.Join(bulk.Name(), "default", "derivatives")
	hash := digest(f.s("hash") + mode + settings.s("height") + path.Ext(f.s("name")))
	if mode == "transcode" {
		hash = digest(f.s("hash") + "transcode" + settings.s("height"))
	} else if mode == "cover" {
		hash = digest(f.s("hash") + "cover" + path.Ext(f.s("name")))
	}
	baseName := hash + extension
	releaseUse := acquireDerivativeUse(baseName)
	releaseFG := func() {}
	if mode == "remux" || mode == "audio-track" || mode == "audio" || mode == "transcode" {
		releaseFG = acquireForegroundPlaybackStream()
	}
	var file *os.File
	var cleanOnce sync.Once
	cleanup := func() {
		cleanOnce.Do(func() {
			if file != nil {
				_ = file.Close()
			}
			releaseUse()
			releaseFG()
			pruneMediaCacheAfterRelease()
		})
	}
	transferred := false
	defer func() {
		if !transferred {
			cleanup()
		}
	}()
	dst := filepath.Join(dir, baseName)
	var e error
	file, e = openDerivativeShared(dst)
	generated := false
	if os.IsNotExist(e) {
		if mode == "transcode" {
			c.checkPool("default", true)
			return c.queueVideo(f, settings)
		}
		ctx, cancel := context.WithTimeout(c.r.Context(), 15*time.Minute)
		defer cancel()
		releaseSlot, acquired := acquireForegroundConverter(ctx)
		if !acquired {
			fail(503, "busy", "转换繁忙")
		}
		defer releaseSlot()
		file, e = openDerivativeShared(dst)
		if os.IsNotExist(e) {
			c.checkPool("default", true)
			dir = ensureDefaultDerivativesDir()
			lim := effectiveMediaCacheLimits(settings)
			bucket := derivativeModeBucket(mode)
			checkTmpBudgetBeforeWork(dir, lim.tmp)
			work, err := os.MkdirTemp(dir, "tmp-")
			must(err)
			defer os.RemoveAll(work)
			tmp := filepath.Join(work, "result"+extension)
			if mode == "office" {
				maxB := officeMaxBytes(settings)
				if src.Size() > maxB {
					failExtra(413, "office_too_large", fmt.Sprintf("该文档超过在线预览大小上限（%d MiB），请下载查看", maxB>>20), M{"maxBytes": maxB})
				}
				checkOfficeIsolationReady()
				short, stop := context.WithTimeout(ctx, time.Minute)
				defer stop()
				tmp = officePDF(short, src, strings.ToLower(path.Ext(f.s("name"))), work, maxB, dir, lim)
			} else if mode == "cover" {
				inPath, cleanSrc := c.materialize(f)
				defer cleanSrc()
				stagedSrc := ""
				if isStagedTempFile(dir, inPath) {
					stagedSrc = inPath
				}
				mon := startTempBudgetMonitor(ctx, dir, work, stagedSrc, []string{tmp}, lim.tmp, effectiveOutputLimit(lim, bucket))
				runMonitored(mon, "预览输出超出预览缓存上限", func() {
					probeCtx, stopProbe := context.WithTimeout(mon.ctx, 10*time.Second)
					defer stopProbe()
					info := probeMedia(probeCtx, inPath)
					streamIdx, cw, ch, hasCover := findAudioCoverStream(info)
					if !hasCover {
						fail(404, "no_cover", "该音频文件不包含内嵌封面")
					}
					checkThumbDims(cw, ch)
					convertAudioCover(mon.ctx, inPath, tmp, streamIdx)
				})
			} else if mode == "poster" {
				var durationMs int64
				if verID, fileID, blobID := f.s("versionId"), f.s("id"), f.s("blob"); verID != "" && fileID != "" && blobID != "" {
					if mm := c.one(`select duration_ms "durationMs" from media_metadata where version_id=$1 and file_id=$2 and blob_id=$3`, verID, fileID, blobID); mm != nil {
						durationMs = mm.n("durationMs")
					}
				}
				inPath, cleanSrc := c.materialize(f)
				defer cleanSrc()
				stagedSrc := ""
				if isStagedTempFile(dir, inPath) {
					stagedSrc = inPath
				}
				mon := startTempBudgetMonitor(ctx, dir, work, stagedSrc, []string{tmp}, lim.tmp, effectiveOutputLimit(lim, bucket))
				runMonitored(mon, "预览输出超出预览缓存上限", func() {
					if durationMs <= 0 {
						durationMs = probeVideoDurationMs(mon.ctx, inPath)
					}
					convertVideoPoster(mon.ctx, inPath, tmp, durationMs)
				})
			} else {
				inPath, cleanSrc := c.materialize(f)
				defer cleanSrc()
				stagedSrc := ""
				if isStagedTempFile(dir, inPath) {
					stagedSrc = inPath
				}
				mon := startTempBudgetMonitor(ctx, dir, work, stagedSrc, []string{tmp}, lim.tmp, effectiveOutputLimit(lim, bucket))
				runMonitored(mon, "预览输出超出预览缓存上限", func() {
					convertMedia(mon.ctx, inPath, tmp, mode, settings.n("height"))
				})
			}
			st, err := os.Stat(tmp)
			must(err)
			if st.Size() <= 0 || st.Size() >= 4294967296 {
				fail(413, "conversion", "转换输出超出限制")
			}
			if st.Size() > lim.tmp || measureActiveTempBytes(dir) > lim.tmp {
				failTempLimit(lim.tmp)
			}
			if outLim := effectiveOutputLimit(lim, bucket); st.Size() > outLim {
				failCacheLimit(outLim, "预览输出超出预览缓存上限")
			}
			file, e = publishDerivativeAndHoldShared(tmp, dst)
			must(e)
			generated = true
			cachePruneWithLimits(dir, lim)
		}
	}
	must(e)
	transferred = true
	c.onExit = append(c.onExit, cleanup)
	if generated || c.defaultPoolWritable() {
		now := time.Now()
		_ = os.Chtimes(dst, now, now)
	}
	c.w.Header().Set("Content-Type", typ)
	c.w.Header().Set("Content-Disposition", "inline")
	c.w.Header().Set("ETag", fmt.Sprintf("%q", hash))
	c.after = func() {
		defer cleanup()
		var rs io.ReadSeeker = file
		if afterDerivativeStreamOpen != nil {
			rs = afterDerivativeStreamOpen(mode, "preview"+extension, rs)
		}
		c.serveGuardedReadSeeker(c.w, f.s("id"), "preview"+extension, time.Time{}, rs)
	}
	return nil
}
func looksLikeMPEGTS(r io.ReadSeeker) bool {
	if r == nil {
		return false
	}
	var buf [576]byte
	n, _ := io.ReadFull(r, buf[:])
	_, _ = r.Seek(0, io.SeekStart)
	if n == 0 {
		return false
	}
	// Standard 188-byte MPEG-TS packets begin with 0x47 sync bytes.
	if n >= 377 && buf[0] == 0x47 && buf[188] == 0x47 && buf[376] == 0x47 {
		return true
	}
	// 192-byte M2TS packets carry a 4-byte timestamp prefix before 0x47.
	if n >= 389 && buf[4] == 0x47 && buf[196] == 0x47 && buf[388] == 0x47 {
		return true
	}
	// Short single-packet binary TS (188..376 bytes) with 0x47 sync byte and binary payload.
	if n >= 188 && buf[0] == 0x47 && n < 377 && (bytes.IndexByte(buf[:n], 0) >= 0 || !utf8.Valid(buf[:n])) {
		return true
	}
	return false
}
func (c *request) converted(f M, src blobReader, op string) (bool, any) {
	ext := strings.ToLower(path.Ext(f.s("name")))
	if op == "download" || op == "archive" {
		return false, nil
	}
	if officeExt.MatchString(ext) && op == "preview" {
		cfg := c.settings("media")
		if !cfg.b("office") {
			fail(503, "office_disabled", "站点未开启 Office 文档在线预览")
		}
		maxB := officeMaxBytes(cfg)
		if src.Size() > maxB {
			src.Close()
			failExtra(413, "office_too_large", fmt.Sprintf("该文档超过在线预览大小上限（%d MiB），请下载查看", maxB>>20), M{"maxBytes": maxB})
		}
		c.derived(f, src, "office", ".pdf", "application/pdf", cfg)
		return true, nil
	}
	if !videoExt.MatchString(ext) && !audioExt.MatchString(ext) {
		if op == "media" {
			bad()
		}
		return false, nil
	}
	if ext == ".ts" {
		mode := c.q("mode")
		if op == "preview" && mode == "text" {
			return false, nil
		}
		if (op == "preview" && mode == "") || op == "thumbnail" {
			if !looksLikeMPEGTS(src) {
				return false, nil
			}
		}
	}
	cfg := c.settings("media")
	if op == "thumbnail" && videoExt.MatchString(ext) {
		c.derived(f, src, "poster", ".jpg", "image/jpeg", cfg)
		return true, nil
	}
	if op == "thumbnail" && audioExt.MatchString(ext) {
		c.derived(f, src, "cover", ".jpg", "image/jpeg", cfg)
		return true, nil
	}
	if op == "preview" && c.q("mode") == "" && ext != ".mkv" && ext != ".avi" && ext != ".m4v" && ext != ".aac" && ext != ".ts" {
		return false, nil
	}
	mode := c.q("mode")
	if op == "preview" {
		switch mode {
		case "", "remux", "audio-track", "transcode", "audio":
		default:
			bad()
		}
	}
	if op == "media" || mode == "" {
		ctx, cancel := context.WithTimeout(c.r.Context(), 10*time.Second)
		defer cancel()
		inPath, cleanup := c.materialize(f)
		defer cleanup()
		info := probeMedia(ctx, inPath)
		if op == "media" {
			src.Close()
			if audioExt.MatchString(ext) {
				info["audioMeta"] = extractAudioMeta(info)
			}
			return true, info
		}
		vid, aud := codecs(info)
		switch {
		case vid == "":
			mode = "audio"
		case vid != "h264":
			mode = "transcode"
		case aud != "" && aud != "aac":
			mode = "audio-track"
		default:
			mode = "remux"
		}
	}
	if mode == "transcode" && !cfg.b("transcode") {
		src.Close()
		fail(415, "transcode_disabled", "管理员尚未开启完整转码")
	}
	if mode == "audio" {
		return true, c.derived(f, src, mode, ".m4a", "audio/mp4", cfg)
	}
	return true, c.derived(f, src, mode, ".mp4", "video/mp4", cfg)
}
