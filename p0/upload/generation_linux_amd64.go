// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func (e *experiment) openData(name string, r trustedRecord) (*os.File, os.FileInfo, error) {
	path := e.content(name)
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 ||
		identity(info) != r.Identity || !owned(path, r.Upload) {
		f.Close()
		return nil, nil, errors.New("different upload identity or links")
	}
	return f, info, nil
}

// S1-S4 leave the confirmed inode untouched. The provisional suffix is an
// independent, disposable file. Never use its contents as confirmed progress.
func (e *experiment) prepare(next trustedRecord, c checkpoint, data []byte) (trustedRecord, error) {
	// A new attempt has a distinct name even after a crash at S3/S4.
	record := diskRecord{progress: next.progress, GoVersion: runtime.Version(), Attempt: rand.Text(), State: c.state, Check: c.check}
	raw, err := json.Marshal(record)
	if err != nil {
		return next, err
	}
	if len(raw) > maxRecord {
		return next, errors.New("checkpoint too large")
	}
	next.Digest = digest(raw)
	// Only the pending file named by this attempt is proven merged at S5.
	f, err := os.OpenFile(e.content("pending-"+next.Digest), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return next, err
	}
	defer f.Close()
	if err = e.point("pending-created"); err != nil {
		return next, err
	}
	if err = mark(f.Name(), next.Upload); err != nil {
		return next, err
	}
	if _, err = f.Write(data); err != nil {
		return next, err
	}
	if err = e.point("S1"); err != nil {
		return next, err
	}
	if err = syscall.Fdatasync(int(f.Fd())); err != nil {
		return next, err
	}
	if err = e.point("S2"); err != nil {
		return next, err
	}

	if err = e.writeGeneration(next, raw); err != nil {
		return next, err
	}
	if err = e.point("S3"); err != nil {
		return next, err
	}
	if err = e.point("dir-sync"); err != nil {
		return next, err
	}
	if err = e.hdd.Sync(); err != nil {
		return next, err
	}
	return next, e.point("S4")
}

func (e *experiment) writeGeneration(next trustedRecord, raw []byte) error {
	path := e.content(next.filename())
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = mark(path, next.Upload)
	if err == nil {
		_, err = out.Write(raw[:len(raw)/2])
	}
	if err == nil {
		err = e.point("checkpoint-half")
	}
	if err == nil {
		_, err = out.Write(raw[len(raw)/2:])
	}
	if err == nil {
		err = e.point("file-sync")
	}
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	return nil
}

func (e *experiment) targetAbsent() error {
	if e.volume != nil && e.volume.leaf == nil {
		// During upload there is no target UUID yet. The blob move always
		// checks the selected destination again once its directory is pinned.
		return nil
	}
	if _, err := os.Lstat(e.content(final)); err == nil {
		return os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Pin the snapshot checked on entry (including after a conservative read).
// Recheck both before committing the intent and before changing permissions.
func (e *experiment) checkSource(f *os.File, before os.FileInfo, r trustedRecord) error {
	if err := e.targetAbsent(); err != nil {
		return err
	}
	entry, err := os.Lstat(e.content(staging))
	if err != nil || !os.SameFile(entry, before) || !owned(e.content(staging), r.Upload) {
		return errors.New("staging entry changed")
	}
	info, err := f.Stat()
	if err != nil || seal(info) != seal(before) || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return errors.New("data changed during checkpoint")
	}
	return nil
}

func (e *experiment) merge(f *os.File, before os.FileInfo, old trustedRecord, data []byte) (err error) {
	currentRecord, err := e.trusted()
	if err != nil {
		return err
	}
	if currentRecord != old || old.Merge.Target != old.Offset+int64(len(data)) {
		return errors.New("stale merge intent")
	}
	if err = e.checkSource(f, before, old); err != nil {
		return err
	}
	if err = f.Chmod(0600); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Chmod(0400)) }()
	w, err := os.OpenFile(e.content(staging), os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, w.Close()) }()
	current, err := w.Stat()
	if err != nil || !os.SameFile(before, current) {
		return errors.New("staging entry changed")
	}
	if before.Size() > old.Offset {
		if err = w.Truncate(old.Offset); err != nil {
			return err
		}
	}
	s := sample{file: w, total: old.Total, diskOps: localDisk()}
	if err = s.reserve(old.Offset); err != nil {
		return err
	}
	if _, err = w.Write(data[:len(data)/2]); err != nil {
		return err
	}
	if err = e.point("merge-half"); err != nil {
		return err
	}
	if _, err = w.Write(data[len(data)/2:]); err != nil {
		return err
	}
	if err = e.point("merging"); err != nil {
		return err
	}
	return syscall.Fdatasync(int(w.Fd()))
}

