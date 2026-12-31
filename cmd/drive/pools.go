// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

//go:embed migrations/jobs_001.sql
var jobsMigration string

func (d *db) jobsSchema() {
	if d.one("select v from storage_revision where v=4") == nil {
		d.rows(jobsMigration)
		d.rows("insert into storage_revision values(4)")
	}
}

// The release record is per compatibility target. A selectable local profile
// (including an approved node) is not evidence of interoperability.
func driverCompatibility() map[string]M {
	return map[string]M{
		"xfs":         {"status": "unknown"},
		"ext4":        {"status": "unknown"},
		"openssh":     {"status": "pending"},
		"samba":       {"status": "pending"},
		"windows":     {"status": "pending"},
		"nfsv4":       {"status": "pending"},
		"aws-s3":      {"status": "pending"},
		"minio":       {"status": "pending"},
		"r2":          {"status": "pending"},
		"node":        {"status": "pending"},
		"rclone-sftp": {"status": "unreleased"},
		"rclone-s3":   {"status": "unreleased"},
		"azure":       {"status": "unreleased"},
		"ftps":        {"status": "unreleased"},
		"gcs":         {"status": "unreleased"},
	}
}

func (c *request) pools(p []string) any {
	key, m := p[1], c.data
	if p[0] == "drivers" {
		return M{"items": c.drivers(), "compatibility": driverCompatibility()}
	}
	if p[0] == "jobs" {
		if c.method == "GET" {
			where := " where true"
			args := []any{}
			if k := strings.TrimSpace(c.q("kind")); k != "" {
				args = append(args, k)
				where += fmt.Sprintf(" and kind=$%d", len(args))
			}
			if st := strings.TrimSpace(c.q("status")); st != "" {
				args = append(args, st)
				where += fmt.Sprintf(" and status=$%d", len(args))
			}
			return list(c.enrichJobs(c.rows("select * from jobs"+where+" order by created desc", args...)))
		}
		c.super()
		s := map[string]string{"retry": "queued", "pause": "paused", "resume": "queued", "cancel": "cancelled"}[p[2]]
		if s == "" || c.method != "POST" {
			bad()
		}
		job := require(c.one("select * from jobs where id=$1 and status not in ('done','cancelled')", key))
		if p[2] == "retry" && job.s("status") != "failed" {
			conflict()
		}
		if p[2] == "resume" && job.s("status") != "paused" {
			conflict()
		}
		if p[2] == "pause" && job.s("status") != "queued" && job.s("status") != "running" {
			conflict()
		}
		if p[2] == "retry" && job.s("kind") == "migrate" && (job.has("migrationScope") || c.wholeRemoteMigration(job)) {
			c.retryMigrationReplica(job)
		}
		if job.s("kind") == "copy" {
			switch p[2] {
			case "cancel":
				c.cancelCopyJob(key)
				updated := require(c.one("select * from jobs where id=$1", key))
				return c.enrichJob(updated)
			case "retry":
				c.retryCopyJob(key)
			case "pause":
				c.pauseCopyJob(key)
			case "resume":
				c.onCommit = append(c.onCommit, signalCopyWorker)
			}
		} else if s == "queued" && job.s("kind") == "transcode" {
			owner := job.s("target")
			if owner == "" {
				owner = uniqueLegacyTranscodeOwner(c.db, job.s("source"))
			}
			if owner != "" {
				c.checkVideoSlot(owner, key)
			}
			if p[2] == "retry" {
				c.validateTranscodeRetry(job)
			}
		} else if s == "queued" && job.s("kind") == "probe" {
			c.validateProbeRetry(job)
		}
		updated := require(c.one("update jobs set status=$2,updated=now(),error='' where id=$1 and status not in ('done','cancelled') returning *", key, s))
		if s == "cancelled" && (updated.has("migrationScope") || c.wholeRemoteMigration(updated)) {
			c.rows(retireSkippedExpirySQL+" and e.job=$1", key)
			c.rows("delete from migration_pending where job=$1 and skip_reason is null", key)
		}
		return c.enrichJob(updated)
	}
	c.super()
	switch c.method {
	case "GET":
		items, summary, _ := c.snapshotPools()
		result := M{"items": items, "summary": summary}
		preview := c.migrationPreview(items)
		for _, item := range items {
			if preview != nil && item.s("id") == preview.s("source") {
				item["retire"] = c.poolRetireSnapshot(item.s("id"), preview)
				result["migrationEstimate"] = preview
			} else {
				item["retire"] = c.poolRetireCheck(item.s("id"))
			}
		}
		return result
	case "POST":
		if key == "" {
			weightMode, w := parsePoolWeightInput(m, "auto", 1, true)
			initStatus := m.s("status")
			if initStatus == "" {
				initStatus = "active"
			}
			if initStatus != "active" && initStatus != "readonly" {
				bad()
			}
			if ref := m.s("driver"); len(ref) > 8 && ref[:8] == "profile-" {
				if prof, ok := profiles[ref[8:]]; ok && prof.Approved {
					prof.resume(m.b("confirm"))
				}
			}
			key = id()
			c.registerPool(key, nameOK(m.s("name")), m.s("driver"), m.n("budget"), w, func() {
				c.rollback = append(c.rollback, func() {
					_ = bulk.Remove(key + "/.drive")
					_ = bulk.Remove(key)
				})
			})
			if initStatus != "active" || weightMode != "auto" {
				c.rows("update pools set status=$2,weight_mode=$3 where id=$1", key, initStatus, weightMode)
			}
			_, _, evals := c.snapshotPools()
			if ev := evals[key]; ev != nil {
				return ev.item
			}
			return c.one(poolSQL+" where id=$1", key)
		}
		c.checkPool(key, false)
		switch p[2] {
		case "retry":
			if prof, ok := c.remote(key); ok {
				prof.resume(m.b("confirm"))
				c.probePool(key)
			}
			c.retryPoolTransfers(key)
			return nil
		case "probe":
			writeProbe := c.probePool(key)
			_, _, evals := c.snapshotPools()
			res := M{"status": "ready", "writeProbe": writeProbe}
			if ev := evals[key]; ev != nil {
				if !ev.canWrite {
					res["status"] = ev.effectiveStatus
				}
				res["free"] = ev.item["physicalFree"]
				res["writable"] = ev.item["writable"]
				res["capacityGroup"] = ev.item["capacityGroup"]
				res["sharedCapacityGroup"] = ev.item["sharedCapacityGroup"]
				res["capacitySource"] = ev.item["capacitySource"]
				res["effectiveStatus"] = ev.item["effectiveStatus"]
				if ev.unavailableReason != "" {
					res["unavailableReason"] = ev.unavailableReason
				}
				res["sentinelOk"] = ev.item["sentinelOk"]
				res["mountStatus"] = ev.item["mountStatus"]
			}
			return res
		case "replicate", "migrate":
			target := m.s("targetId")
			var scope, plan M
			if p[2] == "migrate" {
				c.recent()
				m = maps.Clone(m)
				plan = c.parseMigrationPlan(m)
				target, scope = migrationSelection(m)
			}
			if target == "" || target == key {
				bad()
			}
			c.checkPool(target, true)
			if c.one(`select from upload_routes where target<>stage and (stage in ($1,$2) or target in ($1,$2))
				union all select from live_redirect_claims where target in ($1,$2)
				union all select from transfer_holds h join blobs b on b.id=h.object where h.pool=$2 and b.pool=$1`, key, target) != nil {
				fail(409, "redirect_busy", "改投或旧对象核对尚未完成")
			}
			_, _, evals := c.snapshotPools()
			ev := evals[target]
			if ev == nil || !ev.healthyForWrite {
				fail(503, "pool_unavailable", "目标存储池不可用")
			}
			// A full local target only needs retained replicas for selected objects.
			checkSelectedReplicas := scope != nil && !ev.canWrite && ev.driver == "local"
			if !ev.canWrite && !checkSelectedReplicas {
				canReuseAll := false
				if p[2] == "migrate" && ev.driver == "local" {
					if !c.migrationRefsVisible() {
						deny()
					}
					counts := c.one(`select
						count(*) total,
						count(*) filter(where not exists(select 1 from replicas r where r.blob=b.id and r.pool=$2)) missing
						from blobs b where b.pool=$1`+wholeMigrationLive, key, target)
					canReuseAll = counts.n("total") > 0 && counts.n("missing") == 0
				}
				if !canReuseAll {
					if ev.unavailableReason == "staging_full" {
						failRetryAfter(503, "pool_staging_full", "服务器正在处理较多文件，请稍后重试", 30)
					}
					fail(507, "capacity", "目标存储池可用空间不足")
				}
			}
			var existing M
			if p[2] == "migrate" {
				existing = c.one(`select * from jobs where kind in ('migrate','replicate') and status not in ('done','cancelled')
					and (source=$1 or target=$1 or (kind='migrate' and source=$2)) order by created desc limit 1`, key, target)
			} else {
				existing = c.one(`select * from jobs where status not in ('done','cancelled')
					and ((kind='replicate' and source=$1 and target=$2) or (kind='migrate' and (source=$1 or target=$1 or source=$2)))
					order by created desc limit 1`, key, target)
			}
			if existing != nil {
				failExtra(409, "job_exists", "已存在未结束的相关迁移或复制任务，请在后台任务中查看、重试、继续或取消", M{"job": c.enrichJob(existing)})
			}
			var job M
			if scope != nil {
				job = c.queueScopedMigration(key, target, scope, checkSelectedReplicas)
			} else {
				job = c.one("insert into jobs(id,kind,source,target,tracked) values($1,$2,$3,$4,true) returning *", id(), p[2], key, target)
			}
			if plan != nil {
				job = c.one(`update jobs set "migrationPlan"=$2::jsonb where id=$1 returning *`, job.s("id"), jsonStr(plan))
			}
			return c.enrichJob(job)
		}
	case "PATCH":
		x := require(c.one(poolSQL+" where id=$1", key))
		prevStatus := x.s("status")
		for _, k := range []string{"name", "status", "budget"} {
			if m.has(k) {
				x[k] = m[k]
			}
		}
		weightMode, weight := parsePoolWeightInput(m, x.s("weightMode"), x.n("weight"), false)
		if x.s("driver") != "local" && x.n("budget") <= 0 {
			bad()
		}
		if x.s("status") != "active" && x.s("status") != "readonly" {
			bad()
		}
		if key == "default" && prevStatus != "readonly" && x.s("status") == "readonly" {
			fail(409, "conflict", "默认存储池不可手动设为只读")
		}
		reason := ""
		if m.has("reason") && m["reason"] != nil {
			raw, ok := m["reason"].(string)
			if !ok {
				bad()
			}
			reason = strings.TrimSpace(raw)
			if utf8.RuneCountInString(reason) > 200 || strings.IndexFunc(reason, unicode.IsControl) >= 0 {
				bad()
			}
		}
		name := nameOK(x.s("name"))
		if prevStatus != "active" && x.s("status") == "active" {
			c.verifyPoolActivation(key, x.s("driver"))
		}
		c.rows("update pools set name=$2,budget=$3,weight=$4,weight_mode=$5,status=$6 where id=$1", key, name, x.n("budget"), weight, weightMode, x.s("status"))
		if prevStatus != x.s("status") {
			c.auditWith("pool-status-change", key, "success", M{
				"from":   prevStatus,
				"to":     x.s("status"),
				"reason": reason,
			})
		}
		if prevStatus == "active" && x.s("status") != "active" {
			poolID := key
			c.onCommit = append(c.onCommit, func() { signalCopyPoolAbort(poolID) })
		}
		_, _, evals := c.snapshotPools()
		if ev := evals[key]; ev != nil {
			return ev.item
		}
		return c.one(poolSQL+" where id=$1", key)
	case "DELETE":
		c.recent()
		if key == "default" {
			failExtra(409, "conflict", "默认存储池永久受保护，禁止退池", M{"retire": c.poolRetireCheck(key)})
		}
		poolRow := require(c.one("select id,driver,marker from pools where id=$1 for update", key))
		driver, marker := poolRow.s("driver"), poolRow.s("marker")
		retire := c.poolRetireCheck(key)
		if !retire.b("ready") {
			failExtra(409, "conflict", "存储池仍存在活跃引用、在途任务或待清理项目，暂不能退池", M{"retire": retire})
		}
		packs := c.rows("select id from packs where pool=$1 for update", key)
		packIDs := make([]string, 0, len(packs))
		if len(packs) > 0 {
			c.checkPool(key, false)
			for _, pk := range packs {
				pid := pk.s("id")
				if packBusy(key, pid) {
					fail(503, "busy", "存储包正忙")
				}
				packIDs = append(packIDs, pid)
			}
			c.rows("delete from packs where pool=$1", key)
		}
		require(c.one("delete from pools where id=$1 returning id", key))
		c.after = func() {
			cleanupRetiredPoolDir(key, driver, marker, packIDs)
			clearObservedSeparateMount(key)
			c.w.WriteHeader(204)
		}
		return nil
	}
	bad()
	return nil
}

