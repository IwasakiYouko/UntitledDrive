// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
)

// serveHealthEndpoint implements OBS-05 (/healthz liveness and /readyz readiness)
// for Compose and reverse-proxy health checks. Strictly read-only, never leaks host
// paths, secrets, pool addresses, or user data.
func serveHealthEndpoint(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		if r.Method != "HEAD" {
			_ = json.NewEncoder(w).Encode(M{"code": "method_not_allowed", "message": "请求方法不受支持"})
		}
		return
	}
	if r.URL.Path == "/healthz" {
		w.WriteHeader(http.StatusOK)
		if r.Method != "HEAD" {
			_ = json.NewEncoder(w).Encode(M{"status": "ok"})
		}
		return
	}
	code, payload := evaluateReadiness()
	w.WriteHeader(code)
	if r.Method != "HEAD" {
		_ = json.NewEncoder(w).Encode(payload)
	}
}

func evaluateReadiness() (int, M) {
	checks := M{
		"database":    "fail",
		"migrations":  "unknown",
		"masterKey":   "ok",
		"defaultPool": "unknown",
	}
	masterKeyOK := box != nil
	if !masterKeyOK {
		checks["masterKey"] = "fail"
	}
	if bulk == nil {
		checks["defaultPool"] = "fail"
	}

	dbOK := false
	migOK := false
	defaultPoolOK := false
	defaultReadOnly := false
	degradedPools := []M{}

	func() {
		defer func() {
			_ = recover()
		}()
		d := connect()
		defer d.close()
		d.rows("BEGIN READ ONLY")
		defer func() {
			defer func() { _ = recover() }()
			d.rows("ROLLBACK")
		}()
		d.rows("SET LOCAL statement_timeout = '3000ms'")

		if ping := d.one("select 1 ok"); ping != nil && ping.n("ok") == 1 {
			dbOK = true
			checks["database"] = "ok"
		} else {
			return
		}

		schemaRow := d.one("select count(*) n, coalesce(min(v),0) min_v, coalesce(max(v),0) max_v from schema_version")
		storRow := d.one("select count(*) n, coalesce(min(v),0) min_v, coalesce(max(v),0) max_v from storage_revision")
		if schemaLedgerComplete(schemaRow, expectedSchemaVersion()) && schemaLedgerComplete(storRow, expectedStorageRevision()) {
			migOK = true
			checks["migrations"] = "ok"
		} else {
			checks["migrations"] = "fail"
		}

		if bulk == nil {
			checks["defaultPool"] = "fail"
			return
		}

		rows := d.rows(`select p.id,p.status,p.driver,p.marker,
			coalesce((select reason from remote_health h where h.endpoint=p.endpoint_id and halted),
				case when p.driver='node' and not exists(select 1 from node_enrollments ne where ne.profile=p.profile and ne.status='approved' and encode(sha256(convert_to(ne.endpoint,'UTF8')),'hex')=p.endpoint_id) then 'revoked' end) "suspendedReason"
			from pools p order by (p.id<>'default'),p.id`)

		bulkRootFS, bulkRootErr := statPoolFS(bulk.Name())
		bulkRootOK := bulkRootErr == nil
		seenDefault := false

		for _, r := range rows {
			pid := r.s("id")
			status := r.s("status")
			driver := r.s("driver")
			marker := r.s("marker")
			susp := r.s("suspendedReason")
			markerOK := poolSentinelMatches(pid, marker)

			if pid == "default" {
				seenDefault = true
				pfs, perr := statPoolFS(filepath.Join(bulk.Name(), "default"))
				mountStatus := evaluateLocalMount("default", markerOK, bulkRootOK, bulkRootFS.dev, perr == nil, pfs.dev)
				switch {
				case !markerOK || perr != nil:
					checks["defaultPool"] = "fail"
				case mountStatus == "mount_lost":
					checks["defaultPool"] = "fail"
				case status == "active":
					defaultPoolOK = true
					checks["defaultPool"] = "ok"
				case status == "readonly":
					defaultPoolOK = true
					defaultReadOnly = true
					checks["defaultPool"] = "readonly"
				default:
					checks["defaultPool"] = "fail"
				}
				continue
			}

			reason := ""
			switch {
			case susp != "":
				reason = susp
			case driver == "local":
				pfs, perr := statPoolFS(filepath.Join(bulk.Name(), pid))
				mountStatus := evaluateLocalMount(pid, markerOK, bulkRootOK, bulkRootFS.dev, perr == nil, pfs.dev)
				switch {
				case !markerOK:
					reason = "sentinel"
				case mountStatus == "mount_lost":
					reason = "mount_lost"
				case status != "active":
					reason = fallback(status, "unavailable")
				}
			default:
				prof, ok := d.tryRemote(pid)
				switch {
				case !ok:
					reason = "profile"
				case !markerOK:
					reason = "sentinel"
				case prof.Driver == "smb" || prof.Driver == "nfs":
					mfs, err := statPoolFS(prof.Mount)
					if err != nil || !mountMagicOK(prof.Driver, mfs.fsType) {
						reason = "mount_invalid"
					} else if status != "active" {
						reason = fallback(status, "unavailable")
					}
				case status != "active":
					reason = fallback(status, "unavailable")
				}
			}
			if reason != "" {
				degradedPools = append(degradedPools, M{"id": pid, "reason": reason})
			}
		}

		if !seenDefault {
			checks["defaultPool"] = "fail"
		}
	}()

	ready := dbOK && migOK && masterKeyOK && defaultPoolOK
	degraded := defaultReadOnly || len(degradedPools) > 0
	payload := M{
		"status":   "ok",
		"checks":   checks,
		"degraded": degraded,
	}
	if len(degradedPools) > 0 {
		payload["degradedPools"] = degradedPools
	}
	if !ready {
		payload["status"] = "not_ready"
		return http.StatusServiceUnavailable, payload
	}
	if degraded {
		payload["status"] = "degraded"
	}
	return http.StatusOK, payload
}
