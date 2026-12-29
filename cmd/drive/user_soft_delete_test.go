// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strconv"
	"testing"
	"time"
)

func TestUserPendingDeleteLifecycleShareLink410AndUndo(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	supCookie := seedUserSession(d, "u-sd-sup", "superadmin", 64<<20)
	admCookie := seedUserSession(d, "u-sd-adm", "admin", 64<<20)
	peerCookie := seedUserSession(d, "u-sd-peer", "user", 64<<20)
	otherCookie := seedUserSession(d, "u-sd-other", "user", 64<<20)

	getChanges := func(cookie, after string) M {
		t.Helper()
		path := "/api/v1/changes"
		if after != "" {
			path += "?after=" + after
		}
		r := callDrive("GET", path, cookie, nil, nil)
		if r.Code != 200 {
			t.Fatalf("GET %s expected 200, got %d %s", path, r.Code, r.Body.String())
		}
		return decodeJSON(t, r)
	}
	parseCur := func(raw string) int64 {
		t.Helper()
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			t.Fatalf("invalid changes cursor %q: %v", raw, err)
		}
		return v
	}

	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-sd-owner','sdowner','SD Owner','sdowner@example.test',true,$1,'user',$2)", passwordOp("OwnerStrong!2026", ""), int64(64<<20))
	ownerTok := id()
	d.rows("insert into sessions(id,digest,uid,agent,method,renewed,expires) values('s-sd-own',$1,'u-sd-owner','test','password',now(),now()+interval '7 days')", digest(ownerTok))
	ownerCookie := seal(ownerTok)

	// Seed a file, a shared folder, an active public link, and an already-expired public link for u-sd-owner.
	d.rows("insert into files(id,owner,parent,name,kind,author) values('f-sd-dir','u-sd-owner',null,'SharedBox','folder','u-sd-owner')")
	d.rows("insert into files(id,owner,parent,name,kind,author) values('f-sd-file','u-sd-owner','f-sd-dir','note.txt','file','u-sd-owner')")
	d.rows("insert into blobs(id,pool,size,hash) values('b-sd-1','default',5,'2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824')")
	d.rows("insert into versions(id,file,blob,author) values('v-sd-1','f-sd-file','b-sd-1','u-sd-owner')")
	d.rows("insert into shares(id,file,uid,permission) values('shr-sd-1','f-sd-dir','u-sd-peer','read')")

	liveLink := callDrive("POST", "/api/v1/links", ownerCookie, jsonPayload(M{"fileId": "f-sd-file", "days": 7}), jsonHdr)
	if liveLink.Code != 200 {
		t.Fatalf("create active link expected 200, got %d %s", liveLink.Code, liveLink.Body.String())
	}
	liveTok := decodeJSON(t, liveLink).s("token")
	expLink := callDrive("POST", "/api/v1/links", ownerCookie, jsonPayload(M{"fileId": "f-sd-file", "days": 1}), jsonHdr)
	if expLink.Code != 200 {
		t.Fatalf("create expired link expected 200, got %d %s", expLink.Code, expLink.Body.String())
	}
	expBody := decodeJSON(t, expLink)
	expTok := expBody.s("token")
	d.rows("update links set expires=now()-interval '1 hour' where id=$1", expBody.s("id"))

	// Baseline: active link 200, expired link 410, shared folder visible to peer.
	if r := callDrive("GET", "/api/v1/public/"+liveTok, "", nil, nil); r.Code != 200 {
		t.Fatalf("baseline active link expected 200, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/public/"+expTok, "", nil, nil); r.Code != 410 {
		t.Fatalf("baseline expired link expected 410, got %d", r.Code)
	}
	if lst := decodeJSON(t, callDrive("GET", "/api/v1/files?view=shared", peerCookie, nil, nil)); len(lst["items"].([]any)) != 1 {
		t.Fatalf("baseline peer shared view expected 1 item, got %v", lst["items"])
	}

	// 1. Guards: ordinary admin cannot schedule-delete admin; cannot delete last active superadmin; requires CR-06 & matching email.
	if r := callDrive("POST", "/api/v1/admin/users/u-sd-sup/schedule-delete", admCookie, jsonPayload(M{"confirmUsername": "u-sd-sup"}), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin schedule-delete superadmin expected 403, got %d", r.Code)
	}
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-sd-sup2','sdsup2','Sup 2','sup2@example.test',true,'invalid','superadmin',$1)", int64(64<<20))
	d.rows("update users set status='disabled' where id='u-sd-sup2'")
	if r := callDrive("POST", "/api/v1/admin/users/u-sd-sup/schedule-delete", supCookie, jsonPayload(M{"confirmUsername": "u-sd-sup"}), jsonHdr); r.Code != 403 {
		t.Fatalf("cannot schedule-delete self expected 403, got %d", r.Code)
	}
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid='u-sd-sup'")
	if r := callDrive("POST", "/api/v1/admin/users/u-sd-owner/schedule-delete", supCookie, jsonPayload(M{"confirmEmail": "sdowner@example.test"}), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "reauth" {
		t.Fatalf("schedule-delete without recent auth expected 403 reauth, got %d %s", r.Code, r.Body.String())
	}
	d.rows("update sessions set renewed=now() where uid='u-sd-sup'")
	if r := callDrive("POST", "/api/v1/admin/users/u-sd-owner/schedule-delete", supCookie, jsonPayload(M{"confirmEmail": "wrong@example.test"}), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "confirm_mismatch" {
		t.Fatalf("mismatched confirmEmail expected 400 confirm_mismatch, got %d %s", r.Code, r.Body.String())
	}

	// 2. ACC-10: Valid schedule-delete transitions to pending_delete (+7d), evicts sessions, returns 410 on public links, hides in-site shares,
	//    and signals active sharees via share-revoked without leaking to unrelated users.
	peerCurBeforeSD := getChanges(peerCookie, "").s("latest")
	otherCurBeforeSD := getChanges(otherCookie, "").s("latest")
	sdResp := callDrive("POST", "/api/v1/admin/users/u-sd-owner/schedule-delete", supCookie, jsonPayload(M{"confirmEmail": "SDOWNER@Example.Test", "reason": "用户申请离职"}), jsonHdr)
	sdUser := decodeJSON(t, sdResp)
	if sdResp.Code != 200 || sdUser.s("status") != "pending_delete" || sdUser.s("deleteAfter") == "" {
		t.Fatalf("schedule-delete expected 200 pending_delete with deleteAfter, got %d %v", sdResp.Code, sdUser)
	}
	peerChSD := getChanges(peerCookie, peerCurBeforeSD)
	otherChSD := getChanges(otherCookie, otherCurBeforeSD)
	if parseCur(peerChSD.s("latest")) <= parseCur(peerCurBeforeSD) || len(peerChSD["items"].([]any)) == 0 || M(peerChSD["items"].([]any)[len(peerChSD["items"].([]any))-1].(map[string]any)).s("action") != "share-revoked" {
		t.Fatalf("schedule-delete must advance peer /changes with share-revoked (before=%s resp=%v)", peerCurBeforeSD, peerChSD)
	}
	if parseCur(otherChSD.s("latest")) != parseCur(otherCurBeforeSD) || len(otherChSD["items"].([]any)) != 0 {
		t.Fatalf("schedule-delete must not leak share-revoked to unrelated user (before=%s resp=%v)", otherCurBeforeSD, otherChSD)
	}
	if r := callDrive("GET", "/api/v1/me", ownerCookie, nil, nil); r.Code != 401 {
		t.Fatalf("pending_delete owner session must be invalidated, got %d", r.Code)
	}
	if r := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "sdowner", "password": "OwnerStrong!2026"}), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "account_pending_delete" {
		t.Fatalf("pending_delete login expected 403 account_pending_delete, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/public/"+liveTok, "", nil, nil); r.Code != 410 {
		t.Fatalf("ACC-08 pending_delete active public link expected 410, got %d", r.Code)
	}
	if lst := decodeJSON(t, callDrive("GET", "/api/v1/files?view=shared", peerCookie, nil, nil)); len(lst["items"].([]any)) != 0 {
		t.Fatalf("ACC-08 pending_delete in-site share must be hidden from peer, got %v", lst["items"])
	}
	pdList := decodeJSON(t, callDrive("GET", "/api/v1/admin/users?status=pending_delete", supCookie, nil, nil))
	if pdList.n("pendingDeleteCount") != 1 || len(pdList["items"].([]any)) != 1 {
		t.Fatalf("GET /admin/users?status=pending_delete expected 1 item & pendingDeleteCount=1, got %v", pdList)
	}
	if d.one("select id from audit where actor='u-sd-sup' and action='user-schedule-delete' and target='u-sd-owner'") == nil {
		t.Fatal("expected user-schedule-delete audit entry")
	}

	// 3. ACC-08.3 & ACC-10.1: Admin cancels pending deletion -> restores active, files, in-site shares, unexpired links, and signals peer.
	peerCurBeforeUndo := getChanges(peerCookie, "").s("latest")
	undoResp := callDrive("POST", "/api/v1/admin/users/u-sd-owner/cancel-delete", supCookie, jsonPayload(M{}), jsonHdr)
	undoUser := decodeJSON(t, undoResp)
	if undoResp.Code != 200 || undoUser.s("status") != "active" || undoUser.s("deleteAfter") != "" {
		t.Fatalf("cancel-delete expected 200 active without deleteAfter, got %d %v", undoResp.Code, undoUser)
	}
	peerChUndo := getChanges(peerCookie, peerCurBeforeUndo)
	if parseCur(peerChUndo.s("latest")) <= parseCur(peerCurBeforeUndo) || len(peerChUndo["items"].([]any)) == 0 || M(peerChUndo["items"].([]any)[len(peerChUndo["items"].([]any))-1].(map[string]any)).s("action") != "share" {
		t.Fatalf("cancel-delete must advance peer /changes with share restore signal (before=%s resp=%v)", peerCurBeforeUndo, peerChUndo)
	}
	if r := callDrive("GET", "/api/v1/public/"+liveTok, "", nil, nil); r.Code != 200 {
		t.Fatalf("ACC-08.3 unexpired public link must restore to 200, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/public/"+expTok, "", nil, nil); r.Code != 410 {
		t.Fatalf("ACC-08.3 already-expired public link must remain 410, got %d", r.Code)
	}
	if lst := decodeJSON(t, callDrive("GET", "/api/v1/files?view=shared", peerCookie, nil, nil)); len(lst["items"].([]any)) != 1 {
		t.Fatalf("ACC-08.3 in-site share must restore to peer, got %v", lst["items"])
	}
	if r := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "sdowner", "password": "OwnerStrong!2026"}), jsonHdr); r.Code != 200 {
		t.Fatalf("restored owner login expected 200, got %d %s", r.Code, r.Body.String())
	}
	if d.one("select id from audit where actor='u-sd-sup' and action='user-cancel-delete' and target='u-sd-owner'") == nil {
		t.Fatal("expected user-cancel-delete audit entry")
	}
	if d.one("select id from notifications where uid='u-sd-owner' and message like '%撤销%'") == nil {
		t.Fatal("expected undo deletion notification for restored user")
	}

	// 4. ACC-08 disable & re-enable via PATCH /admin/users/{id} also signal active sharees symmetrically.
	peerCurBeforeDis := getChanges(peerCookie, "").s("latest")
	otherCurBeforeDis := getChanges(otherCookie, "").s("latest")
	if r := callDrive("PATCH", "/api/v1/admin/users/u-sd-owner", supCookie, jsonPayload(M{"status": "disabled"}), jsonHdr); r.Code != 200 {
		t.Fatalf("disable owner expected 200, got %d %s", r.Code, r.Body.String())
	}
	peerChDis := getChanges(peerCookie, peerCurBeforeDis)
	otherChDis := getChanges(otherCookie, otherCurBeforeDis)
	if parseCur(peerChDis.s("latest")) <= parseCur(peerCurBeforeDis) || len(peerChDis["items"].([]any)) == 0 || M(peerChDis["items"].([]any)[len(peerChDis["items"].([]any))-1].(map[string]any)).s("action") != "share-revoked" {
		t.Fatalf("disable owner must advance peer /changes with share-revoked (before=%s resp=%v)", peerCurBeforeDis, peerChDis)
	}
	if parseCur(otherChDis.s("latest")) != parseCur(otherCurBeforeDis) || len(otherChDis["items"].([]any)) != 0 {
		t.Fatalf("disable owner must not leak to unrelated user (before=%s resp=%v)", otherCurBeforeDis, otherChDis)
	}
	peerCurBeforeEn := getChanges(peerCookie, "").s("latest")
	if r := callDrive("PATCH", "/api/v1/admin/users/u-sd-owner", supCookie, jsonPayload(M{"status": "active"}), jsonHdr); r.Code != 200 {
		t.Fatalf("re-enable owner expected 200, got %d %s", r.Code, r.Body.String())
	}
	peerChEn := getChanges(peerCookie, peerCurBeforeEn)
	if parseCur(peerChEn.s("latest")) <= parseCur(peerCurBeforeEn) || len(peerChEn["items"].([]any)) == 0 || M(peerChEn["items"].([]any)[len(peerChEn["items"].([]any))-1].(map[string]any)).s("action") != "share" {
		t.Fatalf("re-enable owner must advance peer /changes with share signal (before=%s resp=%v)", peerCurBeforeEn, peerChEn)
	}
}
