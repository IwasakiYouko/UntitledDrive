// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestFolderConflictSuggestionAndServerErrorRequestID(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookie := seedUserSession(d, "u-f2-u12", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. FILE-02: duplicate folder creation returns 409 conflict with suggestedName "Work (1)", then "Work (2)".
	r1 := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(`{"parentId":"","name":"Work"}`), jsonHdr)
	if r1.Code != 200 {
		t.Fatalf("create Work expected 200, got %d %s", r1.Code, r1.Body.String())
	}
	dup1 := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(`{"parentId":"","name":"Work"}`), jsonHdr)
	if dup1.Code != 409 {
		t.Fatalf("duplicate Work expected 409, got %d %s", dup1.Code, dup1.Body.String())
	}
	dup1JSON := decodeJSON(t, dup1)
	if dup1JSON.s("code") != "conflict" || dup1JSON.s("suggestedName") != "Work (1)" {
		t.Fatalf("duplicate Work expected suggestedName='Work (1)', got %v", dup1JSON)
	}
	if r2 := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(`{"parentId":"","name":"Work (1)"}`), jsonHdr); r2.Code != 200 {
		t.Fatalf("create suggested 'Work (1)' expected 200, got %d %s", r2.Code, r2.Body.String())
	}
	dup2 := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(`{"parentId":"","name":"Work"}`), jsonHdr)
	if dup2.Code != 409 || decodeJSON(t, dup2).s("suggestedName") != "Work (2)" {
		t.Fatalf("second duplicate Work expected suggestedName='Work (2)', got %d %s", dup2.Code, dup2.Body.String())
	}

	// 2. FILE-02.1: two concurrent requests creating the same folder name succeed exactly once and return 409 for the other.
	start := make(chan struct{})
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(`{"parentId":"","name":"ConcurrentDir"}`), jsonHdr)
			codes[idx] = rec.Code
		}(i)
	}
	close(start)
	wg.Wait()
	okCnt, conflictCnt := 0, 0
	for _, code := range codes {
		if code == 200 {
			okCnt++
		} else if code == 409 {
			conflictCnt++
		}
	}
	if okCnt != 1 || conflictCnt != 1 {
		t.Fatalf("FILE-02.1 concurrent same-name mkdir expected [200,409], got %v", codes)
	}

	// 3. UI-12.1: 500 error includes traceable requestId & X-Request-Id header without leaking internal paths or stack traces.
	prevHook := searchBatchHook
	searchBatchHook = func(c *request, batchIdx int, collected int) {
		panic(fmt.Errorf("internal secret path /var/lib/drive/private.db failed"))
	}
	defer func() { searchBatchHook = prevHook }()
	rec500 := callDrive("GET", "/api/v1/files?q=Work", cookie, nil, nil)
	if rec500.Code != 500 {
		t.Fatalf("unexpected panic recovery expected 500, got %d %s", rec500.Code, rec500.Body.String())
	}
	bodyStr := rec500.Body.String()
	if strings.Contains(bodyStr, "/var/lib/drive") || strings.Contains(bodyStr, "private.db") || strings.Contains(bodyStr, "goroutine") {
		t.Fatalf("500 response leaked internal details: %s", bodyStr)
	}
	res500 := decodeJSON(t, rec500)
	reqID := res500.s("requestId")
	if res500.s("code") != "server" || reqID == "" || rec500.Header().Get("X-Request-Id") != reqID {
		t.Fatalf("500 response missing matching requestId / X-Request-Id: body=%v hdr=%q", res500, rec500.Header().Get("X-Request-Id"))
	}
}
