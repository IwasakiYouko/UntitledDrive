// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const setLimit = 100 // Two records of 16 + 34 bytes fill a pack exactly.

func setFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	at := single(root)
	for _, dir := range []string{at.ssd, filepath.Dir(at.packs), at.packs} {
		must(t, os.Mkdir(dir, 0700))
	}
	first := registry{Version: 1, Packs: []packRef{{ID: strings.Repeat("A", 26)}}}
	id := first.Packs[0].ID
	must(t, createPack(place{filepath.Join(at.ssd, id), filepath.Join(at.packs, id)}))
	syncDir(t, at.packs)
	ssd, err := os.Open(at.ssd)
	must(t, err)
	defer ssd.Close()
	must(t, writeRegistry(ssd, first, func(string) error { return nil }))
	return root
}

func setWorker(req request, out *result) error {
	point := func(step string) error {
		out.Steps = append(out.Steps, step)
		if step == req.Fail {
			return syscall.EIO
		}
		if step == req.Stop {
			out.Ready = step
			if err := json.NewEncoder(os.Stdout).Encode(message{Report: out}); err != nil {
				return err
			}
			time.Sleep(20 * time.Second)
			return errors.New("crash barrier expired")
		}
		return nil
	}
	if req.Confirm != nil {
		got, err := confirmSet(".", *req.Confirm, req.Restored, point)
		out.Confirm = &got
		return err
	}
	if len(req.Read) > 0 {
		r, err := openSetReader(".", req.Restored)
		if err != nil {
			return err
		}
		defer r.close()
		for _, id := range req.Read {
			out.Reads = append(out.Reads, r.read(id))
		}
		return nil
	}
	s, err := openPackSet(".", req.Restored)
	if err != nil {
		return err
	}
	defer s.close()
	s.point, s.limit = point, req.Limit
	if req.Recover {
		return s.recover()
	}
	if req.Delete != nil {
		return s.markDeleted(*req.Delete)
	}
	rows, err := s.commit(req.Items)
	if err != nil {
		return err
	}
	for _, e := range rows {
		if err = json.NewEncoder(os.Stdout).Encode(message{Ack: &e.entry}); err != nil {
			return err
		}
		if err = point("ack"); err != nil {
			return err
		}
	}
	return nil
}

func setItems(size int, ids ...uint64) []item {
	var items []item
	for _, id := range ids {
		items = append(items, data(id, strings.Repeat(string(rune('a'+id%26)), size)))
	}
	return items
}

func setRegistry(t *testing.T, root string) registry {
	t.Helper()
	r, err := readRegistry(filepath.Join(root, "ssd"))
	must(t, err)
	return r
}

func setFile(root string, r registry, i int, name string) string {
	if name == metaName {
		return filepath.Join(root, "ssd", r.Packs[i].ID, name)
	}
	return filepath.Join(root, "hdd/packs", r.Packs[i].ID, name)
}

func setTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	must(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil {
			files[path] = "directory"
			if !d.IsDir() {
				files[path] = "file:" + string(read(t, path))
			}
		}
		return err
	}))
	return files
}

func setVisible(t *testing.T, root string, items []item) {
	t.Helper()
	var ids []uint64
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	got := success(t, root, request{Limit: setLimit, Read: ids})
	for i, r := range got.Reads {
		if r.Status != 200 || r.Alarm || !bytes.Equal(r.Data, items[i].Data) {
			t.Fatalf("file %d: status %d %s or wrong content", ids[i], r.Status, r.State)
		}
	}
}

func setStatus(t *testing.T, root string, id uint64, status int) {
	t.Helper()
	if r := success(t, root, request{Limit: setLimit, Read: []uint64{id}}).Reads[0]; r.Status != status || status != 200 && len(r.Data) != 0 {
		t.Fatalf("file %d: got %d %q, want %d", id, r.Status, r.State, status)
	}
}

