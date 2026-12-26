// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func lab(t *testing.T, data []byte, n int) *experiment {
	t.Helper()
	e, err := openExperiment(t.TempDir(), true)
	must(t, err)
	t.Cleanup(func() { must(t, e.close()) })
	must(t, e.create(int64(len(data)), sha256.Sum256(data)))
	if n > 0 {
		_, err = e.advance(data[:n])
		must(t, err)
	}
	return e
}

// Detect both raw and encoded payloads. The separate schema check disallows
// smuggling data in extra fields, including encodings we do not recognize.
func leaks(raw, marker, state []byte) bool {
	for _, b := range [][]byte{marker, state} {
		if len(b) == 0 {
			continue
		}
		if bytes.Contains(raw, b) || bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString(b))) {
			return true
		}
		// Avoid matching coincidental one-byte substrings of hex digests.
		if len(b) > 1 && bytes.Contains(raw, []byte(hex.EncodeToString(b))) {
			return true
		}
	}
	return false
}

var errLeak = errors.New("payload detected")

func scanSSD(dir string, marker, state []byte) (int, error) {
	count := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := readPrivate(path)
		if err != nil {
			return err
		}
		if leaks(raw, marker, state) {
			return fmt.Errorf("%w in %s", errLeak, d.Name())
		}
		// Independent allowlist: even a future addition to trustedRecord
		// must be reviewed before it can appear on the SSD.
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		if d.Name() == createdName || d.Name() == boundName {
			for _, key := range strings.Fields("Format Pool Upload Total Generation Offset Stage Attempt Declaration Slot Destination Want Identity Birth Blocks Checksum") {
				if _, ok := fields[key]; !ok {
					return fmt.Errorf("missing creation field %s", key)
				}
				delete(fields, key)
			}
			if len(fields) != 0 {
				return errors.New("unexpected creation fields")
			}
			_, err = readCreation(path)
			count++
			return err
		}
		for _, key := range strings.Fields("Format Pool Upload Total Generation Offset Digest Identity Seal Want Checksum") {
			if _, ok := fields[key]; !ok {
				return fmt.Errorf("missing metadata field %s", key)
			}
			delete(fields, key)
		}
		if b, ok := fields["Merge"]; ok {
			var intent map[string]json.RawMessage
			if json.Unmarshal(b, &intent) != nil || len(intent) != 2 || intent["Target"] == nil || intent["Writer"] == nil {
				return errors.New("unexpected intent fields")
			}
			delete(fields, "Merge")
		}
		if b, ok := fields["SyncIntent"]; ok {
			if string(b) != "true" {
				return errors.New("unexpected sync intent")
			}
			delete(fields, "SyncIntent")
		}
		if len(fields) != 0 {
			return errors.New("unexpected SSD fields")
		}
		r, err := readMetadata(path)
		if err != nil {
			return err
		}
		if !owned(path, r.Upload) {
			return errors.New("wrong SSD ownership tag")
		}
		count++
		return nil
	})
	return count, err
}

func cleanScan(t *testing.T, dir string, marker, state []byte, progressFiles int) {
	t.Helper()
	want := 2 + progressFiles // Immutable created and bound records, plus progress files.
	n, err := scanSSD(dir, marker, state)
	must(t, err)
	if n != want {
		t.Fatalf("scanned %d SSD files, want %d", n, want)
	}
}

// Inject into the same directory and require a payload hit, not a JSON error.
func leakControl(t *testing.T, dir string, marker, state []byte) int {
	t.Helper()
	hits := 0
	for _, payload := range [][]byte{state, marker} {
		if len(payload) == 0 {
			continue
		}
		forms := [][]byte{payload, []byte(base64.StdEncoding.EncodeToString(payload))}
		if len(payload) > 1 {
			forms = append(forms, []byte(hex.EncodeToString(payload)))
		}
		for _, raw := range forms {
			f, err := os.CreateTemp(dir, ".synthetic-leak-*")
			must(t, err)
			_, err = f.Write(raw)
			must(t, err)
			must(t, f.Close())
			_, err = scanSSD(dir, marker, state)
			if !errors.Is(err, errLeak) || !strings.Contains(err.Error(), filepath.Base(f.Name())) {
				t.Fatalf("missed SSD control: %v", err)
			}
			must(t, os.Remove(f.Name()))
			cleanScan(t, dir, marker, state, 1)
			hits++
		}
	}
	return hits
}

