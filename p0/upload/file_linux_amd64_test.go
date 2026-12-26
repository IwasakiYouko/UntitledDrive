// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func checkFile(t *testing.T, dir, name string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s: got %d bytes (%x), want %d (%x)", name,
			len(got), sha256.Sum256(got), len(want), sha256.Sum256(want))
	}
}

func checkAbsent(t *testing.T, dir, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s: expected missing entry, got %v", name, err)
	}
}

func begin(t *testing.T, dir string, prefix []byte, total int64) (*sample, checkpoint) {
	t.Helper()
	s, c, err := localDisk().start(dir, prefix, total)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.close(); err != nil {
			t.Error(err)
		}
	})
	return s, c
}

func TestAppendAndRename(t *testing.T) {
	data := make([]byte, 4097)
	for i := range data {
		data[i] = byte(i * 31)
	}
	for _, size := range []int{0, 1, 63, 64, 65, 4095, 4096, len(data)} {
		t.Run(fmt.Sprintf("prefix-%d", size), func(t *testing.T) {
			dir := t.TempDir()
			s, c := begin(t, dir, data[:size], int64(len(data)))
			if c.offset != int64(size) {
				t.Fatalf("confirmed offset = %d, want %d", c.offset, size)
			}
			checkFile(t, dir, staging, data[:size])
			checkAbsent(t, dir, final)
			before, err := os.Stat(filepath.Join(dir, staging))
			if err != nil {
				t.Fatal(err)
			}
			if err := s.finish(c, data[size:], sha256.Sum256(data)); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(filepath.Join(dir, final))
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(before, after) {
				t.Fatal("rename changed file identity")
			}
			checkAbsent(t, dir, staging)
			checkFile(t, dir, final, data)
		})
	}
}

func TestEmptyFile(t *testing.T) {
	dir := t.TempDir()
	s, c := begin(t, dir, nil, 0)
	if err := s.finish(c, nil, sha256.Sum256(nil)); err != nil {
		t.Fatal(err)
	}
	checkAbsent(t, dir, staging)
	checkFile(t, dir, final, nil)
}

func TestSyncError(t *testing.T) {
	// A pipe accepts the byte but does not support fsync on Linux.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if err := appendSynced(w, []byte("x")); !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("expected sync error, got %v", err)
	}
}

func TestRefuseOverwrite(t *testing.T) {
	dir := t.TempDir()
	old := []byte("existing")
	if err := os.WriteFile(filepath.Join(dir, final), old, 0600); err != nil {
		t.Fatal(err)
	}
	s, c := begin(t, dir, []byte("a"), 3)
	if _, _, err := localDisk().start(dir, []byte("other"), 5); !errors.Is(err, os.ErrExist) {
		t.Fatalf("duplicate start: %v", err)
	}
	checkFile(t, dir, staging, []byte("a"))
	data := []byte("abc")
	if err := s.finish(c, data[1:], sha256.Sum256(data)); !errors.Is(err, os.ErrExist) {
		t.Fatalf("rename over existing file: %v", err)
	}
	if err := renameNew(s.dir); !errors.Is(err, os.ErrExist) {
		t.Fatalf("kernel no-replace: %v", err)
	}
	checkFile(t, dir, final, old)
	checkFile(t, dir, staging, data[:1])
}

func TestFailedResume(t *testing.T) {
	dir := t.TempDir()
	prefix := []byte("a")
	s, c := begin(t, dir, prefix, 3)
	want := sha256.Sum256([]byte("abc"))
	bad := c
	bad.check[0] ^= 1
	if err := s.finish(bad, []byte("bc"), want); err == nil {
		t.Fatal("accepted corrupt checkpoint")
	}
	checkFile(t, dir, staging, prefix)
	checkAbsent(t, dir, final)

	if err := s.finish(c, []byte("bd"), want); err == nil {
		t.Fatal("published despite hash mismatch")
	}
	checkFile(t, dir, staging, prefix)
	checkAbsent(t, dir, final)
}
