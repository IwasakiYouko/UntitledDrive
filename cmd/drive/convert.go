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
	"net/http"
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
	defaultOfficeMaxBytes  = int64(100 << 20)
	minOfficeMaxBytes      = int64(1 << 20)
	maxOfficeMaxBytes      = int64(256 << 20)
	officeMemoryLimitBytes = int64(1073741824)
	officeTimeoutSeconds   = 60
)

var officeExt = regexp.MustCompile(`^\.(docx?|pptx?|xlsx?|odt|ods|odp|rtf)$`)
var videoExt = regexp.MustCompile(`^\.(mp4|mov|mkv|m4v|webm|avi|ts)$`)
var audioExt = regexp.MustCompile(`^\.(aac|m4a|flac|mp3|wav|ogg)$`)
var converter = make(chan struct{}, 1)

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
	return command(ctx, "prlimit", args...).Run()
}

func command(ctx context.Context, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = []string{"LC_ALL=C", "HOME=/nonexistent", "PATH=/usr/bin:/bin", "OPENBLAS_NUM_THREADS=1"}
	return cmd
}
func probeMedia(ctx context.Context, src string) M {
	cmd := command(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file,pipe", "-format_whitelist", "mov,matroska,webm,mp3,flac,wav,aac,ogg,avi,mpegts", "-show_entries", "stream=codec_type,codec_name,width,height,channels:format=duration,format_name", "-of", "json", src)
	var out bytes.Buffer
	cmd.Stdout = &boundedWriter{&out, 1 << 20}
	if cmd.Run() != nil {
		fail(415, "probe", "无法识别媒体或未安装 ffprobe")
	}
	var info M
	if json.Unmarshal(out.Bytes(), &info) != nil {
		bad()
	}
	return info
}
func codecs(info M) (video, audio string) {
	streams, _ := info["streams"].([]any)
	for _, x := range streams {
		v, _ := x.(map[string]any)
		m := M(v)
		switch m.s("codec_type") {
		case "video":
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
func convertMedia(ctx context.Context, src, dest, mode string, height int64) {
	args := []string{"-v", "error", "-nostdin", "-protocol_whitelist", "file,pipe", "-format_whitelist", "mov,matroska,webm,mp3,flac,wav,aac,ogg,avi,mpegts", "-threads", "1", "-i", src, "-map_metadata", "-1", "-map_chapters", "-1", "-sn", "-dn", "-threads", "1", "-filter_threads", "1"}
	switch mode {
	case "poster":
		args = append(args, "-frames:v", "1", "-vf", "scale=320:-2", "-q:v", "4")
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
	cmd := command(ctx, "ffmpeg", args...)
	if mode == "transcode" {
		cmd = command(ctx, "nice", append([]string{"-n", "19", "ffmpeg"}, args...)...)
	}
	if cmd.Run() != nil {
		fail(415, "conversion", "媒体转换失败或超时")
	}
}
func officeArgs(input, out string) []string {
	return []string{"--unshare-all", "--die-with-parent", "--new-session", "--cap-drop", "ALL", "--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64", "--ro-bind-try", "/etc/fonts", "/etc/fonts", "--ro-bind-try", "/etc/ld.so.cache", "/etc/ld.so.cache", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--ro-bind", input, "/input/" + filepath.Base(input), "--bind", out, "/out", "--chdir", "/tmp", "--setenv", "HOME", "/tmp", "--remount-ro", "/", "/usr/bin/soffice", "-env:UserInstallation=file:///tmp/lo", "--headless", "--norestore", "--nologo", "--nodefault", "--convert-to", "pdf", "--outdir", "/out", "/input/" + filepath.Base(input)}
}
func officePDF(ctx context.Context, src io.Reader, ext, dir string, maxBytes int64) string {
	checkOfficeIsolationReady()
	if maxBytes < minOfficeMaxBytes || maxBytes > maxOfficeMaxBytes {
		maxBytes = defaultOfficeMaxBytes
	}
	input := filepath.Join(dir, "source"+ext)
	out := filepath.Join(dir, "out")
	must(os.Mkdir(out, 0700))
	file, e := os.OpenFile(input, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	n, e := io.Copy(file, io.LimitReader(src, maxBytes+1))
	closeErr := file.Close()
	if e != nil {
		must(e)
	}
	must(closeErr)
	if n > maxBytes {
		failExtra(413, "office_too_large", fmt.Sprintf("该文档超过在线预览大小上限（%d MiB），请下载查看", maxBytes>>20), M{"maxBytes": maxBytes})
	}
	args := append([]string{"--as=1073741824", "--cpu=60", "--fsize=536870912", "--nofile=256", "--", "bwrap"}, officeArgs(input, out)...)
	if err := runOfficeCommand(ctx, args); err != nil {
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
	cats := map[string]M{
		"thumbnail": {"bytes": int64(0), "files": int64(0)},
		"office":    {"bytes": int64(0), "files": int64(0)},
		"media":     {"bytes": int64(0), "files": int64(0)},
		"hls":       {"bytes": int64(0), "files": int64(0)},
	}
	dir := derivatives()
	out := M{
		"exists":                false,
		"budget":                budget,
		"totalBytes":            int64(0),
		"totalFiles":            int64(0),
		"inUseBytes":            int64(0),
		"inUseFiles":            int64(0),
		"overBudget":            false,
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
		}
		cMap := cats[cat]
		cMap["bytes"] = cMap["bytes"].(int64) + sz
		cMap["files"] = cMap["files"].(int64) + 1
	}
	out["totalBytes"] = totalBytes
	out["totalFiles"] = totalFiles
	out["inUseBytes"] = inUseBytes
	out["inUseFiles"] = inUseFiles
	out["overBudget"] = totalBytes > budget
	out["activeTempCount"] = tempCount
	out["activeTempBytes"] = tempBytes
	out["otherFiles"] = otherCount
	out["otherBytes"] = otherBytes
	return out
}

func clearMediaCache(category string, budget int64) M {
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
				"usage":        measureMediaCache(budget),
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
	return M{
		"category":     category,
		"status":       status,
		"removedFiles": removedFiles,
		"removedBytes": removedBytes,
		"skippedInUse": skippedInUse,
		"usage":        measureMediaCache(budget),
	}
}

func cachePrune(dir string, budget int64) {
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
		names   []string
		modTime time.Time
	}
	var total int64
	var candidates []cacheCandidate
	hlsByStem := map[string]*cacheCandidate{}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		cat, stem, ok := derivativeCategory(entry.Name())
		if !ok {
			continue
		}
		st, e := entry.Info()
		if e == nil && st.Mode().IsRegular() {
			total += st.Size()
			if cat == "hls" {
				grp := hlsByStem[stem]
				if grp == nil {
					grp = &cacheCandidate{modTime: st.ModTime()}
					hlsByStem[stem] = grp
				} else if st.ModTime().After(grp.modTime) {
					grp.modTime = st.ModTime()
				}
				grp.names = append(grp.names, st.Name())
			} else {
				candidates = append(candidates, cacheCandidate{names: []string{st.Name()}, modTime: st.ModTime()})
			}
		}
	}
	for _, grp := range hlsByStem {
		candidates = append(candidates, *grp)
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].modTime.Before(candidates[j].modTime) })
	for _, cand := range candidates {
		if total <= budget {
			break
		}
		_, rb, _ := removeDerivativeGroupIfUnused(root, cand.names)
		total -= rb
	}
	cachePrunePending.Store(total > budget)
}

func (d *db) pruneMediaCacheIfWritable() {
	defer func() { recover() }()
	if d == nil || !d.defaultPoolWritable() {
		return
	}
	d.checkPool("default", true)
	cachePrune(derivatives(), d.settings("media").n("cacheBytes"))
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
func (c *request) derived(f M, src blobReader, mode, extension, typ string, settings M) {
	defer src.Close()
	c.checkPool("default", false)
	dir := filepath.Join(bulk.Name(), "default", "derivatives")
	hash := digest(f.s("hash") + mode + settings.s("height") + path.Ext(f.s("name")))
	if mode == "transcode" {
		hash = digest(f.s("hash") + "transcode" + settings.s("height"))
	}
	baseName := hash + extension
	releaseUse := acquireDerivativeUse(baseName)
	var file *os.File
	var cleanOnce sync.Once
	cleanup := func() {
		cleanOnce.Do(func() {
			if file != nil {
				_ = file.Close()
			}
			releaseUse()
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
			fail(503, "transcoding", "需要重新转换")
		}
		ctx, cancel := context.WithTimeout(c.r.Context(), 15*time.Minute)
		defer cancel()
		select {
		case converter <- struct{}{}:
			defer func() { <-converter }()
		case <-ctx.Done():
			fail(503, "busy", "转换繁忙")
		}
		file, e = openDerivativeShared(dst)
		if os.IsNotExist(e) {
			c.checkPool("default", true)
			dir = ensureDefaultDerivativesDir()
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
				tmp = officePDF(short, src, strings.ToLower(path.Ext(f.s("name"))), work, maxB)
			} else {
				inPath, cleanSrc := c.materialize(f)
				defer cleanSrc()
				convertMedia(ctx, inPath, tmp, mode, settings.n("height"))
			}
			st, err := os.Stat(tmp)
			must(err)
			budget := settings.n("cacheBytes")
			if st.Size() <= 0 || st.Size() >= 4294967296 {
				fail(413, "conversion", "转换输出超出限制")
			}
			if st.Size() > budget {
				fail(413, "conversion", "预览输出超出预览缓存上限")
			}
			file, e = publishDerivativeAndHoldShared(tmp, dst)
			must(e)
			generated = true
			cachePrune(dir, budget)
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
		http.ServeContent(c.guarded(c.w, f.s("id")), c.r, "preview"+extension, time.Time{}, file)
	}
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
	if mode == "transcode" {
		if !cfg.b("transcode") {
			src.Close()
			fail(415, "transcode_disabled", "管理员尚未开启完整转码")
		}
		if !exists(filepath.Join(derivatives(), digest(f.s("hash")+"transcode"+cfg.s("height"))+".mp4")) {
			src.Close()
			c.checkPool("default", false)
			c.checkPool("default", true)
			return true, c.queueVideo(f, cfg)
		}
	}
	if mode == "audio" {
		c.derived(f, src, mode, ".m4a", "audio/mp4", cfg)
	} else {
		c.derived(f, src, mode, ".mp4", "video/mp4", cfg)
	}
	return true, nil
}
