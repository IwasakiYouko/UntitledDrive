// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func jsonInt64(t *testing.T, m M, key string) int64 {
	t.Helper()
	v, ok := m[key].(float64)
	if !ok {
		t.Fatalf("expected numeric %q in %v, got %T (%#v)", key, m, m[key], m[key])
	}
	return int64(v)
}

func findPoolItem(t *testing.T, resp M, pid string) M {
	t.Helper()
	items, ok := resp["items"].([]any)
	if !ok {
		t.Fatalf("expected items array in %v", resp)
	}
	for _, raw := range items {
		m := M(raw.(map[string]any))
		if m.s("id") == pid {
			return m
		}
	}
	t.Fatalf("pool %q not found in response", pid)
	return nil
}

func TestPoolCapacityGroupsAndUnknownVsZero(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "cap-sup", "superadmin", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	prevStat := statPoolFS
	prevProfiles := profiles
	t.Cleanup(func() {
		statPoolFS = prevStat
		profiles = prevProfiles
	})

	profiles = map[string]profile{
		"wd-a": {Driver: "webdav", URL: "https://127.0.0.1:8443/wda", User: "u", Secret: "s", Approved: true},
		"wd-b": {Driver: "webdav", URL: "https://127.0.0.1:8443/wdb", User: "u", Secret: "s", Approved: true},
	}

	const (
		localSame  = "local-same"
		localOther = "local-other"
		localOff   = "local-off"
		wdA        = "wd-pool-a"
		wdB        = "wd-pool-b"
	)
	d.addPool(localSame, "Local Same Disk", 400<<20, 1)
	d.addPool(localOther, "Local Second Disk", 0, 1)
	d.addPool(localOff, "Local Offline", 0, 1)
	if err := os.Remove(filepath.Join(bulkRoot, localOff, ".drive")); err != nil {
		t.Fatal(err)
	}

	d.addPool(wdA, "WebDAV A", 1<<30, 1)
	d.rows("update pools set driver='webdav',profile='wd-a',endpoint_id=$1 where id=$2", profiles["wd-a"].identity(), wdA)
	d.addPool(wdB, "WebDAV B", 1<<30, 1)
	d.rows("update pools set driver='webdav',profile='wd-b',endpoint_id=$1 where id=$2", profiles["wd-b"].identity(), wdB)

	defaultWritable := int64(500 << 20)
	statPoolFS = func(path string) (fsStats, error) {
		switch filepath.Base(path) {
		case localOther:
			return fsStats{dev: 202, free: 300 << 20, rawWritable: 200 << 20}, nil
		default:
			return fsStats{dev: 101, free: 600 << 20, rawWritable: defaultWritable}, nil
		}
	}

	rec := callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
	if rec.Code != 200 {
		t.Fatalf("GET /admin/pools: %d %s", rec.Code, rec.Body.String())
	}
	resp := decodeJSON(t, rec)
	summary := M(resp["summary"].(map[string]any))

	// Same-device pools (default + local-same) must NOT double-count free space:
	// fs:101 (500 MiB) + fs:202 (200 MiB) = 700 MiB, never 500 + 400 + 200 = 1100 MiB.
	if got := jsonInt64(t, summary, "knownWritable"); got != 700<<20 {
		t.Fatalf("expected deduplicated knownWritable=%d, got %d (summary=%v)", int64(700<<20), got, summary)
	}
	if !summary.b("hasUnknownCapacity") || jsonInt64(t, summary, "unknownCapacityPools") != 3 {
		t.Fatalf("expected 3 unknown-capacity pools (wd-a, wd-b, local-off), got %v", summary)
	}
	groups := summary["capacityGroups"].([]any)
	if len(groups) != 2 {
		t.Fatalf("expected 2 verified filesystem capacity groups, got %d (%v)", len(groups), groups)
	}
	g0 := M(groups[0].(map[string]any))
	if g0.s("id") != "fs:101" || len(g0["poolIds"].([]any)) != 2 || jsonInt64(t, g0, "writable") != 500<<20 {
		t.Fatalf("unexpected shared group fs:101: %v", g0)
	}

	// Offline pool reports unknown (nil), NOT zero (0).
	offItem := findPoolItem(t, resp, localOff)
	if offItem.s("effectiveStatus") != "unavailable" || offItem.s("unavailableReason") != "offline" || offItem["writable"] != nil || offItem["physicalFree"] != nil || offItem["capacityGroup"] != nil {
		t.Fatalf("offline pool must report unavailable/offline with nil capacity: %v", offItem)
	}

	// Two WebDAV pools with identical budgets must NOT be guessed into a shared capacity group,
	// and must distinguish unknown physicalFree (nil) from 0.
	wdAItem := findPoolItem(t, resp, wdA)
	wdBItem := findPoolItem(t, resp, wdB)
	for _, it := range []M{wdAItem, wdBItem} {
		if it.s("effectiveStatus") != "active" || it.s("capacitySource") != "budget" || it["capacityGroup"] != nil || it["physicalFree"] != nil || it["writable"] != nil || jsonInt64(t, it, "budgetRemaining") != 1<<30 {
			t.Fatalf("remote pool must not guess capacityGroup or fabricate physicalFree: %v", it)
		}
	}

	// Dashboard exposes the same deduplicated poolSummary.
	dash := callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil)
	if dash.Code != 200 {
		t.Fatalf("GET /admin/dashboard: %d %s", dash.Code, dash.Body.String())
	}
	dashSummary := M(decodeJSON(t, dash)["poolSummary"].(map[string]any))
	if jsonInt64(t, dashSummary, "knownWritable") != 700<<20 {
		t.Fatalf("dashboard knownWritable mismatch: %v", dashSummary)
	}

	// Disk full (writable == 0) and budget exhausted (over_budget -> writable == 0) must report explicit 0, distinct from nil/unknown.
	defaultWritable = 0
	d.rows("insert into blobs(id,pool,size,hash) values('wd-fill',$1,$2,'00')", wdA, int64(1<<30))
	rec2 := callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
	if rec2.Code != 200 {
		t.Fatalf("GET /admin/pools full state: %d", rec2.Code)
	}
	resp2 := decodeJSON(t, rec2)
	defItem := findPoolItem(t, resp2, "default")
	if defItem.s("effectiveStatus") != "full" || defItem.s("unavailableReason") != "disk_full" || jsonInt64(t, defItem, "writable") != 0 || jsonInt64(t, defItem, "physicalFree") != 600<<20 {
		t.Fatalf("full local pool must report explicit 0 writable and disk_full: %v", defItem)
	}
	wdAFull := findPoolItem(t, resp2, wdA)
	if wdAFull.s("effectiveStatus") != "full" || wdAFull.s("unavailableReason") != "over_budget" || jsonInt64(t, wdAFull, "writable") != 0 || jsonInt64(t, wdAFull, "budgetRemaining") != 0 || wdAFull["physicalFree"] != nil {
		t.Fatalf("exhausted remote pool must report over_budget with writable=0 and physicalFree=nil: %v", wdAFull)
	}
}

func TestDashboardDefaultPoolAllocatable(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookie := seedUserSession(d, "capacity-admin", "admin", 64<<20)
	d.addPool("sibling", "Same filesystem", 0, 1)
	const gb int64 = 1_000_000_000
	fs := fsStats{dev: 202, total: 5000 * gb, reserve: 500 * gb, free: 3200 * gb, rawWritable: 2700 * gb}
	prev := statPoolFS
	t.Cleanup(func() {
		statPoolFS = prev
		clearObservedSeparateMount("sibling")
	})
	statPoolFS = func(path string) (fsStats, error) {
		if path == bulk.Name() {
			return fsStats{dev: 101, total: 100 * gb, reserve: 10 * gb}, nil
		}
		return fs, nil
	}
	summary := func() M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/admin/dashboard", cookie, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("dashboard: %d %s", rec.Code, rec.Body.String())
		}
		return M(decodeJSON(t, rec)["poolSummary"].(map[string]any))
	}
	s := summary()
	if jsonInt64(t, s, "defaultPoolAllocatable") != 4290*gb || jsonInt64(t, s, "knownPhysicalFree") != 3200*gb || jsonInt64(t, s, "knownWritable") != 2700*gb {
		t.Fatalf("default capacity and shared filesystem totals: %v", s)
	}
	if defaultPoolAllocatable(fs, 0, true, false) != 4090*gb || defaultPoolAllocatable(fs, 0, true, true) != 4090*gb-remoteStagingBudget {
		t.Fatal("backup and remote staging must each reduce default capacity once")
	}
	d.rows("update pools set budget=$1 where id='default'", 1000*gb)
	if got := jsonInt64(t, summary(), "defaultPoolAllocatable"); got != 690*gb {
		t.Fatalf("expected one reserve on the lower budget, got %d", got)
	}
	d.rows("update pools set budget=$1 where id='default'", 200*gb)
	if got := jsonInt64(t, summary(), "defaultPoolAllocatable"); got != 0 {
		t.Fatalf("expected explicit zero, got %d", got)
	}
	fs.total = 0
	if summary().has("defaultPoolAllocatable") {
		t.Fatal("unknown filesystem total must not be reported as zero")
	}
}

func TestPoolSelectionBoundaryAndWriteProtection(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "sel-sup", "superadmin", 64<<20)
	autoCookie := seedUserSession(d, "sel-auto", "user", 64<<20)
	pinCookie := seedUserSession(d, "sel-pin", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	prevStat := statPoolFS
	prevProfiles := profiles
	t.Cleanup(func() {
		statPoolFS = prevStat
		profiles = prevProfiles
	})
	profiles = map[string]profile{
		"nd-unapproved": {Driver: "node", URL: "https://127.0.0.1:9446/store", CA: "/ca.pem", Cert: "/c.pem", Key: "/k.pem", Approved: true},
	}

	const (
		hddB     = "hdd-b"
		poolRO   = "pool-ro"
		poolOff  = "pool-off"
		poolNode = "pool-node"
	)
	d.addPool(hddB, "HDD B", 0, 1)
	d.addPool(poolRO, "Pool Readonly", 0, 100)
	d.rows("update pools set status='readonly' where id=$1", poolRO)
	d.addPool(poolOff, "Pool Offline", 0, 100)
	if err := os.Remove(filepath.Join(bulkRoot, poolOff, ".drive")); err != nil {
		t.Fatal(err)
	}
	d.addPool(poolNode, "Unapproved Node", 1<<20, 100)
	d.rows("update pools set driver='node',profile='nd-unapproved',endpoint_id=$1 where id=$2", profiles["nd-unapproved"].identity(), poolNode)

	defaultWritable := int64(0)
	hddBWritable := int64(50 << 20)
	statPoolFS = func(path string) (fsStats, error) {
		if filepath.Base(path) == hddB {
			return fsStats{dev: 202, free: hddBWritable + (10 << 20), rawWritable: hddBWritable}, nil
		}
		return fsStats{dev: 101, free: defaultWritable + (10 << 20), rawWritable: defaultWritable}, nil
	}

	// 1. Default auto-allocation skips full default, readonly, offline, and unapproved node -> lands on hdd-b.
	body, ct := multipartBody(t, "", "auto.bin", bytes.Repeat([]byte("A"), 2048))
	up := callDrive("POST", "/api/v1/files", autoCookie, body, map[string]string{"Content-Type": ct})
	if up.Code != 200 {
		t.Fatalf("auto upload expected 200 on hdd-b, got %d %s", up.Code, up.Body.String())
	}
	autoFile := decodeJSON(t, up).s("id")
	if got := d.one("select pool from tree where id=$1", autoFile).s("pool"); got != hddB {
		t.Fatalf("expected auto upload routed to %s, got %q", hddB, got)
	}

	// 2. Single file cannot be split across pools: default=4096, hdd-b=4096 -> 6000-byte upload returns 507.
	defaultWritable = 4096
	hddBWritable = 4096
	split := callDrive("POST", "/api/upload/tus", autoCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "6000",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "nosplit.bin"}),
	})
	if split.Code != 507 {
		t.Fatalf("expected 507 when no single pool can fit file, got %d %s", split.Code, split.Body.String())
	}

	// 3. Pinned user NEVER overflows to healthy hdd-b when pinned pool lacks capacity (507) or is readonly/offline/revoked (503).
	defaultWritable = 1024
	hddBWritable = 50 << 20
	pinTo := func(pid string) {
		t.Helper()
		r := callDrive("PATCH", "/api/v1/admin/users/sel-pin", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, pid)), map[string]string{"Content-Type": "application/json"})
		if r.Code != 200 {
			t.Fatalf("pin to %s: %d %s", pid, r.Code, r.Body.String())
		}
	}

	pinTo("default")
	overPin := callDrive("POST", "/api/upload/tus", pinCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "2048",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "pin-over.bin"}),
	})
	if overPin.Code != 507 {
		t.Fatalf("pinned full pool must return 507 without overflow, got %d %s", overPin.Code, overPin.Body.String())
	}

	for _, tc := range []struct {
		name string
		pid  string
	}{
		{"readonly", poolRO},
		{"offline", poolOff},
		{"unapproved node", poolNode},
	} {
		pinTo(tc.pid)
		rec := callDrive("POST", "/api/upload/tus", pinCookie, nil, map[string]string{
			"Tus-Resumable":   "1.0.0",
			"Upload-Length":   "512",
			"Upload-Metadata": tusMeta(map[string]string{"filename": tc.name + ".bin"}),
		})
		if rec.Code != 503 || !strings.Contains(rec.Body.String(), `"pool_unavailable"`) {
			t.Fatalf("pinned %s pool must return 503 pool_unavailable without overflow, got %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// 4. Default pool offline enforces site-wide 503 offline even if hdd-b is healthy (POOL-08).
	defSentinel := filepath.Join(bulkRoot, "default", ".drive")
	origMarker, err := os.ReadFile(defSentinel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(defSentinel); err != nil {
		t.Fatal(err)
	}
	siteDown := callDrive("POST", "/api/upload/tus", autoCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "256",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "down.bin"}),
	})
	if err := os.WriteFile(defSentinel, origMarker, 0600); err != nil {
		t.Fatal(err)
	}
	if siteDown.Code != 503 || !strings.Contains(siteDown.Body.String(), `"offline"`) {
		t.Fatalf("default pool offline must fail 503 offline, got %d %s", siteDown.Code, siteDown.Body.String())
	}
}

func TestInFlightUploadPoolBindingAndOutageRecovery(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "flt-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "flt-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	const (
		poolA = "bind-a"
		poolB = "bind-b"
	)
	d.addPool(poolA, "Bind Pool A", 1<<20, 1)
	d.addPool(poolB, "Bind Pool B", 1<<20, 1)

	if r := callDrive("PATCH", "/api/v1/admin/users/flt-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, poolA)), map[string]string{"Content-Type": "application/json"}); r.Code != 200 {
		t.Fatalf("pin to poolA: %d %s", r.Code, r.Body.String())
	}

	payload := bytes.Repeat([]byte("BIND-KEEP-POOL-0123456789abcdef!"), 256) // 8192 bytes
	create := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   strconv.Itoa(len(payload)),
		"Upload-Metadata": tusMeta(map[string]string{"filename": "bound.bin"}),
	})
	if create.Code != 201 {
		t.Fatalf("tus create: %d %s", create.Code, create.Body.String())
	}
	loc := create.Header().Get("Location")
	uploadID := loc[strings.LastIndex(loc, "/")+1:]

	// First chunk lands on poolA.
	p1 := callDrive("PATCH", loc, userCookie, bytes.NewReader(payload[:4096]), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	if p1.Code != 204 || p1.Header().Get("Upload-Offset") != "4096" {
		t.Fatalf("chunk 1: %d %v %s", p1.Code, p1.Header(), p1.Body.String())
	}

	// Re-pin user to poolB, boost poolB weight, and mark poolA readonly.
	if r := callDrive("PATCH", "/api/v1/admin/users/flt-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, poolB)), map[string]string{"Content-Type": "application/json"}); r.Code != 200 {
		t.Fatalf("re-pin user: %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+poolB, superCookie, strings.NewReader(`{"weight":500}`), map[string]string{"Content-Type": "application/json"}); r.Code != 200 {
		t.Fatalf("update poolB weight: %d", r.Code)
	}
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+poolA, superCookie, strings.NewReader(`{"status":"readonly"}`), map[string]string{"Content-Type": "application/json"}); r.Code != 200 {
		t.Fatalf("set poolA readonly: %d", r.Code)
	}

	// In-flight upload must stay bound to poolA with intact reservation accounting.
	uRow := d.one("select pool,size,pos from uploads where id=$1", uploadID)
	if uRow == nil || uRow.s("pool") != poolA || uRow.n("pos") != 4096 || uRow.n("size") != int64(len(payload)) {
		t.Fatalf("upload binding mutated: %v", uRow)
	}
	if got := d.one(poolSQL+" where id=$1", poolA).n("reserved"); got != int64(len(payload)) {
		t.Fatalf("expected poolA reserved=%d, got %d", len(payload), got)
	}
	if got := d.one(poolSQL+" where id=$1", poolB).n("reserved"); got != 0 {
		t.Fatalf("poolB must have 0 reserved, got %d", got)
	}

	// Simulate poolA outage mid-upload -> PATCH returns 503, preserves offset/chunks, never re-routes to poolB.
	sentinelA := filepath.Join(bulkRoot, poolA, ".drive")
	origA, err := os.ReadFile(sentinelA)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(sentinelA); err != nil {
		t.Fatal(err)
	}
	outage := callDrive("PATCH", loc, userCookie, bytes.NewReader(payload[4096:]), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "4096",
		"Content-Type":  "application/offset+octet-stream",
	})
	if outage.Code != 503 {
		t.Fatalf("expected 503 during bound pool outage, got %d %s", outage.Code, outage.Body.String())
	}
	uAfter := d.one("select pool,pos from uploads where id=$1", uploadID)
	if uAfter == nil || uAfter.s("pool") != poolA || uAfter.n("pos") != 4096 {
		t.Fatalf("upload state lost or rerouted during outage: %v", uAfter)
	}

	// Restore poolA (still readonly per POOL-06) -> pre-reserved upload resumes and completes cleanly on poolA.
	if err := os.WriteFile(sentinelA, origA, 0600); err != nil {
		t.Fatal(err)
	}
	head := callDrive("HEAD", loc, userCookie, nil, map[string]string{"Tus-Resumable": "1.0.0"})
	if head.Code != 200 || head.Header().Get("Upload-Offset") != "4096" {
		t.Fatalf("HEAD after recovery: %d %v", head.Code, head.Header())
	}
	p2 := callDrive("PATCH", loc, userCookie, bytes.NewReader(payload[4096:]), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "4096",
		"Content-Type":  "application/offset+octet-stream",
	})
	fileID := p2.Header().Get("Upload-File-Id")
	if p2.Code != 204 || fileID == "" {
		t.Fatalf("final patch on recovered readonly poolA failed: %d %v %s", p2.Code, p2.Header(), p2.Body.String())
	}
	if got := d.one("select pool from tree where id=$1", fileID).s("pool"); got != poolA {
		t.Fatalf("completed upload must remain on bound poolA, got %q", got)
	}
	dl := callDrive("GET", "/api/v1/files/"+fileID+"/download", userCookie, nil, nil)
	if dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), payload) {
		t.Fatalf("download completed upload failed: %d len=%d", dl.Code, dl.Body.Len())
	}

	// Readonly completion exception must NEVER allow new uploads or bypass expiry, revocation, halt, or pool identity checks.
	if r := callDrive("PATCH", "/api/v1/admin/users/flt-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, poolA)), map[string]string{"Content-Type": "application/json"}); r.Code != 200 {
		t.Fatalf("re-pin to readonly poolA: %d", r.Code)
	}
	newOnRO := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "64",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "new-ro.bin"}),
	})
	if newOnRO.Code != 503 || !strings.Contains(newOnRO.Body.String(), `"pool_unavailable"`) {
		t.Fatalf("new upload on readonly poolA must fail 503 pool_unavailable, got %d %s", newOnRO.Code, newOnRO.Body.String())
	}

	prevProfiles := profiles
	t.Cleanup(func() { profiles = prevProfiles })
	profiles = map[string]profile{
		"nd-flt": {Driver: "node", URL: "https://127.0.0.1:9448/store", CA: "/ca.pem", Cert: "/c.pem", Key: "/k.pem", Approved: true},
		"wd-flt": {Driver: "webdav", URL: "https://127.0.0.1:8448/store", User: "u", Secret: "s", Approved: true},
	}
	const (
		ndPool = "flt-node"
		wdPool = "flt-wd"
	)
	d.addPool(ndPool, "InFlight Node", 1<<20, 1)
	d.rows("insert into node_enrollments(id,profile,endpoint,expires,node_id,fingerprint,status) values('enr-flt','nd-flt',$1,now()+interval '1 hour','node-flt',$2,'approved')", profiles["nd-flt"].URL, strings.Repeat("bb", 32))
	d.rows("update pools set driver='node',profile='nd-flt',endpoint_id=$1 where id=$2", profiles["nd-flt"].identity(), ndPool)

	d.addPool(wdPool, "InFlight WebDAV", 1<<20, 1)
	d.rows("update pools set driver='webdav',profile='wd-flt',endpoint_id=$1 where id=$2", profiles["wd-flt"].identity(), wdPool)

	// Start in-flight upload on approved node pool, then revoke node -> PATCH must fail 503 profile while DELETE still cancels.
	if r := callDrive("PATCH", "/api/v1/admin/users/flt-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, ndPool)), map[string]string{"Content-Type": "application/json"}); r.Code != 200 {
		t.Fatalf("pin to ndPool: %d", r.Code)
	}
	ndCreate := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "128",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "nd-flt.bin"}),
	})
	if ndCreate.Code != 201 {
		t.Fatalf("create upload on ndPool: %d %s", ndCreate.Code, ndCreate.Body.String())
	}
	ndLoc := ndCreate.Header().Get("Location")
	ndID := ndLoc[strings.LastIndex(ndLoc, "/")+1:]
	if p := callDrive("PATCH", ndLoc, userCookie, bytes.NewReader(make([]byte, 64)), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	}); p.Code != 204 {
		t.Fatalf("first patch on ndPool: %d %s", p.Code, p.Body.String())
	}
	d.rows("update node_enrollments set status='revoked' where id='enr-flt'")
	if revPatch := callDrive("PATCH", ndLoc, userCookie, bytes.NewReader(make([]byte, 64)), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "64",
		"Content-Type":  "application/offset+octet-stream",
	}); revPatch.Code != 503 || !strings.Contains(revPatch.Body.String(), `"profile"`) {
		t.Fatalf("revoked node must block in-flight PATCH with 503 profile, got %d %s", revPatch.Code, revPatch.Body.String())
	}
	if d.one("select id from uploads where id=$1 and pos=64", ndID) == nil {
		t.Fatal("revoked-node rejection must preserve in-flight upload record")
	}
	if del := callDrive("DELETE", ndLoc, userCookie, nil, map[string]string{"Tus-Resumable": "1.0.0"}); del.Code != 204 {
		t.Fatalf("user must still be able to cancel upload on revoked pool: %d", del.Code)
	}

	// Start in-flight upload on WebDAV pool -> halted remote, endpoint identity mismatch, and expiry must all block continuation.
	if r := callDrive("PATCH", "/api/v1/admin/users/flt-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, wdPool)), map[string]string{"Content-Type": "application/json"}); r.Code != 200 {
		t.Fatalf("pin to wdPool: %d", r.Code)
	}
	wdCreate := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "128",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "wd-flt.bin"}),
	})
	if wdCreate.Code != 201 {
		t.Fatalf("create upload on wdPool: %d %s", wdCreate.Code, wdCreate.Body.String())
	}
	wdLoc := wdCreate.Header().Get("Location")
	wdID := wdLoc[strings.LastIndex(wdLoc, "/")+1:]
	if p := callDrive("PATCH", wdLoc, userCookie, bytes.NewReader(make([]byte, 64)), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	}); p.Code != 204 {
		t.Fatalf("first patch on wdPool: %d %s", p.Code, p.Body.String())
	}
	d.rows("insert into remote_health(endpoint,halted,reason) values($1,true,'authorization')", profiles["wd-flt"].identity())
	if haltPatch := callDrive("PATCH", wdLoc, userCookie, bytes.NewReader(make([]byte, 64)), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "64",
		"Content-Type":  "application/offset+octet-stream",
	}); haltPatch.Code != 503 || !strings.Contains(haltPatch.Body.String(), `"authorization_required"`) {
		t.Fatalf("halted remote must block in-flight PATCH with 503 authorization_required, got %d %s", haltPatch.Code, haltPatch.Body.String())
	}
	d.rows("delete from remote_health where endpoint=$1", profiles["wd-flt"].identity())
	d.rows("update pools set endpoint_id='mismatched-endpoint' where id=$1", wdPool)
	if idPatch := callDrive("PATCH", wdLoc, userCookie, bytes.NewReader(make([]byte, 64)), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "64",
		"Content-Type":  "application/offset+octet-stream",
	}); idPatch.Code != 503 || !strings.Contains(idPatch.Body.String(), `"profile"`) {
		t.Fatalf("endpoint identity mismatch must block in-flight PATCH with 503 profile, got %d %s", idPatch.Code, idPatch.Body.String())
	}
	d.rows("update pools set endpoint_id=$1,status='readonly' where id=$2", profiles["wd-flt"].identity(), wdPool)
	d.rows("update uploads set expires=now()-interval '1 second' where id=$1", wdID)
	if expPatch := callDrive("PATCH", wdLoc, userCookie, bytes.NewReader(make([]byte, 64)), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "64",
		"Content-Type":  "application/offset+octet-stream",
	}); expPatch.Code != 410 {
		t.Fatalf("expired upload on readonly pool must fail 410, got %d %s", expPatch.Code, expPatch.Body.String())
	}
}