func (d *db) poolRetireCheck(pid string) M {
	return d.poolRetireSnapshot(pid, nil)
}

func (d *db) poolRetireSnapshot(pid string, preview M) M {
	volume, args := "select count(*) blobs from blobs where pool=$1", []any{pid}
	if preview != nil {
		volume, args = previewVolumeSQL(pid, preview)
	}
	isDefault := pid == "default"
	row := d.one(`select
		(select count(*) from jobs where kind in ('migrate','replicate') and (source=$1 or target=$1) and status not in ('done','cancelled')) "activePoolJobs",
		(select count(*) from copy_items ci join jobs j on j.id=ci.job
			where ci.dest_pool=$1 and ci.status='running' and not ci.settled
			  and j.kind='copy' and j.status not in ('done','cancelled','failed')) "activeCopyWriting",
		volume.*,
		(select count(*) from replicas where pool=$1) replicas,
		(select count(*) from replicas where pool=$1 and keep_until is not null) "timedReplicas",
		(select count(*) from replicas where pool=$1 and keep_until is null) "permanentReplicas",
		(select count(*) from replicas r join blobs b on b.id=r.blob join pools bp on bp.id=b.pool
			where r.pool=$1 and bp.driver<>'local'
			and exists(select 1 from versions v where v.blob=b.id)
			and not exists(select 1 from transfers t where t.pool=b.pool and t.object=b.id and t.status='done')) "unconfirmedRemoteReplicas",
		(select max(keep_until) from replicas where pool=$1) "replicaKeepUntil",
		(select count(*) from uploads where pool=$1) uploads,
		(select count(*) from garbage where pool=$1) garbage,
		(select count(*) from garbage where pool=$1 and eligible<=now()) "garbageReady",
		(select max(eligible) from garbage where pool=$1 and eligible>now()) "garbageEligibleAt",
		((select count(*) from transfers where pool=$1) + (select count(*) from live_redirect_claims where target=$1 and bytes>0)) transfers,
		(select count(*) from transfers where pool=$1 and status='queued') "transfersQueued",
		(select count(*) from transfers where pool=$1 and status='failed') "transfersFailed",
		(select count(*) from transfers where pool=$1 and status='done') "transfersDone",
		(select count(*) from migration_parts where pool=$1) "migrationParts",
		(select count(*) from packed_staging where pool=$1) "packedStaging",
		(select count(*) from (select id uid from users where pool=$1 union select scope_id uid from pool_rules where scope='user' and exists(select 1 from jsonb_array_elements_text(pool_ids) x(v) where x.v=$1)) pu) "pinnedUsers",
		(select count(*) from pool_rules where scope in ('site','group') and exists(select 1 from jsonb_array_elements_text(pool_ids) x(v) where x.v=$1)) "pinnedRules",
		(select count(*) from pack_entries where pool=$1 or pack in (select id from packs where pool=$1)) "packEntries",
		(select count(*) from packs pk where pk.pool=$1 and not exists(select 1 from pack_entries e where e.pack=pk.id)) "emptyPacks"
		from (`+volume+`) volume`, args...)
	if preview != nil {
		preview["objects"] = row.n("matched")
		if row.n("matched") > 0 && row.n("uncertain") == 0 {
			preview["writeBytes"] = row.n("writes")
			preview["reusableBytes"] = row.n("reusable")
		}
	}

	activePoolJobs := row.n("activePoolJobs")
	activeCopyWriting := row.n("activeCopyWriting")
	memCopy := activeCopyPoolCount(pid)
	activeCopyCleaning := int64(0)
	if memCopy > activeCopyWriting {
		activeCopyCleaning = memCopy - activeCopyWriting
	}
	activeCopyItems := activeCopyWriting + activeCopyCleaning
	activeJobsTotal := activePoolJobs + activeCopyItems
	row["activeJobs"] = activeJobsTotal
	row["activePoolJobs"] = activePoolJobs
	row["activeCopyItems"] = activeCopyItems
	row["activeCopyWriting"] = activeCopyWriting
	row["activeCopyCleaning"] = activeCopyCleaning

	blockers := []string{}
	if isDefault {
		blockers = append(blockers, "default")
	}
	for _, item := range []struct {
		col  string
		code string
	}{
		{"activeJobs", "active_jobs"},
		{"pinnedUsers", "pinned_users"},
		{"pinnedRules", "pinned_rules"},
		{"uploads", "uploads"},
		{"blobs", "blobs"},
		{"replicas", "replicas"},
		{"garbage", "garbage"},
		{"transfers", "transfers"},
		{"migrationParts", "migration_parts"},
		{"packedStaging", "packed_staging"},
		{"packEntries", "pack_entries"},
	} {
		if row.n(item.col) > 0 {
			blockers = append(blockers, item.code)
		}
	}
	return M{
		"isDefault":         isDefault,
		"ready":             len(blockers) == 0,
		"blockers":          blockers,
		"activeJobs":         row.n("activeJobs"),
		"activePoolJobs":     row.n("activePoolJobs"),
		"activeCopyItems":    row.n("activeCopyItems"),
		"activeCopyWriting":  row.n("activeCopyWriting"),
		"activeCopyCleaning": row.n("activeCopyCleaning"),
		"blobs":             row.n("blobs"),
		"replicas":                  row.n("replicas"),
		"timedReplicas":             row.n("timedReplicas"),
		"permanentReplicas":         row.n("permanentReplicas"),
		"unconfirmedRemoteReplicas": row.n("unconfirmedRemoteReplicas"),
		"replicaKeepUntil":          row["replicaKeepUntil"],
		"uploads":           row.n("uploads"),
		"garbage":           row.n("garbage"),
		"garbageReady":      row.n("garbageReady"),
		"garbageEligibleAt": row["garbageEligibleAt"],
		"transfers":         row.n("transfers"),
		"transfersQueued":   row.n("transfersQueued"),
		"transfersFailed":   row.n("transfersFailed"),
		"transfersDone":     row.n("transfersDone"),
		"migrationParts":    row.n("migrationParts"),
		"packedStaging":     row.n("packedStaging"),
		"pinnedUsers":       row.n("pinnedUsers"),
		"pinnedRules":       row.n("pinnedRules"),
		"packEntries":       row.n("packEntries"),
		"emptyPacks":        row.n("emptyPacks"),
	}
}

