// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	profileTarget2C8G       = "target_2c8g_low_iops"
	profileConservative     = "conservative_fallback"
	benchTimeoutDefault     = 180 * time.Second
	benchStageDefault       = 10 * time.Second
	benchFileSizeDefault    = int64(64 << 20) // 64 MiB bounded scratch file per target
	benchMinFreeBytes       = int64(512 << 20)
	benchRandBlockBytes     = 4 << 10
	benchSeq1MBlockBytes    = 1 << 20
	benchSeq4MBlockBytes    = 4 << 20
	benchRandSyncEveryOps   = 16
)

var (
	readCPUCount       = runtime.NumCPU
	readMemInfo        = osReadMemInfo
	detectBlockMedia   = osDetectBlockMedia
	runDiskBenchTarget = executeDiskBenchTarget
	benchTimeout       = benchTimeoutDefault
	benchStageDur      = benchStageDefault
	benchFileSize      = benchFileSizeDefault
	benchMinFree       = benchMinFreeBytes
)

type benchTargetInfo struct {
	Target       string
	Configured   bool
	Ready        bool
	Status       string // "ready" | "unconfigured" | "invalid" | "low_space" | "sentinel_error"
	Reason       string
	Media        string // "ssd" | "hdd" | "unknown"
	MediaReason  string
	FSType       string
	Free         int64
	Writable     int64
	HasFS        bool
	SameFSAsBulk   *bool // nil when either filesystem could not be inspected
	dir            string // never serialized to JSON
	expectedDev    uint64
	expectedMarker string
}

func (t benchTargetInfo) toMap() M {
	m := M{
		"target":      t.Target,
		"configured":  t.Configured,
		"ready":       t.Ready,
		"status":      t.Status,
		"media":       t.Media,
		"mediaReason": t.MediaReason,
	}
	if t.Reason != "" {
		m["reason"] = t.Reason
	}
	if t.HasFS {
		m["fsType"] = t.FSType
		m["free"] = t.Free
		m["writable"] = t.Writable
	}
	if t.Target == "fast" && t.Configured && t.HasFS && t.SameFSAsBulk != nil {
		m["sameFsAsBulk"] = *t.SameFSAsBulk
	}
	return m
}

type benchTargetResult struct {
	Target          string  `json:"target"`
	Status          string  `json:"status"` // "pending" | "running" | "completed" | "skipped" | "failed" | "cancelled"
	Stage           string  `json:"stage,omitempty"`
	Reason          string  `json:"reason,omitempty"`
	Media           string  `json:"media"`
	MediaReason     string  `json:"mediaReason,omitempty"`
	FSType          string  `json:"fsType,omitempty"`
	DurationMs      int64   `json:"durationMs,omitempty"`
	Rand4kWriteIOPS float64 `json:"rand4kWriteIops,omitempty"`
	Rand4kReadIOPS  float64 `json:"rand4kReadIops,omitempty"`
	Seq1mWriteMBs   float64 `json:"seq1mWriteMBs,omitempty"`
	Seq1mReadMBs    float64 `json:"seq1mReadMBs,omitempty"`
	Seq4mWriteMBs   float64 `json:"seq4mWriteMBs,omitempty"`
	Seq4mReadMBs    float64 `json:"seq4mReadMBs,omitempty"`
	CleanupOK       bool    `json:"cleanupOk"`
}

func (r benchTargetResult) toMap() M {
	m := M{
		"target":    r.Target,
		"status":    r.Status,
		"media":     r.Media,
		"cleanupOk": r.CleanupOK,
	}
	if r.Stage != "" {
		m["stage"] = r.Stage
	}
	if r.Reason != "" {
		m["reason"] = r.Reason
	}
	if r.MediaReason != "" {
		m["mediaReason"] = r.MediaReason
	}
	if r.FSType != "" {
		m["fsType"] = r.FSType
	}
	if r.DurationMs > 0 {
		m["durationMs"] = r.DurationMs
	}
	if r.Status == "completed" {
		m["rand4kWriteIops"] = r.Rand4kWriteIOPS
		m["rand4kReadIops"] = r.Rand4kReadIOPS
		m["seq1mWriteMBs"] = r.Seq1mWriteMBs
		m["seq1mReadMBs"] = r.Seq1mReadMBs
		m["seq4mWriteMBs"] = r.Seq4mWriteMBs
		m["seq4mReadMBs"] = r.Seq4mReadMBs
	}
	return m
}

