// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFileListActorColumnsAndPreferences(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieA := seedUserSession(d, "col-own-a", "user", 64<<20)
	cookieB := seedUserSession(d, "col-ed-b", "user", 64<<20)
	d.rows("update users set display_name='创建者甲',email='owner-col@example.test',verified=true where id='col-own-a'")
	d.rows("update users set display_name='协作者乙',email='editor-col@example.test',verified=true where id='col-ed-b'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Owner creates a shared folder and uploads v1 of a file.
	dirRec := callDrive("POST", "/api/v1/folders", cookieA, strings.NewReader(`{"name":"TeamCols"}`), jsonHdr)
	if dirRec.Code != 200 {
		t.Fatalf("mkdir TeamCols: %d %s", dirRec.Code, dirRec.Body.String())
	}
	dirID := decodeJSON(t, dirRec).s("id")

	body1, ct1 := multipartBody(t, dirID, "spec-col.txt", []byte("v1-body"))
	up1 := callDrive("POST", "/api/v1/files", cookieA, body1, map[string]string{"Content-Type": ct1})
	if up1.Code != 200 {
		t.Fatalf("upload v1: %d %s", up1.Code, up1.Body.String())
	}
	file1 := decodeJSON(t, up1)
	fileID := file1.s("id")
	v1Ver := file1.s("versionId")

	// Share folder with write permission to editor B via verified email.
	shRec := callDrive("POST", "/api/v1/shares", cookieA, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"editor-col@example.test","permission":"write"}`, dirID)), jsonHdr)
	if shRec.Code != 200 {
		t.Fatalf("share folder: %d %s", shRec.Code, shRec.Body.String())
	}

	// Verify list rows expose creator/modifier display names without leaking emails.
	findRow := func(t *testing.T, rec *httptest.ResponseRecorder, targetID string) M {
		t.Helper()
		rawBody := rec.Body.String()
		if strings.Contains(rawBody, "owner-col@example.test") || strings.Contains(rawBody, "editor-col@example.test") {
			t.Fatalf("file list response leaked user email: %s", rawBody)
		}
		out := decodeJSON(t, rec)
		items, _ := out["items"].([]any)
		for _, raw := range items {
			m := M(raw.(map[string]any))
			if m.s("id") == targetID {
				return m
			}
		}
		t.Fatalf("item %s not found in listing: %s", targetID, rawBody)
		return nil
	}

	listRootA := callDrive("GET", "/api/v1/files", cookieA, nil, nil)
	if listRootA.Code != 200 {
		t.Fatalf("GET root list: %d %s", listRootA.Code, listRootA.Body.String())
	}
	dirRow := findRow(t, listRootA, dirID)
	if dirRow.s("createdByName") != "创建者甲" || dirRow.s("updatedByName") != "创建者甲" {
		t.Fatalf("folder row actors expected 创建者甲/创建者甲, got %v", dirRow)
	}

	// 2. Editor B overwrites the file -> createdByName stays 创建者甲, updatedByName becomes 协作者乙.
	body2, ct2 := multipartBody(t, dirID, "spec-col.txt", []byte("v2-body-edited-by-b"))
	up2 := callDrive("POST", "/api/v1/files?conflict=overwrite", cookieB, body2, map[string]string{
		"Content-Type": ct2,
		"If-Match":     `"` + v1Ver + `"`,
	})
	if up2.Code != 200 {
		t.Fatalf("overwrite v2 by B: %d %s", up2.Code, up2.Body.String())
	}

	for _, tc := range []struct {
		label  string
		cookie string
		url    string
	}{
		{"owner-folder", cookieA, "/api/v1/files?parentId=" + dirID},
		{"editor-folder", cookieB, "/api/v1/files?parentId=" + dirID},
		{"owner-search", cookieA, "/api/v1/files?q=spec-col"},
		{"editor-search", cookieB, "/api/v1/files?q=spec-col"},
	} {
		rec := callDrive("GET", tc.url, tc.cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("%s GET %s: %d %s", tc.label, tc.url, rec.Code, rec.Body.String())
		}
		row := findRow(t, rec, fileID)
		if row.s("createdByName") != "创建者甲" || row.s("updatedByName") != "协作者乙" {
			t.Fatalf("%s expected createdByName=创建者甲 updatedByName=协作者乙, got %v", tc.label, row)
		}
	}

	// 3. UI-01 optional columns preference persistence accepts location, createdByName, updatedByName.
	colsPref := `{"preferences":{"columns":["size","updatedAt","kind","location","createdAt","createdByName","updatedByName"]}}`
	if rec := callDrive("PATCH", "/api/v1/me", cookieA, strings.NewReader(colsPref), jsonHdr); rec.Code != 200 {
		t.Fatalf("PATCH /me optional columns expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	me := decodeJSON(t, callDrive("GET", "/api/v1/me", cookieA, nil, nil))
	prefsMap, _ := me["preferences"].(map[string]any)
	colsRaw, _ := prefsMap["columns"].([]any)
	if len(colsRaw) != 7 || fmt.Sprint(colsRaw[3]) != "location" || fmt.Sprint(colsRaw[5]) != "createdByName" || fmt.Sprint(colsRaw[6]) != "updatedByName" {
		t.Fatalf("unexpected persisted columns preference: %v", prefsMap["columns"])
	}
}
