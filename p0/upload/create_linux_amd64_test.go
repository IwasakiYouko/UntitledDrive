// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// Only in the self-contained worker, before READY. No descriptor passes to
// the parent and no observer holds a reference to the inode across SIGKILL.
func anonymousBytes(t *testing.T, e *experiment, marked bool) int64 {
	t.Helper()
	files, err := os.ReadDir("/proc/self/fd")
	must(t, err)
	var n int64
	for _, fd := range files {
		path := filepath.Join("/proc/self/fd", fd.Name())
		info, err := os.Stat(path)
		if os.IsNotExist(err) {
			continue
		} // ReadDir's own descriptor
		must(t, err)
		st := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || st.Nlink != 0 || info.Size() != 0 {
			continue
		}
		if n != 0 || info.Mode().Perm() != 0600 || owned(path, e.volume.id) != marked {
			t.Fatal("wrong anonymous staging window")
		}
		n = st.Blocks * 512
	}
	return n
}

func namesOnly(t *testing.T, dir string, want ...string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	must(t, err)
	var got []string
	for _, f := range files {
		got = append(got, f.Name())
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("%s names %v, want %v", dir, got, want)
	}
}

func stageInfo(t *testing.T, root string, c creationRecord) (string, int64) {
	t.Helper()
	dir := filepath.Join(root, "hdd/uploads")
	namesOnly(t, dir, c.Upload)
	path := filepath.Join(dir, c.Upload)
	info, err := os.Lstat(path)
	must(t, err)
	st := info.Sys().(*syscall.Stat_t)
	b, err := readCreation(filepath.Join(root, "ssd", boundName))
	must(t, err)
	if !b.matches(c) || b.Identity != identity(info) || !owned(path, c.Upload) ||
		!info.Mode().IsRegular() || info.Mode().Perm() != 0400 || st.Nlink != 1 || info.Size() != 0 ||
		st.Blocks*512 < c.Total || st.Blocks != b.Blocks {
		t.Fatal("wrong staging identity, protection or allocated blocks")
	}
	return seal(info), st.Blocks * 512
}

func creationFailure(t *testing.T, root string, req workerRequest, want string) {
	t.Helper()
	before := blobSnapshot(t, root)
	got, pid := child(t, root, req)
	if !strings.Contains(got.Failure, want) || got.Receipt != "" || len(got.Steps) != 0 ||
		!maps.Equal(before, blobSnapshot(t, root)) {
		t.Fatalf("expected %q, no mutation: %+v", want, got)
	}
	t.Logf("PID %d unchanged: %s", pid, got.Failure)
}

