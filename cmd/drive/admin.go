// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

func hardware() M {
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	tools := M{}
	offProbe := probeOfficeEnv()
	for _, name := range []string{"ffprobe", "ffmpeg", "bwrap", "soffice", "prlimit", "curl", "pg_basebackup", "pg_verifybackup"} {
		switch name {
		case "soffice":
			tools[name] = offProbe.sofficeExists
		case "bwrap":
			tools[name] = offProbe.bwrapPath
		case "prlimit":
			tools[name] = offProbe.prlimitPath
		default:
			_, err := exec.LookPath(name)
			tools[name] = err == nil
		}
	}
	memTotal, memAvail, memSource := readMemInfo()
	out := M{
		"tools":        tools,
		"heap":         memory.HeapAlloc,
		"goroutines":   runtime.NumGoroutine(),
		"cpu":          runtime.NumCPU(),
		"arch":         runtime.GOARCH,
		"os":           runtime.GOOS,
		"free":         free(),
		"go":           runtime.Version(),
		"memorySource": memSource,
	}
	if memTotal > 0 {
		out["memoryTotal"] = memTotal
		out["memoryAvailable"] = memAvail
	} else {
		out["memoryTotal"] = nil
		out["memoryAvailable"] = nil
	}
	return out
}
func (c *request) backupStatusSummary() M {
	dirReady, sameDisk, _, dirCode, facts := checkBackupDirEnvPools(c.localPoolFSList())
	cfg := c.settings("backup")
	queued := c.one("select count(*) n from snapshots where status in ('queued','running')").n("n")
	latest := c.one(`select id,status,created "createdAt",size,verified "verifiedAt",error from snapshots order by created desc limit 1`)
	out := M{
		"enabled":       cfg.b("enabled"),
		"intervalHours": cfg.n("intervalHours"),
		"retainDays":    cfg.n("retainDays"),
		"dirReady":      dirReady,
		"dirCode":       dirCode,
		"sameDisk":      sameDisk,
		"queued":        queued,
		"latest":        latest,
	}
	if samePools, ok := facts["sameDiskPools"]; ok {
		out["sameDiskPools"] = samePools
	}
	if facts.b("sameDiskAsState") {
		out["sameDiskAsState"] = true
	}
	if facts.b("sameDiskAsFast") {
		out["sameDiskAsFast"] = true
	}
	if unknownPools, ok := facts["unknownPools"]; ok {
		out["sameDiskUnknown"] = true
		out["sameDiskUnknownPools"] = unknownPools
	}
	if facts.b("stateUnknown") {
		out["sameDiskUnknown"] = true
		out["sameDiskStateUnknown"] = true
	}
	if dirReady && dirCode == "stat_failed" {
		out["sameDiskUnknown"] = true
	}
	return out
}
func (c *request) super() {
	if c.role != "superadmin" {
		deny()
	}
}
func (c *request) admin(p []string) any {
	key, op, m := p[1], p[2], c.data
	if c.method != "GET" && p[0] != "diagnose" && p[0] != "repo" {
		c.audit(c.method, c.path)
	}
	switch p[0] {
	case "diagnose":
		return c.diagnose("/admin/diagnose")
	case "repo":
		return c.adminRepo(p[1:])
	case "nodes":
		return c.nodes(p)
	case "transfers":
		c.super()
		if c.path == "/admin/transfers/targets" && c.method == "GET" {
			return c.redirectTargets()
		}
		if c.path == "/admin/transfers/redirect" && c.method == "POST" {
			return c.redirectTransfer()
		}
		if c.path == "/admin/transfers/review" && c.method == "POST" {
			return c.reviewTransfer()
		}
		if c.path == "/admin/transfers/reconcile" && c.method == "POST" {
			return c.reconcileTransfer()
		}
		if key != "" || op != "" {
			bad()
		}
		if c.method != "GET" {
			bad()
		}
		rows := c.rows(`select t.pool "poolId",t.object "objectId",t.status,t.attempts,t.remote_name "_remoteName",
			(t.status='failed' and exists(select from (select t.pool,t.object `+redirectSourceSQL+`) eligible where eligible.object=t.object and eligible.pool=t.pool)) "redirectable",
			(select h.target from transfer_holds h where h.pool=t.pool and h.object=t.object) "redirectTarget",
			t.retry_at "retryAt",t.updated "updatedAt",p.marker "_poolMarker",(p.driver<>'local' and p.status='active' and `+transferOverdueSQL+` and exists(select 1 from blobs b where b.id=t.object)) "failedOver24h" from transfers t join pools p on p.id=t.pool where ($1='' or t.pool=$1) and ($2='' or t.status=$2) order by t.updated desc limit 500`, c.q("poolId"), c.q("status"))
		stagingReady := map[string]bool{}
		for _, r := range rows {
			pid := r.s("poolId")
			marker := r.s("_poolMarker")
			delete(r, "_poolMarker")
			if r.b("redirectable") || r.s("status") == "held" {
				r["transferTag"] = transferTag(pid, r.s("objectId"), r.s("_remoteName"), r.s("updatedAt"))
			}
			delete(r, "_remoteName")
			if r.b("failedOver24h") {
				ok, seen := stagingReady[pid]
				if !seen {
					if bulk != nil {
						_, serr := statPoolFS(filepath.Join(bulk.Name(), pid))
						ok = serr == nil && poolSentinelMatches(pid, marker)
					}
					stagingReady[pid] = ok
				}
				if !ok {
					r["failedOver24h"] = false
				}
			}
		}
		return list(rows)
	case "backup":
		return c.backup(p)
	case "captcha":
		c.super()
		if c.method == "GET" {
			a := []M{
				{"id": "local", "available": true, "strength": "S2"},
				{"id": "image", "available": true, "strength": "S1"},
			}
			for _, sp := range captchaChannelSpecs() {
				v, ok := captchaProviders[sp.ID]
				entry := M{
					"id":                 sp.ID,
					"group":              sp.Group,
					"strength":           sp.Strength,
					"configured":         ok,
					"verificationStatus": "unverified",
					"externalApproved":   false,
					"loopbackOnly":       true,
				}
				if ok {
					entry["siteKey"] = v.SiteKey
					if v.ScriptURL != "" {
						entry["scriptUrl"] = v.ScriptURL
					}
					if v.Prefix != "" {
						entry["prefix"] = v.Prefix
					}
				}
				a = append(a, entry)
			}
			return list(a)
		}
		if c.method == "POST" && op == "test" {
			v, ok := captchaProviders[key]
			if !ok {
				unavailable()
			}
			passed, reason := c.verifyCaptchaWithReason(key, "test", m.s("token"), v)
			out := M{"ok": passed}
			if reason != "" {
				out["reason"] = reason
			}
			return out
		}
		bad()
	case "providers":
		c.super()
		if c.method == "POST" && key != "" && op == "test" && p[3] == "start" {
			return c.startProviderTestLogin(key)
		}
		bad()
	case "permissions":
		return c.rules("")
	case "users":
		if op == "permissions" {
			return c.rules(key)
		}
		return c.manageUser(key, op, p[3])
	case "invites":
		switch c.method {
		case "GET":
			return c.listInvites()
		case "POST":
			return c.createInvite()
		case "DELETE":
			c.revokeInvite(key)
			return nil
		}
	case "links":
		if c.method == "GET" {
			where := " where true"
			args := []any{}
			switch strings.TrimSpace(c.q("status")) {
			case "":
			case "active":
				where += " and l.revoked is null and (l.expires is null or l.expires>now()) and (l.cap=0 or l.downloads<l.cap)"
			case "expired":
				where += " and l.revoked is null and l.expires is not null and l.expires<=now()"
			case "exhausted":
				where += " and l.revoked is null and (l.expires is null or l.expires>now()) and l.cap>0 and l.downloads>=l.cap"
			case "revoked":
				where += " and l.revoked is not null"
			default:
				bad()
			}
			if ow := strings.TrimSpace(c.q("owner")); ow != "" {
				args = append(args, ow)
				pIdx := len(args)
				where += fmt.Sprintf(" and (strpos(lower(coalesce(ou.username,'')),lower($%d))>0 or strpos(lower(coalesce(ou.display_name,'')),lower($%d))>0)", pIdx, pIdx)
			}
			rows := c.rows(linkSQL+`,coalesce(ou.username,'') "ownerUsername",coalesce(nullif(ou.display_name,''),ou.username,'') "ownerName",l.hidden_at "hiddenAt",(select count(*) from visits v where v.link=l.id) visits,coalesce((select bytes from traffic where link=l.id and month=date_trunc('month',now())::date),0) bytes from links l join tree t on l.file=t.id left join users ou on ou.id=t.owner`+where+` order by l.created desc`, args...)
			curBytes := c.one("select coalesce(sum(bytes),0) bytes from traffic where month=date_trunc('month',now())::date").n("bytes")
			byMonth := c.rows(`select to_char(traffic.month,'YYYY-MM') as "month",coalesce(sum(bytes),0) bytes from traffic group by traffic.month order by traffic.month desc limit 12`)
			byOwner := c.rows(`select coalesce(nullif(tr.owner,''),f.owner,'') "ownerId",coalesce(u.username,'') username,coalesce(sum(tr.bytes),0) bytes from traffic tr left join links l on l.id=tr.link left join files f on f.id=l.file left join users u on u.id=coalesce(nullif(tr.owner,''),f.owner) where tr.month=date_trunc('month',now())::date group by 1,2 order by bytes desc limit 100`)
			return M{
				"items": rows,
				"trafficSummary": M{
					"currentMonthBytes": curBytes,
					"byMonth":           byMonth,
					"byOwner":           byOwner,
				},
			}
		}
		if c.method == "DELETE" {
			rev := require(c.one("update links l set revoked=coalesce(l.revoked,now()),token_cipher='' from files f where f.id=l.file and l.id=$1 returning l.id,f.owner,f.name", key))
			c.rows("delete from challenges where purpose='unlock' and subject=$1", key)
			c.clearShareUnlockAttempts(key)
			c.notify(rev.s("owner"), fmt.Sprintf("管理员已撤销你的分享链接「%s」", rev.s("name")))
			return nil
		}
	case "visits":
		if (key != "" && key != "export") || op != "" {
			bad()
		}
		return c.adminVisits(key == "export")
	case "pools", "drivers", "jobs":
		return c.pools(p)
	case "groups":
		return c.adminGroups(p)
	case "pool-rules":
		return c.adminPoolRules(p)
	case "settings":
		if key != "site" && !((key == "media" || key == "audit") && c.method == "GET") {
			c.super()
		}
		if c.method == "GET" {
			result := require(c.one(`select version,vals "values" from settings where section=$1`, key))
			if key == "site" {
				editable, readOnly := siteEditableKeysForRole(c.role)
				result["editableKeys"] = editable
				result["readOnlyKeys"] = readOnly
			}
			if key == "providers" {
				authCfg := c.settings("auth")
				provCfg := c.settings("providers")
				_, hasPerProvider := providerItemsMap(provCfg)
				cat := providerCatalogWithSettings(provCfg, c.loadProviderTestRecords())
				anyAllowReg := false
				if provCfg.b("enabled") {
					if !hasPerProvider {
						anyAllowReg = true
					} else {
						for _, item := range cat {
							if item.b("enabled") && item.b("allowRegister") {
								anyAllowReg = true
								break
							}
						}
					}
				}
				result["providerCatalog"] = cat
				result["perProviderMode"] = hasPerProvider
				result["loopbackOnly"] = true
				result["externalApproved"] = false
				result["publicRegistration"] = authCfg.b("registration")
				result["oauthAutoRegister"] = authCfg.b("oauthAutoRegister")
				result["effectivePublicAutoRegister"] = provCfg.b("enabled") && authCfg.b("registration") && authCfg.b("oauthAutoRegister") && anyAllowReg
			}
			if key == "smtp" {
				result["smtpStatus"] = c.smtpStatusPayload()
			}
			if key == "backup" {
				result["backupStatus"] = c.backupStatusSummary()
			}
			if key == "auth" {
				result["smtpEnabled"] = c.settings("smtp").b("enabled")
				if raw, ok := result["values"].(map[string]any); ok {
					applyDefaultAuthSettings(raw)
				}
			}
			if key == "links" {
				linksCfg := c.settings("links")
				maxF, maxB := effectiveBundleLimits(linksCfg)
				if raw, ok := result["values"].(map[string]any); ok {
					if _, hasCreate := raw["allowCreate"]; !hasCreate {
						raw["allowCreate"] = linksAllowCreateDefault(linksCfg)
					}
					if _, hasF := raw["bundleMaxFiles"]; !hasF {
						raw["bundleMaxFiles"] = maxF
					}
					if _, hasB := raw["bundleMaxBytes"]; !hasB {
						raw["bundleMaxBytes"] = maxB
					}
					if _, hasHot := raw["blockHotlink"]; !hasHot {
						raw["blockHotlink"] = false
					}
					if _, hasRef := raw["refererWhitelist"]; !hasRef {
						raw["refererWhitelist"] = extractRefererWhitelist(linksCfg)
					}
				}
			}
			if key == "storage" {
				if raw, ok := result["values"].(map[string]any); ok {
					if _, hasVD := raw["versionDays"]; !hasVD {
						raw["versionDays"] = int64(0)
					}
				}
			}
			if key == "media" {
				c.checkPool("default", false)
				mediaCfg := c.settings("media")
				maxB := officeMaxBytes(mediaCfg)
				result["cacheUsage"] = measureMediaCacheWithLimits(mediaCfg)
				result["officeStatus"] = officeRuntimeStatus(mediaCfg.b("office"), maxB)
				if raw, ok := result["values"].(map[string]any); ok {
					if _, hasMax := raw["officeMaxBytes"]; !hasMax {
						raw["officeMaxBytes"] = maxB
					}
					applyDefaultMediaCacheSettings(raw, mediaCfg)
				}
			}
			if key == "access" {
				grid := protocolGrid()
				for k, v := range c.settings(key) {
					if grid.has(k) {
						cell := v.(map[string]any)
						cell["admitted"] = false
						cell["enabled"] = false
						grid[k] = cell
					}
				}
				result["values"] = grid
			}
			if raw, ok := result["values"].(map[string]any); ok {
				clean, _ := stripSensitiveMap(raw)
				result["values"] = clean
			}
			return result
		}
		if c.method == "PATCH" {
			v, ok := m["values"].(map[string]any)
			if !ok {
				bad()
			}
			if hasSensitiveKeyRecursive(v) {
				bad()
			}
			if key == "site" {
				for k := range v {
					if !isKnownSiteKey(k) {
						bad()
					}
					if c.role != "superadmin" && !isSiteAdminEditableKey(k) {
						deny()
					}
				}
			}
			if key == "performance" {
				for k := range v {
					if k != "workers" && k != "hardwareProfile" {
						bad()
					}
				}
			}
			if key == "providers" {
				for k := range v {
					if k != "enabled" && k != "items" && k != "revokeSessions" {
						bad()
					}
				}
			}
			vals := c.settings(key)
			for k, x := range v {
				vals[k] = x
			}
			saved := c.save(key, vals, m.n("version"))
			if key == "auth" {
				if raw, ok := saved["values"].(map[string]any); ok {
					applyDefaultAuthSettings(raw)
				}
			}
			if key == "links" {
				maxF, maxB := effectiveBundleLimits(vals)
				if raw, ok := saved["values"].(map[string]any); ok {
					if _, hasCreate := raw["allowCreate"]; !hasCreate {
						raw["allowCreate"] = linksAllowCreateDefault(vals)
					}
					if _, hasF := raw["bundleMaxFiles"]; !hasF {
						raw["bundleMaxFiles"] = maxF
					}
					if _, hasB := raw["bundleMaxBytes"]; !hasB {
						raw["bundleMaxBytes"] = maxB
					}
					if _, hasHot := raw["blockHotlink"]; !hasHot {
						raw["blockHotlink"] = false
					}
					if _, hasRef := raw["refererWhitelist"]; !hasRef {
						raw["refererWhitelist"] = extractRefererWhitelist(vals)
					}
				}
			}
			if key == "links" && m.b("shortenExisting") {
				shortened, ownersNotified := c.shortenExistingLinksForPolicy(vals)
				saved["shortenedCount"] = shortened
				saved["ownersNotified"] = ownersNotified
			}
			if key == "storage" {
				if raw, ok := saved["values"].(map[string]any); ok {
					if _, hasVD := raw["versionDays"]; !hasVD {
						raw["versionDays"] = int64(0)
					}
				}
			}
			if key == "media" {
				if raw, ok := saved["values"].(map[string]any); ok {
					applyDefaultMediaCacheSettings(raw, vals)
				}
				c.onCommit = append(c.onCommit, func() {
					c.db.pruneMediaCacheIfWritable()
				})
			}
			if raw, ok := saved["values"].(map[string]any); ok {
				clean, _ := stripSensitiveMap(raw)
				saved["values"] = clean
			}
			return saved
		}
	case "media":
		if key == "cache" && op == "" && c.method == "GET" {
			c.checkPool("default", false)
			return measureMediaCacheWithLimits(c.settings("media"))
		}
		if key == "cache" && op == "clear" && c.method == "POST" {
			c.super()
			category := m.s("category")
			if category == "" {
				bad()
			}
			c.checkPool("default", true)
			res := clearMediaCacheWithLimits(category, c.settings("media"))
			c.audit("media-cache-clear", category)
			return res
		}
		bad()
	case "history":
		c.super()
		if key == "" && op == "" && c.method == "GET" {
			sec := strings.TrimSpace(c.q("section"))
			lim := int64(50)
			if rawLim := c.q("limit"); rawLim != "" {
				lim = number(rawLim)
				if lim < 1 || lim > 200 {
					bad()
				}
			}
			var before int64
			if rawBefore := c.q("before"); rawBefore != "" {
				before = number(rawBefore)
				if before <= 0 {
					bad()
				}
			}
			rows := c.rows(`select h.id::text,h.section,h.actor,coalesce(nullif(u.display_name,''),u.username,'') "actorName",h.version,h.ip,h.vals,h.after_vals "afterVals",h.created "createdAt"
				from history h
				left join users u on u.id=h.actor
				where ($1='' or h.section=$1)
				and ($2::bigint=0 or h.id<$2::bigint)
				order by h.id desc limit $3`, sec, before, lim+1)
			hasMore := int64(len(rows)) > lim
			if hasMore {
				rows = rows[:lim]
			}
			nextBefore := ""
			if hasMore && len(rows) > 0 {
				nextBefore = rows[len(rows)-1].s("id")
			}
			items := make([]M, 0, len(rows))
			for _, r := range rows {
				section := r.s("section")
				histMap, _ := r["vals"].(map[string]any)
				afterMap, hasAfter := r["afterVals"].(map[string]any)
				var changedKeys []string
				if hasAfter && afterMap != nil {
					diffs, _ := computeSettingDiff(section, histMap, afterMap)
					changedKeys = make([]string, 0, len(diffs))
					for _, d := range diffs {
						changedKeys = append(changedKeys, d.s("key"))
					}
				}
				items = append(items, M{
					"id":          r.s("id"),
					"section":     section,
					"actor":       r.s("actor"),
					"actorName":   r.s("actorName"),
					"version":     r.n("version"),
					"ip":          r.s("ip"),
					"hasAfter":    hasAfter && afterMap != nil,
					"changedKeys": changedKeys,
					"createdAt":   r.s("createdAt"),
				})
			}
			return M{"items": items, "hasMore": hasMore, "nextBefore": nextBefore}
		}
		if key != "" && op == "" && c.method == "GET" {
			hid := number(key)
			if hid <= 0 {
				bad()
			}
			x := require(c.one(`select h.id::text,h.section,h.actor,coalesce(nullif(u.display_name,''),u.username,'') "actorName",h.version,h.ip,h.vals,h.after_vals "afterVals",h.created "createdAt"
				from history h left join users u on u.id=h.actor where h.id=$1`, hid))
			section := x.s("section")
			curRow := require(c.one("select version,vals from settings where section=$1", section))
			curRaw, _ := curRow["vals"].(map[string]any)
			histRaw, _ := x["vals"].(map[string]any)
			afterRaw, hasAfter := x["afterVals"].(map[string]any)

			histClean, oHist := sanitizeSettingsMap(section, histRaw)
			curClean, oCur := sanitizeSettingsMap(section, curRaw)
			mergedRaw, _, preservedKeys, skippedSens := buildRestoreTarget(section, curRaw, histRaw)
			propClean, oProp := sanitizeSettingsMap(section, mergedRaw)
			restoreDiff, _ := computeSettingDiff(section, curRaw, mergedRaw)

			var afterClean M
			var changeDiff []M
			afterKnown := hasAfter && afterRaw != nil
			if afterKnown {
				afterClean, _ = sanitizeSettingsMap(section, afterRaw)
				changeDiff, _ = computeSettingDiff(section, histRaw, afterRaw)
			} else {
				changeDiff = []M{}
			}
			valid, valErr, valCode := c.dryRunValidateSettings(section, mergedRaw)
			return M{
				"id":               x.s("id"),
				"section":          section,
				"actor":            x.s("actor"),
				"actorName":        x.s("actorName"),
				"version":          x.n("version"),
				"ip":               x.s("ip"),
				"createdAt":        x.s("createdAt"),
				"currentVersion":   curRow.n("version"),
				"historyValues":    histClean,
				"afterKnown":       afterKnown,
				"afterValues":      afterClean,
				"currentValues":    curClean,
				"proposedValues":   propClean,
				"changeDiff":       changeDiff,
				"restoreDiff":      restoreDiff,
				"preservedKeys":    preservedKeys,
				"omittedSensitive": max(max(oHist, oCur), max(oProp, skippedSens)),
				"valid":            valid,
				"validationError":  valErr,
				"validationCode":   valCode,
			}
		}
		if key != "" && op == "restore" && c.method == "POST" {
			c.recent()
			hid := number(key)
			if hid <= 0 {
				bad()
			}
			x := require(c.one("select section,vals from history where id=$1", hid))
			section := x.s("section")
			curRow := require(c.one("select version,vals from settings where section=$1", section))
			curVer := curRow.n("version")
			if m.has("expectedVersion") && m.n("expectedVersion") != curVer {
				failExtra(409, "conflict", "当前设置版本已变化，请重新查看差异后再还原", M{"currentVersion": curVer})
			}
			curRaw, _ := curRow["vals"].(map[string]any)
			histRaw, _ := x["vals"].(map[string]any)
			mergedRaw, changedKeys, preservedKeys, _ := buildRestoreTarget(section, curRaw, histRaw)
			saved := c.save(section, mergedRaw, curVer)
			restoreSummary := M{
				"section":       section,
				"historyId":     key,
				"fromVersion":   curVer,
				"toVersion":     saved.n("version"),
				"changedKeys":   changedKeys,
				"preservedKeys": preservedKeys,
			}
			if warns, ok := saved["protectionWarnings"].([]string); ok && len(warns) > 0 {
				restoreSummary["protectionWarnings"] = warns
			}
			c.auditWith("settings-restore", section, "success", restoreSummary)
			rawSaved, _ := saved["values"].(map[string]any)
			cleanSaved, _ := sanitizeSettingsMap(section, rawSaved)
			resp := M{
				"section":       section,
				"version":       saved.n("version"),
				"values":        cleanSaved,
				"changedKeys":   changedKeys,
				"preservedKeys": preservedKeys,
			}
			if warns, ok := saved["protectionWarnings"].([]string); ok && len(warns) > 0 {
				resp["protectionWarnings"] = warns
			}
			return resp
		}
		bad()
	case "site":
		c.super()
		if key != "logo" || op != "" {
			bad()
		}
		switch c.method {
		case "PUT":
			return c.putSiteLogo()
		case "DELETE":
			return c.deleteSiteLogo()
		}
		bad()
	case "pages":
		return c.adminPage(key, op)
	case "smtp":
		c.super()
		if key == "test" && op == "" && c.method == "POST" {
			return c.testSMTP()
		}
		if key == "logs" && op == "" && c.method == "GET" {
			return c.adminMailLogs()
		}
		bad()
	case "audit":
		if key != "" && key != "export" || op != "" {
			bad()
		}
		return c.audits(key == "export")
	case "dashboard":
		if c.method == "GET" {
			x := c.one("select (select count(*) from users) users,(select count(*) from files where kind='file') files,(select count(*) from sessions where expires>now()) sessions,(select count(*) from jobs where status='queued') jobs,(select coalesce(sum(size),0) from blobs) used")
			items, summary, pools := c.snapshotPools()
			backup := c.settings("backup")
			if enabled, known := backup["enabled"].(bool); known {
				p := pools["default"]
				if p != nil && p.driver == "local" && p.status == "active" && p.hasStorageFS && p.mountStatus != "unknown" && p.storageFS.total > 0 {
					remote := false
					for _, other := range pools {
						if other.driver != "local" && other.status == "active" {
							remote = true
							break
						}
					}
					summary["defaultPoolAllocatable"] = defaultPoolAllocatable(p.storageFS, p.budget, enabled, remote)
				}
			}
			x["pools"] = items
			x["poolSummary"] = summary
			x["hardware"] = hardware()
			x["backup"] = backup.b("enabled")
			x["lastBackup"] = c.one("select created,size,verified from snapshots where status='ready' order by created desc limit 1")
			x["backupStatus"] = c.backupStatusSummary()
			x["risk"] = c.one(`select
				(select count(*) from login_attempts where next_at>now()) locked,
				(select count(*) from audit where action='authentication-failed' and created>=now()-interval '24 hours') "failedLogins24h",
				(select count(*) from audit where action='login-lock' and created>=now()-interval '24 hours') "locks24h",
				(select count(*) from audit where action='suspected-credential-abuse' and created>=now()-interval '24 hours') "credentialAbuse24h"`)
			x["traffic"] = c.one("select coalesce(sum(bytes),0) bytes from traffic where month=date_trunc('month',now())::date")
			x["jobSummary"] = c.jobQueueSummary()
			checklist := c.one(`select exists(select 1 from audit where action='invite-create' and result='success') "inviteCreated"`)
			x["setupChecklist"] = checklist
			if c.role == "superadmin" {
				configured, _ := smtpConfiguredStatus()
				checklist["mailConfigured"] = configured && c.settings("smtp").b("enabled")
				// An unrelated auth save (including setup) does not confirm the default quota.
				quota := c.one(`select s.vals->'defaultQuota' bytes, exists(
					select 1 from history h where h.section=s.section
					and h.vals->'defaultQuota' <> h.after_vals->'defaultQuota'
					and h.after_vals->'defaultQuota' = s.vals->'defaultQuota'
				) changed from settings s where s.section='auth'`)
				checklist["defaultQuota"] = quota["bytes"]
				checklist["quotaChanged"] = quota.b("changed")
				x["legalBuiltinUpdates"] = c.pendingLegalBuiltinSlugs()
				if rn := c.repoDashboardNotice(); rn != nil {
					x["repoSyncNotice"] = rn
				}
			}
			return x
		}
	case "hardware":
		if key == "" && c.method == "GET" {
			hw := hardware()
			mediaCfg := c.settings("media")
			hw["officeStatus"] = officeRuntimeStatus(mediaCfg.b("office"), officeMaxBytes(mediaCfg))
			if usage := measureMediaCacheSafe(mediaCfg); usage != nil {
				hw["cacheUsage"] = usage
			}
			view := c.hardwareProfileView("", false)
			for k, v := range view {
				hw[k] = v
			}
			return hw
		}
		if key == "benchmark" && op == "" {
			c.super()
			switch c.method {
			case "POST":
				return c.startHardwareBenchmark("admin")
			case "DELETE":
				return M{"benchmark": cancelActiveBenchmark("admin")}
			}
			bad()
		}
		if key == "profile" && op == "" && c.method == "POST" {
			c.super()
			hasVer := m.has("version") && m["version"] != nil
			var ver int64
			if hasVer {
				ver = m.n("version")
			}
			return c.applyHardwareProfileSetting(m.s("profileId"), m.b("benchSkipped"), m.b("restoreDefaults"), hasVer, ver)
		}
		bad()
	}
	unavailable()
	return nil
}
func (c *request) jobQueueSummary() M {
	byKind := c.rows(`select
		kind,
		count(*) filter (where status='queued') queued,
		count(*) filter (where status='running') running,
		count(*) filter (where status='paused') paused,
		count(*) filter (where status='done' and updated>=now()-interval '24 hours') "succeeded24h",
		count(*) filter (where status='failed' and updated>=now()-interval '24 hours') "failed24h",
		count(*) filter (where status='failed') failed,
		coalesce(round((avg(greatest(extract(epoch from (updated-created))::double precision*1000.0,0.0)) filter (where status in ('done','failed') and updated>=now()-interval '24 hours'))::numeric)::bigint,0) "avgMs24h",
		coalesce(round((percentile_cont(0.95) within group (order by greatest(extract(epoch from (updated-created))::double precision*1000.0,0.0)) filter (where status in ('done','failed') and updated>=now()-interval '24 hours'))::numeric)::bigint,0) "p95Ms24h",
		greatest(coalesce(floor(extract(epoch from (now()-min(created) filter (where status='queued')))::double precision)::bigint,0),0) "oldestQueuedSeconds"
	from jobs
	group by kind
	order by kind`)
	var queued, running, paused, succeeded24h, failed24h, failed, oldestSec int64
	for _, row := range byKind {
		queued += row.n("queued")
		running += row.n("running")
		paused += row.n("paused")
		succeeded24h += row.n("succeeded24h")
		failed24h += row.n("failed24h")
		failed += row.n("failed")
		if age := row.n("oldestQueuedSeconds"); age > oldestSec {
			oldestSec = age
		}
	}
	return M{
		"queued":              queued,
		"running":             running,
		"paused":              paused,
		"succeeded24h":        succeeded24h,
		"failed24h":           failed24h,
		"failed":              failed,
		"oldestQueuedSeconds": oldestSec,
		"backlogAlert":        oldestSec > 1800,
		"byKind":              byKind,
	}
}
func (c *request) validateSettings(section string, v M, existing M) M {
	if hasNewOrChangedSensitiveKey(v, existing) {
		bad()
	}
	policyCheck(section, v)
	switch section {
	case "auth":
		if v.n("adminIdle") < 10 || v.n("adminIdle") > 120 || v.n("defaultQuota") < 0 {
			bad()
		}
		if v.has("requireAdminTotp") || v.has("forceAdminTotp") || v.has("requireAllTotp") || v.has("allowAdminOAuth") || v.has("oauthAutoMerge") {
			bad()
		}
		if v.has("requireUserTotp") {
			if _, ok := v["requireUserTotp"].(bool); !ok {
				bad()
			}
		}
		if v.has("oauthAutoRegister") {
			if _, ok := v["oauthAutoRegister"].(bool); !ok {
				bad()
			}
		}
		if v.has("shareByName") {
			if _, ok := v["shareByName"].(bool); !ok {
				bad()
			}
		}
		if v.has("emailReset") {
			if _, ok := v["emailReset"].(bool); !ok {
				bad()
			}
		}
		if v.has("minPasswordLength") {
			n, ok := parseNonNegativeSettingInt(v["minPasswordLength"])
			if !ok || n < defaultMinPasswordLength || n > maxConfigurableMinPasswordLength {
				fail(400, "invalid", "密码最小长度须为 10 至 64 之间的整数")
			}
		}
		if v.has("emailDomains") {
			normDomains, ok := validateAllowedEmailDomains(v["emailDomains"])
			if !ok {
				fail(400, "invalid", "公开注册允许的邮箱域名每项须为有效域名（例如 example.com，不含通配符或路径，最多 100 项）")
			}
			v["emailDomains"] = normDomains
		}
	case "storage":
		if v.has("packMiB") && (v.n("packMiB") < 1 || v.n("packMiB") > 16) || v.has("uploadDays") && (v.n("uploadDays") < 1 || v.n("uploadDays") > 30) {
			bad()
		}
		if v.n("maxVersions") < 1 || v.n("maxVersions") > 100 || v.n("trashDays") < 1 || v.n("trashDays") > 365 {
			bad()
		}
		if v.has("versionDays") {
			n, ok := parseNonNegativeSettingInt(v["versionDays"])
			if !ok || n > maxVersionRetentionDays {
				bad()
			}
			v["versionDays"] = n
		}
	case "links":
		if v.has("allowCreate") {
			if _, ok := v["allowCreate"].(bool); !ok {
				bad()
			}
		}
		if v.has("monthlyBytes") {
			n, ok := parseNonNegativeSettingInt(v["monthlyBytes"])
			if !ok {
				bad()
			}
			v["monthlyBytes"] = n
		}
		if v.has("bytesPerSecond") {
			n, ok := parseNonNegativeSettingInt(v["bytesPerSecond"])
			if !ok {
				bad()
			}
			v["bytesPerSecond"] = n
		}
		if v.has("monthlyAction") {
			act, ok := v["monthlyAction"].(string)
			if !ok || act != "reject" {
				bad()
			}
		}
		if v.n("defaultDays") < 1 || v.n("maxDays") < v.n("defaultDays") || v.n("maxDays") > 3650 {
			bad()
		}
		if v.has("remindDays") && v["remindDays"] != nil && (v.n("remindDays") < 0 || v.n("remindDays") > 30) {
			bad()
		}
		if v.has("visitDays") && (v.n("visitDays") < 1 || v.n("visitDays") > 365) {
			bad()
		}
		if v.has("truncateIp") {
			if _, ok := v["truncateIp"].(bool); !ok {
				bad()
			}
		}
		if v.has("roleExceptions") {
			v["roleExceptions"] = validateLinkRoleExceptions(v["roleExceptions"])
		}
		if v.has("blockHotlink") {
			if _, ok := v["blockHotlink"].(bool); !ok {
				bad()
			}
		}
		if v.has("refererWhitelist") {
			norm, ok := validateRefererWhitelist(v["refererWhitelist"])
			if !ok {
				fail(400, "invalid", "Referer 白名单每项须为完整来源（http:// 或 https://，不含路径、通配符或凭据）")
			}
			v["refererWhitelist"] = norm
		}
		if v.has("bundleMaxFiles") {
			n, ok := parsePositiveSettingInt(v["bundleMaxFiles"])
			if !ok {
				bad()
			}
			v["bundleMaxFiles"] = n
		}
		if v.has("bundleMaxBytes") {
			n, ok := parsePositiveSettingInt(v["bundleMaxBytes"])
			if !ok {
				bad()
			}
			v["bundleMaxBytes"] = n
		}
	case "captcha":
		if routing, ok := v["routes"].(map[string]any); ok {
			for scene, raw := range routing {
				switch scene {
				case "login", "email", "register", "reset", "unlock":
				default:
					bad()
				}
				name, ok := raw.(string)
				if !ok {
					bad()
				}
				if _, configured := captchaProviders[name]; !configured && name != "local" {
					unavailable()
				}
			}
		}
		if v.s("mode") != "local" {
			unavailable()
		}
	case "providers":
		v = c.validateProviderSettings(v, existing)
	case "media", "access", "backup", "audit":
		c.super()
	case "smtp":
		if v.b("enabled") {
			smtpConfig()
		}
		v = M{"enabled": v.b("enabled")}
	case "site":
		if v.s("siteName") == "" {
			bad()
		}
	}
	return v
}
func (c *request) dryRunValidateSettings(section string, v M) (ok bool, msg string, code string) {
	defer func() {
		if r := recover(); r != nil {
			ok = false
			switch p := r.(type) {
			case problem:
				msg, code = p.msg, p.code
			case problemDetail:
				msg, code = p.msg, p.code
			default:
				msg, code = "设置校验未通过", "invalid"
			}
		}
	}()
	c.validateSettings(section, v, c.settings(section))
	return true, "", ""
}
func detectLoweredProtections(section string, oldVals, newVals M) []string {
	var warns []string
	switch section {
	case "auth":
		if oldVals.b("requireUserTotp") && !newVals.b("requireUserTotp") {
			warns = append(warns, "已关闭普通用户强制开启二次验证，此变更会降低账号防护；已开启验证器的用户设置与恢复码保持不变")
		}
		if !oldVals.b("oauthAutoRegister") && newVals.b("oauthAutoRegister") {
			warns = append(warns, "已开启「第三方首次登录自动建号」（仅在公开注册与快捷登录同时开启时对未绑定普通用户生效；不自动合并已有账号，管理员仍仅限本地登录）")
		}
		if !oldVals.b("registration") && newVals.b("registration") {
			warns = append(warns, "已开启公开注册，访客将可按站点规则提交注册")
		}
		if oldVals.b("approval") && !newVals.b("approval") {
			warns = append(warns, "已关闭公开注册管理员审核，新注册账号将直接生效")
		}
		if !oldVals.b("emailLogin") && newVals.b("emailLogin") {
			warns = append(warns, "已开启邮箱验证码登录（管理员账号仍默认禁用）")
		}
		if (oldVals.n("loginLock") > 0 && newVals.n("loginLock") > oldVals.n("loginLock")) ||
			(oldVals.n("lockMinutes") > 0 && newVals.n("lockMinutes") > 0 && newVals.n("lockMinutes") < oldVals.n("lockMinutes")) {
			warns = append(warns, "登录防爆破锁定阈值已放宽，账号防护强度降低")
		}
	case "audit":
		if newVals.n("retentionDays") < oldVals.n("retentionDays") {
			warns = append(warns, fmt.Sprintf("审计日志保留期限已从 %d 天缩短为 %d 天，超出新期限的记录将在下次定时清理时移除", oldVals.n("retentionDays"), newVals.n("retentionDays")))
		}
	case "backup":
		if oldVals.b("enabled") && !newVals.b("enabled") {
			warns = append(warns, "已关闭自动备份/灾备，此变更会降低数据恢复防护")
		}
		if before, after := oldVals.n("retainDays"), newVals.n("retainDays"); after > 0 && after < before {
			warns = append(warns, fmt.Sprintf("备份保留期限已从 %d 天缩短为 %d 天，超期快照可能在下次日常清理时移除", before, after))
		}
		if before, after := oldVals.n("intervalHours"), newVals.n("intervalHours"); before > 0 && after > before {
			warns = append(warns, fmt.Sprintf("备份间隔已从 %d 小时延长为 %d 小时", before, after))
		}
		if len(warns) > 1 {
			return []string{strings.Join(warns, "；")}
		}
	case "links":
		if !oldVals.b("allowPermanent") && newVals.b("allowPermanent") {
			warns = append(warns, "已允许创建永久有效的公开分享链接")
		}
		if oldVals.n("maxDays") > 0 && newVals.n("maxDays") > oldVals.n("maxDays") {
			warns = append(warns, fmt.Sprintf("公开分享链接最长期限已从 %d 天放宽至 %d 天", oldVals.n("maxDays"), newVals.n("maxDays")))
		}
		if oldVals.b("blockHotlink") && !newVals.b("blockHotlink") {
			warns = append(warns, "已关闭公开链接外站引用拦截（防热链）")
		}
	case "storage":
		if oldVals.n("trashDays") > 0 && newVals.n("trashDays") < oldVals.n("trashDays") {
			warns = append(warns, fmt.Sprintf("回收站保留期限已从 %d 天缩短为 %d 天", oldVals.n("trashDays"), newVals.n("trashDays")))
		}
		if oldVals.n("maxVersions") > 0 && newVals.n("maxVersions") < oldVals.n("maxVersions") {
			warns = append(warns, fmt.Sprintf("文件历史版本保留数量上限已从 %d 降为 %d", oldVals.n("maxVersions"), newVals.n("maxVersions")))
		}
		if oldVals.n("versionDays") > 0 && newVals.n("versionDays") < oldVals.n("versionDays") {
			warns = append(warns, fmt.Sprintf("文件历史版本按天保留期限已从 %d 天缩短为 %d 天", oldVals.n("versionDays"), newVals.n("versionDays")))
		}
	case "providers":
		oldItems, _ := providerItemsMap(oldVals)
		newItems, hasNew := providerItemsMap(newVals)
		if hasNew {
			for _, sp := range allProviderSpecs() {
				ni := newItems[sp.ID]
				oi := oldItems[sp.ID]
				if ni != nil && ni.b("allowRegister") && (oi == nil || !oi.b("allowRegister")) {
					warns = append(warns, fmt.Sprintf("已为快捷登录渠道「%s」开启「允许公开注册」（仍须与公开注册及第三方首次登录自动建号同时开启方生效）", sp.Name))
				}
			}
		}
	}
	return warns
}
func (c *request) save(section string, v M, version int64) M {
	oldVals := c.settings(section)
	revokePerProvider := section == "providers" && v.b("revokeSessions")
	v = c.validateSettings(section, v, oldVals)
	if section == "providers" {
		if !v.b("enabled") {
			c.rows("delete from sessions where method not in ('password','email','totp');delete from challenges where (purpose='totp' and split_part(payload,'|',1) not in ('password','email','')) or purpose='oauth-register'")
			c.queueEvictNonLocalSessions("session_revoked")
		} else if revokePerProvider {
			for _, sp := range allProviderSpecs() {
				if isProviderEffectivelyEnabled(sp.ID, oldVals) && !isProviderEffectivelyEnabled(sp.ID, v) {
					c.detachProviderSessions(sp.ID, v)
				}
			}
		}
	}
	if c.one("insert into history(section,actor,version,vals,after_vals,ip) select section,$2,version,vals,$4::jsonb,$5 from settings where section=$1 and version=$3 returning id", section, c.uid, version, jsonStr(v), c.auditIP()) == nil {
		conflict()
	}
	saved := c.one(`update settings set vals=$2,version=version+1 where section=$1 returning version,vals "values"`, section, jsonStr(v))
	diffs, _ := computeSettingDiff(section, oldVals, v)
	changedKeys := make([]string, 0, len(diffs))
	for _, d := range diffs {
		changedKeys = append(changedKeys, d.s("key"))
	}
	c.auditWith("settings-update", section, "success", M{
		"section":     section,
		"fromVersion": version,
		"toVersion":   saved.n("version"),
		"changedKeys": changedKeys,
	})
	if section == "auth" && oldVals.b("requireUserTotp") && !v.b("requireUserTotp") {
		c.rows("delete from challenges where purpose='totp-setup'")
	}
	if warns := detectLoweredProtections(section, oldVals, v); len(warns) > 0 {
		for _, w := range warns {
			c.notifyRole("superadmin", w)
		}
		saved["protectionWarnings"] = warns
	}
	return saved
}
func (c *request) manageUser(key, op, sub string) any {
	m := c.data
	if key == "" {
		if c.method == "GET" {
			q := strings.TrimSpace(c.q("q"))
			if utf8.RuneCountInString(q) > 100 {
				bad()
			}
			status := c.q("status")
			switch status {
			case "", "active", "pending", "disabled", "pending_delete":
			default:
				bad()
			}
			role := c.q("role")
			switch role {
			case "", "user", "admin", "superadmin":
			default:
				bad()
			}
			totpFilter := c.q("totp")
			switch totpFilter {
			case "", "enabled", "disabled":
			default:
				bad()
			}
			usageFilter := c.q("usage")
			switch usageFilter {
			case "", "normal", "high", "critical", "unlimited":
			default:
				bad()
			}
			lim := int64(50)
			if rawLim := c.q("limit"); rawLim != "" {
				lim = number(rawLim)
				if lim < 1 || lim > 200 {
					bad()
				}
			}
			page := int64(1)
			if rawPage := c.q("page"); rawPage != "" {
				page = number(rawPage)
				if page < 1 {
					bad()
				}
			}
			offset := (page - 1) * lim
			cte := `with uq as (
				select id,username,display_name,role,status,email,verified,quota,pool,preferences,link_policy,password,totp,avatar_id,
					accepted_terms_version,accepted_terms_at,accepted_terms_lang,delete_after,status_changed_at,created,
					(select coalesce(sum(b.size),0) from files f join versions v on v.file=f.id join blobs b on v.blob=b.id where f.owner=users.id) used,
					coalesce(
						(select max(seen) from sessions where uid=users.id),
						(select max(created) from audit where actor=users.id and action='login')
					) last_login
				from users
			)`
			where := ` where ($1='' or strpos(lower(username),lower($1))>0 or strpos(lower(display_name),lower($1))>0 or strpos(lower(email),lower($1))>0)
				and ($2='' or status=$2)
				and ($3='' or role=$3)
				and ($4='' or ($4='enabled' and totp<>'') or ($4='disabled' and totp=''))
				and ($5='' or ($5='unlimited' and quota=0) or ($5='critical' and quota>0 and used::numeric*100>=quota::numeric*95) or ($5='high' and quota>0 and used::numeric*100>=quota::numeric*80) or ($5='normal' and quota>0 and used::numeric*100<quota::numeric*80))`
			selectCols := `id,username,display_name "displayName",role,status,email,verified,quota,coalesce(pool,'') "poolId",preferences,link_policy "linkPolicyOverride",password<>'' "hasPassword",totp<>'' totp,avatar_id<>'' "hasAvatar",case when avatar_id<>'' then '/api/v1/users/'||id||'/avatar?v='||avatar_id else '' end "avatarUrl",accepted_terms_version "acceptedTermsVersion",accepted_terms_at "acceptedTermsAt",accepted_terms_lang "acceptedTermsLang",delete_after "deleteAfter",status_changed_at "statusChangedAt",created "createdAt",used,last_login "lastLoginAt"`
			orderBy := ` order by (status='pending') desc, created desc, id asc`
			if status == "pending" {
				orderBy = ` order by created asc, id asc`
			}
			rows := c.rows(cte+" select "+selectCols+" from uq"+where+orderBy+" limit $6 offset $7", q, status, role, totpFilter, usageFilter, lim+1, offset)
			hasMore := int64(len(rows)) > lim
			if hasMore {
				rows = rows[:lim]
			}
			linksCfg := c.settings("links")
			for _, u := range rows {
				u["effectiveLinkPolicy"] = effectiveLinkPolicyForUser(linksCfg, u.s("role"), u["linkPolicyOverride"])
			}
			c.enrichAdminUsersPoolInfo(rows)
			total := c.one(cte+" select count(*) n from uq"+where, q, status, role, totpFilter, usageFilter).n("n")
			pendingCount := c.one("select count(*) n from users where status='pending'").n("n")
			pendingDeleteCount := c.one("select count(*) n from users where status='pending_delete'").n("n")
			return M{
				"items":              rows,
				"total":              total,
				"page":               page,
				"limit":              lim,
				"hasMore":            hasMore,
				"pendingCount":       pendingCount,
				"pendingDeleteCount": pendingDeleteCount,
			}
		}
		if c.method == "POST" {
			role := fallback(m.s("role"), "user")
			if role != "user" {
				c.super()
				if role != "admin" {
					bad()
				}
			}
			if m.s("password") == "" {
				return c.createManagedUserWithoutPassword(role)
			}
			return c.create(role, "active")
		}
		bad()
	}
	u := c.user(key)
	if op == "sessions" {
		if key == c.uid {
			deny()
		}
		if u.s("role") != "user" {
			c.super()
		}
		switch {
		case c.method == "GET" && sub == "":
			return M{
				"items": c.rows(`select id,method,agent,created "createdAt",seen "lastSeen",expires "expiresAt",'unknown'::text region
					from sessions where uid=$1 and expires>now() order by seen desc,id asc`, key),
				"geoStatus": offlineGeoStatus(),
			}
		case c.method == "DELETE" && sub != "":
			require(c.one("delete from sessions where uid=$1 and id=$2 returning id", key, sub))
			c.rows("delete from challenges where digest=$1 and purpose='totp-setup' and subject=$2", totpSetupDigest(sub), key)
			c.queueEvictSession(sub, "session_revoked")
			c.auditWith("admin-revoke-session", key, "success", M{"sessionId": sub})
			c.notify(key, "管理员已强制下线您的一个登录设备")
			return nil
		default:
			bad()
		}
	}
	linksCfg := c.settings("links")
	u["effectiveLinkPolicy"] = effectiveLinkPolicyForUser(linksCfg, u.s("role"), u["linkPolicyOverride"])
	c.enrichAdminUsersPoolInfo([]M{u})
	if c.method == "GET" {
		if op != "" {
			bad()
		}
		u["identities"] = c.rows(`select provider,created "createdAt" from identities where uid=$1 order by created asc`, key)
		if c.role == "superadmin" || u.s("role") == "user" || key == c.uid {
			u["recentActivity"] = c.rows(`select action,coalesce(result,'success') result,coalesce(ip,'') ip,created "createdAt"
				from audit where actor=$1 or target=$1 order by created desc,id desc limit 10`, key)
		}
		return u
	}
	if key == c.uid {
		deny()
	}
	if u.s("role") != "user" {
		c.super()
	}
	switch c.method {
	case "PATCH":
		if m.has("language") || m.has("preferences") {
			fail(403, "forbidden", "管理员不能修改他人的界面语言或个人偏好设置")
		}
		if m.has("expectedStatus") && m.s("expectedStatus") != u.s("status") {
			failExtra(409, "conflict", "用户状态已变更，请刷新后重试", M{"status": u.s("status")})
		}
		if m.has("role") {
			c.super()
			c.recent()
			if len(m) != 1 || !(m.s("role") == "admin" || m.s("role") == "user" || m.s("role") == "superadmin") {
				bad()
			}
			if m.s("role") != "superadmin" {
				c.guardLastActiveSuperadmin(u)
			}
			c.rows("update users set role=$2 where id=$1", key, m.s("role"))
		}
		if m.has("status") {
			prevStatus := u.s("status")
			if prevStatus == "pending_delete" {
				failExtra(409, "conflict", "该用户处于待删除状态，请使用「撤销删除」恢复账号", M{"status": prevStatus})
			}
			switch m.s("status") {
			case "active", "disabled", "pending":
			default:
				bad()
			}
			if m.s("status") != "active" {
				c.guardLastActiveSuperadmin(u)
			}
			if m.s("status") == "disabled" && prevStatus != "disabled" {
				c.recent()
			}
			if m.has("expectedStatus") {
				if c.one("update users set status=$2,status_changed_at=now() where id=$1 and status=$3 returning id", key, m.s("status"), m.s("expectedStatus")) == nil {
					failExtra(409, "conflict", "用户状态已变更，请刷新后重试", M{"status": prevStatus})
				}
			} else {
				c.rows("update users set status=$2,status_changed_at=now() where id=$1", key, m.s("status"))
			}
			if (prevStatus == "active") != (m.s("status") == "active") {
				c.notifyOwnerShareesStatus(key, m.s("status") == "active")
			}
		}
		if m.has("status") || m.has("role") {
			c.rows("delete from sessions where uid=$1", key)
			c.rows("delete from challenges where subject=$1", key)
			c.queueEvictUser(key, "auth_changed")
		}
		if m.has("poolId") {
			c.super()
			pid := strings.TrimSpace(m.s("poolId"))
			if pid != "" {
				require(c.one("select id from pools where id=$1", pid))
				c.saveUserPoolRule(key, []string{pid}, false)
			} else {
				c.saveUserPoolRule(key, []string{}, false)
			}
		}
		if m.has("poolRule") {
			c.super()
			rawRule := m["poolRule"]
			if rawRule == nil {
				c.saveUserPoolRule(key, []string{}, false)
			} else {
				rm, ok := asSettingMap(rawRule)
				if !ok {
					bad()
				}
				pids := c.validatePoolIDList(rm["poolIds"])
				c.saveUserPoolRule(key, pids, rm.b("allowOverflow"))
			}
		}
		if m.has("groupId") {
			c.super()
			nextGID := strings.TrimSpace(m.s("groupId"))
			prev := c.one("select group_id from user_group_members where uid=$1", key)
			prevGID := ""
			if prev != nil {
				prevGID = prev.s("group_id")
			}
			if nextGID == "" {
				c.rows("delete from user_group_members where uid=$1", key)
			} else {
				require(c.one("select id from user_groups where id=$1", nextGID))
				c.rows(`insert into user_group_members(uid,group_id) values($1,$2)
					on conflict(uid) do update set group_id=excluded.group_id,created=now()`, key, nextGID)
			}
			if prevGID != nextGID {
				c.auditWith("user-group-update", key, "success", M{"fromGroupId": prevGID, "toGroupId": nextGID})
			}
		}
		if m.has("quota") {
			if c.role != "superadmin" {
				c.recent()
			}
			if m.n("quota") < 0 {
				bad()
			}
			c.rows("update users set quota=$2 where id=$1", key, m.n("quota"))
		}
		if m.has("displayName") {
			c.rows("update users set display_name=$2 where id=$1", key, validateDisplayName(m.s("displayName")))
		}
		if m.has("email") {
			c.recent()
			newEmail := strings.ToLower(strings.TrimSpace(m.s("email")))
			address(newEmail)
			oldEmail := strings.TrimSpace(u.s("email"))
			if !strings.EqualFold(oldEmail, newEmail) {
				if c.one("select id from users where id<>$1 and email<>'' and lower(email)=lower($2)", key, newEmail) != nil {
					fail(400, "email_in_use", "邮箱已被使用")
				}
				c.rows("update users set email=$2,verified=false where id=$1", key, newEmail)
				c.auditWith("admin-user-email-update", key, "success", M{"verifiedReset": true})
				c.notify(key, "管理员已修改您的账号邮箱，新邮箱当前为未验证状态")
				if u.b("verified") && validEmailFormat(oldEmail) && c.settings("smtp").b("enabled") {
					actor := c.uid
					brand, logo := c.siteBrandAndLogo()
					rm := renderMailTemplate(mailKindSecurity, c.mailLangForUser(key), brand, mailTemplateParams{SecurityEvent: "admin_email_updated"}, logo != nil)
					c.onCommit = append(c.onCommit, func() {
						sendSecurityNoticeMIMEBestEffort(oldEmail, rm, logo, actor)
					})
				}
			}
		}
		var shortenedLinks, ownersNotified int64
		if m.has("linkPolicy") || m.has("linkPolicyOverride") {
			c.super()
			rawLP := m["linkPolicy"]
			if !m.has("linkPolicy") {
				rawLP = m["linkPolicyOverride"]
			}
			beforeLP := u["linkPolicyOverride"]
			cleanLP := validateUserLinkPolicyOverride(rawLP)
			c.rows("update users set link_policy=$2::jsonb where id=$1", key, jsonStr(cleanLP))
			newEff := effectiveLinkPolicyForUser(linksCfg, u.s("role"), cleanLP)
			c.auditWith("user-link-policy-update", key, "success", M{
				"before":    beforeLP,
				"after":     cleanLP,
				"effective": newEff,
			})
			if m.b("shortenExisting") {
				shortenedLinks, ownersNotified = c.shortenExistingLinksForPolicyScoped(linksCfg, key)
			}
		}
		updated := c.user(key)
		updated["effectiveLinkPolicy"] = effectiveLinkPolicyForUser(linksCfg, updated.s("role"), updated["linkPolicyOverride"])
		c.enrichAdminUsersPoolInfo([]M{updated})
		if m.b("shortenExisting") && (m.has("linkPolicy") || m.has("linkPolicyOverride")) {
			updated["shortenedCount"] = shortenedLinks
			updated["ownersNotified"] = ownersNotified
		}
		return updated
	case "DELETE":
		if op == "avatar" {
			return c.clearUserAvatar(key)
		}
		if op != "" {
			bad()
		}
		c.recent()
		c.guardLastActiveSuperadmin(u)
		oldAvatar := c.one("select avatar_id from users where id=$1", key).s("avatar_id")
		c.rows("delete from users where id=$1", key)
		c.queueEvictUser(key, "auth_changed")
		c.scheduleRemoveAvatar(oldAvatar)
		return nil
	case "POST":
		switch op {
		case "approve":
			if c.one("update users set status='active',status_changed_at=now() where id=$1 and status='pending' returning id", key) == nil {
				failExtra(409, "conflict", "该用户状态已变更，不再处于待审核状态", M{"status": u.s("status")})
			}
			c.rows("delete from sessions where uid=$1", key)
			c.rows("delete from challenges where subject=$1", key)
			c.queueEvictUser(key, "auth_changed")
			c.audit("user-approve", key)
			c.notify(key, "您的账号注册申请已通过管理员审核，现在可以正常登录使用")
			if approvedEmail := strings.TrimSpace(u.s("email")); validEmailFormat(approvedEmail) && c.settings("smtp").b("enabled") {
				actor := c.uid
				brand, logo := c.siteBrandAndLogo()
				rm := renderMailTemplate(mailKindSecurity, c.mailLangForUser(key), brand, mailTemplateParams{SecurityEvent: "account_approved"}, logo != nil)
				c.onCommit = append(c.onCommit, func() {
					sendSecurityNoticeMIMEBestEffort(approvedEmail, rm, logo, actor)
				})
			}
			out := c.user(key)
			out["decision"] = "approved"
			return out
		case "reject":
			if c.one("update users set status='disabled',status_changed_at=now() where id=$1 and status='pending' returning id", key) == nil {
				failExtra(409, "conflict", "该用户状态已变更，不再处于待审核状态", M{"status": u.s("status")})
			}
			c.rows("delete from sessions where uid=$1", key)
			c.rows("delete from challenges where subject=$1", key)
			c.queueEvictUser(key, "auth_changed")
			c.audit("user-reject", key)
			out := c.user(key)
			out["decision"] = "rejected"
			return out
		case "schedule-delete":
			c.recent()
			c.guardLastActiveSuperadmin(u)
			curSt := u.s("status")
			if curSt != "active" && curSt != "disabled" {
				failExtra(409, "conflict", "仅正常或已停用账号可计划删除", M{"status": curSt})
			}
			targetEmail := strings.TrimSpace(u.s("email"))
			confirmEmail := strings.TrimSpace(m.s("confirmEmail"))
			confirmUsername := strings.TrimSpace(m.s("confirmUsername"))
			if targetEmail != "" {
				if !strings.EqualFold(confirmEmail, targetEmail) {
					fail(400, "confirm_mismatch", "请输入该用户的完整邮箱地址以确认删除")
				}
			} else {
				given := fallback(confirmUsername, confirmEmail)
				if !strings.EqualFold(given, u.s("username")) {
					fail(400, "confirm_mismatch", "该账号未设置邮箱，请输入其完整用户名以确认删除")
				}
			}
			reason := strings.TrimSpace(m.s("reason"))
			if utf8.RuneCountInString(reason) > 200 {
				fail(400, "invalid", "操作原因不能超过 200 个字符")
			}
			if c.one("update users set status='pending_delete',delete_after=now()+interval '7 days',status_changed_at=now() where id=$1 and status in ('active','disabled') returning id", key) == nil {
				failExtra(409, "conflict", "该用户状态已变更，请刷新后重试", M{"status": u.s("status")})
			}
			c.rows("delete from sessions where uid=$1", key)
			c.rows("delete from challenges where subject=$1", key)
			c.queueEvictUser(key, "auth_changed")
			if curSt == "active" {
				c.notifyOwnerShareesStatus(key, false)
			}
			summary := M{"graceDays": 7, "previousStatus": curSt}
			if reason != "" {
				summary["reason"] = reason
			}
			c.auditWith("user-schedule-delete", key, "success", summary)
			out := c.user(key)
			out["graceDays"] = int64(7)
			return out
		case "cancel-delete":
			if c.one("update users set status='active',delete_after=null,status_changed_at=now() where id=$1 and status='pending_delete' returning id", key) == nil {
				failExtra(409, "conflict", "该用户当前不处于待删除状态", M{"status": u.s("status")})
			}
			c.notifyOwnerShareesStatus(key, true)
			c.audit("user-cancel-delete", key)
			c.notify(key, "管理员已撤销您账号的删除计划，账号、原有文件及未过期的分享设置已恢复正常")
			return c.user(key)
		case "unlock":
			c.recent()
			c.rows("delete from login_attempts where subject=$1", key)
			return nil
		case "reset":
			c.recent()
			reason := strings.TrimSpace(m.s("reason"))
			if utf8.RuneCountInString(reason) > 200 {
				fail(400, "invalid", "签发原因不能超过 200 个字符")
			}
			if !u.b("hasPassword") && strings.TrimSpace(u.s("email")) == "" {
				fail(400, "email_required", "该账号尚无密码且未设置邮箱，请先在编辑用户中填写邮箱后再签发重置链接")
			}
			unbindProvider := strings.TrimSpace(m.s("unbindProvider"))
			if unbindProvider != "" {
				if c.one("delete from identities where uid=$1 and provider=$2 returning provider", key, unbindProvider) == nil {
					fail(404, "not_found", "该用户未绑定指定的第三方身份")
				}
				c.detach(key, unbindProvider)
				c.auditWith("unbind", key, "success", M{"provider": unbindProvider, "byAdmin": true})
			}
			sendEmail := m.b("sendEmail")
			targetEmail := strings.TrimSpace(u.s("email"))
			if sendEmail {
				if !c.settings("smtp").b("enabled") {
					fail(503, "smtp", "邮件未开启")
				}
				if !u.b("verified") || !validEmailFormat(targetEmail) {
					fail(400, "email_unverified", "仅可发送到该用户的已验证邮箱")
				}
			}
			t := id()
			resetURL := publicOrigin() + "/reset?token=" + t
			c.rows("delete from challenges where subject=$1 and purpose='reset-token'", key)
			c.rows("insert into challenges(digest,purpose,subject,expires) values($1,'reset-token',$2,now()+interval '15 minutes')", digest(t), key)
			summary := M{"expiresMinutes": 15}
			if reason != "" {
				summary["reason"] = reason
			}
			if unbindProvider != "" {
				summary["unbindProvider"] = unbindProvider
			}
			if sendEmail {
				brand, logo := c.siteBrandAndLogo()
				rm := renderMailTemplate(mailKindResetLink, c.mailLangForUser(key), brand, mailTemplateParams{URL: resetURL, ValidMinutes: 15}, logo != nil)
				sendLoggedMIME(targetEmail, rm, logo, "reset", c.uid)
				summary["emailed"] = true
			}
			c.auditWith("password-reset-issue", key, "success", summary)
			out := M{"token": t, "url": resetURL, "expiresIn": 900, "emailed": sendEmail}
			if unbindProvider != "" {
				c.notify(key, fmt.Sprintf("管理员已解除快捷登录方式（%s）", unbindProvider))
				out["unboundProvider"] = unbindProvider
			}
			return out
		case "clear-totp":
			c.super()
			c.recent()
			c.rows("update users set totp='',last_step=-1,recovery='[]' where id=$1", key)
			c.audit("admin-clear-totp", key)
			c.notify(key, "管理员已重置您的账号二次验证并下线全部设备，请确认安全并按需重新开启")
			if u.b("verified") && validEmailFormat(u.s("email")) && c.settings("smtp").b("enabled") {
				toEmail := strings.TrimSpace(u.s("email"))
				actor := c.uid
				brand, logo := c.siteBrandAndLogo()
				rm := renderMailTemplate(mailKindSecurity, c.mailLangForUser(key), brand, mailTemplateParams{SecurityEvent: "admin_clear_totp"}, logo != nil)
				c.onCommit = append(c.onCommit, func() {
					sendSecurityNoticeMIMEBestEffort(toEmail, rm, logo, actor)
				})
			}
		case "revoke":
			c.audit("admin-revoke-sessions", key)
			c.notify(key, "管理员已强制下线您的全部登录设备")
		default:
			bad()
		}
		c.rows("delete from sessions where uid=$1", key)
		c.rows("delete from challenges where subject=$1", key)
		c.queueEvictUser(key, "auth_changed")
		return nil
	}
	bad()
	return nil
}

func (c *request) guardLastActiveSuperadmin(u M) {
	if u.s("role") == "superadmin" && u.s("status") == "active" &&
		c.one("select count(*) n from users where role='superadmin' and status='active' and id<>$1", u.s("id")).n("n") < 1 {
		fail(409, "last_superadmin", "系统至少须保留一位可用的超级管理员")
	}
}

// notifyOwnerShareesStatus pushes FILE-13 share-revoked / share signals to active sharees
// when a folder owner's account transitions between active and disabled/pending_delete so
// live and reconnecting tabs promptly drop hidden shares or restore them on recovery.
func (c *request) notifyOwnerShareesStatus(ownerID string, active bool) {
	act := "share-revoked"
	if active {
		act = "share"
	}
	for _, r := range c.rows(`select distinct s.uid
		from shares s
		join files f on f.id=s.file
		join users u on u.id=s.uid and u.status='active'
		where f.owner=$1 and f.deleted is null and s.uid<>$1`, ownerID) {
		if su := r.s("uid"); su != "" {
			c.change(su, "", act)
		}
	}
}
