// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestAdminUserActiveSessionsListAndSingleRevoke(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	superCookie := seedUserSession(d, "au-sup", "superadmin", 64<<20)
	adminCookie := seedUserSession(d, "au-adm", "admin", 64<<20)
	uCookie1 := seedUserSession(d, "au-u1", "user", 64<<20)

	// Add a second active session for au-u1 with a distinct User-Agent.
	s2ID := id()
	s2Tok := id()
	d.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'au-u1','oauth','Mozilla/5.0 SecondDevice',now()+interval '2 hours')",
		s2ID, digest(s2Tok))
	uCookie2 := seal(s2Tok)

	// Identify s1 ID seeded by seedUserSession.
	s1Row := d.one("select id from sessions where uid='au-u1' and id<>$1", s2ID)
	if s1Row == nil {
		t.Fatal("expected initial session for au-u1")
	}
	s1ID := s1Row.s("id")

	// 1. Standard user cannot access admin sessions endpoint.
	if r := callDrive("GET", "/api/v1/admin/users/au-u1/sessions", uCookie1, nil, nil); r.Code != 403 {
		t.Fatalf("standard user GET admin sessions expected 403, got %d %s", r.Code, r.Body.String())
	}

	// 2. Ordinary admin CANNOT inspect/revoke superadmin or self sessions (strictly preserves role boundary).
	if r := callDrive("GET", "/api/v1/admin/users/au-sup/sessions", adminCookie, nil, nil); r.Code != 403 {
		t.Fatalf("admin GET superadmin sessions expected 403, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/admin/users/au-adm/sessions", adminCookie, nil, nil); r.Code != 403 {
		t.Fatalf("admin GET self sessions via A2 expected 403, got %d %s", r.Code, r.Body.String())
	}

	// 3. Ordinary admin CAN list standard user's active sessions without leaking digests/tokens.
	listRec := callDrive("GET", "/api/v1/admin/users/au-u1/sessions", adminCookie, nil, nil)
	if listRec.Code != 200 {
		t.Fatalf("admin GET user sessions expected 200, got %d %s", listRec.Code, listRec.Body.String())
	}
	if strings.Contains(listRec.Body.String(), `"digest"`) || strings.Contains(listRec.Body.String(), s2Tok) {
		t.Fatalf("session list leaked sensitive token/digest: %s", listRec.Body.String())
	}
	listData := decodeJSON(t, listRec)
	items, _ := listData["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected 2 active sessions for au-u1, got %d (%v)", len(items), listData)
	}
	if listData["geoStatus"] == nil {
		t.Fatalf("expected geoStatus in admin sessions response, got %v", listData)
	}

	// 4. Ordinary admin revokes ONLY s1 -> s1 immediately gets 401, s2 remains active (200).
	if r := callDrive("DELETE", "/api/v1/admin/users/au-u1/sessions/"+s1ID, adminCookie, nil, nil); r.Code != 204 {
		t.Fatalf("admin DELETE single user session expected 204, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/me", uCookie1, nil, nil); r.Code != 401 {
		t.Fatalf("revoked session s1 expected 401 on /me, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/me", uCookie2, nil, nil); r.Code != 200 {
		t.Fatalf("unrevoked session s2 expected 200 on /me, got %d %s", r.Code, r.Body.String())
	}

	// Re-listing shows only s2 remaining; deleting nonexistent session returns 404.
	afterList := decodeJSON(t, callDrive("GET", "/api/v1/admin/users/au-u1/sessions", adminCookie, nil, nil))
	afterItems, _ := afterList["items"].([]any)
	if len(afterItems) != 1 || M(afterItems[0].(map[string]any)).s("id") != s2ID {
		t.Fatalf("expected only s2 (%s) remaining, got %v", s2ID, afterItems)
	}
	if r := callDrive("DELETE", "/api/v1/admin/users/au-u1/sessions/nonexistent-sid", adminCookie, nil, nil); r.Code != 404 {
		t.Fatalf("deleting nonexistent session expected 404, got %d %s", r.Code, r.Body.String())
	}

	// Verify audit record and user security notification were persisted.
	if auditRow := d.one("select action,summary->>'sessionId' sid from audit where action='admin-revoke-session' and target='au-u1' order by id desc limit 1"); auditRow == nil || auditRow.s("sid") != s1ID {
		t.Fatalf("expected admin-revoke-session audit with sessionId=%s, got %v", s1ID, auditRow)
	}
	if notif := d.one("select message from notifications where uid='au-u1' order by id desc limit 1"); notif == nil || !strings.Contains(notif.s("message"), "下线") {
		t.Fatalf("expected forced sign-out notification for au-u1, got %v", notif)
	}

	// 5. Superadmin can list and force-revoke an ordinary admin's session.
	admList := decodeJSON(t, callDrive("GET", "/api/v1/admin/users/au-adm/sessions", superCookie, nil, nil))
	admItems, _ := admList["items"].([]any)
	if len(admItems) != 1 {
		t.Fatalf("expected 1 active session for au-adm, got %v", admItems)
	}
	admSID := M(admItems[0].(map[string]any)).s("id")
	if r := callDrive("DELETE", "/api/v1/admin/users/au-adm/sessions/"+admSID, superCookie, nil, nil); r.Code != 204 {
		t.Fatalf("superadmin DELETE admin session expected 204, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/me", adminCookie, nil, nil); r.Code != 401 {
		t.Fatalf("revoked admin session expected 401, got %d %s", r.Code, r.Body.String())
	}
}
