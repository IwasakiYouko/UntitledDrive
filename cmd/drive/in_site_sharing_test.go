// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestInSiteSharingUserOpsOwnerBadgeSharedViewAndNonEnumeration(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "shr-a", "user", 64<<20)
	cookieB := seedUserSession(d, "shr-b", "user", 64<<20)
	_ = seedUserSession(d, "shr-d", "user", 64<<20)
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
	_, d := setupSharedDriveFixture(t)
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

func TestShareeTrashScopedViewAndRestoreAfterUndoBoundary(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "shrt-a", "user", 64<<20)
	cookieB := seedUserSession(d, "shrt-b", "user", 64<<20)
	cookieC := seedUserSession(d, "shrt-c", "user", 64<<20)
	cookieR := seedUserSession(d, "shrt-r", "user", 64<<20)
	d.rows("update users set display_name='所有者阳子',email='shrt-owner@example.test',verified=true where id='shrt-a'")
	d.rows("update users set display_name='成员小乙',email='shrt-b@example.test',verified=true where id='shrt-b'")
	d.rows("update users set display_name='成员小丙',email='shrt-c@example.test',verified=true where id='shrt-c'")
	d.rows("update users set display_name='只读丁',email='shrt-r@example.test',verified=true where id='shrt-r'")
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
			t.Fatalf("share %s: %d %s", email, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	secretParent := mkdir(cookieA, "", "OwnerSecretTop")
	teamDocs := mkdir(cookieA, secretParent, "TeamDocs")
	subA := mkdir(cookieA, teamDocs, "SubA")
	otherShared := mkdir(cookieA, secretParent, "OtherShared")
	bDocID := upload(cookieA, subA, "b-doc.txt", "b-original-payload")
	cDocID := upload(cookieA, subA, "c-doc.txt", "c-payload")
	aSharedDelID := upload(cookieA, subA, "a-shared-del.txt", "a-shared-payload")
	ownerPrivateID := upload(cookieA, secretParent, "owner-private.txt", "owner-secret-payload")
	otherBID := upload(cookieA, otherShared, "other-b.txt", "other-shared-payload")

	shareBID := shareFolder(teamDocs, "shrt-b@example.test", "write")
	_ = shareFolder(teamDocs, "shrt-c@example.test", "write")
	_ = shareFolder(teamDocs, "shrt-r@example.test", "read")
	_ = shareFolder(otherShared, "shrt-b@example.test", "write")

	// B deletes b-doc.txt (in TeamDocs/SubA) and other-b.txt (in OtherShared);
	// C deletes c-doc.txt; A deletes a-shared-del.txt and owner-private.txt.
	for _, tc := range []struct {
		who string
		fid string
	}{
		{cookieB, bDocID},
		{cookieB, otherBID},
		{cookieC, cDocID},
		{cookieA, aSharedDelID},
		{cookieA, ownerPrivateID},
	} {
		if r := callDrive("DELETE", "/api/v1/files/"+tc.fid, tc.who, nil, nil); r.Code != 204 {
			t.Fatalf("delete %s: %d %s", tc.fid, r.Code, r.Body.String())
		}
	}

	// 1. Scoped shared-folder trash view for B under TeamDocs: ONLY B's own deletion inside TeamDocs,
	// with path starting at share root, ownerName set, zero ancestor/email/owner-trash/other-sharee leaks.
	scopedRec := callDrive("GET", "/api/v1/files?view=trash&parentId="+teamDocs, cookieB, nil, nil)
	if scopedRec.Code != 200 {
		t.Fatalf("B scoped trash failed: %d %s", scopedRec.Code, scopedRec.Body.String())
	}
	rawScoped := scopedRec.Body.String()
	for _, forbidden := range []string{"OwnerSecretTop", secretParent, "owner-private.txt", "a-shared-del.txt", "c-doc.txt", "other-b.txt", "shrt-owner@example.test", "shrt-c@example.test", "_deletedBy"} {
		if strings.Contains(rawScoped, forbidden) {
			t.Fatalf("scoped shared trash leaked forbidden info %q: %s", forbidden, rawScoped)
		}
	}
	scopedBody := decodeJSON(t, scopedRec)
	cur := M(scopedBody["current"].(map[string]any))
	if cur.s("id") != teamDocs || cur.s("permission") != "write" || cur.s("ownerName") != "所有者阳子" || cur.s("shareRootId") != teamDocs {
		t.Fatalf("unexpected scoped trash current metadata: %v", cur)
	}
	crumbs := scopedBody["breadcrumbs"].([]any)
	if len(crumbs) != 1 || M(crumbs[0].(map[string]any)).s("id") != teamDocs {
		t.Fatalf("scoped trash breadcrumbs must start at share root only, got %v", crumbs)
	}
	scopedItems := scopedBody["items"].([]any)
	if len(scopedItems) != 1 {
		t.Fatalf("B scoped trash under TeamDocs expected 1 item, got %d (%v)", len(scopedItems), scopedItems)
	}
	bItem := M(scopedItems[0].(map[string]any))
	if bItem.s("id") != bDocID || bItem.s("path") != "TeamDocs/SubA" || bItem.s("ownerName") != "所有者阳子" || bItem.s("shareRootId") != teamDocs || !bItem.b("deletedBySelf") {
		t.Fatalf("unexpected B scoped trash item metadata: %v", bItem)
	}

	// Global trash for B includes both TeamDocs and OtherShared deletions with visible paths and ownerName, still 0 ancestor leaks.
	globalRec := callDrive("GET", "/api/v1/files?view=trash", cookieB, nil, nil)
	if globalRec.Code != 200 {
		t.Fatalf("B global trash failed: %d %s", globalRec.Code, globalRec.Body.String())
	}
	if strings.Contains(globalRec.Body.String(), "OwnerSecretTop") || strings.Contains(globalRec.Body.String(), "owner-private.txt") || strings.Contains(globalRec.Body.String(), "c-doc.txt") {
		t.Fatalf("B global trash leaked forbidden items/ancestors: %s", globalRec.Body.String())
	}
	if gItems := decodeJSON(t, globalRec)["items"].([]any); len(gItems) != 2 {
		t.Fatalf("B global trash expected 2 self-deleted shared items, got %d", len(gItems))
	}

	// Read-only sharee R scoped trash sees current.permission=read and 0 items.
	roRec := callDrive("GET", "/api/v1/files?view=trash&parentId="+teamDocs, cookieR, nil, nil)
	if roRec.Code != 200 {
		t.Fatalf("R scoped trash failed: %d %s", roRec.Code, roRec.Body.String())
	}
	roBody := decodeJSON(t, roRec)
	if M(roBody["current"].(map[string]any)).s("permission") != "read" || len(roBody["items"].([]any)) != 0 {
		t.Fatalf("read-only sharee R expected permission=read and 0 trash items, got %v", roBody)
	}

	// 2. B cannot purge shared item (403) and calling DELETE /trash only affects personal trash (never touches A's shared item).
	if r := callDrive("DELETE", "/api/v1/files/"+bDocID+"/purge", cookieB, nil, nil); r.Code != 403 {
		t.Fatalf("sharee purge expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/trash", cookieB, nil, nil); r.Code != 204 {
		t.Fatalf("B DELETE /trash expected 204, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/files?view=trash&parentId="+teamDocs, cookieB, nil, nil); r.Code != 200 || len(decodeJSON(t, r)["items"].([]any)) != 1 {
		t.Fatalf("B DELETE /trash must not empty owner's shared item: %d %s", r.Code, r.Body.String())
	}

	// 3. After undo window, B restores b-doc.txt via formal batch restore with guard specs; original content returns to SubA.
	restorePayload := fmt.Sprintf(`{"action":"restore","partial":true,"conflict":"rename","items":[{"id":%q,"expectedParentId":%q,"expectedName":%q,"expectedDeletedAt":%q,"expectedUpdatedAt":%q,"expectedVersionId":%q}]}`,
		bDocID, bItem.s("parentId"), bItem.s("name"), bItem.s("deletedAt"), bItem.s("updatedAt"), bItem.s("versionId"))
	restRec := callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(restorePayload), jsonHdr)
	if restRec.Code != 200 {
		t.Fatalf("B batch restore failed: %d %s", restRec.Code, restRec.Body.String())
	}
	restBody := decodeJSON(t, restRec)
	if succ := restBody["succeeded"].([]any); len(succ) != 1 || fmt.Sprint(succ[0]) != bDocID {
		t.Fatalf("expected B restore succeeded=[%s], got %v", bDocID, restBody)
	}
	dlRec := callDrive("GET", "/api/v1/files/"+bDocID+"/download", cookieB, nil, nil)
	if dlRec.Code != 200 || dlRec.Body.String() != "b-original-payload" {
		t.Fatalf("restored file content mismatch: %d %q", dlRec.Code, dlRec.Body.String())
	}
	if n := d.one("select count(*) n from changes where file=$1 and action='restore' and actor='shrt-b'", bDocID).n("n"); n != 1 {
		t.Fatalf("expected restore recorded in changes with actor=shrt-b, got %d", n)
	}

	// 4. Name collision on restore auto-renames without overwriting owner's new file.
	if r := callDrive("DELETE", "/api/v1/files/"+bDocID, cookieB, nil, nil); r.Code != 204 {
		t.Fatalf("B second delete failed: %d", r.Code)
	}
	newSameID := upload(cookieA, subA, "b-doc.txt", "owner-new-payload")
	scoped2 := decodeJSON(t, callDrive("GET", "/api/v1/files?view=trash&parentId="+teamDocs, cookieB, nil, nil))["items"].([]any)
	bItem2 := M(scoped2[0].(map[string]any))
	restorePayload2 := fmt.Sprintf(`{"action":"restore","partial":true,"conflict":"rename","items":[{"id":%q,"expectedParentId":%q,"expectedName":%q,"expectedDeletedAt":%q,"expectedUpdatedAt":%q,"expectedVersionId":%q}]}`,
		bDocID, bItem2.s("parentId"), bItem2.s("name"), bItem2.s("deletedAt"), bItem2.s("updatedAt"), bItem2.s("versionId"))
	restRec2 := callDrive("POST", "/api/v1/files/batch", cookieB, strings.NewReader(restorePayload2), jsonHdr)
	if restRec2.Code != 200 {
		t.Fatalf("B collision restore failed: %d %s", restRec2.Code, restRec2.Body.String())
	}
	resArr := decodeJSON(t, restRec2)["results"].([]any)
	if len(resArr) != 1 || M(resArr[0].(map[string]any)).s("renamedFrom") != "b-doc.txt" || M(resArr[0].(map[string]any)).s("name") == "b-doc.txt" {
		t.Fatalf("expected auto-renamed restore on collision, got %v", resArr)
	}
	if dlNew := callDrive("GET", "/api/v1/files/"+newSameID+"/download", cookieA, nil, nil); dlNew.Code != 200 || dlNew.Body.String() != "owner-new-payload" {
		t.Fatalf("owner's live file must remain intact after sharee collision restore: %d %q", dlNew.Code, dlNew.Body.String())
	}

	// 5. Downgrading B to read-only immediately hides B's deleted item in scoped trash and blocks restore; revoking returns 404.
	if r := callDrive("DELETE", "/api/v1/files/"+bDocID, cookieB, nil, nil); r.Code != 204 {
		t.Fatalf("B third delete failed: %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/shares/"+shareBID, cookieA, strings.NewReader(`{"permission":"read"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("downgrade B to read failed: %d %s", r.Code, r.Body.String())
	}
	downRec := callDrive("GET", "/api/v1/files?view=trash&parentId="+teamDocs, cookieB, nil, nil)
	if downRec.Code != 200 {
		t.Fatalf("downgraded B scoped trash failed: %d %s", downRec.Code, downRec.Body.String())
	}
	downBody := decodeJSON(t, downRec)
	if M(downBody["current"].(map[string]any)).s("permission") != "read" || len(downBody["items"].([]any)) != 0 {
		t.Fatalf("downgraded B must see permission=read and 0 trash items, got %v", downBody)
	}
	if r := callDrive("POST", "/api/v1/files/"+bDocID+"/restore", cookieB, nil, nil); r.Code != 404 {
		t.Fatalf("downgraded B restore expected 404, got %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/shares/"+shareBID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("revoke B failed: %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/files?view=trash&parentId="+teamDocs, cookieB, nil, nil); r.Code != 404 {
		t.Fatalf("revoked B scoped trash expected 404, got %d", r.Code)
	}
}

func TestInSiteShareOptionalNoteValidationIsolationAuditAndBackupRestore(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	if d.one("select v from storage_revision where v=23") == nil {
		t.Fatal("expected storage_revision=23 for shares_001.sql")
	}
	_ = seedUserSession(d, "shn-sa", "superadmin", 64<<20)
	cookieA := seedUserSession(d, "shn-a", "user", 64<<20)
	cookieB := seedUserSession(d, "shn-b", "user", 64<<20)
	cookieD := seedUserSession(d, "shn-d", "user", 64<<20)
	d.rows("update users set display_name='所有者阳子',email='shn-owner@example.test',verified=true where id='shn-a'")
	d.rows("update users set display_name='成员小乙',email='shn-b@example.test',verified=true where id='shn-b'")
	d.rows("update users set display_name='成员小丁',email='shn-d@example.test',verified=true where id='shn-d'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"parentId":"","name":"NoteDocs"}`), jsonHdr)
	if mkRec.Code != 200 {
		t.Fatalf("mkdir NoteDocs: %d %s", mkRec.Code, mkRec.Body.String())
	}
	folderID := decodeJSON(t, mkRec).s("id")

	// 1. Multi-byte UTF-8 length validation: 201 Chinese chars & 201 4-byte emojis rejected; control char rejected.
	cjk200 := strings.Repeat("中", 200)
	cjk201 := strings.Repeat("中", 201)
	emoji200 := strings.Repeat("😀", 200)
	emoji201 := strings.Repeat("😀", 201)
	for _, over := range []string{cjk201, emoji201} {
		r := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shn-b@example.test","permission":"read","note":%q}`, folderID, over)), jsonHdr)
		if r.Code != 400 || decodeJSON(t, r).s("code") != "share_note_too_long" {
			t.Fatalf("over-limit note expected 400 share_note_too_long, got %d %s", r.Code, r.Body.String())
		}
	}
	if r := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shn-b@example.test","permission":"read","note":"bad\u0007ctrl"}`, folderID)), jsonHdr); r.Code != 400 {
		t.Fatalf("control char in note expected 400, got %d %s", r.Code, r.Body.String())
	}

	// 2. Empty/omitted note stays backwards-compatible (D gets no note, no 附言 line in notification).
	rD := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shn-d@example.test","permission":"read"}`, folderID)), jsonHdr)
	if rD.Code != 200 {
		t.Fatalf("share without note to D failed: %d %s", rD.Code, rD.Body.String())
	}
	if nD := d.one("select message from notifications where uid='shn-d' order by id desc limit 1").s("message"); strings.Contains(nD, "附言") {
		t.Fatalf("share without note must not append 附言 line: %q", nD)
	}

	// 3. Exactly 200 Chinese chars & 200 4-byte emojis accepted; plain-text special chars preserved verbatim.
	r200 := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shn-b@example.test","permission":"read","note":%q}`, folderID, cjk200)), jsonHdr)
	if r200.Code != 200 || decodeJSON(t, r200).s("note") != cjk200 {
		t.Fatalf("200 CJK note expected 200 and verbatim note, got %d %s", r200.Code, r200.Body.String())
	}
	rEmoji := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shn-b@example.test","permission":"write","note":%q}`, folderID, emoji200)), jsonHdr)
	if rEmoji.Code != 200 || decodeJSON(t, rEmoji).s("note") != emoji200 {
		t.Fatalf("200 4-byte emoji note expected 200 and verbatim note, got %d %s", rEmoji.Code, rEmoji.Body.String())
	}

	secretNote := "仅限小乙查看 <script>alert(1)</script> 机密附言XYZ"
	rB := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shn-b@example.test","permission":"write","note":%q}`, folderID, "  "+secretNote+"  ")), jsonHdr)
	if rB.Code != 200 {
		t.Fatalf("share with plain-text note to B failed: %d %s", rB.Code, rB.Body.String())
	}
	shB := decodeJSON(t, rB)
	if shB.s("note") != secretNote {
		t.Fatalf("expected trimmed plain-text note %q, got %q", secretNote, shB.s("note"))
	}

	// 4. Recipient B sees note in notification, GET /shares, view=shared, current, and GET /files/{id}; Owner A sees it in GET /shares.
	if nB := d.one("select message from notifications where uid='shn-b' order by id desc limit 1").s("message"); !strings.Contains(nB, "附言："+secretNote) {
		t.Fatalf("recipient B notification missing plain-text note: %q", nB)
	}
	hasShareNote := func(cookie string) bool {
		rec := callDrive("GET", "/api/v1/shares", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /shares failed: %d %s", rec.Code, rec.Body.String())
		}
		for _, raw := range decodeJSON(t, rec)["items"].([]any) {
			it := M(raw.(map[string]any))
			if it.s("id") == shB.s("id") && it.s("note") == secretNote {
				return true
			}
		}
		return false
	}
	if !hasShareNote(cookieB) {
		t.Fatal("B GET /shares missing decoded plain-text note")
	}
	if !hasShareNote(cookieA) {
		t.Fatal("Owner A GET /shares missing decoded plain-text note")
	}
	shViewB := decodeJSON(t, callDrive("GET", "/api/v1/files?view=shared", cookieB, nil, nil))["items"].([]any)
	if len(shViewB) != 1 || M(shViewB[0].(map[string]any)).s("shareNote") != secretNote {
		t.Fatalf("B view=shared missing shareNote: %v", shViewB)
	}
	insideB := decodeJSON(t, callDrive("GET", "/api/v1/files?parentId="+folderID, cookieB, nil, nil))
	if M(insideB["current"].(map[string]any)).s("shareNote") != secretNote {
		t.Fatalf("B current shared folder missing shareNote: %v", insideB["current"])
	}
	detailB := decodeJSON(t, callDrive("GET", "/api/v1/files/"+folderID, cookieB, nil, nil))
	if detailB.s("shareNote") != secretNote {
		t.Fatalf("B GET /files/{id} missing shareNote: %v", detailB)
	}

	// 5. Isolation: other sharee D, public link, and audit logs MUST NEVER contain B's note text.
	for _, ep := range []string{"/api/v1/shares", "/api/v1/files?view=shared", "/api/v1/files?parentId=" + folderID, "/api/v1/files/" + folderID, "/api/v1/notifications"} {
		rec := callDrive("GET", ep, cookieD, nil, nil)
		if rec.Code != 200 || strings.Contains(rec.Body.String(), secretNote) || strings.Contains(rec.Body.String(), "机密附言XYZ") {
			t.Fatalf("other sharee D endpoint %s leaked B's note: %d %s", ep, rec.Code, rec.Body.String())
		}
	}
	shViewD := decodeJSON(t, callDrive("GET", "/api/v1/files?view=shared", cookieD, nil, nil))["items"].([]any)
	if len(shViewD) != 1 || M(shViewD[0].(map[string]any)).has("shareNote") {
		t.Fatalf("empty note for D should omit shareNote on view=shared, got %v", shViewD)
	}
	pubCreate := callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, folderID)), jsonHdr)
	if pubCreate.Code != 200 {
		t.Fatalf("create public link failed: %d %s", pubCreate.Code, pubCreate.Body.String())
	}
	pubTok := decodeJSON(t, pubCreate).s("token")
	pubRec := callDrive("GET", "/api/v1/public/"+pubTok, "", nil, nil)
	if pubRec.Code != 200 || strings.Contains(pubRec.Body.String(), secretNote) || strings.Contains(pubRec.Body.String(), "机密附言XYZ") {
		t.Fatalf("public link leaked in-site share note: %d %s", pubRec.Code, pubRec.Body.String())
	}
	// Updating permission via PATCH without note preserves existing note and never writes note to audit.
	if r := callDrive("PATCH", "/api/v1/shares/"+shB.s("id"), cookieA, strings.NewReader(`{"permission":"read"}`), jsonHdr); r.Code != 200 || decodeJSON(t, r).s("note") != secretNote {
		t.Fatalf("PATCH /shares without note must preserve note: %d %s", r.Code, r.Body.String())
	}
	if n := d.one("select count(*) n from audit where summary::text like $1 or target like $1", "%机密附言XYZ%").n("n"); n != 0 {
		t.Fatalf("audit table must NEVER store share note text, found %d rows", n)
	}

	// 6. Backup & restore compatibility: v23 snapshot preserves note; legacy pre-v23 share row without note normalizes to "".
	bkDir := filepath.Join(root, "share-note-backup")
	if err := os.MkdirAll(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bkDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_BACKUP", bkDir)
	d.rows("BEGIN")
	d.snapshot("snapshnote23")
	d.rows("COMMIT")

	legSnap := filepath.Join(bkDir, "snapshnote22")
	if err := os.MkdirAll(legSnap, 0700); err != nil {
		t.Fatal(err)
	}
	legShareLine := seal(jsonStr(M{"Table": "shares", "Row": M{"id": "old-sh1", "file": folderID, "uid": "shn-d", "permission": "read", "created": "2026-12-01T00:00:00Z"}})) + "\n"
	if err := os.WriteFile(filepath.Join(legSnap, "manifest"), []byte(legShareLine), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legSnap, "seal"), []byte(seal("snapshnote22:"+fmt.Sprintf("%x", sha256.Sum256([]byte(legShareLine))))), 0600); err != nil {
		t.Fatal(err)
	}
	var normShare M
	inspectSnapshotAssets("snapshnote22", func(r snapshotRow) { normShare = M(decode(r.Row).(map[string]any)) }, "")
	if !normShare.has("note") || normShare.s("note") != "" {
		t.Fatalf("legacy pre-v23 share snapshot row must normalize note='', got %v", normShare)
	}

	d.rows("truncate users, user_groups, user_group_members, pool_rules, files, blobs, media_metadata, packs, pack_entries, packed_staging, garbage, uploads, upload_receipts, versions, favorites, recent, shares, links, link_ranges, visits, traffic, changes, audit, history, mail_logs, notifications, sessions, challenges, login_attempts, identities, protocol_rules, site_assets, pages, page_versions, page_builtin_state, repo_sync_state, about_snapshots, jobs, node_enrollments, transfers, replicas cascade")
	d.rows("BEGIN")
	d.restoreSnapshot("snapshnote23")
	d.rows("COMMIT")
	if got := d.one("select note from shares where id=$1", shB.s("id")).s("note"); got != secretNote {
		t.Fatalf("restored v23 snapshot lost share note: got %q want %q", got, secretNote)
	}
}

