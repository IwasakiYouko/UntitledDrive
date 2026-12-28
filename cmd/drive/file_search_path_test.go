// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFileSearchResultVisiblePathsAndShareScopeIsolation(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "srch-a", "user", 64<<20)
	cookieB := seedUserSession(d, "srch-b", "user", 64<<20)
	cookieC := seedUserSession(d, "srch-c", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name string, payload []byte) M {
		body, ct := multipartBody(t, parentID, name, payload)
		rec := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	byID := func(t *testing.T, res M) map[string]M {
		t.Helper()
		out := map[string]M{}
		for _, raw := range res["items"].([]any) {
			it := M(raw.(map[string]any))
			out[it.s("id")] = it
		}
		return out
	}

	// Build personal hierarchy + deeply nested shared root with secret ancestors above share root.
	rootBudget := upload(cookieA, "", "budget.txt", []byte("root"))
	workDir := mkdir(cookieA, "", "Work")
	y2026Dir := mkdir(cookieA, workDir, "2026")
	workBudget := upload(cookieA, y2026Dir, "budget.txt", []byte("work-2026"))
	trashedBudget := upload(cookieA, workDir, "trashed-budget.txt", []byte("trash"))
	if r := callDrive("DELETE", "/api/v1/files/"+trashedBudget.s("id"), cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("trash file: %d", r.Code)
	}

	secretTop := mkdir(cookieA, "", "SecretTop")
	secretMid := mkdir(cookieA, secretTop, "SecretMid")
	privateBudget := upload(cookieA, secretMid, "private-budget.txt", []byte("secret"))
	teamShare := mkdir(cookieA, secretMid, "TeamShare")
	subA := mkdir(cookieA, teamShare, "SubA")
	teamBudget := upload(cookieA, teamShare, "team-budget.txt", []byte("team-root"))
	subBudget := upload(cookieA, subA, "budget.txt", []byte("team-sub"))

	d.rows("insert into shares(id,file,uid,permission) values('sh-srch-b',$1,'srch-b','read')", teamShare)

	// 1. Owner A global search returns all 5 live matches with full personal paths and excludes trashed file.
	recA := callDrive("GET", "/api/v1/files?q=budget", cookieA, nil, nil)
	if recA.Code != 200 {
		t.Fatalf("owner search: %d %s", recA.Code, recA.Body.String())
	}
	itemsA := byID(t, decodeJSON(t, recA))
	if len(itemsA) != 5 {
		t.Fatalf("owner search expected 5 live matches, got %d (%v)", len(itemsA), itemsA)
	}
	if _, leakedTrash := itemsA[trashedBudget.s("id")]; leakedTrash {
		t.Fatal("trashed file must not appear in search results")
	}
	wantOwnerPaths := map[string]string{
		rootBudget.s("id"):    "",
		workBudget.s("id"):    "Work/2026",
		privateBudget.s("id"): "SecretTop/SecretMid",
		teamBudget.s("id"):    "SecretTop/SecretMid/TeamShare",
		subBudget.s("id"):     "SecretTop/SecretMid/TeamShare/SubA",
	}
	for fid, wantPath := range wantOwnerPaths {
		it, ok := itemsA[fid]
		if !ok {
			t.Fatalf("owner search missing %s", fid)
		}
		if it.s("path") != wantPath || it.s("shareRootId") != "" {
			t.Fatalf("owner item %s expected path=%q shareRootId=\"\", got path=%q shareRootId=%q", fid, wantPath, it.s("path"), it.s("shareRootId"))
		}
	}

	// 2. Sharee B global search sees ONLY items under TeamShare; paths start at TeamShare and NEVER leak SecretTop/SecretMid names or IDs.
	recB := callDrive("GET", "/api/v1/files?q=budget", cookieB, nil, nil)
	if recB.Code != 200 {
		t.Fatalf("sharee search: %d %s", recB.Code, recB.Body.String())
	}
	rawB := recB.Body.String()
	for _, forbidden := range []string{"SecretTop", "SecretMid", secretTop, secretMid, "private-budget.txt", "Work"} {
		if strings.Contains(rawB, forbidden) {
			t.Fatalf("sharee global search leaked unauthorized ancestor/file %q in %s", forbidden, rawB)
		}
	}
	itemsB := byID(t, decodeJSON(t, recB))
	if len(itemsB) != 2 {
		t.Fatalf("sharee global search expected 2 items, got %d (%v)", len(itemsB), itemsB)
	}
	if itemsB[teamBudget.s("id")].s("path") != "TeamShare" || itemsB[teamBudget.s("id")].s("parentId") != teamShare || itemsB[teamBudget.s("id")].s("shareRootId") != teamShare {
		t.Fatalf("unexpected sharee direct-child search entry: %v", itemsB[teamBudget.s("id")])
	}
	if itemsB[subBudget.s("id")].s("path") != "TeamShare/SubA" || itemsB[subBudget.s("id")].s("parentId") != subA || itemsB[subBudget.s("id")].s("shareRootId") != teamShare {
		t.Fatalf("unexpected sharee nested search entry: %v", itemsB[subBudget.s("id")])
	}

	// 3. Sharee B searching for the share root folder itself gets path="" and parentId="" (zero ancestor name or ID leak).
	recBRoot := callDrive("GET", "/api/v1/files?q=TeamShare", cookieB, nil, nil)
	if recBRoot.Code != 200 {
		t.Fatalf("sharee root search: %d %s", recBRoot.Code, recBRoot.Body.String())
	}
	rawBRoot := recBRoot.Body.String()
	for _, forbidden := range []string{"SecretTop", "SecretMid", secretTop, secretMid} {
		if strings.Contains(rawBRoot, forbidden) {
			t.Fatalf("sharee root search leaked ancestor %q in %s", forbidden, rawBRoot)
		}
	}
	itemsBRoot := byID(t, decodeJSON(t, recBRoot))
	if len(itemsBRoot) != 1 {
		t.Fatalf("sharee root search expected 1 item, got %v", itemsBRoot)
	}
	sr := itemsBRoot[teamShare]
	if sr.s("path") != "" || sr.s("parentId") != "" || sr.s("shareRootId") != teamShare {
		t.Fatalf("share root search result expected path=\"\" parentId=\"\" shareRootId=%q, got %v", teamShare, sr)
	}

	// 4. Scoped search inside shared subfolder SubA keeps breadcrumbs & paths strictly at/below TeamShare.
	recBScoped := callDrive("GET", "/api/v1/files?q=budget&parentId="+url.QueryEscape(subA), cookieB, nil, nil)
	if recBScoped.Code != 200 {
		t.Fatalf("sharee scoped search: %d %s", recBScoped.Code, recBScoped.Body.String())
	}
	rawBScoped := recBScoped.Body.String()
	for _, forbidden := range []string{"SecretTop", "SecretMid", secretTop, secretMid} {
		if strings.Contains(rawBScoped, forbidden) {
			t.Fatalf("sharee scoped search leaked ancestor %q in %s", forbidden, rawBScoped)
		}
	}
	resBScoped := decodeJSON(t, recBScoped)
	itemsBScoped := byID(t, resBScoped)
	if len(itemsBScoped) != 1 || itemsBScoped[subBudget.s("id")].s("path") != "TeamShare/SubA" {
		t.Fatalf("sharee scoped search mismatch: %v", resBScoped)
	}
	crumbs := resBScoped["breadcrumbs"].([]any)
	if len(crumbs) != 2 || M(crumbs[0].(map[string]any)).s("name") != "TeamShare" || M(crumbs[1].(map[string]any)).s("name") != "SubA" {
		t.Fatalf("sharee scoped breadcrumbs expected [TeamShare, SubA], got %v", crumbs)
	}

	// 5. Scoped search + explicit sort for owner A works and preserves path.
	recAScoped := callDrive("GET", "/api/v1/files?q=budget&parentId="+url.QueryEscape(workDir)+"&sort=name&order=desc", cookieA, nil, nil)
	if recAScoped.Code != 200 {
		t.Fatalf("owner scoped search: %d %s", recAScoped.Code, recAScoped.Body.String())
	}
	itemsAScoped := byID(t, decodeJSON(t, recAScoped))
	if len(itemsAScoped) != 1 || itemsAScoped[workBudget.s("id")].s("path") != "Work/2026" {
		t.Fatalf("owner scoped search expected only Work/2026/budget.txt, got %v", itemsAScoped)
	}

	// 6. Unauthorized user C sees 0 items (FILE-09.1); revoking share immediately hides results from B (FILE-09.3).
	recC := callDrive("GET", "/api/v1/files?q=budget", cookieC, nil, nil)
	if recC.Code != 200 || len(decodeJSON(t, recC)["items"].([]any)) != 0 {
		t.Fatalf("unrelated user C search expected 0 items, got %d %s", recC.Code, recC.Body.String())
	}
	d.rows("delete from shares where id='sh-srch-b'")
	recBAfter := callDrive("GET", "/api/v1/files?q=budget", cookieB, nil, nil)
	if recBAfter.Code != 200 || len(decodeJSON(t, recBAfter)["items"].([]any)) != 0 {
		t.Fatalf("revoked sharee search expected 0 items, got %d %s", recBAfter.Code, recBAfter.Body.String())
	}
}

