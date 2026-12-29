// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImp01Imp02PreflightReadOnlyReportSymlinksConflictsAndQuota(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookie := seedUserSession(d, "imp-u1", "user", 1024)
	d.rows("update users set email='imp-u1@example.test',verified=true where id='imp-u1'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// Seed an existing target folder & file in DB to verify conflict detection.
	dirRec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(`{"name":"docs"}`), jsonHdr)
	if dirRec.Code != 200 {
		t.Fatalf("mkdir docs: %d %s", dirRec.Code, dirRec.Body.String())
	}
	docsID := decodeJSON(t, dirRec).s("id")
	upBody, upCT := multipartBody(t, docsID, "conflict.txt", []byte("existing"))
	if rec := callDrive("POST", "/api/v1/files", cookie, upBody, map[string]string{"Content-Type": upCT}); rec.Code != 200 {
		t.Fatalf("seed conflict.txt: %d %s", rec.Code, rec.Body.String())
	}

	filesBefore := d.one("select count(*) n from files").n("n")
	blobsBefore := d.one("select count(*) n from blobs").n("n")
	auditBefore := d.one("select count(*) n from audit").n("n")

	// Prepare isolated synthetic IMPORT_MOUNT + separate outside dir for symlink escape check.
	mountDir := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside-secret.txt")
	if err := os.WriteFile(outsideFile, []byte("must-not-import"), 0600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(mountDir, "docs"), 0700); err != nil {
		t.Fatalf("mkdir mount docs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mountDir, "docs", "ok.txt"), []byte("hello-ok"), 0600); err != nil {
		t.Fatalf("write ok.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mountDir, "docs", "conflict.txt"), []byte("incoming-dup"), 0600); err != nil {
		t.Fatalf("write conflict.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mountDir, " padded-name.txt"), []byte("trim-me"), 0600); err != nil {
		t.Fatalf("write padded-name.txt: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(mountDir, "escape.txt")); err != nil {
		t.Fatalf("create escaping symlink: %v", err)
	}

	resolvedMount, err := filepath.EvalSymlinks(mountDir)
	if err != nil {
		t.Fatalf("EvalSymlinks mount: %v", err)
	}
	root, err := os.OpenRoot(resolvedMount)
	if err != nil {
		t.Fatalf("OpenRoot mount: %v", err)
	}
	defer root.Close()

	// 1. Run strictly read-only preflight with sufficient quota (1024 B).
	req := &request{db: d, uid: "imp-u1"}
	rep := req.preflightImport(resolvedMount, root, ".", "")
	wantBytes := int64(len("hello-ok") + len("incoming-dup") + len("trim-me"))
	if rep.Files != 3 || rep.TotalBytes != wantBytes {
		t.Fatalf("expected files=3 bytes=%d, got %+v", wantBytes, rep)
	}
	if !rep.QuotaOK || !rep.HDDOK || rep.QuotaAvailable <= 0 || rep.HDDBytesAvailable <= 0 {
		t.Fatalf("expected QuotaOK & HDDOK true with positive available space, got %+v", rep)
	}
	if len(rep.OutOfBoundsSymlinks) != 1 || rep.OutOfBoundsSymlinks[0] != "escape.txt" {
		t.Fatalf("expected escape.txt in OutOfBoundsSymlinks, got %v", rep.OutOfBoundsSymlinks)
	}
	if len(rep.NameConflicts) != 1 || rep.NameConflicts[0] != "docs/conflict.txt" {
		t.Fatalf("expected docs/conflict.txt in NameConflicts, got %v", rep.NameConflicts)
	}
	if len(rep.IllegalNames) != 1 || rep.IllegalNames[0].Path != " padded-name.txt" || rep.IllegalNames[0].Suggested != "padded-name.txt" {
		t.Fatalf("expected padded-name.txt in IllegalNames with CR-16 suggestion, got %+v", rep.IllegalNames)
	}

	// 2. Verify IMP-02.1 zero-write guarantee: DB tables untouched by preflight.
	if d.one("select count(*) n from files").n("n") != filesBefore ||
		d.one("select count(*) n from blobs").n("n") != blobsBefore ||
		d.one("select count(*) n from audit").n("n") != auditBefore {
		t.Fatal("IMP-02.1 violation: read-only preflight must not write files, blobs, or audit rows")
	}

	// 3. Lower user quota below TotalBytes -> preflight reports QuotaOK=false without panicking or writing.
	d.rows("update users set quota=10 where id='imp-u1'")
	repLow := req.preflightImport(resolvedMount, root, ".", "")
	if repLow.QuotaOK {
		t.Fatalf("expected QuotaOK=false when quota < TotalBytes, got %+v", repLow)
	}
}