func (d *db) enrichJobs(rows []M) []M {
	if len(rows) == 0 {
		return rows
	}
	poolMeta := map[string]M{}
	for _, p := range d.rows("select id,name,driver,status,marker,profile from pools") {
		poolMeta[p.s("id")] = p
	}
	hasTranscode := false
	hasProbe := false
	hasCopy := false
	for _, j := range rows {
		switch j.s("kind") {
		case "transcode":
			hasTranscode = true
		case "probe":
			hasProbe = true
		case "copy":
			hasCopy = true
		}
	}
	var userNames map[string]string
	var mediaCfg M
	if hasTranscode || hasProbe || hasCopy {
		userNames = map[string]string{}
		for _, u := range d.rows("select id,username from users") {
			userNames[u.s("id")] = u.s("username")
		}
	}
	if hasTranscode {
		mediaCfg = d.settings("media")
	}
	for _, j := range rows {
		switch j.s("kind") {
		case "transcode":
			d.fillTranscodeJob(j, userNames, mediaCfg)
		case "probe":
			d.fillProbeJob(j, userNames)
		case "copy":
			d.fillCopyJob(j, userNames)
		default:
			d.fillJobProgress(j, poolMeta)
		}
	}
	return rows
}

func (d *db) enrichJob(j M) M {
	if j == nil {
		return nil
	}
	if j.s("kind") == "transcode" {
		d.fillTranscodeJob(j, nil, nil)
		return j
	}
	if j.s("kind") == "probe" {
		d.fillProbeJob(j, nil)
		return j
	}
	if j.s("kind") == "copy" {
		d.fillCopyJob(j, nil)
		return j
	}
	if j.s("kind") != "migrate" && j.s("kind") != "replicate" {
		return j
	}
	poolMeta := map[string]M{}
	for _, p := range d.rows("select id,name,driver,status,marker,profile from pools where id in ($1,$2)", j.s("source"), j.s("target")) {
		poolMeta[p.s("id")] = p
	}
	d.fillJobProgress(j, poolMeta)
	return j
}

func (d *db) fillTranscodeJob(j M, userNames map[string]string, mediaCfg M) {
	if j == nil || j.s("kind") != "transcode" {
		return
	}
	if mediaCfg == nil {
		mediaCfg = d.settings("media")
	}
	owner := j.s("target")
	if owner != "" {
		if userNames != nil {
			if uname := userNames[owner]; uname != "" {
				j["ownerUsername"] = uname
			}
		} else if u := d.one("select username from users where id=$1", owner); u != nil && u.s("username") != "" {
			j["ownerUsername"] = u.s("username")
		}
	}
	refs := d.rows(`select t.id "fileId",t.name "fileName",v.id "versionId",
		(v.id = t.version_id) "isCurrent",t.version_id "currentVersionId",
		b.hash "blobHash",v.created "versionCreatedAt"
		from blobs b
		join versions v on v.blob=b.id
		join tree t on v.file=t.id
		where b.id=$1 and not t.trashed and ($2='' or t.owner=$2)
		order by (v.id = t.version_id) desc, v.seq desc`, j.s("source"), owner)
	var currentCount, historicalCount int64
	blobHash := ""
	sourceState := "missing"
	if len(refs) > 0 {
		for _, r := range refs {
			if r.b("isCurrent") {
				currentCount++
			} else {
				historicalCount++
			}
		}
		primary := refs[0]
		j["fileId"] = primary.s("fileId")
		j["fileName"] = primary.s("fileName")
		j["versionId"] = primary.s("versionId")
		j["currentVersionId"] = primary.s("currentVersionId")
		j["versionCreatedAt"] = primary["versionCreatedAt"]
		j["matchedCurrentCount"] = currentCount
		j["matchedHistoricalCount"] = historicalCount
		blobHash = primary.s("blobHash")
		if currentCount > 0 {
			sourceState = "current"
		} else {
			sourceState = "historical"
		}
	} else if tr := lookupTrashedTranscodeSource(d, j.s("source"), owner); tr != nil {
		sourceState = "trashed"
		j["fileId"] = tr.s("fileId")
		j["fileName"] = tr.s("fileName")
		j["versionId"] = tr.s("versionId")
		blobHash = tr.s("blobHash")
	} else if bRow := d.one("select hash from blobs where id=$1", j.s("source")); bRow != nil {
		blobHash = bRow.s("hash")
	}
	j["sourceState"] = sourceState
	transcodeEnabled := mediaCfg.b("transcode")
	j["transcodeEnabled"] = transcodeEnabled
	configObsolete := false
	if blobHash != "" {
		expectedID := videoJobID(owner, digest(blobHash+"transcode"+mediaCfg.s("height")))
		configObsolete = j.s("id") != expectedID
	}
	j["configObsolete"] = configObsolete
	st := j.s("status")
	if st == "failed" {
		if r := transcodeErrorReason(j.s("error")); r != "" {
			j["errorReason"] = r
		}
	}
	if st == "failed" || st == "paused" {
		blocked := ""
		switch {
		case !transcodeEnabled:
			blocked = "transcode_disabled"
		case sourceState == "trashed":
			blocked = "source_trashed"
		case sourceState == "missing":
			blocked = "source_missing"
		case configObsolete:
			blocked = "config_obsolete"
		}
		j["canRetry"] = blocked == ""
		if blocked != "" {
			j["retryBlockedReason"] = blocked
		}
	}
}

