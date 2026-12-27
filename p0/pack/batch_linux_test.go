// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// Content of at most 100 bytes per group, three files of 50 bytes buffered.
var tinyLimits = batchLimits{50 * time.Millisecond, 100, 3 * (50 + fileOverhead)}

// The set and all file operations are real. Inside synctest only the clock
// is virtual, and it stands still while a commit is running.
func openBatcher(t *testing.T, root string, limits batchLimits, packLimit int64) *batcher {
	t.Helper()
	s, err := openPackSet(root, false)
	must(t, err)
	s.limit = packLimit
	b, err := newBatcher(s, limits)
	must(t, err)
	t.Cleanup(func() {
		_ = b.close()
		_ = s.close()
	})
	return b
}

func send(t *testing.T, b *batcher, items ...item) []<-chan answer {
	t.Helper()
	var replies []<-chan answer
	for _, it := range items {
		reply, err := b.submit(it)
		must(t, err)
		replies = append(replies, reply)
	}
	return replies
}

func refused(t *testing.T, b *batcher, it item, want error) {
	t.Helper()
	used := b.used
	if reply, err := b.submit(it); reply != nil || err != want {
		t.Fatalf("file %d: want %v, got %v", it.ID, want, err)
	}
	if b.used != used {
		t.Fatal("refused file is still counted")
	}
}

func silent(t *testing.T, replies ...<-chan answer) {
	t.Helper()
	synctest.Wait()
	for i, reply := range replies {
		if len(reply) != 0 {
			t.Fatalf("answer %d came too early", i)
		}
	}
}

func received(t *testing.T, it item, reply <-chan answer, group int, why string, waited time.Duration) answer {
	t.Helper()
	got := <-reply
	if got.Err != nil || got.ID != it.ID || got.Hash != *it.Expected || got.Pack == "" {
		t.Fatalf("file %d: wrong or missing receipt %+v", it.ID, got)
	}
	if got.Group != group || got.Why != why || got.Triggered.Sub(got.Accepted) != waited || got.Returned.Before(got.Triggered) {
		t.Fatalf("file %d: group %d by %s after %v, want %d %s %v", it.ID, got.Group, got.Why, got.Triggered.Sub(got.Accepted), group, why, waited)
	}
	return got
}

func TestPackBatchWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := openBatcher(t, setFixture(t), tinyLimits, packSize)
		time.Sleep(time.Second) // An idle batcher does not start a window.
		items := setItems(10, 1, 2, 3)
		r := send(t, b, items[0])
		time.Sleep(30 * time.Millisecond)
		r = append(r, send(t, b, items[1])...)
		time.Sleep(20*time.Millisecond - 1)
		silent(t, r...)
		time.Sleep(1)
		received(t, items[0], r[0], 1, "window", 50*time.Millisecond)
		received(t, items[1], r[1], 1, "window", 20*time.Millisecond)
		r = send(t, b, items[2])
		received(t, items[2], r[0], 2, "window", 50*time.Millisecond)
	})
}

func TestPackBatchSize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := openBatcher(t, setFixture(t), batchLimits{50 * time.Millisecond, 100, 1 << 20}, packSize)
		exact := slices.Concat(setItems(60, 1), setItems(40, 2))
		r := send(t, b, exact...)
		received(t, exact[0], r[0], 1, "size", 0)
		received(t, exact[1], r[1], 1, "size", 0)
		// 60 + 41 do not fit together. The second keeps its own window.
		over := slices.Concat(setItems(60, 3), setItems(41, 4))
		r = send(t, b, over...)
		received(t, over[0], r[0], 2, "size", 0)
		silent(t, r[1])
		received(t, over[1], r[1], 3, "window", 50*time.Millisecond)
		whole, empty := setItems(100, 5), setItems(0, 6)
		received(t, whole[0], send(t, b, whole...)[0], 4, "size", 0)
		received(t, empty[0], send(t, b, empty...)[0], 5, "window", 50*time.Millisecond)
		refused(t, b, setItems(101, 7)[0], errInput)
		bad := setItems(10, 8)[0]
		bad.Expected = &[32]byte{}
		refused(t, b, bad, errInput)
		received(t, setItems(10, 8)[0], send(t, b, setItems(10, 8)...)[0], 6, "window", 50*time.Millisecond)
	})
}

