// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A recovery request has no state, trusted digest, offset or custody flag.
// Only the initial creator gets the declaration and expected whole digest.
type workerRequest struct {
	Create       bool
	Creation     createRequestInfo
	Restored     bool
	Blob         bool
	Peer         bool // A second metadata slot on the same simulated content volume.
	Total        int64
	Want         [32]byte
	Data, Tail   []byte
	Finish, Scan bool
	Stop         string
	FailStep     string
	FailReadSync bool
}
type workerResult struct {
	Generation, Offset int64
	Mode, Failure      string
	Receipt            string
	Steps              []string
}

func runWorker(t *testing.T) {
	var req workerRequest
	must(t, json.NewDecoder(os.Stdin).Decode(&req))
	var guard *handoff
	if epoch := os.Getenv("P0_EPOCH"); epoch != "" {
		lock := os.NewFile(3, "supervisor")
		defer lock.Close()
		guard = &handoff{lock: lock, writer: epoch, previous: os.Getenv("P0_PREVIOUS"), watch: -1}
		if guard.previous != "" {
			if syscall.SetNonblock(4, true) == nil {
				guard.watch, guard.original = 4, 5
			}
		}
	}
	metadata := "ssd"
	if req.Blob && req.Peer {
		metadata = "ssd-b"
	}
	e, err := openPair(".", metadata, req.Create && !req.Blob && !req.Creation.Retry && !req.Restored, guard)
	if err != nil {
		must(t, json.NewEncoder(os.Stdout).Encode(workerResult{Failure: err.Error()}))
		return
	}
	defer e.close()
	e.creation, e.restored = req.Creation, req.Restored
	if req.FailReadSync {
		e.syncSSD = func(*os.File) error { return syscall.EIO }
	}
	if req.Blob {
		e.volume = &blobVolume{}
		var phase completion
		if !req.Create {
			_, phase, err = e.query()
		}
		if err == nil && (req.Scan || phase.Stage != completed) {
			err = e.openVolume()
		}
		if err != nil {
			must(t, json.NewEncoder(os.Stdout).Encode(workerResult{Failure: err.Error()}))
			return
		}
		switch req.FailStep {
		case "EXDEV":
			e.volume.move = func(*os.File, string, *os.File, string) error { return syscall.EXDEV }
		case "collision":
			e.volume.move = func(from *os.File, src string, to *os.File, dst string) error {
				// Insert a foreign file after the userspace absence check.
				f, err := os.OpenFile(filepath.Join(pinned(to), dst), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					return err
				}
				if err = errors.Join(appendSynced(f, []byte("existing")), f.Close()); err != nil {
					return err
				}
				return renameBetween(from, src, to, dst)
			}
		}
	}
	// The parent keeps stdin open. Once READY is emitted no later step can
	// execute. The only process the controller ever kills is its own child.
	var result workerResult
	barrier := func(step string) error {
		result.Steps = append(result.Steps, step)
		if req.FailStep == step {
			if step == "sync-intent-write" || step == "synced-write" {
				return syscall.EROFS
			}
			return syscall.EIO
		}
		if req.Stop == step {
			if step == "staging-reserved" || step == "staging-marked" {
				fmt.Println("RESERVED", anonymousBytes(t, e, step == "staging-marked"))
			}
			fmt.Println("READY", step)
			var b [1]byte
			_, _ = io.ReadFull(os.Stdin, b[:])
			t.Fatal("resumed past crash barrier")
		}
		return nil
	}
	if req.Create {
		e.hook = barrier
		if err = e.create(req.Total, req.Want); err != nil {
			result.Failure = err.Error()
			must(t, json.NewEncoder(os.Stdout).Encode(result))
			return
		}
		e.hook = nil
		if len(req.Data) > 0 {
			_, err = e.advance(req.Data)
			must(t, err)
		}
	}
	e.hook = barrier
	if req.Stop != "" {
		e.ack = func(offset int64) error {
			_, err := fmt.Fprintln(os.Stdout, "ACK", offset)
			return err
		}
	}
	if req.Scan {
		result.Mode = "scan"
		err = e.scan()
	} else {
		var r trustedRecord
		var phase completion
		r, phase, err = e.query()
		result.Generation, result.Offset = r.Generation, r.Offset
		if err == nil && req.Finish && !req.Create && phase.Stage != completed && int64(len(req.Data)) != r.Total-r.Offset {
			err = errors.New("unexpected completion length")
		}
		if err == nil && req.Create && len(req.Tail) > 0 {
			_, err = e.advance(req.Tail)
		} else if err == nil && !req.Create && r.Offset < r.Total {
			result.Mode, err = e.advance(req.Data)
		} else if err == nil && !req.Create && !req.Finish && len(req.Data) != 0 {
			err = errors.New("unexpected suffix after completion")
		}
		if err == nil && req.Finish {
			var mode string
			result.Receipt, mode, err = e.complete()
			if result.Mode == "" {
				result.Mode = mode
			}
		}
	}
	if err != nil {
		result.Failure = err.Error()
	}
	must(t, json.NewEncoder(os.Stdout).Encode(result))
}

