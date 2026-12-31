// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/hmac"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	metricsBuckets = []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
	httpMetricsMu  sync.Mutex
	httpReqCounts  = map[string]uint64{}
	httpDurBuckets = make([]uint64, len(metricsBuckets)+1)
	httpDurSum     float64
	httpDurCount   uint64
)

type metricsResponseWriter struct {
	http.ResponseWriter
	status int
}

func (m *metricsResponseWriter) WriteHeader(code int) {
	if m.status == 0 {
		m.status = code
	}
	m.ResponseWriter.WriteHeader(code)
}

func (m *metricsResponseWriter) Write(p []byte) (int, error) {
	if m.status == 0 {
		m.status = http.StatusOK
	}
	return m.ResponseWriter.Write(p)
}

func (m *metricsResponseWriter) Flush() {
	if fl, ok := m.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (m *metricsResponseWriter) Unwrap() http.ResponseWriter {
	return m.ResponseWriter
}

func classifyMetricRoute(p string) string {
	switch {
	case p == "/healthz" || p == "/readyz":
		return "health"
	case p == "/metrics":
		return "metrics"
	case p == "/api/upload/tus" || strings.HasPrefix(p, "/api/upload/tus/"):
		return "upload"
	case strings.HasPrefix(p, "/api/v1/public/"):
		return "public"
	case strings.HasPrefix(p, "/d/"):
		return "direct"
	case strings.HasPrefix(p, "/api/v1/"):
		return "api"
	default:
		return "other"
	}
}

func recordHTTPMetric(path string, status int, dur time.Duration) {
	if status <= 0 {
		status = http.StatusOK
	}
	sc := fmt.Sprintf("%dxx", status/100)
	cls := classifyMetricRoute(path)
	secs := dur.Seconds()
	if secs < 0 {
		secs = 0
	}
	key := cls + "\x00" + sc
	httpMetricsMu.Lock()
	httpReqCounts[key]++
	httpDurCount++
	httpDurSum += secs
	placed := false
	for i, b := range metricsBuckets {
		if secs <= b {
			httpDurBuckets[i]++
			placed = true
			break
		}
	}
	if !placed {
		httpDurBuckets[len(metricsBuckets)]++
	}
	httpMetricsMu.Unlock()
}

func promEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

func isDirectLoopbackPeer(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return addr.Unmap().IsLoopback()
}

func metricsAuthorized(r *http.Request) bool {
	tok := strings.TrimSpace(os.Getenv("DRIVE_METRICS_TOKEN"))
	if tok != "" {
		auth := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if !strings.HasPrefix(auth, prefix) {
			return false
		}
		given := strings.TrimSpace(auth[len(prefix):])
		return len(given) > 0 && hmac.Equal([]byte(given), []byte(tok))
	}
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Real-IP") != "" {
		return false
	}
	return isDirectLoopbackPeer(r.RemoteAddr)
}

// serveMetricsEndpoint implements OBS-03 internal Prometheus exposition at /metrics.
// Never exposed via reverse proxy; restricted to direct loopback peers or DRIVE_METRICS_TOKEN.
// Emits operational gauges/counters keyed by pool ID only (never addresses, emails, or host paths).
func serveMetricsEndpoint(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		if r.Method != "HEAD" {
			_ = json.NewEncoder(w).Encode(M{"code": "method_not_allowed", "message": "请求方法不受支持"})
		}
		return
	}
	if !metricsAuthorized(r) {
		w.WriteHeader(http.StatusForbidden)
		if r.Method != "HEAD" {
			_ = json.NewEncoder(w).Encode(M{"code": "forbidden", "message": "指标端点仅限内部网络或携带有效令牌访问"})
		}
		return
	}
	body := buildPrometheusMetrics()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != "HEAD" {
		_, _ = w.Write([]byte(body))
	}
}