type benchRunState struct {
	runID      string
	status     string // "idle" | "running" | "completed" | "failed" | "cancelled"
	scope      string // "setup" | "admin" | ""
	startedAt  string
	finishedAt string
	errorCode  string
	errMsg     string
	results    []benchTargetResult
	cancel     context.CancelFunc
	done       chan struct{}
}

var (
	benchMu    sync.Mutex
	benchState = &benchRunState{status: "idle"}
)

func round1(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return math.Round(v*10) / 10
}

func osReadMemInfo() (int64, int64, string) {
	var total, avail int64
	source := "unknown"
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			v, perr := strconv.ParseInt(fields[1], 10, 64)
			if perr != nil || v < 0 {
				continue
			}
			switch fields[0] {
			case "MemTotal:":
				total = v * 1024
				source = "proc_meminfo"
			case "MemAvailable:":
				avail = v * 1024
			}
		}
	}
	for _, cgPath := range []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"} {
		b, err := os.ReadFile(cgPath)
		if err != nil {
			continue
		}
		raw := strings.TrimSpace(string(b))
		if raw == "" || raw == "max" {
			continue
		}
		lim, perr := strconv.ParseInt(raw, 10, 64)
		if perr != nil || lim <= 0 || lim >= (1<<60) {
			continue
		}
		if total == 0 || lim < total {
			total = lim
			source = "cgroup"
			if avail > lim {
				avail = lim
			}
		}
		break
	}
	return total, avail, source
}

func readRotationalFlag(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	switch strings.TrimSpace(string(b)) {
	case "0":
		return "ssd", true
	case "1":
		return "hdd", true
	default:
		return "", false
	}
}

func osDetectBlockMedia(dir string) (string, string) {
	var st syscall.Stat_t
	if err := syscall.Stat(dir, &st); err != nil {
		return "unknown", "stat_failed"
	}
	dev := uint64(st.Dev)
	major := uint32(((dev & 0x00000000000fff00) >> 8) | ((dev & 0xfffff00000000000) >> 32))
	minor := uint32((dev & 0x00000000000000ff) | ((dev & 0x00000ffffff00000) >> 12))
	if major == 0 {
		return "unknown", "virtual_or_overlay_fs"
	}
	base := fmt.Sprintf("/sys/dev/block/%d:%d", major, minor)
	if _, err := os.Stat(base); err != nil {
		return "unknown", "container_or_sysfs_unavailable"
	}
	if media, ok := readRotationalFlag(filepath.Join(base, "queue/rotational")); ok {
		return media, "sysfs_rotational"
	}
	if media, ok := readRotationalFlag(filepath.Join(base, "../queue/rotational")); ok {
		return media, "sysfs_parent_rotational"
	}
	slaves, _ := filepath.Glob(filepath.Join(base, "slaves/*/queue/rotational"))
	if len(slaves) > 0 {
		agreed := ""
		for _, sp := range slaves {
			m, ok := readRotationalFlag(sp)
			if !ok {
				agreed = ""
				break
			}
			if agreed == "" {
				agreed = m
			} else if agreed != m {
				return "unknown", "mixed_backing_devices"
			}
		}
		if agreed != "" {
			return agreed, "sysfs_slaves_rotational"
		}
	}
	return "unknown", "container_or_sysfs_unavailable"
}

func pathOverlaps(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return a == b || strings.HasPrefix(a+"/", b+"/") || strings.HasPrefix(b+"/", a+"/")
}

