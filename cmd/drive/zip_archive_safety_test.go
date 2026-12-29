// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestDoc06Doc07ZipArchiveTraversalAndCompressionRatioBomb(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookie := seedUserSession(d, "doc07-user", "user", 32<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	writeEntry := func(name string, method uint16, payload []byte) {
		t.Helper()
		hdr := &zip.FileHeader{Name: name, Method: method}
		hdr.SetMode(0644)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create zip header %s: %v", name, err)
		}
		if _, err := w.Write(payload); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	writeEntry("nested/ok.txt", zip.Store, []byte("safe-entry-body"))
	writeEntry("../escape.txt", zip.Store, []byte("traversal-must-not-appear"))
	writeEntry("/abs.txt", zip.Store, []byte("abs-must-not-appear"))
	// 2 MiB of zeros compresses via Deflate to ~2 KiB (~1000:1 > 100:1 ratio limit in preview.go).
	writeEntry("bomb.bin", zip.Deflate, make([]byte, 2<<20))
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	body, ct := multipartBody(t, "", "safety.zip", zbuf.Bytes())
	up := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
	if up.Code != 200 {
		t.Fatalf("upload safety.zip expected 200, got %d %s", up.Code, up.Body.String())
	}
	fid := decodeJSON(t, up).s("id")

	// DOC-06.2: archive listing exposes valid entries and omits traversal / absolute paths.
	arch := callDrive("GET", "/api/v1/files/"+fid+"/archive", cookie, nil, nil)
	if arch.Code != 200 {
		t.Fatalf("archive list expected 200, got %d %s", arch.Code, arch.Body.String())
	}
	seen := map[string]bool{}
	items, _ := decodeJSON(t, arch)["items"].([]any)
	for _, raw := range items {
		if m, ok := raw.(map[string]any); ok {
			if name, ok := m["name"].(string); ok {
				seen[name] = true
			}
		}
	}
	if !seen["nested/ok.txt"] || !seen["bomb.bin"] {
		t.Fatalf("expected valid entries in archive list, got %v", seen)
	}
	if seen["../escape.txt"] || seen["/abs.txt"] {
		t.Fatalf("unsafe traversal or absolute entry leaked into archive list: %v", seen)
	}

	// Normal member extraction works.
	okDown := callDrive("GET", "/api/v1/files/"+fid+"/download?entry="+url.QueryEscape("nested/ok.txt"), cookie, nil, nil)
	if okDown.Code != 200 || okDown.Body.String() != "safe-entry-body" {
		t.Fatalf("valid member download expected 200 safe-entry-body, got %d %q", okDown.Code, okDown.Body.String())
	}

	// Traversal member cannot be extracted.
	escDown := callDrive("GET", "/api/v1/files/"+fid+"/download?entry="+url.QueryEscape("../escape.txt"), cookie, nil, nil)
	if escDown.Code != 404 {
		t.Fatalf("traversal entry extraction expected 404, got %d %s", escDown.Code, escDown.Body.String())
	}

	// DOC-07.1: compression ratio > 100:1 bomb is rejected with HTTP 400.
	bombDown := callDrive("GET", "/api/v1/files/"+fid+"/download?entry=bomb.bin", cookie, nil, nil)
	if bombDown.Code != 400 {
		t.Fatalf("compression-ratio bomb entry expected 400, got %d (%d bytes)", bombDown.Code, bombDown.Body.Len())
	}

	// DOC-07.2: public link single-entry extraction is always forbidden (403), even when previewOnly=false.
	lnk := callDrive("POST", "/api/v1/links", cookie, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"previewOnly":false}`, fid)), jsonHdr)
	if lnk.Code != 200 {
		t.Fatalf("create public link expected 200, got %d %s", lnk.Code, lnk.Body.String())
	}
	tok := decodeJSON(t, lnk).s("token")
	pubEntry := callDrive("GET", "/api/v1/public/"+tok+"/download?entry="+url.QueryEscape("nested/ok.txt"), "", nil, nil)
	if pubEntry.Code != 403 {
		t.Fatalf("public ZIP single-entry extraction expected 403, got %d %s", pubEntry.Code, pubEntry.Body.String())
	}
}
