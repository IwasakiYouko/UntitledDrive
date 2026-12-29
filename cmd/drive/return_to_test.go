// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"testing"
	"time"
)

func TestLoginAndOAuthReturnToOpenRedirectGuard(t *testing.T) {
	// 1. AUTH-01.3 & IDP-05.3: External, protocol-relative, script/data schemes, traversal,
	//    userinfo, control chars, and auth-loop targets are all rejected.
	badInputs := []string{
		"",
		"https://evil.example/files",
		"http://evil.example",
		"//evil.example/files",
		"///evil.example/files",
		`\\evil.example`,
		`/\evil.example`,
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"vbscript:msgbox(1)",
		"%2f%2fevil.example",
		"/%2fevil.example",
		"https://127.0.0.1:8080@evil.example/files",
		"/files/foo@evil.example",
		"/files\r\nSet-Cookie:x=1",
		"/files/../../etc/passwd",
		"/login",
		"/#/register",
		"/#/reset",
		"/#/setup",
		"/#/s/abc",
		"/#/admin/nonexistent",
	}
	for _, in := range badInputs {
		if got := sanitizeInternalReturnPath(in, true); got != "" {
			t.Fatalf("AUTH-01.3 malicious/invalid returnTo %q must be rejected, got %q", in, got)
		}
	}

	// 2. Valid intra-site relative paths normalize to canonical /#/... routes and respect role gating.
	validCases := []struct {
		in         string
		allowAdmin bool
		want       string
	}{
		{"files", false, "/#/files"},
		{"/files", false, "/#/files"},
		{"/#/files/fld-42", false, "/#/files/fld-42"},
		{"/settings", false, "/#/settings"},
		{"/#/search/report/fld-42", false, "/#/search/report/fld-42"},
		{"/#/admin/users", true, "/#/admin/users"},
		{"/#/admin/users", false, ""},
		{"/admin/storage", true, "/#/admin/storage"},
	}
	for _, tc := range validCases {
		if got := sanitizeInternalReturnPath(tc.in, tc.allowAdmin); got != tc.want {
			t.Fatalf("sanitizeInternalReturnPath(%q, %v) = %q, want %q", tc.in, tc.allowAdmin, got, tc.want)
		}
	}

	// 3. End-to-end POST /api/v1/login ignores external returnTo and respects role on admin returnTo.
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-rt-usr','rtusr','RT User','rtusr@example.test',true,$1,'user',$2)", passwordOp("RetStrong!2026", ""), int64(64<<20))
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-rt-adm','rtadm','RT Admin','rtadm@example.test',true,$1,'admin',$2)", passwordOp("RetStrong!2026", ""), int64(64<<20))

	rExt := decodeJSON(t, callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "rtusr", "password": "RetStrong!2026", "returnTo": "https://evil.example/phish"}), jsonHdr))
	if rExt.s("redirect") != "/#/files" {
		t.Fatalf("AUTH-01.3 external returnTo expected fallback /#/files, got %v", rExt["redirect"])
	}
	rInt := decodeJSON(t, callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "rtusr", "password": "RetStrong!2026", "returnTo": "/#/files/fld-99"}), jsonHdr))
	if rInt.s("redirect") != "/#/files/fld-99" {
		t.Fatalf("internal returnTo expected /#/files/fld-99, got %v", rInt["redirect"])
	}
	rAdmAsUsr := decodeJSON(t, callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "rtusr", "password": "RetStrong!2026", "returnTo": "/#/admin/users"}), jsonHdr))
	if rAdmAsUsr.s("redirect") != "/#/files" {
		t.Fatalf("standard user admin returnTo must fall back to /#/files, got %v", rAdmAsUsr["redirect"])
	}
	rAdmAsAdm := decodeJSON(t, callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "rtadm", "password": "RetStrong!2026", "returnTo": "/#/admin/users"}), jsonHdr))
	if rAdmAsAdm.s("redirect") != "/#/admin/users" {
		t.Fatalf("admin returnTo expected /#/admin/users, got %v", rAdmAsAdm["redirect"])
	}
}