func setConfirm(t *testing.T, root string, id uint64, state string) *entry {
	t.Helper()
	got := run(t, root, request{Limit: setLimit, Confirm: &id})
	if got.Confirm == nil || got.Confirm.State != state || (got.Confirm.Receipt != nil) != (state == "committed") {
		t.Fatalf("file %d: want %s, got %+v", id, state, got)
	}
	return got.Confirm.Receipt
}

func TestPackRotateBoundary(t *testing.T) {
	root := setFixture(t)
	one, two, three := setItems(34, 1, 2), setItems(34, 3), setItems(35, 4)
	success(t, root, request{Limit: setLimit, Items: one})
	r := setRegistry(t, root)
	full := read(t, setFile(root, r, 0, packName))
	if len(r.Packs) != 1 || len(full) != setLimit {
		t.Fatalf("exact fill: packs=%d bytes=%d", len(r.Packs), len(full))
	}
	// Neither an oversized nor an invalid group may create a pack.
	before := setTree(t, root)
	bad := setItems(34, 9)
	bad[0].Expected = &[32]byte{}
	for _, c := range []struct {
		items []item
		err   error
	}{{setItems(85, 9), errTooBig}, {setItems(35, 8, 9), errTooBig}, {bad, errInput}, {setItems(5, 9, 9), errInput}} {
		if got := refuse(t, root, request{Limit: setLimit, Items: c.items}); got.Failure != c.err.Error() || len(got.Steps) != 0 {
			t.Fatalf("want %v without steps, got %+v", c.err, got)
		}
		if !maps.Equal(before, setTree(t, root)) {
			t.Fatal("rejected group changed files")
		}
	}
	got := success(t, root, request{Limit: setLimit, Items: two})
	if !slices.Equal(got.Steps[:5], []string{"pack-created", "registry-temp", "registry-replaced", "registry-durable", "verified"}) || got.Acks[0].Offset != 0 {
		t.Fatalf("wrong rotation order: %v", got.Steps)
	}
	// 50 of 100 bytes are used and 51 are needed: the whole group moves on.
	success(t, root, request{Limit: setLimit, Items: three})
	r = setRegistry(t, root)
	var sizes []int
	for i, p := range r.Packs {
		n := len(read(t, setFile(root, r, i, packName)))
		sizes = append(sizes, n)
		if n > setLimit || p.Sealed && int64(n) != p.End {
			t.Fatal("wrong pack size or seal")
		}
	}
	if !slices.Equal(sizes, []int{100, 50, 51}) || !bytes.Equal(full, read(t, setFile(root, r, 0, packName))) {
		t.Fatalf("group split or old pack rewritten: %v", sizes)
	}
	// A group of exactly one whole pack goes into an empty one.
	whole := setItems(84, 5)
	success(t, root, request{Limit: setLimit, Items: whole})
	all := slices.Concat(one, two, three, whole)
	setVisible(t, root, all)
	for _, it := range all {
		if e := setConfirm(t, root, it.ID, "committed"); e.Hash != *it.Expected {
			t.Fatal("wrong receipt")
		}
	}
	setStatus(t, root, 99, 404)
	setConfirm(t, root, 99, "uncommitted")
}

