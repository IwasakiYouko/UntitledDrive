// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
)

const guardName = packName + ".guard"

var (
	errBeyond   = errors.New("unreserved pack tail")
	errGuard    = errors.New("guard does not match last committed batch")
	errPending  = errors.New("explicit recovery required")
	errStopped  = errors.New("store stopped")
	errRestored = errors.New("restored database requires independent review")
)

// Each attempt has a fresh ID even for byte-identical input. The digest
// binds the whole immutable prefix, including entry IDs and boundaries.
type batch struct {
	ID, Previous  string
	Before, After int64
	Digest        [32]byte
}

func entriesHash(rows []entry) [32]byte {
	h := sha256.New()
	for _, e := range rows {
		h.Write(e.header())
		h.Write(e.Hash[:])
	}
	return [32]byte(h.Sum(nil))
}

func (b batch) valid(rows []entry) bool {
	if len(rows) == 0 {
		return b == (batch{})
	}
	if len(b.ID) < 26 || b.ID == b.Previous || b.After != rows[len(rows)-1].end() ||
		b.Digest != entriesHash(rows) || b.Before == 0 && b.Previous != "" || b.Before != 0 && len(b.Previous) < 26 {
		return false
	}
	for _, e := range rows {
		if e.Offset == b.Before {
			return true
		}
	}
	return false
}

func (m index) validateBatches() error {
	if !m.Last.valid(m.Rows) || len(m.HalfHashes) != len(m.Pending) {
		return errors.New("invalid committed batch or prefix checks")
	}
	if len(m.Pending) == 0 {
		if m.Next != (batch{}) {
			return errors.New("orphan batch")
		}
	} else if m.Next.Previous != m.Last.ID || m.Next.Before != m.end() ||
		!m.Next.valid(slices.Concat(m.Rows, m.Pending)) {
		return errors.New("invalid pending batch")
	}
	return nil
}

// A guard names the latest batch that MAY have been committed. It is
// independent of the SSD index and must never be restored along with it.
type guard struct {
	Version       int
	Pack          string
	Device, Inode uint64
	Token         string
	Batch         batch
	Deleted       []uint64
}

func guardBytes(m index, b batch) ([]byte, error) {
	g := guard{Version: 2, Pack: m.Pack, Device: m.Device, Inode: m.Inode, Token: m.Token, Batch: b}
	for _, e := range m.Rows {
		if e.Deleted {
			g.Deleted = append(g.Deleted, e.ID)
		}
	}
	slices.Sort(g.Deleted)
	raw, err := json.Marshal(g)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Guard guard
		Sum   [32]byte
	}{g, sha256.Sum256(raw)})
}

// A single extra tombstone may fence an interrupted permanent deletion.
// Reconstruct the entire expected guard including its checksum. Never infer
// a missing tombstone from a batch digest or from the pack bytes.
func (s *packFiles) guardState(b batch) (*uint64, error) {
	got, err := privateBytes(filepath.Join(s.packs.Name(), guardName))
	if err != nil {
		return nil, err
	}
	m := s.meta
	want, err := guardBytes(m, b)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(got, want) {
		return nil, nil
	}
	if len(m.Pending) != 0 || b != m.Last {
		return nil, errGuard
	}
	var env struct{ Guard guard }
	if json.Unmarshal(got, &env) != nil {
		return nil, errGuard
	}
	for _, id := range env.Guard.Deleted {
		e, ok := m.find(id)
		if !ok {
			return nil, errGuard
		}
		if e.Deleted {
			continue
		}
		next := m.withDeletion(e)
		want, err = guardBytes(next, b)
		if err != nil || !bytes.Equal(got, want) {
			return nil, errGuard
		}
		return &id, nil
	}
	return nil, errGuard
}

func (s *packFiles) matchGuard(b batch) error {
	ahead, err := s.guardState(b)
	if ahead != nil {
		return errGuard
	}
	return err
}

