// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

func (f tree) guard() string { return f.pack + ".guard" }

// Include candidates, absence and unrelated files, not just pack length.
func snapshot(t *testing.T, f tree) func() {
	t.Helper()
	collect := func() map[string]string {
		values := map[string]string{}
		for _, dir := range []string{filepath.Dir(f.meta), filepath.Dir(f.pack)} {
			entries, err := os.ReadDir(dir)
			must(t, err)
			for _, e := range entries {
				path := filepath.Join(dir, e.Name())
				info, err := e.Info()
				must(t, err)
				if info.Mode()&os.ModeSymlink != 0 {
					target, err := os.Readlink(path)
					must(t, err)
					values[path] = "link:" + target
				} else {
					values[path] = "file:" + string(read(t, path))
				}
			}
		}
		return values
	}
	before := collect()
	return func() {
		t.Helper()
		if !maps.Equal(before, collect()) {
			t.Fatal("file set or contents changed")
		}
	}
}

func queryID(t *testing.T, f tree, id uint64, state visibility) {
	t.Helper()
	got := run(t, f.root, request{Query: &id})
	if got.Query != state || got.Confirm != nil || len(got.Reads) != 0 || len(got.Acks) != 0 || len(got.Steps) != 0 ||
		state != "unknown" && got.Failure != "" {
		t.Fatalf("ID %d expected visibility %s, got %+v", id, state, got)
	}
}

func confirmID(t *testing.T, f tree, id uint64) entry {
	t.Helper()
	got := success(t, f.root, request{Confirm: &id})
	if got.Confirm == nil || got.Confirm.State != "committed" || got.Confirm.Receipt == nil ||
		!slices.Equal(got.Steps, []string{"confirm-sync", "confirm-synced", "confirm-reloaded", "confirm-verified"}) {
		t.Fatalf("ID %d not confirmed: %+v", id, got)
	}
	return *got.Confirm.Receipt
}

func unknownConfirm(t *testing.T, f tree, req request, want error) {
	t.Helper()
	got := refuse(t, f.root, req)
	if got.Confirm == nil || got.Confirm.State != "unknown" || got.Confirm.Receipt != nil ||
		len(got.Reads) != 0 || want != nil && got.Failure != want.Error() {
		t.Fatalf("expected unknown ID %d: %+v", *req.Confirm, got)
	}
}

func frozen(t *testing.T, f tree, want error) {
	t.Helper()
	same := snapshot(t, f)
	id := uint64(1)
	for _, req := range []request{{Recover: true}, {Items: []item{data(5, "new")}}, {Delete: &id}} {
		got := refuse(t, f.root, req)
		if want != nil && got.Failure != want.Error() {
			t.Fatalf("expected %v, got %s", want, got.Failure)
		}
		same()
	}
	queryID(t, f, 3, "unknown")
	same()
}

