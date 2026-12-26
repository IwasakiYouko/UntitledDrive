// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

const (
	trustedName   = "trusted.json"
	recordVersion = 3
	maxRecord     = 4096
	ownerAttr     = "user.p0-upload"
)

// Each upload owns a metadata directory. Cooperating writers also lock the
// content directory (possibly shared) through publication and cleanup.
type experiment struct {
	ssd, hdd *os.File
	creation createRequestInfo
	restored bool
	volume   *blobVolume
	guard    *handoff
	syncSSD  func(*os.File) error
	hook     func(string) error
	ack      func(int64) error
}

func (e *experiment) point(name string) error {
	if e.hook != nil {
		return e.hook(name)
	}
	return nil
}

func openExperiment(root string, create bool) (*experiment, error) {
	return openGuarded(root, create, nil)
}

func openGuarded(root string, create bool, guard *handoff) (*experiment, error) {
	return openPair(root, "ssd", create, guard)
}

func openPair(root, metadata string, create bool, guard *handoff) (*experiment, error) {
	var dirs [2]*os.File
	for i, name := range []string{metadata, "hdd"} {
		path := filepath.Join(root, name)
		if create {
			if err := os.Mkdir(path, 0700); err != nil {
				return nil, err
			}
		}
		d, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
		if err != nil {
			return nil, err
		}
		dirs[i] = d
		if i == 0 {
			defer func() {
				if dirs[1] == nil {
					d.Close()
				}
			}()
		}
	}
	e := &experiment{ssd: dirs[0], hdd: dirs[1], guard: guard, syncSSD: (*os.File).Sync}
	for _, d := range dirs {
		info, err := d.Stat()
		if err != nil || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			e.close()
			return nil, errors.New("private upload directories required")
		}
		if d == e.ssd && guard != nil {
			if err := guard.checkLock(d); err != nil {
				e.close()
				return nil, err
			}
			continue
		}
		if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			e.close()
			return nil, err
		}
	}
	return e, nil
}

func (e *experiment) close() error {
	return errors.Join(e.volume.close(), e.hdd.Close(), e.ssd.Close())
}
func (e *experiment) content(name string) string {
	if v := e.volume; v != nil {
		switch name {
		case staging:
			return filepath.Join(pinned(v.uploads), v.id)
		case final:
			return filepath.Join(pinned(v.leaf), v.uuid)
		}
	}
	return filepath.Join(e.hdd.Name(), name)
}
func (e *experiment) trustedPath() string { return filepath.Join(e.ssd.Name(), trustedName) }

type progress struct {
	Format                    int
	Pool, Upload              string
	Total, Generation, Offset int64
}

// Fixed metadata only. Digests are lowercase hex. No state or free-form data.
type trustedRecord struct {
	progress
	Digest     string // SHA-256 of the entire HDD checkpoint, empty at generation zero.
	Identity   string
	Seal       string      // Fingerprint of the protected data file's metadata.
	Want       string      // Expected whole-file digest for the synthetic upload.
	Merge      mergeIntent `json:",omitzero"`
	SyncIntent bool        `json:",omitempty"` // Permanent once set. Only a bound completion proves success.
}

type mergeIntent struct {
	Target int64
	Writer string
}

type envelope struct {
	trustedRecord
	Checksum string
}

func encodeMetadata(r trustedRecord) ([]byte, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope{r, digest(b)})
}

type diskRecord struct {
	progress
	GoVersion string
	Attempt   string
	State     []byte
	Check     [sha256.Size]byte
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func isHex(s string, n int) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == n && hex.EncodeToString(b) == s
}

func (r trustedRecord) filename() string {
	return fmt.Sprintf("checkpoint.%d.%s.json", r.Generation, r.Digest)
}

func readPrivate(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > maxRecord ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, errors.New("invalid private record")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxRecord+1))
	if err != nil || len(raw) > maxRecord {
		return nil, errors.New("unreadable record")
	}
	return raw, nil
}

// Require the exact representation written here, rejecting duplicate, extra
// and missing fields. A checksum is not an authentication mechanism.
func decodeRecord(raw []byte, dst any) error {
	if err := json.Unmarshal(raw, dst); err != nil {
		return errors.New("malformed record")
	}
	b, err := json.Marshal(dst)
	if err != nil || !bytes.Equal(b, raw) {
		return errors.New("noncanonical record")
	}
	return nil
}

func (e *experiment) trusted() (trustedRecord, error) {
	if e.restored {
		return trustedRecord{}, errRestored
	}
	// A prior writer may have died after rename but before directory sync.
	// Even a fully advanced pointer must not authorize publication yet.
	if err := e.syncSSD(e.ssd); err != nil {
		return trustedRecord{}, fmt.Errorf("sync before trusted read: %w", err)
	}
	r, err := readMetadata(e.trustedPath())
	if err == nil && !owned(e.trustedPath(), r.Upload) {
		return trustedRecord{}, errors.New("unowned trusted record")
	}
	if err == nil && (r.Pool == blobPool) != (e.volume != nil) {
		return trustedRecord{}, errors.New("upload layout mismatch")
	}
	if err == nil {
		err = e.checkCreation(r)
	}
	if err == nil && e.volume != nil {
		if e.volume.id != "" && e.volume.id != r.Upload {
			return trustedRecord{}, errors.New("changed upload ID")
		}
		e.volume.id = r.Upload
	}
	return r, err
}

