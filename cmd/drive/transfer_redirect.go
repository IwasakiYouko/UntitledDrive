// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	_ "embed"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"syscall"
)

//go:embed migrations/transfer_redirect_001.sql
var transferRedirectMigration string

// While a redirect is pending the original blob already accounts for the
// source. After switching, keep charging uncertain writes until verified GC.
const redirectHeldSQL = `(select coalesce(sum(h.size),0) from transfer_holds h where h.pool=p.id
 and not exists(select from blobs b where b.id=h.object and b.pool=p.id)
 and not exists(select from replicas r where r.blob=h.object and r.pool=p.id))`
const redirectReservedSQL = `(select coalesce(sum(b.size),0) from upload_routes u join blobs b on b.id=u.object
 where u.target=p.id and u.stage<>u.target)`

func (d *db) recordUploadRoute(pid, obj, version string) {
	d.rows(`insert into upload_routes(object,version,stage,target)
		select $2,$3,id,id from pools where id=$1 and driver in ('s3','node','sftp','smb','nfs')`, pid, obj, version)
}

func transferTag(pool, obj, name, updated string) string {
	return digest(pool + "\x00" + obj + "\x00" + name + "\x00" + updated)
}

// Exclude imports, copies, migrations, replicas and ambiguous ownership.
// The POST runs under the regular write transaction and advisory lock.
const redirectSourceSQL = `from transfers t join upload_routes u on u.object=t.object and u.target=t.pool
		join blobs b on b.id=t.object and b.pool=u.stage
		join versions v on v.blob=b.id and v.id=u.version join files f on f.id=v.file
		join pools p on p.id=t.pool
		where t.status='failed' and f.deleted is null
		and p.driver in ('s3','node','sftp','smb','nfs') and p.status='active'
		and not exists(select from uploads where id=b.id)
		and not exists(select from replicas where blob=b.id)
		and not exists(select from job_objects where object=b.id)
		and not exists(select from versions x join files y on y.id=x.file where x.blob=b.id and y.owner<>f.owner)
		and not exists(select from jobs where kind in ('migrate','replicate') and status not in ('done','cancelled')
			and (source in (u.stage,t.pool) or target in (u.stage,t.pool)))`

func (d *db) redirectSource(pool, obj, tag string, lock bool) M {
	q := `select t.remote_name,t.updated,u.stage,b.size,b.hash,f.owner,p.endpoint_id,p.marker
		` + redirectSourceSQL + ` and t.pool=$1 and t.object=$2`
	if lock {
		q += " for update of t,u,b,v,f skip locked"
	}
	r := d.one(q, pool, obj)
	if r == nil || tag != transferTag(pool, obj, r.s("remote_name"), r.s("updated")) {
		fail(409, "transfer_changed", "转存状态或归属已变化，请刷新")
	}
	d.checkPool("default", false)
	d.checkPool(r.s("stage"), true)
	d.checkPool(pool, true)
	if !simple.MatchString(obj) || !simple.MatchString(r.s("remote_name")) {
		conflict()
	}
	return r
}

func (d *db) redirectChoices(src M, obj, requested string) map[string]*poolEval {
	rule := d.resolvePoolRule(src.s("owner"))
	_, _, pools := d.snapshotPools()
	blocked := map[string]bool{src.s("stage"): true}
	for _, r := range d.rows(`select pool from transfers where object=$1
		union select pool from garbage where object=$1
		union select pool from pack_entries where blob=$1
		union select pool from transfer_holds where object=$1
		union select source from jobs where kind in ('migrate','replicate') and status not in ('done','cancelled')
		union select target from jobs where kind in ('migrate','replicate') and status not in ('done','cancelled')`, obj) {
		blocked[r.s("pool")] = true
	}
	for pid, ev := range pools {
		if blocked[pid] || len(rule.primaryPoolIDs) > 0 && !slices.Contains(rule.primaryPoolIDs, pid) ||
			!slices.Contains([]string{"local", "s3", "sftp", "node", "nfs", "smb"}, ev.driver) ||
			!ev.healthyForWrite {
			delete(pools, pid)
			continue
		}
		// The S3 adapter issues a single PUT, without multipart support.
		if ev.driver == "s3" && src.n("size") > 5<<30 {
			if pid == requested {
				fail(507, "pool_file_too_large", "超过目标接口单文件上限")
			}
			delete(pools, pid)
			continue
		}
		// Reuse the already charged staging file. Only the destination
		// needs additional bytes, including shared filesystem reservations.
		if !ev.hasOwnLimit || ev.ownLimit < src.n("size") || ev.ownLimit <= 0 {
			if pid == requested {
				fail(507, "pool_no_single_fit", "目标池容量不足")
			}
			delete(pools, pid)
		}
	}
	return pools
}

