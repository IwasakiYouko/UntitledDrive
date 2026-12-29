// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHealthzAndReadyzEndpoints(t *testing.T) {
	dir, d := setupSharedDriveFixture(t)

	// 1. GET & HEAD /healthz -> 200 ok; POST -> 405
	hz := callDrive("GET", "/healthz", "", nil, nil)
	if hz.Code != 200 || decodeJSON(t, hz).s("status") != "ok" {
		t.Fatalf("GET /healthz expected 200 ok, got %d %s", hz.Code, hz.Body.String())
	}
	hzHead := callDrive("HEAD", "/healthz", "", nil, nil)
	if hzHead.Code != 200 || hzHead.Body.Len() != 0 {
		t.Fatalf("HEAD /healthz expected 200 empty body, got %d len=%d", hzHead.Code, hzHead.Body.Len())
	}
	if hzPost := callDrive("POST", "/healthz", "", nil, nil); hzPost.Code != 405 {
		t.Fatalf("POST /healthz expected 405, got %d %s", hzPost.Code, hzPost.Body.String())
	}

	// 2. Healthy instance: GET /readyz -> 200 ok, degraded=false
	rz := callDrive("GET", "/readyz", "", nil, nil)
	if rz.Code != 200 {
		t.Fatalf("GET /readyz healthy expected 200, got %d %s", rz.Code, rz.Body.String())
	}
	rzBody := decodeJSON(t, rz)
	if rzBody.s("status") != "ok" || rzBody.b("degraded") {
		t.Fatalf("GET /readyz healthy unexpected payload: %v", rzBody)
	}
	checks, _ := rzBody["checks"].(map[string]any)
	if M(checks).s("database") != "ok" || M(checks).s("migrations") != "ok" || M(checks).s("masterKey") != "ok" || M(checks).s("defaultPool") != "ok" {
		t.Fatalf("GET /readyz healthy checks mismatch: %v", checks)
	}
	if strings.Contains(rz.Body.String(), dir) {
		t.Fatalf("/readyz must not leak host directory paths: %s", rz.Body.String())
	}

	// 3. Non-default pool sentinel failure: OBS-05 requires /readyz STILL returns 200 with degraded note.
	d.addPool("pool-sec", "二号盘", 0, 1)
	secSentinel := filepath.Join(bulk.Name(), "pool-sec", ".drive")
	if err := os.Remove(secSentinel); err != nil {
		t.Fatalf("remove secondary sentinel: %v", err)
	}
	rzDeg := callDrive("GET", "/readyz", "", nil, nil)
	if rzDeg.Code != 200 {
		t.Fatalf("GET /readyz with secondary pool fault expected 200 degraded, got %d %s", rzDeg.Code, rzDeg.Body.String())
	}
	degBody := decodeJSON(t, rzDeg)
	if degBody.s("status") != "degraded" || !degBody.b("degraded") {
		t.Fatalf("GET /readyz secondary pool fault expected degraded=true, got %v", degBody)
	}
	rawDeg, _ := degBody["degradedPools"].([]any)
	if len(rawDeg) != 1 {
		t.Fatalf("expected 1 degraded pool, got %v", degBody["degradedPools"])
	}
	dp0, _ := rawDeg[0].(map[string]any)
	if M(dp0).s("id") != "pool-sec" || M(dp0).s("reason") != "sentinel" {
		t.Fatalf("unexpected degraded pool entry: %v", dp0)
	}
	if strings.Contains(rzDeg.Body.String(), dir) || strings.Contains(rzDeg.Body.String(), "二号盘") {
		t.Fatalf("/readyz degraded response must not leak host paths or display labels: %s", rzDeg.Body.String())
	}

	// 4. Default pool sentinel failure: OBS-05 requires /readyz returns 503 not_ready while /healthz stays 200.
	defSentinel := filepath.Join(bulk.Name(), "default", ".drive")
	origSentinel, err := os.ReadFile(defSentinel)
	if err != nil {
		t.Fatalf("read default sentinel: %v", err)
	}
	t.Cleanup(func() {
		_ = os.WriteFile(defSentinel, origSentinel, 0600)
	})
	if err := os.Remove(defSentinel); err != nil {
		t.Fatalf("remove default sentinel: %v", err)
	}
	rzFail := callDrive("GET", "/readyz", "", nil, nil)
	if rzFail.Code != 503 {
		t.Fatalf("GET /readyz with missing default sentinel expected 503, got %d %s", rzFail.Code, rzFail.Body.String())
	}
	failBody := decodeJSON(t, rzFail)
	failChecks, _ := failBody["checks"].(map[string]any)
	if failBody.s("status") != "not_ready" || M(failChecks).s("defaultPool") != "fail" {
		t.Fatalf("GET /readyz default sentinel failure mismatch: %v", failBody)
	}
	if rzFailHead := callDrive("HEAD", "/readyz", "", nil, nil); rzFailHead.Code != 503 || rzFailHead.Body.Len() != 0 {
		t.Fatalf("HEAD /readyz failure expected 503 empty body, got %d len=%d", rzFailHead.Code, rzFailHead.Body.Len())
	}
	if hzStill := callDrive("GET", "/healthz", "", nil, nil); hzStill.Code != 200 {
		t.Fatalf("/healthz liveness must remain 200 when default pool fails, got %d", hzStill.Code)
	}
	if err := os.WriteFile(defSentinel, origSentinel, 0600); err != nil {
		t.Fatalf("restore default sentinel: %v", err)
	}

	// 5. Disallowed method on /readyz -> 405
	if rzPost := callDrive("POST", "/readyz", "", nil, nil); rzPost.Code != 405 {
		t.Fatalf("POST /readyz expected 405, got %d %s", rzPost.Code, rzPost.Body.String())
	}
}
