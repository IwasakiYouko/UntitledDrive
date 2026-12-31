// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"syscall"
)

//go:embed migrations/transfer_redirect_001.sql
var transferRedirectMigration string

//go:embed migrations/transfer_redirect_002.sql
var redirectClaimMigration string

const claimBytesSQL = `(select coalesce(sum(bytes),0) from live_redirect_claims where target=p.id)`

// While a redirect is pending the original blob already accounts for the
// source. After switching, keep charging uncertain writes until verified GC.
const redirectHeldSQL = `(select coalesce(sum(h.size),0) from transfer_holds h where h.pool=p.id
 and not exists(select from blobs b where b.id=h.object and b.pool=p.id)
 and not exists(select from replicas r where r.blob=h.object and r.pool=p.id))`
const redirectReservedSQL = `(` + claimBytesSQL + ` + (select coalesce(sum(b.size),0) from upload_routes u join blobs b on b.id=u.object
 where u.target=p.id and u.stage<>u.target))`

func (d *db) recordUploadRoute(pid, obj, version string) {
	if d.one(`insert into upload_routes(object,version,stage,target)
		select $2,$3,id,id from pools where id=$1 and driver in ('s3','node','sftp','smb','nfs') returning object`, pid, obj, version) != nil {
		d.recordUnissued(pid, obj)
	}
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
		and not exists(select from live_redirect_claims where object=t.object)
		and p.driver in ('s3','node','sftp','smb','nfs') and p.status='active'
		and not exists(select from uploads where id=b.id)
		and not exists(select from replicas where blob=b.id)
		and not exists(select from job_objects where object=b.id)
		and not exists(select from versions x join files y on y.id=x.file where x.blob=b.id and y.owner<>f.owner)
		and not exists(select from jobs where kind in ('migrate','replicate') and status not in ('done','cancelled')
			and (source in (u.stage,t.pool) or target in (u.stage,t.pool)))`

func (d *db) redirectSource(pool, obj, tag string, lock bool) M {
	q := `select t.remote_name,t.updated,u.stage,u.version,v.file,b.size,b.hash,f.owner,p.endpoint_id,p.marker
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
		needed := src.n("size")
		// A verified local temporary file is already reflected in statfs.
		if pid == requested && src.b("materialized") && ev.driver == "local" {
			if ev.hasOwnLimit && ev.ownLimit >= 0 && (ev.budget == 0 || ev.budget-ev.used-ev.deadBytes-ev.reserved >= needed) {
				continue
			}
			fail(507, "pool_no_single_fit", "目标池容量不足")
		}
		if !ev.hasOwnLimit || ev.ownLimit < needed || ev.ownLimit <= 0 {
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

// A dedicated connection lives for exactly one request or worker tick.
// Never leave its transaction or the global writer lock open during I/O.
func (d *db) startRedirectIO(obj, target string, n int64) string {
	token := id()
	d.rows(`delete from redirect_claims where object=$1 and not exists
		(select from live_redirect_claims where object=$1)`, obj)
	if d.one(`insert into redirect_claims(object,token,target,bytes,backend,started)
		select $1,$2,$3,$4,pid,backend_start from pg_stat_activity where pid=pg_backend_pid()
		on conflict do nothing returning token`, obj, token, target, n) == nil {
		conflict()
	}
	if outcome, _ := d.commitExplicit(); outcome != txCommitConfirmed {
		fail(503, "commit_uncertain", "无法确认改投占位")
	}
	return token
}

func (d *db) finishRedirectIO(obj, token string) {
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	if d.one("delete from redirect_claims where object=$1 and token=$2 and backend=pg_backend_pid() returning token", obj, token) == nil {
		conflict()
	}
}

func (c *request) resumeRedirect(obj, token string) {
	c.finishRedirectIO(obj, token)
	uid, sid := c.uid, c.sid
	c.session()
	if c.uid != uid || c.sid != sid || c.isTotpSetupRestricted() {
		deny()
	}
	c.super()
	must(c.r.Context().Err())
}

func (c *request) redirectPlan(from, obj, to string, materialized bool) (M, *poolEval) {
	src := c.redirectSource(from, obj, c.data.s("transferTag"), true)
	require(c.one("select id from users where id=$1 for update", src.s("owner")))
	c.rows("select id from pools where id in ($1,$2,$3) order by id for update", from, to, src.s("stage"))
	src["materialized"] = materialized
	ev := c.redirectChoices(src, obj, to)[to]
	if ev == nil {
		fail(409, "target_unavailable", "目标池超出规则范围、容量不足或当前不可用")
	}
	c.checkPool(to, true)
	dest := require(c.one("select marker,endpoint_id from pools where id=$1", to))
	src["destMarker"], src["destEndpoint"] = dest.s("marker"), dest.s("endpoint_id")
	return src, ev
}

func (c *request) redirectTransfer() M {
	from, obj, to := c.data.s("poolId"), c.data.s("objectId"), c.data.s("targetId")
	if to == "" || to == from {
		bad()
	}
	src, ev := c.redirectPlan(from, obj, to, false)
	stage := src.s("stage")
	st, err := bulk.Lstat(stage + "/" + obj)
	if err != nil || !st.Mode().IsRegular() || st.Size() != src.n("size") {
		fail(503, "upload_storage", "暂存内容不可用")
	}
	token := c.startRedirectIO(obj, to, src.n("size"))
	if _, _, valid := inspectLocalPoolBlob(stage, obj, src.s("hash"), src.n("size")); !valid {
		fail(503, "integrity", "原暂存内容校验失败")
	}
	var publish func()
	if ev.driver == "local" {
		publish = c.prepareRedirectLocal(stage, to, obj, src, token, st)
	}
	c.resumeRedirect(obj, token)
	fresh, dest := c.redirectPlan(from, obj, to, publish != nil)
	delete(src, "materialized")
	delete(fresh, "materialized")
	if !maps.Equal(src, fresh) || ev.driver != dest.driver {
		conflict()
	}
	cur, err := bulk.Lstat(stage + "/" + obj)
	if err != nil || !sameRedirectFile(st, cur) {
		conflict()
	}
	c.rememberStage(stage, obj, st)
	// The old key remains independently attributable, even after another
	// redirect. Never let a pool-wide retry pick it up again.
	c.rows(`insert into transfer_holds(pool,object,remote_name,endpoint,marker,size,hash,target)
		values($1,$2,$3,$4,$5,$6,$7,$8)`, from, obj, src.s("remote_name"), src.s("endpoint_id"), src.s("marker"), src.n("size"), src.s("hash"), to)
	c.rows(`update transfer_unissued x set next_pool=p.id,next_marker=p.marker,next_endpoint=p.endpoint_id
		from pools p where x.pool=$1 and x.object=$2 and p.id=$3`, from, obj, to)
	c.rows("update transfers set status='held',updated=now() where pool=$1 and object=$2", from, obj)
	status := "queued"
	if ev.driver == "local" {
		publish()
		c.rows("update blobs set pool=$2 where id=$1", obj, to)
		c.sealStage(obj, to, "")
		c.rows("delete from upload_routes where object=$1", obj)
		c.onCommit = append(c.onCommit, func() { c.releaseStage(obj) })
		status = "done"
	} else {
		c.remote(to)
		if _, err := bulk.Lstat(to + "/" + obj); !errors.Is(err, os.ErrNotExist) {
			conflict()
		}
		c.rows("update upload_routes set target=$2 where object=$1", obj, to)
		c.rows("insert into transfers(pool,object,remote_name) values($1,$2,$3)", to, obj, id())
		c.recordUnissued(to, obj)
	}
	c.auditWith("transfer-redirect", obj, "success", M{"source": from, "target": to})
	return M{"poolId": from, "objectId": obj, "targetId": to, "status": status, "oldStatus": "held"}
}

var copyRedirect = io.Copy

// Only publish a synced, read-back verified file. A prior interrupted
// commit may have landed this object. Never replace a different file.
func (c *request) prepareRedirectLocal(stage, to, obj string, src M, token string, original os.FileInfo) func() {
	n, sum := src.n("size"), src.s("hash")
	st0, statErr := bulk.Lstat(to + "/" + obj)
	if exists, _, match := inspectLocalPoolBlob(to, obj, sum, n); exists {
		if !match || statErr != nil {
			conflict()
		}
		syncPool(to)
		return func() {
			if cur, err := bulk.Lstat(to + "/" + obj); err != nil || !sameRedirectFile(st0, cur) {
				conflict()
			}
		}
	}
	in, err := bulk.OpenFile(stage+"/"+obj, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	must(err)
	defer in.Close()
	tmp := id()
	out, err := bulk.OpenFile(to+"/"+tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	defer out.Close()
	created, err := out.Stat()
	must(err)
	published := false
	c.onExit = append(c.onExit, func() {
		if published {
			return
		}
		if cur, err := bulk.Lstat(to + "/" + tmp); err == nil && os.SameFile(created, cur) {
			_ = bulk.Remove(to + "/" + tmp)
		}
	})
	written, err := copyRedirect(out, io.LimitReader(in, n+1))
	must(err)
	must(out.Sync())
	st, err := out.Stat()
	must(err)
	must(out.Close())
	// Pin the verified inode through onExit so a removed file's inode
	// number cannot be recycled for a replacement at either path.
	pin, err := bulk.OpenFile(to+"/"+tmp, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	must(err)
	c.onExit = append(c.onExit, func() { _ = pin.Close() })
	pinned, err := pin.Stat()
	must(err)
	if !sameRedirectFile(st, pinned) {
		conflict()
	}
	if _, _, ok := inspectLocalPoolBlob(to, tmp, sum, n); written != n || !ok {
		fail(503, "integrity", "目标回读校验失败")
	}
	return func() {
		if cur, err := bulk.Lstat(to + "/" + tmp); err != nil || !sameRedirectFile(st, cur) {
			conflict()
		}
		if err := renameNoReplaceInPool(to, tmp, obj); err != nil {
			if errors.Is(err, os.ErrExist) {
				conflict()
			}
			must(err)
		}
		published = true
		// Rename updates ctime. Capture the published identity only for the
		// inode we created, never for a matching file found on entry.
		landed, err := pin.Stat()
		must(err)
		before, _ := redirectIdentity(st)
		after, _ := redirectIdentity(landed)
		cur, err := bulk.Lstat(to + "/" + obj)
		if err != nil || before != after || !sameRedirectFile(landed, cur) {
			conflict()
		}
		committed := false
		c.onCommit = append(c.onCommit, func() { committed = true })
		c.onExit = append(c.onExit, func() {
			if !committed {
				compensateLocalRedirect(c.data.s("poolId"), to, obj, token, src, original, landed)
			}
		})
		syncPool(to)
	}
}

// serve closes the request connection before onExit. Reacquire the writer
// lock on a fresh connection, including when the COMMIT reply was lost.
// finishRedirectIO consumes this exact claim in the switching transaction.
// Only its continued existence proves rollback. Missing evidence is a no-op.
func compensateLocalRedirect(from, to, obj, token string, src M, original, landed os.FileInfo) {
	defer func() { _ = recover() }() // If finality cannot be established, retain both files.
	d := connect()
	defer d.close()
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	if d.one(`delete from redirect_claims where object=$1 and token=$2 and target=$3
		returning object`, obj, token, to) == nil {
		return
	}
	tag := transferTag(from, obj, src.s("remote_name"), src.s("updated"))
	current := d.redirectSource(from, obj, tag, true)
	dest := d.one(`select p.marker,p.endpoint_id from pools p
		where p.id=$1 and p.marker=$2 and p.driver='local' and p.status='active'
		and not exists(select from blobs where pool=p.id and id=$3)
		and not exists(select from replicas where pool=p.id and blob=$3)
		and not exists(select from uploads where pool=p.id and id=$3)
		and not exists(select from upload_routes where target=p.id and object=$3)
		and not exists(select from transfers where pool=p.id and object=$3)
		and not exists(select from transfer_holds where pool=p.id and object=$3)
		and not exists(select from redirect_staging where (pool=p.id or dest=p.id) and object=$3)
		and not exists(select from pack_entries where pool=p.id and blob=$3)
		and not exists(select from packed_staging where pool=p.id and blob=$3)
		and not exists(select from garbage where pool=p.id and object=$3)
		and not exists(select from jobs where kind in ('migrate','replicate') and status not in ('done','cancelled')
			and (source=p.id or target=p.id)) for update of p skip locked`, to, src.s("destMarker"), obj)
	if dest == nil {
		return
	}
	current["destMarker"], current["destEndpoint"] = dest.s("marker"), dest.s("endpoint_id")
	if !maps.Equal(current, src) {
		return
	}
	d.checkPool(to, true)
	stage, err := bulk.Lstat(src.s("stage") + "/" + obj)
	if err != nil || !sameRedirectFile(original, stage) {
		return
	}
	cur, err := bulk.Lstat(to + "/" + obj)
	if err != nil || !sameRedirectFile(landed, cur) {
		return
	}
	// Never unlink the public path. A replacement racing the rename must
	// be restored without overwriting any newer entry.
	tmp := id()
	must(renameNoReplaceInPool(to, obj, tmp))
	moved, err := bulk.Lstat(to + "/" + tmp)
	if err != nil || !os.SameFile(landed, moved) {
		_ = renameNoReplaceInPool(to, tmp, obj)
		return
	}
	if err := bulk.Remove(to + "/" + tmp); err != nil {
		_ = renameNoReplaceInPool(to, tmp, obj)
		return
	}
	d.rows("commit")
	syncPool(to)
}

// Save both the inode and its change time to reject inode reuse. The
// private rename lets us verify the moved entry again before unlinking it.
func redirectIdentity(st os.FileInfo) (string, string) {
	s := st.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d:%d:%d", s.Dev, s.Ino, st.Size(), st.ModTime().UnixNano()), fmt.Sprint(s.Ctim)
}

func sameRedirectFile(a, b os.FileInfo) bool {
	ak, ac := redirectIdentity(a)
	bk, bc := redirectIdentity(b)
	return a.Mode().IsRegular() && b.Mode().IsRegular() && ak == bk && ac == bc
}

func (d *db) rememberStage(stage, obj string, st os.FileInfo) {
	key, changed := redirectIdentity(st)
	if d.one(`insert into redirect_staging as s(object,pool,marker,endpoint,identity_key,changed,quarantine)
		select $1,id,marker,endpoint_id,$3,$4,$5 from pools where id=$2
		on conflict(object) do update set changed=excluded.changed
		where s.pool=excluded.pool and s.marker=excluded.marker and s.endpoint=excluded.endpoint
		and s.identity_key=excluded.identity_key and s.changed=excluded.changed returning object`,
		obj, stage, key, changed, id()) == nil {
		conflict()
	}
}

func (d *db) sealStage(obj, dest, key string) {
	require(d.one(`update redirect_staging s set dest=p.id,dest_marker=p.marker,dest_endpoint=p.endpoint_id,dest_key=$3
		from pools p where s.object=$1 and p.id=$2 returning s.object`, obj, dest, key))
}

// Called after the switch commits, or by maintenance after a committed
// purge. Never derive local deletion authority from a remote hold alone.
func (d *db) releaseStage(obj string) {
	d.rows("begin")
	defer func() {
		if recover() != nil {
			d.rollbackExplicit()
		}
	}()
	d.rows("select pg_advisory_xact_lock(915277)")
	r := d.one(`select s.* from redirect_staging s join pools p on p.id=s.pool
		where s.object=$1 and p.marker=s.marker and p.endpoint_id=s.endpoint and p.status='active'
		and not exists(select from live_redirect_claims where object=s.object)
		and not exists(select from upload_routes where object=s.object)
		and not exists(select from uploads where id=s.object)
		and not exists(select from replicas where blob=s.object and pool=s.pool)
		and not exists(select from transfers where pool=s.pool and object=s.object and status in ('queued','failed'))
		and not exists(select from blobs b join pools dest on dest.id=b.pool where b.id=s.object and
			(b.pool=s.pool or dest.status<>'active' or b.pool is distinct from s.dest
			or dest.marker is distinct from s.dest_marker or dest.endpoint_id is distinct from s.dest_endpoint
			or (dest.driver<>'local' and
			(not exists(select from transfers t where t.pool=b.pool and t.object=b.id and t.status='done' and t.remote_name=s.dest_key)
			or exists(select from remote_health where endpoint=dest.endpoint_id and halted)))))
		and not exists(select from garbage g where g.pool=s.pool and g.object=s.object and eligible>now())
		for update of s,p skip locked`, obj)
	if r == nil {
		d.rows("rollback")
		return
	}
	pid, tmp := r.s("pool"), r.s("quarantine")
	d.checkPool(pid, true)
	if b := d.one("select pool from blobs where id=$1 for update", obj); b != nil {
		d.checkPool(b.s("pool"), true)
		d.remote(b.s("pool"))
	}
	if !simple.MatchString(obj) || !simple.MatchString(tmp) {
		conflict()
	}
	path, moved := pid+"/"+obj, pid+"/"+tmp
	cur, err := bulk.Lstat(moved)
	if errors.Is(err, os.ErrNotExist) {
		st, e := bulk.Lstat(path)
		if e == nil {
			key, changed := redirectIdentity(st)
			if !st.Mode().IsRegular() || key != r.s("identity_key") || changed != r.s("changed") {
				conflict()
			}
			must(renameNoReplaceInPool(pid, obj, tmp))
			cur, err = bulk.Lstat(moved)
			must(err)
			if !os.SameFile(st, cur) {
				_ = renameNoReplaceInPool(pid, tmp, obj)
				conflict()
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			must(e)
		}
	}
	if err == nil {
		key, _ := redirectIdentity(cur)
		if !cur.Mode().IsRegular() || key != r.s("identity_key") {
			conflict()
		}
		must(bulk.Remove(moved))
	} else if !errors.Is(err, os.ErrNotExist) {
		must(err)
	}
	syncPool(pid)
	d.rows("delete from redirect_staging where object=$1", obj)
	d.rows("commit")
}

// Explicitly verify the old key before handing it to the existing GC path.
// Unknown, missing or mismatched objects retain both their charge and hold.
func (c *request) reconcileTransfer() M {
	pid, obj := c.data.s("poolId"), c.data.s("objectId")
	if !c.data.b("confirm") {
		conflict()
	}
	h := c.lockHeld(pid, obj)
	p, _ := c.remote(pid)
	token := c.startRedirectIO(obj, "", 0)
	c.marker(p, pid)
	p.read(h.s("remote_name"), h.n("size"), h.s("hash"), io.Discard)
	c.resumeRedirect(obj, token)
	current, _ := c.remote(pid)
	if current != p || !maps.Equal(h, c.lockHeld(pid, obj)) {
		conflict()
	}
	c.rows("update transfers set status='done',updated=now() where pool=$1 and object=$2", pid, obj)
	c.rows("insert into garbage(pool,object) values($1,$2) on conflict do nothing", pid, obj)
	c.audit("transfer-reconcile", obj)
	return M{"poolId": pid, "objectId": obj, "status": "verified"}
}

func (c *request) lockHeld(pid, obj string) M {
	h := c.one(`select h.*,t.updated from transfer_holds h join pools p on p.id=h.pool
		join transfers t on t.pool=h.pool and t.object=h.object and t.remote_name=h.remote_name
		where h.pool=$1 and h.object=$2 and t.status='held' and p.status='active'
		and not exists(select from transfer_unissued where pool=h.pool and object=h.object)
		and not exists(select from live_redirect_claims where object=h.object)
		and not exists(select from uploads where pool=h.pool and id=h.object)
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
	return h
}

// The target's own reservation is already included by snapshotPools.
func (d *db) deliveryRoute(t M, p profile) M {
	stage, pool, obj := t.s("stage"), t.s("pool"), t.s("object")
	d.checkPool(stage, false)
	d.checkPool(pool, true)
	cur, _ := d.remote(pool)
	r := d.one(`select f.owner,v.file,u.version,p.marker from upload_routes u
		join blobs b on b.id=u.object and b.pool=u.stage
		join versions v on v.id=u.version and v.blob=b.id join files f on f.id=v.file
		join pools p on p.id=u.target join transfers t on t.pool=u.target and t.object=b.id
		where u.stage=$1 and u.target=$2 and u.object=$3 and f.deleted is null
		and b.hash=$4 and b.size=$5 and p.status='active' and p.endpoint_id=$6
		and t.status='queued' and t.remote_name=$7 and t.updated=$8
		and not exists(select from replicas where blob=b.id)
		and not exists(select from job_objects where object=b.id)
		and not exists(select from remote_health where endpoint=p.endpoint_id and halted)
		for update of u,b,v,f,p,t skip locked`, stage, pool, obj, t.s("hash"), t.n("size"), p.identity(), t.s("remote_name"), t.s("updated"))
	if r == nil || cur != p {
		conflict()
	}
	ids := d.resolvePoolRule(r.s("owner")).primaryPoolIDs
	_, _, pools := d.snapshotPools()
	ev := pools[pool]
	if len(ids) != 0 && !slices.Contains(ids, pool) || ev == nil || !ev.healthyForWrite ||
		!ev.hasOwnLimit || ev.ownLimit < 0 || ev.driver == "s3" && t.n("size") > 5<<30 {
		conflict()
	}
	return r
}

// A verified hold is distinct from ordinary GC. Keep its claim across the
// readback and DELETE, checking the same receipt at both transaction edges.
func collectRedirectHold(pid, obj string) {
	d := connect()
	defer d.close()
	defer func() {
		if recover() != nil {
			d.rollbackExplicit()
		}
	}()
	lock := func() M {
		d.checkPool(pid, true)
		h := d.one(`select h.*,t.updated from transfer_holds h join pools p on p.id=h.pool
			join transfers t on t.pool=h.pool and t.object=h.object and t.remote_name=h.remote_name
			join garbage g on g.pool=h.pool and g.object=h.object
			where h.pool=$1 and h.object=$2 and t.status='done' and g.eligible<=now()
			and p.status='active' and p.endpoint_id=h.endpoint and p.marker=h.marker
			and not exists(select from remote_health where endpoint=h.endpoint and halted)
			and not exists(select from transfers x where x.pool=h.pool and x.remote_name=h.remote_name and x.object<>h.object)
			and not exists(select from blobs where pool=h.pool and id=h.object)
			and not exists(select from replicas where pool=h.pool and blob=h.object)
			and not exists(select from uploads where pool=h.pool and id=h.object)
			and not exists(select from upload_routes where object=h.object)
			for update of h,t,p,g skip locked`, pid, obj)
		if h == nil || !simple.MatchString(h.s("remote_name")) {
			conflict()
		}
		return h
	}
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	h := lock()
	p, ok := d.remote(pid)
	if !ok {
		conflict()
	}
	recheck := func(token string) {
		d.finishRedirectIO(obj, token)
		if cur, ok := d.remote(pid); !ok || cur != p || !maps.Equal(lock(), h) {
			conflict()
		}
	}
	token := d.startRedirectIO(obj, "", 0)
	d.marker(p, pid)
	p.read(h.s("remote_name"), h.n("size"), h.s("hash"), io.Discard)
	recheck(token)
	token = d.startRedirectIO(obj, "", 0)
	d.marker(p, pid)
	p.transfer("DELETE", h.s("remote_name"), nil, io.Discard)
	recheck(token)
	d.rows("delete from transfers where pool=$1 and object=$2", pid, obj)
	d.rows("delete from transfer_holds where pool=$1 and object=$2", pid, obj)
	d.rows("delete from garbage where pool=$1 and object=$2", pid, obj)
	d.rows("commit")
}