func (c *request) redirectTargets() M {
	obj := c.q("objectId")
	src := c.redirectSource(c.q("poolId"), obj, c.q("transferTag"), false)
	choices := c.redirectChoices(src, obj, "")
	items := []M{}
	for _, pid := range slices.Sorted(maps.Keys(choices)) {
		ev := choices[pid]
		items = append(items, M{"id": pid, "name": ev.name, "driver": ev.driver})
	}
	return M{"items": items, "size": src.n("size")}
}

func (c *request) redirectTransfer() M {
	from, obj, to := c.data.s("poolId"), c.data.s("objectId"), c.data.s("targetId")
	if to == "" || to == from {
		bad()
	}
	src := c.redirectSource(from, obj, c.data.s("transferTag"), true)
	stage := src.s("stage")
	require(c.one("select id from users where id=$1 for update", src.s("owner")))
	c.rows("select id from pools where id in ($1,$2,$3) order by id for update", from, to, stage)
	ev := c.redirectChoices(src, obj, to)[to]
	if ev == nil {
		fail(409, "target_unavailable", "目标池超出规则范围、容量不足或当前不可用")
	}
	c.checkPool(to, true)
	st, err := bulk.Lstat(stage + "/" + obj)
	if err != nil || !st.Mode().IsRegular() || st.Size() != src.n("size") {
		fail(503, "upload_storage", "暂存内容不可用")
	}
	if _, _, valid := inspectLocalPoolBlob(stage, obj, src.s("hash"), src.n("size")); !valid {
		fail(503, "integrity", "原暂存内容校验失败")
	}
	// The old key remains independently attributable, even after another
	// redirect. Never let a pool-wide retry pick it up again.
	c.rows(`insert into transfer_holds(pool,object,remote_name,endpoint,marker,size,hash,target)
		values($1,$2,$3,$4,$5,$6,$7,$8)`, from, obj, src.s("remote_name"), src.s("endpoint_id"), src.s("marker"), src.n("size"), src.s("hash"), to)
	c.rows("update transfers set status='held',updated=now() where pool=$1 and object=$2", from, obj)
	status := "queued"
	if ev.driver == "local" {
		c.installRedirectLocal(stage, to, obj, src)
		c.rows("update blobs set pool=$2 where id=$1", obj, to)
		c.rows("delete from upload_routes where object=$1", obj)
		c.onCommit = append(c.onCommit, func() { c.releaseRedirect(stage, to, obj, "", "", st) })
		status = "done"
	} else {
		c.remote(to)
		if _, err := bulk.Lstat(to + "/" + obj); !errors.Is(err, os.ErrNotExist) {
			conflict()
		}
		c.rows("update upload_routes set target=$2 where object=$1", obj, to)
		c.rows("insert into transfers(pool,object,remote_name) values($1,$2,$3)", to, obj, id())
	}
	c.auditWith("transfer-redirect", obj, "success", M{"source": from, "target": to})
	return M{"poolId": from, "objectId": obj, "targetId": to, "status": status, "oldStatus": "held"}
}