// Kill or fail at every step of a rotation and of the first commit in the
// new pack. The full old pack must stay byte-identical and readable.
func TestPackRotateInterrupted(t *testing.T) {
	kept, moved := setItems(34, 1, 2), setItems(20, 3, 4)
	for _, c := range []struct {
		step, after string // after: retry, recover, frozen or done
	}{
		{"pack-created", "retry"}, {"registry-temp", "retry"}, {"registry-replaced", "retry"}, {"registry-durable", "retry"},
		{"verified", "retry"}, {"reserved-durable", "recover"}, {"record", "frozen"}, {"batch-sync", "frozen"},
		{"batch-synced", "frozen"}, {"guard-replaced", "frozen"}, {"commit-temp", "frozen"},
		{"commit-replaced", "done"}, {"commit-durable", "done"}, {"ack", "done"},
	} {
		for _, mode := range []string{"kill", "error"} {
			t.Run(c.step+"/"+mode, func(t *testing.T) {
				root := setFixture(t)
				first := success(t, root, request{Limit: setLimit, Items: kept}).Acks
				r := setRegistry(t, root)
				old := []string{setFile(root, r, 0, packName), setFile(root, r, 0, guardName), setFile(root, r, 0, metaName)}
				var saved [][]byte
				for _, path := range old {
					saved = append(saved, read(t, path))
				}
				req := request{Limit: setLimit, Items: moved}
				if mode == "kill" {
					req.Stop = c.step
				} else {
					req.Fail = c.step
				}
				if got := run(t, root, req); mode == "error" && got.Failure != syscall.EIO.Error() || c.step != "ack" && len(got.Acks) != 0 {
					t.Fatalf("wrong interruption: %+v", got)
				}
				setVisible(t, root, kept)
				if c.after == "done" {
					setVisible(t, root, moved)
				} else if s := success(t, root, request{Limit: setLimit, Read: []uint64{3}}).Reads[0]; s.Status == 200 || len(s.Data) != 0 {
					t.Fatal("uncommitted file visible")
				}
				switch c.after {
				case "frozen":
					before := setTree(t, root)
					refuse(t, root, request{Limit: setLimit, Recover: true})
					refuse(t, root, request{Limit: setLimit, Items: moved})
					setConfirm(t, root, 3, "unknown")
					if !maps.Equal(before, setTree(t, root)) {
						t.Fatal("frozen files changed")
					}
				case "recover":
					refuse(t, root, request{Limit: setLimit, Items: moved})
					success(t, root, request{Limit: setLimit, Recover: true})
				}
				if c.after != "frozen" {
					again := success(t, root, request{Limit: setLimit, Items: moved})
					if c.after == "done" && slices.Contains(again.Steps, "reserved-temp") {
						t.Fatal("confirmed files written again")
					}
					third := success(t, root, request{Limit: setLimit, Items: moved})
					if len(third.Steps) != 2 || !slices.Equal(again.Acks, third.Acks) {
						t.Fatal("retry changed the receipt")
					}
					r = setRegistry(t, root)
					if len(r.Packs) != 2 || len(read(t, setFile(root, r, 1, packName))) != 72 {
						t.Fatal("extra pack or duplicate records")
					}
					setVisible(t, root, slices.Concat(kept, moved))
				}
				for i, path := range old {
					if !bytes.Equal(saved[i], read(t, path)) {
						t.Fatal("old pack changed: " + filepath.Base(path))
					}
				}
				for i, it := range kept {
					if *setConfirm(t, root, it.ID, "committed") != first[i] {
						t.Fatal("old receipt changed")
					}
				}
			})
		}
	}
}

func TestPackRotateRetry(t *testing.T) {
	root := setFixture(t)
	one, two := setItems(34, 1, 2), setItems(20, 3)
	a := success(t, root, request{Limit: setLimit, Items: one}).Acks
	b := success(t, root, request{Limit: setLimit, Items: two}).Acks
	// Files of both packs and a new one in a single request, in its order.
	mixed := slices.Concat(two, setItems(20, 4), one)
	got := success(t, root, request{Limit: setLimit, Items: mixed}).Acks
	r := setRegistry(t, root)
	if len(r.Packs) != 2 || got[0] != b[0] || got[1].Offset != 36 || got[2] != a[0] || got[3] != a[1] {
		t.Fatalf("wrong replay: %+v", got)
	}
	before := setTree(t, root)
	refuse(t, root, request{Limit: setLimit, Items: slices.Concat(setItems(20, 5), setItems(33, 1))})
	if !maps.Equal(before, setTree(t, root)) {
		t.Fatal("conflicting ID changed files")
	}
	// Tombstones in a sealed pack leave its content and seal alone.
	id := uint64(1)
	content := read(t, setFile(root, r, 0, packName))
	success(t, root, request{Limit: setLimit, Delete: &id})
	if replay := success(t, root, request{Limit: setLimit, Items: one[:1]}).Acks; replay[0] != a[0] {
		t.Fatal("wrong receipt after deletion")
	}
	setStatus(t, root, 1, 404)
	setVisible(t, root, slices.Concat(one[1:], two, setItems(20, 4)))
	if !bytes.Equal(content, read(t, setFile(root, r, 0, packName))) {
		t.Fatal("deletion changed content")
	}
}

