// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/csv"
	"fmt"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed migrations/audit_001.sql
var auditMigration string

func (d *db) auditSchema() {
	if d.one("select v from storage_revision where v=11") == nil {
		d.rows(auditMigration)
		d.rows("insert into storage_revision values(11)")
	}
}

func (d *db) auditRetentionDays() int64 {
	if r := d.one("select vals from settings where section='audit'"); r != nil {
		if v, ok := r["vals"].(map[string]any); ok {
			days := M(v).n("retentionDays")
			if days >= 90 && days <= 1095 {
				return days
			}
		}
	}
	return 365
}

func (d *db) auditTruncateIP() bool {
	if r := d.one("select vals from settings where section='audit'"); r != nil {
		if v, ok := r["vals"].(map[string]any); ok {
			return M(v).b("truncateIp")
		}
	}
	return false
}

func (d *db) cleanExpiredAudit() {
	d.rows("delete from audit where created<now()-make_interval(days=>$1)", d.auditRetentionDays())
}

var sensitiveSettingKeyPattern = regexp.MustCompile(`(?i)(password|secret|token|key|credential|private|cookie|dsn|passphrase|apikey|api_key)`)

func isSensitiveSettingKey(k string) bool {
	// minPasswordLength is a non-secret numeric policy threshold (10..64, ADM-04), never a credential.
	if k == "minPasswordLength" {
		return false
	}
	return sensitiveSettingKeyPattern.MatchString(k)
}

func hasSensitiveKeyRecursive(val any) bool {
	switch x := val.(type) {
	case map[string]any:
		for k, v := range x {
			if isSensitiveSettingKey(k) || hasSensitiveKeyRecursive(v) {
				return true
			}
		}
	case M:
		for k, v := range x {
			if isSensitiveSettingKey(k) || hasSensitiveKeyRecursive(v) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if hasSensitiveKeyRecursive(item) {
				return true
			}
		}
	}
	return false
}

func hasNewOrChangedSensitiveKey(val, existing any) bool {
	switch x := val.(type) {
	case map[string]any:
		var exMap map[string]any
		switch em := existing.(type) {
		case map[string]any:
			exMap = em
		case M:
			exMap = map[string]any(em)
		}
		for k, v := range x {
			var exVal any
			hasEx := false
			if exMap != nil {
				exVal, hasEx = exMap[k]
			}
			if isSensitiveSettingKey(k) {
				if !hasEx || canonicalSettingJSON(exVal) != canonicalSettingJSON(v) {
					return true
				}
				continue
			}
			if hasNewOrChangedSensitiveKey(v, exVal) {
				return true
			}
		}
	case M:
		return hasNewOrChangedSensitiveKey(map[string]any(x), existing)
	case []any:
		if hasSensitiveKeyRecursive(x) {
			if canonicalSettingJSON(x) != canonicalSettingJSON(existing) {
				return true
			}
		}
	}
	return false
}

func sanitizeValue(section, key string, val any, summarizeBackground bool) (any, int) {
	if summarizeBackground && section == "site" && key == "background" {
		if s, ok := val.(string); ok {
			if s == "" {
				return "", 0
			}
			return fmt.Sprintf("[custom-background sha256:%s %dB]", digest(s)[:8], len(s)), 0
		}
	}
	switch x := val.(type) {
	case map[string]any:
		out := M{}
		omitted := 0
		for k, v := range x {
			if isSensitiveSettingKey(k) {
				omitted++
				continue
			}
			sv, o := sanitizeValue(section, k, v, summarizeBackground)
			out[k] = sv
			omitted += o
		}
		return out, omitted
	case M:
		return sanitizeValue(section, key, map[string]any(x), summarizeBackground)
	case []any:
		out := make([]any, 0, len(x))
		omitted := 0
		for _, item := range x {
			sv, o := sanitizeValue(section, "", item, summarizeBackground)
			out = append(out, sv)
			omitted += o
		}
		return out, omitted
	default:
		return val, 0
	}
}

func sanitizeSettingsMap(section string, raw map[string]any) (M, int) {
	if raw == nil {
		return M{}, 0
	}
	res, omitted := sanitizeValue(section, "", raw, true)
	if m, ok := res.(M); ok {
		return m, omitted
	}
	return M{}, omitted
}

func stripSensitiveMap(raw map[string]any) (M, int) {
	if raw == nil {
		return M{}, 0
	}
	res, omitted := sanitizeValue("", "", raw, false)
	if m, ok := res.(M); ok {
		return m, omitted
	}
	return M{}, omitted
}

func canonicalSettingJSON(v any) string {
	return jsonStr(v)
}

