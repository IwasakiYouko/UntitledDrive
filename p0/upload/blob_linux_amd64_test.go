// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"crypto/sha256"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func blobTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	// Provision the simulated mount layout in the fixture, never in the worker.
	for _, name := range []string{"ssd", "hdd", "hdd/uploads", "hdd/blobs"} {
		must(t, os.Mkdir(filepath.Join(root, name), 0700))
	}
	return root
}

func stagedBlob(t *testing.T) (string, trustedRecord) {
	t.Helper()
	root := blobTree(t)
	data := testData()
	req := createRequest(data, len(data))
	req.Blob = true
	got, _ := child(t, root, req)
	if got.Failure != "" {
		t.Fatal(got.Failure)
	}
	r, c := inspectCompletion(t, root)
	if r.Pool != blobPool || r.Offset != 265 || r.SyncIntent || c != (completion{}) {
		t.Fatal("unexpected initial blob state")
	}
	checkFile(t, filepath.Join(root, "hdd/uploads"), r.Upload, data)
	return root, r
}

// Call create directly on the locked instance, bypassing the worker.
func TestBlobCreateOnce(t *testing.T) {
	root := blobTree(t)
	e, err := openExperiment(root, false)
	must(t, err)
	defer e.close()
	e.volume = &blobVolume{}
	must(t, e.openVolume())
	data := testData()
	sum := sha256.Sum256(data)
	must(t, e.create(int64(len(data)), sum))
	_, err = e.advance(data)
	must(t, err)
	r, _, err := e.load()
	must(t, err)
	uploads := filepath.Join(root, "hdd", "uploads")
	entries, err := os.ReadDir(uploads)
	must(t, err)
	if len(entries) != 1 || entries[0].Name() != r.Upload || r.Offset != int64(len(data)) {
		t.Fatal("expected one staged upload")
	}
	checkFile(t, uploads, r.Upload, data)
	assertLocked(t, root)
	before := blobSnapshot(t, root)
	err = e.create(int64(len(data)), sum)
	if err != errUploadExists || e.volume.id != r.Upload || !maps.Equal(before, blobSnapshot(t, root)) {
		t.Fatalf("unsafe duplicate create: %v", err)
	}
	t.Logf("direct duplicate: %v; one %d-byte staging file, %d tree entries unchanged", err, len(data), len(before))
	now, _, err := e.load()
	must(t, err)
	if now != r {
		t.Fatal("original checkpoint or progress changed")
	}
	checkFile(t, uploads, r.Upload, data)
}

