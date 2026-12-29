// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
	"time"
)

const (
	copyWorkerAdvisoryLockID          = 915283
	defaultCopyProgressNotifyInterval = time.Second
)

type copyNotifyOutcome int

const (
	copyNotifyNone copyNotifyOutcome = iota
	copyNotifyEmitted
	copyNotifyDeferred
	copyNotifyFinished
)

var (
	copyWake             = make(chan struct{}, 1)
	copyChunkSize        = 256 << 10
	copyChunkHook        func(item M, tmpRel string, written int64)
	copyItemWriteHook    func(item M, tmpRel string)
	copyBeforeCommitHook func(item M, tmpRel string)

	activeCopyMu               sync.Mutex
	activeCopyCancel           = map[string]context.CancelFunc{}
	activeCopyJobPool          = map[string]string{}
	activeCopyPoolRef          = map[string]int64{}
	copyProgressNotifyInterval = defaultCopyProgressNotifyInterval
	copyProgressNotifyNow      = time.Now
	copyProgressNotifyLast     = map[string]time.Time{}
	copyProgressNotifyPending  = map[string]bool{}
)

func shouldEmitCopyProgressNotify(jobID string, now time.Time) bool {
	activeCopyMu.Lock()
	defer activeCopyMu.Unlock()
	if copyProgressNotifyInterval <= 0 {
		return true
	}
	last, ok := copyProgressNotifyLast[jobID]
	return !ok || now.Sub(last) >= copyProgressNotifyInterval
}

func hasPendingCopyProgressNotify(jobID string) bool {
	activeCopyMu.Lock()
	defer activeCopyMu.Unlock()
	return copyProgressNotifyPending[jobID]
}

func applyCopyNotifyOutcome(jobID string, outcome copyNotifyOutcome, now time.Time) {
	if jobID == "" || outcome == copyNotifyNone {
		return
	}
	activeCopyMu.Lock()
	defer activeCopyMu.Unlock()
	switch outcome {
	case copyNotifyEmitted:
		copyProgressNotifyLast[jobID] = now
		delete(copyProgressNotifyPending, jobID)
	case copyNotifyDeferred:
		copyProgressNotifyPending[jobID] = true
	case copyNotifyFinished:
		delete(copyProgressNotifyLast, jobID)
		delete(copyProgressNotifyPending, jobID)
	}
}

func signalCopyWorker() {
	select {
	case copyWake <- struct{}{}:
	default:
	}
}

func acquireActiveCopyPool(poolID string) {
	if poolID == "" {
		return
	}
	activeCopyMu.Lock()
	activeCopyPoolRef[poolID]++
	activeCopyMu.Unlock()
}

func releaseActiveCopyPool(poolID string) {
	if poolID == "" {
		return
	}
	activeCopyMu.Lock()
	if n := activeCopyPoolRef[poolID]; n <= 1 {
		delete(activeCopyPoolRef, poolID)
	} else {
		activeCopyPoolRef[poolID] = n - 1
	}
	activeCopyMu.Unlock()
}

func activeCopyPoolCount(poolID string) int64 {
	if poolID == "" {
		return 0
	}
	activeCopyMu.Lock()
	n := activeCopyPoolRef[poolID]
	activeCopyMu.Unlock()
	return n
}

func registerActiveCopyCancel(jobID, poolID string, cancel context.CancelFunc) {
	activeCopyMu.Lock()
	activeCopyCancel[jobID] = cancel
	activeCopyJobPool[jobID] = poolID
	activeCopyMu.Unlock()
}

func unregisterActiveCopyCancel(jobID string) {
	activeCopyMu.Lock()
	delete(activeCopyCancel, jobID)
	delete(activeCopyJobPool, jobID)
	activeCopyMu.Unlock()
}