func TestInSiteShareCreateIdempotencyKeyDedupConflictAndIntentionalUpdate(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "shi-a", "user", 64<<20)
	cookieB := seedUserSession(d, "shi-b", "user", 64<<20)
	_ = seedUserSession(d, "shi-d", "user", 64<<20)
	d.rows("update users set display_name='所有者甲',email='shi-a@example.test',verified=true where id='shi-a'")
	d.rows("update users set display_name='成员乙',email='shi-b@example.test',verified=true where id='shi-b'")
	d.rows("update users set display_name='成员丁',email='shi-d@example.test',verified=true where id='shi-d'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	withKey := func(k string) map[string]string {
		return map[string]string{"Content-Type": "application/json", "Idempotency-Key": k}
	}
	mkdir := func(cookie, name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":"","name":%q}`, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	folder1 := mkdir(cookieA, "IdempFolder1")
	folder2 := mkdir(cookieA, "IdempFolder2")
	folderB := mkdir(cookieB, "IdempFolderB")

	// 1. Malformed Idempotency-Key rejected; existing permission checks preserved.
	if r := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shi-b@example.test","permission":"read"}`, folder1)), withKey("not-a-uuid")); r.Code != 400 {
		t.Fatalf("malformed Idempotency-Key expected 400, got %d %s", r.Code, r.Body.String())
	}
	kPerm := "00000000-0000-4000-8000-000000000001"
	if r := callDrive("POST", "/api/v1/shares", cookieB, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shi-d@example.test","permission":"read"}`, folder1)), withKey(kPerm)); r.Code != 404 {
		t.Fatalf("non-owner POST /shares with Idempotency-Key expected 404, got %d %s", r.Code, r.Body.String())
	}

	// 2. Failed request (404 share_target_unavailable) rolls back and does NOT poison the key.
	kFail := "00000000-0000-4000-8000-000000000002"
	if r := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"nobody@example.test","permission":"read"}`, folder1)), withKey(kFail)); r.Code != 404 || decodeJSON(t, r).s("code") != "share_target_unavailable" {
		t.Fatalf("missing target expected 404 share_target_unavailable, got %d %s", r.Code, r.Body.String())
	}
	rAfterFail := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shi-b@example.test","permission":"read","note":"初次共享密文检验"}`, folder1)), withKey(kFail))
	if rAfterFail.Code != 200 {
		t.Fatalf("reusing key after rolled-back 404 failed: %d %s", rAfterFail.Code, rAfterFail.Body.String())
	}
	storedRow := d.one("select payload from challenges where digest=$1 and purpose=$2", shareCreateIdempotencyDigest("shi-a", kFail), shareCreateIdempotencyPurpose)
	if storedRow == nil || strings.Contains(storedRow.s("payload"), "初次共享密文检验") {
		t.Fatalf("expected sealed idempotency challenge without plaintext note, got %v", storedRow)
	}

	// 3. Concurrent double-submit & lost-response retry with same key + same body execute strictly once.
	k1 := "11111111-1111-4111-8111-111111111111"
	body1 := fmt.Sprintf(`{"fileId":%q,"email":"shi-b@example.test","permission":"read","note":"请查收项目资料"}`, folder2)
	recs := make([]*httptest.ResponseRecorder, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			recs[idx] = callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(body1), withKey(k1))
		}(i)
	}
	close(start)
	wg.Wait()
	if recs[0].Code != 200 || recs[1].Code != 200 {
		t.Fatalf("concurrent duplicate POST /shares expected 200/200, got %d/%d", recs[0].Code, recs[1].Code)
	}
	firstResp := decodeJSON(t, recs[0])
	secondResp := decodeJSON(t, recs[1])
	for _, field := range []string{"id", "fileId", "userId", "permission", "note", "createdAt"} {
		if firstResp.s(field) != secondResp.s(field) {
			t.Fatalf("concurrent retry field %s mismatch: %q vs %q", field, firstResp.s(field), secondResp.s(field))
		}
	}
	// Sequential retry with uppercase UUID hex also replays exact first result without duplicating side effects.
	thirdRec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(body1), withKey(strings.ToUpper(k1)))
	if thirdRec.Code != 200 || decodeJSON(t, thirdRec).s("id") != firstResp.s("id") {
		t.Fatalf("uppercase UUID retry expected 200 same share id, got %d %s", thirdRec.Code, thirdRec.Body.String())
	}
	countSideEffects := func() (int64, int64, int64, int64) {
		sharesN := d.one("select count(*) n from shares where file=$1 and uid='shi-b'", folder2).n("n")
		notifN := d.one("select count(*) n from notifications where uid='shi-b' and message like '%IdempFolder2%'").n("n")
		auditN := d.one("select count(*) n from audit where actor='shi-a' and action='share-create' and summary->>'fileId'=$1", folder2).n("n")
		chgN := d.one("select count(*) n from changes where owner='shi-a' and file=$1 and action='share'", folder2).n("n")
		return sharesN, notifN, auditN, chgN
	}
	if sN, nN, aN, cN := countSideEffects(); sN != 1 || nN != 1 || aN != 1 || cN != 1 {
		t.Fatalf("expected exactly 1 share/notif/audit/change after concurrent + sequential retries, got shares=%d notif=%d audit=%d changes=%d", sN, nN, aN, cN)
	}

	// 4. Same user + same key + DIFFERENT request body -> 409 idempotency_conflict, zero side effects.
	conflicts := []string{
		fmt.Sprintf(`{"fileId":%q,"email":"shi-b@example.test","permission":"write","note":"请查收项目资料"}`, folder2),
		fmt.Sprintf(`{"fileId":%q,"email":"shi-b@example.test","permission":"read","note":"修改后的附言"}`, folder2),
		fmt.Sprintf(`{"fileId":%q,"email":"shi-b@example.test","permission":"read"}`, folder2),
		fmt.Sprintf(`{"fileId":%q,"email":"shi-d@example.test","permission":"read","note":"请查收项目资料"}`, folder2),
		fmt.Sprintf(`{"fileId":%q,"email":"shi-b@example.test","permission":"read","note":"请查收项目资料"}`, folder1),
	}
	for i, cb := range conflicts {
		rec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(cb), withKey(k1))
		if rec.Code != 409 || decodeJSON(t, rec).s("code") != "idempotency_conflict" {
			t.Fatalf("conflict case %d expected 409 idempotency_conflict, got %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if d.one("select count(*) n from shares where file=$1 and uid='shi-d'", folder2).n("n") != 0 {
		t.Fatal("conflict request must not grant access to shi-d")
	}
	if sN, nN, aN, cN := countSideEffects(); sN != 1 || nN != 1 || aN != 1 || cN != 1 {
		t.Fatalf("conflict requests must not add side effects, got shares=%d notif=%d audit=%d changes=%d", sN, nN, aN, cN)
	}

	// 5. Cross-user isolation: another user reusing the exact same UUID succeeds independently.
	rOtherUser := callDrive("POST", "/api/v1/shares", cookieB, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shi-d@example.test","permission":"read"}`, folderB)), withKey(k1))
	if rOtherUser.Code != 200 {
		t.Fatalf("different user with same UUID expected 200, got %d %s", rOtherUser.Code, rOtherUser.Body.String())
	}

	// 6. Delayed stale retry does NOT overwrite newer PATCH or resurrect a revoked share;
	// intentional re-share with a NEW Idempotency-Key executes normally.
	if r := callDrive("PATCH", "/api/v1/shares/"+firstResp.s("id"), cookieA, strings.NewReader(`{"permission":"write"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("PATCH share failed: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(body1), withKey(k1)); r.Code != 200 || decodeJSON(t, r).s("permission") != "read" {
		t.Fatalf("replaying k1 should return first response, got %d %s", r.Code, r.Body.String())
	}
	if permNow := d.one("select permission from shares where id=$1", firstResp.s("id")).s("permission"); permNow != "write" {
		t.Fatalf("replaying stale k1 must not downgrade current permission, got %q", permNow)
	}
	if r := callDrive("DELETE", "/api/v1/shares/"+firstResp.s("id"), cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("DELETE share failed: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(body1), withKey(k1)); r.Code != 200 {
		t.Fatalf("delayed retry after revoke expected cached 200, got %d %s", r.Code, r.Body.String())
	}
	if d.one("select count(*) n from shares where file=$1 and uid='shi-b'", folder2).n("n") != 0 {
		t.Fatal("delayed stale retry must NOT resurrect revoked share")
	}
	k2 := "22222222-2222-4222-8222-222222222222"
	rReshare := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shi-b@example.test","permission":"write","note":"重新开启协作"}`, folder2)), withKey(k2))
	if rReshare.Code != 200 {
		t.Fatalf("intentional re-share with new Idempotency-Key failed: %d %s", rReshare.Code, rReshare.Body.String())
	}
	if got := d.one("select permission,note from shares where file=$1 and uid='shi-b'", folder2); got == nil || got.s("permission") != "write" || got.s("note") != "重新开启协作" {
		t.Fatalf("intentional re-share DB state mismatch: %v", got)
	}
	if sN, nN, aN, cN := countSideEffects(); sN != 1 || nN != 2 || aN != 2 || cN != 2 {
		t.Fatalf("intentional re-share should increment notif/audit/changes to 2, got shares=%d notif=%d audit=%d changes=%d", sN, nN, aN, cN)
	}

	// 7. Expired (>24h) key allows fresh execution; legacy client without Idempotency-Key remains compatible.
	d.rows("update challenges set expires=now()-interval '1 second' where digest=$1 and purpose=$2", shareCreateIdempotencyDigest("shi-a", k2), shareCreateIdempotencyPurpose)
	rExpiredReuse := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shi-b@example.test","permission":"read","note":"过期后新提交"}`, folder2)), withKey(k2))
	if rExpiredReuse.Code != 200 || decodeJSON(t, rExpiredReuse).s("permission") != "read" {
		t.Fatalf("expired Idempotency-Key should execute freshly, got %d %s", rExpiredReuse.Code, rExpiredReuse.Body.String())
	}
	if sN, nN, aN, cN := countSideEffects(); sN != 1 || nN != 3 || aN != 3 || cN != 3 {
		t.Fatalf("expired key fresh execution should increment side effects to 3, got shares=%d notif=%d audit=%d changes=%d", sN, nN, aN, cN)
	}
	rLegacy := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"shi-b@example.test","permission":"write"}`, folder2)), jsonHdr)
	if rLegacy.Code != 200 || decodeJSON(t, rLegacy).s("permission") != "write" {
		t.Fatalf("legacy client without Idempotency-Key expected 200, got %d %s", rLegacy.Code, rLegacy.Body.String())
	}
}

func TestReadOnlyShareeShareInfoDetailAndForbiddenManageActions(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "ro-a", "user", 64<<20)
	cookieB := seedUserSession(d, "ro-b", "user", 64<<20)
	_ = seedUserSession(d, "ro-d", "user", 64<<20)
	d.rows("update users set display_name='所有者甲',email='ro-a@example.test',verified=true where id='ro-a'")
	d.rows("update users set display_name='只读乙',email='ro-b@example.test',verified=true where id='ro-b'")
	d.rows("update users set display_name='协作者丁',email='ro-d@example.test',verified=true where id='ro-d'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	mkdir := func(cookie, parentID, name string) string {
		t.Helper()
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	secretParent := mkdir(cookieA, "", "OwnerHiddenAncestor")
	teamDocs := mkdir(cookieA, secretParent, "ReadOnlyTeam")
	subDir := mkdir(cookieA, teamDocs, "DocsSub")
	fBuf, fCT := multipartBody(t, subDir, "spec.txt", []byte("readonly-spec-v1"))
	fRec := callDrive("POST", "/api/v1/files", cookieA, fBuf, map[string]string{"Content-Type": fCT})
	if fRec.Code != 200 {
		t.Fatalf("upload spec.txt failed: %d %s", fRec.Code, fRec.Body.String())
	}
	specID := decodeJSON(t, fRec).s("id")

	// Owner shares ReadOnlyTeam to B (read, with B's note), to D (write, with D's private note), and creates a public link.
	shB := decodeJSON(t, callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"ro-b@example.test","permission":"read","note":"请仅查阅规范文档"}`, teamDocs)), jsonHdr))
	shD := decodeJSON(t, callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"ro-d@example.test","permission":"write","note":"仅限小丁的内部附言SECRET"}`, teamDocs)), jsonHdr))
	shareBID, shareDID := shB.s("id"), shD.s("id")
	if shareBID == "" || shareDID == "" {
		t.Fatalf("failed seeding shares: B=%v D=%v", shB, shD)
	}
	pubLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, teamDocs)), jsonHdr))
	pubTok := pubLink.s("token")
	if pubTok == "" {
		t.Fatalf("expected public link token: %v", pubLink)
	}

	checkNoLeaks := func(label, body string) {
		t.Helper()
		for _, bad := range []string{"OwnerHiddenAncestor", secretParent, "ro-a@example.test", "ro-d@example.test", "协作者丁", "仅限小丁的内部附言SECRET", pubTok, "shareCount", "activeLinkCount", "inheritedShare"} {
			if strings.Contains(body, bad) {
				t.Fatalf("%s leaked forbidden data %q: %s", label, bad, body)
			}
		}
	}

	// 1. Read-only sharee B inspects shared root detail (FILE-15 / UI-04).
	rootDetailRec := callDrive("GET", "/api/v1/files/"+teamDocs, cookieB, nil, nil)
	if rootDetailRec.Code != 200 {
		t.Fatalf("B GET /files/{root} failed: %d %s", rootDetailRec.Code, rootDetailRec.Body.String())
	}
	checkNoLeaks("rootDetail", rootDetailRec.Body.String())
	rootDetail := decodeJSON(t, rootDetailRec)
	if !rootDetail.b("sharedWithMe") || rootDetail.s("shareScope") != "root" || rootDetail.s("permission") != "read" ||
		rootDetail.s("ownerName") != "所有者甲" || rootDetail.s("sharedAt") == "" || rootDetail.s("shareId") != shareBID ||
		rootDetail.s("shareNote") != "请仅查阅规范文档" || rootDetail.s("parentId") != "" || rootDetail.s("path") != "" {
		t.Fatalf("read-only root detail mismatch: %v", rootDetail)
	}

	// 2. Read-only sharee B inspects inherited nested file detail: sees own share info & relative path from share root, no shareId/ancestors/other members.
	childDetailRec := callDrive("GET", "/api/v1/files/"+specID, cookieB, nil, nil)
	if childDetailRec.Code != 200 {
		t.Fatalf("B GET /files/{spec} failed: %d %s", childDetailRec.Code, childDetailRec.Body.String())
	}
	checkNoLeaks("childDetail", childDetailRec.Body.String())
	childDetail := decodeJSON(t, childDetailRec)
	if !childDetail.b("sharedWithMe") || childDetail.s("shareScope") != "inherited" || childDetail.s("permission") != "read" ||
		childDetail.s("ownerName") != "所有者甲" || childDetail.s("sharedAt") == "" || childDetail.s("shareNote") != "请仅查阅规范文档" ||
		childDetail.s("path") != "ReadOnlyTeam/DocsSub" || childDetail.has("shareId") {
		t.Fatalf("read-only inherited child detail mismatch: %v", childDetail)
	}

	// 3. Browsing inside subfolder returns current read-only share info and scoped breadcrumbs (no ancestor above share root).
	subBrowseRec := callDrive("GET", "/api/v1/files?parentId="+subDir, cookieB, nil, nil)
	if subBrowseRec.Code != 200 {
		t.Fatalf("B browse DocsSub failed: %d %s", subBrowseRec.Code, subBrowseRec.Body.String())
	}
	checkNoLeaks("subBrowse", subBrowseRec.Body.String())
	subBrowse := decodeJSON(t, subBrowseRec)
	cur := M(subBrowse["current"].(map[string]any))
	if cur.s("ownerName") != "所有者甲" || cur.s("permission") != "read" || cur.s("shareRootId") != teamDocs || cur.s("shareId") != shareBID || cur.s("sharedAt") == "" || cur.s("shareNote") != "请仅查阅规范文档" {
		t.Fatalf("read-only subBrowse current mismatch: %v", cur)
	}

	// 4. GET /shares returns ONLY B's own row; GET /changes?fileId=... hides owner share-management events.
	sharesRec := callDrive("GET", "/api/v1/shares", cookieB, nil, nil)
	if sharesRec.Code != 200 {
		t.Fatalf("B GET /shares failed: %d %s", sharesRec.Code, sharesRec.Body.String())
	}
	checkNoLeaks("GET /shares", sharesRec.Body.String())
	if items := decodeJSON(t, sharesRec)["items"].([]any); len(items) != 1 || M(items[0].(map[string]any)).s("id") != shareBID {
		t.Fatalf("B GET /shares expected only own share row, got %v", items)
	}
	chgRec := callDrive("GET", "/api/v1/changes?fileId="+teamDocs, cookieB, nil, nil)
	if chgRec.Code != 200 {
		t.Fatalf("B GET /changes?fileId failed: %d %s", chgRec.Code, chgRec.Body.String())
	}
	for _, raw := range decodeJSON(t, chgRec)["items"].([]any) {
		act := M(raw.(map[string]any)).s("action")
		if act == "share" || act == "share-update" || act == "share-revoke" || act == "share-revoked" {
			t.Fatalf("B activity leaked owner share-management event %q", act)
		}
	}

	// 5. All share, link, manage, and write operations are rejected for read-only sharee B (FILE-15.1 / SHR-01 / UI-01.2).
	if r := callDrive("POST", "/api/v1/shares", cookieB, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"ro-d@example.test","permission":"read"}`, teamDocs)), jsonHdr); r.Code != 403 {
		t.Fatalf("read-only B POST /shares expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/links", cookieB, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, specID)), jsonHdr); r.Code != 403 {
		t.Fatalf("read-only B POST /links expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/links?fileId="+teamDocs, cookieB, nil, nil); r.Code != 200 || len(decodeJSON(t, r)["items"].([]any)) != 0 {
		t.Fatalf("read-only B GET /links must return empty list without leaking owner links: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/shares/"+shareBID, cookieB, strings.NewReader(`{"permission":"write"}`), jsonHdr); r.Code != 404 {
		t.Fatalf("read-only B PATCH own share expected 404, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/shares/"+shareDID, cookieB, nil, nil); r.Code != 404 {
		t.Fatalf("read-only B DELETE other member share expected 404, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/folders", cookieB, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":"ForbiddenDir"}`, teamDocs)), jsonHdr); r.Code != 403 {
		t.Fatalf("read-only B mkdir expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/files/"+specID, cookieB, strings.NewReader(`{"name":"renamed.txt"}`), jsonHdr); r.Code != 403 {
		t.Fatalf("read-only B rename expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/files/"+specID, cookieB, nil, nil); r.Code != 403 {
		t.Fatalf("read-only B delete expected 403, got %d %s", r.Code, r.Body.String())
	}

	// 6. Owner A retains full owner metadata & controls; revoking B immediately cuts off detail and browse access.
	ownerDetail := decodeJSON(t, callDrive("GET", "/api/v1/files/"+teamDocs, cookieA, nil, nil))
	if ownerDetail.b("sharedWithMe") || ownerDetail.n("shareCount") != 2 || ownerDetail.n("activeLinkCount") != 1 {
		t.Fatalf("owner detail metadata mismatch: %v", ownerDetail)
	}
	if r := callDrive("DELETE", "/api/v1/shares/"+shareBID, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("owner revoke B failed: %d %s", r.Code, r.Body.String())
	}
	for _, ep := range []string{"/api/v1/files/" + teamDocs, "/api/v1/files/" + specID, "/api/v1/files?parentId=" + teamDocs} {
		if r := callDrive("GET", ep, cookieB, nil, nil); r.Code != 404 {
			t.Fatalf("revoked B %s expected 404, got %d %s", ep, r.Code, r.Body.String())
		}
	}
}

func TestNestedShareSubfolderPermissionDowngradeLeaveAndRevoke(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "nshr-a", "user", 64<<20)
	cookieB := seedUserSession(d, "nshr-b", "user", 64<<20)
	d.rows("update users set display_name='所有者甲',email='nshr-a@example.test',verified=true where id='nshr-a'")
	d.rows("update users set display_name='成员乙',email='nshr-b@example.test',verified=true where id='nshr-b'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkFolder := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %q failed: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	crumbIDs := func(res M) []string {
		raw, _ := res["breadcrumbs"].([]any)
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			out = append(out, M(item.(map[string]any)).s("id"))
		}
		return out
	}

	secretTop := mkFolder(cookieA, "", "OwnerPrivateTop")
	parentDir := mkFolder(cookieA, secretTop, "DeptRoot")
	childDir := mkFolder(cookieA, parentDir, "ProjectChild")
	subDir := mkFolder(cookieA, childDir, "SubLeaf")
	bFile, ct := multipartBody(t, subDir, "note.txt", []byte("nested-share-note"))
	upRec := callDrive("POST", "/api/v1/files", cookieA, bFile, map[string]string{"Content-Type": ct})
	if upRec.Code != 200 {
		t.Fatalf("upload note.txt failed: %d %s", upRec.Code, upRec.Body.String())
	}

	// Share DeptRoot (read) and nested DeptRoot/ProjectChild (write) with B.
	shParentRec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"nshr-b@example.test","permission":"read"}`, parentDir)), jsonHdr)
	if shParentRec.Code != 200 {
		t.Fatalf("share parent failed: %d %s", shParentRec.Code, shParentRec.Body.String())
	}
	shParentID := decodeJSON(t, shParentRec).s("id")

	shChildRec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"nshr-b@example.test","permission":"write"}`, childDir)), jsonHdr)
	if shChildRec.Code != 200 {
		t.Fatalf("share child failed: %d %s", shChildRec.Code, shChildRec.Body.String())
	}
	shChildID := decodeJSON(t, shChildRec).s("id")

	// 1. Browsing SubLeaf initially resolves through ProjectChild (write) without leaking OwnerPrivateTop.
	b1Rec := callDrive("GET", "/api/v1/files?parentId="+subDir, cookieB, nil, nil)
	if b1Rec.Code != 200 || strings.Contains(b1Rec.Body.String(), "OwnerPrivateTop") {
		t.Fatalf("initial SubLeaf browse failed or leaked ancestor: %d %s", b1Rec.Code, b1Rec.Body.String())
	}
	b1 := decodeJSON(t, b1Rec)
	cur1 := M(b1["current"].(map[string]any))
	if cur1.s("id") != subDir || cur1.s("ownerId") != "nshr-a" || cur1.s("permission") != "write" ||
		cur1.s("shareRootId") != childDir || cur1.s("shareId") != shChildID {
		t.Fatalf("expected active write share on ProjectChild, got %v", cur1)
	}
	if got := strings.Join(crumbIDs(b1), ","); got != childDir+","+subDir {
		t.Fatalf("expected breadcrumbs [ProjectChild,SubLeaf], got %q", got)
	}
	curBeforeDowngrade := b1.s("changeCursor")

	// 2. Owner downgrades ProjectChild share write -> read (SHR-04): SubLeaf stays accessible via DeptRoot (read),
	// breadcrumbs expand to [DeptRoot,ProjectChild,SubLeaf], /changes advances with share-update, writes return 403.
	if r := callDrive("PATCH", "/api/v1/shares/"+shChildID, cookieA, strings.NewReader(`{"permission":"read"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("downgrade child share failed: %d %s", r.Code, r.Body.String())
	}
	chgDown := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+curBeforeDowngrade, cookieB, nil, nil))
	sawUpdate := false
	for _, raw := range chgDown["items"].([]any) {
		if M(raw.(map[string]any)).s("action") == "share-update" {
			sawUpdate = true
		}
	}
	if !sawUpdate {
		t.Fatalf("expected share-update in B /changes after downgrade, got %v", chgDown)
	}
	b2Rec := callDrive("GET", "/api/v1/files?parentId="+subDir, cookieB, nil, nil)
	if b2Rec.Code != 200 || strings.Contains(b2Rec.Body.String(), "OwnerPrivateTop") {
		t.Fatalf("downgraded SubLeaf browse failed or leaked ancestor: %d %s", b2Rec.Code, b2Rec.Body.String())
	}
	b2 := decodeJSON(t, b2Rec)
	cur2 := M(b2["current"].(map[string]any))
	if cur2.s("id") != subDir || cur2.s("ownerId") != "nshr-a" || cur2.s("permission") != "read" ||
		cur2.s("shareRootId") != parentDir || cur2.s("shareId") != shParentID {
		t.Fatalf("expected downgraded SubLeaf to fall back to DeptRoot read share, got %v", cur2)
	}
	if got := strings.Join(crumbIDs(b2), ","); got != parentDir+","+childDir+","+subDir {
		t.Fatalf("expected breadcrumbs [DeptRoot,ProjectChild,SubLeaf], got %q", got)
	}
	if r := callDrive("POST", "/api/v1/folders", cookieB, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":"Blocked"}`, subDir)), jsonHdr); r.Code != 403 {
		t.Fatalf("write after downgrade expected 403, got %d %s", r.Code, r.Body.String())
	}

	// 3. Re-upgrade ProjectChild to write, then B leaves ProjectChild share (SHR-08):
	// SubLeaf MUST remain accessible (200) via remaining valid shared path DeptRoot (read), and view=shared still shows DeptRoot.
	if r := callDrive("PATCH", "/api/v1/shares/"+shChildID, cookieA, strings.NewReader(`{"permission":"write"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("re-upgrade child share failed: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/shares/"+shChildID, cookieB, nil, nil); r.Code != 204 {
		t.Fatalf("B leave child share expected 204, got %d %s", r.Code, r.Body.String())
	}
	b3Rec := callDrive("GET", "/api/v1/files?parentId="+subDir, cookieB, nil, nil)
	if b3Rec.Code != 200 {
		t.Fatalf("SubLeaf must stay accessible via remaining DeptRoot share, got %d %s", b3Rec.Code, b3Rec.Body.String())
	}
	b3 := decodeJSON(t, b3Rec)
	cur3 := M(b3["current"].(map[string]any))
	if cur3.s("permission") != "read" || cur3.s("shareRootId") != parentDir || cur3.s("shareId") != shParentID {
		t.Fatalf("after leaving nested child share, expected remaining DeptRoot read share, got %v", cur3)
	}
	if got := strings.Join(crumbIDs(b3), ","); got != parentDir+","+childDir+","+subDir {
		t.Fatalf("expected remaining breadcrumbs [DeptRoot,ProjectChild,SubLeaf], got %q", got)
	}
	shList := decodeJSON(t, callDrive("GET", "/api/v1/files?view=shared", cookieB, nil, nil))["items"].([]any)
	if len(shList) != 1 || M(shList[0].(map[string]any)).s("id") != parentDir {
		t.Fatalf("view=shared after leaving child share expected only DeptRoot, got %v", shList)
	}
	curBeforeTrash := b3.s("changeCursor")

	// 4. Owner trashes DeptRoot (last remaining shared path): B receives opaque share-revoked marker and SubLeaf returns 404.
	if r := callDrive("DELETE", "/api/v1/files/"+parentDir, cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("owner trash DeptRoot expected 204, got %d %s", r.Code, r.Body.String())
	}
	chgTrash := decodeJSON(t, callDrive("GET", "/api/v1/changes?after="+curBeforeTrash, cookieB, nil, nil))
	sawRevoked := false
	for _, raw := range chgTrash["items"].([]any) {
		it := M(raw.(map[string]any))
		if it.s("action") == "share-revoked" && it.s("fileId") == "" {
			sawRevoked = true
		}
	}
	if !sawRevoked {
		t.Fatalf("expected opaque share-revoked marker when owner trashes shared root, got %v", chgTrash)
	}
	if r := callDrive("GET", "/api/v1/files?parentId="+subDir, cookieB, nil, nil); r.Code != 404 {
		t.Fatalf("after last shared path trashed, SubLeaf expected 404, got %d %s", r.Code, r.Body.String())
	}
}