// Hold one commit at its data sync. The buffer includes that group.
func TestPackBatchBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := openBatcher(t, setFixture(t), tinyLimits, packSize)
		hold := make(chan struct{})
		b.set.point = func(step string) error {
			if step == "batch-sync" {
				<-hold
			}
			return nil
		}
		items := setItems(50, 1, 2, 3, 4)
		r := send(t, b, items[:2]...)
		synctest.Wait()
		r = append(r, send(t, b, items[2])...)
		refused(t, b, items[3], errBusy)
		refused(t, b, items[0], errInFlight)
		refused(t, b, items[2], errInFlight)
		time.Sleep(80 * time.Millisecond)
		silent(t, r...) // Neither the window nor the queue yields a receipt.
		if b.used != tinyLimits.buffer || b.peak != tinyLimits.buffer {
			t.Fatalf("buffer used %d, peak %d", b.used, b.peak)
		}
		hold <- struct{}{}
		// The third file waited longer than its window: no second window.
		synctest.Wait()
		if len(r[0]) != 1 || len(r[1]) != 1 || len(r[2]) != 0 {
			t.Fatal("wrong group answered")
		}
		r = append(r, send(t, b, items[3])...)
		close(hold)
		received(t, items[2], r[2], 2, "window", 80*time.Millisecond)
		received(t, items[3], r[3], 3, "window", 50*time.Millisecond)
		// The first two answers were never awaited and blocked nobody.
		received(t, items[0], r[0], 1, "size", 0)
		received(t, items[1], r[1], 1, "size", 0)
		if b.used != 0 || len(b.active) != 0 || b.peak > tinyLimits.buffer {
			t.Fatal("buffer not released")
		}
	})
}

func TestPackBatchClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := setFixture(t)
		b := openBatcher(t, root, tinyLimits, packSize)
		hold := make(chan struct{})
		b.set.point = func(step string) error {
			if step == "batch-sync" {
				<-hold
			}
			return nil
		}
		items := setItems(40, 1, 2, 3)
		r := send(t, b, items[0])
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		r = append(r, send(t, b, items[1:]...)...)
		closed := make(chan error, 2)
		for range 2 {
			go func() { closed <- b.close() }()
		}
		synctest.Wait()
		if len(closed) != 0 {
			t.Fatal("closed during a commit")
		}
		refused(t, b, setItems(1, 9)[0], errClosed)
		close(hold)
		must(t, <-closed)
		must(t, <-closed)
		received(t, items[0], r[0], 1, "window", 50*time.Millisecond)
		received(t, items[1], r[1], 2, "close", 0)
		received(t, items[2], r[2], 2, "close", 0)
		must(t, b.set.close())
		rateSetRead(t, root, items)
	})
}

func rateSetRead(t *testing.T, root string, items []item) {
	t.Helper()
	r, err := openSetReader(root, false)
	must(t, err)
	defer r.close()
	for _, it := range items {
		if got := r.read(it.ID); got.Status != 200 || string(got.Data) != string(it.Data) {
			t.Fatalf("file %d: status %d or wrong content", it.ID, got.Status)
		}
	}
}

// Fail while the second group rotates or commits. Its files and the queued
// one get distinct errors, never a receipt. Reopening decides the outcome.
func TestPackBatchFailure(t *testing.T) {
	for _, c := range []struct {
		step           string
		visible, retry bool
	}{
		{"pack-created", false, true}, {"registry-temp", false, true}, {"registry-replaced", false, true},
		{"batch-sync", false, false}, {"commit-temp", false, false}, {"commit-replaced", true, true},
	} {
		t.Run(c.step, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root := setFixture(t)
				b := openBatcher(t, root, tinyLimits, 132) // One group of 2 × (16 + 50).
				items := setItems(50, 1, 2, 3, 4, 5)
				r := send(t, b, items[:2]...)
				first := received(t, items[0], r[0], 1, "size", 0)
				received(t, items[1], r[1], 1, "size", 0)
				hold := make(chan struct{})
				b.set.point = func(step string) error {
					if step == c.step {
						<-hold
						return syscall.EIO
					}
					return nil
				}
				r = send(t, b, items[2:4]...)
				synctest.Wait()
				r = append(r, send(t, b, items[4])...)
				close(hold)
				for i, reply := range r {
					got := <-reply
					tried := i < 2
					if got.ID != 0 || got.Pack != "" || errors.Is(got.Err, errUnconfirmed) != tried || errors.Is(got.Err, syscall.EIO) != tried || errors.Is(got.Err, errStopped) == tried {
						t.Fatalf("file %d: wrong failure %+v", items[2+i].ID, got)
					}
				}
				synctest.Wait()
				refused(t, b, items[4], errStopped)
				if err := b.close(); !errors.Is(err, syscall.EIO) || b.used != 0 {
					t.Fatalf("close hid the failure: %v", err)
				}
				must(t, b.set.close())
				rateSetRead(t, root, items[:2])
				reader, err := openSetReader(root, false)
				must(t, err)
				for _, it := range items[2:] {
					if got := reader.read(it.ID); (got.Status == 200) != (c.visible && it.ID != 5) {
						t.Fatalf("file %d: status %d", it.ID, got.Status)
					}
				}
				must(t, reader.close())
				if !c.retry {
					return
				}
				// Same IDs again: first receipts, or a first commit.
				again := openBatcher(t, root, tinyLimits, 132)
				r = send(t, again, items[2:4]...)
				received(t, items[2], r[0], 1, "size", 0)
				received(t, items[3], r[1], 1, "size", 0)
				if got := received(t, items[0], send(t, again, items[0])[0], 2, "window", 50*time.Millisecond); got.placed != first.placed {
					t.Fatal("old receipt changed")
				}
				must(t, again.close())
				rows := 0
				for _, p := range again.set.stores {
					rows += len(p.meta.Rows)
				}
				if len(again.set.stores) != 2 || rows != 4 {
					t.Fatalf("packs=%d rows=%d", len(again.set.stores), rows)
				}
				must(t, again.set.close())
				rateSetRead(t, root, items[:4])
			})
		})
	}
}

