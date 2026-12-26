// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Include metadata in the comparison to detect a same-byte replacement.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, dir := range []string{"ssd", "hdd"} {
		entries, err := os.ReadDir(filepath.Join(root, dir))
		must(t, err)
		for _, entry := range entries {
			name := filepath.Join(dir, entry.Name())
			info, err := entry.Info()
			must(t, err)
			if !info.Mode().IsRegular() {
				t.Fatal("unexpected non-file")
			}
			b, err := os.ReadFile(filepath.Join(root, name))
			must(t, err)
			files[name] = seal(info) + digest(b)
		}
	}
	return files
}

func unchanged(t *testing.T, root string, before map[string]string) {
	t.Helper()
	if !maps.Equal(before, snapshot(t, root)) {
		t.Fatal("file set, metadata or contents changed")
	}
}

func inspectCompletion(t *testing.T, root string) (trustedRecord, completion) {
	t.Helper()
	// Observe visible bytes only. The parent must not complete a missing
	// directory sync on behalf of the recovery process.
	r, err := readMetadata(filepath.Join(root, "ssd", trustedName))
	must(t, err)
	c, err := readCompletion(filepath.Join(root, "ssd", completionName), r)
	if os.IsNotExist(err) {
		return r, completion{}
	}
	must(t, err)
	return r, c
}

func interruptFinal(t *testing.T, step string) (string, []byte) {
	t.Helper()
	root, data := t.TempDir(), testData()
	req := createRequest(data, 65)
	req.Tail, req.Finish, req.Stop = data[65:], true, step
	child(t, root, req)
	return root, data
}

func scanWorker(t *testing.T, root, fail string) workerResult {
	t.Helper()
	got, pid := child(t, root, workerRequest{Scan: true, FailStep: fail})
	if got.Mode != "scan" || got.Receipt != "" || fail == "" && got.Failure != "" || fail != "" && got.Failure != syscall.EIO.Error() {
		t.Fatalf("scan %q: %+v", fail, got)
	}
	t.Logf("scan PID %d, injected %q, failure %q", pid, fail, got.Failure)
	return got
}

func rejectUnchanged(t *testing.T, root string, req workerRequest) {
	t.Helper()
	before := snapshot(t, root)
	got, _ := child(t, root, req)
	if got.Failure == "" || got.Receipt != "" {
		t.Fatalf("expected refusal: %+v", got)
	}
	unchanged(t, root, before)
}

func replay(t *testing.T, root string, want string) {
	t.Helper()
	before := snapshot(t, root)
	got, pid := child(t, root, workerRequest{Finish: true})
	if got.Mode != completed || got.Failure != "" || got.Receipt != want || !isHex(want, 16) {
		t.Fatalf("PID %d failed to replay original receipt", pid)
	}
	unchanged(t, root, before)
	t.Logf("completed PID %d, original receipt, both trees unchanged", pid)
}

func TestCompletionBoundary(t *testing.T) {
	for _, tc := range []struct{ stop, stage, mode string }{
		{"renamed", prepared, "retry-rename-sync"},
		{"renamed-committed", renamed, "retry-transaction"},
		{"completed-temp", renamed, "retry-transaction"},
		{"completed-renamed", completed, completed},
		{"completed-committed", completed, completed},
	} {
		t.Run(tc.stop, func(t *testing.T) {
			root, data := interruptFinal(t, tc.stop)
			hdd := filepath.Join(root, "hdd")
			// A failed requery can neither report success nor authorize GC.
			rejectUnchanged(t, root, workerRequest{Finish: true, FailReadSync: true})
			rejectUnchanged(t, root, workerRequest{Scan: true, FailReadSync: true})
			r, c := inspectCompletion(t, root)
			if c.Stage != tc.stage || r.Generation != 2 || r.Offset != 265 {
				t.Fatalf("unexpected stage %q", c.Stage)
			}
			checkFile(t, hdd, final, data)
			last, err := readPrivate(filepath.Join(hdd, r.filename()))
			must(t, err)
			if digest(last) != r.Digest {
				t.Fatal("last checkpoint missing or corrupt")
			}
			// S7 already removed the superseded generation and merged suffix.
			if len(checkpoints(t, root)) != 1 {
				t.Fatal("incorrect S7 generation")
			}
			checkAbsent(t, hdd, "pending-"+r.Digest)
			if c.Stage != completed {
				rejectUnchanged(t, root, workerRequest{Scan: true})
			}
			var candidate completion
			if tc.stop == "completed-temp" {
				names, err := filepath.Glob(filepath.Join(root, "ssd", ".finish-*"))
				must(t, err)
				if len(names) != 1 {
					t.Fatal("missing uncommitted candidate")
				}
				candidate, err = readCompletion(names[0], r)
				must(t, err)
				if candidate.Stage != completed {
					t.Fatal("wrong temporary transaction")
				}
			}
			accessed := accessProbe(t, filepath.Join(hdd, r.filename()))
			before := snapshot(t, root)
			if !accessed() {
				t.Fatal("missing parent checkpoint read control")
			}
			got := verifyRecovery(t, root, workerRequest{Finish: true}, tc.mode, 2, 265, data)
			if c.Stage == completed {
				if got.Receipt != c.Receipt || accessed() {
					t.Fatal("completed replay used checkpoint or replaced receipt")
				}
				unchanged(t, root, before)
			}
			_, done := inspectCompletion(t, root)
			if done.Stage != completed || done.Receipt != got.Receipt || got.Receipt == candidate.Receipt {
				t.Fatal("adopted temporary or lost original result")
			}
			checkFile(t, hdd, r.filename(), last)
			replay(t, root, done.Receipt)
			scanWorker(t, root, "")
			checkAbsent(t, hdd, r.filename())
			checkFile(t, hdd, final, data)
			if files, err := os.ReadDir(filepath.Join(root, "ssd")); err != nil || len(files) != 4 {
				t.Fatal("wrong SSD survivors")
			}
			replay(t, root, done.Receipt)
			clean := snapshot(t, root)
			scanWorker(t, root, "")
			unchanged(t, root, clean)
		})
	}
}