// Two records of 16 + 5 bytes per batch. Capture the precise reservation
// used by the writer, rather than fabricating a lookalike after the fact.
func TestPackRollback(t *testing.T) {
	for _, name := range []string{"acknowledged", "zero-ack", "same-content-new-batch", "one-committed", "short-one"} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t)
			success(t, f.root, request{Items: []item{data(1, "aaaaa"), data(2, "bbbbb")}})
			if len(read(t, f.pack)) != 42 {
				t.Fatal("wrong first boundary")
			}
			batch2 := []item{data(3, "ccccc"), data(4, "ddddd")}
			req := request{Items: batch2, Capture: true}
			var earlier []byte
			if name == "same-content-new-batch" || name == "one-committed" {
				earlier = run(t, f.root, request{Items: batch2, Stop: "reserved-durable", Capture: true}).Saved
				success(t, f.root, request{Recover: true})
				if name == "one-committed" {
					req.Items = batch2[:1]
				}
			}
			if name == "zero-ack" {
				req.Stop = "commit-durable"
			}
			done := run(t, f.root, req)
			if done.Failure != "" || req.Stop != "" && len(done.Acks) != 0 || req.Stop == "" && len(done.Acks) != len(req.Items) {
				t.Fatal("wrong receipt count")
			}
			idx := f.index(t)
			current, pack := read(t, f.meta), read(t, f.pack)
			if len(pack) != 42+21*len(req.Items) || len(idx.Rows) != 2+len(req.Items) {
				t.Fatal("wrong committed length")
			}
			for i, it := range req.Items {
				if confirmID(t, f, it.ID) != idx.Rows[2+i] {
					t.Fatal("missing initial result")
				}
			}
			saved := done.Saved
			if earlier != nil {
				saved = earlier
			}
			must(t, os.WriteFile(f.meta, saved, 0600))
			stale := f.index(t)
			if len(stale.Pending) != 2 || stale.end() != 42 || stale.Next.After != 84 ||
				(stale.Next.ID == idx.Last.ID) != (earlier == nil) {
				t.Fatal("wrong reservation or batch identity")
			}
			if name == "short-one" {
				must(t, os.Truncate(f.pack, 63))
			}
			before := len(read(t, f.pack))
			frozen(t, f, errGuard)
			queryID(t, f, 4, "unknown")
			t.Logf("index rollback: pack %d -> %d, old boundary 42, original acks=%d", before, len(read(t, f.pack)), len(done.Acks))
			if name == "same-content-new-batch" {
				// Isolate the ID check even when both last boundaries are
				// identical. This alternate committed index is synthetic.
				alternate := idx
				alternate.Last = stale.Next
				must(t, alternate.validate())
				raw, err := encode(alternate)
				must(t, err)
				must(t, os.WriteFile(f.meta, raw, 0600))
				frozen(t, f, errGuard)
			}
			// Only the test restores the independently saved current index.
			must(t, os.WriteFile(f.meta, current, 0600))
			if name == "short-one" {
				frozen(t, f, errors.New("short committed pack"))
				return
			}
			same := snapshot(t, f)
			for i, it := range req.Items {
				got := success(t, f.root, request{Read: []uint64{it.ID}})
				if !bytes.Equal(got.Reads[0].Data, it.Data) || confirmID(t, f, it.ID) != idx.Rows[2+i] {
					t.Fatal("wrong data after restoring index")
				}
			}
			repeat := success(t, f.root, request{Items: req.Items})
			if !slices.Equal(repeat.Acks, idx.Rows[2:]) || slices.Contains(repeat.Steps, "record") {
				t.Fatal("duplicate append")
			}
			same()
		})
	}
}

func TestPackGuard(t *testing.T) {
	for _, stage := range []string{"guard-replaced", "guard-durable", "guard-sync", "commit-temp", "commit-temp-error"} {
		t.Run(stage, func(t *testing.T) {
			f := seeded(t)
			req := request{Items: second(), Capture: true, Stop: stage}
			if stage == "guard-sync" || stage == "commit-temp-error" {
				req.Stop = ""
				req.Fail = "guard-sync"
				if stage == "commit-temp-error" {
					req.Fail = "commit-temp"
				}
			}
			got := run(t, f.root, req)
			if len(got.Acks) != 0 || req.Fail != "" && got.Failure != syscall.EIO.Error() || !bytes.Equal(got.Saved, read(t, f.meta)) {
				t.Fatal("unexpected commit")
			}
			if stage == "guard-sync" && slices.Contains(got.Steps, "commit-temp") {
				t.Fatal("started index commit after guard sync failure")
			}
			m := f.index(t)
			want, err := guardBytes(m, m.Next)
			must(t, err)
			if !bytes.Equal(want, read(t, f.guard())) || int64(len(read(t, f.pack))) != m.Next.After {
				t.Fatal("expected guard ahead")
			}
			frozen(t, f, errGuard)
		})
	}
}

func TestPackGuardInvalid(t *testing.T) {
	for _, name := range []string{"missing", "damaged", "foreign", "rollback", "old-version", "old-index", "index-missing", "index-rollback"} {
		t.Run(name, func(t *testing.T) {
			f := seeded(t)
			oldGuard, oldIndex := read(t, f.guard()), read(t, f.meta)
			success(t, f.root, request{Items: second()})
			switch name {
			case "missing":
				must(t, os.Rename(f.guard(), filepath.Join(f.root, "saved")))
			case "damaged":
				flip(t, f.guard(), 12)
			case "foreign":
				other := seeded(t)
				success(t, other.root, request{Items: second()})
				must(t, os.WriteFile(f.guard(), read(t, other.guard()), 0600))
			case "rollback":
				must(t, os.WriteFile(f.guard(), oldGuard, 0600))
			case "old-version":
				must(t, os.WriteFile(f.guard(), []byte(`{"Version":0}`), 0600))
			case "old-index":
				m := f.index(t)
				m.Version = 1
				raw, err := encode(m)
				must(t, err)
				must(t, os.WriteFile(f.meta, raw, 0600))
			case "index-missing":
				must(t, os.Rename(f.meta, filepath.Join(f.root, "saved")))
			case "index-rollback":
				must(t, os.WriteFile(f.meta, oldIndex, 0600))
			}
			frozen(t, f, nil)
		})
	}
}

