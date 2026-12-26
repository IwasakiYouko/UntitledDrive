// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

const (
	createdName = "created.json"
	boundName   = "bound.json"
	birthAttr   = "user.p0-birth"
)

var (
	errRestored = errors.New("known restore: preserve upload for review")
	errCreation = errors.New("unconfirmed creation or mismatched declaration")
	errStage    = errors.New("unconfirmed staging identity or reservation")
)

// Retry is an explicit re-entry, never authority to start a new upload.
// These synthetic fields model the caller, destination and optional version.
type createRequestInfo struct {
	Attempt, Account, Directory, Filename, IfMatch string
	Retry                                          bool
}

func freshCreation() createRequestInfo {
	return createRequestInfo{Attempt: rand.Text(), Account: "sample", Directory: "folder", Filename: "file.bin"}
}

// Two immutable, independently synced SSD records. Neither is a checkpoint.
// The second binds the protected anonymous inode BEFORE its first link.
type creationRecord struct {
	progress
	Stage, Attempt, Declaration, Slot, Destination, Want string
	Identity, Birth                                      string
	Blocks                                               int64
}

func (c creationRecord) encode() []byte {
	raw, _ := json.Marshal(c) // Only strings and integers.
	b, _ := json.Marshal(struct {
		creationRecord
		Checksum string
	}{c, digest(raw)})
	return b
}

func readCreation(path string) (creationRecord, error) {
	raw, err := readPrivate(path)
	if err != nil {
		return creationRecord{}, err
	}
	var c creationRecord
	if json.Unmarshal(raw, &c) != nil || string(c.encode()) != string(raw) ||
		!isHex(c.Upload, 16) || !owned(path, c.Upload) {
		return creationRecord{}, errCreation
	}
	return c, nil
}

func (b creationRecord) matches(c creationRecord) bool {
	c.Stage, c.Identity, c.Birth, c.Blocks = "bound", b.Identity, b.Birth, b.Blocks
	return b == c && isHex(b.Identity, 32) && isHex(b.Birth, 32) && b.Blocks >= 0
}

// Never let another slot's complete set of progress and receipt files
// stand in for our creation. Completed replay does not open the HDD.
func (e *experiment) checkCreation(r trustedRecord) error {
	slot, err := e.ssd.Stat()
	if err != nil {
		return err
	}
	c, err := readCreation(filepath.Join(e.ssd.Name(), createdName))
	if err != nil {
		return err
	}
	b, err := readCreation(filepath.Join(e.ssd.Name(), boundName))
	if err != nil {
		return err
	}
	if c.progress != (progress{Format: 1, Pool: r.Pool, Upload: r.Upload, Total: r.Total}) ||
		c.Stage != "created" || c.Slot != identity(slot) || c.Want != r.Want ||
		!isHex(c.Attempt, 32) || !isHex(c.Declaration, 32) || !isHex(c.Destination, 32) ||
		c.Identity != "" || c.Birth != "" || c.Blocks != 0 || !b.matches(c) || b.Identity != r.Identity {
		return errCreation
	}
	return nil
}

// Linux amd64 O_TMPFILE (without O_EXCL to permit one link). No named
// fallback. Use the proc fd link so no CAP_DAC_READ_SEARCH is needed.
func anonymous(dir *os.File) (*os.File, error) {
	const tmpfile = 0x410000
	fd, err := syscall.Openat(int(dir.Fd()), ".", tmpfile|syscall.O_RDWR|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, fmt.Errorf("anonymous creation: %w", err)
	}
	return os.NewFile(uintptr(fd), "anonymous"), nil
}

func linkNew(f, dir *os.File, name string) error {
	const follow = 0x400 // AT_SYMLINK_FOLLOW on the source only.
	from, err := syscall.BytePtrFromString(pinned(f))
	if err != nil {
		return err
	}
	to, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	_, _, errno := syscall.Syscall6(syscall.SYS_LINKAT, dir.Fd(), uintptr(unsafe.Pointer(from)),
		dir.Fd(), uintptr(unsafe.Pointer(to)), follow, 0)
	if errno != 0 {
		return fmt.Errorf("link anonymous %s: %w", name, errno)
	}
	return nil
}

// No .commit-* name exists at any point in initial creation. An uncertain
// directory sync must be retried under lock before relying on the name.
func (e *experiment) install(name, step, id string, raw []byte, stamp os.FileInfo) error {
	f, err := anonymous(e.ssd)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = mark(pinned(f), id); err != nil {
		return err
	}
	if stamp != nil {
		if err = fence(f, stamp.Sys().(*syscall.Stat_t).Ctim); err != nil {
			return err
		}
	}
	if err = appendSynced(f, raw); err != nil {
		return err
	}
	if err = e.point(step + "-temp"); err != nil {
		return err
	}
	if err = linkNew(f, e.ssd, name); err != nil {
		return err
	}
	if err = e.point(step + "-linked"); err != nil {
		return err
	}
	if err = e.syncSSD(e.ssd); err != nil {
		return err
	}
	return e.point(step + "-durable")
}

