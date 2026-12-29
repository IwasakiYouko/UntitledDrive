// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestAdm03AdminLinksStatusAndOwnerFiltering(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieAdmin := seedUserSession(d, "a3-adm", "admin", 64<<20)
	cookieAlice := seedUserSession(d, "a3-alice", "user", 64<<20)
	cookieBob := seedUserSession(d, "a3-bob", "user", 64<<20)
	d.rows("update users set username='alice_a3',display_name='爱丽丝',email='alice-secret@example.test' where id='a3-alice'")
	d.rows("update users set username='bob_a3',display_name='鲍勃',email='bob-secret@example.test' where id='a3-bob'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	upload := func(cookie, name string) string {
		body, ct := multipartBody(t, "", name, []byte("a3-"+name))
		rec := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}
	mkLink := func(cookie, fid string) string {
		rec := callDrive("POST", "/api/v1/links", cookie, strings.NewReader(fmt.Sprintf(`{"fileId":%q}`, fid)), jsonHdr)
		if rec.Code != 200 {
			t.Fatalf("create link %s: %d %s", fid, rec.Code, rec.Body.String())
		}
		return decodeJSON(t, rec).s("id")
	}

	fActive := upload(cookieAlice, "active.txt")
	fExpired := upload(cookieAlice, "expired.txt")
	fExhausted := upload(cookieBob, "exhausted.txt")
	fRevoked := upload(cookieBob, "revoked.txt")

	lActive := mkLink(cookieAlice, fActive)
	lExpired := mkLink(cookieAlice, fExpired)
	lExhausted := mkLink(cookieBob, fExhausted)
	lRevoked := mkLink(cookieBob, fRevoked)

	d.rows("update links set expires=now()-interval '1 hour' where id=$1", lExpired)
	d.rows("update links set cap=2,downloads=2 where id=$1", lExhausted)
	if rec := callDrive("DELETE", "/api/v1/admin/links/"+lRevoked, cookieAdmin, nil, nil); rec.Code != 204 {
		t.Fatalf("admin revoke link expected 204, got %d %s", rec.Code, rec.Body.String())
	}

	queryIDs := func(urlPath string) (map[string]M, string) {
		rec := callDrive("GET", urlPath, cookieAdmin, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET %s expected 200, got %d %s", urlPath, rec.Code, rec.Body.String())
		}
		raw := rec.Body.String()
		if strings.Contains(raw, "alice-secret@example.test") || strings.Contains(raw, "bob-secret@example.test") {
			t.Fatalf("GET %s leaked owner email", urlPath)
		}
		items, _ := decodeJSON(t, rec)["items"].([]any)
		out := map[string]M{}
		for _, it := range items {
			m := M(it.(map[string]any))
			out[m.s("id")] = m
		}
		return out, raw
	}

	all, _ := queryIDs("/api/v1/admin/links")
	if len(all) != 4 || all[lActive].s("ownerUsername") != "alice_a3" || all[lActive].s("ownerName") != "爱丽丝" ||
		all[lExhausted].s("ownerUsername") != "bob_a3" || all[lExhausted].s("ownerName") != "鲍勃" {
		t.Fatalf("unexpected all links or owner fields: %v", all)
	}

	for _, tc := range []struct {
		q      string
		wantID string
	}{
		{"?status=active", lActive},
		{"?status=expired", lExpired},
		{"?status=exhausted", lExhausted},
		{"?status=revoked", lRevoked},
		{"?owner=鲍勃&status=exhausted", lExhausted},
		{"?owner=alice_a3&status=active", lActive},
	} {
		got, _ := queryIDs("/api/v1/admin/links" + tc.q)
		if len(got) != 1 || got[tc.wantID] == nil {
			t.Fatalf("GET /admin/links%s expected only %s, got %v", tc.q, tc.wantID, got)
		}
	}
	if rec := callDrive("GET", "/api/v1/admin/links?status=bogus", cookieAdmin, nil, nil); rec.Code != 400 {
		t.Fatalf("invalid status filter expected 400, got %d", rec.Code)
	}
}
