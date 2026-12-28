// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	_ "embed"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed migrations/pools_002.sql
var poolRulesMigration string

//go:embed migrations/pools_003.sql
var poolWeightModeMigration string

func parseManualPoolWeight(raw any) int64 {
	var w int64
	switch v := raw.(type) {
	case float64:
		if v != float64(int64(v)) {
			bad()
		}
		w = int64(v)
	case int64:
		w = v
	case int:
		w = int64(v)
	default:
		bad()
	}
	if w < 1 || w > 1000 {
		bad()
	}
	return w
}

// parsePoolWeightInput parses weightMode ("auto"|"manual") and weight (1..1000)
// for POST /admin/pools (isCreate=true) and PATCH /admin/pools/{id} (isCreate=false),
// defaulting new pools without explicit manual weight to "auto" (BD-33/POOL-05)
// while remaining backward-compatible with legacy callers sending numeric weight.
func parsePoolWeightInput(m M, existingMode string, existingWeight int64, isCreate bool) (string, int64) {
	if existingMode != "auto" && existingMode != "manual" {
		existingMode = "auto"
	}
	if existingWeight < 1 || existingWeight > 1000 {
		existingWeight = 1
	}
	if m.has("weightMode") {
		wm, ok := m["weightMode"].(string)
		if !ok || (wm != "auto" && wm != "manual") {
			bad()
		}
		if wm == "auto" {
			w := existingWeight
			if m.has("weight") && m["weight"] != nil {
				w = parseManualPoolWeight(m["weight"])
			}
			return "auto", w
		}
		if m.has("weight") {
			if m["weight"] == nil {
				bad()
			}
			return "manual", parseManualPoolWeight(m["weight"])
		}
		if isCreate {
			bad()
		}
		return "manual", existingWeight
	}
	if isCreate {
		if !m.has("weight") || m["weight"] == nil {
			return "auto", 1
		}
		if f, ok := m["weight"].(float64); ok && f == 0 {
			return "auto", 1
		}
		return "manual", parseManualPoolWeight(m["weight"])
	}
	if m.has("weight") {
		if m["weight"] == nil {
			return "auto", existingWeight
		}
		return "manual", parseManualPoolWeight(m["weight"])
	}
	return existingMode, existingWeight
}

// sanitizeSelfUser strips admin-only storage pool and group assignment fields
// from user-facing self endpoints (POOL-05 / POOL-16).
func sanitizeSelfUser(u M) M {
	if u == nil {
		return nil
	}
	for _, k := range []string{"poolId", "groupId", "groupName", "poolRule", "poolUsage"} {
		delete(u, k)
	}
	return u
}

func validateGroupName(raw string) string {
	s := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(s)
	if n < 1 || n > 40 || !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		bad()
	}
	return s
}

func decodePoolIDList(raw any) []string {
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(arr))
	seen := map[string]bool{}
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			continue
		}
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func (c *request) validatePoolIDList(raw any) []string {
	if raw == nil {
		return []string{}
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) > 64 {
		bad()
	}
	out := make([]string, 0, len(arr))
	seen := map[string]bool{}
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			bad()
		}
		s = strings.TrimSpace(s)
		if s == "" {
			bad()
		}
		if seen[s] {
			continue
		}
		require(c.one("select id from pools where id=$1", s))
		seen[s] = true
		out = append(out, s)
	}
	return out
}

type resolvedPoolRule struct {
	source              string
	groupID             string
	groupName           string
	primaryPoolIDs      []string
	allowOverflow       bool
	sitePoolIDs         []string
	directPoolIDs       []string
	directAllowOverflow bool
	groupPoolIDs        []string
	groupAllowOverflow  bool
}