func TestBlobRecordIsolation(t *testing.T) {
	check := func(t *testing.T, root, want string) {
		t.Helper()
		before := blobSnapshot(t, root)
		for _, req := range []workerRequest{{Blob: true, Finish: true}, {Blob: true}, {Blob: true, Scan: true}} {
			got, pid := child(t, root, req)
			if got.Failure != want || got.Receipt != "" || len(got.Steps) != 0 || !maps.Equal(before, blobSnapshot(t, root)) {
				t.Fatalf("expected %q without changes, got %+v", want, got)
			}
			t.Logf("PID %d finish=%v scan=%v: %s; %d tree entries unchanged", pid, req.Finish, req.Scan, want, len(before))
		}
	}
	t.Run("old-pool", func(t *testing.T) {
		root, r := stagedBlob(t)
		r.Pool = "local-blob"
		raw, err := encodeMetadata(r)
		must(t, err)
		path := filepath.Join(root, "ssd", trustedName)
		must(t, os.WriteFile(path, raw, 0600))
		if !owned(path, r.Upload) {
			t.Fatal("lost metadata owner")
		}
		check(t, root, "unsupported trusted pool")
	})
	for _, stage := range []string{synced, completed} {
		t.Run("foreign-"+stage, func(t *testing.T) {
			root, _ := stagedBlob(t)
			other, _ := stagedBlob(t)
			stop := ""
			if stage == synced {
				stop = "synced-committed"
			}
			blobFinish(t, root, stop, "")
			blobFinish(t, other, stop, "")
			r, local := inspectCompletion(t, root)
			donor, foreign := inspectCompletion(t, other)
			if r.Upload == donor.Upload || local.Stage != stage || foreign.Stage != stage ||
				local.SHA256 != foreign.SHA256 || local.Binding == foreign.Binding {
				t.Fatal("expected independent successes for identical bytes")
			}
			// Copy only the donor's valid bytes onto the recipient's inode.
			// Keep its correct xattr so the binding check must reject it.
			raw, err := readPrivate(filepath.Join(other, "ssd", completionName))
			must(t, err)
			path := filepath.Join(root, "ssd", completionName)
			must(t, os.WriteFile(path, raw, 0600))
			if !owned(path, r.Upload) {
				t.Fatal("lost recipient owner")
			}
			check(t, root, "completion binding mismatch")
		})
	}
	for _, stage := range []string{synced, completed} {
		t.Run("frozen-"+stage, func(t *testing.T) {
			root, r := stagedBlob(t)
			if got := blobFinish(t, root, "", "data-synced"); got.Failure != syscall.EIO.Error() || got.Receipt != "" {
				t.Fatal(got)
			}
			now, c := inspectCompletion(t, root)
			r.SyncIntent = true
			if now != r || c != (completion{}) {
				t.Fatal("not frozen")
			}
			other, donor := stagedBlob(t)
			stop := ""
			if stage == synced {
				stop = "synced-committed"
			}
			blobFinish(t, other, stop, "")
			_, proof := inspectCompletion(t, other)
			if donor.Upload == r.Upload || proof.Stage != stage || proof.SHA256 != r.Want {
				t.Fatal("invalid donor")
			}
			raw, err := readPrivate(filepath.Join(other, "ssd", completionName))
			must(t, err)
			path := filepath.Join(root, "ssd", completionName)
			must(t, os.WriteFile(path, raw, 0600))
			must(t, mark(path, r.Upload))
			check(t, root, "completion binding mismatch")
		})
	}
	t.Run("missing-intent", func(t *testing.T) {
		root, _ := stagedBlob(t)
		blobFinish(t, root, "synced-committed", "")
		r, c := inspectCompletion(t, root)
		r.SyncIntent = false
		raw, err := encodeMetadata(r)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(root, "ssd", trustedName), raw, 0600))
		check(t, root, "completion binding mismatch")
		// Rebind the synthetic success to isolate the missing intent.
		c.Binding = digest(raw)
		proof, err := c.encode()
		must(t, err)
		must(t, os.WriteFile(filepath.Join(root, "ssd", completionName), proof, 0600))
		check(t, root, "completion without sync intent")
	})
}

func blobPath(root string, c completion) string {
	return filepath.Join(root, "hdd", "blobs", c.UUID[:2], c.UUID[2:4], c.UUID)
}

func blobFinish(t *testing.T, root, stop, fail string) workerResult {
	t.Helper()
	got, pid := child(t, root, workerRequest{Blob: true, Finish: true, Stop: stop, FailStep: fail})
	if stop == "" {
		t.Logf("finish PID %d, mode=%q failure=%q steps=%v", pid, got.Mode, got.Failure, got.Steps)
	}
	return got
}

func checkBlob(t *testing.T, root string, r trustedRecord, c completion, moved bool) {
	t.Helper()
	hdd := filepath.Join(root, "hdd")
	src := filepath.Join(hdd, "uploads")
	if moved {
		checkAbsent(t, src, r.Upload)
	} else {
		checkFile(t, src, r.Upload, testData())
	}
	var files []string
	must(t, filepath.WalkDir(filepath.Join(hdd, "blobs"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return err
	}))
	if c.Stage != "" && (c.SHA256 != digest(testData()) || !validUUID(c.UUID)) {
		t.Fatal("bad target tuple")
	}
	if !moved {
		if len(files) != 0 {
			t.Fatal("unexpected destination")
		}
		return
	}
	if c.Stage == "" || len(files) != 1 || files[0] != blobPath(root, c) {
		t.Fatalf("expected one recorded target, got %v", files)
	}
	info, err := os.Lstat(files[0])
	must(t, err)
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 || identity(info) != r.Identity || !owned(files[0], r.Upload) {
		t.Fatal("target inode or owner changed")
	}
	checkFile(t, filepath.Dir(files[0]), c.UUID, testData())
}

func ordered(t *testing.T, got workerResult, steps ...string) {
	t.Helper()
	rest := got.Steps
	for _, step := range steps {
		i := slices.Index(rest, step)
		if i < 0 {
			t.Fatalf("expected %v in %v", steps, got.Steps)
		}
		rest = rest[i+1:]
	}
}

