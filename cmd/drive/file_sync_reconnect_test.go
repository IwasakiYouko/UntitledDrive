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

func TestChangesConcurrentRetentionCleanupSnapshotConsistency(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	cookieA := seedUserSession(d, "prune-a", "user", 64<<20)
	cookieB := seedUserSession(d, "prune-b", "user", 64<<20)
	d.rows("update users set email='prune-a@example.test',verified=true where id='prune-a'")
	d.rows("update users set email='prune-b@example.test',verified=true where id='prune-b'")

	uploadText := func(t *testing.T, cookie, name, body string) string {
		t.Helper()
		bodyBuf, ct := multipartBody(t, "", name, []byte(body))
		rec := callDrive("POST", "/api/v1/files", cookie, bodyBuf, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %q expected 200, got %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	// Mirror worker() in storage.go: separate connection + advisory lock + cleanExpiredChanges + COMMIT.
	runConcurrentCleanup := func() {
		cd := connect()
		defer cd.close()
		cd.rows("BEGIN")
		cd.rows("select pg_advisory_xact_lock(915277)")
		cd.cleanExpiredChanges()
		cd.rows("COMMIT")
	}

	// Deterministically pause GET /changes?after=<wantAfter> for wantUID right after visibleChangeStats,
	// commit cleanExpiredChanges() on a concurrent PG connection, verify the expired rows are gone from
	// live DB snapshots, and then resume the in-flight GET /changes rows query.
	runInterleavedChanges := func(t *testing.T, cookie, wantUID string, wantAfter int64, verifyDeleted func()) M {
		t.Helper()
		entered := make(chan struct{})
		release := make(chan struct{})
		var enterOnce, releaseOnce sync.Once
		unlock := func() { releaseOnce.Do(func() { close(release) }) }
		defer unlock()

		changesAfterStatsHookMu.Lock()
		changesAfterStatsHook = func(uid string, after int64) {
			if uid != wantUID || after != wantAfter {
				return
			}
			hit := false
			enterOnce.Do(func() {
				hit = true
				close(entered)
			})
			if hit {
				<-release
			}
		}
		changesAfterStatsHookMu.Unlock()
		defer func() {
			changesAfterStatsHookMu.Lock()
			changesAfterStatsHook = nil
			changesAfterStatsHookMu.Unlock()
		}()

		resCh := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			var rec *httptest.ResponseRecorder
			defer func() { resCh <- rec }()
			rec = callDrive("GET", fmt.Sprintf("/api/v1/changes?after=%d", wantAfter), cookie, nil, nil)
		}()
		waited := false
		defer func() {
			unlock()
			if !waited {
				select {
				case <-resCh:
				case <-time.After(3 * time.Second):
				}
			}
		}()

		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			unlock()
			<-resCh
			waited = true
			t.Fatalf("timed out waiting for GET /changes after-stats hook (uid=%s after=%d)", wantUID, wantAfter)
		}

		runConcurrentCleanup()
		verifyDeleted()
		unlock()

		var rec *httptest.ResponseRecorder
		select {
		case rec = <-resCh:
			waited = true
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for interleaved GET /changes completion (uid=%s after=%d)", wantUID, wantAfter)
		}
		if rec == nil || rec.Code != 200 {
			code := 0
			body := ""
			if rec != nil {
				code = rec.Code
				body = rec.Body.String()
			}
			t.Fatalf("interleaved GET /changes expected 200, got %d %s", code, body)
		}
		return decodeJSON(t, rec)
	}

	t.Run("all_pruned_no_silent_cursor_advance", func(t *testing.T) {
		d.rows("delete from changes")
		fid := uploadText(t, cookieA, "stale-a1.txt", "v1")
		if r := callDrive("PATCH", "/api/v1/files/"+fid, cookieA, strings.NewReader(`{"name":"stale-a1-renamed.txt"}`), jsonHdr); r.Code != 200 {
			t.Fatalf("rename expected 200, got %d %s", r.Code, r.Body.String())
		}
		rows := d.rows("select id from changes where owner='prune-a' order by id")
		if len(rows) != 2 {
			t.Fatalf("expected 2 changes for prune-a, got %d", len(rows))
		}
		c1, c2 := rows[0].n("id"), rows[1].n("id")
		d.rows("update changes set created=now()-interval '31 days' where id in ($1,$2)", c1, c2)

		resp := runInterleavedChanges(t, cookieA, "prune-a", c1, func() {
			if n := d.one("select count(*) n from changes").n("n"); n != 0 {
				t.Fatalf("expected concurrent cleanup to prune all expired rows, still have %d", n)
			}
		})
		items := resp["items"].([]any)
		if resp.b("resync") || resp.b("hasMore") || len(items) != 1 {
			t.Fatalf("expected consistent pre-cleanup snapshot with 1 unseen item (id=%d), got %v", c2, resp)
		}
		it0 := M(items[0].(map[string]any))
		if it0.s("id") != strconv.FormatInt(c2, 10) || it0.s("action") != "edit" {
			t.Fatalf("expected unseen rename change id=%d action=edit, got %v", c2, it0)
		}
		if resp.s("cursor") != strconv.FormatInt(c2, 10) || resp.s("latest") != strconv.FormatInt(c2, 10) {
			t.Fatalf("expected cursor=%d latest=%d, got %v", c2, c2, resp)
		}

		// Subsequent request after cleanup committed must detect pruned empty log and require resync.
		afterRec := callDrive("GET", fmt.Sprintf("/api/v1/changes?after=%d", c1), cookieA, nil, nil)
		if afterRec.Code != 200 {
			t.Fatalf("post-cleanup GET /changes expected 200, got %d %s", afterRec.Code, afterRec.Body.String())
		}
		afterResp := decodeJSON(t, afterRec)
		if !afterResp.b("resync") || afterResp.b("hasMore") || len(afterResp["items"].([]any)) != 0 || afterResp.s("cursor") != "0" || afterResp.s("latest") != "0" {
			t.Fatalf("post-cleanup expired cursor expected resync=true items=[] cursor=0 latest=0, got %v", afterResp)
		}
	})

	t.Run("partial_pruned_other_user_fresh_isolated", func(t *testing.T) {
		d.rows("delete from changes")
		fid := uploadText(t, cookieA, "stale-a2.txt", "v1")
		if r := callDrive("PATCH", "/api/v1/files/"+fid, cookieA, strings.NewReader(`{"name":"stale-a2-renamed.txt"}`), jsonHdr); r.Code != 200 {
			t.Fatalf("rename expected 200, got %d %s", r.Code, r.Body.String())
		}
		_ = uploadText(t, cookieB, "fresh-b-private.txt", "secret-b")

		rowsA := d.rows("select id from changes where owner='prune-a' order by id")
		rowsB := d.rows("select id from changes where owner='prune-b' order by id")
		if len(rowsA) != 2 || len(rowsB) != 1 {
			t.Fatalf("expected 2 changes for A and 1 for B, got A=%d B=%d", len(rowsA), len(rowsB))
		}
		c1, c2, cB := rowsA[0].n("id"), rowsA[1].n("id"), rowsB[0].n("id")
		d.rows("update changes set created=now()-interval '31 days' where id in ($1,$2)", c1, c2)

		resp := runInterleavedChanges(t, cookieA, "prune-a", c1, func() {
			if n := d.one("select count(*) n from changes where id in ($1,$2)", c1, c2).n("n"); n != 0 {
				t.Fatalf("expected A expired rows (%d,%d) pruned, still have %d", c1, c2, n)
			}
			if minID := d.one("select coalesce(min(id),0) id from changes").n("id"); minID != cB {
				t.Fatalf("expected remaining global min(id)=%d (B fresh row), got %d", cB, minID)
			}
		})
		items := resp["items"].([]any)
		if resp.b("resync") || resp.b("hasMore") || len(items) != 1 {
			t.Fatalf("expected consistent pre-cleanup snapshot with 1 unseen item for A (id=%d), got %v", c2, resp)
		}
		if gotID := M(items[0].(map[string]any)).s("id"); gotID != strconv.FormatInt(c2, 10) {
			t.Fatalf("expected A item id=%d without leaking B id=%d, got %q", c2, cB, gotID)
		}
		if resp.s("cursor") != strconv.FormatInt(c2, 10) || resp.s("latest") != strconv.FormatInt(c2, 10) {
			t.Fatalf("expected cursor=%d latest=%d (never B=%d), got %v", c2, c2, cB, resp)
		}

		// Follow-up request after cleanup committed must see c1 < globalMin(cB) -> resync=true without leaking cB.
		afterRec := callDrive("GET", fmt.Sprintf("/api/v1/changes?after=%d", c1), cookieA, nil, nil)
		if afterRec.Code != 200 {
			t.Fatalf("post-cleanup GET /changes expected 200, got %d %s", afterRec.Code, afterRec.Body.String())
		}
		afterResp := decodeJSON(t, afterRec)
		if !afterResp.b("resync") || afterResp.b("hasMore") || len(afterResp["items"].([]any)) != 0 || afterResp.s("cursor") != "0" || afterResp.s("latest") != "0" {
			t.Fatalf("post-cleanup expired cursor expected resync=true cursor=0 latest=0, got %v", afterResp)
		}
	})

	t.Run("partial_pruned_same_user_fresh_no_gap", func(t *testing.T) {
		d.rows("delete from changes")
		fid := uploadText(t, cookieA, "stale-a3.txt", "v1")
		if r := callDrive("PATCH", "/api/v1/files/"+fid, cookieA, strings.NewReader(`{"name":"stale-a3-renamed.txt"}`), jsonHdr); r.Code != 200 {
			t.Fatalf("rename expected 200, got %d %s", r.Code, r.Body.String())
		}
		if r := callDrive("DELETE", "/api/v1/files/"+fid, cookieA, nil, nil); r.Code != 204 {
			t.Fatalf("delete expected 204, got %d %s", r.Code, r.Body.String())
		}
		rows := d.rows("select id from changes where owner='prune-a' order by id")
		if len(rows) != 3 {
			t.Fatalf("expected 3 changes for prune-a, got %d", len(rows))
		}
		c1, c2, c3 := rows[0].n("id"), rows[1].n("id"), rows[2].n("id")
		d.rows("update changes set created=now()-interval '31 days' where id in ($1,$2)", c1, c2)

		resp := runInterleavedChanges(t, cookieA, "prune-a", c1, func() {
			if n := d.one("select count(*) n from changes where id in ($1,$2)", c1, c2).n("n"); n != 0 {
				t.Fatalf("expected expired rows (%d,%d) pruned, still have %d", c1, c2, n)
			}
			if n := d.one("select count(*) n from changes where id=$1", c3).n("n"); n != 1 {
				t.Fatalf("expected fresh row %d to remain, got count=%d", c3, n)
			}
		})
		items := resp["items"].([]any)
		if resp.b("resync") || resp.b("hasMore") || len(items) != 2 {
			t.Fatalf("expected both c2(%d) and c3(%d) without gap, got %v", c2, c3, resp)
		}
		if M(items[0].(map[string]any)).s("id") != strconv.FormatInt(c2, 10) || M(items[1].(map[string]any)).s("id") != strconv.FormatInt(c3, 10) {
			t.Fatalf("expected ordered items [%d, %d], got %v", c2, c3, items)
		}
		if resp.s("cursor") != strconv.FormatInt(c3, 10) || resp.s("latest") != strconv.FormatInt(c3, 10) {
			t.Fatalf("expected cursor=%d latest=%d, got %v", c3, c3, resp)
		}

		afterRec := callDrive("GET", fmt.Sprintf("/api/v1/changes?after=%d", c1), cookieA, nil, nil)
		if afterRec.Code != 200 {
			t.Fatalf("post-cleanup GET /changes expected 200, got %d %s", afterRec.Code, afterRec.Body.String())
		}
		afterResp := decodeJSON(t, afterRec)
		if !afterResp.b("resync") || afterResp.b("hasMore") || len(afterResp["items"].([]any)) != 0 || afterResp.s("cursor") != strconv.FormatInt(c3, 10) || afterResp.s("latest") != strconv.FormatInt(c3, 10) {
			t.Fatalf("post-cleanup expired cursor expected resync=true cursor=%d latest=%d, got %v", c3, c3, afterResp)
		}
	})

	t.Run("paginated_over_500_pruned_mid_request", func(t *testing.T) {
		d.rows("delete from changes")
		d.rows("insert into changes(owner,file,actor,action,created) select 'prune-a','pfile','prune-a','edit',now()-interval '31 days' from generate_series(1,502)")
		d.rows("insert into changes(owner,file,actor,action) values('prune-a','pfile','prune-a','edit')")
		rows := d.rows("select id from changes where owner='prune-a' order by id")
		if len(rows) != 503 {
			t.Fatalf("expected 503 seeded changes, got %d", len(rows))
		}
		cBase := rows[0].n("id")
		cFirstDelta := rows[1].n("id")
		cPage1Last := rows[500].n("id")
		cFresh := rows[502].n("id")

		page1 := runInterleavedChanges(t, cookieA, "prune-a", cBase, func() {
			if n := d.one("select count(*) n from changes").n("n"); n != 1 {
				t.Fatalf("expected only fresh row %d to remain after cleanup, got count=%d", cFresh, n)
			}
			if minID := d.one("select min(id) id from changes").n("id"); minID != cFresh {
				t.Fatalf("expected global min(id)=%d after cleanup, got %d", cFresh, minID)
			}
		})
		p1Items := page1["items"].([]any)
		if page1.b("resync") || !page1.b("hasMore") || len(p1Items) != 500 {
			t.Fatalf("page 1 expected resync=false hasMore=true len=500, got resync=%v hasMore=%v len=%d", page1.b("resync"), page1.b("hasMore"), len(p1Items))
		}
		if M(p1Items[0].(map[string]any)).s("id") != strconv.FormatInt(cFirstDelta, 10) || M(p1Items[499].(map[string]any)).s("id") != strconv.FormatInt(cPage1Last, 10) {
			t.Fatalf("page 1 expected id range [%d..%d], got [%s..%s]", cFirstDelta, cPage1Last, M(p1Items[0].(map[string]any)).s("id"), M(p1Items[499].(map[string]any)).s("id"))
		}
		if page1.s("cursor") != strconv.FormatInt(cPage1Last, 10) || page1.s("latest") != strconv.FormatInt(cFresh, 10) {
			t.Fatalf("page 1 expected cursor=%d latest=%d, got cursor=%q latest=%q", cPage1Last, cFresh, page1.s("cursor"), page1.s("latest"))
		}

		// Page 2 using page 1's cursor now sees post-cleanup snapshot (cPage1Last < globalMin=cFresh) -> resync=true.
		page2Rec := callDrive("GET", fmt.Sprintf("/api/v1/changes?after=%d", cPage1Last), cookieA, nil, nil)
		if page2Rec.Code != 200 {
			t.Fatalf("page 2 GET /changes expected 200, got %d %s", page2Rec.Code, page2Rec.Body.String())
		}
		page2 := decodeJSON(t, page2Rec)
		if !page2.b("resync") || page2.b("hasMore") || len(page2["items"].([]any)) != 0 || page2.s("cursor") != strconv.FormatInt(cFresh, 10) || page2.s("latest") != strconv.FormatInt(cFresh, 10) {
			t.Fatalf("page 2 expected resync=true hasMore=false items=[] cursor=%d latest=%d, got %v", cFresh, cFresh, page2)
		}
	})

	if len(slots) != 0 {
		t.Fatalf("expected 0 held slots after concurrent cleanup regression, got %d", len(slots))
	}
}
