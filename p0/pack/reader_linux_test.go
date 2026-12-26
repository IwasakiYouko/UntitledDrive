// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Check bytes, directory entries and mutation timestamps (not atime).
// Also watch both directories for transient write opens and replacements.
func readOnlyWindow(t *testing.T, f tree) func() {
	t.Helper()
	same := snapshot(t, f)
	type stamp struct {
		inode             uint64
		modified, changed syscall.Timespec
	}
	stamps := func() map[string]stamp {
		m := map[string]stamp{}
		for _, p := range []string{f.meta, f.pack, f.guard(), filepath.Dir(f.meta), filepath.Dir(f.pack)} {
			info, err := os.Lstat(p)
			if os.IsNotExist(err) {
				continue
			}
			must(t, err)
			st := info.Sys().(*syscall.Stat_t)
			m[p] = stamp{st.Ino, st.Mtim, st.Ctim}
		}
		return m
	}
	before := stamps()
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	must(t, err)
	t.Cleanup(func() { syscall.Close(fd) })
	const writes = syscall.IN_MODIFY | syscall.IN_CLOSE_WRITE | syscall.IN_CREATE | syscall.IN_DELETE | syscall.IN_ATTRIB | syscall.IN_MOVED_FROM | syscall.IN_MOVED_TO
	for _, p := range []string{filepath.Dir(f.meta), filepath.Dir(f.pack)} {
		_, err = syscall.InotifyAddWatch(fd, p, writes)
		must(t, err)
	}
	return func() {
		t.Helper()
		same()
		if !maps.Equal(before, stamps()) {
			t.Fatal("reader changed filesystem metadata")
		}
		var events [4096]byte
		if _, err := syscall.Read(fd, events[:]); !errors.Is(err, syscall.EAGAIN) {
			t.Fatalf("write event or monitor failure: %v", err)
		}
	}
}

func TestPackReadFrozen(t *testing.T) {
	for _, name := range []string{"guard-replaced", "guard-durable", "off-center", "deleted", "corrupt"} {
		t.Run(name, func(t *testing.T) {
			f := seeded(t)
			stop := name
			id := uint64(2)
			if name == "deleted" {
				success(t, f.root, request{Delete: &id})
				stop = "guard-durable"
			}
			if name == "corrupt" {
				stop = "guard-durable"
			}
			run(t, f.root, request{Items: second(), Stop: stop})
			m := f.index(t)
			if name == "corrupt" {
				flip(t, f.pack, m.Rows[1].Offset+headerSize)
			}
			want := errGuard
			if name == "off-center" {
				want = errors.New("unverified partial payload")
				if len(read(t, f.pack)) != int(m.Pending[1].Offset)+headerSize+len(second()[1].Data)/3 {
					t.Fatal("wrong tail cut")
				}
			}
			same := readOnlyWindow(t, f)
			got := success(t, f.root, request{Read: []uint64{1, 2, 3, 4, 99}})
			if len(got.Steps) != 0 || got.Reads[0].Status != 200 || !bytes.Equal(got.Reads[0].Data, first()[0].Data) {
				t.Fatal("healthy prior record unavailable")
			}
			queryID(t, f, 1, "visible")
			two := got.Reads[1]
			switch name {
			case "deleted":
				queryID(t, f, 2, "invisible")
				if two.Status != 404 || len(two.Data) != 0 {
					t.Fatal("tombstone exposed content")
				}
			case "corrupt":
				if two.Status != 500 || !two.Alarm || len(two.Data) != 0 {
					t.Fatal("damaged body delivered")
				}
				queryID(t, f, 2, "unknown")
			default:
				if two.Status != 200 || !bytes.Equal(two.Data, first()[1].Data) {
					t.Fatal("second healthy record unavailable")
				}
			}
			for _, r := range got.Reads[2:] {
				if r.State != "unknown" || r.Status != 0 || len(r.Data) != 0 {
					t.Fatal("exposed tail or false negative")
				}
			}
			for _, id := range []uint64{3, 4, 99} {
				q := success(t, f.root, request{Query: &id})
				if q.Query != "unknown" || q.Confirm != nil {
					t.Fatalf("unexpected result for ID %d: %+v", id, q.Query)
				}
			}
			same()
			for _, id := range []uint64{1, 3} {
				unknownConfirm(t, f, request{Confirm: &id}, nil)
			}
			same()
			t.Logf("read-only: 1=200 2=%d 3,4,99=unknown; tree unchanged", two.Status)
			frozen(t, f, want)
		})
	}
}