func computeSettingDiff(section string, fromRaw, toRaw map[string]any) ([]M, int) {
	fromClean, o1 := sanitizeSettingsMap(section, fromRaw)
	toClean, o2 := sanitizeSettingsMap(section, toRaw)
	keySet := map[string]bool{}
	for k := range fromClean {
		keySet[k] = true
	}
	for k := range toClean {
		keySet[k] = true
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	diff := make([]M, 0)
	for _, k := range keys {
		fv, hasF := fromClean[k]
		tv, hasT := toClean[k]
		if hasF == hasT && canonicalSettingJSON(fv) == canonicalSettingJSON(tv) {
			continue
		}
		diff = append(diff, M{
			"key":       k,
			"before":    fv,
			"after":     tv,
			"hasBefore": hasF,
			"hasAfter":  hasT,
		})
	}
	return diff, o1 + o2
}

func mergePreserveSensitive(curVal, histVal any) (any, int) {
	switch hm := histVal.(type) {
	case map[string]any:
		var cm map[string]any
		switch x := curVal.(type) {
		case map[string]any:
			cm = x
		case M:
			cm = map[string]any(x)
		}
		out := M{}
		skipped := 0
		for k, v := range cm {
			if isSensitiveSettingKey(k) {
				out[k] = v
			}
		}
		for k, hv := range hm {
			if isSensitiveSettingKey(k) {
				skipped++
				continue
			}
			var cv any
			if cm != nil {
				cv = cm[k]
			}
			mv, s := mergePreserveSensitive(cv, hv)
			out[k] = mv
			skipped += s
		}
		return out, skipped
	case M:
		return mergePreserveSensitive(curVal, map[string]any(hm))
	case []any:
		if hasSensitiveKeyRecursive(hm) {
			if curVal != nil {
				return curVal, 1
			}
			clean, o := sanitizeValue("", "", hm, false)
			return clean, max(o, 1)
		}
		return hm, 0
	default:
		return histVal, 0
	}
}

// buildRestoreTarget merges only non-sensitive keys present in histRaw onto a copy of
// currentRaw so older snapshots never wipe newly-introduced unrelated keys and never
// overwrite real server-side sensitive values with redacted placeholders.
func buildRestoreTarget(section string, currentRaw, histRaw map[string]any) (merged M, changedKeys []string, preservedKeys []string, skippedSensitive int) {
	merged = M{}
	for k, v := range currentRaw {
		merged[k] = v
	}
	histKeys := make([]string, 0, len(histRaw))
	for k := range histRaw {
		histKeys = append(histKeys, k)
	}
	sort.Strings(histKeys)
	for _, k := range histKeys {
		if isSensitiveSettingKey(k) {
			skippedSensitive++
			continue
		}
		cv, hasC := currentRaw[k]
		hv, sk := mergePreserveSensitive(cv, histRaw[k])
		skippedSensitive += sk
		merged[k] = hv
		if !hasC || canonicalSettingJSON(cv) != canonicalSettingJSON(hv) {
			changedKeys = append(changedKeys, k)
		}
	}
	curKeys := make([]string, 0, len(currentRaw))
	for k := range currentRaw {
		curKeys = append(curKeys, k)
	}
	sort.Strings(curKeys)
	for _, k := range curKeys {
		if isSensitiveSettingKey(k) {
			continue
		}
		if _, inHist := histRaw[k]; !inHist {
			preservedKeys = append(preservedKeys, k)
		}
	}
	return merged, changedKeys, preservedKeys, skippedSensitive
}

func (c *request) auditIP() string {
	if c.r == nil {
		return ""
	}
	// Uses direct peer RemoteAddr by default; accepts single normalized X-Forwarded-For only when
	// DRIVE_TRUST_LOCAL_PROXY=1 and the direct peer is loopback (127.0.0.1 / ::1).
	return formatVisitIP(c.clientIPString(), c.auditTruncateIP())
}

func (c *request) auditWith(action, target, result string, summary M) {
	cleanSummary := M{}
	if summary != nil {
		cleanSummary, _ = sanitizeSettingsMap("", summary)
		// Preserve safe non-sensitive audit field-name lists (changedKeys / preservedKeys),
		// whose key names contain "key" only as metadata labels rather than secret values.
		for _, metaKey := range []string{"changedKeys", "preservedKeys"} {
			if raw, ok := summary[metaKey]; ok {
				if names, ok := raw.([]string); ok {
					safeNames := make([]string, 0, len(names))
					for _, n := range names {
						if !isSensitiveSettingKey(n) {
							safeNames = append(safeNames, n)
						}
					}
					cleanSummary[metaKey] = safeNames
				}
			}
		}
	}
	role := c.role
	if role == "" && c.uid == "system" {
		role = "system"
	}
	c.rows("insert into audit(actor,role,ip,action,target,result,summary) values($1,$2,$3,$4,$5,$6,$7::jsonb)",
		c.uid, role, c.auditIP(), action, target, result, jsonStr(cleanSummary))
}

var protocols = []string{"webdav", "sftp", "s3", "ftps", "smb", "nfs"}

func protocolGrid() M {
	m := M{}
	for _, p := range protocols {
		for _, d := range []string{"device", "external"} {
			m[p+"."+d] = M{"admitted": false, "enabled": false, "default": false}
		}
	}
	return m
}
func allowed(active, admitted, enabled, byDefault bool, override string) bool {
	if !active || !admitted || !enabled {
		return false
	}
	return override == "allow" || override == "inherit" && byDefault
}
func (c *request) permissions(uid string) M {
	u := c.user(uid)
	defaults := c.settings("access")
	grid := protocolGrid()
	choices := map[string]string{}
	for _, r := range c.rows("select * from protocol_rules where uid=$1", uid) {
		choices[r.s("protocol")+"."+r.s("direction")] = r.s("decision")
	}
	for k, v := range grid {
		cell := v.(M)
		settings, _ := defaults[k].(map[string]any)
		for _, f := range []string{"enabled", "default"} {
			cell[f] = settings[f] == true
		}
		decision := fallback(choices[k], "inherit")
		cell["decision"] = decision
		cell["allowed"] = allowed(u.s("status") == "active", cell.b("admitted"), cell.b("enabled"), cell.b("default"), decision)
	}
	return grid
}
func (c *request) rules(uid string) any {
	c.super()
	if c.method == "GET" && uid != "" {
		return c.permissions(uid)
	}
	if c.method != "PATCH" {
		bad()
	}
	ids, _ := c.data["ids"].([]any)
	if uid != "" {
		ids = []any{uid}
	}
	if len(ids) == 0 || len(ids) > 500 {
		bad()
	}
	updates, ok := c.data["rules"].(map[string]any)
	if !ok {
		bad()
	}
	for _, raw := range ids {
		target, ok := raw.(string)
		if !ok {
			bad()
		}
		require(c.one("select id from users where id=$1", target))
		for k, v := range updates {
			if !protocolGrid().has(k) {
				bad()
			}
			protocol, direction, _ := strings.Cut(k, ".")
			switch v {
			case "inherit":
				c.rows("delete from protocol_rules where uid=$1 and protocol=$2 and direction=$3", target, protocol, direction)
			case "allow", "deny":
				c.rows("insert into protocol_rules values($1,$2,$3,$4) on conflict(uid,protocol,direction) do update set decision=excluded.decision", target, protocol, direction, v)
			default:
				bad()
			}
		}
		c.notify(target, "管理员更新了协议访问规则")
		c.audit("permissions", target)
	}
	return nil
}
func csvCell(v string) string {
	trimmed := strings.TrimLeft(v, " ")
	if strings.ContainsAny(v, "\r\n\t") || len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + v
	}
	return v
}
var auditExportLimit int64 = 10000

