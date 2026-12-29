// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"encoding/csv"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAuditFilterAndExportIntegrityTruncationAndAuditTrail(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	superCookie := seedUserSession(d, "aud-sup", "superadmin", 64<<20)
	adminCookie := seedUserSession(d, "aud-adm", "admin", 64<<20)
	userCookie := seedUserSession(d, "aud-usr", "user", 64<<20)

	baseTime := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	t1 := baseTime.Add(1 * time.Minute)
	t2 := baseTime.Add(2 * time.Minute)
	t3 := baseTime.Add(3 * time.Minute)
	t4 := baseTime.Add(4 * time.Minute)

	d.rows(`insert into audit(actor,role,ip,action,target,result,summary,created) values
		('aud-adm','admin','198.51.100.10','adm09-syn','target-alpha','success','{"note":"ok","password":"leak"}'::jsonb,$1),
		('aud-adm','admin','198.51.100.20','adm09-syn','=SUM(1+1)','failure','{"reason":"denied"}'::jsonb,$2),
		('aud-sup','superadmin','203.0.113.5','adm09-syn','target-gamma','','{"legacy":true}'::jsonb,$3),
		('aud-sup','superadmin','203.0.113.6','adm09-syn','target-delta','success','{"step":4}'::jsonb,$4)`,
		t1.Format(time.RFC3339Nano), t2.Format(time.RFC3339Nano), t3.Format(time.RFC3339Nano), t4.Format(time.RFC3339Nano))

	// 1. Permissions & append-only immutability (ADM-09.1).
	if r := callDrive("GET", "/api/v1/admin/audit", userCookie, nil, nil); r.Code != 403 {
		t.Fatalf("standard user GET /admin/audit expected 403, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/admin/audit/export", adminCookie, nil, nil); r.Code != 403 {
		t.Fatalf("ordinary admin GET /admin/audit/export expected 403, got %d", r.Code)
	}
	if r := callDrive("DELETE", "/api/v1/admin/audit", superCookie, nil, nil); r.Code == 200 || r.Code == 204 {
		t.Fatalf("DELETE /admin/audit must be rejected, got %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/audit", superCookie, jsonPayload(M{"action": "x"}), map[string]string{"Content-Type": "application/json"}); r.Code == 200 || r.Code == 204 {
		t.Fatalf("PATCH /admin/audit must be rejected, got %d", r.Code)
	}

	// 2. All 6 filters (actor, ip, action, target, result, from/to) & validation.
	if r := callDrive("GET", "/api/v1/admin/audit?result=bogus", adminCookie, nil, nil); r.Code != 400 {
		t.Fatalf("invalid result filter expected 400, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/admin/audit?from="+url.QueryEscape(t4.Format(time.RFC3339Nano))+"&to="+url.QueryEscape(t1.Format(time.RFC3339Nano)), adminCookie, nil, nil); r.Code != 400 {
		t.Fatalf("to <= from expected 400, got %d", r.Code)
	}
	qURL := "/api/v1/admin/audit?actor=aud-adm&ip=198.51.100.20&action=adm09-syn&target=SUM&result=failure&from=" + url.QueryEscape(t1.Format(time.RFC3339Nano)) + "&to=" + url.QueryEscape(t4.Format(time.RFC3339Nano))
	fData := decodeJSON(t, callDrive("GET", qURL, adminCookie, nil, nil))
	fItems, _ := fData["items"].([]any)
	if len(fItems) != 1 || M(fItems[0].(map[string]any)).s("target") != "=SUM(1+1)" {
		t.Fatalf("6-filter query expected 1 matching row, got %v", fItems)
	}
	unkData := decodeJSON(t, callDrive("GET", "/api/v1/admin/audit?action=adm09-syn&result=unknown", adminCookie, nil, nil))
	unkItems, _ := unkData["items"].([]any)
	if len(unkItems) != 1 || M(unkItems[0].(map[string]any)).s("target") != "target-gamma" {
		t.Fatalf("result=unknown filter expected legacy empty-result row, got %v", unkItems)
	}

	// 3. Export truncation signal, CSV formula protection, summary sanitization, no-store header, and audit-export logging.
	prevLimit := auditExportLimit
	auditExportLimit = 3
	defer func() { auditExportLimit = prevLimit }()

	expTrunc := callDrive("GET", "/api/v1/admin/audit/export?action=adm09-syn", superCookie, nil, nil)
	if expTrunc.Code != 200 {
		t.Fatalf("truncated audit export expected 200, got %d %s", expTrunc.Code, expTrunc.Body.String())
	}
	if !strings.Contains(expTrunc.Header().Get("Content-Type"), "text/csv") ||
		expTrunc.Header().Get("Cache-Control") != "private, no-store" ||
		expTrunc.Header().Get("X-Export-Truncated") != "true" ||
		expTrunc.Header().Get("X-Export-Count") != "3" ||
		expTrunc.Header().Get("X-Export-Limit") != "3" {
		t.Fatalf("unexpected truncated export headers: %v", expTrunc.Header())
	}
	recs, err := csv.NewReader(strings.NewReader(expTrunc.Body.String())).ReadAll()
	if err != nil {
		t.Fatalf("parse truncated audit CSV: %v", err)
	}
	if len(recs) != 4 { // header + 3 rows (newest 3 of 4: delta, gamma, =SUM)
		t.Fatalf("expected header + 3 rows in truncated CSV, got %d rows", len(recs))
	}
	if recs[3][6] != "'=SUM(1+1)" {
		t.Fatalf("expected neutralized formula cell '=SUM(1+1), got %q", recs[3][6])
	}
	if strings.Contains(expTrunc.Body.String(), "leak") {
		t.Fatalf("sensitive summary field leaked in CSV export: %s", expTrunc.Body.String())
	}
	expAud1 := d.one("select summary->>'truncated' tr, summary->>'count' cnt, summary->>'limit' lim from audit where actor='aud-sup' and action='audit-export' order by id desc limit 1")
	if expAud1 == nil || expAud1.s("tr") != "true" || expAud1.s("cnt") != "3" || expAud1.s("lim") != "3" {
		t.Fatalf("expected audit-export log with truncated=true count=3 limit=3, got %v", expAud1)
	}

	// Non-truncated filtered export (1 row < limit 3) must report X-Export-Truncated: false & sanitize password in summary.
	expFull := callDrive("GET", "/api/v1/admin/audit/export?action=adm09-syn&target=target-alpha", superCookie, nil, nil)
	if expFull.Code != 200 || expFull.Header().Get("X-Export-Truncated") != "false" || expFull.Header().Get("X-Export-Count") != "1" {
		t.Fatalf("non-truncated export expected 200 truncated=false count=1, got %d %v", expFull.Code, expFull.Header())
	}
	fullRecs, err := csv.NewReader(strings.NewReader(expFull.Body.String())).ReadAll()
	if err != nil || len(fullRecs) != 2 {
		t.Fatalf("parse non-truncated audit CSV expected 2 records, err=%v got %d", err, len(fullRecs))
	}
	if strings.Contains(fullRecs[1][8], "leak") || !strings.Contains(fullRecs[1][8], `"note":"ok"`) {
		t.Fatalf("expected sanitized summary keeping note=ok without leak, got %q", fullRecs[1][8])
	}
	expAud2 := d.one("select summary->>'truncated' tr, summary->>'count' cnt from audit where actor='aud-sup' and action='audit-export' order by id desc limit 1")
	if expAud2 == nil || expAud2.s("tr") != "false" || expAud2.s("cnt") != "1" {
		t.Fatalf("expected audit-export log with truncated=false count=1, got %v", expAud2)
	}
}
