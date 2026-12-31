// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	_ "embed"
	"errors"
	"io"
	"maps"
	"os"
)

//go:embed migrations/transfer_redirect_003.sql
var transferReviewMigration string

// Only register keys created alongside a new ordinary route (including
// its retargeting). Migration, retry and historical backfill never call this.
func (d *db) recordUnissued(pool, obj string) {
	d.rows(`insert into transfer_unissued(pool,object,ticket,remote_name,driver,profile,endpoint,marker,size,hash)
		select t.pool,t.object,$3,t.remote_name,p.driver,p.profile,p.endpoint_id,p.marker,b.size,b.hash
		from transfers t join pools p on p.id=t.pool join blobs b on b.id=t.object
		join upload_routes u on u.object=t.object and u.target=t.pool and u.xmin=t.xmin
		where t.pool=$1 and t.object=$2 and t.status='queued' and t.attempts=0
		and p.profile is not null and p.endpoint_id is not null`, pool, obj, id())
}

// Rotate only outstanding tickets, atomically with allocation of a fresh
// key. Never backfill consumed/unknown writes or repurpose a held ticket.
const rotateUnissuedSQL = ` returning t.pool,t.object,t.remote_name)
	update transfer_unissued x set remote_name=r.remote_name,ticket=replace(gen_random_uuid()::text,'-','')
	from rotated r where x.pool=r.pool and x.object=r.object and x.next_pool=''`

func (d *db) retryPoolTransfers(pool string) {
	d.rows(`with rotated as (update transfers t set attempts=0,status='queued',retry_at=now(),
		remote_name=case when exists(select from upload_routes u where u.object=t.object and u.target=t.pool)
		then t.remote_name else replace(gen_random_uuid()::text,'-','') end where pool=$1 and status='failed'
		and not exists(select from live_redirect_claims c where c.object=t.object)
		and not exists(select from transfer_holds h where h.pool=t.pool and h.object=t.object)`+
		rotateUnissuedSQL+` and not exists(select from upload_routes where object=r.object and target=r.pool)`, pool)
}

func (d *db) requeueReplica(pool, obj string) {
	d.rows(`with rotated as (update transfers t set status='queued',attempts=0,retry_at=now(),
		remote_name=replace(gen_random_uuid()::text,'-',''),updated=now()
		where pool=$1 and object=$2 and status<>'held'
		and not exists(select from transfer_holds where pool=$1 and object=$2)`+rotateUnissuedSQL, pool, obj)
}

// Use an independent committed transaction, even if the worker later loses
// its reply or rolls back. Never proceed with a stale, already consumed key.
func consumeUnissued(pool, obj, key, ticket string) {
	d := connect()
	defer d.close()
	d.rows("begin")
	if d.one(`delete from transfer_unissued x using transfers t,pools p
		where x.pool=$1 and x.object=$2 and x.remote_name=$3 and x.ticket=$4
		and t.pool=x.pool and t.object=x.object and t.remote_name=x.remote_name and t.status='queued'
		and p.id=x.pool and p.endpoint_id=x.endpoint and p.marker=x.marker and p.profile=x.profile and p.driver=x.driver
		returning x.ticket`, pool, obj, key, ticket) == nil {
		conflict()
	}
	if outcome, _ := d.commitExplicit(); outcome != txCommitConfirmed {
		fail(503, "commit_uncertain", "无法确认发送记录")
	}
}