func (c *request) inspectBenchTargets() []benchTargetInfo {
	// 1. BULK_DIR target (default pool root, requires verified sentinel + active pool)
	bulkTarget := benchTargetInfo{
		Target:      "bulk",
		Configured:  true,
		Media:       "unknown",
		MediaReason: "not_inspected",
	}
	rfs, rerr := statPoolFS(bulk.Name())
	pfs, perr := statPoolFS(filepath.Join(bulk.Name(), "default"))
	p := c.one("select status,marker from pools where id='default'")
	sentinelOK := false
	if p != nil && p.s("status") == "active" {
		sentinelOK = poolSentinelMatches("default", p.s("marker"))
	}
	if rerr == nil && perr == nil {
		bulkTarget.HasFS = true
		bulkTarget.FSType = fsTypeName(pfs.fsType)
		bulkTarget.Free = pfs.free
		bulkTarget.Writable = max(int64(0), pfs.rawWritable)
		bulkTarget.Media, bulkTarget.MediaReason = detectBlockMedia(filepath.Join(bulk.Name(), "default"))
	}
	defaultMountStatus := evaluateLocalMount("default", sentinelOK, rerr == nil, rfs.dev, perr == nil, pfs.dev)
	switch {
	case defaultMountStatus == "mount_lost":
		bulkTarget.Status = "sentinel_error"
		bulkTarget.Reason = "mount_lost"
	case !sentinelOK:
		bulkTarget.Status = "sentinel_error"
		bulkTarget.Reason = "sentinel_mismatch"
	case rerr != nil || perr != nil:
		bulkTarget.Status = "invalid"
		bulkTarget.Reason = "stat_failed"
	case pfs.free < benchMinFree || pfs.rawWritable <= 0:
		bulkTarget.Status = "low_space"
		bulkTarget.Reason = "low_space"
	default:
		bulkTarget.Ready = true
		bulkTarget.Status = "ready"
		if pfs.dev != rfs.dev {
			bulkTarget.dir = filepath.Join(bulk.Name(), "default")
		} else {
			bulkTarget.dir = bulk.Name()
		}
		bulkTarget.expectedDev = pfs.dev
		bulkTarget.expectedMarker = p.s("marker")
	}

	// 2. FAST_DIR target (strictly explicit FAST_DIR env only; NEVER impersonate DRIVE_STATE or guess path)
	fastTarget := benchTargetInfo{
		Target:      "fast",
		Configured:  false,
		Status:      "unconfigured",
		Reason:      "fast_dir_unset",
		Media:       "unknown",
		MediaReason: "unconfigured",
	}
	if raw := os.Getenv("FAST_DIR"); raw != "" {
		fastTarget.Configured = true
		fastTarget.Reason = ""
		if !filepath.IsAbs(raw) || raw == "/" {
			fastTarget.Status = "invalid"
			fastTarget.Reason = "invalid_path"
		} else if resolved, err := filepath.EvalSymlinks(raw); err != nil {
			fastTarget.Status = "invalid"
			fastTarget.Reason = "unreadable"
		} else if st, err := os.Stat(resolved); err != nil || !st.IsDir() {
			fastTarget.Status = "invalid"
			fastTarget.Reason = "not_dir"
		} else {
			overlap := ""
			if sd := resolvedStateDir(); sd != "" {
				if rsd, err := filepath.EvalSymlinks(sd); err == nil && pathOverlaps(resolved, rsd) {
					overlap = "overlap_state"
				}
			}
			if overlap == "" {
				if rbd, err := filepath.EvalSymlinks(bulk.Name()); err == nil && pathOverlaps(resolved, rbd) {
					overlap = "overlap_bulk"
				}
			}
			if overlap == "" {
				if bp := os.Getenv("DRIVE_BACKUP"); bp != "" {
					if rbk, err := filepath.EvalSymlinks(bp); err == nil && pathOverlaps(resolved, rbk) {
						overlap = "overlap_backup"
					}
				}
			}
			if overlap != "" {
				fastTarget.Status = "invalid"
				fastTarget.Reason = overlap
			} else if st.Mode().Perm()&0077 != 0 {
				fastTarget.Status = "invalid"
				fastTarget.Reason = "permissions"
			} else if ffs, ferr := statPoolFS(resolved); ferr != nil {
				fastTarget.Status = "invalid"
				fastTarget.Reason = "stat_failed"
			} else {
				fastTarget.HasFS = true
				fastTarget.FSType = fsTypeName(ffs.fsType)
				fastTarget.Free = ffs.free
				fastTarget.Writable = max(int64(0), ffs.rawWritable)
				fastTarget.Media, fastTarget.MediaReason = detectBlockMedia(resolved)
				// Compare with the verified default pool, which may be a separate mount.
				if bulkTarget.HasFS && sentinelOK && defaultMountStatus != "mount_lost" {
					same := ffs.dev == pfs.dev
					fastTarget.SameFSAsBulk = &same
				}
				if ffs.free < benchMinFree || ffs.rawWritable <= 0 {
					fastTarget.Status = "low_space"
					fastTarget.Reason = "low_space"
				} else {
					fastTarget.Ready = true
					fastTarget.Status = "ready"
					fastTarget.dir = resolved
				}
			}
		}
	}

	return []benchTargetInfo{fastTarget, bulkTarget}
}

func isValidHardwareProfileID(pid string) bool {
	return pid == profileTarget2C8G || pid == profileConservative
}

