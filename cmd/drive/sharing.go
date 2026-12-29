// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed migrations/links_001.sql
var linksMigration string

//go:embed migrations/links_002.sql
var linksHideMigration string

//go:embed migrations/links_003.sql
var linksRetentionMigration string

//go:embed migrations/links_004.sql
var linksRemindMigration string

//go:embed migrations/links_005.sql
var linksUserPolicyMigration string

//go:embed migrations/links_006.sql
var linksThrottleMigration string

const linkSQL = `select l.id,l.file "fileId",t.owner "ownerId",t.name,t.kind,l.expires "expiresAt",l.downloads,l.cap "maxDownloads",l.preview "previewOnly",l.direct,l.note,l.created "createdAt",l.revoked "revokedAt",l.password<>'' "protected"`

func sealLinkToken(linkID, ownerID, rawToken string) string {
	aad := []byte("drive-link-v1:" + linkID + ":" + ownerID)
	return codec.EncodeToString(box.Seal(nil, nil, []byte(rawToken), aad))
}

func unsealLinkToken(linkID, ownerID, cipherText string) (string, bool) {
	if cipherText == "" || box == nil {
		return "", false
	}
	b, err := codec.DecodeString(cipherText)
	if err != nil {
		return "", false
	}
	aad := []byte("drive-link-v1:" + linkID + ":" + ownerID)
	v, err := box.Open(nil, nil, b, aad)
	if err != nil || len(v) == 0 {
		return "", false
	}
	return string(v), true
}

func (d *db) applyLinksRev6() {
	d.rows(linksMigration)
	legacy := d.rows("select l.id,l.token,t.owner,l.revoked is not null revoked,t.trashed from links l join tree t on t.id=l.file where l.token_cipher='' order by l.id")
	rawOwner := map[string]string{}
	for _, r := range legacy {
		if raw := r.s("token"); raw != "" {
			rawOwner[raw] = r.s("id")
		}
		if !r.b("revoked") && !r.b("trashed") && box == nil {
			fail(503, "storage", "主密钥未初始化")
		}
	}
	staged := map[string]bool{}
	for _, r := range legacy {
		lid := r.s("id")
		raw := r.s("token")
		if raw == "" {
			continue
		}
		tokHash := digest(raw)
		if holder, clash := rawOwner[tokHash]; clash && holder != lid && !staged[holder] {
			d.rows("update links set token=$2 where id=$1", holder, "v6-upgrade:"+holder)
			staged[holder] = true
		}
		cipherText := ""
		if !r.b("revoked") && !r.b("trashed") {
			cipherText = sealLinkToken(lid, r.s("owner"), raw)
		}
		d.rows("update links set token=$2,token_cipher=$3,revoked=case when $4 and revoked is null then now() else revoked end where id=$1", lid, tokHash, cipherText, r.b("trashed"))
		delete(rawOwner, raw)
	}
}

func (d *db) linksSchema() {
	for _, rev := range []int64{6, 7, 8, 13, 17, 18} {
		d.applyStorageRevision(rev)
	}
}

func (d *db) visitRetentionDays() int64 {
	days := d.settings("links").n("visitDays")
	if days < 1 {
		return 90
	}
	return days
}

func (c *request) privacyRetention() M {
	stor := c.settings("storage")
	links := c.settings("links")
	bk := c.settings("backup")
	authCfg := c.settings("auth")
	adminIdle := authCfg.n("adminIdle")
	if adminIdle <= 0 {
		adminIdle = 30
	}
	maxVersions, versionDays := storageVersionRetention(stor)
	out := M{
		"sessionDays":           int64(7),
		"sessionShortHours":     int64(24),
		"adminIdleMinutes":      adminIdle,
		"trashDays":             stor.n("trashDays"),
		"maxVersions":           maxVersions,
		"versionDays":           versionDays,
		"expiredLinkDays":       int64(30),
		"visitDays":             c.visitRetentionDays(),
		"truncateVisitIp":       links.b("truncateIp"),
		"auditDays":             c.auditRetentionDays(),
		"truncateAuditIp":       c.auditTruncateIP(),
		"mailLogDays":           int64(mailLogRetentionDays),
		"notificationDays":      int64(notificationRetentionDays),
		"accountDeleteWaitDays": int64(7),
		"backupEnabled":         bk.b("enabled"),
	}
	if bk.b("enabled") {
		out["backupRetainDays"] = bk.n("retainDays")
	}
	return out
}

func formatVisitIP(remoteAddr string, truncate bool) string {
	raw := strings.TrimSpace(remoteAddr)
	if raw == "" {
		return ""
	}
	var ip netip.Addr
	if ap, err := netip.ParseAddrPort(raw); err == nil {
		ip = ap.Addr().Unmap()
	} else if a, err := netip.ParseAddr(strings.Trim(raw, "[]")); err == nil {
		ip = a.Unmap()
	} else {
		return ""
	}
	if !truncate {
		return ip.String()
	}
	if ip.Is4() {
		return netip.PrefixFrom(ip, 24).Masked().String()
	}
	return netip.PrefixFrom(ip, 48).Masked().String()
}

func browserKind(ua string) string {
	s := strings.ToLower(strings.TrimSpace(ua))
	if s == "" {
		return "Unknown"
	}
	switch {
	case strings.Contains(s, "edg/") || strings.Contains(s, "edge/"):
		return "Edge"
	case strings.Contains(s, "opr/") || strings.Contains(s, "opera"):
		return "Opera"
	case strings.Contains(s, "firefox/") || strings.Contains(s, "fxios/"):
		return "Firefox"
	case strings.Contains(s, "chrome/") || strings.Contains(s, "crios/") || strings.Contains(s, "chromium/"):
		return "Chrome"
	case strings.Contains(s, "safari/"):
		return "Safari"
	case strings.Contains(s, "curl/") || strings.Contains(s, "wget/"):
		return "CLI"
	default:
		return "Other"
	}
}

func (c *request) recordVisit(linkID, fileID, fileName, ownerID, action string) {
	trunc := c.settings("links").b("truncateIp")
	ip := formatVisitIP(c.clientIPString(), trunc)
	agent := browserKind(c.r.UserAgent())
	c.rows("insert into visits(link,action,file,file_name,owner,ip,agent) values($1,$2,$3,$4,$5,$6,$7)", linkID, action, fileID, fileName, ownerID, ip, agent)
}