// Recheck under the writer lock on both sides of the remote read. A missing
// ticket never means absent. A distinct old generation cannot use this tag.
func (c *request) reviewSnapshot(pool, obj, tag string) (M, string) {
	h := c.one(`select h.*,t.updated,p.profile,p.driver,b.pool as current_pool,
		dest.id as live_target,dest.marker as next_marker,dest.endpoint_id as next_endpoint,
		cur.marker as current_marker,cur.endpoint_id as current_endpoint,g.eligible as garbage_at,
		(b.id is null or (b.size=h.size and b.hash=h.hash)) as intact,
		(exists(select from live_redirect_claims where object=h.object)
		 or exists(select from upload_routes where object=h.object)
		 or exists(select from uploads where id=h.object)
		 or exists(select from replicas where blob=h.object and pool=h.pool)
		 or exists(select from pack_entries where blob=h.object and pool=h.pool)
		 or exists(select from redirect_staging where pool=h.pool and object=h.object)
		 or (g.object is not null and (b.id is not null or g.eligible>now()))
		 or exists(select from transfers x where x.pool=h.pool and x.remote_name=h.remote_name and x.object<>h.object)
		 or exists(select from jobs j where j.kind in ('migrate','replicate') and j.status not in ('done','cancelled')
			and (j.source=h.pool or j.target=h.pool))) as busy,
		exists(select from remote_health where endpoint=h.endpoint and halted) as halted
		from transfer_holds h join pools p on p.id=h.pool join transfers t
		on t.pool=h.pool and t.object=h.object and t.remote_name=h.remote_name
		left join blobs b on b.id=h.object left join pools cur on cur.id=b.pool
		left join pools dest on dest.id=h.target
		left join garbage g on g.pool=h.pool and g.object=h.object
		where h.pool=$1 and h.object=$2 and t.status='held' and p.status='active'
		and p.marker=h.marker and p.endpoint_id=h.endpoint
		and p.driver in ('s3','node','sftp','nfs','smb')
		for update of h,t,p skip locked`, pool, obj)
	if h == nil || !simple.MatchString(h.s("remote_name")) ||
		transferTag(pool, obj, h.s("remote_name"), h.s("updated")) != tag || !h.b("intact") {
		return nil, "changed"
	}
	if h.b("busy") || h.s("current_pool") == pool {
		return nil, "referenced"
	}
	if h.b("halted") {
		return nil, "suspended"
	}
	if !c.poolWritableHealthy(pool) {
		return nil, "unavailable"
	}
	x := c.one(`select x.*,x.xmin=h.xmin as same_handoff from transfer_unissued x
		join transfer_holds h on h.pool=x.pool and h.object=x.object
		where x.pool=$1 and x.object=$2 for update of x`, pool, obj)
	if x != nil {
		for _, k := range []string{"remote_name", "driver", "profile", "endpoint", "marker", "size", "hash"} {
			if x[k] != h[k] {
				return nil, "changed"
			}
		}
		target := h.s("target")
		if x.s("next_pool") != target {
			return nil, "changed"
		}
		if target != "" && h.s("live_target") == "" {
			// A remote intermediate pool can retire after the next redirect.
			// Its generated ID, marker and endpoint were recorded on the
			// unissued ticket in the same transaction that inserted the hold.
			// Reject independently rewritten records and incomplete bindings.
			if !simple.MatchString(target) || target == pool || target == h.s("current_pool") ||
				!x.b("same_handoff") || !simple.MatchString(x.s("next_marker")) || !hexSHA256Pattern.MatchString(x.s("next_endpoint")) {
				return nil, "changed"
			}
			h["next_marker"], h["next_endpoint"] = x["next_marker"], x["next_endpoint"]
		} else if x["next_marker"] != h["next_marker"] || x["next_endpoint"] != h["next_endpoint"] ||
			(target == "" && h.s("current_pool") != "") {
			return nil, "changed"
		}
		h["ticket"] = x.s("ticket")
	} else if h.s("target") != h.s("current_pool") || h["garbage_at"] != nil {
		return nil, "changed"
	}
	if h["garbage_at"] != nil {
		// Purge also queued the local stage. Never let ordinary GC unlink
		// a replacement after settlement removes the hold.
		if _, err := bulk.Lstat(pool + "/" + obj); !errors.Is(err, os.ErrNotExist) {
			return nil, "referenced"
		}
	}
	return h, ""
}

// Marker readback binds the operator's pool generation. Only a durable
// never-dispatched ticket can prove non-write. GET errors (including any
// number of 404s) are never negative proof. This function never deletes.
func (d *db) reviewEvidence(p profile, h M) (reason string) {
	reason = "marker_unconfirmed"
	defer func() {
		if v := recover(); v != nil {
			if pr, ok := v.(problem); ok && pr.code != "database" {
				if pr.code == "authorization_required" {
					reason = "suspended"
				} else if reason == "unconfirmed" && pr.code == "integrity" {
					reason = "mismatch"
				}
				return
			}
			panic(v)
		}
	}()
	p.read("drive-"+h.s("pool"), int64(len(h.s("marker"))), digest(h.s("marker")), io.Discard)
	if h.s("ticket") != "" {
		return "never_dispatched"
	}
	reason = "unconfirmed"
	p.read(h.s("remote_name"), h.n("size"), h.s("hash"), io.Discard)
	return "present"
}

func (c *request) reviewTransfer() M {
	pool, obj, tag := c.data.s("poolId"), c.data.s("objectId"), c.data.s("transferTag")
	if len(c.data) != 3 || !simple.MatchString(pool) || !simple.MatchString(obj) || len(tag) != 64 {
		bad()
	}
	result := func(status, reason string) M {
		c.auditWith("transfer-review", obj, status, M{"pool": pool, "reason": reason})
		return M{"poolId": pool, "objectId": obj, "transferTag": tag, "status": status, "reason": reason}
	}
	if c.one("select from transfer_settlements where tag=$1 and pool=$2 and object=$3", tag, pool, obj) != nil {
		return result("released", "never_dispatched")
	}
	h, why := c.reviewSnapshot(pool, obj, tag)
	if why != "" {
		return result("held", why)
	}
	p, ok := c.tryRemote(pool)
	if !ok {
		return result("held", "unavailable")
	}
	token := c.startRedirectIO(obj, "", 0)
	reason := c.reviewEvidence(p, h)
	c.resumeRedirect(obj, token)
	now, why := c.reviewSnapshot(pool, obj, tag)
	if why != "" {
		return result("held", why)
	}
	if cur, ok := c.tryRemote(pool); !ok || cur != p || !maps.Equal(h, now) {
		return result("held", "changed")
	}
	if reason != "never_dispatched" || now.s("ticket") == "" {
		return result("held", reason)
	}
	if now["garbage_at"] != nil {
		require(c.one(`delete from garbage where pool=$1 and object=$2 and eligible<=now()
			returning object`, pool, obj))
	}
	require(c.one(`delete from transfers t using transfer_unissued x
		where t.pool=$1 and t.object=$2 and t.status='held' and t.remote_name=$3
		and x.pool=t.pool and x.object=t.object and x.ticket=$4 returning t.object`,
		pool, obj, h.s("remote_name"), h.s("ticket")))
	require(c.one("delete from transfer_holds where pool=$1 and object=$2 and remote_name=$3 returning object", pool, obj, h.s("remote_name")))
	c.rows("insert into transfer_settlements(tag,pool,object,actor) values($1,$2,$3,$4)", tag, pool, obj, c.uid)
	return result("released", reason)
}