func TestBlobCreationRestart(t *testing.T) {
	data := testData()
	start := createRequest(data, 0)
	start.Blob = true
	control := blobTree(t)
	got, pid := child(t, control, start)
	if got.Failure != "" || got.Receipt != "" {
		t.Fatal(got)
	}
	ordered(t, got, "created-temp", "created-linked", "created-durable", "staging-anonymous", "staging-reserved",
		"staging-marked", "bound-temp", "bound-linked", "bound-durable", "staging-linked", "staging-synced", "ready-temp", "ready-linked", "ready-durable")
	base, err := readCreation(filepath.Join(control, "ssd", createdName))
	must(t, err)
	_, allocation := stageInfo(t, control, base)
	t.Logf("control PID %d: logical=0 allocated=%d steps=%v", pid, allocation, got.Steps)
	for _, step := range []string{"created-linked", "created-durable", "staging-anonymous", "staging-reserved", "staging-marked",
		"bound-temp", "bound-durable", "staging-linked", "staging-synced", "ready-temp", "ready-linked"} {
		t.Run(step, func(t *testing.T) {
			root := blobTree(t)
			req := createRequest(data, 0)
			req.Blob, req.Stop = true, step
			child(t, root, req)
			ssd, uploads := filepath.Join(root, "ssd"), filepath.Join(root, "hdd/uploads")
			c, err := readCreation(filepath.Join(ssd, createdName))
			must(t, err)
			if c.Stage != "created" || c.Pool != blobPool || c.Total != 265 || c.Want != digest(data) ||
				c.Attempt != digest([]byte(req.Creation.Attempt)) || c.Generation != 0 || c.Offset != 0 {
				t.Fatal("unexpected declaration")
			}
			req.Stop, req.Creation.Retry = "", true
			var before string
			var occupied int64
			switch step {
			case "bound-durable":
				namesOnly(t, ssd, createdName, boundName)
				namesOnly(t, uploads)
				creationFailure(t, root, req, errStage.Error())
				creationFailure(t, root, workerRequest{Blob: true, Finish: true}, "trusted.json: no such file")
				return
			case "ready-linked":
				namesOnly(t, ssd, createdName, boundName, trustedName)
				creationFailure(t, root, req, errUploadExists.Error())
				creationFailure(t, root, workerRequest{Blob: true, FailReadSync: true}, "sync before trusted read")
				// Ordinary resume below must re-sync the visible zero pointer.
				before, occupied = stageInfo(t, root, c)
			case "staging-linked", "staging-synced", "ready-temp":
				namesOnly(t, ssd, createdName, boundName)
				before, occupied = stageInfo(t, root, c)
			default:
				namesOnly(t, ssd, createdName)
				namesOnly(t, uploads)
			}
			if step == "ready-temp" || step == "created-durable" {
				for _, blocked := range []workerRequest{{Blob: true}, {Blob: true, Finish: true}, {Blob: true, Scan: true}} {
					creationFailure(t, root, blocked, "trusted.json: no such file")
				}
			}
			if step != "ready-linked" {
				got, pid := child(t, root, req)
				if got.Failure != "" || got.Receipt != "" || got.Offset != 0 || got.Generation != 0 ||
					slices.Contains(got.Steps, "staging-reserved") != (before == "") {
					t.Fatalf("unsafe retry %+v", got)
				}
				t.Logf("retry PID %d steps=%v", pid, got.Steps)
			}
			namesOnly(t, ssd, createdName, boundName, trustedName)
			after, bytes := stageInfo(t, root, c)
			r, proof := inspectCompletion(t, root)
			if r.Upload != c.Upload || r.Seal != after || before != "" && before != after ||
				bytes != allocation || r.Generation != 0 || r.Offset != 0 || proof != (completion{}) {
				t.Fatal("changed upload, blocks or zero state")
			}
			t.Logf("ID=%s named allocation %d -> %d; one link, no candidate", c.Upload, occupied, bytes)
			creationFailure(t, root, req, errUploadExists.Error())
			done, pid := child(t, root, workerRequest{Blob: true, Data: data, Finish: true})
			if done.Failure != "" || !isHex(done.Receipt, 16) {
				t.Fatal(done)
			}
			last, proof := inspectCompletion(t, root)
			if last.Upload != r.Upload || last.Identity != r.Identity || proof.Stage != completed || proof.Receipt != done.Receipt {
				t.Fatal("wrong final identity or receipt")
			}
			checkBlob(t, root, last, proof, true)
			t.Logf("finish PID %d: same inode and %d bytes", pid, len(data))
		})
	}
}

// Inject an error immediately before the named operation. The retry has
// the original request, never a parent-supplied upload ID or inode.
func interruptedCreation(t *testing.T, root, step string) (workerRequest, creationRecord) {
	t.Helper()
	req := createRequest(testData(), 0)
	req.Blob, req.FailStep = true, step
	got, pid := child(t, root, req)
	if got.Failure != syscall.EIO.Error() || got.Receipt != "" || len(got.Steps) == 0 || got.Steps[len(got.Steps)-1] != step {
		t.Fatalf("missed failure PID %d: %+v", pid, got)
	}
	req.FailStep, req.Creation.Retry = "", true
	c, err := readCreation(filepath.Join(root, "ssd", createdName))
	must(t, err)
	return req, c
}