// Timing is display-only, local to the worker process. Keep only the most
// recent actual PUT + readback per job. Expire it after one minute even
// when maintenance keeps advancing jobs.updated without moving content.
const migrationSampleAge = time.Minute

type migrationSample struct {
	object, key, endpoint, receipt string
	finished                       time.Time
	elapsed                        time.Duration
}

var migrationSamples = struct {
	sync.Mutex
	byJob map[string]migrationSample
}{byJob: make(map[string]migrationSample)}

func rememberMigrationSample(job string, sample migrationSample) {
	migrationSamples.Lock()
	defer migrationSamples.Unlock()
	for id, old := range migrationSamples.byJob {
		if time.Since(old.finished) >= migrationSampleAge {
			delete(migrationSamples.byJob, id)
		}
	}
	migrationSamples.byJob[job] = sample
}

func recentMigrationSample(job string) migrationSample {
	migrationSamples.Lock()
	defer migrationSamples.Unlock()
	s := migrationSamples.byJob[job]
	if age := time.Since(s.finished); age < 0 || age >= migrationSampleAge {
		return migrationSample{}
	}
	return s
}

type remoteTransferStats struct {
	isRemote         bool
	scope            string
	trackedCount     int64
	missingTracked   int64
	scopedQueued     int64
	scopedFailed     int64
	scopedUnverified int64
	poolQueued       int64
	poolFailed       int64
	verifiedBytes    int64
	sampleDuration   time.Duration
	sampleFinished   time.Time
}

// jobRemoteTransferStats verifies completion per job using drive.job_objects for tracked jobs
// without mutating or reassigning shared transfers records across jobs, and distinguishes
// genuinely empty work (done==0 && tracked==0) from missing tracking evidence (tracked < done).
// Pre-upgrade untracked active jobs fall back to conservative (source -> target) scoping and
// explicitly label remoteScope as "source_target_legacy".
func (d *db) jobRemoteTransferStats(j M) remoteTransferStats {
	kind, jid, srcID, dstID := j.s("kind"), j.s("id"), j.s("source"), j.s("target")
	tracked := j.b("tracked")
	done := j.n("done")
	dp := d.one("select driver from pools where id=$1", dstID)
	isRemote := dp != nil && dp.s("driver") != "local"

	if tracked {
		if !isRemote {
			cnt := d.one("select count(*) cnt from job_objects where job=$1", jid).n("cnt")
			missing := max(int64(0), done-cnt)
			return remoteTransferStats{
				isRemote:       false,
				scope:          "job",
				trackedCount:   cnt,
				missingTracked: missing,
			}
		}
		var scoped M
		var sample migrationSample
		if kind == "migrate" {
			// Both timestamps are transaction starts. Verify the exact receipt
			// and job membership, not the order of the two transactions.
			sample = recentMigrationSample(jid)
			scoped = d.one(`select
				count(*) tracked,
				case when bool_and(b_dst.id is not null and t.status is not distinct from 'done')
					and exists(select from pools p where p.id=$2 and p.status='active' and p.endpoint_id=$6
						and not exists(select from remote_health h where h.endpoint=p.endpoint_id and h.halted)
						and (p.driver<>'node' or exists(select from node_enrollments ne where ne.profile=p.profile
							and ne.status='approved' and encode(sha256(convert_to(ne.endpoint,'UTF8')),'hex')=p.endpoint_id)))
					then max(b_dst.size) filter(where jo.object=$3 and t.remote_name=$4
						and t.updated=nullif($5,'')::timestamptz) end verified_bytes,
				count(*) filter(where exists(select 1 from blobs b where b.id=jo.object) and b_dst.id is not null and t.status='queued') queued,
				count(*) filter(where exists(select 1 from blobs b where b.id=jo.object) and b_dst.id is not null and t.status='failed') failed,
				count(*) filter(where exists(select 1 from blobs b where b.id=jo.object) and (b_dst.id is null or t.object is null or t.status not in ('done','queued','failed'))) unverified
				from job_objects jo
				left join blobs b_dst on b_dst.id=jo.object and b_dst.pool=$2
				left join transfers t on t.pool=$2 and t.object=jo.object
				where jo.job=$1`, jid, dstID, sample.object, sample.key, sample.receipt, sample.endpoint)
		} else {
			scoped = d.one(`select
				count(*) tracked,
				count(*) filter(where exists(select 1 from blobs b where b.id=jo.object) and r_dst.blob is not null and t.status='queued') queued,
				count(*) filter(where exists(select 1 from blobs b where b.id=jo.object) and r_dst.blob is not null and t.status='failed') failed,
				count(*) filter(where exists(select 1 from blobs b where b.id=jo.object) and (r_dst.blob is null or t.object is null or t.status not in ('done','queued','failed'))) unverified
				from job_objects jo
				left join replicas r_dst on r_dst.blob=jo.object and r_dst.pool=$2
				left join transfers t on t.pool=$2 and t.object=jo.object
				where jo.job=$1`, jid, dstID)
		}
		poolWide := d.one(`select
			count(*) filter(where t.status='queued') queued,
			count(*) filter(where t.status='failed') failed
			from transfers t where t.pool=$1
			and exists(select 1 from blobs b where b.id=t.object and b.pool=$1 union all select 1 from replicas r where r.blob=t.object and r.pool=$1)`, dstID)
		tcnt := scoped.n("tracked")
		missing := max(int64(0), done-tcnt)
		return remoteTransferStats{
			isRemote:         true,
			scope:            "job",
			verifiedBytes:    scoped.n("verified_bytes"),
			sampleDuration:   sample.elapsed,
			sampleFinished:   sample.finished,
			trackedCount:     tcnt,
			missingTracked:   missing,
			scopedQueued:     scoped.n("queued"),
			scopedFailed:     scoped.n("failed"),
			scopedUnverified: scoped.n("unverified") + missing,
			poolQueued:       poolWide.n("queued"),
			poolFailed:       poolWide.n("failed"),
		}
	}

	// Legacy untracked job (created prior to jobs_001.sql).
	if !isRemote {
		return remoteTransferStats{scope: "legacy_untracked"}
	}
	var scoped M
	if kind == "migrate" {
		scoped = d.one(`select
			count(*) filter(where t.status='queued') queued,
			count(*) filter(where t.status='failed') failed,
			count(*) filter(where t.object is null or t.status not in ('done','queued','failed')) unverified
			from blobs b
			join replicas r on r.blob=b.id and r.pool=$1
			left join transfers t on t.pool=$2 and t.object=b.id
			where b.pool=$2`, srcID, dstID)
	} else {
		scoped = d.one(`select
			count(*) filter(where t.status='queued') queued,
			count(*) filter(where t.status='failed') failed,
			count(*) filter(where t.object is null or t.status not in ('done','queued','failed')) unverified
			from blobs b
			join replicas r on r.blob=b.id and r.pool=$2
			left join transfers t on t.pool=$2 and t.object=b.id
			where b.pool=$1`, srcID, dstID)
	}
	poolWide := d.one(`select
		count(*) filter(where t.status='queued') queued,
		count(*) filter(where t.status='failed') failed
		from transfers t where t.pool=$1
		and exists(select 1 from blobs b where b.id=t.object and b.pool=$1 union all select 1 from replicas r where r.blob=t.object and r.pool=$1)`, dstID)
	return remoteTransferStats{
		isRemote:         true,
		scope:            "source_target_legacy",
		scopedQueued:     scoped.n("queued"),
		scopedFailed:     scoped.n("failed"),
		scopedUnverified: scoped.n("unverified"),
		poolQueued:       poolWide.n("queued"),
		poolFailed:       poolWide.n("failed"),
	}
}

// Only protect_garbage defers eligibility into the future. Use the exact
// expiry being awaited, not the current backup switch or a pool-wide maximum.
func (d *db) replicaCleanupWait(job string) M {
	wait := d.one(`select case when isfinite(g.eligible) and g.eligible>clock_timestamp() then g.eligible end "eligibleAt"
		from migration_expiries e join jobs j on j.id=e.job and j.target=e.pool
		join migration_pending m on m.job=e.job and m.object=e.object and m.skip_reason is null
		join blobs b on b.id=m.object and b.pool=j.source and b.size=m.size and b.hash=m.hash
		join garbage g on g.pool=e.pool and g.object=e.object
		join transfers t on t.pool=e.pool and t.object=e.object and t.remote_name=e.remote_name
		where e.job=$1 and not e.collected and j.kind='migrate' and j.status='queued'
		and (j."migrationScope" is null or j."migrationScope"->>'awaiting'=m.object)
		and exists(select from versions where blob=m.object)
		and not exists(select from replicas where pool=e.pool and blob=e.object)`, job)
	if wait != nil {
		wait["reason"] = "pending"
		if wait.has("eligibleAt") {
			wait["reason"] = "backup_retention"
		}
	}
	return wait
}