func hardwareProfileSpec(pid string) M {
	if pid == profileTarget2C8G {
		return M{
			"id":                   profileTarget2C8G,
			"hddIopsBudget":        int64(85),
			"maxConcurrentStreams": int64(8),
			"smallFilePackMiB":     int64(4),
			"workers":              int64(1),
			"transcodeDefault":     false,
		}
	}
	return M{
		"id":                   profileConservative,
		"hddIopsBudget":        int64(85),
		"maxConcurrentStreams": int64(4),
		"smallFilePackMiB":     int64(4),
		"workers":              int64(1),
		"transcodeDefault":     false,
	}
}

func allHardwareProfiles() []M {
	return []M{
		hardwareProfileSpec(profileTarget2C8G),
		hardwareProfileSpec(profileConservative),
	}
}

func recommendHardwareProfile(cpu int, memTotal int64, targets []benchTargetInfo, snap *benchRunState) M {
	var bulkTarget benchTargetInfo
	for _, t := range targets {
		if t.Target == "bulk" {
			bulkTarget = t
		}
	}
	out := func(pid, basis, reason string) M {
		spec := hardwareProfileSpec(pid)
		spec["profileId"] = pid
		spec["basis"] = basis
		spec["reason"] = reason
		return spec
	}
	if snap != nil {
		switch snap.status {
		case "failed":
			if snap.errorCode == "timeout" {
				return out(profileConservative, "conservative_fallback", "benchmark_timeout")
			}
			return out(profileConservative, "conservative_fallback", "benchmark_failed")
		case "cancelled":
			return out(profileConservative, "conservative_fallback", "benchmark_cancelled")
		case "completed":
			bulkDone := false
			for _, r := range snap.results {
				if r.Target == "bulk" && r.Status == "completed" {
					bulkDone = true
				}
			}
			if !bulkDone {
				return out(profileConservative, "conservative_fallback", "bulk_not_benchmarked")
			}
			if cpu >= 2 && (memTotal == 0 || memTotal >= int64(4<<30)) {
				return out(profileTarget2C8G, "benchmark", "benchmark_matched_target_tier")
			}
			return out(profileConservative, "conservative_fallback", "below_target_host_spec")
		}
	}
	// Benchmark idle/running/skipped: recommend from detection only when spec & media are known.
	if cpu >= 2 && memTotal >= int64(6<<30) && bulkTarget.Ready && (bulkTarget.Media == "hdd" || bulkTarget.Media == "ssd") {
		return out(profileTarget2C8G, "detection_skip", "detected_target_spec_unbenchmarked")
	}
	return out(profileConservative, "conservative_fallback", "unbenchmarked_or_unknown_media")
}

func benchSnapshotLocked() M {
	resList := make([]M, 0, len(benchState.results))
	for _, r := range benchState.results {
		resList = append(resList, r.toMap())
	}
	m := M{
		"status":                benchState.status,
		"scope":                 benchState.scope,
		"timeoutSeconds":        int64(benchTimeout / time.Second),
		"targetSeconds":         int64((benchStageDur * 6) / time.Second),
		"scratchLimitMiB":       benchFileSize / (1 << 20),
		"scratchFileMiB":        benchFileSize / (1 << 20),
		"cumulativeWriteCapped": false,
		"results":               resList,
	}
	if benchState.runID != "" {
		m["runId"] = benchState.runID
	}
	if benchState.startedAt != "" {
		m["startedAt"] = benchState.startedAt
	}
	if benchState.finishedAt != "" {
		m["finishedAt"] = benchState.finishedAt
	}
	if benchState.errorCode != "" {
		m["errorCode"] = benchState.errorCode
	}
	if benchState.errMsg != "" {
		m["error"] = benchState.errMsg
	}
	return m
}

func (c *request) hardwareRuntimeEffect() M {
	perf := c.settings("performance")
	stor := c.settings("storage")
	med := c.settings("media")
	return M{
		"enforced": M{
			"workers":          perf.n("workers"),
			"smallFilePackMiB": stor.n("packMiB"),
			"transcode":        med.b("transcode"),
		},
		"recordedOnly":        []string{"hddIopsBudget", "maxConcurrentStreams"},
		"iopsSchedulerActive": false,
		"streamLimiterActive": false,
	}
}

