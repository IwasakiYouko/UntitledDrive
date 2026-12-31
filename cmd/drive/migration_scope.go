// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	_ "embed"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/jobs_002.sql
var migrationScopeMigration string

//go:embed migrations/jobs_003.sql
var migrationExpiryMigration string

//go:embed migrations/jobs_004.sql
var migrationReadbackMigration string

const invalidMigrationScope = "迁移范围已失效或对象归属已变化，请核对后重试或取消任务"

// Only the legacy whole-pool request carries a top-level targetId. An old
// server cannot accidentally accept a scoped request as a whole-pool move.
func migrationSelection(m M) (string, M) {
	if len(m) != 1 {
		bad()
	}
	if target, ok := m["targetId"].(string); ok {
		return target, nil
	}
	raw, ok := m["selection"].(map[string]any)
	target, targetOK := raw["targetId"].(string)
	value, valueOK := raw["value"].(string)
	kind, kindOK := raw["kind"].(string)
	if !ok || !targetOK || !kindOK || !valueOK || value == "" || strings.TrimSpace(value) != value || strings.ContainsRune(value, 0) {
		bad()
	}
	s := M{"kind": kind, "value": value}
	if kind == "before" {
		if len(raw) != 4 {
			bad()
		}
		zone := validateTimezonePref(raw["timezone"])
		if zone == "auto" {
			bad()
		}
		loc, err := time.LoadLocation(zone)
		must(err)
		date, err := time.ParseInLocation(time.DateOnly, value, loc)
		if err != nil || date.UTC().Year() < 1 || date.Format(time.DateOnly+" 15:04") != value+" 00:00" {
			bad()
		}
		s["timezone"] = zone
		s["cutoff"] = date.UTC().Format(time.RFC3339)
	} else {
		if len(raw) != 3 {
			bad()
		}
		switch kind {
		case "user", "group":
		case "larger":
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n < 0 || strconv.FormatInt(n, 10) != value {
				bad()
			}
		default:
			bad()
		}
	}
	return target, s
}

// One candidate per immutable blob. All live version references (including
// historical and trash entries) must agree on owner and meet the date bound.
const migrationOwners = `lateral (
		select min(f.owner) owner, max(v.created) newest
		from versions v join files f on f.id=v.file where v.blob=b.id
		having min(f.owner)=max(f.owner)
	) refs on true`

const migrationCandidates = `select b.*, refs.owner from blobs b join ` + migrationOwners + ` where b.pool=$1 and `

const sameMigrationObject = " and b.id=$3 and refs.owner=$4 and b.size=$5 and b.hash=$6"

func migrationFilter(scope M) (string, string) {
	switch scope.s("kind") {
	case "user":
		return "refs.owner=$2", scope.s("value")
	case "group":
		return "exists(select from user_group_members gm where gm.uid=refs.owner and gm.group_id=$2)", scope.s("value")
	case "before":
		return "refs.newest<$2::timestamptz", scope.s("cutoff")
	case "larger":
		return "b.size>$2::bigint", scope.s("value")
	default:
		return "", ""
	}
}

// Only an unfiltered database view can establish that all references are gone
// or have a single owner. Query errors propagate and roll back the transaction.
func (d *db) migrationRefsVisible() bool {
	return d.one(`select not (row_security_active('drive.versions') or row_security_active('drive.files')
		or row_security_active('drive.blobs')) as visible`).b("visible")
}

func (d *db) queueScopedMigration(source, target string, scope M, requireReplicas bool) M {
	filter, value := migrationFilter(scope)
	if filter == "" || value == "" {
		bad()
	}
	if !d.migrationRefsVisible() {
		deny()
	}
	job := id()
	d.rows(`insert into jobs(id,kind,source,target,tracked,"migrationScope")
		values($1,'migrate',$2,$3,true,$4::jsonb)`, job, source, target, jsonStr(scope))
	d.rows(`insert into migration_pending(job,object,owner,size,hash)
		select $3,id,owner,size,hash from (`+migrationCandidates+filter+`) eligible`, source, value, job)
	count := d.one("select count(*) n from migration_pending where job=$1", job).n("n")
	if count == 0 {
		fail(409, "migration_empty", "迁移范围内没有符合条件的对象，请核对范围")
	}
	if requireReplicas && d.one(`select 1 from migration_pending p where p.job=$1
		and not exists(select from replicas r where r.blob=p.object and r.pool=$2) limit 1`, job, target) != nil {
		fail(507, "capacity", "目标存储池可用空间不足")
	}
	scope["count"] = count
	return d.enrichJob(d.one(`update jobs set "migrationScope"=$2::jsonb where id=$1 returning *`, job, jsonStr(scope)))
}

