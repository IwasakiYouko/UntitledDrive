// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"archive/zip"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func setupDriveFixture(t *testing.T) (string, *db) {
	t.Helper()
	root := regressionCluster(t)
	regressionStart(t, root, "postgres", "startup")
	k, err := os.ReadFile(filepath.Join(root, "postgres", "state", "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(filepath.Join(root, "postgres", "bulk"))
	if err != nil {
		t.Fatal(err)
	}
	prevBulk, prevBox, prevOrigin := bulk, box, origin
	bulk, box, origin = r, aead, "http://127.0.0.1:8080"
	t.Cleanup(func() {
		r.Close()
		bulk, box, origin = prevBulk, prevBox, prevOrigin
	})
	d := connect()
	t.Cleanup(d.close)
	return root, d
}

func seedUserSession(d *db, uid, role string, quota int64) string {
	d.rows("insert into users(id,username,display_name,password,role,quota) values($1,$2,$3,'invalid',$4,$5)", uid, uid, uid, role, quota)
	tok := id()
	d.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,$3,'password','test',now()+interval '1 hour')", id(), digest(tok), uid)
	return seal(tok)
}

func callDrive(method, target, cookie string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1:8080"+target, body)
	if method != "GET" && method != "HEAD" && method != "OPTIONS" {
		if _, explicit := headers["Origin"]; !explicit {
			req.Header.Set("Origin", "http://127.0.0.1:8080")
		}
	}
	for k, v := range headers {
		if k == "Origin" && v == "" {
			continue
		}
		req.Header.Set(k, v)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "drive", Value: cookie})
	}
	rec := httptest.NewRecorder()
	serve(rec, req)
	return rec
}

func tusMeta(pairs map[string]string) string {
	parts := make([]string, 0, len(pairs))
	for k, v := range pairs {
		if v == "" {
			parts = append(parts, k)
		} else {
			parts = append(parts, k+" "+base64.StdEncoding.EncodeToString([]byte(v)))
		}
	}
	return strings.Join(parts, ",")
}

func sha1ChecksumHeader(data []byte) string {
	sum := sha1.Sum(data)
	return "sha1 " + base64.StdEncoding.EncodeToString(sum[:])
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) M {
	t.Helper()
	var m M
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode %d %q: %v", rec.Code, rec.Body.String(), err)
	}
	return m
}