func TestCheckpointStorageSeparation(t *testing.T) {
	for index, n := range []int{0, 1, 63, 64, 65, 127, 4095, 4097} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			// Distinct high bytes are absent from canonical ASCII metadata.
			marker := bytes.Repeat([]byte{byte(0xe0 + index)}, n%64)
			for i := 1; i < len(marker); i++ {
				marker[i] = byte(i + 128)
			}
			prefix := append(bytes.Repeat([]byte{0x42}, n-len(marker)), marker...)
			data := append(bytes.Clone(prefix), []byte("end")...)
			h := sha256.New()
			h.Write(prefix)
			expected, err := save(h, int64(n))
			must(t, err)
			if len(marker) > 0 {
				// Changing just the partial block must change the bytes at
				// the marker position. A coincidental one-byte hit won't do.
				alternate := bytes.Clone(prefix)
				alternate[n-len(marker)] ^= 1
				other := sha256.New()
				other.Write(alternate)
				control, err := save(other, int64(n))
				must(t, err)
				start := 0
				for start < len(expected.state) && expected.state[start] == control.state[start] {
					start++
				}
				if !bytes.HasPrefix(expected.state[start:], marker) {
					t.Fatal("marker missing at the changed state position")
				}
			}
			e, err := openExperiment(t.TempDir(), true)
			must(t, err)
			defer e.close()
			temps, commits := 0, 0
			e.hook = func(step string) error {
				switch step {
				case "ready-linked": // First visible name, still before directory sync.
					cleanScan(t, e.ssd.Name(), marker, expected.state, 1)
					temps++
				case "metadata-temp", "intent-temp":
					cleanScan(t, e.ssd.Name(), marker, expected.state, 2)
					temps++
				case "ready-durable", "metadata-committed", "intent-committed":
					cleanScan(t, e.ssd.Name(), marker, expected.state, 1)
					commits++
				}
				return nil
			}
			must(t, e.create(int64(len(data)), sha256.Sum256(data)))
			if n != 0 {
				_, err = e.advance(prefix)
				must(t, err)
			}
			r, c, err := e.load()
			must(t, err)
			if r.Offset != int64(n) || !bytes.Equal(c.state, expected.state) || temps != commits || commits != int(2*r.Generation+1) {
				t.Fatal("wrong offset, checkpoint or metadata observations")
			}
			if n == 0 {
				checkAbsent(t, e.hdd.Name(), r.filename())
			} else {
				raw, err := readPrivate(e.content(r.filename()))
				must(t, err)
				var disk diskRecord
				must(t, decodeRecord(raw, &disk))
				if !leaks(raw, marker, expected.state) || !bytes.Equal(disk.State, expected.state) ||
					(len(marker) > 0 && !bytes.Contains(disk.State, marker)) {
					t.Fatal("HDD positive control failed")
				}
			}
			hits := leakControl(t, e.ssd.Name(), marker, expected.state)
			t.Logf("offset %d, marker %d bytes, %d pre-commit and %d committed scans, SSD controls=%d", n, len(marker), temps, commits, hits)
		})
	}
}

func checkpoints(t *testing.T, root string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "hdd", "checkpoint.*.json"))
	must(t, err)
	return files
}