const (
	shareUnlockChallengeAfter = 5
	shareUnlockLockAfter      = 20
	shareUnlockLockMinutes    = 15
)

func asSettingMap(v any) (M, bool) {
	switch x := v.(type) {
	case M:
		return x, true
	case map[string]any:
		return M(x), true
	default:
		return nil, false
	}
}

func validateLinkRoleExceptions(raw any) M {
	if raw == nil {
		return M{}
	}
	top, ok := asSettingMap(raw)
	if !ok {
		bad()
	}
	out := M{}
	for roleKey, rawEntry := range top {
		if roleKey != "admin" && roleKey != "superadmin" {
			bad()
		}
		if rawEntry == nil {
			continue
		}
		entry, ok := asSettingMap(rawEntry)
		if !ok {
			bad()
		}
		clean := M{}
		for k, val := range entry {
			if val == nil {
				continue
			}
			switch k {
			case "maxDays":
				days := entry.n("maxDays")
				if days < 1 || days > 3650 {
					bad()
				}
				clean["maxDays"] = days
			case "allowPermanent":
				b, ok := val.(bool)
				if !ok {
					bad()
				}
				clean["allowPermanent"] = b
			default:
				bad()
			}
		}
		if len(clean) > 0 {
			out[roleKey] = clean
		}
	}
	return out
}

func linksAllowCreateDefault(cfg M) bool {
	if cfg.has("allowCreate") && cfg["allowCreate"] != nil {
		if b, ok := cfg["allowCreate"].(bool); ok {
			return b
		}
	}
	return true
}

func validateUserLinkPolicyOverride(raw any) M {
	if raw == nil {
		return M{}
	}
	entry, ok := asSettingMap(raw)
	if !ok {
		bad()
	}
	clean := M{}
	for k, val := range entry {
		if val == nil {
			continue
		}
		switch k {
		case "allowCreate":
			b, ok := val.(bool)
			if !ok {
				bad()
			}
			clean["allowCreate"] = b
		case "maxDays":
			days := entry.n("maxDays")
			if days < 1 || days > 3650 {
				bad()
			}
			clean["maxDays"] = days
		case "allowPermanent":
			b, ok := val.(bool)
			if !ok {
				bad()
			}
			clean["allowPermanent"] = b
		default:
			bad()
		}
	}
	return clean
}

// effectiveLinkPolicyForUser resolves share link policy using strict precedence:
// allowCreate: per-user override > global site rule (ADM-03 / LNK-01, no undecided role rule);
// maxDays & allowPermanent: per-user override > role exception (admin/superadmin) > global site rule (LNK-03 / §4.5.1).
func effectiveLinkPolicyForUser(cfg M, role string, userOverrideRaw any) M {
	allowCreate := linksAllowCreateDefault(cfg)
	defDays := cfg.n("defaultDays")
	maxDays := cfg.n("maxDays")
	if defDays < 1 {
		defDays = 7
	}
	if maxDays < defDays {
		maxDays = defDays
	}
	allowPerm := cfg.b("allowPermanent")
	roleEx := false
	userEx := false
	createSrc := "site"
	maxSrc := "site"
	permSrc := "site"

	if role == "admin" || role == "superadmin" {
		if top, ok := asSettingMap(cfg["roleExceptions"]); ok {
			if ex, ok := asSettingMap(top[role]); ok {
				if ex.has("maxDays") && ex["maxDays"] != nil {
					if rm := ex.n("maxDays"); rm >= 1 && rm <= 3650 {
						maxDays = rm
						roleEx = true
						maxSrc = "role"
					}
				}
				if ex.has("allowPermanent") && ex["allowPermanent"] != nil {
					if b, ok := ex["allowPermanent"].(bool); ok {
						allowPerm = b
						roleEx = true
						permSrc = "role"
					}
				}
			}
		}
	}

	if uex, ok := asSettingMap(userOverrideRaw); ok {
		if uex.has("allowCreate") && uex["allowCreate"] != nil {
			if b, ok := uex["allowCreate"].(bool); ok {
				allowCreate = b
				userEx = true
				createSrc = "user"
			}
		}
		if uex.has("maxDays") && uex["maxDays"] != nil {
			if um := uex.n("maxDays"); um >= 1 && um <= 3650 {
				maxDays = um
				userEx = true
				maxSrc = "user"
			}
		}
		if uex.has("allowPermanent") && uex["allowPermanent"] != nil {
			if b, ok := uex["allowPermanent"].(bool); ok {
				allowPerm = b
				userEx = true
				permSrc = "user"
			}
		}
	}

	if defDays > maxDays {
		defDays = maxDays
	}
	remindDays := int64(1)
	if cfg.has("remindDays") && cfg["remindDays"] != nil {
		remindDays = cfg.n("remindDays")
		if remindDays < 0 {
			remindDays = 0
		}
	}
	return M{
		"allowCreate":    allowCreate,
		"defaultDays":    defDays,
		"maxDays":        maxDays,
		"allowPermanent": allowPerm,
		"remindDays":     remindDays,
		"roleException":  roleEx,
		"userException":  userEx,
		"sources": M{
			"allowCreate":    createSrc,
			"maxDays":        maxSrc,
			"allowPermanent": permSrc,
		},
	}
}

func effectiveLinkPolicy(cfg M, role string) M {
	return effectiveLinkPolicyForUser(cfg, role, nil)
}

func (c *request) linkPolicy() M {
	var userOverride any
	if c.uid != "" {
		if row := c.one("select link_policy from users where id=$1", c.uid); row != nil {
			userOverride = row["link_policy"]
		}
	}
	return effectiveLinkPolicyForUser(c.settings("links"), c.role, userOverride)
}

func (d *db) linkRemindDays() int64 {
	cfg := d.settings("links")
	if !cfg.has("remindDays") || cfg["remindDays"] == nil {
		return 1
	}
	days := cfg.n("remindDays")
	if days < 0 {
		return 0
	}
	return days
}