func (c *request) writeCSV(filename string, cols []string, rows []M) {
	c.w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	c.w.Header().Set("Content-Disposition", "attachment; filename="+filename)
	c.w.Header().Set("Cache-Control", "private, no-store")
	c.after = func() {
		out := csv.NewWriter(c.w)
		defer out.Flush()
		out.Write(cols)
		for _, r := range rows {
			line := make([]string, 0, len(cols))
			for _, k := range cols {
				line = append(line, csvCell(r.s(k)))
			}
			if out.Write(line) != nil {
				return
			}
		}
	}
}
func (c *request) audits(export bool) any {
	if c.method != "GET" {
		bad()
	}
	if export {
		c.super()
	}
	actor := strings.TrimSpace(c.q("actor"))
	ipFilter := strings.TrimSpace(c.q("ip"))
	action := strings.TrimSpace(c.q("action"))
	target := strings.TrimSpace(c.q("target"))
	result := strings.TrimSpace(c.q("result"))
	switch result {
	case "", "success", "failure", "unknown":
	default:
		bad()
	}
	from, to := strings.TrimSpace(c.q("from")), strings.TrimSpace(c.q("to"))
	var fromT, toT time.Time
	var err error
	if from != "" {
		fromT, err = time.Parse(time.RFC3339Nano, from)
		if err != nil {
			bad()
		}
	}
	if to != "" {
		toT, err = time.Parse(time.RFC3339Nano, to)
		if err != nil {
			bad()
		}
	}
	if from != "" && to != "" && !toT.After(fromT) {
		bad()
	}
	var before int64
	if !export && c.q("before") != "" {
		before = number(c.q("before"))
		if before <= 0 {
			bad()
		}
	}
	lim := int64(50)
	if export {
		lim = auditExportLimit
	} else if rawLim := c.q("limit"); rawLim != "" {
		lim = number(rawLim)
		if lim < 1 || lim > 200 {
			bad()
		}
	}
	fetch := lim + 1
	rows := c.rows(`select a.id::text,a.actor,coalesce(nullif(u.display_name,''),u.username,'') "actorName",a.role,a.ip,a.action,a.target,a.result,a.summary,a.created "createdAt"
		from audit a
		left join users u on u.id=a.actor
		where ($1='' or a.actor=$1 or strpos(lower(coalesce(u.username,'')),lower($1))>0 or strpos(lower(coalesce(u.display_name,'')),lower($1))>0)
		and ($2='' or strpos(lower(a.ip),lower($2))>0)
		and ($3='' or a.action=$3 or strpos(lower(a.action),lower($3))>0)
		and ($4='' or strpos(lower(a.target),lower($4))>0)
		and ($5='' or ($5='unknown' and a.result='') or ($5<>'unknown' and a.result=$5))
		and ($6='' or a.created>=nullif($6,'')::timestamptz)
		and ($7='' or a.created<nullif($7,'')::timestamptz)
		and ($8::bigint=0 or a.id<$8::bigint)
		order by a.id desc limit $9`,
		actor, ipFilter, action, target, result, from, to, before, fetch)
	for _, r := range rows {
		if rawSum, ok := r["summary"].(map[string]any); ok {
			cleanSum, _ := sanitizeSettingsMap("", rawSum)
			r["summary"] = cleanSum
		} else {
			r["summary"] = M{}
		}
	}
	if export {
		truncated := int64(len(rows)) > lim
		if truncated {
			rows = rows[:lim]
		}
		filterSummary := M{"count": len(rows), "limit": lim, "truncated": truncated}
		if actor != "" {
			filterSummary["actor"] = actor
		}
		if ipFilter != "" {
			filterSummary["ip"] = ipFilter
		}
		if action != "" {
			filterSummary["action"] = action
		}
		if target != "" {
			filterSummary["target"] = target
		}
		if result != "" {
			filterSummary["result"] = result
		}
		if from != "" {
			filterSummary["from"] = from
		}
		if to != "" {
			filterSummary["to"] = to
		}
		c.auditWith("audit-export", "audit.csv", "success", filterSummary)
		csvRows := make([]M, 0, len(rows))
		for _, r := range rows {
			sumText := ""
			if sm, ok := r["summary"].(M); ok && len(sm) > 0 {
				sumText = jsonStr(sm)
			}
			csvRows = append(csvRows, M{
				"id":        r.s("id"),
				"actor":     r.s("actor"),
				"actorName": r.s("actorName"),
				"role":      r.s("role"),
				"ip":        r.s("ip"),
				"action":    r.s("action"),
				"target":    r.s("target"),
				"result":    r.s("result"),
				"summary":   sumText,
				"createdAt": r.s("createdAt"),
			})
		}
		c.w.Header().Set("X-Export-Count", strconv.Itoa(len(csvRows)))
		c.w.Header().Set("X-Export-Limit", strconv.FormatInt(lim, 10))
		c.w.Header().Set("X-Export-Truncated", strconv.FormatBool(truncated))
		c.writeCSV("audit.csv", []string{"id", "actor", "actorName", "role", "ip", "action", "target", "result", "summary", "createdAt"}, csvRows)
		return nil
	}
	hasMore := int64(len(rows)) > lim
	if hasMore {
		rows = rows[:lim]
	}
	nextBefore := ""
	if hasMore && len(rows) > 0 {
		nextBefore = rows[len(rows)-1].s("id")
	}
	return M{
		"items":      rows,
		"hasMore":    hasMore,
		"nextBefore": nextBefore,
		"retention": M{
			"retentionDays": c.auditRetentionDays(),
			"truncateIp":    c.auditTruncateIP(),
		},
	}
}
func offlineGeoStatus() M {
	return M{
		"available": false,
		"source":    "none",
		"reason":    "no_admitted_offline_geoip_db",
	}
}
func (c *request) adminVisits(export bool) any {
	if c.method != "GET" {
		bad()
	}
	if export {
		c.super()
	}
	from, to := c.q("from"), c.q("to")
	for _, ts := range []string{from, to} {
		if ts != "" {
			if _, err := time.Parse(time.RFC3339Nano, ts); err != nil {
				bad()
			}
		}
	}
	var before int64
	if !export && c.q("before") != "" {
		before = number(c.q("before"))
		if before <= 0 {
			bad()
		}
	}
	lim := int64(50)
	if export {
		lim = auditExportLimit
	} else if rawLim := c.q("limit"); rawLim != "" {
		lim = number(rawLim)
		if lim < 1 || lim > 200 {
			bad()
		}
	}
	fetch := lim + 1
	linkFilter, ownerFilter, actionFilter := c.q("linkId"), c.q("ownerId"), c.q("action")
	rows := c.rows(`select v.id::text,coalesce(v.link,'') "linkId",coalesce(nullif(v.file,''),l.file,'') "fileId",coalesce(nullif(v.file_name,''),f.name,'') "fileName",coalesce(nullif(v.owner,''),f.owner,'') "ownerId",coalesce(u.username,'') "ownerUsername",v.action,v.ip,v.agent,v.created "createdAt",'unknown'::text region
		from visits v
		left join links l on l.id=v.link
		left join files f on f.id=coalesce(nullif(v.file,''),l.file)
		left join users u on u.id=coalesce(nullif(v.owner,''),f.owner)
		where ($1='' or v.link=$1)
		and ($2='' or coalesce(nullif(v.owner,''),f.owner,'')=$2)
		and ($3='' or v.action=$3)
		and ($4='' or v.created>=nullif($4,'')::timestamptz)
		and ($5='' or v.created<nullif($5,'')::timestamptz)
		and ($6::bigint=0 or v.id<$6::bigint)
		order by v.id desc limit $7`,
		linkFilter, ownerFilter, actionFilter, from, to, before, fetch)
	if export {
		c.writeCSV("visits.csv", []string{"id", "linkId", "fileId", "fileName", "ownerId", "ownerUsername", "action", "ip", "agent", "createdAt", "region"}, rows)
		return nil
	}
	hasMore := int64(len(rows)) > lim
	if hasMore {
		rows = rows[:lim]
	}
	nextBefore := ""
	if hasMore && len(rows) > 0 {
		nextBefore = rows[len(rows)-1].s("id")
	}
	totalVisits := c.one(`select count(*) n
		from visits v
		left join links l on l.id=v.link
		left join files f on f.id=coalesce(nullif(v.file,''),l.file)
		where ($1='' or v.link=$1)
		and ($2='' or coalesce(nullif(v.owner,''),f.owner,'')=$2)
		and ($3='' or v.action=$3)
		and ($4='' or v.created>=nullif($4,'')::timestamptz)
		and ($5='' or v.created<nullif($5,'')::timestamptz)`,
		linkFilter, ownerFilter, actionFilter, from, to).n("n")
	peakRows := c.rows(`select to_char(date_trunc('minute', v.created at time zone 'UTC'), 'YYYY-MM-DD"T"HH24:MI:00Z') as "minute",
		count(*) as "count"
		from visits v
		left join links l on l.id=v.link
		left join files f on f.id=coalesce(nullif(v.file,''),l.file)
		where ($1='' or v.link=$1)
		and ($2='' or coalesce(nullif(v.owner,''),f.owner,'')=$2)
		and ($3='' or v.action=$3)
		and ($4='' or v.created>=nullif($4,'')::timestamptz)
		and ($5='' or v.created<nullif($5,'')::timestamptz)
		group by date_trunc('minute', v.created at time zone 'UTC')
		order by "count" desc, "minute" desc
		limit 10`,
		linkFilter, ownerFilter, actionFilter, from, to)
	peakMinute := ""
	var peakCount int64
	if len(peakRows) > 0 {
		peakMinute = peakRows[0].s("minute")
		peakCount = peakRows[0].n("count")
	}
	geoSummary := []M{}
	if totalVisits > 0 {
		geoSummary = append(geoSummary, M{"region": "unknown", "count": totalVisits})
	}
	return M{
		"items":      rows,
		"hasMore":    hasMore,
		"nextBefore": nextBefore,
		"peakSummary": M{
			"totalVisits":                totalVisits,
			"bucket":                     "minute",
			"peakMinute":                 peakMinute,
			"peakCount":                  peakCount,
			"topMinutes":                 peakRows,
			"writeSideCoalescingEnabled": false,
		},
		"geoStatus":  offlineGeoStatus(),
		"geoSummary": geoSummary,
	}
}
func (c *request) ownerMonthlyTraffic(ownerID string) int64 {
	if ownerID == "" {
		return 0
	}
	return c.one(`select coalesce(sum(tr.bytes),0) bytes
		from traffic tr
		left join links l on l.id=tr.link
		left join files f on f.id=l.file
		where tr.month=date_trunc('month',now())::date
		  and coalesce(nullif(tr.owner,''),f.owner,'')=$1`, ownerID).n("bytes")
}
const maxRefererWhitelistEntries = 200

func isValidRefererHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, lbl := range strings.Split(host, ".") {
		if len(lbl) == 0 || len(lbl) > 63 {
			return false
		}
		if lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		for i := 0; i < len(lbl); i++ {
			ch := lbl[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
				return false
			}
		}
	}
	return true
}

// parseCanonicalOrigin normalizes an exact http(s) origin (scheme://host[:port]).
// When allowPathQueryFrag is false (admin whitelist config), paths other than "/" (plus queries,
// fragments, wildcards, credentials, non-ASCII, or whitespace) are rejected; no implicit subdomain
// or wildcard rules are added.
func parseCanonicalOrigin(raw string, allowPathQueryFrag bool) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	if !allowPathQueryFrag {
		if len(s) > 255 || !strings.Contains(s, "://") {
			return "", false
		}
		for i := 0; i < len(s); i++ {
			ch := s[i]
			if ch <= 0x20 || ch >= 0x7f || ch == '*' {
				return "", false
			}
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.User != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	if !allowPathQueryFrag {
		if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
			return "", false
		}
		if strings.ContainsAny(s, "?#") {
			return "", false
		}
		if (u.Path != "" && u.Path != "/") || (u.RawPath != "" && u.RawPath != "/") {
			return "", false
		}
	}
	if u.Host == "" || strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", false
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return "", false
		}
		host = addr.String()
	} else if !isValidRefererHostname(host) {
		return "", false
	}
	port := u.Port()
	if port != "" {
		for i := 0; i < len(port); i++ {
			if port[i] < '0' || port[i] > '9' {
				return "", false
			}
		}
		pNum, err := strconv.Atoi(port)
		if err != nil || pNum < 1 || pNum > 65535 {
			return "", false
		}
		if (scheme == "http" && pNum == 80) || (scheme == "https" && pNum == 443) {
			port = ""
		} else {
			port = strconv.Itoa(pNum)
		}
	}
	if port != "" {
		return scheme + "://" + net.JoinHostPort(host, port), true
	}
	if strings.Contains(host, ":") {
		return scheme + "://[" + host + "]", true
	}
	return scheme + "://" + host, true
}