func (s *store) protect() error {
	if err := s.point("guard-before-temp"); err != nil {
		return err
	}
	raw, err := guardBytes(s.meta, s.meta.Next)
	if err != nil {
		return err
	}
	if err = s.replace(s.packs, guardName, raw, "guard", s.meta); err != nil {
		return err
	}
	return s.matchGuard(s.meta.Next)
}

func (s *store) stopOnError(err *error) {
	if *err != nil {
		s.stopped = true
	}
}

// Run under the two cooperative locks. Re-read the three names, even on a
// previously opened instance. The enclosing private directories are stable.
func (s *store) inspect(full bool) (int64, error) {
	size, ahead, err := s.inspectDeletion(full)
	if ahead != nil {
		return 0, errGuard
	}
	return size, err
}

func (s *store) inspectDeletion(full bool) (int64, *uint64, error) {
	if s.stopped {
		return 0, nil, errStopped
	}
	if s.restored {
		return 0, nil, errRestored
	}
	size, err := s.identity(syscall.LOCK_EX)
	if err != nil {
		return 0, nil, err
	}
	ahead, err := s.guardState(s.meta.Last)
	if err != nil {
		return 0, nil, err
	}
	if size < s.meta.end() {
		return 0, nil, errors.New("short committed pack")
	}
	if err = s.checkTail(size); err != nil {
		return 0, nil, err
	}
	if full {
		if err = s.checkCommitted(); err != nil {
			return 0, nil, err
		}
	}
	return size, ahead, nil
}

// Bounds memory to maxCheckers+1 records of at most smallDefault each.
const maxCheckers = 4

// Reread and verify every committed record. Reads stay sequential, one at a
// time in pack order. Only hashing is shared out, and nothing is reported
// until every record read has been verified. Never skip a record here.
func (s *packFiles) checkCommitted() error {
	type job struct {
		entry  entry
		record []byte
	}
	workers := min(runtime.GOMAXPROCS(0), maxCheckers, len(s.meta.Rows))
	jobs, free := make(chan job), make(chan []byte, workers+1)
	for range workers + 1 {
		free <- nil
	}
	var bad atomic.Bool
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for j := range jobs {
				if !j.entry.matches(j.record) {
					bad.Store(true)
				}
				free <- j.record
			}
		})
	}
	var err error
	for _, e := range s.meta.Rows {
		var record []byte
		if record, err = s.load(e, <-free); err != nil || bad.Load() {
			break
		}
		jobs <- job{e, record}
	}
	close(jobs)
	wg.Wait()
	// A bad record always precedes the record whose read failed.
	if bad.Load() {
		return errRecord
	}
	return err
}

// Lock the same two objects in the same order for both paths. Identity
// alone is never sufficient to authorize a write or truncate.
func (s *packFiles) identity(lock int) (int64, error) {
	for _, f := range []*os.File{s.ssd, s.file} {
		if err := syscall.Flock(int(f.Fd()), lock|syscall.LOCK_NB); err != nil {
			return 0, err
		}
	}
	m := s.meta
	disk, err := privateBytes(filepath.Join(s.ssd.Name(), metaName))
	if err != nil {
		return 0, err
	}
	raw, err := encode(m)
	if err != nil || !bytes.Equal(raw, disk) {
		return 0, errors.New("index changed while open")
	}
	info, err := s.file.Stat()
	if err != nil {
		return 0, err
	}
	path := s.file.Name()
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) || !info.Mode().IsRegular() || !private(info) {
		return 0, errors.New("unsafe pack")
	}
	st := info.Sys().(*syscall.Stat_t)
	var token [64]byte
	n, err := syscall.Getxattr(path, attr, token[:])
	if err != nil || string(token[:n]) != m.Token || st.Ino != m.Inode || uint64(st.Dev) != m.Device {
		return 0, errors.New("pack identity mismatch")
	}
	return info.Size(), nil
}

func (s *store) writable() error {
	if _, err := s.inspect(true); err != nil {
		return err
	}
	if len(s.meta.Pending) != 0 {
		return errPending
	}
	return nil
}

type outcome struct {
	State   string
	Receipt *entry
}
