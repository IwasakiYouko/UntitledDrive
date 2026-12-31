// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestPoolMigrationScopeConcurrentOverwrite(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	const src, dst = "overwrite-src", "overwrite-dst"
	const old, latest = "original", "replacement"
	const total = int64(len(old) + len(latest))
	d.addPool(src, src, 64<<20, 1)
	d.addPool(dst, dst, 64<<20, 1)
	admin := seedUserSession(d, "scope-admin", "superadmin", 64<<20)
	worker := connect()
	defer worker.close()
	pid := worker.one("select pg_backend_pid() pid").n("pid")
	step := func() {
		worker.rows("begin")
		worker.rows("select pg_advisory_xact_lock(915277)")
		worker.runJob()
		worker.rows("commit")
	}
	queue := func(owner string) string {
		t.Helper()
		body := M{"selection": M{"targetId": dst, "kind": "user", "value": owner}}
		r := callDrive("POST", "/api/v1/admin/pools/"+src+"/migrate", admin,
			strings.NewReader(jsonStr(body)), map[string]string{"Content-Type": "application/json"})
		j := decodeJSON(t, r)
		if r.Code != 200 || j.n("remaining") != 1 || j.s("id") == "" {
			t.Fatalf("expected one queued object: HTTP %d %s", r.Code, r.Body.String())
		}
		return j.s("id")
	}
	finish := func(job, version string, used int64) {
		t.Helper()
		step()
		j := d.enrichJob(d.one("select * from jobs where id=$1", job))
		if j.s("status") != "done" || j.n("done") != 1 || j.n("trackedObjects") != 1 || j.n("skippedItems") != 0 ||
			d.one(`select from job_objects jo join versions v on v.blob=jo.object join blobs b on b.id=v.blob
				where jo.job=$1 and v.id=$2 and b.pool=$3`, job, version, dst) == nil ||
			d.one(poolSQL+" where id=$1", dst).n("used") != used {
			t.Fatalf("wrong migration receipt or destination usage: %v", j)
		}
	}

	type result struct {
		current, history string
		used, reserved   int64
	}
	run := func(owner string, migrate bool) result {
		t.Helper()
		cookie := seedUserSession(d, owner, "user", 64<<20)
		d.rows("update users set pool=$1 where id=$2", src, owner)
		body, ct := multipartBody(t, "", "note.txt", []byte(old))
		seed := callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
		if seed.Code != 200 {
			t.Fatalf("seed: HTTP %d", seed.Code)
		}
		file := decodeJSON(t, seed)
		id, v1 := file.s("id"), file.s("versionId")
		body, ct = multipartBody(t, "", "note.txt", []byte(latest))
		// Unknown-length multipart takes the streaming path. Its first read
		// holds the request transaction lock; require the worker to contend.
		reader := &syncHookReader{r: body}
		var job string
		var done chan any
		contended := false
		if migrate {
			job = queue(owner)
			reader.onRead = func() {
				done = make(chan any, 1)
				go func() {
					defer func() { done <- recover() }()
					step()
				}()
				ticker := time.NewTicker(5 * time.Millisecond)
				defer ticker.Stop()
				deadline := time.Now().Add(3 * time.Second)
				for time.Now().Before(deadline) {
					if d.one(`select from pg_catalog.pg_locks where pid=$1 and locktype='advisory'
						and classid=0::oid and objid=915277::oid and objsubid=1 and not granted`, pid) != nil {
						contended = true
						break
					}
					<-ticker.C
				}
			}
		}
		r := callDrive("POST", "/api/v1/files?conflict=overwrite", cookie, reader,
			map[string]string{"Content-Type": ct, "If-Match": `"` + v1 + `"`})
		if done != nil {
			if err := <-done; err != nil {
				t.Fatalf("migration worker: %v", err)
			}
		}
		if r.Code != 200 || (migrate && !contended) {
			t.Fatalf("overwrite: HTTP %d, migration lock contention=%t", r.Code, contended)
		}
		node := decodeJSON(t, r)
		v2 := node.s("versionId")
		if node.s("id") != id || node.b("conflictCopy") || v2 == "" || v2 == v1 {
			t.Fatalf("expected in-place overwrite: %v", node)
		}
		if migrate {
			finish(job, v1, int64(len(old)))
		}
		if d.one("select pool from tree where id=$1 and version_id=$2", id, v2).s("pool") != src {
			t.Fatal("new version moved outside the queued manifest")
		}
		read := func() result {
			t.Helper()
			path := "/api/v1/files/" + id
			list := callDrive("GET", path+"/versions", cookie, nil, nil)
			versions, _ := decodeJSON(t, list)["items"].([]any)
			if list.Code != 200 || len(versions) != 2 || M(versions[0].(map[string]any)).s("id") != v2 ||
				M(versions[1].(map[string]any)).s("id") != v1 {
				t.Fatalf("unexpected versions: %v", versions)
			}
			cur := callDrive("GET", path+"/download", cookie, nil, nil)
			prev := callDrive("GET", path+"/download?versionId="+v1, cookie, nil, nil)
			if cur.Code != 200 || prev.Code != 200 {
				t.Fatalf("download: current=%d historical=%d", cur.Code, prev.Code)
			}
			return result{cur.Body.String(), prev.Body.String(), d.user(owner).n("used"), d.reservedQuota(owner)}
		}
		got := read()
		if migrate {
			next := queue(owner)
			step()
			finish(next, v2, total)
			if next == job || read() != got {
				t.Fatal("subsequent migration changed the overwrite result")
			}
		}
		return got
	}
	control := run("control", false)
	if got := run("moving", true); got != control || control != (result{latest, old, total, 0}) {
		t.Fatalf("with migration=%+v without migration=%+v", got, control)
	}
}
