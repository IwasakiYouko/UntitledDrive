// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestAdminCreateUserOneTimeSetupLink(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	cookieSuper := seedUserSession(d, "u-c9-sup", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "u-c9-adm", "admin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. ACC-09.2: Ordinary admin attempting to create an admin returns 403.
	if forbid := callDrive("POST", "/api/v1/admin/users", cookieAdmin,
		jsonPayload(M{"email": "newadm@example.test", "displayName": "New Adm", "role": "admin"}), jsonHdr); forbid.Code != 403 {
		t.Fatalf("ACC-09.2 ordinary admin creating admin expected 403, got %d %s", forbid.Code, forbid.Body.String())
	}

	// 2. Superadmin creates a passwordless standard user -> returns 24h one-time setup link + audit.
	rec := callDrive("POST", "/api/v1/admin/users", cookieSuper,
		jsonPayload(M{"email": "Alice.New@Example.Test", "displayName": "Alice New", "quota": int64(32 << 20)}), jsonHdr)
	if rec.Code != 200 {
		t.Fatalf("passwordless admin create user expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	created := decodeJSON(t, rec)
	uid := created.s("id")
	setupTok := created.s("setupToken")
	if uid == "" || setupTok == "" || created.n("setupExpiresIn") != 86400 || !strings.Contains(created.s("setupUrl"), "/reset?token="+setupTok) {
		t.Fatalf("unexpected setup link response: %v", created)
	}
	if created.s("email") != "alice.new@example.test" || created.b("verified") {
		t.Fatalf("admin-created email should be lowercased & unverified, got %v", created)
	}
	if d.one("select password from users where id=$1", uid).s("password") != "" {
		t.Fatalf("admin-created user must start without a local password")
	}
	if d.one("select id from audit where actor='u-c9-sup' and action='admin-create-user' and target=$1", uid) == nil {
		t.Fatalf("expected admin-create-user audit record")
	}

	// 3. Duplicate email -> 400 email_in_use.
	if dup := callDrive("POST", "/api/v1/admin/users", cookieSuper,
		jsonPayload(M{"email": "alice.new@example.test", "displayName": "Dup"}), jsonHdr); dup.Code != 400 || decodeJSON(t, dup).s("code") != "email_in_use" {
		t.Fatalf("duplicate email expected 400 email_in_use, got %d %s", dup.Code, dup.Body.String())
	}

	// 4. Before completing setup link, password login fails 401.
	if preLogin := callDrive("POST", "/api/v1/login", "",
		jsonPayload(M{"username": "alice.new@example.test", "password": "AnyPassword!2026"}), jsonHdr); preLogin.Code != 401 {
		t.Fatalf("passwordless account must reject login before setup, got %d", preLogin.Code)
	}

	// 5. ACC-09.1: Setup link works once (204), fails 410 on reuse, and enables email+password login (ACC-12).
	userPwd := "FirstTimeSet!2026"
	if setOK := callDrive("POST", "/api/v1/reset", "",
		jsonPayload(M{"token": setupTok, "password": userPwd}), jsonHdr); setOK.Code != 204 {
		t.Fatalf("one-time setup link expected 204, got %d %s", setOK.Code, setOK.Body.String())
	}
	if reuse := callDrive("POST", "/api/v1/reset", "",
		jsonPayload(M{"token": setupTok, "password": userPwd + "2"}), jsonHdr); reuse.Code != 410 || decodeJSON(t, reuse).s("code") != "reset_link_expired" {
		t.Fatalf("ACC-09.1 reused setup link expected 410 reset_link_expired, got %d %s", reuse.Code, reuse.Body.String())
	}
	if postLogin := callDrive("POST", "/api/v1/login", "",
		jsonPayload(M{"username": "alice.new@example.test", "password": userPwd}), jsonHdr); postLogin.Code != 200 {
		t.Fatalf("ACC-12 login with admin-set email after password setup expected 200, got %d %s", postLogin.Code, postLogin.Body.String())
	}
}
