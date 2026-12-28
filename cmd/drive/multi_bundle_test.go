// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type multiSSERecorder struct {
	mu     sync.Mutex
	header http.Header
	code   int
	buf    bytes.Buffer
}

func newMultiSSERecorder() *multiSSERecorder {
	return &multiSSERecorder{header: make(http.Header)}
}

func (r *multiSSERecorder) Header() http.Header { return r.header }
func (r *multiSSERecorder) WriteHeader(code int) {
	r.mu.Lock()
	if r.code == 0 {
		r.code = code
	}
	r.mu.Unlock()
}
func (r *multiSSERecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.buf.Write(p)
}
func (r *multiSSERecorder) Flush() {}
func (r *multiSSERecorder) snapshot() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

func readZIPMap(t *testing.T, raw []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("invalid ZIP archive (%d bytes): %v", len(raw), err)
	}
	out := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		if _, dup := out[f.Name]; dup {
			t.Fatalf("duplicate ZIP entry %q", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open ZIP entry %q: %v", f.Name, err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read ZIP entry %q: %v", f.Name, err)
		}
		out[f.Name] = b
	}
	return out
}

func parseSSEEvents(raw string) []struct{ Event, Data string } {
	var out []struct{ Event, Data string }
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	for _, block := range strings.Split(norm, "\n\n") {
		if strings.TrimSpace(block) == "" {
			continue
		}
		var ev string
		var dataLines []string
		for _, line := range strings.Split(block, "\n") {
			if line == "" || strings.HasPrefix(line, ":") {
				continue
			}
			if strings.HasPrefix(line, "event:") {
				ev = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		if ev != "" {
			out = append(out, struct{ Event, Data string }{Event: ev, Data: strings.Join(dataLines, "\n")})
		}
	}
	return out
}

func TestMultiSelectBundleDownloadPersonalReadOnlySharedDedupLimitsAndQueue(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "mb-a", "user", 64<<20)
	cookieB := seedUserSession(d, "mb-b", "user", 64<<20)
	cookieC := seedUserSession(d, "mb-c", "user", 64<<20)
	d.rows("update users set display_name='多选甲',email='mb-a@example.test',verified=true where id='mb-a'")
	d.rows("update users set display_name='只读乙',email='mb-b@example.test',verified=true where id='mb-b'")
	d.rows("update users set display_name='共享丙',email='mb-c@example.test',verified=true where id='mb-c'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name, body string) string {
		t.Helper()
		buf, ct := multipartBody(t, parentID, name, []byte(body))
		rec := callDrive("POST", "/api/v1/files", cookie, buf, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	dirA := mkdir(cookieA, "", "DirA")
	dirASub := mkdir(cookieA, dirA, "Sub")
	_ = mkdir(cookieA, dirA, "EmptyDir")
	dirARep := upload(cookieA, dirA, "报告.txt", "report-from-A")
	_ = upload(cookieA, dirASub, "sub.txt", "sub-data")
	dirB := mkdir(cookieA, "", "DirB")
	dirBRep := upload(cookieA, dirB, "报告.txt", "report-from-B")
	rootNote := upload(cookieA, "", "root-note.txt", "root-note-bytes")

	// 1. Personal multi-select via SSE queue + single-use ticket claim:
	// includes folder + redundant child (ancestor overlap collapsed) + same-name file + root file + empty dir.
	qBody := fmt.Sprintf(`{"ids":[%q,%q,%q,%q]}`, dirA, dirARep, dirBRep, rootNote)
	qCtx, qCancel := context.WithCancel(context.Background())
	defer qCancel()
	qReq := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/files/download?queue=1", strings.NewReader(qBody)).WithContext(qCtx)
	qReq.Header.Set("Origin", "http://127.0.0.1:8080")
	qReq.Header.Set("Content-Type", "application/json")
	qReq.Header.Set("Accept", "text/event-stream")
	qReq.AddCookie(&http.Cookie{Name: "drive", Value: cookieA})
	pw := newMultiSSERecorder()
	sseDone := make(chan struct{})
	go func() {
		defer close(sseDone)
		serve(pw, qReq)
	}()

	var ticket string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		evs := parseSSEEvents(pw.snapshot())
		for _, ev := range evs {
			if ev.Event == "ready" {
				m := M(decode([]byte(ev.Data)).(map[string]any))
				ticket = m.s("ticket")
			}
		}
		if ticket != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if ticket == "" {
		t.Fatalf("expected SSE ready ticket, got: %s", pw.snapshot())
	}

	// Wrong caller cookie cannot redeem A's multi-select ticket.
	if r := callDrive("GET", "/api/v1/files/download?bundleTicket="+ticket, cookieB, nil, nil); r.Code != 409 || decodeJSON(t, r).s("code") != "bundle_ticket_invalid" {
		t.Fatalf("other user redeeming ticket expected 409 bundle_ticket_invalid, got %d %s", r.Code, r.Body.String())
	}
	dlRec := callDrive("GET", "/api/v1/files/download?bundleTicket="+ticket, cookieA, nil, nil)
	if dlRec.Code != 200 || dlRec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("multi-bundle ticket download failed: %d ct=%q body=%s", dlRec.Code, dlRec.Header().Get("Content-Type"), dlRec.Body.String())
	}
	<-sseDone
	// Single-use ticket cannot be redeemed a second time.
	if r := callDrive("GET", "/api/v1/files/download?bundleTicket="+ticket, cookieA, nil, nil); r.Code != 409 {
		t.Fatalf("reusing multi-bundle ticket expected 409, got %d", r.Code)
	}
	entries := readZIPMap(t, dlRec.Body.Bytes())
	wantPersonal := map[string]string{
		"DirA/":           "",
		"DirA/Sub/":       "",
		"DirA/EmptyDir/":  "",
		"DirA/报告.txt":     "report-from-A",
		"DirA/Sub/sub.txt": "sub-data",
		"报告.txt":          "report-from-B",
		"root-note.txt":   "root-note-bytes",
	}
	if len(entries) != len(wantPersonal) {
		t.Fatalf("personal ZIP entry count mismatch: got %d (%v), want %d", len(entries), entries, len(wantPersonal))
	}
	for name, wantBody := range wantPersonal {
		got, ok := entries[name]
		if !ok || string(got) != wantBody {
			t.Fatalf("ZIP entry %q mismatch: ok=%v got=%q want=%q", name, ok, string(got), wantBody)
		}
	}

	// 2. Direct POST /files/download with two same-name files from different folders deduplicates via safeRenameNode.
	dupRec := callDrive("POST", "/api/v1/files/download", cookieA, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, dirARep, dirBRep)), jsonHdr)
	if dupRec.Code != 200 {
		t.Fatalf("same-name multi-bundle failed: %d %s", dupRec.Code, dupRec.Body.String())
	}
	dupEntries := readZIPMap(t, dupRec.Body.Bytes())
	if string(dupEntries["报告.txt"]) != "report-from-A" || string(dupEntries["报告 (1).txt"]) != "report-from-B" || len(dupEntries) != 2 {
		t.Fatalf("same-name collision rename mismatch: %v", dupEntries)
	}

	// 3. Read-only sharee multi-select inside shared folder: files + subfolder packed with ZERO ancestor path leakage.
	secretAnc := mkdir(cookieA, "", "SecretOwnerAncestor")
	sharedRoot := mkdir(cookieA, secretAnc, "SharedTeam")
	sharedSub := mkdir(cookieA, sharedRoot, "SubDocs")
	sharedTopFile := upload(cookieA, sharedRoot, "top.txt", "ro-top-bytes")
	_ = upload(cookieA, sharedSub, "child.txt", "ro-child-bytes")
	privOther := mkdir(cookieA, secretAnc, "PrivateSibling")
	privFile := upload(cookieA, privOther, "secret.txt", "do-not-leak")
	sharedRoot2 := mkdir(cookieA, secretAnc, "SecondShare")
	sharedRoot2File := upload(cookieA, sharedRoot2, "other.txt", "second-share-bytes")

	shB1 := decodeJSON(t, callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"mb-b@example.test","permission":"read"}`, sharedRoot)), jsonHdr))
	shB1ID := shB1.s("id")
	if r := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"mb-b@example.test","permission":"read"}`, sharedRoot2)), jsonHdr); r.Code != 200 {
		t.Fatalf("share second folder failed: %d %s", r.Code, r.Body.String())
	}

	roRec := callDrive("POST", "/api/v1/files/download", cookieB, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, sharedTopFile, sharedSub)), jsonHdr)
	if roRec.Code != 200 {
		t.Fatalf("read-only sharee multi-bundle failed: %d %s", roRec.Code, roRec.Body.String())
	}
	if cd := roRec.Header().Get("Content-Disposition"); strings.Contains(cd, "SecretOwnerAncestor") || strings.Contains(cd, secretAnc) {
		t.Fatalf("Content-Disposition leaked ancestor above share root: %q", cd)
	}
	roEntries := readZIPMap(t, roRec.Body.Bytes())
	if len(roEntries) != 3 || string(roEntries["top.txt"]) != "ro-top-bytes" || string(roEntries["SubDocs/child.txt"]) != "ro-child-bytes" {
		t.Fatalf("read-only shared ZIP entries mismatch: %v", roEntries)
	}
	for k := range roEntries {
		if strings.Contains(k, "SecretOwnerAncestor") || strings.Contains(k, secretAnc) {
			t.Fatalf("ZIP entry leaked ancestor above share root: %q", k)
		}
	}
	// Including any unauthorized file must fail 404 (never silently skipped).
	if r := callDrive("POST", "/api/v1/files/download", cookieB, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, sharedTopFile, privFile)), jsonHdr); r.Code != 404 {
		t.Fatalf("unauthorized sibling in multi-bundle expected 404, got %d %s", r.Code, r.Body.String())
	}

	// 4. Authorized mixed selection across personal + multiple share roots + multiple owners succeeds per LNK-09 / FILE-14:
	// preserves exact ZIP contents, case-insensitive rename dedup, zero ancestor path leakage, and full 404 reject on any unauthorized ID.
	bOwnSameName := upload(cookieB, "", "top.txt", "b-personal-top")
	cSecretAnc := mkdir(cookieC, "", "OwnerCSecretAncestor")
	cSharedRoot := mkdir(cookieC, cSecretAnc, "OwnerCShare")
	_ = upload(cookieC, cSharedRoot, "c-doc.txt", "owner-c-bytes")
	if r := callDrive("POST", "/api/v1/shares", cookieC, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"mb-b@example.test","permission":"read"}`, cSharedRoot)), jsonHdr); r.Code != 200 {
		t.Fatalf("share from C to B failed: %d %s", r.Code, r.Body.String())
	}
	mixedRec := callDrive("POST", "/api/v1/files/download", cookieB, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q,%q,%q]}`, bOwnSameName, sharedTopFile, sharedRoot2File, cSharedRoot)), jsonHdr)
	if mixedRec.Code != 200 {
		t.Fatalf("authorized mixed personal + multi-share-root + multi-owner bundle failed: %d %s", mixedRec.Code, mixedRec.Body.String())
	}
	if cd := mixedRec.Header().Get("Content-Disposition"); strings.Contains(cd, "SecretOwnerAncestor") || strings.Contains(cd, "OwnerCSecretAncestor") {
		t.Fatalf("mixed bundle Content-Disposition leaked ancestor: %q", cd)
	}
	mixedEntries := readZIPMap(t, mixedRec.Body.Bytes())
	wantMixed := map[string]string{
		"top.txt":                 "b-personal-top",
		"top (1).txt":             "ro-top-bytes",
		"other.txt":               "second-share-bytes",
		"OwnerCShare/":            "",
		"OwnerCShare/c-doc.txt":   "owner-c-bytes",
	}
	if len(mixedEntries) != len(wantMixed) {
		t.Fatalf("mixed ZIP entry count mismatch: got %d (%v), want %d", len(mixedEntries), mixedEntries, len(wantMixed))
	}
	for k, wantVal := range wantMixed {
		gotVal, ok := mixedEntries[k]
		if !ok || string(gotVal) != wantVal {
			t.Fatalf("mixed ZIP entry %q mismatch: ok=%v got=%q want=%q", k, ok, string(gotVal), wantVal)
		}
		if strings.Contains(k, "SecretOwnerAncestor") || strings.Contains(k, "OwnerCSecretAncestor") {
			t.Fatalf("mixed ZIP entry leaked ancestor path: %q", k)
		}
	}
	if r := callDrive("POST", "/api/v1/files/download", cookieB, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q,%q]}`, bOwnSameName, sharedTopFile, privFile)), jsonHdr); r.Code != 404 {
		t.Fatalf("mixed bundle with one unauthorized ID expected 404 whole-request reject, got %d %s", r.Code, r.Body.String())
	}

	// 5. Existing bundleMaxFiles limit returns 413 too_large during preflight before queuing.
	d.rows(`update settings set vals=vals || '{"bundleMaxFiles":2}'::jsonb where section='links'`)
	if r := callDrive("POST", "/api/v1/files/download?queue=1", cookieA, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q,%q]}`, dirA, dirBRep, rootNote)), jsonHdr); r.Code != 413 || decodeJSON(t, r).s("code") != "too_large" {
		t.Fatalf("exceeding bundleMaxFiles expected 413 too_large, got %d %s", r.Code, r.Body.String())
	}
	d.rows(`update settings set vals=vals || '{"bundleMaxFiles":100000}'::jsonb where section='links'`)

	// 6. Queue cancellation while waiting releases waiter cleanly and does not block subsequent download.
	holdRel, ok := tryAcquireBundleSlot("user:mb-a")
	if !ok {
		t.Fatal("failed to acquire initial bundle slot for queue cancel test")
	}
	defer holdRel()
	cancelCtx, cancelWait := context.WithCancel(context.Background())
	defer cancelWait()
	waitReq := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/files/download?queue=1", strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, dirARep, rootNote))).WithContext(cancelCtx)
	waitReq.Header.Set("Origin", "http://127.0.0.1:8080")
	waitReq.Header.Set("Content-Type", "application/json")
	waitReq.Header.Set("Accept", "text/event-stream")
	waitReq.AddCookie(&http.Cookie{Name: "drive", Value: cookieA})
	waitRec := newMultiSSERecorder()
	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		serve(waitRec, waitReq)
	}()
	queued := false
	qDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(qDeadline) {
		for _, ev := range parseSSEEvents(waitRec.snapshot()) {
			if ev.Event == "queue" {
				queued = true
				break
			}
		}
		if queued {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !queued {
		holdRel()
		cancelWait()
		t.Fatalf("expected SSE queue event while user slot held, got: %s", waitRec.snapshot())
	}
	cancelWait()
	<-waitDone
	holdRel()

	afterCancel := callDrive("POST", "/api/v1/files/download", cookieA, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, dirARep, rootNote)), jsonHdr)
	if afterCancel.Code != 200 {
		t.Fatalf("download after queue cancel & release failed: %d %s", afterCancel.Code, afterCancel.Body.String())
	}

	// 7. Revoking one share (Owner A's SharedTeam) immediately rejects mixed/shared bundles referencing it with 404,
	// while unrelated authorized items (B's own + Owner C's share) still succeed.
	if r := callDrive("DELETE", "/api/v1/shares/"+shB1ID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("revoke share failed: %d", r.Code)
	}
	if r := callDrive("POST", "/api/v1/files/download", cookieB, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, sharedTopFile, sharedSub)), jsonHdr); r.Code != 404 {
		t.Fatalf("revoked B multi-bundle expected 404, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/files/download", cookieB, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, bOwnSameName, sharedTopFile)), jsonHdr); r.Code != 404 {
		t.Fatalf("mixed bundle containing revoked share item expected 404, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/files/download", cookieB, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, bOwnSameName, cSharedRoot)), jsonHdr); r.Code != 200 {
		t.Fatalf("mixed bundle with still-valid personal + Owner C share expected 200, got %d %s", r.Code, r.Body.String())
	}
}