// resolvePoolRule computes a file owner's effective storage pool routing rule
// per POOL-05: user rule > group rule > site default (with optional explicit
// overflow fallback to site default).
func (d *db) resolvePoolRule(owner string) resolvedPoolRule {
	res := resolvedPoolRule{
		source:         "site",
		primaryPoolIDs: []string{},
		sitePoolIDs:    []string{},
		directPoolIDs:  []string{},
		groupPoolIDs:   []string{},
	}
	if sr := d.one("select pool_ids from pool_rules where scope='site' and scope_id='default'"); sr != nil {
		res.sitePoolIDs = decodePoolIDList(sr["pool_ids"])
	}
	if owner != "" {
		if gm := d.one(`select g.id,g.name from user_group_members m join user_groups g on g.id=m.group_id where m.uid=$1`, owner); gm != nil {
			res.groupID = gm.s("id")
			res.groupName = gm.s("name")
			if gr := d.one("select pool_ids,allow_overflow from pool_rules where scope='group' and scope_id=$1", res.groupID); gr != nil {
				res.groupPoolIDs = decodePoolIDList(gr["pool_ids"])
				res.groupAllowOverflow = gr.b("allow_overflow")
			}
		}
		if ur := d.one("select pool_ids,allow_overflow from pool_rules where scope='user' and scope_id=$1", owner); ur != nil {
			res.directPoolIDs = decodePoolIDList(ur["pool_ids"])
			res.directAllowOverflow = ur.b("allow_overflow")
		} else if u := d.one("select coalesce(pool,'') pool from users where id=$1", owner); u != nil && u.s("pool") != "" {
			res.directPoolIDs = []string{u.s("pool")}
			res.directAllowOverflow = false
		}
	}
	if len(res.directPoolIDs) > 0 {
		res.source = "user"
		res.primaryPoolIDs = res.directPoolIDs
		res.allowOverflow = res.directAllowOverflow
	} else if len(res.groupPoolIDs) > 0 {
		res.source = "group"
		res.primaryPoolIDs = res.groupPoolIDs
		res.allowOverflow = res.groupAllowOverflow
	} else {
		res.source = "site"
		res.primaryPoolIDs = res.sitePoolIDs
		res.allowOverflow = false
	}
	return res
}

func poolNamesForIDs(ids []string, poolNames map[string]string) []string {
	out := make([]string, 0, len(ids))
	for _, pid := range ids {
		if name := poolNames[pid]; name != "" {
			out = append(out, name)
		} else {
			out = append(out, pid)
		}
	}
	return out
}