func TestCrossPoolDownloadFailoverIntegrityAndRange(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "fo-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "fo-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	prevProfiles := profiles
	t.Cleanup(func() { profiles = prevProfiles })
	profiles = map[string]profile{
		"fo-node": {Driver: "node", URL: "https://127.0.0.1:9447/store", CA: "/ca.pem", Cert: "/c.pem", Key: "/k.pem", Approved: true},
	}

	const (
		primaryPool = "fo-primary"
		badRepPool  = "00-bad-rep"
		goodRepPool = "zz-good-rep"
		nodeRepPool = "01-node-rep"
	)
	d.addPool(primaryPool, "Primary Local", 1<<20, 1)
	d.addPool(badRepPool, "Corrupt Replica", 1<<20, 1)
	d.addPool(goodRepPool, "Healthy Replica", 1<<20, 1)
	d.addPool(nodeRepPool, "Revoked Node Replica", 1<<20, 1)
	d.rows("insert into node_enrollments(id,profile,endpoint,expires,node_id,fingerprint,status) values('enr-fo','fo-node',$1,now()+interval '1 hour','node-fo',$2,'approved')", profiles["fo-node"].URL, strings.Repeat("aa", 32))
	d.rows("update pools set driver='node',profile='fo-node',endpoint_id=$1 where id=$2", profiles["fo-node"].identity(), nodeRepPool)

	if r := callDrive("PATCH", "/api/v1/admin/users/fo-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, primaryPool)), map[string]string{"Content-Type": "application/json"}); r.Code != 200 {
		t.Fatalf("pin fo-u: %d", r.Code)
	}

	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ-cross-pool-range-failover-payload-0123456789abcdef!")
	body, ct := multipartBody(t, "", "replica-test.bin", payload)
	up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
	if up.Code != 200 {
		t.Fatalf("upload to primary: %d %s", up.Code, up.Body.String())
	}
	fileID := decodeJSON(t, up).s("id")
	blobRow := d.one("select blob,pool from tree where id=$1", fileID)
	blobID := blobRow.s("blob")
	if blobRow.s("pool") != primaryPool {
		t.Fatalf("expected blob on %s, got %q", primaryPool, blobRow.s("pool"))
	}

	// Replicate blob to all three replica pools via real replicate jobs.
	for _, target := range []string{badRepPool, goodRepPool, nodeRepPool} {
		rep := callDrive("POST", "/api/v1/admin/pools/"+primaryPool+"/replicate", superCookie, strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, target)), map[string]string{"Content-Type": "application/json"})
		if rep.Code != 200 {
			t.Fatalf("queue replicate to %s: %d %s", target, rep.Code, rep.Body.String())
		}
		d.rows("begin")
		d.runJob()
		d.rows("commit")
		d.rows("begin")
		d.runJob()
		d.rows("commit")
		if d.one("select pool from replicas where blob=$1 and pool=$2", blobID, target) == nil {
			t.Fatalf("expected replica row created for %s", target)
		}
	}

	// Corrupt 00-bad-rep's replica in place (same byte length, altered content) and revoke 01-node-rep.
	badPath := filepath.Join(bulkRoot, badRepPool, blobID)
	corruptBytes := append([]byte(nil), payload...)
	corruptBytes[20] ^= 0xff
	if err := os.WriteFile(badPath, corruptBytes, 0600); err != nil {
		t.Fatal(err)
	}
	d.rows("update node_enrollments set status='revoked' where id='enr-fo'")

	// Take primary offline -> download must skip corrupt 00-bad-rep and revoked 01-node-rep,
	// fail over to verified zz-good-rep, preserve Range 206 semantics, and keep blobs.pool unchanged.
	primSentinel := filepath.Join(bulkRoot, primaryPool, ".drive")
	origPrim, err := os.ReadFile(primSentinel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(primSentinel); err != nil {
		t.Fatal(err)
	}

	rng := callDrive("GET", "/api/v1/files/"+fileID+"/download", userCookie, nil, map[string]string{"Range": "bytes=16-47"})
	wantCR := fmt.Sprintf("bytes 16-47/%d", len(payload))
	if rng.Code != 206 || !bytes.Equal(rng.Body.Bytes(), payload[16:48]) || rng.Header().Get("Content-Range") != wantCR {
		t.Fatalf("failover Range 206 failed: code=%d cr=%q body=%q", rng.Code, rng.Header().Get("Content-Range"), rng.Body.String())
	}
	full := callDrive("GET", "/api/v1/files/"+fileID+"/download", userCookie, nil, nil)
	if full.Code != 200 || !bytes.Equal(full.Body.Bytes(), payload) {
		t.Fatalf("failover full download failed: code=%d body=%q", full.Code, full.Body.String())
	}
	if got := d.one("select pool from blobs where id=$1", blobID).s("pool"); got != primaryPool {
		t.Fatalf("failover must never mutate blobs.pool, got %q", got)
	}

	// Take zz-good-rep offline too -> neither corrupted 00-bad-rep nor revoked 01-node-rep may be served.
	goodSentinel := filepath.Join(bulkRoot, goodRepPool, ".drive")
	origGood, err := os.ReadFile(goodSentinel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(goodSentinel); err != nil {
		t.Fatal(err)
	}
	noneOK := callDrive("GET", "/api/v1/files/"+fileID+"/download", userCookie, nil, nil)
	if noneOK.Code != 503 {
		t.Fatalf("must reject when only corrupted/revoked replicas remain, got %d %q", noneOK.Code, noneOK.Body.String())
	}

	// Restore zz-good-rep, then take default pool offline -> site-wide 503 offline (no failover per POOL-08).
	if err := os.WriteFile(goodSentinel, origGood, 0600); err != nil {
		t.Fatal(err)
	}
	defSentinel := filepath.Join(bulkRoot, "default", ".drive")
	origDef, err := os.ReadFile(defSentinel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(defSentinel); err != nil {
		t.Fatal(err)
	}
	defDown := callDrive("GET", "/api/v1/files/"+fileID+"/download", userCookie, nil, nil)
	if err := os.WriteFile(defSentinel, origDef, 0600); err != nil {
		t.Fatal(err)
	}
	if defDown.Code != 503 || !strings.Contains(defDown.Body.String(), `"offline"`) {
		t.Fatalf("default pool offline must fail 503 offline without failover, got %d %s", defDown.Code, defDown.Body.String())
	}

	// Restore primary and remove zz-good-rep -> serves primary cleanly again.
	if err := os.WriteFile(primSentinel, origPrim, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(goodSentinel); err != nil {
		t.Fatal(err)
	}
	back := callDrive("GET", "/api/v1/files/"+fileID+"/download", userCookie, nil, nil)
	if back.Code != 200 || !bytes.Equal(back.Body.Bytes(), payload) {
		t.Fatalf("download after primary recovery failed: %d", back.Code)
	}
}

func TestSnapshotPreviewAndZeroByteFailover(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "sf-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "sf-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	backupDir := filepath.Join(root, "snap-failover-backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_STATE", filepath.Join(root, "postgres", "state"))
	t.Setenv("DRIVE_BACKUP", backupDir)

	const (
		primaryPool = "sf-primary"
		repPool     = "sf-replica"
	)
	d.addPool(primaryPool, "Snapshot Primary", 1<<20, 1)
	d.addPool(repPool, "Snapshot Replica", 1<<20, 1)
	if r := callDrive("PATCH", "/api/v1/admin/users/sf-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, primaryPool)), map[string]string{"Content-Type": "application/json"}); r.Code != 200 {
		t.Fatalf("pin sf-u: %d", r.Code)
	}

	noteData := []byte("hello-replica-snapshot-preview")
	b1, ct1 := multipartBody(t, "", "hello.txt", noteData)
	up1 := callDrive("POST", "/api/v1/files", userCookie, b1, map[string]string{"Content-Type": ct1})
	if up1.Code != 200 {
		t.Fatalf("upload hello.txt: %d %s", up1.Code, up1.Body.String())
	}
	noteID := decodeJSON(t, up1).s("id")

	b2, ct2 := multipartBody(t, "", "zero.txt", []byte{})
	up2 := callDrive("POST", "/api/v1/files", userCookie, b2, map[string]string{"Content-Type": ct2})
	if up2.Code != 200 {
		t.Fatalf("upload zero.txt: %d %s", up2.Code, up2.Body.String())
	}
	zeroID := decodeJSON(t, up2).s("id")

	noteMeta := d.one("select blob,hash,size from tree where id=$1", noteID)
	zeroMeta := d.one("select blob,hash,size from tree where id=$1", zeroID)
	if zeroMeta.n("size") != 0 {
		t.Fatalf("expected 0-byte blob metadata, got %v", zeroMeta)
	}

	// Replicate both blobs (including legitimate 0-byte file) to repPool.
	rep := callDrive("POST", "/api/v1/admin/pools/"+primaryPool+"/replicate", superCookie, strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, repPool)), map[string]string{"Content-Type": "application/json"})
	if rep.Code != 200 {
		t.Fatalf("queue replicate: %d %s", rep.Code, rep.Body.String())
	}
	for range 3 {
		d.rows("begin")
		d.runJob()
		d.rows("commit")
	}
	if d.one("select count(*) n from replicas where pool=$1", repPool).n("n") != 2 {
		t.Fatal("expected both blobs replicated to repPool")
	}

	// Take primaryPool offline -> snapshot, preview, and omitted-size/0-byte open must all fail over cleanly.
	if err := os.Remove(filepath.Join(bulkRoot, primaryPool, ".drive")); err != nil {
		t.Fatal(err)
	}

	d.rows("begin isolation level repeatable read")
	snapSize := d.snapshot("snapfo")
	d.rows("commit")
	if snapSize != int64(len(noteData)) {
		t.Fatalf("expected snapshot size=%d, got %d", len(noteData), snapSize)
	}
	if got := inspectSnapshot("snapfo", nil, ""); got != int64(len(noteData)) {
		t.Fatalf("inspectSnapshot mismatch: got %d want %d", got, len(noteData))
	}

	prevNote := callDrive("GET", "/api/v1/files/"+noteID+"/preview", userCookie, nil, nil)
	if prevNote.Code != 200 || !bytes.Equal(prevNote.Body.Bytes(), noteData) {
		t.Fatalf("preview failover for hello.txt failed: %d %q", prevNote.Code, prevNote.Body.String())
	}
	prevZero := callDrive("GET", "/api/v1/files/"+zeroID+"/preview", userCookie, nil, nil)
	if prevZero.Code != 200 || prevZero.Body.Len() != 0 {
		t.Fatalf("preview failover for 0-byte zero.txt failed: %d len=%d", prevZero.Code, prevZero.Body.Len())
	}

	// Omitted size backfills authoritative 0 from blobs and succeeds on verified replica.
	rZero := d.open(M{"pool": primaryPool, "blob": zeroMeta.s("blob"), "hash": zeroMeta.s("hash")})
	gotZero, err := io.ReadAll(rZero)
	rZero.Close()
	if err != nil || len(gotZero) != 0 {
		t.Fatalf("omitted-size 0-byte failover failed: err=%v len=%d", err, len(gotZero))
	}

	// Wrong length, wrong digest, and negative length must all be strictly rejected (never relaxed).
	if p, ok := catchProblem(func() {
		src := d.open(M{"pool": primaryPool, "blob": noteMeta.s("blob"), "hash": noteMeta.s("hash"), "size": int64(len(noteData) + 3)})
		src.Close()
	}); !ok || p.status == 200 {
		t.Fatalf("wrong expected size must be rejected on failover, got ok=%v problem=%+v", ok, p)
	}
	if p, ok := catchProblem(func() {
		src := d.open(M{"pool": primaryPool, "blob": noteMeta.s("blob"), "hash": strings.Repeat("0", 64), "size": int64(len(noteData))})
		src.Close()
	}); !ok || p.status == 200 {
		t.Fatalf("wrong expected hash must be rejected on failover, got ok=%v problem=%+v", ok, p)
	}
	if p, ok := catchProblem(func() {
		src := d.open(M{"pool": primaryPool, "blob": noteMeta.s("blob"), "hash": noteMeta.s("hash"), "size": int64(-1)})
		src.Close()
	}); !ok || p.code != "corrupt" {
		t.Fatalf("negative expected size must fail 500 corrupt, got ok=%v problem=%+v", ok, p)
	}
}

func TestLocalMultiDiskMountIdentityProbeAndFallbackGuard(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "md-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "md-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	prevStat := statPoolFS
	prevProfiles := profiles
	t.Cleanup(func() {
		statPoolFS = prevStat
		profiles = prevProfiles
	})

	// 1. Start an in-flight tus upload on default before adding new local pools (POOL-03.1: must stay uninterrupted).
	inFlightPayload := bytes.Repeat([]byte("POOL031-KEEP-UPLOAD-ALIVE-012345"), 128) // 4096 bytes
	upInit := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   strconv.Itoa(len(inFlightPayload)),
		"Upload-Metadata": tusMeta(map[string]string{"filename": "inflight-default.bin"}),
	})
	if upInit.Code != 201 {
		t.Fatalf("create inflight upload: %d %s", upInit.Code, upInit.Body.String())
	}
	upLoc := upInit.Header().Get("Location")
	if p1 := callDrive("PATCH", upLoc, userCookie, bytes.NewReader(inFlightPayload[:2048]), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	}); p1.Code != 204 {
		t.Fatalf("first patch before pool add: %d %s", p1.Code, p1.Body.String())
	}

	// 2. Reject invalid initial status and verify duplicate-name rollback does not leave orphan directories.
	if badSt := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"Bad Status","driver":"local","budget":0,"weight":1,"status":"offline"}`), map[string]string{"Content-Type": "application/json"}); badSt.Code != 400 {
		t.Fatalf("invalid pool status must return 400, got %d %s", badSt.Code, badSt.Body.String())
	}
	mkSame := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"Same Disk Pool","driver":"local","budget":0,"weight":1}`), map[string]string{"Content-Type": "application/json"})
	if mkSame.Code != 200 {
		t.Fatalf("create same-disk pool: %d %s", mkSame.Code, mkSame.Body.String())
	}
	sameID := decodeJSON(t, mkSame).s("id")

	beforeEntries, err := os.ReadDir(bulkRoot)
	if err != nil {
		t.Fatal(err)
	}
	if dup := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"Same Disk Pool","driver":"local","budget":0,"weight":1}`), map[string]string{"Content-Type": "application/json"}); dup.Code != 409 {
		t.Fatalf("duplicate pool name must return 409, got %d %s", dup.Code, dup.Body.String())
	}
	afterEntries, err := os.ReadDir(bulkRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterEntries) != len(beforeEntries) {
		t.Fatalf("rolled-back duplicate pool leaked directory in BULK_DIR: before=%d after=%d", len(beforeEntries), len(afterEntries))
	}

	// 3. Create staged readonly local pool intended for second HDD (zero write race window before mount).
	mkHdd2 := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"HDD2 Pool","driver":"local","budget":0,"weight":1,"status":"readonly"}`), map[string]string{"Content-Type": "application/json"})
	if mkHdd2.Code != 200 {
		t.Fatalf("create staged readonly pool: %d %s", mkHdd2.Code, mkHdd2.Body.String())
	}
	hdd2Resp := decodeJSON(t, mkHdd2)
	hdd2ID := hdd2Resp.s("id")
	if hdd2Resp.s("status") != "readonly" || hdd2Resp.s("effectiveStatus") != "readonly" || hdd2Resp.b("canWrite") || !hdd2Resp.b("sentinelOk") || hdd2Resp.s("mountStatus") != "same_fs_as_bulk" {
		t.Fatalf("unexpected staged readonly pool response: %v", hdd2Resp)
	}

	// Complete the in-flight upload on default: adding local pools must not interrupt it.
	if p2 := callDrive("PATCH", upLoc, userCookie, bytes.NewReader(inFlightPayload[2048:]), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "2048",
		"Content-Type":  "application/offset+octet-stream",
	}); p2.Code != 204 || p2.Header().Get("Upload-File-Id") == "" {
		t.Fatalf("in-flight upload interrupted after adding local pools: %d %s", p2.Code, p2.Body.String())
	}

	// 4. Simulate second HDD mounted at BULK_DIR/<hdd2ID> (distinct st.Dev=303 vs BULK_DIR=101).
	hdd2Dev := uint64(303)
	statPoolFS = func(path string) (fsStats, error) {
		if filepath.Base(path) == hdd2ID {
			return fsStats{dev: hdd2Dev, free: 500 << 20, rawWritable: 400 << 20}, nil
		}
		return fsStats{dev: 101, free: 300 << 20, rawWritable: 200 << 20}, nil
	}

	// Inspect orthogonal mount identity, sentinel, capacity group, and readonly probe (must not create test file).
	listRec := callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
	if listRec.Code != 200 {
		t.Fatalf("GET /admin/pools: %d %s", listRec.Code, listRec.Body.String())
	}
	listJSON := decodeJSON(t, listRec)
	defItem := findPoolItem(t, listJSON, "default")
	sameItem := findPoolItem(t, listJSON, sameID)
	hdd2Item := findPoolItem(t, listJSON, hdd2ID)
	if defItem.s("mountStatus") != "default_root" || !defItem.b("sentinelOk") || !defItem.b("sharedCapacityGroup") {
		t.Fatalf("default pool orthogonal fields mismatch: %v", defItem)
	}
	if sameItem.s("mountStatus") != "same_fs_as_bulk" || !sameItem.b("sentinelOk") || !sameItem.b("sharedCapacityGroup") || !sameItem.b("canWrite") {
		t.Fatalf("legitimate same-disk pool must remain active & flagged same_fs_as_bulk: %v", sameItem)
	}
	if hdd2Item.s("mountStatus") != "separate_fs" || !hdd2Item.b("sentinelOk") || hdd2Item.b("sharedCapacityGroup") || hdd2Item.s("capacityGroup") != "fs:303" || hdd2Item.s("effectiveStatus") != "readonly" {
		t.Fatalf("separate_fs readonly pool mismatch: %v", hdd2Item)
	}

	roProbe := callDrive("POST", "/api/v1/admin/pools/"+hdd2ID+"/probe", superCookie, nil, nil)
	if roProbe.Code != 200 {
		t.Fatalf("readonly probe failed: %d %s", roProbe.Code, roProbe.Body.String())
	}
	roProbeJSON := decodeJSON(t, roProbe)
	if roProbeJSON.s("status") != "readonly" || roProbeJSON.s("writeProbe") != "skipped_readonly" || roProbeJSON.s("mountStatus") != "separate_fs" || !roProbeJSON.b("sentinelOk") {
		t.Fatalf("unexpected readonly probe result: %v", roProbeJSON)
	}

	// 5. Switch HDD2 pool to active -> Probe executes real write/readback/delete check and cleans up probe file.
	if act := callDrive("PATCH", "/api/v1/admin/pools/"+hdd2ID, superCookie, strings.NewReader(`{"status":"active"}`), map[string]string{"Content-Type": "application/json"}); act.Code != 200 {
		t.Fatalf("activate hdd2 pool: %d %s", act.Code, act.Body.String())
	}
	actProbe := callDrive("POST", "/api/v1/admin/pools/"+hdd2ID+"/probe", superCookie, nil, nil)
	if actProbe.Code != 200 {
		t.Fatalf("active probe failed: %d %s", actProbe.Code, actProbe.Body.String())
	}
	actProbeJSON := decodeJSON(t, actProbe)
	if actProbeJSON.s("status") != "ready" || actProbeJSON.s("writeProbe") != "passed" || actProbeJSON.s("mountStatus") != "separate_fs" || !actProbeJSON.b("sentinelOk") {
		t.Fatalf("unexpected active probe result: %v", actProbeJSON)
	}
	hdd2Entries, err := os.ReadDir(filepath.Join(bulkRoot, hdd2ID))
	if err != nil || len(hdd2Entries) != 1 || hdd2Entries[0].Name() != ".drive" {
		t.Fatalf("active probe left residual files in pool dir: err=%v entries=%v", err, hdd2Entries)
	}

	// Non-writable active local pool directory must fail Probe instead of falsely reporting ready.
	if os.Geteuid() != 0 {
		hdd2Dir := filepath.Join(bulkRoot, hdd2ID)
		if err := os.Chmod(hdd2Dir, 0500); err != nil {
			t.Fatal(err)
		}
		roDirProbe := callDrive("POST", "/api/v1/admin/pools/"+hdd2ID+"/probe", superCookie, nil, nil)
		_ = os.Chmod(hdd2Dir, 0700)
		if roDirProbe.Code != 503 {
			t.Fatalf("unwritable active local pool must fail 503 on probe, got %d %s", roDirProbe.Code, roDirProbe.Body.String())
		}
	}

	// 6. Runtime fallback guard: if previously observed separate_fs drops back to BULK_DIR st.Dev
	// even while a stale .drive exists underneath, writes and probes MUST fail 503 mount (never write to parent disk).
	if pin := callDrive("PATCH", "/api/v1/admin/users/md-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, hdd2ID)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("pin md-u to hdd2: %d %s", pin.Code, pin.Body.String())
	}
	hdd2Dev = 101 // simulate unmount falling back to parent BULK_DIR FS with stale .drive still present

	lostList := callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
	if lostList.Code != 200 {
		t.Fatalf("GET /admin/pools on mount loss: %d %s", lostList.Code, lostList.Body.String())
	}
	lostItem := findPoolItem(t, decodeJSON(t, lostList), hdd2ID)
	if lostItem.s("mountStatus") != "mount_lost" || lostItem.s("effectiveStatus") != "unavailable" || lostItem.s("unavailableReason") != "mount" || lostItem.b("canWrite") || lostItem["capacityGroup"] != nil {
		t.Fatalf("mount fallback must mark mount_lost/unavailable/mount and nil capacityGroup: %v", lostItem)
	}
	if lostProbe := callDrive("POST", "/api/v1/admin/pools/"+hdd2ID+"/probe", superCookie, nil, nil); lostProbe.Code != 503 || !strings.Contains(lostProbe.Body.String(), `"mount"`) {
		t.Fatalf("probe on lost separate mount must fail 503 mount, got %d %s", lostProbe.Code, lostProbe.Body.String())
	}
	if lostUp := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "64",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "no-parent-fallback.bin"}),
	}); lostUp.Code != 503 {
		t.Fatalf("upload to lost separate mount must fail 503 without falling onto parent disk, got %d %s", lostUp.Code, lostUp.Body.String())
	}

	// Restoring separate_fs (dev=303) automatically recovers pool without losing healthy default pool.
	hdd2Dev = 303
	recovProbe := callDrive("POST", "/api/v1/admin/pools/"+hdd2ID+"/probe", superCookie, nil, nil)
	if recovProbe.Code != 200 || decodeJSON(t, recovProbe).s("mountStatus") != "separate_fs" {
		t.Fatalf("expected recovery after mount returns, got %d %s", recovProbe.Code, recovProbe.Body.String())
	}

	// 7. Missing directory / sentinel on non-existent SMB mount or removed local dir must fail closed and NEVER auto-create empty dir.
	missingSMB := filepath.Join(root, "never-created-smb")
	profiles = map[string]profile{
		"smb-missing": {Driver: "smb", Mount: missingSMB, Approved: true},
	}
	if p, ok := catchProblem(func() {
		r := profiles["smb-missing"].mounted()
		r.Close()
	}); !ok || p.status != 503 || p.code != "mount" {
		t.Fatalf("missing SMB mount must fail 503 mount, got ok=%v problem=%+v", ok, p)
	}
	if _, statErr := os.Stat(missingSMB); !os.IsNotExist(statErr) {
		t.Fatalf("missing SMB mount must NEVER be auto-created, statErr=%v", statErr)
	}

	// Remove sameID's directory completely -> checkPool/probe must fail 503 offline and NEVER recreate the empty dir.
	sameDir := filepath.Join(bulkRoot, sameID)
	if err := os.RemoveAll(sameDir); err != nil {
		t.Fatal(err)
	}
	if missProbe := callDrive("POST", "/api/v1/admin/pools/"+sameID+"/probe", superCookie, nil, nil); missProbe.Code != 503 || !strings.Contains(missProbe.Body.String(), `"offline"`) {
		t.Fatalf("removed local pool dir must fail 503 offline, got %d %s", missProbe.Code, missProbe.Body.String())
	}
	if _, statErr := os.Stat(sameDir); !os.IsNotExist(statErr) {
		t.Fatalf("removed local pool dir must NEVER be auto-recreated, statErr=%v", statErr)
	}
}