func TestMultiSelectBundle1000ItemAndRecursiveFileLimitBoundaries(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "mb-lim", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// Seed 1001 lightweight empty folder rows in one query (0 disk blobs, fast).
	d.rows(`insert into files(id,owner,parent,name,kind,author)
		select 'lim-dir-' || lpad(g::text, 4, '0'), 'mb-lim', null, 'd' || lpad(g::text, 4, '0'), 'folder', 'mb-lim'
		from generate_series(1, 1001) g`)

	ids1000 := make([]string, 1000)
	ids1001 := make([]string, 1001)
	for i := 0; i < 1001; i++ {
		fid := fmt.Sprintf("lim-dir-%04d", i+1)
		ids1001[i] = fid
		if i < 1000 {
			ids1000[i] = fid
		}
	}

	// Lower recursive file limit to 2 to prove selected-item count (1000) and recursive file count (bundleMaxFiles) are counted independently.
	d.rows(`update settings set vals=vals || '{"bundleMaxFiles":2}'::jsonb where section='links'`)

	// 1. 1001 selected items rejected immediately with 400 invalid (FILE-14 <=1000 selected items).
	if r := callDrive("POST", "/api/v1/files/download?queue=1", cookieA, strings.NewReader(jsonStr(M{"ids": ids1001})), jsonHdr); r.Code != 400 {
		t.Fatalf("1001 selected items expected 400 invalid, got %d %s", r.Code, r.Body.String())
	}

	// 2. Exactly 1000 selected empty folders accepted (1000 <= 1000 selected items, 0 <= 2 recursive files).
	rec1000 := callDrive("POST", "/api/v1/files/download", cookieA, strings.NewReader(jsonStr(M{"ids": ids1000})), jsonHdr)
	if rec1000.Code != 200 {
		t.Fatalf("exactly 1000 selected folders expected 200, got %d %s", rec1000.Code, rec1000.Body.String())
	}
	z1000 := readZIPMap(t, rec1000.Body.Bytes())
	if len(z1000) != 1000 {
		t.Fatalf("expected 1000 folder entries in ZIP, got %d", len(z1000))
	}

	// 3. Only 2 selected folders (<=1000) containing 2 recursive files passes bundleMaxFiles=2;
	// adding a 3rd recursive file inside one folder (still only 2 selected items) fails 413 too_large (limitExceeded=files).
	upload := func(parentID, name, body string) {
		t.Helper()
		buf, ct := multipartBody(t, parentID, name, []byte(body))
		rec := callDrive("POST", "/api/v1/files", cookieA, buf, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	upload("lim-dir-0001", "f1.txt", "one")
	upload("lim-dir-0002", "f2.txt", "two")
	twoSelTwoFiles := callDrive("POST", "/api/v1/files/download", cookieA, strings.NewReader(`{"ids":["lim-dir-0001","lim-dir-0002"]}`), jsonHdr)
	if twoSelTwoFiles.Code != 200 {
		t.Fatalf("2 selected folders with 2 recursive files expected 200, got %d %s", twoSelTwoFiles.Code, twoSelTwoFiles.Body.String())
	}
	zExact := readZIPMap(t, twoSelTwoFiles.Body.Bytes())
	if string(zExact["d0001/f1.txt"]) != "one" || string(zExact["d0002/f2.txt"]) != "two" {
		t.Fatalf("exact recursive file boundary ZIP mismatch: %v", zExact)
	}

	upload("lim-dir-0002", "f3.txt", "three")
	twoSelThreeFiles := callDrive("POST", "/api/v1/files/download?queue=1", cookieA, strings.NewReader(`{"ids":["lim-dir-0001","lim-dir-0002"]}`), jsonHdr)
	if twoSelThreeFiles.Code != 413 {
		t.Fatalf("2 selected folders with 3 recursive files (> bundleMaxFiles=2) expected 413, got %d %s", twoSelThreeFiles.Code, twoSelThreeFiles.Body.String())
	}
	errBody := decodeJSON(t, twoSelThreeFiles)
	if errBody.s("code") != "too_large" || errBody.s("limitExceeded") != "files" {
		t.Fatalf("expected 413 too_large limitExceeded=files, got %v", errBody)
	}
}
