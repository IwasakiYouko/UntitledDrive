// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestObs02StructuredAppLogRotationRedactionAndNoBodyLeak(t *testing.T) {
	// 1. Unit-verify rotation & total cap enforcement using tiny synthetic thresholds in TempDir.
	logDir := t.TempDir()
	// Place an unrelated non-log file in the same dir and confirm pruning never touches it.
	keepPath := filepath.Join(logDir, "unrelated.txt")
	if err := os.WriteFile(keepPath, []byte("keep-me"), 0600); err != nil {
		t.Fatalf("write keep file: %v", err)
	}
	w := newAppLogWriter(logDir, 420, 1200)
	defer w.Close()

	for i := 0; i < 18; i++ {
		err := w.WriteRecord(appLogRecord{
			Time:       time.Now().UTC().Format(time.RFC3339Nano),
			Level:      "info",
			RequestID:  newRequestID(),
			UID:        "u-log-rot",
			Method:     "GET",
			Path:       "/api/v1/files",
			Status:     200,
			DurationMS: int64(i),
			Result:     "ok",
		})
		if err != nil {
			t.Fatalf("WriteRecord #%d: %v", i, err)
		}
	}

	entries, err := os.ReadDir(logDir)
	if err != nil {
		t.Fatalf("ReadDir logDir: %v", err)
	}
	var totalLogBytes int64
	var activeCount, rotatedCount int
	for _, de := range entries {
		name := de.Name()
		if name == "unrelated.txt" {
			continue
		}
		info, err := de.Info()
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if info.Size() > 420 {
			t.Fatalf("log file %s size %d exceeds synthetic maxFileBytes 420", name, info.Size())
		}
		totalLogBytes += info.Size()
		if name == "app.log" {
			activeCount++
		} else if strings.HasPrefix(name, "app-") && strings.HasSuffix(name, ".log") {
			rotatedCount++
		}
	}
	if activeCount != 1 || rotatedCount < 1 {
		t.Fatalf("expected active app.log + >=1 rotated app-*.log, got active=%d rotated=%d", activeCount, rotatedCount)
	}
	if totalLogBytes > 1200 {
		t.Fatalf("total log bytes %d exceeds synthetic maxTotalBytes 1200", totalLogBytes)
	}
	if _, err := os.Stat(keepPath); err != nil {
		t.Fatalf("unrelated file must never be deleted by log rotation: %v", err)
	}

	// Verify sanitizeLogPath redacts secret tokens and control chars.
	cases := map[string]string{
		"/api/v1/invite/INVITE_SECRET_999":             "/api/v1/invite/[redacted]",
		"/api/v1/reset/RESET_SECRET_888":               "/api/v1/reset/[redacted]",
		"/api/v1/public/PUB_SECRET_777/download":       "/api/v1/public/[redacted]/download",
		"/d/DIRECT_SECRET_666/private-file.pdf":        "/d/[redacted]",
		"/api/v1/files\r\nInjected":                    "/api/v1/filesInjected",
	}
	for in, want := range cases {
		if got := sanitizeLogPath(in); got != want {
			t.Fatalf("sanitizeLogPath(%q) = %q, want %q", in, got, want)
		}
	}

	// 2. End-to-end HTTP integration through serve(): verify JSON schema in <stateDir>/logs/app.log,
	//    exact UID/status/result/duration_ms/request_id, and zero leakage of file contents, query strings,
	//    tokens, passwords, or Accept-Language (OBS-02 / GLB-05 / LANG-02.5).
	_, d := setupSharedDriveFixture(t)
	stateTmp := t.TempDir()
	t.Setenv("DRIVE_STATE", stateTmp)
	t.Cleanup(defaultAppLog.Close)
	if gotDir := resolvedAppLogDir(); gotDir != filepath.Join(stateTmp, "logs") {
		t.Fatalf("resolvedAppLogDir() = %q, want %q", gotDir, filepath.Join(stateTmp, "logs"))
	}
	cookie := seedUserSession(d, "u-obs02", "user", 64<<20)

	secretMarker := "OBS02_CONTENT_MARKER_NEVER_IN_LOG_987654321"
	body, ct := multipartBody(t, "", "secret-filename-marker.txt", []byte(secretMarker))
	upRec := callDrive("POST", "/api/v1/files?secretQuery=QUERY_SECRET_MARKER_123", cookie, body, map[string]string{
		"Content-Type":    ct,
		"Accept-Language": "ja-JP,en;q=0.8",
	})
	if upRec.Code != 200 {
		t.Fatalf("upload expected 200, got %d %s", upRec.Code, upRec.Body.String())
	}

	// Trigger a tokenized route (404) and confirm token is redacted and level=warn / result=client_error.
	tokRec := callDrive("GET", "/api/v1/invite/SUPER_SECRET_INVITE_TOKEN_XYZ?k=QUERY_SECRET_MARKER_456", "", nil, map[string]string{
		"Accept-Language": "en-US;q=0.9",
	})
	if tokRec.Code != 404 && tokRec.Code != 410 {
		t.Fatalf("invalid invite expected 404/410, got %d", tokRec.Code)
	}

	logPath := filepath.Join(resolvedAppLogDir(), "app.log")
	rawBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read %s: %v", logPath, err)
	}
	rawText := string(rawBytes)
	for _, forbidden := range []string{
		secretMarker,
		"secret-filename-marker.txt",
		"QUERY_SECRET_MARKER_123",
		"QUERY_SECRET_MARKER_456",
		"SUPER_SECRET_INVITE_TOKEN_XYZ",
		"ja-JP",
		"en-US",
	} {
		if strings.Contains(rawText, forbidden) {
			t.Fatalf("OBS-02/GLB-05 violation: app.log leaked %q", forbidden)
		}
	}

	lines := strings.Split(strings.TrimSpace(rawText), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected >=2 JSON log lines, got %d", len(lines))
	}
	var sawUpload, sawInvite bool
	for _, ln := range lines {
		var rec appLogRecord
		if err := json.Unmarshal([]byte(ln), &rec); err != nil {
			t.Fatalf("invalid JSON log line %q: %v", ln, err)
		}
		if rec.Time == "" || rec.RequestID == "" || rec.Path == "" || rec.Level == "" || rec.Result == "" {
			t.Fatalf("incomplete OBS-02 JSON record: %+v", rec)
		}
		if rec.Path == "/api/v1/files" && rec.Method == "POST" && rec.UID == "u-obs02" && rec.Status == 200 && rec.Level == "info" && rec.Result == "ok" {
			sawUpload = true
		}
		if rec.Path == "/api/v1/invite/[redacted]" && rec.UID == "" && rec.Level == "warn" && rec.Result == "client_error" {
			sawInvite = true
		}
	}
	if !sawUpload || !sawInvite {
		t.Fatalf("expected both upload and redacted-invite log records (sawUpload=%v sawInvite=%v) in:\n%s", sawUpload, sawInvite, rawText)
	}
}