func TestPoolReadonlyActivationAndRestartMissingMountProtection(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "ra-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "ra-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	prevStat := statPoolFS
	prevProfiles := profiles
	t.Cleanup(func() {
		statPoolFS = prevStat
		profiles = prevProfiles
	})

	// 1. Staged readonly pool: moving .drive off parent stub without mounting HDD2 blocks readonly->active at backend
	// while metadata edits on readonly remain allowed and no .drive/dir is auto-created.
	mk := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"HDD2 Staged","driver":"local","budget":0,"weight":1,"status":"readonly"}`), map[string]string{"Content-Type": "application/json"})
	if mk.Code != 200 {
		t.Fatalf("create staged readonly pool: %d %s", mk.Code, mk.Body.String())
	}
	hdd2ID := decodeJSON(t, mk).s("id")
	hdd2Dir := filepath.Join(bulkRoot, hdd2ID)
	sentinelPath := filepath.Join(hdd2Dir, ".drive")
	markerBytes, err := os.ReadFile(sentinelPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(sentinelPath); err != nil {
		t.Fatal(err)
	}

	if actNoSentinel := callDrive("PATCH", "/api/v1/admin/pools/"+hdd2ID, superCookie, strings.NewReader(`{"status":"active"}`), map[string]string{"Content-Type": "application/json"}); actNoSentinel.Code != 503 || !strings.Contains(actNoSentinel.Body.String(), `"offline"`) {
		t.Fatalf("readonly->active without .drive must fail 503 offline, got %d %s", actNoSentinel.Code, actNoSentinel.Body.String())
	}
	if st := d.one("select status from pools where id=$1", hdd2ID).s("status"); st != "readonly" {
		t.Fatalf("failed activation must keep pool readonly, got %q", st)
	}
	if _, statErr := os.Stat(sentinelPath); !os.IsNotExist(statErr) {
		t.Fatalf("failed activation must never recreate .drive, statErr=%v", statErr)
	}
	if renameRO := callDrive("PATCH", "/api/v1/admin/pools/"+hdd2ID, superCookie, strings.NewReader(`{"name":"HDD2 Staged Renamed","status":"readonly"}`), map[string]string{"Content-Type": "application/json"}); renameRO.Code != 200 {
		t.Fatalf("metadata edit while readonly must stay allowed, got %d %s", renameRO.Code, renameRO.Body.String())
	}

	// 2. Staged readonly pool with readable .drive on unwritable/ro dir (0500) must fail activation 503 storage and stay readonly.
	if err := os.WriteFile(sentinelPath, markerBytes, 0600); err != nil {
		t.Fatal(err)
	}
	hdd2Dev := uint64(404)
	statPoolFS = func(path string) (fsStats, error) {
		if filepath.Base(path) == hdd2ID {
			return fsStats{dev: hdd2Dev, free: 500 << 20, rawWritable: 400 << 20}, nil
		}
		return fsStats{dev: 101, free: 300 << 20, rawWritable: 200 << 20}, nil
	}
	if os.Geteuid() != 0 {
		if err := os.Chmod(hdd2Dir, 0500); err != nil {
			t.Fatal(err)
		}
		roDirAct := callDrive("PATCH", "/api/v1/admin/pools/"+hdd2ID, superCookie, strings.NewReader(`{"status":"active"}`), map[string]string{"Content-Type": "application/json"})
		_ = os.Chmod(hdd2Dir, 0700)
		if roDirAct.Code != 503 || !strings.Contains(roDirAct.Body.String(), `"storage"`) {
			t.Fatalf("readonly->active on unwritable dir must fail 503 storage, got %d %s", roDirAct.Code, roDirAct.Body.String())
		}
		if st := d.one("select status from pools where id=$1", hdd2ID).s("status"); st != "readonly" {
			t.Fatalf("unwritable activation must leave DB readonly, got %q", st)
		}
	}

	// 3. Valid separate_fs + writable dir activates cleanly via PATCH write-probe, leaving no probe residue.
	if actOK := callDrive("PATCH", "/api/v1/admin/pools/"+hdd2ID, superCookie, strings.NewReader(`{"status":"active"}`), map[string]string{"Content-Type": "application/json"}); actOK.Code != 200 {
		t.Fatalf("valid separate_fs activation failed: %d %s", actOK.Code, actOK.Body.String())
	}
	if ents, err := os.ReadDir(hdd2Dir); err != nil || len(ents) != 1 || ents[0].Name() != ".drive" {
		t.Fatalf("activation write-probe leaked files: err=%v entries=%v", err, ents)
	}

	// Pin user to hdd2 and start an in-flight tus upload (chunk 1 stored on hdd2).
	if pin := callDrive("PATCH", "/api/v1/admin/users/ra-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, hdd2ID)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("pin ra-u: %d %s", pin.Code, pin.Body.String())
	}
	payload := bytes.Repeat([]byte("RESTART-GUARD-TUS-PAYLOAD-012345"), 128) // 4096 bytes
	up := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   strconv.Itoa(len(payload)),
		"Upload-Metadata": tusMeta(map[string]string{"filename": "restart-check.bin"}),
	})
	if up.Code != 201 {
		t.Fatalf("tus create on hdd2: %d %s", up.Code, up.Body.String())
	}
	upLoc := up.Header().Get("Location")
	uploadID := upLoc[strings.LastIndex(upLoc, "/")+1:]
	if p1 := callDrive("PATCH", upLoc, userCookie, bytes.NewReader(payload[:2048]), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	}); p1.Code != 204 {
		t.Fatalf("chunk 1 on hdd2: %d %s", p1.Code, p1.Body.String())
	}

	// 4. Simulate container rebuild / service restart with empty in-memory mount watch and unmounted HDD2:
	// Case A: proper deployment where parent stub has NO .drive and NO staging file.
	clearObservedSeparateMount(hdd2ID)
	hdd2Dev = 101
	stagingPath := filepath.Join(hdd2Dir, uploadID)
	savedStaging, err := os.ReadFile(stagingPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(sentinelPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(stagingPath); err != nil {
		t.Fatal(err)
	}

	if headMiss := callDrive("HEAD", upLoc, userCookie, nil, map[string]string{"Tus-Resumable": "1.0.0"}); headMiss.Code != 503 {
		t.Fatalf("restart without HDD2 (.drive absent): HEAD must fail 503, got %d", headMiss.Code)
	}
	if patchMiss := callDrive("PATCH", upLoc, userCookie, bytes.NewReader(payload[2048:]), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "2048",
		"Content-Type":  "application/offset+octet-stream",
	}); patchMiss.Code != 503 || !strings.Contains(patchMiss.Body.String(), `"offline"`) {
		t.Fatalf("restart without HDD2 (.drive absent): PATCH must fail 503 offline, got %d %s", patchMiss.Code, patchMiss.Body.String())
	}
	if newMiss := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "64",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "blocked-after-restart.bin"}),
	}); newMiss.Code != 503 || !strings.Contains(newMiss.Body.String(), `"pool_unavailable"`) {
		t.Fatalf("restart without HDD2 (.drive absent): new upload must fail 503 pool_unavailable, got %d %s", newMiss.Code, newMiss.Body.String())
	}
	if _, statErr := os.Stat(stagingPath); !os.IsNotExist(statErr) {
		t.Fatalf("in-flight resume must never create staging file on unmounted parent stub, statErr=%v", statErr)
	}

	// Case B: restart with empty mount watch where a stale .drive was left on parent stub,
	// while in-flight upload file resides only on unmounted HDD2 -> in-flight resume MUST still fail 503 upload_storage
	// without creating a stub file, and GET /admin/pools honestly flags same_fs_as_bulk (never claiming separate_fs).
	if err := os.WriteFile(sentinelPath, markerBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if stalePatch := callDrive("PATCH", upLoc, userCookie, bytes.NewReader(payload[2048:]), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "2048",
		"Content-Type":  "application/offset+octet-stream",
	}); stalePatch.Code != 503 || !strings.Contains(stalePatch.Body.String(), `"upload_storage"`) {
		t.Fatalf("stale .drive after restart must still block in-flight resume with 503 upload_storage, got %d %s", stalePatch.Code, stalePatch.Body.String())
	}
	if _, statErr := os.Stat(stagingPath); !os.IsNotExist(statErr) {
		t.Fatalf("in-flight resume with stale .drive must never fabricate staging file on parent stub, statErr=%v", statErr)
	}
	staleList := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	if it := findPoolItem(t, staleList, hdd2ID); it.s("mountStatus") != "same_fs_as_bulk" || !it.b("sharedCapacityGroup") {
		t.Fatalf("restart fallback with stale .drive must honestly report same_fs_as_bulk & sharedCapacityGroup=true: %v", it)
	}

	// Remounting HDD2 (dev=404 + original staging file) allows in-flight tus upload to resume and complete cleanly.
	hdd2Dev = 404
	if err := os.WriteFile(stagingPath, savedStaging, 0600); err != nil {
		t.Fatal(err)
	}
	if p2 := callDrive("PATCH", upLoc, userCookie, bytes.NewReader(payload[2048:]), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "2048",
		"Content-Type":  "application/offset+octet-stream",
	}); p2.Code != 204 || p2.Header().Get("Upload-File-Id") == "" {
		t.Fatalf("expected clean tus completion after HDD2 remount, got %d %s", p2.Code, p2.Body.String())
	}

	// 5. Remote readonly->active guards: unapproved/revoked node & missing SMB mount must stay readonly.
	missingSMB := filepath.Join(root, "readonly-missing-smb")
	profiles = map[string]profile{
		"nd-ro":  {Driver: "node", URL: "https://127.0.0.1:9449/store", CA: "/ca.pem", Cert: "/c.pem", Key: "/k.pem", Approved: true},
		"smb-ro": {Driver: "smb", Mount: missingSMB, Approved: true},
	}
	d.addPool("ro-node", "RO Revoked Node", 1<<20, 1)
	d.rows("update pools set driver='node',profile='nd-ro',endpoint_id=$1,status='readonly' where id='ro-node'", profiles["nd-ro"].identity())
	if actNd := callDrive("PATCH", "/api/v1/admin/pools/ro-node", superCookie, strings.NewReader(`{"status":"active"}`), map[string]string{"Content-Type": "application/json"}); actNd.Code != 503 || !strings.Contains(actNd.Body.String(), `"profile"`) {
		t.Fatalf("revoked node readonly->active must fail 503 profile, got %d %s", actNd.Code, actNd.Body.String())
	}
	if st := d.one("select status from pools where id='ro-node'").s("status"); st != "readonly" {
		t.Fatalf("revoked node must remain readonly, got %q", st)
	}

	d.addPool("ro-smb", "RO Missing SMB", 1<<20, 1)
	d.rows("update pools set driver='smb',profile='smb-ro',endpoint_id=$1,status='readonly' where id='ro-smb'", profiles["smb-ro"].identity())
	if actSMB := callDrive("PATCH", "/api/v1/admin/pools/ro-smb", superCookie, strings.NewReader(`{"status":"active"}`), map[string]string{"Content-Type": "application/json"}); actSMB.Code != 503 || !strings.Contains(actSMB.Body.String(), `"mount"`) {
		t.Fatalf("missing SMB readonly->active must fail 503 mount, got %d %s", actSMB.Code, actSMB.Body.String())
	}
	if st := d.one("select status from pools where id='ro-smb'").s("status"); st != "readonly" {
		t.Fatalf("missing SMB pool must remain readonly, got %q", st)
	}
	if _, statErr := os.Stat(missingSMB); !os.IsNotExist(statErr) {
		t.Fatalf("missing SMB mount dir must never be auto-created on activation, statErr=%v", statErr)
	}
}

func TestFsckPoolReadOnlyScopeAndSentinelGuard(t *testing.T) {
	root, d := setupDriveFixture(t)
	superCookie := seedUserSession(d, "fsck-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "fsck-u", "user", 64<<20)
	stateDir := filepath.Join(root, "postgres", "state")
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	prevProfiles := profiles
	prevExec := remoteExec
	t.Cleanup(func() {
		profiles = prevProfiles
		remoteExec = prevExec
	})

	// 1. Missing master.key: fsck --pool fails without creating master.key.
	emptyState := filepath.Join(root, "empty-state-fsck")
	if err := os.MkdirAll(emptyState, 0700); err != nil {
		t.Fatal(err)
	}
	if p, ok := catchProblem(func() {
		fsckReadOnlyCLI(emptyState, []string{"--pool", "default"})
	}); !ok || p.status != 503 || p.code != "storage" {
		t.Fatalf("fsck --pool without master.key must fail 503 storage, got ok=%v problem=%+v", ok, p)
	}
	if _, err := os.Stat(filepath.Join(emptyState, "master.key")); !os.IsNotExist(err) {
		t.Fatalf("fsck --pool must never create master.key, err=%v", err)
	}

	// 2. Uninitialized DB: fsck --pool fails read-only without running migrations or creating default pool.
	d.rows("create database fsck_uninit")
	t.Run("uninitialized_db", func(t *testing.T) {
		t.Setenv("DRIVE_PG_DATABASE", "fsck_uninit")
		emptyBulkDir := filepath.Join(root, "empty-bulk-fsck")
		if err := os.MkdirAll(emptyBulkDir, 0700); err != nil {
			t.Fatal(err)
		}
		ebRoot, err := os.OpenRoot(emptyBulkDir)
		if err != nil {
			t.Fatal(err)
		}
		savedBulk := bulk
		bulk = ebRoot
		defer func() {
			bulk = savedBulk
			ebRoot.Close()
		}()
		if p, ok := catchProblem(func() {
			fsckReadOnlyCLI(stateDir, []string{"--pool", "default"})
		}); !ok || p.status != 503 || p.code != "database" {
			t.Fatalf("fsck --pool on empty DB must fail 503 database, got ok=%v problem=%+v", ok, p)
		}
		if _, err := os.Stat(filepath.Join(emptyBulkDir, "default")); !os.IsNotExist(err) {
			t.Fatalf("fsck --pool on empty DB must never create default pool dir, err=%v", err)
		}
		checkDB := connect()
		defer checkDB.close()
		if !checkDB.one("select to_regclass('drive.schema_version') is null ok").b("ok") {
			t.Fatal("fsck --pool on empty DB must never run schema migrations")
		}
	})

	// 3. Invalid args (missing --pool flag, empty --pool, unregistered --pool) must fail non-zero and never fall back to global check.
	for _, badArgs := range [][]string{{"default"}, {"--pool", ""}, {"--bogus"}} {
		if p, ok := catchProblem(func() {
			fsckReadOnlyCLI(stateDir, badArgs)
		}); !ok || p.status != 400 {
			t.Fatalf("fsckReadOnlyCLI(%v) must fail 400 invalid, got ok=%v problem=%+v", badArgs, ok, p)
		}
	}
	if p, ok := catchProblem(func() {
		fsckReadOnlyCLI(stateDir, []string{"--pool", "does-not-exist"})
	}); !ok || p.status != 404 {
		t.Fatalf("fsck --pool unknown must fail 404 not_found, got ok=%v problem=%+v", ok, p)
	}

	// 4. Empty pool with missing .drive sentinel must fail 503 fsck (not exit 0) and never recreate .drive.
	mk := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"HDD2 Fsck","driver":"local","budget":0,"weight":1}`), map[string]string{"Content-Type": "application/json"})
	if mk.Code != 200 {
		t.Fatalf("create hdd2 pool: %d %s", mk.Code, mk.Body.String())
	}
	hdd2ID := decodeJSON(t, mk).s("id")
	hdd2Sentinel := filepath.Join(bulkRoot, hdd2ID, ".drive")
	hdd2Marker, err := os.ReadFile(hdd2Sentinel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(hdd2Sentinel); err != nil {
		t.Fatal(err)
	}
	if p, ok := catchProblem(func() {
		fsckReadOnlyCLI(stateDir, []string{"--pool", hdd2ID})
	}); !ok || p.code != "fsck" {
		t.Fatalf("empty pool without .drive must fail 503 fsck, got ok=%v problem=%+v", ok, p)
	}
	if _, err := os.Stat(hdd2Sentinel); !os.IsNotExist(err) {
		t.Fatalf("fsck --pool must never recreate missing .drive, err=%v", err)
	}

	// Restore hdd2 sentinel and upload a file strictly onto hdd2 (pin user to hdd2).
	if err := os.WriteFile(hdd2Sentinel, hdd2Marker, 0600); err != nil {
		t.Fatal(err)
	}
	if pin := callDrive("PATCH", "/api/v1/admin/users/fsck-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, hdd2ID)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("pin fsck-u: %d %s", pin.Code, pin.Body.String())
	}
	filePayload := bytes.Repeat([]byte("FSCK-HDD2-SINGLE-POOL-SCOPE-0123"), 256) // 8192 bytes (unpacked if > packMiB? packed at 4MiB -> tests packed path too)
	body, ct := multipartBody(t, "", "hdd2.bin", filePayload)
	up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
	if up.Code != 200 {
		t.Fatalf("upload to hdd2: %d %s", up.Code, up.Body.String())
	}
	blobRow := d.one("select blob,pool from tree where id=$1", decodeJSON(t, up).s("id"))
	if blobRow.s("pool") != hdd2ID {
		t.Fatalf("expected upload on %s, got %v", hdd2ID, blobRow)
	}

	// 5. Scope isolation: break default pool's .drive -> fsck --pool <hdd2ID> must STILL pass and never touch or recreate default/.drive.
	defSentinel := filepath.Join(bulkRoot, "default", ".drive")
	defMarker, err := os.ReadFile(defSentinel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(defSentinel); err != nil {
		t.Fatal(err)
	}
	if p, ok := catchProblem(func() {
		fsckReadOnlyCLI(stateDir, []string{"--pool", hdd2ID})
	}); ok {
		_ = os.WriteFile(defSentinel, defMarker, 0600)
		t.Fatalf("fsck --pool <hdd2> must not fail due to unrelated default pool: %+v", p)
	}
	if _, err := os.Stat(defSentinel); !os.IsNotExist(err) {
		_ = os.WriteFile(defSentinel, defMarker, 0600)
		t.Fatalf("fsck --pool <hdd2> must never recreate default/.drive, err=%v", err)
	}
	if err := os.WriteFile(defSentinel, defMarker, 0600); err != nil {
		t.Fatal(err)
	}

	// 6. Remote fsck distinguishes remote_readback, local_cache_only (synced), and local_cache_unconfirmed_remote (pending)
	// without expanding remote traffic for cached objects and without writing local cache files for remote_readback objects.
	const remPool = "fsck-rem"
	profiles = map[string]profile{
		"wd-fsck": {Driver: "webdav", URL: "https://127.0.0.1:8450/fsck", User: "u", Secret: "s", Approved: true},
	}
	d.addPool(remPool, "Fsck Remote", 1<<20, 1)
	d.rows("update pools set driver='webdav',profile='wd-fsck',endpoint_id=$1 where id=$2", profiles["wd-fsck"].identity(), remPool)
	remMarker := d.one("select marker from pools where id=$1", remPool).s("marker")
	remData1 := []byte("remote-fsck-no-local-cache-write")
	remData2 := []byte("remote-fsck-local-cache-synced-only")
	remData3 := []byte("remote-fsck-local-cache-queued-unconfirmed")
	d.rows("insert into blobs(id,pool,size,hash) values('rem-blob-1',$1,$2,$3)", remPool, int64(len(remData1)), digest(string(remData1)))
	d.rows("insert into transfers(pool,object,remote_name,status) values($1,'rem-blob-1','rkey1','done') on conflict (pool,object) do update set remote_name=excluded.remote_name,status=excluded.status", remPool)
	d.rows("insert into blobs(id,pool,size,hash) values('rem-blob-2',$1,$2,$3)", remPool, int64(len(remData2)), digest(string(remData2)))
	d.rows("insert into transfers(pool,object,remote_name,status) values($1,'rem-blob-2','rkey2','done') on conflict (pool,object) do update set remote_name=excluded.remote_name,status=excluded.status", remPool)
	if err := os.WriteFile(filepath.Join(bulkRoot, remPool, "rem-blob-2"), remData2, 0600); err != nil {
		t.Fatal(err)
	}
	d.rows("insert into blobs(id,pool,size,hash) values('rem-blob-3',$1,$2,$3)", remPool, int64(len(remData3)), digest(string(remData3)))
	d.rows("insert into transfers(pool,object,remote_name,status) values($1,'rem-blob-3','rkey3','queued') on conflict (pool,object) do update set remote_name=excluded.remote_name,status=excluded.status", remPool)
	if err := os.WriteFile(filepath.Join(bulkRoot, remPool, "rem-blob-3"), remData3, 0600); err != nil {
		t.Fatal(err)
	}

	remoteGets := map[string]int{}
	remoteExec = func(p profile, op, key string, src *os.File, dst io.Writer) (string, int) {
		if op == "GET" {
			remoteGets[key]++
			if key == "drive-"+remPool {
				_, _ = io.WriteString(dst, remMarker)
				return "200", 0
			}
			if key == "rkey1" {
				_, _ = dst.Write(remData1)
				return "200", 0
			}
		}
		return "404", 22
	}
	rep := d.runFsckReport(remPool)
	if !rep.hasRemote || rep.checked != 3 || rep.failed != 0 || rep.remoteReadback != 1 || rep.cacheSynced != 1 || rep.cachePending != 1 || rep.localOK != 0 {
		t.Fatalf("unexpected remote fsck scope report: %+v", rep)
	}
	if remoteGets["rkey1"] != 1 || remoteGets["rkey2"] != 0 || remoteGets["rkey3"] != 0 {
		t.Fatalf("remote fsck must not expand remote traffic for cached objects: gets=%v", remoteGets)
	}
	if _, err := os.Stat(filepath.Join(bulkRoot, remPool, "rem-blob-1")); !os.IsNotExist(err) {
		t.Fatalf("fsck --pool on remote pool must NOT write local cache file into BULK_DIR, err=%v", err)
	}
	if p, ok := catchProblem(func() {
		fsckReadOnlyCLI(stateDir, []string{"--pool", remPool})
	}); ok {
		t.Fatalf("remote fsck --pool CLI expected exit 0 when all 3 objects verified locally or remotely, got %+v", p)
	}
	// Missing local cache AND unconfirmed transfer must still fail 503 fsck.
	if err := os.Remove(filepath.Join(bulkRoot, remPool, "rem-blob-3")); err != nil {
		t.Fatal(err)
	}
	if p, ok := catchProblem(func() {
		fsckReadOnlyCLI(stateDir, []string{"--pool", remPool})
	}); !ok || p.code != "fsck" {
		t.Fatalf("uncached pending remote transfer must fail 503 fsck, got ok=%v problem=%+v", ok, p)
	}
}

func TestRestartMissingDiskAndReadonlyNoMiswrite(t *testing.T) {
	root, d := setupDriveFixture(t)
	superCookie := seedUserSession(d, "rm-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "rm-u", "user", 64<<20)
	bulkRoot := filepath.Join(root, "postgres", "bulk")

	prevStat := statPoolFS
	prevProfiles := profiles
	prevExec := remoteExec
	t.Cleanup(func() {
		statPoolFS = prevStat
		profiles = prevProfiles
		remoteExec = prevExec
		clearObservedDefaultMount()
	})

	// 1. Existing initialized DB + missing DRIVE_STATE/master.key on restart must fail WITHOUT creating master.key.
	emptyState := filepath.Join(root, "restart-missing-state")
	if err := os.MkdirAll(emptyState, 0700); err != nil {
		t.Fatal(err)
	}
	if p, ok := catchProblem(func() {
		runStartupBootstrap(emptyState)
	}); !ok || p.status != 503 || p.code != "storage" {
		t.Fatalf("existing DB without master.key must fail 503 storage, got ok=%v problem=%+v", ok, p)
	}
	if _, err := os.Stat(filepath.Join(emptyState, "master.key")); !os.IsNotExist(err) {
		t.Fatalf("restart with missing master.key must NEVER create a new master.key on disk, err=%v", err)
	}

	// 2. Fresh DB + pre-existing BULK_DIR/default (old .drive) or top-level BULK_DIR/.drive must refuse overwrite & roll back.
	d.rows("create database restart_fresh_guard")
	t.Run("fresh_db_existing_dir_and_sentinel", func(t *testing.T) {
		t.Setenv("DRIVE_PG_DATABASE", "restart_fresh_guard")
		savedBulk, savedBox, savedTok := bulk, box, token
		defer func() {
			bulk, box, token = savedBulk, savedBox, savedTok
		}()

		// 2a. Pre-existing BULK_DIR/default/.drive
		stA := filepath.Join(root, "fresh-guard-state-a")
		bkA := filepath.Join(root, "fresh-guard-bulk-a")
		if err := os.MkdirAll(stA, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(bkA, "default"), 0700); err != nil {
			t.Fatal(err)
		}
		oldSentinel := filepath.Join(bkA, "default", ".drive")
		if err := os.WriteFile(oldSentinel, []byte("old-instance-marker"), 0600); err != nil {
			t.Fatal(err)
		}
		rA, err := os.OpenRoot(bkA)
		if err != nil {
			t.Fatal(err)
		}
		defer rA.Close()
		bulk = rA
		if p, ok := catchProblem(func() {
			runStartupBootstrap(stA)
		}); !ok || p.status != 409 || p.code != "pool_dir_exists" {
			t.Fatalf("fresh DB over existing default/ must fail 409 pool_dir_exists, got ok=%v problem=%+v", ok, p)
		}
		if got, err := os.ReadFile(oldSentinel); err != nil || string(got) != "old-instance-marker" {
			t.Fatalf("existing default/.drive must stay untouched, err=%v got=%q", err, string(got))
		}
		if _, err := os.Stat(filepath.Join(stA, "master.key")); !os.IsNotExist(err) {
			t.Fatalf("failed bootstrap must roll back newly created master.key, err=%v", err)
		}

		// 2b. Pre-existing top-level BULK_DIR/.drive (mispointed pool dir)
		stB := filepath.Join(root, "fresh-guard-state-b")
		bkB := filepath.Join(root, "fresh-guard-bulk-b")
		if err := os.MkdirAll(stB, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(bkB, 0700); err != nil {
			t.Fatal(err)
		}
		outerSentinel := filepath.Join(bkB, ".drive")
		if err := os.WriteFile(outerSentinel, []byte("outer-pool-marker"), 0600); err != nil {
			t.Fatal(err)
		}
		rB, err := os.OpenRoot(bkB)
		if err != nil {
			t.Fatal(err)
		}
		defer rB.Close()
		bulk = rB
		if p, ok := catchProblem(func() {
			runStartupBootstrap(stB)
		}); !ok || p.status != 409 || p.code != "pool_dir_exists" {
			t.Fatalf("fresh DB over BULK_DIR/.drive must fail 409 pool_dir_exists, got ok=%v problem=%+v", ok, p)
		}
		if _, err := os.Stat(filepath.Join(bkB, "default")); !os.IsNotExist(err) {
			t.Fatalf("nested default/ must NOT be created inside BULK_DIR/.drive, err=%v", err)
		}
		if got, err := os.ReadFile(outerSentinel); err != nil || string(got) != "outer-pool-marker" {
			t.Fatalf("existing outer .drive must stay untouched, err=%v got=%q", err, string(got))
		}
		if _, err := os.Stat(filepath.Join(stB, "master.key")); !os.IsNotExist(err) {
			t.Fatalf("failed bootstrap over BULK_DIR/.drive must roll back newly created master.key, err=%v", err)
		}
	})

	// 3. Existing initialized DB missing pools.id='default' row must refuse to recreate default/ on empty BULK_DIR.
	d.rows("create database restart_missing_default_row")
	t.Run("existing_db_missing_default_row", func(t *testing.T) {
		t.Setenv("DRIVE_PG_DATABASE", "restart_missing_default_row")
		savedBulk, savedBox, savedTok := bulk, box, token
		defer func() {
			clearObservedDefaultMount()
			bulk, box, token = savedBulk, savedBox, savedTok
		}()
		st := filepath.Join(root, "miss-def-state")
		bkInit := filepath.Join(root, "miss-def-bulk-init")
		bkEmpty := filepath.Join(root, "miss-def-bulk-empty")
		for _, p := range []string{st, bkInit, bkEmpty} {
			if err := os.MkdirAll(p, 0700); err != nil {
				t.Fatal(err)
			}
		}
		rInit, err := os.OpenRoot(bkInit)
		if err != nil {
			t.Fatal(err)
		}
		defer rInit.Close()
		bulk = rInit
		runStartupBootstrap(st)
		clearObservedDefaultMount()

		d2 := connect()
		d2.rows("delete from pools where id='default'")
		d2.close()

		rEmpty, err := os.OpenRoot(bkEmpty)
		if err != nil {
			t.Fatal(err)
		}
		defer rEmpty.Close()
		bulk = rEmpty
		if p, ok := catchProblem(func() {
			runStartupBootstrap(st)
		}); !ok || p.status != 503 || p.code != "storage" {
			t.Fatalf("initialized DB missing default pool row must fail 503 storage, got ok=%v problem=%+v", ok, p)
		}
		ents, err := os.ReadDir(bkEmpty)
		if err != nil || len(ents) != 0 {
			t.Fatalf("empty parent BULK_DIR must remain untouched on restart failure: err=%v ents=%v", err, ents)
		}
	})

	// 4. Startup observation protects default, active separate_fs, and readonly separate_fs immediately after restart
	// even BEFORE any HTTP request arrives, while keeping legal same_fs_as_bulk working.
	const (
		hdd2     = "rm-hdd2"
		hdd3RO   = "rm-hdd3-ro"
		sameDisk = "rm-same"
	)
	d.addPool(hdd2, "Restart HDD2", 0, 1)
	d.addPool(hdd3RO, "Restart HDD3 RO", 0, 1)
	d.rows("update pools set status='readonly' where id=$1", hdd3RO)
	d.addPool(sameDisk, "Restart Same Disk", 0, 1)
	t.Cleanup(func() {
		clearObservedSeparateMount(hdd2)
		clearObservedSeparateMount(hdd3RO)
		clearObservedSeparateMount(sameDisk)
	})

	bulkDev, defDev, hdd2Dev, hdd3Dev, sameDev := uint64(101), uint64(202), uint64(303), uint64(404), uint64(101)
	statPoolFS = func(path string) (fsStats, error) {
		switch filepath.Base(path) {
		case "default":
			return fsStats{dev: defDev, free: 500 << 20, rawWritable: 400 << 20}, nil
		case hdd2:
			return fsStats{dev: hdd2Dev, free: 500 << 20, rawWritable: 400 << 20}, nil
		case hdd3RO:
			return fsStats{dev: hdd3Dev, free: 500 << 20, rawWritable: 400 << 20}, nil
		case sameDisk:
			return fsStats{dev: sameDev, free: 500 << 20, rawWritable: 400 << 20}, nil
		default:
			return fsStats{dev: bulkDev, free: 500 << 20, rawWritable: 400 << 20}, nil
		}
	}
	clearObservedDefaultMount()
	clearObservedSeparateMount(hdd2)
	clearObservedSeparateMount(hdd3RO)
	clearObservedSeparateMount(sameDisk)
	d.observeLocalPoolsAtStartup()

	// Drop hdd2 & hdd3RO back to parent dev=101 immediately (with stale .drive still present) BEFORE any HTTP call.
	hdd2Dev = 101
	hdd3Dev = 101
	if pr := callDrive("POST", "/api/v1/admin/pools/"+hdd2+"/probe", superCookie, nil, nil); pr.Code != 503 || !strings.Contains(pr.Body.String(), `"mount"`) {
		t.Fatalf("hdd2 unmounted immediately after startup must fail 503 mount on probe, got %d %s", pr.Code, pr.Body.String())
	}
	// cleanStaging must also honor mount_lost and leave staging file + DB ledger intact.
	stageBlob := "stage-guard-blob"
	stagePath := filepath.Join(bulkRoot, hdd2, stageBlob)
	if err := os.WriteFile(stagePath, []byte("keep-staged"), 0600); err != nil {
		t.Fatal(err)
	}
	d.rows("insert into packed_staging(pool,blob) values($1,$2)", hdd2, stageBlob)
	d.cleanStaging()
	if _, err := os.Stat(stagePath); err != nil {
		t.Fatalf("cleanStaging must skip mount_lost pool, stat err=%v", err)
	}
	if d.one("select blob from packed_staging where pool=$1 and blob=$2", hdd2, stageBlob) == nil {
		t.Fatal("cleanStaging must retain packed_staging row for mount_lost pool")
	}
	d.rows("delete from packed_staging where pool=$1 and blob=$2", hdd2, stageBlob)
	_ = os.Remove(stagePath)

	// Readonly hdd3RO unmounted immediately after startup must fail readonly->active activation 503 mount.
	if act := callDrive("PATCH", "/api/v1/admin/pools/"+hdd3RO, superCookie, strings.NewReader(`{"status":"active"}`), map[string]string{"Content-Type": "application/json"}); act.Code != 503 || !strings.Contains(act.Body.String(), `"mount"`) {
		t.Fatalf("readonly hdd3RO unmounted after startup must fail activation 503 mount, got %d %s", act.Code, act.Body.String())
	}
	if st := d.one("select status from pools where id=$1", hdd3RO).s("status"); st != "readonly" {
		t.Fatalf("failed activation must keep hdd3RO readonly, got %q", st)
	}

	// Legal same-disk pool (same_fs_as_bulk) remains writable while hdd2/hdd3RO are mount_lost.
	poolSnap := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	if it := findPoolItem(t, poolSnap, sameDisk); it.s("mountStatus") != "same_fs_as_bulk" || !it.b("canWrite") {
		t.Fatalf("legal same-disk pool must remain writable same_fs_as_bulk: %v", it)
	}

	// STO-05: default pool device change after startup (even with stale .drive) triggers 503 mount.
	defDev = 101
	defLost := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	if it := findPoolItem(t, defLost, "default"); it.s("mountStatus") != "mount_lost" || it.s("effectiveStatus") != "unavailable" || it.s("unavailableReason") != "mount" {
		t.Fatalf("default device change must mark mount_lost/unavailable/mount: %v", it)
	}
	if upDefLost := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "32",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "def-lost.bin"}),
	}); upDefLost.Code != 503 || !strings.Contains(upDefLost.Body.String(), `"mount"`) {
		t.Fatalf("upload when default device changed must fail 503 mount, got %d %s", upDefLost.Code, upDefLost.Body.String())
	}
	defDev = 202
	clearObservedDefaultMount()

	// 5. Missing/mismatched default pool on installed-instance restart: startup bootstrap, uploads, background workers
	// (cleanStaging, runJob, collectGarbage, pruneMediaCacheIfWritable, runOneTranscodeJob), POST /admin/pools,
	// ensureDefaultDerivativesDir, disk bench, and asset deletions MUST NOT recreate default/.drive or mutate parent disk.
	profiles = map[string]profile{
		"wd-miss": {Driver: "webdav", URL: "https://127.0.0.1:8460/miss", User: "u", Secret: "s", Approved: true},
	}
	remoteCalls := 0
	remoteExec = func(p profile, op, key string, src *os.File, dst io.Writer) (string, int) {
		remoteCalls++
		return "200", 0
	}
	// Seed one live file on healthy sameDisk so background migrate & transcode jobs target default after restart.
	if pinSame := callDrive("PATCH", "/api/v1/admin/users/rm-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, sameDisk)), map[string]string{"Content-Type": "application/json"}); pinSame.Code != 200 {
		t.Fatalf("pin rm-u to sameDisk: %d %s", pinSame.Code, pinSame.Body.String())
	}
	srcBody, srcCT := multipartBody(t, "", "clip.mp4", []byte("synthetic-video-payload"))
	srcUp := callDrive("POST", "/api/v1/files", userCookie, srcBody, map[string]string{"Content-Type": srcCT})
	if srcUp.Code != 200 {
		t.Fatalf("seed file on sameDisk: %d %s", srcUp.Code, srcUp.Body.String())
	}
	srcFileID := decodeJSON(t, srcUp).s("id")
	srcRow := d.one("select id,pool,blob,hash from tree where id=$1", srcFileID)
	stateDir := filepath.Join(root, "postgres", "state")
	defDir := filepath.Join(bulkRoot, "default")
	savedDefDir := filepath.Join(root, "saved-default-missing-test")
	if err := os.Rename(defDir, savedDefDir); err != nil {
		t.Fatal(err)
	}
	restoredDef := false
	defer func() {
		if !restoredDef {
			_ = os.RemoveAll(defDir)
			_ = os.Rename(savedDefDir, defDir)
		}
	}()
	entsBefore, err := os.ReadDir(bulkRoot)
	if err != nil {
		t.Fatal(err)
	}
	// 5a. Installed-instance restart with default/ completely missing must NOT recreate default/ or .drive.
	runStartupBootstrap(stateDir)
	if _, err := os.Stat(defDir); !os.IsNotExist(err) {
		t.Fatalf("installed-instance restart with missing default/ must NOT recreate default/: err=%v", err)
	}
	upMissBody, upMissCT := multipartBody(t, "", "miss-def.txt", []byte("must-not-write"))
	if r := callDrive("POST", "/api/v1/files", userCookie, upMissBody, map[string]string{"Content-Type": upMissCT}); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
		t.Fatalf("upload while default missing expected 503 offline, got %d %s", r.Code, r.Body.String())
	}
	// Background workers (migrate -> default, transcode -> default/derivatives, cleanStaging, collectGarbage, pruneMediaCacheIfWritable)
	// must all fail/skip cleanly without recreating default/ or writing to parent BULK_DIR.
	d.rows("insert into jobs(id,kind,source,target,status,tracked) values('rm-mig-def','migrate',$1,'default','queued',true)", sameDisk)
	d.rows("BEGIN")
	d.runJob()
	d.rows("COMMIT")
	if st := d.one("select status from jobs where id='rm-mig-def'").s("status"); st != "failed" {
		t.Fatalf("background migrate targeting missing default expected failed, got %q", st)
	}
	origMediaVals := d.one("select vals::text v from settings where section='media'").s("v")
	d.rows("update settings set vals=jsonb_set(vals,'{transcode}','true'::jsonb,true) where section='media'")
	mediaCfg := d.settings("media")
	tcJobID := videoJobID("rm-u", digest(srcRow.s("hash")+"transcode"+mediaCfg.s("height")))
	d.rows("insert into jobs(id,kind,source,target,status) values($1,'transcode',$2,'rm-u','queued')", tcJobID, srcRow.s("blob"))
	if !runOneTranscodeJob(d) {
		t.Fatal("expected runOneTranscodeJob to claim queued transcode job")
	}
	tcRow := d.one("select status,error from jobs where id=$1", tcJobID)
	if tcRow == nil || tcRow.s("status") != "failed" || !strings.Contains(tcRow.s("error"), "不可用") {
		t.Fatalf("background transcode with missing default expected failed unavailable, got %v", tcRow)
	}
	d.rows("update settings set vals=$1::jsonb where section='media'", origMediaVals)
	d.rows("delete from jobs where id in ('rm-mig-def',$1)", tcJobID)
	d.cleanStaging()
	d.collectGarbage()
	d.pruneMediaCacheIfWritable()
	if r := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"NoMiswriteLocal","driver":"local","budget":0,"weight":1}`), map[string]string{"Content-Type": "application/json"}); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
		t.Fatalf("POST /admin/pools local while default missing must fail 503 offline, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"NoMiswriteRemote","driver":"profile-wd-miss","budget":1048576,"weight":1}`), map[string]string{"Content-Type": "application/json"}); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
		t.Fatalf("POST /admin/pools remote while default missing must fail 503 offline, got %d %s", r.Code, r.Body.String())
	}
	if remoteCalls != 0 {
		t.Fatalf("remote probe must not run while default is offline, calls=%d", remoteCalls)
	}
	if p, ok := catchProblem(func() {
		ensureDefaultDerivativesDir()
	}); !ok || p.status != 503 {
		t.Fatalf("ensureDefaultDerivativesDir while default missing must fail 503, got ok=%v problem=%+v", ok, p)
	}
	if _, err := os.Stat(defDir); !os.IsNotExist(err) {
		t.Fatalf("default/ must NEVER be recreated when missing, stat err=%v", err)
	}
	if benchRes, benchErr := executeDiskBenchTarget(t.Context(), benchTargetInfo{
		Target:         "bulk",
		Ready:          true,
		dir:            bulkRoot,
		expectedDev:    202,
		expectedMarker: "expected-default-marker",
	}, "missing-def-bench", nil); benchErr == nil || benchRes.Reason != "sentinel_mismatch" {
		t.Fatalf("async bulk disk bench while default missing must fail sentinel_mismatch without writing .bench: res=%+v err=%v", benchRes, benchErr)
	}
	if _, err := os.Stat(filepath.Join(bulkRoot, ".bench")); !os.IsNotExist(err) {
		t.Fatalf("async bulk disk bench while default missing must NEVER create .bench on parent BULK_DIR, err=%v", err)
	}
	entsAfter, err := os.ReadDir(bulkRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entsAfter) != len(entsBefore) {
		t.Fatalf("missing-default operations leaked entries onto parent BULK_DIR: before=%d after=%d", len(entsBefore), len(entsAfter))
	}

	// 5b. Installed-instance restart with mismatched default/.drive on parent disk:
	// startup bootstrap, background GC/staging/cache prune, and avatar/logo/user deletions must preserve parent files untouched.
	for _, sub := range []string{"avatars", "brand", "derivatives"} {
		if err := os.MkdirAll(filepath.Join(defDir, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	wrongSentinel := filepath.Join(defDir, ".drive")
	decoyUserAv := filepath.Join(defDir, "avatars", "rmuserav01.png")
	decoyDelAv := filepath.Join(defDir, "avatars", "rmdelav01.png")
	decoyLogo := filepath.Join(defDir, "brand", "rmlogo0001-256.png")
	decoyCache := filepath.Join(defDir, "derivatives", strings.Repeat("b", 64)+".pdf")
	decoyBlob := filepath.Join(defDir, "parent-keep.dat")
	for p, content := range map[string]string{
		wrongSentinel: "mismatched-parent-default-sentinel",
		decoyUserAv:   "keep-parent-user-avatar",
		decoyDelAv:    "keep-parent-deleted-user-avatar",
		decoyLogo:     "keep-parent-logo",
		decoyCache:    "%PDF-1.4\nparent-keep",
		decoyBlob:     "keep-parent-blob",
	} {
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	d.rows("update users set avatar_id='rmuserav01' where id='rm-u'")
	d.rows("insert into users(id,username,display_name,password,role,quota,avatar_id) values('rm-del-av','rm-del-av','rm-del-av','invalid','user',1048576,'rmdelav01')")
	d.rows("insert into site_assets(kind,asset_id,updated) values('logo','rmlogo0001',now()) on conflict(kind) do update set asset_id='rmlogo0001',updated=now()")
	d.rows("update sessions set renewed=now() where uid='rm-sup'")
	d.rows("insert into packed_staging(pool,blob) values('default','parent-keep.dat')")
	d.rows("insert into garbage(pool,object,eligible) values('default','parent-keep.dat',now()-interval '1 minute')")

	runStartupBootstrap(stateDir)
	d.cleanStaging()
	d.collectGarbage()
	d.pruneMediaCacheIfWritable()
	if r := callDrive("DELETE", "/api/v1/me/avatar", userCookie, nil, nil); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
		t.Fatalf("DELETE /me/avatar with mismatched default/.drive expected 503 offline, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/admin/users/rm-u/avatar", superCookie, nil, nil); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
		t.Fatalf("DELETE /admin/users/rm-u/avatar with mismatched default/.drive expected 503 offline, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/admin/site/logo", superCookie, nil, nil); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
		t.Fatalf("DELETE /admin/site/logo with mismatched default/.drive expected 503 offline, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/admin/users/rm-del-av", superCookie, nil, nil); r.Code != 204 {
		t.Fatalf("DELETE /admin/users/rm-del-av expected 204, got %d %s", r.Code, r.Body.String())
	}
	for p, want := range map[string]string{
		wrongSentinel: "mismatched-parent-default-sentinel",
		decoyUserAv:   "keep-parent-user-avatar",
		decoyDelAv:    "keep-parent-deleted-user-avatar",
		decoyLogo:     "keep-parent-logo",
		decoyCache:    "%PDF-1.4\nparent-keep",
		decoyBlob:     "keep-parent-blob",
	} {
		if got, err := os.ReadFile(p); err != nil || string(got) != want {
			t.Fatalf("mismatched parent default file %s must stay untouched: err=%v got=%q", filepath.Base(p), err, string(got))
		}
	}
	if d.one("select avatar_id from users where id='rm-u'").s("avatar_id") != "rmuserav01" ||
		d.one("select asset_id from site_assets where kind='logo'").s("asset_id") != "rmlogo0001" {
		t.Fatal("rejected avatar/logo deletion on offline default must preserve DB refs")
	}
	d.rows("update users set avatar_id='' where id='rm-u'")
	d.rows("delete from site_assets where kind='logo'")
	d.rows("delete from packed_staging where pool='default' and blob='parent-keep.dat'")
	d.rows("delete from garbage where pool='default' and object='parent-keep.dat'")
	if err := os.RemoveAll(defDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(savedDefDir, defDir); err != nil {
		t.Fatal(err)
	}
	restoredDef = true
	clearObservedDefaultMount()

	// 6. Readonly default pool: materialize (packed file), media/cache/clear, and POST /admin/pools MUST refuse writes/deletes
	// while normal downloads remain allowed (POOL-09).
	if pin := callDrive("PATCH", "/api/v1/admin/users/rm-u", superCookie, strings.NewReader(`{"poolId":"default"}`), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("pin rm-u to default: %d %s", pin.Code, pin.Body.String())
	}
	packedPayload := []byte("readonly-default-packed-content-check")
	body, ct := multipartBody(t, "", "packed.txt", packedPayload)
	up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
	if up.Code != 200 {
		t.Fatalf("upload packed file to default: %d %s", up.Code, up.Body.String())
	}
	fileID := decodeJSON(t, up).s("id")
	treeRow := d.one("select id,pool,blob,hash,size from tree where id=$1", fileID)
	if d.one("select blob from pack_entries where pool='default' and blob=$1", treeRow.s("blob")) == nil {
		t.Fatalf("expected small upload packed into default pack_entries: %v", treeRow)
	}
	derivDir := ensureDefaultDerivativesDir()
	keepCache := filepath.Join(derivDir, strings.Repeat("a", 64)+".pdf")
	if err := os.WriteFile(keepCache, []byte("%PDF-1.4\n"), 0600); err != nil {
		t.Fatal(err)
	}

	d.rows("update pools set status='readonly' where id='default'")
	defer d.rows("update pools set status='active' where id='default'")

	if p, ok := catchProblem(func() {
		_, cleanup := d.materialize(treeRow)
		cleanup()
	}); !ok || p.status != 503 || p.code != "readonly" {
		t.Fatalf("materialize packed file on readonly default must fail 503 readonly, got ok=%v problem=%+v", ok, p)
	}
	if clr := callDrive("POST", "/api/v1/admin/media/cache/clear", superCookie, strings.NewReader(`{"category":"office"}`), map[string]string{"Content-Type": "application/json"}); clr.Code != 503 || !strings.Contains(clr.Body.String(), `"readonly"`) {
		t.Fatalf("media/cache/clear on readonly default must fail 503 readonly, got %d %s", clr.Code, clr.Body.String())
	}
	if _, err := os.Stat(keepCache); err != nil {
		t.Fatalf("readonly default must preserve existing cache file, err=%v", err)
	}
	if mkRO := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"BlockedOnReadonlyDefault","driver":"local","budget":0,"weight":1}`), map[string]string{"Content-Type": "application/json"}); mkRO.Code != 503 || !strings.Contains(mkRO.Body.String(), `"readonly"`) {
		t.Fatalf("POST /admin/pools on readonly default must fail 503 readonly, got %d %s", mkRO.Code, mkRO.Body.String())
	}
	if dl := callDrive("GET", "/api/v1/files/"+fileID+"/download", userCookie, nil, nil); dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), packedPayload) {
		t.Fatalf("download from readonly default must remain allowed, got %d len=%d", dl.Code, dl.Body.Len())
	}
}

func TestMultiPoolSnapshotRestoreRollbackAndRetry(t *testing.T) {
	root, d := setupDriveFixture(t)
	superCookie := seedUserSession(d, "sr-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "sr-u", "user", 64<<20)
	srcStateDir := filepath.Join(root, "postgres", "state")
	keyBytes, err := os.ReadFile(filepath.Join(srcStateDir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(root, "snap-rollback-backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_STATE", srcStateDir)
	t.Setenv("DRIVE_BACKUP", backupDir)

	// 1. Build a multi-pool source instance (default + second local pool + avatar + site logo + audit rows) and capture snapshot.
	defPayload := []byte("restore-rollback-default-pool-file")
	b1, ct1 := multipartBody(t, "", "def.txt", defPayload)
	up1 := callDrive("POST", "/api/v1/files", superCookie, b1, map[string]string{"Content-Type": ct1})
	if up1.Code != 200 {
		t.Fatalf("upload def.txt: %d %s", up1.Code, up1.Body.String())
	}
	defBlob := d.one("select blob,hash from tree where id=$1", decodeJSON(t, up1).s("id"))

	mkP2 := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"HDD2 Snap","driver":"local","budget":0,"weight":1}`), map[string]string{"Content-Type": "application/json"})
	if mkP2.Code != 200 {
		t.Fatalf("create pool2: %d %s", mkP2.Code, mkP2.Body.String())
	}
	pool2ID := decodeJSON(t, mkP2).s("id")
	if pin := callDrive("PATCH", "/api/v1/admin/users/sr-u", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, pool2ID)), map[string]string{"Content-Type": "application/json"}); pin.Code != 200 {
		t.Fatalf("pin sr-u to pool2: %d %s", pin.Code, pin.Body.String())
	}
	p2Payload := bytes.Repeat([]byte("RESTORE-ROLLBACK-HDD2-"), 64)
	b2, ct2 := multipartBody(t, "", "hdd2.bin", p2Payload)
	up2 := callDrive("POST", "/api/v1/files", userCookie, b2, map[string]string{"Content-Type": ct2})
	if up2.Code != 200 {
		t.Fatalf("upload hdd2.bin: %d %s", up2.Code, up2.Body.String())
	}
	p2Blob := d.one("select pool,blob,hash from tree where id=$1", decodeJSON(t, up2).s("id"))
	if p2Blob.s("pool") != pool2ID {
		t.Fatalf("expected hdd2.bin on %s, got %v", pool2ID, p2Blob)
	}

	avBuf, avCT := makeAssetMultipart(t, "file", "av.png", makePNGWithText(t, 32, 32, ""))
	if r := callDrive("PUT", "/api/v1/me/avatar", superCookie, avBuf, map[string]string{"Content-Type": avCT}); r.Code != 200 {
		t.Fatalf("upload avatar: %d %s", r.Code, r.Body.String())
	}
	avatarID := d.one("select avatar_id from users where id='sr-sup'").s("avatar_id")
	logoBuf, logoCT := makeAssetMultipart(t, "file", "logo.png", makePNGWithText(t, 64, 64, ""))
	if r := callDrive("PUT", "/api/v1/admin/site/logo", superCookie, logoBuf, map[string]string{"Content-Type": logoCT}); r.Code != 200 {
		t.Fatalf("upload site logo: %d %s", r.Code, r.Body.String())
	}
	logoID := d.one("select asset_id from site_assets where kind='logo'").s("asset_id")
	srcAuditCount := d.one("select count(*) n from audit").n("n")
	if srcAuditCount < 1 {
		t.Fatal("expected at least 1 audit row in source snapshot")
	}

	d.rows("BEGIN ISOLATION LEVEL REPEATABLE READ")
	d.snapshot("snapmp")
	d.rows("COMMIT")

	// 2. Startup compatibility: dr verify / dr restore MUST fail when DRIVE_STATE/master.key is missing, without generating key.
	missingKeyDir := filepath.Join(root, "dr-missing-key-state")
	if err := os.MkdirAll(missingKeyDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"verify", "restore"} {
		if p, ok := catchProblem(func() {
			requireExistingMasterKeyForDR(missingKeyDir, []string{"dr", op, "snapmp", "--yes"})
		}); !ok || p.status != 503 || p.code != "storage" {
			t.Fatalf("dr %s without master.key must fail 503 storage, got ok=%v problem=%+v", op, ok, p)
		}
		if _, err := os.Stat(filepath.Join(missingKeyDir, "master.key")); !os.IsNotExist(err) {
			t.Fatalf("dr %s without master.key must never create master.key, err=%v", op, err)
		}
	}

	// 3. Prepare fresh target instance via real runStartupBootstrap with pre-placed master.key.
	d.rows("create database snap_rollback_dst")
	t.Run("verify_then_failed_restore_rollback_and_retry", func(t *testing.T) {
		savedBulk, savedBox, savedTok, savedHook := bulk, box, token, beforeMaintenanceCommit
		defer func() {
			clearObservedDefaultMount()
			bulk, box, token, beforeMaintenanceCommit = savedBulk, savedBox, savedTok, savedHook
		}()
		dstState := filepath.Join(root, "sr-dst-state")
		dstBulkDir := filepath.Join(root, "sr-dst-bulk")
		for _, p := range []string{dstState, dstBulkDir} {
			if err := os.MkdirAll(p, 0700); err != nil {
				t.Fatal(err)
			}
		}
		dstKeyPath := filepath.Join(dstState, "master.key")
		if err := os.WriteFile(dstKeyPath, keyBytes, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dstKeyPath, 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DRIVE_PG_DATABASE", "snap_rollback_dst")
		t.Setenv("DRIVE_STATE", dstState)
		dstBulkRoot, err := os.OpenRoot(dstBulkDir)
		if err != nil {
			t.Fatal(err)
		}
		defer dstBulkRoot.Close()
		bulk = dstBulkRoot

		requireExistingMasterKeyForDR(dstState, []string{"dr", "verify", "snapmp", "--yes"})
		runStartupBootstrap(dstState)
		dstDefaultDir := filepath.Join(dstBulkDir, "default")
		dstSentinelPath := filepath.Join(dstDefaultDir, ".drive")
		dstSentinelOrig, err := os.ReadFile(dstSentinelPath)
		if err != nil {
			t.Fatal(err)
		}

		// Step A: Official pre-restore `dr verify --yes` commits console dr-verify audit (id=1).
		maintenance([]string{"dr", "verify", "snapmp", "--yes"})
		dDst := connect()
		defer dDst.close()
		if n := dDst.one("select count(*) n from audit where actor='console' and action='dr-verify'").n("n"); n != 1 {
			t.Fatalf("expected 1 pre-restore dr-verify audit row, got %d", n)
		}

		// Step B: Non-empty guard rejects non-dr-verify DB residue (e.g. pages row) with 409 nonempty.
		dDst.rows("insert into pages(slug,title,body) values('about','T','B')")
		if p, ok := catchProblem(func() {
			maintenance([]string{"dr", "restore", "snapmp", "--yes"})
		}); !ok || p.status != 409 || p.code != "nonempty" {
			t.Fatalf("expected 409 nonempty when pages table has rows, got ok=%v problem=%+v", ok, p)
		}
		dDst.rows("delete from pages where slug='about'")

		// Step C: Pre-existing default/avatars dir + unrelated file MUST be preserved across failed restore,
		// while newly created files & newly created default/brand dir MUST be rolled back cleanly on post-install/commit failure.
		preAvDir := filepath.Join(dstDefaultDir, "avatars")
		if err := os.Mkdir(preAvDir, 0700); err != nil {
			t.Fatal(err)
		}
		keepFile := filepath.Join(preAvDir, "keep.txt")
		if err := os.WriteFile(keepFile, []byte("preserve-preexisting"), 0600); err != nil {
			t.Fatal(err)
		}

		// Step C1: Non-directory file obstructing default/brand fails 503 storage without deleting the file, rolling back installed blobs & avatar.
		obstructBrand := filepath.Join(dstDefaultDir, "brand")
		if err := os.WriteFile(obstructBrand, []byte("existing-non-dir"), 0600); err != nil {
			t.Fatal(err)
		}
		if p, ok := catchProblem(func() {
			maintenance([]string{"dr", "restore", "snapmp", "--yes"})
		}); !ok || p.status != 503 || p.code != "storage" {
			t.Fatalf("obstructing regular file at default/brand must fail 503 storage, got ok=%v problem=%+v", ok, p)
		}
		if b, err := os.ReadFile(obstructBrand); err != nil || string(b) != "existing-non-dir" {
			t.Fatalf("obstructing file at default/brand must stay untouched, err=%v got=%q", err, string(b))
		}
		for _, shouldBeGone := range []string{
			filepath.Join(dstDefaultDir, defBlob.s("blob")),
			filepath.Join(dstDefaultDir, p2Blob.s("blob")),
			filepath.Join(preAvDir, avatarID+".png"),
		} {
			if _, err := os.Stat(shouldBeGone); !os.IsNotExist(err) {
				t.Fatalf("failed restore leaked newly installed file %s, err=%v", shouldBeGone, err)
			}
		}
		if err := os.Remove(obstructBrand); err != nil {
			t.Fatal(err)
		}

		// Step C2: Inject failure right before COMMIT (after restoreSnapshotWithRollback + c.audit finished!).
		beforeMaintenanceCommit = func() {
			fail(503, "database", "simulated commit failure")
		}
		if p, ok := catchProblem(func() {
			maintenance([]string{"dr", "restore", "snapmp", "--yes"})
		}); !ok || p.status != 503 || p.code != "database" {
			t.Fatalf("simulated commit failure must propagate 503 database, got ok=%v problem=%+v", ok, p)
		}
		beforeMaintenanceCommit = nil

		// Verify DB rolled back completely (still empty except pre-restore dr-verify audit).
		if dDst.one("select id from users limit 1") != nil || dDst.one("select id from blobs limit 1") != nil || dDst.one("select kind from site_assets limit 1") != nil {
			t.Fatal("commit failure must roll back all restored DB metadata")
		}
		if n := dDst.one("select count(*) n from audit where actor='console' and action='dr-verify'").n("n"); n != 1 {
			t.Fatalf("commit failure must preserve pre-restore dr-verify audit row, got %d", n)
		}
		// Verify disk rollback cleaned ALL newly installed blobs, avatar, and newly created default/brand dir,
		// while preserving default/.drive and pre-existing default/avatars/keep.txt.
		for _, shouldBeGone := range []string{
			filepath.Join(dstDefaultDir, defBlob.s("blob")),
			filepath.Join(dstDefaultDir, p2Blob.s("blob")),
			filepath.Join(preAvDir, avatarID+".png"),
			filepath.Join(dstDefaultDir, "brand"),
		} {
			if _, err := os.Stat(shouldBeGone); !os.IsNotExist(err) {
				t.Fatalf("commit-time rollback left newly created path %s behind, err=%v", shouldBeGone, err)
			}
		}
		if b, err := os.ReadFile(keepFile); err != nil || string(b) != "preserve-preexisting" {
			t.Fatalf("pre-existing avatars/keep.txt must remain intact after commit rollback, err=%v got=%q", err, string(b))
		}
		if s, err := os.ReadFile(dstSentinelPath); err != nil || !bytes.Equal(s, dstSentinelOrig) {
			t.Fatalf("default/.drive sentinel altered after commit rollback, err=%v", err)
		}
		ents, err := os.ReadDir(dstDefaultDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, ent := range ents {
			if strings.HasPrefix(ent.Name(), ".restore-") || strings.HasPrefix(ent.Name(), ".install-") {
				t.Fatalf("leftover temp entry after commit rollback: %s", ent.Name())
			}
		}

		// Step D: Re-run startup bootstrap (simulating process restart on retry) + retry `dr restore --yes` -> MUST succeed cleanly!
		runStartupBootstrap(dstState)
		if s, err := os.ReadFile(dstSentinelPath); err != nil || !bytes.Equal(s, dstSentinelOrig) {
			t.Fatalf("retry runStartupBootstrap must preserve existing default/.drive sentinel, err=%v", err)
		}
		maintenance([]string{"dr", "restore", "snapmp", "--yes"})

		// Verify restored multi-pool blobs collapsed to default, assets present, pre-existing keep.txt intact,
		// source audits + pre-restore dr-verify + dr-restore all preserved without PK collision, and fsck --pool default passes.
		if !dDst.verifyBlob("default", defBlob.s("blob"), defBlob.s("hash"), int64(len(defPayload))) {
			t.Fatal("restored default blob failed verifyBlob")
		}
		if !dDst.verifyBlob("default", p2Blob.s("blob"), p2Blob.s("hash"), int64(len(p2Payload))) {
			t.Fatal("restored hdd2 blob failed verifyBlob on default pool")
		}
		if _, err := os.Stat(filepath.Join(preAvDir, avatarID+".png")); err != nil {
			t.Fatalf("restored avatar missing after retry: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dstDefaultDir, "brand", fmt.Sprintf("%s-256.png", logoID))); err != nil {
			t.Fatalf("restored brand logo missing after retry: %v", err)
		}
		if b, err := os.ReadFile(keepFile); err != nil || string(b) != "preserve-preexisting" {
			t.Fatalf("pre-existing avatars/keep.txt disturbed after retry: err=%v got=%q", err, string(b))
		}
		if gotAud := dDst.one("select count(*) n from audit").n("n"); gotAud != srcAuditCount+2 {
			t.Fatalf("expected restored audit count=%d (source %d + dr-verify + dr-restore), got %d", srcAuditCount+2, srcAuditCount, gotAud)
		}
		if p, ok := catchProblem(func() {
			fsckReadOnlyCLI(dstState, []string{"--pool", "default"})
		}); ok {
			t.Fatalf("fsck --pool default after retried restore must succeed, got %+v", p)
		}
	})
}

func TestRestoreCommitOutcomeClassificationAndUncertainPreservation(t *testing.T) {
	// 1. Verify 4-state commit result classification matrix.
	for _, tc := range []struct {
		name           string
		connOK, txIdle bool
		cmdOK          bool
		cmdTag, state  string
		want           txCommitOutcome
	}{
		{"confirmed_commit", true, true, true, "COMMIT", "", txCommitConfirmed},
		{"command_ok_rollback_tag", true, true, true, "ROLLBACK", "", txCommitRolledBack},
		{"definite_sql_rollback_23503", true, true, false, "", "23503", txCommitRolledBack},
		{"definite_sql_rollback_23505", true, true, false, "", "23505", txCommitRolledBack},
		{"definite_sql_rollback_23P01", true, true, false, "", "23P01", txCommitRolledBack},
		{"definite_sql_rollback_40001", true, true, false, "", "40001", txCommitRolledBack},
		{"definite_sql_rollback_40P01", true, true, false, "", "40P01", txCommitRolledBack},
		{"sqlstate_40003_completion_unknown_uncertain", true, true, false, "", "40003", txCommitUncertain},
		{"connection_bad_uncertain", false, false, false, "", "", txCommitUncertain},
		{"sqlstate_08006_uncertain", true, true, false, "", "08006", txCommitUncertain},
		{"sqlstate_53100_disk_full_uncertain", true, true, false, "", "53100", txCommitUncertain},
		{"sqlstate_57P01_uncertain", true, true, false, "", "57P01", txCommitUncertain},
		{"sqlstate_57014_timeout_uncertain", true, true, false, "", "57014", txCommitUncertain},
		{"sqlstate_58030_io_error_uncertain", true, true, false, "", "58030", txCommitUncertain},
		{"sqlstate_XX000_uncertain", true, true, false, "", "XX000", txCommitUncertain},
		{"unlisted_sqlstate_55000_uncertain", true, true, false, "", "55000", txCommitUncertain},
		{"non_idle_cmd_ok_uncertain", true, false, true, "COMMIT", "", txCommitUncertain},
		{"non_idle_tx_uncertain", true, false, false, "", "23505", txCommitUncertain},
		{"empty_sqlstate_uncertain", true, true, false, "", "", txCommitUncertain},
	} {
		if got := classifyCommitResult(tc.connOK, tc.txIdle, tc.cmdOK, tc.cmdTag, tc.state); got != tc.want {
			t.Fatalf("%s: classifyCommitResult got %d want %d", tc.name, got, tc.want)
		}
	}

	root, d := setupDriveFixture(t)
	superCookie := seedUserSession(d, "cu-sup", "superadmin", 64<<20)
	srcStateDir := filepath.Join(root, "postgres", "state")
	keyBytes, err := os.ReadFile(filepath.Join(srcStateDir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(root, "commit-uncertain-backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_STATE", srcStateDir)
	t.Setenv("DRIVE_BACKUP", backupDir)

	payload := []byte("commit-uncertain-must-preserve-this-blob")
	body, ct := multipartBody(t, "", "keep.bin", payload)
	up := callDrive("POST", "/api/v1/files", superCookie, body, map[string]string{"Content-Type": ct})
	if up.Code != 200 {
		t.Fatalf("upload keep.bin: %d %s", up.Code, up.Body.String())
	}
	blobRow := d.one("select blob,hash from tree where id=$1", decodeJSON(t, up).s("id"))
	avBuf, avCT := makeAssetMultipart(t, "file", "av.png", makePNGWithText(t, 32, 32, ""))
	if r := callDrive("PUT", "/api/v1/me/avatar", superCookie, avBuf, map[string]string{"Content-Type": avCT}); r.Code != 200 {
		t.Fatalf("upload avatar: %d %s", r.Code, r.Body.String())
	}
	avatarID := d.one("select avatar_id from users where id='cu-sup'").s("avatar_id")

	d.rows("BEGIN ISOLATION LEVEL REPEATABLE READ")
	d.snapshot("snapcu")
	d.rows("COMMIT")

	prepTarget := func(t *testing.T, dbName string) (string, string, *os.Root) {
		t.Helper()
		d.rows("create database " + dbName)
		stDir := filepath.Join(root, dbName+"-state")
		bkDir := filepath.Join(root, dbName+"-bulk")
		for _, p := range []string{stDir, bkDir} {
			if err := os.MkdirAll(p, 0700); err != nil {
				t.Fatal(err)
			}
		}
		kPath := filepath.Join(stDir, "master.key")
		if err := os.WriteFile(kPath, keyBytes, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(kPath, 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DRIVE_PG_DATABASE", dbName)
		t.Setenv("DRIVE_STATE", stDir)
		r, err := os.OpenRoot(bkDir)
		if err != nil {
			t.Fatal(err)
		}
		bulk = r
		runStartupBootstrap(stDir)
		return stDir, bkDir, r
	}

	// 2. Pre-commit failure where ROLLBACK fails on a broken/closed connection MUST NOT treat disconnect as explicit rollback
	// and MUST NOT delete newly installed files; meanwhile definite server-side COMMIT rollback MUST clean up and stay retriable.
	t.Run("abnormal_rollback_preserves_and_explicit_commit_rollback_retries", func(t *testing.T) {
		savedBulk, savedBox, savedTok := bulk, box, token
		savedBefore, savedCommit, savedRollback := beforeMaintenanceCommit, maintenanceCommitFn, maintenanceRollbackFn
		defer func() {
			clearObservedDefaultMount()
			bulk, box, token = savedBulk, savedBox, savedTok
			beforeMaintenanceCommit, maintenanceCommitFn, maintenanceRollbackFn = savedBefore, savedCommit, savedRollback
		}()
		_, bkDir, r := prepTarget(t, "snap_cu_abn")
		defer r.Close()
		defDir := filepath.Join(bkDir, "default")
		blobPath := filepath.Join(defDir, blobRow.s("blob"))
		avPath := filepath.Join(defDir, "avatars", avatarID+".png")

		// 2a. Pre-commit failure + broken connection during ROLLBACK -> files preserved, DB rolled back on close.
		beforeMaintenanceCommit = func() { fail(503, "database", "simulated pre-commit drop") }
		maintenanceRollbackFn = func(conn *db) bool {
			conn.close()
			return conn.rollbackExplicit()
		}
		if p, ok := catchProblem(func() {
			maintenance([]string{"dr", "restore", "snapcu", "--yes"})
		}); !ok || p.status != 503 || p.code != "database" {
			t.Fatalf("expected 503 database on pre-commit drop, got ok=%v problem=%+v", ok, p)
		}
		beforeMaintenanceCommit = nil
		maintenanceRollbackFn = savedRollback

		dChk := connect()
		defer dChk.close()
		if dChk.one("select id from users limit 1") != nil || dChk.one("select id from blobs limit 1") != nil {
			t.Fatal("pre-commit disconnect must not commit DB metadata")
		}
		if _, err := os.Stat(blobPath); err != nil {
			t.Fatalf("unconfirmed rollback on abnormal connection must preserve installed blob: %v", err)
		}
		if _, err := os.Stat(avPath); err != nil {
			t.Fatalf("unconfirmed rollback on abnormal connection must preserve installed avatar: %v", err)
		}
		// Operator cleans preserved unreferenced files before next test step.
		_ = os.Remove(blobPath)
		_ = os.Remove(avPath)
		_ = os.Remove(filepath.Join(defDir, "avatars"))

		// 2b. Definite server-side COMMIT rollback (e.g. SQLSTATE 40001 serialization_failure on live idle connection) -> cleans newly created files AND allows clean retry.
		maintenanceCommitFn = func(conn *db) (txCommitOutcome, string) {
			if !conn.rollbackExplicit() {
				t.Fatal("expected explicit rollback on live connection")
			}
			return classifyCommitResult(true, true, false, "", "40001"), "40001"
		}
		if p, ok := catchProblem(func() {
			maintenance([]string{"dr", "restore", "snapcu", "--yes"})
		}); !ok || p.status != 409 || p.code != "conflict" {
			t.Fatalf("definite COMMIT rollback 40001 must fail 409 conflict, got ok=%v problem=%+v", ok, p)
		}
		maintenanceCommitFn = savedCommit

		if dChk.one("select id from users limit 1") != nil || dChk.one("select id from blobs limit 1") != nil {
			t.Fatal("definite COMMIT rollback must leave DB empty")
		}
		for _, gone := range []string{blobPath, avPath, filepath.Join(defDir, "avatars")} {
			if _, err := os.Stat(gone); !os.IsNotExist(err) {
				t.Fatalf("definite COMMIT rollback must remove newly created path %s, err=%v", gone, err)
			}
		}
		// Immediate retry succeeds cleanly.
		maintenance([]string{"dr", "restore", "snapcu", "--yes"})
		if !dChk.verifyBlob("default", blobRow.s("blob"), blobRow.s("hash"), int64(len(payload))) {
			t.Fatal("retried restore after definite COMMIT rollback failed verifyBlob")
		}
	})

	// 3. PostgreSQL actually COMMITTED, but client lost reply (08006) or received 40003 statement_completion_unknown on a healthy idle connection:
	// BOTH MUST classify as txCommitUncertain, return 503 commit_uncertain, and preserve ALL restored files so committed DB metadata stays 100% consistent and passes fsck.
	for _, tc := range []struct {
		name     string
		dbName   string
		sqlstate string
	}{
		{"committed_on_server_but_reply_lost_preserves_files", "snap_cu_lost", "08006"},
		{"committed_on_server_with_40003_unknown_preserves_files", "snap_cu_40003", "40003"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			savedBulk, savedBox, savedTok := bulk, box, token
			savedBefore, savedCommit, savedRollback := beforeMaintenanceCommit, maintenanceCommitFn, maintenanceRollbackFn
			defer func() {
				clearObservedDefaultMount()
				bulk, box, token = savedBulk, savedBox, savedTok
				beforeMaintenanceCommit, maintenanceCommitFn, maintenanceRollbackFn = savedBefore, savedCommit, savedRollback
			}()
			stDir, bkDir, r := prepTarget(t, tc.dbName)
			defer r.Close()
			defDir := filepath.Join(bkDir, "default")
			blobPath := filepath.Join(defDir, blobRow.s("blob"))
			avPath := filepath.Join(defDir, "avatars", avatarID+".png")

			maintenanceCommitFn = func(conn *db) (txCommitOutcome, string) {
				out, _ := conn.commitExplicit()
				if out != txCommitConfirmed {
					t.Fatalf("expected server COMMIT to succeed in simulation, got %d", out)
				}
				return classifyCommitResult(true, true, false, "", tc.sqlstate), tc.sqlstate
			}
			if p, ok := catchProblem(func() {
				maintenance([]string{"dr", "restore", "snapcu", "--yes"})
			}); !ok || p.status != 503 || p.code != "commit_uncertain" {
				t.Fatalf("uncertain COMMIT (%s) must fail 503 commit_uncertain, got ok=%v problem=%+v", tc.sqlstate, ok, p)
			}
			maintenanceCommitFn = savedCommit

			dChk := connect()
			defer dChk.close()
			if dChk.one("select id from users where id='cu-sup'") == nil || dChk.one("select id from blobs where id=$1", blobRow.s("blob")) == nil {
				t.Fatalf("server-committed metadata must be visible after %s", tc.sqlstate)
			}
			if _, err := os.Stat(blobPath); err != nil {
				t.Fatalf("commit_uncertain (%s) MUST NEVER delete server-referenced blob file: %v", tc.sqlstate, err)
			}
			if _, err := os.Stat(avPath); err != nil {
				t.Fatalf("commit_uncertain (%s) MUST NEVER delete server-referenced avatar file: %v", tc.sqlstate, err)
			}
			if !dChk.verifyBlob("default", blobRow.s("blob"), blobRow.s("hash"), int64(len(payload))) {
				t.Fatalf("preserved blob must pass verifyBlob after %s", tc.sqlstate)
			}
			if p, ok := catchProblem(func() {
				fsckReadOnlyCLI(stDir, []string{"--pool", "default"})
			}); ok {
				t.Fatalf("fsck --pool default must pass after %s when server committed and files were preserved, got %+v", tc.sqlstate, p)
			}
		})
	}
}

func TestReadonlyDefaultAndMediaCacheConcurrencyLocking(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "mc-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "mc-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// Enable transcode via A7 media settings.
	medGet := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/media", superCookie, nil, nil))
	if r := callDrive("PATCH", "/api/v1/admin/settings/media", superCookie, strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"transcode":true,"height":720,"cacheBytes":104857600}}`, int(medGet.n("version")))), jsonHdr); r.Code != 200 {
		t.Fatalf("enable transcode: %d %s", r.Code, r.Body.String())
	}

	uploadMKV := func(name string, payload []byte) (string, M) {
		t.Helper()
		body, ct := multipartBody(t, "", name, payload)
		up := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if up.Code != 200 {
			t.Fatalf("upload %s: %d %s", name, up.Code, up.Body.String())
		}
		fid := decodeJSON(t, up).s("id")
		row := d.one("select id,name,blob,hash,pool,size from tree where id=$1", fid)
		return fid, row
	}

	hitID, hitRow := uploadMKV("hit.mkv", []byte("synthetic-video-payload-hit-cache"))
	missID, missRow := uploadMKV("miss.mkv", []byte("synthetic-video-payload-miss-cache"))

	derivDir := ensureDefaultDerivativesDir()
	hitTransName := digest(hitRow.s("hash")+"transcode720") + ".mp4"
	hitTransPath := filepath.Join(derivDir, hitTransName)
	hitHLSStem := digest(hitRow.s("hash") + "hls")
	hitM3U8Path := filepath.Join(derivDir, hitHLSStem+".m3u8")
	hitTSPath := filepath.Join(derivDir, hitHLSStem+".ts")

	if err := os.WriteFile(hitTransPath, []byte("cached-transcode-v1"), 0600); err != nil {
		t.Fatal(err)
	}
	oldMod := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(hitTransPath, oldMod, oldMod); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hitM3U8Path, []byte("#EXTM3U\n#EXTINF:6.0,\nstream.ts\n#EXT-X-ENDLIST\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hitTSPath, []byte("cached-hls-ts-stream-data"), 0600); err != nil {
		t.Fatal(err)
	}

	checkFlockBusy := func(p string) bool {
		t.Helper()
		f, err := os.Open(p)
		if err != nil {
			t.Fatalf("open %s for flock probe: %v", p, err)
		}
		defer f.Close()
		err = flockFile(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
	}

	// 1. Default pool readonly: cached transcoded MP4 and cached HLS (playlist + stream) MUST serve 200 without
	// writing Chtimes or creating dirs; uncached HLS/transcode misses and cache clear MUST fail 503 readonly.
	d.rows("update pools set status='readonly' where id='default'")
	defer d.rows("update pools set status='active' where id='default'")

	if r := callDrive("GET", "/api/v1/files/"+hitID+"/preview?mode=transcode", userCookie, nil, nil); r.Code != 200 || r.Body.String() != "cached-transcode-v1" {
		t.Fatalf("readonly default cached transcode expected 200, got %d %q", r.Code, r.Body.String())
	}
	if st, err := os.Stat(hitTransPath); err != nil || !st.ModTime().Equal(oldMod) {
		t.Fatalf("readonly default must not bump Chtimes on cached derivative: err=%v got=%v want=%v", err, st.ModTime(), oldMod)
	}
	hitPB := decodeJSON(t, callDrive("GET", "/api/v1/files/"+hitID+"/playback?mode=hls", userCookie, nil, nil))
	hitHLSURL := hitPB.s("url")
	if r := callDrive("GET", hitHLSURL, userCookie, nil, nil); r.Code != 200 || !strings.Contains(r.Body.String(), "part=stream") {
		t.Fatalf("readonly default cached HLS playlist expected 200, got %d %q", r.Code, r.Body.String())
	}
	if r := callDrive("GET", hitHLSURL+"&part=stream", userCookie, nil, nil); r.Code != 200 || r.Body.String() != "cached-hls-ts-stream-data" {
		t.Fatalf("readonly default cached HLS stream expected 200, got %d %q", r.Code, r.Body.String())
	}
	missPB := decodeJSON(t, callDrive("GET", "/api/v1/files/"+missID+"/playback?mode=hls", userCookie, nil, nil))
	if r := callDrive("GET", missPB.s("url"), userCookie, nil, nil); r.Code != 503 || !strings.Contains(r.Body.String(), `"readonly"`) {
		t.Fatalf("readonly default uncached HLS expected 503 readonly, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/files/"+missID+"/preview?mode=transcode", userCookie, nil, nil); r.Code != 503 || !strings.Contains(r.Body.String(), `"readonly"`) {
		t.Fatalf("readonly default uncached transcode expected 503 readonly, got %d %s", r.Code, r.Body.String())
	}
	if n := d.one("select count(*) n from jobs where kind='transcode'").n("n"); n != 0 {
		t.Fatalf("readonly default uncached transcode must not enqueue doomed job, got %d", n)
	}
	if r := callDrive("POST", "/api/v1/admin/media/cache/clear", superCookie, strings.NewReader(`{"category":"all"}`), jsonHdr); r.Code != 503 || !strings.Contains(r.Body.String(), `"readonly"`) {
		t.Fatalf("readonly default cache clear expected 503 readonly, got %d %s", r.Code, r.Body.String())
	}

	// 2. Default pool unavailable (sentinel mismatch): even cached transcode & HLS & cache stats/clear MUST fail 503 offline.
	d.rows("update pools set status='active' where id='default'")
	sentPath := filepath.Join(bulk.Name(), "default", ".drive")
	origSent, err := os.ReadFile(sentPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sentPath, []byte("wrong-sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.WriteFile(sentPath, origSent, 0600) }()
	for _, tc := range []struct {
		method, ep, cookie, body string
	}{
		{"GET", "/api/v1/files/" + hitID + "/preview?mode=transcode", userCookie, ""},
		{"GET", hitHLSURL, userCookie, ""},
		{"GET", hitHLSURL + "&part=stream", userCookie, ""},
		{"GET", "/api/v1/admin/media/cache", superCookie, ""},
		{"POST", "/api/v1/admin/media/cache/clear", superCookie, `{"category":"all"}`},
	} {
		var bodyReader io.Reader
		var hdr map[string]string
		if tc.body != "" {
			bodyReader = strings.NewReader(tc.body)
			hdr = jsonHdr
		}
		if r := callDrive(tc.method, tc.ep, tc.cookie, bodyReader, hdr); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
			t.Fatalf("offline default %s %s expected 503 offline, got %d %s", tc.method, tc.ep, r.Code, r.Body.String())
		}
	}
	if err := os.WriteFile(sentPath, origSent, 0600); err != nil {
		t.Fatal(err)
	}

	// 3. Concurrency: cleanup holding LOCK_EX on old inode MUST NOT delete a file atomically replaced by concurrent publish,
	// nor an HLS pair that becomes active in-process right before unlink.
	savedHook := beforeDerivativeRemove
	defer func() { beforeDerivativeRemove = savedHook }()

	beforeDerivativeRemove = func(names []string) {
		if len(names) == 1 && names[0] == hitTransName {
			staged := filepath.Join(derivDir, "tmp-race-publish.mp4")
			if err := os.WriteFile(staged, []byte("fresh-published-v2"), 0600); err != nil {
				t.Fatal(err)
			}
			pubF, err := publishDerivativeAndHoldShared(staged, hitTransPath)
			if err != nil {
				t.Fatalf("publishDerivativeAndHoldShared: %v", err)
			}
			if !checkFlockBusy(hitTransPath) {
				pubF.Close()
				t.Fatal("newly published derivative must hold LOCK_SH immediately after publish")
			}
			_ = pubF.Close()
		}
	}
	clrRacePub := clearMediaCache("media", 100<<20)
	beforeDerivativeRemove = nil
	if clrRacePub.s("status") != "partial" || clrRacePub["removedFiles"] != int64(0) || clrRacePub["skippedInUse"] != int64(1) {
		t.Fatalf("stale-inode cleanup after concurrent publish must skip new file, got %v", clrRacePub)
	}
	if b, err := os.ReadFile(hitTransPath); err != nil || string(b) != "fresh-published-v2" {
		t.Fatalf("newly published file must survive concurrent cleanup, err=%v got=%q", err, string(b))
	}

	var relLateReader func()
	beforeDerivativeRemove = func(names []string) {
		if len(names) == 2 {
			relLateReader = acquireDerivativeUse(hitHLSStem + ".ts")
		}
	}
	clrRaceHLS := clearMediaCache("hls", 100<<20)
	beforeDerivativeRemove = nil
	if clrRaceHLS.s("status") != "partial" || clrRaceHLS["removedFiles"] != int64(0) || clrRaceHLS["skippedInUse"] != int64(2) {
		t.Fatalf("cleanup must abort when HLS reader acquires use before unlink, got %v", clrRaceHLS)
	}
	if !exists(hitM3U8Path) || !exists(hitTSPath) {
		t.Fatal("HLS pair must remain intact when reader became active before unlink")
	}
	if relLateReader == nil {
		t.Fatal("expected HLS late reader hook to trigger")
	}
	relLateReader()
	if checkFlockBusy(hitM3U8Path) || checkFlockBusy(hitTSPath) {
		t.Fatal("skipped cleanup must release LOCK_EX fds on HLS files")
	}

	// 4. Transcode generation protection + failure cleanup & release + successful publish lock release.
	if r := callDrive("GET", "/api/v1/files/"+missID+"/preview?mode=transcode", userCookie, nil, nil); r.Code != 503 || !strings.Contains(r.Body.String(), `"transcoding"`) {
		t.Fatalf("active default uncached transcode expected 503 transcoding, got %d %s", r.Code, r.Body.String())
	}
	missTransName := digest(missRow.s("hash")+"transcode720") + ".mp4"
	missTransPath := filepath.Join(derivDir, missTransName)
	origRunner := transcodeRunner
	defer func() { transcodeRunner = origRunner }()

	var tmpSeenDuringRun string
	transcodeRunner = func(ctx context.Context, input, output, mode string, height int64) {
		tmpSeenDuringRun = output
		if !isDerivativeActive(missTransName) {
			t.Fatal("target derivative must be marked active while transcoding")
		}
		if err := os.WriteFile(output, []byte("partial-in-progress"), 0600); err != nil {
			t.Fatal(err)
		}
		_ = clearMediaCache("all", 100<<20)
		if !exists(output) {
			t.Fatal("clearMediaCache must never remove in-progress tmp-* file during transcoding")
		}
		fail(500, "conversion", "simulated transcode failure")
	}
	if !runOneTranscodeJob(d) {
		t.Fatal("expected runOneTranscodeJob to pick up queued job")
	}
	if tmpSeenDuringRun == "" || exists(tmpSeenDuringRun) || exists(missTransPath) {
		t.Fatalf("failed transcode must remove tmp file and leave no target file: tmp=%q", tmpSeenDuringRun)
	}
	if isDerivativeActive(missTransName) {
		t.Fatal("failed transcode must release derivativeInUse")
	}
	select {
	case converter <- struct{}{}:
		<-converter
	default:
		t.Fatal("failed transcode must release converter slot")
	}

	d.rows("update jobs set status='queued',error='' where kind='transcode'")
	transcodeRunner = func(ctx context.Context, input, output, mode string, height int64) {
		if err := os.WriteFile(output, []byte("worker-published-mp4"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if !runOneTranscodeJob(d) {
		t.Fatal("expected retried transcode job to run")
	}
	if b, err := os.ReadFile(missTransPath); err != nil || string(b) != "worker-published-mp4" {
		t.Fatalf("published worker output missing/wrong: err=%v got=%q", err, string(b))
	}
	if isDerivativeActive(missTransName) || checkFlockBusy(missTransPath) {
		t.Fatal("completed worker must release both derivativeInUse and LOCK_SH")
	}

	// 5. COMMIT failure (after main.go clears c.rollback = nil and skips c.after) MUST STILL release LOCK_SH + derivativeInUse via c.onExit.
	// 5a. c.derived path
	reqDer := &request{
		db:     d,
		r:      httptest.NewRequest("GET", "/api/v1/files/"+missID+"/preview?mode=transcode", nil),
		w:      httptest.NewRecorder(),
		method: "GET",
		status: 200,
		uid:    "mc-u",
		sid:    "mc-sid",
		role:   "user",
	}
	reqDer.derived(missRow, d.open(missRow), "transcode", ".mp4", "video/mp4", d.settings("media"))
	if !isDerivativeActive(missTransName) || !checkFlockBusy(missTransPath) {
		t.Fatal("c.derived must hold both derivativeInUse and LOCK_SH before streaming")
	}
	if clrHeld := clearMediaCache("media", 100<<20); clrHeld.s("status") != "partial" || clrHeld["skippedInUse"] != int64(1) {
		t.Fatalf("held c.derived file must be skipped by cache clear, got %v", clrHeld)
	}
	// Simulate COMMIT failure: c.rollback wiped to nil, c.after skipped, only c.onExit runs.
	reqDer.rollback = nil
	for i := len(reqDer.onExit) - 1; i >= 0; i-- {
		reqDer.onExit[i]()
	}
	if isDerivativeActive(missTransName) || checkFlockBusy(missTransPath) {
		t.Fatal("COMMIT failure after c.derived must release both derivativeInUse and LOCK_SH via c.onExit")
	}
	if clrAfter := clearMediaCache("media", 100<<20); clrAfter.s("status") != "completed" || clrAfter["removedFiles"] != int64(1) || clrAfter["skippedInUse"] != int64(0) {
		t.Fatalf("cache clear after c.derived COMMIT failure release expected completed(1), got %v", clrAfter)
	}

	// 5b. HLS part=stream path
	if err := os.WriteFile(hitM3U8Path, []byte("#EXTM3U\n#EXTINF:6.0,\nstream.ts\n#EXT-X-ENDLIST\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hitTSPath, []byte("hls-stream-for-commit-fail"), 0600); err != nil {
		t.Fatal(err)
	}
	hlsTok := seal(jsonStr(M{"file": hitRow.s("id"), "blob": hitRow.s("blob"), "principal": "session:mc-sid", "expires": fmt.Sprint(time.Now().Add(time.Minute).Unix()), "mode": "hls"}))
	reqHLS := &request{
		db:     d,
		r:      httptest.NewRequest("GET", "/api/v1/files/"+hitID+"/preview?mode=hls&part=stream&ticket="+url.QueryEscape(hlsTok), nil),
		w:      httptest.NewRecorder(),
		method: "GET",
		status: 200,
		uid:    "mc-u",
		sid:    "mc-sid",
		role:   "user",
	}
	if handled, _ := reqHLS.playback(hitRow, "preview"); !handled {
		t.Fatal("expected reqHLS.playback to handle HLS stream")
	}
	if !isDerivativeActive(hitHLSStem+".ts") || !isDerivativeActive(hitHLSStem+".m3u8") || !checkFlockBusy(hitTSPath) {
		t.Fatal("HLS stream must hold derivativeInUse for pair and LOCK_SH on .ts before streaming")
	}
	reqHLS.rollback = nil
	for i := len(reqHLS.onExit) - 1; i >= 0; i-- {
		reqHLS.onExit[i]()
	}
	if isDerivativeActive(hitHLSStem+".ts") || isDerivativeActive(hitHLSStem+".m3u8") || checkFlockBusy(hitTSPath) {
		t.Fatal("COMMIT failure after HLS stream must release both derivativeInUse and LOCK_SH via c.onExit")
	}
	if clrHLSAfter := clearMediaCache("hls", 100<<20); clrHLSAfter.s("status") != "completed" || clrHLSAfter["removedFiles"] != int64(2) || clrHLSAfter["skippedInUse"] != int64(0) {
		t.Fatalf("cache clear after HLS COMMIT failure release expected completed(2), got %v", clrHLSAfter)
	}
}

func TestUploadSessionIsolationSameNameAndCancelReupload(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookie := seedUserSession(d, "upiso-u", "user", 64<<20)

	tusCreate := func(filename string, size int) string {
		t.Helper()
		meta := "filename " + base64.StdEncoding.EncodeToString([]byte(filename))
		r := callDrive("POST", "/api/upload/tus", cookie, nil, map[string]string{
			"Tus-Resumable":   "1.0.0",
			"Upload-Length":   strconv.Itoa(size),
			"Upload-Metadata": meta,
		})
		if r.Code != 201 {
			t.Fatalf("tus create %s: %d %s", filename, r.Code, r.Body.String())
		}
		return decodeJSON(t, r).s("id")
	}
	tusPatch := func(uid string, offset int, data []byte) *httptest.ResponseRecorder {
		return callDrive("PATCH", "/api/upload/tus/"+uid, cookie, bytes.NewReader(data), map[string]string{
			"Tus-Resumable": "1.0.0",
			"Upload-Offset": strconv.Itoa(offset),
			"Content-Type":  "application/offset+octet-stream",
		})
	}
	tusHead := func(uid string) *httptest.ResponseRecorder {
		return callDrive("HEAD", "/api/upload/tus/"+uid, cookie, nil, map[string]string{
			"Tus-Resumable": "1.0.0",
		})
	}
	tusDel := func(uid string) *httptest.ResponseRecorder {
		return callDrive("DELETE", "/api/upload/tus/"+uid, cookie, nil, map[string]string{
			"Tus-Resumable": "1.0.0",
		})
	}

	// 1. Two simultaneous tus uploads with the exact same filename keep independent offsets & reservations.
	p1 := []byte("first-same-name-payload!!")
	p2 := []byte("second-same-name-payload-winner!")
	id1 := tusCreate("same.bin", len(p1))
	id2 := tusCreate("same.bin", len(p2))
	if id1 == "" || id2 == "" || id1 == id2 {
		t.Fatalf("expected distinct session ids for same-name uploads, got id1=%q id2=%q", id1, id2)
	}
	if r := tusPatch(id1, 0, p1[:5]); r.Code != 204 || r.Header().Get("Upload-Offset") != "5" {
		t.Fatalf("patch id1 part1: %d off=%q %s", r.Code, r.Header().Get("Upload-Offset"), r.Body.String())
	}
	if r := tusPatch(id2, 0, p2[:10]); r.Code != 204 || r.Header().Get("Upload-Offset") != "10" {
		t.Fatalf("patch id2 part1: %d off=%q %s", r.Code, r.Header().Get("Upload-Offset"), r.Body.String())
	}
	if r := tusHead(id1); r.Code != 200 || r.Header().Get("Upload-Offset") != "5" {
		t.Fatalf("head id1 expected offset 5, got %d off=%q", r.Code, r.Header().Get("Upload-Offset"))
	}
	if r := tusHead(id2); r.Code != 200 || r.Header().Get("Upload-Offset") != "10" {
		t.Fatalf("head id2 expected offset 10, got %d off=%q", r.Code, r.Header().Get("Upload-Offset"))
	}
	// Cancel id1 -> releases id1 reservation immediately without affecting id2's progress or completion.
	if r := tusDel(id1); r.Code != 204 {
		t.Fatalf("delete id1 expected 204, got %d %s", r.Code, r.Body.String())
	}
	if sp := decodeJSON(t, callDrive("GET", "/api/v1/space", cookie, nil, nil)); sp.n("reserved") != int64(len(p2)) {
		t.Fatalf("after cancelling id1 expected only id2 reserved (%d), got %d", len(p2), sp.n("reserved"))
	}
	if r := tusHead(id1); r.Code != 404 && r.Code != 410 {
		t.Fatalf("cancelled id1 HEAD expected 404/410, got %d", r.Code)
	}
	if r := tusPatch(id1, 5, p1[5:]); r.Code != 404 && r.Code != 410 {
		t.Fatalf("stale PATCH on cancelled id1 expected 404/410, got %d", r.Code)
	}
	fin2 := tusPatch(id2, 10, p2[10:])
	if fin2.Code != 204 || fin2.Header().Get("Upload-File-Id") == "" {
		t.Fatalf("finish id2 expected 204 with Upload-File-Id, got %d hdr=%v %s", fin2.Code, fin2.Header(), fin2.Body.String())
	}
	fid2 := fin2.Header().Get("Upload-File-Id")
	if dl := callDrive("GET", "/api/v1/files/"+fid2+"/download", cookie, nil, nil); dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), p2) {
		t.Fatalf("downloaded same.bin mismatch: code=%d got=%q want=%q", dl.Code, dl.Body.String(), string(p2))
	}

	// 2. Cancel partial upload and immediately re-upload the exact same filename -> fresh session succeeds, stale old id stays dead.
	oldData := []byte("cancelled-attempt-payload")
	newData := []byte("fresh-reupload-payload-ok")
	idOld := tusCreate("reup.bin", len(oldData))
	if r := tusPatch(idOld, 0, oldData[:7]); r.Code != 204 {
		t.Fatalf("patch idOld: %d %s", r.Code, r.Body.String())
	}
	if r := tusDel(idOld); r.Code != 204 {
		t.Fatalf("cancel idOld: %d %s", r.Code, r.Body.String())
	}
	idNew := tusCreate("reup.bin", len(newData))
	if idNew == "" || idNew == idOld {
		t.Fatalf("expected fresh session id after cancel, got old=%q new=%q", idOld, idNew)
	}
	finNew := tusPatch(idNew, 0, newData)
	if finNew.Code != 204 || finNew.Header().Get("Upload-File-Id") == "" {
		t.Fatalf("finish idNew expected 204 with Upload-File-Id, got %d %s", finNew.Code, finNew.Body.String())
	}
	if r := tusDel(idOld); r.Code != 404 && r.Code != 410 {
		t.Fatalf("late duplicate DELETE on idOld expected 404/410, got %d", r.Code)
	}
	if dl := callDrive("GET", "/api/v1/files/"+finNew.Header().Get("Upload-File-Id")+"/download", cookie, nil, nil); dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), newData) {
		t.Fatalf("downloaded reup.bin mismatch: code=%d got=%q want=%q", dl.Code, dl.Body.String(), string(newData))
	}
}

func TestStorageRevisionCrossVersionUpgradeAndRetry(t *testing.T) {
	// 0. Registry monotonicity & single-source-of-truth ledger invariants.
	if expectedSchemaVersion() != 4 {
		t.Fatalf("expectedSchemaVersion=%d want 4", expectedSchemaVersion())
	}
	for i, step := range schemaMigrations {
		if step.rev != int64(i+1) {
			t.Fatalf("schemaMigrations[%d].rev=%d want %d", i, step.rev, i+1)
		}
	}
	if expectedStorageRevision() != 36 {
		t.Fatalf("expectedStorageRevision=%d want 36", expectedStorageRevision())
	}
	for i, step := range storageMigrations {
		if step.rev != int64(i+1) {
			t.Fatalf("storageMigrations[%d].rev=%d want %d", i, step.rev, i+1)
		}
	}
	if !schemaLedgerComplete(M{"n": int64(27), "min_v": int64(1), "max_v": int64(27)}, 27) {
		t.Fatal("exact 1..27 ledger must pass")
	}
	for _, badLedger := range []M{
		nil,
		{"n": int64(20), "min_v": int64(1), "max_v": int64(21)},
		{"n": int64(21), "min_v": int64(0), "max_v": int64(21)},
		{"n": int64(22), "min_v": int64(1), "max_v": int64(22)},
	} {
		if schemaLedgerComplete(badLedger, 21) {
			t.Fatalf("non-contiguous ledger %v must fail", badLedger)
		}
	}

	root, adminDB := setupDriveFixture(t)
	adminDB.rows("create database upg_empty")
	adminDB.rows("create database upg_v3")
	adminDB.rows("create database upg_v17")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	findCheck := func(t *testing.T, resp M, id string) M {
		t.Helper()
		raw, ok := resp["checks"].([]any)
		if !ok {
			t.Fatalf("missing checks in %v", resp)
		}
		for _, it := range raw {
			m := M(it.(map[string]any))
			if m.s("id") == id {
				return m
			}
		}
		t.Fatalf("check %q not found in %v", id, resp)
		return nil
	}

	// 1. Fresh empty DB: strict ascending 1..17 execution + first-install check consistency (including min_v=0 trap).
	t.Run("fresh_empty_and_setup_checks", func(t *testing.T) {
		savedBulk, savedBox, savedTok, savedHook := bulk, box, token, onStorageMigrationApply
		defer func() {
			clearObservedDefaultMount()
			bulk, box, token, onStorageMigrationApply = savedBulk, savedBox, savedTok, savedHook
		}()
		emptyState := filepath.Join(root, "upg-empty-state")
		emptyBulkDir := filepath.Join(root, "upg-empty-bulk")
		for _, p := range []string{emptyState, emptyBulkDir} {
			if err := os.MkdirAll(p, 0700); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("DRIVE_PG_DATABASE", "upg_empty")
		t.Setenv("DRIVE_STATE", emptyState)
		emptyBulkRoot, err := os.OpenRoot(emptyBulkDir)
		if err != nil {
			t.Fatal(err)
		}
		defer emptyBulkRoot.Close()
		bulk = emptyBulkRoot
		token = ""

		var applied []int64
		onStorageMigrationApply = func(rev int64) { applied = append(applied, rev) }
		runStartupBootstrap(emptyState)
		onStorageMigrationApply = nil

		if len(applied) != 36 {
			t.Fatalf("fresh DB expected 36 storage migrations applied, got %v", applied)
		}
		for i, rev := range applied {
			if rev != int64(i+1) {
				t.Fatalf("fresh DB migration order broken at index %d: got %v", i, applied)
			}
		}
		if token == "" {
			t.Fatal("fresh empty DB must issue a setup token")
		}

		de := connect()
		defer de.close()
		if v := de.one("select array_agg(v order by v)::text v from schema_version").s("v"); v != "{1,2,3,4}" {
			t.Fatalf("unexpected fresh schema_version: %s", v)
		}
		if v := de.one("select array_agg(v order by v)::text v from storage_revision").s("v"); v != "{1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,33,34,35,36}" {
			t.Fatalf("unexpected fresh storage_revision: %s", v)
		}
		if de.one("select 1 x from information_schema.tables where table_schema='drive' and table_name='known_devices'") == nil ||
			de.one("select 1 x from information_schema.columns where table_schema='drive' and table_name='users' and column_name='delete_after'") == nil ||
			de.one("select 1 x from information_schema.columns where table_schema='drive' and table_name='favorites' and column_name='created'") == nil {
			t.Fatal("fresh DB must create drive.known_devices, drive.users.delete_after, and drive.favorites.created")
		}
		if wm := de.one("select weight_mode from pools where id='default'").s("weight_mode"); wm != "auto" {
			t.Fatalf("fresh install default pool expected weight_mode='auto', got %q", wm)
		}
		if n := de.one("select count(*) n from page_builtin_state where acked_rev=current_rev and current_rev<>''").n("n"); n != 2 {
			t.Fatalf("fresh DB expected 2 acked page_builtin_state rows, got %d", n)
		}
		if n := de.one("select count(*) n from notifications").n("n"); n != 0 {
			t.Fatalf("fresh DB expected 0 notifications, got %d", n)
		}

		chkOK := callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr)
		if chkOK.Code != 200 {
			t.Fatalf("POST /setup/check expected 200, got %d %s", chkOK.Code, chkOK.Body.String())
		}
		dbChk := findCheck(t, decodeJSON(t, chkOK), "database")
		facts := M(dbChk["facts"].(map[string]any))
		if dbChk.s("status") != "pass" || dbChk.s("code") != "ok" ||
			jsonInt64(t, facts, "schemaVersion") != 4 ||
			jsonInt64(t, facts, "storageRevision") != 36 ||
			jsonInt64(t, facts, "expectedStorageRevision") != 36 {
			t.Fatalf("unexpected database setup check: %v", dbChk)
		}
		if p, ok := catchProblem(func() {
			(&request{db: de}).requireSetupEnvReady()
		}); ok {
			t.Fatalf("requireSetupEnvReady unexpectedly failed on complete fresh DB: %+v", p)
		}

		// Missing revision (gap at v16) must fail both setupEnvReport and requireSetupEnvReady.
		de.rows("delete from storage_revision where v=16")
		chkGap := callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr)
		if dbGap := findCheck(t, decodeJSON(t, chkGap), "database"); dbGap.s("status") != "fail" || dbGap.s("code") != "migrations_incomplete" {
			t.Fatalf("gap at v16 must fail setupEnvReport, got %v", dbGap)
		}
		if p, ok := catchProblem(func() {
			(&request{db: de}).requireSetupEnvReady()
		}); !ok || p.status != 503 || p.code != "database" {
			t.Fatalf("gap at v16 must fail requireSetupEnvReady 503 database, got ok=%v %+v", ok, p)
		}
		de.rows("insert into storage_revision values(16)")

		// Non-contiguous {0, 2..17} (count=17, max=17, min=0) must STILL fail both checks.
		de.rows("delete from storage_revision where v=1")
		de.rows("insert into storage_revision values(0)")
		chkZero := callDrive("POST", "/api/v1/setup/check", "", strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)), jsonHdr)
		if dbZero := findCheck(t, decodeJSON(t, chkZero), "database"); dbZero.s("status") != "fail" || dbZero.s("code") != "migrations_incomplete" {
			t.Fatalf("shifted {0,2..17} must fail setupEnvReport, got %v", dbZero)
		}
		if p, ok := catchProblem(func() {
			(&request{db: de}).requireSetupEnvReady()
		}); !ok || p.status != 503 || p.code != "database" {
			t.Fatalf("shifted {0,2..17} must fail requireSetupEnvReady 503 database, got ok=%v %+v", ok, p)
		}
		de.rows("delete from storage_revision where v=0")
		de.rows("insert into storage_revision values(1)")
	})

	// 2. Existing populated legacy v3 DB -> mid-upgrade failure rollback -> clean v3->v17 upgrade -> idempotent restart.
	t.Run("populated_v3_fail_rollback_retry_and_idempotency", func(t *testing.T) {
		savedBulk, savedBox, savedTok, savedHook := bulk, box, token, onStorageMigrationApply
		defer func() {
			clearObservedDefaultMount()
			bulk, box, token, onStorageMigrationApply = savedBulk, savedBox, savedTok, savedHook
		}()
		v3State := filepath.Join(root, "upg-v3-state")
		v3BulkDir := filepath.Join(root, "upg-v3-bulk")
		for _, p := range []string{v3State, v3BulkDir} {
			if err := os.MkdirAll(p, 0700); err != nil {
				t.Fatal(err)
			}
		}
		keyBytes := bytes.Repeat([]byte{0x42}, 32)
		keyPath := filepath.Join(v3State, "master.key")
		if err := os.WriteFile(keyPath, keyBytes, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(keyPath, 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DRIVE_PG_DATABASE", "upg_v3")
		t.Setenv("DRIVE_STATE", v3State)
		v3BulkRoot, err := os.OpenRoot(v3BulkDir)
		if err != nil {
			t.Fatal(err)
		}
		defer v3BulkRoot.Close()
		bulk = v3BulkRoot

		// Seed authentic legacy v3 schema (schema_version 1..4, storage_revision 1..3) with populated data.
		tokAct := "SYNTHETICV3ACTIVETOKEN1234567890"
		tokExp := "SYNTHETICV3EXPIREDTOKEN123456789"
		tokRev := "SYNTHETICV3REVOKEDTOKEN123456789"
		tokTr := "SYNTHETICV3TRASHEDTOKEN123456789"
		d3 := connect()
		defer d3.close()
		d3.rows("BEGIN")
		d3.rows("CREATE SCHEMA drive; CREATE TABLE drive.schema_version(v int primary key)")
		for i, step := range schemaMigrations {
			d3.rows(step.sql)
			d3.rows("insert into schema_version values($1)", int64(i+1))
		}
		d3.rows("insert into installation(key_id) values($1)", digest(string(keyBytes)))
		d3.rows("CREATE TABLE drive.storage_revision(v int primary key)")
		d3.rows(storageMigration)
		d3.rows("insert into storage_revision values(1)")
		d3.rows(rlsMigration)
		d3.rows("insert into storage_revision values(2)")
		d3.rows(assetsMigration)
		d3.rows("insert into storage_revision values(3)")
		d3.addPool("default", "默认池", 0, 1)
		d3.rows(`insert into users(id,username,display_name,password,role,quota,pool) values
			('v3-sup','v3sup','V3 Super','invalid','superadmin',67108864,null),
			('v3-usr','v3usr','V3 User','invalid','user',67108864,'default')`)
		d3.rows(`insert into blobs(id,pool,size,hash) values
			('b-v1','default',100,'` + digest("v1") + `'),
			('b-v2','default',250,'` + digest("v2") + `'),
			('b-tr','default',500,'` + digest("tr") + `')`)
		d3.rows(`insert into files(id,owner,parent,name,kind,author,deleted,deleted_by) values
			('f-docs','v3-usr',null,'Docs','folder','v3-usr',null,null),
			('f-sub','v3-usr','f-docs','Sub','folder','v3-usr',null,null),
			('f-doc','v3-usr','f-sub','doc.txt','file','v3-usr',null,null),
			('f-trash','v3-usr',null,'TrashDir','folder','v3-usr',now(),'v3-usr'),
			('f-trf','v3-usr','f-trash','trashed.txt','file','v3-usr',null,null)`)
		d3.rows(`insert into versions(id,file,blob,author) values
			('ver-1','f-doc','b-v1','v3-usr'),
			('ver-2','f-doc','b-v2','v3-usr'),
			('ver-tr','f-trf','b-tr','v3-usr')`)
		d3.rows(`insert into upload_receipts(id,uid,size,file,version) values('v3-rcpt','v3-usr',250,'f-doc','ver-2')`)
		d3.rows(`insert into shares(id,file,uid,permission) values('v3-sh','f-docs','v3-sup','read')`)
		d3.rows(`insert into jobs(id,kind,source,target,status,done) values('v3-job','migrate','default','pool2','done',3)`)
		d3.rows(`insert into links(id,file,token,password,expires,downloads,cap,preview,direct,note,revoked) values
			('l-act','f-doc',$1,'',now()+interval '5 days',2,10,false,true,'v3-active',null),
			('l-exp','f-doc',$2,'',now()-interval '2 days',0,0,false,false,'v3-expired',null),
			('l-rev','f-doc',$3,'',now()+interval '5 days',0,0,false,false,'v3-revoked',now()-interval '1 hour'),
			('l-tr','f-trf',$4,'',now()+interval '5 days',0,0,false,false,'v3-trashed',null)`,
			tokAct, tokExp, tokRev, tokTr)
		d3.rows(`insert into visits(link,action) values('l-act','view')`)
		d3.rows(`insert into traffic(link,month,bytes) values('l-act','2026-01-01',4096)`)
		d3.rows(`insert into pages(slug,title,body,version) values
			('privacy','旧隐私政策','旧单语隐私内容',1),
			('terms','旧服务条款','旧单语条款内容',1)`)
		d3.rows(`insert into audit(actor,action,target) values('v3-sup','legacy-act','t1')`)
		d3.rows(`insert into history(actor,section,version,vals) values('v3-sup','site',1,'{"siteName":"旧站"}'::jsonb)`)
		d3.rows(`update settings set vals=jsonb_set(vals,'{maxDays}','60'::jsonb) where section='links'`)
		d3.rows("COMMIT")

		// A. Inject mid-upgrade failure at rev 10 (after v4..v9 ran in tx): whole transaction MUST roll back cleanly.
		token = ""
		onStorageMigrationApply = func(rev int64) {
			if rev == 10 {
				fail(503, "database", "synthetic_mid_upgrade_failure")
			}
		}
		if p, ok := catchProblem(func() {
			runStartupBootstrap(v3State)
		}); !ok || p.status != 503 || p.code != "database" {
			t.Fatalf("mid-upgrade failure expected 503 database, got ok=%v %+v", ok, p)
		}
		onStorageMigrationApply = nil

		if v := d3.one("select array_agg(v order by v)::text v from storage_revision").s("v"); v != "{1,2,3}" {
			t.Fatalf("rolled-back v3 upgrade left partial storage_revision: %s", v)
		}
		if got := d3.one("select token from links where id='l-act'").s("token"); got != tokAct {
			t.Fatalf("rolled-back v3 upgrade mutated plaintext link token: %q", got)
		}
		if d3.one("select 1 x from information_schema.columns where table_schema='drive' and table_name='links' and column_name='token_cipher'") != nil {
			t.Fatal("rolled-back v3 upgrade must not leave links.token_cipher")
		}
		if fkN := d3.one("select count(*) n from pg_constraint where contype='f' and confrelid='drive.links'::regclass and conrelid in ('drive.visits'::regclass,'drive.traffic'::regclass)").n("n"); fkN != 2 {
			t.Fatalf("rolled-back v3 upgrade must keep legacy visits/traffic FKs (2), got %d", fkN)
		}
		if d3.one("select 1 x from information_schema.columns where table_schema='drive' and table_name='pages' and column_name='published'") != nil {
			t.Fatal("rolled-back v3 upgrade must not leave pages.published")
		}
		if d3.one("select section from settings where section='audit'") != nil {
			t.Fatal("rolled-back v3 upgrade must not leave settings.audit")
		}
		if _, err := os.Stat(keyPath); err != nil {
			t.Fatalf("rolled-back v3 upgrade must keep master.key: %v", err)
		}
		if _, err := os.Stat(filepath.Join(v3BulkDir, "default", ".drive")); err != nil {
			t.Fatalf("rolled-back v3 upgrade must keep default/.drive: %v", err)
		}

		// B. Clean restart retry upgrades v3 -> v17 in strict ascending order 4..17 and preserves/backfills all legacy data.
		var applied []int64
		onStorageMigrationApply = func(rev int64) { applied = append(applied, rev) }
		token = ""
		runStartupBootstrap(v3State)
		onStorageMigrationApply = nil

		if len(applied) != 33 {
			t.Fatalf("v3->v36 retry expected 33 applied revisions (4..36), got %v", applied)
		}
		for i, rev := range applied {
			if rev != int64(i+4) {
				t.Fatalf("v3->v29 upgrade order mismatch at %d: got %v", i, applied)
			}
		}
		if token != "" {
			t.Fatal("populated upgraded instance must not issue a setup token")
		}
		if v := d3.one("select array_agg(v order by v)::text v from storage_revision").s("v"); v != "{1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,33,34,35,36}" {
			t.Fatalf("unexpected upgraded storage_revision: %s", v)
		}
		if d3.one("select 1 x from information_schema.tables where table_schema='drive' and table_name='copy_jobs'") == nil ||
			d3.one("select 1 x from information_schema.columns where table_schema='drive' and table_name='copy_items' and column_name='dest_pool'") == nil ||
			d3.one("select 1 x from information_schema.tables where table_schema='drive' and table_name='known_devices'") == nil ||
			d3.one("select 1 x from information_schema.columns where table_schema='drive' and table_name='users' and column_name='delete_after'") == nil ||
			d3.one("select 1 x from information_schema.columns where table_schema='drive' and table_name='favorites' and column_name='created'") == nil {
			t.Fatal("v3->v28 upgrade must create drive.copy_jobs, drive.copy_items.dest_pool, drive.known_devices, drive.users.delete_after, and drive.favorites.created")
		}
		if d3.one("select 1 x from information_schema.tables where table_schema='drive' and table_name='media_metadata'") == nil {
			t.Fatal("v3->v23 upgrade must create drive.media_metadata")
		}
		if lr := d3.one("select conflict_copy, conflict_original_name, conflict_original_id from upload_receipts where id='v3-rcpt'"); lr == nil || lr.b("conflict_copy") || lr.s("conflict_original_name") != "" || lr.s("conflict_original_id") != "" {
			t.Fatalf("v3->v23 legacy upload_receipts row must default conflict_copy=false and empty originals, got %v", lr)
		}
		if ls := d3.one("select note from shares where id='v3-sh'"); ls == nil || ls.s("note") != "" {
			t.Fatalf("v3->v23 legacy share row must default note='', got %v", ls)
		}

		// POOL-05 v20 upgrade compatibility: pre-existing stock pool preserves manual weight_mode without silent policy drift.
		if defRow := d3.one("select weight, weight_mode from pools where id='default'"); defRow == nil || defRow.n("weight") != 1 || defRow.s("weight_mode") != "manual" {
			t.Fatalf("v3->v20 existing pool must preserve weight_mode='manual' and weight=1, got %v", defRow)
		}

		// POOL-05 v19 backfill: legacy users.pool='default' becomes a user-scope pool_rule without overflow.
		prRow := d3.one("select pool_ids::text pids, allow_overflow from pool_rules where scope='user' and scope_id='v3-usr'")
		if prRow == nil || prRow.s("pids") != `["default"]` || prRow.b("allow_overflow") {
			t.Fatalf("v19 backfill for legacy users.pool='default' failed: %v", prRow)
		}
		if d3.one("select 1 x from pool_rules where scope='user' and scope_id='v3-sup'") != nil {
			t.Fatal("v19 must not fabricate pool_rule for user with null pool")
		}

		// Users legacy defaults: no fabricated consent, empty link_policy & avatar_id.
		uRow := d3.one("select avatar_id, accepted_terms_version is null atv_null, accepted_terms_at is null ata_null, accepted_terms_lang, link_policy::text lp from users where id='v3-usr'")
		if uRow.s("avatar_id") != "" || !uRow.b("atv_null") || !uRow.b("ata_null") || uRow.s("accepted_terms_lang") != "" || uRow.s("lp") != "{}" {
			t.Fatalf("unexpected legacy user defaults after v3->v17: %v", uRow)
		}

		// Jobs legacy default: tracked=false.
		if d3.one("select tracked from jobs where id='v3-job'").b("tracked") {
			t.Fatal("legacy job must default to tracked=false")
		}

		// Links v6/v7/v13 migration invariants.
		lAct := d3.one("select token, token_cipher, revoked is null live, hidden_at is null vis, reminded_for is null unrem from links where id='l-act'")
		if lAct.s("token") != digest(tokAct) || lAct.s("token_cipher") == "" || !lAct.b("live") || !lAct.b("vis") || !lAct.b("unrem") {
			t.Fatalf("unexpected upgraded l-act row: %v", lAct)
		}
		if plain, ok := unsealLinkToken("l-act", "v3-usr", lAct.s("token_cipher")); !ok || plain != tokAct {
			t.Fatalf("unsealLinkToken failed for upgraded l-act: ok=%v plain=%q", ok, plain)
		}
		lExp := d3.one("select token, token_cipher<>'' has_c, revoked is null live from links where id='l-exp'")
		if lExp.s("token") != digest(tokExp) || !lExp.b("has_c") || !lExp.b("live") {
			t.Fatalf("unexpected upgraded l-exp row: %v", lExp)
		}
		lRev := d3.one("select token, token_cipher, revoked is not null rev from links where id='l-rev'")
		if lRev.s("token") != digest(tokRev) || lRev.s("token_cipher") != "" || !lRev.b("rev") {
			t.Fatalf("unexpected upgraded l-rev row: %v", lRev)
		}
		lTr := d3.one("select token, token_cipher, revoked is not null rev from links where id='l-tr'")
		if lTr.s("token") != digest(tokTr) || lTr.s("token_cipher") != "" || !lTr.b("rev") {
			t.Fatalf("trashed-folder link must be revoked with empty cipher on v6 upgrade: %v", lTr)
		}

		// Visits & traffic v8 decoupling + backfill.
		if fkN := d3.one("select count(*) n from pg_constraint where contype='f' and confrelid='drive.links'::regclass and conrelid in ('drive.visits'::regclass,'drive.traffic'::regclass)").n("n"); fkN != 0 {
			t.Fatalf("v8 must decouple visits/traffic FKs to links, got %d remaining", fkN)
		}
		visRow := d3.one("select file, file_name, owner, ip, agent from visits where link='l-act'")
		if visRow.s("file") != "f-doc" || visRow.s("file_name") != "doc.txt" || visRow.s("owner") != "v3-usr" || visRow.s("ip") != "" || visRow.s("agent") != "" {
			t.Fatalf("unexpected backfilled legacy visit row: %v", visRow)
		}
		if trOwner := d3.one("select owner from traffic where link='l-act'").s("owner"); trOwner != "v3-usr" {
			t.Fatalf("unexpected backfilled legacy traffic owner: %q", trOwner)
		}

		// Pages v9/v14/v15 + page_builtin_state without spurious notification.
		for _, slug := range []string{"privacy", "terms"} {
			pr := d3.one("select published, titles::text ts, bodies::text bs, effective_at is not null has_eff, builtin_rev from pages where slug=$1", slug)
			if !pr.b("published") || pr.s("ts") != "{}" || pr.s("bs") != "{}" || !pr.b("has_eff") || pr.s("builtin_rev") == "" {
				t.Fatalf("unexpected upgraded legacy page %s: %v", slug, pr)
			}
			pv := d3.one("select version, state, title, body from page_versions where slug=$1 and version=1", slug)
			if pv == nil || pv.s("state") != "published" || pv.s("title") == "" || pv.s("body") == "" {
				t.Fatalf("missing backfilled page_versions v1 for %s: %v", slug, pv)
			}
		}
		if n := d3.one("select count(*) n from page_builtin_state where acked_rev=current_rev and current_rev<>''").n("n"); n != 2 {
			t.Fatalf("v3->v17 expected 2 acked page_builtin_state rows, got %d", n)
		}
		if n := d3.one("select count(*) n from notifications").n("n"); n != 0 {
			t.Fatalf("v3->v17 upgrade must not emit spurious builtin-update notifications, got %d", n)
		}

		// Space v10 folder_stats backfill (latest version 250B only, trashed folder isolated).
		fsDocs := d3.one("select bytes, file_count, trashed from folder_stats where folder='f-docs'")
		fsSub := d3.one("select bytes, file_count, trashed from folder_stats where folder='f-sub'")
		fsTr := d3.one("select bytes, file_count, trashed from folder_stats where folder='f-trash'")
		if fsDocs.n("bytes") != 250 || fsDocs.n("file_count") != 1 || fsDocs.b("trashed") ||
			fsSub.n("bytes") != 250 || fsSub.n("file_count") != 1 || fsSub.b("trashed") ||
			fsTr.n("bytes") != 500 || fsTr.n("file_count") != 1 || !fsTr.b("trashed") {
			t.Fatalf("unexpected folder_stats backfill: docs=%v sub=%v trash=%v", fsDocs, fsSub, fsTr)
		}

		// Audit/history v11 defaults + append-only trigger + settings defaults preserving custom values.
		audRow := d3.one("select role, ip, result, summary::text sm from audit where action='legacy-act'")
		if audRow.s("role") != "" || audRow.s("ip") != "" || audRow.s("result") != "" || audRow.s("sm") != "{}" {
			t.Fatalf("unexpected legacy audit row defaults: %v", audRow)
		}
		d3.rows("BEGIN")
		if p, ok := catchProblem(func() {
			d3.rows("update audit set action='tampered' where action='legacy-act'")
		}); !ok || p.status != 400 {
			d3.rows("ROLLBACK")
			t.Fatalf("v11 audit append-only trigger failed to block UPDATE: ok=%v %+v", ok, p)
		}
		d3.rows("ROLLBACK")
		histRow := d3.one("select after_vals is null av_null, ip from history where section='site' and version=1")
		if !histRow.b("av_null") || histRow.s("ip") != "" {
			t.Fatalf("unexpected legacy history row defaults: %v", histRow)
		}
		audCfg := d3.settings("audit")
		if audCfg.n("retentionDays") != 365 || audCfg.b("truncateIp") {
			t.Fatalf("unexpected settings.audit defaults: %v", audCfg)
		}
		lnkCfg := d3.settings("links")
		if lnkCfg.n("maxDays") != 60 || lnkCfg.n("visitDays") != 90 || lnkCfg.b("truncateIp") || lnkCfg.n("remindDays") != 1 {
			t.Fatalf("unexpected merged settings.links (must keep custom maxDays=60): %v", lnkCfg)
		}

		// Repo sync v16 default offline singleton.
		rs := d3.one("select about_schedule, update_schedule from repo_sync_state where singleton=true")
		if rs == nil || rs.s("about_schedule") != "off" || rs.s("update_schedule") != "off" {
			t.Fatalf("unexpected repo_sync_state defaults: %v", rs)
		}

		// Mail logs v29 (mail_002.sql) purpose constraint: replaces v12 check on upgraded legacy DB,
		// allows all 6 approved purposes (including 'invite'), and still rejects unapproved purposes (23514).
		purposeCons := d3.rows(`select c.conname, c.convalidated, pg_get_constraintdef(c.oid) def
			from pg_constraint c
			where c.conrelid='drive.mail_logs'::regclass
			  and c.contype='c'
			  and pg_get_constraintdef(c.oid) ilike '%purpose%'`)
		if len(purposeCons) != 1 || purposeCons[0].s("conname") != "mail_logs_purpose_check" || !purposeCons[0].b("convalidated") {
			t.Fatalf("v3->v29 upgraded DB expected single validated mail_logs_purpose_check, got %v", purposeCons)
		}
		approvedMailPurposes := []string{"test", "login", "reset", "verify", "security", "invite"}
		for _, p := range approvedMailPurposes {
			ins := d3.one(`insert into mail_logs(recipient_masked,purpose,channel,status,duration_ms,error_code,actor)
				values('sy***@example.test',$1,'smtp','sent',1,'','v3-sup') returning purpose`, p)
			if ins == nil || ins.s("purpose") != p {
				t.Fatalf("v3->v29 upgraded DB failed to write approved mail_logs purpose %q: %v", p, ins)
			}
		}
		if n := d3.one("select count(*) n from mail_logs").n("n"); n != int64(len(approvedMailPurposes)) {
			t.Fatalf("v3->v29 upgraded DB expected %d mail_logs rows, got %d", len(approvedMailPurposes), n)
		}
		d3.rows("BEGIN")
		var badPurposeSQLState string
		pBadPurpose, okBadPurpose := catchProblem(func() {
			defer func() { badPurposeSQLState = d3.lastSQLState }()
			d3.rows(`insert into mail_logs(recipient_masked,purpose,channel,status,duration_ms,error_code,actor)
				values('sy***@example.test','invalid_purpose','smtp','sent',1,'','v3-sup')`)
		})
		d3.rows("ROLLBACK")
		if !okBadPurpose || pBadPurpose.status != 400 || pBadPurpose.code != "invalid" || badPurposeSQLState != "23514" {
			t.Fatalf("v3->v29 mail_logs_purpose_check failed to reject unapproved purpose with 23514: ok=%v problem=%+v sqlstate=%q",
				okBadPurpose, pBadPurpose, badPurposeSQLState)
		}
		if n := d3.one("select count(*) n from mail_logs where purpose='invalid_purpose'").n("n"); n != 0 {
			t.Fatalf("rejected unapproved mail_logs purpose must not persist, got %d rows", n)
		}

		// C. Repeated restart is strictly idempotent (zero re-applied migrations, no double-hash, no duplicates).
		applied = nil
		onStorageMigrationApply = func(rev int64) { applied = append(applied, rev) }
		runStartupBootstrap(v3State)
		onStorageMigrationApply = nil
		if len(applied) != 0 {
			t.Fatalf("repeated restart must apply 0 migrations, got %v", applied)
		}
		if got := d3.one("select token from links where id='l-act'").s("token"); got != digest(tokAct) {
			t.Fatalf("repeated restart double-hashed link token: %q", got)
		}
		if n := d3.one("select count(*) n from page_versions").n("n"); n != 2 {
			t.Fatalf("repeated restart duplicated page_versions: %d", n)
		}
		if n := d3.one("select count(*) n from notifications").n("n"); n != 0 {
			t.Fatalf("repeated restart emitted spurious notifications: %d", n)
		}
		if n := d3.one("select count(*) n from mail_logs where purpose='invite'").n("n"); n != 1 {
			t.Fatalf("repeated restart lost or duplicated upgraded invite mail_logs row: %d", n)
		}
	})

	// 3. Existing populated legacy v17 DB -> mid-upgrade failure in v18..v29 (at rev 27) -> full rollback -> clean retry to v29 -> idempotent restart.
	t.Run("populated_v17_fail_at_v27_rollback_retry_and_idempotency", func(t *testing.T) {
		savedBulk, savedBox, savedTok, savedHook := bulk, box, token, onStorageMigrationApply
		defer func() {
			clearObservedDefaultMount()
			bulk, box, token, onStorageMigrationApply = savedBulk, savedBox, savedTok, savedHook
		}()
		v17State := filepath.Join(root, "upg-v17-state")
		v17BulkDir := filepath.Join(root, "upg-v17-bulk")
		for _, p := range []string{v17State, v17BulkDir} {
			if err := os.MkdirAll(p, 0700); err != nil {
				t.Fatal(err)
			}
		}
		keyBytes := bytes.Repeat([]byte{0x47}, 32)
		keyPath := filepath.Join(v17State, "master.key")
		if err := os.WriteFile(keyPath, keyBytes, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(keyPath, 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DRIVE_PG_DATABASE", "upg_v17")
		t.Setenv("DRIVE_STATE", v17State)
		v17BulkRoot, err := os.OpenRoot(v17BulkDir)
		if err != nil {
			t.Fatal(err)
		}
		defer v17BulkRoot.Close()
		bulk = v17BulkRoot

		// Seed authentic populated legacy v17 DB (schema_version 1..4, storage_revision 1..17).
		onStorageMigrationApply = nil
		d17 := connect()
		defer d17.close()
		d17.rows("BEGIN")
		d17.rows("CREATE SCHEMA drive; CREATE TABLE drive.schema_version(v int primary key)")
		for i, step := range schemaMigrations {
			d17.rows(step.sql)
			d17.rows("insert into schema_version values($1)", int64(i+1))
		}
		d17.rows("insert into installation(key_id) values($1)", digest(string(keyBytes)))
		d17.rows("CREATE TABLE drive.storage_revision(v int primary key)")
		for rev := int64(1); rev <= 17; rev++ {
			d17.applyStorageRevision(rev)
		}
		d17.addPool("default", "默认池", 0, 1)
		d17.rows(`insert into users(id,username,display_name,password,role,quota,pool) values
			('v17-sup','v17sup','V17 Super','invalid','superadmin',67108864,null),
			('v17-usr','v17usr','V17 User','invalid','user',67108864,'default')`)
		d17.rows(`insert into blobs(id,pool,size,hash) values('b17-1','default',128,'` + digest("v17-blob") + `')`)
		d17.rows(`insert into files(id,owner,parent,name,kind,author,deleted,deleted_by) values
			('f17-doc','v17-usr',null,'legacy-v17.txt','file','v17-usr',null,null)`)
		d17.rows(`insert into versions(id,file,blob,author) values('ver17-1','f17-doc','b17-1','v17-usr')`)
		d17.rows(`insert into favorites(uid,file) values('v17-usr','f17-doc')`)
		d17.rows(`insert into upload_receipts(id,uid,size,file,version) values('rcpt17','v17-usr',128,'f17-doc','ver17-1')`)
		d17.rows(`insert into shares(id,file,uid,permission) values('sh17','f17-doc','v17-sup','read')`)
		d17.rows(`insert into mail_logs(recipient_masked,purpose,channel,status,duration_ms,error_code,actor)
			values('ol***@example.test','security','smtp','sent',5,'','v17-sup')`)
		d17.rows(`update settings set vals=jsonb_set(vals,'{maxDays}','45'::jsonb) where section='links'`)
		d17.rows("COMMIT")

		// A. Inject mid-upgrade failure at rev 27 (after v18..v26 ran inside the tx):
		// verify rev 27 was genuinely reached before failing, and the entire tx rolled back cleanly.
		token = ""
		var failedAttemptApplied []int64
		reachedFailRev := false
		onStorageMigrationApply = func(rev int64) {
			failedAttemptApplied = append(failedAttemptApplied, rev)
			if rev == 27 {
				reachedFailRev = true
				fail(503, "database", "synthetic_v18_v29_mid_upgrade_failure")
			}
		}
		if p, ok := catchProblem(func() {
			runStartupBootstrap(v17State)
		}); !ok || p.status != 503 || p.code != "database" {
			t.Fatalf("v17->v29 failure at rev 27 expected 503 database, got ok=%v %+v", ok, p)
		}
		onStorageMigrationApply = nil

		if !reachedFailRev {
			t.Fatalf("failure injection never reached target rev 27; applied=%v", failedAttemptApplied)
		}
		wantFailedSeq := []int64{18, 19, 20, 21, 22, 23, 24, 25, 26, 27}
		if len(failedAttemptApplied) != len(wantFailedSeq) {
			t.Fatalf("expected failed attempt sequence %v, got %v", wantFailedSeq, failedAttemptApplied)
		}
		for i, wantRev := range wantFailedSeq {
			if failedAttemptApplied[i] != wantRev {
				t.Fatalf("failed attempt sequence mismatch at %d: got %v want %v", i, failedAttemptApplied, wantFailedSeq)
			}
		}

		// Version ledger must remain strictly {1..17}.
		if v := d17.one("select array_agg(v order by v)::text v from storage_revision").s("v"); v != "{1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17}" {
			t.Fatalf("rolled-back v17->v27 upgrade left partial storage_revision: %s", v)
		}
		// Actual tables & columns from v18..v28 must ALL be absent after rollback.
		for _, tbl := range []string{"user_groups", "user_group_members", "pool_rules", "media_metadata", "copy_jobs", "copy_items", "known_devices"} {
			if d17.one("select 1 x from information_schema.tables where table_schema='drive' and table_name=$1", tbl) != nil {
				t.Fatalf("rolled-back v17->v27 upgrade leaked table drive.%s", tbl)
			}
		}
		for _, tc := range [][2]string{
			{"links", "speed_bytes"},
			{"pools", "weight_mode"},
			{"upload_receipts", "conflict_copy"},
			{"shares", "note"},
			{"users", "delete_after"},
			{"users", "status_changed_at"},
			{"favorites", "created"},
		} {
			if d17.one("select 1 x from information_schema.columns where table_schema='drive' and table_name=$1 and column_name=$2", tc[0], tc[1]) != nil {
				t.Fatalf("rolled-back v17->v27 upgrade leaked column drive.%s.%s", tc[0], tc[1])
			}
		}
		// Pre-existing v17 data, custom settings, v12 mail_logs constraint & bootstrap files must remain intact.
		lnkRB := d17.one("select (vals->>'maxDays')::int max_days, vals->>'monthlyAction' is null no_ma from settings where section='links'")
		if lnkRB == nil || lnkRB.n("max_days") != 45 || !lnkRB.b("no_ma") {
			t.Fatalf("rolled-back v17->v27 upgrade mutated settings.links: %v", lnkRB)
		}
		if d17.one("select pool from users where id='v17-usr'").s("pool") != "default" ||
			d17.one("select name from files where id='f17-doc'").s("name") != "legacy-v17.txt" ||
			d17.one("select 1 x from favorites where uid='v17-usr' and file='f17-doc'") == nil ||
			d17.one("select 1 x from upload_receipts where id='rcpt17'") == nil ||
			d17.one("select 1 x from shares where id='sh17'") == nil ||
			d17.one("select count(*) n from mail_logs where purpose='security'").n("n") != 1 {
			t.Fatal("rolled-back v17->v27 upgrade lost or corrupted legacy v17 data")
		}
		d17.rows("BEGIN")
		var preV29InviteSQLState string
		pPreInvite, okPreInvite := catchProblem(func() {
			defer func() { preV29InviteSQLState = d17.lastSQLState }()
			d17.rows(`insert into mail_logs(recipient_masked,purpose,channel,status,duration_ms,error_code,actor)
				values('in***@example.test','invite','smtp','sent',1,'','v17-sup')`)
		})
		d17.rows("ROLLBACK")
		if !okPreInvite || pPreInvite.status != 400 || preV29InviteSQLState != "23514" {
			t.Fatalf("rolled-back v17 DB must still enforce v12 mail_logs purpose check (reject 'invite' 23514), got ok=%v %+v state=%q",
				okPreInvite, pPreInvite, preV29InviteSQLState)
		}
		if _, err := os.Stat(keyPath); err != nil {
			t.Fatalf("rolled-back v17->v27 upgrade must keep master.key: %v", err)
		}
		if _, err := os.Stat(filepath.Join(v17BulkDir, "default", ".drive")); err != nil {
			t.Fatalf("rolled-back v17->v27 upgrade must keep default/.drive: %v", err)
		}

		// B. Clean retry upgrades v17 -> v29 in strict ascending order 18..29 and preserves/backfills all legacy data.
		var applied []int64
		onStorageMigrationApply = func(rev int64) { applied = append(applied, rev) }
		token = ""
		runStartupBootstrap(v17State)
		onStorageMigrationApply = nil

		if len(applied) != 19 {
			t.Fatalf("v17->v36 retry expected 19 applied revisions (18..36), got %v", applied)
		}
		for i, rev := range applied {
			if rev != int64(i+18) {
				t.Fatalf("v17->v29 retry order mismatch at %d: got %v", i, applied)
			}
		}
		if token != "" {
			t.Fatal("populated v17->v29 upgraded instance must not issue a setup token")
		}
		if v := d17.one("select array_agg(v order by v)::text v from storage_revision").s("v"); v != "{1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,33,34,35,36}" {
			t.Fatalf("unexpected v17->v29 upgraded storage_revision: %s", v)
		}
		if lnkUp := d17.settings("links"); lnkUp.n("maxDays") != 45 || lnkUp.s("monthlyAction") != "reject" {
			t.Fatalf("v18 upgrade must preserve maxDays=45 and add monthlyAction='reject', got %v", lnkUp)
		}
		if prRow := d17.one("select pool_ids::text pids, allow_overflow from pool_rules where scope='user' and scope_id='v17-usr'"); prRow == nil || prRow.s("pids") != `["default"]` || prRow.b("allow_overflow") {
			t.Fatalf("v19 retry backfill failed for v17-usr: %v", prRow)
		}
		if d17.one("select 1 x from pool_rules where scope='user' and scope_id='v17-sup'") != nil {
			t.Fatal("v19 retry must not fabricate pool_rule for v17-sup with null pool")
		}
		if defPool := d17.one("select weight, weight_mode from pools where id='default'"); defPool == nil || defPool.n("weight") != 1 || defPool.s("weight_mode") != "manual" {
			t.Fatalf("v20 retry must preserve existing pool weight_mode='manual', got %v", defPool)
		}
		if d17.one("select 1 x from information_schema.columns where table_schema='drive' and table_name='links' and column_name='speed_bytes'") == nil ||
			d17.one("select 1 x from information_schema.tables where table_schema='drive' and table_name='media_metadata'") == nil ||
			d17.one("select 1 x from information_schema.tables where table_schema='drive' and table_name='copy_jobs'") == nil ||
			d17.one("select 1 x from information_schema.columns where table_schema='drive' and table_name='copy_items' and column_name='dest_pool'") == nil ||
			d17.one("select 1 x from information_schema.tables where table_schema='drive' and table_name='known_devices'") == nil {
			t.Fatal("v17->v29 retry missing expected v18/v21/v24/v25/v26 tables or columns")
		}
		if rcpt := d17.one("select conflict_copy, conflict_original_name, conflict_original_id from upload_receipts where id='rcpt17'"); rcpt == nil || rcpt.b("conflict_copy") || rcpt.s("conflict_original_name") != "" || rcpt.s("conflict_original_id") != "" {
			t.Fatalf("v22 retry legacy upload_receipts defaults mismatch: %v", rcpt)
		}
		if sh := d17.one("select note from shares where id='sh17'"); sh == nil || sh.s("note") != "" {
			t.Fatalf("v23 retry legacy shares.note mismatch: %v", sh)
		}
		if u27 := d17.one("select delete_after is null da_null, status_changed_at is null sc_null from users where id='v17-usr'"); u27 == nil || !u27.b("da_null") || !u27.b("sc_null") {
			t.Fatalf("v27 retry legacy users soft-delete columns must stay NULL: %v", u27)
		}
		favRow := d17.one("select created, created is not null has_created from favorites where uid='v17-usr' and file='f17-doc'")
		if favRow == nil || !favRow.b("has_created") || favRow.s("created") == "" {
			t.Fatalf("v28 retry must preserve legacy favorite and backfill created: %v", favRow)
		}
		favCreated := favRow.s("created")
		// v29 on pre-committed v12 mail_logs table: existing row preserved, 'invite' writable, invalid rejected with 23514.
		if insInv := d17.one(`insert into mail_logs(recipient_masked,purpose,channel,status,duration_ms,error_code,actor)
			values('in***@example.test','invite','smtp','sent',2,'','v17-sup') returning purpose`); insInv == nil || insInv.s("purpose") != "invite" {
			t.Fatalf("v29 retry failed to write 'invite' into upgraded v12 mail_logs: %v", insInv)
		}
		d17.rows("BEGIN")
		var v29BadSQLState string
		pV29Bad, okV29Bad := catchProblem(func() {
			defer func() { v29BadSQLState = d17.lastSQLState }()
			d17.rows(`insert into mail_logs(recipient_masked,purpose,channel,status,duration_ms,error_code,actor)
				values('in***@example.test','invalid_purpose','smtp','sent',1,'','v17-sup')`)
		})
		d17.rows("ROLLBACK")
		if !okV29Bad || pV29Bad.status != 400 || pV29Bad.code != "invalid" || v29BadSQLState != "23514" {
			t.Fatalf("v29 retry mail_logs_purpose_check failed to reject invalid_purpose (23514): ok=%v %+v state=%q",
				okV29Bad, pV29Bad, v29BadSQLState)
		}

		// C. Repeated restart after reaching v29 is strictly idempotent (zero re-applied migrations, no duplicates).
		applied = nil
		onStorageMigrationApply = func(rev int64) { applied = append(applied, rev) }
		runStartupBootstrap(v17State)
		onStorageMigrationApply = nil
		if len(applied) != 0 {
			t.Fatalf("v17->v29 repeated restart must apply 0 migrations, got %v", applied)
		}
		if d17.one("select count(*) n from pool_rules where scope='user'").n("n") != 1 ||
			d17.one("select created from favorites where uid='v17-usr' and file='f17-doc'").s("created") != favCreated ||
			d17.one("select count(*) n from mail_logs").n("n") != 2 ||
			d17.one("select count(*) n from users").n("n") != 2 ||
			d17.one("select count(*) n from files").n("n") != 1 {
			t.Fatal("v17->v29 repeated restart mutated or duplicated upgraded rows")
		}
	})
}

func TestNonDefaultActivePoolRestartResidualSentinelGuard(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "nd-sup", "superadmin", 64<<20)
	pinnedCookie := seedUserSession(d, "nd-pin", "user", 64<<20)
	unpinnedCookie := seedUserSession(d, "nd-any", "user", 64<<20)
	stateDir := filepath.Join(root, "postgres", "state")
	bulkRoot := filepath.Join(root, "postgres", "bulk")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	const (
		hddBad  = "nd-hdd-bad"
		hddSym  = "nd-hdd-sym"
		hddSame = "nd-hdd-same"
		hddRO   = "nd-hdd-ro"
		hddDrop = "nd-hdd-drop"
	)

	prevStat := statPoolFS
	savedTok := token
	t.Cleanup(func() {
		statPoolFS = prevStat
		token = savedTok
		clearObservedDefaultMount()
		for _, pid := range []string{hddBad, hddSym, hddSame, hddRO, hddDrop} {
			clearObservedSeparateMount(pid)
		}
	})

	d.addPool(hddBad, "Unmounted Residual Sentinel", 0, 1)
	d.addPool(hddSym, "Unmounted Symlink Sentinel", 0, 1)
	d.addPool(hddSame, "Legal Same Disk Pool", 0, 1)
	d.addPool(hddRO, "Legal Readonly Pool", 0, 1)
	d.rows("update pools set status='readonly' where id=$1", hddRO)

	badMarker := d.one("select marker from pools where id=$1", hddBad).s("marker")
	symMarker := d.one("select marker from pools where id=$1", hddSym).s("marker")

	// Simulate HDD unmounted at restart with residual old .drive + parent files in BULK_DIR/hddBad.
	badDir := filepath.Join(bulkRoot, hddBad)
	badSentinel := filepath.Join(badDir, ".drive")
	badKeepFile := filepath.Join(badDir, "parent-keep.dat")
	badPacksDir := filepath.Join(badDir, "packs")
	badKeepPack := filepath.Join(badPacksDir, "keep-pack")
	if err := os.WriteFile(badSentinel, []byte("stale-other-pool-marker"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badKeepFile, []byte("parent-residual-data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(badPacksDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badKeepPack, []byte("parent-residual-pack"), 0600); err != nil {
		t.Fatal(err)
	}

	// Simulate symlink .drive pointing to a valid marker file outside bulkRoot (must still be rejected).
	symDir := filepath.Join(bulkRoot, hddSym)
	symSentinel := filepath.Join(symDir, ".drive")
	symTarget := filepath.Join(root, "external-valid-marker")
	if err := os.WriteFile(symTarget, []byte(symMarker), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(symSentinel); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(symTarget, symSentinel); err != nil {
		t.Fatal(err)
	}

	assertBadResidualUntouched := func(stage string) {
		t.Helper()
		ents, err := os.ReadDir(badDir)
		if err != nil {
			t.Fatalf("%s: ReadDir(hddBad): %v", stage, err)
		}
		names := make([]string, 0, len(ents))
		for _, e := range ents {
			names = append(names, e.Name())
		}
		if strings.Join(names, ",") != ".drive,packs,parent-keep.dat" {
			t.Fatalf("%s: hddBad entries mutated: got %v", stage, names)
		}
		if got, err := os.ReadFile(badSentinel); err != nil || string(got) != "stale-other-pool-marker" {
			t.Fatalf("%s: hddBad/.drive mutated: err=%v got=%q", stage, err, string(got))
		}
		if got, err := os.ReadFile(badKeepFile); err != nil || string(got) != "parent-residual-data" {
			t.Fatalf("%s: hddBad/parent-keep.dat mutated: err=%v got=%q", stage, err, string(got))
		}
		pEnts, err := os.ReadDir(badPacksDir)
		if err != nil || len(pEnts) != 1 || pEnts[0].Name() != "keep-pack" {
			t.Fatalf("%s: hddBad/packs mutated: err=%v ents=%v", stage, err, pEnts)
		}
		if got, err := os.ReadFile(badKeepPack); err != nil || string(got) != "parent-residual-pack" {
			t.Fatalf("%s: hddBad/packs/keep-pack mutated: err=%v got=%q", stage, err, string(got))
		}
	}
	assertSymResidualUntouched := func(stage string) {
		t.Helper()
		info, err := os.Lstat(symSentinel)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s: hddSym/.drive symlink mutated: err=%v mode=%v", stage, err, info)
		}
		if got, err := os.ReadFile(symTarget); err != nil || string(got) != symMarker {
			t.Fatalf("%s: symlink target mutated: err=%v got=%q", stage, err, string(got))
		}
	}

	bulkDev, defDev, dropDev := uint64(101), uint64(101), uint64(505)
	statPoolFS = func(path string) (fsStats, error) {
		switch filepath.Base(path) {
		case "default":
			return fsStats{dev: defDev, free: 500 << 20, rawWritable: 400 << 20}, nil
		case hddDrop:
			return fsStats{dev: dropDev, free: 500 << 20, rawWritable: 400 << 20}, nil
		default:
			return fsStats{dev: bulkDev, free: 500 << 20, rawWritable: 400 << 20}, nil
		}
	}

	// 1. Clean restart on installed DB: startup succeeds, non-default pools with residual/symlink .drive stay untouched.
	clearObservedDefaultMount()
	for _, pid := range []string{hddBad, hddSym, hddSame, hddRO} {
		clearObservedSeparateMount(pid)
	}
	runStartupBootstrap(stateDir)
	assertBadResidualUntouched("after restart")
	assertSymResidualUntouched("after restart")

	// 2. Pool snapshot reports hddBad/hddSym offline, hddSame writable same_fs_as_bulk, hddRO readonly.
	snap := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	for _, pid := range []string{hddBad, hddSym} {
		it := findPoolItem(t, snap, pid)
		if it.b("sentinelOk") || it.b("canWrite") || it.s("effectiveStatus") != "unavailable" || it.s("unavailableReason") != "offline" {
			t.Fatalf("expected %s unavailable/offline with sentinelOk=false: %v", pid, it)
		}
	}
	if it := findPoolItem(t, snap, hddSame); it.s("mountStatus") != "same_fs_as_bulk" || !it.b("sentinelOk") || !it.b("canWrite") {
		t.Fatalf("legal same-disk pool must remain writable: %v", it)
	}
	if it := findPoolItem(t, snap, hddRO); !it.b("sentinelOk") || it.s("effectiveStatus") != "readonly" || it.b("canWrite") {
		t.Fatalf("readonly pool status mismatch: %v", it)
	}

	// 3. Uploads, in-flight resume/complete, active probe, replicate/migrate, staging & GC must all refuse hddBad/hddSym without touching parent disk.
	if r := callDrive("PATCH", "/api/v1/admin/users/nd-pin", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, hddBad)), jsonHdr); r.Code != 200 {
		t.Fatalf("pin user to hddBad: %d %s", r.Code, r.Body.String())
	}
	mb, mct := multipartBody(t, "", "blocked.txt", []byte("must-not-land-on-parent"))
	if r := callDrive("POST", "/api/v1/files", pinnedCookie, mb, map[string]string{"Content-Type": mct}); r.Code != 503 || !strings.Contains(r.Body.String(), `"pool_unavailable"`) {
		t.Fatalf("multipart upload to hddBad expected 503 pool_unavailable, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/upload/tus", pinnedCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "16",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "blocked-tus.bin"}),
	}); r.Code != 503 || !strings.Contains(r.Body.String(), `"pool_unavailable"`) {
		t.Fatalf("tus create to hddBad expected 503 pool_unavailable, got %d %s", r.Code, r.Body.String())
	}
	// Pre-restart in-flight tus upload bound to hddBad must fail 503 offline on HEAD/PATCH/complete.
	d.rows(`insert into uploads(id,uid,owner,parent,name,pool,size,pos,conflict,expires,deadline,tus)
		values('up-pre-bad','nd-pin','nd-pin','','inflight.bin',$1,16,0,'',now()+interval '1 hour',now()+interval '1 day',true)`, hddBad)
	if r := callDrive("HEAD", "/api/upload/tus/up-pre-bad", pinnedCookie, nil, map[string]string{"Tus-Resumable": "1.0.0"}); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
		t.Fatalf("in-flight HEAD on hddBad expected 503 offline, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/upload/tus/up-pre-bad", pinnedCookie, bytes.NewReader([]byte("0123456789abcdef")), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	}); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
		t.Fatalf("in-flight PATCH on hddBad expected 503 offline, got %d %s", r.Code, r.Body.String())
	}
	d.rows("delete from uploads where id='up-pre-bad'")

	// Active probes on hddBad & hddSym fail 503 offline without creating .probe-*.
	for _, pid := range []string{hddBad, hddSym} {
		if r := callDrive("POST", "/api/v1/admin/pools/"+pid+"/probe", superCookie, nil, nil); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
			t.Fatalf("probe %s expected 503 offline, got %d %s", pid, r.Code, r.Body.String())
		}
	}

	// Unpinned upload succeeds on a healthy pool (never hddBad/hddSym).
	okBody, okCT := multipartBody(t, "", "healthy.txt", []byte("healthy-pool-data"))
	okUp := callDrive("POST", "/api/v1/files", unpinnedCookie, okBody, map[string]string{"Content-Type": okCT})
	if okUp.Code != 200 {
		t.Fatalf("unpinned upload expected 200, got %d %s", okUp.Code, okUp.Body.String())
	}
	okFileID := decodeJSON(t, okUp).s("id")
	okPool := d.one("select pool from tree where id=$1", okFileID).s("pool")
	if okPool == hddBad || okPool == hddSym {
		t.Fatalf("unpinned upload must never select offline pool, got %q", okPool)
	}

	// Queue replicate/migrate targeting hddBad fails 503 offline; pre-queued job fails cleanly on runJob without writing to hddBad.
	if r := callDrive("POST", "/api/v1/admin/pools/"+okPool+"/replicate", superCookie, strings.NewReader(fmt.Sprintf(`{"targetId":%q}`, hddBad)), jsonHdr); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
		t.Fatalf("replicate -> hddBad expected 503 offline, got %d %s", r.Code, r.Body.String())
	}
	d.rows("insert into jobs(id,kind,source,target,status,tracked) values('job-pre-bad','replicate',$1,$2,'queued',true)", okPool, hddBad)
	d.rows("BEGIN")
	d.runJob()
	d.rows("COMMIT")
	if st := d.one("select status from jobs where id='job-pre-bad'").s("status"); st != "failed" {
		t.Fatalf("pre-queued job targeting hddBad expected failed, got %q", st)
	}
	d.rows("delete from jobs where id='job-pre-bad'")

	// Background cleanStaging, collectGarbage, and post-commit unlinkPacks must all skip hddBad and keep parent files intact.
	d.rows("insert into packed_staging(pool,blob) values($1,'parent-keep.dat')", hddBad)
	d.rows("insert into garbage(pool,object,eligible) values($1,'parent-keep.dat',now()-interval '1 minute')", hddBad)
	d.rows("insert into packs(id,pool,bytes,dead,sealed) values('keep-pack',$1,64,64,true)", hddBad)
	d.cleanStaging()
	d.collectGarbage()
	unlinkPacks([]packRef{{pool: hddBad, pack: "keep-pack", marker: badMarker}})
	if d.one("select blob from packed_staging where pool=$1 and blob='parent-keep.dat'", hddBad) == nil ||
		d.one("select object from garbage where pool=$1 and object='parent-keep.dat'", hddBad) == nil ||
		d.one("select id from packs where pool=$1 and id='keep-pack'", hddBad) == nil {
		t.Fatal("GC/staging cleanup must retain DB ledgers for sentinel-mismatched pool")
	}
	assertBadResidualUntouched("after uploads/probe/job/gc/unlinkPacks")
	assertSymResidualUntouched("after probe")

	// 4. DELETE /admin/pools on hddBad/hddSym:
	//    - With empty pack row still present: MUST fail 503 offline without touching parent disk or deleting rows.
	//    - Once pack/staging/garbage rows are gone: DB retirement returns 204 (no permanent block) while cleanupRetiredPoolDir
	//      skips disk deletion and preserves residual .drive, parent files, and mountpoint directory unchanged.
	d.rows("delete from packed_staging where pool=$1", hddBad)
	d.rows("delete from garbage where pool=$1", hddBad)
	d.rows("update users set pool=null where id='nd-pin'")
	if r := callDrive("DELETE", "/api/v1/admin/pools/"+hddBad, superCookie, nil, nil); r.Code != 503 || !strings.Contains(r.Body.String(), `"offline"`) {
		t.Fatalf("DELETE hddBad with registered empty pack expected 503 offline, got %d %s", r.Code, r.Body.String())
	}
	if d.one("select id from pools where id=$1", hddBad) == nil || d.one("select id from packs where pool=$1 and id='keep-pack'", hddBad) == nil {
		t.Fatal("rejected DELETE with empty pack must preserve pools and packs rows")
	}
	assertBadResidualUntouched("after rejected DELETE with empty pack")

	d.rows("delete from packs where pool=$1", hddBad)
	if r := callDrive("DELETE", "/api/v1/admin/pools/"+hddBad, superCookie, nil, nil); r.Code != 204 {
		t.Fatalf("DELETE empty hddBad expected 204, got %d %s", r.Code, r.Body.String())
	}
	assertBadResidualUntouched("after DELETE empty hddBad")

	if r := callDrive("DELETE", "/api/v1/admin/pools/"+hddSym, superCookie, nil, nil); r.Code != 204 {
		t.Fatalf("DELETE empty hddSym expected 204, got %d %s", r.Code, r.Body.String())
	}
	assertSymResidualUntouched("after DELETE empty hddSym")

	// 5. Runtime mount_lost (even with an identical .drive copy on parent disk): DELETE + unlinkPacks preserve parent dir & .drive.
	d.addPool(hddDrop, "Runtime Mount Lost Pool", 0, 1)
	dropMarker := d.one("select marker from pools where id=$1", hddDrop).s("marker")
	dropPacksDir := filepath.Join(bulkRoot, hddDrop, "packs")
	dropPackFile := filepath.Join(dropPacksDir, "drop-pack")
	if err := os.MkdirAll(dropPacksDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dropPackFile, []byte("parent-drop-pack"), 0600); err != nil {
		t.Fatal(err)
	}
	d.observeLocalPoolsAtStartup() // records hddDrop as separate_fs (dev=505 != bulkDev=101)
	dropDev = 101                  // unmount back to parent FS with identical .drive still present!

	d.rows("insert into packs(id,pool,bytes,dead,sealed) values('drop-pack',$1,64,64,true)", hddDrop)
	unlinkPacks([]packRef{{pool: hddDrop, pack: "drop-pack", marker: dropMarker}})
	if _, err := os.Stat(dropPackFile); err != nil {
		t.Fatalf("unlinkPacks on mount_lost pool must preserve pack file, err=%v", err)
	}
	if r := callDrive("DELETE", "/api/v1/admin/pools/"+hddDrop, superCookie, nil, nil); r.Code != 503 || !strings.Contains(r.Body.String(), `"mount"`) {
		t.Fatalf("DELETE mount_lost hddDrop with empty pack expected 503 mount, got %d %s", r.Code, r.Body.String())
	}
	d.rows("delete from packs where pool=$1", hddDrop)
	if r := callDrive("DELETE", "/api/v1/admin/pools/"+hddDrop, superCookie, nil, nil); r.Code != 204 {
		t.Fatalf("DELETE empty mount_lost hddDrop expected 204, got %d %s", r.Code, r.Body.String())
	}
	if got, err := os.ReadFile(filepath.Join(bulkRoot, hddDrop, ".drive")); err != nil || string(got) != dropMarker {
		t.Fatalf("DELETE mount_lost hddDrop must preserve parent .drive, err=%v got=%q", err, string(got))
	}
	if got, err := os.ReadFile(dropPackFile); err != nil || string(got) != "parent-drop-pack" {
		t.Fatalf("DELETE mount_lost hddDrop must preserve parent pack file, err=%v got=%q", err, string(got))
	}

	// 6. Pool registration rollback must NOT remove a pre-existing directory/old .drive when addPool rejects 409 pool_dir_exists.
	preDir := filepath.Join(bulkRoot, "preexist-pool")
	preSentinel := filepath.Join(preDir, ".drive")
	if err := os.MkdirAll(preDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(preSentinel, []byte("keep-preexisting-sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	createdCalled := false
	if p, ok := catchProblem(func() {
		d.registerPool("preexist-pool", "Preexist", "local", 0, 1, func() { createdCalled = true })
	}); !ok || p.status != 409 || p.code != "pool_dir_exists" {
		t.Fatalf("registerPool over existing dir expected 409 pool_dir_exists, got ok=%v %+v", ok, p)
	}
	if createdCalled {
		t.Fatal("onDirCreated rollback hook must not fire when addPool rejects existing dir")
	}
	if got, err := os.ReadFile(preSentinel); err != nil || string(got) != "keep-preexisting-sentinel" {
		t.Fatalf("pre-existing .drive must stay untouched after 409 pool_dir_exists, err=%v got=%q", err, string(got))
	}

	// 7. Legal same-disk pool (hddSame) and readonly pool (hddRO) keep normal behavior; healthy retirement removes dir cleanly.
	if r := callDrive("PATCH", "/api/v1/admin/users/nd-pin", superCookie, strings.NewReader(fmt.Sprintf(`{"poolId":%q}`, hddSame)), jsonHdr); r.Code != 200 {
		t.Fatalf("pin user to hddSame: %d %s", r.Code, r.Body.String())
	}
	sameData := []byte("same-disk-pool-ok")
	sb, sct := multipartBody(t, "", "same.txt", sameData)
	sUp := callDrive("POST", "/api/v1/files", pinnedCookie, sb, map[string]string{"Content-Type": sct})
	if sUp.Code != 200 {
		t.Fatalf("upload to legal same-disk pool failed: %d %s", sUp.Code, sUp.Body.String())
	}
	sFileID := decodeJSON(t, sUp).s("id")
	if d.one("select pool from tree where id=$1", sFileID).s("pool") != hddSame {
		t.Fatalf("expected file stored on %s", hddSame)
	}
	if dl := callDrive("GET", "/api/v1/files/"+sFileID+"/download", pinnedCookie, nil, nil); dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), sameData) {
		t.Fatalf("download from legal same-disk pool failed: %d %q", dl.Code, dl.Body.String())
	}

	if pr := callDrive("POST", "/api/v1/admin/pools/"+hddRO+"/probe", superCookie, nil, nil); pr.Code != 200 || decodeJSON(t, pr).s("writeProbe") != "skipped_readonly" {
		t.Fatalf("readonly pool probe expected 200 skipped_readonly, got %d %s", pr.Code, pr.Body.String())
	}
	if r := callDrive("DELETE", "/api/v1/admin/pools/"+hddRO, superCookie, nil, nil); r.Code != 204 {
		t.Fatalf("healthy readonly pool retirement expected 204, got %d %s", r.Code, r.Body.String())
	}
	if _, err := os.Stat(filepath.Join(bulkRoot, hddRO)); !os.IsNotExist(err) {
		t.Fatalf("healthy retired pool directory expected removed, err=%v", err)
	}
}

func TestBackupDirUnavailableManualScheduledAndPrevReadyProtection(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "bk-unavail-sup", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	stateDir := filepath.Join(root, "postgres", "state")
	backupDir := filepath.Join(root, "backup-vol")
	movedDir := filepath.Join(root, "backup-vol-detached")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_STATE", stateDir)
	t.Setenv("DRIVE_BACKUP", backupDir)

	prevAccess := checkDirAccess
	t.Cleanup(func() {
		checkDirAccess = prevAccess
		_ = os.Chmod(backupDir, 0700)
		_ = os.Chmod(movedDir, 0700)
	})

	// Seed a synthetic file so snapshots include real sealed blob data.
	fb, fct := multipartBody(t, "", "bk-note.txt", []byte("backup-unavail-payload"))
	if up := callDrive("POST", "/api/v1/files", superCookie, fb, map[string]string{"Content-Type": fct}); up.Code != 200 {
		t.Fatalf("upload seed file: %d %s", up.Code, up.Body.String())
	}

	// Enable scheduled backups while DRIVE_BACKUP is healthy 0700.
	cfg0 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/backup", superCookie, nil, nil))
	enRec := callDrive("PATCH", "/api/v1/admin/settings/backup", superCookie,
		strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"enabled":true,"intervalHours":1,"retainDays":7}}`, cfg0.n("version"))), jsonHdr)
	if enRec.Code != 200 {
		t.Fatalf("enable backup settings: %d %s", enRec.Code, enRec.Body.String())
	}

	// Create two valid ready snapshots via the real HTTP queue + worker step: snapOld (expired) and snapPrev (latest ready).
	qOld := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if qOld.Code != 200 {
		t.Fatalf("queue snapOld: %d %s", qOld.Code, qOld.Body.String())
	}
	snapOld := decodeJSON(t, qOld).s("id")
	runBackupWorkerStep()
	if st := d.one("select status from snapshots where id=$1", snapOld).s("status"); st != "ready" {
		t.Fatalf("expected snapOld ready, got %s", st)
	}

	qPrev := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if qPrev.Code != 200 {
		t.Fatalf("queue snapPrev: %d %s", qPrev.Code, qPrev.Body.String())
	}
	snapPrev := decodeJSON(t, qPrev).s("id")
	runBackupWorkerStep()
	if st := d.one("select status from snapshots where id=$1", snapPrev).s("status"); st != "ready" {
		t.Fatalf("expected snapPrev ready, got %s", st)
	}

	// Age snapOld past retainDays (15d) and age snapPrev past both intervalHours (2h) and weekly re-verify (8d).
	d.rows("update snapshots set created=now()-interval '15 days', verified=now()-interval '10 days' where id=$1", snapOld)
	d.rows("update snapshots set created=now()-interval '2 hours', verified=now()-interval '8 days' where id=$1", snapPrev)

	// 1. Detach/remove DRIVE_BACKUP directory after backup is already enabled.
	if err := os.Rename(backupDir, movedDir); err != nil {
		t.Fatal(err)
	}

	// Manual POST /admin/backup must reject with 503 backup, never queue or leak host path.
	manMissing := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if manMissing.Code != 503 || decodeJSON(t, manMissing).s("code") != "backup" || strings.Contains(manMissing.Body.String(), root) {
		t.Fatalf("manual backup with missing dir expected 503 backup without host path, got %d %s", manMissing.Code, manMissing.Body.String())
	}
	if cnt := d.one("select count(*) n from snapshots").n("n"); cnt != 2 {
		t.Fatalf("rejected manual backup must not insert snapshot row, got count=%d", cnt)
	}

	// Keeping enabled=true via PATCH must also reject with 503 backup.
	cfg1 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/backup", superCookie, nil, nil))
	if bs, ok := cfg1["backupStatus"].(map[string]any); !ok || bs["enabled"] != true || bs["dirReady"] != false || bs["dirCode"] != "unreadable" {
		t.Fatalf("GET /admin/settings/backup expected enabled=true dirReady=false dirCode=unreadable, got %v", cfg1)
	}
	rePatch := callDrive("PATCH", "/api/v1/admin/settings/backup", superCookie,
		strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"enabled":true,"intervalHours":2,"retainDays":7}}`, cfg1.n("version"))), jsonHdr)
	if rePatch.Code != 503 || decodeJSON(t, rePatch).s("code") != "backup" {
		t.Fatalf("PATCH enabled=true while dir missing expected 503 backup, got %d %s", rePatch.Code, rePatch.Body.String())
	}

	// Online verify while dir missing must fail cleanly without altering snapPrev status.
	vMiss := callDrive("POST", "/api/v1/admin/backup/"+snapPrev+"/verify", superCookie, nil, nil)
	if vMiss.Code != 503 || decodeJSON(t, vMiss).s("code") != "backup" {
		t.Fatalf("verify while dir missing expected 503 backup, got %d %s", vMiss.Code, vMiss.Body.String())
	}
	if st := d.one("select status from snapshots where id=$1", snapPrev).s("status"); st != "ready" {
		t.Fatalf("verify failure on unavailable dir must preserve snapPrev ready, got %s", st)
	}

	// Scheduled worker tick 1: queues a new snapshot, fails it with clear reason, never marks ready, preserves snapPrev & snapOld.
	beforeNotif := d.one("select count(*) n from notifications where uid='bk-unavail-sup'").n("n")
	runBackupWorkerStep()
	afterNotif := d.one("select count(*) n from notifications where uid='bk-unavail-sup'").n("n")
	if afterNotif <= beforeNotif {
		t.Fatalf("expected superadmin failure notification on failed scheduled backup, before=%d after=%d", beforeNotif, afterNotif)
	}
	latestRow := d.one("select id,status,error from snapshots order by created desc limit 1")
	if latestRow.s("id") == snapPrev || latestRow.s("status") != "failed" || latestRow.s("error") == "" {
		t.Fatalf("scheduled backup with missing dir expected new failed row with error, got %v", latestRow)
	}
	if st := d.one("select status from snapshots where id=$1", snapPrev).s("status"); st != "ready" {
		t.Fatalf("tick 1 must preserve previous ready snapshot snapPrev, got %s", st)
	}

	// Scheduled worker tick 2 (within intervalHours=1): reaches weekly re-verify + retention; must NOT downgrade snapPrev or delete snapOld!
	runBackupWorkerStep()
	if cnt := d.one("select count(*) n from snapshots").n("n"); cnt != 3 {
		t.Fatalf("tick 2 within intervalHours must not queue extra row or delete snapOld, got count=%d", cnt)
	}
	if st := d.one("select status from snapshots where id=$1", snapPrev).s("status"); st != "ready" {
		t.Fatalf("tick 2 weekly re-verify on unavailable dir must NOT mark snapPrev failed, got %s", st)
	}
	if st := d.one("select status from snapshots where id=$1", snapOld).s("status"); st != "ready" {
		t.Fatalf("tick 2 on unavailable dir must preserve snapOld, got %s", st)
	}

	// Dashboard & GET /admin/backup must surface both dirReady=false and latest failed while preserving lastBackup.
	dashMiss := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bsDash, ok := dashMiss["backupStatus"].(map[string]any)
	latestDash, lok := bsDash["latest"].(map[string]any)
	if !ok || !lok || dashMiss["lastBackup"] == nil || bsDash["dirReady"] != false || bsDash["dirCode"] != "unreadable" || latestDash["status"] != "failed" {
		t.Fatalf("dashboard must preserve lastBackup while reporting dirReady=false & latest failed: %v", dashMiss)
	}
	listMiss := decodeJSON(t, callDrive("GET", "/api/v1/admin/backup", superCookie, nil, nil))
	if bsList, ok := listMiss["backupStatus"].(map[string]any); !ok || bsList["dirReady"] != false || bsList["dirCode"] != "unreadable" {
		t.Fatalf("GET /admin/backup must report live backupStatus dirReady=false: %v", listMiss)
	}

	// 2. Restore directory with overly-permissive mode 0755 -> dirReady=false (permissions), manual backup returns 503 backup (not 403 forbidden).
	if err := os.Rename(movedDir, backupDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backupDir, 0755); err != nil {
		t.Fatal(err)
	}
	listPerm := decodeJSON(t, callDrive("GET", "/api/v1/admin/backup", superCookie, nil, nil))
	if bsPerm, ok := listPerm["backupStatus"].(map[string]any); !ok || bsPerm["dirReady"] != false || bsPerm["dirCode"] != "permissions" {
		t.Fatalf("0755 backup dir expected dirReady=false dirCode=permissions, got %v", listPerm)
	}
	manPerm := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if manPerm.Code != 503 || decodeJSON(t, manPerm).s("code") != "backup" {
		t.Fatalf("0755 backup dir manual POST expected 503 backup, got %d %s", manPerm.Code, manPerm.Body.String())
	}
	runBackupWorkerStep()
	if st := d.one("select status from snapshots where id=$1", snapPrev).s("status"); st != "ready" {
		t.Fatalf("0755 backup dir worker tick must preserve snapPrev ready, got %s", st)
	}

	// 3. Read-only mode (0500) and simulated :ro mount (0700 + EROFS on write): reject writes, keep read-only verify & preserve snapshots.
	if err := os.Chmod(backupDir, 0500); err != nil {
		t.Fatal(err)
	}
	list0500 := decodeJSON(t, callDrive("GET", "/api/v1/admin/backup", superCookie, nil, nil))
	if bs0500, ok := list0500["backupStatus"].(map[string]any); !ok || bs0500["dirReady"] != false || bs0500["dirCode"] != "unreadable" {
		t.Fatalf("0500 backup dir expected dirReady=false dirCode=unreadable, got %v", list0500)
	}
	man0500 := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if man0500.Code != 503 || decodeJSON(t, man0500).s("code") != "backup" {
		t.Fatalf("0500 backup dir manual POST expected 503 backup, got %d %s", man0500.Code, man0500.Body.String())
	}
	if vRO := callDrive("POST", "/api/v1/admin/backup/"+snapPrev+"/verify", superCookie, nil, nil); vRO.Code != 200 || !decodeJSON(t, vRO).b("verified") {
		t.Fatalf("read-only 0500 backup dir must still allow snapshot verify, got %d %s", vRO.Code, vRO.Body.String())
	}

	if err := os.Chmod(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	d.rows("update snapshots set verified=now()-interval '8 days' where id=$1", snapPrev)
	resolvedBackupDir, err := filepath.EvalSymlinks(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	checkDirAccess = func(path string, mode uint32) error {
		if path == resolvedBackupDir && mode&2 != 0 {
			return syscall.EROFS
		}
		return prevAccess(path, mode)
	}
	listEROFS := decodeJSON(t, callDrive("GET", "/api/v1/admin/backup", superCookie, nil, nil))
	if bsRO, ok := listEROFS["backupStatus"].(map[string]any); !ok || bsRO["dirReady"] != false || bsRO["dirCode"] != "unreadable" {
		t.Fatalf("EROFS backup dir expected dirReady=false dirCode=unreadable, got %v", listEROFS)
	}
	manEROFS := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if manEROFS.Code != 503 || decodeJSON(t, manEROFS).s("code") != "backup" {
		t.Fatalf("EROFS backup dir manual POST expected 503 backup, got %d %s", manEROFS.Code, manEROFS.Body.String())
	}
	runBackupWorkerStep()
	if st := d.one("select status from snapshots where id=$1", snapPrev).s("status"); st != "ready" {
		t.Fatalf("EROFS worker tick must keep snapPrev ready, got %s", st)
	}
	if d.one("select id from snapshots where id=$1", snapOld) == nil {
		t.Fatal("EROFS worker tick must not delete expired snapOld row when backup dir is read-only")
	}

	// 4. Restore writable 0700 access: snapPrev verifies intact, new manual snapshot succeeds, and disabling backup works even when DRIVE_BACKUP is unset.
	checkDirAccess = prevAccess
	if vOk := callDrive("POST", "/api/v1/admin/backup/"+snapPrev+"/verify", superCookie, nil, nil); vOk.Code != 200 || !decodeJSON(t, vOk).b("verified") {
		t.Fatalf("recovered backup dir must verify preserved snapPrev, got %d %s", vOk.Code, vOk.Body.String())
	}
	qRec := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if qRec.Code != 200 {
		t.Fatalf("recovered manual POST /admin/backup failed: %d %s", qRec.Code, qRec.Body.String())
	}
	snapRecovered := decodeJSON(t, qRec).s("id")
	runBackupWorkerStep()
	if st := d.one("select status from snapshots where id=$1", snapRecovered).s("status"); st != "ready" {
		t.Fatalf("recovered snapshot expected ready, got %s", st)
	}

	t.Setenv("DRIVE_BACKUP", "")
	cfgUnset := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/backup", superCookie, nil, nil))
	if bsU, ok := cfgUnset["backupStatus"].(map[string]any); !ok || bsU["dirReady"] != false || bsU["dirCode"] != "not_configured" {
		t.Fatalf("unset DRIVE_BACKUP expected dirReady=false dirCode=not_configured, got %v", cfgUnset)
	}
	disRec := callDrive("PATCH", "/api/v1/admin/settings/backup", superCookie,
		strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"enabled":false,"intervalHours":1,"retainDays":7}}`, cfgUnset.n("version"))), jsonHdr)
	if disRec.Code != 200 {
		t.Fatalf("superadmin must be able to disable scheduled backup while DRIVE_BACKUP is unavailable, got %d %s", disRec.Code, disRec.Body.String())
	}
}