func TestInterruptedS7(t *testing.T) {
	root, data := t.TempDir(), testData()
	req := createRequest(data, 65)
	req.Tail, req.Stop = data[65:82], "S6"
	child(t, root, req)
	r, _ := inspectCompletion(t, root)
	hdd := filepath.Join(root, "hdd")
	unknown := "pending-" + digest([]byte("other attempt"))
	must(t, os.WriteFile(filepath.Join(hdd, unknown), []byte("uncertain"), 0600))
	must(t, mark(filepath.Join(hdd, unknown), r.Upload))
	checkFile(t, hdd, "pending-"+r.Digest, data[65:82])
	if len(checkpoints(t, root)) != 2 {
		t.Fatal("missing superseded generation")
	}
	scanWorker(t, root, "")
	checkFile(t, hdd, staging, data[:82])
	checkFile(t, hdd, unknown, []byte("uncertain"))
	checkAbsent(t, hdd, "pending-"+r.Digest)
	if names := checkpoints(t, root); len(names) != 1 || filepath.Base(names[0]) != r.filename() {
		t.Fatal("wrong S7 survivors")
	}
}

func TestCompletionScan(t *testing.T) {
	for _, name := range []string{"remove", "remove-last", "scan-final-sync", "scan-sync", "foreign-target", "damaged-current", "missing-record", "corrupt-record", "binding", "staging-conflict"} {
		t.Run(name, func(t *testing.T) {
			root, data := interruptFinal(t, "S6")
			hdd, ssd := filepath.Join(root, "hdd"), filepath.Join(root, "ssd")
			r, _ := inspectCompletion(t, root)
			old, err := filepath.Glob(filepath.Join(hdd, "checkpoint.1.*"))
			must(t, err)
			if len(old) != 1 {
				t.Fatal("missing old generation")
			}
			pending := "pending-" + r.Digest
			checkFile(t, hdd, pending, data[65:])
			rejectUnchanged(t, root, workerRequest{Scan: true})
			// Completing after an S6 crash does not implicitly run S7 or GC.
			got := verifyRecovery(t, root, workerRequest{Finish: true}, "publish-ready", 2, 265, data)
			_, c := inspectCompletion(t, root)
			if c.Receipt != got.Receipt {
				t.Fatal("wrong disk result")
			}
			checkFile(t, hdd, pending, data[65:])
			if len(checkpoints(t, root)) != 2 {
				t.Fatal("request collected recovery evidence")
			}
			other := lab(t, data, 65)
			foreign, _, err := other.load()
			must(t, err)
			foreignBytes, err := readPrivate(other.content(foreign.filename()))
			must(t, err)
			unknown := "pending-" + digest([]byte("unknown"))
			alien := "pending-" + digest([]byte("foreign"))
			protected := map[string][]byte{foreign.filename(): foreignBytes, unknown: []byte("unknown"), alien: []byte("foreign"), "checkpoint.1.partial.json": []byte("{")}
			for file, b := range protected {
				path := filepath.Join(hdd, file)
				must(t, os.WriteFile(path, b, 0600))
				if file == alien || file == foreign.filename() {
					must(t, mark(path, foreign.Upload))
				}
				if file == "checkpoint.1.partial.json" {
					must(t, mark(path, r.Upload))
				}
			}
			record := filepath.Join(ssd, completionName)
			switch name {
			case "foreign-target":
				must(t, os.Rename(filepath.Join(hdd, final), filepath.Join(hdd, "saved")))
				must(t, os.WriteFile(filepath.Join(hdd, final), data, 0400))
			case "damaged-current":
				must(t, os.WriteFile(filepath.Join(hdd, r.filename()), []byte("{"), 0600))
			case "missing-record":
				must(t, os.Rename(record, record+".saved"))
			case "corrupt-record":
				must(t, os.WriteFile(record, []byte("{"), 0600))
			case "binding":
				c.Binding = strings.Repeat("0", 64)
				b, err := c.encode()
				must(t, err)
				must(t, os.WriteFile(record, b, 0600))
			case "staging-conflict":
				must(t, os.WriteFile(filepath.Join(hdd, staging), []byte("preserve"), 0600))
			}
			switch name {
			case "missing-record", "corrupt-record", "binding":
				rejectUnchanged(t, root, workerRequest{Finish: true})
				rejectUnchanged(t, root, workerRequest{Scan: true})
				return
			case "foreign-target", "damaged-current", "staging-conflict":
				replay(t, root, got.Receipt)
				rejectUnchanged(t, root, workerRequest{Scan: true})
				return
			}
			replay(t, root, got.Receipt)
			before := snapshot(t, root)
			scanWorker(t, root, name)
			if name == "remove-last" || name == "scan-final-sync" {
				checkAbsent(t, hdd, filepath.Base(old[0]))
				checkAbsent(t, hdd, pending)
				if name == "scan-final-sync" {
					checkAbsent(t, hdd, r.filename())
					checkFile(t, hdd, final, data)
				} else if _, err := readPrivate(filepath.Join(hdd, r.filename())); err != nil {
					t.Fatal(err)
				}
			} else {
				unchanged(t, root, before)
			}
			replay(t, root, got.Receipt)
			rescan := scanWorker(t, root, "")
			if name == "scan-final-sync" {
				if strings.Join(rescan.Steps, ",") != "scan-sync,scan-final-sync,scan-final-synced" {
					t.Fatalf("expected sync without another removal: %v", rescan.Steps)
				}
				t.Logf("rescan after last unlink: %v", rescan.Steps)
			}
			for _, file := range []string{r.filename(), filepath.Base(old[0]), pending} {
				checkAbsent(t, hdd, file)
			}
			for file, b := range protected {
				checkFile(t, hdd, file, b)
			}
			checkFile(t, hdd, final, data)
			replay(t, root, got.Receipt)
		})
	}
}

