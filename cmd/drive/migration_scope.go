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
const migrationCandidates = `select b.*, refs.owner from blobs b
	join lateral (
		select min(f.owner) owner, max(v.created) newest
		from versions v join files f on f.id=v.file where v.blob=b.id
		having min(f.owner)=max(f.owner)
	) refs on true where b.pool=$1 and `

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
	const sameObject = " and b.id=$3 and refs.owner=$4 and b.size=$5 and b.hash=$6"
	args := []any{j.s("source"), value, item.s("object"), item.s("owner"), item.n("size"), item.s("hash")}
	if b := d.one(migrationCandidates+filter+sameObject, args...); b != nil {
		return b, true
	}

	// A failed match alone proves nothing. Purge can leave the blob row
	// behind until maintenance. Never infer deletion from a storage error.
	reason := ""
	if d.one(`select not exists(select from versions where blob=$1)
		and not exists(select from blobs where id=$1 and (pool<>$2 or size<>$3 or hash<>$4)) as unreferenced`,
		item.s("object"), j.s("source"), item.n("size"), item.s("hash")).b("unreferenced") {
		reason = "unreferenced"
	} else if scope.s("kind") == "before" && d.one(migrationCandidates+"refs.newest>=$2::timestamptz"+sameObject, args...) != nil {
		reason = "date_changed"
	} else {
		return stop()
	}
	require(d.one("update migration_pending set skip_reason=$3 where job=$1 and object=$2 and skip_reason is null returning object",
		job, item.s("object"), reason))
	d.rows("update jobs set updated=now() where id=$1", job)
	return nil, false
}