func validateRefererWhitelist(raw any) ([]string, bool) {
	var items []string
	switch v := raw.(type) {
	case []string:
		items = v
	case []any:
		items = make([]string, 0, len(v))
		for _, el := range v {
			s, ok := el.(string)
			if !ok {
				return nil, false
			}
			items = append(items, s)
		}
	default:
		return nil, false
	}
	if len(items) > maxRefererWhitelistEntries {
		return nil, false
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, rawItem := range items {
		norm, ok := parseCanonicalOrigin(rawItem, false)
		if !ok {
			return nil, false
		}
		if seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out, true
}

func extractRefererWhitelist(cfg M) []string {
	if cfg == nil || !cfg.has("refererWhitelist") || cfg["refererWhitelist"] == nil {
		return []string{}
	}
	norm, ok := validateRefererWhitelist(cfg["refererWhitelist"])
	if !ok {
		return []string{}
	}
	return norm
}

const maxEmailDomainWhitelistEntries = 100

func validateAllowedEmailDomains(raw any) ([]string, bool) {
	if raw == nil {
		return []string{}, true
	}
	var items []string
	switch v := raw.(type) {
	case []string:
		items = v
	case []any:
		items = make([]string, 0, len(v))
		for _, el := range v {
			s, ok := el.(string)
			if !ok {
				return nil, false
			}
			items = append(items, s)
		}
	default:
		return nil, false
	}
	if len(items) > maxEmailDomainWhitelistEntries {
		return nil, false
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, rawItem := range items {
		d := strings.ToLower(strings.TrimSpace(rawItem))
		d = strings.TrimPrefix(d, "@")
		if d == "" || len(d) > 253 || !inviteDomainRe.MatchString(d) {
			return nil, false
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out, true
}

func extractAllowedEmailDomains(cfg M) []string {
	if cfg == nil || !cfg.has("emailDomains") || cfg["emailDomains"] == nil {
		return []string{}
	}
	norm, ok := validateAllowedEmailDomains(cfg["emailDomains"])
	if !ok {
		return []string{}
	}
	return norm
}

func (c *request) checkPublicReferer(cfg M) {
	if c.r == nil {
		return
	}
	whitelist := extractRefererWhitelist(cfg)
	if !cfg.b("blockHotlink") && len(whitelist) == 0 {
		return
	}
	ref := c.r.Referer()
	if ref == "" {
		// B1.20 LNK-07: empty Referer is allowed by default.
		return
	}
	refOrigin, ok := parseCanonicalOrigin(ref, true)
	if !ok {
		fail(403, "referer_forbidden", "当前来源不在公开链接允许的 Referer 白名单内")
	}
	if selfOrigin, selfOK := parseCanonicalOrigin(publicOrigin(), false); selfOK && refOrigin == selfOrigin {
		return
	}
	for _, allowed := range whitelist {
		if refOrigin == allowed {
			return
		}
	}
	fail(403, "referer_forbidden", "当前来源不在公开链接允许的 Referer 白名单内")
}

func (c *request) traffic(l, f M, op string) {
	cfg := c.settings("links")
	c.checkPublicReferer(cfg)
	if c.r.Method == "HEAD" {
		return
	}
	visitor := c.cookie("visitor")
	if visitor == "" {
		visitor = id()
		c.set("visitor", visitor, 3600)
	}
	visitorHash := digest(visitor)
	charge := op == "download" || op == ""
	if op == "download" && c.r.Header.Get("Range") != "" {
		charge = c.one("insert into link_ranges values($1,$2,$3,now()+interval '1 hour') on conflict(link,visitor,file) do update set expires=excluded.expires where link_ranges.expires<now() returning link", l.s("id"), visitorHash, f.s("id")) != nil
	} else if op == "archive" || (op == "preview" && c.q("ticket") == "") {
		// Directory/document preview shares the visitor's 1-hour view window; direct calls without a prior view still count against maxDownloads,
		// and failed previews (such as 503 office_unavailable/disabled or 413 office_too_large) roll back without consuming quota or visits.
		charge = c.one("insert into link_ranges values($1,$2,'__view__',now()+interval '1 hour') on conflict(link,visitor,file) do update set expires=excluded.expires where link_ranges.expires<now() returning link", l.s("id"), visitorHash) != nil
	}
	if charge && c.one("update links set downloads=downloads+1 where id=$1 and revoked is null and (cap=0 or downloads<cap) returning id", l.s("id")) == nil {
		fail(410, "limit", "分享访问次数已用完")
	}
	if op == "" {
		c.rows("insert into link_ranges values($1,$2,'__view__',now()+interval '1 hour') on conflict(link,visitor,file) do update set expires=excluded.expires", l.s("id"), visitorHash)
		return
	}
	c.link = l.s("id")
	c.linkOwner = l.s("file_owner")
	c.speed = cfg.n("bytesPerSecond")
	c.monthly = cfg.n("monthlyBytes")
	if c.monthly > 0 && c.ownerMonthlyTraffic(c.linkOwner) >= c.monthly {
		fail(429, "traffic", "本月分享流量已用完")
	}
	if c.speed > 0 {
		c.w.Header().Set("X-Accel-Buffering", "no")
	}
}
func (w *liveResponse) send(buf []byte) (int, error) {
	c := w.req
	if c.r != nil && c.r.Context().Err() != nil {
		return 0, c.r.Context().Err()
	}
	if c.link == "" {
		return w.ResponseWriter.Write(buf)
	}
	if c.speed > 0 && w.start.IsZero() {
		w.start = time.Now()
	}
	chunkLimit := 65536
	if c.speed > 0 && c.speed < int64(chunkLimit)*8 {
		slice := int(c.speed / 8)
		if slice < 1 {
			slice = int(c.speed)
		}
		if slice < 1 {
			slice = 1
		}
		if slice < chunkLimit {
			chunkLimit = slice
		}
	}
	total := 0
	for len(buf) > 0 {
		if c.r != nil && c.r.Context().Err() != nil {
			return total, c.r.Context().Err()
		}
		n := min(len(buf), chunkLimit)
		if c.speed > 0 {
			expected := time.Duration(float64(w.sentBytes+int64(n)) * float64(time.Second) / float64(c.speed))
			if wait := expected - time.Since(w.start); wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-timer.C:
				case <-c.r.Context().Done():
					timer.Stop()
					return total, c.r.Context().Err()
				}
			}
		}
		if c.monthly > 0 || w.pending+int64(n) >= 1<<20 {
			if !w.bill(w.pending + int64(n)) {
				return total, fmt.Errorf("quota")
			}
			w.pending = 0
		} else {
			w.pending += int64(n)
		}
		sent, e := w.ResponseWriter.Write(buf[:n])
		total += sent
		w.sentBytes += int64(sent)
		if c.speed > 0 {
			if fl, ok := w.ResponseWriter.(http.Flusher); ok {
				fl.Flush()
			}
		}
		if e != nil {
			return total, e
		}
		if sent != n {
			return total, io.ErrShortWrite
		}
		buf = buf[n:]
	}
	return total, nil
}
func (w *liveResponse) bill(n int64) bool {
	if n == 0 {
		return true
	}
	c := w.req
	if c.monthly > 0 {
		return c.one(`with cur as (
			select coalesce(sum(tr.bytes),0) total
			from traffic tr
			left join links l on l.id=tr.link
			left join files f on f.id=l.file
			where tr.month=date_trunc('month',now())::date
			  and coalesce(nullif(tr.owner,''),f.owner,'')=$4
		)
		insert into traffic(link,month,bytes,owner)
		select $1,date_trunc('month',now())::date,$2::bigint,$4
		from cur
		where cur.total + $2::bigint <= $3::bigint
		on conflict(link,month) do update
		set bytes=traffic.bytes+excluded.bytes,
		    owner=case when traffic.owner='' then excluded.owner else traffic.owner end
		returning link`, c.link, n, c.monthly, c.linkOwner) != nil
	}
	c.rows(`insert into traffic(link,month,bytes,owner)
		values($1,date_trunc('month',now())::date,$2::bigint,$3)
		on conflict(link,month) do update
		set bytes=traffic.bytes+excluded.bytes,
		    owner=case when traffic.owner='' then excluded.owner else traffic.owner end`, c.link, n, c.linkOwner)
	return true
}
func policyCheck(section string, v M) {
	switch section {
	case "performance":
		if v.n("workers") < 1 || v.n("workers") > 8 {
			bad()
		}
		if v.has("hardwareProfile") {
			var hp M
			switch x := v["hardwareProfile"].(type) {
			case M:
				hp = x
			case map[string]any:
				hp = M(x)
			default:
				bad()
			}
			if !isValidHardwareProfileID(hp.s("profileId")) {
				bad()
			}
		}
	case "auth":
		if v.n("loginChallenge") < 1 || v.n("loginChallenge") > v.n("loginLock") || v.n("loginLock") > 50 || v.n("lockMinutes") < 1 || v.n("lockMinutes") > 1440 {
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
			if _, ok := validateAllowedEmailDomains(v["emailDomains"]); !ok {
				fail(400, "invalid", "公开注册允许的邮箱域名每项须为有效域名（例如 example.com，不含通配符或路径，最多 100 项）")
			}
		}
	case "links":
		if v.has("allowCreate") {
			if _, ok := v["allowCreate"].(bool); !ok {
				bad()
			}
		}
		if v.has("monthlyBytes") {
			if _, ok := parseNonNegativeSettingInt(v["monthlyBytes"]); !ok {
				bad()
			}
		}
		if v.has("bytesPerSecond") {
			if _, ok := parseNonNegativeSettingInt(v["bytesPerSecond"]); !ok {
				bad()
			}
		}
		if v.has("monthlyAction") {
			if act, ok := v["monthlyAction"].(string); !ok || act != "reject" {
				bad()
			}
		}
		if v.n("monthlyBytes") < 0 || v.n("bytesPerSecond") < 0 {
			bad()
		}
		if v.has("blockHotlink") {
			if _, ok := v["blockHotlink"].(bool); !ok {
				bad()
			}
		}
		if v.has("refererWhitelist") {
			if _, ok := validateRefererWhitelist(v["refererWhitelist"]); !ok {
				fail(400, "invalid", "Referer 白名单每项须为完整来源（http:// 或 https://，不含路径、通配符或凭据）")
			}
		}
		if v.has("bundleMaxFiles") {
			if _, ok := parsePositiveSettingInt(v["bundleMaxFiles"]); !ok {
				bad()
			}
		}
		if v.has("bundleMaxBytes") {
			if _, ok := parsePositiveSettingInt(v["bundleMaxBytes"]); !ok {
				bad()
			}
		}
	case "media":
		if v.n("height") < 144 || v.n("height") > 2160 || v.n("cacheBytes") < 0 {
			bad()
		}
		for _, ck := range []string{"thumbnailCacheBytes", "officeCacheBytes", "hlsCacheBytes", "tmpCacheBytes"} {
			if v.has(ck) {
				if _, ok := parseNonNegativeSettingInt(v[ck]); !ok {
					bad()
				}
			}
		}
		if v.has("office") {
			if _, ok := v["office"].(bool); !ok {
				bad()
			}
		}
		if v.has("officeMaxBytes") {
			maxB := v.n("officeMaxBytes")
			if maxB < minOfficeMaxBytes || maxB > maxOfficeMaxBytes {
				bad()
			}
		}
	case "backup":
		if v.n("intervalHours") < 1 || v.n("intervalHours") > 168 || v.n("retainDays") < 1 || v.n("retainDays") > 365 {
			bad()
		}
		if v.b("enabled") {
			backupRootWritable()
		}
	case "access":
		for k, raw := range v {
			cell, ok := raw.(map[string]any)
			if !protocolGrid().has(k) || !ok {
				bad()
			}
			if cell["enabled"] == true || cell["admitted"] == true {
				fail(409, "not_admitted", "该协议尚未通过准入")
			}
		}
	case "audit":
		days := v.n("retentionDays")
		if days < 90 || days > 1095 {
			bad()
		}
		if v.has("truncateIp") {
			if _, ok := v["truncateIp"].(bool); !ok {
				bad()
			}
		}
	case "site":
		validateSiteSettings(v)
	}
}

var (
	sitePrimaryColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	siteBackgroundPattern   = regexp.MustCompile(`^data:image/(webp|png|jpeg);base64,[A-Za-z0-9+/=]+$`)
)

func isSiteAdminEditableKey(k string) bool {
	switch k {
	case "siteName", "mascot", "welcome", "announcement", "announcementEnabled", "announcementLevel", "announcementScope", "announcementStart", "announcementEnd", "copyright", "background", "primary":
		return true
	}
	return false
}

func isSiteSuperOnlyKey(k string) bool {
	return k == "locale" || k == "theme"
}

func isKnownSiteKey(k string) bool {
	return isSiteAdminEditableKey(k) || isSiteSuperOnlyKey(k)
}

func siteEditableKeysForRole(role string) (editable []string, readOnly []string) {
	editable = []string{"siteName", "mascot", "welcome", "announcement", "announcementEnabled", "announcementLevel", "announcementScope", "announcementStart", "announcementEnd", "copyright", "background", "primary"}
	if role == "superadmin" {
		return append(editable, "locale", "theme"), []string{}
	}
	return editable, []string{"locale", "theme"}
}

func siteLocalizedNonEmpty(raw any) bool {
	var src map[string]any
	switch x := raw.(type) {
	case map[string]any:
		src = x
	case M:
		src = map[string]any(x)
	default:
		return false
	}
	for _, k := range []string{"zh", "en", "ja"} {
		if s, ok := src[k].(string); ok && strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}

func parseSiteAnnouncementTime(raw any) (string, time.Time, bool) {
	if raw == nil {
		return "", time.Time{}, false
	}
	s, ok := raw.(string)
	if !ok {
		bad()
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", time.Time{}, false
	}
	ts, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		bad()
	}
	ts = ts.UTC()
	return ts.Format(time.RFC3339), ts, true
}

func announcementVersionHash(ann M, level string) string {
	payload := M{
		"level": fallback(level, "info"),
		"zh":    ann.s("zh"),
		"en":    ann.s("en"),
		"ja":    ann.s("ja"),
	}
	h := digest(jsonStr(payload))
	if len(h) > 16 {
		return h[:16]
	}
	return h
}

// sanitizePublicSiteAnnouncement enforces THM-12 audience scope ("logged_in" vs "public")
// and server-time effective window [start, end) on GET /site and GET /setup.
func sanitizePublicSiteAnnouncement(site M, signedIn bool) {
	hasText := siteLocalizedNonEmpty(site["announcement"])
	enabled := hasText
	if site.has("announcementEnabled") {
		enabled = site.b("announcementEnabled")
	}
	scope := strings.TrimSpace(site.s("announcementScope"))
	if scope != "public" {
		scope = "logged_in"
	}
	level := strings.TrimSpace(site.s("announcementLevel"))
	if level != "important" {
		level = "info"
	}
	rawStart := strings.TrimSpace(site.s("announcementStart"))
	rawEnd := strings.TrimSpace(site.s("announcementEnd"))
	for _, k := range []string{"announcementEnabled", "announcementLevel", "announcementScope", "announcementStart", "announcementEnd", "announcementMeta"} {
		delete(site, k)
	}
	if !enabled || !hasText || (scope != "public" && !signedIn) {
		delete(site, "announcement")
		return
	}
	now := time.Now().UTC()
	if rawStart != "" {
		if st, err := time.Parse(time.RFC3339Nano, rawStart); err == nil && now.Before(st.UTC()) {
			delete(site, "announcement")
			return
		}
	}
	if rawEnd != "" {
		if et, err := time.Parse(time.RFC3339Nano, rawEnd); err == nil && !now.Before(et.UTC()) {
			delete(site, "announcement")
			return
		}
	}
	annMap := M{}
	switch x := site["announcement"].(type) {
	case M:
		annMap = x
	case map[string]any:
		annMap = M(x)
	}
	site["announcementMeta"] = M{
		"level": level,
		"scope": scope,
		"hash":  announcementVersionHash(annMap, level),
	}
}

func validateSiteLocalizedMap(raw any, maxRunes int) M {
	out := M{}
	if raw == nil {
		return out
	}
	var src map[string]any
	switch x := raw.(type) {
	case map[string]any:
		src = x
	case M:
		src = map[string]any(x)
	default:
		bad()
	}
	for k, val := range src {
		if k != "zh" && k != "en" && k != "ja" {
			bad()
		}
		if val == nil {
			continue
		}
		s, ok := val.(string)
		if !ok {
			bad()
		}
		if hasForbiddenPageRune(s) || utf8.RuneCountInString(s) > maxRunes {
			bad()
		}
		out[k] = s
	}
	return out
}

func validateSiteBackgroundDataURL(bg string) {
	if len(bg) > 900000 || !siteBackgroundPattern.MatchString(bg) {
		bad()
	}
	comma := strings.IndexByte(bg, ',')
	if comma < 0 {
		bad()
	}
	raw, err := base64.StdEncoding.DecodeString(bg[comma+1:])
	if err != nil || len(raw) < 16 || len(raw) > 10<<20 {
		fail(400, "invalid", "登录背景图片内容损坏或超出大小限制")
	}
	checkBGDims := func(w, h int) {
		if w < 1280 || w > maxAssetDim || h <= 0 || h > maxAssetDim || int64(w)*int64(h) > maxAssetPixels {
			fail(400, "invalid", "登录背景图片宽度须至少 1280 px 且任一边不超过 8000 px")
		}
	}
	switch {
	case bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		// Walk PNG chunk framing without allocating pixels to reject APNG animations and truncated/corrupt files.
		off := 8
		sawIDAT, sawIEND := false, false
		for off+12 <= len(raw) {
			clen := int(binary.BigEndian.Uint32(raw[off : off+4]))
			ctype := string(raw[off+4 : off+8])
			next := off + 12 + clen
			if clen < 0 || next > len(raw) {
				fail(400, "invalid", "登录背景 PNG 图片已损坏")
			}
			if ctype == "acTL" {
				fail(400, "invalid", "登录背景不支持动态图片")
			}
			if ctype == "IDAT" {
				sawIDAT = true
			}
			if ctype == "IEND" {
				sawIEND = true
				break
			}
			off = next
		}
		if !sawIDAT || !sawIEND {
			fail(400, "invalid", "登录背景 PNG 图片已损坏")
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			fail(400, "invalid", "登录背景 PNG 图片已损坏")
		}
		checkBGDims(cfg.Width, cfg.Height)
	case len(raw) >= 4 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff:
		if !bytes.Contains(raw[max(0, len(raw)-64):], []byte{0xff, 0xd9}) {
			fail(400, "invalid", "登录背景 JPEG 图片已损坏")
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			fail(400, "invalid", "登录背景 JPEG 图片已损坏")
		}
		checkBGDims(cfg.Width, cfg.Height)
	case len(raw) >= 25 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP":
		riffSize := int(binary.LittleEndian.Uint32(raw[4:8])) + 8
		if riffSize > len(raw)+1 || riffSize < 25 {
			fail(400, "invalid", "登录背景 WebP 图片已损坏")
		}
		if string(raw[12:16]) == "VP8X" && (raw[20]&0x02) != 0 {
			fail(400, "invalid", "登录背景不支持动态 WebP 图片")
		}
		w, h, ok := webpDimensions(raw)
		if !ok {
			fail(400, "invalid", "登录背景 WebP 图片已损坏")
		}
		checkBGDims(w, h)
	default:
		fail(400, "invalid", "登录背景仅支持静态 PNG、JPEG 或 WebP 图片（不接受 SVG 或动图）")
	}
}

func validateSiteSettings(v M) {
	for k := range v {
		if !isKnownSiteKey(k) || isSensitiveSettingKey(k) {
			bad()
		}
	}
	sn, ok := v["siteName"].(string)
	if !ok {
		bad()
	}
	sn = strings.TrimSpace(sn)
	if sn == "" || utf8.RuneCountInString(sn) > 80 || hasForbiddenPageRune(sn) {
		bad()
	}
	v["siteName"] = sn
	if v.has("locale") {
		loc, ok := v["locale"].(string)
		if !ok || (loc != "zh-CN" && loc != "en" && loc != "ja") {
			bad()
		}
	}
	if v.has("theme") {
		th, ok := v["theme"].(string)
		if !ok || (th != "system" && th != "light" && th != "dark" && th != "black") {
			bad()
		}
	}
	if v.has("mascot") {
		if _, ok := v["mascot"].(bool); !ok {
			bad()
		}
	}
	if v.has("welcome") {
		v["welcome"] = validateSiteLocalizedMap(v["welcome"], 80)
	}
	if v.has("announcement") {
		v["announcement"] = validateSiteLocalizedMap(v["announcement"], 200)
	}
	if v.has("announcementEnabled") {
		if _, ok := v["announcementEnabled"].(bool); !ok {
			bad()
		}
	}
	if v.has("announcementLevel") {
		lv, ok := v["announcementLevel"].(string)
		if !ok {
			bad()
		}
		lv = strings.TrimSpace(lv)
		if lv == "" {
			lv = "info"
		}
		if lv != "info" && lv != "important" {
			bad()
		}
		v["announcementLevel"] = lv
	}
	if v.has("announcementScope") {
		sc, ok := v["announcementScope"].(string)
		if !ok {
			bad()
		}
		sc = strings.TrimSpace(sc)
		if sc == "" {
			sc = "logged_in"
		}
		if sc != "logged_in" && sc != "public" {
			bad()
		}
		v["announcementScope"] = sc
	}
	var startT, endT time.Time
	var hasStart, hasEnd bool
	if v.has("announcementStart") {
		var norm string
		norm, startT, hasStart = parseSiteAnnouncementTime(v["announcementStart"])
		v["announcementStart"] = norm
	}
	if v.has("announcementEnd") {
		var norm string
		norm, endT, hasEnd = parseSiteAnnouncementTime(v["announcementEnd"])
		v["announcementEnd"] = norm
	}
	if hasStart && hasEnd && !endT.After(startT) {
		fail(400, "invalid", "公告结束时间必须晚于开始时间")
	}
	if v.has("announcementEnabled") && v.b("announcementEnabled") && !siteLocalizedNonEmpty(v["announcement"]) {
		fail(400, "invalid", "开启公告时至少须填写一种语言的公告内容")
	}
	if v.has("copyright") {
		v["copyright"] = validateSiteLocalizedMap(v["copyright"], 200)
	}
	if v.has("primary") {
		p, ok := v["primary"].(string)
		if !ok || (p != "" && !sitePrimaryColorPattern.MatchString(p)) {
			bad()
		}
		if p != "" {
			if _, failedPair := computeCustomPrimaryTheme(p); failedPair != "" {
				failExtra(400, "invalid", "站点主色在自动调整深浅后仍无法满足 WCAG 2.2 AA 对比度要求", M{"failedPair": failedPair})
			}
			v["primary"] = strings.ToUpper(p)
		}
	}
	if v.has("background") {
		bg, ok := v["background"].(string)
		if !ok {
			bad()
		}
		if bg != "" {
			validateSiteBackgroundDataURL(bg)
		}
	}
}