const migrationAwaitingStatus = `case when t.status='queued' and t.attempts>0 then 'retrying' else coalesce(t.status,'missing') end`

func (d *db) fillJobProgress(j M, poolMeta map[string]M) {
	delete(j, "replicaCleanupWait")
	delete(j, "estimatedSeconds")
	delete(j, "estimateValidForMs")
	kind := j.s("kind")
	if kind != "migrate" && kind != "replicate" {
		return
	}
	srcID, dstID := j.s("source"), j.s("target")
	if sp := poolMeta[srcID]; sp != nil {
		j["sourceName"] = sp.s("name")
	}
	isRemote := false
	if dp := poolMeta[dstID]; dp != nil {
		j["targetName"] = dp.s("name")
		j["targetDriver"] = dp.s("driver")
		j["targetStatus"] = dp.s("status")
		isRemote = dp.s("driver") != "local"
	}
	tracked := j.b("tracked")
	var pending M
	if j.has("migrationScope") {
		if scope, ok := j["migrationScope"].(map[string]any); ok {
			delete(scope, "awaiting")
		}
		// GET /jobs runs at READ COMMITTED. Read the counters and status
		// together so a worker committing mid-refresh cannot split a step.
		pending = require(d.one(`select j.status,j.done,j.updated,j.error,
			(select count(*) from job_objects where job=j.id) tracked,
			(select `+migrationAwaitingStatus+` from migration_pending m
				left join transfers t on t.pool=j.target and t.object=m.object
				where m.job=j.id and m.object=(j."migrationScope"->>'awaiting') and m.skip_reason is null) awaiting,
			p.* from jobs j cross join lateral
			(select count(*) filter(where skip_reason is null) cnt,
				coalesce(sum(m.size) filter(where skip_reason is null),0) bytes,
				coalesce(sum(m.size) filter(where skip_reason is null and sent.object is null),0) write_bytes,
				count(*) filter(where skip_reason='unreferenced') "skippedUnreferenced",
				count(*) filter(where skip_reason='date_changed') "skippedDateChanged"
			 from migration_pending m left join transfers sent on $2::boolean and sent.pool=j.target
				and sent.object=m.object and sent.status='done' where m.job=j.id) p
			where j.id=$1`, j.s("id"), isRemote))
		j["skippedItems"] = pending.n("skippedUnreferenced") + pending.n("skippedDateChanged")
		for _, k := range []string{"status", "done", "updated", "error", "skippedUnreferenced", "skippedDateChanged"} {
			j[k] = pending[k]
		}
	}
	delete(j, "waitingForWindow")
	if j.has("migrationPlan") && j.s("status") == "queued" &&
		!d.one("select migration_window_open($1::jsonb,statement_timestamp()) ok", jsonStr(j["migrationPlan"])).b("ok") {
		j["waitingForWindow"] = true
	}
	switch j.s("status") {
	case "done":
		j["remaining"] = int64(0)
		j["remainingBytes"] = int64(0)
		if tracked {
			j["trackedObjects"] = d.one("select count(*) cnt from job_objects where job=$1", j.s("id")).n("cnt")
			if isRemote {
				j["remoteScope"] = "job"
				j["remotePending"] = int64(0)
				j["remoteFailed"] = int64(0)
				j["remoteUnverified"] = int64(0)
			}
		} else if isRemote {
			// Pre-upgrade completed job: do not fabricate or backfill attribution from current transfers.
			j["remoteScope"] = "legacy_untracked"
		}
	case "cancelled":
		// Do not fabricate remaining counts or mutate historical cancelled jobs from later live transfers.
		if tracked {
			j["trackedObjects"] = d.one("select count(*) cnt from job_objects where job=$1", j.s("id")).n("cnt")
			if isRemote {
				j["remoteScope"] = "job"
			}
		} else if isRemote {
			j["remoteScope"] = "legacy_untracked"
		}
	default:
		rem := pending
		if rem == nil {
			if kind == "migrate" {
				if remoteMigrationDriver(j.s("targetDriver")) && d.migrationRefsVisible() {
					rem = d.one(`select count(*) cnt,coalesce(sum(b.size),0) bytes,
						coalesce(sum(b.size) filter(where t.status is distinct from 'done'),0) write_bytes
						from blobs b left join transfers t on t.pool=$2 and t.object=b.id
						where b.pool=$1`+wholeMigrationLive, srcID, dstID)
				} else if j.s("targetDriver") == "local" && d.migrationRefsVisible() {
					rem = d.one("select count(*) cnt,coalesce(sum(size),0) bytes from blobs b where b.pool=$1"+wholeMigrationLive, srcID)
				} else {
					rem = d.one("select count(*) cnt,coalesce(sum(size),0) bytes from blobs b where b.pool=$1", srcID)
				}
			} else {
				rem = d.one("select count(*) cnt,coalesce(sum(size),0) bytes from blobs b where b.pool=$1 and not exists(select 1 from replicas r where r.blob=b.id and r.pool=$2)", srcID, dstID)
			}
		}
		j["remaining"] = rem.n("cnt")
		j["remainingBytes"] = rem.n("bytes")
		if pending != nil && !isRemote {
			j["trackedObjects"] = pending.n("tracked")
			return
		}
		st := d.jobRemoteTransferStats(j)
		if tracked {
			j["trackedObjects"] = st.trackedCount
		}
		var awaiting string
		if isRemote && kind == "migrate" {
			if pending != nil {
				j["trackedObjects"] = pending.n("tracked")
				awaiting = pending.s("awaiting")
			} else if remoteMigrationDriver(j.s("targetDriver")) {
				awaiting = d.one(`select `+migrationAwaitingStatus+` as status from migration_pending m
					left join transfers t on t.pool=$2 and t.object=m.object where m.job=$1`, j.s("id"), dstID).s("status")
			}
			if j.s("status") == "queued" && remoteMigrationDriver(j.s("targetDriver")) && awaiting != "" && awaiting != "missing" {
				if wait := d.replicaCleanupWait(j.s("id")); wait != nil {
					j["replicaCleanupWait"] = wait
				}
			}
			switch awaiting {
			case "queued", "retrying":
				st.scopedQueued++
			case "failed":
				st.scopedFailed++
			case "missing":
				st.scopedUnverified++
			}
		}
		j["remotePending"] = st.scopedQueued
		j["remoteFailed"] = st.scopedFailed
		j["remoteUnverified"] = st.scopedUnverified
		if kind == "migrate" && remoteMigrationDriver(j.s("targetDriver")) && j.s("status") == "queued" &&
			j.s("targetStatus") == "active" && !j.b("waitingForWindow") && !j.has("replicaCleanupWait") && awaiting != "retrying" &&
			st.scopedFailed == 0 && st.scopedUnverified == 0 &&
			st.trackedCount == j.n("done") && st.verifiedBytes > 0 && st.sampleDuration > 0 && rem.n("write_bytes") > 0 {
			dp := poolMeta[dstID]
			p := profiles[dp.s("profile")]
			if p.Approved && p.Driver == dp.s("driver") && bulk != nil && poolSentinelMatches(dstID, dp.s("marker")) {
				seconds := float64(rem.n("write_bytes")) / float64(st.verifiedBytes) * st.sampleDuration.Seconds()
				// Include only the time left on the same verified sample, even after a slow query.
				age := time.Since(st.sampleFinished)
				if valid := (migrationSampleAge - age).Milliseconds(); age >= 0 && valid > 0 {
					j["estimatedSeconds"] = math.Ceil(seconds)
					j["estimateValidForMs"] = valid
				}
			}
		}
		if st.isRemote {
			j["remoteScope"] = st.scope
			j["targetPoolPending"] = st.poolQueued
			j["targetPoolFailed"] = st.poolFailed
		}
	}
}