func signalCopyJobAbort(jobID string) {
	activeCopyMu.Lock()
	cancel := activeCopyCancel[jobID]
	activeCopyMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func signalCopyPoolAbort(poolID string) {
	if poolID == "" {
		return
	}
	activeCopyMu.Lock()
	cancels := make([]context.CancelFunc, 0, 1)
	for jid, pid := range activeCopyJobPool {
		if pid == poolID {
			if fn := activeCopyCancel[jid]; fn != nil {
				cancels = append(cancels, fn)
			}
		}
	}
	activeCopyMu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

func removeCopyPoolFile(pid, driver, marker, rel string) {
	if rel == "" {
		return
	}
	if !poolDirMatchesForCleanup(pid, driver, marker) {
		return
	}
	_ = bulk.Remove(rel)
	syncDirRelBestEffort(pid)
}

func (d *db) uploadReservedQuota(uid string) int64 {
	return d.one("select coalesce(sum(size),0) n from uploads where owner=$1 and expires>now() and deadline>now()", uid).n("n")
}

func (d *db) copyReservedQuota(uid string) int64 {
	return d.one(`select coalesce(sum(ci.reserved_bytes),0) n
		from copy_items ci
		join jobs j on j.id=ci.job
		where ci.dest_owner=$1
		  and not ci.settled
		  and ci.reserved_bytes>0
		  and ci.status in ('queued','running')
		  and j.kind='copy'
		  and j.status not in ('done','cancelled','failed')`, uid).n("n")
}

func (d *db) reservedQuota(uid string) int64 {
	return d.uploadReservedQuota(uid) + d.copyReservedQuota(uid)
}

func (c *request) checkDestQuota(destOwner string, extra int64) {
	c.rows("select id from users where id=$1 for update", destOwner)
	u := c.user(destOwner)
	reserved := c.reservedQuota(destOwner)
	if extra > u.n("quota")-u.n("used")-reserved {
		if destOwner != c.uid {
			fail(507, "quota", "目标文件夹所有者空间不足")
		}
		fail(507, "quota", "空间不足，可在空间分析中清理")
	}
}

func (c *request) notifyCopyFolder(destOwner, destParent, actor string) {
	extra := make([]string, 0, 4)
	if actor != "" && actor != destOwner {
		extra = append(extra, actor)
	}
	if destParent != "" {
		extra = append(extra, c.shareesCovering(destParent)...)
	}
	c.change(destOwner, destParent, "copy-job", extra...)
}

// notifyCopyProgress emits a mid-job copy-job change strictly to the destination
// owner and currently active sharees covering destParent (via c.change's built-in
// shareesCovering check), never waking revoked actors or unrelated users.
func (d *db) notifyCopyProgress(destOwner, destParent, actor string) {
	rc := &request{db: d, uid: actor}
	rc.change(destOwner, destParent, "copy-job")
}

type copyPlanRow struct {
	rootSrcID    string
	srcID        string
	srcOwner     string
	srcParent    string
	kind         string
	srcName      string
	srcVersionID string
	srcBlob      string
	srcHash      string
	srcSize      int64
	destParent   string
	destName     string
}

type plannedCrossCopy struct {
	specID     string
	origName   string
	destOwner  string
	destParent string
	conflict   string
	rows       []copyPlanRow
	totalBytes int64
}

type batchCopySpec struct {
	id   string
	opts M
}

func normalizeCopyConflict(m M) string {
	if m.b("undo") {
		bad()
	}
	conflictMode := m.s("conflict")
	if conflictMode != "" && conflictMode != "rename" && conflictMode != "skip" && conflictMode != "overwrite" && conflictMode != "fail" {
		bad()
	}
	if conflictMode == "" {
		return "rename"
	}
	return conflictMode
}

// planCrossOwnerCopy validates read/write permissions, conflict policy, and expands
// a single source root into planned copy_items without writing to the database.
// When conflict=skip hits an existing target name, it returns skipMeta != nil with plan == nil.
func (c *request) planCrossOwnerCopy(fileID string, m M) (plan *plannedCrossCopy, skipMeta M) {
	if m == nil {
		m = M{}
	}
	effectiveConflict := normalizeCopyConflict(m)
	f := c.node(fileID, false)
	srcOwner := f.s("ownerId")
	oldParent := f.s("parentId")
	parent := m.s("parentId")
	dest := c.folder(parent)
	writable(dest)
	destOwner := dest.s("ownerId")
	if srcOwner == destOwner {
		bad()
	}
	if parent != "" && c.one("select id from tree where id=$1 and $2=any(ids)", parent, fileID) != nil {
		fail(400, "invalid_target", "不能将文件夹移动或复制到自身或其子文件夹中")
	}
	name := f.s("name")
	if m.has("name") {
		name = nameOK(m.s("name"))
	}
	existing := c.one("select id,name,kind from files where owner=$1 and coalesce(parent,'')=$2 and lower(name)=lower($3) and deleted is null limit 1", destOwner, parent, name)
	if existing != nil {
		switch effectiveConflict {
		case "fail":
			conflict()
		case "skip":
			return nil, M{
				"id":           fileID,
				"name":         f.s("name"),
				"parentId":     oldParent,
				"oldParentId":  oldParent,
				"skipped":      true,
				"conflictWith": existing.s("id"),
			}
		case "overwrite":
			if f.s("kind") != "file" || existing.s("kind") != "file" {
				fail(409, "conflict", "同名文件夹或类型不同的项目不支持覆盖，请改用自动改名或跳过")
			}
			targetNode := c.node(existing.s("id"), false)
			writable(targetNode)
		}
	}
	sub := c.rows(`select id,coalesce(parent,'') parent,name,kind,
		coalesce(version_id,'') version_id,coalesce(blob,'') blob,coalesce(hash,'') hash,coalesce(size,0) size
		from tree
		where $1=any(ids) and not trashed
		order by cardinality(ids),kind desc,lower(name),id`, fileID)
	if len(sub) == 0 {
		missing()
	}
	rows := make([]copyPlanRow, 0, len(sub))
	var totalBytes int64
	for _, r := range sub {
		itemID := r.s("id")
		kind := r.s("kind")
		destName := r.s("name")
		srcParent := r.s("parent")
		destParent := ""
		if itemID == fileID {
			srcParent = ""
			destParent = parent
			destName = name
		}
		var sz int64
		var verID, blobID, hashVal string
		if kind == "file" {
			blobID = r.s("blob")
			verID = r.s("version_id")
			hashVal = r.s("hash")
			sz = r.n("size")
			if blobID == "" || verID == "" || hashVal == "" || sz < 0 {
				fail(500, "corrupt", "源文件元数据不完整，无法复制")
			}
			totalBytes += sz
		}
		rows = append(rows, copyPlanRow{
			rootSrcID:    fileID,
			srcID:        itemID,
			srcOwner:     srcOwner,
			srcParent:    srcParent,
			kind:         kind,
			srcName:      r.s("name"),
			srcVersionID: verID,
			srcBlob:      blobID,
			srcHash:      hashVal,
			srcSize:      sz,
			destParent:   destParent,
			destName:     destName,
		})
	}
	return &plannedCrossCopy{
		specID:     fileID,
		origName:   name,
		destOwner:  destOwner,
		destParent: parent,
		conflict:   effectiveConflict,
		rows:       rows,
		totalBytes: totalBytes,
	}, nil
}

func (c *request) enqueueCrossOwnerCopyGroup(destOwner, destParent, conflictMode string, plans []*plannedCrossCopy) (string, int64, int64) {
	jobID := id()
	var totalItems, totalBytes int64
	for _, p := range plans {
		totalItems += int64(len(p.rows))
		totalBytes += p.totalBytes
	}
	c.rows(`insert into jobs(id,kind,source,target,status,tracked) values($1,'copy',$2,$3,'queued',true)`, jobID, c.uid, destOwner)
	c.rows(`insert into copy_jobs(job,actor,dest_owner,dest_parent,conflict,total_items,total_bytes) values($1,$2,$3,$4,$5,$6,$7)`,
		jobID, c.uid, destOwner, destParent, conflictMode, totalItems, totalBytes)
	seq := 0
	for _, p := range plans {
		for _, r := range p.rows {
			var resBytes int64
			if r.kind == "file" {
				resBytes = r.srcSize
			}
			c.rows(`insert into copy_items(id,job,seq,root_src_id,src_id,src_owner,src_parent,kind,src_name,src_version_id,src_blob,src_hash,src_size,dest_parent,dest_name,dest_owner,reserved_bytes,settled,status)
				values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,false,'queued')`,
				id(), jobID, seq, r.rootSrcID, r.srcID, r.srcOwner, r.srcParent, r.kind, r.srcName,
				r.srcVersionID, r.srcBlob, r.srcHash, r.srcSize, r.destParent, r.destName, destOwner, resBytes)
			seq++
		}
	}
	c.notifyCopyFolder(destOwner, destParent, c.uid)
	c.onCommit = append(c.onCommit, signalCopyWorker)
	return jobID, totalItems, totalBytes
}

func (d *db) checkDestCopyPool(destOwner string, maxSingleFile int64, hasFiles bool) {
	d.checkPool("default", false)
	if !hasFiles {
		return
	}
	_ = d.choose(destOwner, maxSingleFile)
}

func (c *request) admitSingleCrossOwnerCopy(fileID string, m M) (any, int, M) {
	plan, skipMeta := c.planCrossOwnerCopy(fileID, m)
	if skipMeta != nil {
		return skipMeta, 0, skipMeta
	}
	c.checkDestQuota(plan.destOwner, plan.totalBytes)
	var maxFile int64
	hasFiles := false
	for _, r := range plan.rows {
		if r.kind == "file" {
			hasFiles = true
			if r.srcSize > maxFile {
				maxFile = r.srcSize
			}
		}
	}
	c.checkDestCopyPool(plan.destOwner, maxFile, hasFiles)
	jobID, totalItems, totalBytes := c.enqueueCrossOwnerCopyGroup(plan.destOwner, plan.destParent, plan.conflict, []*plannedCrossCopy{plan})
	c.status = 202
	res := M{
		"id":            fileID,
		"sourceId":      fileID,
		"name":          plan.origName,
		"parentId":      plan.destParent,
		"async":         true,
		"status":        "copying",
		"jobId":         jobID,
		"totalItems":    totalItems,
		"reservedBytes": totalBytes,
	}
	return res, 0, res
}

func (c *request) tryInspectBatchCopySpec(sp batchCopySpec) (isCross bool, plan *plannedCrossCopy, skipMeta M, sameOwner string, sameBytes int64, errProb *problem) {
	c.rows("SAVEPOINT batch_copy_plan")
	defer func() {
		if x := recover(); x != nil {
			var p problem
			switch v := x.(type) {
			case problem:
				p = v
			case problemDetail:
				p = v.problem
			default:
				panic(x)
			}
			if p.code == "database" {
				panic(x)
			}
			c.rows("ROLLBACK TO SAVEPOINT batch_copy_plan")
			c.rows("RELEASE SAVEPOINT batch_copy_plan")
			errProb = &p
		}
	}()
	opts := sp.opts
	if opts == nil {
		opts = M{}
	}
	_ = normalizeCopyConflict(opts)
	f := c.node(sp.id, false)
	dest := c.folder(opts.s("parentId"))
	writable(dest)
	destOwner := dest.s("ownerId")
	if f.s("ownerId") == destOwner {
		subSize := c.one("select coalesce(sum(coalesce(size,0)),0) n from tree where $1=any(ids) and not trashed and kind='file'", sp.id).n("n")
		c.rows("RELEASE SAVEPOINT batch_copy_plan")
		return false, nil, nil, destOwner, subSize, nil
	}
	pl, sk := c.planCrossOwnerCopy(sp.id, opts)
	c.rows("RELEASE SAVEPOINT batch_copy_plan")
	return true, pl, sk, destOwner, 0, nil
}

// batchCopy handles POST /files/batch when action == "copy".
// Returns handled=false when no item in the batch is cross-owner so the existing
// same-owner batch path remains 100% unchanged.
func (c *request) batchCopy(specs []batchCopySpec, partial bool) (any, bool) {
	seen := map[string]bool{}
	dedup := make([]batchCopySpec, 0, len(specs))
	for _, sp := range specs {
		if seen[sp.id] {
			continue
		}
		seen[sp.id] = true
		dedup = append(dedup, sp)
	}
	type itemPlan struct {
		sp       batchCopySpec
		isCross  bool
		plan     *plannedCrossCopy
		skipMeta M
		sameOwn  string
		sameSize int64
		errProb  *problem
	}
	planned := make([]itemPlan, 0, len(dedup))
	hasCross := false
	for _, sp := range dedup {
		if !partial {
			opts := sp.opts
			if opts == nil {
				opts = M{}
			}
			_ = normalizeCopyConflict(opts)
			f := c.node(sp.id, false)
			dest := c.folder(opts.s("parentId"))
			writable(dest)
			destOwner := dest.s("ownerId")
			if f.s("ownerId") != destOwner {
				hasCross = true
				pl, sk := c.planCrossOwnerCopy(sp.id, opts)
				planned = append(planned, itemPlan{sp: sp, isCross: true, plan: pl, skipMeta: sk})
			} else {
				subSize := c.one("select coalesce(sum(coalesce(size,0)),0) n from tree where $1=any(ids) and not trashed and kind='file'", sp.id).n("n")
				planned = append(planned, itemPlan{sp: sp, isCross: false, sameOwn: destOwner, sameSize: subSize})
			}
			continue
		}
		isCross, pl, sk, sameOwn, sameSize, errProb := c.tryInspectBatchCopySpec(sp)
		if isCross {
			hasCross = true
		}
		planned = append(planned, itemPlan{
			sp:       sp,
			isCross:  isCross,
			plan:     pl,
			skipMeta: sk,
			sameOwn:  sameOwn,
			sameSize: sameSize,
			errProb:  errProb,
		})
	}
	if !hasCross {
		return nil, false
	}

	// Whole-batch destination quota preflight (FILE-04 / ADR 0007 §5.4):
	// Sum all valid cross-owner + same-owner bytes per destination owner before committing
	// any job or reservation; insufficient quota rejects the whole batch with 507 quota.
	destOrder := []string{}
	needByOwner := map[string]int64{}
	maxCrossFileByOwner := map[string]int64{}
	hasCrossFileByOwner := map[string]bool{}
	hasCrossByOwner := map[string]bool{}
	addNeed := func(owner string, n int64) {
		if owner == "" {
			return
		}
		if _, ok := needByOwner[owner]; !ok {
			destOrder = append(destOrder, owner)
		}
		needByOwner[owner] += n
	}
	for _, it := range planned {
		if it.errProb != nil || it.skipMeta != nil {
			continue
		}
		if it.isCross && it.plan != nil {
			addNeed(it.plan.destOwner, it.plan.totalBytes)
			hasCrossByOwner[it.plan.destOwner] = true
			for _, r := range it.plan.rows {
				if r.kind == "file" {
					hasCrossFileByOwner[it.plan.destOwner] = true
					if r.srcSize > maxCrossFileByOwner[it.plan.destOwner] {
						maxCrossFileByOwner[it.plan.destOwner] = r.srcSize
					}
				}
			}
		} else if !it.isCross {
			addNeed(it.sameOwn, it.sameSize)
		}
	}
	for _, owner := range destOrder {
		c.checkDestQuota(owner, needByOwner[owner])
		if hasCrossByOwner[owner] {
			c.checkDestCopyPool(owner, maxCrossFileByOwner[owner], hasCrossFileByOwner[owner])
		}
	}

	type groupKey struct {
		destOwner  string
		destParent string
		conflict   string
	}
	groupOrder := []groupKey{}
	groups := map[groupKey][]*plannedCrossCopy{}
	for _, it := range planned {
		if it.errProb != nil || it.skipMeta != nil || !it.isCross || it.plan == nil {
			continue
		}
		gk := groupKey{destOwner: it.plan.destOwner, destParent: it.plan.destParent, conflict: it.plan.conflict}
		if _, ok := groups[gk]; !ok {
			groupOrder = append(groupOrder, gk)
		}
		groups[gk] = append(groups[gk], it.plan)
	}

	jobByKey := map[groupKey]string{}
	createdJobs := []M{}
	for _, gk := range groupOrder {
		jobID, totalItems, totalBytes := c.enqueueCrossOwnerCopyGroup(gk.destOwner, gk.destParent, gk.conflict, groups[gk])
		jobByKey[gk] = jobID
		createdJobs = append(createdJobs, M{
			"id":            jobID,
			"status":        "queued",
			"destParent":    gk.destParent,
			"totalItems":    totalItems,
			"reservedBytes": totalBytes,
		})
	}

	succeeded := []string{}
	failed := []M{}
	results := []M{}
	revokedLinks := 0
	for _, it := range planned {
		if it.errProb != nil {
			failed = append(failed, M{"id": it.sp.id, "status": it.errProb.status, "code": it.errProb.code, "message": it.errProb.msg})
			continue
		}
		if it.skipMeta != nil {
			succeeded = append(succeeded, it.sp.id)
			results = append(results, it.skipMeta)
			continue
		}
		if it.isCross && it.plan != nil {
			gk := groupKey{destOwner: it.plan.destOwner, destParent: it.plan.destParent, conflict: it.plan.conflict}
			jobID := jobByKey[gk]
			succeeded = append(succeeded, it.sp.id)
			results = append(results, M{
				"id":            it.sp.id,
				"sourceId":      it.sp.id,
				"name":          it.plan.origName,
				"parentId":      it.plan.destParent,
				"async":         true,
				"status":        "copying",
				"jobId":         jobID,
				"totalItems":    int64(len(it.plan.rows)),
				"reservedBytes": it.plan.totalBytes,
			})
			continue
		}
		if partial {
			meta, revoked, errProb := c.tryMutateItem(it.sp.id, "copy", it.sp.opts)
			if errProb != nil {
				failed = append(failed, M{"id": it.sp.id, "status": errProb.status, "code": errProb.code, "message": errProb.msg})
				continue
			}
			succeeded = append(succeeded, it.sp.id)
			if meta != nil {
				results = append(results, meta)
			}
			revokedLinks += revoked
		} else {
			_, revoked, meta := c.mutateItem(it.sp.id, "copy", it.sp.opts)
			succeeded = append(succeeded, it.sp.id)
			if meta != nil {
				results = append(results, meta)
			}
			revokedLinks += revoked
		}
	}

	if !partial {
		if len(createdJobs) > 0 {
			c.status = 202
			return M{"async": true, "copyJobs": createdJobs, "results": results}, true
		}
		return nil, true
	}
	resp := M{
		"succeeded":    succeeded,
		"failed":       failed,
		"revokedLinks": revokedLinks,
		"results":      results,
	}
	if len(createdJobs) > 0 {
		resp["copyJobs"] = createdJobs
	}
	return resp, true
}

func (d *db) folderActiveCopyJobs(viewerUID, folderOwnerID, parentID string) []M {
	rows := d.rows(`select j.id,j.status,j.updated,cj.actor,cj.dest_owner,cj.total_items,cj.total_bytes,
		(select count(*) from copy_items ci where ci.job=j.id and ci.status='done') done_items,
		(select count(*) from copy_items ci where ci.job=j.id and ci.status='skipped') skipped_items,
		(select count(*) from copy_items ci where ci.job=j.id and ci.status='failed') failed_items,
		(select count(*) from copy_items ci where ci.job=j.id and ci.status in ('queued','running')) remaining_items,
		(select coalesce(sum(ci.reserved_bytes),0) from copy_items ci where ci.job=j.id and not ci.settled and ci.status in ('queued','running')) reserved_bytes,
		(select coalesce(sum(ci.src_size),0) from copy_items ci where ci.job=j.id and ci.status in ('queued','running') and ci.kind='file') remaining_bytes
		from jobs j
		join copy_jobs cj on cj.job=j.id
		where j.kind='copy'
		  and j.status in ('queued','running','paused')
		  and cj.dest_owner=$1
		  and cj.dest_parent=$2
		order by j.created,j.id
		limit 20`, folderOwnerID, parentID)
	if len(rows) == 0 {
		return nil
	}
	out := make([]M, 0, len(rows))
	for _, r := range rows {
		jobID := r.s("id")
		nameRows := d.rows(`select dest_name from copy_items where job=$1 and src_parent='' order by seq limit 3`, jobID)
		names := make([]string, 0, len(nameRows))
		for _, nr := range nameRows {
			if nm := nr.s("dest_name"); nm != "" {
				names = append(names, nm)
			}
		}
		out = append(out, M{
			"id":             jobID,
			"status":         r.s("status"),
			"totalItems":     r.n("total_items"),
			"doneItems":      r.n("done_items"),
			"skippedItems":   r.n("skipped_items"),
			"failedItems":    r.n("failed_items"),
			"remainingItems": r.n("remaining_items"),
			"totalBytes":     r.n("total_bytes"),
			"remainingBytes": r.n("remaining_bytes"),
			"reservedBytes":  r.n("reserved_bytes"),
			"canCancel":      r.s("actor") == viewerUID || r.s("dest_owner") == viewerUID,
			"itemNames":      names,
			"updatedAt":      r["updated"],
		})
	}
	return out
}

func (c *request) cancelCopyJob(jobID string) (releasedBytes int64, doneItems int64) {
	cj := require(c.one("select actor,dest_owner,dest_parent from copy_jobs where job=$1 for update", jobID))
	releasedBytes = c.one("select coalesce(sum(reserved_bytes),0) n from copy_items where job=$1 and not settled", jobID).n("n")
	c.rows(`update copy_items
		set status='cancelled',settled=true,reserved_bytes=0,dest_pool='',updated=now()
		where job=$1 and not settled`, jobID)
	doneItems = c.one("select count(*) n from copy_items where job=$1 and status='done'", jobID).n("n")
	c.rows("update jobs set status='cancelled',error='',updated=now() where id=$1", jobID)
	c.rows("update copy_jobs set updated=now() where job=$1", jobID)
	c.notifyCopyFolder(cj.s("dest_owner"), cj.s("dest_parent"), cj.s("actor"))
	c.onCommit = append(c.onCommit, func() {
		applyCopyNotifyOutcome(jobID, copyNotifyFinished, copyProgressNotifyNow())
		signalCopyJobAbort(jobID)
	})
	return releasedBytes, doneItems
}

func (c *request) pauseCopyJob(jobID string) {
	cj := require(c.one("select actor,dest_owner,dest_parent from copy_jobs where job=$1 for update", jobID))
	// Reset any in-flight running item back to queued while preserving its reservation.
	c.rows(`update copy_items
		set status='queued',dest_pool='',updated=now()
		where job=$1 and status='running' and not settled`, jobID)
	c.rows("update copy_jobs set updated=now() where job=$1", jobID)
	c.notifyCopyFolder(cj.s("dest_owner"), cj.s("dest_parent"), cj.s("actor"))
	c.onCommit = append(c.onCommit, func() {
		applyCopyNotifyOutcome(jobID, copyNotifyEmitted, copyProgressNotifyNow())
		signalCopyJobAbort(jobID)
	})
}

func (c *request) cancelUserCopyJob(jobID string) M {
	job := require(c.one(`select j.id,j.status,cj.actor,cj.dest_owner
		from jobs j
		join copy_jobs cj on cj.job=j.id
		where j.id=$1 and j.kind='copy'
		for update of j, cj`, jobID))
	if job.s("actor") != c.uid && job.s("dest_owner") != c.uid {
		missing()
	}
	if job.s("status") == "done" || job.s("status") == "cancelled" {
		conflict()
	}
	released, doneItems := c.cancelCopyJob(jobID)
	return M{
		"id":            jobID,
		"status":        "cancelled",
		"releasedBytes": released,
		"doneItems":     doneItems,
	}
}

func (c *request) retryCopyJob(jobID string) {
	cj := require(c.one("select actor,dest_owner,dest_parent from copy_jobs where job=$1 for update", jobID))
	actor, destOwner, destParent := cj.s("actor"), cj.s("dest_owner"), cj.s("dest_parent")
	if c.one("select id from users where id=$1 and status='active'", actor) == nil ||
		c.one("select id from users where id=$1 and status='active'", destOwner) == nil {
		fail(409, "conflict", "复制任务的发起人或目标所有者已停用，无法重试")
	}
	if destParent != "" {
		rc := &request{db: c.db, uid: actor}
		destFolder := rc.folder(destParent)
		writable(destFolder)
		if destFolder.s("ownerId") != destOwner {
			deny()
		}
	} else if actor != destOwner {
		deny()
	}
	stats := c.one(`select count(*) cnt,
		count(*) filter(where kind='file') file_cnt,
		coalesce(sum(case when kind='file' then src_size else 0 end),0) bytes,
		coalesce(max(case when kind='file' then src_size else 0 end),0) max_file_bytes
		from copy_items
		where job=$1 and status='failed'`, jobID)
	if stats == nil || stats.n("cnt") == 0 {
		conflict()
	}
	needBytes := stats.n("bytes")
	c.checkDestQuota(destOwner, needBytes)
	c.checkDestCopyPool(destOwner, stats.n("max_file_bytes"), stats.n("file_cnt") > 0)
	c.rows(`update copy_items
		set status='queued',
		    settled=false,
		    reserved_bytes=case when kind='file' then src_size else 0 end,
		    error='',
		    updated=now()
		where job=$1 and status='failed'`, jobID)
	c.rows("update copy_jobs set updated=now() where job=$1", jobID)
	c.notifyCopyFolder(destOwner, destParent, actor)
	c.onCommit = append(c.onCommit, func() {
		applyCopyNotifyOutcome(jobID, copyNotifyFinished, copyProgressNotifyNow())
		signalCopyWorker()
	})
}

func (d *db) fillCopyJob(j M, userNames map[string]string) {
	if j == nil || j.s("kind") != "copy" {
		return
	}
	cj := d.one(`select cj.actor,cj.dest_owner,cj.dest_parent,cj.conflict,cj.total_items,cj.total_bytes,
		(select count(*) from copy_items ci where ci.job=cj.job and ci.status='done') done_items,
		(select count(*) from copy_items ci where ci.job=cj.job and ci.status='skipped') skipped_items,
		(select count(*) from copy_items ci where ci.job=cj.job and ci.status='failed') failed_items,
		(select count(*) from copy_items ci where ci.job=cj.job and ci.status='cancelled') cancelled_items,
		(select count(*) from copy_items ci where ci.job=cj.job and ci.status in ('queued','running')) remaining_items,
		(select coalesce(sum(ci.reserved_bytes),0) from copy_items ci where ci.job=cj.job and not ci.settled and ci.status in ('queued','running')) reserved_bytes,
		(select coalesce(sum(ci.src_size),0) from copy_items ci where ci.job=cj.job and ci.status in ('queued','running') and ci.kind='file') remaining_bytes
		from copy_jobs cj where cj.job=$1`, j.s("id"))
	if cj == nil {
		return
	}
	lookupUser := func(uid string) string {
		if uid == "" {
			return ""
		}
		if userNames != nil {
			return userNames[uid]
		}
		if u := d.one("select username from users where id=$1", uid); u != nil {
			return u.s("username")
		}
		return ""
	}
	if nm := lookupUser(cj.s("actor")); nm != "" {
		j["actorUsername"] = nm
	}
	if nm := lookupUser(cj.s("dest_owner")); nm != "" {
		j["destOwnerUsername"] = nm
	}
	if dp := cj.s("dest_parent"); dp != "" {
		if f := d.one("select name from files where id=$1", dp); f != nil {
			j["destFolderName"] = f.s("name")
		}
	}
	j["conflict"] = cj.s("conflict")
	j["totalItems"] = cj.n("total_items")
	j["doneItems"] = cj.n("done_items")
	j["skippedItems"] = cj.n("skipped_items")
	j["failedItems"] = cj.n("failed_items")
	j["cancelledItems"] = cj.n("cancelled_items")
	j["remaining"] = cj.n("remaining_items")
	j["totalBytes"] = cj.n("total_bytes")
	j["remainingBytes"] = cj.n("remaining_bytes")
	resBytes := cj.n("reserved_bytes")
	st := j.s("status")
	if st == "done" || st == "cancelled" || st == "failed" {
		resBytes = 0
	}
	j["reservedBytes"] = resBytes
	j["canRetry"] = st == "failed" && cj.n("failed_items") > 0
}

type copySourceError struct{ err any }

func copyFailureMessage(v any) string {
	if se, ok := v.(copySourceError); ok {
		var sp problem
		switch x := se.err.(type) {
		case problem:
			sp = x
		case problemDetail:
			sp = x.problem
		}
		switch sp.code {
		case "offline", "mount", "pool_unavailable", "storage":
			return "源存储池暂不可用，无法读取源文件，已释放未用预占"
		case "authorization_required", "profile", "remote":
			return "源远端存储暂不可用或授权受限，无法读取源文件，已释放未用预占"
		case "corrupt", "integrity":
			return "源文件读取校验失败，已清理临时文件并释放预占"
		case "not_found":
			return "源文件数据已不存在，已释放未用预占"
		default:
			return "源文件读取失败，已清理临时文件并释放预占"
		}
	}
	var p problem
	switch x := v.(type) {
	case problem:
		p = x
	case problemDetail:
		p = x.problem
	default:
		return "后台跨所有者复制失败，已清理临时文件并释放预占"
	}
	switch p.code {
	case "quota":
		return "目标文件夹所有者配额不足，已释放未用预占"
	case "capacity":
		return "目标存储池可用空间或预算不足，已释放未用预占"
	case "readonly":
		return "目标存储池只读，已释放未用预占"
	case "offline", "mount", "pool_unavailable", "storage":
		return "目标存储池暂不可用，已释放未用预占"
	case "authorization_required", "profile", "remote":
		return "目标远端存储暂不可用或授权受限，已释放未用预占"
	case "corrupt", "integrity":
		return "文件校验失败，已清理临时文件并释放预占"
	case "not_found":
		return "源文件或目标目录已不存在或已失去访问权限，已释放预占"
	case "forbidden":
		return "已失去源文件读取权限或目标目录写入权限，已释放预占"
	default:
		if p.msg != "" {
			return p.msg
		}
		return "后台跨所有者复制失败，已清理临时文件并释放预占"
	}
}

func (d *db) finalizeCopyJob(jobID, actor, destOwner, jobDestParent string) {
	d.rows("update copy_items set settled=true,reserved_bytes=0,dest_pool='',updated=now() where job=$1 and not settled", jobID)
	failRow := d.one("select count(*) cnt, coalesce(min(nullif(error,'')),'') sample from copy_items where job=$1 and status='failed'", jobID)
	if failRow != nil && failRow.n("cnt") > 0 {
		msg := failRow.s("sample")
		if msg == "" {
			msg = "部分项目复制失败，已释放未用预占"
		}
		if failRow.n("cnt") > 1 {
			msg = fmt.Sprintf("%d 项复制失败（%s），其余成功项已保留且未用预占已释放", failRow.n("cnt"), msg)
		}
		d.rows("update jobs set status='failed',error=$2,updated=now() where id=$1", jobID, msg)
	} else {
		d.rows("update jobs set status='done',error='',updated=now() where id=$1", jobID)
	}
	d.rows("update copy_jobs set updated=now() where job=$1", jobID)
	rc := &request{db: d, uid: actor}
	rc.notifyCopyFolder(destOwner, jobDestParent, actor)
}

// recoverInterruptedCopyJobs safely re-queues any copy jobs/items stranded in
// status='running' by a previous abrupt process exit. It acquires a transaction-scoped
// try-lock on copyWorkerAdvisoryLockID so a concurrent maintenance CLI never disturbs
// an active live copy worker. Must be called inside an open DB transaction holding
// pg_advisory_xact_lock(915277).
func (d *db) recoverInterruptedCopyJobs() {
	if !d.one("select pg_try_advisory_xact_lock($1) ok", copyWorkerAdvisoryLockID).b("ok") {
		return
	}
	_ = d.recoverInterruptedCopyJobsLocked()
}

// recoverInterruptedCopyJobsLocked recovers stranded running copy rows when the caller
// already holds copyWorkerAdvisoryLockID (session- or tx-scoped) and pg_advisory_xact_lock(915277).
// Pure DB metadata recovery: never touches disk or already-settled/done items.
func (d *db) recoverInterruptedCopyJobsLocked() []string {
	// Defensively settle any unsettled running items under already-terminal jobs so
	// reservations can never remain permanently leaked.
	d.rows(`update copy_items ci
		set status=j.status,settled=true,reserved_bytes=0,dest_pool='',updated=now()
		from jobs j
		where ci.job=j.id
		  and j.kind='copy'
		  and j.status in ('done','cancelled','failed')
		  and not ci.settled`)

	// Requeue stranded running items under active/paused jobs (preserving reserved_bytes).
	d.rows(`update copy_items ci
		set status='queued',dest_pool='',updated=now()
		from jobs j
		where ci.job=j.id
		  and j.kind='copy'
		  and j.status in ('queued','running','paused')
		  and ci.status='running'
		  and not ci.settled`)

	// Restore stranded running jobs back to queued (or finalize if zero unsettled items remain).
	stranded := d.rows(`select j.id,cj.actor,cj.dest_owner,cj.dest_parent
		from jobs j
		join copy_jobs cj on cj.job=j.id
		where j.kind='copy' and j.status='running'
		for update of j, cj`)
	var finalized []string
	for _, r := range stranded {
		jobID := r.s("id")
		if d.one("select id from copy_items where job=$1 and status='queued' and not settled limit 1", jobID) != nil {
			d.rows("update jobs set status='queued',updated=now() where id=$1", jobID)
			d.rows("update copy_jobs set updated=now() where job=$1", jobID)
		} else {
			d.finalizeCopyJob(jobID, r.s("actor"), r.s("dest_owner"), r.s("dest_parent"))
			finalized = append(finalized, jobID)
		}
	}
	return finalized
}

func (d *db) hasMoreQueuedCopyJobs() bool {
	return d.one("select id from jobs where kind='copy' and status in ('queued','running') limit 1") != nil
}

func (d *db) copyItemStillRunning(jobID, itemID string) bool {
	return d.one(`select 1 x
		from copy_items ci
		join jobs j on j.id=ci.job
		where ci.id=$1 and ci.job=$2
		  and ci.status='running' and not ci.settled
		  and j.kind='copy' and j.status='running'`, itemID, jobID) != nil
}

func (d *db) advanceOrFinalizeCopyJobLocked(jobID, actor, destOwner, jobDestParent string, releasedBytes int64, alreadyNotified bool, now time.Time) copyNotifyOutcome {
	j := d.one("select status from jobs where id=$1 and kind='copy' for update", jobID)
	if j == nil || j.s("status") == "cancelled" || j.s("status") == "done" || j.s("status") == "paused" {
		return copyNotifyNone
	}
	if d.one("select id from copy_items where job=$1 and status in ('queued','running') and not settled limit 1", jobID) == nil {
		d.finalizeCopyJob(jobID, actor, destOwner, jobDestParent)
		return copyNotifyFinished
	}
	if j.s("status") == "running" {
		d.rows("update jobs set status='queued',updated=now() where id=$1", jobID)
		d.rows("update copy_jobs set updated=now() where job=$1", jobID)
	}
	if alreadyNotified {
		return copyNotifyEmitted
	}
	if releasedBytes > 0 {
		if shouldEmitCopyProgressNotify(jobID, now) {
			d.notifyCopyProgress(destOwner, jobDestParent, actor)
			return copyNotifyEmitted
		}
		return copyNotifyDeferred
	}
	return copyNotifyNone
}

func (d *db) resolveCopyTargetAndCollision(rc *request, jobID, destOwner, conflictMode string, item M) (targetParent, finalName, overwriteTarget string, skipped bool) {
	if item.s("src_parent") == "" {
		targetParent = item.s("dest_parent")
		if targetParent == "" {
			if rc.uid != destOwner {
				deny()
			}
		} else {
			destFolder := rc.folder(targetParent)
			writable(destFolder)
			if destFolder.s("ownerId") != destOwner {
				deny()
			}
		}
	} else {
		parItem := d.one(`select status,dest_file from copy_items
			where job=$1 and root_src_id=$2 and src_id=$3
			order by seq limit 1`, jobID, item.s("root_src_id"), item.s("src_parent"))
		if parItem == nil || parItem.s("status") == "skipped" {
			return "", "", "", true
		}
		if parItem.s("status") != "done" || parItem.s("dest_file") == "" {
			fail(409, "conflict", "上级文件夹未创建，已取消子项目并释放预占")
		}
		targetParent = parItem.s("dest_file")
		destFolder := rc.folder(targetParent)
		writable(destFolder)
		if destFolder.s("ownerId") != destOwner {
			deny()
		}
	}

	// Re-verify live read permission on the source node (SHR-02 / CR-03).
	srcNode := rc.node(item.s("src_id"), false)
	kind := item.s("kind")
	if srcNode.s("kind") != kind {
		fail(409, "modified", "源项目类型已变更，已取消并释放预占")
	}

	finalName = nameOK(item.s("dest_name"))
	findCollision := func(cand string) M {
		return d.one("select id,name,kind from files where owner=$1 and coalesce(parent,'')=$2 and lower(name)=lower($3) and deleted is null limit 1", destOwner, targetParent, cand)
	}
	if existing := findCollision(finalName); existing != nil {
		switch conflictMode {
		case "fail":
			conflict()
		case "skip":
			return targetParent, finalName, "", true
		case "rename":
			found := false
			for i := 1; i <= 10000; i++ {
				cand := safeRenameNode(finalName, kind, i)
				if findCollision(cand) == nil {
					finalName = cand
					found = true
					break
				}
			}
			if !found {
				conflict()
			}
		case "overwrite":
			if kind != "file" || existing.s("kind") != "file" {
				fail(409, "conflict", "同名文件夹或类型不同的项目不支持覆盖，请改用自动改名或跳过")
			}
			targetNode := rc.node(existing.s("id"), false)
			writable(targetNode)
			overwriteTarget = existing.s("id")
		}
	}
	return targetParent, finalName, overwriteTarget, false
}

type claimedCopyWork struct {
	jobID         string
	actor         string
	destOwner     string
	jobDestParent string
	conflictMode  string
	item          M
	srcPool       string
	srcBlob       string
	srcHash       string
	srcSize       int64
	destPool      string
	destDriver    string
	destMarker    string
}

// claimNextCopyWork executes Phase 1 inside a short transaction holding
// pg_advisory_xact_lock(915277). Folder items, skips, and immediate validation
// errors settle right away; file items transition to status='running' and release
// the global write lock before any physical disk I/O begins.
func (d *db) claimNextCopyWork() (work *claimedCopyWork, doneStep bool) {
	inTx := false
	d.rows("BEGIN")
	inTx = true
	defer func() {
		if inTx {
			d.discardNotifications()
			_ = d.rollbackExplicit()
		}
	}()
	now := copyProgressNotifyNow()
	d.rows("select pg_advisory_xact_lock(915277)")
	recoveredFinalized := d.recoverInterruptedCopyJobsLocked()

	j := d.one(`select j.id,j.status,j.done,cj.actor,cj.dest_owner,cj.dest_parent,cj.conflict
		from jobs j
		join copy_jobs cj on cj.job=j.id
		where j.kind='copy' and j.status='queued'
		order by j.updated,j.id
		limit 1
		for update of j, cj`)
	if j == nil {
		d.rows("COMMIT")
		inTx = false
		for _, fid := range recoveredFinalized {
			applyCopyNotifyOutcome(fid, copyNotifyFinished, now)
		}
		d.flushNotifications()
		return nil, false
	}
	jobID := j.s("id")
	actor := j.s("actor")
	destOwner := j.s("dest_owner")
	jobDestParent := j.s("dest_parent")
	conflictMode := j.s("conflict")

	item := d.one(`select * from copy_items
		where job=$1 and status='queued' and not settled
		order by seq
		limit 1
		for update`, jobID)
	if item == nil {
		d.finalizeCopyJob(jobID, actor, destOwner, jobDestParent)
		d.rows("COMMIT")
		inTx = false
		for _, fid := range recoveredFinalized {
			applyCopyNotifyOutcome(fid, copyNotifyFinished, now)
		}
		applyCopyNotifyOutcome(jobID, copyNotifyFinished, now)
		d.flushNotifications()
		return nil, true
	}

	itemID := item.s("id")
	d.rows("savepoint copy_claim_step")
	notifLen := len(d.pendingNotifs)
	changeLen := len(d.pendingChanges)
	var claimErr any
	var claimed *claimedCopyWork
	var releasedBytes int64
	alreadyNotified := false

	func() {
		defer func() {
			if v := recover(); v != nil {
				claimErr = v
			}
		}()
		if d.one("select id from users where id=$1 and status='active'", actor) == nil ||
			d.one("select id from users where id=$1 and status='active'", destOwner) == nil {
			fail(403, "forbidden", "复制任务的发起人或目标所有者已停用，已释放预占")
		}
		rc := &request{db: d, uid: actor}
		targetParent, finalName, _, skipped := d.resolveCopyTargetAndCollision(rc, jobID, destOwner, conflictMode, item)
		if skipped {
			if resRow := d.one("update copy_items set status='skipped',settled=true,reserved_bytes=0,updated=now() where id=$1 and not settled returning id", itemID); resRow != nil {
				releasedBytes = item.n("reserved_bytes")
			}
			d.rows("update jobs set updated=now() where id=$1", jobID)
			d.rows("update copy_jobs set updated=now() where job=$1", jobID)
			return
		}
		if item.s("kind") == "folder" {
			newFolderID := rc.newNode(destOwner, targetParent, finalName, "folder")
			alreadyNotified = true
			d.rows(`update copy_items
				set status='done',settled=true,reserved_bytes=0,dest_file=$2,error='',updated=now()
				where id=$1 and not settled`, itemID, newFolderID)
			d.rows("update jobs set done=done+1,updated=now() where id=$1", jobID)
			d.rows("update copy_jobs set updated=now() where job=$1", jobID)
			return
		}

		srcVer := d.one(`select v.id,v.blob,b.pool,b.size,b.hash
			from versions v
			join blobs b on b.id=v.blob
			where v.id=$1 and v.file=$2 and b.id=$3`, item.s("src_version_id"), item.s("src_id"), item.s("src_blob"))
		if srcVer == nil {
			fail(409, "modified", "源文件版本已变更或被移除，已释放未用预占")
		}
		srcSize := srcVer.n("size")
		srcHash := srcVer.s("hash")
		if srcSize != item.n("src_size") || srcSize > item.n("reserved_bytes") {
			fail(409, "modified", "源文件大小与预占记录不一致，已释放未用预占")
		}
		d.rows("select id from users where id=$1 for update", destOwner)
		uDest := d.user(destOwner)
		if uDest.n("used")+srcSize > uDest.n("quota") {
			fail(507, "quota", "目标文件夹所有者配额不足，已释放未用预占")
		}
		pid := d.choose(destOwner, srcSize)
		d.checkPool(pid, true)
		poolMeta := require(d.one("select driver,marker from pools where id=$1", pid))

		d.rows("update jobs set status='running',updated=now() where id=$1", jobID)
		d.rows("update copy_items set status='running',dest_pool=$2,updated=now() where id=$1 and status='queued' and not settled", itemID, pid)
		d.rows("update copy_jobs set updated=now() where job=$1", jobID)
		claimed = &claimedCopyWork{
			jobID:         jobID,
			actor:         actor,
			destOwner:     destOwner,
			jobDestParent: jobDestParent,
			conflictMode:  conflictMode,
			item:          item,
			srcPool:       srcVer.s("pool"),
			srcBlob:       srcVer.s("blob"),
			srcHash:       srcHash,
			srcSize:       srcSize,
			destPool:      pid,
			destDriver:    poolMeta.s("driver"),
			destMarker:    poolMeta.s("marker"),
		}
	}()

	if claimErr != nil {
		d.pendingNotifs = d.pendingNotifs[:notifLen]
		d.pendingChanges = d.pendingChanges[:changeLen]
		d.rows("rollback to savepoint copy_claim_step")
		d.rows("release savepoint copy_claim_step")
		msg := copyFailureMessage(claimErr)
		var failReleased int64
		if resRow := d.one(`update copy_items
			set status='failed',settled=true,reserved_bytes=0,dest_pool='',error=$2,updated=now()
			where id=$1 and not settled
			returning id`, itemID, msg); resRow != nil {
			failReleased = item.n("reserved_bytes")
		}
		outcome := d.advanceOrFinalizeCopyJobLocked(jobID, actor, destOwner, jobDestParent, failReleased, false, now)
		d.rows("COMMIT")
		inTx = false
		for _, fid := range recoveredFinalized {
			applyCopyNotifyOutcome(fid, copyNotifyFinished, now)
		}
		applyCopyNotifyOutcome(jobID, outcome, now)
		d.flushNotifications()
		return nil, true
	}

	d.rows("release savepoint copy_claim_step")
	outcome := copyNotifyNone
	if claimed == nil {
		outcome = d.advanceOrFinalizeCopyJobLocked(jobID, actor, destOwner, jobDestParent, releasedBytes, alreadyNotified, now)
	} else if hasPendingCopyProgressNotify(jobID) && shouldEmitCopyProgressNotify(jobID, now) {
		d.notifyCopyProgress(destOwner, jobDestParent, actor)
		outcome = copyNotifyEmitted
	}
	d.rows("COMMIT")
	inTx = false
	for _, fid := range recoveredFinalized {
		applyCopyNotifyOutcome(fid, copyNotifyFinished, now)
	}
	applyCopyNotifyOutcome(jobID, outcome, now)
	d.flushNotifications()
	return claimed, true
}

func (d *db) failRunningCopyItem(work *claimedCopyWork, msg string) {
	inTx := false
	d.rows("BEGIN")
	inTx = true
	defer func() {
		if inTx {
			d.discardNotifications()
			_ = d.rollbackExplicit()
		}
	}()
	now := copyProgressNotifyNow()
	d.rows("select pg_advisory_xact_lock(915277)")
	var releasedBytes int64
	if ci := d.one(`select reserved_bytes from copy_items where id=$1 and status='running' and not settled for update`, work.item.s("id")); ci != nil {
		d.rows(`update copy_items
			set status='failed',settled=true,reserved_bytes=0,dest_pool='',error=$2,updated=now()
			where id=$1 and status='running' and not settled`, work.item.s("id"), msg)
		releasedBytes = ci.n("reserved_bytes")
	}
	outcome := d.advanceOrFinalizeCopyJobLocked(work.jobID, work.actor, work.destOwner, work.jobDestParent, releasedBytes, false, now)
	d.rows("COMMIT")
	inTx = false
	applyCopyNotifyOutcome(work.jobID, outcome, now)
	d.flushNotifications()
}

// copyClaimedFileDiskPhase executes Phase 2 completely outside any DB transaction
// and without holding pg_advisory_xact_lock(915277), copying in bounded chunks so
// cancellation or pause takes effect promptly and unrelated writes never block.
func (d *db) copyClaimedFileDiskPhase(work *claimedCopyWork) (tmpBase, tmpRel string, aborted bool, phaseErr any) {
	ctx, cancel := context.WithCancel(context.Background())
	registerActiveCopyCancel(work.jobID, work.destPool, cancel)
	defer func() {
		unregisterActiveCopyCancel(work.jobID)
		cancel()
	}()

	itemID := work.item.s("id")
	if !d.copyItemStillRunning(work.jobID, itemID) {
		return "", "", true, nil
	}

	var dst *os.File
	cleanupTmp := func() {
		if dst != nil {
			_ = dst.Close()
			dst = nil
		}
		if tmpRel != "" {
			removeCopyPoolFile(work.destPool, work.destDriver, work.destMarker, tmpRel)
			tmpRel = ""
			tmpBase = ""
		}
	}

	defer func() {
		if v := recover(); v != nil {
			cleanupTmp()
			phaseErr = v
		}
	}()

	d.checkPool("default", false)
	d.checkPool(work.destPool, true)
	var src blobReader
	func() {
		defer func() {
			if v := recover(); v != nil {
				panic(copySourceError{err: v})
			}
		}()
		src = d.open(M{
			"pool": work.srcPool,
			"blob": work.srcBlob,
			"hash": work.srcHash,
			"size": work.srcSize,
		})
	}()
	defer src.Close()

	tmpBase = ".copy-" + id()
	tmpRel = work.destPool + "/" + tmpBase
	f, err := bulk.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	dst = f

	chunkSize := copyChunkSize
	if chunkSize <= 0 {
		chunkSize = 256 << 10
	}
	buf := make([]byte, chunkSize)
	h := sha256.New()
	var written int64
	chunks := 0
	lr := io.LimitReader(src, work.srcSize+1)

	for {
		if ctx.Err() != nil {
			cleanupTmp()
			if !d.copyItemStillRunning(work.jobID, itemID) {
				return "", "", true, nil
			}
			d.checkPool(work.destPool, true)
			fail(503, "readonly", "目标存储池状态已变更，已中止写入并释放预占")
		}
		if chunks > 0 && chunks%8 == 0 {
			if !d.copyItemStillRunning(work.jobID, itemID) {
				cleanupTmp()
				return "", "", true, nil
			}
			d.checkPool(work.destPool, true)
		}
		n, rerr := lr.Read(buf)
		if n > 0 {
			nw, werr := dst.Write(buf[:n])
			if werr == nil && nw != n {
				werr = io.ErrShortWrite
			}
			must(werr)
			_, _ = h.Write(buf[:n])
			written += int64(n)
			chunks++
			if written > work.srcSize {
				fail(500, "corrupt", "源文件读取校验失败，已清理临时文件并释放预占")
			}
			if copyChunkHook != nil {
				copyChunkHook(work.item, tmpRel, written)
			}
		}
		if rerr == io.EOF {
			break
		}
		must(rerr)
	}

	if ctx.Err() != nil {
		cleanupTmp()
		if !d.copyItemStillRunning(work.jobID, itemID) {
			return "", "", true, nil
		}
		d.checkPool(work.destPool, true)
		fail(503, "readonly", "目标存储池状态已变更，已中止写入并释放预占")
	}
	if !d.copyItemStillRunning(work.jobID, itemID) {
		cleanupTmp()
		return "", "", true, nil
	}
	if written != work.srcSize || fmt.Sprintf("%x", h.Sum(nil)) != work.srcHash {
		fail(500, "corrupt", "源文件读取校验失败，已清理临时文件并释放预占")
	}
	if copyItemWriteHook != nil {
		copyItemWriteHook(work.item, tmpRel)
	}
	must(syscall.Fdatasync(int(dst.Fd())))
	must(dst.Close())
	dst = nil

	if copyBeforeCommitHook != nil {
		copyBeforeCommitHook(work.item, tmpRel)
	}
	return tmpBase, tmpRel, false, nil
}

// commitCopiedFilePhase executes Phase 3 inside a short locked transaction:
// re-checks job/item state (honoring concurrent cancel/pause), re-verifies live
// permissions, quota, and pool health, atomically publishes the new blob, settles
// the item's reservation, and finalizes the job when done.
func (d *db) commitCopiedFilePhase(work *claimedCopyWork, tmpBase, tmpRel string) {
	inTx := false
	tmpRemoved := false
	installedBlobRel := ""
	committedStep := false

	defer func() {
		if !committedStep {
			if tmpRel != "" && !tmpRemoved {
				removeCopyPoolFile(work.destPool, work.destDriver, work.destMarker, tmpRel)
			}
			if installedBlobRel != "" {
				removeCopyPoolFile(work.destPool, work.destDriver, work.destMarker, installedBlobRel)
			}
		}
		if inTx {
			d.discardNotifications()
			_ = d.rollbackExplicit()
		}
	}()

	now := copyProgressNotifyNow()
	d.rows("BEGIN")
	inTx = true
	d.rows("select pg_advisory_xact_lock(915277)")

	itemID := work.item.s("id")
	j := d.one("select id,status from jobs where id=$1 and kind='copy' for update", work.jobID)
	ci := d.one("select * from copy_items where id=$1 and job=$2 for update", itemID, work.jobID)
	if j == nil || j.s("status") != "running" || ci == nil || ci.s("status") != "running" || ci.b("settled") {
		// Job was cancelled or paused concurrently before Phase 3 committed:
		// leave DB state intact and let defer remove the uncommitted temp file.
		d.rows("COMMIT")
		inTx = false
		return
	}

	d.rows("savepoint copy_commit_step")
	notifLen := len(d.pendingNotifs)
	changeLen := len(d.pendingChanges)
	var commitErr any
	var releasedBytes int64
	alreadyNotified := false

	func() {
		defer func() {
			if v := recover(); v != nil {
				commitErr = v
			}
		}()
		if d.one("select id from users where id=$1 and status='active'", work.actor) == nil ||
			d.one("select id from users where id=$1 and status='active'", work.destOwner) == nil {
			fail(403, "forbidden", "复制任务的发起人或目标所有者已停用，已释放预占")
		}
		rc := &request{db: d, uid: work.actor}
		targetParent, finalName, overwriteTarget, skipped := d.resolveCopyTargetAndCollision(rc, work.jobID, work.destOwner, work.conflictMode, ci)
		if skipped {
			if resRow := d.one("update copy_items set status='skipped',settled=true,reserved_bytes=0,dest_pool='',updated=now() where id=$1 and status='running' and not settled returning id", itemID); resRow != nil {
				releasedBytes = ci.n("reserved_bytes")
			}
			d.rows("update jobs set updated=now() where id=$1", work.jobID)
			d.rows("update copy_jobs set updated=now() where job=$1", work.jobID)
			return
		}

		if ci.s("dest_pool") != work.destPool {
			fail(409, "conflict", "复制目标存储池绑定已变更，已放弃提交并释放预占")
		}

		srcVer := d.one(`select v.id,v.blob,b.pool,b.size,b.hash
			from versions v
			join blobs b on b.id=v.blob
			where v.id=$1 and v.file=$2 and b.id=$3`, ci.s("src_version_id"), ci.s("src_id"), ci.s("src_blob"))
		if srcVer == nil || srcVer.n("size") != work.srcSize || srcVer.s("hash") != work.srcHash || work.srcSize > ci.n("reserved_bytes") {
			fail(409, "modified", "源文件版本已变更或被移除，已释放未用预占")
		}

		d.rows("select id from users where id=$1 for update", work.destOwner)
		uDest := d.user(work.destOwner)
		if uDest.n("used")+work.srcSize > uDest.n("quota") {
			fail(507, "quota", "目标文件夹所有者配额不足，已释放未用预占")
		}

		d.checkPool(work.destPool, true)
		_, summary, evals := d.snapshotPools()
		ev := evals[work.destPool]
		if ev == nil || !ev.healthyForWrite {
			failPoolUnavailableReason(ev)
		}
		ownPoolReserved := ci.n("reserved_bytes")
		otherPoolReserved := max(int64(0), ev.reserved-ownPoolReserved)
		if ev.budget > 0 && ev.budget-ev.used-ev.deadBytes-otherPoolReserved < work.srcSize {
			fail(507, "capacity", "目标存储池可用空间或预算不足，已清理临时文件并释放预占")
		}
		if ev.hasStorageFS && ev.storageFS.rawWritable < 0 {
			fail(507, "capacity", "目标存储池可用空间不足，已清理临时文件并释放预占")
		}
		if ev.driver != "local" {
			if ev.stagingOK && ev.stagingFS.rawWritable < 0 {
				failRetryAfter(503, "pool_staging_full", "服务器正在处理较多文件，请稍后重试", 30)
			}
			if remoteStagingBudget > 0 {
				otherRemoteStagingUsed := max(int64(0), summary.n("remoteStagingUsed")-ownPoolReserved)
				if otherRemoteStagingUsed+work.srcSize > remoteStagingBudget {
					failRetryAfter(503, "pool_staging_full", "服务器正在处理较多文件，请稍后重试", 30)
				}
			}
		}

		newBlobID := id()
		if renameErr := renameNoReplaceInPool(work.destPool, tmpBase, newBlobID); renameErr == nil {
			tmpRemoved = true
		} else if isRenameNoReplaceUnsupported(renameErr) {
			must(bulk.Rename(tmpRel, work.destPool+"/"+newBlobID))
			tmpRemoved = true
		} else {
			must(renameErr)
		}
		installedBlobRel = work.destPool + "/" + newBlobID
		syncPool(work.destPool)

		d.rows("insert into blobs values($1,$2,$3,$4)", newBlobID, work.destPool, work.srcSize, work.srcHash)

		var destFileID, newVerID string
		if overwriteTarget != "" {
			destFileID = overwriteTarget
			newVerID = rc.version(destFileID, newBlobID)
			rc.change(work.destOwner, destFileID, "overwrite", work.actor)
			alreadyNotified = true
		} else {
			destFileID = rc.newNode(work.destOwner, targetParent, finalName, "file")
			newVerID = rc.version(destFileID, newBlobID)
			rc.change(work.destOwner, destFileID, "copy", work.actor)
			alreadyNotified = true
		}
		if !rc.copyMediaMetadataForBlob(ci.s("src_version_id"), ci.s("src_blob"), destFileID, newVerID, newBlobID) {
			rc.enqueueMediaProbe(destFileID, newVerID, finalName, work.srcSize)
		}

		settledRow := d.one(`update copy_items
			set status='done',settled=true,reserved_bytes=0,dest_pool='',dest_file=$2,error='',updated=now()
			where id=$1 and status='running' and not settled
			returning id`, itemID, destFileID)
		if settledRow == nil {
			conflict()
		}
		d.rows("update jobs set done=done+1,updated=now() where id=$1", work.jobID)
		d.rows("update copy_jobs set updated=now() where job=$1", work.jobID)

		uAfter := d.user(work.destOwner)
		if uAfter.n("used") > uAfter.n("quota") {
			fail(507, "quota", "目标文件夹所有者配额不足，已释放未用预占")
		}

		if pf, openErr := bulk.Open(installedBlobRel); openErr == nil {
			packed := rc.packSmall(work.destPool, newBlobID, pf, work.srcSize, work.srcHash)
			_ = pf.Close()
			if packed {
				d.rows("insert into packed_staging(pool,blob) values($1,$2)", work.destPool, newBlobID)
			}
		} else if !errors.Is(openErr, os.ErrNotExist) {
			must(openErr)
		}
	}()

	if commitErr != nil {
		if tmpRel != "" && !tmpRemoved {
			removeCopyPoolFile(work.destPool, work.destDriver, work.destMarker, tmpRel)
			tmpRemoved = true
		}
		if installedBlobRel != "" {
			removeCopyPoolFile(work.destPool, work.destDriver, work.destMarker, installedBlobRel)
			installedBlobRel = ""
		}
		d.pendingNotifs = d.pendingNotifs[:notifLen]
		d.pendingChanges = d.pendingChanges[:changeLen]
		d.rows("rollback to savepoint copy_commit_step")
		d.rows("release savepoint copy_commit_step")
		msg := copyFailureMessage(commitErr)
		var failReleased int64
		if resRow := d.one(`update copy_items
			set status='failed',settled=true,reserved_bytes=0,dest_pool='',error=$2,updated=now()
			where id=$1 and status='running' and not settled
			returning id`, itemID, msg); resRow != nil {
			failReleased = ci.n("reserved_bytes")
		}
		outcome := d.advanceOrFinalizeCopyJobLocked(work.jobID, work.actor, work.destOwner, work.jobDestParent, failReleased, false, now)
		d.rows("COMMIT")
		inTx = false
		committedStep = true
		applyCopyNotifyOutcome(work.jobID, outcome, now)
		d.flushNotifications()
		return
	}

	d.rows("release savepoint copy_commit_step")
	// If the item was skipped during Phase 3 re-check, clean up the unused temp file.
	if tmpRel != "" && !tmpRemoved {
		removeCopyPoolFile(work.destPool, work.destDriver, work.destMarker, tmpRel)
		tmpRemoved = true
	}
	outcome := d.advanceOrFinalizeCopyJobLocked(work.jobID, work.actor, work.destOwner, work.jobDestParent, releasedBytes, alreadyNotified, now)
	d.rows("COMMIT")
	inTx = false
	committedStep = true
	applyCopyNotifyOutcome(work.jobID, outcome, now)
	d.flushNotifications()
}

// runCopyJob processes at most one item of one queued cross-owner copy job using a
// dedicated session advisory lock (915283) and 3-phase execution so global write lock
// 915277 is NEVER held during physical disk I/O. Returns true if more queued copy work remains.
func (d *db) runCopyJob() bool {
	if !d.one("select pg_try_advisory_lock($1) ok", copyWorkerAdvisoryLockID).b("ok") {
		return false
	}
	defer func() {
		defer func() { recover() }()
		d.rows("select pg_advisory_unlock($1)", copyWorkerAdvisoryLockID)
	}()

	work, didStep := d.claimNextCopyWork()
	if !didStep {
		return false
	}
	if work == nil {
		return d.hasMoreQueuedCopyJobs()
	}

	acquireActiveCopyPool(work.destPool)
	defer releaseActiveCopyPool(work.destPool)

	tmpBase, tmpRel, aborted, phaseErr := d.copyClaimedFileDiskPhase(work)
	if phaseErr != nil {
		d.failRunningCopyItem(work, copyFailureMessage(phaseErr))
		return d.hasMoreQueuedCopyJobs()
	}
	if aborted {
		return d.hasMoreQueuedCopyJobs()
	}

	d.commitCopiedFilePhase(work, tmpBase, tmpRel)
	return d.hasMoreQueuedCopyJobs()
}

func copyWorker() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
		case <-copyWake:
		}
		func() {
			defer func() {
				if v := recover(); v != nil {
					fmt.Println("copyWorker", v)
				}
			}()
			d := connect()
			defer d.close()
			if d.runCopyJob() {
				signalCopyWorker()
			}
		}()
	}
}
