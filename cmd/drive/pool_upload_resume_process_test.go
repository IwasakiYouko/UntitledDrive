// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestNonDefaultPoolCrossProcessResume(t *testing.T) {
	const uid, pool, endpoint = "resume-user", "resume-local", "/api/upload/tus"
	const split = 4097
	// Just above the fixture's 4 MiB pack limit: the upload itself becomes the blob.
	data := make([]byte, 4<<20+1)
	for i := range data {
		data[i] = byte(i % 251)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(data))

	if os.Getenv("DRIVE_TEST_RESUME_CHILD") == "1" {
		dir, err := os.Getwd()
		if err != nil || filepath.Base(dir) != "postgres" ||
			!strings.HasPrefix(os.Getenv("DRIVE_PG_SOCKET"), "/tmp/drive-pg-shared-") ||
			!strings.HasPrefix(os.Getenv("DRIVE_PG_DATABASE"), "tdb_") {
			t.Fatal("missing private upload fixture")
		}
		var cookie, loc string
		if _, err := fmt.Fscan(os.Stdin, &cookie, &loc); err != nil {
			t.Fatal(err)
		}
		bulk, err = os.OpenRoot(filepath.Join(dir, "bulk"))
		if err != nil {
			t.Fatal(err)
		}
		defer bulk.Close()
		stateDir, origin = filepath.Join(dir, "state"), "http://127.0.0.1:8080"
		runStartupBootstrap(stateDir)

		start, end := 0, split
		if loc == endpoint {
			r := callDrive("POST", endpoint, cookie, nil, map[string]string{
				"Tus-Resumable":   "1.0.0",
				"Upload-Length":   strconv.Itoa(len(data)),
				"Upload-Metadata": tusMeta(map[string]string{"filename": "resume.bin", "sha256": sum}),
			})
			loc = r.Header().Get("Location")
			if r.Code != 201 || !strings.HasPrefix(loc, endpoint+"/") {
				t.Fatalf("create: HTTP %d", r.Code)
			}
		} else {
			head := callDrive("HEAD", loc, cookie, nil, map[string]string{"Tus-Resumable": "1.0.0"})
			start, err = strconv.Atoi(head.Header().Get("Upload-Offset"))
			if head.Code != 200 || err != nil || start != split {
				t.Fatalf("resume HEAD: HTTP %d, offset %d, error %v", head.Code, start, err)
			}
			end = len(data)
		}
		r := callDrive("PATCH", loc, cookie, bytes.NewReader(data[start:end]), map[string]string{
			"Tus-Resumable": "1.0.0",
			"Upload-Offset": strconv.Itoa(start),
			"Content-Type":  "application/offset+octet-stream",
		})
		if r.Code != 204 || r.Header().Get("Upload-Offset") != strconv.Itoa(end) ||
			(r.Header().Get("Upload-File-Id") != "") != (end == len(data)) {
			t.Fatalf("PATCH at %d: HTTP %d, offset %q", start, r.Code, r.Header().Get("Upload-Offset"))
		}
		return
	}

	root, d := setupSharedDriveFixture(t)
	d.addPool(pool, "Resume", 32<<20, 1)
	cookie := seedUserSession(d, uid, "user", 32<<20)
	d.rows("update users set pool=$1 where id=$2", pool, uid)
	before := d.user(uid).n("used")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(loc string) {
		t.Helper()
		cmd := exec.Command(exe, "-test.run=^"+t.Name()+"$", "-test.timeout=45s")
		cmd.Dir = filepath.Join(root, "postgres")
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "PGUSER=fixture", "PGPASSFILE=/dev/null",
			"DRIVE_TEST_RESUME_CHILD=1", "DRIVE_PG_SOCKET=" + sharedFixtureRoot,
			"DRIVE_PG_PORT=" + sharedFixturePort, "DRIVE_PG_DATABASE=" + os.Getenv("DRIVE_PG_DATABASE")}
		cmd.Stdin = strings.NewReader(cookie + "\n" + loc + "\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("upload child: %v: %s", err, out)
		}
		t.Logf("upload process %d exited successfully", cmd.Process.Pid)
	}

	run(endpoint) // Wait for the first process to exit before inspecting its checkpoint.
	u := d.one("select id,pool,pos,size from uploads where uid=$1 and owner=$1 and expires>now() and deadline>now()", uid)
	if u == nil || u.s("pool") != pool || u.n("pos") != split || u.n("size") != int64(len(data)) || d.user(uid).n("used") != before {
		t.Fatalf("unexpected checkpoint: %v", u)
	}
	if reserved := d.reservedQuota(uid); reserved != int64(len(data)) {
		t.Fatalf("reserved before resume: got %d, want %d", reserved, len(data))
	}
	blob := u.s("id")
	path := pool + "/" + blob
	prefix, err := bulk.ReadFile(path)
	if err != nil || !bytes.Equal(prefix, data[:split]) {
		t.Fatalf("persisted prefix: %d bytes, error %v", len(prefix), err)
	}

	// New uploads would now use default. This session must retain its original pool.
	d.rows("update users set pool='default' where id=$1", uid)
	run(endpoint + "/" + blob)
	versions := d.rows("select v.blob,b.pool,b.hash from files f join versions v on v.file=f.id join blobs b on b.id=v.blob where f.owner=$1", uid)
	if len(versions) != 1 || versions[0].s("blob") != blob || versions[0].s("pool") != pool || versions[0].s("hash") != sum {
		t.Fatalf("unexpected versions: %v", versions)
	}
	if delta := d.user(uid).n("used") - before; delta != int64(len(data)) || d.reservedQuota(uid) != 0 {
		t.Fatalf("used delta %d, reserved %d", delta, d.reservedQuota(uid))
	}
	var files []string
	err = fs.WalkDir(bulk.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && name != "default/.drive" && name != pool+"/.drive" {
			if !entry.Type().IsRegular() {
				return fmt.Errorf("unexpected non-regular entry %s", name)
			}
			files = append(files, name)
		}
		return err
	})
	if err != nil || len(files) != 1 || files[0] != path {
		t.Fatalf("unexpected physical files: %v, error %v", files, err)
	}
	got, err := bulk.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("final content: %d bytes, error %v", len(got), err)
	}
}