func TestCompletionSyncFailure(t *testing.T) {
	for _, tc := range []struct{ step, stage, mode string }{
		{"publish-sync", prepared, "retry-rename-sync"},
		{"renamed-sync", renamed, "retry-transaction"},
		{"completed-sync", completed, completed},
	} {
		t.Run(tc.step, func(t *testing.T) {
			root, data := interruptFinal(t, "S6")
			hdd := filepath.Join(root, "hdd")
			before := snapshot(t, root)
			got, pid := child(t, root, workerRequest{Finish: true, FailStep: tc.step})
			if got.Failure != syscall.EIO.Error() || got.Receipt != "" {
				t.Fatalf("incorrect sync outcome: %+v", got)
			}
			r, c := inspectCompletion(t, root)
			if c.Stage != tc.stage {
				t.Fatalf("unexpected stage %q", c.Stage)
			}
			t.Logf("PID %d injected %s, visible %q, no receipt returned", pid, tc.step, c.Stage)
			checkFile(t, hdd, final, data)
			checkAbsent(t, hdd, staging)
			after := snapshot(t, root)
			for path, proof := range before {
				if path != "hdd/"+staging && after[path] != proof {
					t.Fatalf("lost evidence %s", path)
				}
			}
			rejectUnchanged(t, root, workerRequest{Scan: true, FailReadSync: true})
			if c.Stage != completed {
				rejectUnchanged(t, root, workerRequest{Scan: true})
			}
			if tc.step == "publish-sync" {
				rejectUnchanged(t, root, workerRequest{Finish: true, FailStep: tc.step})
			}
			retry := verifyRecovery(t, root, workerRequest{Finish: true}, tc.mode, 2, 265, data)
			if c.Stage == completed && retry.Receipt != c.Receipt {
				t.Fatal("changed receipt on requery")
			}
			checkFile(t, hdd, "pending-"+r.Digest, data[65:])
			if len(checkpoints(t, root)) != 2 {
				t.Fatal("retry removed evidence")
			}
			scanWorker(t, root, "")
			checkAbsent(t, hdd, r.filename())
			checkAbsent(t, hdd, "pending-"+r.Digest)
			checkFile(t, hdd, final, data)
		})
	}
}