// sendLinkExpiryReminders sends at-most-once in-app reminders per expiry timestamp
// (LNK-03 / LNK-03.3 / CR-12 / BD-12: in-app only, deduplicated via links.reminded_for).
func (d *db) sendLinkExpiryReminders() int {
	days := d.linkRemindDays()
	if days <= 0 {
		return 0
	}
	rows := d.rows(`with due as (
		update links l
		set reminded_for = l.expires
		from tree t
		join users u on u.id = t.owner
		where l.file = t.id
		  and not t.trashed
		  and u.status = 'active'
		  and l.revoked is null
		  and l.hidden_at is null
		  and l.expires is not null
		  and l.expires > now()
		  and l.expires <= now() + make_interval(days => $1)
		  and (l.cap = 0 or l.downloads < l.cap)
		  and l.reminded_for is distinct from l.expires
		returning l.id, t.owner, t.name, l.expires
	)
	select id, owner, name, expires from due order by expires asc, id asc`, days)
	for _, r := range rows {
		expLabel := r.s("expires")
		if ts, err := time.Parse(time.RFC3339Nano, expLabel); err == nil {
			expLabel = ts.UTC().Format("2006-01-02 15:04 UTC")
		}
		d.notify(r.s("owner"), fmt.Sprintf("分享链接「%s」即将于 %s 到期，可前往「我的分享」一键延长", r.s("name"), expLabel))
	}
	return len(rows)
}

// shortenExistingLinksForPolicy enforces opt-in tightening on existing active share links
// per LNK-03 / §4.5.1, respecting each owner's effective per-user & role exception policy and notifying owners.
// When targetUID is non-empty, only that user's active links are evaluated.
func (c *request) shortenExistingLinksForPolicyScoped(cfg M, targetUID string) (int64, int64) {
	now := time.Now().UTC()
	rows := c.rows(`select l.id,l.expires,t.owner,t.name,u.role,u.link_policy
		from links l
		join tree t on t.id=l.file
		join users u on u.id=t.owner
		where not t.trashed
		  and l.revoked is null
		  and l.hidden_at is null
		  and (l.expires is null or l.expires>now())
		  and ($1='' or t.owner=$1)
		order by l.id asc`, targetUID)
	var shortened int64
	ownerNames := map[string][]string{}
	for _, r := range rows {
		eff := effectiveLinkPolicyForUser(cfg, r.s("role"), r["link_policy"])
		capAt := now.Add(time.Duration(eff.n("maxDays")) * 24 * time.Hour)
		need := false
		if expStr := r.s("expires"); expStr == "" {
			need = !eff.b("allowPermanent")
		} else if curExp, err := time.Parse(time.RFC3339Nano, expStr); err == nil && curExp.After(capAt) {
			need = true
		}
		if !need {
			continue
		}
		c.rows("update links set expires=$2::timestamptz,reminded_for=null where id=$1", r.s("id"), capAt.Format(time.RFC3339Nano))
		shortened++
		owner := r.s("owner")
		ownerNames[owner] = append(ownerNames[owner], r.s("name"))
	}
	owners := make([]string, 0, len(ownerNames))
	for uid := range ownerNames {
		owners = append(owners, uid)
	}
	sort.Strings(owners)
	for _, uid := range owners {
		names := ownerNames[uid]
		if len(names) == 1 {
			c.notify(uid, fmt.Sprintf("管理员收紧了分享有效期规则，你的分享链接「%s」已同步缩短至新的最长期限内，可前往「我的分享」查看", names[0]))
		} else {
			c.notify(uid, fmt.Sprintf("管理员收紧了分享有效期规则，你的 %d 条有效分享链接（含「%s」等）已同步缩短至新的最长期限内，可前往「我的分享」查看", len(names), names[0]))
		}
	}
	if shortened > 0 {
		target := "links"
		if targetUID != "" {
			target = targetUID
		}
		c.auditWith("links-tighten-existing", target, "success", M{
			"shortenedCount": shortened,
			"ownersNotified": int64(len(owners)),
		})
	}
	return shortened, int64(len(owners))
}

func (c *request) shortenExistingLinksForPolicy(cfg M) (int64, int64) {
	return c.shortenExistingLinksForPolicyScoped(cfg, "")
}

func (c *request) clearShareUnlockAttempts(linkID string) {
	c.rows("delete from login_attempts where subject=$1 or subject like $2", "share:"+linkID, "share:"+linkID+":%")
}

func (c *request) failedShareUnlock(k, linkID, fileName, ownerID string) {
	now := time.Now()
	a := c.getAttempt(k)
	a.count++
	a.until = now.Add(shareUnlockLockMinutes * time.Minute)
	a.next = now
	if a.count >= shareUnlockLockAfter {
		a.next = a.until
		if a.count == shareUnlockLockAfter {
			if ownerID != "" {
				c.notify(ownerID, fmt.Sprintf("分享链接「%s」因密码连续输错 %d 次，已对异常来源暂时锁定 %d 分钟（已验证访客及其他来源不受影响）", fileName, shareUnlockLockAfter, shareUnlockLockMinutes))
			}
			c.auditWith("share-password-lock", linkID, "failure", M{"failures": a.count, "lockMinutes": shareUnlockLockMinutes})
		}
	}
	c.rows("insert into login_attempts values($1,$2,$3,$4) on conflict(subject) do update set failures=excluded.failures,until_at=excluded.until_at,next_at=excluded.next_at",
		k, a.count, a.until.UTC().Format(time.RFC3339Nano), a.next.UTC().Format(time.RFC3339Nano))

	pk := c.peerKey()
	pa := c.getAttempt(pk)
	pa.count++
	pa.until = now.Add(time.Hour)
	pa.next = now
	if pa.count == 50 {
		c.audit("suspected-credential-abuse", pk)
		c.notifyRole("superadmin", "同一来源一小时内已累计 50 次验证失败")
	}
	c.rows("insert into login_attempts values($1,$2,$3,$4) on conflict(subject) do update set failures=excluded.failures,until_at=excluded.until_at,next_at=excluded.next_at",
		pk, pa.count, pa.until.UTC().Format(time.RFC3339Nano), pa.next.UTC().Format(time.RFC3339Nano))

	c.auditWith("share-unlock-failed", linkID, "failure", nil)
	c.rows("COMMIT")
}

