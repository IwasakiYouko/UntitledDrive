// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

const (
	staging   = "upload.part"
	final     = "upload.bin"
	maxSample = 64 << 10
)

// Per-sample hooks let tests fail an individual syscall without global state.
type diskOps struct {
	fallocate func(int, uint32, int64, int64) error
	syncDir   func(*os.File) error
}

func localDisk() diskOps {
	return diskOps{syscall.Fallocate, (*os.File).Sync}
}

// The directory is private and stable. Each process holds an exclusive lock.
type sample struct {
	diskOps
	dir, file *os.File
	total     int64
	confirmed [sha256.Size]byte
	renamed   bool
	published [sha256.Size]byte
}

func (s *sample) close() error {
	return errors.Join(s.file.Close(), s.dir.Close())
}

func (ops diskOps) start(dir string, prefix []byte, total int64) (*sample, checkpoint, error) {
	return ops.startNamed(dir, staging, prefix, total)
}

func (ops diskOps) startNamed(dir, name string, prefix []byte, total int64) (*sample, checkpoint, error) {
	if total < int64(len(prefix)) || total > maxSample {
		return nil, checkpoint{}, errors.New("invalid sample length")
	}
	d, err := os.Open(dir)
	if err != nil {
		return nil, checkpoint{}, err
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_RDWR|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		d.Close()
		return nil, checkpoint{}, err
	}
	s := &sample{diskOps: ops, dir: d, file: f, total: total}
	c, err := s.initialize(prefix)
	if err != nil {
		return nil, checkpoint{}, errors.Join(err, s.close())
	}
	s.confirmed = c.check
	return s, c, nil
}

func (s *sample) initialize(prefix []byte) (checkpoint, error) {
	if err := syscall.Flock(int(s.file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return checkpoint{}, err
	}
	if err := s.reserve(0); err != nil {
		return checkpoint{}, err
	}
	if err := appendSynced(s.file, prefix); err != nil {
		return checkpoint{}, err
	}
	if err := s.syncDir(s.dir); err != nil {
		return checkpoint{}, fmt.Errorf("sync new staging entry: %w", err)
	}
	h := sha256.New()
	h.Write(prefix)
	return save(h, int64(len(prefix)))
}

func (s *sample) reserve(offset int64) error {
	const keepSize = 0x01 // FALLOC_FL_KEEP_SIZE
	if s.total > offset {
		if err := s.fallocate(int(s.file.Fd()), keepSize, offset, s.total-offset); err != nil {
			return fmt.Errorf("reserve upload space: %w", err)
		}
	}
	info, err := s.file.Stat()
	if err != nil {
		return err
	}
	if info.Size() != offset {
		return errors.New("reservation changed logical length")
	}
	return nil
}

// Check the name against the pinned file, including on post-rename retries.
// A matching digest alone cannot establish ownership.
func (s *sample) ownedSize(name string) (int64, error) {
	info, err := s.file.Stat()
	if err != nil {
		return 0, err
	}
	entry, err := os.Lstat(filepath.Join(s.dir.Name(), name))
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(info, entry) || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return 0, errors.New("upload file identity or link count changed")
	}
	return info.Size(), nil
}

// Independent integrity guard for these bounded samples. It never feeds the
// restored hash, which receives only the new suffix.
func (s *sample) verifyBytes(n int64, want []byte) error {
	h := sha256.New()
	if _, err := io.CopyN(h, io.NewSectionReader(s.file, 0, n), n); err != nil {
		return err
	}
	if !bytes.Equal(h.Sum(nil), want) {
		return errors.New("stored bytes disagree with upload state")
	}
	return nil
}

func (s *sample) finish(c checkpoint, suffix []byte, want [sha256.Size]byte) error {
	if c.check != s.confirmed || c.offset < 0 || c.offset > s.total {
		return errors.New("unexpected checkpoint")
	}
	// Once renamed, a retry can validate the actual target without a client
	// retransmitting the suffix. A supplied suffix must still agree.
	checkSuffix := !s.renamed || len(suffix) != 0
	if checkSuffix && c.offset != s.total-int64(len(suffix)) {
		return errors.New("unexpected checkpoint or suffix length")
	}
	h, err := c.restore(c.offset)
	if err != nil {
		return err
	}
	prefix := h.Sum(nil)
	if checkSuffix {
		h.Write(suffix)
		if !bytes.Equal(h.Sum(nil), want[:]) {
			return errors.New("whole-file SHA-256 mismatch")
		}
	}

	if s.renamed {
		if want != s.published {
			return errors.New("different digest on publish retry")
		}
		if _, err := os.Lstat(filepath.Join(s.dir.Name(), staging)); !errors.Is(err, os.ErrNotExist) {
			return errors.New("staging name not confirmed absent after rename")
		}
		size, err := s.ownedSize(final)
		if err != nil {
			return err
		}
		if size != s.total {
			return errors.New("published length changed")
		}
		if err := s.verifyBytes(size, want[:]); err != nil {
			return err
		}
	} else {
		// Avoid disturbing even our own staging bytes on a known conflict.
		// renameNew still enforces no-replace atomically.
		if _, err := os.Lstat(filepath.Join(s.dir.Name(), final)); err == nil {
			return os.ErrExist
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := s.resume(c.offset, prefix, suffix, want); err != nil {
			return err
		}
		if err := renameNew(s.dir); err != nil {
			return fmt.Errorf("publish upload: %w", err)
		}
		s.renamed, s.published = true, want
	}
	if err := s.syncDir(s.dir); err != nil {
		return fmt.Errorf("published, directory sync failed: %w", err)
	}
	return nil
}

func (s *sample) resume(offset int64, prefix, suffix []byte, want [sha256.Size]byte) error {
	size, err := s.ownedSize(staging)
	if err != nil {
		return err
	}
	if size < offset || size > s.total {
		return errors.New("staging length outside confirmed and declared bounds")
	}
	if err := s.verifyBytes(offset, prefix); err != nil {
		return err
	}
	if size > offset {
		// Only the unconfirmed tail of our locked file may be discarded.
		if err := s.file.Truncate(offset); err != nil {
			return err
		}
	}
	// Truncation can release extents. Repeat even after a failed reservation
	// left a file whose length already equals the confirmed offset.
	if err := s.reserve(offset); err != nil {
		return err
	}
	if err := appendSynced(s.file, suffix); err != nil {
		return err
	}
	size, err = s.ownedSize(staging)
	if err != nil {
		return err
	}
	if size != s.total {
		return errors.New("unexpected length after append")
	}
	return s.verifyBytes(s.total, want[:])
}

func appendSynced(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

// Linux/amd64 UAPI: asm/unistd_64.h and linux/fs.h. os.Rename could
// replace a racing destination. Fail closed if renameat2 is unavailable.
func renameNew(d *os.File) error {
	return renameNoReplace(d, staging, final)
}

func renameNoReplace(d *os.File, from, to string) error {
	return renameBetween(d, from, d, to)
}

func renameBetween(src *os.File, from string, dst *os.File, to string) error {
	const (
		sysRenameat2    = 316
		renameNoReplace = 1
	)
	oldName := []byte(from + "\x00")
	newName := []byte(to + "\x00")
	_, _, errno := syscall.Syscall6(sysRenameat2,
		src.Fd(), uintptr(unsafe.Pointer(&oldName[0])),
		dst.Fd(), uintptr(unsafe.Pointer(&newName[0])),
		renameNoReplace, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
