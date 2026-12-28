// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestFileSearchResultVisiblePathsAndShareScopeIsolation(t *testing.T) {
	_, d := setupDriveFixture(t)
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
