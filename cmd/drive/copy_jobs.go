// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

var (
	copyWake          = make(chan struct{}, 1)
	copyItemWriteHook func(item M, tmpRel string)
)

func signalCopyWorker() {
	select {
	case copyWake <- struct{}{}:
	default:
	}
}

func (d *db) uploadReservedQuota(uid string) int64 {
	return d.one("select coalesce(sum(size),0) n from uploads where owner=$1 and expires>now()", uid).n("n")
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
	c.change(destOwner, "", "copy", extra...)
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

func (c *request) admitSingleCrossOwnerCopy(fileID string, m M) (any, int, M) {
	plan, skipMeta := c.planCrossOwnerCopy(fileID, m)
	if skipMeta != nil {
		return skipMeta, 0, skipMeta
	}
	c.checkDestQuota(plan.destOwner, plan.totalBytes)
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
		} else if !it.isCross {
			addNeed(it.sameOwn, it.sameSize)
		}
	}
	for _, owner := range destOrder {
		c.checkDestQuota(owner, needByOwner[owner])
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
		  and j.status in ('queued','paused')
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
		set status='cancelled',settled=true,reserved_bytes=0,updated=now()
		where job=$1 and not settled`, jobID)
	doneItems = c.one("select count(*) n from copy_items where job=$1 and status='done'", jobID).n("n")
	c.rows("update jobs set status='cancelled',error='',updated=now() where id=$1", jobID)
	c.rows("update copy_jobs set updated=now() where job=$1", jobID)
	c.notifyCopyFolder(cj.s("dest_owner"), cj.s("dest_parent"), cj.s("actor"))
	return releasedBytes, doneItems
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
		coalesce(sum(case when kind='file' then src_size else 0 end),0) bytes
		from copy_items
		where job=$1 and status='failed'`, jobID)
	if stats == nil || stats.n("cnt") == 0 {
		conflict()
	}
	needBytes := stats.n("bytes")
	c.checkDestQuota(destOwner, needBytes)
	c.rows(`update copy_items
		set status='queued',
		    settled=false,
		    reserved_bytes=case when kind='file' then src_size else 0 end,
		    error='',
		    updated=now()
		where job=$1 and status='failed'`, jobID)
	c.rows("update copy_jobs set updated=now() where job=$1", jobID)
	c.notifyCopyFolder(destOwner, destParent, actor)
	c.onCommit = append(c.onCommit, signalCopyWorker)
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

