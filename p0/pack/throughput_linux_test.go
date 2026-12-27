// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Local measurement of the existing commit path (NFR-PERF-02, UPL-03).
// It is NOT the acceptance run: that needs 2000 files of 1 MiB, the target
// HDD and PostgreSQL. This test stays within one pack; the full sample is in
// TestPackRotateRate and TestPackBatchRate. Rates are reported, never asserted.
//
//	env -u GOTMPDIR P0_PACK_RATE=256 TMPDIR=<directory on a real disk> \
//	  go test -v -count=1 -run '^TestPackRate' ./p0/pack
//
// GOTMPDIR takes precedence over TMPDIR for fixtures. A run on tmpfs has no
// block device, reports no disk IOPS and says nothing about storage.
const (
	rateBody   = 1 << 20
	rateBytes  = 8 << 20
	rateWindow = 50 * time.Millisecond
	rateLimit  = 90 * time.Second
)

func rateItem(id uint64) item {
	var seed [32]byte
	binary.BigEndian.PutUint64(seed[:], id)
	body := make([]byte, rateBody)
	_, _ = rand.NewChaCha8(seed).Read(body)
	sum := sha256.Sum256(body)
	return item{id, body, &sum}
}

// The original baseline: batching in the test, without a buffer limit. The
// 50 ms start when the first file is taken from the channel, not when it was
// accepted. Kept unchanged for comparison; batcher is the reusable entry.
func rateGroup(in <-chan item) []item {
	it, ok := <-in
	if !ok {
		return nil
	}
	group, size := []item{it}, len(it.Data)
	timer := time.NewTimer(rateWindow)
	defer timer.Stop()
	for size < rateBytes {
		select {
		case it, ok = <-in:
			if !ok {
				return group
			}
			group, size = append(group, it), size+len(it.Data)
		case <-timer.C:
			return group
		}
	}
	return group
}

// Completed reads and writes of the block device holding the fixture. These
// include every other process and both simulated directories.
func rateDisk(path string) (reads, writes uint64, err error) {
	var st syscall.Stat_t
	if err = syscall.Stat(path, &st); err != nil {
		return 0, 0, err
	}
	dev := uint64(st.Dev)
	major := dev>>8&0xfff | dev>>32&^0xfff
	minor := dev&0xff | dev>>12&^0xff
	raw, err := os.ReadFile(fmt.Sprintf("/sys/dev/block/%d:%d/stat", major, minor))
	if err != nil {
		return 0, 0, err
	}
	f := strings.Fields(string(raw))
	if len(f) < 5 {
		return 0, 0, errors.New("unexpected block statistics")
	}
	reads, err = strconv.ParseUint(f[0], 10, 64)
	if err != nil {
		return 0, 0, err
	}
	writes, err = strconv.ParseUint(f[4], 10, 64)
	return reads, writes, err
}

// Reopen after the writer is closed. Only a returned receipt whose content
// is visible and byte-identical counts.
func rateVisible(t *testing.T, root string, receipts []entry) int {
	t.Helper()
	r, err := openReader(root, false)
	must(t, err)
	defer r.close()
	n := 0
	for _, e := range receipts {
		want := rateItem(e.ID)
		got := r.read(e.ID)
		if got.Status != 200 || got.Alarm || e.Hash != *want.Expected || !bytes.Equal(got.Data, want.Data) {
			t.Errorf("acknowledged file %d: status %d, content mismatch or not visible", e.ID, got.Status)
			continue
		}
		n++
	}
	return n
}

// Bytes this process asked the kernel to read (page cache included), and
// bytes that actually came from a block device.
func rateIO(t *testing.T) (asked, device int64) {
	t.Helper()
	raw, err := os.ReadFile("/proc/self/io")
	must(t, err)
	for line := range strings.Lines(string(raw)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
		n, err := strconv.ParseInt(value, 10, 64)
		must(t, err)
		switch key {
		case "rchar":
			asked = n
		case "read_bytes":
			device = n
		}
	}
	return asked, device
}

// Each existing step hook ends one phase of commit. The first reread also
// covers hashing the new files, the second also rereads the new batch.
type ratePhase struct {
	spent         time.Duration
	asked, device int64
}

var ratePhases = []string{"reread-1", "append", "fdatasync", "other-sync", "reread-2"}

func rateLabel(step string) string {
	switch step {
	case "verified":
		return "reread-1"
	case "record":
		return "append"
	case "batch-synced":
		return "fdatasync"
	case "guard-replaced":
		return "reread-2"
	default: // Index and guard writes, file and directory syncs.
		return "other-sync"
	}
}

