// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestInSiteSharingUserOpsOwnerBadgeSharedViewAndNonEnumeration(t *testing.T) {
	_, d := setupDriveFixture(t)
	cookieA := seedUserSession(d, "shr-a", "user", 64<<20)
	cookieB := seedUserSession(d, "shr-b", "user", 64<<20)
	cookieD := seedUserSession(d, "shr-d", "user", 64<<20)
	_ = seedUserSession(d, "shr-dis", "user", 64<<20)
	_ = seedUserSession(d, "shr-unv", "user", 64<<20)
	d.rows("update users set display_name='所有者阳子',email='owner-a@example.test',verified=true where id='shr-a'")
	d.rows("update users set display_name='成员小乙',email='member-b@example.test',verified=true where id='shr-b'")
	d.rows("update users set display_name='成员小丁',email='member-d@example.test',verified=true where id='shr-d'")
	d.rows("update users set display_name='已禁用用户',email='disabled-c@example.test',verified=true,status='disabled' where id='shr-dis'")
	d.rows("update users set display_name='未验证用户',email='unverified-u@example.test',verified=false where id='shr-unv'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	secretParent := mkdir(cookieA, "", "OwnerSecretParent")
	teamDocs := mkdir(cookieA, secretParent, "TeamDocs")
	privateDocs := mkdir(cookieA, secretParent, "PrivateDocs")
	childBuf, childCT := multipartBody(t, teamDocs, "plan.txt", []byte("shared-plan-content"))
	if up := callDrive("POST", "/api/v1/files", cookieA, childBuf, map[string]string{"Content-Type": childCT}); up.Code != 200 {
		t.Fatalf("upload plan.txt: %d %s", up.Code, up.Body.String())
	}
	rootFileBuf, rootFileCT := multipartBody(t, "", "single.txt", []byte("only-folders-shared"))
	rootFileID := decodeJSON(t, callDrive("POST", "/api/v1/files", cookieA, rootFileBuf, map[string]string{"Content-Type": rootFileCT})).s("id")

	// 1. SHR-01.1: Non-existent, disabled, unverified, and self emails MUST produce identical non-enumerating error.
	targets := []string{
		"does-not-exist@example.test",
		"disabled-c@example.test",
		"unverified-u@example.test",
		"owner-a@example.test",
	}
	var baselineCode int
	var baselineBody string
	for i, email := range targets {
		rec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":%q,"permission":"read"}`, teamDocs, email)), jsonHdr)
		body := decodeJSON(t, rec)
		if rec.Code != 404 || body.s("code") != "share_target_unavailable" || body.s("message") != "无法共享给该用户" {
			t.Fatalf("SHR-01.1 target[%d] %q expected 404 share_target_unavailable, got %d %s", i, email, rec.Code, rec.Body.String())
		}
		if i == 0 {
			baselineCode, baselineBody = rec.Code, rec.Body.String()
		} else if rec.Code != baselineCode || rec.Body.String() != baselineBody {
			t.Fatalf("SHR-01.1 responses must be byte-identical across non-existent/disabled/unverified/self: got %d %s vs %d %s", rec.Code, rec.Body.String(), baselineCode, baselineBody)
		}
	}
	// Invalid permission & non-folder sharing rejected with 400.
	if rec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"member-b@example.test","permission":"admin"}`, teamDocs)), jsonHdr); rec.Code != 400 {
		t.Fatalf("invalid share permission expected 400, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"member-b@example.test","permission":"read"}`, rootFileID)), jsonHdr); rec.Code != 400 {
		t.Fatalf("sharing single file expected 400, got %d %s", rec.Code, rec.Body.String())
	}

	// 2. Owner shares TeamDocs to B (read) and D (write); verify audit, notification, and owner list shareCount badge.
	shBRec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"member-b@example.test","permission":"read"}`, teamDocs)), jsonHdr)
	if shBRec.Code != 200 {
		t.Fatalf("share to B failed: %d %s", shBRec.Code, shBRec.Body.String())
	}
	shB := decodeJSON(t, shBRec)
	shareBID := shB.s("id")
	if shareBID == "" || shB.s("createdAt") == "" {
		t.Fatalf("POST /shares missing id/createdAt: %v", shB)
	}
	shDRec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"member-d@example.test","permission":"write"}`, teamDocs)), jsonHdr)
	if shDRec.Code != 200 {
		t.Fatalf("share to D failed: %d %s", shDRec.Code, shDRec.Body.String())
	}
	shD := decodeJSON(t, shDRec)
	shareDID := shD.s("id")
	// Add a disabled-user legacy share row directly to verify owner badge only counts active sharees.
	d.rows("insert into shares(id,file,uid,permission) values('sh-dis-legacy',$1,'shr-dis','read')", teamDocs)

	// Owner browsing secretParent sees shareCount=2 on TeamDocs and NO shareCount on PrivateDocs.
	ownerList := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+secretParent, cookieA, nil, nil))
	foundTeam, foundPriv := false, false
	for _, raw := range ownerList["items"].([]any) {
		it := M(raw.(map[string]any))
		switch it.s("id") {
		case teamDocs:
			foundTeam = true
			if it.n("shareCount") != 2 {
				t.Fatalf("owner list expected shareCount=2 on TeamDocs, got %v", it)
			}
		case privateDocs:
			foundPriv = true
			if it.has("shareCount") {
				t.Fatalf("owner list should omit shareCount on unshared folder PrivateDocs, got %v", it)
			}
		}
	}
	if !foundTeam || !foundPriv {
		t.Fatalf("owner list missing folders: foundTeam=%v foundPriv=%v", foundTeam, foundPriv)
	}
	if n := d.one("select count(*) n from audit where actor='shr-a' and action='share-create' and target=$1", shareBID).n("n"); n != 1 {
		t.Fatalf("expected share-create audit record for %s, got %d", shareBID, n)
	}
	if notif := d.one("select message from notifications where uid='shr-b' order by id desc limit 1").s("message"); !strings.Contains(notif, "TeamDocs") {
		t.Fatalf("expected share notification mentioning TeamDocs for B, got %q", notif)
	}

	// 3. SHR-03 "与我共享" view under drive_browse RLS: returns ownerName, permission, sharedAt, shareId; ZERO leakage.
	shViewRec := callDrive("GET", "/api/v1/files?view=shared", cookieB, nil, nil)
	if shViewRec.Code != 200 {
		t.Fatalf("GET /files?view=shared failed: %d %s", shViewRec.Code, shViewRec.Body.String())
	}
	rawShView := shViewRec.Body.String()
	for _, forbidden := range []string{"OwnerSecretParent", secretParent, "owner-a@example.test", "member-d@example.test", "成员小丁", "shareCount"} {
		if strings.Contains(rawShView, forbidden) {
			t.Fatalf("view=shared leaked forbidden field/info %q: %s", forbidden, rawShView)
		}
	}
	shItems := decodeJSON(t, shViewRec)["items"].([]any)
	if len(shItems) != 1 {
		t.Fatalf("B view=shared expected 1 folder, got %d (%v)", len(shItems), shItems)
	}
	shItem := M(shItems[0].(map[string]any))
	if shItem.s("id") != teamDocs || shItem.s("ownerName") != "所有者阳子" || shItem.s("permission") != "read" || shItem.s("sharedAt") == "" || shItem.s("shareId") != shareBID {
		t.Fatalf("SHR-03 view=shared metadata mismatch: %v", shItem)
	}

	// Entering TeamDocs returns current.ownerName, current.shareId, current.sharedAt, and zero ancestor/email leaks.
	insideRec := callDrive("GET", "/api/v1/files?parentId="+teamDocs, cookieB, nil, nil)
	if insideRec.Code != 200 {
		t.Fatalf("browse inside shared folder failed: %d %s", insideRec.Code, insideRec.Body.String())
	}
	if strings.Contains(insideRec.Body.String(), "OwnerSecretParent") || strings.Contains(insideRec.Body.String(), "owner-a@example.test") || strings.Contains(insideRec.Body.String(), "shareCount") {
		t.Fatalf("browse inside shared folder leaked forbidden metadata: %s", insideRec.Body.String())
	}
	inside := decodeJSON(t, insideRec)
	cur := M(inside["current"].(map[string]any))
	if cur.s("ownerName") != "所有者阳子" || cur.s("shareId") != shareBID || cur.s("sharedAt") == "" || cur.s("shareRootId") != teamDocs {
		t.Fatalf("unexpected current shared folder metadata: %v", cur)
	}

	// GET /api/v1/shares includes createdAt for both owner and recipient.
	for _, ck := range []string{cookieA, cookieB} {
		listRec := callDrive("GET", "/api/v1/shares", ck, nil, nil)
		if listRec.Code != 200 {
			t.Fatalf("GET /shares failed: %d %s", listRec.Code, listRec.Body.String())
		}
		items := decodeJSON(t, listRec)["items"].([]any)
		if len(items) == 0 || M(items[0].(map[string]any)).s("createdAt") == "" {
			t.Fatalf("GET /shares missing createdAt: %v", items)
		}
	}

	// 4. Owner updates B permission (read -> write) and audits share-update; then B leaves share (SHR-08).
	if r := callDrive("PATCH", "/api/v1/shares/"+shareBID, cookieA, strings.NewReader(`{"permission":"write"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("PATCH /shares permission expected 200, got %d %s", r.Code, r.Body.String())
	}
	if n := d.one("select count(*) n from audit where actor='shr-a' and action='share-update' and target=$1", shareBID).n("n"); n != 1 {
		t.Fatalf("expected share-update audit for %s, got %d", shareBID, n)
	}
	if r := callDrive("DELETE", "/api/v1/shares/"+shareBID, cookieB, nil, nil); r.Code != 204 {
		t.Fatalf("SHR-08 leave share expected 204, got %d %s", r.Code, r.Body.String())
	}
	if n := d.one("select count(*) n from audit where actor='shr-b' and action='share-leave' and target=$1", shareBID).n("n"); n != 1 {
		t.Fatalf("expected share-leave audit for %s, got %d", shareBID, n)
	}
	if notif := d.one("select message from notifications where uid='shr-a' order by id desc limit 1").s("message"); !strings.Contains(notif, "TeamDocs") {
		t.Fatalf("owner A expected leave notification mentioning TeamDocs, got %q", notif)
	}
	// B immediately loses access; original folder & file stay intact; owner A shareCount drops from 2 -> 1.
	if r := callDrive("GET", "/api/v1/files/"+teamDocs, cookieB, nil, nil); r.Code != 404 {
		t.Fatalf("after leave, B accessing TeamDocs expected 404, got %d", r.Code)
	}
	if shAfter := decodeJSON(t, callDrive("GET", "/api/v1/files?view=shared", cookieB, nil, nil))["items"].([]any); len(shAfter) != 0 {
		t.Fatalf("after leave, B view=shared expected 0 items, got %v", shAfter)
	}
	if ownerCheck := callDrive("GET", "/api/v1/files?parentId="+teamDocs, cookieA, nil, nil); ownerCheck.Code != 200 || !strings.Contains(ownerCheck.Body.String(), "plan.txt") {
		t.Fatalf("after B leaves, owner A files must stay intact: %d %s", ownerCheck.Code, ownerCheck.Body.String())
	}
	ownerList2 := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+secretParent, cookieA, nil, nil))
	for _, raw := range ownerList2["items"].([]any) {
		it := M(raw.(map[string]any))
		if it.s("id") == teamDocs && it.n("shareCount") != 1 {
			t.Fatalf("after B left, owner shareCount expected 1 (D remains), got %v", it)
		}
	}

	// Owner revokes D and audits share-revoke; owner list omits shareCount when active sharees reach 0.
	if r := callDrive("DELETE", "/api/v1/shares/"+shareDID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("owner revoke D expected 204, got %d %s", r.Code, r.Body.String())
	}
	if n := d.one("select count(*) n from audit where actor='shr-a' and action='share-revoke' and target=$1", shareDID).n("n"); n != 1 {
		t.Fatalf("expected share-revoke audit for %s, got %d", shareDID, n)
	}
	ownerList3 := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+secretParent, cookieA, nil, nil))
	for _, raw := range ownerList3["items"].([]any) {
		it := M(raw.(map[string]any))
		if it.s("id") == teamDocs && it.has("shareCount") {
			t.Fatalf("after all active sharees removed, owner shareCount should be omitted, got %v", it)
		}
	}
}

func TestTrashSharedFileDeletedByDisplayReTrashAndLegacyNoGuess(t *testing.T) {
	_, d := setupDriveFixture(t)
	cookieA := seedUserSession(d, "tr-a", "user", 64<<20)
	cookieB := seedUserSession(d, "tr-b", "user", 64<<20)
	cookieC := seedUserSession(d, "tr-c", "user", 64<<20)
	cookieR := seedUserSession(d, "tr-r", "user", 64<<20)
	cookieP := seedUserSession(d, "tr-p", "user", 64<<20)
	d.rows("update users set display_name='所有者阳子',email='trash-owner@example.test',verified=true where id='tr-a'")
	d.rows("update users set display_name='成员小乙',email='trash-b@example.test',verified=true where id='tr-b'")
	d.rows("update users set display_name='',username='member_c_handle',email='trash-c@example.test',verified=true where id='tr-c'")
	d.rows("update users set display_name='只读成员',email='trash-r@example.test',verified=true where id='tr-r'")
	d.rows("update users set display_name='待注销成员',email='trash-p@example.test',verified=true where id='tr-p'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name, body string) string {
		t.Helper()
		buf, ct := multipartBody(t, parentID, name, []byte(body))
		rec := callDrive("POST", "/api/v1/files", cookie, buf, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	shareFolder := func(folderID, email, perm string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":%q,"permission":%q}`, folderID, email, perm)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("share %s (%s): %d %s", email, perm, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	trashByID := func(cookie string) (map[string]M, string) {
		t.Helper()
		rec := callDrive("GET", "/api/v1/files?view=trash", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /files?view=trash failed: %d %s", rec.Code, rec.Body.String())
		}
		out := map[string]M{}
		for _, raw := range decodeJSON(t, rec)["items"].([]any) {
			it := M(raw.(map[string]any))
			out[it.s("id")] = it
		}
		return out, rec.Body.String()
	}

	sharedRoot := mkdir(cookieA, "", "SharedTrashBox")
	subDir := mkdir(cookieA, sharedRoot, "SubProject")
	reportID := upload(cookieA, sharedRoot, "report.txt", "v1-report")
	_ = upload(cookieA, subDir, "inside.txt", "nested")
	ownID := upload(cookieA, "", "owner-note.txt", "own-content")
	legacyID := upload(cookieA, "", "legacy-no-actor.txt", "legacy-content")
	purgedActorFileID := upload(cookieA, sharedRoot, "purged-actor.txt", "purged-actor-content")

	_ = shareFolder(sharedRoot, "trash-b@example.test", "write")
	shareCID := shareFolder(sharedRoot, "trash-c@example.test", "write")
	_ = shareFolder(sharedRoot, "trash-r@example.test", "read")
	_ = shareFolder(sharedRoot, "trash-p@example.test", "write")

	// 1. Sharee B trashes report.txt and SubProject; Sharee P trashes purged-actor.txt then P is removed;
	// Owner A trashes owner-note.txt; legacy-no-actor.txt is marked deleted with NULL deleted_by.
	if r := callDrive("DELETE", "/api/v1/files/"+reportID, cookieB, nil, nil); r.Code != 204 {
		t.Fatalf("B trash report.txt: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/files/"+subDir, cookieB, nil, nil); r.Code != 204 {
		t.Fatalf("B trash SubProject: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/files/"+purgedActorFileID, cookieP, nil, nil); r.Code != 204 {
		t.Fatalf("P trash purged-actor.txt: %d %s", r.Code, r.Body.String())
	}
	d.rows("delete from users where id='tr-p'")
	if r := callDrive("DELETE", "/api/v1/files/"+ownID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("A trash owner-note.txt: %d %s", r.Code, r.Body.String())
	}
	d.rows("update files set deleted=now(),deleted_by=null where id=$1", legacyID)

	itemsA, rawA := trashByID(cookieA)
	for _, forbidden := range []string{"_deletedBy", "tr-b", "tr-c", "tr-r", "tr-p", "trash-owner@example.test", "trash-b@example.test", "trash-c@example.test", "trash-r@example.test", "trash-p@example.test"} {
		if strings.Contains(rawA, forbidden) {
			t.Fatalf("SHR-07 owner trash leaked forbidden email or internal ID %q: %s", forbidden, rawA)
		}
	}
	if got := itemsA[reportID]; got == nil || got.s("deletedByName") != "成员小乙" || !got.b("deletedByOther") || got.has("deletedBySelf") {
		t.Fatalf("SHR-07 expected report.txt deleted by 成员小乙, got %v", got)
	}
	if got := itemsA[subDir]; got == nil || got.s("deletedByName") != "成员小乙" || !got.b("deletedByOther") || got.has("deletedBySelf") {
		t.Fatalf("SHR-07 expected SubProject deleted by 成员小乙, got %v", got)
	}
	if got := itemsA[ownID]; got == nil || got.s("deletedByName") != "所有者阳子" || !got.b("deletedBySelf") || got.has("deletedByOther") {
		t.Fatalf("expected owner-note.txt marked deletedBySelf, got %v", got)
	}
	if got := itemsA[legacyID]; got == nil || got.has("deletedByName") || got.has("deletedByOther") || got.has("deletedBySelf") {
		t.Fatalf("legacy row with NULL deleted_by must not guess deleter, got %v", got)
	}
	if got := itemsA[purgedActorFileID]; got == nil || got.has("deletedByName") || got.has("deletedByOther") || got.has("deletedBySelf") {
		t.Fatalf("row referencing purged user must omit deletedByName without leaking ID, got %v", got)
	}

	// Verify existing permissions/visibility unchanged: B sees only own deletions, C & R see none, C cannot restore B's deletion.
	itemsB, rawB := trashByID(cookieB)
	if strings.Contains(rawB, "_deletedBy") || strings.Contains(rawB, "trash-owner@example.test") {
		t.Fatalf("sharee trash leaked internal field/email: %s", rawB)
	}
	if len(itemsB) != 2 || itemsB[reportID] == nil || !itemsB[reportID].b("deletedBySelf") || itemsB[reportID].has("deletedByOther") {
		t.Fatalf("B trash expected 2 self-deleted items, got %v", itemsB)
	}
	if itemsC, _ := trashByID(cookieC); len(itemsC) != 0 {
		t.Fatalf("C must not see items deleted by B, got %v", itemsC)
	}
	if r := callDrive("POST", "/api/v1/files/"+reportID+"/restore", cookieC, nil, nil); r.Code != 404 {
		t.Fatalf("C restoring B-deleted file must fail 404, got %d", r.Code)
	}
	if itemsR, _ := trashByID(cookieR); len(itemsR) != 0 {
		t.Fatalf("read-only sharee R must see 0 trash items, got %v", itemsR)
	}

	// 2. Owner A restores report.txt (clearing deleted_by), then Sharee C (username fallback) deletes it again.
	if r := callDrive("POST", "/api/v1/files/"+reportID+"/restore", cookieA, nil, nil); r.Code != 200 {
		t.Fatalf("A restore report.txt failed: %d %s", r.Code, r.Body.String())
	}
	if dbDelBy := d.one("select coalesce(deleted_by,'') v from files where id=$1", reportID).s("v"); dbDelBy != "" {
		t.Fatalf("restore must clear files.deleted_by, got %q", dbDelBy)
	}
	if r := callDrive("DELETE", "/api/v1/files/"+reportID, cookieC, nil, nil); r.Code != 204 {
		t.Fatalf("C re-trash report.txt failed: %d %s", r.Code, r.Body.String())
	}
	itemsA2, rawA2 := trashByID(cookieA)
	if strings.Contains(rawA2, "trash-c@example.test") || strings.Contains(rawA2, "tr-c") {
		t.Fatalf("re-trash owner view leaked C email or ID: %s", rawA2)
	}
	if got := itemsA2[reportID]; got == nil || got.s("deletedByName") != "member_c_handle" || !got.b("deletedByOther") || got.has("deletedBySelf") {
		t.Fatalf("after restore + C re-trash, expected deletedByName=member_c_handle (not B), got %v", got)
	}

	// 3. Revoking C and disabling B keeps owner A's deleter attribution intact while C loses trash visibility.
	if r := callDrive("DELETE", "/api/v1/shares/"+shareCID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("revoke C failed: %d %s", r.Code, r.Body.String())
	}
	d.rows("update users set status='disabled' where id='tr-b'")
	if itemsCAfter, _ := trashByID(cookieC); len(itemsCAfter) != 0 {
		t.Fatalf("revoked C must lose trash visibility, got %v", itemsCAfter)
	}
	itemsA3, _ := trashByID(cookieA)
	if got := itemsA3[reportID]; got == nil || got.s("deletedByName") != "member_c_handle" || !got.b("deletedByOther") {
		t.Fatalf("after revoking C, owner trash must keep deleter attribution, got %v", got)
	}
	if got := itemsA3[subDir]; got == nil || got.s("deletedByName") != "成员小乙" || !got.b("deletedByOther") {
		t.Fatalf("after disabling B, owner trash must keep deleter attribution, got %v", got)
	}

	// 4. Owner A restores report.txt and trashes it themselves -> switches cleanly from deletedByOther to deletedBySelf.
	if r := callDrive("POST", "/api/v1/files/"+reportID+"/restore", cookieA, nil, nil); r.Code != 200 {
		t.Fatalf("A second restore report.txt failed: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/files/"+reportID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("A self-trash report.txt failed: %d %s", r.Code, r.Body.String())
	}
	itemsA4, _ := trashByID(cookieA)
	if got := itemsA4[reportID]; got == nil || got.s("deletedByName") != "所有者阳子" || !got.b("deletedBySelf") || got.has("deletedByOther") {
		t.Fatalf("after A self-trash, expected deletedBySelf without stale member attribution, got %v", got)
	}
}