func TestPackExplicit(t *testing.T) {
	f := seeded(t)
	prefix := read(t, f.pack)
	run(t, f.root, request{Items: second(), Stop: "first-body"})
	same := snapshot(t, f)
	id := uint64(1)
	for _, req := range []request{{Items: second()}, {Delete: &id}} {
		if refuse(t, f.root, req).Failure != errPending.Error() {
			t.Fatal("implicit recovery")
		}
		same()
	}
	success(t, f.root, request{})
	queryID(t, f, 3, "unknown")
	queryID(t, f, 1, "visible")
	unknownConfirm(t, f, request{Confirm: &id}, errPending)
	if refuse(t, f.root, request{Recover: true, Restored: true}).Failure != errRestored.Error() {
		t.Fatal("restored database allowed")
	}
	same()
	success(t, f.root, request{Recover: true})
	if !bytes.Equal(prefix, read(t, f.pack)) {
		t.Fatal("unsafe trim")
	}
	success(t, f.root, request{Items: second()})
	checkVisible(t, f, true)
}

func TestPackReceiptPipe(t *testing.T) {
	for _, mode := range []string{"unread", "closed"} {
		t.Run(mode, func(t *testing.T) {
			f := seeded(t)
			req := request{Items: second(), Pipe: mode}
			if mode == "unread" {
				req.Stop = "ack"
			}
			got := run(t, f.root, req)
			if len(got.Acks) != 0 || mode == "closed" && (len(got.Steps) == 0 || got.Steps[len(got.Steps)-1] != "commit-durable") {
				t.Fatal("unexpected acknowledgment")
			}
			if mode == "closed" && got.Failure != syscall.EPIPE.Error() {
				t.Fatalf("expected EPIPE, got %q", got.Failure)
			}
			same := snapshot(t, f)
			checkVisible(t, f, true)
			for i, e := range f.index(t).Rows[2:] {
				if confirmID(t, f, uint64(i+3)) != e {
					t.Fatal("lost receipt")
				}
			}
			same()
		})
	}
}

// Exercise the methods on a live instance, without the worker's reopen.
func TestPackInstance(t *testing.T) {
	for _, name := range []string{"commit-stale", "delete-stale", "write-error", "sync-error", "delete-temp"} {
		t.Run(name, func(t *testing.T) {
			f := seeded(t)
			s, err := openStore(f.root)
			must(t, err)
			defer s.close()
			original := s.meta.Rows[0]
			want := error(syscall.EIO)
			switch name {
			case "commit-stale", "delete-stale":
				flip(t, f.guard(), 12)
				want = errGuard
			case "write-error":
				s.write = func([]byte) (int, error) { return 0, syscall.EIO }
			case "sync-error", "delete-temp":
				s.point = func(step string) error {
					if step == "batch-synced" || step == "delete-temp" {
						return syscall.EIO
					}
					return nil
				}
			}
			before := snapshot(t, f)
			if name == "delete-stale" || name == "delete-temp" {
				err = s.markDeleted(1)
			} else {
				_, err = s.commit(second())
			}
			if !errors.Is(err, want) || s.meta.Rows[0] != original || s.meta.DeletedBytes != 0 {
				t.Fatalf("wrong failure or aliased row: %v", err)
			}
			if want == errGuard {
				before()
			}
			same := snapshot(t, f)
			s.point = func(string) error { return nil }
			s.write = s.file.Write
			if _, err = s.commit(second()); err != errStopped || s.markDeleted(1) != errStopped ||
				s.recover() != errStopped || s.writable() != errStopped {
				t.Fatal("failed instance remained usable")
			}
			same()
		})
	}
}