// A conflicting ID is answered alone. Old receipts keep their own pack even
// when they share a group with a file that goes to another one.
func TestPackBatchReceipts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := openBatcher(t, setFixture(t), batchLimits{50 * time.Millisecond, 100, 1 << 20}, 132)
		old := setItems(50, 1, 2)
		r := send(t, b, old...)
		first := []answer{received(t, old[0], r[0], 1, "size", 0), received(t, old[1], r[1], 1, "size", 0)}
		mixed := slices.Concat(setItems(20, 3), old[1:], setItems(9, 1))
		r = send(t, b, mixed...)
		fresh := received(t, mixed[0], r[0], 2, "window", 50*time.Millisecond)
		replay := received(t, mixed[1], r[1], 2, "window", 50*time.Millisecond)
		if got := <-r[2]; got.Err != errConflict || got.Pack != "" {
			t.Fatalf("conflict: %+v", got)
		}
		if replay.placed != first[1].placed || fresh.Pack == first[0].Pack || fresh.Offset != 0 {
			t.Fatal("receipts mixed up")
		}
		only := send(t, b, setItems(9, 2)...) // A group with nothing to commit.
		if got := <-only[0]; got.Err != errConflict {
			t.Fatalf("conflict: %+v", got)
		}
		next := setItems(20, 4)
		received(t, next[0], send(t, b, next...)[0], 4, "window", 50*time.Millisecond)
	})
}

