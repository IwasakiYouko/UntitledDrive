// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type gatedChunkReader struct {
	r       *bytes.Reader
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
	timeout time.Duration
}

func (g *gatedChunkReader) Read(p []byte) (int, error) {
	var timedOut bool
	g.once.Do(func() {
		close(g.entered)
		timer := time.NewTimer(g.timeout)
		defer timer.Stop()
		select {
		case <-g.release:
		case <-timer.C:
			timedOut = true
		}
	})
	if timedOut {
		return 0, errors.New("gatedChunkReader timed out waiting for concurrent overlap release")
	}
	return g.r.Read(p)
}

func waitActiveServeSlots(want int, timeout time.Duration) bool {
	if len(slots) >= want {
		return true
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		runtime.Gosched()
		if len(slots) >= want {
			return true
		}
		select {
		case <-deadline.C:
			return len(slots) >= want
		case <-ticker.C:
		}
	}
}

func findCapGroup(t *testing.T, summary M, id string) M {
	t.Helper()
	raw, ok := summary["capacityGroups"].([]any)
	if !ok {
		t.Fatalf("missing capacityGroups in summary: %v", summary)
	}
	for _, it := range raw {
		m := M(it.(map[string]any))
		if m.s("id") == id {
			return m
		}
	}
	t.Fatalf("capacityGroup %q not found in summary: %v", id, summary)
	return nil
}

