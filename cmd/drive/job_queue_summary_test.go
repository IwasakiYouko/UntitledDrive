// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"testing"
)

func TestJob07DashboardQueueSummaryAndJobsFilter(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieAdmin := seedUserSession(d, "j7-admin", "admin", 64<<20)

	// Seed synthetic jobs across multiple kinds & statuses, including one queued >30 min ago (backlogAlert).
	d.rows(`insert into jobs(id,kind,source,target,status,created,updated,error) values
		('j7-p-q1','probe','f1','v1','queued',now()-interval '35 minutes',now()-interval '35 minutes',''),
		('j7-p-r1','probe','f2','v2','running',now()-interval '2 minutes',now()-interval '1 minute',''),
		('j7-p-d1','probe','f3','v3','done',now()-interval '20 seconds',now()-interval '10 seconds',''),
		('j7-p-d2','probe','f4','v4','done',now()-interval '50 seconds',now()-interval '10 seconds',''),
		('j7-p-old','probe','f5','v5','done',now()-interval '48 hours',now()-interval '47 hours',''),
		('j7-t-f1','transcode','f6','v6','failed',now()-interval '15 seconds',now()-interval '5 seconds','codec err'),
		('j7-c-q1','copy','u1','u2','queued',now()-interval '5 minutes',now()-interval '5 minutes','')`)

	dashRec := callDrive("GET", "/api/v1/admin/dashboard", cookieAdmin, nil, nil)
	if dashRec.Code != 200 {
		t.Fatalf("GET /admin/dashboard expected 200, got %d %s", dashRec.Code, dashRec.Body.String())
	}
	dash := decodeJSON(t, dashRec)
	jsRaw, ok := dash["jobSummary"].(map[string]any)
	if !ok {
		t.Fatalf("missing jobSummary on /admin/dashboard: %v", dash)
	}
	js := M(jsRaw)
	if js.n("queued") != 2 || js.n("running") != 1 || js.n("succeeded24h") != 2 || js.n("failed24h") != 1 || !js.b("backlogAlert") || js.n("oldestQueuedSeconds") < 2000 {
		t.Fatalf("unexpected jobSummary totals: %v", js)
	}
	byKindRaw, _ := js["byKind"].([]any)
	byKind := map[string]M{}
	for _, it := range byKindRaw {
		m := M(it.(map[string]any))
		byKind[m.s("kind")] = m
	}
	probe := byKind["probe"]
	if probe == nil || probe.n("queued") != 1 || probe.n("running") != 1 || probe.n("succeeded24h") != 2 || probe.n("avgMs24h") < 20000 || probe.n("p95Ms24h") < 35000 || probe.n("oldestQueuedSeconds") < 2000 {
		t.Fatalf("unexpected probe job stats: %v", probe)
	}
	tc := byKind["transcode"]
	if tc == nil || tc.n("failed24h") != 1 || tc.n("failed") != 1 || tc.n("avgMs24h") < 5000 {
		t.Fatalf("unexpected transcode job stats: %v", tc)
	}
	cp := byKind["copy"]
	if cp == nil || cp.n("queued") != 1 || cp.n("oldestQueuedSeconds") < 250 || cp.n("oldestQueuedSeconds") > 600 {
		t.Fatalf("unexpected copy job stats: %v", cp)
	}

	// Verify GET /admin/jobs supports kind & status query filters.
	fRec := callDrive("GET", "/api/v1/admin/jobs?kind=probe&status=queued", cookieAdmin, nil, nil)
	if fRec.Code != 200 {
		t.Fatalf("GET /admin/jobs filter expected 200, got %d %s", fRec.Code, fRec.Body.String())
	}
	fItems, _ := decodeJSON(t, fRec)["items"].([]any)
	if len(fItems) != 1 || M(fItems[0].(map[string]any)).s("id") != "j7-p-q1" {
		t.Fatalf("expected only j7-p-q1 from ?kind=probe&status=queued, got %v", fItems)
	}
}

func TestJob08ScheduledSnapshotOncePerInterval(t *testing.T) {
	_, a := setupSharedDriveFixture(t)
	b := connect()
	defer b.close()
	a.rows(`update settings set vals=vals || '{"enabled":true,"intervalHours":1}'::jsonb where section='backup'`)
	check := func(d *db, want int64) {
		t.Helper()
		if got := d.one("select count(*) n from snapshots where status='queued'").n("n"); got != want {
			t.Fatalf("queued snapshots: got %d, want %d", got, want)
		}
	}

	const begin = "begin isolation level read committed"
	a.rows(begin)
	a.tryQueueScheduledSnapshot()
	check(a, 1)
	b.rows(begin)
	b.tryQueueScheduledSnapshot()
	check(b, 0) // A holds the lock and its insert is still invisible.
	b.rows("commit")
	a.rows("rollback")

	b.rows(begin)
	b.tryQueueScheduledSnapshot()
	check(b, 1)
	a.rows(begin)
	check(a, 0)
	b.rows("commit")
	a.tryQueueScheduledSnapshot() // A started before B committed.
	check(a, 1)
	a.rows("commit")
	check(b, 1)

	a.rows("update snapshots set created=now()-interval '61 minutes'")
	a.rows(begin)
	a.tryQueueScheduledSnapshot()
	a.rows("commit")
	check(b, 2)
}
