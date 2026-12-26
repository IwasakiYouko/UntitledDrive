// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

const (
	completionName = "completion.json"
	prepared       = "prepared" // Fixed-name experiment only, not the UUID/synced protocol.
	synced         = "synced"
	renamed        = "renamed"
	completed      = "completed"
)

// A distinct SSD record simulates the transaction boundary. Binding covers
// the exact S5 record, including the upload, data identity and checkpoint.
// The random receipt is the entire simulated response, not a target UUID.
type completion struct {
	Version                 int
	Binding, Stage, Receipt string
	UUID                    string `json:",omitempty"`
	SHA256                  string `json:",omitempty"`
}

type completionEnvelope struct {
	completion
	Checksum string
}

func (c completion) encode() ([]byte, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return json.Marshal(completionEnvelope{c, digest(b)})
}

func readCompletion(path string, r trustedRecord) (completion, error) {
	raw, err := readPrivate(path)
	if err != nil {
		return completion{}, err
	}
	var env completionEnvelope
	if err = decodeRecord(raw, &env); err != nil {
		return completion{}, err
	}
	c := env.completion
	encoded, err := c.encode()
	if err != nil || string(encoded) != string(raw) || !owned(path, r.Upload) {
		return completion{}, errors.New("damaged or foreign completion record")
	}
	base, err := encodeMetadata(r)
	first := prepared
	valid := c.Version == 1 && c.UUID == "" && c.SHA256 == ""
	if r.Pool == blobPool {
		first = synced
		valid = c.Version == 2 && validUUID(c.UUID) && c.SHA256 == r.Want
	}
	if err != nil || r.Offset != r.Total || r.Merge != (mergeIntent{}) || !valid ||
		!((c.Stage == first || c.Stage == renamed) && c.Receipt == "" || c.Stage == completed && isHex(c.Receipt, 16)) {
		return completion{}, errors.New("invalid completion result")
	}
	if c.Binding != digest(base) {
		return completion{}, errors.New("completion binding mismatch")
	}
	if r.Pool == blobPool && !r.SyncIntent {
		return completion{}, errors.New("completion without sync intent")
	}
	return c, nil
}

// Requery the committed names under both locks. trusted syncs the directory
// before either read, including when a previous rename had an unknown outcome.
func (e *experiment) query() (trustedRecord, completion, error) {
	r, c, err := e.readPair()
	if err == nil && r.SyncIntent && c.Stage == "" {
		return r, c, errSyncUncertain
	}
	return r, c, err
}

// Raw comparison only. The original intent writer needs to compare the
// still-empty completion slot before publishing the first success record.
func (e *experiment) readPair() (trustedRecord, completion, error) {
	r, err := e.trusted()
	if err != nil {
		return r, completion{}, err
	}
	c, err := readCompletion(filepath.Join(e.ssd.Name(), completionName), r)
	if errors.Is(err, os.ErrNotExist) {
		return r, completion{}, nil
	}
	return r, c, err
}

func (e *experiment) transition(r trustedRecord, old completion, stage string) (completion, error) {
	switch {
	case old.Stage == "" && stage == prepared && e.volume == nil:
	case (old.Stage == prepared || old.Stage == synced) && stage == renamed:
	case old.Stage == renamed && stage == completed:
	default:
		return completion{}, errors.New("invalid completion transition")
	}
	next := old
	if old.Stage == "" {
		next.Version = 1
	}
	next.Stage = stage
	if stage == completed {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return completion{}, err
		}
		next.Receipt = hex.EncodeToString(id[:])
	}
	return e.storeCompletion(r, old, next)
}