func readMetadata(path string) (trustedRecord, error) {
	raw, err := readPrivate(path)
	if err != nil {
		return trustedRecord{}, err
	}
	var env envelope
	if err := decodeRecord(raw, &env); err != nil {
		return trustedRecord{}, err
	}
	r := env.trustedRecord
	encoded, err := encodeMetadata(r)
	if err != nil || !bytes.Equal(encoded, raw) {
		return trustedRecord{}, errors.New("damaged trusted metadata")
	}
	if r.Pool != "local" && r.Pool != blobPool {
		return trustedRecord{}, errors.New("unsupported trusted pool")
	}
	if r.Format != recordVersion || !isHex(r.Upload, 16) ||
		r.Total < 0 || r.Total > maxSample || r.Offset < 0 || r.Offset > r.Total ||
		r.Generation < 0 || r.Generation > r.Offset || !isHex(r.Identity, 32) || !isHex(r.Seal, 32) || !isHex(r.Want, 32) ||
		(r.Generation == 0 && (r.Offset != 0 || r.Digest != "")) ||
		(r.Generation > 0 && !isHex(r.Digest, 32)) ||
		(r.SyncIntent && (r.Pool != blobPool || r.Offset != r.Total || r.Merge != (mergeIntent{}))) ||
		(r.Merge != (mergeIntent{}) && (r.Merge.Target <= r.Offset || r.Merge.Target > r.Total || !isHex(r.Merge.Writer, 32))) {
		return trustedRecord{}, errors.New("invalid trusted metadata")
	}
	return r, nil
}

func (e *experiment) load() (trustedRecord, checkpoint, error) {
	r, err := e.trusted()
	if err != nil {
		return r, checkpoint{}, err
	}
	if r.Generation == 0 {
		c, err := save(sha256.New(), 0)
		return r, c, err
	}
	path := e.content(r.filename())
	raw, err := readPrivate(path)
	if err != nil {
		return r, checkpoint{}, err
	}
	if digest(raw) != r.Digest || !owned(path, r.Upload) {
		return r, checkpoint{}, errors.New("checkpoint digest or owner mismatch")
	}
	var record diskRecord
	if err := decodeRecord(raw, &record); err != nil {
		return r, checkpoint{}, err
	}
	if record.progress != r.progress || record.GoVersion != runtime.Version() {
		return r, checkpoint{}, errors.New("checkpoint version or progress mismatch")
	}
	c := checkpoint{offset: r.Offset, state: record.State, check: record.Check}
	_, err = c.restore(r.Offset)
	return r, c, err
}

// The marker is created on the experiment's own new files. It is not a
// credential. Other writers with access to the private directory are excluded.
func mark(path, upload string) error {
	return syscall.Setxattr(path, ownerAttr, []byte(upload), 1) // XATTR_CREATE
}

func owned(path, upload string) bool {
	var buf [32]byte
	n, err := syscall.Getxattr(path, ownerAttr, buf[:])
	return err == nil && n == len(buf) && string(buf[:]) == upload
}

func identity(info os.FileInfo) string {
	st := info.Sys().(*syscall.Stat_t)
	return digest([]byte(fmt.Sprintf("%d:%d:%d", st.Dev, st.Ino, st.Uid)))
}

func seal(info os.FileInfo) string {
	st := info.Sys().(*syscall.Stat_t)
	return digest([]byte(fmt.Sprintf("%d:%d:%d:%d:%d:%d:%d:%d:%d", st.Dev, st.Ino, st.Uid,
		st.Mode, st.Size, st.Ctim.Sec, st.Ctim.Nsec, st.Mtim.Sec, st.Mtim.Nsec)))
}

// Ensure that the local filesystem clock has advanced past the recorded
// ctime before handing off the protected file. This only models one local
// filesystem with a non-regressing clock, not a general integrity guarantee.
func fence(f *os.File, stamp syscall.Timespec) error {
	for range 50 {
		if err := f.Chmod(0600); err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil {
			return err
		}
		now := info.Sys().(*syscall.Stat_t).Ctim
		if now.Sec > stamp.Sec || now.Sec == stamp.Sec && now.Nsec > stamp.Nsec {
			return nil
		}
		time.Sleep(time.Millisecond)
	}
	return errors.New("cannot establish metadata time boundary")
}

// Persist a synthetic single-writer commit. On any uncertain outcome, the
// caller must reopen the committed name; never select the newest HDD file.
func (e *experiment) commit(old *trustedRecord, next trustedRecord, info os.FileInfo) error {
	kind := "metadata"
	if next.Merge != (mergeIntent{}) {
		kind = "intent"
	}
	if old == nil {
		return errors.New("missing previous trusted record")
	}
	if old.SyncIntent {
		return errSyncUncertain
	}
	if next.SyncIntent {
		kind = "sync-intent"
		if err := e.point(kind + "-write"); err != nil {
			return err
		}
	}
	raw, err := encodeMetadata(next)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(e.ssd.Name(), ".commit-*")
	if err != nil {
		return err
	}
	// On failure leave the candidate for ownership-checked collection.
	// A temporary name alone never authorizes an unlink.
	err = mark(tmp.Name(), next.Upload)
	if err == nil {
		err = fence(tmp, info.Sys().(*syscall.Stat_t).Ctim)
	}
	if err == nil {
		err = appendSynced(tmp, raw)
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err = e.point(kind + "-temp"); err != nil {
		return err
	}
	current, readErr := e.trusted()
	if readErr != nil {
		return readErr
	}
	if current != *old {
		return errors.New("stale writer")
	}
	err = os.Rename(tmp.Name(), e.trustedPath())
	if err != nil {
		return err
	}
	if err = e.point(kind + "-renamed"); err != nil {
		return err
	}
	if next.SyncIntent {
		if err = e.point(kind + "-sync"); err != nil {
			return err
		}
	}
	if err = e.syncSSD(e.ssd); err != nil {
		return err
	}
	return e.point(kind + "-committed")
}

var errUploadExists = errors.New("upload metadata slot already occupied")
