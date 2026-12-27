// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Fixed by UPL-03: 50 ms or 8 MiB per group, at most 128 MB buffered.
// Trial choices, not decided there: the 50 ms run from the moment the oldest
// waiting file was accepted, 8 MiB counts content without record headers,
// and closing commits what was accepted without waiting for the window.
type batchLimits struct {
	window time.Duration
	bytes  int64 // Content of one group.
	buffer int64 // Every accepted file until its answer, plus fileOverhead.
	files  int   // Files of one group, see defaultLimits.
}

// Charged per file so that a flood of empty files is bounded as well.
const fileOverhead = 512

// Empty files never add up to 8 MiB, and committing one takes more memory
// than queueing it. So the same 8 MiB also bound the overhead of a group.
// Only groups averaging less than 512 bytes per file ever reach this.
var defaultLimits = batchLimits{50 * time.Millisecond, 8 << 20, 128_000_000, 8 << 20 / fileOverhead}

var (
	errBusy     = errors.New("buffer full, retry later") // The 503 of UPL-03.
	errInFlight = errors.New("same ID is still being committed, retry later")
	errClosed   = errors.New("batcher closed")
	// The files were handed to commit and no receipt may be given. As in
	// commit itself the outcome can be unknown: reopen and confirm by ID.
	errUnconfirmed = errors.New("group not confirmed")
)

// Accepted: verified and queued, the start of the wait. Triggered: the group
// was closed and handed to commit. Returned: commit returned, that is after
// the data sync and the metadata commit. Only then is a receipt sent.
type answer struct {
	placed
	Err                           error
	Group                         int
	Why                           string // "size", "count", "window" or "close"
	Accepted, Triggered, Returned time.Time
}

type waiting struct {
	item
	sum      [32]byte
	accepted time.Time
	reply    chan answer // Capacity 1: a slow caller never delays the rest.
}

func (w *waiting) cost() int64 { return int64(len(w.Data)) + fileOverhead }

// A bounded, in-memory entry to packSet.commit. It owns the set until close
// returns. Nothing here is durable, and no commit rule is relaxed or retried.
type batcher struct {
	set    *packSet
	limits batchLimits
	wake   chan struct{}
	done   chan struct{}

	mu         sync.Mutex
	queue      []*waiting // In order of acceptance.
	active     map[uint64]bool
	used, peak int64
	closed     bool
	failed     error
	groups     int
}

func newBatcher(set *packSet, limits batchLimits) (*batcher, error) {
	if limits.window <= 0 || limits.bytes <= 0 || limits.buffer < limits.bytes || limits.files <= 0 {
		return nil, errors.New("invalid batch limits")
	}
	b := &batcher{set: set, limits: limits, wake: make(chan struct{}, 1), done: make(chan struct{}), active: map[uint64]bool{}}
	go b.run()
	return b, nil
}

// Refuse at once or answer exactly once. The caller hands over it.Data and
// must not change it afterwards. A refused file was never queued.
func (b *batcher) submit(it item) (<-chan answer, error) {
	if int64(len(it.Data)) > min(smallDefault, b.limits.bytes) {
		return nil, errInput
	}
	w := &waiting{item: it, reply: make(chan answer, 1)}
	b.mu.Lock()
	err := b.refusal()
	switch {
	case err != nil:
	case b.active[it.ID]:
		err = errInFlight
	case b.used+w.cost() > b.limits.buffer:
		err = errBusy
	default:
		b.active[it.ID] = true
		b.used += w.cost()
		b.peak = max(b.peak, b.used)
	}
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}

	// One bad file must not fail the group it would have joined.
	w.sum = sha256.Sum256(it.Data)
	b.mu.Lock()
	defer b.mu.Unlock()
	if it.Expected != nil && *it.Expected != w.sum {
		err = errInput
	} else {
		err = b.refusal() // Closed or failed while hashing.
	}
	if err != nil {
		b.release(w)
		return nil, err
	}
	w.Expected = &w.sum
	w.accepted = time.Now()
	b.queue = append(b.queue, w)
	b.signal()
	return w.reply, nil
}

