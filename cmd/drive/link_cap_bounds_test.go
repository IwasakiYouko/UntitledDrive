// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"testing"
	"time"
)

func TestShareLinkMaxDownloadsBoundsAndPreviewOnlyContract(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	ownCookie := seedUserSession(d, "u-lc-own", "user", 64<<20)
	peerCookie := seedUserSession(d, "u-lc-peer", "user", 64<<20)

	d.rows("insert into files(id,owner,parent,name,kind,author) values('f-lc-dir','u-lc-own',null,'LCShare','folder','u-lc-own')")
	d.rows("insert into files(id,owner,parent,name,kind,author) values('f-lc-file','u-lc-own','f-lc-dir','doc.txt','file','u-lc-own')")
	d.rows("insert into blobs(id,pool,size,hash) values('b-lc-1','default',5,'2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824')")
	d.rows("insert into versions(id,file,blob,author) values('v-lc-1','f-lc-file','b-lc-1','u-lc-own')")

	// 1. LNK-01: maxDownloads enforces 0 (unlimited) or 1..100000 on POST and PATCH.
	for _, badCap := range []int64{-1, 100001} {
		if r := callDrive("POST", "/api/v1/links", ownCookie, jsonPayload(M{"fileId": "f-lc-file", "maxDownloads": badCap}), jsonHdr); r.Code != 400 {
			t.Fatalf("POST /links maxDownloads=%d expected 400, got %d %s", badCap, r.Code, r.Body.String())
		}
	}
	okLink := callDrive("POST", "/api/v1/links", ownCookie, jsonPayload(M{"fileId": "f-lc-file", "maxDownloads": 100000, "note": "<script>alert(1)</script>"}), jsonHdr)
	if okLink.Code != 200 {
		t.Fatalf("POST /links maxDownloads=100000 expected 200, got %d %s", okLink.Code, okLink.Body.String())
	}
	linkID := decodeJSON(t, okLink).s("id")
	if r := callDrive("PATCH", "/api/v1/links/"+linkID, ownCookie, jsonPayload(M{"maxDownloads": 100001}), jsonHdr); r.Code != 400 {
		t.Fatalf("PATCH /links maxDownloads=100001 expected 400, got %d %s", r.Code, r.Body.String())
	}

	// 2. LNK-05.1: previewOnly rejects direct=true on create and returns 403 on download.
	if r := callDrive("POST", "/api/v1/links", ownCookie, jsonPayload(M{"fileId": "f-lc-file", "previewOnly": true, "direct": true}), jsonHdr); r.Code != 400 {
		t.Fatalf("previewOnly+direct expected 400, got %d", r.Code)
	}
	poLink := decodeJSON(t, callDrive("POST", "/api/v1/links", ownCookie, jsonPayload(M{"fileId": "f-lc-file", "previewOnly": true}), jsonHdr))
	if r := callDrive("GET", "/api/v1/public/"+poLink.s("token")+"/download", "", nil, nil); r.Code != 403 {
		t.Fatalf("LNK-05.1 previewOnly download expected 403, got %d %s", r.Code, r.Body.String())
	}

	// 3. SHR-08: Shared recipient leaves share -> loses access, owner notified, original folder preserved.
	d.rows("insert into shares(id,file,uid,permission) values('shr-lc-1','f-lc-dir','u-lc-peer','read')")
	if lst := decodeJSON(t, callDrive("GET", "/api/v1/files?view=shared", peerCookie, nil, nil)); len(lst["items"].([]any)) != 1 {
		t.Fatalf("expected 1 shared item before leave, got %v", lst["items"])
	}
	if r := callDrive("DELETE", "/api/v1/shares/shr-lc-1", peerCookie, nil, nil); r.Code != 204 {
		t.Fatalf("SHR-08 recipient DELETE /shares/:id expected 204, got %d %s", r.Code, r.Body.String())
	}
	if lst := decodeJSON(t, callDrive("GET", "/api/v1/files?view=shared", peerCookie, nil, nil)); len(lst["items"].([]any)) != 0 {
		t.Fatalf("SHR-08 recipient must lose shared access after leaving, got %v", lst["items"])
	}
	if d.one("select id from notifications where uid='u-lc-own' and message like '%退出共享%'") == nil {
		t.Fatal("SHR-08 owner must be notified when recipient leaves share")
	}
	if d.one("select id from files where id='f-lc-dir' and deleted is null") == nil {
		t.Fatal("SHR-08 leaving share must not affect original folder")
	}
}