// Real clock and scheduler: many callers, small buffer, several packs.
func TestPackBatchConcurrent(t *testing.T) {
	root := setFixture(t)
	limits := batchLimits{2 * time.Millisecond, 400, 8 * (100 + fileOverhead)}
	b := openBatcher(t, root, limits, 3000)
	const callers, each = 16, 10
	var mu sync.Mutex
	var all []item
	busy := 0
	var wg sync.WaitGroup
	for c := range callers {
		wg.Go(func() {
			for i := range each {
				id := uint64(c*each + i + 1)
				it := data(id, strings.Repeat(strconv.FormatUint(id, 10)+".", 100)[:id%100+1])
				reply, err := b.submit(it)
				for ; err == errBusy; reply, err = b.submit(it) {
					mu.Lock()
					busy++
					mu.Unlock()
					time.Sleep(time.Millisecond)
				}
				if err != nil {
					t.Errorf("file %d: %v", id, err)
					return
				}
				if got := <-reply; got.Err != nil || got.ID != id || got.Hash != *it.Expected {
					t.Errorf("file %d: wrong receipt %+v", id, got)
					return
				}
				mu.Lock()
				all = append(all, it)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	// Closing races with new files: each is refused or answered.
	var late sync.WaitGroup
	for i := range 8 {
		late.Go(func() {
			it := data(uint64(1000+i), "late")
			reply, err := b.submit(it)
			if err == errClosed || err == errBusy {
				return
			}
			if err != nil {
				t.Error(err)
				return
			}
			if got := <-reply; got.Err != nil {
				t.Error(got.Err)
				return
			}
			mu.Lock()
			all = append(all, it)
			mu.Unlock()
		})
	}
	must(t, b.close())
	late.Wait()
	if len(all) < callers*each || b.peak > limits.buffer || b.used != 0 || len(b.set.stores) < 2 {
		t.Fatalf("files=%d peak=%d used=%d packs=%d", len(all), b.peak, b.used, len(b.set.stores))
	}
	t.Logf("files=%d groups=%d packs=%d peak=%d of %d busy=%d", len(all), b.groups, len(b.set.stores), b.peak, limits.buffer, busy)
	must(t, b.set.close())
	rateSetRead(t, root, all)
}

// The load of TestPackRotateRate through the batcher with its real limits.
// All files are ready at the start, but only 128 MB of them are accepted at a
// time. The rate runs from the first submit to the last answer, so hashing on
// entry, queueing, refusals and the last group are all included.
//
//	env -u GOTMPDIR P0_PACK_BATCH=2000 TMPDIR=<directory on a real disk> \
//	  go test -v -count=1 -timeout 10m -run '^TestPackBatchRate$' ./p0/pack
func TestPackBatchRate(t *testing.T) {
	total, err := strconv.Atoi(os.Getenv("P0_PACK_BATCH"))
	if err != nil {
		t.Skip("set P0_PACK_BATCH to a file count, 8 to 2000")
	}
	if total < 8 || total > 2000 {
		t.Fatal("P0_PACK_BATCH must be 8 to 2000")
	}
	items := make([]item, total)
	for i := range items {
		items[i] = rateItem(uint64(i + 1))
	}
	root := setFixture(t)
	r0, w0, diskErr := rateDisk(root)
	time.Sleep(2 * time.Second)
	r1, w1, err := rateDisk(root)
	diskErr = errors.Join(diskErr, err)
	b := openBatcher(t, root, defaultLimits, packSize)

	var replies []<-chan answer
	var answers []answer
	busy := 0
	take := func() {
		got := <-replies[len(answers)]
		if got.Err != nil {
			t.Fatalf("file %d: %v", len(answers)+1, got.Err)
		}
		answers = append(answers, got)
	}
	asked0, device0 := rateIO(t)
	start := time.Now()
	for i, it := range items {
		reply, err := b.submit(it)
		for ; err == errBusy; reply, err = b.submit(it) {
			busy++
			take() // Stands in for Retry-After: try again after an answer.
			if time.Since(start) > 4*time.Minute {
				t.Fatalf("time limit after %d files", len(answers))
			}
		}
		must(t, err)
		replies = append(replies, reply)
		items[i].Data = nil
	}
	for len(answers) < total {
		take()
	}
	elapsed := time.Since(start)
	asked1, device1 := rateIO(t)
	r2, w2, err := rateDisk(root)
	diskErr = errors.Join(diskErr, err)
	must(t, b.close())
	must(t, b.set.close())

	why, sizes := map[string]int{}, map[int]int{}
	var receipts []placed
	var queued, committing []time.Duration
	for _, a := range answers {
		receipts = append(receipts, a.placed)
		queued = append(queued, a.Triggered.Sub(a.Accepted))
		if sizes[a.Group]++; sizes[a.Group] == 1 {
			why[a.Why]++
			committing = append(committing, a.Returned.Sub(a.Triggered))
		}
	}
	slices.Sort(queued)
	slices.Sort(committing)
	checked := rateSetCheck(t, root, receipts, total)
	sec := elapsed.Seconds()
	smallest, largest := total, 0
	for _, n := range sizes {
		smallest, largest = min(smallest, n), max(largest, n)
	}
	t.Logf("files=%d groups=%d (%v) files/group=%d..%d elapsed=%.3fs rate=%.1f files/s (goal 50, local only)", total, len(sizes), why, smallest, largest, sec, float64(total)/sec)
	t.Logf("accepted to triggered: median=%v max=%v; triggered to returned: median=%v max=%v",
		queued[len(queued)/2], queued[len(queued)-1], committing[len(committing)/2], committing[len(committing)-1])
	t.Logf("first acceptance to last return=%.3fs; buffer peak=%d of %d, refused as busy=%d",
		answers[total-1].Returned.Sub(answers[0].Accepted).Seconds(), b.peak, defaultLimits.buffer, busy)
	t.Logf("logical reads=%.1f MiB, from device=%.1f MiB; reopen check outside the rate %.3fs",
		float64(asked1-asked0)/(1<<20), float64(device1-device0)/(1<<20), checked.Seconds())
	if diskErr != nil {
		t.Logf("disk IOPS: not available: %v", diskErr)
		return
	}
	t.Logf("whole device, both directories: reads=%d writes=%d IOPS=%.1f, idle before=%.1f (limit 85 applies to the target HDD)",
		r2-r1, w2-w1, float64(r2-r1+w2-w1)/sec, float64(r1-r0+w1-w0)/2)
}
