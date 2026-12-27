// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"errors"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// Content of at most 100 bytes per group, three files of 50 bytes buffered.
var tinyLimits = batchLimits{50 * time.Millisecond, 100, 3 * (50 + fileOverhead), 100}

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
		b := openBatcher(t, setFixture(t), batchLimits{50 * time.Millisecond, 100, 1 << 20, 100}, packSize)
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
		b := openBatcher(t, setFixture(t), batchLimits{50 * time.Millisecond, 100, 1 << 20, 100}, 132)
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
	limits := batchLimits{2 * time.Millisecond, 400, 8 * (100 + fileOverhead), 100}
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

// Every ID is stored in exactly one row of one pack, with its content.
func storedOnce(t *testing.T, root string, items []item) {
	t.Helper()
	r, err := openSetReader(root, false)
	must(t, err)
	rows := map[uint64]int{}
	for _, p := range r.readers {
		if p == nil {
			t.Fatal("pack refused")
		}
		for _, e := range p.meta.Rows {
			rows[e.ID]++
		}
	}
	must(t, r.close())
	for _, it := range items {
		if rows[it.ID] != 1 {
			t.Fatalf("file %d stored %d times", it.ID, rows[it.ID])
		}
	}
	if len(rows) != len(items) {
		t.Fatalf("stored %d files, want %d", len(rows), len(items))
	}
	rateSetRead(t, root, items)
}

// Files of 0 and 1 byte: count entries and charged bytes while they are
// queued, grouped, committing, and answered but not yet collected.
func TestPackBatchSmallFiles(t *testing.T) {
	limits := batchLimits{50 * time.Millisecond, 4 * fileOverhead, 12*fileOverhead + 6, 4}
	for _, mode := range []string{"commit", "fail"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root := setFixture(t)
				b := openBatcher(t, root, limits, packSize)
				hold := make(chan error)
				b.set.point = func(step string) error {
					if step == "batch-sync" {
						return <-hold
					}
					return nil
				}
				var items []item
				var replies []<-chan answer
				add := func() error {
					id := uint64(len(items) + 1)
					it := setItems(int(id%2), id)[0]
					reply, err := b.submit(it)
					if err == nil {
						items, replies = append(items, it), append(replies, reply)
					}
					return err
				}
				stage := func(name string, answered, queued int) {
					t.Helper()
					synctest.Wait()
					var used int64
					for i, it := range items {
						if got := len(replies[i]); got != 0 != (i < answered) {
							t.Fatalf("%s: file %d has %d answers", name, it.ID, got)
						}
						if i >= answered {
							used += int64(len(it.Data)) + fileOverhead
						}
					}
					b.mu.Lock()
					defer b.mu.Unlock()
					if len(b.queue) != queued || len(b.active) != len(items)-answered || b.used != used || b.peak > limits.buffer {
						t.Fatalf("%s: queue=%d (want %d) active=%d used=%d (want %d) peak=%d", name, len(b.queue), queued, len(b.active), b.used, used, b.peak)
					}
				}
				must(t, add())
				stage("queued", 0, 1)
				time.Sleep(limits.window)
				stage("committing", 0, 0)
				for range 11 {
					must(t, add())
				}
				for range 3 { // Attempts, not files.
					if err := add(); err != errBusy {
						t.Fatalf("want busy, got %v", err)
					}
				}
				stage("full", 0, 11)
				hold <- nil
				stage("first answer not collected", 1, 7) // At most 4 left the queue.
				must(t, add())
				if err := add(); err != errBusy {
					t.Fatalf("space returned twice: %v", err)
				}
				stage("refilled", 1, 8)
				if mode == "fail" {
					hold <- syscall.EIO
					stage("failed", 13, 0)
					for i, reply := range replies[1:] {
						got := <-reply
						if tried := i < 4; got.Pack != "" || errors.Is(got.Err, errUnconfirmed) != tried || errors.Is(got.Err, errStopped) == tried {
							t.Fatalf("file %d: wrong failure %+v", i+2, got)
						}
					}
					if err := b.close(); !errors.Is(err, syscall.EIO) {
						t.Fatal(err)
					}
					must(t, b.set.close())
					rateSetRead(t, root, items[:1])
					return
				}
				closed := make(chan error, 3)
				for range 3 {
					go func() { closed <- b.close() }()
				}
				synctest.Wait()
				if err := add(); err != errClosed {
					t.Fatalf("want closed, got %v", err)
				}
				hold <- nil
				stage("second group", 5, 4)
				hold <- nil
				stage("third group", 9, 0)
				hold <- nil
				stage("closed", 13, 0)
				for range 3 {
					must(t, <-closed)
				}
				count := map[int]int{}
				for i, reply := range replies {
					got := <-reply
					want := "count"
					if got.Group == 1 {
						want = "window"
					}
					if got.Err != nil || got.ID != items[i].ID || got.Why != want {
						t.Fatalf("file %d: %+v", items[i].ID, got)
					}
					count[got.Group]++
				}
				if len(count) != 4 || count[1] != 1 || count[2] != 4 || count[3] != 4 || count[4] != 4 {
					t.Fatalf("files per group: %v", count)
				}
				must(t, b.set.close())
				storedOnce(t, root, items)
			})
		})
	}
}

