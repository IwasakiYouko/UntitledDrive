// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestMediaCacheCrossProcessHolderHelper is re-executed in an independent OS child
// process by TestMediaCacheCrossProcessInUseClearSkip to hold LOCK_SH on synthetic
// cache files via production openDerivativeShared, then release and exit gracefully
// on stdin EOF (never requiring SIGKILL).
func TestMediaCacheCrossProcessHolderHelper(t *testing.T) {
	raw := os.Getenv("DRIVE_TEST_CACHE_HOLDER_FILES")
	if raw == "" {
		return
	}
	held := make([]*os.File, 0, 2)
	defer func() {
		for _, f := range held {
			_ = f.Close()
		}
	}()
	for _, line := range strings.Split(raw, "\n") {
		p := strings.TrimSpace(line)
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) {
			t.Fatalf("holder path must be absolute: %q", p)
		}
		f, err := openDerivativeShared(p)
		if err != nil {
			t.Fatalf("child openDerivativeShared(%s): %v", p, err)
		}
		held = append(held, f)
	}
	if len(held) == 0 {
		t.Fatal("child holder received no target files")
	}

	if _, err := os.Stdout.WriteString(fmt.Sprintf("READY %d\n", os.Getpid())); err != nil {
		t.Fatalf("child write READY: %v", err)
	}

	eofCh := make(chan struct{})
	go func() {
		_, _ = io.ReadAll(os.Stdin)
		close(eofCh)
	}()
	select {
	case <-eofCh:
	case <-time.After(15 * time.Second):
		t.Fatal("child holder timed out waiting for graceful release signal")
	}

	// Confirm every held file remained readable right up to release.
	for _, f := range held {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			t.Fatalf("child seek held file %s: %v", f.Name(), err)
		}
		buf := make([]byte, 16)
		if n, err := f.Read(buf); err != nil || n == 0 {
			t.Fatalf("child read held file %s failed: n=%d err=%v", f.Name(), n, err)
		}
	}
}