func TestTusResumableAndRecovery(t *testing.T) {
	root, d := setupDriveFixture(t)
	cookieA := seedUserSession(d, "u-a", "user", 64<<20)
	cookieB := seedUserSession(d, "u-b", "user", 64<<20)

	// 1. OPTIONS & version enforcement.
	opt := callDrive("OPTIONS", "/api/upload/tus", cookieA, nil, nil)
	if opt.Code != 204 || opt.Header().Get("Tus-Resumable") != "1.0.0" || !strings.Contains(opt.Header().Get("Tus-Checksum-Algorithm"), "sha1") {
		t.Fatalf("OPTIONS failed: %d %v", opt.Code, opt.Header())
	}
	badVer := callDrive("POST", "/api/upload/tus", cookieA, nil, map[string]string{
		"Upload-Length":   "10",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "bad.bin"}),
	})
	if badVer.Code != 412 {
		t.Fatalf("expected 412 without Tus-Resumable, got %d", badVer.Code)
	}

	// 2. 0-byte tus upload auto-completes on POST with Upload-File-Id.
	zero := callDrive("POST", "/api/upload/tus", cookieA, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "0",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "empty.txt", "parentId": ""}),
	})
	if zero.Code != 201 || zero.Header().Get("Upload-File-Id") == "" {
		t.Fatalf("zero-byte tus create failed: %d %v %s", zero.Code, zero.Header(), zero.Body.String())
	}

	// 3. Multi-chunk tus upload with UTF-8 filename, SHA-1 chunk checksum,
	//    bad checksum 460, dirty tail restart recovery, auto-complete and
	//    idempotent /complete compatibility.
	payload := bytes.Repeat([]byte("阳子云空间-tus-recovery-0123456789!"), 4096)
	wholeHash := fmt.Sprintf("%x", sha256.Sum256(payload))
	create := callDrive("POST", "/api/upload/tus", cookieA, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   strconv.Itoa(len(payload)),
		"Upload-Metadata": tusMeta(map[string]string{"filename": "测试报告.bin", "parentId": "", "sha256": wholeHash}),
	})
	if create.Code != 201 {
		t.Fatalf("tus create: %d %s", create.Code, create.Body.String())
	}
	loc := create.Header().Get("Location")
	uploadID := loc[strings.LastIndex(loc, "/")+1:]
	if !strings.HasPrefix(loc, "/api/upload/tus/") || uploadID == "" {
		t.Fatalf("unexpected Location %q", loc)
	}

	// First chunk with valid SHA-1 checksum.
	split := 4096 + 13
	p1 := callDrive("PATCH", loc, cookieA, bytes.NewReader(payload[:split]), map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Offset":   "0",
		"Content-Type":    "application/offset+octet-stream",
		"Upload-Checksum": sha1ChecksumHeader(payload[:split]),
	})
	if p1.Code != 204 || p1.Header().Get("Upload-Offset") != strconv.Itoa(split) {
		t.Fatalf("patch 1 failed: %d %v %s", p1.Code, p1.Header(), p1.Body.String())
	}

	// Bad checksum must return 460 and keep authoritative DB offset unchanged.
	badChunk := callDrive("PATCH", loc, cookieA, bytes.NewReader(payload[split:split+128]), map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Offset":   strconv.Itoa(split),
		"Content-Type":    "application/offset+octet-stream",
		"Upload-Checksum": sha1ChecksumHeader([]byte("wrong-data")),
	})
	if badChunk.Code != 460 {
		t.Fatalf("expected 460 on checksum mismatch, got %d %s", badChunk.Code, badChunk.Body.String())
	}

	// Oversized PATCH must fail 413 without advancing offset.
	over := callDrive("PATCH", loc, cookieA, bytes.NewReader(make([]byte, len(payload)-split+16)), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": strconv.Itoa(split),
		"Content-Type":  "application/offset+octet-stream",
	})
	if over.Code != 413 {
		t.Fatalf("expected 413 on oversized patch, got %d %s", over.Code, over.Body.String())
	}

	// Simulate an uncommitted dirty tail left on disk after a crash.
	stagePath := filepath.Join(root, "postgres", "bulk", "default", uploadID)
	f, err := os.OpenFile(stagePath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("UNCOMMITTED-DIRTY-TAIL")); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	// HEAD must report authoritative DB offset, not the dirty file size.
	head := callDrive("HEAD", loc, cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	if head.Code != 200 || head.Header().Get("Upload-Offset") != strconv.Itoa(split) {
		t.Fatalf("HEAD after dirty tail: %d %v", head.Code, head.Header())
	}

	// Another user cannot see or touch user A's upload.
	other := callDrive("HEAD", loc, cookieB, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	if other.Code != 404 {
		t.Fatalf("other user saw upload: %d", other.Code)
	}

	// Final chunk resumes from split, truncates dirty tail, verifies whole-file
	// SHA-256 via checkpoint, and auto-completes with Upload-File-Id.
	p2 := callDrive("PATCH", loc, cookieA, bytes.NewReader(payload[split:]), map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Offset":   strconv.Itoa(split),
		"Content-Type":    "application/offset+octet-stream",
		"Upload-Checksum": sha1ChecksumHeader(payload[split:]),
	})
	fileID := p2.Header().Get("Upload-File-Id")
	if p2.Code != 204 || p2.Header().Get("Upload-Offset") != strconv.Itoa(len(payload)) || fileID == "" {
		t.Fatalf("final patch failed: %d %v %s", p2.Code, p2.Header(), p2.Body.String())
	}

	// Compatibility: POST /api/v1/uploads/{id}/complete is idempotent after tus auto-complete.
	comp := callDrive("POST", "/api/v1/uploads/"+uploadID+"/complete", cookieA, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"})
	if comp.Code != 200 {
		t.Fatalf("idempotent complete failed: %d %s", comp.Code, comp.Body.String())
	}
	fileObj := decodeJSON(t, comp)
	if fileObj.s("id") != fileID || fileObj.s("hash") != wholeHash {
		t.Fatalf("complete mismatch: %v", fileObj)
	}
	// Completed receipt: HEAD returns final offset + Upload-File-Id, 0-byte PATCH is 204, DELETE is 409.
	headDone := callDrive("HEAD", loc, cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	if headDone.Code != 200 || headDone.Header().Get("Upload-File-Id") != fileID || headDone.Header().Get("Upload-Offset") != strconv.Itoa(len(payload)) {
		t.Fatalf("HEAD completed failed: %d %v", headDone.Code, headDone.Header())
	}
	patchDone := callDrive("PATCH", loc, cookieA, nil, map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": strconv.Itoa(len(payload)),
		"Content-Type":  "application/offset+octet-stream",
	})
	if patchDone.Code != 204 {
		t.Fatalf("idempotent 0-byte PATCH on completed failed: %d", patchDone.Code)
	}
	delDone := callDrive("DELETE", loc, cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	if delDone.Code != 409 {
		t.Fatalf("DELETE on completed should be 409, got %d", delDone.Code)
	}

	// 4. If-Match stale version returns 412, matching version overwrites.
	stale := callDrive("POST", "/api/upload/tus", cookieA, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "0",
		"If-Match":        "wrong-version",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "测试报告.bin", "parentId": ""}),
	})
	if stale.Code != 412 {
		t.Fatalf("expected 412 on stale If-Match, got %d %s", stale.Code, stale.Body.String())
	}
	matched := callDrive("POST", "/api/upload/tus", cookieA, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "0",
		"If-Match":        fileObj.s("versionId"),
		"Upload-Metadata": tusMeta(map[string]string{"filename": "测试报告.bin", "parentId": ""}),
	})
	if matched.Code != 201 || matched.Header().Get("Upload-File-Id") != fileID {
		t.Fatalf("matched If-Match failed: %d %v %s", matched.Code, matched.Header(), matched.Body.String())
	}

	// 5. Legacy JSON POST /api/v1/uploads + PATCH + POST /complete + replay.
	legData := []byte("legacy-v1-upload-body")
	legCreate := callDrive("POST", "/api/v1/uploads", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":"","name":"legacy.txt","size":%d}`, len(legData))), map[string]string{"Content-Type": "application/json"})
	if legCreate.Code != 200 {
		t.Fatalf("legacy create: %d %s", legCreate.Code, legCreate.Body.String())
	}
	legID := decodeJSON(t, legCreate).s("id")
	legPatch := callDrive("PATCH", "/api/v1/uploads/"+legID, cookieA, bytes.NewReader(legData), map[string]string{
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	if legPatch.Code != 204 || legPatch.Header().Get("Upload-File-Id") != "" {
		t.Fatalf("legacy patch: %d %v", legPatch.Code, legPatch.Header())
	}
	legComp1 := callDrive("POST", "/api/v1/uploads/"+legID+"/complete", cookieA, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"})
	legComp2 := callDrive("POST", "/api/v1/uploads/"+legID+"/complete", cookieA, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"})
	if legComp1.Code != 200 || legComp2.Code != 200 || decodeJSON(t, legComp1).s("id") != decodeJSON(t, legComp2).s("id") {
		t.Fatalf("legacy complete/idempotent failed: %d %d", legComp1.Code, legComp2.Code)
	}

	// 6. Cancel active upload -> 204, subsequent requests -> 410.
	c2 := callDrive("POST", "/api/upload/tus", cookieA, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "100",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "cancel.bin"}),
	})
	c2Loc := c2.Header().Get("Location")
	if del := callDrive("DELETE", c2Loc, cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"}); del.Code != 204 {
		t.Fatalf("DELETE active upload: %d", del.Code)
	}
	if gone := callDrive("HEAD", c2Loc, cookieA, nil, map[string]string{"Tus-Resumable": "1.0.0"}); gone.Code != 410 {
		t.Fatalf("HEAD cancelled upload: expected 410, got %d", gone.Code)
	}

	// 7. Permission revocation mid-upload blocks PATCH but still allows DELETE.
	mkFolder := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"collab"}`), map[string]string{"Content-Type": "application/json"})
	folderID := decodeJSON(t, mkFolder).s("id")
	d.rows("insert into shares(id,file,uid,permission) values('sh-1',$1,'u-b','write')", folderID)
	shUp := callDrive("POST", "/api/upload/tus", cookieB, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "64",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "shared-item.bin", "parentId": folderID}),
	})
	if shUp.Code != 201 {
		t.Fatalf("sharee upload create: %d %s", shUp.Code, shUp.Body.String())
	}
	shLoc := shUp.Header().Get("Location")
	d.rows("update shares set permission='read' where id='sh-1'")
	if blocked := callDrive("PATCH", shLoc, cookieB, bytes.NewReader(make([]byte, 64)), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	}); blocked.Code != 403 {
		t.Fatalf("expected 403 after downgrade to read, got %d", blocked.Code)
	}
	if cancelOwn := callDrive("DELETE", shLoc, cookieB, nil, map[string]string{"Tus-Resumable": "1.0.0"}); cancelOwn.Code != 204 {
		t.Fatalf("sharee must still be able to cancel own upload, got %d", cancelOwn.Code)
	}
}

func multipartBody(t *testing.T, parentId, filename string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("parentId", parentId); err != nil {
		t.Fatal(err)
	}
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

func TestSmallFilePackAndRangeDownload(t *testing.T) {
	root, d := setupDriveFixture(t)
	cookieA := seedUserSession(d, "pack-a", "user", 64<<20)

	// 1. Concurrent multipart small uploads go through batchUpload group commit.
	sampleA := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz")
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	zf, err := zw.Create("nested/readme.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zf.Write([]byte("packed-zip-member")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zipBytes := zipBuf.Bytes()

	var wg sync.WaitGroup
	recs := make([]*httptest.ResponseRecorder, 2)
	inputs := []struct {
		name string
		data []byte
	}{
		{"alpha.txt", sampleA},
		{"bundle.zip", zipBytes},
	}
	for i, in := range inputs {
		wg.Add(1)
		go func(idx int, name string, payload []byte) {
			defer wg.Done()
			body, ct := multipartBody(t, "", name, payload)
			recs[idx] = callDrive("POST", "/api/v1/files", cookieA, body, map[string]string{"Content-Type": ct})
		}(i, in.name, in.data)
	}
	wg.Wait()
	for i, rec := range recs {
		if rec.Code != 200 {
			t.Fatalf("batch item %d failed: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	alphaID := decodeJSON(t, recs[0]).s("id")
	zipID := decodeJSON(t, recs[1]).s("id")

	// Both files must be in pack_entries and share a valid pack.
	if got := d.one("select count(*) n from pack_entries").n("n"); got != 2 {
		t.Fatalf("expected 2 packed entries, got %d", got)
	}

	// 2. Full download & Range download (206 partial, suffix, 416) on packed blob.
	full := callDrive("GET", "/api/v1/files/"+alphaID+"/download", cookieA, nil, nil)
	if full.Code != 200 || !bytes.Equal(full.Body.Bytes(), sampleA) {
		t.Fatalf("full packed download failed: %d len=%d", full.Code, full.Body.Len())
	}
	rng := callDrive("GET", "/api/v1/files/"+alphaID+"/download", cookieA, nil, map[string]string{"Range": "bytes=10-25"})
	if rng.Code != 206 || !bytes.Equal(rng.Body.Bytes(), sampleA[10:26]) || !strings.HasPrefix(rng.Header().Get("Content-Range"), "bytes 10-25/") {
		t.Fatalf("range download failed: %d %q %v", rng.Code, rng.Body.String(), rng.Header())
	}
	suffix := callDrive("GET", "/api/v1/files/"+alphaID+"/download", cookieA, nil, map[string]string{"Range": "bytes=-8"})
	if suffix.Code != 206 || !bytes.Equal(suffix.Body.Bytes(), sampleA[len(sampleA)-8:]) {
		t.Fatalf("suffix range download failed: %d %q", suffix.Code, suffix.Body.String())
	}
	oob := callDrive("GET", "/api/v1/files/"+alphaID+"/download", cookieA, nil, map[string]string{"Range": "bytes=9999-10000"})
	if oob.Code != 416 {
		t.Fatalf("expected 416 on out-of-range, got %d", oob.Code)
	}

	// 3. Packed ZIP archive listing & member extraction.
	arch := callDrive("GET", "/api/v1/files/"+zipID+"/archive", cookieA, nil, nil)
	if arch.Code != 200 || !strings.Contains(arch.Body.String(), "nested/readme.txt") {
		t.Fatalf("packed archive list failed: %d %s", arch.Code, arch.Body.String())
	}
	member := callDrive("GET", "/api/v1/files/"+zipID+"/download?entry=nested/readme.txt", cookieA, nil, nil)
	if member.Code != 200 || member.Body.String() != "packed-zip-member" {
		t.Fatalf("packed archive entry download failed: %d %q", member.Code, member.Body.String())
	}

	// 4. Tus small upload populates packed_staging, and cleanStaging removes staging file cleanly.
	smallTus := []byte("small-tus-packed-file")
	stCreate := callDrive("POST", "/api/upload/tus", cookieA, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   strconv.Itoa(len(smallTus)),
		"Upload-Metadata": tusMeta(map[string]string{"filename": "small-tus.txt"}),
	})
	stLoc := stCreate.Header().Get("Location")
	stID := stLoc[strings.LastIndex(stLoc, "/")+1:]
	stPatch := callDrive("PATCH", stLoc, cookieA, bytes.NewReader(smallTus), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	stFileID := stPatch.Header().Get("Upload-File-Id")
	if stPatch.Code != 204 || stFileID == "" {
		t.Fatalf("small tus pack failed: %d %v", stPatch.Code, stPatch.Header())
	}
	d.cleanStaging()
	if _, err := os.Stat(filepath.Join(root, "postgres", "bulk", "default", stID)); !os.IsNotExist(err) {
		t.Fatalf("staging file was not cleaned: %v", err)
	}
	stDown := callDrive("GET", "/api/v1/files/"+stFileID+"/download", cookieA, nil, nil)
	if stDown.Code != 200 || !bytes.Equal(stDown.Body.Bytes(), smallTus) {
		t.Fatalf("download after cleanStaging failed: %d %q", stDown.Code, stDown.Body.String())
	}

	// 5. fsck verification passes on all packed blobs.
	for _, b := range d.rows("select id,pool,hash,size from blobs") {
		if !d.verifyBlob(b.s("pool"), b.s("id"), b.s("hash"), b.n("size")) {
			t.Fatalf("verifyBlob failed for healthy packed blob %s", b.s("id"))
		}
	}

	// 6. Corruption in pack file returns 500 corrupt (never leaks corrupted bytes).
	pe := d.one("select pe.pack,pe.start_pos,pe.length,b.id blob,b.hash from pack_entries pe join blobs b on b.id=pe.blob join versions v on v.blob=b.id where v.file=$1", alphaID)
	packPath := filepath.Join(root, "postgres", "bulk", "default", "packs", pe.s("pack"))
	pf, err := os.OpenFile(packPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	var orig [1]byte
	pos := pe.n("start_pos") + packHeaderSize
	if _, err := pf.ReadAt(orig[:], pos); err != nil {
		pf.Close()
		t.Fatal(err)
	}
	if _, err := pf.WriteAt([]byte{orig[0] ^ 0xff}, pos); err != nil {
		pf.Close()
		t.Fatal(err)
	}
	corrupt := callDrive("GET", "/api/v1/files/"+alphaID+"/download", cookieA, nil, nil)
	if corrupt.Code != 500 || !strings.Contains(corrupt.Body.String(), `"corrupt"`) {
		pf.Close()
		t.Fatalf("expected 500 corrupt on flipped pack byte, got %d %s", corrupt.Code, corrupt.Body.String())
	}
	if d.verifyBlob("default", pe.s("blob"), pe.s("hash"), pe.n("length")) {
		pf.Close()
		t.Fatal("verifyBlob accepted corrupted packed blob")
	}
	// Restore byte and verify deletion updates packs.dead (length + 64).
	if _, err := pf.WriteAt(orig[:], pos); err != nil {
		pf.Close()
		t.Fatal(err)
	}
	pf.Close()
	if del := callDrive("DELETE", "/api/v1/files/"+alphaID, cookieA, nil, nil); del.Code != 204 {
		t.Fatalf("soft delete failed: %d", del.Code)
	}
	if purge := callDrive("DELETE", "/api/v1/files/"+alphaID+"/purge", cookieA, nil, nil); purge.Code != 204 {
		t.Fatalf("purge failed: %d", purge.Code)
	}
	d.rows("delete from pack_entries where pool='default' and blob=$1", pe.s("blob"))
	dead := d.one("select dead from packs where id=$1", pe.s("pack")).n("dead")
	if dead != pe.n("length")+packHeaderSize {
		t.Fatalf("expected dead=%d, got %d", pe.n("length")+packHeaderSize, dead)
	}
}

func TestNodeEnrollmentAndRLS(t *testing.T) {
	_, d := setupDriveFixture(t)
	superCookie := seedUserSession(d, "admin-1", "superadmin", 64<<20)
	cookieA := seedUserSession(d, "rls-a", "user", 64<<20)
	cookieB := seedUserSession(d, "rls-b", "user", 64<<20)

	// 1. Node enrollment lifecycle.
	prevProfiles := profiles
	profiles = map[string]profile{
		"node1": {Driver: "node", URL: "https://127.0.0.1:9444/store", CA: "/ca.pem", Cert: "/c.pem", Key: "/k.pem", Approved: true},
	}
	t.Cleanup(func() { profiles = prevProfiles })

	issued := callDrive("POST", "/api/v1/admin/nodes", superCookie, strings.NewReader(`{"profile":"node1"}`), map[string]string{"Content-Type": "application/json"})
	if issued.Code != 200 {
		t.Fatalf("issue node code: %d %s", issued.Code, issued.Body.String())
	}
	im := decodeJSON(t, issued)
	enrollID, code := im.s("id"), im.s("code")
	if enrollID == "" || code == "" || im.s("status") != "issued" {
		t.Fatalf("unexpected issue payload: %v", im)
	}

	// Node submits one-time enrollment code without browser Origin or Cookie.
	fp := strings.Repeat("ab", 32)
	claimBody := fmt.Sprintf(`{"code":%q,"nodeId":"node-alpha","fingerprint":%q,"pin":"pin-1"}`, code, fp)
	claimed := callDrive("POST", "/api/v1/node-enrollment", "", strings.NewReader(claimBody), map[string]string{
		"Origin":       "",
		"Content-Type": "application/json",
	})
	if claimed.Code != 200 || decodeJSON(t, claimed).s("status") != "pending" {
		t.Fatalf("node claim failed: %d %s", claimed.Code, claimed.Body.String())
	}
	// Replay of one-time code must fail 403.
	replay := callDrive("POST", "/api/v1/node-enrollment", "", strings.NewReader(claimBody), map[string]string{
		"Origin":       "",
		"Content-Type": "application/json",
	})
	if replay.Code != 403 {
		t.Fatalf("expected 403 on code replay, got %d", replay.Code)
	}
	// Approve & revoke.
	approved := callDrive("POST", "/api/v1/admin/nodes/"+enrollID+"/approve", superCookie, strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"})
	if approved.Code != 200 || decodeJSON(t, approved).s("status") != "approved" {
		t.Fatalf("approve failed: %d %s", approved.Code, approved.Body.String())
	}
	if rev := callDrive("DELETE", "/api/v1/admin/nodes/"+enrollID, superCookie, nil, nil); rev.Code != 204 {
		t.Fatalf("revoke failed: %d", rev.Code)
	}

	// 2. Database RLS on GET /files and direct drive_browse role queries.
	privFolder := decodeJSON(t, callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"Private"}`), map[string]string{"Content-Type": "application/json"})).s("id")
	parentFolder := decodeJSON(t, callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"Work"}`), map[string]string{"Content-Type": "application/json"})).s("id")
	sharedSub := decodeJSON(t, callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":"SharedSub"}`, parentFolder)), map[string]string{"Content-Type": "application/json"})).s("id")
	body, ct := multipartBody(t, privFolder, "secret.txt", []byte("top-secret"))
	if rec := callDrive("POST", "/api/v1/files", cookieA, body, map[string]string{"Content-Type": ct}); rec.Code != 200 {
		t.Fatalf("upload secret: %d %s", rec.Code, rec.Body.String())
	}
	body2, ct2 := multipartBody(t, sharedSub, "visible.txt", []byte("shared-content"))
	if rec := callDrive("POST", "/api/v1/files", cookieA, body2, map[string]string{"Content-Type": ct2}); rec.Code != 200 {
		t.Fatalf("upload shared: %d %s", rec.Code, rec.Body.String())
	}
	d.rows("insert into shares(id,file,uid,permission) values('sh-rls',$1,'rls-b','read')", sharedSub)

	// User B browses shared root and subfolder through HTTP (enforced by restrictBrowse + RLS).
	shList := callDrive("GET", "/api/v1/files?view=shared", cookieB, nil, nil)
	if shList.Code != 200 || !strings.Contains(shList.Body.String(), "SharedSub") || strings.Contains(shList.Body.String(), "Private") {
		t.Fatalf("shared browse failed: %d %s", shList.Code, shList.Body.String())
	}
	subList := callDrive("GET", "/api/v1/files?parentId="+sharedSub, cookieB, nil, nil)
	if subList.Code != 200 || !strings.Contains(subList.Body.String(), "visible.txt") || strings.Contains(subList.Body.String(), "Work") {
		t.Fatalf("shared subfolder browse failed: %d %s", subList.Code, subList.Body.String())
	}

	// Direct SQL check under drive_browse without app WHERE filters proves DB-level RLS.
	d.rows("BEGIN")
	d.rows("set local role drive_browse")
	if n := d.one("select count(*) n from files").n("n"); n != 0 {
		t.Fatalf("missing visitor should see 0 files under RLS, saw %d", n)
	}
	if n := d.one("select count(*) n from tree").n("n"); n != 0 {
		t.Fatalf("missing visitor should see 0 tree rows under RLS, saw %d", n)
	}
	d.rows("select set_config('drive.visitor','user:rls-b',true)")
	seen := d.rows("select name from files order by name")
	if len(seen) != 2 || seen[0].s("name") != "SharedSub" || seen[1].s("name") != "visible.txt" {
		t.Fatalf("unexpected RLS rows for rls-b: %v", seen)
	}
	// Column-level privilege check: drive_browse cannot read users.password.
	d.rows("savepoint pw_check")
	denied := false
	func() {
		defer func() {
			if recover() != nil {
				denied = true
			}
		}()
		d.rows("select password from users")
	}()
	d.rows("rollback to savepoint pw_check")
	if !denied {
		t.Fatal("drive_browse must not be able to read users.password")
	}
	d.rows("ROLLBACK")

	// After transaction end, empty drive.visitor must also fail closed under RLS (ADR 0010 §6.2).
	d.rows("BEGIN")
	d.rows("set local role drive_browse")
	if n := d.one("select count(*) n from files").n("n"); n != 0 {
		t.Fatalf("empty visitor after rollback should see 0 files under RLS, saw %d", n)
	}
	d.rows("ROLLBACK")

	// Trashing unshared ancestor hides shared subfolder from User B immediately.
	if tr := callDrive("DELETE", "/api/v1/files/"+parentFolder, cookieA, nil, nil); tr.Code != 204 {
		t.Fatalf("trash parent: %d", tr.Code)
	}
	if hidden := callDrive("GET", "/api/v1/files?parentId="+sharedSub, cookieB, nil, nil); hidden.Code != 404 {
		t.Fatalf("expected 404 after ancestor trashed, got %d %s", hidden.Code, hidden.Body.String())
	}
}