func TestBackupSameDiskSplitParentAndMultiLocalPools(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "bk-sd-sup", "superadmin", 64<<20)
	stateDir := filepath.Join(root, "postgres", "state")
	backupDir := filepath.Join(root, "backup-hdd")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_STATE", stateDir)
	t.Setenv("DRIVE_BACKUP", backupDir)

	resolvedBackup, err := filepath.EvalSymlinks(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	bulkRoot := filepath.Join(root, "postgres", "bulk")
	defaultPath := filepath.Join(bulkRoot, "default")
	hdd2ID := "bk-sd-hdd2"
	hdd2Path := filepath.Join(bulkRoot, hdd2ID)

	prevStat := statPoolFS
	t.Cleanup(func() {
		statPoolFS = prevStat
		clearObservedSeparateMount(hdd2ID)
	})

	poolIDs := func(raw any) []string {
		arr, ok := raw.([]any)
		if !ok {
			return nil
		}
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				out = append(out, M(m).s("id"))
			}
		}
		return out
	}

	// 1. Split parent (BULK_DIR on SSD dev=10) with BULK_DIR/default and DRIVE_BACKUP on same HDD (dev=20):
	//    must flag sameDisk=true (same_fs_as_bulk), never fooled by SSD parent directory.
	var backupDev uint64 = 20
	var defaultErr, hdd2Err error
	statPoolFS = func(path string) (fsStats, error) {
		switch path {
		case bulkRoot, bulk.Name():
			return fsStats{dev: 10, fsType: 0xef53, free: 200 << 20, rawWritable: 180 << 20}, nil
		case defaultPath, filepath.Join(bulk.Name(), "default"):
			if defaultErr != nil {
				return fsStats{}, defaultErr
			}
			return fsStats{dev: 20, fsType: 0xef53, free: 500 << 20, rawWritable: 450 << 20}, nil
		case hdd2Path, filepath.Join(bulk.Name(), hdd2ID):
			if hdd2Err != nil {
				return fsStats{}, hdd2Err
			}
			return fsStats{dev: 30, fsType: 0xef53, free: 500 << 20, rawWritable: 450 << 20}, nil
		case backupDir, resolvedBackup:
			return fsStats{dev: backupDev, fsType: 0xef53, free: 500 << 20, rawWritable: 450 << 20}, nil
		default:
			return prevStat(path)
		}
	}

	dash1 := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bs1, ok := dash1["backupStatus"].(map[string]any)
	if !ok || bs1["dirReady"] != true || bs1["sameDisk"] != true || bs1["dirCode"] != "same_fs_as_bulk" {
		t.Fatalf("split SSD parent + HDD default/backup expected sameDisk=true same_fs_as_bulk, got %v", bs1)
	}
	if ids := poolIDs(bs1["sameDiskPools"]); len(ids) != 1 || ids[0] != "default" {
		t.Fatalf("expected sameDiskPools=[default], got %v", ids)
	}
	dirReady1, same1, st1, code1, facts1 := checkBackupDirEnvPools(d.localPoolFSList())
	if !dirReady1 || !same1 || st1 != "warn" || code1 != "same_fs_as_bulk" || facts1["sameDiskAsBulk"] != true {
		t.Fatalf("setup/env check for split SSD parent + HDD default/backup expected warn/same_fs_as_bulk, got ready=%v same=%v status=%s code=%s facts=%v", dirReady1, same1, st1, code1, facts1)
	}

	// 2. Multi-HDD local pools: default on HDD1 (dev=20), hdd2 on HDD2 (dev=30), DRIVE_BACKUP on HDD2 (dev=30).
	//    Must flag sameDisk=true identifying hdd2 rather than falsely reporting separated.
	d.addPool(hdd2ID, "Second HDD", 0, 1)
	backupDev = 30
	dash2 := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bs2, ok := dash2["backupStatus"].(map[string]any)
	if !ok || bs2["dirReady"] != true || bs2["sameDisk"] != true || bs2["dirCode"] != "same_fs_as_bulk" {
		t.Fatalf("DRIVE_BACKUP sharing FS with non-default local pool expected sameDisk=true, got %v", bs2)
	}
	if ids := poolIDs(bs2["sameDiskPools"]); len(ids) != 1 || ids[0] != hdd2ID {
		t.Fatalf("expected sameDiskPools=[%s], got %v", hdd2ID, ids)
	}
	bk2 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/backup", superCookie, nil, nil))
	if bsb2, ok := bk2["backupStatus"].(map[string]any); !ok || bsb2["sameDisk"] != true {
		t.Fatalf("GET /admin/settings/backup expected sameDisk=true for hdd2 match, got %v", bk2)
	}

	// 3. Indeterminate pool stat failure (hdd2 stat fails while DRIVE_BACKUP=dev 40 != default dev 20):
	//    must NOT falsely report separate_fs; must report dirReady=true, sameDisk=false, dirCode=stat_failed, sameDiskUnknown=true.
	backupDev = 40
	hdd2Err = errors.New("simulated stat failure on hdd2")
	dash3 := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bs3, ok := dash3["backupStatus"].(map[string]any)
	if !ok || bs3["dirReady"] != true || bs3["sameDisk"] != false || bs3["dirCode"] != "stat_failed" || bs3["sameDiskUnknown"] != true {
		t.Fatalf("uninspected local pool must report stat_failed + sameDiskUnknown=true (never separate_fs), got %v", bs3)
	}
	if ids := poolIDs(bs3["sameDiskUnknownPools"]); len(ids) != 1 || ids[0] != hdd2ID {
		t.Fatalf("expected sameDiskUnknownPools=[%s], got %v", hdd2ID, ids)
	}
	// Default pool stat failure in setup check must also return status=unknown, code=stat_failed (never pass/separate_fs).
	defaultErr = errors.New("simulated stat failure on default")
	dirReadyU, sameU, stU, codeU, factsU := checkBackupDirEnvPools(d.localPoolFSList())
	if !dirReadyU || sameU || stU != "unknown" || codeU != "stat_failed" || factsU["sameDiskAsBulk"] != nil {
		t.Fatalf("default stat failure must return unknown/stat_failed without sameDiskAsBulk=false, got ready=%v same=%v status=%s code=%s facts=%v", dirReadyU, sameU, stU, codeU, factsU)
	}

	// 4. All local pools stat cleanly and differ from DRIVE_BACKUP (dev=40): reports separate_fs cleanly.
	defaultErr = nil
	hdd2Err = nil
	dash4 := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bs4, ok := dash4["backupStatus"].(map[string]any)
	if !ok || bs4["dirReady"] != true || bs4["sameDisk"] != false || bs4["dirCode"] != "separate_fs" || bs4["sameDiskUnknown"] == true {
		t.Fatalf("all local pools on distinct FS expected dirCode=separate_fs without unknown flag, got %v", bs4)
	}
}