func (e *experiment) storeCompletion(r trustedRecord, old, next completion) (completion, error) {
	stage := next.Stage
	if stage == synced {
		if !r.SyncIntent || old.Stage != "" {
			return completion{}, errors.New("invalid data sync transition")
		}
		if err := e.point("synced-write"); err != nil {
			return completion{}, err
		}
	}
	base, err := encodeMetadata(r)
	if err != nil {
		return completion{}, err
	}
	next.Binding = digest(base)
	raw, err := next.encode()
	if err != nil {
		return completion{}, err
	}
	tmp, err := os.CreateTemp(e.ssd.Name(), ".finish-*")
	if err != nil {
		return completion{}, err
	}
	if err = mark(tmp.Name(), r.Upload); err == nil {
		err = appendSynced(tmp, raw)
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return completion{}, err
	}
	if err = e.point(stage + "-temp"); err != nil {
		return completion{}, err
	}
	now, prior, err := e.readPair()
	if err != nil {
		return completion{}, err
	}
	if now != r || prior != old {
		return completion{}, errors.New("stale completion writer")
	}
	if old.Stage == "" {
		err = renameNoReplace(e.ssd, filepath.Base(tmp.Name()), completionName)
	} else {
		err = os.Rename(tmp.Name(), filepath.Join(e.ssd.Name(), completionName))
	}
	if err != nil {
		return completion{}, err
	}
	if err = e.point(stage + "-renamed"); err != nil {
		return completion{}, err
	}
	if err = e.point(stage + "-sync"); err != nil {
		return completion{}, err
	}
	if err = e.syncSSD(e.ssd); err != nil {
		return completion{}, err
	}
	if err = e.point(stage + "-committed"); err != nil {
		return completion{}, err
	}
	return next, nil
}

// A completed request is a lookup only. In particular it need not open
// either the target or the final checkpoint, which may have been collected.
func (e *experiment) complete() (receipt, mode string, err error) {
	r, c, err := e.query()
	if err != nil {
		return "", "", err
	}
	if c.Stage == completed {
		return c.Receipt, completed, nil
	}
	current, cp, err := e.load()
	if err != nil {
		return "", "", err
	}
	if r != current || r.Offset != r.Total {
		return "", "", errors.New("incomplete or changed upload")
	}
	if e.volume != nil {
		if c.Stage == "" {
			proof, err := e.syncBlob(r, cp)
			if err != nil {
				return "", "", err
			}
			r, c, err = e.query()
			if err != nil {
				return "", "", err
			}
			if c != proof {
				return "", "", errors.New("changed data sync proof")
			}
		}
	} else {
		h, err := cp.restore(r.Offset)
		if err != nil || hex.EncodeToString(h.Sum(nil)) != r.Want {
			return "", "", errors.New("invalid completion digest")
		}
	}

	_, statErr := os.Lstat(e.content(staging))
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return "", "", statErr
	}
	var f *os.File
	if errors.Is(statErr, os.ErrNotExist) {
		if c.Stage == "" {
			return "", "", errors.New("no durable evidence for existing target")
		}
		if e.volume != nil {
			if err = e.openShards(c, false, c.Stage == synced); err != nil {
				return "", "", err
			}
		}
		mode = "retry-rename-sync"
		if c.Stage == renamed {
			mode = "retry-transaction"
		}
		f, err = e.verifiedTarget(r)
		if err != nil {
			return "", mode, err
		}
		defer f.Close()
	} else {
		if c.Stage == renamed {
			return "", "", errors.New("staging conflict after rename")
		}
		mode = "publish-ready"
		if err = e.targetAbsent(); err != nil {
			return "", mode, err
		}
		data, info, openErr := e.openData(staging, r)
		if openErr != nil {
			return "", mode, openErr
		}
		f = data
		defer f.Close()
		if info.Size() != r.Total || seal(info) != r.Seal || info.Mode().Perm() != 0400 {
			return "", mode, errors.New("unconfirmed file before rename")
		}
		if e.volume != nil {
			if err = e.openShards(c, true, true); err != nil {
				return "", mode, err
			}
		}
		if c.Stage == "" {
			c, err = e.transition(r, c, prepared)
			if err != nil {
				return "", mode, err
			}
		}
		if err = e.checkSource(f, info, r); err != nil {
			return "", mode, err
		}
		if err = e.moveData(); err != nil {
			return "", mode, err
		}
		// Legacy barrier: physical rename only, before directory sync.
		if err = e.point("renamed"); err != nil {
			return "", mode, err
		}
	}
	before, err := f.Stat()
	if err != nil {
		return "", mode, err
	}
	if c.Stage == prepared || c.Stage == synced {
		if err = e.syncMove(); err != nil {
			return "", mode, err
		}
		if err = e.checkTarget(f, before, r); err != nil {
			return "", mode, err
		}
		c, err = e.transition(r, c, renamed)
		if err != nil {
			return "", mode, err
		}
	}
	if err = e.checkTarget(f, before, r); err != nil {
		return "", mode, err
	}
	c, err = e.transition(r, c, completed)
	if err != nil {
		return "", mode, err
	}
	return c.Receipt, mode, nil
}