// A small sample on the real clock, through several packs: files that arrive
// one at a time, arrivals during a blocked commit, refusal and recovery, and
// closing with a tail. Order is forced by events. Delays are only reported;
// the single bound checked is that a window never ends early.
func TestPackBatchArrivals(t *testing.T) {
	limits := batchLimits{defaultLimits.window, 2048, 8 * (100 + fileOverhead), 4}
	root := setFixture(t)
	b := openBatcher(t, root, limits, 500) // Above one full group, 4 × (16 + 100).
	var block atomic.Bool
	entered, hold := make(chan struct{}), make(chan struct{})
	verified := map[int]time.Time{} // By group, written by the commit goroutine.
	b.set.point = func(step string) error {
		if step == "verified" {
			verified[b.groups] = time.Now()
		}
		if step == "batch-sync" && block.CompareAndSwap(true, false) {
			entered <- struct{}{}
			<-hold
		}
		return nil
	}
	type arrival struct {
		it              item
		first, received time.Time
		attempts        int
		reply           <-chan answer
		got             answer
	}
	var all []*arrival
	arrive := func(size int) *arrival {
		a := &arrival{it: setItems(size, uint64(len(all)+1))[0], first: time.Now()}
		all = append(all, a)
		return a
	}
	try := func(a *arrival) (err error) {
		a.attempts++
		a.reply, err = b.submit(a.it)
		return err
	}
	take := func(a *arrival) {
		a.got = <-a.reply
		a.received = time.Now()
		must(t, a.got.Err)
	}
	for i := range 6 { // Sparse: the next file arrives after the last answer.
		a := arrive(i * 20 % 101)
		must(t, try(a))
		take(a)
		if a.got.Why != "window" {
			t.Fatalf("sparse file sent by %s", a.got.Why)
		}
	}
	block.Store(true)
	stuck := arrive(100)
	must(t, try(stuck))
	<-entered
	var waiting []*arrival
	var late *arrival
	for late == nil {
		a := arrive(100)
		if err := try(a); err == errBusy {
			late = a
		} else {
			must(t, err)
			waiting = append(waiting, a)
		}
	}
	for range 4 {
		if err := try(late); err != errBusy {
			t.Fatalf("want busy, got %v", err)
		}
	}
	if len(waiting) != 7 || len(stuck.reply) != 0 {
		t.Fatalf("accepted %d files during the commit", len(waiting))
	}
	hold <- struct{}{}
	take(stuck)
	must(t, try(late)) // One answer has returned exactly enough space.
	for _, a := range waiting {
		take(a)
	}
	take(late)
	var tail []*arrival
	for _, size := range []int{0, 1, 0} {
		a := arrive(size)
		must(t, try(a))
		tail = append(tail, a)
	}
	closed := make(chan error, 2)
	for range 2 {
		go func() { closed <- b.close() }()
	}
	must(t, <-closed)
	must(t, <-closed)
	for _, a := range tail {
		take(a)
	}

	groups := map[int][]*arrival{}
	attempts := 0
	var items []item
	for _, a := range all {
		g := a.got
		if g.ID != a.it.ID || g.Hash != *a.it.Expected || a.first.After(g.Accepted) || g.Accepted.After(g.Triggered) ||
			g.Triggered.After(verified[g.Group]) || verified[g.Group].After(g.Returned) || g.Returned.After(a.received) {
			t.Fatalf("file %d: wrong receipt or order of times: %+v", a.it.ID, g)
		}
		groups[g.Group] = append(groups[g.Group], a)
		attempts += a.attempts
		items = append(items, a.it)
	}
	for n := 1; n <= len(groups); n++ {
		g := groups[n]
		oldest, newest := g[0].got.Accepted, g[len(g)-1].got.Accepted
		due := newest // Complete by count, or cut short by close.
		if g[0].got.Why == "window" {
			due = oldest.Add(limits.window)
			if g[0].got.Triggered.Before(due) {
				t.Fatalf("group %d: window ended early", n)
			}
		}
		if len(g) > limits.files {
			t.Fatalf("group %d has %d files", n, len(g))
		}
		ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
		t.Logf("group %2d %-6s files=%d arrival→accepted=%.2f accepted→triggered=%.2f (after due %.2f) triggered→verified=%.2f triggered→returned=%.2f returned→received=%.2f arrival→received=%.2f ms",
			n, g[0].got.Why, len(g), ms(g[0].got.Accepted.Sub(g[0].first)), ms(g[0].got.Triggered.Sub(oldest)), ms(g[0].got.Triggered.Sub(due)),
			ms(verified[n].Sub(g[0].got.Triggered)), ms(g[0].got.Returned.Sub(g[0].got.Triggered)), ms(g[0].received.Sub(g[0].got.Returned)), ms(g[0].received.Sub(g[0].first)))
	}
	if attempts-len(all) != 5 || late.attempts != 6 || b.used != 0 || b.peak != limits.buffer || len(b.set.stores) < 2 {
		t.Fatalf("attempts=%d files=%d used=%d peak=%d packs=%d", attempts, len(all), b.used, b.peak, len(b.set.stores))
	}
	t.Logf("unique files=%d attempts=%d refused=%d (one file) groups=%d packs=%d peak=%d of %d", len(all), attempts, attempts-len(all), len(groups), len(b.set.stores), b.peak, limits.buffer)
	must(t, b.set.close())
	storedOnce(t, root, items)
}

