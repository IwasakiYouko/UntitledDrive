// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdm02UserDetailIdentitiesAndRecentActivityReadOnly(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "a2-det-sup", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "a2-det-adm", "admin", 64<<20)
	cookieUser := seedUserSession(d, "a2-det-usr", "user", 64<<20)

	// Seed bound identity (with private external subject that must NOT leak) and 12 audit rows.
	d.rows(`insert into identities(provider,subject,uid) values('github','secret-ext-sub-999','a2-det-usr')`)
	for i := 1; i <= 12; i++ {
		d.rows(`insert into audit(actor,role,ip,action,target,result,summary,created)
			values('a2-det-usr','user','198.51.100.0/24',$1,'a2-det-usr','success','{"secret":"hidden"}'::jsonb,now()-make_interval(mins=>$2))`,
			fmt.Sprintf("act-%02d", i), 20-i)
	}
	d.rows(`insert into audit(actor,role,ip,action,target,result,summary,created)
		values('a2-det-sup','superadmin','198.51.100.0/24','super-secret-op','a2-det-sup','success','{}'::jsonb,now())`)

	// 1. Standard user cannot access admin user detail endpoint (403).
	if rec := callDrive("GET", "/api/v1/admin/users/a2-det-usr", cookieUser, nil, nil); rec.Code != 403 {
		t.Fatalf("user GET /admin/users/:id expected 403, got %d", rec.Code)
	}

	// 2. Admin viewing standard user receives bound identities (without subject) and latest 10 activities (newest first).
	admRec := callDrive("GET", "/api/v1/admin/users/a2-det-usr", cookieAdmin, nil, nil)
	if admRec.Code != 200 {
		t.Fatalf("admin GET /admin/users/:id expected 200, got %d %s", admRec.Code, admRec.Body.String())
	}
	raw := admRec.Body.String()
	if strings.Contains(raw, "secret-ext-sub-999") || strings.Contains(raw, `"hidden"`) {
		t.Fatalf("admin user detail leaked identity subject or audit summary: %s", raw)
	}
	det := decodeJSON(t, admRec)
	idents, _ := det["identities"].([]any)
	if len(idents) != 1 || M(idents[0].(map[string]any)).s("provider") != "github" {
		t.Fatalf("expected 1 github identity, got %v", det["identities"])
	}
	acts, _ := det["recentActivity"].([]any)
	if len(acts) != 10 {
		t.Fatalf("expected recentActivity capped at 10, got %d", len(acts))
	}
	firstAct := M(acts[0].(map[string]any))
	if firstAct.s("action") != "act-12" || firstAct.s("result") != "success" || firstAct.s("ip") != "198.51.100.0/24" {
		t.Fatalf("expected newest act-12 first, got %v", firstAct)
	}

	// 3. Ordinary admin does NOT receive superadmin's recentActivity; superadmin DOES.
	admOnSup := decodeJSON(t, callDrive("GET", "/api/v1/admin/users/a2-det-sup", cookieAdmin, nil, nil))
	if admOnSup.has("recentActivity") {
		t.Fatalf("ordinary admin must not see superadmin recentActivity: %v", admOnSup["recentActivity"])
	}
	supOnSup := decodeJSON(t, callDrive("GET", "/api/v1/admin/users/a2-det-sup", cookieSuper, nil, nil))
	supActs, _ := supOnSup["recentActivity"].([]any)
	if len(supActs) < 1 || M(supActs[0].(map[string]any)).s("action") != "super-secret-op" {
		t.Fatalf("superadmin viewing own detail expected recentActivity, got %v", supOnSup["recentActivity"])
	}
}

func TestAdm02UnlockAndDisableRequireRecentOperator(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	admin := seedUserSession(d, "a2-op-admin", "admin", 64<<20)
	super := seedUserSession(d, "a2-op-super", "superadmin", 64<<20)
	seedUserSession(d, "a2-op-target", "user", 64<<20)
	d.rows("insert into login_attempts(subject,failures,until_at,next_at) values('a2-op-target',10,now()+interval '12 minutes',now()+interval '12 minutes')")
	const path = "/api/v1/admin/users/a2-op-target"
	setStatus := func(cookie, status string) *httptest.ResponseRecorder {
		return callDrive("PATCH", path, cookie, jsonPayload(M{"status": status}), map[string]string{"Content-Type": "application/json"})
	}
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid in ('a2-op-admin','a2-op-super')")
	for _, cookie := range []string{admin, super} {
		if r := callDrive("POST", path+"/unlock", cookie, nil, nil); r.Code != 403 || decodeJSON(t, r).s("code") != "reauth" {
			t.Fatalf("unlock without recent verification: %d", r.Code)
		}
		if r := setStatus(cookie, "disabled"); r.Code != 403 || decodeJSON(t, r).s("code") != "reauth" {
			t.Fatalf("disable without recent verification: %d", r.Code)
		}
	}
	if d.one("select subject from login_attempts where subject='a2-op-target'") == nil || d.one("select status from users where id='a2-op-target'").s("status") != "active" {
		t.Fatal("unverified operations changed the lock or account status")
	}
	d.rows("update sessions set renewed=now() where uid='a2-op-admin'")
	if r := callDrive("POST", path+"/unlock", admin, nil, nil); r.Code != 204 || d.one("select subject from login_attempts where subject='a2-op-target'") != nil {
		t.Fatalf("verified unlock: %d", r.Code)
	}
	if r := setStatus(admin, "disabled"); r.Code != 200 || decodeJSON(t, r).s("status") != "disabled" {
		t.Fatalf("verified disable: %d", r.Code)
	}
	for action, target := range map[string]string{"POST": "/admin/users/a2-op-target/unlock", "PATCH": "/admin/users/a2-op-target"} {
		if d.one("select count(*) n from audit where actor='a2-op-admin' and result='success' and action=$1 and target=$2", action, target).n("n") != 1 {
			t.Fatalf("expected one successful audit entry for %s", action)
		}
	}
	if r := setStatus(super, "active"); r.Code != 200 || decodeJSON(t, r).s("status") != "active" {
		t.Fatalf("re-enable should retain its existing rules: %d", r.Code)
	}
}