func recordAudit(actor, action, target string) {
	defer func() { _ = recover() }()
	d := connect()
	defer d.close()
	d.rows("BEGIN")
	d.rows("insert into audit(actor,action,target) values($1,$2,$3)", actor, action, target)
	d.rows("COMMIT")
}

const (
	maxShareNoteRunes             = 200
	shareCreateIdempotencyPurpose = "idemp-share-create"
)

func isValidUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		ch := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if ch != '-' {
				return false
			}
			continue
		}
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
			return false
		}
	}
	return true
}

func parseOptionalIdempotencyKey(h http.Header) string {
	vals := h.Values("Idempotency-Key")
	if len(vals) == 0 {
		return ""
	}
	if len(vals) > 1 {
		bad()
	}
	raw := strings.TrimSpace(vals[0])
	if raw == "" {
		if vals[0] != "" {
			bad()
		}
		return ""
	}
	if !isValidUUID(raw) {
		fail(400, "invalid", "幂等键格式不正确，须为 UUID")
	}
	return strings.ToLower(raw)
}

func shareCreateIdempotencyDigest(uid, idemKey string) string {
	return digest("idemp:share-create:" + uid + ":" + idemKey)
}

func shareCreateRequestHash(fileID, rawEmail, rawUsername, perm string, hasNote bool, note string) string {
	return digest(jsonStr(M{
		"fileId":     fileID,
		"email":      strings.ToLower(strings.TrimSpace(rawEmail)),
		"username":   strings.ToLower(strings.TrimSpace(rawUsername)),
		"permission": perm,
		"hasNote":    hasNote,
		"note":       note,
	}))
}

func parseShareNote(m M) (string, bool) {
	if !m.has("note") || m["note"] == nil {
		return "", false
	}
	raw, ok := m["note"].(string)
	if !ok {
		bad()
	}
	note := strings.ReplaceAll(raw, "\r\n", "\n")
	note = strings.ReplaceAll(note, "\r", "\n")
	note = strings.TrimSpace(note)
	for _, r := range note {
		if r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f) {
			bad()
		}
	}
	if utf8.RuneCountInString(note) > maxShareNoteRunes {
		fail(400, "share_note_too_long", fmt.Sprintf("共享附言不能超过 %d 个字符", maxShareNoteRunes))
	}
	return note, true
}

func decorateLinkRow(x M) M {
	active := !x.has("revokedAt") && !x.b("expired") && !x.b("exhausted") && !x.b("trashed")
	x["active"] = active
	x["copyable"] = active
	delete(x, "trashed")
	return x
}

