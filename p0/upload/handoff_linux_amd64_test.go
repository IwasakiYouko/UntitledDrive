// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The controller owns one upload and starts workers serially. Only a
// confirmed SIGKILL after READY can transfer the previous epoch. A fresh
// supervisor cannot reconstruct it from trusted.json.
type supervisor struct {
	lock, watch, original *os.File
	writer, previous      string
	contend               bool
}

func supervise(t *testing.T, root string) *supervisor {
	t.Helper()
	e, err := openExperiment(root, false)
	must(t, err)
	must(t, e.hdd.Close())
	t.Cleanup(func() { e.ssd.Close() })
	return &supervisor{lock: e.ssd}
}

func (g *supervisor) attach(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	g.writer = rand.Text()
	cmd.ExtraFiles = []*os.File{g.lock}
	cmd.Env = append(cmd.Env, "P0_EPOCH="+g.writer)
	if g.previous != "" {
		cmd.ExtraFiles = append(cmd.ExtraFiles, g.watch, g.original)
		cmd.Env = append(cmd.Env, "P0_PREVIOUS="+g.previous)
		g.previous = ""
	}
}

func (g *supervisor) stopped(t *testing.T, root string) {
	t.Helper()
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	must(t, err)
	watch := os.NewFile(uintptr(fd), "handoff-watch")
	t.Cleanup(func() { watch.Close() })
	_, err = syscall.InotifyAddWatch(fd, filepath.Join(root, "hdd", staging), watchMask)
	must(t, err)
	// Retain a separate descriptor before the old worker exits. Replacing
	// the candidate descriptor later must not replace the reference too.
	ref, err := syscall.Dup(fd)
	must(t, err)
	syscall.CloseOnExec(ref)
	original := os.NewFile(uintptr(ref), "original-watch")
	t.Cleanup(func() { original.Close() })
	g.watch, g.original = watch, original
	if g.contend {
		assertLocked(t, root)
	}
}

func assertLocked(t *testing.T, root string) {
	t.Helper()
	got, pid := child(t, root, workerRequest{Data: []byte("contender")})
	if got.Failure != syscall.EWOULDBLOCK.Error() || got.Offset != 0 {
		t.Fatalf("contender entered: %+v", got)
	}
	t.Logf("contender PID %d rejected by flock", pid)
}

func startMerge(t *testing.T, step string, contend bool) (string, *supervisor, []byte, trustedRecord) {
	t.Helper()
	root, data := t.TempDir(), testData()
	got, _ := child(t, root, createRequest(data, 65))
	if got.Failure != "" {
		t.Fatal(got.Failure)
	}
	g := supervise(t, root)
	g.contend = contend
	// Observe visible metadata only. The recovery worker owns the directory
	// sync, including after a kill between atomic replacement and sync.
	path := filepath.Join(root, "ssd", trustedName)
	old, err := readMetadata(path)
	must(t, err)
	tail := bytes.Clone(data[65:82])
	tail[0] ^= 1 // The candidate must never become part of the confirmed prefix.
	runChild(t, root, workerRequest{Data: tail, Stop: step}, g)
	r, err := readMetadata(path)
	must(t, err)
	if step != "S5-before" {
		old.Merge = old.intent(82, g.previous)
	}
	if r != old {
		t.Fatalf("intent changed confirmed progress or wrong writer at %s", step)
	}
	return root, g, data, r
}

func TestSupervisedMerge(t *testing.T) {
	for _, tc := range []struct {
		step   string
		length int64
		mode   string
	}{
		{"S5-before", 65, "write-only"},
		{"intent-committed", 65, "guarded-merge"},
		{"merge-half", 73, "guarded-merge"},
		{"merging", 82, "guarded-merge"},
		{"metadata-temp", 82, "guarded-merge"},
	} {
		t.Run(tc.step, func(t *testing.T) {
			root, g, data, _ := startMerge(t, tc.step, tc.step == "merge-half")
			info, err := os.Stat(filepath.Join(root, "hdd", staging))
			must(t, err)
			if info.Size() != tc.length {
				t.Fatalf("interrupted length %d", info.Size())
			}
			if g.contend {
				assertLocked(t, root)
			}
			verifyWithGuard(t, root, workerRequest{Data: data[65:], Finish: true}, tc.mode, 1, 65, data, g)
			r, err := readMetadata(filepath.Join(root, "ssd", trustedName))
			must(t, err)
			if r.Merge != (mergeIntent{}) || r.Generation != 2 || r.Offset != 265 {
				t.Fatal("intent survived generation commit")
			}
		})
	}
}