func TestMediaCacheCrossProcessInUseClearSkip(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	superCookie := seedUserSession(d, "mc-xproc-sup", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// Seed synthetic cache files strictly inside the test's isolated temp derivatives directory.
	derivDir := ensureDefaultDerivativesDir()
	busyMP4Name := digest("xproc-busy-mp4") + ".mp4"
	busyHLSStem := digest("xproc-busy-hls")
	busyM3U8Name := busyHLSStem + ".m3u8"
	busyTSName := busyHLSStem + ".ts"
	idleMP4Name := digest("xproc-idle-mp4") + ".mp4"

	busyMP4Path := filepath.Join(derivDir, busyMP4Name)
	busyM3U8Path := filepath.Join(derivDir, busyM3U8Name)
	busyTSPath := filepath.Join(derivDir, busyTSName)
	idleMP4Path := filepath.Join(derivDir, idleMP4Name)

	busyMP4Data := bytes.Repeat([]byte("XPROC-MP4-DATA--"), 32)  // 512 B
	busyM3U8Data := []byte("#EXTM3U\n#EXTINF:6.0,\nstream.ts\n#EXT-X-ENDLIST\n")
	busyTSData := bytes.Repeat([]byte("XPROC-HLS-TS----"), 32)   // 512 B
	idleMP4Data := bytes.Repeat([]byte("XPROC-IDLE-MP4--"), 16)  // 256 B

	for _, f := range []struct {
		path string
		data []byte
	}{
		{busyMP4Path, busyMP4Data},
		{busyM3U8Path, busyM3U8Data},
		{busyTSPath, busyTSData},
		{idleMP4Path, idleMP4Data},
	} {
		if err := os.WriteFile(f.path, f.data, 0600); err != nil {
			t.Fatalf("write synthetic cache %s: %v", f.path, err)
		}
	}

	// Ensure parent process has zero in-process refcounts for these files:
	// skip protection must come strictly from the independent child process's flock(LOCK_SH).
	for _, name := range []string{busyMP4Name, busyM3U8Name, busyTSName, idleMP4Name} {
		if isDerivativeActive(name) {
			t.Fatalf("parent process must not hold in-process refcount for %s", name)
		}
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestMediaCacheCrossProcessHolderHelper$")
	cmd.Env = []string{
		"PATH=/usr/bin:/bin",
		"LC_ALL=C",
		"DRIVE_TEST_CACHE_HOLDER_FILES=" + strings.Join([]string{busyMP4Path, busyTSPath}, "\n"),
	}
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("child stdin pipe: %v", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("child stdout pipe: %v", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatalf("child stderr pipe: %v", err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatalf("start child holder process: %v", err)
	}

	readyCh := make(chan string, 1)
	var outMu sync.Mutex
	var stdoutLines []string
	var stderrText string
	var ioWG sync.WaitGroup
	ioWG.Add(2)
	go func() {
		defer ioWG.Done()
		sc := bufio.NewScanner(stdoutPipe)
		sentReady := false
		for sc.Scan() {
			ln := sc.Text()
			outMu.Lock()
			stdoutLines = append(stdoutLines, ln)
			outMu.Unlock()
			if !sentReady && strings.HasPrefix(ln, "READY ") {
				sentReady = true
				readyCh <- ln
			}
		}
	}()
	go func() {
		defer ioWG.Done()
		b, _ := io.ReadAll(stderrPipe)
		outMu.Lock()
		stderrText = string(b)
		outMu.Unlock()
	}()

	waitCh := make(chan error, 1)
	go func() {
		ioWG.Wait()
		waitCh <- cmd.Wait()
	}()

	readChildIO := func() (string, string) {
		outMu.Lock()
		defer outMu.Unlock()
		return strings.Join(stdoutLines, "\n"), stderrText
	}

	var closeStdinOnce sync.Once
	var waitOnce sync.Once
	var childWaitErr error
	var childWaitTimedOut bool
	releaseAndWaitChild := func() (error, bool) {
		closeStdinOnce.Do(func() {
			_ = stdinPipe.Close()
		})
		waitOnce.Do(func() {
			select {
			case childWaitErr = <-waitCh:
			case <-time.After(10 * time.Second):
				childWaitTimedOut = true
				if cmd.Process != nil {
					_ = cmd.Process.Signal(syscall.SIGTERM)
				}
				select {
				case childWaitErr = <-waitCh:
				case <-time.After(3 * time.Second):
				}
			}
		})
		return childWaitErr, childWaitTimedOut
	}
	t.Cleanup(func() {
		_, _ = releaseAndWaitChild()
	})

	var readyLine string
	select {
	case readyLine = <-readyCh:
	case werr := <-waitCh:
		waitOnce.Do(func() { childWaitErr = werr })
		out, errOut := readChildIO()
		t.Fatalf("child holder exited before READY (err=%v): stdout=%q stderr=%q", werr, out, errOut)
	case <-time.After(10 * time.Second):
		out, errOut := readChildIO()
		t.Fatalf("timed out waiting for child holder READY; stdout=%q stderr=%q", out, errOut)
	}

	var childPID int
	if _, err := fmt.Sscanf(readyLine, "READY %d", &childPID); err != nil || childPID <= 0 || childPID == os.Getpid() {
		t.Fatalf("expected independent child PID != parent (%d), got readyLine=%q pid=%d err=%v", os.Getpid(), readyLine, childPID, err)
	}

	// 1. Trigger admin media cache clear while independent process holds busyMP4 & busyTS:
	//    idleMP4 must be removed, while busyMP4 + paired busyM3U8/busyTS (3 files) must be skipped and remain readable.
	rec1 := callDrive("POST", "/api/v1/admin/media/cache/clear", superCookie, strings.NewReader(`{"category":"all"}`), jsonHdr)
	if rec1.Code != 200 {
		t.Fatalf("clear #1 expected 200, got %d %s", rec1.Code, rec1.Body.String())
	}
	clr1 := decodeJSON(t, rec1)
	if clr1.s("status") != "partial" || clr1.n("removedFiles") != 1 || clr1.n("removedBytes") != int64(len(idleMP4Data)) || clr1.n("skippedInUse") != 3 {
		t.Fatalf("clear #1 expected partial (removedFiles=1, removedBytes=%d, skippedInUse=3), got %v", len(idleMP4Data), clr1)
	}
	if _, err := os.Stat(idleMP4Path); !os.IsNotExist(err) {
		t.Fatalf("idle cache file %s should be removed during clear #1, err=%v", idleMP4Path, err)
	}
	for _, keep := range []struct {
		path string
		want []byte
	}{
		{busyMP4Path, busyMP4Data},
		{busyM3U8Path, busyM3U8Data},
		{busyTSPath, busyTSData},
	} {
		got, err := os.ReadFile(keep.path)
		if err != nil {
			t.Fatalf("cross-process held cache file %s must remain readable and not deleted: %v", keep.path, err)
		}
		if !bytes.Equal(got, keep.want) {
			t.Fatalf("cross-process held cache file %s content changed: got %d bytes want %d", keep.path, len(got), len(keep.want))
		}
	}
	keptBytes := int64(len(busyMP4Data) + len(busyM3U8Data) + len(busyTSData))
	u1 := M(clr1["usage"].(map[string]any))
	if u1.n("totalFiles") != 3 || u1.n("totalBytes") != keptBytes {
		t.Fatalf("clear #1 usage mismatch (want 3 files / %d bytes): %v", keptBytes, u1)
	}

	// 2. Gracefully signal child process to release locks and exit cleanly (no SIGKILL).
	werr, timedOut := releaseAndWaitChild()
	if timedOut || werr != nil {
		out, errOut := readChildIO()
		t.Fatalf("child holder did not exit cleanly (timedOut=%v err=%v): stdout=%q stderr=%q", timedOut, werr, out, errOut)
	}

	// 3. Second cache clear after release must reclaim all 3 previously held files cleanly.
	rec2 := callDrive("POST", "/api/v1/admin/media/cache/clear", superCookie, strings.NewReader(`{"category":"all"}`), jsonHdr)
	if rec2.Code != 200 {
		t.Fatalf("clear #2 expected 200, got %d %s", rec2.Code, rec2.Body.String())
	}
	clr2 := decodeJSON(t, rec2)
	if clr2.s("status") != "completed" || clr2.n("removedFiles") != 3 || clr2.n("removedBytes") != keptBytes || clr2.n("skippedInUse") != 0 {
		t.Fatalf("clear #2 after release expected completed (removedFiles=3, removedBytes=%d, skippedInUse=0), got %v", keptBytes, clr2)
	}
	for _, gone := range []string{busyMP4Path, busyM3U8Path, busyTSPath} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("released cache file %s should be reclaimed by clear #2, err=%v", gone, err)
		}
	}
	u2 := M(clr2["usage"].(map[string]any))
	if u2.n("totalFiles") != 0 || u2.n("totalBytes") != 0 {
		t.Fatalf("clear #2 expected empty cache usage, got %v", u2)
	}
}