func (c *request) shares(p []string) any {
	m := c.data
	key := p[1]
	file := m.s("fileId")
	if c.method == "POST" && key == "" {
		if c.node(file, false).s("ownerId") != c.uid {
			deny()
		}
	}
	if p[0] == "shares" {
		switch c.method {
		case "GET":
			return list(c.rows(`select s.id,s.uid "userId",u.username,u.display_name "userDisplayName",case when u.avatar_id<>'' then '/api/v1/users/'||u.id||'/avatar?v='||u.avatar_id else '' end "userAvatarUrl",s.file "fileId",f.name,f.owner "ownerId",o.username "ownerUsername",o.display_name "ownerDisplayName",case when o.avatar_id<>'' then '/api/v1/users/'||o.id||'/avatar?v='||o.avatar_id else '' end "ownerAvatarUrl",s.permission,s.note,s.created "createdAt" from shares s join tree f on f.id=s.file join users u on u.id=s.uid join users o on o.id=f.owner where ((s.uid=$1 and o.status='active') or f.owner=$1) and not f.trashed order by s.created desc,s.id asc`, c.uid))
		case "POST":
			if key != "" {
				bad()
			}
			idemKey := parseOptionalIdempotencyKey(c.r.Header)
			folderNode := c.node(file, false)
			if folderNode.s("kind") != "folder" {
				bad()
			}
			perm := m.s("permission")
			if perm != "read" && perm != "write" {
				bad()
			}
			target := strings.TrimSpace(fallback(m.s("email"), m.s("username")))
			if target == "" {
				bad()
			}
			note, hasNote := parseShareNote(m)
			var idemDigest, idemSubject, reqHash string
			if idemKey != "" {
				idemDigest = shareCreateIdempotencyDigest(c.uid, idemKey)
				idemSubject = "share-create:" + c.uid
				reqHash = shareCreateRequestHash(file, m.s("email"), m.s("username"), perm, hasNote, note)
				if prev := c.one("select payload from challenges where digest=$1 and purpose=$2 and subject=$3 and expires>now()", idemDigest, shareCreateIdempotencyPurpose, idemSubject); prev != nil {
					plain := unseal(prev.s("payload"))
					if plain == "" {
						fail(500, "server", "服务器错误")
					}
					var stored M
					if err := json.Unmarshal([]byte(plain), &stored); err != nil || stored == nil {
						fail(500, "server", "服务器错误")
					}
					if stored.s("reqHash") != reqHash {
						fail(409, "idempotency_conflict", "重复提交标识与先前的共享请求不一致，请核对后重新提交")
					}
					resp, ok := asSettingMap(stored["response"])
					if !ok {
						fail(500, "server", "服务器错误")
					}
					return resp
				}
			}
			u := c.one("select id from users where ((lower(email)=lower($1) and verified) or (lower(username)=lower($1) and $3)) and id<>$2 and status='active'", target, c.uid, c.settings("auth").b("shareByName"))
			if u == nil {
				fail(404, "share_target_unavailable", "无法共享给该用户")
			}
			x := c.one(`insert into shares(id,file,uid,permission,note) values($1,$2,$3,$4,$5) on conflict(file,uid) do update set permission=excluded.permission,note=case when $6 then excluded.note else shares.note end returning id,file "fileId",uid "userId",permission,note,created "createdAt"`, id(), file, u.s("id"), perm, note, hasNote)
			permText := "只读"
			if perm == "write" {
				permText = "读写"
			}
			notifMsg := fmt.Sprintf("有人与你共享了文件夹「%s」（%s）", folderNode.s("name"), permText)
			if x.s("note") != "" {
				notifMsg += "\n附言：" + x.s("note")
			}
			c.notify(u.s("id"), notifMsg)
			c.auditWith("share-create", x.s("id"), "success", M{"fileId": file, "targetUid": u.s("id"), "permission": perm})
			c.change(c.uid, file, "share", u.s("id"))
			if idemKey != "" {
				c.rows(
					"insert into challenges(digest,purpose,subject,payload,expires) values($1,$2,$3,$4,now()+interval '24 hours') on conflict(digest) do update set purpose=excluded.purpose,subject=excluded.subject,payload=excluded.payload,expires=excluded.expires",
					idemDigest, shareCreateIdempotencyPurpose, idemSubject, seal(jsonStr(M{"reqHash": reqHash, "response": x})),
				)
			}
			return x
		case "DELETE":
			gone := require(c.one("delete from shares s using files f where s.file=f.id and s.id=$1 and (f.owner=$2 or s.uid=$2) returning s.id,s.uid,s.file,f.owner,f.name", key, c.uid))
			auditAction := "share-revoke"
			if gone.s("uid") == c.uid && gone.s("owner") != c.uid {
				auditAction = "share-leave"
				c.notify(gone.s("owner"), fmt.Sprintf("对方已退出共享文件夹「%s」", gone.s("name")))
			}
			c.auditWith(auditAction, gone.s("id"), "success", M{"fileId": gone.s("file"), "targetUid": gone.s("uid")})
			c.change(gone.s("owner"), gone.s("file"), "share-revoke", gone.s("uid"))
			if gone.s("uid") != "" && gone.s("uid") != gone.s("owner") {
				// Record an opaque self-owned marker (empty fileId) so offline sharees catch up on revocation
				// via GET /changes without leaking any folder ID, name, or future events.
				c.change(gone.s("uid"), "", "share-revoked")
			}
			return nil
		case "PATCH":
			perm := m.s("permission")
			if perm != "read" && perm != "write" {
				bad()
			}
			note, hasNote := parseShareNote(m)
			upd := require(c.one("update shares s set permission=$3,note=case when $5 then $4 else s.note end from files f where s.file=f.id and s.id=$1 and f.owner=$2 returning s.id,s.permission,s.note,s.uid,s.file", key, c.uid, perm, note, hasNote))
			c.auditWith("share-update", upd.s("id"), "success", M{"fileId": upd.s("file"), "targetUid": upd.s("uid"), "permission": upd.s("permission")})
			c.change(c.uid, upd.s("file"), "share-update", upd.s("uid"))
			return M{"id": upd.s("id"), "permission": upd.s("permission"), "note": upd.s("note")}
		}
	}
	switch c.method {
	case "GET":
		if p[2] == "visits" {
			if p[3] != "" && p[3] != "export" {
				bad()
			}
			require(c.one("select l.id from links l join files f on f.id=l.file where f.owner=$1 and l.id=$2 and l.hidden_at is null", c.uid, key))
			export := p[3] == "export"
			lim := 200
			if export {
				lim = 10000
			}
			rows := c.rows(`select v.id::text,coalesce(nullif(v.file,''),l.file,'') "fileId",coalesce(nullif(v.file_name,''),f.name,'') "fileName",v.action,v.ip,v.agent,v.created "createdAt",'unknown'::text region from visits v join links l on l.id=v.link join files f on f.id=l.file where f.owner=$1 and l.id=$2 and l.hidden_at is null order by v.id desc limit $3`, c.uid, key, lim)
			if export {
				c.writeCSV("link-visits.csv", []string{"id", "fileId", "fileName", "action", "ip", "agent", "createdAt", "region"}, rows)
				return nil
			}
			return M{"items": rows, "geoStatus": offlineGeoStatus()}
		}
		rows := c.rows(linkSQL+`,t.trashed,(l.expires is not null and l.expires<=now()) expired,(l.cap>0 and l.downloads>=l.cap) exhausted from links l join tree t on l.file=t.id where t.owner=$1 and l.hidden_at is null and ($2='' or l.file=$2) order by l.created desc`, c.uid, c.q("fileId"))
		for _, x := range rows {
			decorateLinkRow(x)
		}
		return M{"items": rows, "policy": c.linkPolicy()}
	case "POST":
		if key == "batch" && p[2] == "" {
			return c.linksBatch()
		}
		if key != "" && p[2] == "copy" {
			l := c.one(`select l.id,l.file,l.token,l.token_cipher,l.expires,l.downloads,l.cap,l.preview,l.direct,l.revoked,t.name,t.kind,t.trashed,t.owner,(l.expires is not null and l.expires<=now()) expired,(l.cap>0 and l.downloads>=l.cap) exhausted from links l join tree t on l.file=t.id where l.id=$1 and t.owner=$2 and l.hidden_at is null`, key, c.uid)
			if l == nil {
				recordAudit(c.uid, "link-copy:denied", key)
				missing()
			}
			if l.has("revoked") || l.b("trashed") || l.b("expired") {
				recordAudit(c.uid, "link-copy:gone", key)
				fail(410, "gone", "链接已失效")
			}
			if l.b("exhausted") {
				recordAudit(c.uid, "link-copy:limit", key)
				fail(410, "limit", "分享访问次数已用完")
			}
			rawTok, ok := unsealLinkToken(l.s("id"), c.uid, l.s("token_cipher"))
			if !ok || digest(rawTok) != l.s("token") {
				recordAudit(c.uid, "link-copy:unavailable", key)
				fail(422, "link_unrecoverable", "无法取回原链接，请重新创建分享链接")
			}
			c.audit("link-copy:ok", key)
			allowDirect := l.b("direct") && !l.b("preview") && l.s("kind") == "file"
			res := M{
				"id":          l.s("id"),
				"url":         publicOrigin() + "/s/" + rawTok,
				"direct":      allowDirect,
				"previewOnly": l.b("preview"),
			}
			if allowDirect {
				res["directUrl"] = publicOrigin() + "/d/" + rawTok + "/" + url.PathEscape(l.s("name"))
			}
			return res
		}
		if key != "" {
			bad()
		}
		f := c.node(file, false)
		a := c.linkPolicy()
		if !a.b("allowCreate") {
			scope := "site"
			if srcs, ok := asSettingMap(a["sources"]); ok && srcs.s("allowCreate") != "" {
				scope = srcs.s("allowCreate")
			}
			msg := "管理员已暂停全站新建分享链接，已有链接与站内共享不受影响"
			if scope == "user" {
				msg = "管理员已限制你的账号新建分享链接，已有链接与站内共享不受影响"
			}
			failExtra(403, "link_create_disabled", msg, M{"scope": scope})
		}
		if m.b("direct") && (m.b("previewOnly") || f.s("kind") != "file") {
			bad()
		}
		if utf8.RuneCountInString(m.s("note")) > 500 {
			bad()
		}
		capVal := m.n("maxDownloads")
		if capVal < 0 || capVal > 100000 {
			fail(400, "invalid", "访问次数上限须为 0（不限）或 1 至 100000 之间的整数")
		}
		if pw := m.s("password"); pw != "" {
			n := utf8.RuneCountInString(pw)
			if n < 4 || n > 64 {
				bad()
			}
		}
		expires := time.Now().Add(time.Hour * 24 * time.Duration(a.n("defaultDays")))
		if m.s("expiresAt") != "" && !m.b("permanent") {
			var e error
			expires, e = time.Parse(time.RFC3339Nano, m.s("expiresAt"))
			if e != nil || !expires.After(time.Now()) || expires.After(time.Now().Add(time.Hour*24*time.Duration(a.n("maxDays")))) {
				bad()
			}
		}
		exp := expires.UTC().Format(time.RFC3339Nano)
		if m.b("permanent") {
			if !a.b("allowPermanent") {
				deny()
			}
			exp = ""
		}
		pass := ""
		if m.s("password") != "" {
			pass = passwordOp(m.s("password"), "")
		}
		lid, rawTok := id(), id()
		tokHash := digest(rawTok)
		tokCipher := sealLinkToken(lid, c.uid, rawTok)
		x := c.one(`insert into links(id,file,token,token_cipher,password,expires,cap,preview,direct,note) values($1,$2,$3,$4,$5,nullif($6,'')::timestamptz,$7,$8,$9,$10) returning id,file "fileId",expires "expiresAt",cap "maxDownloads",note,preview "previewOnly",direct`, lid, file, tokHash, tokCipher, pass, exp, capVal, m.b("previewOnly"), m.b("direct"), m.s("note"))
		c.audit("link-create", lid)
		x["token"] = rawTok
		x["url"] = publicOrigin() + "/s/" + rawTok
		if m.b("direct") {
			x["directUrl"] = publicOrigin() + "/d/" + rawTok + "/" + url.PathEscape(f.s("name"))
		}
		return x
	case "PATCH":
		cur := require(c.one(`select l.id,l.file,l.password,l.expires "expiresAt",l.cap "maxDownloads",l.preview "previewOnly",l.direct,l.note,l.revoked "revokedAt",t.kind,t.trashed from links l join tree t on t.id=l.file where l.id=$1 and t.owner=$2 and l.hidden_at is null`, key, c.uid))
		clearPW := m.has("clearPassword") && m.b("clearPassword")
		pwProvided := m.has("password") && m["password"] != nil
		newPW := m.s("password")
		if clearPW && newPW != "" {
			bad()
		}
		pwChanging := clearPW || pwProvided
		mutatedRule := pwChanging || m.has("expiresAt") || m.has("permanent") || m.has("maxDownloads") || m.has("previewOnly") || m.has("direct")
		if mutatedRule && (cur.has("revokedAt") || cur.b("trashed")) {
			fail(410, "gone", "链接已失效，无法修改规则")
		}
		passVal := cur.s("password")
		if clearPW || (pwProvided && newPW == "") {
			passVal = ""
		} else if pwProvided {
			n := utf8.RuneCountInString(newPW)
			if n < 4 || n > 64 {
				bad()
			}
			passVal = passwordOp(newPW, "")
		}
		note := cur.s("note")
		if m.has("note") {
			note = m.s("note")
			if utf8.RuneCountInString(note) > 500 {
				bad()
			}
		}
		exp := cur.s("expiresAt")
		a := c.linkPolicy()
		if m.has("permanent") && m.b("permanent") {
			if !a.b("allowPermanent") {
				deny()
			}
			exp = ""
		} else if m.has("expiresAt") {
			rawExp := m.s("expiresAt")
			if rawExp == "" {
				bad()
			}
			expires, e := time.Parse(time.RFC3339Nano, rawExp)
			if e != nil || !expires.After(time.Now()) || expires.After(time.Now().Add(time.Hour*24*time.Duration(a.n("maxDays")))) {
				bad()
			}
			exp = expires.UTC().Format(time.RFC3339Nano)
		} else if m.has("permanent") && !m.b("permanent") && exp == "" {
			exp = time.Now().Add(time.Hour * 24 * time.Duration(a.n("defaultDays"))).UTC().Format(time.RFC3339Nano)
		}
		capVal := cur.n("maxDownloads")
		if m.has("maxDownloads") {
			capVal = m.n("maxDownloads")
			if capVal < 0 || capVal > 100000 {
				fail(400, "invalid", "访问次数上限须为 0（不限）或 1 至 100000 之间的整数")
			}
		}
		previewVal := cur.b("previewOnly")
		if m.has("previewOnly") {
			previewVal = m.b("previewOnly")
		}
		directVal := cur.b("direct")
		if m.has("direct") {
			directVal = m.b("direct")
		}
		if directVal && (previewVal || cur.s("kind") != "file") {
			bad()
		}
		x := require(c.one(`update links l set password=$3,note=$4,expires=nullif($5,'')::timestamptz,reminded_for=case when l.expires is distinct from nullif($5,'')::timestamptz then null else l.reminded_for end,cap=$6,preview=$7,direct=$8 from tree t where t.id=l.file and t.owner=$1 and l.id=$2 and l.hidden_at is null returning l.id,l.file "fileId",t.owner "ownerId",t.name,t.kind,t.trashed,l.expires "expiresAt",l.downloads,l.cap "maxDownloads",l.preview "previewOnly",l.direct,l.note,l.created "createdAt",l.revoked "revokedAt",l.password<>'' "protected",(l.expires is not null and l.expires<=now()) expired,(l.cap>0 and l.downloads>=l.cap) exhausted`, c.uid, key, passVal, note, exp, capVal, previewVal, directVal))
		if pwChanging {
			c.rows("delete from challenges where purpose='unlock' and subject=$1", key)
			c.clearShareUnlockAttempts(key)
		}
		c.audit("link-update", key)
		return decorateLinkRow(x)
	case "DELETE":
		require(c.one("update links l set revoked=coalesce(l.revoked,now()),token_cipher='' from files f where f.id=l.file and f.owner=$1 and l.id=$2 and l.hidden_at is null returning l.id", c.uid, key))
		c.rows("delete from challenges where purpose='unlock' and subject=$1", key)
		c.clearShareUnlockAttempts(key)
		c.audit("link-revoke", key)
		return nil
	}
	bad()
	return nil
}

