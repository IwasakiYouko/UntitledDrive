// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

// A healthy new process must still refuse every entry point. Observe the
// tree without syncing the previous writer's metadata on its behalf.
func checkStopped(t *testing.T, root string, r trustedRecord) {
	t.Helper()
	r.SyncIntent = true
	now, c := inspectCompletion(t, root)
	if now != r || c != (completion{}) {
		t.Fatal("missing intent, changed progress or unexpected proof")
	}
	checkFile(t, filepath.Join(root, "hdd/uploads"), r.Upload, testData())
	cp, err := readPrivate(filepath.Join(root, "hdd", r.filename()))
	must(t, err)
	if digest(cp) != r.Digest {
		t.Fatal("last checkpoint changed")
	}
	create := createRequest(testData(), 65)
	create.Blob = true
	refuseBlob(t, root, create)
	for _, req := range []workerRequest{
		{Blob: true, Finish: true}, {Blob: true}, {Blob: true, Scan: true}, {Blob: true, Finish: true},
	} {
		before := blobSnapshot(t, root)
		got, pid := child(t, root, req)
		if got.Failure != errSyncUncertain.Error() || got.Receipt != "" || len(got.Steps) != 0 ||
			!maps.Equal(before, blobSnapshot(t, root)) {
			t.Fatalf("unsafe retry PID %d: %+v", pid, got)
		}
		t.Logf("blocked PID %d finish=%v scan=%v, unchanged", pid, req.Finish, req.Scan)
	}
}

// An intent write that never reached the official name cannot have
// authorized step 1. Its temporary file is not a stop or success record.
func TestBlobSyncIntent(t *testing.T) {
	for _, step := range []string{"sync-intent-write", "sync-intent-temp"} {
		t.Run(step, func(t *testing.T) {
			root, r := stagedBlob(t)
			got := blobFinish(t, root, "", step)
			want := syscall.EIO
			if step == "sync-intent-write" {
				want = syscall.EROFS
			}
			now, c := inspectCompletion(t, root)
			if got.Failure != want.Error() || got.Receipt != "" || slices.Contains(got.Steps, "data-sync") ||
				now != r || c != (completion{}) {
				t.Fatal("step 1 without a durable intent")
			}
			checkBlob(t, root, r, c, false)
			retry := finishAndCheck(t, root, r, c, false)
			ordered(t, retry, "sync-intent-committed", "data-sync", "data-synced", "hash-verified", "synced-committed")
		})
	}
}

func TestBlobSyncBlocked(t *testing.T) {
	for _, tc := range []struct{ name, stop, fail string }{
		{"intent-directory", "", "sync-intent-sync"},
		{"intent-replaced", "sync-intent-renamed", ""},
		{"intent-only", "sync-intent-committed", ""},
		{"before-call", "", "data-sync"},
		{"after-call", "", "data-synced"},
		{"error-kill", "data-sync-error", "data-synced"},
		{"data-synced", "data-synced", ""},
		{"hash-verified", "hash-verified", ""},
		{"synced-temp", "synced-temp", ""},
		{"proof-readonly", "", "synced-write"},
		{"proof-lost", "", "synced-sync"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, r := stagedBlob(t)
			got := blobFinish(t, root, tc.stop, tc.fail)
			if tc.stop == "" {
				want := syscall.EIO
				if tc.fail == "synced-write" {
					want = syscall.EROFS
				}
				if got.Failure != want.Error() || got.Receipt != "" {
					t.Fatalf("expected %v, got %+v", want, got)
				}
				switch tc.fail {
				case "sync-intent-sync":
					if slices.Contains(got.Steps, "data-sync") {
						t.Fatal("started step 1 after intent sync failure")
					}
				case "data-sync", "data-synced":
					ordered(t, got, "sync-intent-committed", "data-sync", "data-sync-error")
					if slices.Contains(got.Steps, "data-synced") != (tc.fail == "data-synced") || got.Steps[len(got.Steps)-1] != "data-sync-error" {
						t.Fatal("wrong sync error boundary")
					}
				case "synced-write":
					ordered(t, got, "data-synced", "hash-verified", "synced-write")
				case "synced-sync":
					// Model the other possible directory outcome. The visible
					// replacement case is covered by TestBlobSyncFailure.
					_, proof := inspectCompletion(t, root)
					if proof.Stage != synced {
						t.Fatal("missing replacement")
					}
					must(t, os.Rename(filepath.Join(root, "ssd", completionName), filepath.Join(root, "saved-proof")))
				}
			}
			if tc.stop == "synced-temp" {
				temps, err := filepath.Glob(filepath.Join(root, "ssd", ".finish-*"))
				must(t, err)
				if len(temps) != 1 {
					t.Fatal("missing abandoned candidate")
				}
				now, _ := inspectCompletion(t, root)
				c, err := readCompletion(temps[0], now)
				must(t, err)
				if c.Stage != synced {
					t.Fatal("expected a valid but uncommitted candidate")
				}
			}
			if tc.name == "after-call" {
				raw, err := readPrivate(filepath.Join(root, "hdd", r.filename()))
				must(t, err)
				var cp diskRecord
				must(t, decodeRecord(raw, &cp))
				cleanScan(t, filepath.Join(root, "ssd"), testData()[256:], cp.State, 1)
			}
			checkBlob(t, root, r, completion{}, false)
			refuseBlob(t, root, workerRequest{Blob: true, Finish: true, FailReadSync: true})
			checkStopped(t, root, r)
		})
	}
}