func TestPool031ConcurrentThreeUploadsAddEnableAndCapacityDelta(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	superCookie := seedUserSession(d, "p031-sup", "superadmin", 64<<20)
	userCookie := seedUserSession(d, "p031-u", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	const (
		defaultFree        = int64(300 << 20)
		defaultRawWritable = int64(200 << 20)
		hdd2Free           = int64(500 << 20)
		hdd2RawWritable    = int64(400 << 20)
		chunkSize          = 4096
		totalChunks        = 4
		fileSize           = chunkSize * totalChunks // 16384 B per upload
		uploadCount        = 3
		totalReserved      = int64(uploadCount * fileSize) // 49152 B
		gateTimeout        = 5 * time.Second
	)

	bulkRoot := filepath.Clean(filepath.Join(root, "postgres", "bulk"))
	defaultDir := filepath.Clean(filepath.Join(bulkRoot, "default"))
	bulkPrefix := bulkRoot + string(os.PathSeparator)

	// Install the simulated distinct-filesystem stub ONCE before any concurrent goroutine starts,
	// with zero shared mutable state inside the stub so concurrent requests never mutate global stubs.
	// Scope: container-visible paths under BULK_DIR only (does not substitute for real host mount or browser polling).
	prevStat := statPoolFS
	statPoolFS = func(path string) (fsStats, error) {
		clean := filepath.Clean(path)
		if clean == bulkRoot || clean == defaultDir {
			return fsStats{dev: 101, free: defaultFree, rawWritable: defaultRawWritable}, nil
		}
		if strings.HasPrefix(clean, bulkPrefix) {
			return fsStats{dev: 303, free: hdd2Free, rawWritable: hdd2RawWritable}, nil
		}
		return prevStat(path)
	}
	var hdd2ID string
	t.Cleanup(func() {
		if hdd2ID != "" {
			clearObservedSeparateMount(hdd2ID)
		}
		clearObservedDefaultMount()
		statPoolFS = prevStat
	})

	type uploadItem struct {
		name    string
		payload []byte
		loc     string
		upID    string
		fileID  string
	}
	ups := make([]uploadItem, uploadCount)
	for i := range ups {
		seed := fmt.Sprintf("POOL031-CONCURRENT-UPLOAD-%02d----", i+1) // 32 bytes
		ups[i] = uploadItem{
			name:    fmt.Sprintf("pool031-concurrent-%d.bin", i+1),
			payload: bytes.Repeat([]byte(seed), fileSize/len(seed)),
		}
		if len(ups[i].payload) != fileSize {
			t.Fatalf("payload[%d] len=%d want %d", i, len(ups[i].payload), fileSize)
		}
	}

	// 1. Establish 3 active in-flight tus uploads bound to default (chunk 1 uploaded: pos=4096 each).
	for i := range ups {
		initRec := callDrive("POST", "/api/upload/tus", userCookie, nil, map[string]string{
			"Tus-Resumable":   "1.0.0",
			"Upload-Length":   strconv.Itoa(fileSize),
			"Upload-Metadata": tusMeta(map[string]string{"filename": ups[i].name}),
		})
		if initRec.Code != 201 {
			t.Fatalf("create upload[%d]: %d %s", i, initRec.Code, initRec.Body.String())
		}
		ups[i].loc = initRec.Header().Get("Location")
		ups[i].upID = filepath.Base(ups[i].loc)
		p1 := callDrive("PATCH", ups[i].loc, userCookie, bytes.NewReader(ups[i].payload[:chunkSize]), map[string]string{
			"Tus-Resumable": "1.0.0",
			"Upload-Offset": "0",
			"Content-Type":  "application/offset+octet-stream",
		})
		if p1.Code != 204 || p1.Header().Get("Upload-Offset") != strconv.Itoa(chunkSize) {
			t.Fatalf("upload[%d] chunk 1 failed: %d offset=%q %s", i, p1.Code, p1.Header().Get("Upload-Offset"), p1.Body.String())
		}
	}

	assertUploadRows := func(wantPos int64) {
		t.Helper()
		for i, u := range ups {
			row := d.one("select pool,pos,size from uploads where id=$1", u.upID)
			if row == nil || row.s("pool") != "default" || row.n("pos") != wantPos || row.n("size") != fileSize {
				t.Fatalf("upload[%d] (%s) DB binding mismatch: got %v want pool=default pos=%d size=%d", i, u.upID, row, wantPos, fileSize)
			}
		}
	}
	assertUploadRows(chunkSize)

	// 2. True concurrent overlap during readonly local pool creation:
	//    All 3 uploads stream chunk 2 (4096..8192) concurrently with POST /api/v1/admin/pools (status=readonly).
	createEntered := make(chan struct{})
	createRelease := make(chan struct{})
	var createReleaseOnce sync.Once
	releaseCreate := func() { createReleaseOnce.Do(func() { close(createRelease) }) }
	defer releaseCreate()

	createPatchRecs := make([]*httptest.ResponseRecorder, uploadCount)
	var createPoolRec *httptest.ResponseRecorder
	var wgCreate sync.WaitGroup

	wgCreate.Add(1)
	go func() {
		defer wgCreate.Done()
		gr := &gatedChunkReader{
			r:       bytes.NewReader(ups[0].payload[chunkSize : 2*chunkSize]),
			entered: createEntered,
			release: createRelease,
			timeout: gateTimeout,
		}
		createPatchRecs[0] = callDrive("PATCH", ups[0].loc, userCookie, gr, map[string]string{
			"Tus-Resumable": "1.0.0",
			"Upload-Offset": strconv.Itoa(chunkSize),
			"Content-Type":  "application/offset+octet-stream",
		})
	}()

	select {
	case <-createEntered:
	case <-time.After(gateTimeout):
		releaseCreate()
		wgCreate.Wait()
		t.Fatalf("timed out waiting for upload[0] chunk 2 to enter tus handler")
	}

	for i := 1; i < uploadCount; i++ {
		idx := i
		wgCreate.Add(1)
		go func() {
			defer wgCreate.Done()
			createPatchRecs[idx] = callDrive("PATCH", ups[idx].loc, userCookie, bytes.NewReader(ups[idx].payload[chunkSize:2*chunkSize]), map[string]string{
				"Tus-Resumable": "1.0.0",
				"Upload-Offset": strconv.Itoa(chunkSize),
				"Content-Type":  "application/offset+octet-stream",
			})
		}()
	}
	wgCreate.Add(1)
	go func() {
		defer wgCreate.Done()
		createPoolRec = callDrive("POST", "/api/v1/admin/pools", superCookie,
			strings.NewReader(`{"name":"POOL-03.1 Local HDD2","driver":"local","budget":0,"weight":1,"status":"readonly"}`), jsonHdr)
	}()

	createOverlapOK := waitActiveServeSlots(uploadCount+1, gateTimeout)
	releaseCreate()
	wgCreate.Wait()

	if !createOverlapOK {
		t.Fatalf("expected all %d concurrent requests (3 uploads + create pool) to overlap in serve()", uploadCount+1)
	}
	for i, rec := range createPatchRecs {
		if rec == nil || rec.Code != 204 || rec.Header().Get("Upload-Offset") != strconv.Itoa(2*chunkSize) {
			t.Fatalf("upload[%d] chunk 2 failed during concurrent pool create: rec=%v", i, rec)
		}
	}
	if createPoolRec == nil || createPoolRec.Code != 200 {
		t.Fatalf("POST /admin/pools (readonly) failed during concurrent uploads: rec=%v", createPoolRec)
	}
	hdd2Created := decodeJSON(t, createPoolRec)
	hdd2ID = hdd2Created.s("id")
	if hdd2ID == "" || hdd2Created.s("status") != "readonly" || hdd2Created.s("effectiveStatus") != "readonly" ||
		hdd2Created.b("canWrite") || !hdd2Created.b("sentinelOk") || hdd2Created.s("mountStatus") != "separate_fs" ||
		hdd2Created.s("capacityGroup") != "fs:303" {
		t.Fatalf("unexpected readonly pool creation response: %v", hdd2Created)
	}
	assertUploadRows(2 * chunkSize)

	// 3. Measure fixed pre-enable total allocatable capacity (all 3 uploads at pos=8192 -> unwritten=24576 B on fs:101;
	//    readonly hdd2 on fs:303 contributes 0 writable bytes).
	const unwrittenBeforeEnable = int64(uploadCount * 2 * chunkSize) // 24576 B
	const expectedBeforeWritable = defaultRawWritable - unwrittenBeforeEnable

	beforePoolsRec := callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
	if beforePoolsRec.Code != 200 {
		t.Fatalf("GET /admin/pools before enable: %d %s", beforePoolsRec.Code, beforePoolsRec.Body.String())
	}
	beforeSummary := M(decodeJSON(t, beforePoolsRec)["summary"].(map[string]any))
	if jsonInt64(t, beforeSummary, "writablePools") != 1 || jsonInt64(t, beforeSummary, "knownWritable") != expectedBeforeWritable {
		t.Fatalf("pre-enable /admin/pools summary mismatch: got %v want writablePools=1 knownWritable=%d", beforeSummary, expectedBeforeWritable)
	}
	beforeFs101 := findCapGroup(t, beforeSummary, "fs:101")
	beforeFs303 := findCapGroup(t, beforeSummary, "fs:303")
	if jsonInt64(t, beforeFs101, "uploadReserved") != totalReserved || jsonInt64(t, beforeFs101, "unwrittenReserved") != unwrittenBeforeEnable ||
		jsonInt64(t, beforeFs101, "writable") != expectedBeforeWritable || jsonInt64(t, beforeFs303, "writable") != 0 {
		t.Fatalf("pre-enable capacityGroups mismatch: fs:101=%v fs:303=%v", beforeFs101, beforeFs303)
	}

	beforeDashRec := callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil)
	if beforeDashRec.Code != 200 {
		t.Fatalf("GET /admin/dashboard before enable: %d %s", beforeDashRec.Code, beforeDashRec.Body.String())
	}
	beforeDashSummary := M(decodeJSON(t, beforeDashRec)["poolSummary"].(map[string]any))
	if jsonInt64(t, beforeDashSummary, "writablePools") != 1 || jsonInt64(t, beforeDashSummary, "knownWritable") != expectedBeforeWritable {
		t.Fatalf("pre-enable /admin/dashboard poolSummary mismatch: got %v want knownWritable=%d", beforeDashSummary, expectedBeforeWritable)
	}

	// 4. True concurrent overlap during enabling hdd2 to active:
	//    All 3 uploads stream chunk 3 (8192..12288) concurrently with PATCH /api/v1/admin/pools/<hdd2ID> (status=active)
	//    and immediate capacity reads on /admin/pools & /admin/dashboard, timing from enable start to first updated response.
	enableEntered := make(chan struct{})
	enableRelease := make(chan struct{})
	var enableReleaseOnce sync.Once
	releaseEnable := func() { enableReleaseOnce.Do(func() { close(enableRelease) }) }
	defer releaseEnable()

	enablePatchRecs := make([]*httptest.ResponseRecorder, uploadCount)
	var (
		enablePoolRec *httptest.ResponseRecorder
		afterPoolsRec *httptest.ResponseRecorder
		afterDashRec  *httptest.ResponseRecorder
		elapsedPools  time.Duration
		elapsedDash   time.Duration
		wgEnable      sync.WaitGroup
	)

	wgEnable.Add(1)
	go func() {
		defer wgEnable.Done()
		gr := &gatedChunkReader{
			r:       bytes.NewReader(ups[0].payload[2*chunkSize : 3*chunkSize]),
			entered: enableEntered,
			release: enableRelease,
			timeout: gateTimeout,
		}
		enablePatchRecs[0] = callDrive("PATCH", ups[0].loc, userCookie, gr, map[string]string{
			"Tus-Resumable": "1.0.0",
			"Upload-Offset": strconv.Itoa(2 * chunkSize),
			"Content-Type":  "application/offset+octet-stream",
		})
	}()

	select {
	case <-enableEntered:
	case <-time.After(gateTimeout):
		releaseEnable()
		wgEnable.Wait()
		t.Fatalf("timed out waiting for upload[0] chunk 3 to enter tus handler")
	}

	for i := 1; i < uploadCount; i++ {
		idx := i
		wgEnable.Add(1)
		go func() {
			defer wgEnable.Done()
			enablePatchRecs[idx] = callDrive("PATCH", ups[idx].loc, userCookie, bytes.NewReader(ups[idx].payload[2*chunkSize:3*chunkSize]), map[string]string{
				"Tus-Resumable": "1.0.0",
				"Upload-Offset": strconv.Itoa(2 * chunkSize),
				"Content-Type":  "application/offset+octet-stream",
			})
		}()
	}
	wgEnable.Add(1)
	go func() {
		defer wgEnable.Done()
		enableStart := time.Now()
		enablePoolRec = callDrive("PATCH", "/api/v1/admin/pools/"+hdd2ID, superCookie,
			strings.NewReader(`{"status":"active"}`), jsonHdr)
		if enablePoolRec.Code == 200 {
			afterPoolsRec = callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
			elapsedPools = time.Since(enableStart)
			afterDashRec = callDrive("GET", "/api/v1/admin/dashboard", superCookie, nil, nil)
			elapsedDash = time.Since(enableStart)
		}
	}()

	enableOverlapOK := waitActiveServeSlots(uploadCount+1, gateTimeout)
	releaseEnable()
	wgEnable.Wait()

	if !enableOverlapOK {
		t.Fatalf("expected all %d concurrent requests (3 uploads + enable pool) to overlap in serve()", uploadCount+1)
	}
	for i, rec := range enablePatchRecs {
		if rec == nil || rec.Code != 204 || rec.Header().Get("Upload-Offset") != strconv.Itoa(3*chunkSize) {
			t.Fatalf("upload[%d] chunk 3 failed during concurrent pool enable: rec=%v", i, rec)
		}
	}
	if enablePoolRec == nil || enablePoolRec.Code != 200 {
		t.Fatalf("PATCH /admin/pools/%s (active) failed: rec=%v", hdd2ID, enablePoolRec)
	}
	hdd2Enabled := decodeJSON(t, enablePoolRec)
	if hdd2Enabled.s("status") != "active" || hdd2Enabled.s("effectiveStatus") != "active" ||
		!hdd2Enabled.b("canWrite") || hdd2Enabled.s("mountStatus") != "separate_fs" ||
		jsonInt64(t, hdd2Enabled, "writable") != hdd2RawWritable {
		t.Fatalf("unexpected enabled pool response: %v", hdd2Enabled)
	}
	if afterPoolsRec == nil || afterPoolsRec.Code != 200 {
		t.Fatalf("GET /admin/pools after enable failed: rec=%v", afterPoolsRec)
	}
	if afterDashRec == nil || afterDashRec.Code != 200 {
		t.Fatalf("GET /admin/dashboard after enable failed: rec=%v", afterDashRec)
	}
	if elapsedPools > 60*time.Second || elapsedDash > 60*time.Second {
		t.Fatalf("POOL-03.1 capacity reflection exceeded 60s: pools=%v dashboard=%v", elapsedPools, elapsedDash)
	}
	t.Logf("POOL-03.1 capacity reflection elapsed (API readback under simulated separate_fs): /admin/pools=%v /admin/dashboard=%v", elapsedPools, elapsedDash)

	assertEnabledSummary := func(label string, summary M) {
		t.Helper()
		if jsonInt64(t, summary, "writablePools") != 2 {
			t.Fatalf("%s expected writablePools=2, got %v", label, summary)
		}
		fs101 := findCapGroup(t, summary, "fs:101")
		fs303 := findCapGroup(t, summary, "fs:303")
		unwritten := jsonInt64(t, fs101, "unwrittenReserved")
		if jsonInt64(t, fs101, "uploadReserved") != totalReserved {
			t.Fatalf("%s fs:101 expected uploadReserved=%d (all 3 uploads still on default), got %v", label, totalReserved, fs101)
		}
		if unwritten < int64(uploadCount*chunkSize) || unwritten > unwrittenBeforeEnable || unwritten%chunkSize != 0 {
			t.Fatalf("%s fs:101 unexpected unwrittenReserved=%d (want multiple of %d in [%d,%d])", label, unwritten, chunkSize, uploadCount*chunkSize, unwrittenBeforeEnable)
		}
		wantFs101Writable := defaultRawWritable - unwritten
		gotFs101Writable := jsonInt64(t, fs101, "writable")
		gotFs303Writable := jsonInt64(t, fs303, "writable")
		gotTotalWritable := jsonInt64(t, summary, "knownWritable")
		if gotFs101Writable != wantFs101Writable || gotFs303Writable != hdd2RawWritable ||
			jsonInt64(t, fs303, "uploadReserved") != 0 || jsonInt64(t, fs303, "unwrittenReserved") != 0 {
			t.Fatalf("%s capacityGroups mismatch: fs:101=%v fs:303=%v", label, fs101, fs303)
		}
		if gotTotalWritable != wantFs101Writable+hdd2RawWritable || gotTotalWritable-gotFs101Writable != hdd2RawWritable {
			t.Fatalf("%s total knownWritable mismatch: got %d want %d (delta over fs:101=%d want %d)",
				label, gotTotalWritable, wantFs101Writable+hdd2RawWritable, gotTotalWritable-gotFs101Writable, hdd2RawWritable)
		}
	}
	assertEnabledSummary("immediate /admin/pools", M(decodeJSON(t, afterPoolsRec)["summary"].(map[string]any)))
	assertEnabledSummary("immediate /admin/dashboard", M(decodeJSON(t, afterDashRec)["poolSummary"].(map[string]any)))

	// Deterministic post-chunk-3 capacity check (all 3 uploads still in-flight at pos=12288, unwritten=12288 B):
	assertUploadRows(3 * chunkSize)
	const unwrittenAfterChunk3 = int64(uploadCount * chunkSize) // 12288 B
	const expectedPostChunk3Writable = defaultRawWritable + hdd2RawWritable - unwrittenAfterChunk3
	settledPoolsRec := callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
	if settledPoolsRec.Code != 200 {
		t.Fatalf("GET /admin/pools settled: %d %s", settledPoolsRec.Code, settledPoolsRec.Body.String())
	}
	settledSummary := M(decodeJSON(t, settledPoolsRec)["summary"].(map[string]any))
	if jsonInt64(t, settledSummary, "knownWritable") != expectedPostChunk3Writable {
		t.Fatalf("settled in-flight knownWritable mismatch: got %d want %d (summary=%v)",
			jsonInt64(t, settledSummary, "knownWritable"), expectedPostChunk3Writable, settledSummary)
	}

	// 5. Complete all 3 in-flight uploads (chunk 4: 12288..16384) concurrently with zero disconnect/retry,
	//    then confirm original default pool binding, exact file content, and final unreserved total capacity.
	finalPatchRecs := make([]*httptest.ResponseRecorder, uploadCount)
	var wgFinal sync.WaitGroup
	for i := range ups {
		idx := i
		wgFinal.Add(1)
		go func() {
			defer wgFinal.Done()
			finalPatchRecs[idx] = callDrive("PATCH", ups[idx].loc, userCookie, bytes.NewReader(ups[idx].payload[3*chunkSize:]), map[string]string{
				"Tus-Resumable": "1.0.0",
				"Upload-Offset": strconv.Itoa(3 * chunkSize),
				"Content-Type":  "application/offset+octet-stream",
			})
		}()
	}
	wgFinal.Wait()

	for i, rec := range finalPatchRecs {
		if rec == nil || rec.Code != 204 || rec.Header().Get("Upload-File-Id") == "" {
			t.Fatalf("upload[%d] final chunk failed: rec=%v", i, rec)
		}
		ups[i].fileID = rec.Header().Get("Upload-File-Id")
	}
	if n := d.one("select count(*) n from uploads where uid='p031-u'").n("n"); n != 0 {
		t.Fatalf("expected 0 remaining uploads after completion, got %d", n)
	}
	for i, u := range ups {
		meta := d.one("select pool,size from tree where id=$1", u.fileID)
		if meta == nil || meta.s("pool") != "default" || meta.n("size") != fileSize {
			t.Fatalf("completed upload[%d] (%s) pool binding or size changed: got %v want pool=default size=%d", i, u.fileID, meta, fileSize)
		}
		dl := callDrive("GET", "/api/v1/files/"+u.fileID+"/download", userCookie, nil, nil)
		if dl.Code != 200 || !bytes.Equal(dl.Body.Bytes(), u.payload) {
			t.Fatalf("completed upload[%d] (%s) download content mismatch: code=%d len=%d", i, u.fileID, dl.Code, dl.Body.Len())
		}
	}

	finalPoolsRec := callDrive("GET", "/api/v1/admin/pools", superCookie, nil, nil)
	if finalPoolsRec.Code != 200 {
		t.Fatalf("GET /admin/pools final: %d %s", finalPoolsRec.Code, finalPoolsRec.Body.String())
	}
	finalSummary := M(decodeJSON(t, finalPoolsRec)["summary"].(map[string]any))
	if jsonInt64(t, finalSummary, "writablePools") != 2 ||
		jsonInt64(t, finalSummary, "knownWritable") != defaultRawWritable+hdd2RawWritable {
		t.Fatalf("final knownWritable mismatch: got %v want %d (delta=%d)",
			finalSummary, defaultRawWritable+hdd2RawWritable, hdd2RawWritable)
	}
}