func child(t *testing.T, dir string, req workerRequest) (workerResult, int) {
	t.Helper()
	return runChild(t, dir, req, nil)
}

func runChild(t *testing.T, dir string, req workerRequest, guard *supervisor) (workerResult, int) {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	cmd := exec.Command(exe, "-test.run=^TestProcessRestart$", "-test.timeout=15s")
	cmd.Dir = dir
	cmd.Env = []string{"P0_RESTART_CHILD=1", "HOME=" + dir, "TMPDIR=" + dir}
	if guard != nil {
		guard.attach(t, cmd)
	}
	in, err := cmd.StdinPipe()
	must(t, err)
	defer in.Close()
	out, err := cmd.StdoutPipe()
	must(t, err)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	must(t, cmd.Start())
	pid := cmd.Process.Pid
	defer func() {
		if cmd.ProcessState == nil {
			in.Close()
			_ = cmd.Wait()
		}
	}()
	must(t, json.NewEncoder(in).Encode(req))
	reader := bufio.NewReader(out)
	line, err := reader.ReadString('\n')
	if req.Stop == "staging-reserved" || req.Stop == "staging-marked" {
		var n int64
		if _, parseErr := fmt.Sscanf(line, "RESERVED %d", &n); parseErr != nil || n < req.Total {
			t.Fatalf("anonymous block evidence: %q, %v", line, parseErr)
		}
		t.Logf("PID %d anonymous: links=0 length=0 allocated=%d", pid, n)
		line, err = reader.ReadString('\n')
	}
	ack := strings.HasPrefix(line, "ACK ")
	if ack {
		expected := len(req.Data) + len(req.Tail)
		if line != fmt.Sprintf("ACK %d\n", expected) {
			t.Fatalf("incorrect acknowledgement: %s", line)
		}
		line, err = reader.ReadString('\n')
	}
	if req.Stop != "" && err == nil && line == "READY "+req.Stop+"\n" {
		if guard != nil {
			guard.stopped(t, dir)
		}
		must(t, cmd.Process.Kill())
		err = cmd.Wait()
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("expected killed child: %v", err)
		}
		status := exit.Sys().(syscall.WaitStatus)
		if !status.Signaled() || status.Signal() != syscall.SIGKILL {
			t.Fatalf("unexpected status %v", status)
		}
		if guard != nil {
			guard.previous = guard.writer
		}
		wantAck := len(req.Tail) > 0 && (req.Stop == "S6" || req.Stop == "S7" || req.Stop == "remove" || req.Stop == "renamed" || req.Stop == "renamed-committed" || req.Stop == "completed-temp" || req.Stop == "completed-renamed" || req.Stop == "completed-committed")
		if ack != wantAck {
			t.Fatalf("acknowledgement at %s = %v", req.Stop, ack)
		}
		t.Logf("%s reached; PID %d confirmed SIGKILL, ACK=%v", req.Stop, pid, ack)
		return workerResult{}, pid
	}
	in.Close()
	rest, _ := io.ReadAll(reader)
	if wait := cmd.Wait(); wait != nil || err != nil || req.Stop != "" {
		t.Fatalf("worker PID %d missed barrier %q: %v %v %s%s%s", pid, req.Stop, err, wait, line, rest, stderr.String())
	}
	var result workerResult
	must(t, json.Unmarshal([]byte(line), &result))
	return result, pid
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func createRequest(data []byte, n int) workerRequest {
	return workerRequest{Create: true, Creation: freshCreation(), Total: int64(len(data)), Want: sha256.Sum256(data), Data: data[:n]}
}