func (c *request) hardwareProfileView(selectedID string, benchSkipped bool) M {
	memTotal, memAvail, memSource := readMemInfo()
	cpu := readCPUCount()
	targets := c.inspectBenchTargets()
	targetMaps := make([]M, 0, len(targets))
	for _, t := range targets {
		targetMaps = append(targetMaps, t.toMap())
	}

	benchMu.Lock()
	snapCopy := *benchState
	snapCopy.results = append([]benchTargetResult(nil), benchState.results...)
	benchMap := benchSnapshotLocked()
	benchMu.Unlock()

	rec := recommendHardwareProfile(cpu, memTotal, targets, &snapCopy)
	det := M{
		"cpu":          cpu,
		"os":           runtime.GOOS,
		"arch":         runtime.GOARCH,
		"memorySource": memSource,
	}
	if memTotal > 0 {
		det["memoryTotal"] = memTotal
		det["memoryAvailable"] = memAvail
	} else {
		det["memoryTotal"] = nil
		det["memoryAvailable"] = nil
	}

	out := M{
		"detection":     det,
		"targets":       targetMaps,
		"benchmark":     benchMap,
		"profiles":      allHardwareProfiles(),
		"recommended":   rec,
		"runtimeEffect": c.hardwareRuntimeEffect(),
		"benchSkipped":  benchSkipped,
	}
	if isValidHardwareProfileID(selectedID) {
		out["selectedProfile"] = selectedID
	}
	if perf := c.settings("performance"); perf != nil {
		if applied, ok := perf["hardwareProfile"].(map[string]any); ok {
			out["applied"] = applied
		}
	}
	return out
}

func cancelActiveBenchmark(scope string) M {
	benchMu.Lock()
	if benchState.status == "running" && (scope == "" || benchState.scope == scope) && benchState.cancel != nil {
		cancel := benchState.cancel
		done := benchState.done
		benchMu.Unlock()
		cancel()
		if done != nil {
			<-done
		}
		benchMu.Lock()
	}
	snap := benchSnapshotLocked()
	benchMu.Unlock()
	return snap
}

func (c *request) startHardwareBenchmark(scope string) M {
	targets := c.inspectBenchTargets()
	runnable := make([]benchTargetInfo, 0, len(targets))
	initialResults := make([]benchTargetResult, 0, len(targets))
	for _, t := range targets {
		if t.Ready && t.dir != "" {
			runnable = append(runnable, t)
			initialResults = append(initialResults, benchTargetResult{
				Target:      t.Target,
				Status:      "pending",
				Media:       t.Media,
				MediaReason: t.MediaReason,
				FSType:      t.FSType,
				CleanupOK:   true,
			})
		} else {
			initialResults = append(initialResults, benchTargetResult{
				Target:      t.Target,
				Status:      "skipped",
				Reason:      fallback(t.Reason, t.Status),
				Media:       t.Media,
				MediaReason: t.MediaReason,
				FSType:      t.FSType,
				CleanupOK:   true,
			})
		}
	}
	if len(runnable) == 0 {
		fail(503, "no_runnable_target", "没有通过前置核验的可测速存储目录（请先核查默认存储池哨兵与剩余空间）")
	}

	benchMu.Lock()
	if benchState.status == "running" {
		benchMu.Unlock()
		fail(409, "benchmark_running", "已有磁盘基准测试正在运行，请等待完成或先取消")
	}
	runID := id()
	ctx, cancel := context.WithTimeout(context.Background(), benchTimeout)
	done := make(chan struct{})
	benchState = &benchRunState{
		runID:     runID,
		status:    "running",
		scope:     scope,
		startedAt: time.Now().UTC().Format(time.RFC3339),
		results:   initialResults,
		cancel:    cancel,
		done:      done,
	}
	snap := benchSnapshotLocked()
	benchMu.Unlock()

	go func() {
		defer func() {
			cancel()
			close(done)
		}()
		var finalErrCode, finalErrMsg string
		finalStatus := "completed"
		for _, target := range runnable {
			if ctx.Err() != nil {
				if ctx.Err() == context.DeadlineExceeded {
					finalStatus, finalErrCode, finalErrMsg = "failed", "timeout", "基准测试超过 180 秒上限，已中止并回退保守默认值"
				} else {
					finalStatus, finalErrCode, finalErrMsg = "cancelled", "cancelled", "基准测试已取消"
				}
				break
			}
			updateTarget := func(fn func(*benchTargetResult)) {
				benchMu.Lock()
				if benchState.runID == runID {
					for idx := range benchState.results {
						if benchState.results[idx].Target == target.Target {
							fn(&benchState.results[idx])
							break
						}
					}
				}
				benchMu.Unlock()
			}
			updateTarget(func(r *benchTargetResult) {
				r.Status = "running"
				r.Stage = "prepare"
			})
			res, err := runDiskBenchTarget(ctx, target, runID, func(stage string) {
				updateTarget(func(r *benchTargetResult) {
					r.Stage = stage
				})
			})
			updateTarget(func(r *benchTargetResult) {
				*r = res
			})
			if err != nil {
				if ctx.Err() == context.DeadlineExceeded {
					finalStatus, finalErrCode, finalErrMsg = "failed", "timeout", "基准测试超过 180 秒上限，已中止并回退保守默认值"
				} else if ctx.Err() != nil {
					finalStatus, finalErrCode, finalErrMsg = "cancelled", "cancelled", "基准测试已取消"
				} else {
					finalStatus, finalErrCode, finalErrMsg = "failed", "io_error", "磁盘基准测试失败，已清理临时文件并建议采用保守默认值"
				}
				break
			}
		}
		benchMu.Lock()
		if benchState.runID == runID {
			for idx := range benchState.results {
				if benchState.results[idx].Status == "pending" || benchState.results[idx].Status == "running" {
					if finalStatus == "cancelled" {
						benchState.results[idx].Status = "cancelled"
					} else {
						benchState.results[idx].Status = "failed"
					}
					benchState.results[idx].Stage = ""
					benchState.results[idx].Reason = finalErrCode
				}
			}
			benchState.status = finalStatus
			benchState.errorCode = finalErrCode
			benchState.errMsg = finalErrMsg
			benchState.finishedAt = time.Now().UTC().Format(time.RFC3339)
			benchState.cancel = nil
		}
		benchMu.Unlock()
	}()

	targetMaps := make([]M, 0, len(targets))
	for _, t := range targets {
		targetMaps = append(targetMaps, t.toMap())
	}
	memTotal, _, _ := readMemInfo()
	c.status = 202
	return M{
		"benchmark":   snap,
		"targets":     targetMaps,
		"recommended": recommendHardwareProfile(readCPUCount(), memTotal, targets, &benchRunState{status: "running"}),
	}
}