func (e *experiment) checkTarget(f *os.File, before os.FileInfo, r trustedRecord) error {
	if e.volume != nil {
		if err := e.checkLayout(); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(e.content(staging)); !errors.Is(err, os.ErrNotExist) {
		return errors.New("staging name not confirmed absent")
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	entry, err := os.Lstat(e.content(final))
	if err != nil || !os.SameFile(info, entry) || seal(info) != seal(before) || !info.Mode().IsRegular() ||
		info.Mode().Perm() != 0400 || info.Sys().(*syscall.Stat_t).Nlink != 1 || info.Size() != r.Total ||
		identity(info) != r.Identity || !owned(e.content(final), r.Upload) {
		return errors.New("changed or foreign target")
	}
	return nil
}

func (e *experiment) verifiedTarget(r trustedRecord) (*os.File, error) {
	f, info, err := e.openData(final, r)
	if err != nil {
		return nil, err
	}
	want, err := hex.DecodeString(r.Want)
	if err == nil && info.Size() == r.Total {
		err = (&sample{file: f}).verifyBytes(r.Total, want)
	}
	if err == nil {
		err = e.checkTarget(f, info, r)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Only an independent scan can reclaim the last recovery evidence. A failed
// scan is retryable even if the last unlink succeeded but its sync failed.
func (e *experiment) scan() error {
	r, c, err := e.query()
	if err != nil {
		return err
	}
	if c.Stage == "" && r.Offset < r.Total {
		return e.collect() // Interrupted S7, never the active checkpoint.
	}
	if c.Stage != completed {
		return errors.New("completion not confirmed")
	}
	if e.volume != nil {
		if err = e.openShards(c, false, false); err != nil {
			return err
		}
	}
	f, err := e.verifiedTarget(r)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	path := e.content(r.filename())
	last, statErr := os.Lstat(path)
	if statErr == nil {
		now, _, err := e.load()
		if err != nil {
			return err
		}
		if now != r || r.Generation == 0 {
			return errors.New("changed last checkpoint")
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	if err = e.point("scan-sync"); err != nil {
		return err
	}
	if err = e.hdd.Sync(); err != nil {
		return err
	}
	now, proof, err := e.query()
	if err != nil {
		return err
	}
	if now != r || proof != c {
		return errors.New("completion changed before cleanup")
	}
	if err = e.checkTarget(f, info, r); err != nil {
		return err
	}
	if err = e.removeObsolete(r, proof); err != nil {
		return err
	}
	if statErr == nil {
		if err = e.point("remove-last"); err != nil {
			return err
		}
		entry, err := os.Lstat(path)
		if err != nil || !os.SameFile(last, entry) || seal(last) != seal(entry) ||
			entry.Sys().(*syscall.Stat_t).Nlink != 1 || !owned(path, r.Upload) {
			return errors.New("last checkpoint changed")
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	if err = e.point("scan-final-sync"); err != nil {
		return err
	}
	if err = e.hdd.Sync(); err != nil {
		return err
	}
	return e.point("scan-final-synced")
}