func testData() []byte {
	return bytes.Repeat([]byte{0, 0x80, 0xff, 0x27, 0x33}, 53)
}

// Watch only the data inode, including across rename. Drain before the
// parent's readback, then require that readback to trigger the same watch.
// This does not detect every access method (notably mmap).
func accessProbe(t *testing.T, path string) func() bool {
	t.Helper()
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	must(t, err)
	t.Cleanup(func() { syscall.Close(fd) })
	_, err = syscall.InotifyAddWatch(fd, path, syscall.IN_ACCESS)
	must(t, err)
	return func() bool {
		var buf [4096]byte
		n, err := syscall.Read(fd, buf[:])
		if errors.Is(err, syscall.EAGAIN) {
			return false
		}
		must(t, err)
		if n == 0 || n%syscall.SizeofInotifyEvent != 0 {
			t.Fatal("invalid inotify event")
		}
		for i := 0; i < n; i += syscall.SizeofInotifyEvent {
			if binary.LittleEndian.Uint32(buf[i+4:]) != syscall.IN_ACCESS {
				t.Fatal("unexpected event or overflow")
			}
		}
		return true
	}
}

func verifyRecovery(t *testing.T, dir string, req workerRequest, mode string, generation, offset int64, data []byte) workerResult {
	t.Helper()
	return verifyWithGuard(t, dir, req, mode, generation, offset, data, nil)
}

func verifyWithGuard(t *testing.T, dir string, req workerRequest, mode string, generation, offset int64, data []byte, guard *supervisor) workerResult {
	t.Helper()
	hdd := filepath.Join(dir, "hdd")
	name := staging
	if mode == "retry-rename-sync" || mode == "retry-transaction" || mode == completed {
		name = final
	}
	accessed := accessProbe(t, filepath.Join(hdd, name))
	got, pid := runChild(t, dir, req, guard)
	t.Logf("reader PID %d, generation %d, offset %d, mode %q", pid, got.Generation, got.Offset, got.Mode)
	if got.Failure != "" || !isHex(got.Receipt, 16) || got.Mode != mode || got.Generation != generation || got.Offset != offset {
		t.Fatalf("wrong recovery: %+v", got)
	}
	observed := accessed()
	if observed != (mode == "verify-prefix" || mode == "retry-rename-sync" || mode == "retry-transaction") {
		t.Fatalf("unexpected IN_ACCESS=%v for %s", observed, mode)
	}
	checkAbsent(t, hdd, staging)
	checkFile(t, hdd, final, data) // Parent oracle, after the reader exited.
	if !accessed() {
		t.Fatal("parent readback not observed")
	}
	t.Logf("data inode IN_ACCESS during recovery=%v; parent control=true", observed)
	return got
}