// Publish only a fully synced, read-back verified file. A prior interrupted
// commit may have landed the exact object; never replace a different file.
func (c *request) installRedirectLocal(stage, to, obj string, src M) {
	n, sum := src.n("size"), src.s("hash")
	if exists, _, match := inspectLocalPoolBlob(to, obj, sum, n); exists {
		if !match {
			conflict()
		}
		syncPool(to)
		return
	}
	in, err := bulk.OpenFile(stage+"/"+obj, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	must(err)
	defer in.Close()
	tmp := id()
	out, err := bulk.OpenFile(to+"/"+tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	defer out.Close()
	published := false
	defer func() {
		if !published {
			_ = bulk.Remove(to + "/" + tmp)
		}
	}()
	written, err := io.Copy(out, io.LimitReader(in, n+1))
	must(err)
	must(out.Sync())
	must(out.Close())
	if _, _, ok := inspectLocalPoolBlob(to, tmp, sum, n); written != n || !ok {
		fail(503, "integrity", "目标回读校验失败")
	}
	c.checkPool(to, true)
	if err := renameNoReplaceInPool(to, tmp, obj); err != nil {
		if errors.Is(err, os.ErrExist) {
			conflict()
		}
		must(err)
	}
	published = true
	syncPool(to)
}

// Only the captured staging inode may be released, after the new primary
// and its verification receipt have committed. An uncertain identity is kept.
func (d *db) releaseRedirect(stage, to, obj, key, endpoint string, st os.FileInfo) {
	d.rows("begin")
	defer d.rows("rollback")
	if d.one(`select b.id from blobs b join transfer_holds h on h.object=b.id
		join pools p on p.id=h.pool join pools dest on dest.id=b.pool
		where b.id=$1 and b.pool=$2 and h.pool=$3 and p.status='active' and p.marker=h.marker
		and p.endpoint_id=h.endpoint and dest.status='active'
		and h.hash=b.hash and h.size=b.size
		and ((dest.driver='local' and $4='') or (dest.endpoint_id=$5 and exists(
			select from transfers where pool=b.pool and object=b.id and status='done' and remote_name=$4)))
		and not exists(select from remote_health where endpoint=dest.endpoint_id and halted)
		and not exists(select from replicas where pool=h.pool and blob=b.id)
		for update of b,h,p,dest`, obj, to, stage, key, endpoint) == nil || !d.poolWritableHealthy(stage) || !d.poolWritableHealthy(to) {
		return
	}
	if key != "" {
		if _, ok := d.tryRemote(to); !ok {
			return
		}
	}
	path := stage + "/" + obj
	if cur, err := bulk.Lstat(path); err == nil && os.SameFile(st, cur) {
		_ = bulk.Remove(path)
	}
}

// Explicitly verify the old key before handing it to the existing GC path.
// Unknown, missing or mismatched objects retain both their charge and hold.
func (c *request) reconcileTransfer() M {
	pid, obj := c.data.s("poolId"), c.data.s("objectId")
	if !c.data.b("confirm") {
		conflict()
	}
	h := c.one(`select h.*,t.updated from transfer_holds h join pools p on p.id=h.pool
		join transfers t on t.pool=h.pool and t.object=h.object and t.remote_name=h.remote_name
		where h.pool=$1 and h.object=$2 and t.status='held' and p.status='active'
		and p.marker=h.marker and p.endpoint_id=h.endpoint
		and not exists(select from remote_health where endpoint=h.endpoint and halted)
		and not exists(select from transfers other where other.pool=h.pool and other.remote_name=h.remote_name and other.object<>h.object)
		and not exists(select from upload_routes where object=h.object)
		and not exists(select from blobs where pool=h.pool and id=h.object)
		and not exists(select from replicas where pool=h.pool and blob=h.object)
		for update of h,t skip locked`, pid, obj)
	if h == nil || !simple.MatchString(h.s("remote_name")) || transferTag(pid, obj, h.s("remote_name"), h.s("updated")) != c.data.s("transferTag") {
		conflict()
	}
	c.checkPool(pid, true)
	p, _ := c.remote(pid)
	c.marker(p, pid)
	p.read(h.s("remote_name"), h.n("size"), h.s("hash"), io.Discard)
	c.rows("update transfers set status='done',updated=now() where pool=$1 and object=$2", pid, obj)
	c.rows("insert into garbage(pool,object) values($1,$2) on conflict do nothing", pid, obj)
	c.audit("transfer-reconcile", obj)
	return M{"poolId": pid, "objectId": obj, "status": "verified"}
}
