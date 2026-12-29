// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func callMetrics(remoteAddr string, headers map[string]string, method string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1:8080/metrics", nil)
	req.RemoteAddr = remoteAddr
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	serve(rec, req)
	return rec
}

func TestMetricsEndpointAccessControlAndExposition(t *testing.T) {
	dir, d := setupSharedDriveFixture(t)
	t.Setenv("DRIVE_METRICS_TOKEN", "")

	// Seed a secondary pool, a queued job, 24h security audit records, a ready verified snapshot,
	// and trigger an API request so metrics have live values aligned with A1 dashboard.
	d.addPool("pool-met", "内部指标测试盘", 1<<30, 1)
	d.rows("insert into jobs(id,kind,source,target,status) values('job-met-1','probe','file-1','ver-1','queued')")
	d.rows("insert into login_attempts(subject,failures,until_at,next_at) values('met-locked-user',5,now()+interval '15 minutes',now()+interval '15 minutes')")
	d.rows("insert into audit(actor,action,target,ip) values('','authentication-failed','met-secret@example.test','198.51.100.7'),('','login-lock','met-secret@example.test','198.51.100.7'),('','suspected-credential-abuse','198.51.100.7','198.51.100.7')")
	d.rows("insert into snapshots(id,status,created,size,verified) values('snap-met-ready','ready',now()-interval '10 minutes',4096,now()-interval '5 minutes'),('snap-met-q','queued',now(),0,null)")
	if hz := callDrive("GET", "/healthz", "", nil, nil); hz.Code != 200 {
		t.Fatalf("GET /healthz expected 200, got %d", hz.Code)
	}

	// 1. OBS-03 external / non-loopback peer -> 403 forbidden.
	if ext := callMetrics("203.0.113.20:54321", nil, "GET"); ext.Code != 403 {
		t.Fatalf("external /metrics scrape expected 403, got %d %s", ext.Code, ext.Body.String())
	}

	// 2. Loopback peer carrying reverse-proxy forwarding headers -> 403 forbidden (blocks external proxied requests).
	if proxied := callMetrics("127.0.0.1:54321", map[string]string{"X-Forwarded-For": "203.0.113.20"}, "GET"); proxied.Code != 403 {
		t.Fatalf("proxied /metrics scrape expected 403, got %d %s", proxied.Code, proxied.Body.String())
	}

	// 3. Disallowed method -> 405.
	if postRec := callMetrics("127.0.0.1:54321", nil, "POST"); postRec.Code != 405 {
		t.Fatalf("POST /metrics expected 405, got %d", postRec.Code)
	}

	// 4. Direct loopback GET & HEAD -> 200 Prometheus text exposition format with live metrics & zero leaks.
	if headRec := callMetrics("127.0.0.1:54321", nil, "HEAD"); headRec.Code != 200 || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD /metrics expected 200 empty body, got %d len=%d", headRec.Code, headRec.Body.Len())
	}
	okRec := callMetrics("127.0.0.1:54321", nil, "GET")
	if okRec.Code != 200 {
		t.Fatalf("direct loopback GET /metrics expected 200, got %d %s", okRec.Code, okRec.Body.String())
	}
	if ct := okRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("unexpected /metrics Content-Type: %q", ct)
	}
	body := okRec.Body.String()
	for _, want := range []string{
		"drive_up 1",
		"drive_metrics_db_up 1",
		`drive_http_requests_total{class="health",status_class="2xx"}`,
		"drive_http_request_duration_seconds_count ",
		`drive_jobs_count{kind="probe",status="queued"} 1`,
		"drive_login_lockouts_active 1",
		"drive_security_failed_logins_24h 1",
		"drive_security_lockouts_24h 1",
		"drive_security_credential_abuse_24h 1",
		"drive_backup_enabled 0",
		"drive_backup_snapshots_queued 1",
		"drive_backup_last_ready_timestamp_seconds ",
		"drive_backup_last_verified_timestamp_seconds ",
		`drive_pool_up{pool="default",driver="local",status="active"} 1`,
		`drive_pool_up{pool="pool-met",driver="local",status="active"} 1`,
		`drive_pool_budget_bytes{pool="pool-met"} 1073741824`,
		`drive_pool_upload_reserved_bytes{pool="pool-met"} 0`,
		`drive_pool_copy_reserved_bytes{pool="pool-met"} 0`,
		`drive_pool_fs_free_bytes{pool="default"}`,
		"drive_go_goroutines ",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/metrics output missing expected metric %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "drive_backup_last_ready_timestamp_seconds 0\n") || strings.Contains(body, "drive_backup_last_verified_timestamp_seconds 0\n") {
		t.Fatalf("/metrics expected positive ready/verified snapshot timestamps:\n%s", body)
	}
	if strings.Contains(body, dir) || strings.Contains(body, "内部指标测试盘") || strings.Contains(body, "met-secret@example.test") || strings.Contains(body, "198.51.100.7") {
		t.Fatalf("/metrics must not leak host directory paths, pool display names, emails, or IP addresses")
	}

	// 5. Token mode: when DRIVE_METRICS_TOKEN is set, missing/wrong token -> 403; valid Bearer -> 200.
	t.Setenv("DRIVE_METRICS_TOKEN", "obs03-secret-token")
	if noTok := callMetrics("127.0.0.1:54321", nil, "GET"); noTok.Code != 403 {
		t.Fatalf("missing token with DRIVE_METRICS_TOKEN set expected 403, got %d", noTok.Code)
	}
	if badTok := callMetrics("127.0.0.1:54321", map[string]string{"Authorization": "Bearer wrong"}, "GET"); badTok.Code != 403 {
		t.Fatalf("wrong token expected 403, got %d", badTok.Code)
	}
	if goodTok := callMetrics("203.0.113.20:54321", map[string]string{"Authorization": "Bearer obs03-secret-token"}, "GET"); goodTok.Code != 200 {
		t.Fatalf("valid Bearer token expected 200, got %d %s", goodTok.Code, goodTok.Body.String())
	}
}
