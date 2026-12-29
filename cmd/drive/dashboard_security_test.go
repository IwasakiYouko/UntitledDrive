// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"testing"
)

func TestAdm01DashboardSecurityEvents24hSummary(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieAdmin := seedUserSession(d, "a1-sec-adm", "admin", 64<<20)

	// Seed active lockout + 24h security audit events + stale >24h events that must be excluded.
	d.rows(`insert into login_attempts(subject,failures,until_at,next_at) values
		('u-a1-lock',10,now()+interval '10 minutes',now()+interval '10 minutes')`)
	d.rows(`insert into audit(actor,role,ip,action,target,result,summary,created) values
		('u-a1-lock','user','198.51.100.0/24','authentication-failed','u-a1-lock','failure','{}'::jsonb,now()-interval '2 hours'),
		('u-a1-lock','user','198.51.100.0/24','authentication-failed','u-a1-lock','failure','{}'::jsonb,now()-interval '1 hour'),
		('u-a1-lock','user','198.51.100.0/24','authentication-failed','u-a1-lock','failure','{}'::jsonb,now()-interval '30 hours'),
		('u-a1-lock','user','198.51.100.0/24','login-lock','u-a1-lock','success','{}'::jsonb,now()-interval '1 hour'),
		('u-a1-lock','user','198.51.100.0/24','login-lock','u-a1-lock','success','{}'::jsonb,now()-interval '48 hours'),
		('','anonymous','198.51.100.0/24','suspected-credential-abuse','ip:sample','success','{}'::jsonb,now()-interval '30 minutes')`)

	rec := callDrive("GET", "/api/v1/admin/dashboard", cookieAdmin, nil, nil)
	if rec.Code != 200 {
		t.Fatalf("GET /admin/dashboard expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	dash := decodeJSON(t, rec)
	riskRaw, ok := dash["risk"].(map[string]any)
	if !ok {
		t.Fatalf("missing risk object on /admin/dashboard: %v", dash)
	}
	risk := M(riskRaw)
	if risk.n("locked") != 1 || risk.n("failedLogins24h") != 2 || risk.n("locks24h") != 1 || risk.n("credentialAbuse24h") != 1 {
		t.Fatalf("unexpected ADM-01 24h security summary: %v", risk)
	}
}