func (b *batcher) refusal() error {
	if b.failed != nil {
		return errStopped
	}
	if b.closed {
		return errClosed
	}
	return nil
}

func (b *batcher) release(w *waiting) {
	delete(b.active, w.ID)
	b.used -= w.cost()
}

func (b *batcher) signal() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// Stop accepting, commit everything already accepted, then return. The set
// is not closed. The first commit error, if any, is reported again here.
func (b *batcher) close() error {
	b.mu.Lock()
	b.closed = true
	b.signal()
	b.mu.Unlock()
	<-b.done
	return b.failed
}

func (b *batcher) run() {
	defer close(b.done)
	for {
		group, why := b.next()
		if group == nil {
			return
		}
		if err := b.commit(group, why); err != nil {
			b.fail(err)
			return
		}
	}
}

// Files keep their order. A group ends at exactly limits.bytes, before the
// first file that would exceed it, or at limits.files.
func (b *batcher) next() ([]*waiting, string) {
	for {
		b.mu.Lock()
		n, size, full := 0, int64(0), false
		for _, w := range b.queue {
			if n == b.limits.files {
				break
			}
			if size+int64(len(w.Data)) > b.limits.bytes {
				full = true
				break
			}
			n, size = n+1, size+int64(len(w.Data))
		}
		var why string
		var timer <-chan time.Time
		switch {
		case full || size == b.limits.bytes:
			why = "size"
		case n == b.limits.files:
			why = "count"
		case b.closed:
			why = "close"
		case n > 0:
			if left := b.limits.window - time.Since(b.queue[0].accepted); left > 0 {
				timer = time.After(left)
			} else {
				why = "window" // Also when it expired during the last commit.
			}
		}
		if why != "" {
			group := append([]*waiting(nil), b.queue[:n]...)
			clear(b.queue[:n])
			b.queue = b.queue[n:]
			b.mu.Unlock()
			if n == 0 {
				return nil, ""
			}
			return group, why
		}
		b.mu.Unlock()
		select {
		case <-b.wake:
		case <-timer:
		}
	}
}

func (b *batcher) commit(group []*waiting, why string) error {
	b.groups++
	base := answer{Group: b.groups, Why: why, Triggered: time.Now()}
	// commit rejects a whole request for one conflicting ID and stops the
	// set. Answer such a file alone, by the same comparison.
	var items []item
	var sent []*waiting
	for _, w := range group {
		if i := b.set.owner(w.ID); i >= 0 {
			if e, _ := b.set.stores[i].meta.find(w.ID); e.Hash != w.sum || int(e.Size) != len(w.Data) {
				got := base
				got.Err, got.Returned = errConflict, time.Now()
				b.reply(w, got)
				continue
			}
		}
		items, sent = append(items, w.item), append(sent, w)
	}
	if len(items) == 0 {
		return nil
	}
	rows, err := b.set.commit(items)
	base.Returned = time.Now()
	if err == nil && len(rows) != len(sent) {
		err = errors.New("wrong number of receipts")
	}
	for i := 0; err == nil && i < len(sent); i++ {
		if rows[i].ID != sent[i].ID || rows[i].Hash != sent[i].sum {
			err = errors.New("receipt of another file")
		}
	}
	for i, w := range sent {
		got := base
		if err != nil {
			got.Err = fmt.Errorf("%w: %w", errUnconfirmed, err)
		} else {
			got.placed = rows[i]
		}
		b.reply(w, got)
	}
	return err
}

// Free the space first: a caller holding its answer can submit again.
func (b *batcher) reply(w *waiting, got answer) {
	b.mu.Lock()
	b.release(w)
	b.mu.Unlock()
	w.Data = nil
	got.Accepted = w.accepted
	w.reply <- got
}

// The set stays stopped after an error. Files still queued were not tried.
func (b *batcher) fail(err error) {
	b.mu.Lock()
	b.failed = err
	rest := b.queue
	b.queue = nil
	b.mu.Unlock()
	for _, w := range rest {
		b.reply(w, answer{Err: errStopped})
	}
}
