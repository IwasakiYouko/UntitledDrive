// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"errors"
	"syscall"
)

// A reader holds shared locks for one request. It has no write, recovery
// or sync methods. This view describes visibility, not durable publication.
type reader struct {
	*packFiles
	size     int64
	ahead    bool
	deleting *uint64
}

type response struct {
	Status int
	State  string
	Alarm  bool
	Data   []byte
}

func openReader(root string, restored bool) (*reader, error) {
	return openReaderAt(single(root), restored)
}

func openReaderAt(at place, restored bool) (*reader, error) {
	if restored {
		return nil, errRestored
	}
	files, err := openFiles(at, syscall.LOCK_SH, false)
	if err != nil {
		return nil, err
	}
	if err = files.loadIndex(); err != nil {
		files.close()
		return nil, err
	}
	r := &reader{packFiles: files}
	if err = r.validate(); err != nil {
		files.close()
		return nil, err
	}
	return r, nil
}

// A guard exactly one reservation ahead still binds the immutable rows
// before Next.Before. Neither a different batch nor an arbitrary tail does.
func (r *reader) validate() error {
	size, err := r.identity(syscall.LOCK_SH)
	if err != nil {
		return err
	}
	m := r.meta // readIndex validated both batches, continuity and all extents.
	if size < m.Last.After {
		return errors.New("short committed pack")
	}
	r.size = size
	if r.deleting, err = r.guardState(m.Last); err == nil {
		// Bytes beyond the reservation contradict this view. Even a
		// verified old row may have been deleted in a later batch.
		limit := m.Last.After
		if len(m.Pending) != 0 {
			limit = m.Next.After
		}
		if size > limit {
			return errBeyond
		}
		return nil
	}
	if !errors.Is(err, errGuard) || len(m.Pending) == 0 || size != m.Next.After {
		return err
	}
	if err = r.matchGuard(m.Next); err != nil {
		return err
	}
	r.ahead = true
	return nil
}

// Negative answers need stronger evidence than a verified individual read.
// Do not use this test for mutating operations.
func (r *reader) canExclude(id uint64) bool {
	for _, p := range r.meta.Pending {
		if p.ID == id {
			return false
		}
	}
	return r.deleting == nil && !r.ahead && !r.meta.reachesFirstEnd(r.size) &&
		r.checkTail(r.size) == nil && r.checkCommitted() == nil
}

func (r *reader) read(id uint64) response {
	if r.deleting != nil && *r.deleting == id {
		return response{State: "unknown"}
	}
	e, ok := r.meta.find(id) // Only Rows, never Pending.
	if !ok {
		if !r.canExclude(id) {
			return response{State: "unknown"}
		}
		return response{Status: 404}
	}
	if e.Deleted {
		return response{Status: 404}
	}
	data, err := r.checked(e)
	if err != nil {
		return response{Status: 500, Alarm: true}
	}
	return response{Status: 200, Data: data}
}

// A visibility answer has no receipt, offset, digest or payload.
type visibility string

func (r *reader) query(id uint64) visibility {
	switch r.read(id).Status {
	case 200:
		return "visible"
	case 404:
		return "invisible"
	default:
		return "unknown"
	}
}