func TestBlobCreationRefusal(t *testing.T) {
	t.Run("before-created", func(t *testing.T) {
		root := blobTree(t)
		req := createRequest(testData(), 0)
		req.Blob, req.FailStep = true, "created-temp"
		got, _ := child(t, root, req)
		if got.Failure != syscall.EIO.Error() || got.Receipt != "" || !slices.Equal(got.Steps, []string{"created-temp"}) {
			t.Fatal(got)
		}
		namesOnly(t, filepath.Join(root, "ssd"))
		namesOnly(t, filepath.Join(root, "hdd/uploads"))
		req.FailStep, req.Creation.Retry = "", true
		creationFailure(t, root, req, "created.json: no such file")
	})
	t.Run("empty-not-ready", func(t *testing.T) {
		root := blobTree(t)
		req := createRequest(nil, 0)
		req.Blob, req.FailStep = true, "ready-temp"
		got, _ := child(t, root, req)
		if got.Failure != syscall.EIO.Error() || got.Receipt != "" {
			t.Fatal(got)
		}
		namesOnly(t, filepath.Join(root, "ssd"), createdName, boundName)
		creationFailure(t, root, workerRequest{Blob: true, Finish: true}, "trusted.json: no such file")
		creationFailure(t, root, workerRequest{Blob: true, Scan: true}, "trusted.json: no such file")
		namesOnly(t, filepath.Join(root, "hdd/blobs"))
		req.FailStep, req.Creation.Retry = "", true
		got, _ = child(t, root, req)
		if got.Failure != "" || got.Receipt != "" {
			t.Fatal(got)
		}
		creationFailure(t, root, workerRequest{Blob: true, Restored: true, Finish: true}, errRestored.Error())
		got, _ = child(t, root, workerRequest{Blob: true, Finish: true})
		if got.Failure != "" || !isHex(got.Receipt, 16) {
			t.Fatal(got)
		}
		_, proof := inspectCompletion(t, root)
		checkFile(t, filepath.Dir(blobPath(root, proof)), proof.UUID, nil)
	})
	t.Run("declaration", func(t *testing.T) {
		root := blobTree(t)
		req, c := interruptedCreation(t, root, "created-durable")
		for _, field := range []string{"attempt", "account", "directory", "filename", "version", "total", "want", "restore", "fresh", "sync"} {
			changed, want := req, errCreation.Error()
			switch field {
			case "attempt":
				changed.Creation.Attempt = freshCreation().Attempt
			case "account":
				changed.Creation.Account += "b"
			case "directory":
				changed.Creation.Directory += "b"
			case "filename":
				changed.Creation.Filename += "b"
			case "version":
				changed.Creation.IfMatch = "v2"
			case "total":
				changed.Total++
			case "want":
				changed.Want[0] ^= 1
			case "restore":
				changed.Restored = true
				want = errRestored.Error()
			case "fresh":
				changed.Creation.Retry = false
				want = errUploadExists.Error()
			case "sync":
				changed.FailReadSync = true
				want = syscall.EIO.Error()
			}
			creationFailure(t, root, changed, want)
		}
		dir := filepath.Join(root, "hdd/uploads")
		namesOnly(t, dir)
		// Even a name, length and upload xattr that all match are insufficient.
		path := filepath.Join(dir, c.Upload)
		must(t, os.WriteFile(path, nil, 0600))
		must(t, mark(path, c.Upload))
		creationFailure(t, root, req, errStage.Error())
	})
	for _, kind := range []string{"owner", "replaced", "symlink", "hardlink", "missing", "damaged", "foreign-slot", "foreign-pool", "lost-binding", "unknown", "directory-sync"} {
		t.Run(kind, func(t *testing.T) {
			root := blobTree(t)
			req, c := interruptedCreation(t, root, "staging-sync")
			ssd := filepath.Join(root, "ssd")
			path := filepath.Join(root, "hdd/uploads", c.Upload)
			saved := filepath.Join(root, "saved")
			namesOnly(t, ssd, createdName, boundName)
			want := errStage.Error()
			switch kind {
			case "owner":
				// Replace only the SSD ownership tag on this test's record.
				must(t, syscall.Setxattr(filepath.Join(ssd, boundName), ownerAttr, []byte(strings.Repeat("x", 32)), 2))
				want = errCreation.Error()
			case "replaced", "symlink", "missing":
				must(t, os.Rename(path, saved))
				if kind == "replaced" {
					must(t, os.WriteFile(path, nil, 0600))
					must(t, mark(path, c.Upload))
					var birth [32]byte
					n, err := syscall.Getxattr(saved, birthAttr, birth[:])
					must(t, err)
					if n != len(birth) {
						t.Fatal("missing birth marker")
					}
					must(t, syscall.Setxattr(path, birthAttr, birth[:], 1))
					f, err := os.OpenFile(path, os.O_RDWR, 0)
					must(t, err)
					s := sample{file: f, total: c.Total, diskOps: localDisk()}
					must(t, s.reserve(0))
					must(t, f.Chmod(0400))
					must(t, f.Close())
					want = "different upload identity or links"
				} else if kind == "symlink" {
					must(t, os.Symlink(saved, path))
				}
			case "hardlink":
				must(t, os.Link(path, saved))
				want = "different upload identity or links"
			case "damaged":
				must(t, os.WriteFile(filepath.Join(ssd, createdName), []byte("{}"), 0600))
				want = errCreation.Error()
			case "foreign-slot":
				must(t, os.Rename(ssd, filepath.Join(root, "ssd-b")))
				// A rename preserves the directory's identity, so copy the
				// valid declaration into a different slot instead.
				must(t, os.Mkdir(ssd, 0700))
				must(t, os.WriteFile(filepath.Join(ssd, createdName), c.encode(), 0600))
				must(t, mark(filepath.Join(ssd, createdName), c.Upload))
				want = errCreation.Error()
			case "foreign-pool":
				c.Pool = "local"
				must(t, os.WriteFile(filepath.Join(ssd, createdName), c.encode(), 0600))
				want = errCreation.Error()
			case "lost-binding":
				must(t, os.Rename(filepath.Join(ssd, boundName), saved))
			case "unknown":
				must(t, os.WriteFile(filepath.Join(ssd, ".commit-older"), []byte("unknown"), 0600))
				want = errCreation.Error()
			case "directory-sync":
				before, allocated := stageInfo(t, root, c)
				got, _ := child(t, root, req)
				ordered(t, got, "staging-synced", "ready-durable")
				after, n := stageInfo(t, root, c)
				if got.Failure != "" || before != after || n != allocated || slices.Contains(got.Steps, "staging-reserved") {
					t.Fatal(got)
				}
				return
			}
			creationFailure(t, root, req, want)
		})
	}
}