func TestRestartUsesCommittedGeneration(t *testing.T) {
	// At each barrier the producer blocks on its private stdin. The parent
	// verifies SIGKILL before the recovery worker opens either directory.
	for _, tc := range []struct {
		step                      string
		offset, generation, count int
	}{
		{"S1", 65, 1, 1}, {"S2", 65, 1, 1}, {"S3", 65, 1, 2}, {"S4", 65, 1, 2},
		{"S5-before", 65, 1, 2}, {"merging", 65, 1, 2}, {"metadata-temp", 65, 1, 2}, {"metadata-renamed", 82, 2, 2}, {"metadata-committed", 82, 2, 2},
		{"S5", 82, 2, 2}, {"S6", 82, 2, 2}, {"remove", 82, 2, 2}, {"S7", 82, 2, 1},
		{"no-confirmation", 0, 0, 1},
	} {
		t.Run(tc.step, func(t *testing.T) {
			data := testData()
			root := t.TempDir()
			write := createRequest(data, 65)
			write.Stop = tc.step
			write.Tail = bytes.Clone(data[65:82])
			if tc.generation < 2 {
				write.Tail[0] ^= 1
			}
			if tc.step == "no-confirmation" {
				write.Data = nil
				write.Stop = "S4"
			}
			child(t, root, write)
			if got := len(checkpoints(t, root)); got != tc.count {
				t.Fatalf("before recovery: %d checkpoints, want %d", got, tc.count)
			}
			mode := "write-only"
			if tc.step == "merging" || tc.step == "metadata-temp" {
				mode = "verify-prefix"
			}
			verifyRecovery(t, root, workerRequest{Data: data[tc.offset:], Finish: true}, mode, int64(tc.generation), int64(tc.offset), data)
			verifyRecovery(t, root, workerRequest{Finish: true}, completed, int64(tc.generation+1), int64(len(data)), data)
			scan, _ := child(t, root, workerRequest{Scan: true})
			if scan.Failure != "" || len(checkpoints(t, root)) != 0 {
				t.Fatalf("completed scan: %+v", scan)
			}
			entries, err := os.ReadDir(filepath.Join(root, "ssd"))
			must(t, err)
			if len(entries) != 4 || entries[0].Name() != boundName || entries[1].Name() != completionName || entries[2].Name() != createdName || entries[3].Name() != trustedName {
				t.Fatal("unexpected SSD residue")
			}
			verifyRecovery(t, root, workerRequest{Finish: true}, completed, int64(tc.generation+1), int64(len(data)), data)
		})
	}
}

func failAt(step string) func(string) error {
	return func(s string) error {
		if s == step {
			return syscall.EIO
		}
		return nil
	}
}

func TestRecordCommitFailure(t *testing.T) {
	for _, step := range []string{"file-sync", "dir-sync", "S5-before", "metadata-temp", "metadata-committed", "remove"} {
		t.Run(step, func(t *testing.T) {
			data := testData()
			e := lab(t, data, 65)
			old, _, err := e.load()
			must(t, err)
			e.hook = failAt(step)
			_, err = e.advance(data[65:82])
			if step == "remove" {
				must(t, err)
			} else if !errors.Is(err, syscall.EIO) {
				t.Fatalf("missing injected failure: %v", err)
			}
			e.hook = nil
			if len(checkpoints(t, filepath.Dir(e.hdd.Name()))) != 2 {
				t.Fatal("generation deleted before recheck")
			}
			current, _, err := e.load()
			must(t, err)
			unmarked := current
			unmarked.Merge = mergeIntent{}
			if step == "metadata-committed" || step == "remove" {
				if current.Generation != 2 || current.Offset != 82 {
					t.Fatal("lost committed generation")
				}
			} else if unmarked != old {
				t.Fatal("advanced after failed commit")
			}
			foreign := e.content("pending-unowned")
			must(t, os.WriteFile(foreign, []byte("keep"), 0600))
			copyBytes, err := readPrivate(e.trustedPath())
			must(t, err)
			must(t, os.WriteFile(filepath.Join(e.ssd.Name(), ".commit-unowned"), copyBytes, 0600))
			if step == "metadata-temp" {
				if e.collect() == nil || len(checkpoints(t, filepath.Dir(e.hdd.Name()))) != 2 {
					t.Fatal("unsafe cleanup during interrupted merge")
				}
			} else {
				must(t, e.collect())
				want := 2 // Higher, unconfirmed candidates cannot be reclaimed at S7.
				if current.Generation == 2 {
					want = 1
				}
				if len(checkpoints(t, filepath.Dir(e.hdd.Name()))) != want {
					t.Fatal("wrong S7 cleanup boundary")
				}
			}
			_, err = e.advance(data[current.Offset:])
			must(t, err)
			_, _, err = e.complete()
			must(t, err)
			must(t, e.scan())
			checkFile(t, e.hdd.Name(), "pending-unowned", []byte("keep"))
			checkFile(t, e.ssd.Name(), ".commit-unowned", copyBytes)
			if len(checkpoints(t, filepath.Dir(e.hdd.Name()))) != 0 {
				t.Fatal("cleanup failed after retry")
			}
			checkFile(t, e.hdd.Name(), final, data)
		})
	}
}