func TestInterruptedMergeProtection(t *testing.T) {
	for _, name := range []string{"lost", "new-epoch", "wrong-writer", "unlocked", "tamper", "lost-tamper", "conflict", "short", "replaced", "beyond-intent", "missing-intent", "bad-intent", "too-long"} {
		t.Run(name, func(t *testing.T) {
			root, g, data, r := startMerge(t, "merge-half", false)
			hdd := filepath.Join(root, "hdd")
			part := filepath.Join(hdd, staging)
			// Do not introduce our own OPEN/CLOSE events in the handoff.
			before := bytes.Clone(data[:73])
			before[65] ^= 1
			req := workerRequest{Data: data[65:], Finish: true}
			want := ""
			switch name {
			case "lost":
				must(t, g.lock.Close())
				g = nil
			case "new-epoch":
				must(t, g.lock.Close())
				g = supervise(t, root)
			case "wrong-writer":
				g.previous = rand.Text()
			case "unlocked":
				must(t, syscall.Flock(int(g.lock.Fd()), syscall.LOCK_UN))
				want = "lost supervisor lock"
			case "tamper", "lost-tamper":
				if name == "lost-tamper" {
					must(t, g.lock.Close())
					g = nil
				}
				info, err := os.Stat(part)
				must(t, err)
				before[1] ^= 1
				f, err := os.OpenFile(part, os.O_WRONLY, 0)
				must(t, err)
				_, err = f.WriteAt(before[1:2], 1)
				must(t, err)
				must(t, f.Close())
				must(t, os.Chtimes(part, info.ModTime(), info.ModTime()))
				want = "stored bytes disagree"
			case "conflict":
				must(t, os.WriteFile(filepath.Join(hdd, final), []byte("existing"), 0600))
				want = os.ErrExist.Error()
			case "short":
				before = before[:64]
				must(t, os.Truncate(part, 64))
				want = "staging length"
			case "replaced":
				must(t, os.Rename(part, part+".old"))
				must(t, os.WriteFile(part, before, 0600))
				want = "identity"
			case "too-long":
				before = append(before, make([]byte, len(data)+1-len(before))...)
				must(t, os.Truncate(part, int64(len(before))))
				want = "staging length"
			case "missing-intent", "bad-intent", "beyond-intent":
				// Leave the data watch quiet to isolate the marker checks.
				r.Merge = mergeIntent{}
				if name == "bad-intent" {
					r.Merge = r.intent(r.Offset, g.previous)
					want = "invalid trusted metadata"
				} else if name == "beyond-intent" {
					r.Merge = r.intent(72, g.previous)
				}
				raw, err := encodeMetadata(r)
				must(t, err)
				must(t, os.WriteFile(filepath.Join(root, "ssd", trustedName), raw, 0600))
			}
			if want == "" {
				verifyWithGuard(t, root, req, "verify-prefix", 1, 65, data, g)
				return
			}
			probe := accessProbe(t, part)
			got, pid := runChild(t, root, req, g)
			seen := probe()
			t.Logf("reader PID %d, mode %q, IN_ACCESS=%v, refused: %s", pid, got.Mode, seen, got.Failure)
			if !strings.Contains(got.Failure, want) || seen != (want == "stored bytes disagree") {
				t.Fatalf("unexpected refusal: %+v", got)
			}
			checkFile(t, hdd, staging, before)
			if !probe() {
				t.Fatal("missing parent read control")
			}
			if name == "conflict" {
				checkFile(t, hdd, final, []byte("existing"))
			} else {
				checkAbsent(t, hdd, final)
			}
		})
	}
}

