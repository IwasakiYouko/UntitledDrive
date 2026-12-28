// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFileListCursorHandoffAndReconnectCatchUp(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	srv := httptest.NewServer(http.HandlerFunc(serve))
	defer srv.Close()
	t.Setenv("DRIVE_ORIGIN", srv.URL)

	cookieA := seedUserSession(d, "sync-a", "user", 64<<20)
	cookieB := seedUserSession(d, "sync-b", "user", 64<<20)
	d.rows("update users set email='sync-a@example.test',verified=true where id='sync-a'")
	d.rows("update users set email='sync-b@example.test',verified=true where id='sync-b'")
	d.rows("delete from changes")

	uploadText := func(cookie, parentID, name, body string) string {
		t.Helper()
		bodyBuf, ct := multipartBody(t, parentID, name, []byte(body))
		rec := callDrive("POST", "/api/v1/files", cookie, bodyBuf, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %q expected 200, got %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	// 1. User B creates private file first; user A's initial GET /files under RLS must still report changeCursor="0".
	_ = uploadText(cookieB, "", "b-private.txt", "secret-b")
	initA := decodeJSON(t, callDrive("GET", "/api/v1/files", cookieA, nil, nil))
	if initA.s("changeCursor") != "0" {
		t.Fatalf("new user A initial GET /files expected changeCursor=0 despite B changes, got %q", initA.s("changeCursor"))
	}

	// 2. Initial fetch <-> SSE subscription gap: mutations (create, rename, delete) happen after GET /files(changeCursor=0)
	// and before SSE connects, with ZERO subsequent events after SSE opens.
	seedDeleteID := uploadText(cookieA, "", "drop-me.txt", "gone-soon")
	fileA1ID := uploadText(cookieA, "", "before-rename.txt", "hello-v1")
	if r := callDrive("PATCH", "/api/v1/files/"+fileA1ID, cookieA, strings.NewReader(`{"name":"after-rename.txt"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("rename before SSE expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/files/"+seedDeleteID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("delete before SSE expected 204, got %d %s", r.Code, r.Body.String())
	}

	// Client opens SSE passing explicit afterChange=0 from initial GET /files changeCursor.
	chA1, _, cancelA1 := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1&afterChange=0", cookieA, "")
	readyA1, ok := readSSEFrame(t, chA1, 3*time.Second)
	if !ok || readyA1.event != "ready" {
		cancelA1()
		t.Fatalf("expected ready on handoff stream, got ok=%v frame=%+v", ok, readyA1)
	}
	rA1 := M(decode([]byte(readyA1.data)).(map[string]any))
	if !rA1.b("changesMissed") || rA1.b("changesResync") || rA1.s("latestChangeId") == "0" {
		cancelA1()
		t.Fatalf("expected changesMissed=true changesResync=false with positive latestChangeId on afterChange=0 handoff, got %v", rA1)
	}
	delta1 := decodeJSON(t, callDrive("GET", "/api/v1/changes?after=0", cookieA, nil, nil))
	if delta1.b("resync") || len(delta1["items"].([]any)) != 4 {
		cancelA1()
		t.Fatalf("expected 4 delta items (2 creates, 1 rename, 1 delete) for A, got %v", delta1)
	}
	cursor1 := delta1.s("cursor")
	if cursor1 != rA1.s("latestChangeId") {
		cancelA1()
		t.Fatalf("cursor mismatch: changes=%q ready=%q", cursor1, rA1.s("latestChangeId"))
	}

	// Unrelated user B's GET /files changeCursor remains isolated from A's private edits.
	listB := decodeJSON(t, callDrive("GET", "/api/v1/files", cookieB, nil, nil))
	bCurBefore, err := strconv.ParseInt(listB.s("changeCursor"), 10, 64)
	if err != nil || bCurBefore <= 0 {
		cancelA1()
		t.Fatalf("expected positive changeCursor for B, got %q", listB.s("changeCursor"))
	}
	aCur1, _ := strconv.ParseInt(cursor1, 10, 64)
	if bCurBefore >= aCur1 {
		cancelA1()
		t.Fatalf("B changeCursor (%d) must not include A private mutations (%d)", bCurBefore, aCur1)
	}

	// 3. Brief disconnect -> create + rename + delete on another device -> complete silence -> reconnect catch-up.
	cancelA1()
	time.Sleep(50 * time.Millisecond)

	createdOfflineID := uploadText(cookieA, "", "offline-added.txt", "offline-body")
	if r := callDrive("PATCH", "/api/v1/files/"+createdOfflineID, cookieA, strings.NewReader(`{"name":"offline-renamed.txt"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("offline rename expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/files/"+fileA1ID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("offline delete expected 204, got %d %s", r.Code, r.Body.String())
	}
	// No further events occur after the last offline mutation.

	chA2, _, cancelA2 := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1&afterChange="+url.QueryEscape(cursor1), cookieA, "")
	readyA2, ok := readSSEFrame(t, chA2, 3*time.Second)
	if !ok || readyA2.event != "ready" {
		cancelA2()
		t.Fatalf("expected ready on reconnect stream, got ok=%v frame=%+v", ok, readyA2)
	}
	rA2 := M(decode([]byte(readyA2.data)).(map[string]any))
	if !rA2.b("changesMissed") || rA2.b("changesResync") {
		cancelA2()
		t.Fatalf("expected changesMissed=true changesResync=false after offline mutations + silence, got %v", rA2)
	}
	delta2 := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(cursor1), cookieA, nil, nil))
	items2 := delta2["items"].([]any)
	if delta2.b("resync") || len(items2) != 3 {
		cancelA2()
		t.Fatalf("expected 3 offline delta items (create/edit/delete), got %v", delta2)
	}
	wantActs := []string{"create", "edit", "delete"}
	prevID := int64(0)
	for i, raw := range items2 {
		it := M(raw.(map[string]any))
		cid, err := strconv.ParseInt(it.s("id"), 10, 64)
		if err != nil || cid <= prevID {
			cancelA2()
			t.Fatalf("delta item %d id not strictly increasing: %v", i, it)
		}
		prevID = cid
		if it.s("action") != wantActs[i] {
			cancelA2()
			t.Fatalf("delta item %d expected action=%s, got %v", i, wantActs[i], it)
		}
	}
	cursor2 := delta2.s("cursor")
	if cursor2 != rA2.s("latestChangeId") {
		cancelA2()
		t.Fatalf("reconnect cursor mismatch: changes=%q ready=%q", cursor2, rA2.s("latestChangeId"))
	}

	// Authoritative GET /files reflects offline add, rename, and delete, and returns matching changeCursor.
	listA2 := decodeJSON(t, callDrive("GET", "/api/v1/files", cookieA, nil, nil))
	if listA2.s("changeCursor") != cursor2 {
		cancelA2()
		t.Fatalf("GET /files changeCursor=%q want %q", listA2.s("changeCursor"), cursor2)
	}
	namesA2 := map[string]bool{}
	for _, raw := range listA2["items"].([]any) {
		namesA2[M(raw.(map[string]any)).s("name")] = true
	}
	if !namesA2["offline-renamed.txt"] || namesA2["offline-added.txt"] || namesA2["after-rename.txt"] || namesA2["drop-me.txt"] {
		cancelA2()
		t.Fatalf("unexpected post-reconnect file list for A: %v", namesA2)
	}

	// 4. Reconnect with ZERO changes since cursor2 must NOT trigger redundant catch-up.
	cancelA2()
	time.Sleep(50 * time.Millisecond)

	chA3, _, cancelA3 := startSSEClient(t, srv.URL, "/api/v1/notifications/stream?files=1&afterChange="+url.QueryEscape(cursor2), cookieA, "")
	readyA3, ok := readSSEFrame(t, chA3, 3*time.Second)
	if !ok || readyA3.event != "ready" {
		cancelA3()
		t.Fatalf("expected ready on unchanged reconnect, got ok=%v frame=%+v", ok, readyA3)
	}
	rA3 := M(decode([]byte(readyA3.data)).(map[string]any))
	if rA3.b("changesMissed") || rA3.b("changesResync") || rA3.s("latestChangeId") != cursor2 {
		cancelA3()
		t.Fatalf("unchanged reconnect expected changesMissed=false latestChangeId=%s, got %v", cursor2, rA3)
	}
	delta3 := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(cursor2), cookieA, nil, nil))
	if delta3.b("resync") || len(delta3["items"].([]any)) != 0 {
		cancelA3()
		t.Fatalf("unchanged /changes expected empty items, got %v", delta3)
	}

	// 5. Shared folder mutation advances sharee B's GET /files changeCursor under RLS.
	shFolder := decodeJSON(t, callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"sync-shared"}`), jsonHdr)).s("id")
	if r := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"sync-b@example.test","permission":"read"}`, shFolder)), jsonHdr); r.Code != 200 {
		cancelA3()
		t.Fatalf("share folder expected 200, got %d %s", r.Code, r.Body.String())
	}
	_ = uploadText(cookieA, shFolder, "shared-note.txt", "for-b")
	listBAfter := decodeJSON(t, callDrive("GET", "/api/v1/files?view=shared", cookieB, nil, nil))
	bCurAfter, err := strconv.ParseInt(listBAfter.s("changeCursor"), 10, 64)
	if err != nil || bCurAfter <= bCurBefore {
		cancelA3()
		t.Fatalf("expected B changeCursor to advance after shared mutation: before=%d after=%q", bCurBefore, listBAfter.s("changeCursor"))
	}

	// 6. Short burst of 5 consecutive small uploads into one folder under SSE backpressure coalesces
	// without losing the last upload's cursor, and GET /files changeCursor aligns with latestChangeId.
	burstDir := decodeJSON(t, callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"burst-uploads"}`), jsonHdr)).s("id")
	beforeBurstCur := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(burstDir), cookieA, nil, nil)).s("changeCursor")
	// Drain earlier frames on chA3 deterministically until latestChangeId reaches beforeBurstCur before arming the burst hook.
	for {
		ev, ok := readSSEFrame(t, chA3, 3*time.Second)
		if !ok {
			cancelA3()
			t.Fatalf("timed out draining chA3 up to beforeBurstCur=%q", beforeBurstCur)
		}
		if ev.event == "files" && M(decode([]byte(ev.data)).(map[string]any)).s("latestChangeId") == beforeBurstCur {
			break
		}
	}

	enteredBurst := make(chan struct{})
	releaseBurst := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unlockBurst := func() { releaseOnce.Do(func() { close(releaseBurst) }) }
	defer unlockBurst()
	notifStreamWriteHookMu.Lock()
	notifStreamWriteHook = func(sub *notifSubscriber, ev notifEvent) {
		if sub.uid != "sync-a" || ev.event != "files" {
			return
		}
		entered := false
		enterOnce.Do(func() {
			entered = true
			close(enteredBurst)
		})
		if entered {
			<-releaseBurst
		}
	}
	notifStreamWriteHookMu.Unlock()
	defer func() {
		notifStreamWriteHookMu.Lock()
		notifStreamWriteHook = nil
		notifStreamWriteHookMu.Unlock()
	}()

	// Upload #1 enters SSE write hook; Uploads #2..#5 commit while the writer is busy and coalesce into 1 frame.
	_ = uploadText(cookieA, burstDir, "burst-1.txt", "u1")
	select {
	case <-enteredBurst:
	case <-time.After(3 * time.Second):
		cancelA3()
		t.Fatal("timed out waiting for SSE writer hook on burst upload #1")
	}
	for i := 2; i <= 5; i++ {
		_ = uploadText(cookieA, burstDir, fmt.Sprintf("burst-%d.txt", i), fmt.Sprintf("u%d", i))
	}
	unlockBurst()

	ev1, ok := readSSEFrame(t, chA3, 3*time.Second)
	if !ok || ev1.event != "files" {
		cancelA3()
		t.Fatalf("expected files event for burst upload #1, got ok=%v frame=%+v", ok, ev1)
	}
	evCoalesced, ok := readSSEFrame(t, chA3, 3*time.Second)
	if !ok || evCoalesced.event != "files" {
		cancelA3()
		t.Fatalf("expected coalesced files event for burst uploads #2..#5, got ok=%v frame=%+v", ok, evCoalesced)
	}
	evMap := M(decode([]byte(evCoalesced.data)).(map[string]any))
	if evMap.n("coalesced") != 4 {
		cancelA3()
		t.Fatalf("expected coalesced=4 for uploads #2..#5, got %v", evMap)
	}
	lastBurstCur := evMap.s("latestChangeId")
	if lastBurstCur == "" || lastBurstCur == beforeBurstCur {
		cancelA3()
		t.Fatalf("expected advanced latestChangeId for burst tail, got %q (before=%q)", lastBurstCur, beforeBurstCur)
	}
	if extra, got := readSSEFrame(t, chA3, 150*time.Millisecond); got {
		cancelA3()
		t.Fatalf("burst uploads emitted unexpected extra SSE frame: %+v", extra)
	}
	burstList := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+url.QueryEscape(burstDir)+"&limit=200", cookieA, nil, nil))
	if burstList.s("changeCursor") != lastBurstCur {
		cancelA3()
		t.Fatalf("GET /files changeCursor=%q want latestChangeId=%q", burstList.s("changeCursor"), lastBurstCur)
	}
	burstNames := map[string]bool{}
	for _, raw := range burstList["items"].([]any) {
		burstNames[M(raw.(map[string]any)).s("name")] = true
	}
	for i := 1; i <= 5; i++ {
		if !burstNames[fmt.Sprintf("burst-%d.txt", i)] {
			cancelA3()
			t.Fatalf("missing burst-%d.txt after coalesced refresh: %v", i, burstNames)
		}
	}
	burstDelta := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(beforeBurstCur), cookieA, nil, nil))
	if burstDelta.b("resync") || len(burstDelta["items"].([]any)) != 5 || burstDelta.s("cursor") != lastBurstCur {
		cancelA3()
		t.Fatalf("expected 5 ordered upload changes ending at %q, got %v", lastBurstCur, burstDelta)
	}
	afterTailDelta := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+url.QueryEscape(lastBurstCur), cookieA, nil, nil))
	if afterTailDelta.b("resync") || len(afterTailDelta["items"].([]any)) != 0 {
		cancelA3()
		t.Fatalf("expected zero leftover changes after lastBurstCur=%q, got %v", lastBurstCur, afterTailDelta)
	}

	// 7. Unsubscribe cleanup leaves zero active subscribers for sync-a and zero held slots.
	cancelA3()
	deadline := time.Now().Add(2 * time.Second)
	for {
		notifHub.mu.Lock()
		rem := len(notifHub.byUser["sync-a"])
		notifHub.mu.Unlock()
		if rem == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected sync-a SSE subscriber cleanup to reach 0, still %d", rem)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(slots) != 0 {
		t.Fatalf("expected 0 held slots after SSE cleanup, got %d", len(slots))
	}
}