func TestRecordValidation(t *testing.T) {
	for _, name := range []string{"missing", "collision", "flip", "truncate", "bad-metadata", "symlink", "hardlink", "mode", "foreign", "version", "runtime", "negative", "length", "progress", "generation", "upload", "pool", "state"} {
		t.Run(name, func(t *testing.T) {
			data := testData()
			e := lab(t, data, 65)
			r, _, err := e.load()
			must(t, err)
			path := e.content(r.filename())
			raw, err := readPrivate(path)
			must(t, err)
			switch name {
			case "collision":
				if err := e.writeGeneration(r, []byte("new")); !errors.Is(err, os.ErrExist) {
					t.Fatalf("expected exclusive create: %v", err)
				}
				checkFile(t, e.hdd.Name(), r.filename(), raw)
				checkFile(t, e.hdd.Name(), staging, data[:65])
				return
			case "missing":
				must(t, os.Remove(path))
			case "flip":
				raw[len(raw)/2] ^= 1
				must(t, os.WriteFile(path, raw, 0600))
			case "truncate":
				must(t, os.Truncate(path, 10))
			case "bad-metadata":
				must(t, os.WriteFile(e.trustedPath(), []byte("{}"), 0600))
			case "symlink":
				must(t, os.Rename(path, path+".old"))
				must(t, os.Symlink(path+".old", path))
			case "hardlink":
				must(t, os.Link(path, path+".other"))
			case "mode":
				must(t, os.Chmod(path, 0644))
			case "foreign":
				other := lab(t, data, 65)
				o, _, err := other.load()
				must(t, err)
				b, err := readPrivate(other.content(o.filename()))
				must(t, err)
				must(t, os.WriteFile(path, b, 0600))
			default:
				// Supply a matching digest to exercise semantic checks, too.
				var d diskRecord
				must(t, decodeRecord(raw, &d))
				switch name {
				case "version":
					d.Format++
				case "runtime":
					d.GoVersion = "other"
				case "negative":
					d.Offset = -1
				case "length":
					d.Total++
				case "progress":
					d.Offset++
				case "generation":
					d.Generation++
				case "upload":
					d.Upload = "other"
				case "pool":
					d.Pool = "other"
				case "state":
					d.State[0] ^= 1
				}
				raw, err = json.Marshal(d)
				must(t, err)
				r.Digest = digest(raw)
				newpath := e.content(r.filename())
				must(t, os.WriteFile(newpath, raw, 0600))
				must(t, mark(newpath, r.Upload))
				b, err := encodeMetadata(r)
				must(t, err)
				must(t, os.WriteFile(e.trustedPath(), b, 0600))
			}
			if _, err := e.advance(data[65:]); err == nil {
				t.Fatal("accepted invalid checkpoint")
			}
			if err := e.collect(); err == nil {
				t.Fatal("cleanup trusted invalid record")
			}
			checkFile(t, e.hdd.Name(), staging, data[:65])
			checkAbsent(t, e.hdd.Name(), final)
		})
	}
}

