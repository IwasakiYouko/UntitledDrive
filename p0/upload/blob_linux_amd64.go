// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

// Do not treat a pre-F-12 record lacking the intent as a fresh attempt.
const blobPool = "local-blob-v2"

var errSyncUncertain = errors.New("data sync intent without confirmed completion; preserve upload")

type blobVolume struct {
	uploads, blobs, first, leaf *os.File
	id, uuid                    string
	move                        func(*os.File, string, *os.File, string) error
}

func (v *blobVolume) close() error {
	if v == nil {
		return nil
	}
	return errors.Join(v.releaseShards(), closeDirs(v.blobs, v.uploads))
}

func closeDirs(dirs ...*os.File) error {
	var err error
	for _, d := range dirs {
		if d != nil {
			err = errors.Join(err, d.Close())
		}
	}
	return err
}

func (v *blobVolume) releaseShards() error {
	err := closeDirs(v.leaf, v.first)
	v.leaf, v.first = nil, nil
	return err
}

func pinned(d *os.File) string { return fmt.Sprintf("/proc/self/fd/%d", d.Fd()) }

// Linux amd64 openat2: each component must be a real directory below the
// pinned parent, on the same mount. No fallback to a path-following open.
func openChild(parent *os.File, name string) (*os.File, error) {
	const (
		openat2    = 437
		noXdev     = 0x01
		noSymlinks = 0x04
		beneath    = 0x08
	)
	path, err := syscall.BytePtrFromString(name)
	if err != nil {
		return nil, err
	}
	how := [3]uint64{syscall.O_DIRECTORY | syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_NOFOLLOW, 0, noXdev | noSymlinks | beneath}
	fd, _, errno := syscall.Syscall6(openat2, parent.Fd(), uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&how[0])), unsafe.Sizeof(how), 0, 0)
	if errno != 0 {
		return nil, fmt.Errorf("open directory %s: %w", name, errno)
	}
	d := os.NewFile(fd, name)
	info, err := d.Stat()
	if err != nil || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		d.Close()
		return nil, errors.New("private blob directory required")
	}
	return d, nil
}

func (e *experiment) openVolume() error {
	v := e.volume
	v.move = renameBetween
	var err error
	v.uploads, err = openChild(e.hdd, "uploads")
	if err != nil {
		return err
	}
	v.blobs, err = openChild(e.hdd, "blobs")
	return err
}

func validUUID(s string) bool {
	return len(s) == 36 && s[8] == '-' && s[13] == '-' && s[18] == '-' && s[23] == '-' &&
		s[14] == '4' && strings.ContainsRune("89ab", rune(s[19])) && isHex(strings.ReplaceAll(s, "-", ""), 16)
}

// Steps 1 and 2. A verified S5 checkpoint contains the exact-byte hash;
// do not feed a second copy of the confirmed prefix to the hasher.
func (e *experiment) syncBlob(r trustedRecord, cp checkpoint) (completion, error) {
	f, info, err := e.openData(staging, r)
	if err != nil {
		return completion{}, err
	}
	defer f.Close()
	if info.Size() != r.Total || seal(info) != r.Seal || info.Mode().Perm() != 0400 {
		return completion{}, errors.New("unconfirmed source before sync")
	}
	// Only the writer that durably installed the intent may attempt step 1.
	// On any interruption, even a successful sync is insufficient evidence.
	if r.SyncIntent {
		return completion{}, errSyncUncertain
	}
	old := r
	r.SyncIntent = true
	if err = e.commit(&old, r, info); err != nil {
		return completion{}, err
	}
	if err = e.checkSource(f, info, r); err != nil {
		return completion{}, err
	}
	if err = e.point("data-sync"); err == nil {
		err = syscall.Fdatasync(int(f.Fd()))
	}
	if err == nil {
		err = e.point("data-synced")
	}
	if err != nil {
		// No second metadata write is needed for safety, even if killed here.
		_ = e.point("data-sync-error")
		return completion{}, err
	}
	h, err := cp.restore(r.Total)
	if err != nil {
		return completion{}, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if sum != r.Want {
		return completion{}, errors.New("whole-file SHA-256 mismatch")
	}
	if err = e.point("hash-verified"); err != nil {
		return completion{}, err
	}
	if err = e.checkSource(f, info, r); err != nil {
		return completion{}, err
	}
	var b [16]byte
	if _, err = rand.Read(b[:]); err != nil {
		return completion{}, err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	uuid := fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	return e.storeCompletion(r, completion{}, completion{Version: 2, Stage: synced, UUID: uuid, SHA256: sum})
}

func (e *experiment) syncDirectory(d *os.File, step string) error {
	if err := e.point(step + "-sync"); err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		return err
	}
	return e.point(step + "-synced")
}

// The first two pairs of UUID hex digits are an experiment choice. Never
// create uploads/ or blobs/. Re-sync parents even when mkdirat finds EEXIST.
func (e *experiment) openShards(c completion, create, resync bool) error {
	v := e.volume
	if !validUUID(c.UUID) || (v.uuid != "" && v.uuid != c.UUID) {
		return errors.New("invalid or changed target")
	}
	if err := v.releaseShards(); err != nil {
		return err
	}
	v.uuid = c.UUID
	parent := v.blobs
	for i, slot := range []**os.File{&v.first, &v.leaf} {
		name := v.uuid[2*i : 2*i+2]
		step := fmt.Sprintf("level-%d", i+1)
		if create {
			err := syscall.Mkdirat(int(parent.Fd()), name, 0700)
			if err != nil && !errors.Is(err, syscall.EEXIST) {
				return err
			}
			if err == nil {
				if err = e.point(step + "-created"); err != nil {
					return err
				}
			}
		}
		child, err := openChild(parent, name)
		if err != nil {
			return err
		}
		*slot = child
		if resync {
			if err = e.syncDirectory(parent, step+"-parent"); err != nil {
				return err
			}
		}
		parent = child
	}
	return e.checkLayout()
}

func (e *experiment) checkLayout() error {
	v := e.volume
	for _, pair := range [][2]*os.File{{e.hdd, v.uploads}, {e.hdd, v.blobs}, {v.blobs, v.first}, {v.first, v.leaf}} {
		parent, d := pair[0], pair[1]
		now, err := openChild(parent, d.Name())
		if err != nil {
			return err
		}
		a, errA := now.Stat()
		now.Close()
		b, errB := d.Stat()
		if errA != nil || errB != nil || !os.SameFile(a, b) {
			return errors.New("blob directory replaced")
		}
	}
	return nil
}

func (e *experiment) moveData() error {
	v := e.volume
	if v == nil {
		return renameNew(e.hdd)
	}
	if err := e.point("before-rename"); err != nil {
		return err
	}
	if err := e.checkLayout(); err != nil {
		return err
	}
	return v.move(v.uploads, v.id, v.leaf, v.uuid)
}

func (e *experiment) syncMove() error {
	v := e.volume
	if v == nil {
		return e.syncDirectory(e.hdd, "publish")
	}
	if err := e.syncDirectory(v.leaf, "target"); err != nil {
		return err
	}
	return e.syncDirectory(v.uploads, "source")
}