// Estimate only on an explicit target refresh. Use the same selection parser
// as submission, and never broaden a malformed selection to the whole pool.
func (c *request) migrationPreview(items []M) M {
	source, target := c.q("estimateSource"), c.q("estimateTarget")
	if source == "" || target == "" || source == target {
		return nil
	}
	var remote bool
	for _, item := range items {
		if item.s("id") == target {
			remote = remoteMigrationDriver(item.s("driver"))
		}
	}
	if !remote || !c.migrationRefsVisible() || !c.one(`select not (row_security_active('drive.replicas')
		or row_security_active('drive.transfers') or row_security_active('drive.user_group_members')) as visible`).b("visible") {
		return nil
	}
	q := c.r.URL.Query()
	for _, k := range []string{"estimateSource", "estimateTarget", "kind", "value", "timezone"} {
		if len(q[k]) > 1 {
			bad()
		}
	}
	preview := M{"source": source, "target": target}
	if c.q("kind") == "all" {
		if q.Has("value") || q.Has("timezone") {
			bad()
		}
		return preview
	}
	raw := map[string]any{"targetId": target, "kind": c.q("kind"), "value": c.q("value")}
	if q.Has("timezone") {
		raw["timezone"] = c.q("timezone")
	}
	_, scope := migrationSelection(M{"selection": raw})
	preview["scope"] = scope
	return preview
}

// Fold the preview into the existing primary-object count. LEFT joins retain
// every primary for the retirement check, even if it is outside the selection.
func previewVolumeSQL(source string, preview M) (string, []any) {
	args := []any{source}
	owners, match := "", "exists(select from versions where blob=b.id)"
	if scope, ok := preview["scope"].(M); ok {
		filter, value := migrationFilter(scope)
		owners, match = " left join "+migrationOwners, "refs.owner is not null and "+filter
		args = append(args, value)
	}
	args = append(args, preview.s("target"))
	target := "$" + strconv.Itoa(len(args))
	return `select count(*) blobs, count(*) filter(where selected) matched,
		coalesce(sum(size) filter(where selected and fresh),0) writes,
		coalesce(sum(size) filter(where selected and reusable),0) reusable,
		count(*) filter(where selected and not (fresh or reusable)) uncertain
		from (select b.size, (` + match + `) selected,
			r.blob is null and t.object is null as fresh,
			r.blob is not null and (r.keep_until is null or r.keep_until>now())
				and t.status is not distinct from 'done' as reusable
			from blobs b` + owners + `
			left join replicas r on r.blob=b.id and r.pool=` + target + `
			left join transfers t on t.object=b.id and t.pool=` + target + `
			where b.pool=$1) candidates`, args
}

// Skip history outlives the job. Keep an uncollected key as a GC guard
// until the exact transfer is collected, regardless of which event came first.
const retireSkippedExpirySQL = `delete from migration_expiries e using migration_pending m
	where e.job=m.job and e.object=m.object and m.skip_reason is not null and e.collected`

// Each tick either returns a candidate (nil when exhausted), or records a
// skip/failure and yields. Only successful switches enter job_objects.
func (d *db) nextScopedMigration(j M) (M, bool) {
	job := j.s("id")
	stop := func() (M, bool) {
		d.rows("update jobs set status='failed',error=$2,updated=now() where id=$1", job, invalidMigrationScope)
		return nil, false
	}
	raw, ok := j["migrationScope"].(map[string]any)
	scope := M(raw)
	filter, value := migrationFilter(scope)
	if !ok || !j.b("tracked") || filter == "" || value == "" || scope.n("count") <= 0 || !d.migrationRefsVisible() {
		return stop()
	}
	item := d.one("select * from migration_pending where job=$1 and skip_reason is null order by object limit 1", job)
	if item == nil {
		skipped := d.one("select count(*) n from migration_pending where job=$1 and skip_reason is not null", job)
		if j.n("done")+skipped.n("n") != scope.n("count") {
			return stop()
		}
		return nil, true
	}
	if j.n("done") >= scope.n("count") {
		return stop()
	}
	args := []any{j.s("source"), value, item.s("object"), item.s("owner"), item.n("size"), item.s("hash")}
	if b := d.one(migrationCandidates+filter+sameMigrationObject, args...); b != nil {
		return b, true
	}

	// A failed match alone proves nothing. Purge can leave the blob row
	// behind until maintenance. Never infer deletion from a storage error.
	reason := ""
	if d.one(`select not exists(select from versions where blob=$1)
		and not exists(select from blobs where id=$1 and (pool<>$2 or size<>$3 or hash<>$4)) as unreferenced`,
		item.s("object"), j.s("source"), item.n("size"), item.s("hash")).b("unreferenced") {
		reason = "unreferenced"
	} else if scope.s("kind") == "before" && d.one(migrationCandidates+"refs.newest>=$2::timestamptz"+sameMigrationObject, args...) != nil {
		reason = "date_changed"
	} else {
		return stop()
	}
	require(d.one("update migration_pending set skip_reason=$3 where job=$1 and object=$2 and skip_reason is null returning object",
		job, item.s("object"), reason))
	d.rows(retireSkippedExpirySQL+" and e.job=$1 and e.object=$2", job, item.s("object"))
	d.rows(`update jobs set "migrationScope"="migrationScope"-'awaiting',updated=now() where id=$1`, job)
	return nil, false
}