// A changed fingerprint requires either a live supervised merge handoff or
// independent verification of the confirmed bytes before any truncation.
func (e *experiment) advance(data []byte) (mode string, err error) {
	r, c, err := e.load()
	if err != nil {
		return "", err
	}
	if r.SyncIntent {
		return "", errSyncUncertain
	}
	if err := e.targetAbsent(); err != nil {
		return "", err
	}
	f, info, err := e.openData(staging, r)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if info.Size() < r.Offset || info.Size() > r.Total || int64(len(data)) > r.Total-r.Offset {
		return "", errors.New("staging length or suffix out of bounds")
	}
	h, err := c.restore(r.Offset)
	if err != nil {
		return "", err
	}
	mode = "write-only"
	if r.Merge != (mergeIntent{}) && e.continuous(r, f, info) {
		mode = "guarded-merge"
	} else if r.Merge != (mergeIntent{}) || info.Mode().Perm() != 0400 || seal(info) != r.Seal || info.Size() != r.Offset {
		mode = "verify-prefix"
		s := sample{file: f}
		if err := s.verifyBytes(r.Offset, h.Sum(nil)); err != nil {
			return mode, err
		}
	}
	if len(data) == 0 {
		if info.Size() != r.Offset || mode != "write-only" {
			return mode, errors.New("unsealed upload")
		}
		return mode, nil
	}
	next := r
	next.Merge = mergeIntent{}
	next.Generation++
	next.Offset += int64(len(data))
	h.Write(data)
	if next.Offset == r.Total && hex.EncodeToString(h.Sum(nil)) != r.Want {
		return mode, errors.New("whole-file SHA-256 mismatch")
	}
	c, err = save(h, next.Offset)
	if err != nil {
		return mode, err
	}
	next, err = e.prepare(next, c, data)
	if err != nil {
		return mode, err
	}
	if err = e.point("S5-before"); err != nil {
		return mode, err
	}
	if err = e.checkSource(f, info, r); err != nil {
		return mode, err
	}
	marked, err := e.beginMerge(r, next.Offset, info)
	if err != nil {
		return mode, err
	}
	if err = e.merge(f, info, marked, data); err != nil {
		return mode, err
	}
	if err = f.Sync(); err != nil {
		return mode, err
	}
	after, err := f.Stat()
	if err != nil || after.Mode().Perm() != 0400 || after.Size() != next.Offset {
		return mode, errors.New("merged file not protected at new offset")
	}
	next.Seal = seal(after)
	if err = e.commit(&marked, next, after); err != nil {
		return mode, err
	}
	if err = e.point("S5"); err != nil {
		return mode, err
	}
	if e.ack != nil {
		if err = e.ack(next.Offset); err != nil {
			return mode, err
		}
	}
	if err = e.point("S6"); err != nil {
		return mode, err
	}
	// A failed cleanup cannot revoke a successful acknowledgement.
	_ = e.collect()
	return mode, e.point("S7")
}

// Reread the durable pointer under the directory locks. No deletion if the
// current checkpoint is unavailable or if the candidate is not ours.
func (e *experiment) collect() error {
	current, _, err := e.load()
	if err != nil {
		return err
	}
	if current.SyncIntent {
		return errSyncUncertain
	}
	// During an ambiguous merge the pointer may still describe the older
	// prefix. Defer all cleanup until a later verified handoff.
	if err := e.targetAbsent(); err != nil {
		return err
	}
	info, err := os.Lstat(e.content(staging))
	if err != nil || current.Merge != (mergeIntent{}) || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 ||
		info.Size() != current.Offset || seal(info) != current.Seal || !owned(e.content(staging), current.Upload) {
		return errors.New("cannot establish safe cleanup boundary")
	}
	return e.removeObsolete(current, completion{})
}

func (e *experiment) removeObsolete(current trustedRecord, proof completion) error {
	names, err := os.ReadDir(e.hdd.Name())
	if err != nil {
		return err
	}
	for _, entry := range names {
		name := entry.Name()
		if name == current.filename() || (!strings.HasPrefix(name, "checkpoint.") && !strings.HasPrefix(name, "pending-")) {
			continue
		}
		info, err := entry.Info()
		path := e.content(name)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 ||
			info.Sys().(*syscall.Stat_t).Nlink != 1 || !owned(path, current.Upload) || identity(info) == current.Identity {
			continue
		}
		if strings.HasPrefix(name, "pending-") {
			attempt := strings.TrimPrefix(name, "pending-")
			if !isHex(attempt, 32) || (proof.Stage != completed && attempt != current.Digest) {
				continue
			}
		}
		if strings.HasPrefix(name, "checkpoint.") {
			raw, err := readPrivate(path)
			var disk diskRecord
			if err != nil || decodeRecord(raw, &disk) != nil || disk.Upload != current.Upload ||
				disk.Pool != current.Pool || disk.Total != current.Total || disk.Format != current.Format ||
				disk.Generation < 1 || disk.Generation > disk.Offset || disk.Offset > current.Total ||
				(proof.Stage != completed && (disk.Generation >= current.Generation || disk.Offset >= current.Offset)) ||
				name != (trustedRecord{progress: disk.progress, Digest: digest(raw)}).filename() {
				continue
			}
		}
		if err = e.point("remove"); err != nil {
			return err
		}
		entryNow, err := os.Lstat(path)
		if err != nil || !os.SameFile(info, entryNow) || seal(entryNow) != seal(info) ||
			entryNow.Sys().(*syscall.Stat_t).Nlink != 1 || !owned(path, current.Upload) {
			return errors.New("cleanup candidate changed")
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	if err = e.hdd.Sync(); err != nil || proof.Stage != completed {
		return err
	}
	// A crash just before the SSD rename may leave a temporary pointer.
	// It is never a candidate for recovery or a reason to delete trusted.json.
	temps, err := os.ReadDir(e.ssd.Name())
	if err != nil {
		return err
	}
	for _, entry := range temps {
		path := filepath.Join(e.ssd.Name(), entry.Name())
		switch {
		case strings.HasPrefix(entry.Name(), ".commit-"):
			r, err := readMetadata(path)
			if err != nil || r.Upload != current.Upload || r.Identity != current.Identity || !owned(path, current.Upload) {
				continue
			}
		case strings.HasPrefix(entry.Name(), ".finish-"):
			if _, err := readCompletion(path, current); err != nil {
				continue
			}
		default:
			continue
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	return e.ssd.Sync()
}