// A complete higher generation is deliberately left on disk. Neither a
// missing current file nor a corrupt trusted pointer authorizes promotion.
func TestRejectUnconfirmedFallback(t *testing.T) {
	for _, name := range []string{"missing-current", "corrupt-trust"} {
		t.Run(name, func(t *testing.T) {
			data := testData()
			e := lab(t, data, 65)
			old, _, err := e.load()
			must(t, err)
			e.hook = failAt("S5-before")
			if _, err = e.advance(data[65:82]); !errors.Is(err, syscall.EIO) {
				t.Fatal(err)
			}
			e.hook = nil
			higher, err := filepath.Glob(e.content("checkpoint.2.*.json"))
			must(t, err)
			if len(higher) != 1 {
				t.Fatal("missing candidate")
			}
			raw, err := readPrivate(higher[0])
			must(t, err)
			var disk diskRecord
			must(t, decodeRecord(raw, &disk))
			c := checkpoint{offset: disk.Offset, state: disk.State, check: disk.Check}
			h, err := c.restore(82)
			must(t, err)
			want := sha256.Sum256(data[:82])
			if !bytes.Equal(h.Sum(nil), want[:]) {
				t.Fatal("candidate is not self-consistent")
			}
			if name == "missing-current" {
				must(t, os.Remove(e.content(old.filename())))
			} else {
				b, err := readPrivate(e.trustedPath())
				must(t, err)
				index := bytes.Index(b, []byte(old.Digest))
				if index < 0 {
					t.Fatal("missing digest")
				}
				if b[index] == '0' {
					b[index] = '1'
				} else {
					b[index] = '0'
				}
				must(t, os.WriteFile(e.trustedPath(), b, 0600))
			}
			if _, err := e.advance(data[65:]); err == nil {
				t.Fatal("unconfirmed generation promoted")
			}
			if err := e.collect(); err == nil {
				t.Fatal("unsafe cleanup")
			}
			checkFile(t, e.hdd.Name(), filepath.Base(higher[0]), raw)
			checkFile(t, e.hdd.Name(), staging, data[:65])
			checkAbsent(t, e.hdd.Name(), final)
		})
	}
}

func TestTrustedDirectorySync(t *testing.T) {
	for _, name := range []string{"metadata-renamed", "metadata-sync", "intent-sync", "retry-changed", "retry-conflict"} {
		t.Run(name, func(t *testing.T) {
			root, data := t.TempDir(), testData()
			hdd := filepath.Join(root, "hdd")
			before := bytes.Clone(data)
			if name == "metadata-sync" || name == "intent-sync" {
				e, err := openExperiment(root, true)
				must(t, err)
				must(t, e.create(int64(len(data)), sha256.Sum256(data)))
				_, err = e.advance(data[:65])
				must(t, err)
				ack := false
				e.ack = func(int64) error { ack = true; return nil }
				e.hook = func(step string) error {
					if step == strings.TrimSuffix(name, "-sync")+"-renamed" {
						e.syncSSD = func(*os.File) error { return syscall.EIO }
					}
					return nil
				}
				_, err = e.advance(data[65:])
				if !errors.Is(err, syscall.EIO) || ack {
					t.Fatalf("sync failure: %v ACK=%v", err, ack)
				}
				must(t, e.close())
				if name == "intent-sync" {
					before = before[:65]
				}
			} else {
				req := createRequest(data, 65)
				req.Tail, req.Stop = data[65:], "metadata-renamed"
				child(t, root, req)
			}
			// No successful SSD directory sync between rename and either
			// of these injected failures. Exercise publish directly as well.
			got, pid := child(t, root, workerRequest{Finish: true, FailReadSync: true})
			if !strings.Contains(got.Failure, "sync before trusted read") || got.Offset != 0 || got.Generation != 0 {
				t.Fatalf("reported progress without sync: %+v", got)
			}
			e, err := openExperiment(root, false)
			must(t, err)
			e.syncSSD = func(*os.File) error { return syscall.EIO }
			if _, _, err = e.complete(); !errors.Is(err, syscall.EIO) || !errors.Is(e.collect(), syscall.EIO) {
				t.Fatal("unsynced pointer authorized publication or GC")
			}
			must(t, e.close())
			checkAbsent(t, hdd, final)
			checkFile(t, hdd, staging, before)
			if len(checkpoints(t, root)) != 2 {
				t.Fatal("lost generation before recheck")
			}
			t.Logf("PID %d failed SSD sync: no progress, publication or cleanup", pid)
			switch name {
			case "intent-sync":
				verifyRecovery(t, root, workerRequest{Data: data[65:], Finish: true}, "verify-prefix", 1, 65, data)
			case "retry-changed", "retry-conflict":
				if name == "retry-changed" {
					before[1] ^= 1
					path := filepath.Join(hdd, staging)
					must(t, os.Chmod(path, 0600))
					must(t, os.WriteFile(path, before, 0600))
					must(t, os.Chmod(path, 0400))
				} else {
					must(t, os.WriteFile(filepath.Join(hdd, final), []byte("existing"), 0600))
				}
				got, _ = child(t, root, workerRequest{Finish: true})
				if got.Failure == "" {
					t.Fatal("unsafe publication on retry")
				}
				checkFile(t, hdd, staging, before)
				if name == "retry-conflict" {
					checkFile(t, hdd, final, []byte("existing"))
				} else {
					checkAbsent(t, hdd, final)
				}
			default:
				verifyRecovery(t, root, workerRequest{Finish: true}, "publish-ready", 2, 265, data)
			}
		})
	}
}

