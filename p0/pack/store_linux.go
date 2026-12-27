// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const (
	packName = "small.pack"
	metaName = "index.json"
	attr     = "user.p0-pack"
)

type packFiles struct {
	meta             index
	ssd, packs, file *os.File
}

func (s *packFiles) close() error {
	return errors.Join(s.file.Close(), s.packs.Close(), s.ssd.Close())
}

type store struct {
	*packFiles
	stopped, restored bool
	point             func(string) error
	write             func([]byte) (int, error)
}

func (s *store) close() error {
	s.stopped = true
	return s.packFiles.close()
}

type envelope struct {
	Meta index
	Sum  [32]byte
}

func encode(m index) ([]byte, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope{m, sha256.Sum256(b)})
}

func private(st os.FileInfo) bool {
	stat := st.Sys().(*syscall.Stat_t)
	return stat.Uid == uint32(os.Geteuid()) && (st.IsDir() && st.Mode().Perm() == 0700 ||
		st.Mode().IsRegular() && st.Mode().Perm() == 0600 && stat.Nlink == 1)
}

func privateBytes(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !private(info) {
		return nil, errors.New("unsafe metadata file")
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func readIndex(path string) (index, error) {
	raw, err := privateBytes(path)
	if err != nil {
		return index{}, err
	}
	var env envelope
	if err = json.Unmarshal(raw, &env); err != nil {
		return index{}, err
	}
	want, err := encode(env.Meta)
	if err != nil || !bytes.Equal(raw, want) {
		return index{}, errors.New("metadata checksum or encoding")
	}
	return env.Meta, env.Meta.validate()
}

// The two directories owned by one pack: its index, and its content + guard.
type place struct{ ssd, packs string }

func single(root string) place {
	return place{filepath.Join(root, "ssd"), filepath.Join(root, "hdd/packs")}
}

func privateDirs(dirs ...string) error {
	for _, dir := range dirs {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !private(info) {
			return errors.New("unsafe fixture directory")
		}
	}
	return nil
}

// Only pre-provisioned fixture paths, no directory creation or pack
// discovery. The tree is private and stable with no non-cooperating writers.
func openFiles(at place, lock int, write bool) (*packFiles, error) {
	flags := os.O_RDONLY
	if write {
		flags = os.O_RDWR | os.O_APPEND
	}
	if err := privateDirs(at.ssd, filepath.Dir(at.packs), at.packs); err != nil {
		return nil, err
	}
	d, err := os.OpenFile(at.ssd, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	var f, packs *os.File
	ok := false
	defer func() {
		if !ok {
			if packs != nil {
				packs.Close()
			}
			if f != nil {
				f.Close()
			}
			d.Close()
		}
	}()
	if err = syscall.Flock(int(d.Fd()), lock|syscall.LOCK_NB); err != nil {
		return nil, err
	}
	path := filepath.Join(at.packs, packName)
	f, err = os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	packs, err = os.OpenFile(filepath.Dir(path), os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), lock|syscall.LOCK_NB); err != nil {
		return nil, err
	}
	ok = true
	return &packFiles{ssd: d, packs: packs, file: f}, nil
}

// The caller chooses whether durable confirmation is required. Readers
// only load the currently visible name, never sync either directory.
func (s *packFiles) loadIndex() error {
	m, err := readIndex(filepath.Join(s.ssd.Name(), metaName))
	if err == nil {
		s.meta = m
	}
	return err
}

func openStore(root string) (*store, error) { return openStoreAt(single(root)) }

func openStoreAt(at place) (*store, error) {
	files, err := openFiles(at, syscall.LOCK_EX, true)
	if err != nil {
		return nil, err
	}
	if err = files.ssd.Sync(); err == nil {
		err = files.loadIndex()
	}
	if err != nil {
		files.close()
		return nil, err
	}
	s := &store{packFiles: files, point: func(string) error { return nil }, write: files.file.Write}
	if _, _, err = s.inspectDeletion(false); err != nil {
		files.close()
		return nil, err
	}
	return s, nil
}

// Simulated atomic metadata only. Never promote abandoned candidates.
// An error ends this worker even if the new name is already visible.
func (s *store) save(m index, stage string) error {
	if err := m.validate(); err != nil {
		return err
	}
	raw, err := encode(m)
	if err != nil {
		return err
	}
	if err = s.replace(s.ssd, metaName, raw, stage, m); err != nil {
		return err
	}
	s.meta = m
	return nil
}

func (s *store) replace(d *os.File, name string, raw []byte, stage string, next index) error {
	dir := d.Name()
	tmp, err := os.CreateTemp(dir, ".candidate-")
	if err != nil {
		return err
	}
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err = s.point(stage + "-temp"); err != nil {
		return err
	}
	switch stage {
	case "guard":
		size, err := s.inspect(true)
		if err != nil {
			return err
		}
		if size != s.meta.Next.After {
			return errors.New("short batch before guard")
		}
	case "delete-guard":
		if err = s.writable(); err != nil {
			return err
		}
	case "delete":
		if err = s.verifyDeletion(next); err != nil {
			return err
		}
	case "commit":
		if err = s.matchGuard(s.meta.Next); err != nil {
			return err
		}
	}
	if err = os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	if err = s.point(stage + "-replaced"); err != nil {
		return err
	}
	if stage == "guard" || stage == "delete-guard" || stage == "delete" {
		if err = s.point(stage + "-sync"); err != nil {
			return err
		}
	}
	if err = d.Sync(); err != nil {
		return err
	}
	return s.point(stage + "-durable")
}

// Confirm is a separate, exclusive operation. No recovery, deletion or
// content write is available through this descriptor. A visible index
// replacement alone is insufficient to return a receipt.
func confirm(root string, id uint64, restored bool, point func(string) error) (outcome, error) {
	return confirmAt(single(root), id, restored, point)
}

func confirmAt(at place, id uint64, restored bool, point func(string) error) (outcome, error) {
	unknown := outcome{State: "unknown"}
	if restored {
		return unknown, errRestored
	}
	files, err := openFiles(at, syscall.LOCK_EX, false)
	if err != nil {
		return unknown, err
	}
	defer files.close()
	if err = point("confirm-sync"); err != nil {
		return unknown, err
	}
	if err = files.ssd.Sync(); err != nil {
		return unknown, err
	}
	if err = point("confirm-synced"); err != nil {
		return unknown, err
	}
	if err = files.loadIndex(); err != nil {
		return unknown, err
	}
	if err = point("confirm-reloaded"); err != nil {
		return unknown, err
	}
	size, err := files.identity(syscall.LOCK_EX)
	if err != nil {
		return unknown, err
	}
	if err = files.matchGuard(files.meta.Last); err != nil {
		return unknown, err
	}
	if len(files.meta.Pending) != 0 {
		return unknown, errPending
	}
	if size != files.meta.end() {
		return unknown, errors.New("unconfirmed pack boundary")
	}
	if err = files.checkCommitted(); err != nil {
		return unknown, err
	}
	if err = point("confirm-verified"); err != nil {
		return unknown, err
	}
	row, ok := files.meta.find(id)
	if !ok {
		return outcome{State: "uncommitted"}, nil
	}
	row.Deleted = false // Original result only, never restore visibility.
	return outcome{State: "committed", Receipt: &row}, nil
}