func TestBackupSameDiskStateMountLostAndThirdDisk(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "bk-st-sup", "superadmin", 64<<20)
	statePath := filepath.Join(root, "postgres", "state")
	fastPath := filepath.Join(root, "fast-ssd")
	backupDir := filepath.Join(root, "backup-target")
	for _, dir := range []string{fastPath, backupDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("DRIVE_STATE", statePath)
	t.Setenv("DRIVE_BACKUP", backupDir)
	t.Setenv("FAST_DIR", "")

	resolvedBackup, err := filepath.EvalSymlinks(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	resolvedFast, err := filepath.EvalSymlinks(fastPath)
	if err != nil {
		t.Fatal(err)
	}
	bulkRoot := filepath.Join(root, "postgres", "bulk")
	defaultPath := filepath.Join(bulkRoot, "default")
	hdd2ID := "bk-st-hdd2"
	hdd2Path := filepath.Join(bulkRoot, hdd2ID)
	d.addPool(hdd2ID, "Second HDD", 0, 1)

	prevStat := statPoolFS
	t.Cleanup(func() {
		statPoolFS = prevStat
		clearObservedSeparateMount(hdd2ID)
	})

	poolIDs := func(raw any) []string {
		arr, ok := raw.([]any)
		if !ok {
			return nil
		}
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				out = append(out, M(m).s("id"))
			}
		}
		return out
	}

	var stateDev, defaultDev, hdd2Dev, backupDev, fastDev uint64 = 10, 20, 30, 10, 15
	var stateErr error
	statPoolFS = func(path string) (fsStats, error) {
		switch path {
		case statePath, resolvedStateDir():
			if stateErr != nil {
				return fsStats{}, stateErr
			}
			return fsStats{dev: stateDev, fsType: 0xef53, free: 100 << 20, rawWritable: 90 << 20}, nil
		case fastPath, resolvedFast:
			return fsStats{dev: fastDev, fsType: 0xef53, free: 100 << 20, rawWritable: 90 << 20}, nil
		case bulkRoot, bulk.Name():
			return fsStats{dev: 10, fsType: 0xef53, free: 200 << 20, rawWritable: 180 << 20}, nil
		case defaultPath, filepath.Join(bulk.Name(), "default"):
			return fsStats{dev: defaultDev, fsType: 0xef53, free: 500 << 20, rawWritable: 450 << 20}, nil
		case hdd2Path, filepath.Join(bulk.Name(), hdd2ID):
			return fsStats{dev: hdd2Dev, fsType: 0xef53, free: 500 << 20, rawWritable: 450 << 20}, nil
		case backupDir, resolvedBackup:
			return fsStats{dev: backupDev, fsType: 0xef53, free: 500 << 20, rawWritable: 450 << 20}, nil
		default:
			return prevStat(path)
		}
	}

	// 1. SSD (dev=10) holds DRIVE_STATE + BULK_DIR parent + DRIVE_BACKUP, while local pools are on HDD1 (20) & HDD2 (30):
	//    must warn same_fs_as_state (sameDisk=true, sameDiskAsState=true, sameDiskPools empty) instead of falsely passing separate_fs.
	//    This first call also observes hdd2 as separate_fs (30 != 10) for subsequent mount_lost checks.
	dash1 := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bs1 := M(dash1["backupStatus"].(map[string]any))
	if !bs1.b("dirReady") || !bs1.b("sameDisk") || bs1.s("dirCode") != "same_fs_as_state" || !bs1.b("sameDiskAsState") || bs1.has("sameDiskPools") {
		t.Fatalf("backup on SSD with DRIVE_STATE expected sameDisk=true dirCode=same_fs_as_state sameDiskAsState=true without sameDiskPools, got %v", bs1)
	}
	dirReady1, same1, st1, code1, facts1 := checkBackupDirEnvPools(d.localPoolFSList())
	if !dirReady1 || !same1 || st1 != "warn" || code1 != "same_fs_as_state" || facts1.b("sameDiskAsBulk") || !facts1.b("sameDiskAsState") {
		t.Fatalf("setup check for backup on SSD with DRIVE_STATE mismatch: ready=%v same=%v st=%s code=%s facts=%v", dirReady1, same1, st1, code1, facts1)
	}

	// 2. Explicit FAST_DIR (dev=15) shares FS with DRIVE_BACKUP (dev=15), separate from DRIVE_STATE (10) & HDD pools (20/30):
	//    must warn same_fs_as_state with sameDiskAsFast=true.
	t.Setenv("FAST_DIR", fastPath)
	backupDev = 15
	bk2 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/backup", superCookie, nil, nil))
	bs2 := M(bk2["backupStatus"].(map[string]any))
	if !bs2.b("dirReady") || !bs2.b("sameDisk") || bs2.s("dirCode") != "same_fs_as_state" || !bs2.b("sameDiskAsFast") {
		t.Fatalf("backup sharing FS with explicit FAST_DIR expected same_fs_as_state + sameDiskAsFast=true, got %v", bs2)
	}
	t.Setenv("FAST_DIR", "")

	// 3. Single-disk server (DRIVE_STATE=10, default=10, DRIVE_BACKUP=10; hdd2 on 30):
	//    must preserve same_fs_as_bulk compatibility while also flagging sameDiskAsState=true and sameDiskPools=[default].
	defaultDev, backupDev = 10, 10
	dash3 := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bs3 := M(dash3["backupStatus"].(map[string]any))
	if !bs3.b("sameDisk") || bs3.s("dirCode") != "same_fs_as_bulk" || !bs3.b("sameDiskAsState") {
		t.Fatalf("single-disk server expected same_fs_as_bulk + sameDiskAsState=true, got %v", bs3)
	}
	if ids := poolIDs(bs3["sameDiskPools"]); len(ids) != 1 || ids[0] != "default" {
		t.Fatalf("single-disk server expected sameDiskPools=[default], got %v", ids)
	}
	defaultDev = 20

	// 4. Runtime mount_lost on hdd2 (falls back to parent dev=10 where stat still succeeds!):
	//    (a) With DRIVE_BACKUP on third disk (dev=40): must report unknown/stat_failed with sameDiskUnknownPools=[hdd2], never separate_fs.
	//    (b) With DRIVE_BACKUP on HDD1 (dev=20): must preserve same_fs_as_bulk for healthy default AND keep sameDiskUnknownPools=[hdd2].
	hdd2Dev = 10
	backupDev = 40
	dash4a := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bs4a := M(dash4a["backupStatus"].(map[string]any))
	if !bs4a.b("dirReady") || bs4a.b("sameDisk") || bs4a.s("dirCode") != "stat_failed" || !bs4a.b("sameDiskUnknown") {
		t.Fatalf("mount_lost hdd2 with third-disk backup must report unknown/stat_failed (never separate_fs), got %v", bs4a)
	}
	if ids := poolIDs(bs4a["sameDiskUnknownPools"]); len(ids) != 1 || ids[0] != hdd2ID {
		t.Fatalf("expected sameDiskUnknownPools=[%s], got %v", hdd2ID, ids)
	}
	backupDev = 20
	dash4b := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bs4b := M(dash4b["backupStatus"].(map[string]any))
	if !bs4b.b("sameDisk") || bs4b.s("dirCode") != "same_fs_as_bulk" || !bs4b.b("sameDiskUnknown") {
		t.Fatalf("mount_lost hdd2 + default same-FS backup expected both same_fs_as_bulk and sameDiskUnknown=true, got %v", bs4b)
	}
	if ids := poolIDs(bs4b["sameDiskPools"]); len(ids) != 1 || ids[0] != "default" {
		t.Fatalf("expected sameDiskPools=[default], got %v", ids)
	}
	if ids := poolIDs(bs4b["sameDiskUnknownPools"]); len(ids) != 1 || ids[0] != hdd2ID {
		t.Fatalf("expected sameDiskUnknownPools=[%s], got %v", hdd2ID, ids)
	}

	// 5. Restore hdd2 (dev=30), simulate DRIVE_STATE stat failure with third-disk backup (dev=40):
	//    must NOT falsely report separate_fs; must report stat_failed + sameDiskUnknown=true + sameDiskStateUnknown=true.
	hdd2Dev = 30
	backupDev = 40
	stateErr = errors.New("simulated DRIVE_STATE stat failure")
	dash5 := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bs5 := M(dash5["backupStatus"].(map[string]any))
	if !bs5.b("dirReady") || bs5.b("sameDisk") || bs5.s("dirCode") != "stat_failed" || !bs5.b("sameDiskUnknown") || !bs5.b("sameDiskStateUnknown") {
		t.Fatalf("DRIVE_STATE stat failure must report unknown/stat_failed + sameDiskStateUnknown=true, got %v", bs5)
	}

	// 6. All targets healthy and distinct (DRIVE_STATE=10, default=20, hdd2=30, DRIVE_BACKUP=40):
	//    reports separate_fs cleanly (distinct filesystem mounts only).
	stateErr = nil
	dash6 := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bs6 := M(dash6["backupStatus"].(map[string]any))
	if !bs6.b("dirReady") || bs6.b("sameDisk") || bs6.s("dirCode") != "separate_fs" || bs6.b("sameDiskUnknown") || bs6.b("sameDiskAsState") {
		t.Fatalf("third-disk healthy backup expected dirCode=separate_fs without sameDisk/unknown flags, got %v", bs6)
	}
}