func (c *request) linksBatch() M {
	m := c.data
	rawIDs, ok := m["ids"].([]any)
	if !ok || len(rawIDs) == 0 || len(rawIDs) > 500 {
		bad()
	}
	act := m.s("action")
	var addDays int64
	var targetExp time.Time
	hasDays, hasTarget := false, false
	pol := c.linkPolicy()
	maxDays := pol.n("maxDays")
	now := time.Now().UTC()
	maxAllowed := now.Add(time.Hour * 24 * time.Duration(maxDays))
	switch act {
	case "extend":
		if m.has("days") && m["days"] != nil && m.s("days") != "" {
			addDays = m.n("days")
			if addDays < 1 || addDays > 3650 {
				bad()
			}
			hasDays = true
		}
		if rawExp := m.s("expiresAt"); rawExp != "" {
			t, err := time.Parse(time.RFC3339Nano, rawExp)
			if err != nil || !t.After(now) {
				bad()
			}
			if t.After(maxAllowed) {
				fail(400, "max_days_exceeded", fmt.Sprintf("到期时间不能超过站点允许的最长期限（%d 天）", maxDays))
			}
			targetExp = t.UTC()
			hasTarget = true
		}
		if hasDays == hasTarget {
			bad()
		}
	case "revoke", "delete":
	default:
		bad()
	}

	seen := map[string]bool{}
	succeeded := []M{}
	failed := []M{}
	for _, raw := range rawIDs {
		itemID := fmt.Sprint(raw)
		if itemID == "" || seen[itemID] {
			continue
		}
		seen[itemID] = true
		out, errProb := c.tryLinkBatchItem(itemID, act, hasDays, addDays, targetExp, now, maxDays, maxAllowed)
		if errProb != nil {
			failed = append(failed, M{"id": itemID, "status": errProb.status, "code": errProb.code, "message": errProb.msg})
			continue
		}
		succeeded = append(succeeded, out)
	}
	return M{"succeeded": succeeded, "failed": failed}
}