func jobFailureMessage(v any) string {
	var p problem
	switch x := v.(type) {
	case problem:
		p = x
	case problemDetail:
		p = x.problem
	default:
		return "复制或校验失败"
	}
	switch p.code {
	case "readonly":
		return "目标存储池只读，请恢复读写后重试任务"
	case "offline":
		return "存储池离线或哨兵标识不符，请检查存储挂载后重试"
	case "pool_unavailable":
		return "目标存储池当前不可用，请检查状态后重试"
	case "pool_staging_full":
		return "远端暂存空间已满，请等待现有转存释放空间后重试任务"
	case "capacity":
		return "目标存储池可用空间或预算不足，请扩容或释放空间后重试"
	case "authorization_required":
		return "远端授权或证书校验失败已暂停，请核对凭据并重试远端传输"
	case "profile":
		return "远端配置已变更或节点未获批/已撤销，请核对配置或节点审批"
	case "mount":
		return "存储挂载异常或独立挂载已丢失，请检查宿主机挂载后重试"
	case "storage":
		return "存储目录不可访问或不可写，请检查磁盘挂载与权限后重试"
	case "corrupt", "integrity":
		return "源对象或目标副本校验失败，已保留原数据"
	default:
		if p.msg != "" {
			return p.msg
		}
		return "复制或校验失败"
	}
}

func failPoolUnavailableReason(ev *poolEval) {
	if ev == nil {
		fail(503, "pool_unavailable", "目标存储池不可用")
	}
	switch ev.unavailableReason {
	case "readonly":
		fail(503, "readonly", "目标存储池只读")
	case "authorization", "certificate":
		fail(503, "authorization_required", "远端已暂停，请更新授权后手动重试")
	case "revoked", "profile":
		fail(503, "profile", "远端配置不可用或节点未获批/已撤销")
	case "mount":
		fail(503, "mount", "存储挂载异常或独立挂载已丢失")
	case "offline":
		fail(503, "offline", "存储池离线或标识不符")
	default:
		fail(503, "pool_unavailable", "目标存储池不可用")
	}
}

var (
	renameJobNoReplaceFn = renameNoReplaceInPool
	linkJobBlobFn        = func(oldRel, newRel string) error { return bulk.Link(oldRel, newRel) }
	removeJobTmpFn       = func(rel string) error { return bulk.Remove(rel) }
	syncJobPoolFn        = syncPool
)

func validSinglePathElem(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00")
}

// renameNoReplaceInPool atomically renames oldBase -> newBase inside bulk/<pid>
// using Linux renameat2(RENAME_NOREPLACE), staying confined to bulk (*os.Root),
// refusing symlinked pool directories, and never creating a second hard-link window.
func renameNoReplaceInPool(pid, oldBase, newBase string) error {
	if !validSinglePathElem(pid) || !validSinglePathElem(oldBase) || !validSinglePathElem(newBase) {
		return errors.New("invalid pool publish path element")
	}
	dir, err := bulk.OpenFile(pid, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer dir.Close()
	st, err := dir.Stat()
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return syscall.ENOTDIR
	}
	rawConn, err := dir.SyscallConn()
	if err != nil {
		return err
	}
	var renameErr error
	if ctrlErr := rawConn.Control(func(fd uintptr) {
		renameErr = renameNoReplaceAt(int(fd), oldBase, newBase)
	}); ctrlErr != nil {
		return ctrlErr
	}
	return renameErr
}

func isRenameNoReplaceUnsupported(err error) bool {
	return errors.Is(err, syscall.ENOSYS) ||
		errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, syscall.EOPNOTSUPP)
}

// inspectLocalPoolBlob inspects bulk/<pid>/<blob> without following symlinks.
// Returns exists=false when absent; otherwise reports whether it is a regular file
// and whether its exact byte size and full SHA-256 match (expectedSize, expectedHash).
func inspectLocalPoolBlob(pid, blob, expectedHash string, expectedSize int64) (exists, regular, match bool) {
	rel := pid + "/" + blob
	st, err := bulk.Lstat(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, false, false
		}
		must(err)
	}
	if !st.Mode().IsRegular() {
		return true, false, false
	}
	f, err := bulk.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, false, false
		}
		if errors.Is(err, syscall.ELOOP) {
			return true, false, false
		}
		must(err)
	}
	defer f.Close()
	fst, err := f.Stat()
	if err != nil {
		must(err)
	}
	if !fst.Mode().IsRegular() {
		return true, false, false
	}
	if expectedSize < 0 || fst.Size() != expectedSize || expectedHash == "" {
		return true, true, false
	}
	return true, true, localPoolBlobMatches(f, expectedHash, expectedSize)
}

func localPoolBlobMatches(f *os.File, expectedHash string, expectedSize int64) bool {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, expectedSize+1))
	must(err)
	return n == expectedSize && fmt.Sprintf("%x", h.Sum(nil)) == expectedHash
}