func TestBackupMountChangeAndPreTaskUnavailableGuards(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "bk-mc-sup", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	statePath := filepath.Join(root, "postgres", "state")
	bulkRoot := filepath.Join(root, "postgres", "bulk")
	defaultPath := filepath.Join(bulkRoot, "default")

	sameFSBackupDir := filepath.Join(root, "backup-samefs")
	backupDir := filepath.Join(root, "backup-mnt")
	mountedVolDir := filepath.Join(root, "backup-mnt-saved")
	lateDir := filepath.Join(root, "backup-late")
	for _, dir := range []string{sameFSBackupDir, backupDir, lateDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	resolvedSameFS, err := filepath.EvalSymlinks(sameFSBackupDir)
	if err != nil {
		t.Fatal(err)
	}
	resolvedBackup, err := filepath.EvalSymlinks(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	resolvedLate, err := filepath.EvalSymlinks(lateDir)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("DRIVE_STATE", statePath)
	t.Setenv("FAST_DIR", "")

	prevStat := statPoolFS
	t.Cleanup(func() {
		statPoolFS = prevStat
		clearObservedBackupMount(sameFSBackupDir)
		clearObservedBackupMount(backupDir)
		clearObservedBackupMount(lateDir)
		_ = os.Chmod(lateDir, 0700)
	})

	// Seed a synthetic file so snapshots include real sealed blob data.
	fb, fct := multipartBody(t, "", "bk-mc.txt", []byte("backup-mount-change-payload"))
	if up := callDrive("POST", "/api/v1/files", superCookie, fb, map[string]string{"Content-Type": fct}); up.Code != 200 {
		t.Fatalf("upload seed file: %d %s", up.Code, up.Body.String())
	}

	var backupDev, lateDev uint64 = 40, 50
	statPoolFS = func(path string) (fsStats, error) {
		switch path {
		case statePath, resolvedStateDir():
			return fsStats{dev: 10, fsType: 0xef53, free: 100 << 20, rawWritable: 90 << 20}, nil
		case bulkRoot, bulk.Name():
			return fsStats{dev: 10, fsType: 0xef53, free: 200 << 20, rawWritable: 180 << 20}, nil
		case defaultPath, filepath.Join(bulk.Name(), "default"):
			return fsStats{dev: 20, fsType: 0xef53, free: 500 << 20, rawWritable: 450 << 20}, nil
		case sameFSBackupDir, resolvedSameFS:
			return fsStats{dev: 10, fsType: 0xef53, free: 100 << 20, rawWritable: 90 << 20}, nil
		case backupDir, resolvedBackup:
			return fsStats{dev: backupDev, fsType: 0xef53, free: 500 << 20, rawWritable: 450 << 20}, nil
		case lateDir, resolvedLate:
			return fsStats{dev: lateDev, fsType: 0xef53, free: 500 << 20, rawWritable: 450 << 20}, nil
		default:
			return prevStat(path)
		}
	}

	// 1. Legitimate same-FS / first-start empty writable 0700 directory (dev=10 == DRIVE_STATE=10, no prior external mount):
	//    must stay non-blocking same_fs_as_state warning (NOT mount_lost) and allow normal backups.
	t.Setenv("DRIVE_BACKUP", sameFSBackupDir)
	observeBackupMountAtStartup()
	dashSame := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bsSame := M(dashSame["backupStatus"].(map[string]any))
	if !bsSame.b("dirReady") || !bsSame.b("sameDisk") || bsSame.s("dirCode") != "same_fs_as_state" {
		t.Fatalf("same-FS backup target must stay dirReady=true same_fs_as_state (not mount_lost), got %v", bsSame)
	}
	qSame := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if qSame.Code != 200 {
		t.Fatalf("manual backup on legal same-FS target failed: %d %s", qSame.Code, qSame.Body.String())
	}
	snapSame := decodeJSON(t, qSame).s("id")
	runBackupWorkerStep()
	if st := d.one("select status from snapshots where id=$1", snapSame).s("status"); st != "ready" {
		t.Fatalf("same-FS manual backup expected ready, got %s", st)
	}
	d.rows("delete from snapshots")

	// 2. Runtime mount loss after startup observation (dev=40 -> empty writable 0700 parent dir dev=10):
	t.Setenv("DRIVE_BACKUP", backupDir)
	observeBackupMountAtStartup()
	cfg0 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/backup", superCookie, nil, nil))
	if en := callDrive("PATCH", "/api/v1/admin/settings/backup", superCookie,
		strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"enabled":true,"intervalHours":1,"retainDays":7}}`, cfg0.n("version"))), jsonHdr); en.Code != 200 {
		t.Fatalf("enable scheduled backup on healthy mount: %d %s", en.Code, en.Body.String())
	}
	qOld := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if qOld.Code != 200 {
		t.Fatalf("queue snapOld: %d %s", qOld.Code, qOld.Body.String())
	}
	snapOld := decodeJSON(t, qOld).s("id")
	runBackupWorkerStep()
	qPrev := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if qPrev.Code != 200 {
		t.Fatalf("queue snapPrev: %d %s", qPrev.Code, qPrev.Body.String())
	}
	snapPrev := decodeJSON(t, qPrev).s("id")
	runBackupWorkerStep()
	if d.one("select status from snapshots where id=$1", snapOld).s("status") != "ready" ||
		d.one("select status from snapshots where id=$1", snapPrev).s("status") != "ready" {
		t.Fatal("expected both initial snapshots ready before mount loss")
	}
	d.rows("update snapshots set created=now()-interval '15 days', verified=now()-interval '10 days' where id=$1", snapOld)
	d.rows("update snapshots set created=now()-interval '2 hours', verified=now()-interval '8 days' where id=$1", snapPrev)

	// 2a. Queue manual snapshot while mount is healthy (dev=40), THEN unmount to an empty writable 0700 parent dir (dev=10) before worker starts.
	qQueued := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if qQueued.Code != 200 {
		t.Fatalf("queue snapQueued while healthy: %d %s", qQueued.Code, qQueued.Body.String())
	}
	snapQueued := decodeJSON(t, qQueued).s("id")
	if err := os.Rename(backupDir, mountedVolDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	backupDev = 10

	beforeNotif := d.one("select count(*) n from notifications where uid='bk-mc-sup'").n("n")
	runBackupWorkerStep()
	afterNotif := d.one("select count(*) n from notifications where uid='bk-mc-sup'").n("n")
	if afterNotif <= beforeNotif {
		t.Fatalf("expected superadmin failure notification on mount_lost queued backup, before=%d after=%d", beforeNotif, afterNotif)
	}
	qRow := d.one("select status,error from snapshots where id=$1", snapQueued)
	if qRow.s("status") != "failed" || !strings.Contains(qRow.s("error"), "挂载设备已变更") {
		t.Fatalf("pre-queued manual snapshot on mount_lost expected failed with mount error, got %v", qRow)
	}
	if ents, err := os.ReadDir(backupDir); err != nil || len(ents) != 0 {
		t.Fatalf("mount_lost must write ZERO files to parent mountpoint dir, err=%v ents=%v", err, ents)
	}
	if d.one("select status from snapshots where id=$1", snapPrev).s("status") != "ready" ||
		d.one("select status from snapshots where id=$1", snapOld).s("status") != "ready" {
		t.Fatal("mount_lost failure must preserve existing ready snapshots")
	}

	// 2b. Live status checks, manual POST, PATCH enabled=true, and verify must ALL reject/surface mount_lost (never reuse stale separate_fs).
	dashLost := decodeJSON(t, callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil))
	bsDash := M(dashLost["backupStatus"].(map[string]any))
	if bsDash.b("dirReady") || bsDash.b("sameDisk") || bsDash.s("dirCode") != "mount_lost" {
		t.Fatalf("dashboard on mount_lost expected dirReady=false sameDisk=false dirCode=mount_lost, got %v", bsDash)
	}
	listLost := decodeJSON(t, callDrive("GET", "/api/v1/admin/backup", superCookie, nil, nil))
	bsList := M(listLost["backupStatus"].(map[string]any))
	if bsList.b("dirReady") || bsList.s("dirCode") != "mount_lost" {
		t.Fatalf("GET /admin/backup on mount_lost expected dirReady=false dirCode=mount_lost, got %v", bsList)
	}
	dirReadyChk, sameChk, stChk, codeChk, _ := checkBackupDirEnvPools(d.localPoolFSList())
	if dirReadyChk || sameChk || stChk != "warn" || codeChk != "mount_lost" {
		t.Fatalf("checkBackupDirEnvPools on mount_lost expected ready=false same=false warn/mount_lost, got ready=%v same=%v st=%s code=%s", dirReadyChk, sameChk, stChk, codeChk)
	}
	manLost := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if manLost.Code != 503 || decodeJSON(t, manLost).s("code") != "backup" || strings.Contains(manLost.Body.String(), root) {
		t.Fatalf("manual POST on mount_lost expected 503 backup without host path, got %d %s", manLost.Code, manLost.Body.String())
	}
	if cnt := d.one("select count(*) n from snapshots").n("n"); cnt != 3 {
		t.Fatalf("rejected manual POST on mount_lost must not insert row, got count=%d", cnt)
	}
	cfgLost := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/backup", superCookie, nil, nil))
	if bsCfg := M(cfgLost["backupStatus"].(map[string]any)); bsCfg.b("dirReady") || bsCfg.s("dirCode") != "mount_lost" {
		t.Fatalf("GET /admin/settings/backup on mount_lost expected dirReady=false dirCode=mount_lost, got %v", bsCfg)
	}
	if patchLost := callDrive("PATCH", "/api/v1/admin/settings/backup", superCookie,
		strings.NewReader(fmt.Sprintf(`{"version":%d,"values":{"enabled":true,"intervalHours":1,"retainDays":7}}`, cfgLost.n("version"))), jsonHdr); patchLost.Code != 503 || decodeJSON(t, patchLost).s("code") != "backup" {
		t.Fatalf("PATCH enabled=true on mount_lost expected 503 backup, got %d %s", patchLost.Code, patchLost.Body.String())
	}
	if vLost := callDrive("POST", "/api/v1/admin/backup/"+snapPrev+"/verify", superCookie, nil, nil); vLost.Code != 503 || decodeJSON(t, vLost).s("code") != "backup" {
		t.Fatalf("verify on mount_lost expected 503 backup, got %d %s", vLost.Code, vLost.Body.String())
	}
	if st := d.one("select status from snapshots where id=$1", snapPrev).s("status"); st != "ready" {
		t.Fatalf("verify on mount_lost must keep snapPrev ready, got %s", st)
	}

	// 2c. Scheduled backup tick 1 (due) fails without writing to parent dir; tick 2 (weekly re-verify + retention) preserves snapPrev & snapOld.
	d.rows("update snapshots set created=now()-interval '2 hours' where id=$1", snapQueued)
	runBackupWorkerStep()
	schedRow := d.one("select id,status,error from snapshots order by created desc limit 1")
	if schedRow.s("id") == snapQueued || schedRow.s("status") != "failed" || !strings.Contains(schedRow.s("error"), "挂载设备已变更") {
		t.Fatalf("scheduled tick 1 on mount_lost expected failed row with mount error, got %v", schedRow)
	}
	if ents, err := os.ReadDir(backupDir); err != nil || len(ents) != 0 {
		t.Fatalf("scheduled tick 1 on mount_lost must write ZERO files to parent dir, err=%v ents=%v", err, ents)
	}
	runBackupWorkerStep() // tick 2 within intervalHours reaches weekly re-verify + retention path
	if cnt := d.one("select count(*) n from snapshots").n("n"); cnt != 4 {
		t.Fatalf("scheduled tick 2 within intervalHours on mount_lost must not add or delete rows, got count=%d", cnt)
	}
	if d.one("select status from snapshots where id=$1", snapPrev).s("status") != "ready" ||
		d.one("select status from snapshots where id=$1", snapOld).s("status") != "ready" {
		t.Fatal("scheduled tick 2 on mount_lost must NOT corrupt snapPrev or delete snapOld")
	}

	// 2d. Restore original mount (dev=40): verify succeeds; also confirm missing dir after manual queue fails cleanly before recovery snapshot.
	if err := os.Remove(backupDir); err != nil {
		t.Fatalf("parent mountpoint dir expected empty and removable: %v", err)
	}
	if err := os.Rename(mountedVolDir, backupDir); err != nil {
		t.Fatal(err)
	}
	backupDev = 40
	listHeal := decodeJSON(t, callDrive("GET", "/api/v1/admin/backup", superCookie, nil, nil))
	if bsH := M(listHeal["backupStatus"].(map[string]any)); !bsH.b("dirReady") || bsH.s("dirCode") != "separate_fs" {
		t.Fatalf("restored backup mount expected dirReady=true separate_fs, got %v", bsH)
	}
	if vHeal := callDrive("POST", "/api/v1/admin/backup/"+snapPrev+"/verify", superCookie, nil, nil); vHeal.Code != 200 || !decodeJSON(t, vHeal).b("verified") {
		t.Fatalf("restored backup mount must verify preserved snapPrev, got %d %s", vHeal.Code, vHeal.Body.String())
	}
	qMiss := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if qMiss.Code != 200 {
		t.Fatalf("queue snapMissing: %d %s", qMiss.Code, qMiss.Body.String())
	}
	snapMissing := decodeJSON(t, qMiss).s("id")
	if err := os.Rename(backupDir, mountedVolDir); err != nil {
		t.Fatal(err)
	}
	runBackupWorkerStep()
	if mRow := d.one("select status,error from snapshots where id=$1", snapMissing); mRow.s("status") != "failed" || mRow.s("error") == "" {
		t.Fatalf("pre-queued manual backup when dir disappears before start expected failed, got %v", mRow)
	}
	if st := d.one("select status from snapshots where id=$1", snapPrev).s("status"); st != "ready" {
		t.Fatalf("missing dir on queued backup must preserve snapPrev ready, got %s", st)
	}
	if err := os.Rename(mountedVolDir, backupDir); err != nil {
		t.Fatal(err)
	}
	qRec := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if qRec.Code != 200 {
		t.Fatalf("recovered manual backup queue failed: %d %s", qRec.Code, qRec.Body.String())
	}
	snapRec := decodeJSON(t, qRec).s("id")
	runBackupWorkerStep()
	if st := d.one("select status from snapshots where id=$1", snapRec).s("status"); st != "ready" {
		t.Fatalf("recovered manual backup expected ready, got %s", st)
	}

	// 3. Post-startup observation via backupRootWritable(): when DRIVE_BACKUP had bad mode (0755) at startup,
	//    fixing 0700 + queuing on dev=50 observes dev=50 and blocks pre-task fallback to parent dev=10.
	if err := os.Chmod(lateDir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_BACKUP", lateDir)
	observeBackupMountAtStartup() // 0755 skipped at startup
	if err := os.Chmod(lateDir, 0700); err != nil {
		t.Fatal(err)
	}
	qLate := callDrive("POST", "/api/v1/admin/backup", superCookie, strings.NewReader(`{}`), jsonHdr)
	if qLate.Code != 200 {
		t.Fatalf("queue snapLate after chmod 0700 failed: %d %s", qLate.Code, qLate.Body.String())
	}
	snapLate := decodeJSON(t, qLate).s("id")
	lateDev = 10 // unmount to parent dev=10 before worker starts
	runBackupWorkerStep()
	if lRow := d.one("select status,error from snapshots where id=$1", snapLate); lRow.s("status") != "failed" || !strings.Contains(lRow.s("error"), "挂载设备已变更") {
		t.Fatalf("post-startup observed backup mount_lost expected failed with mount error, got %v", lRow)
	}
	if ents, err := os.ReadDir(lateDir); err != nil || len(ents) != 0 {
		t.Fatalf("post-startup mount_lost must write ZERO files to parent dir, err=%v ents=%v", err, ents)
	}
}

func TestPoolUserGroupsAndRoutingPrecedenceOverflow(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "pg-sup", "superadmin", 64<<20)
	adminCookie := seedUserSession(d, "pg-adm", "admin", 64<<20)
	u1Cookie := seedUserSession(d, "pg-u1", "user", 64<<20)
	u2Cookie := seedUserSession(d, "pg-u2", "user", 64<<20)
	d.rows("update users set email='pg-u2@example.invalid', verified=true where id='pg-u2'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// Create two additional local pools: poolA (unbounded) and poolB (strict 4096 B budget).
	cA := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"Pool A","driver":"local","budget":0,"weight":1}`), jsonHdr)
	if cA.Code != 200 {
		t.Fatalf("create poolA: %d %s", cA.Code, cA.Body.String())
	}
	poolA := decodeJSON(t, cA).s("id")
	cB := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(`{"name":"Pool B","driver":"local","budget":4096,"weight":1}`), jsonHdr)
	if cB.Code != 200 {
		t.Fatalf("create poolB: %d %s", cB.Code, cB.Body.String())
	}
	poolB := decodeJSON(t, cB).s("id")

	// 1. Permission & privacy boundaries: ordinary admin read-only, standard user blocked & /me hides pool/group fields.
	if r := callDrive("GET", "/api/v1/admin/groups", adminCookie, nil, nil); r.Code != 200 || decodeJSON(t, r).b("canEdit") {
		t.Fatalf("ordinary admin GET /admin/groups expected 200 canEdit=false, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("GET", "/api/v1/admin/pool-rules", adminCookie, nil, nil); r.Code != 200 || decodeJSON(t, r).b("canEdit") {
		t.Fatalf("ordinary admin GET /admin/pool-rules expected 200 canEdit=false, got %d %s", r.Code, r.Body.String())
	}
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/api/v1/admin/groups", `{"name":"Forbidden"}`},
		{"PUT", "/api/v1/admin/pool-rules/site", `{"poolIds":["default"]}`},
		{"PUT", "/api/v1/admin/pool-rules/user/pg-u1", fmt.Sprintf(`{"poolIds":[%q]}`, poolA)},
		{"PATCH", "/api/v1/admin/users/pg-u1", fmt.Sprintf(`{"poolRule":{"poolIds":[%q],"allowOverflow":false}}`, poolA)},
	} {
		if r := callDrive(tc.method, tc.path, adminCookie, strings.NewReader(tc.body), jsonHdr); r.Code != 403 {
			t.Fatalf("ordinary admin %s %s expected 403, got %d %s", tc.method, tc.path, r.Code, r.Body.String())
		}
	}
	for _, path := range []string{"/api/v1/admin/groups", "/api/v1/admin/pool-rules"} {
		if r := callDrive("GET", path, u1Cookie, nil, nil); r.Code != 403 {
			t.Fatalf("regular user GET %s expected 403, got %d", path, r.Code)
		}
	}
	assertNoPoolLeak := func(label string, m M) {
		t.Helper()
		for _, k := range []string{"poolId", "groupId", "groupName", "poolRule", "poolUsage"} {
			if _, exists := m[k]; exists {
				t.Fatalf("%s leaked admin storage field %q: %v", label, k, m)
			}
		}
	}
	assertNoPoolLeak("GET /me", decodeJSON(t, callDrive("GET", "/api/v1/me", u1Cookie, nil, nil)))
	assertNoPoolLeak("PATCH /me", decodeJSON(t, callDrive("PATCH", "/api/v1/me", u1Cookie, strings.NewReader(`{"displayName":"Alice One"}`), jsonHdr)))

	// 2. Group CRUD, case-insensitive uniqueness, and max-1-group membership switching.
	g1Res := callDrive("POST", "/api/v1/admin/groups", superCookie, strings.NewReader(`{"name":"Design"}`), jsonHdr)
	if g1Res.Code != 200 {
		t.Fatalf("create G1: %d %s", g1Res.Code, g1Res.Body.String())
	}
	g1 := decodeJSON(t, g1Res).s("id")
	if dup := callDrive("POST", "/api/v1/admin/groups", superCookie, strings.NewReader(`{"name":"design"}`), jsonHdr); dup.Code != 409 {
		t.Fatalf("duplicate group name expected 409, got %d %s", dup.Code, dup.Body.String())
	}
	if ren := callDrive("PATCH", "/api/v1/admin/groups/"+g1, superCookie, strings.NewReader(`{"name":"Core Design"}`), jsonHdr); ren.Code != 200 || decodeJSON(t, ren).s("name") != "Core Design" {
		t.Fatalf("rename G1: %d %s", ren.Code, ren.Body.String())
	}
	g2Res := callDrive("POST", "/api/v1/admin/groups", superCookie, strings.NewReader(`{"name":"Media"}`), jsonHdr)
	if g2Res.Code != 200 {
		t.Fatalf("create G2: %d %s", g2Res.Code, g2Res.Body.String())
	}
	g2 := decodeJSON(t, g2Res).s("id")
	if add1 := callDrive("POST", "/api/v1/admin/groups/"+g1+"/members", superCookie, strings.NewReader(`{"userId":"pg-u1"}`), jsonHdr); add1.Code != 200 {
		t.Fatalf("add pg-u1 to G1: %d %s", add1.Code, add1.Body.String())
	}
	if add2 := callDrive("POST", "/api/v1/admin/groups/"+g2+"/members", superCookie, strings.NewReader(`{"userId":"pg-u1"}`), jsonHdr); add2.Code != 200 {
		t.Fatalf("move pg-u1 to G2: %d %s", add2.Code, add2.Body.String())
	}
	if cnt := d.one("select count(*) n from user_group_members where uid='pg-u1'").n("n"); cnt != 1 {
		t.Fatalf("user must belong to at most 1 group, got %d", cnt)
	}
	if curG := d.one("select group_id from user_group_members where uid='pg-u1'").s("group_id"); curG != g2 {
		t.Fatalf("expected pg-u1 in %s, got %s", g2, curG)
	}

	// 3. 3-tier precedence (user > group > site) + shared-folder owner routing.
	if r := callDrive("PUT", "/api/v1/admin/pool-rules/site", superCookie, strings.NewReader(`{"poolIds":["default"]}`), jsonHdr); r.Code != 200 {
		t.Fatalf("set site rule: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PUT", "/api/v1/admin/pool-rules/group/"+g2, superCookie, strings.NewReader(fmt.Sprintf(`{"poolIds":[%q],"allowOverflow":false}`, poolA)), jsonHdr); r.Code != 200 {
		t.Fatalf("set group rule: %d %s", r.Code, r.Body.String())
	}
	uploadTo := func(cookie, parent, name string, data []byte) *httptest.ResponseRecorder {
		body, ct := multipartBody(t, parent, name, data)
		return callDrive("POST", "/api/v1/files", cookie, body, map[string]string{"Content-Type": ct})
	}
	filePool := func(rec *httptest.ResponseRecorder) string {
		t.Helper()
		if rec.Code != 200 {
			t.Fatalf("expected 200 upload, got %d %s", rec.Code, rec.Body.String())
		}
		return d.one("select pool from tree where id=$1", decodeJSON(t, rec).s("id")).s("pool")
	}

	// pg-u1 inherits G2 -> poolA.
	if p := filePool(uploadTo(u1Cookie, "", "g2-owned.txt", bytes.Repeat([]byte("A"), 200))); p != poolA {
		t.Fatalf("group rule expected poolA (%s), got %s", poolA, p)
	}
	// Shared folder owned by pg-u1: pg-u2 uploading into it must follow folder owner pg-u1 (poolA), while pg-u2's own root follows site default.
	mkDir := callDrive("POST", "/api/v1/folders", u1Cookie, strings.NewReader(`{"parentId":"","name":"SharedTeam"}`), jsonHdr)
	if mkDir.Code != 200 {
		t.Fatalf("create shared folder: %d %s", mkDir.Code, mkDir.Body.String())
	}
	sharedDir := decodeJSON(t, mkDir).s("id")
	if sh := callDrive("POST", "/api/v1/shares", u1Cookie, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"pg-u2@example.invalid","permission":"write"}`, sharedDir)), jsonHdr); sh.Code != 200 {
		t.Fatalf("share folder with pg-u2: %d %s", sh.Code, sh.Body.String())
	}
	if p := filePool(uploadTo(u2Cookie, sharedDir, "collab.txt", bytes.Repeat([]byte("C"), 150))); p != poolA {
		t.Fatalf("shared folder upload must follow folder owner pg-u1 (poolA=%s), got %s", poolA, p)
	}
	if p := filePool(uploadTo(u2Cookie, "", "u2-own.txt", bytes.Repeat([]byte("D"), 120))); p != "default" {
		t.Fatalf("pg-u2 own root must follow site default, got %s", p)
	}

	// User rule overrides group rule (pg-u1 -> poolB, allowOverflow=false).
	if r := callDrive("PUT", "/api/v1/admin/pool-rules/user/pg-u1", superCookie, strings.NewReader(fmt.Sprintf(`{"poolIds":[%q],"allowOverflow":false}`, poolB)), jsonHdr); r.Code != 200 {
		t.Fatalf("set user rule: %d %s", r.Code, r.Body.String())
	}
	if p := filePool(uploadTo(u1Cookie, "", "u1-small.txt", bytes.Repeat([]byte("B"), 512))); p != poolB {
		t.Fatalf("user rule must override group rule to poolB (%s), got %s", poolB, p)
	}

	// Admin user detail returns group, effective rule, and per-pool usage (including ordinary admin read-only view).
	u1Info := decodeJSON(t, callDrive("GET", "/api/v1/admin/users/pg-u1", adminCookie, nil, nil))
	u1Rule, ok := u1Info["poolRule"].(map[string]any)
	if !ok || u1Info.s("groupId") != g2 || u1Info.s("groupName") != "Media" || M(u1Rule).s("source") != "user" || M(u1Rule).b("allowOverflow") {
		t.Fatalf("unexpected admin user pool info: %v", u1Info)
	}
	usageBytes := map[string]int64{}
	for _, raw := range u1Info["poolUsage"].([]any) {
		it := M(raw.(map[string]any))
		usageBytes[it.s("poolId")] = jsonInt64(t, it, "bytes")
	}
	if usageBytes[poolA] != 350 || usageBytes[poolB] != 512 {
		t.Fatalf("expected poolUsage poolA=350 poolB=512, got %v", usageBytes)
	}

	// 4. POOL-05.2 no-overflow default (507 capacity / 503 pool_unavailable) & explicit allowOverflow to site default.
	if over := uploadTo(u1Cookie, "", "too-big-for-b.bin", bytes.Repeat([]byte("X"), 5000)); over.Code != 507 || decodeJSON(t, over).s("code") != "capacity" {
		t.Fatalf("pinned pool over budget without overflow expected 507 capacity, got %d %s", over.Code, over.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+poolB, superCookie, strings.NewReader(`{"status":"readonly"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("set poolB readonly: %d %s", r.Code, r.Body.String())
	}
	if ro := uploadTo(u1Cookie, "", "ro-blocked.bin", bytes.Repeat([]byte("R"), 100)); ro.Code != 503 || decodeJSON(t, ro).s("code") != "pool_unavailable" {
		t.Fatalf("readonly pinned pool without overflow expected 503 pool_unavailable, got %d %s", ro.Code, ro.Body.String())
	}
	// Enable explicit allowOverflow via PATCH /admin/users/{id} -> overflows to site default ("default"), NEVER to group poolA.
	if r := callDrive("PATCH", "/api/v1/admin/users/pg-u1", superCookie, strings.NewReader(fmt.Sprintf(`{"poolRule":{"poolIds":[%q],"allowOverflow":true}}`, poolB)), jsonHdr); r.Code != 200 {
		t.Fatalf("enable allowOverflow via PATCH user: %d %s", r.Code, r.Body.String())
	}
	if p := filePool(uploadTo(u1Cookie, "", "overflow-from-ro.bin", bytes.Repeat([]byte("O"), 5000))); p != "default" {
		t.Fatalf("allowOverflow from readonly poolB must spill to site default, got %s", p)
	}
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+poolB, superCookie, strings.NewReader(`{"status":"active"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("reactivate poolB: %d %s", r.Code, r.Body.String())
	}
	if p := filePool(uploadTo(u1Cookie, "", "overflow-from-full.bin", bytes.Repeat([]byte("F"), 5000))); p != "default" {
		t.Fatalf("allowOverflow from full poolB must spill to site default, got %s", p)
	}
	// Re-check /me after rule changes: still zero pool/group leakage.
	assertNoPoolLeak("GET /me after rules", decodeJSON(t, callDrive("GET", "/api/v1/me", u1Cookie, nil, nil)))

	// 5. POOL-06 in-flight tus upload stays bound to original poolB even when user rule switches to poolA mid-upload.
	tusData := bytes.Repeat([]byte("T"), 300)
	tusCreate := callDrive("POST", "/api/upload/tus", u1Cookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   strconv.Itoa(len(tusData)),
		"Upload-Metadata": tusMeta(map[string]string{"filename": "inflight-rule-change.bin"}),
	})
	if tusCreate.Code != 201 {
		t.Fatalf("tus create: %d %s", tusCreate.Code, tusCreate.Body.String())
	}
	tusLoc := tusCreate.Header().Get("Location")
	tusID := tusLoc[strings.LastIndex(tusLoc, "/")+1:]
	if got := d.one("select pool from uploads where id=$1", tusID).s("pool"); got != poolB {
		t.Fatalf("tus upload expected initial poolB (%s), got %s", poolB, got)
	}
	if r := callDrive("PUT", "/api/v1/admin/pool-rules/user/pg-u1", superCookie, strings.NewReader(fmt.Sprintf(`{"poolIds":[%q],"allowOverflow":false}`, poolA)), jsonHdr); r.Code != 200 {
		t.Fatalf("switch pg-u1 rule to poolA mid-upload: %d %s", r.Code, r.Body.String())
	}
	tusPatch := callDrive("PATCH", tusLoc, u1Cookie, bytes.NewReader(tusData), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	if tusPatch.Code != 204 || tusPatch.Header().Get("Upload-File-Id") == "" {
		t.Fatalf("tus complete: %d %v %s", tusPatch.Code, tusPatch.Header(), tusPatch.Body.String())
	}
	if got := d.one("select pool from tree where id=$1", tusPatch.Header().Get("Upload-File-Id")).s("pool"); got != poolB {
		t.Fatalf("in-flight tus upload must stay on original poolB (%s), got %s", poolB, got)
	}

	// 6. Retire pinned_rules blocker, group deletion fallback to site default, legacy SQL trigger sync & audit coverage.
	if r := callDrive("PUT", "/api/v1/admin/pool-rules/user/pg-u1", superCookie, strings.NewReader(`{"poolIds":[]}`), jsonHdr); r.Code != 200 {
		t.Fatalf("clear pg-u1 user rule: %d %s", r.Code, r.Body.String())
	}
	// Group G2 still references poolA -> poolA retirement must report pinnedRules>=1 and blocker "pinned_rules".
	poolsResp := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	retA := M(findPoolItem(t, poolsResp, poolA)["retire"].(map[string]any))
	if jsonInt64(t, retA, "pinnedRules") < 1 {
		t.Fatalf("poolA retire expected pinnedRules>=1, got %v", retA)
	}
	hasPinnedRulesBlocker := false
	for _, raw := range retA["blockers"].([]any) {
		if raw.(string) == "pinned_rules" {
			hasPinnedRulesBlocker = true
		}
	}
	if !hasPinnedRulesBlocker {
		t.Fatalf("poolA retire blockers missing pinned_rules: %v", retA["blockers"])
	}
	if delA := callDrive("DELETE", "/api/v1/admin/pools/"+poolA, superCookie, nil, nil); delA.Code != 409 {
		t.Fatalf("DELETE poolA referenced by group rule expected 409, got %d %s", delA.Code, delA.Body.String())
	}

	// Delete group G2 -> removes memberships and G2 rule; pg-u1 falls back cleanly to site default ("default").
	if delG2 := callDrive("DELETE", "/api/v1/admin/groups/"+g2, superCookie, nil, nil); delG2.Code != 204 {
		t.Fatalf("DELETE G2 expected 204, got %d %s", delG2.Code, delG2.Body.String())
	}
	if p := filePool(uploadTo(u1Cookie, "", "after-group-delete.txt", bytes.Repeat([]byte("S"), 64))); p != "default" {
		t.Fatalf("after G2 deletion pg-u1 must fall back to site default, got %s", p)
	}

	// Legacy SQL update users set pool=... / null trigger synchronization.
	d.rows("update users set pool=$1 where id='pg-u2'", poolA)
	if r := d.one("select pool_ids::text pids from pool_rules where scope='user' and scope_id='pg-u2'"); r == nil || r.s("pids") != fmt.Sprintf(`[%q]`, poolA) {
		t.Fatalf("legacy SQL users.pool set did not sync to pool_rules: %v", r)
	}
	d.rows("update users set pool=null where id='pg-u2'")
	if r := d.one("select 1 x from pool_rules where scope='user' and scope_id='pg-u2'"); r != nil {
		t.Fatalf("legacy SQL users.pool=null did not clear single-pool rule: %v", r)
	}

	// Audit trail must record group lifecycle, membership changes, and pool rule changes.
	for _, act := range []string{"pool-group-create", "pool-group-rename", "pool-group-delete", "user-group-update", "pool-rule-update"} {
		if d.one("select id from audit where action=$1 limit 1", act) == nil {
			t.Fatalf("missing required audit entry %q", act)
		}
	}
}

func TestPoolAutoAndManualWeightSelectionAndCompat(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	superCookie := seedUserSession(d, "aw-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "aw-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	prevRand := chooseRandFloat
	prevStat := statPoolFS
	t.Cleanup(func() {
		chooseRandFloat = prevRand
		statPoolFS = prevStat
	})

	// 1. Fresh default pool defaults to weightMode="auto"; API defaults & legacy numeric weight backward compat.
	initPools := decodeJSON(t, callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil))
	defPool := findPoolItem(t, initPools, "default")
	if defPool.s("weightMode") != "auto" || defPool["effectiveWeightBytes"] == nil {
		t.Fatalf("fresh default pool expected weightMode=auto with effectiveWeightBytes, got %v", defPool)
	}

	// Omitted weightMode & weight -> defaults to auto (BD-33).
	cAuto1 := callDrive("POST", "/api/v1/admin/pools", superCookie,
		strings.NewReader(fmt.Sprintf(`{"name":"Auto Pool 1","driver":"local","budget":%d}`, 100<<20)), jsonHdr)
	if cAuto1.Code != 200 {
		t.Fatalf("create pAuto1 default auto: %d %s", cAuto1.Code, cAuto1.Body.String())
	}
	pAuto1Obj := decodeJSON(t, cAuto1)
	pAuto1 := pAuto1Obj.s("id")
	if pAuto1Obj.s("weightMode") != "auto" {
		t.Fatalf("POST without weight expected weightMode=auto, got %v", pAuto1Obj)
	}

	// Explicit weightMode="auto".
	cAuto2 := callDrive("POST", "/api/v1/admin/pools", superCookie,
		strings.NewReader(fmt.Sprintf(`{"name":"Auto Pool 2","driver":"local","budget":%d,"weightMode":"auto"}`, 300<<20)), jsonHdr)
	if cAuto2.Code != 200 {
		t.Fatalf("create pAuto2 explicit auto: %d %s", cAuto2.Code, cAuto2.Body.String())
	}
	pAuto2 := decodeJSON(t, cAuto2).s("id")

	// Legacy numeric weight without weightMode -> manual compat.
	cLeg := callDrive("POST", "/api/v1/admin/pools", superCookie,
		strings.NewReader(`{"name":"Legacy Manual Pool","driver":"local","budget":0,"weight":7}`), jsonHdr)
	if cLeg.Code != 200 {
		t.Fatalf("create legacy manual pool: %d %s", cLeg.Code, cLeg.Body.String())
	}
	legObj := decodeJSON(t, cLeg)
	legID := legObj.s("id")
	if legObj.s("weightMode") != "manual" || jsonInt64(t, legObj, "weight") != 7 || legObj["effectiveWeightBytes"] != nil {
		t.Fatalf("legacy POST with weight=7 expected manual/7/nil effectiveWeightBytes, got %v", legObj)
	}

	// Invalid weightMode / manual weight validation -> 400.
	for _, badBody := range []string{
		`{"name":"BadWM","driver":"local","budget":0,"weightMode":"bogus"}`,
		`{"name":"MissingManualW","driver":"local","budget":0,"weightMode":"manual"}`,
		`{"name":"OverManualW","driver":"local","budget":0,"weightMode":"manual","weight":1001}`,
		`{"name":"ZeroManualW","driver":"local","budget":0,"weightMode":"manual","weight":0}`,
	} {
		if r := callDrive("POST", "/api/v1/admin/pools", superCookie, strings.NewReader(badBody), jsonHdr); r.Code != 400 {
			t.Fatalf("POST %s expected 400, got %d %s", badBody, r.Code, r.Body.String())
		}
	}

	// PATCH auto <-> manual preserves stored fallback weight; legacy PATCH {"weight":9} switches to manual; {"weight":null} switches to auto.
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+legID, superCookie, strings.NewReader(`{"weightMode":"auto"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("PATCH legID auto: %d %s", r.Code, r.Body.String())
	} else if o := decodeJSON(t, r); o.s("weightMode") != "auto" || jsonInt64(t, o, "weight") != 7 {
		t.Fatalf("PATCH weightMode=auto should preserve fallback weight=7, got %v", o)
	}
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+legID, superCookie, strings.NewReader(`{"weightMode":"manual"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("PATCH legID back to manual: %d %s", r.Code, r.Body.String())
	} else if o := decodeJSON(t, r); o.s("weightMode") != "manual" || jsonInt64(t, o, "weight") != 7 {
		t.Fatalf("PATCH weightMode=manual without weight should keep weight=7, got %v", o)
	}
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+legID, superCookie, strings.NewReader(`{"weight":9}`), jsonHdr); r.Code != 200 {
		t.Fatalf("legacy PATCH weight=9: %d %s", r.Code, r.Body.String())
	} else if o := decodeJSON(t, r); o.s("weightMode") != "manual" || jsonInt64(t, o, "weight") != 9 {
		t.Fatalf("legacy PATCH weight=9 expected manual/9, got %v", o)
	}
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+legID, superCookie, strings.NewReader(`{"weight":null}`), jsonHdr); r.Code != 200 {
		t.Fatalf("PATCH weight=null -> auto: %d %s", r.Code, r.Body.String())
	} else if o := decodeJSON(t, r); o.s("weightMode") != "auto" || jsonInt64(t, o, "weight") != 9 {
		t.Fatalf("PATCH weight=null expected auto preserving weight=9, got %v", o)
	}

	// Stub statPoolFS so pAuto1 and pAuto2 have ample disk space and exact budget-governed writable capacity (100 MiB vs 300 MiB).
	bulkRoot := filepath.Join(root, "postgres", "bulk")
	statPoolFS = func(path string) (fsStats, error) {
		switch path {
		case bulkRoot, bulk.Name(), filepath.Join(bulkRoot, "default"), filepath.Join(bulk.Name(), "default"):
			return fsStats{dev: 900, fsType: 0xef53, free: 10 << 30, rawWritable: 9 << 30}, nil
		case filepath.Join(bulkRoot, pAuto1), filepath.Join(bulk.Name(), pAuto1):
			return fsStats{dev: 901, fsType: 0xef53, free: 10 << 30, rawWritable: 9 << 30}, nil
		case filepath.Join(bulkRoot, pAuto2), filepath.Join(bulk.Name(), pAuto2):
			return fsStats{dev: 902, fsType: 0xef53, free: 10 << 30, rawWritable: 9 << 30}, nil
		default:
			return prevStat(path)
		}
	}

	// Pin aw-u to [pAuto1, pAuto2] with allowOverflow=false.
	if r := callDrive("PUT", "/api/v1/admin/pool-rules/user/aw-u", superCookie,
		strings.NewReader(fmt.Sprintf(`{"poolIds":[%q,%q],"allowOverflow":false}`, pAuto1, pAuto2)), jsonHdr); r.Code != 200 {
		t.Fatalf("set user multi-pool rule: %d %s", r.Code, r.Body.String())
	}

	uploadSample := func(name string, draw float64, sz int) string {
		t.Helper()
		chooseRandFloat = func() float64 { return draw }
		body, ct := multipartBody(t, "", name, bytes.Repeat([]byte("w"), sz))
		rec := callDrive("POST", "/api/v1/files", userCookie, body, map[string]string{"Content-Type": ct})
		if rec.Code != 200 {
			t.Fatalf("upload %s (draw=%.2f): %d %s", name, draw, rec.Code, rec.Body.String())
		}
		return d.one("select pool from tree where id=$1", decodeJSON(t, rec).s("id")).s("pool")
	}

	// 2. Pure auto tier: pAuto1 writable=100 MiB, pAuto2 writable=300 MiB (exact 1:3 boundary at 0.25).
	for i, tc := range []struct {
		draw float64
		want string
	}{
		{0.05, pAuto1},
		{0.15, pAuto1},
		{0.24, pAuto1},
		{0.26, pAuto2},
		{0.50, pAuto2},
		{0.75, pAuto2},
		{0.95, pAuto2},
	} {
		if got := uploadSample(fmt.Sprintf("auto-1to3-%d.bin", i), tc.draw, 16); got != tc.want {
			t.Fatalf("pure auto 1:3 draw=%.2f expected %s, got %s", tc.draw, tc.want, got)
		}
	}

	// Dynamic writable shift: lower pAuto2 budget to 100 MiB -> 1:1 boundary at 0.50 without extra disk probe.
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+pAuto2, superCookie,
		strings.NewReader(fmt.Sprintf(`{"budget":%d}`, 100<<20)), jsonHdr); r.Code != 200 {
		t.Fatalf("update pAuto2 budget to 100 MiB: %d %s", r.Code, r.Body.String())
	}
	if got := uploadSample("auto-1to1-low.bin", 0.45, 16); got != pAuto1 {
		t.Fatalf("pure auto 1:1 draw=0.45 expected %s, got %s", pAuto1, got)
	}
	if got := uploadSample("auto-1to1-high.bin", 0.55, 16); got != pAuto2 {
		t.Fatalf("pure auto 1:1 draw=0.55 expected %s, got %s", pAuto2, got)
	}

	// 3. Pure manual tier: pAuto1 budget=300 MiB (manual weight=1) vs pAuto2 budget=100 MiB (manual weight=2).
	// Manual ratio 1:2 (boundary 1/3) must govern rather than writable 3:1 (0.75).
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+pAuto1, superCookie,
		strings.NewReader(fmt.Sprintf(`{"budget":%d,"weightMode":"manual","weight":1}`, 300<<20)), jsonHdr); r.Code != 200 {
		t.Fatalf("set pAuto1 manual 1: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+pAuto2, superCookie,
		strings.NewReader(`{"weightMode":"manual","weight":2}`), jsonHdr); r.Code != 200 {
		t.Fatalf("set pAuto2 manual 2: %d %s", r.Code, r.Body.String())
	}
	for i, tc := range []struct {
		draw float64
		want string
	}{
		{0.10, pAuto1},
		{0.30, pAuto1},
		{0.36, pAuto2},
		{0.60, pAuto2},
		{0.90, pAuto2},
	} {
		if got := uploadSample(fmt.Sprintf("manual-1to2-%d.bin", i), tc.draw, 16); got != tc.want {
			t.Fatalf("pure manual 1:2 draw=%.2f expected %s, got %s", tc.draw, tc.want, got)
		}
	}

	// 4. Conservative fallback on undecided cases:
	// (a) Mixed auto (pAuto1: auto, fallback weight=1, writable 300 MiB) + manual (pAuto2: manual, weight=2, writable 100 MiB).
	// Must NOT starve pAuto2 by comparing raw bytes (300 MiB) against manual 2; falls back to stored numeric weights 1:2.
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+pAuto1, superCookie, strings.NewReader(`{"weightMode":"auto"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("switch pAuto1 back to auto: %d %s", r.Code, r.Body.String())
	}
	if got := uploadSample("mixed-low.bin", 0.20, 16); got != pAuto1 {
		t.Fatalf("mixed tier fallback 1:2 draw=0.20 expected %s, got %s", pAuto1, got)
	}
	if got := uploadSample("mixed-mid.bin", 0.50, 16); got != pAuto2 {
		t.Fatalf("mixed tier fallback 1:2 draw=0.50 must not starve manual pool %s, got %s", pAuto2, got)
	}

	// (b) Auto pool with unknown physical writable capacity (hasStorageFS=false) conservatively falls back to numeric weights.
	unknownCandidates := []*poolEval{
		{id: "local-auto", weightMode: "auto", weight: 1, hasStorageFS: true, rawWriteLimit: 300 << 20},
		{id: "remote-auto-unknown", weightMode: "auto", weight: 2, hasStorageFS: false, rawWriteLimit: 100 << 20},
	}
	chooseRandFloat = func() float64 { return 0.50 }
	if got := pickWeightedPool(unknownCandidates); got != "remote-auto-unknown" {
		t.Fatalf("auto tier with unknown-capacity pool expected numeric fallback (1:2 -> remote at 0.50), got %s", got)
	}

	// 5. POOL-06 in-flight tus binding unchanged across weight-mode changes + allowOverflow=false boundary preserved.
	chooseRandFloat = func() float64 { return 0.10 }
	tusPayload := bytes.Repeat([]byte("P"), 128)
	tusCreate := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   strconv.Itoa(len(tusPayload)),
		"Upload-Metadata": tusMeta(map[string]string{"filename": "inflight-weight-change.bin"}),
	})
	if tusCreate.Code != 201 {
		t.Fatalf("tus create: %d %s", tusCreate.Code, tusCreate.Body.String())
	}
	tusLoc := tusCreate.Header().Get("Location")
	tusID := tusLoc[strings.LastIndex(tusLoc, "/")+1:]
	if got := d.one("select pool from uploads where id=$1", tusID).s("pool"); got != pAuto1 {
		t.Fatalf("expected tus upload bound to %s, got %s", pAuto1, got)
	}
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+pAuto2, superCookie, strings.NewReader(`{"weightMode":"manual","weight":999}`), jsonHdr); r.Code != 200 {
		t.Fatalf("boost pAuto2 manual weight: %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+pAuto1, superCookie, strings.NewReader(`{"status":"readonly"}`), jsonHdr); r.Code != 200 {
		t.Fatalf("set pAuto1 readonly: %d %s", r.Code, r.Body.String())
	}
	tusPatch := callDrive("PATCH", tusLoc, userCookie, bytes.NewReader(tusPayload), map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	})
	if tusPatch.Code != 204 || d.one("select pool from tree where id=$1", tusPatch.Header().Get("Upload-File-Id")).s("pool") != pAuto1 {
		t.Fatalf("in-flight tus upload must finish on original pool %s after weight/status change: %d %s", pAuto1, tusPatch.Code, tusPatch.Body.String())
	}

	// Overflow boundary preserved: shrink pAuto2 budget to 100 B while pAuto1 is readonly -> upload 512 B returns 507 capacity (never spills to default).
	if r := callDrive("PATCH", "/api/v1/admin/pools/"+pAuto2, superCookie, strings.NewReader(`{"budget":100}`), jsonHdr); r.Code != 200 {
		t.Fatalf("shrink pAuto2 budget: %d %s", r.Code, r.Body.String())
	}
	bodyOver, ctOver := multipartBody(t, "", "no-spill.bin", bytes.Repeat([]byte("Z"), 512))
	if recOver := callDrive("POST", "/api/v1/files", userCookie, bodyOver, map[string]string{"Content-Type": ctOver}); recOver.Code != 507 || decodeJSON(t, recOver).s("code") != "capacity" {
		t.Fatalf("over-budget pinned tier with allowOverflow=false expected 507 capacity, got %d %s", recOver.Code, recOver.Body.String())
	}
}
