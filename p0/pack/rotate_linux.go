// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// A pack set is an ordered list of packs of one local pool (STO-07). Every
// pack keeps its own unchanged index, guard, locks and commit path. The set
// only decides which pack receives a group, and never moves content.
//
//	ssd/packs.json        simulated "packs" table, replaced atomically
//	ssd/<id>/             index of one pack
//	hdd/packs/<id>/       that pack and its guard
const registryName = "packs.json"

var (
	errTooBig = errors.New("group does not fit in one pack")
	errStray  = errors.New("unregistered pack has content; registry may be restored")
	errSeal   = errors.New("sealed pack differs from its registration")
)

// End and Last are recorded when sealing. They bind the old pack to its
// final committed boundary. Later tombstones change neither of them.
type packRef struct {
	ID     string
	Sealed bool
	End    int64
	Last   string
}

type registry struct {
	Version int
	Packs   []packRef
}

func (r registry) validate() error {
	if r.Version != 1 || len(r.Packs) == 0 {
		return errors.New("invalid pack registry")
	}
	seen := map[string]bool{}
	for i, p := range r.Packs {
		open := i == len(r.Packs)-1
		if len(p.ID) < 26 || filepath.Base(p.ID) != p.ID || seen[p.ID] || p.Sealed == open ||
			open && (p.End != 0 || p.Last != "") || !open && (p.End <= 0 || p.End > packSize || len(p.Last) < 26) {
			return errors.New("invalid pack registry")
		}
		seen[p.ID] = true
	}
	return nil
}

func (r registry) encode() ([]byte, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Registry registry
		Sum      [32]byte
	}{r, sha256.Sum256(b)})
}

// Never rebuilt from directory contents when missing or damaged.
func readRegistry(ssd string) (registry, error) {
	raw, err := privateBytes(filepath.Join(ssd, registryName))
	if err != nil {
		return registry{}, err
	}
	var env struct{ Registry registry }
	if err = json.Unmarshal(raw, &env); err != nil {
		return registry{}, err
	}
	want, err := env.Registry.encode()
	if err != nil || !bytes.Equal(raw, want) {
		return registry{}, errors.New("registry checksum or encoding")
	}
	return env.Registry, env.Registry.validate()
}

func (p packRef) matches(m index) error {
	if p.Sealed && (len(m.Pending) != 0 || m.end() != p.End || m.Last.ID != p.Last) {
		return errSeal
	}
	return nil
}

// The set directory lock is held in addition to the locks of each pack.
type setFiles struct {
	ssd, packs *os.File
	reg        registry
	stray      bool
}

func (f *setFiles) at(id string) place {
	return place{filepath.Join(f.ssd.Name(), id), filepath.Join(f.packs.Name(), id)}
}

func (f *setFiles) close() error { return errors.Join(f.packs.Close(), f.ssd.Close()) }

func openSet(root string, lock int, sync bool) (*setFiles, error) {
	at := single(root)
	if err := privateDirs(at.ssd, filepath.Dir(at.packs), at.packs); err != nil {
		return nil, err
	}
	const flags = os.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW
	ssd, err := os.OpenFile(at.ssd, flags, 0)
	if err != nil {
		return nil, err
	}
	packs, err := os.OpenFile(at.packs, flags, 0)
	if err != nil {
		ssd.Close()
		return nil, err
	}
	f := &setFiles{ssd: ssd, packs: packs}
	if err = syscall.Flock(int(ssd.Fd()), lock|syscall.LOCK_NB); err == nil && sync {
		err = ssd.Sync()
	}
	if err == nil {
		f.reg, err = readRegistry(at.ssd)
	}
	if err == nil {
		f.stray, err = f.hasStray()
	}
	if err != nil {
		f.close()
		return nil, err
	}
	return f, nil
}

// An interrupted rotation can only leave an EMPTY unregistered pack, because
// nothing is appended before registration. Content in one means that the
// registry is older than the packs. Neither case is adopted or removed here.
func (f *setFiles) hasStray() (bool, error) {
	entries, err := os.ReadDir(f.packs.Name())
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if !e.IsDir() || slices.ContainsFunc(f.reg.Packs, func(p packRef) bool { return p.ID == e.Name() }) {
			continue
		}
		info, err := os.Lstat(filepath.Join(f.packs.Name(), e.Name(), packName))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if info.Size() != 0 {
			return true, nil
		}
	}
	return false, nil
}

type packSet struct {
	*setFiles
	stores  []*store // Same order as the registry, the last one is open.
	limit   int64    // At most packSize, lowered only by boundary tests.
	stopped bool
	point   func(string) error
}

func (s *packSet) close() error {
	s.stopped = true
	var err error
	for _, p := range s.stores {
		err = errors.Join(err, p.close())
	}
	return errors.Join(err, s.setFiles.close())
}

