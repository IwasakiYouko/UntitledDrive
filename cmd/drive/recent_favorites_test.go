// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"testing"
	"time"
)

func TestRecentAndFavoritesOrderingVisibilityAndRevocation(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	ownerCookie := seedUserSession(d, "rf-own", "user", 64<<20)
	peerCookie := seedUserSession(d, "rf-peer", "user", 64<<20)
	d.rows("update users set email='rf-peer@example.test',verified=true where id='rf-peer'")

	// Owner creates a folder + two files, plus a shared folder with a shared file.
	dirRec := callDrive("POST", "/api/v1/folders", ownerCookie, jsonPayload(M{"name": "FavFolder"}), jsonHdr)
	if dirRec.Code != 200 {
		t.Fatalf("create folder expected 200, got %d %s", dirRec.Code, dirRec.Body.String())
	}
	dirID := decodeJSON(t, dirRec).s("id")

	f1Body, f1CT := multipartBody(t, "", "alpha.txt", []byte("alpha-data"))
	f1ID := decodeJSON(t, callDrive("POST", "/api/v1/files", ownerCookie, f1Body, map[string]string{"Content-Type": f1CT})).s("id")

	f2Body, f2CT := multipartBody(t, "", "beta.txt", []byte("beta-data"))
	f2ID := decodeJSON(t, callDrive("POST", "/api/v1/files", ownerCookie, f2Body, map[string]string{"Content-Type": f2CT})).s("id")

	shDirID := decodeJSON(t, callDrive("POST", "/api/v1/folders", ownerCookie, jsonPayload(M{"name": "SharedBox"}), jsonHdr)).s("id")
	shFileBody, shFileCT := multipartBody(t, shDirID, "shared.txt", []byte("shared-content"))
	shFileID := decodeJSON(t, callDrive("POST", "/api/v1/files", ownerCookie, shFileBody, map[string]string{"Content-Type": shFileCT})).s("id")

	// Share SharedBox read-only with peer by verified email.
	shCreate := callDrive("POST", "/api/v1/shares", ownerCookie, jsonPayload(M{"fileId": shDirID, "email": "rf-peer@example.test", "permission": "read"}), jsonHdr)
	if shCreate.Code != 200 {
		t.Fatalf("create share expected 200, got %d %s", shCreate.Code, shCreate.Body.String())
	}
	shareID := decodeJSON(t, shCreate).s("id")

	// 1. FILE-11 Favorites ordering by favoritedAt DESC (mix of files and folders) + legacy NULL created tolerance.
	for _, targetID := range []string{dirID, f1ID, f2ID} {
		if r := callDrive("PATCH", "/api/v1/files/"+targetID, ownerCookie, jsonPayload(M{"favorite": true}), jsonHdr); r.Code != 200 {
			t.Fatalf("favorite %s expected 200, got %d %s", targetID, r.Code, r.Body.String())
		}
	}
	// Assign deterministic distinct favorite timestamps: f1 oldest, dirID middle, f2 newest.
	now := time.Now().UTC()
	d.rows("update favorites set created=$1 where uid='rf-own' and file=$2", now.Add(-3*time.Minute).Format(time.RFC3339Nano), f1ID)
	d.rows("update favorites set created=$1 where uid='rf-own' and file=$2", now.Add(-2*time.Minute).Format(time.RFC3339Nano), dirID)
	d.rows("update favorites set created=$1 where uid='rf-own' and file=$2", now.Add(-1*time.Minute).Format(time.RFC3339Nano), f2ID)

	favList := decodeJSON(t, callDrive("GET", "/api/v1/files?view=favorites", ownerCookie, nil, nil))
	favItems, _ := favList["items"].([]any)
	if len(favItems) != 3 {
		t.Fatalf("expected 3 favorites, got %d (%v)", len(favItems), favItems)
	}
	gotFavOrder := []string{
		M(favItems[0].(map[string]any)).s("id"),
		M(favItems[1].(map[string]any)).s("id"),
		M(favItems[2].(map[string]any)).s("id"),
	}
	if gotFavOrder[0] != f2ID || gotFavOrder[1] != dirID || gotFavOrder[2] != f1ID {
		t.Fatalf("favorites expected favoritedAt DESC order [%s, %s, %s], got %v", f2ID, dirID, f1ID, gotFavOrder)
	}
	if M(favItems[0].(map[string]any)).s("favoritedAt") == "" {
		t.Fatalf("expected favoritedAt field on favorite items, got %v", favItems[0])
	}

	// Trashing hides from favorites; restoring brings back; purging removes favorite row via cascade.
	if r := callDrive("DELETE", "/api/v1/files/"+f2ID, ownerCookie, nil, nil); r.Code != 204 {
		t.Fatalf("trash f2 expected 204, got %d", r.Code)
	}
	favAfterTrash := decodeJSON(t, callDrive("GET", "/api/v1/files?view=favorites", ownerCookie, nil, nil))["items"].([]any)
	if len(favAfterTrash) != 2 {
		t.Fatalf("trashed file must be hidden from favorites, got %d items", len(favAfterTrash))
	}
	if r := callDrive("POST", "/api/v1/files/"+f2ID+"/restore", ownerCookie, nil, nil); r.Code != 200 {
		t.Fatalf("restore f2 expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/files/"+f2ID, ownerCookie, nil, nil); r.Code != 204 {
		t.Fatalf("re-trash f2 expected 204, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/files/"+f2ID+"/purge", ownerCookie, nil, nil); r.Code != 204 {
		t.Fatalf("purge f2 expected 204, got %d %s", r.Code, r.Body.String())
	}
	if n := d.one("select count(*) n from favorites where uid='rf-own' and file=$1", f2ID).n("n"); n != 0 {
		t.Fatalf("purged file favorite row must be cleared, got count=%d", n)
	}

	// Simulate legacy pre-v28 snapshot row with NULL created -> must still list cleanly without error.
	d.rows("update favorites set created=null where uid='rf-own' and file=$1", f1ID)
	if r := callDrive("GET", "/api/v1/files?view=favorites", ownerCookie, nil, nil); r.Code != 200 {
		t.Fatalf("favorites with legacy NULL created expected 200, got %d %s", r.Code, r.Body.String())
	}

	// 2. FILE-10 Recent & FILE-11 Shared visibility + instant revocation hiding.
	// Peer favorites shared folder and shared file, and opens shared file via playback + preview.
	if r := callDrive("PATCH", "/api/v1/files/"+shDirID, peerCookie, jsonPayload(M{"favorite": true}), jsonHdr); r.Code != 200 {
		t.Fatalf("peer favorite shared folder expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/files/"+shFileID, peerCookie, jsonPayload(M{"favorite": true}), jsonHdr); r.Code != 200 {
		t.Fatalf("peer favorite shared file expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/files/"+shFileID+"/playback", peerCookie, nil, nil); r.Code != 200 {
		t.Fatalf("peer GET playback expected 200, got %d %s", r.Code, r.Body.String())
	}
	peerRec1 := decodeJSON(t, callDrive("GET", "/api/v1/files?view=recent", peerCookie, nil, nil))["items"].([]any)
	if len(peerRec1) != 1 || M(peerRec1[0].(map[string]any)).s("id") != shFileID {
		t.Fatalf("peer recent expected shared file after playback open, got %v", peerRec1)
	}

	// Downloading a folder must NOT insert folder into recent.
	if r := callDrive("GET", "/api/v1/files/"+shDirID+"/download", peerCookie, nil, nil); r.Code != 200 {
		t.Fatalf("peer folder download expected 200, got %d", r.Code)
	}
	if n := d.one("select count(*) n from recent where uid='rf-peer' and file=$1", shDirID).n("n"); n != 0 {
		t.Fatalf("folder download must not touch recent table, got count=%d", n)
	}

	// 30-day window cutoff & seen DESC ordering for owner.
	f3Body, f3CT := multipartBody(t, "", "gamma.txt", []byte("gamma-data"))
	f3ID := decodeJSON(t, callDrive("POST", "/api/v1/files", ownerCookie, f3Body, map[string]string{"Content-Type": f3CT})).s("id")
	d.rows("update recent set seen=$1 where uid='rf-own' and file=$2", now.Add(-31*24*time.Hour).Format(time.RFC3339Nano), f1ID)
	d.rows("update recent set seen=$1 where uid='rf-own' and file=$2", now.Add(-10*time.Minute).Format(time.RFC3339Nano), shFileID)
	d.rows("update recent set seen=$1 where uid='rf-own' and file=$2", now.Add(-1*time.Minute).Format(time.RFC3339Nano), f3ID)

	ownRec := decodeJSON(t, callDrive("GET", "/api/v1/files?view=recent", ownerCookie, nil, nil))["items"].([]any)
	if len(ownRec) != 2 || M(ownRec[0].(map[string]any)).s("id") != f3ID || M(ownRec[1].(map[string]any)).s("id") != shFileID {
		t.Fatalf("owner recent expected [%s, %s] excluding 31d-old %s, got %v", f3ID, shFileID, f1ID, ownRec)
	}

	// Revoking share immediately hides shared items from peer's BOTH recent (FILE-10.1) and favorites (FILE-11.2)!
	if r := callDrive("DELETE", fmt.Sprintf("/api/v1/shares/%s", shareID), ownerCookie, nil, nil); r.Code != 204 {
		t.Fatalf("revoke share expected 204, got %d %s", r.Code, r.Body.String())
	}
	peerRecAfter := decodeJSON(t, callDrive("GET", "/api/v1/files?view=recent", peerCookie, nil, nil))["items"].([]any)
	if len(peerRecAfter) != 0 {
		t.Fatalf("revoked shared file must vanish immediately from peer recent, got %v", peerRecAfter)
	}
	peerFavAfter := decodeJSON(t, callDrive("GET", "/api/v1/files?view=favorites", peerCookie, nil, nil))["items"].([]any)
	if len(peerFavAfter) != 0 {
		t.Fatalf("revoked shared items must vanish immediately from peer favorites, got %v", peerFavAfter)
	}
}