func finishAndCheck(t *testing.T, root string, r trustedRecord, prior completion, moved bool) workerResult {
	t.Helper()
	var probe func() bool
	if moved {
		probe = accessProbe(t, blobPath(root, prior))
	}
	got := blobFinish(t, root, "", "")
	if got.Failure != "" || !isHex(got.Receipt, 16) {
		t.Fatalf("completion failed: %+v", got)
	}
	if moved && probe() != (prior.Stage != completed) {
		t.Fatal("unexpected target read on restart")
	}
	now, c := inspectCompletion(t, root)
	r.SyncIntent = true
	if r != now || c.Stage != completed || c.Receipt != got.Receipt ||
		prior.Stage != "" && (prior.UUID != c.UUID || prior.SHA256 != c.SHA256) ||
		prior.Stage == completed && prior.Receipt != got.Receipt {
		t.Fatal("changed target, receipt or S5 record")
	}
	if prior.Stage == "" || prior.Stage == synced {
		ordered(t, got, "level-1-parent-synced", "level-2-parent-synced", "target-synced", "source-synced", "renamed-committed", "completed-committed")
		if moved == slices.Contains(got.Steps, "before-rename") {
			t.Fatal("unexpected number of rename attempts")
		}
	}
	if prior.Stage != "" && (slices.Contains(got.Steps, "synced-temp") || slices.Contains(got.Steps, "data-sync")) {
		t.Fatal("retried content sync or regenerated an already committed target")
	}
	checkBlob(t, root, r, c, true)
	if moved && !probe() {
		t.Fatal("missing parent read control")
	}
	last, err := readPrivate(filepath.Join(root, "hdd", r.filename()))
	must(t, err)
	if digest(last) != r.Digest {
		t.Fatal("completion reclaimed checkpoint")
	}
	return got
}

func TestBlobRestart(t *testing.T) {
	for _, tc := range []struct {
		step, stage string
		moved       bool
	}{
		{"normal", "", false},
		{"synced-renamed", synced, false}, {"synced-committed", synced, false},
		{"level-1-created", synced, false}, {"level-2-created", synced, false}, {"before-rename", synced, false},
		{"renamed", synced, true}, {"target-synced", synced, true}, {"source-synced", synced, true},
		{"renamed-committed", renamed, true}, {"completed-temp", renamed, true}, {"completed-committed", completed, true},
	} {
		t.Run(tc.step, func(t *testing.T) {
			root, r := stagedBlob(t)
			if tc.step != "normal" {
				blobFinish(t, root, tc.step, "")
			}
			if tc.step == "synced-renamed" {
				refuseBlob(t, root, workerRequest{Blob: true, Finish: true, FailReadSync: true})
			}
			_, c := inspectCompletion(t, root)
			if c.Stage != tc.stage {
				t.Fatalf("unexpected stage %q", c.Stage)
			}
			checkBlob(t, root, r, c, tc.moved)
			last, err := readPrivate(filepath.Join(root, "hdd", r.filename()))
			must(t, err)
			if digest(last) != r.Digest {
				t.Fatal("lost last checkpoint")
			}
			got := finishAndCheck(t, root, r, c, tc.moved)
			if tc.step == "normal" {
				ordered(t, got, "sync-intent-temp", "sync-intent-renamed", "sync-intent-sync", "sync-intent-committed", "data-sync", "data-synced", "hash-verified", "synced-committed", "level-1-created", "level-1-parent-synced",
					"level-2-created", "level-2-parent-synced", "before-rename", "renamed", "target-synced", "source-synced", "renamed-committed", "completed-committed")
			}
		})
	}
}

func TestBlobSyncFailure(t *testing.T) {
	for _, tc := range []struct {
		step, stage string
		moved       bool
	}{
		{"synced-sync", synced, false}, {"level-1-parent-sync", synced, false},
		{"level-2-parent-sync", synced, false}, {"EXDEV", synced, false}, {"target-sync", synced, true},
		{"source-sync", synced, true}, {"renamed-sync", renamed, true}, {"completed-sync", completed, true},
	} {
		t.Run(tc.step, func(t *testing.T) {
			root, r := stagedBlob(t)
			got := blobFinish(t, root, "", tc.step)
			want := syscall.EIO
			if tc.step == "EXDEV" {
				want = syscall.EXDEV
			}
			if got.Receipt != "" || got.Failure != want.Error() {
				t.Fatalf("expected %v, got %+v", want, got)
			}
			_, c := inspectCompletion(t, root)
			if c.Stage != tc.stage {
				t.Fatalf("unexpected visible stage %q", c.Stage)
			}
			checkBlob(t, root, r, c, tc.moved)
			if tc.step == "synced-sync" {
				refuseBlob(t, root, workerRequest{Blob: true, Finish: true, FailReadSync: true})
			}
			if c.Stage != completed {
				scan, _ := child(t, root, workerRequest{Blob: true, Scan: true})
				if scan.Failure == "" {
					t.Fatal("authorized cleanup without transaction")
				}
			}
			if _, err := readPrivate(filepath.Join(root, "hdd", r.filename())); err != nil {
				t.Fatal(err)
			}
			retry := finishAndCheck(t, root, r, c, tc.moved)
			if tc.step == "level-1-parent-sync" || tc.step == "level-2-parent-sync" {
				level := strings.TrimSuffix(tc.step, "-parent-sync")
				if slices.Contains(retry.Steps, level+"-created") {
					t.Fatal("expected to reuse existing level")
				}
			}
		})
	}
}