func (e *experiment) create(total int64, want [sha256.Size]byte) error {
	if e.restored {
		return errRestored
	}
	// The two directory locks cover the entire check, creation and retry.
	entries, err := os.ReadDir(e.ssd.Name())
	if err != nil {
		return err
	}
	unknown := false
	for _, entry := range entries {
		switch entry.Name() {
		case trustedName, completionName:
			return errUploadExists
		case createdName, boundName:
		default:
			unknown = true
		}
	}
	if unknown {
		return errCreation
	}
	req := e.creation
	if req == (createRequestInfo{}) {
		req = freshCreation()
	}
	if total < 0 || total > maxSample || len(req.Attempt) < 26 || req.Account == "" || req.Directory == "" || req.Filename == "" {
		return errCreation
	}
	dir, name, pool := e.hdd, staging, "local"
	if e.volume != nil {
		dir, pool = e.volume.uploads, blobPool
	}
	slot, err := e.ssd.Stat()
	if err != nil {
		return err
	}
	dest, err := dir.Stat()
	if err != nil {
		return err
	}
	fields := [4]string{req.Account, req.Directory, req.Filename, req.IfMatch}
	for _, s := range fields {
		if !utf8.ValidString(s) {
			return errCreation
		}
	}
	decl, _ := json.Marshal(fields)
	c := creationRecord{progress: progress{Format: 1, Pool: pool, Total: total}, Stage: "created",
		Attempt: digest([]byte(req.Attempt)), Declaration: digest(decl), Want: hex.EncodeToString(want[:]),
		Slot: identity(slot), Destination: identity(dest)}
	createdPath := filepath.Join(e.ssd.Name(), createdName)
	if req.Retry {
		if err = e.syncSSD(e.ssd); err != nil {
			return err
		}
		old, err := readCreation(createdPath)
		if err != nil {
			return err
		}
		c.Upload = old.Upload
		if old != c {
			return errCreation
		}
	} else {
		if len(entries) != 0 {
			return errUploadExists
		}
		var id [16]byte
		if _, err = rand.Read(id[:]); err != nil {
			return err
		}
		c.Upload = hex.EncodeToString(id[:])
		if err = e.install(createdName, "created", c.Upload, c.encode(), nil); err != nil {
			return err
		}
	}
	if e.volume != nil {
		name = c.Upload
		e.volume.id = name
	}
	path := e.content(staging)
	boundPath := filepath.Join(e.ssd.Name(), boundName)
	bound, err := readCreation(boundPath)
	if errors.Is(err, os.ErrNotExist) {
		// A dangling symlink must not count as an empty binding slot.
		if _, err = os.Lstat(boundPath); !os.IsNotExist(err) {
			return errCreation
		}
		if _, err = os.Lstat(path); !os.IsNotExist(err) {
			return errStage
		}
		bound, err = e.reserveAnonymous(dir, name, c)
	}
	if err != nil {
		return err
	}
	if !bound.matches(c) {
		return errCreation
	}

	// A missing name after a durable binding is ambiguous. Never rebind,
	// recreate, unlink, change permissions or reserve over an existing file.
	r := trustedRecord{progress: c.progress, Want: c.Want, Identity: bound.Identity}
	r.Format = recordVersion
	f, info, err := e.openData(staging, r)
	if err != nil {
		return fmt.Errorf("%w: %w", errStage, err)
	}
	defer f.Close()
	var tag [32]byte
	n, err := syscall.Getxattr(pinned(f), birthAttr, tag[:])
	if err != nil || n != len(tag) || digest(tag[:]) != bound.Birth || info.Mode().Perm() != 0400 ||
		info.Size() != 0 || info.Sys().(*syscall.Stat_t).Blocks != bound.Blocks {
		return errStage
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = e.syncDirectory(dir, "staging"); err != nil {
		return err
	}
	if err = e.checkCreation(r); err != nil {
		return err
	}
	if err = e.checkSource(f, info, r); err != nil {
		return err
	}
	r.Seal = seal(info)
	raw, err := encodeMetadata(r)
	if err != nil {
		return err
	}
	return e.install(trustedName, "ready", r.Upload, raw, info)
}

func (e *experiment) reserveAnonymous(dir *os.File, name string, c creationRecord) (creationRecord, error) {
	f, err := anonymous(dir)
	if err != nil {
		return c, err
	}
	defer f.Close()
	if err = e.point("staging-anonymous"); err != nil {
		return c, err
	}
	s := sample{file: f, total: c.Total, diskOps: localDisk()}
	if err = s.reserve(0); err != nil {
		return c, err
	}
	if err = e.point("staging-reserved"); err != nil {
		return c, err
	}
	if err = mark(pinned(f), c.Upload); err != nil {
		return c, err
	}
	if err = e.point("staging-marked"); err != nil {
		return c, err
	}
	var tag [32]byte
	if _, err = rand.Read(tag[:]); err != nil {
		return c, err
	}
	if err = syscall.Setxattr(pinned(f), birthAttr, tag[:], 1); err != nil {
		return c, err
	}
	if err = f.Chmod(0400); err != nil {
		return c, err
	}
	if err = f.Sync(); err != nil {
		return c, err
	}
	info, err := f.Stat()
	if err != nil {
		return c, err
	}
	c.Stage, c.Identity, c.Birth, c.Blocks = "bound", identity(info), digest(tag[:]), info.Sys().(*syscall.Stat_t).Blocks
	if err = e.install(boundName, "bound", c.Upload, c.encode(), nil); err != nil {
		return c, err
	}
	if err = linkNew(f, dir, name); err != nil {
		return c, err
	}
	return c, e.point("staging-linked")
}
