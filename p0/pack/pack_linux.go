// SPDX-License-Identifier: AGPL-3.0-only

// Package pack is a local, single-pool P0 experiment, not an upload service.
package pack

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"slices"
	"syscall"
)

const (
	headerSize   = 16
	packSize     = 1 << 30
	smallDefault = 4 << 20
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

type item struct {
	ID       uint64
	Data     []byte
	Expected *[32]byte
}

// Offsets identify headers. The pack identity is shared by the whole index.
type entry struct {
	ID        uint64
	Offset    int64
	Size, CRC uint32
	Hash      [32]byte
	Deleted   bool
}

func (e entry) end() int64 { return e.Offset + headerSize + int64(e.Size) }

func (e entry) header() []byte {
	var h [headerSize]byte
	binary.BigEndian.PutUint64(h[:8], e.ID)
	binary.BigEndian.PutUint32(h[8:12], e.Size)
	binary.BigEndian.PutUint32(h[12:], e.CRC)
	return h[:]
}

// One synthetic derived task per committed ID. Pending reserves an append
// range but is never a visible record, a result, or a runnable task.
type index struct {
	Version       int
	Pack          string
	Device, Inode uint64
	Token         string
	Rows          []entry
	Tasks         []uint64
	DeletedBytes  int64
	Pending       []entry
	Last, Next    batch
	HalfHashes    [][32]byte
}

func (m index) end() int64 {
	if len(m.Rows) == 0 {
		return 0
	}
	return m.Rows[len(m.Rows)-1].end()
}

func (m index) find(id uint64) (entry, bool) {
	for _, e := range m.Rows {
		if e.ID == id {
			return e, true
		}
	}
	return entry{}, false
}

func (m index) validate() error {
	if m.Version != 2 || m.Pack != packName || len(m.Token) < 26 || len(m.Rows) != len(m.Tasks) {
		return errors.New("invalid pack index")
	}
	var next, deleted int64
	seen := map[uint64]bool{}
	for group, rows := range [][]entry{m.Rows, m.Pending} {
		for i, e := range rows {
			if seen[e.ID] || e.Offset != next || e.Size > smallDefault || e.end() > packSize {
				return errors.New("invalid pack extents or duplicate ID")
			}
			if group == 0 && m.Tasks[i] != e.ID || group == 1 && e.Deleted {
				return errors.New("invalid task or reservation")
			}
			seen[e.ID] = true
			next = e.end()
			if e.Deleted {
				deleted += int64(e.Size)
			}
		}
	}
	if deleted != m.DeletedBytes {
		return errors.New("invalid deleted byte count")
	}
	return m.validateBatches()
}

var (
	errRecord = errors.New("bad record header, CRC32C or SHA-256")
	errInput  = errors.New("duplicate request, wrong path or digest")

	errConflict = errors.New("ID conflict")
)

// Read one whole record, reusing buf when it is large enough.
func (s *packFiles) load(e entry, buf []byte) ([]byte, error) {
	n := headerSize + int(e.Size)
	if cap(buf) < n {
		buf = make([]byte, n)
	}
	buf = buf[:n]
	_, err := s.file.ReadAt(buf, e.Offset)
	return buf, err
}

func (e entry) matches(record []byte) bool {
	body := record[headerSize:]
	return bytes.Equal(record[:headerSize], e.header()) && crc32.Checksum(body, castagnoli) == e.CRC && sha256.Sum256(body) == e.Hash
}

// Validate each requested record independently. Reads never expose a
// partially verified payload. The caller maps a corrupt read to 500 + alarm.
func (s *packFiles) checked(e entry) ([]byte, error) {
	b, err := s.load(e, nil)
	if err != nil {
		return nil, err
	}
	if !e.matches(b) {
		return nil, errRecord
	}
	return b[headerSize:], nil
}

// Caller has found an existing live row. Never mutate the old view.
func (m index) withDeletion(row entry) index {
	m.Rows = slices.Clone(m.Rows)
	for i, e := range m.Rows {
		if e.ID == row.ID {
			m.Rows[i].Deleted = true
			m.DeletedBytes += int64(e.Size)
			break
		}
	}
	return m
}

func (s *store) verifyDeletion(next index) error {
	_, id, err := s.inspectDeletion(true)
	if err != nil {
		return err
	}
	if id == nil {
		return errGuard
	}
	row, ok := next.find(*id)
	if !ok || !row.Deleted {
		return errGuard
	}
	return nil
}

// Permanent deletion only. A durable guard one deletion ahead may only
// advance the corresponding tombstone, never be rolled back or extended.
func (s *store) markDeleted(id uint64) (err error) {
	defer s.stopOnError(&err)
	_, ahead, err := s.inspectDeletion(true)
	if err != nil {
		return err
	}
	if len(s.meta.Pending) != 0 {
		return errPending
	}
	if ahead != nil && *ahead != id {
		return errGuard
	}
	row, ok := s.meta.find(id)
	if !ok {
		return os.ErrNotExist
	}
	if row.Deleted {
		return nil
	}
	next := s.meta.withDeletion(row)
	if ahead == nil {
		raw, err := guardBytes(next, next.Last)
		if err != nil {
			return err
		}
		if err = s.replace(s.packs, guardName, raw, "delete-guard", next); err != nil {
			return err
		}
	} else {
		// The prior process might have died immediately after rename.
		if err = s.point("delete-retry-sync"); err != nil {
			return err
		}
		if err = s.packs.Sync(); err != nil {
			return err
		}
		if err = s.point("delete-retry-durable"); err != nil {
			return err
		}
	}
	if err = s.verifyDeletion(next); err != nil {
		return err
	}
	return s.save(next, "delete")
}

var errCompleteTail = errors.New("complete record possible; preserve pending tail")

// This bound is necessary but never sufficient. checkTail must also
// verify the actual header (including length) and any partial payload.
func (m index) reachesFirstEnd(size int64) bool {
	return len(m.Pending) > 0 && size >= m.Pending[0].end()
}

// Only the modeled midpoint cut has a payload prefix check. Unknown
// partial bodies stay on disk even if the header appears valid.
func (s *packFiles) checkTail(size int64) error {
	limit := s.meta.end()
	if len(s.meta.Pending) > 0 {
		limit = s.meta.Next.After
	}
	if size > limit {
		return errBeyond
	}
	for i, e := range s.meta.Pending {
		if size <= e.Offset {
			break
		}
		if size >= e.end() {
			if _, err := s.checked(e); err != nil {
				return err
			}
			continue
		}
		buf := make([]byte, size-e.Offset)
		if _, err := s.file.ReadAt(buf, e.Offset); err != nil {
			return err
		}
		// A stale reservation can be longer than a different complete
		// record on disk. A matching prefix hash cannot disprove that.
		if len(buf) >= headerSize && binary.BigEndian.Uint32(buf[8:12]) <= uint32(len(buf)-headerSize) {
			return errCompleteTail
		}
		n := min(len(buf), headerSize)
		if !bytes.Equal(buf[:n], e.header()[:n]) {
			return errors.New("unexpected tail header")
		}
		if len(buf) > headerSize && (len(buf)-headerSize != int(e.Size)/2 ||
			sha256.Sum256(buf[headerSize:]) != s.meta.HalfHashes[i]) {
			return errors.New("unverified partial payload")
		}
	}
	return nil
}

// Only explicit recovery can discard an uncommitted reservation.
func (s *store) recover() (err error) {
	defer s.stopOnError(&err)
	size, err := s.inspect(true)
	if err != nil {
		return err
	}
	end := s.meta.end()
	if len(s.meta.Pending) == 0 {
		return nil
	}
	// The active writer may verify a full batch before advancing the
	// guard. Recovery cannot distinguish those bytes from an acknowledged
	// batch whose index AND guard were restored to the old reservation.
	if s.meta.reachesFirstEnd(size) {
		return errCompleteTail
	}
	if size != end {
		if err = s.file.Truncate(end); err != nil {
			return err
		}
		if err = s.point("truncated"); err != nil {
			return err
		}
	}
	if err = s.syncData("recovery"); err != nil {
		return err
	}
	m := s.meta
	m.Pending = nil
	m.Next = batch{}
	m.HalfHashes = nil
	return s.save(m, "cleared")
}

func (s *store) syncData(stage string) error {
	if err := s.point(stage + "-sync"); err != nil {
		return err
	}
	if err := syscall.Fdatasync(int(s.file.Fd())); err != nil {
		return err
	}
	return s.point(stage + "-synced")
}

func (s *store) appendBytes(data []byte) error {
	n, err := s.write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

// The caller supplies one already assembled group. A returned error after
// metadata replacement means unknown outcome: close, reopen and confirm by ID.
func (s *store) commit(items []item) (_ []entry, err error) {
	defer s.stopOnError(&err)
	if err = s.writable(); err != nil {
		return nil, err
	}
	m := s.meta
	next := m.end()
	seen := map[uint64]bool{}
	var bodies [][]byte
	var results []entry
	for _, it := range items {
		sum := sha256.Sum256(it.Data)
		if seen[it.ID] || len(it.Data) > smallDefault || it.Expected != nil && *it.Expected != sum {
			return nil, errInput
		}
		seen[it.ID] = true
		if old, ok := m.find(it.ID); ok {
			if old.Hash != sum || int(old.Size) != len(it.Data) {
				return nil, errConflict
			}
			old.Deleted = false // Replay the original receipt without changing the tombstone.
			results = append(results, old)
			continue
		}
		e := entry{ID: it.ID, Offset: next, Size: uint32(len(it.Data)), CRC: crc32.Checksum(it.Data, castagnoli), Hash: sum}
		if e.end() > packSize {
			return nil, errors.New("fixture needs a new pack")
		}
		next = e.end()
		m.Pending = append(m.Pending, e)
		m.HalfHashes = append(m.HalfHashes, sha256.Sum256(it.Data[:len(it.Data)/2]))
		bodies = append(bodies, it.Data)
		results = append(results, e)
	}
	if len(bodies) == 0 {
		return results, nil
	}
	m.Next = batch{ID: rand.Text(), Previous: m.Last.ID, Before: m.end(), After: next, Digest: entriesHash(slices.Concat(m.Rows, m.Pending))}
	if err := s.point("verified"); err != nil {
		return nil, err
	}
	if err := s.save(m, "reserved"); err != nil {
		return nil, err
	}
	for i, e := range m.Pending {
		if err := s.appendBytes(e.header()); err != nil {
			return nil, err
		}
		if err := s.appendBytes(bodies[i]); err != nil {
			return nil, err
		}
		if err := s.point("record"); err != nil {
			return nil, err
		}
	}
	if err := s.syncData("batch"); err != nil {
		return nil, err
	}
	if err := s.protect(); err != nil {
		return nil, err
	}
	m.Rows = slices.Clone(m.Rows)
	m.Tasks = slices.Clone(m.Tasks)
	for _, e := range m.Pending {
		m.Rows = append(m.Rows, e)
		m.Tasks = append(m.Tasks, e.ID)
	}
	m.Pending = nil
	m.HalfHashes = nil
	m.Last, m.Next = m.Next, batch{}
	if err := s.save(m, "commit"); err != nil {
		return nil, err
	}
	return results, nil
}