// Do not follow a test link while comparing the two trees.
func blobSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	m := map[string]string{}
	must(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		value := seal(info)
		switch {
		case info.Mode().IsRegular():
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			value += digest(b)
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			value += target
		}
		m[path] = value
		return nil
	}))
	return m
}

func refuseBlob(t *testing.T, root string, req workerRequest) {
	t.Helper()
	before := blobSnapshot(t, root)
	got, pid := child(t, root, req)
	if got.Failure == "" || got.Receipt != "" || !maps.Equal(before, blobSnapshot(t, root)) {
		t.Fatalf("unsafe result PID %d: %+v", pid, got)
	}
	t.Logf("PID %d refused, tree unchanged: %s", pid, got.Failure)
}

func TestBlobTopLevel(t *testing.T) {
	for _, name := range []string{"uploads", "blobs"} {
		for _, kind := range []string{"absent", "symlink"} {
			t.Run(name+"-"+kind, func(t *testing.T) {
				root := blobTree(t)
				path := filepath.Join(root, "hdd", name)
				saved := filepath.Join(root, "standin")
				must(t, os.Rename(path, saved))
				if kind == "symlink" {
					must(t, os.Symlink(saved, path))
				}
				req := createRequest(testData(), 65)
				req.Blob = true
				refuseBlob(t, root, req)
			})
		}
	}
}

// Keep the declaration internally consistent so the original hash tests
// still exercise the actual data/target check, not an earlier binding error.
func changeExpected(t *testing.T, root, want string) {
	t.Helper()
	for _, name := range []string{createdName, boundName} {
		path := filepath.Join(root, "ssd", name)
		c, err := readCreation(path)
		must(t, err)
		c.Want = want
		must(t, os.WriteFile(path, c.encode(), 0600))
	}
}

