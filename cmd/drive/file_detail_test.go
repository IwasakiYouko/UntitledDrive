// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

func TestFileDetailAttributesVisiblePathHashAndShareLinkIsolation(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "det-a", "user", 64<<20)
	cookieB := seedUserSession(d, "det-b", "user", 64<<20)
	cookieC := seedUserSession(d, "det-c", "user", 64<<20)
	cookieD := seedUserSession(d, "det-d", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	mkdir := func(cookie, parentID, name string) string {
		rec := callDrive("POST", "/api/v1/folders", cookie, strings.NewReader(fmt.Sprintf(`{"parentId":%q,"name":%q}`, parentID, name)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("mkdir %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	upload := func(cookie, parentID, name string, payload []byte, conflict string) M {
		body, ct := multipartBody(t, parentID, name, payload)
		target := "/api/v1/files"
		if conflict != "" {
			target += "?conflict=" + conflict
		}
		rec := callDrive("POST", target, cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec)
	}
	shaHex := func(b []byte) string {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}

	// 1. Owner root file with 1 active link + 1 revoked link (only active link counted; token/password never exposed).
	readmeBytes := []byte("hello-file-15-details")
	readme := upload(cookieA, "", "readme.txt", readmeBytes, "")
	activeLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"password":"TopSecret99"}`, readme.s("id"))), jsonHdr))
	revLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, readme.s("id"))), jsonHdr))
	if r := callDrive("DELETE", "/api/v1/links/"+revLink.s("id"), cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("revoke link: %d", r.Code)
	}

	detReadmeRec := callDrive("GET", "/api/v1/files/"+readme.s("id"), cookieA, nil, nil)
	if detReadmeRec.Code != 200 {
		t.Fatalf("owner root detail: %d %s", detReadmeRec.Code, detReadmeRec.Body.String())
	}
	rawReadme := detReadmeRec.Body.String()
	for _, secret := range []string{activeLink.s("token"), revLink.s("token"), "TopSecret99", "token_cipher"} {
		if secret != "" && strings.Contains(rawReadme, secret) {
			t.Fatalf("detail response leaked private link secret %q: %s", secret, rawReadme)
		}
	}
	detReadme := decodeJSON(t, detReadmeRec)
	if detReadme.s("path") != "" || detReadme.s("hash") != shaHex(readmeBytes) || detReadme.s("createdByName") != "det-a" || detReadme.s("updatedByName") != "det-a" {
		t.Fatalf("unexpected owner root detail attributes: %v", detReadme)
	}
	if detReadme.b("sharedWithMe") || detReadme.b("inheritedShare") || detReadme["shareCount"] != float64(0) || detReadme["activeLinkCount"] != float64(1) {
		t.Fatalf("unexpected owner root share/link counts: %v", detReadme)
	}

	// 2. Deeply nested shared folder with secret ancestors above share root + 2 active sharees (B read, D write) + private link on child file.
	secretTop := mkdir(cookieA, "", "SecretTop")
	secretMid := mkdir(cookieA, secretTop, "SecretMid")
	teamShare := mkdir(cookieA, secretMid, "TeamShare")
	subA := mkdir(cookieA, teamShare, "SubA")
	specV1 := []byte("spec-version-one")
	spec := upload(cookieA, subA, "spec.txt", specV1, "")
	specLink := decodeJSON(t, callDrive("POST", "/api/v1/links", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"password":"SpecPass88"}`, spec.s("id"))), jsonHdr))

	d.rows("insert into shares(id,file,uid,permission) values('sh-det-b',$1,'det-b','read'),('sh-det-d',$1,'det-d','write')", teamShare)

	// Owner detail on shared folder: full personal path, no hash, shareCount=2, inheritedShare=false, activeLinkCount=0.
	detOwnerFolder := decodeJSON(t, callDrive("GET", "/api/v1/files/"+teamShare, cookieA, nil, nil))
	if detOwnerFolder.s("path") != "SecretTop/SecretMid" || detOwnerFolder.has("hash") || detOwnerFolder["shareCount"] != float64(2) || detOwnerFolder.b("inheritedShare") || detOwnerFolder["activeLinkCount"] != float64(0) {
		t.Fatalf("unexpected owner shared folder detail: %v", detOwnerFolder)
	}

	// Owner detail on nested file inside shared folder: full path, exact SHA-256, inheritedShare=true, activeLinkCount=1.
	detOwnerSpecRec := callDrive("GET", "/api/v1/files/"+spec.s("id"), cookieA, nil, nil)
	if strings.Contains(detOwnerSpecRec.Body.String(), specLink.s("token")) || strings.Contains(detOwnerSpecRec.Body.String(), "SpecPass88") {
		t.Fatalf("owner spec detail leaked link token/password: %s", detOwnerSpecRec.Body.String())
	}
	detOwnerSpec := decodeJSON(t, detOwnerSpecRec)
	if detOwnerSpec.s("path") != "SecretTop/SecretMid/TeamShare/SubA" || detOwnerSpec.s("hash") != shaHex(specV1) || !detOwnerSpec.b("inheritedShare") || detOwnerSpec["shareCount"] != float64(0) || detOwnerSpec["activeLinkCount"] != float64(1) {
		t.Fatalf("unexpected owner nested file detail: %v", detOwnerSpec)
	}

	// 3. Sharee B detail on share root itself: path="", parentId="", sharedWithMe=true, shareScope="root";
	// MUST NOT expose ancestors above share root, other sharees, shareCount, inheritedShare, or activeLinkCount!
	detBRootRec := callDrive("GET", "/api/v1/files/"+teamShare, cookieB, nil, nil)
	if detBRootRec.Code != 200 {
		t.Fatalf("sharee root detail: %d %s", detBRootRec.Code, detBRootRec.Body.String())
	}
	rawBRoot := detBRootRec.Body.String()
	for _, forbidden := range []string{"SecretTop", "SecretMid", secretTop, secretMid, "det-d", "shareCount", "activeLinkCount", "inheritedShare"} {
		if strings.Contains(rawBRoot, forbidden) {
			t.Fatalf("sharee root detail leaked forbidden info %q: %s", forbidden, rawBRoot)
		}
	}
	detBRoot := decodeJSON(t, detBRootRec)
	if detBRoot.s("path") != "" || detBRoot.s("parentId") != "" || detBRoot.s("shareRootId") != teamShare || detBRoot.s("permission") != "read" || !detBRoot.b("sharedWithMe") || detBRoot.s("shareScope") != "root" {
		t.Fatalf("unexpected sharee root detail: %v", detBRoot)
	}

	// 4. Sharee B detail on nested file inside shared folder: path starts at TeamShare, exact SHA-256, NO owner links/shareCount/ancestors!
	detBSpecRec := callDrive("GET", "/api/v1/files/"+spec.s("id"), cookieB, nil, nil)
	if detBSpecRec.Code != 200 {
		t.Fatalf("sharee nested file detail: %d %s", detBSpecRec.Code, detBSpecRec.Body.String())
	}
	rawBSpec := detBSpecRec.Body.String()
	for _, forbidden := range []string{"SecretTop", "SecretMid", secretTop, secretMid, specLink.s("token"), "SpecPass88", "shareCount", "activeLinkCount", "inheritedShare"} {
		if forbidden != "" && strings.Contains(rawBSpec, forbidden) {
			t.Fatalf("sharee nested file detail leaked forbidden info %q: %s", forbidden, rawBSpec)
		}
	}
	detBSpec := decodeJSON(t, detBSpecRec)
	if detBSpec.s("path") != "TeamShare/SubA" || detBSpec.s("parentId") != subA || detBSpec.s("shareRootId") != teamShare || detBSpec.s("hash") != shaHex(specV1) || detBSpec.s("createdByName") != "det-a" || detBSpec.s("updatedByName") != "det-a" || !detBSpec.b("sharedWithMe") || detBSpec.s("shareScope") != "inherited" {
		t.Fatalf("unexpected sharee nested file detail: %v", detBSpec)
	}

	// 5. Write sharee D overwrites spec.txt -> hash updates to v2, createdByName stays det-a, updatedByName becomes det-d!
	specV2 := []byte("spec-version-two-updated")
	_ = upload(cookieD, subA, "spec.txt", specV2, "overwrite")
	detAfterV2 := decodeJSON(t, callDrive("GET", "/api/v1/files/"+spec.s("id"), cookieB, nil, nil))
	if detAfterV2.s("hash") != shaHex(specV2) || detAfterV2.s("createdByName") != "det-a" || detAfterV2.s("updatedByName") != "det-d" {
		t.Fatalf("expected updated hash and updatedByName=det-d while keeping createdByName=det-a, got %v", detAfterV2)
	}

	// 5b. FILE-15/FILE-06 Version list returns authorName (display/username) in descending order;
	// read-only sharee B can view versions but cannot restore/delete (403); deleting current version fails 400.
	verBRec := callDrive("GET", "/api/v1/files/"+spec.s("id")+"/versions", cookieB, nil, nil)
	if verBRec.Code != 200 {
		t.Fatalf("sharee versions list: %d %s", verBRec.Code, verBRec.Body.String())
	}
	verItems := decodeJSON(t, verBRec)["items"].([]any)
	if len(verItems) != 2 {
		t.Fatalf("expected 2 versions on spec.txt, got %d (%v)", len(verItems), verItems)
	}
	vCur := M(verItems[0].(map[string]any))
	vOld := M(verItems[1].(map[string]any))
	if !vCur.b("current") || vCur.s("authorName") != "det-d" || vCur.s("hash") != shaHex(specV2) {
		t.Fatalf("unexpected current version metadata: %v", vCur)
	}
	if vOld.b("current") || vOld.s("authorName") != "det-a" || vOld.s("hash") != shaHex(specV1) {
		t.Fatalf("unexpected historical version metadata: %v", vOld)
	}
	if r := callDrive("POST", "/api/v1/files/"+spec.s("id")+"/versions/"+vOld.s("id")+"/restore", cookieB, strings.NewReader(`{}`), jsonHdr); r.Code != 403 {
		t.Fatalf("read-only sharee restore version expected 403, got %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/files/"+spec.s("id")+"/versions/"+vOld.s("id"), cookieB, nil, nil); r.Code != 403 {
		t.Fatalf("read-only sharee delete version expected 403, got %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/files/"+spec.s("id")+"/versions/"+vCur.s("id"), cookieA, nil, nil); r.Code != 400 {
		t.Fatalf("deleting current version expected 400, got %d", r.Code)
	}

	// 5c. FILE-15 Recent activity (GET /changes?fileId=...): owner sees share management records,
	// while sharee B only sees authorized file/folder activity and NEVER owner share/share-revoke records.
	d.rows("insert into changes(owner,file,actor,action) values('det-a',$1,'det-a','share'),('det-a',$1,'det-a','share-revoke')", teamShare)
	actOwner := decodeJSON(t, callDrive("GET", "/api/v1/changes?fileId="+teamShare+"&limit=20", cookieA, nil, nil))["items"].([]any)
	ownerHasShareAct := false
	for _, raw := range actOwner {
		if M(raw.(map[string]any)).s("action") == "share-revoke" {
			ownerHasShareAct = true
		}
	}
	if !ownerHasShareAct {
		t.Fatalf("owner activity expected share-revoke record, got %v", actOwner)
	}
	actShareeRec := callDrive("GET", "/api/v1/changes?fileId="+teamShare+"&limit=20", cookieB, nil, nil)
	if actShareeRec.Code != 200 {
		t.Fatalf("sharee activity expected 200, got %d %s", actShareeRec.Code, actShareeRec.Body.String())
	}
	actSharee := decodeJSON(t, actShareeRec)["items"].([]any)
	shareeSawCreate := false
	for _, raw := range actSharee {
		act := M(raw.(map[string]any)).s("action")
		if act == "share" || act == "share-update" || act == "share-revoke" || act == "share-revoked" {
			t.Fatalf("sharee activity must not expose owner share-management action %q: %v", act, actSharee)
		}
		if act == "create" {
			shareeSawCreate = true
		}
	}
	if !shareeSawCreate {
		t.Fatalf("sharee activity expected create event on shared folder, got %v", actSharee)
	}

	// 6. Unauthorized user C (detail, versions, activity) and trashed file all return 404.
	if r := callDrive("GET", "/api/v1/files/"+spec.s("id"), cookieC, nil, nil); r.Code != 404 {
		t.Fatalf("unrelated user detail expected 404, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/files/"+spec.s("id")+"/versions", cookieC, nil, nil); r.Code != 404 {
		t.Fatalf("unrelated user versions expected 404, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/changes?fileId="+spec.s("id"), cookieC, nil, nil); r.Code != 404 {
		t.Fatalf("unrelated user activity expected 404, got %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/files/"+readme.s("id"), cookieA, nil, nil); r.Code != 204 {
		t.Fatalf("trash readme: %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/files/"+readme.s("id"), cookieA, nil, nil); r.Code != 404 {
		t.Fatalf("trashed file detail expected 404, got %d", r.Code)
	}
}
