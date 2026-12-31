// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand/v2"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	mountWatchMu       sync.Mutex
	observedSeparateFS = map[string]bool{}
	observedDefaultDev = map[string]uint64{}
)

func mountWatchKey(pid string) string {
	return bulk.Name() + "\x00" + pid
}

func clearObservedSeparateMount(pid string) {
	mountWatchMu.Lock()
	delete(observedSeparateFS, mountWatchKey(pid))
	mountWatchMu.Unlock()
}

func clearObservedDefaultMount() {
	mountWatchMu.Lock()
	delete(observedDefaultDev, bulk.Name())
	mountWatchMu.Unlock()
}

func poolSentinelMatches(pid, expectedMarker string) bool {
	if expectedMarker == "" {
		return false
	}
	dirInfo, err := bulk.Lstat(pid)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return false
	}
	info, err := bulk.Lstat(pid + "/.drive")
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	b, err := bulk.ReadFile(pid + "/.drive")
	return err == nil && string(b) == expectedMarker
}

func evaluateLocalMount(pid string, markerOK, bulkRootOK bool, bulkRootDev uint64, poolOK bool, poolDev uint64) string {
	if pid == "default" {
		mountWatchMu.Lock()
		startDev, hasStart := observedDefaultDev[bulk.Name()]
		mountWatchMu.Unlock()
		if hasStart && (!poolOK || poolDev != startDev) {
			return "mount_lost"
		}
		if !bulkRootOK || !poolOK {
			return "unknown"
		}
		if poolDev != bulkRootDev {
			return "separate_fs"
		}
		return "default_root"
	}
	key := mountWatchKey(pid)
	mountWatchMu.Lock()
	wasSeparate := observedSeparateFS[key]
	if markerOK && bulkRootOK && poolOK && poolDev != bulkRootDev {
		observedSeparateFS[key] = true
		mountWatchMu.Unlock()
		return "separate_fs"
	}
	mountWatchMu.Unlock()
	if wasSeparate && (!poolOK || (bulkRootOK && poolDev == bulkRootDev)) {
		return "mount_lost"
	}
	if !bulkRootOK || !poolOK {
		return "unknown"
	}
	if poolDev != bulkRootDev {
		return "separate_fs"
	}
	return "same_fs_as_bulk"
}

func checkObservedDefaultMount() {
	mountWatchMu.Lock()
	startDev, hasStart := observedDefaultDev[bulk.Name()]
	mountWatchMu.Unlock()
	if !hasStart {
		return
	}
	pfs, perr := statPoolFS(filepath.Join(bulk.Name(), "default"))
	if perr != nil || pfs.dev != startDev {
		fail(503, "mount", "默认存储池挂载设备已变更，已阻止访问或写入")
	}
}

func localPoolMountLost(pid string) bool {
	if pid == "default" {
		mountWatchMu.Lock()
		startDev, hasStart := observedDefaultDev[bulk.Name()]
		mountWatchMu.Unlock()
		if !hasStart {
			return false
		}
		pfs, perr := statPoolFS(filepath.Join(bulk.Name(), "default"))
		return perr != nil || pfs.dev != startDev
	}
	rfs, rerr := statPoolFS(bulk.Name())
	pfs, perr := statPoolFS(filepath.Join(bulk.Name(), pid))
	return evaluateLocalMount(pid, false, rerr == nil, rfs.dev, perr == nil, pfs.dev) == "mount_lost"
}

func poolDirMatchesForCleanup(pid, driver, expectedMarker string) bool {
	if !poolSentinelMatches(pid, expectedMarker) {
		return false
	}
	if driver == "local" && localPoolMountLost(pid) {
		return false
	}
	return true
}

func checkObservedSeparateMount(pid string) {
	if pid == "default" {
		return
	}
	rfs, rerr := statPoolFS(bulk.Name())
	pfs, perr := statPoolFS(filepath.Join(bulk.Name(), pid))
	if evaluateLocalMount(pid, true, rerr == nil, rfs.dev, perr == nil, pfs.dev) == "mount_lost" {
		fail(503, "mount", "存储池独立挂载已丢失，已阻止回落写入父文件系统")
	}
}

func (d *db) observeLocalPoolsAtStartup() {
	bulkRootFS, bulkRootErr := statPoolFS(bulk.Name())
	bulkRootOK := bulkRootErr == nil
	for _, r := range d.rows("select id,status,marker from pools where driver='local' order by id") {
		pid := r.s("id")
		markerOK := poolSentinelMatches(pid, r.s("marker"))
		pfs, perr := statPoolFS(filepath.Join(bulk.Name(), pid))
		poolOK := perr == nil
		if !markerOK || !poolOK {
			log.Printf("WARNING storage pool %s unavailable at startup (status=%s sentinelOk=%v statOk=%v): writes blocked until mount/sentinel verified", pid, r.s("status"), markerOK, poolOK)
			continue
		}
		if pid == "default" {
			mountWatchMu.Lock()
			observedDefaultDev[bulk.Name()] = pfs.dev
			mountWatchMu.Unlock()
			continue
		}
		_ = evaluateLocalMount(pid, true, bulkRootOK, bulkRootFS.dev, true, pfs.dev)
	}
}

