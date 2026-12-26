// SPDX-License-Identifier: AGPL-3.0-only

// Package upload probes resumable writes on isolated P0 samples.
package upload

import (
	"crypto/sha256"
	"encoding"
	"encoding/binary"
	"errors"
	"hash"
)

// The state is opaque and can contain bytes of the last partial block.
// Keep it private. The checksum detects accidental corruption, not forgery.
type checkpoint struct {
	offset int64
	state  []byte
	check  [sha256.Size]byte
}

func (c checkpoint) checksum() [sha256.Size]byte {
	buf := make([]byte, 8+len(c.state))
	binary.BigEndian.PutUint64(buf, uint64(c.offset))
	copy(buf[8:], c.state)
	return sha256.Sum256(buf)
}

func save(h hash.Hash, offset int64) (checkpoint, error) {
	if offset < 0 {
		return checkpoint{}, errors.New("negative upload offset")
	}
	m, ok := h.(encoding.BinaryMarshaler)
	if !ok {
		return checkpoint{}, errors.New("cannot marshal hash state")
	}
	state, err := m.MarshalBinary()
	if err != nil {
		return checkpoint{}, err
	}
	c := checkpoint{offset: offset, state: state}
	c.check = c.checksum()
	return c, nil
}

func (c checkpoint) restore(offset int64) (hash.Hash, error) {
	if offset < 0 || offset != c.offset {
		return nil, errors.New("upload offset mismatch")
	}
	if len(c.state) == 0 || c.check != c.checksum() {
		return nil, errors.New("damaged upload checkpoint")
	}
	h := sha256.New()
	u, ok := h.(encoding.BinaryUnmarshaler)
	if !ok {
		return nil, errors.New("cannot restore SHA-256 state")
	}
	if err := u.UnmarshalBinary(c.state); err != nil {
		return nil, err
	}
	return h, nil
}