func TestPackRotateDamage(t *testing.T) {
	one, two := setItems(34, 1, 2), setItems(20, 3)
	for _, name := range []string{"old-registry", "missing-registry", "damaged-registry", "old-sealed-index", "missing-guard", "damaged-record", "restored", "locked"} {
		t.Run(name, func(t *testing.T) {
			root := setFixture(t)
			success(t, root, request{Limit: setLimit, Items: one[:1]})
			r := setRegistry(t, root)
			path := filepath.Join(root, "ssd", registryName)
			registered, index, protection := read(t, path), read(t, setFile(root, r, 0, metaName)), read(t, setFile(root, r, 0, guardName))
			success(t, root, request{Limit: setLimit, Items: one[1:]})
			success(t, root, request{Limit: setLimit, Items: two})
			r = setRegistry(t, root)
			req := request{Limit: setLimit, Items: setItems(5, 7)}
			readable, missing, all := []item{}, 0, true
			switch name {
			case "old-registry":
				must(t, os.WriteFile(path, registered, 0600))
				readable = one
			case "missing-registry":
				must(t, os.Rename(path, filepath.Join(root, "saved")))
				all = false
			case "damaged-registry":
				flip(t, path, 40)
				all = false
			case "old-sealed-index": // Index and guard of the sealed pack, together.
				must(t, os.WriteFile(setFile(root, r, 0, metaName), index, 0600))
				must(t, os.WriteFile(setFile(root, r, 0, guardName), protection, 0600))
				readable = two
			case "missing-guard":
				must(t, os.Rename(setFile(root, r, 0, guardName), filepath.Join(root, "saved")))
				readable = two
			case "damaged-record":
				flip(t, setFile(root, r, 0, packName), 20)
				setStatus(t, root, 1, 500)
				setConfirm(t, root, 1, "unknown")
				setConfirm(t, root, 3, "committed")
				readable = slices.Concat(one[1:], two)
				// Appending needs only the open pack; replaying needs the damaged one.
				req.Items = one[1:]
			case "restored":
				req.Restored = true
				readable = slices.Concat(one, two)
				missing = 404
			case "locked":
				s, err := openPackSet(root, false)
				must(t, err)
				defer s.close()
				all = false
			}
			before := setTree(t, root)
			refuse(t, root, req)
			if all {
				setVisible(t, root, readable)
				setStatus(t, root, 99, missing)
			} else {
				refuse(t, root, request{Limit: setLimit, Read: []uint64{1}})
				setConfirm(t, root, 1, "unknown")
			}
			if !maps.Equal(before, setTree(t, root)) {
				t.Fatal("refused request changed files")
			}
		})
	}
}