func copyFailureMessage(v any) string {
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
	case "offline", "mount", "pool_unavailable":
		return "目标存储池暂不可用，已释放未用预占"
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
	d.rows("update copy_items set settled=true,reserved_bytes=0,updated=now() where job=$1 and not settled", jobID)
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

func (d *db) runCopyItemStep(jobID, actor, destOwner, conflictMode string, item M) {
	itemID := item.s("id")
	d.rows("savepoint copy_job_step")
	notifLen := len(d.pendingNotifs)
	changeLen := len(d.pendingChanges)
	var dst *os.File
	var tmpRel, installedBlobRel, destPoolID string
	tmpRemoved := false
	committedStep := false

	defer func() {
		if dst != nil {
			_ = dst.Close()
			dst = nil
		}
		if !committedStep {
			if tmpRel != "" && !tmpRemoved {
				_ = bulk.Remove(tmpRel)
				if destPoolID != "" {
					syncDirRelBestEffort(destPoolID)
				}
			}
			if installedBlobRel != "" {
				_ = bulk.Remove(installedBlobRel)
				if destPoolID != "" {
					syncDirRelBestEffort(destPoolID)
				}
			}
		}
		if v := recover(); v != nil {
			d.pendingNotifs = d.pendingNotifs[:notifLen]
			d.pendingChanges = d.pendingChanges[:changeLen]
			d.rows("rollback to savepoint copy_job_step")
			d.rows("release savepoint copy_job_step")
			msg := copyFailureMessage(v)
			d.rows(`update copy_items
				set status='failed',settled=true,reserved_bytes=0,error=$2,updated=now()
				where id=$1 and not settled`, itemID, msg)
			d.rows("update jobs set updated=now() where id=$1", jobID)
			d.rows("update copy_jobs set updated=now() where job=$1", jobID)
		}
	}()

	if d.one("select id from users where id=$1 and status='active'", actor) == nil ||
		d.one("select id from users where id=$1 and status='active'", destOwner) == nil {
		fail(403, "forbidden", "复制任务的发起人或目标所有者已停用，已释放预占")
	}

	rc := &request{db: d, uid: actor}
	targetParent := ""
	if item.s("src_parent") == "" {
		targetParent = item.s("dest_parent")
		if targetParent == "" {
			if actor != destOwner {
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
			d.rows("update copy_items set status='skipped',settled=true,reserved_bytes=0,updated=now() where id=$1 and not settled", itemID)
			d.rows("update jobs set updated=now() where id=$1", jobID)
			d.rows("release savepoint copy_job_step")
			committedStep = true
			return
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

	// Resolve target name collision safely under the current lock.
	finalName := nameOK(item.s("dest_name"))
	overwriteTarget := ""
	findCollision := func(cand string) M {
		return d.one("select id,name,kind from files where owner=$1 and coalesce(parent,'')=$2 and lower(name)=lower($3) and deleted is null limit 1", destOwner, targetParent, cand)
	}
	if existing := findCollision(finalName); existing != nil {
		switch conflictMode {
		case "fail":
			conflict()
		case "skip":
			d.rows("update copy_items set status='skipped',settled=true,reserved_bytes=0,updated=now() where id=$1 and not settled", itemID)
			d.rows("update jobs set updated=now() where id=$1", jobID)
			d.rows("release savepoint copy_job_step")
			committedStep = true
			return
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

	if kind == "folder" {
		newFolderID := rc.newNode(destOwner, targetParent, finalName, "folder")
		d.rows(`update copy_items
			set status='done',settled=true,reserved_bytes=0,dest_file=$2,error='',updated=now()
			where id=$1 and not settled`, itemID, newFolderID)
		d.rows("update jobs set done=done+1,updated=now() where id=$1", jobID)
		d.rows("update copy_jobs set updated=now() where job=$1", jobID)
		d.rows("release savepoint copy_job_step")
		committedStep = true
		return
	}

	// File item: verify pinned version/blob, enforce destination quota, perform physical HDD copy (GLB-16).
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
	destPoolID = pid

	src := d.open(M{
		"pool": srcVer.s("pool"),
		"blob": srcVer.s("blob"),
		"hash": srcHash,
		"size": srcSize,
	})
	defer src.Close()

	tmpBase := ".copy-" + id()
	tmpRel = pid + "/" + tmpBase
	f, err := bulk.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	dst = f

	h := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, srcSize+1))
	must(copyErr)
	if written != srcSize || fmt.Sprintf("%x", h.Sum(nil)) != srcHash {
		fail(500, "corrupt", "源文件读取校验失败，已清理临时文件并释放预占")
	}
	if copyItemWriteHook != nil {
		copyItemWriteHook(item, tmpRel)
	}
	must(syscall.Fdatasync(int(dst.Fd())))
	must(dst.Close())
	dst = nil

	newBlobID := id()
	if renameErr := renameNoReplaceInPool(pid, tmpBase, newBlobID); renameErr == nil {
		tmpRemoved = true
	} else if isRenameNoReplaceUnsupported(renameErr) {
		must(bulk.Rename(tmpRel, pid+"/"+newBlobID))
		tmpRemoved = true
	} else {
		must(renameErr)
	}
	installedBlobRel = pid + "/" + newBlobID
	syncPool(pid)

	d.rows("insert into blobs values($1,$2,$3,$4)", newBlobID, pid, srcSize, srcHash)

	var destFileID, newVerID string
	if overwriteTarget != "" {
		destFileID = overwriteTarget
		newVerID = rc.version(destFileID, newBlobID)
		rc.change(destOwner, destFileID, "overwrite", actor)
	} else {
		destFileID = rc.newNode(destOwner, targetParent, finalName, "file")
		newVerID = rc.version(destFileID, newBlobID)
		rc.change(destOwner, destFileID, "copy", actor)
	}
	if !rc.copyMediaMetadataForBlob(item.s("src_version_id"), item.s("src_blob"), destFileID, newVerID, newBlobID) {
		rc.enqueueMediaProbe(destFileID, newVerID, finalName, srcSize)
	}

	// Atomically settle this item's reservation in the exact same transaction as file creation.
	settledRow := d.one(`update copy_items
		set status='done',settled=true,reserved_bytes=0,dest_file=$2,error='',updated=now()
		where id=$1 and not settled
		returning id`, itemID, destFileID)
	if settledRow == nil {
		conflict()
	}
	d.rows("update jobs set done=done+1,updated=now() where id=$1", jobID)
	d.rows("update copy_jobs set updated=now() where job=$1", jobID)

	uAfter := d.user(destOwner)
	if uAfter.n("used") > uAfter.n("quota") {
		fail(507, "quota", "目标文件夹所有者配额不足，已释放未用预占")
	}

	if pf, openErr := bulk.Open(installedBlobRel); openErr == nil {
		packed := rc.packSmall(pid, newBlobID, pf, srcSize, srcHash)
		_ = pf.Close()
		if packed {
			d.rows("insert into packed_staging(pool,blob) values($1,$2)", pid, newBlobID)
		}
	} else if !errors.Is(openErr, os.ErrNotExist) {
		must(openErr)
	}

	d.rows("release savepoint copy_job_step")
	committedStep = true
}

// runCopyJob processes at most one item of one queued cross-owner copy job inside
// the caller's locked transaction. Returns true if more queued copy work remains.
func (d *db) runCopyJob() bool {
	j := d.one(`select j.id,j.status,j.done,cj.actor,cj.dest_owner,cj.dest_parent,cj.conflict
		from jobs j
		join copy_jobs cj on cj.job=j.id
		where j.kind='copy' and j.status='queued'
		order by j.updated,j.id
		limit 1
		for update of j, cj`)
	if j == nil {
		return false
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
		return d.one("select id from jobs where kind='copy' and status='queued' limit 1") != nil
	}

	d.runCopyItemStep(jobID, actor, destOwner, conflictMode, item)
	if d.one("select id from copy_items where job=$1 and status='queued' and not settled limit 1", jobID) == nil {
		d.finalizeCopyJob(jobID, actor, destOwner, jobDestParent)
	}
	return d.one("select id from jobs where kind='copy' and status='queued' limit 1") != nil
}