func TestBlobConflict(t *testing.T) {
	for _, name := range []string{"both", "neither", "changed-source", "foreign-target", "foreign-renamed", "source-link", "target-link", "level-1-link", "level-2-link", "bad-uuid", "bad-sum", "hash-mismatch", "target-hash", "collision"} {
		t.Run(name, func(t *testing.T) {
			root, r := stagedBlob(t)
			hdd := filepath.Join(root, "hdd")
			src := filepath.Join(hdd, "uploads", r.Upload)
			saved := filepath.Join(root, "saved")
			switch name {
			case "hash-mismatch":
				r.Want = digest([]byte("different expected bytes"))
				changeExpected(t, root, r.Want)
				raw, err := encodeMetadata(r)
				must(t, err)
				must(t, os.WriteFile(filepath.Join(root, "ssd", trustedName), raw, 0600))
				got := blobFinish(t, root, "", "")
				if got.Failure != "whole-file SHA-256 mismatch" || got.Receipt != "" {
					t.Fatal("failed hash accepted")
				}
				ordered(t, got, "data-synced")
				checkAbsent(t, filepath.Join(root, "ssd"), completionName)
				checkStopped(t, root, r)
				return
			case "collision":
				got := blobFinish(t, root, "", "collision")
				if got.Failure != syscall.EEXIST.Error() || got.Receipt != "" {
					t.Fatalf("expected kernel EEXIST: %+v", got)
				}
				_, c := inspectCompletion(t, root)
				if c.Stage != synced {
					t.Fatal("advanced past collision")
				}
				checkFile(t, filepath.Dir(blobPath(root, c)), c.UUID, []byte("existing"))
				checkFile(t, filepath.Dir(src), r.Upload, testData())
				refuseBlob(t, root, workerRequest{Blob: true, Finish: true})
				return
			}
			step := "before-rename"
			switch name {
			case "foreign-target", "target-link", "target-hash":
				step = "renamed"
			case "foreign-renamed":
				step = "renamed-committed"
			case "changed-source", "source-link", "bad-uuid", "bad-sum":
				step = "synced-committed"
			}
			blobFinish(t, root, step, "")
			_, c := inspectCompletion(t, root)
			dst := blobPath(root, c)
			switch name {
			case "target-hash":
				// Keep the target inode, content and ownership intact. Supply
				// an internally bound but wrong expected digest to force the
				// independent target comparison, without changing permissions.
				r.Want = digest([]byte("alternate expectation"))
				changeExpected(t, root, r.Want)
				r.SyncIntent = true
				raw, err := encodeMetadata(r)
				must(t, err)
				must(t, os.WriteFile(filepath.Join(root, "ssd", trustedName), raw, 0600))
				c.Binding, c.SHA256 = digest(raw), r.Want
				b, err := c.encode()
				must(t, err)
				must(t, os.WriteFile(filepath.Join(root, "ssd", completionName), b, 0600))
				before := blobSnapshot(t, root)
				probe := accessProbe(t, dst)
				got := blobFinish(t, root, "", "")
				if !strings.Contains(got.Failure, "stored bytes disagree") || got.Receipt != "" || !probe() || !maps.Equal(before, blobSnapshot(t, root)) {
					t.Fatalf("missed target hash conflict: %+v", got)
				}
				return
			case "both":
				must(t, os.WriteFile(dst, testData(), 0400))
			case "neither":
				must(t, os.Rename(src, saved))
			case "foreign-target", "foreign-renamed", "changed-source":
				path := dst
				if name == "changed-source" {
					path = src
				}
				must(t, os.Rename(path, saved))
				must(t, os.WriteFile(path, testData(), 0600))
				must(t, mark(path, r.Upload)) // same bytes and tag, different inode
			case "source-link", "target-link", "level-1-link", "level-2-link":
				path := map[string]string{"source-link": src, "target-link": dst, "level-1-link": filepath.Dir(filepath.Dir(dst)), "level-2-link": filepath.Dir(dst)}[name]
				must(t, os.Rename(path, saved))
				must(t, os.Symlink(saved, path))
			case "bad-uuid", "bad-sum":
				if name == "bad-uuid" {
					c.UUID = "../not-a-target"
				} else {
					c.SHA256 = digest([]byte("different"))
				}
				raw, err := c.encode()
				must(t, err)
				must(t, os.WriteFile(filepath.Join(root, "ssd", completionName), raw, 0600))
			}
			refuseBlob(t, root, workerRequest{Blob: true, Finish: true})
			refuseBlob(t, root, workerRequest{Blob: true, Scan: true})
		})
	}
}

func TestBlobScan(t *testing.T) {
	for _, name := range []string{"normal", "changed-target", "source-reappeared", "missing-blobs"} {
		t.Run(name, func(t *testing.T) {
			root, r := stagedBlob(t)
			blobFinish(t, root, "renamed-committed", "")
			refuseBlob(t, root, workerRequest{Blob: true, Scan: true})
			_, c := inspectCompletion(t, root)
			got := finishAndCheck(t, root, r, c, true)
			hdd := filepath.Join(root, "hdd")
			dst := blobPath(root, c)
			switch name {
			case "changed-target":
				must(t, os.Rename(dst, filepath.Join(root, "saved")))
				must(t, os.WriteFile(dst, testData(), 0400))
			case "source-reappeared":
				must(t, os.WriteFile(filepath.Join(hdd, "uploads", r.Upload), []byte("foreign"), 0600))
			case "missing-blobs":
				must(t, os.Rename(filepath.Join(hdd, "blobs"), filepath.Join(root, "saved")))
			}
			repeat := func() {
				before := blobSnapshot(t, root)
				ret := blobFinish(t, root, "", "")
				if ret.Mode != completed || ret.Receipt != got.Receipt || ret.Failure != "" || len(ret.Steps) != 0 || !maps.Equal(before, blobSnapshot(t, root)) {
					t.Fatal("repeat changed state")
				}
			}
			repeat()
			if name != "normal" {
				refuseBlob(t, root, workerRequest{Blob: true, Scan: true})
				return
			}
			for range 2 {
				probe := accessProbe(t, dst)
				scan, pid := child(t, root, workerRequest{Blob: true, Scan: true})
				if scan.Failure != "" || !probe() {
					t.Fatalf("expected verified scan: %+v", scan)
				}
				t.Logf("scan PID %d, target read observed, steps=%v", pid, scan.Steps)
				checkAbsent(t, hdd, r.filename())
				checkBlob(t, root, r, c, true)
				repeat()
			}
		})
	}
}
