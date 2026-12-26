// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
)

// Only the test supervisor can supply a live handoff. It retains the locked
// SSD directory description across workers, waits for the old writer to exit
// and passes no writable data descriptor. Every worker still locks HDD and
// data independently. This is cooperative exclusion, not host reboot recovery.
type handoff struct {
	lock             *os.File
	writer, previous string // Fresh per-worker synthetic epochs, not credentials.
	watch, original  int    // Candidate and supervisor's retained open description.
}

func (g *handoff) checkLock(dir *os.File) error {
	d, err := dir.Stat()
	if err != nil {
		return err
	}
	l, err := g.lock.Stat()
	if err != nil || !os.SameFile(d, l) || g.writer == "" || g.writer == g.previous {
		return errors.New("invalid supervisor handoff")
	}
	// A fresh description must be unable to take even a shared lock, while
	// the inherited open file description must already own the exclusive one.
	if !errors.Is(syscall.Flock(int(dir.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK) ||
		syscall.Flock(int(g.lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("lost supervisor lock")
	}
	return nil
}

func (r trustedRecord) intent(target int64, epoch string) mergeIntent {
	return mergeIntent{target, digest([]byte(fmt.Sprintf("%s:%s:%d:%d:%s:%d:%s",
		r.Upload, r.Identity, r.Generation, r.Offset, r.Digest, target, epoch)))}
}

func (e *experiment) beginMerge(r trustedRecord, target int64, info os.FileInfo) (trustedRecord, error) {
	epoch := rand.Text()
	if e.guard != nil {
		epoch = e.guard.writer
	}
	marked := r
	marked.Merge = r.intent(target, epoch)
	return marked, e.commit(&r, marked, info)
}

const watchMask = syscall.IN_MODIFY | syscall.IN_ATTRIB | syscall.IN_DELETE_SELF |
	syscall.IN_MOVE_SELF | syscall.IN_OPEN | syscall.IN_CLOSE_NOWRITE

// The killed writer releases its locked read-only data descriptor. Only
// then does openData in the new worker open that inode again.
func watchEvent(b []byte, mask uint32) bool {
	return len(b) == syscall.SizeofInotifyEvent &&
		binary.LittleEndian.Uint32(b) == 1 &&
		binary.LittleEndian.Uint32(b[4:]) == mask &&
		binary.LittleEndian.Uint64(b[8:]) == 0
}

func handoffEvents(b []byte) bool {
	const n = syscall.SizeofInotifyEvent
	return len(b) == 2*n && watchEvent(b[:n], syscall.IN_CLOSE_NOWRITE) && watchEvent(b[n:], syscall.IN_OPEN)
}

func (g *handoff) watched(f *os.File, info os.FileInfo) bool {
	const dupfdQuery = 1027 // Linux F_DUPFD_QUERY, supported from 6.10.
	equal, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(g.watch), dupfdQuery, uintptr(g.original))
	if errno != 0 || equal != 1 {
		return false
	}
	// Validate the installed mask, not just the type of the descriptor.
	raw, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", g.watch))
	if err != nil || strings.Count(string(raw), "inotify ") != 1 {
		return false
	}
	_, line, _ := strings.Cut(string(raw), "inotify ")
	var wd, ino, dev, mask uint64
	n, err := fmt.Sscanf(line, "wd:%x ino:%x sdev:%x mask:%x", &wd, &ino, &dev, &mask)
	if err != nil || n != 4 || wd != 1 || mask != watchMask || ino != info.Sys().(*syscall.Stat_t).Ino {
		return false
	}
	// Ask the kernel about the pinned inode, including its device. Never
	// accept a watch created now, or update the mask of an existing watch.
	const maskCreate = 0x10000000 // Linux IN_MASK_CREATE
	_, err = syscall.InotifyAddWatch(g.watch, fmt.Sprintf("/proc/self/fd/%d", f.Fd()), maskCreate|watchMask)
	if !errors.Is(err, syscall.EEXIST) {
		return false
	}
	var buf [4096]byte
	n, err = syscall.Read(g.watch, buf[:])
	if err != nil || !handoffEvents(buf[:n]) {
		return false
	}
	_, err = syscall.Read(g.watch, buf[:])
	return errors.Is(err, syscall.EAGAIN)
}

func (e *experiment) continuous(r trustedRecord, f *os.File, info os.FileInfo) bool {
	g := e.guard
	if g == nil || g.previous == "" {
		return false
	}
	defer func() { g.previous = "" }()
	if g.watch < 0 || g.checkLock(e.ssd) != nil ||
		r.Merge != r.intent(r.Merge.Target, g.previous) ||
		info.Size() < r.Offset || info.Size() > r.Merge.Target ||
		(info.Mode().Perm() != 0400 && info.Mode().Perm() != 0600) {
		return false
	}
	return g.watched(f, info)
}