func (d *db) enrichAdminUsersPoolInfo(rows []M) {
	if len(rows) == 0 {
		return
	}
	poolNames := map[string]string{}
	poolRemote := map[string]bool{}
	allPoolIDs := []string{}
	for _, p := range d.rows("select id,name,driver from pools order by created,id") {
		pid := p.s("id")
		poolNames[pid] = p.s("name")
		poolRemote[pid] = p.s("driver") != "local"
		allPoolIDs = append(allPoolIDs, pid)
	}
	var sitePoolIDs []string
	groupRules := map[string]M{}
	userRules := map[string]M{}
	for _, r := range d.rows("select scope,scope_id,pool_ids,allow_overflow from pool_rules") {
		switch r.s("scope") {
		case "site":
			if r.s("scope_id") == "default" {
				sitePoolIDs = decodePoolIDList(r["pool_ids"])
			}
		case "group":
			groupRules[r.s("scope_id")] = r
		case "user":
			userRules[r.s("scope_id")] = r
		}
	}
	siteHasRemote := false
	effSiteCheck := sitePoolIDs
	if len(effSiteCheck) == 0 {
		effSiteCheck = allPoolIDs
	}
	for _, pid := range effSiteCheck {
		if poolRemote[pid] {
			siteHasRemote = true
			break
		}
	}

	uids := make([]string, 0, len(rows))
	for _, u := range rows {
		if uid := u.s("id"); uid != "" {
			uids = append(uids, uid)
		}
	}
	uidsJSON := jsonStr(uids)

	memberMap := map[string]M{}
	for _, gm := range d.rows(`select m.uid,g.id,g.name
		from user_group_members m
		join user_groups g on g.id=m.group_id
		where m.uid in (select jsonb_array_elements_text($1::jsonb))`, uidsJSON) {
		memberMap[gm.s("uid")] = gm
	}

	usageMap := map[string][]M{}
	for _, ur := range d.rows(`select f.owner,b.pool,coalesce(sum(b.size),0) bytes
		from files f
		join versions v on v.file=f.id
		join blobs b on b.id=v.blob
		where f.owner in (select jsonb_array_elements_text($1::jsonb))
		group by f.owner,b.pool
		order by bytes desc,b.pool asc`, uidsJSON) {
		owner := ur.s("owner")
		pid := ur.s("pool")
		usageMap[owner] = append(usageMap[owner], M{
			"poolId":   pid,
			"poolName": fallback(poolNames[pid], pid),
			"bytes":    ur.n("bytes"),
		})
	}

	for _, u := range rows {
		uid := u.s("id")
		gid, gname := "", ""
		if gm := memberMap[uid]; gm != nil {
			gid = gm.s("id")
			gname = gm.s("name")
		}
		var directIDs []string
		directOverflow := false
		if ur := userRules[uid]; ur != nil {
			directIDs = decodePoolIDList(ur["pool_ids"])
			directOverflow = ur.b("allow_overflow")
		} else if legacy := u.s("poolId"); legacy != "" {
			directIDs = []string{legacy}
		}
		var groupIDs []string
		groupOverflow := false
		if gid != "" {
			if gr := groupRules[gid]; gr != nil {
				groupIDs = decodePoolIDList(gr["pool_ids"])
				groupOverflow = gr.b("allow_overflow")
			}
		}
		source := "site"
		effIDs := sitePoolIDs
		effOverflow := false
		if len(directIDs) > 0 {
			source = "user"
			effIDs = directIDs
			effOverflow = directOverflow
		} else if len(groupIDs) > 0 {
			source = "group"
			effIDs = groupIDs
			effOverflow = groupOverflow
		}
		if effIDs == nil {
			effIDs = []string{}
		}
		if directIDs == nil {
			directIDs = []string{}
		}
		if groupIDs == nil {
			groupIDs = []string{}
		}
		if sitePoolIDs == nil {
			sitePoolIDs = []string{}
		}
		u["groupId"] = gid
		u["groupName"] = gname
		u["poolRule"] = M{
			"source":              source,
			"poolIds":             effIDs,
			"poolNames":           poolNamesForIDs(effIDs, poolNames),
			"allowOverflow":       effOverflow,
			"directPoolIds":       directIDs,
			"directAllowOverflow": directOverflow,
			"groupPoolIds":        groupIDs,
			"groupAllowOverflow":  groupOverflow,
			"sitePoolIds":         sitePoolIDs,
			"sitePoolNames":       poolNamesForIDs(sitePoolIDs, poolNames),
			"siteHasRemote":       siteHasRemote,
		}
		usage := usageMap[uid]
		if usage == nil {
			usage = []M{}
		}
		u["poolUsage"] = usage
	}
}

func (c *request) saveUserPoolRule(uid string, poolIDs []string, allowOverflow bool) M {
	require(c.one("select id from users where id=$1", uid))
	prevRow := c.one("select pool_ids,allow_overflow from pool_rules where scope='user' and scope_id=$1", uid)
	prevIDs := []string{}
	prevOv := false
	if prevRow != nil {
		prevIDs = decodePoolIDList(prevRow["pool_ids"])
		prevOv = prevRow.b("allow_overflow")
	}
	if len(poolIDs) == 0 {
		allowOverflow = false
		c.rows("delete from pool_rules where scope='user' and scope_id=$1", uid)
		c.rows("update users set pool=null where id=$1", uid)
	} else {
		c.rows(`insert into pool_rules(scope,scope_id,pool_ids,allow_overflow,updated_by,updated)
			values('user',$1,$2::jsonb,$3,$4,now())
			on conflict(scope,scope_id) do update
			set pool_ids=excluded.pool_ids,allow_overflow=excluded.allow_overflow,updated_by=excluded.updated_by,updated=now()`,
			uid, jsonStr(poolIDs), allowOverflow, c.uid)
		if len(poolIDs) == 1 {
			c.rows("update users set pool=$2 where id=$1", uid, poolIDs[0])
		} else {
			c.rows("update users set pool=null where id=$1", uid)
		}
	}
	c.auditWith("pool-rule-update", "user:"+uid, "success", M{
		"scope": "user",
		"before": M{
			"poolIds":       prevIDs,
			"allowOverflow": prevOv,
		},
		"after": M{
			"poolIds":       poolIDs,
			"allowOverflow": allowOverflow,
		},
	})
	return M{
		"scope":         "user",
		"scopeId":       uid,
		"poolIds":       poolIDs,
		"allowOverflow": allowOverflow,
	}
}