func TestPackRate(t *testing.T) {
	total, err := strconv.Atoi(os.Getenv("P0_PACK_RATE"))
	if err != nil {
		t.Skip("set P0_PACK_RATE to a file count, 8 to 512")
	}
	if total < 8 || total > 512 {
		t.Fatal("P0_PACK_RATE must be 8 to 512")
	}
	items := make([]item, total)
	for i := range items {
		items[i] = rateItem(uint64(i + 1))
	}
	for _, c := range []struct {
		name string
		gap  time.Duration
	}{{"backlog", 0}, {"arrive-50-per-second", 20 * time.Millisecond}} {
		t.Run(c.name, func(t *testing.T) {
			f := fixture(t)
			r0, w0, diskErr := rateDisk(f.root)
			time.Sleep(2 * time.Second)
			r1, w1, err := rateDisk(f.root)
			diskErr = errors.Join(diskErr, err)
			s, err := openStore(f.root)
			must(t, err)
			defer s.close()
			phases := map[string]*ratePhase{}
			for _, name := range ratePhases {
				phases[name] = &ratePhase{}
			}
			var mark time.Time
			var asked, device int64
			s.point = func(step string) error {
				a, d := rateIO(t)
				now := time.Now()
				p := phases[rateLabel(step)]
				p.spent += now.Sub(mark)
				p.asked += a - asked
				p.device += d - device
				mark, asked, device = now, a, d
				return nil
			}

			in := make(chan item, total)
			start := time.Now()
			go func() {
				defer close(in)
				for i, it := range items {
					time.Sleep(time.Until(start.Add(time.Duration(i) * c.gap)))
					in <- it
				}
			}()
			var receipts []entry
			var sizes []int
			var spent []time.Duration
			for group := rateGroup(in); group != nil; group = rateGroup(in) {
				if time.Since(start) > rateLimit {
					t.Fatalf("time limit after %d files", len(receipts))
				}
				began := time.Now()
				mark = began
				asked, device = rateIO(t)
				got, err := s.commit(group)
				must(t, err) // A failed group never adds receipts.
				receipts = append(receipts, got...)
				sizes = append(sizes, len(group))
				spent = append(spent, time.Since(began))
			}
			elapsed := time.Since(start)
			r2, w2, err := rateDisk(f.root)
			diskErr = errors.Join(diskErr, err)
			must(t, s.close())

			// Everything below is the test's own check, outside elapsed.
			reopened := time.Now()
			before, _ := rateIO(t)
			visible := rateVisible(t, f.root, receipts)
			if visible != total {
				t.Fatalf("visible %d of %d", visible, total)
			}
			last := uint64(total)
			out, err := confirm(f.root, last, false, func(string) error { return nil })
			must(t, err)
			if out.State != "committed" || out.Receipt.ID != last {
				t.Fatalf("last receipt not confirmed: %s", out.State)
			}
			after, _ := rateIO(t)
			checked := time.Since(reopened)
			t.Logf("files=%d batches=%d files/batch=%d..%d elapsed=%.3fs rate=%.1f files/s (goal 50, local only)",
				visible, len(sizes), slices.Min(sizes), slices.Max(sizes), elapsed.Seconds(), float64(visible)/elapsed.Seconds())
			t.Logf("commit time: first=%v last=%v max=%v", spent[0], spent[len(spent)-1], slices.Max(spent))
			for _, name := range ratePhases {
				p := phases[name]
				t.Logf("  %-10s %6.3fs  read=%7.1f MiB  from device=%.1f MiB", name, p.spent.Seconds(),
					float64(p.asked)/(1<<20), float64(p.device)/(1<<20))
			}
			t.Logf("  outside the rate: reopen, compare and confirm %.3fs  read=%.1f MiB",
				checked.Seconds(), float64(after-before)/(1<<20))
			if diskErr != nil {
				t.Logf("disk IOPS: not available: %v", diskErr)
				return
			}
			sec := elapsed.Seconds()
			t.Logf("whole device, both directories: reads=%d writes=%d IOPS=%.1f, idle before=%.1f (limit 85 applies to the target HDD)",
				r2-r1, w2-w1, float64(r2-r1+w2-w1)/sec, float64(r1-r0+w1-w0)/2)
		})
	}
}

// A group that fails before the metadata commit yields no receipt and no
// visible file, so it can never enter the count above.
func TestPackRateFailedGroup(t *testing.T) {
	f := fixture(t)
	s, err := openStore(f.root)
	must(t, err)
	defer s.close()
	receipts, err := s.commit([]item{rateItem(1), rateItem(2)})
	must(t, err)
	s.point = func(step string) error {
		if step == "batch-sync" {
			return syscall.EIO
		}
		return nil
	}
	failed, err := s.commit([]item{rateItem(3), rateItem(4)})
	if !errors.Is(err, syscall.EIO) || len(failed) != 0 {
		t.Fatalf("expected EIO without receipts: %v", err)
	}
	must(t, s.close())
	if n := rateVisible(t, f.root, receipts); n != 2 {
		t.Fatalf("counted %d", n)
	}
	r, err := openReader(f.root, false)
	must(t, err)
	defer r.close()
	for _, id := range []uint64{3, 4} {
		if got := r.read(id); got.Status == 200 || len(got.Data) != 0 {
			t.Fatalf("failed file %d is visible", id)
		}
	}
}