func TestFileSearchTimeoutPartialResultsCancelAndCap(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "st-a", "user", 64<<20)
	cookieB := seedUserSession(d, "st-b", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name string, payload []byte) M {
		body, ct := multipartBody(t, parentID, name, payload)
		rec := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}

	secretParent := mkdir(cookieA, "", "HiddenParent")
	teamShare := mkdir(cookieA, secretParent, "SharedRoot")
	subDir := mkdir(cookieA, teamShare, "Sub")
	_ = upload(cookieA, secretParent, "note-0-private.txt", []byte("priv"))
	for i := 1; i <= 5; i++ {
		_ = upload(cookieA, subDir, fmt.Sprintf("note-%d.txt", i), []byte("data"))
	}
	d.rows("insert into shares(id,file,uid,permission) values('sh-st-b',$1,'st-b','read')", teamShare)

	prevTimeout, prevBatch, prevMax, prevHook := searchTimeout, searchFetchBatch, searchMaxResults, searchBatchHook
	t.Cleanup(func() {
		searchTimeout, searchFetchBatch, searchMaxResults, searchBatchHook = prevTimeout, prevBatch, prevMax, prevHook
	})

	// 1. Complete fast search returns incomplete=false, timedOut=false.
	okRec := callDrive("GET", "/api/v1/files?q=note-&sort=name&order=asc", cookieB, nil, nil)
	if okRec.Code != 200 {
		t.Fatalf("normal search: %d %s", okRec.Code, okRec.Body.String())
	}
	okRes := decodeJSON(t, okRec)
	if okRes.b("incomplete") || okRes.b("timedOut") || len(okRes["items"].([]any)) != 5 {
		t.Fatalf("expected 5 complete results, got %v", okRes)
	}

	// 2. Partial results on real PostgreSQL 57014 statement_timeout during batch 1 (after batch 0 fetched 2 items):
	// keeps authorized partial items in exact sort order with share-root paths and zero ancestor leakage.
	searchFetchBatch = 2
	searchTimeout = 300 * time.Millisecond
	searchBatchHook = func(c *request, batchIdx int, collected int) {
		if batchIdx == 1 {
			c.rows("select pg_sleep(0.6)")
		}
	}
	partRec := callDrive("GET", "/api/v1/files?q=note-&sort=name&order=asc", cookieB, nil, nil)
	if partRec.Code != 200 {
		t.Fatalf("partial timeout search expected 200, got %d %s", partRec.Code, partRec.Body.String())
	}
	partBody := partRec.Body.String()
	for _, forbidden := range []string{"HiddenParent", secretParent, "note-0-private.txt"} {
		if strings.Contains(partBody, forbidden) {
			t.Fatalf("partial timeout search leaked unauthorized data %q: %s", forbidden, partBody)
		}
	}
	partRes := decodeJSON(t, partRec)
	partItems := partRes["items"].([]any)
	if !partRes.b("incomplete") || !partRes.b("timedOut") || len(partItems) != 2 {
		t.Fatalf("expected incomplete=true timedOut=true with 2 partial items, got %v", partRes)
	}
	p0, p1 := M(partItems[0].(map[string]any)), M(partItems[1].(map[string]any))
	if p0.s("name") != "note-1.txt" || p1.s("name") != "note-2.txt" || p0.s("path") != "SharedRoot/Sub" || p1.s("path") != "SharedRoot/Sub" {
		t.Fatalf("unexpected partial order or visible path: %v, %v", p0, p1)
	}

	// 3. Real PostgreSQL 57014 statement_timeout on batch 0 (0 items found yet):
	// still returns 200 with empty items + incomplete=true + timedOut=true (NOT mistaken for complete empty or 503).
	searchTimeout = 60 * time.Millisecond
	searchBatchHook = func(c *request, batchIdx int, collected int) {
		if batchIdx == 0 {
			c.rows("select pg_sleep(0.3)")
		}
	}
	zeroRec := callDrive("GET", "/api/v1/files?q=note-&sort=name&order=asc", cookieB, nil, nil)
	if zeroRec.Code != 200 {
		t.Fatalf("zero-item timeout search expected 200, got %d %s", zeroRec.Code, zeroRec.Body.String())
	}
	zeroRes := decodeJSON(t, zeroRec)
	if !zeroRes.b("incomplete") || !zeroRes.b("timedOut") || len(zeroRes["items"].([]any)) != 0 {
		t.Fatalf("expected 0 items with incomplete=true timedOut=true, got %v", zeroRes)
	}

	// 4. Subsequent normal search after 57014 recovery works cleanly (statement_timeout restored) and cap limit is NOT marked timedOut.
	searchBatchHook = nil
	searchTimeout = 3 * time.Second
	searchMaxResults = 3
	searchFetchBatch = 2
	capRec := callDrive("GET", "/api/v1/files?q=note-&sort=name&order=asc", cookieB, nil, nil)
	if capRec.Code != 200 {
		t.Fatalf("capped search expected 200, got %d %s", capRec.Code, capRec.Body.String())
	}
	capRes := decodeJSON(t, capRec)
	if capRes.b("incomplete") || capRes.b("timedOut") || len(capRes["items"].([]any)) != 3 {
		t.Fatalf("capped complete search expected 3 items with incomplete=false timedOut=false, got %v", capRes)
	}

	// 5. Active client cancellation is distinguished from timeout (returns 499 cancelled, NOT 200 timedOut).
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("GET", "http://127.0.0.1:8080/api/v1/files?q=note-", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: "drive", Value: cookieB})
	cancelRec := httptest.NewRecorder()
	serve(cancelRec, req)
	if cancelRec.Code != 499 || decodeJSON(t, cancelRec).s("code") != "cancelled" {
		t.Fatalf("cancelled search expected 499 cancelled, got %d %s", cancelRec.Code, cancelRec.Body.String())
	}

	// 6. Same-score & same-timestamp cross-batch LIMIT/OFFSET stability:
	// 5 identical-name, identical-size, identical-updated files across 5 folders must return
	// exact same ordered 5 distinct IDs with batch=2 as single-shot batch=500 across all sort modes.
	tieIDs := make([]string, 0, 5)
	for i := 1; i <= 5; i++ {
		fdir := mkdir(cookieA, subDir, fmt.Sprintf("TieDir-%d", i))
		up := upload(cookieA, fdir, "tie.txt", []byte("same"))
		tieIDs = append(tieIDs, up.s("id"))
	}
	d.rows("update files set updated='2026-01-01T00:00:00Z' where id in ($1,$2,$3,$4,$5)", tieIDs[0], tieIDs[1], tieIDs[2], tieIDs[3], tieIDs[4])
	searchBatchHook = nil
	searchTimeout = 3 * time.Second
	searchMaxResults = 500
	extractIDs := func(t *testing.T, rec *httptest.ResponseRecorder) []string {
		t.Helper()
		if rec.Code != 200 {
			t.Fatalf("tie search failed: %d %s", rec.Code, rec.Body.String())
		}
		res := decodeJSON(t, rec)
		if res.b("incomplete") || res.b("timedOut") {
			t.Fatalf("tie search expected complete result, got %v", res)
		}
		rawItems := res["items"].([]any)
		ids := make([]string, 0, len(rawItems))
		seen := map[string]bool{}
		for _, raw := range rawItems {
			fid := M(raw.(map[string]any)).s("id")
			if seen[fid] {
				t.Fatalf("duplicate id %s across batches: %v", fid, rawItems)
			}
			seen[fid] = true
			ids = append(ids, fid)
		}
		if len(ids) != 5 {
			t.Fatalf("expected 5 distinct tie items, got %d (%v)", len(ids), ids)
		}
		return ids
	}
	for _, query := range []string{
		"/api/v1/files?q=tie.txt",
		"/api/v1/files?q=tie.txt&sort=name&order=desc",
		"/api/v1/files?q=tie.txt&sort=updatedAt&order=desc",
		"/api/v1/files?q=tie.txt&sort=size&order=desc",
	} {
		searchFetchBatch = 500
		wantOrder := extractIDs(t, callDrive("GET", query, cookieB, nil, nil))
		searchFetchBatch = 2
		gotOrder := extractIDs(t, callDrive("GET", query, cookieB, nil, nil))
		if strings.Join(gotOrder, ",") != strings.Join(wantOrder, ",") {
			t.Fatalf("cross-batch order mismatch for %s: batch=2 %v vs batch=500 %v", query, gotOrder, wantOrder)
		}
	}

	// 7. Non-timeout PostgreSQL 57014 (external pg_cancel_backend well before search timeout)
	// MUST NOT be mistaken for 200 partial timeout; must fail with 503 database.
	searchFetchBatch = 2
	searchTimeout = 3 * time.Second
	var cancelWg sync.WaitGroup
	searchBatchHook = func(c *request, batchIdx int, collected int) {
		if batchIdx == 1 {
			pid := c.one("select pg_backend_pid() pid").n("pid")
			cancelWg.Add(1)
			go func() {
				defer cancelWg.Done()
				defer func() { _ = recover() }()
				cd := connect()
				defer cd.close()
				for i := 0; i < 60; i++ {
					row := cd.one("select wait_event from pg_stat_activity where pid=$1::int", pid)
					if row != nil && row.s("wait_event") == "PgSleep" {
						cd.rows("select pg_cancel_backend($1::int)", pid)
						return
					}
					time.Sleep(15 * time.Millisecond)
				}
			}()
			c.rows("select pg_sleep(2)")
		}
	}
	extCancelRec := callDrive("GET", "/api/v1/files?q=note-&sort=name&order=asc", cookieB, nil, nil)
	cancelWg.Wait()
	if extCancelRec.Code != 503 || decodeJSON(t, extCancelRec).s("code") != "database" {
		t.Fatalf("external 57014 cancel during search expected 503 database, got %d %s", extCancelRec.Code, extCancelRec.Body.String())
	}

	// 8. Non-search DB query hitting real PostgreSQL 57014 retains original 503 database (NOT 504 timeout).
	var nonSearchProblem problem
	var nonSearchSQLState string
	func() {
		d2 := connect()
		defer d2.close()
		defer func() {
			if x := recover(); x != nil {
				if p, ok := x.(problem); ok {
					nonSearchProblem = p
				}
				nonSearchSQLState = d2.lastSQLState
			}
		}()
		d2.rows("BEGIN")
		d2.rows("SET LOCAL statement_timeout = '30ms'")
		d2.rows("select pg_sleep(0.3)")
	}()
	if nonSearchProblem.status != 503 || nonSearchProblem.code != "database" || nonSearchSQLState != "57014" {
		t.Fatalf("non-search 57014 expected 503 database with lastSQLState=57014, got %+v state=%q", nonSearchProblem, nonSearchSQLState)
	}

	// 9. Mid-batch active HTTP request cancellation returns 499 cancelled (never 200 timedOut),
	// even if PostgreSQL 57014 also fires during that batch.
	searchFetchBatch = 2
	searchTimeout = 100 * time.Millisecond
	midCtx, midCancel := context.WithCancel(context.Background())
	defer midCancel()
	searchBatchHook = func(c *request, batchIdx int, collected int) {
		if batchIdx == 1 {
			midCancel()
			c.rows("select pg_sleep(0.4)")
		}
	}
	midReq := httptest.NewRequest("GET", "http://127.0.0.1:8080/api/v1/files?q=note-&sort=name&order=asc", nil).WithContext(midCtx)
	midReq.AddCookie(&http.Cookie{Name: "drive", Value: cookieB})
	midRec := httptest.NewRecorder()
	serve(midRec, midReq)
	if midRec.Code != 499 || decodeJSON(t, midRec).s("code") != "cancelled" {
		t.Fatalf("mid-batch cancelled search expected 499 cancelled, got %d %s", midRec.Code, midRec.Body.String())
	}
}