func TestPackReadRefuse(t *testing.T) {
	for _, name := range []string{"restored", "index-missing", "index-damaged", "guard-missing", "foreign-guard", "wrong-pack", "wrong-batch", "short", "locked-index", "locked-pack"} {
		t.Run(name, func(t *testing.T) {
			f := seeded(t)
			saved := filepath.Join(f.root, "saved")
			var want string
			switch name {
			case "restored":
				// This old reservation looks exactly like a normal guard-ahead
				// interruption. Only external restore knowledge distinguishes it.
				old := success(t, f.root, request{Items: second(), Capture: true}).Saved
				id := uint64(1)
				success(t, f.root, request{Delete: &id})
				if !f.index(t).Rows[0].Deleted {
					t.Fatal("missing tombstone")
				}
				must(t, os.WriteFile(f.meta, old, 0600))
				if f.index(t).Rows[0].Deleted {
					t.Fatal("expected pre-deletion index")
				}
				want = errRestored.Error()
			case "index-missing":
				must(t, os.Rename(f.meta, saved))
				want = "open ssd/" + metaName + ": " + syscall.ENOENT.Error()
			case "index-damaged":
				flip(t, f.meta, 12)
				want = "metadata checksum or encoding"
			case "guard-missing":
				must(t, os.Rename(f.guard(), saved))
				want = "open hdd/packs/" + guardName + ": " + syscall.ENOENT.Error()
			case "foreign-guard":
				other := seeded(t)
				must(t, os.WriteFile(f.guard(), read(t, other.guard()), 0600))
				want = errGuard.Error()
			case "wrong-pack":
				m := f.index(t)
				must(t, os.Rename(f.pack, saved))
				must(t, os.WriteFile(f.pack, read(t, saved), 0600))
				must(t, syscall.Setxattr(f.pack, attr, []byte(m.Token), 1))
				want = "pack identity mismatch"
			case "wrong-batch":
				run(t, f.root, request{Items: second(), Stop: "guard-durable"})
				m := f.index(t)
				m.Next.ID = "different-batch-with-same-boundary"
				must(t, m.validate())
				raw, err := encode(m)
				must(t, err)
				must(t, os.WriteFile(f.meta, raw, 0600))
				want = errGuard.Error()
			case "short":
				must(t, os.Truncate(f.pack, f.index(t).end()-1))
				want = "short committed pack"
			case "locked-index", "locked-pack":
				path := f.pack
				if name == "locked-index" {
					path = filepath.Dir(f.meta)
				}
				file, err := os.Open(path)
				must(t, err)
				defer file.Close()
				must(t, syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
				want = syscall.EWOULDBLOCK.Error()
			}
			same := readOnlyWindow(t, f)
			id := uint64(1)
			for _, req := range []request{{Read: []uint64{1}}, {Query: &id}} {
				req.Restored = name == "restored"
				got := refuse(t, f.root, req)
				if got.Failure != want || len(got.Reads) != 0 || got.Confirm != nil ||
					req.Query != nil && got.Query != "unknown" {
					t.Fatalf("unexpected refusal: %+v", got)
				}
				same()
			}
			unknownConfirm(t, f, request{Confirm: &id, Restored: name == "restored"}, nil)
			same()
		})
	}
}