// Moves to these drivers use the two-step handoff. The transfer
// worker verifies the replica outside the migration transaction.
func remoteMigrationDriver(driver string) bool {
	switch driver {
	case "s3", "sftp", "node", "smb", "nfs":
		return true
	}
	return false
}

const remoteMigrationFailed = "迁移的远端传输失败，源位置未切换，请检查目标后重试任务"
const remoteMigrationMismatch = "迁移的远端副本回读校验失败，源位置未切换，请检查目标后重试任务"
const remoteMigrationMissing = "迁移缺少有效的远端传输记录，源位置未切换"

const remoteMigrationCleanup = "任务停止时目标池的旧副本尚未回收，源位置未切换，请待回收后重试任务"
const remoteMigrationBackup = "任务停止时备份保留期尚未结束，目标池的旧副本尚未回收，源位置未切换，请待回收后重试任务"

// A new job cannot consume a skipped job's expiry. Explain the failure only
// when that exact transfer is still queued for collection, without adopting it.
func (d *db) skippedReplicaFailure(j M, blob, key string) string {
	wait := d.one(`select isfinite(g.eligible) and g.eligible>clock_timestamp() as deferred
		from migration_expiries e
		join jobs prior on prior.id=e.job and prior.target=e.pool and prior.source=$4
		join migration_pending m on m.job=e.job and m.object=e.object and m.skip_reason='date_changed'
		join blobs b on b.id=m.object and b.pool=prior.source and b.size=m.size and b.hash=m.hash
		join `+migrationOwners+`
		join garbage g on g.pool=e.pool and g.object=e.object
		join transfers t on t.pool=e.pool and t.object=e.object and t.remote_name=e.remote_name
		where e.pool=$1 and e.object=$2 and e.remote_name=$3 and e.remote_name<>'' and not e.collected
		and prior.kind='migrate' and prior.status in ('done','cancelled') and prior."migrationScope"->>'kind'='before'
		and refs.owner=m.owner and t.status in ('queued','failed','done')
		and not (row_security_active('drive.replicas') or row_security_active('drive.migration_expiries')
			or row_security_active('drive.transfer_holds') or row_security_active('drive.uploads'))
		and not exists(select from replicas where pool=e.pool and blob=e.object)
		and not exists(select from uploads where pool=e.pool and id=e.object)
		and not exists(select from transfer_holds where pool=e.pool and object=e.object)
		and not exists(select from migration_expiries x where x.pool=e.pool and x.object=e.object
			and x.job<>e.job)`, j.s("target"), blob, key, j.s("source"))
	if wait == nil {
		return remoteMigrationMissing
	}
	if wait.b("deferred") {
		return remoteMigrationBackup
	}
	return remoteMigrationCleanup
}

func (d *db) wholeMigrationDriver(j M) string {
	if j.s("kind") != "migrate" || j.has("migrationScope") {
		return ""
	}
	return d.one("select driver from pools where id=$1", j.s("target")).s("driver")
}

func (d *db) wholeRemoteMigration(j M) bool {
	return remoteMigrationDriver(d.wholeMigrationDriver(j))
}

// A retained replica can keep a purged blob alive. Count all versions,
// including history and trash, in both the live scan and its remaining work.
const wholeMigrationLive = " and exists(select from versions v where v.blob=b.id)"

// Whole-pool jobs have no owner filter or fixed manifest. Pin just the
// in-flight object across ticks, even if a lower ID arrives on the source.
func (d *db) wholeMigrationWait(j M) (M, bool) {
	if !d.migrationRefsVisible() || !d.one("select not row_security_active('drive.migration_pending') as visible").b("visible") {
		return nil, false
	}
	return d.one(`select m.object,b.*,b.size=m.size and b.hash=m.hash as matches,
		not exists(select from versions v where v.blob=m.object) as unreferenced
		from migration_pending m left join blobs b on b.id=m.object where m.job=$1`, j.s("id")), true
}