func openPackSet(root string, restored bool) (*packSet, error) {
	if restored {
		return nil, errRestored
	}
	files, err := openSet(root, syscall.LOCK_EX, true)
	if err != nil {
		return nil, err
	}
	s := &packSet{setFiles: files, limit: packSize, point: func(string) error { return nil }}
	if err = s.load(); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// Every pack must open. An unreadable old index could hide an ID that has
// already been acknowledged, so nothing may be appended without it.
func (s *packSet) load() error {
	if s.stray {
		return errStray
	}
	seen := map[uint64]bool{}
	for _, ref := range s.reg.Packs {
		p, err := s.open(ref)
		if err != nil {
			return err
		}
		s.stores = append(s.stores, p)
		for _, e := range slices.Concat(p.meta.Rows, p.meta.Pending) {
			if seen[e.ID] {
				return errors.New("ID in two packs")
			}
			seen[e.ID] = true
		}
	}
	return nil
}

func (s *packSet) open(ref packRef) (*store, error) {
	p, err := openStoreAt(s.at(ref.ID))
	if err != nil {
		return nil, err
	}
	if err = ref.matches(p.meta); err != nil {
		p.close()
		return nil, err
	}
	p.point = func(step string) error { return s.point(step) }
	return p, nil
}

func (s *packSet) stopOnError(err *error) {
	if *err != nil {
		s.stopped = true
	}
}

// Same rule as one pack: lock and re-read before every change.
func (s *packSet) unchanged() error {
	if s.stopped {
		return errStopped
	}
	if err := syscall.Flock(int(s.ssd.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	disk, err := privateBytes(filepath.Join(s.ssd.Name(), registryName))
	if err != nil {
		return err
	}
	raw, err := s.reg.encode()
	if err != nil || !bytes.Equal(raw, disk) {
		return errors.New("registry changed while open")
	}
	return nil
}

func (s *packSet) owner(id uint64) int {
	return slices.IndexFunc(s.stores, func(p *store) bool {
		_, ok := p.meta.find(id)
		return ok
	})
}

// Offsets are only meaningful together with the pack.
type placed struct {
	Pack string
	entry
}

// Known IDs replay their first receipt from the pack that holds them. All
// new files of one group go to a single pack, so its index replacement stays
// the one atomic commit. If they do not fit, seal and rotate first.
func (s *packSet) commit(items []item) (_ []placed, err error) {
	defer s.stopOnError(&err)
	if err = s.unchanged(); err != nil {
		return nil, err
	}
	known := make([][]item, len(s.stores))
	var fresh []item
	var need int64
	for _, it := range items {
		if i := s.owner(it.ID); i >= 0 {
			known[i] = append(known[i], it)
			continue
		}
		fresh = append(fresh, it)
		need += headerSize + int64(len(it.Data))
	}
	if need > min(s.limit, packSize) {
		return nil, errTooBig
	}
	done := map[uint64]placed{}
	apply := func(i int, items []item) error {
		rows, err := s.stores[i].commit(items)
		for _, e := range rows {
			done[e.ID] = placed{s.reg.Packs[i].ID, e}
		}
		return err
	}
	for i, items := range known {
		if len(items) > 0 {
			if err = apply(i, items); err != nil {
				return nil, err
			}
		}
	}
	if len(fresh) > 0 {
		if s.stores[len(s.stores)-1].meta.end()+need > min(s.limit, packSize) {
			// Reject a bad group before it can cause a rotation.
			if err = checkInput(fresh); err != nil {
				return nil, err
			}
			if err = s.rotate(); err != nil {
				return nil, err
			}
		}
		if err = apply(len(s.stores)-1, fresh); err != nil {
			return nil, err
		}
	}
	var results []placed
	for _, it := range items {
		results = append(results, done[it.ID])
	}
	return results, nil
}

func checkInput(items []item) error {
	seen := map[uint64]bool{}
	for _, it := range items {
		if seen[it.ID] || len(it.Data) > smallDefault || it.Expected != nil && *it.Expected != sha256.Sum256(it.Data) {
			return errInput
		}
		seen[it.ID] = true
	}
	return nil
}

// Create and sync the new pack, then seal the old one and register the new
// one in a single registry replacement. Content is written only afterwards.
// The old pack is fully verified, and none of its files is touched.
func (s *packSet) rotate() error {
	old := s.stores[len(s.stores)-1]
	if err := old.writable(); err != nil {
		return err
	}
	id := rand.Text() // A retry never reuses the name of an earlier attempt.
	if err := createPack(s.at(id)); err != nil {
		return err
	}
	if err := errors.Join(s.packs.Sync(), s.ssd.Sync()); err != nil {
		return err
	}
	if err := s.point("pack-created"); err != nil {
		return err
	}
	next := registry{Version: 1, Packs: slices.Clone(s.reg.Packs)}
	last := &next.Packs[len(next.Packs)-1]
	last.Sealed, last.End, last.Last = true, old.meta.end(), old.meta.Last.ID
	next.Packs = append(next.Packs, packRef{ID: id})
	p, err := s.open(packRef{ID: id})
	if err != nil {
		return err
	}
	if err = writeRegistry(s.ssd, next, s.point); err != nil {
		p.close()
		return err
	}
	s.reg, s.stores = next, append(s.stores, p)
	return nil
}

func writeRegistry(ssd *os.File, r registry, point func(string) error) error {
	if err := r.validate(); err != nil {
		return err
	}
	raw, err := r.encode()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(ssd.Name(), ".candidate-")
	if err != nil {
		return err
	}
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err = point("registry-temp"); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), filepath.Join(ssd.Name(), registryName)); err != nil {
		return err
	}
	if err = point("registry-replaced"); err != nil {
		return err
	}
	if err = ssd.Sync(); err != nil {
		return err
	}
	return point("registry-durable")
}

func writeNew(path string, raw []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// Exclusive creation only. The caller syncs both parent directories.
func createPack(at place) error {
	for _, dir := range []string{at.ssd, at.packs} {
		if err := os.Mkdir(dir, 0700); err != nil {
			return err
		}
	}
	path := filepath.Join(at.packs, packName)
	if err := writeNew(path, nil); err != nil {
		return err
	}
	token := rand.Text()
	if err := syscall.Setxattr(path, attr, []byte(token), 1); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	st := info.Sys().(*syscall.Stat_t)
	m := index{Version: 2, Pack: packName, Device: uint64(st.Dev), Inode: st.Ino, Token: token}
	protection, err := guardBytes(m, m.Last)
	if err != nil {
		return err
	}
	raw, err := encode(m)
	if err != nil {
		return err
	}
	if err = writeNew(filepath.Join(at.packs, guardName), protection); err != nil {
		return err
	}
	if err = writeNew(filepath.Join(at.ssd, metaName), raw); err != nil {
		return err
	}
	for _, dir := range []string{at.packs, at.ssd} {
		d, err := os.Open(dir)
		if err != nil {
			return err
		}
		if err = errors.Join(d.Sync(), d.Close()); err != nil {
			return err
		}
	}
	return nil
}

// Only the open pack can hold a reservation. The rules are its own.
func (s *packSet) recover() (err error) {
	defer s.stopOnError(&err)
	if err = s.unchanged(); err != nil {
		return err
	}
	return s.stores[len(s.stores)-1].recover()
}

func (s *packSet) markDeleted(id uint64) (err error) {
	defer s.stopOnError(&err)
	if err = s.unchanged(); err != nil {
		return err
	}
	i := s.owner(id)
	if i < 0 {
		return os.ErrNotExist
	}
	return s.stores[i].markDeleted(id)
}

// A pack that cannot be opened hides only its own files: other packs stay
// readable, but a missing ID is then unknown instead of absent.
type setReader struct {
	*setFiles
	readers []*reader // nil when that pack was refused.
}

func openSetReader(root string, restored bool) (*setReader, error) {
	if restored {
		return nil, errRestored
	}
	files, err := openSet(root, syscall.LOCK_SH, false)
	if err != nil {
		return nil, err
	}
	s := &setReader{setFiles: files}
	for _, ref := range files.reg.Packs {
		r, err := openReaderAt(files.at(ref.ID), false)
		if err == nil && ref.matches(r.meta) != nil {
			r.close()
			r = nil
		}
		s.readers = append(s.readers, r)
	}
	return s, nil
}

func (s *setReader) close() error {
	var err error
	for _, r := range s.readers {
		if r != nil {
			err = errors.Join(err, r.close())
		}
	}
	return errors.Join(err, s.setFiles.close())
}

func (s *setReader) read(id uint64) response {
	for _, r := range s.readers {
		if r != nil {
			if _, ok := r.meta.find(id); ok {
				return r.read(id)
			}
		}
	}
	for _, r := range s.readers {
		if s.stray || r == nil || !r.canExclude(id) {
			return response{State: "unknown"}
		}
	}
	return response{Status: 404}
}

// Confirm in the pack that holds the ID. Without one, every pack must be
// able to rule the ID out before it is reported as uncommitted.
func confirmSet(root string, id uint64, restored bool, point func(string) error) (outcome, error) {
	unknown := outcome{State: "unknown"}
	if restored {
		return unknown, errRestored
	}
	files, err := openSet(root, syscall.LOCK_EX, true)
	if err != nil {
		return unknown, err
	}
	defer files.close()
	if files.stray {
		return unknown, errStray
	}
	for _, only := range []bool{true, false} {
		for _, ref := range files.reg.Packs {
			at := files.at(ref.ID)
			m, err := readIndex(filepath.Join(at.ssd, metaName))
			if err == nil {
				err = ref.matches(m)
			}
			if err != nil {
				if only {
					continue // Another pack may still hold the ID.
				}
				return unknown, err
			}
			if _, ok := m.find(id); only && !ok {
				continue
			}
			got, err := confirmAt(at, id, false, point)
			if err != nil || only {
				return got, err
			}
		}
	}
	return outcome{State: "uncommitted"}, nil
}
