// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultAppLogMaxFileBytes  int64 = 100 << 20 // OBS-02: rotate at 100 MB per file
	defaultAppLogMaxTotalBytes int64 = 3 << 30   // OBS-02: keep total application logs <= 3 GB
	maxAppLogPathBytes               = 256
)

type appLogRecord struct {
	Time       string `json:"time"`
	Level      string `json:"level"`
	RequestID  string `json:"request_id"`
	UID        string `json:"uid"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	Status     int    `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	Result     string `json:"result"`
}

type appLogWriter struct {
	mu            sync.Mutex
	dir           string
	file          *os.File
	size          int64
	maxFileBytes  int64
	maxTotalBytes int64
	seq           uint64
}

var defaultAppLog = &appLogWriter{
	maxFileBytes:  defaultAppLogMaxFileBytes,
	maxTotalBytes: defaultAppLogMaxTotalBytes,
}

func newRequestID() string {
	s := id()
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func newAppLogWriter(dir string, maxFileBytes, maxTotalBytes int64) *appLogWriter {
	if maxFileBytes <= 0 {
		maxFileBytes = defaultAppLogMaxFileBytes
	}
	if maxTotalBytes <= 0 {
		maxTotalBytes = defaultAppLogMaxTotalBytes
	}
	return &appLogWriter{
		dir:           dir,
		maxFileBytes:  maxFileBytes,
		maxTotalBytes: maxTotalBytes,
	}
}

func resolvedAppLogDir() string {
	sd := resolvedStateDir()
	if sd == "" {
		return ""
	}
	return filepath.Join(sd, "logs")
}

// sanitizeLogPath strips control characters and redacts bearer/share/invite/reset
// path tokens so OBS-02 structured logs never retain secrets, query strings,
// request bodies, file contents (GLB-05), or Accept-Language values (LANG-02.5).
func sanitizeLogPath(rawPath string) string {
	var b strings.Builder
	b.Grow(min(len(rawPath), maxAppLogPathBytes))
	for i := 0; i < len(rawPath) && b.Len() < maxAppLogPathBytes; i++ {
		ch := rawPath[i]
		if ch < 0x20 || ch == 0x7f {
			continue
		}
		b.WriteByte(ch)
	}
	p := b.String()
	if p == "" {
		return "/"
	}
	if p == "/d" || strings.HasPrefix(p, "/d/") {
		return "/d/[redacted]"
	}
	for _, prefix := range []string{"/api/v1/invite/", "/api/v1/reset/", "/api/v1/public/"} {
		if strings.HasPrefix(p, prefix) {
			rest := p[len(prefix):]
			if rest == "" {
				return p
			}
			if slash := strings.IndexByte(rest, '/'); slash >= 0 {
				return prefix + "[redacted]" + rest[slash:]
			}
			return prefix + "[redacted]"
		}
	}
	return p
}

func appLogLevelAndResult(status int) (string, string) {
	switch {
	case status >= 500:
		return "error", "server_error"
	case status >= 400:
		return "warn", "client_error"
	default:
		return "info", "ok"
	}
}

func recordAppLog(method, rawPath, reqID, uid string, status int, dur time.Duration) {
	dir := resolvedAppLogDir()
	if dir == "" {
		return
	}
	if status <= 0 {
		status = 200
	}
	ms := dur.Milliseconds()
	if ms < 0 {
		ms = 0
	}
	lvl, res := appLogLevelAndResult(status)
	rec := appLogRecord{
		Time:       time.Now().UTC().Format(time.RFC3339Nano),
		Level:      lvl,
		RequestID:  reqID,
		UID:        uid,
		Method:     method,
		Path:       sanitizeLogPath(rawPath),
		Status:     status,
		DurationMS: ms,
		Result:     res,
	}
	defaultAppLog.writeToDir(dir, rec)
}

func (w *appLogWriter) closeLocked() {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	w.size = 0
}

func (w *appLogWriter) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closeLocked()
}

func (w *appLogWriter) WriteRecord(rec appLogRecord) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writeLocked(w.dir, rec)
}

func (w *appLogWriter) writeToDir(dir string, rec appLogRecord) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.writeLocked(dir, rec)
}

func (w *appLogWriter) ensureOpenLocked(dir string) error {
	if w.dir != dir {
		w.closeLocked()
		w.dir = dir
	}
	if w.file != nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	activePath := filepath.Join(dir, "app.log")
	f, err := os.OpenFile(activePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	w.file = f
	w.size = st.Size()
	return nil
}

func (w *appLogWriter) writeLocked(dir string, rec appLogRecord) error {
	if dir == "" {
		return nil
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	if err := w.ensureOpenLocked(dir); err != nil {
		return err
	}
	if w.size > 0 && w.size+int64(len(line)) > w.maxFileBytes {
		if err := w.rotateLocked(); err != nil {
			return err
		}
		if err := w.ensureOpenLocked(dir); err != nil {
			return err
		}
	}
	n, err := w.file.Write(line)
	if err != nil {
		w.closeLocked()
		return err
	}
	w.size += int64(n)
	w.enforceTotalCapLocked()
	return nil
}

func (w *appLogWriter) rotateLocked() error {
	w.closeLocked()
	activePath := filepath.Join(w.dir, "app.log")
	w.seq++
	rotName := fmt.Sprintf("app-%s-%06d.log", time.Now().UTC().Format("20060102T150405.000000000Z"), w.seq)
	rotPath := filepath.Join(w.dir, rotName)
	if err := os.Rename(activePath, rotPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	w.enforceTotalCapLocked()
	return nil
}

type rotatedLogEntry struct {
	name string
	size int64
}

func (w *appLogWriter) enforceTotalCapLocked() {
	if w.dir == "" || w.maxTotalBytes <= 0 {
		return
	}
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	var total int64
	var rotated []rotatedLogEntry
	for _, de := range entries {
		if !de.Type().IsRegular() {
			continue
		}
		name := de.Name()
		isActive := name == "app.log"
		isRotated := strings.HasPrefix(name, "app-") && strings.HasSuffix(name, ".log")
		if !isActive && !isRotated {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		sz := info.Size()
		total += sz
		if isRotated {
			rotated = append(rotated, rotatedLogEntry{name: name, size: sz})
		}
	}
	if total <= w.maxTotalBytes {
		return
	}
	// Rotated filenames are UTC-timestamped with a monotonic sequence, so lexicographical order is oldest-first.
	sort.Slice(rotated, func(i, j int) bool { return rotated[i].name < rotated[j].name })
	for _, r := range rotated {
		if total <= w.maxTotalBytes {
			break
		}
		if os.Remove(filepath.Join(w.dir, r.name)) == nil {
			total -= r.size
		}
	}
}