func TestProcessRestart(t *testing.T) {
	if os.Getenv("P0_RESTART_CHILD") == "1" {
		runWorker(t)
		return
	}
	for _, name := range []string{"normal", "tail", "renamed", "short", "bad-prefix", "same-length-change", "lost-custody", "damaged", "missing-trust", "conflict", "foreign-stage", "foreign-final", "changed-final", "extra-link"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			data := testData()
			const split = 65
			write := createRequest(data, split)
			switch name {
			case "tail", "conflict", "bad-prefix":
				write.Tail = []byte("unconfirmed")
				write.Stop = "S4"
			case "renamed", "foreign-final", "changed-final":
				write.Tail = data[split:]
				write.Finish = true
				write.Stop = "renamed"
			}
			saved, pid := child(t, dir, write)
			if saved.Failure != "" {
				t.Fatal(saved.Failure)
			}
			t.Logf("writer PID %d exited", pid)
			hdd := filepath.Join(dir, "hdd")
			part, target := filepath.Join(hdd, staging), filepath.Join(hdd, final)
			before := bytes.Clone(data[:split])
			read := workerRequest{Data: data[split:], Finish: true}
			if write.Stop == "renamed" {
				read.Data = nil
			}
			if write.Stop == "S4" {
				matches, err := filepath.Glob(filepath.Join(hdd, "pending-*"))
				must(t, err)
				if len(matches) != 1 {
					t.Fatal("missing isolated suffix")
				}
				checkFile(t, hdd, filepath.Base(matches[0]), write.Tail)
				checkFile(t, hdd, staging, before)
			}
			expected := ""
			switch name {
			case "normal", "tail":
				verifyRecovery(t, dir, read, "write-only", 1, split, data)
				return
			case "renamed":
				verifyRecovery(t, dir, read, "retry-rename-sync", 2, int64(len(data)), data)
				return
			case "lost-custody":
				must(t, os.Chmod(part, 0600))
				verifyRecovery(t, dir, read, "verify-prefix", 1, split, data)
				return
			case "short":
				before = before[:split-1]
				must(t, os.Chmod(part, 0600))
				must(t, os.Truncate(part, int64(len(before))))
				expected = "staging length"
			case "bad-prefix", "same-length-change":
				before[1] ^= 1
				original, err := os.Stat(part)
				must(t, err)
				must(t, os.Chmod(part, 0600))
				must(t, os.WriteFile(part, before, 0600))
				must(t, os.Chtimes(part, original.ModTime(), original.ModTime()))
				must(t, os.Chmod(part, 0400))
				expected = "stored bytes disagree"
			case "damaged":
				files, err := filepath.Glob(filepath.Join(hdd, "checkpoint.*"))
				must(t, err)
				must(t, os.WriteFile(files[0], []byte("{"), 0600))
				expected = "digest"
			case "missing-trust":
				must(t, os.Remove(filepath.Join(dir, "ssd", trustedName)))
				expected = "no such file"
			case "conflict":
				must(t, os.WriteFile(target, []byte("existing"), 0600))
				expected = os.ErrExist.Error()
			case "foreign-stage", "foreign-final":
				path := part
				if name == "foreign-final" {
					path = target
					before = data
				}
				must(t, os.Remove(path))
				must(t, os.WriteFile(path, before, 0400))
				expected = "identity"
			case "changed-final":
				before = bytes.Clone(data)
				before[1] ^= 1
				must(t, os.Chmod(target, 0600))
				must(t, os.WriteFile(target, before, 0600))
				expected = "stored bytes disagree"
			case "extra-link":
				must(t, os.Link(part, filepath.Join(hdd, "alias")))
				expected = "links"
			}
			got, _ := child(t, dir, read)
			if expected == "" || !strings.Contains(got.Failure, expected) {
				t.Fatalf("wanted %q, got %+v", expected, got)
			}
			if write.Stop == "renamed" {
				checkAbsent(t, hdd, staging)
				checkFile(t, hdd, final, before)
				return
			}
			checkFile(t, hdd, staging, before)
			if name == "conflict" {
				checkFile(t, hdd, final, []byte("existing"))
			} else {
				checkAbsent(t, hdd, final)
			}
		})
	}
}

func TestRestartFromDiskOnly(t *testing.T) {
	data := testData()
	dir := t.TempDir()
	result, writer := child(t, dir, createRequest(data, 1))
	if result.Failure != "" {
		t.Fatal(result.Failure)
	}
	// Confirm single-byte PATCHes across both sides of the block boundary.
	for i, span := range [][2]int{{1, 63}, {63, 64}, {64, 65}, {65, 66}} {
		got, pid := child(t, dir, workerRequest{Data: data[span[0]:span[1]]})
		if pid == writer || got.Generation != int64(i+1) || got.Offset != int64(span[0]) || got.Mode != "write-only" || got.Failure != "" {
			t.Fatalf("disk-only restart: %+v", got)
		}
	}
	verifyRecovery(t, dir, workerRequest{Data: data[66:], Finish: true}, "write-only", 5, 66, data)
}