func (c *request) adminGroups(p []string) any {
	key, op, target, extra := p[1], p[2], p[3], p[4]
	if extra != "" {
		bad()
	}
	if c.method == "GET" && key == "" && op == "" && target == "" {
		groups := c.rows(`select g.id,g.name,g.created "createdAt" from user_groups g order by lower(g.name),g.id`)
		memberRows := c.rows(`select m.group_id,u.id,u.username,u.display_name "displayName",u.role,u.status
			from user_group_members m
			join users u on u.id=m.uid
			order by lower(u.username),u.id`)
		membersByGroup := map[string][]M{}
		for _, mr := range memberRows {
			gid := mr.s("group_id")
			delete(mr, "group_id")
			membersByGroup[gid] = append(membersByGroup[gid], mr)
		}
		ruleRows := c.rows(`select scope_id,pool_ids,allow_overflow,updated_by,updated from pool_rules where scope='group'`)
		rulesByGroup := map[string]M{}
		for _, rr := range ruleRows {
			rulesByGroup[rr.s("scope_id")] = M{
				"poolIds":       decodePoolIDList(rr["pool_ids"]),
				"allowOverflow": rr.b("allow_overflow"),
				"updatedBy":     rr.s("updated_by"),
				"updatedAt":     rr.s("updated"),
			}
		}
		for _, g := range groups {
			gid := g.s("id")
			mems := membersByGroup[gid]
			if mems == nil {
				mems = []M{}
			}
			g["members"] = mems
			g["memberCount"] = int64(len(mems))
			g["rule"] = rulesByGroup[gid]
		}
		return M{"items": groups, "canEdit": c.role == "superadmin"}
	}
	c.super()
	m := c.data
	if key == "" {
		if c.method == "POST" && op == "" && target == "" {
			name := validateGroupName(m.s("name"))
			gid := id()
			g := c.one(`insert into user_groups(id,name) values($1,$2) returning id,name,created "createdAt"`, gid, name)
			c.auditWith("pool-group-create", gid, "success", M{"name": name})
			g["members"] = []M{}
			g["memberCount"] = int64(0)
			g["rule"] = nil
			return g
		}
		bad()
	}
	if op == "members" {
		require(c.one("select id from user_groups where id=$1", key))
		if c.method == "POST" && target == "" {
			uid := strings.TrimSpace(m.s("userId"))
			if uid == "" {
				bad()
			}
			require(c.one("select id from users where id=$1", uid))
			prev := c.one("select group_id from user_group_members where uid=$1", uid)
			prevGID := ""
			if prev != nil {
				prevGID = prev.s("group_id")
			}
			c.rows(`insert into user_group_members(uid,group_id) values($1,$2)
				on conflict(uid) do update set group_id=excluded.group_id,created=now()`, uid, key)
			c.auditWith("user-group-update", uid, "success", M{"fromGroupId": prevGID, "toGroupId": key})
			return M{"groupId": key, "userId": uid}
		}
		if c.method == "DELETE" && target != "" {
			require(c.one("delete from user_group_members where group_id=$1 and uid=$2 returning uid", key, target))
			c.auditWith("user-group-update", target, "success", M{"fromGroupId": key, "toGroupId": ""})
			return nil
		}
		bad()
	}
	if op != "" || target != "" {
		bad()
	}
	switch c.method {
	case "PATCH":
		prev := require(c.one("select id,name from user_groups where id=$1", key))
		name := validateGroupName(m.s("name"))
		g := require(c.one(`update user_groups set name=$2 where id=$1 returning id,name,created "createdAt"`, key, name))
		c.auditWith("pool-group-rename", key, "success", M{"before": prev.s("name"), "after": name})
		return g
	case "DELETE":
		prev := require(c.one("select id,name from user_groups where id=$1", key))
		memberCount := c.one("select count(*) n from user_group_members where group_id=$1", key).n("n")
		c.rows("delete from pool_rules where scope='group' and scope_id=$1", key)
		require(c.one("delete from user_groups where id=$1 returning id", key))
		c.auditWith("pool-group-delete", key, "success", M{"name": prev.s("name"), "membersCleared": memberCount})
		return nil
	}
	bad()
	return nil
}

