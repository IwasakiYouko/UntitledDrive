// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestNoCheckpointOnFailure(t *testing.T) {
	for _, failure := range []syscall.Errno{syscall.ENOSPC, syscall.EOPNOTSUPP, syscall.EIO} {
		t.Run(failure.Error(), func(t *testing.T) {
			dir := t.TempDir()
			ops := localDisk()
			var expected []byte
			if failure == syscall.EIO {
				expected = []byte("ab")
				ops.syncDir = func(d *os.File) error {
					checkFile(t, d.Name(), staging, expected)
					return failure
				}
			} else {
				ops.fallocate = func(_ int, mode uint32, off, length int64) error {
					if mode != 1 || off != 0 || length != 4 {
						t.Fatalf("unexpected fallocate(%d, %d, %d)", mode, off, length)
					}
					return failure
				}
			}
			s, c, err := ops.start(dir, []byte("ab"), 4)
			if !errors.Is(err, failure) || s != nil || c.state != nil || c.offset != 0 {
				t.Fatalf("expected no session or checkpoint on %v, got %v", failure, err)
			}
			checkFile(t, dir, staging, expected)
			checkAbsent(t, dir, final)
		})
	}
}

func TestRecoverUnconfirmedTail(t *testing.T) {
	for _, tail := range []string{"x", "xy"} {
		t.Run(tail, func(t *testing.T) {
			dir := t.TempDir()
			s, c := begin(t, dir, []byte("ab"), 4)
			if err := appendSynced(s.file, []byte(tail)); err != nil {
				t.Fatal(err)
			}
			checkFile(t, dir, staging, []byte("ab"+tail))
			if err := s.finish(c, []byte("cd"), sha256.Sum256([]byte("abcd"))); err != nil {
				t.Fatal(err)
			}
			checkAbsent(t, dir, staging)
			checkFile(t, dir, final, []byte("abcd"))
		})
	}
}

func TestReserveAgainAfterTruncate(t *testing.T) {
	dir := t.TempDir()
	s, c := begin(t, dir, []byte("ab"), 4)
	if err := appendSynced(s.file, []byte("x")); err != nil {
		t.Fatal(err)
	}
	s.fallocate = func(_ int, mode uint32, off, length int64) error {
		if mode != 1 || off != 2 || length != 2 {
			t.Fatalf("unexpected reservation(%d, %d, %d)", mode, off, length)
		}
		return syscall.ENOSPC
	}
	want := sha256.Sum256([]byte("abcd"))
	for range 2 {
		if err := s.finish(c, []byte("cd"), want); !errors.Is(err, syscall.ENOSPC) {
			t.Fatalf("failed reservation not propagated: %v", err)
		}
		checkFile(t, dir, staging, []byte("ab"))
		checkAbsent(t, dir, final)
	}
	s.fallocate = syscall.Fallocate
	if err := s.finish(c, []byte("cd"), want); err != nil {
		t.Fatal(err)
	}
	checkFile(t, dir, final, []byte("abcd"))
}

func TestUnsafeRecoveryPreservesBytes(t *testing.T) {
	for _, scenario := range []string{
		"short", "oversized", "prefix", "prefix-with-tail", "state", "stale",
		"replacement", "hardlink", "symlink", "suffix-length", "digest",
	} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			s, c := begin(t, dir, []byte("ab"), 4)
			part := filepath.Join(dir, staging)
			other := filepath.Join(dir, "other")
			before := "abx"
			suffix := []byte("cd")
			switch scenario {
			case "short":
				before = "a"
			case "oversized":
				before = "abxyz"
			case "prefix":
				before = "az"
			case "prefix-with-tail":
				before = "azx"
			case "state":
				c.state[len(c.state)-1] ^= 1
			case "stale":
				h := sha256.New()
				h.Write([]byte("a"))
				var err error
				c, err = save(h, 1)
				if err != nil {
					t.Fatal(err)
				}
				suffix = []byte("bcd")
			case "replacement", "symlink":
				if err := os.Rename(part, other); err != nil {
					t.Fatal(err)
				}
				if scenario == "symlink" {
					if err := os.Symlink(other, part); err != nil {
						t.Fatal(err)
					}
				}
			case "hardlink":
				if err := os.Link(part, other); err != nil {
					t.Fatal(err)
				}
			case "suffix-length":
				suffix = []byte("c")
			case "digest":
				suffix = []byte("ce")
			}
			// Simulate damaged or substituted entries in this private fixture.
			if err := os.WriteFile(part, []byte(before), 0600); err != nil {
				t.Fatal(err)
			}
			if err := s.finish(c, suffix, sha256.Sum256([]byte("abcd"))); err == nil {
				t.Fatal("unsafe recovery accepted")
			}
			checkFile(t, dir, staging, []byte(before))
			checkAbsent(t, dir, final)
			if scenario == "replacement" {
				checkFile(t, dir, "other", []byte("ab"))
			}
		})
	}
}

func TestExclusiveStagingLock(t *testing.T) {
	dir := t.TempDir()
	begin(t, dir, []byte("ab"), 4)
	other, err := os.Open(filepath.Join(dir, staging))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("second writer lock: %v", err)
	}
}

func TestRetryAfterRename(t *testing.T) {
	for _, scenario := range []string{"retry", "replacement", "changed", "missing", "new-staging"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			s, c := begin(t, dir, []byte("ab"), 4)
			name := filepath.Join(dir, final)
			data := []byte("abcd")
			want := sha256.Sum256(data)
			attempts := 0
			s.syncDir = func(d *os.File) error {
				attempts++
				checkAbsent(t, dir, staging)
				checkFile(t, dir, final, data)
				if attempts == 1 {
					return syscall.EIO
				}
				return d.Sync()
			}
			finish := func() error { return s.finish(c, data[2:], want) }
			if err := finish(); !errors.Is(err, syscall.EIO) {
				t.Fatalf("expected post-rename sync failure, got %v", err)
			}
			switch scenario {
			case "retry":
				for range 2 {
					if err := finish(); err != nil {
						t.Fatal(err)
					}
				}
				if attempts != 3 {
					t.Fatalf("directory sync attempts = %d", attempts)
				}
				checkFile(t, dir, final, data)
				return
			case "replacement", "missing":
				if err := os.Rename(name, filepath.Join(dir, "original")); err != nil {
					t.Fatal(err)
				}
				if scenario == "replacement" {
					if err := os.WriteFile(name, data, 0600); err != nil {
						t.Fatal(err)
					}
				}
			case "changed":
				if err := os.WriteFile(name, []byte("abxy"), 0600); err != nil {
					t.Fatal(err)
				}
			case "new-staging":
				if err := os.WriteFile(filepath.Join(dir, staging), []byte("new"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := finish(); err == nil || attempts != 1 {
				t.Fatalf("invalid retry reached directory sync or succeeded: %v", err)
			}
			switch scenario {
			case "missing":
				checkAbsent(t, dir, final)
			case "changed":
				checkFile(t, dir, final, []byte("abxy"))
			default:
				checkFile(t, dir, final, data)
			}
			if scenario == "new-staging" {
				checkFile(t, dir, staging, []byte("new"))
			}
		})
	}
}