// The full NFR-PERF-02 sample against real 1 GiB packs, on local storage.
//
//	env -u GOTMPDIR P0_PACK_ROTATE=2000 TMPDIR=<directory on a real disk> \
//	  go test -v -count=1 -timeout 10m -run '^TestPackRotateRate$' ./p0/pack
func TestPackRotateRate(t *testing.T) {
	total, err := strconv.Atoi(os.Getenv("P0_PACK_ROTATE"))
	if err != nil {
		t.Skip("set P0_PACK_ROTATE to a file count, 8 to 2000")
	}
	if total < 8 || total > 2000 {
		t.Fatal("P0_PACK_ROTATE must be 8 to 2000")
	}
	in := make(chan item, total)
	for i := range total {
		in <- rateItem(uint64(i + 1))
	}
	close(in)
	root := setFixture(t)
	r0, w0, diskErr := rateDisk(root)
	time.Sleep(2 * time.Second)
	r1, w1, err := rateDisk(root)
	diskErr = errors.Join(diskErr, err)
	s, err := openPackSet(root, false)
	must(t, err)
	defer s.close()

	var receipts []placed
	var slowest time.Duration
	batches := 0
	asked0, device0 := rateIO(t)
	start := time.Now()
	for group := rateGroup(in); group != nil; group = rateGroup(in) {
		if time.Since(start) > 4*time.Minute {
			t.Fatalf("time limit after %d files", len(receipts))
		}
		began, packs := time.Now(), len(s.stores)
		got, err := s.commit(group)
		must(t, err)
		receipts = append(receipts, got...)
		batches++
		spent := time.Since(began)
		slowest = max(slowest, spent)
		if len(s.stores) != packs {
			t.Logf("rotated before file %d at %.3fs, this group took %v", got[0].ID, time.Since(start).Seconds(), spent)
		}
	}
	elapsed := time.Since(start)
	asked1, device1 := rateIO(t)
	r2, w2, err := rateDisk(root)
	diskErr = errors.Join(diskErr, err)
	must(t, s.close())

	checked := rateSetCheck(t, root, receipts, total)
	sec := elapsed.Seconds()
	t.Logf("files=%d batches=%d elapsed=%.3fs rate=%.1f files/s slowest group=%v (goal 50, local only)", total, batches, sec, float64(total)/sec, slowest)
	t.Logf("reread by commits=%.1f MiB, from device=%.1f MiB; reopen check outside the rate %.3fs",
		float64(asked1-asked0)/(1<<20), float64(device1-device0)/(1<<20), checked.Seconds())
	if diskErr != nil {
		t.Logf("disk IOPS: not available: %v", diskErr)
		return
	}
	t.Logf("whole device, both directories: reads=%d writes=%d IOPS=%.1f, idle before=%.1f (limit 85 applies to the target HDD)",
		r2-r1, w2-w1, float64(r2-r1+w2-w1)/sec, float64(r1-r0+w1-w0)/2)
}

// Reopen after the writer is closed: every receipt once, content identical,
// and pack sizes and rows as registered.
func rateSetCheck(t *testing.T, root string, receipts []placed, total int) time.Duration {
	t.Helper()
	reopened := time.Now()
	r, err := openSetReader(root, false)
	must(t, err)
	defer r.close()
	seen, held := map[uint64]bool{}, map[string]int{}
	for _, e := range receipts {
		want := rateItem(e.ID)
		got := r.read(e.ID)
		if seen[e.ID] || got.Status != 200 || got.Alarm || e.Hash != *want.Expected || !bytes.Equal(got.Data, want.Data) {
			t.Fatalf("acknowledged file %d: status %d, repeated or wrong content", e.ID, got.Status)
		}
		seen[e.ID] = true
		held[e.Pack]++
	}
	if len(seen) != total {
		t.Fatalf("visible %d of %d", len(seen), total)
	}
	for i, p := range r.reg.Packs {
		info, err := os.Stat(setFile(root, r.reg, i, packName))
		must(t, err)
		rows := len(r.readers[i].meta.Rows)
		if info.Size() > packSize || info.Size() != r.readers[i].meta.end() || rows != held[p.ID] {
			t.Fatal("pack over 1 GiB, or index and receipts differ")
		}
		t.Logf("pack %d: files=%d bytes=%d of %d sealed=%t", i+1, rows, info.Size(), packSize, p.Sealed)
	}
	must(t, r.close())
	for _, id := range []uint64{1, uint64(total)} {
		if got, err := confirmSet(root, id, false, func(string) error { return nil }); err != nil || got.State != "committed" {
			t.Fatalf("file %d not confirmed: %s %v", id, got.State, err)
		}
	}
	return time.Since(reopened)
}