// A transaction processes one immutable object. The source survives a migration.
func (d *db) runJob() {
	// A rolling upgrade may run a final whole-pool step on the old schema.
	eligible := ""
	if d.one("select v from storage_revision where v=36") != nil {
		eligible = ` and migration_window_open("migrationPlan",statement_timestamp())`
	}
	j := d.one("select * from jobs where status='queued' and kind in ('replicate','migrate')"+eligible+" order by updated limit 1 for update")
	if j == nil {
		return
	}
	dest := j.s("target")
	source := j.s("source")
	var b M
	var awaiting string
	wholeDriver := d.wholeMigrationDriver(j)
	wholeRemote := remoteMigrationDriver(wholeDriver)
	if j.has("migrationScope") {
		var proceed bool
		b, proceed = d.nextScopedMigration(j)
		if !proceed {
			return
		}
		raw, _ := j["migrationScope"].(map[string]any)
		awaiting = M(raw).s("awaiting")
	} else if wholeRemote {
		var visible bool
		b, visible = d.wholeMigrationWait(j)
		if !visible || (b != nil && b.s("pool") == source && !b.b("matches")) {
			d.rows("update jobs set status='failed',error=$2,updated=now() where id=$1", j.s("id"), remoteMigrationMissing)
			return
		}
		if b != nil {
			if b.s("pool") != source || b.b("unreferenced") {
				// Purged or moved elsewhere: retire only the cursor and rescan.
				d.rows("delete from migration_pending where job=$1 and object=$2", j.s("id"), b.s("object"))
				b = nil
			} else {
				awaiting = b.s("object")
			}
		}
	}
	if b == nil && !j.has("migrationScope") {
		q := "select * from blobs b where pool=$1"
		args := []any{source}
		if j.s("kind") == "replicate" {
			q += " and not exists(select from replicas where blob=b.id and pool=$2)"
			args = append(args, dest)
		} else if wholeRemote || wholeDriver == "local" {
			if !wholeRemote && !d.migrationRefsVisible() {
				d.rows("update jobs set status='failed',error=$2,updated=now() where id=$1", j.s("id"), invalidMigrationScope)
				return
			}
			q += wholeMigrationLive
		}
		// Finish the reserved fragment before scanning newly arrived lower IDs.
		if wholeDriver == "local" && j.has("migrationPlan") {
			b = d.one(q+" and b.id=(select object from migration_parts where job=$2 order by object limit 1)", source, j.s("id"))
		}
		if b == nil {
			b = d.one(q+" order by b.id limit 1", args...)
		}
	}
	if b == nil {
		st := d.jobRemoteTransferStats(j)
		if st.missingTracked > 0 {
			d.rows("update jobs set status='failed',error='本次任务缺少部分已处理对象的关联追踪记录，无法核实完成依据，已保留源副本待核实',updated=now() where id=$1", j.s("id"))
			return
		}
		if st.isRemote {
			if st.scopedUnverified > 0 {
				d.rows("update jobs set status='failed',error='本任务关联对象在目标远端缺少有效完成凭据，无法确认同步完成，已保留源副本待核实',updated=now() where id=$1", j.s("id"))
				return
			}
			if st.scopedFailed > 0 {
				d.rows("update jobs set status='failed',error='本任务关联对象在目标远端存在传输失败，请在目标存储池检查并重试远端传输后再重试任务',updated=now() where id=$1", j.s("id"))
				return
			}
			if st.scopedQueued > 0 {
				_, _, evals := d.snapshotPools()
				if ev := evals[dest]; ev == nil || !ev.healthyForWrite {
					var msg string
					func() {
						defer func() {
							if v := recover(); v != nil {
								msg = jobFailureMessage(v)
							}
						}()
						failPoolUnavailableReason(ev)
					}()
					d.rows("update jobs set status='failed',error=$2,updated=now() where id=$1", j.s("id"), msg)
					return
				}
				d.rows("update jobs set updated=now() where id=$1", j.s("id"))
				return
			}
		}
		d.rows("update jobs set status='done',error='',updated=now() where id=$1", j.s("id"))
		return
	}
	d.rows("savepoint run_job_step")
	blob := b.s("id")
	installedNew := false
	var part M
	committedStep := false
	defer func() {
		if v := recover(); v != nil {
			func() {
				defer func() { _ = recover() }()
				d.rows("rollback to savepoint run_job_step")
				d.rows("release savepoint run_job_step")
			}()
			if installedNew && part == nil {
				_ = bulk.Remove(dest + "/" + blob)
			}
			d.rows("update jobs set status='failed',error=$2,updated=now() where id=$1", j.s("id"), jobFailureMessage(v))
		} else if committedStep {
			d.rows("release savepoint run_job_step")
		}
	}()
	d.checkPool("default", false)
	d.checkPool(dest, true)
	_, summary, evals := d.snapshotPoolsExcept(j.s("id"), blob)
	ev := evals[dest]
	if ev == nil || !ev.healthyForWrite {
		failPoolUnavailableReason(ev)
	}
	hasReplica := d.one("select blob from replicas where blob=$1 and pool=$2", blob, dest) != nil
	verifiedOnDest := false
	remoteMove := j.s("kind") == "migrate" && remoteMigrationDriver(ev.driver)
	if remoteMove {
		tr := d.one("select status,remote_name,readback_mismatch from transfers where pool=$1 and object=$2", dest, blob)
		if awaiting == blob && !hasReplica {
			if !d.restageExpiredReplica(j, blob, tr) {
				committedStep = true
				return
			}
			awaiting = ""
		}
		if awaiting == "" && !hasReplica && tr != nil {
			fail(409, "migration_receipt", d.skippedReplicaFailure(j, blob, tr.s("remote_name")))
		}
		if hasReplica != (tr != nil) || awaiting != "" && (awaiting != blob || !hasReplica) {
			fail(409, "migration_receipt", remoteMigrationMissing)
		}
		if hasReplica {
			if tr.s("status") != "done" {
				d.waitMigrationReplica(j, b, tr)
				committedStep = true
				return
			}
			// A fresh worker receipt already includes size and SHA-256. Keep
			// the normal content check for a pre-existing, older replica.
			verifiedOnDest = awaiting == blob
		}
	}
	// A loose local replica must pass the no-follow check below. A link
	// back to the source could otherwise pass both size and hash checks.
	localMigrationReplica := hasReplica && j.s("kind") == "migrate" && ev.driver == "local"
	if hasReplica && !verifiedOnDest && !localMigrationReplica {
		if r, caught := d.tryOpenFromPool(dest, blob, b.s("hash"), b.n("size"), true); caught == nil {
			_ = r.Close()
			verifiedOnDest = true
		}
	}
	var existingPackEntry M
	if !verifiedOnDest && ev.driver == "local" {
		existingPackEntry = d.one("select length from pack_entries where pool=$1 and blob=$2", dest, blob)
		if existingPackEntry != nil && (!hasReplica || localMigrationReplica) {
			if r, caught := d.tryOpenFromPool(dest, blob, b.s("hash"), b.n("size"), true); caught == nil {
				_ = r.Close()
				if !hasReplica {
					if ev.budget > 0 && ev.budget-ev.used-ev.deadBytes-ev.reserved < b.n("size") {
						fail(507, "capacity", "目标存储池可用空间或预算不足")
					}
					syncPool(dest)
				}
				verifiedOnDest = true
			}
		}
	}
	raw, _ := j["migrationPlan"].(map[string]any)
	rate := M(raw).n("bytesPerSecond")
	packedRepair := !verifiedOnDest && localMigrationReplica && existingPackEntry != nil && rate > 0
	if packedRepair {
		verifiedOnDest = d.recoverPackedRepair(j, b)
		if verifiedOnDest && ev.budget > 0 && ev.budget-ev.used-ev.deadBytes-ev.reserved < existingPackEntry.n("length")+packHeaderSize {
			fail(507, "capacity", "目标存储池可用空间或预算不足")
		}
	} else if !verifiedOnDest {
		destExists, destRegular, destMatch := inspectLocalPoolBlob(dest, blob, b.s("hash"), b.n("size"))
		if destExists {
			if !destRegular {
				fail(503, "integrity", "目标存储池路径已存在非普通文件，已保留原路径并拒绝覆盖")
			}
			if localMigrationReplica && existingPackEntry == nil {
				verifiedOnDest = destMatch
			} else if !hasReplica {
				if !destMatch {
					fail(503, "integrity", "目标存储池已存在校验不符的同名文件，已保留原文件并拒绝覆盖")
				}
				needBudget := b.n("size")
				if ev.driver == "local" && existingPackEntry != nil {
					needBudget += existingPackEntry.n("length") + packHeaderSize
				}
				if ev.driver == "local" {
					if ev.budget > 0 && ev.budget-ev.used-ev.deadBytes-ev.reserved < needBudget {
						fail(507, "capacity", "目标存储池可用空间或预算不足")
					}
				} else if !ev.canFit(b.n("size")) {
					if ev.remoteStagingBlocked(b.n("size")) {
						failRetryAfter(503, "pool_staging_full", "服务器正在处理较多文件，请稍后重试", 30)
					}
					fail(507, "capacity", "目标存储池可用空间或预算不足")
				}
				if ev.driver == "local" && existingPackEntry != nil {
					d.rows("delete from pack_entries where pool=$1 and blob=$2", dest, blob)
					d.rows("delete from packed_staging where pool=$1 and blob=$2", dest, blob)
				}
				syncPool(dest)
				verifiedOnDest = true
			}
		}
	}
	if !verifiedOnDest {
		var fragment *os.File
		// Local copies have no separate transfer worker. Pace the actual
		// writes here. Remote limits apply to the outbound PUT instead.
		if ev.driver == "local" && rate > 0 {
			part, fragment = d.migrationPart(j, b)
			if fragment != nil {
				defer fragment.Close()
			}
			if part.b("trimmed") {
				// A recovered suffix was removed after the first snapshot.
				_, _, fresh := d.snapshotPoolsExcept(j.s("id"), blob)
				ev = fresh[dest]
				if ev == nil || !ev.healthyForWrite {
					failPoolUnavailableReason(ev)
				}
			}
		}
		left := b.n("size") - part.n("pos")
		extraDead := int64(0)
		if ev.driver == "local" && existingPackEntry != nil {
			extraDead = existingPackEntry.n("length") + packHeaderSize
		}
		if !hasReplica {
			needBudget := b.n("size") + extraDead
			if !ev.canFit(left) {
				if ev.remoteStagingBlocked(left) {
					failRetryAfter(503, "pool_staging_full", "服务器正在处理较多文件，请稍后重试", 30)
				}
				fail(507, "capacity", "目标存储池可用空间或预算不足")
			}
			if ev.budget > 0 && ev.budget-ev.used-ev.deadBytes-ev.reserved < needBudget {
				fail(507, "capacity", "目标存储池可用空间或预算不足")
			}
		} else {
			// Replica bytes are already charged. Only new dead bytes need budget, but a deficit blocks repair.
			if ev.driver == "local" && ev.budget > 0 && ev.budget-ev.used-ev.deadBytes-ev.reserved < extraDead {
				fail(507, "capacity", "目标存储池可用空间或预算不足")
			}
			// A resumed temporary file needs only the outstanding bytes on disk.
			space := ev.storageFS.rawWritable
			if ev.driver == "local" && j.s("kind") == "migrate" {
				space = min(space, ev.fsAfterReservations)
			}
			if ev.hasStorageFS && space < left {
				fail(507, "capacity", "目标存储池可用空间不足")
			}
			if ev.driver != "local" && j.s("kind") == "migrate" {
				tr := d.one("select status from transfers where pool=$1 and object=$2", dest, blob)
				alreadyStaged := tr != nil && (tr.s("status") == "queued" || tr.s("status") == "failed")
				if !alreadyStaged {
					if (remoteStagingBudget > 0 && remoteStagingBudget-summary.n("remoteStagingUsed") < b.n("size")) ||
						(ev.stagingOK && ev.stagingFS.rawWritable < b.n("size")) {
						failRetryAfter(503, "pool_staging_full", "服务器正在处理较多文件，请稍后重试", 30)
					}
				}
			}
		}
		allow := left
		if ev.driver == "local" && rate > 0 {
			if part == nil && left > 0 {
				d.reserveMigrationPart(j, b)
				committedStep = true
				return
			}
			allow = d.migrationAllowance(j.s("id"), rate, left)
			if allow == 0 && left != 0 {
				committedStep = true
				return
			}
		}
		src := d.open(M{"pool": source, "blob": blob, "hash": b.s("hash"), "size": b.n("size")})
		defer src.Close()
		tmpBase, f := id(), fragment
		var e error
		if part != nil {
			tmpBase = part.s("name")
		} else {
			f, e = bulk.OpenFile(dest+"/"+tmpBase, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
			must(e)
		}
		tmp := dest + "/" + tmpBase
		tmpRemoved := false
		// Once reserved, the durable record owns cleanup even on I/O failure.
		if part == nil {
			defer func() {
				if f != nil {
					_ = f.Close()
				}
				if !tmpRemoved {
					_ = bulk.Remove(tmp)
				}
			}()
		} else {
			_, e = f.Seek(part.n("pos"), io.SeekStart)
			must(e)
			_, e = src.Seek(part.n("pos"), io.SeekStart)
			must(e)
		}
		var reader io.Reader = src
		if allow < left {
			reader = io.LimitReader(src, allow)
		}
		copied, e := io.Copy(f, reader)
		must(e)
		if copied != allow {
			fail(500, "corrupt", "复制字节长度不一致")
		}
		must(f.Sync())
		if part != nil {
			pos := requireMigrationPartSize(part, f, tmpBase)
			if pos != part.n("pos")+allow {
				partConflict()
			}
			if allow < left {
				d.saveMigrationPart(part, pos)
				committedStep = true
				return
			}
		}
		_, e = f.Seek(0, 0)
		must(e)
		h := sha256.New()
		hashed, e := io.Copy(h, f)
		must(e)
		if hashed != b.n("size") || fmt.Sprintf("%x", h.Sum(nil)) != b.s("hash") {
			fail(500, "corrupt", "目标副本校验失败")
		}
		if part != nil {
			requireMigrationPartSize(part, f, tmpBase)
			d.finishMigrationPart(part)
		}
		must(f.Close())
		f = nil
		if hasReplica && !packedRepair {
			st, statErr := bulk.Lstat(dest + "/" + blob)
			if statErr == nil && !st.Mode().IsRegular() {
				fail(503, "integrity", "目标存储池路径已存在非普通文件，已保留原路径并拒绝覆盖")
			}
			existedBefore := statErr == nil
			must(bulk.Rename(tmp, dest+"/"+blob))
			tmpRemoved = true
			installedNew = !existedBefore
			syncJobPoolFn(dest)
		} else {
			renameErr := renameJobNoReplaceFn(dest, tmpBase, blob)
			if renameErr == nil {
				tmpRemoved = true
				installedNew = true
				syncJobPoolFn(dest)
			} else if errors.Is(renameErr, os.ErrExist) {
				if packedRepair {
					partConflict()
				}
				ex2, reg2, match2 := inspectLocalPoolBlob(dest, blob, b.s("hash"), b.n("size"))
				if !ex2 || !reg2 || !match2 {
					if ex2 && !reg2 {
						fail(503, "integrity", "目标存储池路径已存在非普通文件，已保留原路径并拒绝覆盖")
					}
					fail(503, "integrity", "目标存储池已存在校验不符的同名文件，已保留原文件并拒绝覆盖")
				}
				syncJobPoolFn(dest)
				if part != nil {
					if !removeMigrationPart(part) {
						partConflict()
					}
				} else if rmErr := removeJobTmpFn(tmp); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					must(rmErr)
				}
				tmpRemoved = true
				syncJobPoolFn(dest)
			} else if part == nil && isRenameNoReplaceUnsupported(renameErr) {
				// Compatibility fallback only when the kernel/filesystem explicitly lacks RENAME_NOREPLACE.
				if linkErr := linkJobBlobFn(tmp, dest+"/"+blob); linkErr == nil {
					installedNew = true
				} else if errors.Is(linkErr, os.ErrExist) {
					ex2, reg2, match2 := inspectLocalPoolBlob(dest, blob, b.s("hash"), b.n("size"))
					if !ex2 || !reg2 || !match2 {
						if ex2 && !reg2 {
							fail(503, "integrity", "目标存储池路径已存在非普通文件，已保留原路径并拒绝覆盖")
						}
						fail(503, "integrity", "目标存储池已存在校验不符的同名文件，已保留原文件并拒绝覆盖")
					}
				} else {
					must(linkErr)
				}
				syncJobPoolFn(dest)
				if rmErr := removeJobTmpFn(tmp); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					must(rmErr)
				}
				tmpRemoved = true
				syncJobPoolFn(dest)
			} else {
				if part != nil {
					checkMigrationSupport(renameErr, "无覆盖重命名")
				}
				must(renameErr)
			}
		}
	}
	if ev.driver == "local" {
		if !verifiedOnDest || packedRepair {
			d.rows("delete from pack_entries where pool=$1 and blob=$2", dest, blob)
			d.rows("delete from packed_staging where pool=$1 and blob=$2", dest, blob)
		}
		d.rows("delete from garbage where pool=$1 and object=$2", dest, blob)
	}
	if remoteMove {
		if !verifiedOnDest {
			if hasReplica {
				d.requeueReplica(dest, blob)
			} else {
				// The replica both accounts for the bytes and enqueues the transfer.
				d.rows("insert into replicas(blob,pool) values($1,$2)", blob, dest)
			}
			tr := d.one("select status from transfers where pool=$1 and object=$2", dest, blob)
			if tr.s("status") != "queued" {
				fail(409, "migration_receipt", remoteMigrationMissing)
			}
			d.waitMigrationReplica(j, b, tr)
			committedStep = true
			return
		}
		if d.one("select object from transfers where pool=$1 and object=$2 and status='done' for update", dest, blob) == nil {
			fail(409, "migration_receipt", remoteMigrationMissing)
		}
		if j.has("migrationScope") {
			d.rows(`update jobs set "migrationScope"="migrationScope"-'awaiting' where id=$1`, j.s("id"))
		} else {
			d.rows("delete from migration_pending where job=$1 and object=$2", j.s("id"), blob)
		}
	}
	if j.s("kind") == "migrate" {
		d.rows("delete from replicas where blob=$1 and pool=$2", blob, dest)
		d.rows(`insert into replicas(blob,pool,keep_until) values($1,$2,now()+interval '7 days')
			on conflict(blob,pool) do update set keep_until=greatest(coalesce(replicas.keep_until,excluded.keep_until),excluded.keep_until)`, blob, source)
		d.rows("delete from upload_routes where object=$1", blob)
		d.rows("update blobs set pool=$2 where id=$1", blob, dest)
		if hasReplica && !verifiedOnDest {
			d.requeueReplica(dest, blob)
		}
	} else {
		d.rows("insert into replicas(blob,pool) values($1,$2) on conflict(blob,pool) do nothing", blob, dest)
	}
	if j.b("tracked") {
		if d.one("insert into job_objects(job,object) values($1,$2) on conflict(job,object) do nothing returning object", j.s("id"), blob) != nil {
			if j.has("migrationScope") {
				require(d.one("delete from migration_pending where job=$1 and object=$2 and skip_reason is null returning object", j.s("id"), blob))
			}
			d.rows("update jobs set done=done+1,updated=now() where id=$1", j.s("id"))
		} else if j.has("migrationScope") {
			fail(409, "migration_scope", invalidMigrationScope)
		} else {
			d.rows("update jobs set updated=now() where id=$1", j.s("id"))
		}
	} else {
		d.rows("update jobs set done=done+1,updated=now() where id=$1", j.s("id"))
	}
	committedStep = true
}