func TestBlobCreationPeer(t *testing.T) {
	root := blobTree(t)
	must(t, os.Mkdir(filepath.Join(root, "ssd-b"), 0700))
	hdd := filepath.Join(root, "hdd")
	uploads := filepath.Join(hdd, "uploads")
	orphan := filepath.Join(uploads, strings.Repeat("0", 32))
	must(t, os.WriteFile(orphan, []byte("older orphan"), 0600))
	a, c := interruptedCreation(t, root, "ready-temp")
	before := blobSnapshot(t, root)
	b := createRequest(testData(), len(testData()))
	b.Blob, b.Peer, b.Finish = true, true, true
	done, pid := child(t, root, b)
	if done.Failure != "" || !isHex(done.Receipt, 16) {
		t.Fatal(done)
	}
	scan, _ := child(t, root, workerRequest{Blob: true, Peer: true, Scan: true})
	if scan.Failure != "" {
		t.Fatal(scan)
	}
	now := blobSnapshot(t, root)
	for _, path := range []string{orphan, filepath.Join(uploads, c.Upload), filepath.Join(root, "ssd", createdName), filepath.Join(root, "ssd", boundName)} {
		if before[path] == "" || now[path] != before[path] {
			t.Fatalf("peer changed %s", path)
		}
	}
	got, retry := child(t, root, a)
	if got.Failure != "" || slices.Contains(got.Steps, "staging-reserved") {
		t.Fatal(got)
	}
	r, _ := inspectCompletion(t, root)
	if r.Upload != c.Upload {
		t.Fatal("changed upload")
	}
	namesOnly(t, uploads, filepath.Base(orphan), c.Upload)
	after := blobSnapshot(t, root)
	for path, v := range now {
		if strings.HasPrefix(path, filepath.Join(hdd, "blobs")) || strings.HasPrefix(path, filepath.Join(root, "ssd-b")) || path == orphan {
			if after[path] != v {
				t.Fatalf("A changed B or orphan: %s", path)
			}
		}
	}
	t.Logf("B PID %d committed and scanned, A retry PID %d, original ID and orphan preserved", pid, retry)
}