func (c *request) tryLinkBatchItem(itemID, act string, hasDays bool, addDays int64, targetExp, now time.Time, maxDays int64, maxAllowed time.Time) (out M, errProb *problem) {
	c.rows("SAVEPOINT link_batch_item")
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
			c.rows("ROLLBACK TO SAVEPOINT link_batch_item")
			c.rows("RELEASE SAVEPOINT link_batch_item")
			errProb = &p
		}
	}()
	cur := require(c.one(`select l.id,l.expires "expiresAt",l.revoked "revokedAt",t.trashed,(l.expires is not null and l.expires<=now()) expired,(l.cap>0 and l.downloads>=l.cap) exhausted from links l join tree t on t.id=l.file where l.id=$1 and t.owner=$2 and l.hidden_at is null`, itemID, c.uid))
	switch act {
	case "extend":
		if cur.has("revokedAt") || cur.b("trashed") {
			fail(410, "gone", "已撤销或原文件已删除的链接无法延长")
		}
		curExpStr := cur.s("expiresAt")
		if curExpStr == "" {
			fail(409, "already_permanent", "该链接已是永久有效，无需延长")
		}
		curExp, err := time.Parse(time.RFC3339Nano, curExpStr)
		if err != nil {
			bad()
		}
		var nextExp time.Time
		if hasDays {
			base := now
			if curExp.After(now) {
				base = curExp
			}
			nextExp = base.Add(time.Hour * 24 * time.Duration(addDays)).UTC()
		} else {
			if !targetExp.After(curExp) {
				fail(409, "conflict", "当前到期时间已晚于或等于所选目标时间")
			}
			nextExp = targetExp
		}
		if nextExp.After(maxAllowed) {
			fail(400, "max_days_exceeded", fmt.Sprintf("延长后超过站点允许的最长期限（%d 天）", maxDays))
		}
		expStr := nextExp.Format(time.RFC3339Nano)
		c.rows("update links set expires=$2::timestamptz,reminded_for=null where id=$1", itemID, expStr)
		c.audit("link-extend", itemID)
		out = M{"id": itemID, "expiresAt": expStr}
	case "revoke":
		if cur.has("revokedAt") {
			fail(409, "already_revoked", "链接已处于撤销状态")
		}
		c.rows("update links set revoked=now(),token_cipher='' where id=$1", itemID)
		c.rows("delete from challenges where purpose='unlock' and subject=$1", itemID)
		c.clearShareUnlockAttempts(itemID)
		c.audit("link-revoke", itemID)
		out = M{"id": itemID}
	case "delete":
		inactive := cur.has("revokedAt") || cur.b("trashed") || cur.b("expired") || cur.b("exhausted")
		if !inactive {
			fail(409, "link_active", "生效中的链接不能直接移除记录，请先撤销访问")
		}
		c.rows("update links set hidden_at=now(),token_cipher='' where id=$1 and hidden_at is null", itemID)
		c.rows("delete from challenges where purpose='unlock' and subject=$1", itemID)
		c.clearShareUnlockAttempts(itemID)
		c.audit("link-remove-record", itemID)
		out = M{"id": itemID}
	default:
		bad()
	}
	c.rows("RELEASE SAVEPOINT link_batch_item")
	return out, nil
}
func (c *request) public(p []string) any {
	l := require(c.one("select l.*,t.owner file_owner,t.name file_name,u.status owner_status,coalesce(nullif(u.display_name,''),u.username,'') sharer_name,l.expires<=now() expired from links l join tree t on t.id=l.file join users u on u.id=t.owner where l.token=$1 and not t.trashed", digest(p[1])))
	if l.b("expired") && !l.has("revoked") && !l.has("hidden_at") && l.s("owner_status") == "active" {
		failExtra(410, "gone", "链接已过期，请联系分享者重新获取", M{"reason": "expired"})
	}
	if l.has("revoked") || l.has("hidden_at") || l.s("owner_status") != "active" {
		fail(410, "gone", "链接已失效")
	}
	op := p[2]
	if p[0] == "d" {
		if !l.b("direct") || l.b("preview") {
			deny()
		}
		op = "download"
	}
	if c.method == "POST" && op == "unlock" {
		// LNK-04 / LNK-04.1: attempts 1..5 fail with 403; attempt 6+ requires captcha (403 challenge_required);
		// failure #20 activates the 15-minute per-visitor-IP lock, sends the single owner notice + audit, and
		// returns 403; attempt #21 (checked before captcha) is the first response returning 423 share_locked + wait time.
		vk := c.shareVisitorKey()
		limit("unlock:"+vk, 30)
		k := "share:" + l.s("id") + ":" + vk
		a := c.getAttempt(k)
		if time.Now().Before(a.next) {
			retrySec := int64((time.Until(a.next) + time.Second - 1) / time.Second)
			if retrySec < 1 {
				retrySec = 1
			}
			c.w.Header().Set("Retry-After", fmt.Sprintf("%d", retrySec))
			mins := (retrySec + 59) / 60
			failExtra(423, "share_locked", fmt.Sprintf("分享密码连续输入错误过多，当前来源已暂时锁定，请约 %d 分钟后再试", mins), M{
				"retryAfterSeconds": retrySec,
				"lockedUntil":       a.next.UTC().Format(time.RFC3339),
			})
		}
		if a.count >= shareUnlockChallengeAfter {
			c.proof("unlock")
		}
		if !verify(c.data.s("password"), l.s("password")) {
			c.recordVisit(l.s("id"), l.s("file"), l.s("file_name"), l.s("file_owner"), "password_failed")
			c.failedShareUnlock(k, l.s("id"), l.s("file_name"), l.s("file_owner"))
			deny()
		}
		c.rows("delete from login_attempts where subject=$1", k)
		pass := id()
		c.set("link", pass, 600)
		c.rows("insert into challenges(digest,purpose,subject,expires) values($1,'unlock',$2,now()+interval '10 minutes') on conflict(digest) do update set expires=excluded.expires", digest(pass), l.s("id"))
		return nil
	}
	if c.method != "GET" {
		bad()
	}
	if op != "" && op != "download" && op != "preview" && op != "playback" && op != "archive" && op != "subtitles" && op != "subtitle" {
		bad()
	}
	if op == "download" && l.b("preview") {
		deny()
	}
	if l.s("password") != "" && (c.one("select subject from challenges where digest=$1 and purpose='unlock' and subject=$2 and expires>now()", digest(c.cookie("link")), l.s("id")) == nil) {
		c.w.Header().Set("X-Playback-Error", "password_required")
		fail(403, "password_required", "请输入分享密码")
	}
	if c.q("entry") != "" {
		deny()
	}
	root := l.s("file")
	target := fallback(c.q("fileId"), fallback(c.q("parentId"), root))
	f := require(c.one(`select id,name,kind,coalesce(size,0) size,updated "updatedAt",version_id "versionId",blob,pool,hash from tree where id=$1 and $2=any(ids) and not trashed`, target, root))
	c.traffic(l, f, op)
	if c.r.Method != "HEAD" && op != "subtitles" {
		visitOp := fallback(op, "view")
		if visitOp == "archive" || visitOp == "subtitle" {
			visitOp = "preview"
		}
		c.recordVisit(l.s("id"), f.s("id"), f.s("name"), l.s("file_owner"), visitOp)
	}
	if op == "" {
		dirOrder := "asc"
		if c.q("order") == "desc" {
			dirOrder = "desc"
		}
		q := strings.TrimSpace(c.q("q"))
		if utf8.RuneCountInString(q) > 100 {
			bad()
		}
		var items []M
		if f.s("kind") == "folder" {
			if q != "" {
				items = c.rows(`select t.id,t.name,t.kind,coalesce(t.size,0) size,t.updated "updatedAt",t.version_id "versionId",t.blob,t.pool,
					coalesce((
						select string_agg(a.name,'/' order by p.ord)
						from unnest(t.ids) with ordinality as p(aid,ord)
						join files a on a.id=p.aid
						where p.ord<cardinality(t.ids)
							and p.ord>array_position(t.ids,$1)
					),'') "path"
					from tree t
					where $1=any(t.ids) and t.id<>$1 and not t.trashed and strpos(lower(t.name),lower($2))>0
					order by (t.kind='folder') desc, lower(t.name) `+dirOrder+`, t.id `+dirOrder+`
					limit 500`, target, q)
			} else {
				items = c.rows(`select id,name,kind,coalesce(size,0) size,updated "updatedAt",version_id "versionId",blob,pool
					from tree where parent=$1 and not trashed
					order by (kind='folder') desc, lower(name) `+dirOrder+`, id `+dirOrder, target)
			}
		} else {
			items = []M{}
		}
		allRows := make([]M, 0, 1+len(items))
		allRows = append(allRows, f)
		allRows = append(allRows, items...)
		c.db.annotateContentAvailability(allRows, func(m M) bool { return m.s("kind") == "file" })
		for _, it := range items {
			clean(it)
		}
		out := M{
			"file":          clean(f),
			"sharerName":    l.s("sharer_name"),
			"previewOnly":   l.b("preview"),
			"note":          l.s("note"),
			"expiresAt":     l.s("expires"),
			"officePreview": officePublicAvailability(c.optionalSettings("media")),
			"items":         items,
		}
		if q != "" {
			out["query"] = q
		}
		return out
	}
	c.link = l.s("id")
	c.linkOwner = l.s("file_owner")
	if op == "subtitles" || op == "subtitle" {
		return c.publicSubtitles(f, root, op)
	}
	return c.stream(f, op, true)
}