func executeDiskBenchTarget(ctx context.Context, target benchTargetInfo, runID string, onStage func(string)) (res benchTargetResult, err error) {
	started := time.Now()
	res = benchTargetResult{
		Target:      target.Target,
		Status:      "failed",
		Media:       target.Media,
		MediaReason: target.MediaReason,
		FSType:      target.FSType,
		CleanupOK:   true,
	}
	if target.Target == "bulk" && target.expectedMarker != "" {
		if !poolSentinelMatches("default", target.expectedMarker) {
			res.Reason = "sentinel_mismatch"
			return res, fmt.Errorf("default pool sentinel unavailable")
		}
		if curFS, err := statPoolFS(target.dir); err != nil || (target.expectedDev != 0 && curFS.dev != target.expectedDev) {
			res.Reason = "mount_lost"
			return res, fmt.Errorf("default pool mount changed")
		}
	}
	root, err := os.OpenRoot(target.dir)
	if err != nil {
		res.Reason = "open_root_failed"
		return res, err
	}
	defer root.Close()

	createdBenchDir := false
	if mkErr := root.Mkdir(".bench", 0700); mkErr == nil {
		createdBenchDir = true
	} else if !os.IsExist(mkErr) {
		res.Reason = "mkdir_bench_failed"
		return res, mkErr
	}
	info, err := root.Lstat(".bench")
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		res.Reason = "invalid_bench_dir"
		return res, fmt.Errorf("invalid .bench dir")
	}

	relFile := ".bench/run-" + runID + ".tmp"
	f, err := root.OpenFile(relFile, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		if createdBenchDir {
			_ = root.Remove(".bench")
		}
		res.Reason = "create_scratch_failed"
		return res, err
	}
	defer func() {
		if onStage != nil {
			onStage("cleanup")
		}
		_ = f.Close()
		rmErr := root.Remove(relFile)
		res.CleanupOK = rmErr == nil || os.IsNotExist(rmErr)
		// Only remove .bench if THIS run created it; never remove a pre-existing .bench dir or unrelated files.
		if createdBenchDir {
			_ = root.Remove(".bench")
		}
		res.DurationMs = time.Since(started).Milliseconds()
	}()

	fileSz := benchFileSize
	if fileSz < benchSeq4MBlockBytes {
		fileSz = benchSeq4MBlockBytes
	}
	stageDur := benchStageDur
	if stageDur <= 0 {
		stageDur = benchStageDefault
	}

	// Prepare bounded scratch file (deterministic non-zero pattern, never exceeds fileSz).
	buf4m := make([]byte, benchSeq4MBlockBytes)
	for i := range buf4m {
		buf4m[i] = byte((i*31 + 17) & 0xff)
	}
	for off := int64(0); off < fileSz; off += int64(len(buf4m)) {
		if ctx.Err() != nil {
			res.Status = "cancelled"
			res.Reason = "cancelled"
			return res, ctx.Err()
		}
		chunk := buf4m
		if rem := fileSz - off; rem < int64(len(chunk)) {
			chunk = chunk[:rem]
		}
		if _, err := f.WriteAt(chunk, off); err != nil {
			res.Reason = "prepare_write_failed"
			return res, err
		}
	}
	if err := f.Sync(); err != nil {
		res.Reason = "prepare_sync_failed"
		return res, err
	}

	// Stage 1: 4 KiB random write + read
	if onStage != nil {
		onStage("rand4k")
	}
	buf4k := make([]byte, benchRandBlockBytes)
	copy(buf4k, buf4m[:benchRandBlockBytes])
	blocks4k := uint64(fileSz / benchRandBlockBytes)
	rng := uint64(0x9e3779b97f4a7c15)
	nextOff4k := func() int64 {
		rng = rng*6364136223846793005 + 1442695040888963407
		return int64((rng>>16)%blocks4k) * benchRandBlockBytes
	}
	t0 := time.Now()
	var ops int64
	for time.Since(t0) < stageDur {
		if ctx.Err() != nil {
			res.Status = "cancelled"
			res.Reason = "cancelled"
			return res, ctx.Err()
		}
		if _, err := f.WriteAt(buf4k, nextOff4k()); err != nil {
			res.Reason = "rand4k_write_failed"
			return res, err
		}
		ops++
		if ops%benchRandSyncEveryOps == 0 {
			if err := f.Sync(); err != nil {
				res.Reason = "rand4k_sync_failed"
				return res, err
			}
		}
	}
	if err := f.Sync(); err != nil {
		res.Reason = "rand4k_sync_failed"
		return res, err
	}
	if el := time.Since(t0).Seconds(); el > 0 {
		res.Rand4kWriteIOPS = round1(float64(ops) / el)
	}

	t0 = time.Now()
	ops = 0
	for time.Since(t0) < stageDur {
		if ctx.Err() != nil {
			res.Status = "cancelled"
			res.Reason = "cancelled"
			return res, ctx.Err()
		}
		if _, err := f.ReadAt(buf4k, nextOff4k()); err != nil {
			res.Reason = "rand4k_read_failed"
			return res, err
		}
		ops++
	}
	if el := time.Since(t0).Seconds(); el > 0 {
		res.Rand4kReadIOPS = round1(float64(ops) / el)
	}

	// Helper for sequential write/read stages (1 MiB and 4 MiB)
	runSeq := func(stage string, blockBytes int) (float64, float64, error) {
		if onStage != nil {
			onStage(stage)
		}
		buf := buf4m[:blockBytes]
		readBuf := make([]byte, blockBytes)
		wStart := time.Now()
		var wBytes int64
		var off int64
		for time.Since(wStart) < stageDur {
			if ctx.Err() != nil {
				return 0, 0, ctx.Err()
			}
			if off+int64(blockBytes) > fileSz {
				off = 0
				if err := f.Sync(); err != nil {
					return 0, 0, err
				}
			}
			if _, err := f.WriteAt(buf, off); err != nil {
				return 0, 0, err
			}
			off += int64(blockBytes)
			wBytes += int64(blockBytes)
		}
		if err := f.Sync(); err != nil {
			return 0, 0, err
		}
		wMBs := 0.0
		if el := time.Since(wStart).Seconds(); el > 0 {
			wMBs = round1((float64(wBytes) / (1 << 20)) / el)
		}

		rStart := time.Now()
		var rBytes int64
		off = 0
		for time.Since(rStart) < stageDur {
			if ctx.Err() != nil {
				return 0, 0, ctx.Err()
			}
			if off+int64(blockBytes) > fileSz {
				off = 0
			}
			if _, err := f.ReadAt(readBuf, off); err != nil {
				return 0, 0, err
			}
			off += int64(blockBytes)
			rBytes += int64(blockBytes)
		}
		rMBs := 0.0
		if el := time.Since(rStart).Seconds(); el > 0 {
			rMBs = round1((float64(rBytes) / (1 << 20)) / el)
		}
		return wMBs, rMBs, nil
	}

	w1m, r1m, err := runSeq("seq1m", benchSeq1MBlockBytes)
	if err != nil {
		if ctx.Err() != nil {
			res.Status = "cancelled"
			res.Reason = "cancelled"
		} else {
			res.Reason = "seq1m_failed"
		}
		return res, err
	}
	res.Seq1mWriteMBs, res.Seq1mReadMBs = w1m, r1m

	w4m, r4m, err := runSeq("seq4m", benchSeq4MBlockBytes)
	if err != nil {
		if ctx.Err() != nil {
			res.Status = "cancelled"
			res.Reason = "cancelled"
		} else {
			res.Reason = "seq4m_failed"
		}
		return res, err
	}
	res.Seq4mWriteMBs, res.Seq4mReadMBs = w4m, r4m

	res.Status = "completed"
	res.Stage = ""
	res.Reason = ""
	return res, nil
}