func buildPrometheusMetrics() string {
	var b strings.Builder

	b.WriteString("# HELP drive_up Whether the UntitledDrive server process is running.\n")
	b.WriteString("# TYPE drive_up gauge\n")
	b.WriteString("drive_up 1\n")

	b.WriteString("# HELP drive_api_slots_in_use Active in-flight requests holding API concurrency slots.\n")
	b.WriteString("# TYPE drive_api_slots_in_use gauge\n")
	fmt.Fprintf(&b, "drive_api_slots_in_use %d\n", len(slots))
	b.WriteString("# HELP drive_api_slots_capacity Maximum concurrent API slots.\n")
	b.WriteString("# TYPE drive_api_slots_capacity gauge\n")
	fmt.Fprintf(&b, "drive_api_slots_capacity %d\n", cap(slots))

	b.WriteString("# HELP drive_hash_slots_in_use Active Argon2id password hash computations.\n")
	b.WriteString("# TYPE drive_hash_slots_in_use gauge\n")
	fmt.Fprintf(&b, "drive_hash_slots_in_use %d\n", len(hashSlots))
	b.WriteString("# HELP drive_hash_slots_capacity Maximum concurrent Argon2id hash slots.\n")
	b.WriteString("# TYPE drive_hash_slots_capacity gauge\n")
	fmt.Fprintf(&b, "drive_hash_slots_capacity %d\n", cap(hashSlots))

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	b.WriteString("# HELP drive_go_goroutines Number of goroutines.\n")
	b.WriteString("# TYPE drive_go_goroutines gauge\n")
	fmt.Fprintf(&b, "drive_go_goroutines %d\n", runtime.NumGoroutine())
	b.WriteString("# HELP drive_go_mem_alloc_bytes Allocated heap memory in bytes.\n")
	b.WriteString("# TYPE drive_go_mem_alloc_bytes gauge\n")
	fmt.Fprintf(&b, "drive_go_mem_alloc_bytes %d\n", ms.Alloc)
	b.WriteString("# HELP drive_go_mem_sys_bytes Total memory obtained from OS in bytes.\n")
	b.WriteString("# TYPE drive_go_mem_sys_bytes gauge\n")
	fmt.Fprintf(&b, "drive_go_mem_sys_bytes %d\n", ms.Sys)

	httpMetricsMu.Lock()
	reqKeys := make([]string, 0, len(httpReqCounts))
	reqCopy := make(map[string]uint64, len(httpReqCounts))
	for k, v := range httpReqCounts {
		reqKeys = append(reqKeys, k)
		reqCopy[k] = v
	}
	durBuckets := append([]uint64(nil), httpDurBuckets...)
	durSum := httpDurSum
	durCount := httpDurCount
	httpMetricsMu.Unlock()

	sort.Strings(reqKeys)
	b.WriteString("# HELP drive_http_requests_total Total HTTP requests handled by route class and status class.\n")
	b.WriteString("# TYPE drive_http_requests_total counter\n")
	for _, k := range reqKeys {
		cls, sc, _ := strings.Cut(k, "\x00")
		fmt.Fprintf(&b, "drive_http_requests_total{class=\"%s\",status_class=\"%s\"} %d\n", promEscape(cls), promEscape(sc), reqCopy[k])
	}

	b.WriteString("# HELP drive_http_request_duration_seconds HTTP request duration distribution in seconds.\n")
	b.WriteString("# TYPE drive_http_request_duration_seconds histogram\n")
	var cum uint64
	for i, le := range metricsBuckets {
		cum += durBuckets[i]
		fmt.Fprintf(&b, "drive_http_request_duration_seconds_bucket{le=\"%g\"} %d\n", le, cum)
	}
	cum += durBuckets[len(metricsBuckets)]
	fmt.Fprintf(&b, "drive_http_request_duration_seconds_bucket{le=\"+Inf\"} %d\n", cum)
	fmt.Fprintf(&b, "drive_http_request_duration_seconds_sum %.6f\n", durSum)
	fmt.Fprintf(&b, "drive_http_request_duration_seconds_count %d\n", durCount)

	dbUp := 0
	var uploadsActive, uploadsReserved int64
	var loginFailuresActive, loginLockoutsActive, remoteHalted int64
	var secFailed24h, secLocks24h, secAbuse24h int64
	var backupEnabled int
	var backupQueued, backupLastReady, backupLastVerified int64
	var oldestQueuedSec int64
	var jobRows, poolRows, poolJobs []M
	var parts map[string]migrationReservation

	func() {
		defer func() { _ = recover() }()
		d := connect()
		defer d.close()
		// Read reservations and pool usage from one snapshot across a migration switch.
		d.rows("BEGIN ISOLATION LEVEL REPEATABLE READ, READ ONLY")
		defer func() {
			defer func() { _ = recover() }()
			d.rows("ROLLBACK")
		}()
		d.rows("SET LOCAL statement_timeout = '3000ms'")
		if ping := d.one("select 1 ok"); ping == nil || ping.n("ok") != 1 {
			return
		}
		dbUp = 1

		if r := d.one("select count(*) n, coalesce(sum(size),0) bytes from uploads where expires>now()"); r != nil {
			uploadsActive = r.n("n")
			uploadsReserved = r.n("bytes")
		}
		if r := d.one("select count(*) n from login_attempts where until_at>now()"); r != nil {
			loginFailuresActive = r.n("n")
		}
		if r := d.one(`select
			(select count(*) from login_attempts where next_at>now()) locked,
			(select count(*) from audit where action='authentication-failed' and created>=now()-interval '24 hours') "failed24h",
			(select count(*) from audit where action='login-lock' and created>=now()-interval '24 hours') "locks24h",
			(select count(*) from audit where action='suspected-credential-abuse' and created>=now()-interval '24 hours') "abuse24h"`); r != nil {
			loginLockoutsActive = r.n("locked")
			secFailed24h = r.n("failed24h")
			secLocks24h = r.n("locks24h")
			secAbuse24h = r.n("abuse24h")
		}
		if r := d.one("select coalesce((vals->>'enabled')::boolean, false) enabled from settings where section='backup'"); r != nil && r.b("enabled") {
			backupEnabled = 1
		}
		if r := d.one(`select
			(select count(*) from snapshots where status in ('queued','running')) queued,
			(select coalesce(extract(epoch from max(created))::bigint, 0) from snapshots where status='ready') "lastReady",
			(select coalesce(extract(epoch from max(verified))::bigint, 0) from snapshots where status='ready' and verified is not null) "lastVerified"`); r != nil {
			backupQueued = r.n("queued")
			backupLastReady = r.n("lastReady")
			backupLastVerified = r.n("lastVerified")
		}
		if r := d.one("select count(*) n from remote_health where halted"); r != nil {
			remoteHalted = r.n("n")
		}
		if r := d.one("select coalesce(extract(epoch from (now()-min(created)))::bigint,0) age from jobs where status='queued'"); r != nil {
			if age := r.n("age"); age > 0 {
				oldestQueuedSec = age
			}
		}
		jobRows = d.rows("select kind,status,count(*) n from jobs group by kind,status order by kind,status")
		parts = d.migrationReservations("", "")
		poolRows = d.rows(poolSQL + " order by (p.id<>'default'),p.id")
		// Use the same processed count as A6. Remote replica transfers can
		// still be pending, and an object may be shared by multiple jobs.
		poolJobs = d.rows(`select j.target as pool,j.kind,j.status,count(*) n,
			case when count(j.done)=count(*) then sum(j.done) end as processed
			from jobs j join pools p on p.id=j.target
			where j.kind in ('migrate','replicate') and j.status not in ('done','cancelled')
			group by j.target,j.kind,j.status order by j.target,j.kind,j.status`)
	}()

	b.WriteString("# HELP drive_metrics_db_up Whether the read-only database probe succeeded during metrics scrape.\n")
	b.WriteString("# TYPE drive_metrics_db_up gauge\n")
	fmt.Fprintf(&b, "drive_metrics_db_up %d\n", dbUp)

	if dbUp == 1 {
		b.WriteString("# HELP drive_uploads_active Active non-expired upload sessions.\n")
		b.WriteString("# TYPE drive_uploads_active gauge\n")
		fmt.Fprintf(&b, "drive_uploads_active %d\n", uploadsActive)

		b.WriteString("# HELP drive_uploads_reserved_bytes Bytes currently reserved by active upload sessions.\n")
		b.WriteString("# TYPE drive_uploads_reserved_bytes gauge\n")
		fmt.Fprintf(&b, "drive_uploads_reserved_bytes %d\n", uploadsReserved)

		b.WriteString("# HELP drive_login_failures_active Active login failure / lockout records.\n")
		b.WriteString("# TYPE drive_login_failures_active gauge\n")
		fmt.Fprintf(&b, "drive_login_failures_active %d\n", loginFailuresActive)

		b.WriteString("# HELP drive_login_lockouts_active Accounts currently locked out from signing in.\n")
		b.WriteString("# TYPE drive_login_lockouts_active gauge\n")
		fmt.Fprintf(&b, "drive_login_lockouts_active %d\n", loginLockoutsActive)

		b.WriteString("# HELP drive_security_failed_logins_24h Failed sign-in audit events in the last 24 hours.\n")
		b.WriteString("# TYPE drive_security_failed_logins_24h gauge\n")
		fmt.Fprintf(&b, "drive_security_failed_logins_24h %d\n", secFailed24h)

		b.WriteString("# HELP drive_security_lockouts_24h Login lockout audit events in the last 24 hours.\n")
		b.WriteString("# TYPE drive_security_lockouts_24h gauge\n")
		fmt.Fprintf(&b, "drive_security_lockouts_24h %d\n", secLocks24h)

		b.WriteString("# HELP drive_security_credential_abuse_24h Suspected credential-stuffing alerts in the last 24 hours.\n")
		b.WriteString("# TYPE drive_security_credential_abuse_24h gauge\n")
		fmt.Fprintf(&b, "drive_security_credential_abuse_24h %d\n", secAbuse24h)

		b.WriteString("# HELP drive_backup_enabled Whether scheduled disaster-recovery backups are enabled (1=on, 0=off).\n")
		b.WriteString("# TYPE drive_backup_enabled gauge\n")
		fmt.Fprintf(&b, "drive_backup_enabled %d\n", backupEnabled)

		b.WriteString("# HELP drive_backup_snapshots_queued Queued or running backup snapshot jobs.\n")
		b.WriteString("# TYPE drive_backup_snapshots_queued gauge\n")
		fmt.Fprintf(&b, "drive_backup_snapshots_queued %d\n", backupQueued)

		b.WriteString("# HELP drive_backup_last_ready_timestamp_seconds Unix timestamp of the latest ready backup snapshot (0 if none).\n")
		b.WriteString("# TYPE drive_backup_last_ready_timestamp_seconds gauge\n")
		fmt.Fprintf(&b, "drive_backup_last_ready_timestamp_seconds %d\n", backupLastReady)

		b.WriteString("# HELP drive_backup_last_verified_timestamp_seconds Unix timestamp of the latest verified ready backup snapshot (0 if none).\n")
		b.WriteString("# TYPE drive_backup_last_verified_timestamp_seconds gauge\n")
		fmt.Fprintf(&b, "drive_backup_last_verified_timestamp_seconds %d\n", backupLastVerified)

		b.WriteString("# HELP drive_remote_endpoints_halted Remote storage endpoints currently halted by health protection.\n")
		b.WriteString("# TYPE drive_remote_endpoints_halted gauge\n")
		fmt.Fprintf(&b, "drive_remote_endpoints_halted %d\n", remoteHalted)

		b.WriteString("# HELP drive_jobs_oldest_queued_seconds Age in seconds of the oldest queued background job.\n")
		b.WriteString("# TYPE drive_jobs_oldest_queued_seconds gauge\n")
		fmt.Fprintf(&b, "drive_jobs_oldest_queued_seconds %d\n", oldestQueuedSec)

		b.WriteString("# HELP drive_jobs_count Background jobs grouped by kind and status.\n")
		b.WriteString("# TYPE drive_jobs_count gauge\n")
		for _, jr := range jobRows {
			fmt.Fprintf(&b, "drive_jobs_count{kind=\"%s\",status=\"%s\"} %d\n", promEscape(jr.s("kind")), promEscape(jr.s("status")), jr.n("n"))
		}

		b.WriteString("# HELP drive_pool_jobs_count Unfinished migration and replica jobs by target pool, kind and status.\n")
		b.WriteString("# TYPE drive_pool_jobs_count gauge\n")
		for _, j := range poolJobs {
			fmt.Fprintf(&b, "drive_pool_jobs_count{pool=\"%s\",kind=\"%s\",status=\"%s\"} %d\n", promEscape(j.s("pool")), promEscape(j.s("kind")), promEscape(j.s("status")), j.n("n"))
		}
		b.WriteString("# HELP drive_pool_job_processed_objects Objects processed across unfinished jobs by target pool, kind and status. Remote verification may still be pending.\n")
		b.WriteString("# TYPE drive_pool_job_processed_objects gauge\n")
		for _, j := range poolJobs {
			if j.has("processed") {
				fmt.Fprintf(&b, "drive_pool_job_processed_objects{pool=\"%s\",kind=\"%s\",status=\"%s\"} %d\n", promEscape(j.s("pool")), promEscape(j.s("kind")), promEscape(j.s("status")), j.n("processed"))
			}
		}

		b.WriteString("# HELP drive_pool_up Whether a storage pool is active and not suspended (by pool ID).\n")
		b.WriteString("# TYPE drive_pool_up gauge\n")
		b.WriteString("# HELP drive_pool_budget_bytes Configured storage budget in bytes (0 means unlimited).\n")
		b.WriteString("# TYPE drive_pool_budget_bytes gauge\n")
		b.WriteString("# HELP drive_pool_used_bytes Stored blob and replica bytes in the pool.\n")
		b.WriteString("# TYPE drive_pool_used_bytes gauge\n")
		b.WriteString("# HELP drive_pool_reserved_bytes Total pool bytes reserved for uploads, cross-owner copies, redirects and local migrations.\n")
		b.WriteString("# TYPE drive_pool_reserved_bytes gauge\n")
		b.WriteString("# HELP drive_pool_upload_reserved_bytes Active upload session reserved bytes in the pool.\n")
		b.WriteString("# TYPE drive_pool_upload_reserved_bytes gauge\n")
		b.WriteString("# HELP drive_pool_copy_reserved_bytes Active cross-owner copy write reserved bytes in the pool.\n")
		b.WriteString("# TYPE drive_pool_copy_reserved_bytes gauge\n")
		b.WriteString("# HELP drive_pool_migration_reserved_bytes Local migration budget reserved in the pool, including pending cleanup.\n")
		b.WriteString("# TYPE drive_pool_migration_reserved_bytes gauge\n")
		b.WriteString("# HELP drive_pool_dead_bytes Uncompacted dead bytes in local pack files.\n")
		b.WriteString("# TYPE drive_pool_dead_bytes gauge\n")
		b.WriteString("# HELP drive_pool_transfers_queued Queued remote transfer tasks for the pool.\n")
		b.WriteString("# TYPE drive_pool_transfers_queued gauge\n")
		b.WriteString("# HELP drive_pool_transfers_failed Failed remote transfer tasks for the pool.\n")
		b.WriteString("# TYPE drive_pool_transfers_failed gauge\n")
		b.WriteString("# HELP drive_pool_fs_free_bytes Available filesystem bytes on local pool directories.\n")
		b.WriteString("# TYPE drive_pool_fs_free_bytes gauge\n")

		for _, pr := range poolRows {
			pid := promEscape(pr.s("id"))
			migrationReserved := parts[pr.s("id")].budget
			drv := promEscape(pr.s("driver"))
			st := promEscape(pr.s("status"))
			up := 0
			if pr.s("status") == "active" && pr.s("suspendedReason") == "" {
				up = 1
			}
			fmt.Fprintf(&b, "drive_pool_up{pool=\"%s\",driver=\"%s\",status=\"%s\"} %d\n", pid, drv, st, up)
			fmt.Fprintf(&b, "drive_pool_budget_bytes{pool=\"%s\"} %d\n", pid, pr.n("budget"))
			fmt.Fprintf(&b, "drive_pool_used_bytes{pool=\"%s\"} %d\n", pid, pr.n("used"))
			fmt.Fprintf(&b, "drive_pool_reserved_bytes{pool=\"%s\"} %d\n", pid, pr.n("reserved")+migrationReserved)
			fmt.Fprintf(&b, "drive_pool_upload_reserved_bytes{pool=\"%s\"} %d\n", pid, pr.n("uploadReserved"))
			fmt.Fprintf(&b, "drive_pool_copy_reserved_bytes{pool=\"%s\"} %d\n", pid, pr.n("copyReserved"))
			fmt.Fprintf(&b, "drive_pool_migration_reserved_bytes{pool=\"%s\"} %d\n", pid, migrationReserved)
			fmt.Fprintf(&b, "drive_pool_dead_bytes{pool=\"%s\"} %d\n", pid, pr.n("deadBytes"))
			fmt.Fprintf(&b, "drive_pool_transfers_queued{pool=\"%s\"} %d\n", pid, pr.n("pending"))
			fmt.Fprintf(&b, "drive_pool_transfers_failed{pool=\"%s\"} %d\n", pid, pr.n("failed"))
			if pr.s("driver") == "local" && bulk != nil && simple.MatchString(pr.s("id")) {
				if pfs, err := statPoolFS(filepath.Join(bulk.Name(), pr.s("id"))); err == nil {
					fmt.Fprintf(&b, "drive_pool_fs_free_bytes{pool=\"%s\"} %d\n", pid, pfs.free)
				}
			}
		}
	}

	return b.String()
}