// Called inside run_job_step after the live source or original manifest was
// revalidated. Consume proof in the same savepoint as the replacement write:
// a capacity or staging failure must leave the next retry possible.
func (d *db) restageExpiredReplica(j M, blob string, tr M) bool {
	args := []any{j.s("target"), blob, j.s("id")}
	if tr != nil && d.one(`select e.job from migration_expiries e
		join garbage g on g.pool=e.pool and g.object=e.object
		join transfers t on t.pool=e.pool and t.object=e.object and t.remote_name=e.remote_name
		where e.pool=$1 and e.object=$2 and e.job=$3 and not e.collected`, args...) != nil {
		// Expiration precedes GC. Yield without accepting even a late done receipt.
		d.rows("update jobs set updated=now() where id=$1", j.s("id"))
		return false
	}
	if tr != nil || d.one(`delete from migration_expiries e
		where e.pool=$1 and e.object=$2 and e.job=$3 and e.collected
		and not (row_security_active('drive.replicas') or row_security_active('drive.transfers')
			or row_security_active('drive.garbage'))
		and not exists(select from garbage where pool=$1 and object=$2)
		returning job`, args...) == nil {
		fail(409, "migration_receipt", remoteMigrationMissing)
	}
	return true
}

// A ready local staging file is not a remote receipt.
func (d *db) waitMigrationReplica(j, b, transfer M) {
	blob := b.s("id")
	state, reason := "queued", ""
	switch transfer.s("status") {
	case "queued":
	case "failed":
		state, reason = "failed", remoteMigrationFailed
		if transfer.b("readback_mismatch") {
			reason = remoteMigrationMismatch
		}
	default:
		fail(409, "migration_receipt", remoteMigrationMissing)
	}
	if !j.has("migrationScope") {
		d.rows(`insert into migration_pending(job,object,owner,size,hash) values($1,$2,'',$3,$4)
			on conflict(job,object) do nothing`, j.s("id"), blob, b.n("size"), b.s("hash"))
		d.rows("update jobs set status=$2,error=$3,updated=now() where id=$1", j.s("id"), state, reason)
		return
	}
	d.rows(`update jobs set "migrationScope"="migrationScope"||jsonb_build_object('awaiting',$2::text),
		status=$3,error=$4,updated=now() where id=$1`, j.s("id"), blob, state, reason)
}

// Retry the failed replica only if it still belongs to this job and still
// qualifies. Never use pool-wide retry or resume a suspended endpoint here.
func (d *db) retryMigrationReplica(j M) {
	raw, _ := j["migrationScope"].(map[string]any)
	scope := M(raw)
	obj, target := scope.s("awaiting"), j.s("target")
	if !j.has("migrationScope") {
		wait, visible := d.wholeMigrationWait(j)
		if !visible {
			return
		}
		if wait == nil {
			d.retrySwitchedTransfers(j)
			return
		}
		if wait.s("pool") != j.s("source") || !wait.b("matches") || wait.b("unreferenced") {
			return
		}
		obj = wait.s("object")
	}
	if obj == "" {
		return
	}
	item := d.one(`select m.* from migration_pending m join replicas r on r.blob=m.object and r.pool=$3
		join transfers t on t.pool=r.pool and t.object=r.blob join pools p on p.id=r.pool
		where m.job=$1 and m.object=$2 and m.skip_reason is null and t.status='failed'
		and p.status='active' and not exists(select from remote_health where endpoint=p.endpoint_id and halted)
		for update of t`, j.s("id"), obj, target)
	if item == nil {
		return
	}
	if j.has("migrationScope") {
		filter, value := migrationFilter(scope)
		if filter == "" || value == "" || !d.migrationRefsVisible() ||
			d.one(migrationCandidates+filter+sameMigrationObject, j.s("source"), value, obj, item.s("owner"), item.n("size"), item.s("hash")) == nil {
			// Let nextScopedMigration apply its existing skip/stop rules.
			return
		}
	}
	d.checkPool(target, true)
	if p, ok := d.remote(target); ok && remoteMigrationDriver(p.Driver) {
		d.requeueReplica(target, obj)
	}
}

// Older workers could switch before upload. Retry only proven members of
// this job, without redoing the switch or guessing from a legacy pool pair.
func (d *db) retrySwitchedTransfers(j M) {
	if !j.b("tracked") || j.n("done") == 0 {
		return
	}
	target := j.s("target")
	items := d.rows(`select t.object from job_objects jo
		join blobs b on b.id=jo.object and b.pool=$2
		join replicas r on r.blob=b.id and r.pool=$3
		join transfers t on t.pool=b.pool and t.object=b.id
		join pools p on p.id=t.pool
		where jo.job=$1 and t.status='failed' and p.status='active'
		and not exists(select from remote_health where endpoint=p.endpoint_id and halted)
		and not exists(select from upload_routes where object=t.object)
		and not exists(select from live_redirect_claims where object=t.object)
		for update of t`, j.s("id"), target, j.s("source"))
	if len(items) == 0 {
		return
	}
	d.checkPool(target, true)
	d.remote(target)
	for _, item := range items {
		d.requeueReplica(target, item.s("object"))
	}
}