func (d *db) addPool(pid, name string, budget, weight int64) {
	marker := id()
	if err := bulk.Mkdir(pid, 0700); err != nil {
		if errors.Is(err, os.ErrExist) {
			fail(409, "pool_dir_exists", "存储池目录已存在，拒绝覆盖初始化")
		}
		must(err)
	}
	createdDir := true
	createdSentinel := false
	committed := false
	defer func() {
		if !committed {
			if createdSentinel {
				_ = bulk.Remove(pid + "/.drive")
			}
			if createdDir {
				_ = bulk.Remove(pid)
			}
		}
	}()
	f, err := bulk.OpenFile(pid+"/.drive", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	createdSentinel = true
	if _, err := f.WriteString(marker); err != nil {
		_ = f.Close()
		must(err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		must(err)
	}
	must(f.Close())
	syncPool(pid)
	syncDirRelBestEffort(".")
	d.rows("insert into pools(id,name,budget,weight,marker) values($1,$2,$3,$4,$5)", pid, name, budget, weight, marker)
	committed = true
}
func (d *db) checkPool(pid string, write bool) {
	p := require(d.one("select driver,marker,status from pools where id=$1", pid))
	if write && p.s("status") != "active" {
		fail(503, "readonly", "存储池只读")
	}
	if !poolSentinelMatches(pid, p.s("marker")) {
		fail(503, "offline", "存储池标识不符")
	}
	if p.s("driver") == "local" {
		if pid == "default" {
			checkObservedDefaultMount()
		} else {
			checkObservedSeparateMount(pid)
		}
	}
}

func (d *db) checkInFlightPool(pid string) {
	d.checkPool("default", false)
	p := require(d.one("select driver,status,marker,endpoint_id from pools where id=$1", pid))
	if p.s("status") != "active" && p.s("status") != "readonly" {
		fail(503, "pool_unavailable", "存储池不可用")
	}
	if !poolSentinelMatches(pid, p.s("marker")) {
		fail(503, "offline", "存储池标识不符")
	}
	if p.s("driver") == "local" && pid != "default" {
		checkObservedSeparateMount(pid)
	}
	if p.s("driver") != "local" {
		if d.one("select endpoint from remote_health where endpoint=$1 and halted", p.s("endpoint_id")) != nil {
			fail(503, "authorization_required", "远端已暂停，请更新授权后手动重试")
		}
		prof, ok := d.remote(pid)
		if ok && (prof.Driver == "smb" || prof.Driver == "nfs") {
			mfs, err := statPoolFS(prof.Mount)
			if err != nil || !mountMagicOK(prof.Driver, mfs.fsType) {
				fail(503, "mount", "共享目录未正确挂载")
			}
		}
	}
}

type poolReadEntry struct {
	driver       string
	sentinelOK   bool
	readable     bool
	remoteOnline bool
}

func localStagingBlobExists(pid, blob string) bool {
	if bulk == nil || pid == "" || blob == "" {
		return false
	}
	info, err := bulk.Lstat(pid + "/" + blob)
	return err == nil && info.Mode().IsRegular()
}

func remoteProfileAuthorized(drv, profName, endpointID string) (ok bool) {
	if drv == "local" {
		return true
	}
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	p, exists := profiles[profName]
	if !exists || !p.Approved || p.Driver != drv || p.identity() != endpointID {
		return false
	}
	if p.Driver == "smb" || p.Driver == "nfs" {
		mfs, err := statPoolFS(p.Mount)
		if err != nil || !mountMagicOK(p.Driver, mfs.fsType) {
			return false
		}
	}
	return true
}

func (d *db) loadPoolReadState() map[string]poolReadEntry {
	rows := d.rows(`select p.id,p.status,p.driver,p.profile,p.endpoint_id,p.marker,
		exists(select 1 from remote_health h where h.endpoint=p.endpoint_id and h.halted) halted,
		(p.driver<>'node' or exists(select 1 from node_enrollments ne where ne.profile=p.profile and ne.status='approved' and encode(sha256(convert_to(ne.endpoint,'UTF8')),'hex')=p.endpoint_id)) node_ok
		from pools p`)
	out := make(map[string]poolReadEntry, len(rows))
	for _, r := range rows {
		pid := r.s("id")
		st := r.s("status")
		drv := r.s("driver")
		statusOK := st == "active" || st == "readonly"
		sentinelOK := bulk != nil && poolSentinelMatches(pid, r.s("marker"))
		if drv == "local" {
			mountOK := !localPoolMountLost(pid)
			out[pid] = poolReadEntry{
				driver:     drv,
				sentinelOK: sentinelOK,
				readable:   statusOK && sentinelOK && mountOK,
			}
			continue
		}
		remoteOnline := statusOK && sentinelOK && !r.b("halted") && r.b("node_ok") && remoteProfileAuthorized(drv, r.s("profile"), r.s("endpoint_id"))
		out[pid] = poolReadEntry{
			driver:       drv,
			sentinelOK:   sentinelOK,
			readable:     remoteOnline,
			remoteOnline: remoteOnline,
		}
	}
	return out
}

// annotateContentAvailability sets unavailable=true on file/version rows whose content
// cannot currently be read from their primary pool or any verified healthy replica
// (POOL-08 / POOL-12 / POOL-16), without leaking pool IDs, names, or addresses and
// with O(1) fast-path exit when all pools are readable.
func (d *db) annotateContentAvailability(rows []M, isFileRow func(M) bool) {
	if len(rows) == 0 {
		return
	}
	states := d.loadPoolReadState()
	defSt, hasDef := states["default"]
	if !hasDef || !defSt.readable {
		for _, m := range rows {
			if isFileRow(m) {
				m["unavailable"] = true
			}
		}
		return
	}
	allReadable := true
	for _, st := range states {
		if !st.readable {
			allReadable = false
			break
		}
	}
	if allReadable {
		return
	}
	type candidate struct {
		idx  int
		pool string
		blob string
	}
	candidates := make([]candidate, 0)
	seenBlobs := map[string]bool{}
	blobIDs := make([]string, 0)
	for i, m := range rows {
		if !isFileRow(m) {
			continue
		}
		pid, blob := m.s("pool"), m.s("blob")
		if pid == "" || blob == "" {
			continue
		}
		st, known := states[pid]
		if known && st.readable {
			continue
		}
		if known && st.driver != "local" && st.sentinelOK && localStagingBlobExists(pid, blob) {
			continue
		}
		candidates = append(candidates, candidate{idx: i, pool: pid, blob: blob})
		if !seenBlobs[blob] {
			seenBlobs[blob] = true
			blobIDs = append(blobIDs, blob)
		}
	}
	if len(candidates) == 0 {
		return
	}
	readableReplicas := map[string]map[string]bool{}
	for _, rep := range d.rows(`select r.blob,r.pool,p.driver,
		exists(select 1 from transfers t where t.pool=r.pool and t.object=r.blob and t.status='done') remote_done
		from replicas r
		join pools p on p.id=r.pool
		where r.blob in (select jsonb_array_elements_text($1::jsonb))
		  and p.status in ('active','readonly')
		  and (
			r.keep_until is null
			or r.keep_until>now()
			or exists(
				select 1 from blobs b join pools bp on bp.id=b.pool
				where b.id=r.blob and bp.driver<>'local'
				  and not exists(select 1 from transfers t where t.pool=b.pool and t.object=b.id and t.status='done')
			)
		  )
		  and not exists(select 1 from remote_health h where h.endpoint=p.endpoint_id and h.halted)
		  and (p.driver<>'node' or exists(select 1 from node_enrollments ne where ne.profile=p.profile and ne.status='approved' and encode(sha256(convert_to(ne.endpoint,'UTF8')),'hex')=p.endpoint_id))`, jsonStr(blobIDs)) {
		bID := rep.s("blob")
		rpid := rep.s("pool")
		drv := rep.s("driver")
		rst, ok := states[rpid]
		if !ok {
			continue
		}
		canRead := false
		if drv == "local" {
			canRead = rst.readable
		} else {
			canRead = rst.remoteOnline && (rep.b("remote_done") || localStagingBlobExists(rpid, bID))
		}
		if !canRead {
			continue
		}
		if readableReplicas[bID] == nil {
			readableReplicas[bID] = map[string]bool{}
		}
		readableReplicas[bID][rpid] = true
	}
	for _, cand := range candidates {
		hasHealthyReplica := false
		if cand.pool != "default" {
			for rpid := range readableReplicas[cand.blob] {
				if rpid != cand.pool {
					hasHealthyReplica = true
					break
				}
			}
		}
		if !hasHealthyReplica {
			rows[cand.idx]["unavailable"] = true
		}
	}
}

// checkBundleSubtreeAvailable mirrors bundle/multiBundle's all-or-nothing open() check
// during read-only ?queue=1 preflight: O(1) zero-subtree-query fast path when all pools
// are readable, and exact annotateContentAvailability parity (healthy replicas, readonly
// pools, local staging) when any pool is degraded so the queue modal fails 503 cleanly
// instead of issuing a ticket and falsely emitting started.
func (d *db) checkBundleSubtreeAvailable(rootIDs []string) {
	if len(rootIDs) == 0 {
		return
	}
	states := d.loadPoolReadState()
	defSt, hasDef := states["default"]
	if !hasDef || !defSt.readable {
		fail(503, "pool_unavailable", "存储池不可用")
	}
	unhealthy := make([]string, 0)
	for pid, st := range states {
		if !st.readable {
			unhealthy = append(unhealthy, pid)
		}
	}
	if len(unhealthy) == 0 {
		return
	}
	rows := d.rows(`with recursive sub as (
		select f.id, f.kind
		from files f
		where f.id in (select jsonb_array_elements_text($1::jsonb)) and f.deleted is null
		union all
		select f.id, f.kind
		from files f
		join sub s on f.parent=s.id
		where f.deleted is null
	)
	select distinct b.pool, b.id as blob
	from sub s
	left join lateral (select blob from versions where file=s.id order by seq desc limit 1) v on s.kind='file'
	join blobs b on b.id=v.blob
	where s.kind='file' and b.pool in (select jsonb_array_elements_text($2::jsonb))`, jsonStr(rootIDs), jsonStr(unhealthy))
	if len(rows) == 0 {
		return
	}
	d.annotateContentAvailability(rows, func(M) bool { return true })
	for _, m := range rows {
		if m.b("unavailable") {
			fail(503, "pool_unavailable", "存储池不可用")
		}
	}
}

const poolSQL = `select id,name,status,driver,budget,weight,weight_mode "weightMode",(select coalesce(sum(dead),0) from packs where pool=p.id) "deadBytes",coalesce((select reason from remote_health h where h.endpoint=p.endpoint_id and halted),case when p.driver='node' and not exists(select 1 from node_enrollments ne where ne.profile=p.profile and ne.status='approved' and encode(sha256(convert_to(ne.endpoint,'UTF8')),'hex')=p.endpoint_id) then 'revoked' end) "suspendedReason",(select count(*) from transfers t where t.pool=p.id and t.status='queued') pending,(select count(*) from transfers t where t.pool=p.id and t.status='failed') failed,created "createdAt",
 ((select coalesce(sum(size),0) from blobs b where pool=p.id or exists(select from replicas r where r.blob=b.id and r.pool=p.id)) + `+redirectHeldSQL+`) used,
 (select coalesce(sum(size),0) from uploads where pool=p.id and expires>now() and deadline>now()) "uploadReserved",
 (select coalesce(sum(ci.reserved_bytes),0) from copy_items ci join jobs j on j.id=ci.job where ci.dest_pool=p.id and ci.status='running' and not ci.settled and j.kind='copy' and j.status not in ('done','cancelled','failed')) "copyReserved",
 ((select coalesce(sum(size),0) from uploads where pool=p.id and expires>now() and deadline>now()) + (select coalesce(sum(ci.reserved_bytes),0) from copy_items ci join jobs j on j.id=ci.job where ci.dest_pool=p.id and ci.status='running' and not ci.settled and j.kind='copy' and j.status not in ('done','cancelled','failed')) + `+redirectReservedSQL+`) reserved from pools p`

type fsStats struct {
	dev         uint64
	fsType      int64
	total       int64
	reserve     int64
	free        int64
	rawWritable int64
}

var statPoolFS = osStatPoolFS

func osStatPoolFS(path string) (fsStats, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return fsStats{}, err
	}
	var sf syscall.Statfs_t
	if err := syscall.Statfs(path, &sf); err != nil {
		return fsStats{}, err
	}
	bsize := int64(sf.Bsize)
	avail := int64(sf.Bavail) * bsize
	if avail < 0 {
		avail = 0
	}
	reserve := int64(sf.Blocks/10) * bsize
	var total int64
	if bsize > 0 && sf.Blocks <= math.MaxInt64/uint64(bsize) {
		total = int64(sf.Blocks) * bsize
	}
	return fsStats{
		dev:         uint64(st.Dev),
		fsType:      int64(sf.Type),
		total:       total,
		reserve:     reserve,
		free:        avail,
		rawWritable: avail - reserve,
	}, nil
}

// Planned capacity for the default pool only. Free space, usage and in-flight
// reservations affect current writability, not this total.
func defaultPoolAllocatable(fs fsStats, budget int64, backup, remote bool) int64 {
	total, reserve := fs.total, fs.reserve
	if budget > 0 && budget < total {
		total, reserve = budget, budget/10
	}
	system := defaultThumbnailCacheBytes + defaultOfficeCacheBytes + defaultHLSCacheBytes + defaultTmpCacheBytes
	if backup {
		system += 200_000_000_000 // STO-03: recovery budget, decimal bytes
	}
	if remote {
		system += remoteStagingBudget
	}
	return max(int64(0), total-reserve-system)
}

func mountMagicOK(driver string, fsType int64) bool {
	switch driver {
	case "smb":
		return uint32(fsType) == 0xff534d42 || uint32(fsType) == 0xfe534d42
	case "nfs":
		return fsType == 0x6969
	default:
		return true
	}
}

var remoteStagingBudget = int64(200_000_000_000)

type poolEval struct {
	id                  string
	name                string
	status              string
	driver              string
	budget              int64
	weight              int64
	weightMode          string
	used                int64
	deadBytes           int64
	uploadReserved      int64
	copyReserved        int64
	reserved            int64
	unwritten           int64
	pendingStagingBytes int64
	suspendedReason     string
	effectiveStatus     string
	unavailableReason   string
	capacitySource      string
	capacityGroup       string
	sentinelOK          bool
	mountStatus         string
	healthyForWrite     bool
	canWrite            bool
	hasStorageFS        bool
	storageFS           fsStats
	fsAfterReservations int64
	stagingOK           bool
	stagingFS           fsStats
	hasOwnLimit         bool
	ownLimit            int64
	hasRawLimit         bool
	rawWriteLimit       int64
	item                M
}

func (e *poolEval) canFit(n int64) bool {
	return e != nil && e.healthyForWrite && e.hasRawLimit && e.rawWriteLimit >= n
}

func (e *poolEval) remoteStagingBlocked(n int64) bool {
	if e == nil || !e.healthyForWrite || e.driver == "local" || e.canFit(n) {
		return false
	}
	return e.hasOwnLimit && e.ownLimit >= n
}

type capGroupState struct {
	id                 string
	dev                uint64
	poolIDs            []string
	poolNames          []string
	physicalFree       int64
	rawWritable        int64
	fsWritable         int64
	unwrittenReserved  int64
	rawCeiling         int64
	ceiling            int64
	used               int64
	deadBytes          int64
	uploadReserved     int64
	copyReserved       int64
	reserved           int64
	hasUnlimitedActive bool
	activeBudgetSum    int64
	activeCount        int
	writable           int64
}

// A network interruption remains queued. Its first failure timestamp must
// drive the same alert in the pool summary and the transfer list.
const transferOverdueSQL = `(t.status='failed' or (t.status='queued' and t.attempts>0 and p.driver in ('s3','node','sftp'))) and t.updated<now()-interval '24 hours'`

func (d *db) snapshotPools() ([]M, M, map[string]*poolEval) {
	return d.snapshotPoolsExcept("", "")
}

// The resuming step rechecks its full budget and remaining disk space under
// the writer lock. All other writers must see the in-flight reservation.
func (d *db) snapshotPoolsExcept(job, object string) ([]M, M, map[string]*poolEval) {
	parts := d.migrationReservations(job, object)
	rows := d.rows(`select p.id,p.name,p.status,p.driver,p.budget,p.weight,p.weight_mode "weightMode",p.marker,
		(select coalesce(sum(dead),0) from packs where pool=p.id) "deadBytes",
		coalesce((select reason from remote_health h where h.endpoint=p.endpoint_id and halted),case when p.driver='node' and not exists(select 1 from node_enrollments ne where ne.profile=p.profile and ne.status='approved' and encode(sha256(convert_to(ne.endpoint,'UTF8')),'hex')=p.endpoint_id) then 'revoked' end) "suspendedReason",
		(select count(*) from transfers t where t.pool=p.id and t.status='queued') pending,
		(select count(*) from transfers t where t.pool=p.id and t.status='failed') failed,
		(select count(*) from transfers t join blobs b on b.id=t.object where p.driver<>'local' and p.status='active' and t.pool=p.id and `+transferOverdueSQL+`) "failedOver24h",
		(select min(t.updated) from transfers t join blobs b on b.id=t.object where p.driver<>'local' and p.status='active' and t.pool=p.id and `+transferOverdueSQL+`) "oldestFailedAt",
		p.created "createdAt",
		((select coalesce(sum(size),0) from blobs b where pool=p.id or exists(select from replicas r where r.blob=b.id and r.pool=p.id)) + `+redirectHeldSQL+`) used,
		(select coalesce(sum(size),0) from uploads where pool=p.id and expires>now() and deadline>now()) "uploadReserved",
		(select coalesce(sum(ci.reserved_bytes),0) from copy_items ci join jobs j on j.id=ci.job where ci.dest_pool=p.id and ci.status='running' and not ci.settled and j.kind='copy' and j.status not in ('done','cancelled','failed')) "copyReserved",
		`+redirectReservedSQL+` "redirectReserved",
		(select coalesce(sum(size-pos),0) from uploads where pool=p.id and expires>now() and deadline>now()) unwritten,
		(select coalesce(sum(b.size),0) from transfers t join blobs b on b.id=t.object where t.pool=p.id and t.status in ('queued','failed')) pending_staging_bytes
		from pools p order by p.created,p.id`)

	evals := make([]*poolEval, 0, len(rows))
	byID := make(map[string]*poolEval, len(rows))
	stagingUnwritten := map[uint64]int64{}
	groups := map[uint64]*capGroupState{}
	bulkRootFS, bulkRootErr := statPoolFS(bulk.Name())
	bulkRootOK := bulkRootErr == nil

	for _, r := range rows {
		pid := r.s("id")
		marker := r.s("marker")
		uploadReserved := r.n("uploadReserved")
		copyReserved := r.n("copyReserved")
		r["migrationReserved"] = parts[pid].budget
		reserved := uploadReserved + copyReserved + r.n("redirectReserved") + parts[pid].budget
		r["uploadReserved"] = uploadReserved
		r["copyReserved"] = copyReserved
		r["reserved"] = reserved
		unwritten := r.n("unwritten") + parts[pid].left
		pendingStagingBytes := r.n("pending_staging_bytes")
		delete(r, "marker")
		delete(r, "unwritten")
		delete(r, "pending_staging_bytes")

		ev := &poolEval{
			id:                  pid,
			name:                r.s("name"),
			status:              r.s("status"),
			driver:              r.s("driver"),
			budget:              r.n("budget"),
			weight:              r.n("weight"),
			weightMode:          fallback(r.s("weightMode"), "auto"),
			used:                r.n("used"),
			deadBytes:           r.n("deadBytes"),
			uploadReserved:      uploadReserved,
			copyReserved:        copyReserved,
			reserved:            reserved,
			unwritten:           unwritten,
			pendingStagingBytes: pendingStagingBytes,
			suspendedReason:     r.s("suspendedReason"),
			effectiveStatus:     "active",
			capacitySource:      "unknown",
			mountStatus:         "unknown",
			item:                r,
		}

		markerOK := poolSentinelMatches(pid, marker)
		ev.sentinelOK = markerOK
		if sfs, serr := statPoolFS(filepath.Join(bulk.Name(), pid)); serr == nil {
			ev.stagingOK = true
			ev.stagingFS = sfs
			stagingUnwritten[sfs.dev] += unwritten + copyReserved
			if ev.driver == "local" {
				stagingUnwritten[sfs.dev] += r.n("redirectReserved")
			}
		}
		switch ev.driver {
		case "local":
			ev.mountStatus = evaluateLocalMount(pid, markerOK, bulkRootOK, bulkRootFS.dev, ev.stagingOK, ev.stagingFS.dev)
		case "smb", "nfs":
			ev.mountStatus = "unknown"
		default:
			ev.mountStatus = "remote_endpoint"
		}

		switch {
		case ev.suspendedReason == "revoked":
			ev.effectiveStatus = "unavailable"
			ev.unavailableReason = "revoked"
		case ev.suspendedReason == "authorization":
			ev.effectiveStatus = "pending_auth"
			ev.unavailableReason = "authorization"
		case ev.suspendedReason == "certificate":
			ev.effectiveStatus = "unavailable"
			ev.unavailableReason = "certificate"
		case ev.suspendedReason != "":
			ev.effectiveStatus = "unavailable"
			ev.unavailableReason = ev.suspendedReason
		case ev.driver != "local":
			prof, ok := d.tryRemote(pid)
			if !ok {
				ev.effectiveStatus = "unavailable"
				ev.unavailableReason = "profile"
			} else if !markerOK {
				ev.effectiveStatus = "unavailable"
				ev.unavailableReason = "offline"
			} else if !ev.stagingOK {
				ev.effectiveStatus = "unavailable"
				ev.unavailableReason = "storage"
			} else if prof.Driver == "smb" || prof.Driver == "nfs" {
				mfs, err := statPoolFS(prof.Mount)
				if err != nil || !mountMagicOK(prof.Driver, mfs.fsType) {
					ev.mountStatus = "mount_invalid"
					ev.effectiveStatus = "unavailable"
					ev.unavailableReason = "mount"
				} else {
					ev.mountStatus = "network_mount"
					ev.hasStorageFS = true
					ev.storageFS = mfs
					ev.capacitySource = "filesystem"
					ev.capacityGroup = fmt.Sprintf("fs:%d", mfs.dev)
				}
			} else {
				ev.capacitySource = "budget"
			}
		default:
			if ev.mountStatus == "mount_lost" {
				ev.effectiveStatus = "unavailable"
				ev.unavailableReason = "mount"
			} else if !markerOK {
				ev.effectiveStatus = "unavailable"
				ev.unavailableReason = "offline"
			} else if !ev.stagingOK {
				ev.effectiveStatus = "unavailable"
				ev.unavailableReason = "storage"
			} else {
				ev.hasStorageFS = true
				ev.storageFS = ev.stagingFS
				ev.capacitySource = "filesystem"
				ev.capacityGroup = fmt.Sprintf("fs:%d", ev.stagingFS.dev)
			}
		}

		if ev.unavailableReason == "" {
			if ev.status == "readonly" {
				ev.effectiveStatus = "readonly"
				ev.unavailableReason = "readonly"
			} else {
				ev.healthyForWrite = true
			}
		}
		if ev.driver == "local" || ev.status != "active" || !ev.sentinelOK || !ev.stagingOK {
			ev.item["failedOver24h"] = int64(0)
			delete(ev.item, "oldestFailedAt")
		}

		if ev.hasStorageFS {
			g := groups[ev.storageFS.dev]
			if g == nil {
				g = &capGroupState{
					id:           ev.capacityGroup,
					dev:          ev.storageFS.dev,
					physicalFree: ev.storageFS.free,
					rawWritable:  ev.storageFS.rawWritable,
					fsWritable:   max(int64(0), ev.storageFS.rawWritable),
				}
				groups[ev.storageFS.dev] = g
			}
			g.poolIDs = append(g.poolIDs, ev.id)
			g.poolNames = append(g.poolNames, ev.name)
			g.used += ev.used
			g.deadBytes += ev.deadBytes
			g.uploadReserved += ev.uploadReserved
			g.copyReserved += ev.copyReserved
			g.reserved += ev.reserved
			if ev.driver != "local" && (!ev.stagingOK || ev.stagingFS.dev != ev.storageFS.dev) {
				g.unwrittenReserved += ev.uploadReserved + ev.copyReserved + ev.pendingStagingBytes
			}
			if ev.healthyForWrite {
				g.activeCount++
				if ev.budget == 0 {
					g.hasUnlimitedActive = true
				} else {
					g.activeBudgetSum += max(int64(0), ev.budget-ev.used-ev.deadBytes-ev.reserved)
				}
			}
		}

		evals = append(evals, ev)
		byID[pid] = ev
	}

	groupList := make([]*capGroupState, 0, len(groups))
	for dev, g := range groups {
		g.unwrittenReserved += stagingUnwritten[dev]
		g.rawCeiling = g.rawWritable - g.unwrittenReserved
		g.ceiling = max(int64(0), g.rawCeiling)
		if g.activeCount == 0 {
			g.writable = 0
		} else if g.hasUnlimitedActive {
			g.writable = g.ceiling
		} else {
			g.writable = min(g.activeBudgetSum, g.ceiling)
		}
		groupList = append(groupList, g)
	}
	sort.Slice(groupList, func(i, j int) bool { return groupList[i].dev < groupList[j].dev })

	var remoteStagingUsed int64
	var failedTransfersOver24h int64
	var oldestFailedTransferAt time.Time
	for _, ev := range evals {
		if ev.driver != "local" {
			remoteStagingUsed += ev.pendingStagingBytes + ev.uploadReserved + ev.copyReserved
		}
		if n := ev.item.n("failedOver24h"); n > 0 {
			failedTransfersOver24h += n
			if raw := ev.item.s("oldestFailedAt"); raw != "" {
				if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil && (oldestFailedTransferAt.IsZero() || ts.Before(oldestFailedTransferAt)) {
					oldestFailedTransferAt = ts
				}
			}
		}
	}
	remoteStagingRemaining := remoteStagingBudget - remoteStagingUsed

	items := make([]M, 0, len(evals))
	unknownCapacityPools := 0
	writablePools := 0

	for _, ev := range evals {
		var budgetRemaining any = nil
		rawBudget := int64(0)
		if ev.budget > 0 {
			rawBudget = ev.budget - ev.used - ev.deadBytes - ev.reserved
			budgetRemaining = max(int64(0), rawBudget)
		}

		var physicalFree any = nil
		var writable any = nil
		var capGroup any = nil

		if ev.hasStorageFS {
			g := groups[ev.storageFS.dev]
			physicalFree = ev.storageFS.free
			capGroup = g.id

			capMin := func(v int64) {
				if !ev.hasRawLimit || v < ev.rawWriteLimit {
					ev.rawWriteLimit = v
					ev.hasRawLimit = true
				}
			}
			capOwn := func(v int64) {
				if !ev.hasOwnLimit || v < ev.ownLimit {
					ev.ownLimit = v
					ev.hasOwnLimit = true
				}
				capMin(v)
			}
			ev.fsAfterReservations = min(g.rawWritable, ev.storageFS.rawWritable) - g.unwrittenReserved
			capOwn(g.rawCeiling)
			if ev.budget > 0 {
				capOwn(rawBudget)
			}
			if ev.driver != "local" {
				if ev.stagingOK {
					capMin(ev.stagingFS.rawWritable - stagingUnwritten[ev.stagingFS.dev])
				}
				if remoteStagingBudget > 0 {
					capMin(remoteStagingRemaining)
				}
			}

			if ev.healthyForWrite {
				if ev.rawWriteLimit <= 0 {
					ev.effectiveStatus = "full"
					if ev.budget > 0 && rawBudget <= 0 {
						ev.unavailableReason = "over_budget"
					} else if ev.driver != "local" && ev.hasOwnLimit && ev.ownLimit > 0 {
						ev.unavailableReason = "staging_full"
					} else {
						ev.unavailableReason = "disk_full"
					}
					writable = int64(0)
				} else {
					ev.canWrite = true
					writable = ev.rawWriteLimit
				}
			} else if ev.status == "readonly" && ev.unavailableReason == "readonly" {
				writable = int64(0)
			}
		} else if ev.capacitySource == "budget" {
			unknownCapacityPools++
			ev.ownLimit = rawBudget
			ev.hasOwnLimit = true
			stagingCap := ev.stagingFS.rawWritable - stagingUnwritten[ev.stagingFS.dev]
			if remoteStagingBudget > 0 && remoteStagingRemaining < stagingCap {
				stagingCap = remoteStagingRemaining
			}
			ev.rawWriteLimit = min(rawBudget, stagingCap)
			ev.hasRawLimit = true
			if ev.healthyForWrite {
				if ev.rawWriteLimit <= 0 {
					ev.effectiveStatus = "full"
					if rawBudget <= 0 {
						ev.unavailableReason = "over_budget"
					} else {
						ev.unavailableReason = "staging_full"
					}
					writable = int64(0)
				} else {
					ev.canWrite = true
					writable = nil
				}
			} else if ev.status == "readonly" && ev.unavailableReason == "readonly" {
				writable = int64(0)
			}
		} else {
			unknownCapacityPools++
		}

		if ev.canWrite {
			writablePools++
		}
		sharedCapGroup := ev.hasStorageFS && len(groups[ev.storageFS.dev].poolIDs) > 1
		ev.item["effectiveStatus"] = ev.effectiveStatus
		ev.item["unavailableReason"] = ev.unavailableReason
		ev.item["canWrite"] = ev.canWrite
		ev.item["sentinelOk"] = ev.sentinelOK
		ev.item["mountStatus"] = ev.mountStatus
		ev.item["capacitySource"] = ev.capacitySource
		ev.item["capacityGroup"] = capGroup
		ev.item["sharedCapacityGroup"] = sharedCapGroup
		ev.item["physicalFree"] = physicalFree
		ev.item["budgetRemaining"] = budgetRemaining
		ev.item["writable"] = writable
		var effectiveWeightBytes any = nil
		if ev.weightMode == "auto" && ev.hasStorageFS && ev.canWrite && ev.rawWriteLimit > 0 {
			effectiveWeightBytes = ev.rawWriteLimit
		}
		ev.item["effectiveWeightBytes"] = effectiveWeightBytes
		items = append(items, ev.item)
	}

	var bulkCapGroup any = nil
	if bulkRootOK {
		bulkCapGroup = fmt.Sprintf("fs:%d", bulkRootFS.dev)
	}
	groupMaps := make([]M, 0, len(groupList))
	var knownWritable any = nil
	var knownPhysicalFree any = nil
	if len(groupList) > 0 {
		var sumW, sumF int64
		for _, g := range groupList {
			sumW += g.writable
			sumF += g.physicalFree
			groupMaps = append(groupMaps, M{
				"id":                g.id,
				"poolIds":           g.poolIDs,
				"poolNames":         g.poolNames,
				"physicalFree":      g.physicalFree,
				"fsWritable":        g.fsWritable,
				"unwrittenReserved": g.unwrittenReserved,
				"writable":          g.writable,
				"used":              g.used,
				"deadBytes":         g.deadBytes,
				"uploadReserved":    g.uploadReserved,
				"copyReserved":      g.copyReserved,
				"reserved":          g.reserved,
			})
		}
		knownWritable = sumW
		knownPhysicalFree = sumF
	}
	summary := M{
		"bulkCapacityGroup":    bulkCapGroup,
		"capacityGroups":       groupMaps,
		"knownWritable":        knownWritable,
		"knownPhysicalFree":    knownPhysicalFree,
		"hasUnknownCapacity":   unknownCapacityPools > 0,
		"unknownCapacityPools": unknownCapacityPools,
		"totalPools":           len(items),
		"writablePools":        writablePools,
		"remoteStagingUsed":            remoteStagingUsed,
		"remoteStagingBudget":          remoteStagingBudget,
		"failedTransfersOver24h":       failedTransfersOver24h,
		"remoteTransferFailed24hAlert": failedTransfersOver24h > 0,
	}
	if !oldestFailedTransferAt.IsZero() {
		summary["oldestFailedTransferAt"] = oldestFailedTransferAt.UTC().Format(time.RFC3339Nano)
	}
	return items, summary, byID
}

func (d *db) poolWriteLimit(pid string) int64 {
	_, _, evals := d.snapshotPools()
	ev := evals[pid]
	if ev == nil || !ev.hasRawLimit {
		return 0
	}
	return ev.rawWriteLimit
}

func (d *db) choose(owner string, n int64) string {
	return d.chooseForUpload(owner, n, false)
}

var chooseRandFloat = rand.Float64

// pickWeightedPool chooses one eligible pool from the matched rule tier.
// Per B1.20 BD-33/POOL-05:
//   - When every eligible pool uses weightMode="auto" and has measured positive
//     filesystem writable capacity, probability is strictly proportional to
//     each pool's current writable bytes (ev.rawWriteLimit).
//   - When every eligible pool uses weightMode="manual", probability is strictly
//     proportional to each pool's explicit weight (1..1000).
//   - For undecided combinations (mixing auto and manual in the same tier, or an
//     auto pool whose physical writable capacity is unknown), conservatively fall
//     back to the existing stored numeric weight (1..1000) without inventing a
//     unit conversion or fabricating physical free space.
func pickWeightedPool(candidates []*poolEval) string {
	if len(candidates) == 1 {
		return candidates[0].id
	}
	allAutoKnown := true
	for _, ev := range candidates {
		if ev.weightMode != "auto" || !ev.hasStorageFS || ev.rawWriteLimit <= 0 {
			allAutoKnown = false
			break
		}
	}
	weights := make([]float64, len(candidates))
	total := 0.0
	for i, ev := range candidates {
		var w float64
		if allAutoKnown {
			w = float64(ev.rawWriteLimit)
		} else {
			mw := ev.weight
			if mw < 1 {
				mw = 1
			}
			w = float64(mw)
		}
		weights[i] = w
		total += w
	}
	r := chooseRandFloat()
	if r < 0 {
		r = 0
	} else if r >= 1 {
		r = 0.9999999999999999
	}
	target := r * total
	acc := 0.0
	for i, w := range weights {
		acc += w
		if target < acc {
			return candidates[i].id
		}
	}
	return candidates[len(candidates)-1].id
}

func combinedWritableFor(pools map[string]*poolEval, summary M) int64 {
	groupCap := map[string]int64{}
	if rawGroups, ok := summary["capacityGroups"].([]M); ok {
		for _, g := range rawGroups {
			if gid := g.s("id"); gid != "" {
				groupCap[gid] = g.n("writable")
			}
		}
	}
	byGroup := map[string]int64{}
	var total int64
	for _, ev := range pools {
		if ev == nil || !ev.hasRawLimit || ev.rawWriteLimit <= 0 {
			continue
		}
		if ev.hasStorageFS && ev.capacityGroup != "" {
			byGroup[ev.capacityGroup] += ev.rawWriteLimit
		} else {
			total += ev.rawWriteLimit
		}
	}
	for gid, sum := range byGroup {
		if capVal, ok := groupCap[gid]; ok && capVal < sum {
			sum = capVal
		}
		if sum > 0 {
			total += sum
		}
	}
	return total
}

func (d *db) chooseForUpload(owner string, n int64, streaming bool) string {
	d.checkPool("default", false)
	items, summary, evals := d.snapshotPools()
	rule := d.resolvePoolRule(owner)
	consideredCapPools := map[string]*poolEval{}

	pickFrom := func(candidateIDs []string) (chosen string, sawCapacity bool, sawStagingFull bool) {
		var candSet map[string]bool
		if len(candidateIDs) > 0 {
			candSet = make(map[string]bool, len(candidateIDs))
			for _, pid := range candidateIDs {
				candSet[pid] = true
			}
		}
		eligible := make([]*poolEval, 0, len(items))
		zeroFit := make([]*poolEval, 0, len(items))
		for _, item := range items {
			pid := item.s("id")
			if candSet != nil && !candSet[pid] {
				continue
			}
			ev := evals[pid]
			if ev == nil || !ev.healthyForWrite {
				continue
			}
			if streaming && n == 0 {
				if ev.canFit(1) {
					eligible = append(eligible, ev)
					continue
				}
				if ev.canFit(0) {
					zeroFit = append(zeroFit, ev)
					continue
				}
				if ev.remoteStagingBlocked(1) {
					sawStagingFull = true
				} else {
					sawCapacity = true
				}
				continue
			}
			if ev.canFit(n) {
				eligible = append(eligible, ev)
				continue
			}
			if ev.remoteStagingBlocked(n) {
				sawStagingFull = true
			} else {
				sawCapacity = true
				if n > 0 && ev.hasRawLimit && ev.rawWriteLimit > 0 {
					consideredCapPools[pid] = ev
				}
			}
		}
		if len(eligible) > 0 {
			return pickWeightedPool(eligible), false, false
		}
		if len(zeroFit) > 0 {
			return pickWeightedPool(zeroFit), false, false
		}
		return "", sawCapacity, sawStagingFull
	}

	if chosen, sawCapacity, sawStagingFull := pickFrom(rule.primaryPoolIDs); chosen != "" {
		return chosen
	} else {
		if (rule.source == "user" || rule.source == "group") && rule.allowOverflow {
			if fbChosen, fbSawCap, fbSawStaging := pickFrom(rule.sitePoolIDs); fbChosen != "" {
				return fbChosen
			} else {
				sawCapacity = sawCapacity || fbSawCap
				sawStagingFull = sawStagingFull || fbSawStaging
			}
		}
		if sawStagingFull {
			failRetryAfter(503, "pool_staging_full", "服务器正在处理较多文件，请稍后重试", 30)
		}
		if sawCapacity {
			if n > 0 && len(consideredCapPools) >= 2 && combinedWritableFor(consideredCapPools, summary) >= n {
				fail(507, "pool_no_single_fit", "没有能放下这个文件的存储空间，请联系管理员；清理你的文件不一定能解决")
			}
			fail(507, "capacity", "存储池空间不足")
		}
		fail(503, "pool_unavailable", "当前没有可用的存储池")
		return ""
	}
}
func free() int64 {
	s, err := statPoolFS(bulk.Name())
	must(err)
	return s.free
}
func writableBytes() int64 {
	s, err := statPoolFS(bulk.Name())
	must(err)
	return s.rawWritable
}
func (c *request) reserve(parent, name, conflict string, n int64) M {
	return c.reserveFor(parent, name, conflict, n, false)
}
func (c *request) reserveFor(parent, name, conflict string, n int64, streaming bool) M {
	checkConflictMode(conflict)
	name = nameOK(name)
	f := c.folder(parent)
	writable(f)
	owner := f.s("ownerId")
	if n < 0 {
		bad()
	}
	if c.one("select count(*) n from uploads where uid=$1 and expires>now() and deadline>now()", c.uid).n("n") >= 20 {
		fail(429, "uploads", "未完成上传已达上限")
	}
	c.quota(owner, n)
	pid := c.chooseForUpload(owner, n, streaming)
	c.checkPool(pid, true)
	u := id()
	loc := pid + "/" + u
	file, e := bulk.OpenFile(loc, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	c.rollback = append(c.rollback, func() { bulk.Remove(loc) })
	defer file.Close()
	if n > 4<<20 {
		if err := syscall.Fallocate(int(file.Fd()), 1, 0, n); err != nil && err != syscall.EOPNOTSUPP && err != syscall.ENOSYS {
			fail(507, "capacity", "无法预分配上传空间")
		}
	}
	must(file.Sync())
	syncPool(pid)
	days := c.settings("storage").n("uploadDays")
	if days == 0 {
		days = 7
	}
	return c.one("insert into uploads(id,uid,owner,parent,name,pool,size,conflict,expires,deadline) values($1,$2,$3,$4,$5,$6,$7,$8,now()+interval '24 hours',now()+make_interval(days=>$9)) returning *", u, c.uid, owner, parent, nameOK(name), pid, n, conflict, days)
}
func (c *request) multipart() any {
	reader, e := c.r.MultipartReader()
	if e != nil {
		bad()
	}
	p, e := reader.NextPart()
	if e != nil || p.FormName() != "parentId" {
		bad()
	}
	b, e := io.ReadAll(io.LimitReader(p, 129))
	if e != nil || len(b) > 128 {
		bad()
	}
	p, e = reader.NextPart()
	if e != nil || p.FormName() != "file" {
		bad()
	}
	_, params, e := mime.ParseMediaType(p.Header.Get("Content-Disposition"))
	if e != nil {
		bad()
	}
	u := c.reserveFor(string(b), params["filename"], c.q("conflict"), 0, true)
	if c.r != nil {
		if match := strings.Trim(strings.TrimSpace(c.r.Header.Get("If-Match")), `"`); match != "" {
			u["match_version"] = match
		}
	}
	owner := u.s("owner")
	user := c.user(owner)
	userLeft := user.n("quota") - user.n("used") - c.reservedQuota(owner)
	_, _, evals := c.snapshotPools()
	ev := evals[u.s("pool")]
	poolLeft := int64(0)
	poolStagingLimited := false
	if ev != nil && ev.hasRawLimit {
		poolLeft = ev.rawWriteLimit
		poolStagingLimited = ev.driver != "local" && ev.hasOwnLimit && ev.ownLimit > ev.rawWriteLimit
	}
	if userLeft < 0 {
		if owner != c.uid {
			fail(507, "quota", "目标文件夹所有者空间不足")
		}
		fail(507, "quota", "空间不足，可在空间分析中清理")
	}
	if poolLeft < 0 {
		if poolStagingLimited {
			failRetryAfter(503, "pool_staging_full", "服务器正在处理较多文件，请稍后重试", 30)
		}
		fail(507, "capacity", "存储池空间不足")
	}
	limit := min(userLeft, poolLeft)
	overflowCode := "capacity"
	if userLeft <= poolLeft {
		overflowCode = "quota"
	} else if poolStagingLimited {
		overflowCode = "pool_staging_full"
	}
	n := c.appendPartWithOverflow(u, p, limit, overflowCode)
	u["size"] = n
	u["pos"] = n
	return c.complete(u)
}
func (c *request) complete(u M) M {
	if u.n("pos") != u.n("size") {
		conflict()
	}
	owner, parent, name, pid, blob := u.s("owner"), u.s("parent"), u.s("name"), u.s("pool"), u.s("id")
	dest := c.folder(parent)
	writable(dest)
	if dest.s("ownerId") != owner {
		deny()
	}
	if c.one("select id from uploads where id=$1 and uid=$2 and pool=$3 and expires>clock_timestamp() and deadline>clock_timestamp()", blob, c.uid, pid) == nil {
		fail(410, "expired", "上传已过期，请重新上传")
	}
	c.checkInFlightPool(pid)
	f := uploadFile(u)
	defer f.Close()
	if e := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		conflict()
	}
	must(syscall.Fdatasync(int(f.Fd())))
	st, e := f.Stat()
	must(e)
	n := st.Size()
	if n != u.n("size") {
		conflict()
	}
	sum := u.s("sum")
	if sum == "" {
		h := sha256.New()
		if u.s("sha_state") != "" {
			restoreHash(h, u)
		} else {
			_, e = f.Seek(0, io.SeekStart)
			must(e)
			_, e = io.Copy(h, f)
			must(e)
		}
		sum = fmt.Sprintf("%x", h.Sum(nil))
	}
	if u.s("expected") != "" && sum != u.s("expected") {
		fail(460, "checksum", "整文件校验失败")
	}
	file, finalName, conflictCopy, conflictOf := c.resolveUploadTarget(owner, parent, name, u.s("conflict"), u.s("match_version"))
	c.rows("insert into blobs values($1,$2,$3,$4)", blob, pid, n, sum)
	if c.packSmall(pid, blob, f, n, sum) {
		c.rows("insert into packed_staging(pool,blob) values($1,$2)", pid, blob)
	}
	verID := c.version(file, blob)
	c.recordUploadRoute(pid, blob, verID)
	c.enqueueMediaProbe(file, verID, finalName, n)
	origName, origID := "", ""
	if conflictCopy {
		origName, origID = name, conflictOf
	}
	c.rows("insert into upload_receipts(id,uid,size,file,version,conflict_copy,conflict_original_name,conflict_original_id) select $1,$2,$3,id,version_id,$5,$6,$7 from tree where id=$4", blob, c.uid, n, file, conflictCopy, origName, origID)
	c.rows("delete from uploads where id=$1", blob)
	c.quota(owner, 0)
	node := clean(c.node(file, false))
	if conflictCopy {
		node["conflictCopy"] = true
		node["conflictOriginalName"] = name
		node["conflictOriginalId"] = conflictOf
	}
	return node
}

const poolJobInterval = 10 * time.Second

func worker() {
	for {
		time.Sleep(poolJobInterval)
		func() {
			defer func() {
				if v := recover(); v != nil {
					fmt.Println("maintenance", v)
				}
			}()
			d := connect()
			defer d.close()
			d.rows("begin")
			d.rows("select pg_advisory_xact_lock(915277)")
			d.runStorageMaintenance()
			d.runJob()
			d.rows("commit")
			d.flushNotifications()

			d.collectGarbage()
			d.pruneMediaCacheIfWritable()
			d.runScheduledRepoChecks()
		}()
	}
}

// cleanExpiredLinksAndVisits enforces independent retention periods in UTC:
// - LNK-08 / ADM-03 / JOB-08: each visit row expires by its own created timestamp after visitDays (default 90).
// - LNK-03 / JOB-08: expired share links are cleaned up 30 days after their actual expires timestamp
//   (extended links with future expires are never removed; user hidden_at never resets expires).
// visits and traffic are decoupled from links FKs (links_003.sql) so expired link cleanup never cascades
// into in-retention visits, monthly traffic, or audit logs.
func (d *db) cleanExpiredLinksAndVisits() {
	d.rows("delete from visits where created<now()-make_interval(days=>$1)", d.visitRetentionDays())
	d.rows(`with expired as (
		delete from links
		where expires is not null and expires<now()-interval '30 days'
		returning id
	)
	delete from challenges c using expired e
	where c.purpose='unlock' and c.subject=e.id`)
}

// runStorageMaintenance executes the periodic database maintenance statements inside worker().
// FILE-06 note: global background version pruning is intentionally paused because versions rows
// cannot distinguish natural expiry from retroactive setting shortening (lowering maxVersions,
// shortening versionDays, or toggling versionDays on files with legacy versions). Version pruning
// runs only on new version writes (c.version) until a product policy for existing versions is decided.
func (d *db) runStorageMaintenance() {
	d.rows("delete from remote_denials where created<now()-interval '24 hours';delete from link_ranges where expires<now();delete from login_attempts where until_at<now();delete from challenges where expires<now(); delete from sessions where expires<now()")
	d.cleanExpiredLinksAndVisits()
	d.sendLinkExpiryReminders()
	d.activateDueScheduledPages()
	d.cleanExpiredAudit()
	d.cleanExpiredMailLogs()
	d.cleanExpiredNotifications()
	d.cleanExpiredChanges()
	d.rows("delete from files where deleted<now()-make_interval(days=>$1)", d.settings("storage").n("trashDays"))
	d.rows("delete from uploads where expires<=now() or deadline<=now(); delete from upload_receipts where expires<=now()")
	d.cleanStaging()
	d.cleanMigrationParts()
	d.expireReplicas()
	d.rows("delete from blobs b where not exists(select from versions where blob=b.id) and not exists(select from replicas where blob=b.id)")
}

// expireReplicas moves expired timed replicas and unreferenced permanent replicas to garbage,
// while preserving timed source replicas past keep_until whenever a live blob's remote primary
// has not yet confirmed a verified done transfer (regardless of job pause/cancel/retry state).
func (d *db) expireReplicas() {
	d.rows(`with stale as (
		delete from replicas r
		where (
			r.keep_until<=now()
			-- A mounted retry can publish a different name. If the worker owns
			-- the row or has just changed that name, revisit it next sweep.
			and not exists(
				select from transfers t join pools p on p.id=t.pool
				join jobs j on j.target=t.pool and j.kind='migrate'
				join migration_pending m on m.job=j.id and m.object=t.object
				where t.pool=r.pool and t.object=r.blob and t.status='queued'
				and p.driver in ('smb','nfs') and m.skip_reason is null
				and (j."migrationScope" is null or j."migrationScope"->>'awaiting'=m.object)
				and not exists(select from transfers cur where cur.pool=t.pool and cur.object=t.object
					and cur.remote_name=t.remote_name for update of cur skip locked)
			)
			and not exists(
				select 1 from blobs b join pools bp on bp.id=b.pool
				where b.id=r.blob and bp.driver<>'local'
				and exists(select 1 from versions v where v.blob=b.id)
				and not exists(select 1 from transfers t where t.pool=b.pool and t.object=b.id and t.status='done')
			)
		)
		or (r.keep_until is null and not exists(select from versions where blob=r.blob))
		returning pool,blob,keep_until
	), enqueued as (
		insert into garbage select pool,blob from stale on conflict do nothing returning pool,object
	)
	insert into migration_expiries(pool,object,job,remote_name)
	select s.pool,s.blob,j.id,t.remote_name from stale s
	join enqueued g on g.pool=s.pool and g.object=s.blob
	join transfers t on t.pool=s.pool and t.object=s.blob
	join jobs j on j.target=s.pool and j.kind='migrate' and j.status not in ('done','cancelled')
	join migration_pending m on m.job=j.id and m.object=s.blob and m.skip_reason is null
	join blobs b on b.id=m.object and b.pool=j.source and b.size=m.size and b.hash=m.hash
	where s.keep_until<=now() and t.status in ('queued','failed','done')
	and (j."migrationScope" is null or j."migrationScope"->>'awaiting'=m.object)
	and exists(select from versions where blob=m.object)
	on conflict do nothing`)
}

type poolError struct{ err any }

func gcPoolWideError(v any) bool {
	if _, ok := v.(poolError); ok {
		return true
	}
	p, ok := v.(problem)
	if !ok {
		return true
	}
	switch p.code {
	case "offline", "readonly", "profile", "mount", "authorization_required", "database":
		return true
	}
	return false
}

func (d *db) preflightGarbagePool(pid string) (ok bool) {
	defer func() {
		if v := recover(); v != nil {
			fmt.Println("garbage preflight", pid, v)
			ok = false
		}
	}()
	p := d.one(`select id,driver from pools p where p.id=$1 and p.status='active'
		and not exists(select from remote_health h where h.endpoint=p.endpoint_id and halted)
		and (p.driver<>'node' or exists(select 1 from node_enrollments ne where ne.profile=p.profile and ne.status='approved' and encode(sha256(convert_to(ne.endpoint,'UTF8')),'hex')=p.endpoint_id))`, pid)
	if p == nil {
		return false
	}
	d.checkPool(pid, true)
	if p.s("driver") != "local" && d.one(`select 1 x from garbage g join transfers t on t.pool=g.pool and t.object=g.object
		where g.pool=$1 and g.eligible<=now() and t.status='done'
		and not exists(select from blobs b where b.pool=g.pool and b.id=g.object)
		and not exists(select from replicas r where r.pool=g.pool and r.blob=g.object)
		and not exists(select from uploads u where u.pool=g.pool and u.id=g.object)
		limit 1`, pid) != nil {
		prof, remote := d.remote(pid)
		if remote {
			d.marker(prof, pid)
		}
	}
	return true
}

func (d *db) collectGarbage() {
	d.rows(`delete from redirect_claims c where not exists(select from live_redirect_claims l where l.token=c.token)`)
	for _, r := range d.rows(`select object from redirect_staging s where not exists
		(select from upload_routes where object=s.object) order by random() limit 100`) {
		d.releaseStage(r.s("object"))
	}
	pools := d.rows(`select p.id from pools p
		where p.status='active'
		and not exists(select from remote_health h where h.endpoint=p.endpoint_id and halted)
		and (p.driver<>'node' or exists(select 1 from node_enrollments ne where ne.profile=p.profile and ne.status='approved' and encode(sha256(convert_to(ne.endpoint,'UTF8')),'hex')=p.endpoint_id))
		and (
			exists(select 1 from garbage g where g.pool=p.id and g.eligible<=now())
			or (p.driver='local' and exists(select 1 from packs pk where pk.pool=p.id and (pk.dead>0 or pk.sealed) and not exists(select 1 from pack_entries e where e.pack=pk.id)))
		)
		order by p.id`)
	for _, p := range pools {
		d.collectPoolGarbage(p.s("id"))
	}
}

func (d *db) collectPoolGarbage(pid string) {
	if !d.preflightGarbagePool(pid) {
		return
	}
	for _, h := range d.rows(`select g.object from garbage g join transfer_holds h on h.pool=g.pool and h.object=g.object
		join transfers t on t.pool=g.pool and t.object=g.object
		where g.pool=$1 and g.eligible<=now() and t.status='done' order by g.eligible,g.object limit 100`, pid) {
		collectRedirectHold(pid, h.s("object"))
	}
	d.collectPoolGarbageLocked(pid)
}

func (d *db) collectPoolGarbageLocked(pid string) {
	var reclaimed []packRef
	committed := false
	defer func() {
		if v := recover(); v != nil {
			fmt.Println("garbage", pid, v)
		}
		if !committed {
			func() {
				defer func() { _ = recover() }()
				d.rows("rollback")
			}()
		}
	}()
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	if d.one(`select id from pools p where p.id=$1 and p.status='active'
		and not exists(select from remote_health h where h.endpoint=p.endpoint_id and halted)
		and (p.driver<>'node' or exists(select 1 from node_enrollments ne where ne.profile=p.profile and ne.status='approved' and encode(sha256(convert_to(ne.endpoint,'UTF8')),'hex')=p.endpoint_id))`, pid) == nil {
		d.rows("commit")
		committed = true
		return
	}
	d.checkPool(pid, true)
	failures := 0
	stopPool := false
	for _, m := range d.rows("select object from garbage g where pool=$1 and eligible<=now() and not exists(select from transfer_holds h where h.pool=g.pool and h.object=g.object) order by eligible,object limit 100", pid) {
		var failed bool
		stopPool, failed = d.collectGarbageItemLocked(pid, m.s("object"))
		if failed {
			failures++
			if stopPool || failures >= 3 {
				break
			}
		}
	}
	if !stopPool {
		reclaimed = d.reclaimEmptyPacksLocked(pid)
	}
	d.rows("commit")
	committed = true
	unlinkPacks(reclaimed)
}

func (d *db) collectGarbageItemLocked(pid, obj string) (stopPool, failed bool) {
	d.rows("savepoint gc_item")
	defer func() {
		if v := recover(); v != nil {
			fmt.Println("garbage", pid, obj, v)
			stopPool = gcPoolWideError(v)
			failed = true
			d.rows("rollback to savepoint gc_item")
			d.rows("release savepoint gc_item")
			if !stopPool {
				d.rows("update garbage set eligible=greatest(eligible,clock_timestamp()) where pool=$1 and object=$2", pid, obj)
			}
		}
	}()
	if d.one("select from blobs where pool=$1 and id=$2 union all select from replicas where pool=$1 and blob=$2 union all select from uploads where pool=$1 and id=$2", pid, obj) == nil {
		d.checkPool(pid, true)
		if d.one("select from transfer_holds where pool=$1 and object=$2", pid, obj) != nil {
			conflict()
		}
		// Reject a stale expiry before removing either the staging file or
		// the remote object. A busy transfer can be checked on the next pass.
		if d.one(`select from migration_expiries e where e.pool=$1 and e.object=$2
			and not (e.collected and exists(select from migration_pending m
				where m.job=e.job and m.object=e.object and m.skip_reason is not null))
			and (e.collected or not exists(select from transfers t
				where t.pool=e.pool and t.object=e.object and t.remote_name=e.remote_name
				for update of t skip locked))`, pid, obj) != nil {
			conflict()
		}
		if e := bulk.Remove(pid + "/" + obj); e != nil && !errors.Is(e, os.ErrNotExist) {
			must(e)
		}
		d.discardRemote(pid, obj)
		d.rows("delete from pack_entries where pool=$1 and blob=$2", pid, obj)
	}
	// A rebuilt replica can already be primary when this GC item is cancelled.
	// Retire only skipped bindings for the queue entry actually removed.
	cancelled := d.rows(`with cleared as (delete from garbage where pool=$1 and object=$2 returning pool,object),
		retired as (`+retireSkippedExpirySQL+` and exists(select from cleared g where g.pool=e.pool and g.object=e.object))
		select e.job,e.remote_name from cleared g
		join migration_expiries e on e.pool=g.pool and e.object=g.object and not e.collected
		join migration_pending m on m.job=e.job and m.object=e.object and m.skip_reason is not null
		where exists(select from replicas r where r.pool=g.pool and r.blob=g.object)
			or exists(select from blobs b where b.pool=g.pool and b.id=g.object)`, pid, obj)
	for _, e := range cancelled {
		// If a worker owns or changed the key, roll back the cancellation too.
		if d.one(`delete from migration_expiries e where e.pool=$1 and e.object=$2 and e.job=$3
			and e.remote_name=$4 and not e.collected and exists(select from transfers t
				where t.pool=e.pool and t.object=e.object and t.remote_name=e.remote_name
				for update of t skip locked) returning e.job`, pid, obj, e.s("job"), e.s("remote_name")) == nil {
			conflict()
		}
	}
	d.rows("release savepoint gc_item")
	return false, false
}