func TestPreMergeRecheck(t *testing.T) {
	for _, step := range []string{"S5-before", "intent-committed", "stale-writer"} {
		t.Run(step, func(t *testing.T) {
			data := testData()
			e := lab(t, data, 65)
			old, _, err := e.load()
			must(t, err)
			before := bytes.Clone(data[:65])
			if step == "stale-writer" {
				_, err = e.advance(data[65:82])
				must(t, err)
				info, err := os.Stat(e.content(staging))
				must(t, err)
				if _, err = e.beginMerge(old, 100, info); err == nil || !strings.Contains(err.Error(), "stale writer") {
					t.Fatalf("stale writer accepted: %v", err)
				}
				current, _, err := e.load()
				must(t, err)
				if current.Offset != 82 || current.Merge != (mergeIntent{}) {
					t.Fatal("old intent replaced new commit")
				}
				checkFile(t, e.hdd.Name(), staging, data[:82])
				return
			}
			e.hook = func(s string) error {
				if s == step {
					path := e.content(staging)
					before[1] ^= 1
					must(t, os.Chmod(path, 0600))
					must(t, os.WriteFile(path, before, 0600))
					must(t, os.Chmod(path, 0400))
				}
				return nil
			}
			if _, err = e.advance(data[65:82]); err == nil || !strings.Contains(err.Error(), "data changed") {
				t.Fatalf("failed to recheck: %v", err)
			}
			current, _, err := e.load()
			must(t, err)
			if current.progress != old.progress || (current.Merge.Target != 0) != (step == "intent-committed") {
				t.Fatal("unexpected intent or progress")
			}
			checkFile(t, e.hdd.Name(), staging, before)
			checkAbsent(t, e.hdd.Name(), final)
		})
	}
}

func TestIncompleteCandidate(t *testing.T) {
	for _, step := range []string{"pending-created", "checkpoint-half"} {
		t.Run(step, func(t *testing.T) {
			root, data := t.TempDir(), testData()
			req := createRequest(data, 65)
			req.Tail, req.Stop = data[65:82], step
			child(t, root, req)
			hdd := filepath.Join(root, "hdd")
			pattern := "pending-*"
			if step == "checkpoint-half" {
				pattern = "checkpoint.2.*"
			}
			files, err := filepath.Glob(filepath.Join(hdd, pattern))
			must(t, err)
			if len(files) != 1 {
				t.Fatal("missing incomplete file")
			}
			before, err := os.ReadFile(files[0])
			must(t, err)
			if step == "checkpoint-half" && (len(before) == 0 || json.Valid(before)) {
				t.Fatal("expected partial checkpoint")
			}
			verifyRecovery(t, root, workerRequest{Data: data[65:], Finish: true}, "write-only", 1, 65, data)
			checkFile(t, hdd, filepath.Base(files[0]), before)
		})
	}
}