func (c *request) buildAppliedHardwareProfile(profileID string, benchSkipped bool) M {
	memTotal, _, memSource := readMemInfo()
	cpu := readCPUCount()
	targets := c.inspectBenchTargets()

	benchMu.Lock()
	snapCopy := *benchState
	snapCopy.results = append([]benchTargetResult(nil), benchState.results...)
	benchMap := benchSnapshotLocked()
	benchMu.Unlock()

	rec := recommendHardwareProfile(cpu, memTotal, targets, &snapCopy)
	chosen := profileID
	if !isValidHardwareProfileID(chosen) {
		chosen = rec.s("profileId")
	}
	spec := hardwareProfileSpec(chosen)
	source := "conservative_fallback"
	switch {
	case snapCopy.status == "completed":
		source = "benchmark"
	case snapCopy.status == "failed" || snapCopy.status == "cancelled":
		source = "conservative_fallback"
	case benchSkipped:
		if chosen == profileTarget2C8G {
			source = "detected_skip"
		} else {
			source = "skipped_conservative"
		}
	case chosen == profileTarget2C8G:
		source = "detected_skip"
	}
	targetSummaries := make([]M, 0, len(targets))
	for _, t := range targets {
		targetSummaries = append(targetSummaries, t.toMap())
	}
	out := M{
		"profileId":            chosen,
		"source":               source,
		"recommendedId":        rec.s("profileId"),
		"recommendedReason":    rec.s("reason"),
		"hddIopsBudget":        spec.n("hddIopsBudget"),
		"maxConcurrentStreams": spec.n("maxConcurrentStreams"),
		"smallFilePackMiB":     spec.n("smallFilePackMiB"),
		"workers":              spec.n("workers"),
		"transcodeDefault":     spec.b("transcodeDefault"),
		"cpu":                  cpu,
		"memorySource":         memSource,
		"targets":              targetSummaries,
		"benchmarkStatus":      snapCopy.status,
		"appliedAt":            time.Now().UTC().Format(time.RFC3339),
	}
	if memTotal > 0 {
		out["memoryTotal"] = memTotal
	} else {
		out["memoryTotal"] = nil
	}
	if snapCopy.status == "completed" {
		out["benchmarkResults"] = benchMap["results"]
		out["benchmarkedAt"] = snapCopy.finishedAt
	}
	return out
}

