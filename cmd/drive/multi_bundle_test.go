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
	_, d := setupDriveFixture(t)
	cookieA := seedUserSession(d, "mb-a", "user", 64<<20)
	cookieB := seedUserSession(d, "mb-b", "user", 64<<20)
	d.rows("update users set display_name='多选甲',email='mb-a@example.test',verified=true where id='mb-a'")
	d.rows("update users set display_name='只读乙',email='mb-b@example.test',verified=true where id='mb-b'")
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

	// 4. Mixed personal + shared OR cross-share-root rejected explicitly with 400 bundle_mixed_scope.
	bOwnFile := upload(cookieB, "", "b-own.txt", "b-personal")
	if r := callDrive("POST", "/api/v1/files/download", cookieB, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, bOwnFile, sharedTopFile)), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "bundle_mixed_scope" {
		t.Fatalf("personal + shared mixed bundle expected 400 bundle_mixed_scope, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/files/download", cookieB, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, sharedTopFile, sharedRoot2File)), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "bundle_mixed_scope" {
		t.Fatalf("cross-share-root mixed bundle expected 400 bundle_mixed_scope, got %d %s", r.Code, r.Body.String())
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

	// 7. Revoking B's share immediately blocks B's multi-select bundle with 404.
	if r := callDrive("DELETE", "/api/v1/shares/"+shB1ID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("revoke share failed: %d", r.Code)
	}
	if r := callDrive("POST", "/api/v1/files/download", cookieB, strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, sharedTopFile, sharedSub)), jsonHdr); r.Code != 404 {
		t.Fatalf("revoked B multi-bundle expected 404, got %d %s", r.Code, r.Body.String())
	}
}