// Two independent metadata slots, one simulated HDD tree including the directory
// that holds both uploads' checkpoints and pending suffixes. Serial only.
func TestBlobSharedVolume(t *testing.T) {
	root := blobTree(t)
	ssdB := filepath.Join(root, "ssd-b")
	must(t, os.Mkdir(ssdB, 0700))
	hdd := filepath.Join(root, "hdd")
	start := func(peer bool, data []byte) {
		req := createRequest(data, 65)
		req.Blob, req.Peer, req.Tail, req.Stop = true, peer, data[65:], "S6"
		child(t, root, req)
	}
	start(false, testData())
	a, _ := inspectCompletion(t, root)
	if len(checkpoints(t, root)) != 2 {
		t.Fatal("missing A generations")
	}
	checkFile(t, hdd, "pending-"+a.Digest, testData()[65:])
	got := blobFinish(t, root, "", "data-synced")
	if got.Failure != syscall.EIO.Error() || got.Receipt != "" {
		t.Fatal("A not stopped")
	}
	checkStopped(t, root, a)
	before := blobSnapshot(t, root)
	// Adding B legitimately changes timestamps on these shared directories.
	for _, name := range []string{"hdd", "hdd/uploads", "hdd/blobs", "ssd-b"} {
		delete(before, filepath.Join(root, name))
	}
	var probes []func() bool
	for path := range before {
		info, err := os.Lstat(path)
		must(t, err)
		if info.Mode().IsRegular() {
			probes = append(probes, accessProbe(t, path))
		}
	}
	assertA := func() {
		t.Helper()
		for _, seen := range probes {
			if seen() {
				t.Fatal("B accessed A's file contents")
			}
		}
		now := blobSnapshot(t, root)
		for _, seen := range probes {
			if !seen() {
				t.Fatal("missing parent read control")
			}
		}
		for path, sig := range before {
			if now[path] != sig {
				t.Fatalf("B changed A at %s", path)
			}
		}
	}
	data := testData()
	data[0] ^= 1
	start(true, data)
	b, err := readMetadata(filepath.Join(ssdB, trustedName))
	must(t, err)
	if a.Upload == b.Upload || a.Identity == b.Identity || len(checkpoints(t, root)) != 4 {
		t.Fatal("uploads not independent")
	}
	checkFile(t, hdd, "pending-"+b.Digest, data[65:])
	assertA()
	finish := workerRequest{Blob: true, Peer: true, Finish: true, Stop: "renamed"}
	child(t, root, finish)
	assertA()
	finish.Stop = ""
	done, pid := child(t, root, finish)
	if done.Failure != "" || done.Mode != "retry-rename-sync" || !isHex(done.Receipt, 16) {
		t.Fatalf("B restart: %+v", done)
	}
	t.Logf("B restart PID %d steps=%v", pid, done.Steps)
	b.SyncIntent = true
	c, err := readCompletion(filepath.Join(ssdB, completionName), b)
	must(t, err)
	if c.Stage != completed || c.Receipt != done.Receipt {
		t.Fatal("B not committed")
	}
	assertA()
	scan, pid := child(t, root, workerRequest{Blob: true, Peer: true, Scan: true})
	if scan.Failure != "" || scan.Receipt != "" {
		t.Fatalf("B scan: %+v", scan)
	}
	t.Logf("B scan PID %d steps=%v", pid, scan.Steps)
	ordered(t, scan, "remove", "remove-last", "scan-final-synced")
	assertA()
	if len(checkpoints(t, root)) != 2 {
		t.Fatal("B checkpoint survived or A lost")
	}
	checkAbsent(t, hdd, "pending-"+b.Digest)
	checkAbsent(t, filepath.Join(hdd, "uploads"), b.Upload)
	checkFile(t, filepath.Dir(blobPath(root, c)), c.UUID, data)
	checkStopped(t, root, a)
	beforeReplay := blobSnapshot(t, root)
	repeat, _ := child(t, root, finish)
	if repeat.Receipt != done.Receipt || repeat.Mode != completed || repeat.Failure != "" || !maps.Equal(beforeReplay, blobSnapshot(t, root)) {
		t.Fatal("B replay changed shared state")
	}
}
