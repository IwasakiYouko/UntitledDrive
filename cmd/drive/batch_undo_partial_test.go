// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"testing"
	"time"
)

func TestBatchOperationsPartialPerItemResultsAndUndoGuards(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	ownCookie := seedUserSession(d, "bu-own", "user", 64<<20)
	roCookie := seedUserSession(d, "bu-ro", "user", 64<<20)
	d.rows("update users set email='bu-ro@example.test',verified=true where id='bu-ro'")

	// Create owned files + destination folder + shared read-only folder/file.
	destDir := decodeJSON(t, callDrive("POST", "/api/v1/folders", ownCookie, jsonPayload(M{"name": "Dest"}), jsonHdr)).s("id")
	shDir := decodeJSON(t, callDrive("POST", "/api/v1/folders", ownCookie, jsonPayload(M{"name": "ROShare"}), jsonHdr)).s("id")
	if r := callDrive("POST", "/api/v1/shares", ownCookie, jsonPayload(M{"fileId": shDir, "email": "bu-ro@example.test", "permission": "read"}), jsonHdr); r.Code != 200 {
		t.Fatalf("share create expected 200, got %d %s", r.Code, r.Body.String())
	}

	upload := func(cookie, parent, name, content string) M {
		b, ct := multipartBody(t, parent, name, []byte(content))
		rec := callDrive("POST", "/api/v1/files", cookie, b, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s expected 200, got %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	f1 := upload(ownCookie, "", "del1.txt", "d1")
	f2 := upload(ownCookie, "", "del2.txt", "d2")
	m1 := upload(ownCookie, "", "mov1.txt", "m1")
	m2 := upload(ownCookie, "", "mov2.txt", "m2")
	shFile := upload(ownCookie, shDir, "ro.txt", "ro")

	// 1. FILE-14.2 batch favorite with partial=true reports per-item succeeded & failed.
	favBatch := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", ownCookie,
		jsonPayload(M{"action": "favorite", "partial": true, "ids": []string{f1.s("id"), "missing-file-id"}}), jsonHdr))
	favOK, _ := favBatch["succeeded"].([]any)
	favFail, _ := favBatch["failed"].([]any)
	if len(favOK) != 1 || len(favFail) != 1 || M(favFail[0].(map[string]any)).s("code") != "not_found" {
		t.Fatalf("batch favorite partial expected 1 ok + 1 not_found, got %v", favBatch)
	}

	// 2. FILE-14.1 batch delete + partial undo restore:
	//    roCookie cannot delete shFile (403); owner deletes f1+f2; concurrent same-name file blocks f2 undo while f1 restores cleanly.
	roDel := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", roCookie,
		jsonPayload(M{"action": "delete", "partial": true, "ids": []string{shFile.s("id")}}), jsonHdr))
	if roFail, _ := roDel["failed"].([]any); len(roFail) != 1 || M(roFail[0].(map[string]any)).s("code") != "forbidden" {
		t.Fatalf("read-only sharee batch delete expected forbidden, got %v", roDel)
	}

	delRes := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", ownCookie,
		jsonPayload(M{"action": "delete", "partial": true, "items": []M{
			{"id": f1.s("id"), "expectedName": "del1.txt", "expectedParentId": "", "expectedVersionId": f1.s("versionId")},
			{"id": f2.s("id"), "expectedName": "del2.txt", "expectedParentId": "", "expectedVersionId": f2.s("versionId")},
		}}), jsonHdr))
	delResults, _ := delRes["results"].([]any)
	if len(delResults) != 2 {
		t.Fatalf("batch delete expected 2 results, got %v", delRes)
	}
	// Simulate another client creating a conflicting "del2.txt" before Undo runs.
	_ = upload(ownCookie, "", "del2.txt", "replacement")

	undoDelItems := make([]M, 0, len(delResults))
	for _, raw := range delResults {
		rm := M(raw.(map[string]any))
		undoDelItems = append(undoDelItems, M{
			"id":                rm.s("id"),
			"expectedName":      rm.s("name"),
			"expectedParentId":  rm.s("parentId"),
			"expectedDeletedAt": rm.s("deletedAt"),
			"expectedVersionId": rm.s("versionId"),
		})
	}
	undoDel := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", ownCookie,
		jsonPayload(M{"action": "restore", "partial": true, "undo": true, "items": undoDelItems}), jsonHdr))
	uDelOK, _ := undoDel["succeeded"].([]any)
	uDelFail, _ := undoDel["failed"].([]any)
	if len(uDelOK) != 1 || uDelOK[0] != f1.s("id") || len(uDelFail) != 1 || M(uDelFail[0].(map[string]any)).s("id") != f2.s("id") || M(uDelFail[0].(map[string]any)).s("code") != "conflict" {
		t.Fatalf("batch undo delete expected f1 restored + f2 conflict, got %v", undoDel)
	}

	// 3. Batch move + partial undo move: concurrent rename of m2 blocks m2 undo (409 modified) while m1 reverts cleanly.
	movRes := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", ownCookie,
		jsonPayload(M{"action": "move", "partial": true, "conflict": "rename", "items": []M{
			{"id": m1.s("id"), "parentId": destDir, "expectedName": "mov1.txt", "expectedParentId": "", "expectedVersionId": m1.s("versionId")},
			{"id": m2.s("id"), "parentId": destDir, "expectedName": "mov2.txt", "expectedParentId": "", "expectedVersionId": m2.s("versionId")},
		}}), jsonHdr))
	movResults, _ := movRes["results"].([]any)
	if len(movResults) != 2 {
		t.Fatalf("batch move expected 2 results, got %v", movRes)
	}
	if r := callDrive("PATCH", "/api/v1/files/"+m2.s("id"), ownCookie, jsonPayload(M{"name": "mov2-edited.txt"}), jsonHdr); r.Code != 200 {
		t.Fatalf("concurrent rename of m2 expected 200, got %d %s", r.Code, r.Body.String())
	}
	undoMovItems := make([]M, 0, len(movResults))
	for _, raw := range movResults {
		rm := M(raw.(map[string]any))
		undoMovItems = append(undoMovItems, M{
			"id":                rm.s("id"),
			"parentId":          rm.s("oldParentId"),
			"expectedParentId":  rm.s("parentId"),
			"expectedName":      rm.s("name"),
			"expectedUpdatedAt": rm.s("updatedAt"),
			"expectedVersionId": rm.s("versionId"),
		})
	}
	undoMov := decodeJSON(t, callDrive("POST", "/api/v1/files/batch", ownCookie,
		jsonPayload(M{"action": "move", "partial": true, "undo": true, "items": undoMovItems}), jsonHdr))
	uMovOK, _ := undoMov["succeeded"].([]any)
	uMovFail, _ := undoMov["failed"].([]any)
	if len(uMovOK) != 1 || uMovOK[0] != m1.s("id") || len(uMovFail) != 1 || M(uMovFail[0].(map[string]any)).s("id") != m2.s("id") || M(uMovFail[0].(map[string]any)).s("code") != "modified" {
		t.Fatalf("batch undo move expected m1 reverted + m2 modified, got %v", undoMov)
	}
}
