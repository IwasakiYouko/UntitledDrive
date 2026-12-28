// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestSpaceAnalysisTop20TruncationAndOrderingWith21Items verifies B1.20 FILE-12 / UI-15
// Top-20 truncation and deterministic descending order across folders, largestFiles, and
// topVersionedFiles using a lightweight 21-item dataset inserted in non-monotonic order,
// while ensuring aggregate quota totals, categories, and groups still cover all 21 items
// and excluding empty, trashed, and other-owner shared items.
func TestSpaceAnalysisTop20TruncationAndOrderingWith21Items(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "sp20-a", "user", 64<<20)
	cookieB := seedUserSession(d, "sp20-b", "user", 64<<20)
	d.rows("update users set display_name='空间甲',email='sp20-a@example.test',verified=true where id='sp20-a'")
	d.rows("update users set display_name='空间乙',email='sp20-b@example.test',verified=true where id='sp20-b'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	type uploadJob struct {
		cookie   string
		parentID string
		name     string
		data     []byte
		conflict string
	}
	runUploadBatch := func(jobs []uploadJob) {
		t.Helper()
		// Keep in-flight requests strictly below serve()'s cap(slots)=16 so smallBatcher
		// coalesces each wave without triggering 503 busy rejections.
		const maxWave = 12
		type prepared struct {
			cookie string
			target string
			body   *bytes.Buffer
			ct     string
			job    uploadJob
		}
		var errs []string
		for start := 0; start < len(jobs); start += maxWave {
			end := start + maxWave
			if end > len(jobs) {
				end = len(jobs)
			}
			wave := jobs[start:end]
			prepped := make([]prepared, len(wave))
			for idx, j := range wave {
				body, ct := multipartBody(t, j.parentID, j.name, j.data)
				target := "/api/v1/files"
				if j.conflict != "" {
					target += "?conflict=" + j.conflict
				}
				prepped[idx] = prepared{cookie: j.cookie, target: target, body: body, ct: ct, job: j}
			}
			recs := make([]*httptest.ResponseRecorder, len(prepped))
			panics := make([]string, len(prepped))
			var wg sync.WaitGroup
			for idx := range prepped {
				wg.Add(1)
				go func(k int) {
					defer wg.Done()
					defer func() {
						if v := recover(); v != nil {
							panics[k] = fmt.Sprint(v)
						}
					}()
					p := prepped[k]
					recs[k] = callDrive("POST", p.target, p.cookie, p.body, map[string]string{"Content-Type": p.ct})
				}(idx)
			}
			wg.Wait()
			for idx := range prepped {
				j := prepped[idx].job
				if panics[idx] != "" {
					errs = append(errs, fmt.Sprintf("upload %s (%s) panicked: %s", j.name, j.conflict, panics[idx]))
					continue
				}
				rec := recs[idx]
				if rec == nil {
					errs = append(errs, fmt.Sprintf("upload %s (%s) returned nil response", j.name, j.conflict))
					continue
				}
				if rec.Code != 200 {
					errs = append(errs, fmt.Sprintf("upload %s (%s) failed: %d %s", j.name, j.conflict, rec.Code, rec.Body.String()))
				}
			}
		}
		if len(errs) > 0 {
			t.Fatalf("upload batch errors (%d): %s", len(errs), strings.Join(errs, "; "))
		}
	}

	// Create 21 folders and 21 versioned files in scrambled order (11..21, then 1..10)
	// so database insertion order does not match descending size order.
	order := make([]int, 0, 21)
	for i := 11; i <= 21; i++ {
		order = append(order, i)
	}
	for i := 1; i <= 10; i++ {
		order = append(order, i)
	}
	dirIDs := make(map[int]string, 21)
	v1Jobs := make([]uploadJob, 0, 23)
	v2Jobs := make([]uploadJob, 0, 21)
	for _, i := range order {
		dName := fmt.Sprintf("dir-%02d", i)
		fName := fmt.Sprintf("f-%02d.txt", i)
		did := mkdir(cookieA, "", dName)
		dirIDs[i] = did
		// v1 (historical version): 50*i bytes; v2 (active version): 100*i bytes.
		v1Jobs = append(v1Jobs, uploadJob{cookie: cookieA, parentID: did, name: fName, data: bytes.Repeat([]byte("v"), 50*i)})
		v2Jobs = append(v2Jobs, uploadJob{cookie: cookieA, parentID: did, name: fName, data: bytes.Repeat([]byte("a"), 100*i), conflict: "overwrite"})
	}

	// Control items that must NOT enter User A's Top-20 rankings:
	// 1) Empty 0-byte folder; 2) Trashed large folder (5000 B); 3) User B's large folder (6000 B) shared read-only with A.
	_ = mkdir(cookieA, "", "empty-dir")
	trashedDir := mkdir(cookieA, "", "trashed-huge")
	otherDir := mkdir(cookieB, "", "other-huge")
	v1Jobs = append(v1Jobs,
		uploadJob{cookie: cookieA, parentID: trashedDir, name: "huge-trash.bin", data: bytes.Repeat([]byte("t"), 5000)},
		uploadJob{cookie: cookieB, parentID: otherDir, name: "other-huge.bin", data: bytes.Repeat([]byte("o"), 6000)},
	)
	// Coalesce independent v1 uploads and independent v2 overwrites through production smallBatcher
	// so all 21 folders, 21 versioned files, and control items keep exact HTTP/pack durability semantics
	// without 44 sequential single-item fsync stalls.
	runUploadBatch(v1Jobs)
	runUploadBatch(v2Jobs)
	if r := callDrive("DELETE", "/api/v1/files/"+trashedDir, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("soft-delete trashed-huge failed: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/shares", cookieB, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"sp20-a@example.test","permission":"read"}`, otherDir)), jsonHdr); r.Code != 200 {
		t.Fatalf("share other-huge to A failed: %d %s", r.Code, r.Body.String())
	}

	assertRankingRange := func(sp M, topIdx int) {
		t.Helper()
		if sp.s("foldersSource") != "incremental" {
			t.Fatalf("expected foldersSource=incremental, got %q", sp.s("foldersSource"))
		}
		folders := sp["folders"].([]any)
		largest := sp["largestFiles"].([]any)
		topVer := sp["topVersionedFiles"].([]any)
		if len(folders) != 20 {
			t.Fatalf("folders expected exact Top-20 truncation (len=20), got %d", len(folders))
		}
		if len(largest) != 20 {
			t.Fatalf("largestFiles expected exact Top-20 truncation (len=20), got %d", len(largest))
		}
		if len(topVer) != 20 {
			t.Fatalf("topVersionedFiles expected exact Top-20 truncation (len=20), got %d", len(topVer))
		}
		for k := 0; k < 20; k++ {
			idx := topIdx - k
			wantDir := fmt.Sprintf("dir-%02d", idx)
			wantFile := fmt.Sprintf("f-%02d.txt", idx)
			wantPath := wantDir + "/" + wantFile
			wantActive := int64(100 * idx)
			wantHist := int64(50 * idx)

			fm := M(folders[k].(map[string]any))
			if fm.s("name") != wantDir || fm.s("path") != wantDir || fm.n("size") != wantActive || fm.n("fileCount") != 1 {
				t.Fatalf("folders[%d] mismatch: got %v want name/path=%s size=%d fileCount=1", k, fm, wantDir, wantActive)
			}
			lm := M(largest[k].(map[string]any))
			if lm.s("name") != wantFile || lm.s("path") != wantPath || lm.n("size") != wantActive || lm.n("versionCount") != 2 || lm.n("versionsBytes") != wantHist {
				t.Fatalf("largestFiles[%d] mismatch: got %v want path=%s size=%d ver=2/%d", k, lm, wantPath, wantActive, wantHist)
			}
			vm := M(topVer[k].(map[string]any))
			if vm.s("name") != wantFile || vm.s("path") != wantPath || vm.n("versionCount") != 2 || vm.n("versionsBytes") != wantHist {
				t.Fatalf("topVersionedFiles[%d] mismatch: got %v want path=%s ver=2/%d", k, vm, wantPath, wantHist)
			}
		}
	}

	// 1. With 21 active items, Top-20 lists return indices 21..2 in strictly descending order (excluding #21 = dir-01/f-01.txt),
	// while aggregate totals, categories, and extension groups still account for all 21 items.
	sp1Rec := callDrive("GET", "/api/v1/space", cookieA, nil, nil)
	if sp1Rec.Code != 200 {
		t.Fatalf("GET /space (21 items) failed: %d %s", sp1Rec.Code, sp1Rec.Body.String())
	}
	sp1 := decodeJSON(t, sp1Rec)
	const (
		wantActive1   int64 = 23100 // sum(100*i, i=1..21)
		wantVersions1 int64 = 11550 // sum(50*i, i=1..21)
		wantTrash1    int64 = 5000
		wantUsed1     int64 = wantActive1 + wantVersions1 + wantTrash1
	)
	if sp1.n("active") != wantActive1 || sp1.n("versions") != wantVersions1 || sp1.n("trash") != wantTrash1 || sp1.n("used") != wantUsed1 {
		t.Fatalf("21-item totals mismatch: got active=%d versions=%d trash=%d used=%d; want %d/%d/%d/%d",
			sp1.n("active"), sp1.n("versions"), sp1.n("trash"), sp1.n("used"),
			wantActive1, wantVersions1, wantTrash1, wantUsed1)
	}
	if meUsed := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieA, nil, nil)).n("used"); meUsed != wantUsed1 {
		t.Fatalf("GET /me used=%d must match GET /space used=%d", meUsed, wantUsed1)
	}
	var catTotal, catCount int64
	for _, raw := range sp1["categories"].([]any) {
		cm := M(raw.(map[string]any))
		catTotal += cm.n("size")
		catCount += cm.n("count")
	}
	if catTotal != wantActive1 || catCount != 21 {
		t.Fatalf("categories must cover all 21 active items: got size=%d count=%d want %d/21", catTotal, catCount, wantActive1)
	}
	groups := sp1["groups"].([]any)
	if len(groups) != 1 || M(groups[0].(map[string]any)).s("extension") != "txt" || M(groups[0].(map[string]any)).n("size") != wantActive1 || M(groups[0].(map[string]any)).n("count") != 21 {
		t.Fatalf("groups must cover all 21 .txt files without truncation: got %v", groups)
	}
	assertRankingRange(sp1, 21)

	// 2. Soft-deleting the #1 item (dir-21, 2100 B active + 1050 B historical) immediately promotes
	// the previously excluded 21st item (dir-01 / f-01.txt) into slot #20 while keeping len=20 and exact order 20..1.
	if r := callDrive("DELETE", "/api/v1/files/"+dirIDs[21], cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("soft-delete dir-21 failed: %d %s", r.Code, r.Body.String())
	}
	sp2Rec := callDrive("GET", "/api/v1/space", cookieA, nil, nil)
	if sp2Rec.Code != 200 {
		t.Fatalf("GET /space after deleting dir-21 failed: %d %s", sp2Rec.Code, sp2Rec.Body.String())
	}
	sp2 := decodeJSON(t, sp2Rec)
	if sp2.n("active") != wantActive1-2100 || sp2.n("versions") != wantVersions1-1050 || sp2.n("trash") != wantTrash1+3150 || sp2.n("used") != wantUsed1 {
		t.Fatalf("totals after soft-deleting dir-21 mismatch: active=%d versions=%d trash=%d used=%d",
			sp2.n("active"), sp2.n("versions"), sp2.n("trash"), sp2.n("used"))
	}
	assertRankingRange(sp2, 20)
}