// Exercise the actual descriptor handoff. In each case the original inode,
// length and mtime survive an in-place prefix edit. No recovery may truncate.
func TestWatchHandoff(t *testing.T) {
	for _, name := range []string{"pipe", "wrong-file", "substitute", "weak-mask", "removed", "drained"} {
		t.Run(name, func(t *testing.T) {
			root, g, data, _ := startMerge(t, "merge-half", false)
			hdd := filepath.Join(root, "hdd")
			path := filepath.Join(hdd, staging)
			info, err := os.Stat(path)
			must(t, err)
			before := bytes.Clone(data[:73])
			before[65] ^= 1
			before[1] ^= 1
			w, err := os.OpenFile(path, os.O_WRONLY, 0)
			must(t, err)
			_, err = w.WriteAt(before[1:2], 1)
			must(t, err)
			must(t, w.Close())
			must(t, os.Chtimes(path, info.ModTime(), info.ModTime()))

			switch name {
			case "pipe":
				reader, writer, err := os.Pipe()
				must(t, err)
				defer reader.Close()
				defer writer.Close()
				g.watch, g.original = reader, reader
			case "removed":
				_, err := syscall.InotifyRmWatch(int(g.watch.Fd()), 1)
				must(t, err)
			case "drained":
				var buf [4096]byte
				n, err := syscall.Read(int(g.watch.Fd()), buf[:])
				must(t, err)
				if n == 0 {
					t.Fatal("missing change events")
				}
			default:
				// Manufacture plausible close/open events on a substitute
				// instance. Even a matching event pattern is insufficient.
				observed, mask := path, uint32(watchMask)
				if name == "wrong-file" {
					observed = filepath.Join(hdd, "decoy")
					must(t, os.WriteFile(observed, []byte("decoy"), 0600))
				}
				if name == "weak-mask" {
					mask = syscall.IN_OPEN | syscall.IN_CLOSE_NOWRITE
				}
				f, err := os.Open(observed)
				must(t, err)
				fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
				must(t, err)
				g.watch = os.NewFile(uintptr(fd), "substitute")
				defer g.watch.Close()
				_, err = syscall.InotifyAddWatch(fd, observed, mask)
				must(t, err)
				must(t, f.Close())
				if name != "substitute" {
					g.original = g.watch
				}
				if name == "wrong-file" {
					decoy, err := os.Open(observed)
					must(t, err)
					defer decoy.Close()
				}
			}
			probe := accessProbe(t, path)
			got, pid := runChild(t, root, workerRequest{Data: data[65:], Finish: true}, g)
			seen := probe()
			t.Logf("reader PID %d, mode %q, IN_ACCESS=%v, refused: %s", pid, got.Mode, seen, got.Failure)
			if !seen || got.Mode != "verify-prefix" || !strings.Contains(got.Failure, "stored bytes disagree") {
				t.Fatalf("unsafe watch handoff: %+v", got)
			}
			checkFile(t, hdd, staging, before)
			if !probe() {
				t.Fatal("missing parent read control")
			}
			checkAbsent(t, hdd, final)
		})
	}
}

func TestHandoffEventValidation(t *testing.T) {
	event := func(wd, mask uint32) []byte {
		b := make([]byte, syscall.SizeofInotifyEvent)
		binary.LittleEndian.PutUint32(b, wd)
		binary.LittleEndian.PutUint32(b[4:], mask)
		return b
	}
	closeEvent, openEvent := event(1, syscall.IN_CLOSE_NOWRITE), event(1, syscall.IN_OPEN)
	ok := append(closeEvent, openEvent...)
	if !handoffEvents(ok) {
		t.Fatal("valid handoff refused")
	}
	// Inject the kernel's overflow record shape without flooding a real queue.
	overflow := event(^uint32(0), syscall.IN_Q_OVERFLOW)
	for _, bad := range [][]byte{nil, ok[:len(ok)-1], overflow, append(ok, overflow...),
		append(closeEvent, overflow...), append(closeEvent, event(1, syscall.IN_IGNORED)...),
		append(closeEvent, event(2, syscall.IN_OPEN)...)} {
		if handoffEvents(bad) {
			t.Fatal("invalid event chain accepted")
		}
	}
}