func (c *request) applyHardwareProfileSetting(profileID string, benchSkipped, restoreDefaults bool, hasVersion bool, version int64) M {
	if !isValidHardwareProfileID(profileID) {
		bad()
	}
	applied := c.buildAppliedHardwareProfile(profileID, benchSkipped)
	vals := c.settings("performance")
	vals["hardwareProfile"] = applied
	restoredSections := []string{}
	if restoreDefaults {
		vals["workers"] = applied.n("workers")
		restoredSections = append(restoredSections, "performance")
	}
	if !hasVersion {
		version = c.one("select version from settings where section='performance'").n("version")
	}
	saved := c.save("performance", vals, version)
	if restoreDefaults {
		// Only update already-existing runtime consumers (storage.packMiB, media.transcode) and record each changed section in settings history.
		if stor := c.settings("storage"); stor != nil && stor.n("packMiB") != applied.n("smallFilePackMiB") {
			stor["packMiB"] = applied.n("smallFilePackMiB")
			storVer := c.one("select version from settings where section='storage'").n("version")
			c.save("storage", stor, storVer)
			restoredSections = append(restoredSections, "storage")
		}
		if med := c.settings("media"); med != nil && med.b("transcode") != applied.b("transcodeDefault") {
			med["transcode"] = applied.b("transcodeDefault")
			medVer := c.one("select version from settings where section='media'").n("version")
			c.save("media", med, medVer)
			restoredSections = append(restoredSections, "media")
		}
	}
	saved["restoredSections"] = restoredSections
	saved["runtimeEffect"] = c.hardwareRuntimeEffect()
	return saved
}
