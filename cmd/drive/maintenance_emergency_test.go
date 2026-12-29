// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMaintenanceEmergencyCommands(t *testing.T) {
	_, d := setupSharedDriveFixture(t)

	// Seed local password session + non-local OIDC session + user with unverified admin-assigned email & TOTP.
	localCookie := seedUserSession(d, "u-em-local", "superadmin", 64<<20)
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota,totp,recovery) values('u-em-cli','emcli','EM CLI','em-cli@example.test',false,'invalid','user',$1,'JBSWY3DPEHPK3PXP','[\"h1\"]'::jsonb)", int64(64<<20))
	oidcTok := id()
	d.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'u-em-cli','oidc','dev-oidc',now()+interval '1 hour')", id(), digest(oidcTok))
	d.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'oauth-register','u-em-cli','{}',now()+interval '10 minutes')", digest("oa-reg-1"))
	oidcCookie := seal(oidcTok)

	// 1. INS-09.2: `settings safe-mode` recovers broken external captcha + attack mode + enabled providers back to built-in PoW.
	d.rows(`update settings set vals='{"mode":"local","attack":true,"routes":{"login":"broken-ext","register":"broken-ext"}}'::jsonb where section='captcha'`)
	d.rows(`update settings set vals='{"enabled":true}'::jsonb where section='providers'`)
	maintenance([]string{"settings", "safe-mode", "--yes"})

	capCfg := d.settings("captcha")
	if capCfg.s("mode") != "local" || capCfg.b("attack") {
		t.Fatalf("safe-mode must restore local mode & disable attack mode, got %v", capCfg)
	}
	routes, _ := capCfg["routes"].(map[string]any)
	if M(routes).s("login") != "local" {
		t.Fatalf("safe-mode must reset login route to local, got %v", routes)
	}
	if d.settings("providers").b("enabled") {
		t.Fatalf("safe-mode must disable providers")
	}
	if r := callDrive("GET", "/api/v1/me", localCookie, nil, nil); r.Code != 200 {
		t.Fatalf("safe-mode must keep local admin session active, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/me", oidcCookie, nil, nil); r.Code != 401 {
		t.Fatalf("safe-mode disabling providers must revoke non-local session, got %d", r.Code)
	}
	ch := callDrive("GET", "/api/v1/challenge?scene=login", "", nil, nil)
	if ch.Code != 200 || decodeJSON(t, ch).n("bits") != 16 {
		t.Fatalf("INS-09.2 built-in PoW challenge expected 200 bits=16 after safe-mode, got %d %s", ch.Code, ch.Body.String())
	}
	if d.one("select id from audit where actor='console' and action='settings-safe-mode'") == nil {
		t.Fatalf("INS-09.1 expected settings-safe-mode audit record")
	}

	// 2. `auth disable-idp --all` disables providers and clears non-local sessions & oauth-register challenges.
	d.rows(`update settings set vals='{"enabled":true}'::jsonb where section='providers'`)
	oidcTok2 := id()
	d.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,'u-em-cli','oidc','dev-oidc2',now()+interval '1 hour')", id(), digest(oidcTok2))
	d.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'oauth-register','u-em-cli','{}',now()+interval '10 minutes')", digest("oa-reg-2"))
	maintenance([]string{"auth", "disable-idp", "--all", "--yes"})
	if d.settings("providers").b("enabled") {
		t.Fatalf("disable-idp must set providers.enabled=false")
	}
	if d.one("select id from sessions where uid='u-em-cli' and method='oidc'") != nil {
		t.Fatalf("disable-idp must purge non-local sessions")
	}
	if d.one("select digest from challenges where purpose='oauth-register'") != nil {
		t.Fatalf("disable-idp must purge oauth-register challenges")
	}
	if d.one("select id from audit where actor='console' and action='auth-disable-idp' and target='all'") == nil {
		t.Fatalf("INS-09.1 expected auth-disable-idp audit record")
	}

	// 3. `storage reseal [--pool <id>]` restores missing secondary sentinel and rotates default sentinel.
	d.addPool("pool-rs", "重签池", 0, 1)
	secSentinel := filepath.Join(bulk.Name(), "pool-rs", ".drive")
	if err := os.Remove(secSentinel); err != nil {
		t.Fatalf("remove secondary sentinel: %v", err)
	}
	if rz := callDrive("GET", "/readyz", "", nil, nil); rz.Code != 200 || !decodeJSON(t, rz).b("degraded") {
		t.Fatalf("expected degraded /readyz before reseal, got %d %s", rz.Code, rz.Body.String())
	}
	maintenance([]string{"storage", "reseal", "--pool", "pool-rs", "--yes"})
	if rz := callDrive("GET", "/readyz", "", nil, nil); rz.Code != 200 || decodeJSON(t, rz).b("degraded") {
		t.Fatalf("expected healthy /readyz after pool-rs reseal, got %d %s", rz.Code, rz.Body.String())
	}
	oldDefMarker := d.one("select marker from pools where id='default'").s("marker")
	maintenance([]string{"storage", "reseal", "--yes"})
	newDefMarker := d.one("select marker from pools where id='default'").s("marker")
	if newDefMarker == "" || newDefMarker == oldDefMarker || !poolSentinelMatches("default", newDefMarker) {
		t.Fatalf("default pool reseal must rotate marker and match .drive on disk")
	}
	if d.one("select id from audit where actor='console' and action='storage-reseal' and target='pool-rs'") == nil ||
		d.one("select id from audit where actor='console' and action='storage-reseal' and target='default'") == nil {
		t.Fatalf("INS-09.1 expected storage-reseal audit records for both pools")
	}

	// 4. `admin reset-2fa` & `admin issue-reset-link` support unverified admin-set email, supersede old tokens & audit.
	maintenance([]string{"admin", "reset-2fa", "em-cli@example.test", "--yes"})
	if d.one("select totp from users where id='u-em-cli'").s("totp") != "" {
		t.Fatalf("reset-2fa must clear user TOTP")
	}
	maintenance([]string{"admin", "issue-reset-link", "em-cli@example.test", "--yes"})
	maintenance([]string{"admin", "issue-reset-link", "em-cli@example.test", "--yes"})
	if cnt := d.one("select count(*) n from challenges where subject='u-em-cli' and purpose='reset-token' and expires>now() and expires<=now()+interval '16 minutes'").n("n"); cnt != 1 {
		t.Fatalf("issue-reset-link must keep only latest 15-min reset-token, got %d", cnt)
	}
	if d.one("select id from audit where actor='console' and action='reset-2fa' and target='u-em-cli'") == nil ||
		d.one("select id from audit where actor='console' and action='issue-reset-link' and target='u-em-cli'") == nil {
		t.Fatalf("INS-09.1 expected reset-2fa and issue-reset-link audit records")
	}
}