func (c *request) adminPoolRules(p []string) any {
	scope, scopeID, extra := p[1], p[2], p[3]
	if extra != "" {
		bad()
	}
	if c.method == "GET" && scope == "" && scopeID == "" {
		poolItems, _, _ := c.snapshotPools()
		poolsSummary := make([]M, 0, len(poolItems))
		poolNames := map[string]string{}
		poolRemote := map[string]bool{}
		allPoolIDs := make([]string, 0, len(poolItems))
		for _, it := range poolItems {
			pid := it.s("id")
			drv := it.s("driver")
			isRemote := drv != "local"
			poolNames[pid] = it.s("name")
			poolRemote[pid] = isRemote
			allPoolIDs = append(allPoolIDs, pid)
			// Strictly non-sensitive summary only: safe for both superadmin and read-only admin (POOL-05 / §4.10.11).
			poolsSummary = append(poolsSummary, M{
				"id":                pid,
				"name":              it.s("name"),
				"driver":            drv,
				"isRemote":          isRemote,
				"status":            it.s("status"),
				"effectiveStatus":   it.s("effectiveStatus"),
				"unavailableReason": it.s("unavailableReason"),
				"canWrite":          it.b("canWrite"),
				"writable":          it["writable"],
				"budget":               it.n("budget"),
				"used":                 it.n("used"),
				"weight":               it.n("weight"),
				"weightMode":           fallback(it.s("weightMode"), "auto"),
				"effectiveWeightBytes": it["effectiveWeightBytes"],
			})
		}

		siteRule := M{
			"scope":         "site",
			"scopeId":       "default",
			"poolIds":       []string{},
			"poolNames":     []string{},
			"allowOverflow": false,
			"updatedBy":     "",
			"updatedAt":     "",
		}
		groupRuleMap := map[string]M{}
		userRuleMap := map[string]M{}
		for _, r := range c.rows("select scope,scope_id,pool_ids,allow_overflow,updated_by,updated from pool_rules") {
			pids := decodePoolIDList(r["pool_ids"])
			entry := M{
				"scope":         r.s("scope"),
				"scopeId":       r.s("scope_id"),
				"poolIds":       pids,
				"poolNames":     poolNamesForIDs(pids, poolNames),
				"allowOverflow": r.b("allow_overflow"),
				"updatedBy":     r.s("updated_by"),
				"updatedAt":     r.s("updated"),
			}
			switch r.s("scope") {
			case "site":
				if r.s("scope_id") == "default" {
					entry["allowOverflow"] = false
					siteRule = entry
				}
			case "group":
				groupRuleMap[r.s("scope_id")] = entry
			case "user":
				if len(pids) > 0 {
					userRuleMap[r.s("scope_id")] = entry
				}
			}
		}

		siteIDs := siteRule["poolIds"].([]string)
		effSiteIDs := siteIDs
		if len(effSiteIDs) == 0 {
			effSiteIDs = allPoolIDs
		}
		siteHasRemote := false
		for _, pid := range effSiteIDs {
			if poolRemote[pid] {
				siteHasRemote = true
				break
			}
		}

		groupRows := c.rows(`select g.id,g.name,g.created "createdAt",(select count(*) from user_group_members m where m.group_id=g.id) "memberCount" from user_groups g order by lower(g.name),g.id`)
		for _, g := range groupRows {
			g["rule"] = groupRuleMap[g.s("id")]
		}

		userRuleList := []M{}
		for _, u := range c.rows(`select u.id,u.username,u.display_name "displayName",u.role,u.status,coalesce(u.pool,'') "poolId",coalesce(m.group_id,'') "groupId",coalesce(g.name,'') "groupName"
			from users u
			left join user_group_members m on m.uid=u.id
			left join user_groups g on g.id=m.group_id
			where u.id in (select scope_id from pool_rules where scope='user') or (u.pool is not null and u.pool<>'')
			order by lower(u.username),u.id`) {
			uid := u.s("id")
			ur := userRuleMap[uid]
			var pids []string
			ov := false
			updBy, updAt := "", ""
			if ur != nil {
				pids = ur["poolIds"].([]string)
				ov = ur.b("allowOverflow")
				updBy = ur.s("updatedBy")
				updAt = ur.s("updatedAt")
			} else if leg := u.s("poolId"); leg != "" {
				pids = []string{leg}
			}
			if len(pids) == 0 {
				continue
			}
			userRuleList = append(userRuleList, M{
				"id":            uid,
				"username":      u.s("username"),
				"displayName":   u.s("displayName"),
				"role":          u.s("role"),
				"status":        u.s("status"),
				"groupId":       u.s("groupId"),
				"groupName":     u.s("groupName"),
				"poolIds":       pids,
				"poolNames":     poolNamesForIDs(pids, poolNames),
				"allowOverflow": ov,
				"updatedBy":     updBy,
				"updatedAt":     updAt,
			})
		}

		return M{
			"pools":         poolsSummary,
			"site":          siteRule,
			"siteHasRemote": siteHasRemote,
			"groups":        groupRows,
			"users":         userRuleList,
			"canEdit":       c.role == "superadmin",
		}
	}

	c.super()
	if c.method != "PUT" {
		bad()
	}
	m := c.data
	poolIDs := c.validatePoolIDList(m["poolIds"])
	allowOverflow := m.b("allowOverflow")

	switch scope {
	case "site":
		if scopeID != "" && scopeID != "default" {
			bad()
		}
		prevRow := c.one("select pool_ids from pool_rules where scope='site' and scope_id='default'")
		prevIDs := []string{}
		if prevRow != nil {
			prevIDs = decodePoolIDList(prevRow["pool_ids"])
		}
		if len(poolIDs) == 0 {
			c.rows("delete from pool_rules where scope='site' and scope_id='default'")
		} else {
			c.rows(`insert into pool_rules(scope,scope_id,pool_ids,allow_overflow,updated_by,updated)
				values('site','default',$1::jsonb,false,$2,now())
				on conflict(scope,scope_id) do update
				set pool_ids=excluded.pool_ids,allow_overflow=false,updated_by=excluded.updated_by,updated=now()`,
				jsonStr(poolIDs), c.uid)
		}
		c.auditWith("pool-rule-update", "site:default", "success", M{
			"scope":  "site",
			"before": M{"poolIds": prevIDs},
			"after":  M{"poolIds": poolIDs},
		})
		return M{"scope": "site", "scopeId": "default", "poolIds": poolIDs, "allowOverflow": false}
	case "group":
		if scopeID == "" {
			bad()
		}
		require(c.one("select id from user_groups where id=$1", scopeID))
		prevRow := c.one("select pool_ids,allow_overflow from pool_rules where scope='group' and scope_id=$1", scopeID)
		prevIDs := []string{}
		prevOv := false
		if prevRow != nil {
			prevIDs = decodePoolIDList(prevRow["pool_ids"])
			prevOv = prevRow.b("allow_overflow")
		}
		if len(poolIDs) == 0 {
			allowOverflow = false
			c.rows("delete from pool_rules where scope='group' and scope_id=$1", scopeID)
		} else {
			c.rows(`insert into pool_rules(scope,scope_id,pool_ids,allow_overflow,updated_by,updated)
				values('group',$1,$2::jsonb,$3,$4,now())
				on conflict(scope,scope_id) do update
				set pool_ids=excluded.pool_ids,allow_overflow=excluded.allow_overflow,updated_by=excluded.updated_by,updated=now()`,
				scopeID, jsonStr(poolIDs), allowOverflow, c.uid)
		}
		c.auditWith("pool-rule-update", "group:"+scopeID, "success", M{
			"scope":  "group",
			"before": M{"poolIds": prevIDs, "allowOverflow": prevOv},
			"after":  M{"poolIds": poolIDs, "allowOverflow": allowOverflow},
		})
		return M{"scope": "group", "scopeId": scopeID, "poolIds": poolIDs, "allowOverflow": allowOverflow}
	case "user":
		if scopeID == "" {
			bad()
		}
		return c.saveUserPoolRule(scopeID, poolIDs, allowOverflow)
	}
	bad()
	return nil
}
