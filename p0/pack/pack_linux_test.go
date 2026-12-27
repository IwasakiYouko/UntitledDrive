// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

type tree struct {
	root, pack, meta, other string
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return data
}

func (f tree) index(t *testing.T) index {
	t.Helper()
	m, err := readIndex(f.meta) // Observe only. The next child owns the sync.
	must(t, err)
	return m
}

func syncDir(t *testing.T, path string) {
	d, err := os.Open(path)
	must(t, err)
	must(t, d.Sync())
	must(t, d.Close())
}

func fixture(t *testing.T) tree {
	t.Helper()
	root := t.TempDir()
	ssd, packs := filepath.Join(root, "ssd"), filepath.Join(root, "hdd/packs")
	for _, dir := range []string{ssd, filepath.Join(root, "hdd"), packs} {
		must(t, os.Mkdir(dir, 0700))
	}
	f := tree{root, filepath.Join(packs, packName), filepath.Join(ssd, metaName), filepath.Join(packs, "other.pack")}
	must(t, os.WriteFile(f.other, []byte("unrelated"), 0600))
	p, err := os.OpenFile(f.pack, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	must(t, err)
	token := rand.Text()
	must(t, syscall.Setxattr(f.pack, attr, []byte(token), 1))
	must(t, p.Sync())
	st, err := p.Stat()
	must(t, err)
	must(t, p.Close())
	syncDir(t, packs)
	stat := st.Sys().(*syscall.Stat_t)
	m := index{Version: 2, Pack: packName, Device: uint64(stat.Dev), Inode: stat.Ino, Token: token}
	// Provision the independent guard exactly once, with the empty pack.
	g, err := guardBytes(m, m.Last)
	must(t, err)
	initial, err := os.OpenFile(f.guard(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(t, err)
	_, err = initial.Write(g)
	must(t, err)
	must(t, initial.Sync())
	must(t, initial.Close())
	syncDir(t, packs)
	raw, err := encode(m)
	must(t, err)
	idx, err := os.OpenFile(f.meta, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(t, err)
	_, err = idx.Write(raw)
	must(t, err)
	must(t, idx.Sync())
	must(t, idx.Close())
	syncDir(t, ssd)
	t.Cleanup(func() {
		if string(read(t, f.other)) != "unrelated" {
			t.Error("other pack changed")
		}
	})
	return f
}

func data(id uint64, body string) item {
	sum := sha256.Sum256([]byte(body))
	return item{id, []byte(body), &sum}
}

func first() []item  { return []item{data(1, "123456789"), data(2, "keep-last-in-first")} }
func second() []item { return []item{data(3, "next-unique-marker-A"), data(4, "next-unique-marker-B")} }

func seeded(t *testing.T) tree {
	t.Helper()
	f := fixture(t)
	success(t, f.root, request{Items: first()})
	return f
}

func checkVisible(t *testing.T, f tree, all bool) {
	t.Helper()
	m := f.index(t)
	ids := []uint64{1, 2, 3, 4}
	n := 2
	if all {
		n = 4
	}
	if len(m.Rows) != n || !slices.Equal(m.Tasks, ids[:n]) {
		t.Fatalf("partial records/tasks: %v", m.Tasks)
	}
	got := success(t, f.root, request{Read: ids})
	for i, it := range append(first(), second()...) {
		r := got.Reads[i]
		if i < n {
			if r.Status != 200 || r.Alarm || !bytes.Equal(r.Data, it.Data) {
				t.Fatalf("bad record %d", it.ID)
			}
		} else if len(m.Pending) != 0 {
			if r.Status != 0 || r.State != "unknown" || len(r.Data) != 0 {
				t.Fatal("pending bytes or false negative")
			}
		} else if r.Status != 404 || len(r.Data) != 0 {
			t.Fatal("uncommitted data visible")
		}
	}
}

func unchanged(t *testing.T, f tree, pack, meta []byte) {
	t.Helper()
	if !bytes.Equal(pack, read(t, f.pack)) || !bytes.Equal(meta, read(t, f.meta)) {
		t.Fatal("pack or index changed")
	}
}

func TestPackGroup(t *testing.T) {
	f := fixture(t)
	got := success(t, f.root, request{Items: first()})
	want := []string{"verified", "reserved-temp", "reserved-replaced", "reserved-durable", "record", "record", "batch-sync", "batch-synced", "guard-before-temp", "guard-temp", "guard-replaced", "guard-sync", "guard-durable", "commit-temp", "commit-replaced", "commit-durable", "ack", "ack"}
	if !slices.Equal(got.Steps, want) || got.Acks[0].CRC != 0xe3069283 {
		t.Fatal("wrong sync, commit or CRC32C")
	}
	m := f.index(t)
	prefix := read(t, f.pack)
	if len(prefix) != int(m.end()) || m.Rows[1].Offset != headerSize+9 || !slices.Equal(m.Rows, got.Acks) {
		t.Fatal("wrong offsets or results")
	}
	more := second()
	more[0].Expected = nil // Expected hash is optional.
	next := success(t, f.root, request{Items: more})
	checkVisible(t, f, true)
	pack, meta := read(t, f.pack), read(t, f.meta)
	if !bytes.HasPrefix(pack, prefix) || next.Acks[0].Offset != int64(len(prefix)) {
		t.Fatal("rewrote committed bytes")
	}
	if !bytes.Equal(pack[:headerSize], []byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 9, 0xe3, 0x06, 0x92, 0x83}) {
		t.Fatal("unexpected header layout")
	}
	for _, it := range second() {
		if bytes.Contains(meta, it.Data) {
			t.Fatal("payload marker in metadata")
		}
	}
	again := success(t, f.root, request{Items: second()})
	if !slices.Equal(next.Acks, again.Acks) || !slices.Equal(again.Steps, []string{"ack", "ack"}) {
		t.Fatal("non-idempotent retry")
	}
	unchanged(t, f, pack, meta)
	bad := []item{data(5, "new"), data(6, "wrong")}
	bad[1].Data = []byte("changed")
	refuse(t, f.root, request{Items: bad})
	refuse(t, f.root, request{Items: []item{bad[0], data(2, "different")}})
	unchanged(t, f, pack, meta)
}

func TestPackRestart(t *testing.T) {
	a, b := second()[0], second()[1]
	one := headerSize + len(a.Data)
	full := one + headerSize + len(b.Data)
	for _, tc := range []struct {
		step      string
		extra     int
		committed bool
		acks      int
	}{
		{"verified", 0, false, 0}, {"reserved-durable", 0, false, 0},
		{"first-header", headerSize / 2, false, 0}, {"first-body", headerSize + len(a.Data)/2, false, 0},
		{"record", one, false, 0}, {"partial-header", one + headerSize/2, false, 0},
		{"partial-body", one + headerSize + len(b.Data)/2, false, 0},
		{"batch-sync", full, false, 0}, {"batch-synced", full, false, 0}, {"guard-before-temp", full, false, 0}, {"guard-temp", full, false, 0},
		{"commit-replaced", full, true, 0}, {"commit-durable", full, true, 0}, {"ack", full, true, 1},
	} {
		t.Run(tc.step, func(t *testing.T) {
			f := seeded(t)
			prefix := read(t, f.pack)
			stop := run(t, f.root, request{Items: second(), Stop: tc.step})
			if len(stop.Acks) != tc.acks {
				t.Fatal("unexpected acknowledgment")
			}
			pre := read(t, f.pack)
			if !bytes.HasPrefix(pre, prefix) || len(pre) != len(prefix)+tc.extra {
				t.Fatal("unexpected physical prefix or tail")
			}
			checkVisible(t, f, tc.committed)
			if !tc.committed && tc.extra >= one {
				preserveTail(t, f, errCompleteTail.Error())
				return
			}
			before := f.index(t)
			recovery := success(t, f.root, request{Recover: true})
			if slices.Contains(recovery.Steps, "truncated") != (!tc.committed && tc.extra > 0) {
				t.Fatalf("unexpected truncation: %+v", recovery)
			}
			t.Logf("%s: %d -> %d", tc.step, len(pre), len(read(t, f.pack)))
			after := f.index(t)
			expected := prefix
			if tc.committed {
				expected = pre
			}
			if !bytes.Equal(read(t, f.pack), expected) || len(after.Pending) != 0 || !slices.Equal(before.Rows, after.Rows) {
				t.Fatal("unsafe recovery")
			}
			checkVisible(t, f, tc.committed)
			got := success(t, f.root, request{Items: second()})
			if tc.committed && (!slices.Equal(got.Acks, before.Rows[2:]) || !slices.Equal(got.Steps, []string{"ack", "ack"})) {
				t.Fatal("retried a committed write")
			}
			if !slices.Equal(stop.Acks, got.Acks[:tc.acks]) {
				t.Fatal("changed acknowledged result")
			}
			checkVisible(t, f, true)
			pack, meta := read(t, f.pack), read(t, f.meta)
			if len(pack) != len(prefix)+full || !bytes.HasPrefix(pack, prefix) {
				t.Fatal("wrong pack after retry")
			}
			success(t, f.root, request{Items: second()})
			unchanged(t, f, pack, meta)
		})
	}
}

func TestPackFailure(t *testing.T) {
	for _, stage := range []string{"first-header", "first-body", "partial-header", "partial-body", "batch-sync", "guard-temp", "commit-replaced"} {
		t.Run(stage, func(t *testing.T) {
			f := seeded(t)
			prefix := read(t, f.pack)
			failed := refuse(t, f.root, request{Items: second(), Fail: stage})
			want := syscall.EIO.Error()
			firstCut := stage == "first-header" || stage == "first-body"
			if firstCut || stage == "partial-header" || stage == "partial-body" {
				want = io.ErrShortWrite.Error()
			}
			if failed.Failure != want {
				t.Fatalf("expected %s", want)
			}
			unknown := stage == "commit-replaced"
			checkVisible(t, f, unknown)
			if firstCut {
				success(t, f.root, request{Recover: true})
				if !bytes.Equal(read(t, f.pack), prefix) {
					t.Fatal("failed first record survived recovery")
				}
			} else if !unknown {
				preserveTail(t, f, errCompleteTail.Error())
				return
			}
			retry := success(t, f.root, request{Items: second()})
			if unknown && slices.Contains(retry.Steps, "batch-sync") {
				t.Fatal("appended on unknown result")
			}
			checkVisible(t, f, true)
		})
	}
}

func TestPackRecoveryRetry(t *testing.T) {
	for _, stage := range []string{"truncated", "recovery-sync", "cleared-temp"} {
		t.Run(stage, func(t *testing.T) {
			f := seeded(t)
			prefix := read(t, f.pack)
			run(t, f.root, request{Items: second(), Stop: "first-body"})
			if stage == "recovery-sync" {
				fail := refuse(t, f.root, request{Fail: stage, Recover: true})
				if fail.Failure != syscall.EIO.Error() {
					t.Fatal("wrong sync failure")
				}
			} else {
				run(t, f.root, request{Stop: stage, Recover: true})
			}
			if !bytes.Equal(read(t, f.pack), prefix) || len(f.index(t).Pending) != 2 {
				t.Fatal("lost recovery boundary")
			}
			retry := success(t, f.root, request{Recover: true})
			if !slices.Equal(retry.Steps, []string{"recovery-sync", "recovery-synced", "cleared-temp", "cleared-replaced", "cleared-durable"}) {
				t.Fatal("recovery skipped resync or truncated twice")
			}
			success(t, f.root, request{Items: second()})
			checkVisible(t, f, true)
		})
	}
}

func TestPackDeletedTail(t *testing.T) {
	f := seeded(t)
	prefix := read(t, f.pack)
	original := f.index(t).Rows[1]
	id := uint64(2)
	for range 2 {
		success(t, f.root, request{Delete: &id})
	}
	m := f.index(t)
	if !m.Rows[1].Deleted || m.DeletedBytes != int64(len(first()[1].Data)) || !bytes.Equal(read(t, f.pack), prefix) {
		t.Fatal("physical deletion or double charge")
	}
	meta := read(t, f.meta)
	queryID(t, f, id, "invisible")
	if confirmID(t, f, id) != original {
		t.Fatal("ID-only lookup lost original result")
	}
	replay := success(t, f.root, request{Items: first()[1:]})
	if replay.Acks[0] != original {
		t.Fatal("changed original receipt")
	}
	unchanged(t, f, prefix, meta)
	run(t, f.root, request{Items: second(), Stop: "first-header"})
	success(t, f.root, request{Recover: true})
	if !bytes.Equal(read(t, f.pack), prefix) {
		t.Fatal("truncated deleted extent")
	}
	success(t, f.root, request{Items: second()})
	got := success(t, f.root, request{Read: []uint64{1, 2, 3}})
	if got.Reads[1].Status != 404 || !bytes.Equal(got.Reads[0].Data, first()[0].Data) || !bytes.Equal(got.Reads[2].Data, second()[0].Data) || !bytes.HasPrefix(read(t, f.pack), prefix) {
		t.Fatal("tombstone or append failed")
	}
}

func flip(t *testing.T, path string, offset int64) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	must(t, err)
	defer f.Close()
	var b [1]byte
	_, err = f.ReadAt(b[:], offset)
	must(t, err)
	b[0] ^= 1
	_, err = f.WriteAt(b[:], offset)
	must(t, err)
	must(t, f.Sync())
}

func TestPackCorrupt(t *testing.T) {
	for _, field := range []string{"header", "body"} {
		t.Run(field, func(t *testing.T) {
			f := seeded(t)
			run(t, f.root, request{Items: second(), Stop: "first-body"})
			pos := int64(12)
			if field == "body" {
				pos = headerSize + 1
			}
			flip(t, f.pack, pos)
			pack, meta := read(t, f.pack), read(t, f.meta)
			got := success(t, f.root, request{Read: []uint64{1, 2}})
			if got.Reads[0].Status != 500 || !got.Reads[0].Alarm || len(got.Reads[0].Data) != 0 ||
				got.Reads[1].Status != 200 || !bytes.Equal(got.Reads[1].Data, first()[1].Data) {
				t.Fatal("corrupt read not isolated")
			}
			refuse(t, f.root, request{Items: second()})
			refuse(t, f.root, request{Recover: true})
			unchanged(t, f, pack, meta)
		})
	}
}

// Both full rereads of the committed area must stay: one before anything is
// reserved, one after the batch sync and before the guard moves. Damage keeps
// the length and mtime, so neither may stand in for reading the content.
func TestPackCorruptDuringCommit(t *testing.T) {
	const rows = 9
	for _, step := range []string{"", "verified", "record", "batch-synced", "guard-temp"} {
		for _, row := range []int{0, rows / 2, rows - 1} {
			for _, part := range []string{"header", "body"} {
				t.Run(cmp.Or(step, "before")+"/"+strconv.Itoa(row)+"/"+part, func(t *testing.T) {
					f := fixture(t)
					s, err := openStore(f.root)
					must(t, err)
					defer s.close()
					var old []item
					for i := range rows {
						// Mixed sizes, including empty files at rows 3 and 7.
						old = append(old, data(uint64(i+1), strings.Repeat("x", (i+1)%4*5000)))
					}
					_, err = s.commit(old)
					must(t, err)
					e := s.meta.Rows[row]
					pos := e.Offset
					if part == "body" {
						pos = e.end() - 1
					}
					damage := func() {
						st, err := os.Stat(f.pack)
						must(t, err)
						flip(t, f.pack, pos)
						must(t, os.Chtimes(f.pack, st.ModTime(), st.ModTime()))
						now, err := os.Stat(f.pack)
						must(t, err)
						if now.Size() != st.Size() || !now.ModTime().Equal(st.ModTime()) {
							t.Fatal("damage is visible in size or mtime")
						}
					}
					meta, protection := read(t, f.meta), read(t, f.guard())
					var steps []string
					done := false
					s.point = func(now string) error {
						steps = append(steps, now)
						if now == step && !done {
							done = true
							damage()
						}
						return nil
					}
					if step == "" {
						damage()
					}
					pack := read(t, f.pack)
					got, err := s.commit([]item{data(100, "new"), data(101, "new too")})
					if err == nil || err.Error() != "bad record header, CRC32C or SHA-256" || len(got) != 0 {
						t.Fatalf("damage not detected: %v, receipts=%d", err, len(got))
					}
					if !s.stopped || slices.Contains(steps, "guard-replaced") || !bytes.Equal(protection, read(t, f.guard())) {
						t.Fatal("store still running or guard moved")
					}
					if step == "" && (len(steps) != 0 || !bytes.Equal(meta, read(t, f.meta)) || !bytes.Equal(pack, read(t, f.pack))) {
						t.Fatalf("wrote after earlier damage: %v", steps)
					}
					if m := f.index(t); len(m.Rows) != rows || len(m.Tasks) != rows {
						t.Fatal("failed batch became visible")
					}
				})
			}
		}
	}
}

// The shared check must give the answer of a plain loop over all rows: for
// damage in any row, a short pack, and damage before the missing part.
func TestPackCheckCommitted(t *testing.T) {
	serial := func(s *packFiles) error {
		for _, e := range s.meta.Rows {
			if _, err := s.checked(e); err != nil {
				return err
			}
		}
		return nil
	}
	for _, rows := range []int{0, 1, maxCheckers - 1, maxCheckers, maxCheckers + 1, 3*maxCheckers + 1} {
		t.Run(strconv.Itoa(rows), func(t *testing.T) {
			f := fixture(t)
			s, err := openStore(f.root)
			must(t, err)
			defer s.close()
			var items []item
			for i := range rows { // Growing, shrinking and empty records.
				items = append(items, data(uint64(i+1), strings.Repeat("x", i*7%4*3000)))
			}
			if rows > 0 {
				_, err = s.commit(items)
				must(t, err)
			}
			whole := read(t, f.pack)
			same := func(want error) {
				t.Helper()
				if reference := serial(s.packFiles); reference != want {
					t.Fatalf("reference: want %v, got %v", want, reference)
				}
				for range 5 {
					if got := s.checkCommitted(); got != want {
						t.Fatalf("want %v, got %v", want, got)
					}
				}
			}
			before, _ := rateIO(t)
			must(t, s.checkCommitted())
			after, _ := rateIO(t)
			// Reading the counters themselves costs less than 1 KiB.
			if extra := after - before - int64(len(whole)); extra < 0 || extra > 1024 {
				t.Fatalf("read %d bytes of a pack of %d", after-before, len(whole))
			}
			for i, e := range s.meta.Rows {
				flip(t, f.pack, e.end()-1)
				same(errRecord)
				must(t, os.Truncate(f.pack, s.meta.end()-1))
				if i < rows-1 {
					same(errRecord) // The first problem in pack order wins.
				} else {
					same(io.EOF)
				}
				must(t, os.WriteFile(f.pack, whole, 0600))
				must(t, os.Truncate(f.pack, e.end()-1))
				same(io.EOF)
				must(t, os.WriteFile(f.pack, whole, 0600))
				same(nil)
			}
		})
	}
}

func TestPackProtect(t *testing.T) {
	for _, name := range []string{"short", "unknown-tail", "tail-header", "tail-data", "partial-data", "beyond-reservation", "metadata", "gap", "replacement", "symlink", "hardlink", "locked"} {
		t.Run(name, func(t *testing.T) {
			f := seeded(t)
			end := f.index(t).end()
			if name == "beyond-reservation" {
				run(t, f.root, request{Items: second(), Stop: "batch-synced"})
			} else if name != "unknown-tail" {
				run(t, f.root, request{Items: second(), Stop: "partial-body"})
			}
			saved := filepath.Join(f.root, "saved")
			switch name {
			case "short":
				must(t, os.Truncate(f.pack, end-1))
			case "unknown-tail", "beyond-reservation":
				w, err := os.OpenFile(f.pack, os.O_APPEND|os.O_WRONLY, 0)
				must(t, err)
				_, err = w.Write(bytes.Repeat([]byte{7}, 64))
				must(t, err)
				must(t, w.Close())
			case "tail-header":
				flip(t, f.pack, f.index(t).Pending[1].Offset)
			case "tail-data":
				flip(t, f.pack, end+headerSize)
			case "partial-data":
				flip(t, f.pack, f.index(t).Pending[1].Offset+headerSize)
			case "metadata":
				flip(t, f.meta, 12)
			case "gap":
				m := f.index(t)
				m.Rows[1].Offset++
				raw, err := encode(m)
				must(t, err)
				must(t, os.WriteFile(f.meta, raw, 0600))
			case "replacement", "symlink":
				m := f.index(t)
				must(t, os.Rename(f.pack, saved))
				if name == "symlink" {
					must(t, os.Symlink(saved, f.pack))
				} else {
					must(t, os.WriteFile(f.pack, read(t, saved), 0600))
					must(t, syscall.Setxattr(f.pack, attr, []byte(m.Token), 1))
				}
			case "hardlink":
				must(t, os.Link(f.pack, saved))
			case "locked":
				file, err := os.Open(f.pack)
				must(t, err)
				defer file.Close()
				must(t, syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
			}
			pack, meta := read(t, f.pack), read(t, f.meta)
			frozen := snapshot(t, f)
			got := refuse(t, f.root, request{Recover: true})
			if name == "beyond-reservation" && got.Failure != errBeyond.Error() {
				t.Fatalf("wrong boundary error: %s", got.Failure)
			}
			if name == "partial-data" && got.Failure != "unverified partial payload" {
				t.Fatalf("wrong tail error: %s", got.Failure)
			}
			refuse(t, f.root, request{Items: second()})
			frozen()
			unchanged(t, f, pack, meta)
			if name == "replacement" || name == "symlink" || name == "hardlink" {
				if !bytes.Equal(read(t, saved), pack) {
					t.Fatal("original pack changed")
				}
			}
		})
	}
}