// Live heap after a collection, and the peak resident size of this process,
// which also contains garbage, the test itself and earlier tests.
func liveHeap() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func peakResident(t *testing.T) string {
	t.Helper()
	for line := range strings.Lines(string(read(t, "/proc/self/status"))) {
		if value, ok := strings.CutPrefix(line, "VmHWM:"); ok {
			return strings.TrimSpace(value)
		}
	}
	return "unknown"
}

// The real defaults and pack size around the file limit of one group. The
// virtual clock stands still while files are submitted, so only the count can
// close a full group. Every case has its own set: no old rows to scan again.
// Memory is reported, not asserted; the charge is not a heap measurement.
func TestPackBatchDefaultCount(t *testing.T) {
	limit := defaultLimits.files
	if limit != 16384 {
		t.Fatalf("default is %d files", limit)
	}
	for _, total := range []int{limit - 1, limit, limit + 1} {
		t.Run(strconv.Itoa(total), func(t *testing.T) {
			root := setFixture(t)
			items := make([]item, total)
			var content int64
			for i := range items { // 0 and 1 byte.
				items[i] = setItems((i+1)%2, uint64(i+1))[0]
				content += int64(len(items[i].Data))
			}
			answers := make([]answer, total)
			synctest.Test(t, func(t *testing.T) {
				b := openBatcher(t, root, defaultLimits, packSize)
				replies := make([]<-chan answer, total)
				base := liveHeap()
				var most int64
				var at string
				b.set.point = func(step string) error {
					if b.groups == 1 && step != "record" { // Not once per file.
						if live := liveHeap() - base; live > most {
							most, at = live, step
						}
					}
					return nil
				}
				start := time.Now()
				for i, it := range items {
					reply, err := b.submit(it)
					must(t, err)
					replies[i] = reply
				}
				synctest.Wait()
				full, tail := total/limit*limit, total%limit
				b.mu.Lock()
				queued, used, peak := len(b.queue), b.used, b.peak
				b.mu.Unlock()
				if time.Since(start) != 0 || queued != tail || peak > content+int64(total)*fileOverhead {
					t.Fatalf("queued=%d want %d, clock moved %v, peak=%d", queued, tail, time.Since(start), peak)
				}
				if full == 0 {
					t.Logf("queued only: charged=%d live=%d", used, liveHeap()-base)
				}
				time.Sleep(defaultLimits.window - 1)
				synctest.Wait()
				for i, reply := range replies {
					if (len(reply) != 0) != (i < full) {
						t.Fatalf("file %d answered=%t before the window ended", i+1, len(reply) != 0)
					}
				}
				time.Sleep(1)
				synctest.Wait()
				unread := liveHeap() - base
				for i, reply := range replies {
					got := <-reply
					group, why, waited := 1, "count", time.Duration(0)
					if i >= full {
						group, why, waited = total/limit+1, "window", defaultLimits.window
					}
					if got.Err != nil || got.ID != items[i].ID || got.Group != group || got.Why != why || got.Triggered.Sub(got.Accepted) != waited {
						t.Fatalf("file %d: %+v", i+1, got)
					}
					answers[i] = got
				}
				must(t, b.close())
				if b.used != 0 || len(b.active) != 0 || len(b.set.stores) != 1 {
					t.Fatal("space not returned or pack rotated")
				}
				clear(replies)
				t.Logf("content=%d charged peak=%d (limit %d)", content, peak, defaultLimits.buffer)
				t.Logf("live in first commit=%d at %s; all answers uncollected=%d; collected, rows in the open set=%d",
					most, at, unread, liveHeap()-base)
				runtime.KeepAlive(items)
				must(t, b.set.close())
			})

			r, err := openSetReader(root, false)
			must(t, err)
			defer r.close()
			rows := r.readers[0].meta.Rows
			if len(r.readers) != 1 || len(rows) != total || r.readers[0].meta.end() != content+int64(total)*headerSize {
				t.Fatalf("packs=%d rows=%d", len(r.readers), len(rows))
			}
			for i, e := range rows { // Position, not search: one record read each.
				body, err := r.readers[0].checked(e)
				must(t, err)
				if e != answers[i].entry || answers[i].Pack != r.reg.Packs[0].ID || e.ID != items[i].ID || string(body) != string(items[i].Data) {
					t.Fatalf("file %d differs from its receipt", i+1)
				}
			}
			var size [3]int64
			for i, name := range []string{packName, metaName, guardName} {
				info, err := os.Stat(setFile(root, r.reg, 0, name))
				must(t, err)
				size[i] = info.Size()
			}
			must(t, r.close())
			for _, id := range []uint64{1, uint64(min(total, limit)), uint64(total)} {
				got, err := confirmSet(root, id, false, func(string) error { return nil })
				if err != nil || got.State != "committed" || *got.Receipt != answers[id-1].entry {
					t.Fatalf("file %d not confirmed: %s %v", id, got.State, err)
				}
			}
			t.Logf("files=%d groups=%d pack=%d index=%d guard=%d bytes; process peak resident=%s",
				total, answers[total-1].Group, size[0], size[1], size[2], peakResident(t))
		})
	}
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
