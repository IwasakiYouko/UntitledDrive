// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	_ "embed"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

func (d *db) settings(s string) M {
	v, ok := require(d.one("select vals from settings where section=$1", s))["vals"].(map[string]any)
	if !ok {
		bad()
	}
	return v
}

func (d *db) optionalSettings(s string) M {
	row := d.one("select vals from settings where section=$1", s)
	if row == nil {
		return nil
	}
	v, ok := row["vals"].(map[string]any)
	if !ok {
		return nil
	}
	return v
}

const userFields = `id,username,display_name "displayName",role,status,email,verified,quota,coalesce(pool,'') "poolId",preferences,link_policy "linkPolicyOverride",password<>'' "hasPassword",totp<>'' totp,avatar_id<>'' "hasAvatar",case when avatar_id<>'' then '/api/v1/users/'||id||'/avatar?v='||avatar_id else '' end "avatarUrl",accepted_terms_version "acceptedTermsVersion",accepted_terms_at "acceptedTermsAt",accepted_terms_lang "acceptedTermsLang",delete_after "deleteAfter",status_changed_at "statusChangedAt",created "createdAt",(select coalesce(sum(b.size),0) from files f join versions v on v.file=f.id join blobs b on v.blob=b.id where f.owner=users.id) used`

func validateDisplayName(raw string) string {
	s := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(s)
	if n < 1 || n > 40 {
		fail(400, "invalid", "显示名称长度须为 1 至 40 个字符")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			fail(400, "invalid", "显示名称不能包含控制字符")
		}
	}
	return s
}

func (d *db) user(uid string) M {
	return require(d.one("select "+userFields+" from users where id=$1", uid))
}
func password(p string, u M) string {
	validatePasswordPolicy(p, u)
	return passwordOp(p, "")
}
func (c *request) hashPassword(p string, u M) string {
	minLen := defaultMinPasswordLength
	if c != nil && c.db != nil {
		minLen = authMinPasswordLength(c.optionalSettings("auth"))
	}
	validatePasswordPolicyWithMin(p, u, minLen)
	return passwordOp(p, "")
}
func (c *request) createManagedUserWithoutPassword(role string) M {
	m := c.data
	email := strings.ToLower(strings.TrimSpace(m.s("email")))
	address(email)
	if c.one("select id from users where email<>'' and lower(email)=lower($1)", email) != nil {
		fail(400, "email_in_use", "邮箱已被使用")
	}
	name := strings.TrimSpace(m.s("username"))
	if name == "" {
		local, _, _ := strings.Cut(email, "@")
		var clean strings.Builder
		for _, r := range local {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '.' || r == '-' {
				clean.WriteRune(r)
			}
			if clean.Len() >= 48 {
				break
			}
		}
		baseName := clean.String()
		if baseName == "" {
			baseName = "user"
		}
		name = baseName
		if c.one("select id from users where lower(username)=lower($1)", name) != nil {
			name = baseName + "-" + id()[:6]
		}
	}
	if !regexp.MustCompile(`^[\pL\pN_.-]{1,64}$`).MatchString(name) {
		bad()
	}
	quota := c.settings("auth").n("defaultQuota")
	if m.has("quota") {
		quota = m.n("quota")
		if quota < 0 {
			bad()
		}
	}
	displayName := name
	if rawDN := strings.TrimSpace(m.s("displayName")); rawDN != "" {
		displayName = validateDisplayName(rawDN)
	}
	uid := id()
	c.rows("insert into users(id,username,display_name,password,email,verified,role,status,quota) values($1,$2,$3,'',$4,false,$5,'active',$6)",
		uid, name, displayName, email, role, quota)
	setupTok := id()
	c.rows("insert into challenges(digest,purpose,subject,expires) values($1,'reset-token',$2,now()+interval '24 hours')", digest(setupTok), uid)
	c.auditWith("admin-create-user", uid, "success", M{"role": role})
	u := c.user(uid)
	u["setupToken"] = setupTok
	u["setupUrl"] = publicOrigin() + "/reset?token=" + setupTok
	u["setupExpiresIn"] = int64(86400)
	return u
}

func (c *request) create(role, status string) M {
	return c.createWithTerms(role, status, nil, "")
}
func (c *request) createWithTerms(role, status string, termsVer *int64, termsLang string) M {
	return c.createWithTermsQuota(role, status, termsVer, termsLang, nil)
}
func (c *request) createWithTermsQuota(role, status string, termsVer *int64, termsLang string, quotaOverride *int64) M {
	m := c.data
	name := strings.TrimSpace(m.s("username"))
	email := strings.ToLower(strings.TrimSpace(m.s("email")))
	if email != "" {
		address(email)
		if c.path == "/register" && c.one("select id from users where email<>'' and lower(email)=lower($1)", email) != nil {
			fail(409, "conflict", "无法使用此邮箱注册，请换一个或直接登录")
		}
	}
	if !regexp.MustCompile(`^[\pL\pN_.-]{1,64}$`).MatchString(name) {
		bad()
	}
	quota := c.settings("auth").n("defaultQuota")
	if quotaOverride != nil && *quotaOverride >= 0 {
		quota = *quotaOverride
	}
	if c.path == "/admin/users" && m.has("quota") {
		quota = m.n("quota")
		if quota < 0 {
			bad()
		}
	}
	displayName := name
	if rawDN := strings.TrimSpace(m.s("displayName")); rawDN != "" {
		displayName = validateDisplayName(rawDN)
	}
	uid := id()
	if termsVer != nil {
		c.rows("insert into users(id,username,display_name,password,email,role,status,quota,accepted_terms_version,accepted_terms_at,accepted_terms_lang) values($1,$2,$3,$4,$5,$6,$7,$8,$9,now(),$10)",
			uid, name, displayName, c.hashPassword(m.s("password"), m), email, role, status, quota, *termsVer, termsLang)
	} else {
		c.rows("insert into users(id,username,display_name,password,email,role,status,quota) values($1,$2,$3,$4,$5,$6,$7,$8)",
			uid, name, displayName, c.hashPassword(m.s("password"), m), email, role, status, quota)
	}
	c.audit("create", uid)
	return c.user(uid)
}
func totpSetupDigest(sid string) string {
	return digest("totp-setup:" + sid)
}

func (d *db) userTotpPolicyRequired(role string) bool {
	return role == "user" && d.settings("auth").b("requireUserTotp")
}

// isSessionTotpSetupRestricted reports whether the given session was established after
// A4 enabled requireUserTotp for a standard user without TOTP and is still pending binding.
// Pre-existing sessions have no totp-setup marker and are not forcibly interrupted (ADR 0013 TQ-04
// remains pending user decision). Disabling requireUserTotp, promoting the user, or confirming
// TOTP lifts the restriction immediately without requiring re-login.
func (d *db) isSessionTotpSetupRestricted(sid, uid, role string) bool {
	if sid == "" || uid == "" || !d.userTotpPolicyRequired(role) {
		return false
	}
	return d.one(`select 1 x
		from users u
		join challenges ch on ch.digest=$1 and ch.purpose='totp-setup' and ch.subject=u.id and ch.expires>now()
		where u.id=$2 and u.role='user' and u.totp=''`,
		totpSetupDigest(sid), uid) != nil
}

func (c *request) isTotpSetupRestricted() bool {
	return c.db.isSessionTotpSetupRestricted(c.sid, c.uid, c.role)
}

func failTotpSetupRequired() {
	fail(403, "totp_setup_required", "站点已要求普通用户开启二次验证，请先完成验证器绑定后再继续使用")
}

func parseUserAgentSummary(ua string) (browser, osName string) {
	low := strings.ToLower(ua)
	switch {
	case strings.Contains(low, "micromessenger"):
		browser = "WeChat"
	case strings.Contains(low, "edg/") || strings.Contains(low, "edgios/") || strings.Contains(low, "edga/"):
		browser = "Edge"
	case strings.Contains(low, "opr/") || strings.Contains(low, "opera"):
		browser = "Opera"
	case strings.Contains(low, "firefox/") || strings.Contains(low, "fxios/"):
		browser = "Firefox"
	case strings.Contains(low, "chrome/") || strings.Contains(low, "crios/"):
		browser = "Chrome"
	case strings.Contains(low, "safari/"):
		browser = "Safari"
	case strings.Contains(low, "curl/"):
		browser = "curl"
	default:
		browser = "未知浏览器"
	}
	switch {
	case strings.Contains(low, "iphone") || strings.Contains(low, "ipad") || strings.Contains(low, "ipod"):
		osName = "iOS"
	case strings.Contains(low, "android"):
		osName = "Android"
	case strings.Contains(low, "windows"):
		osName = "Windows"
	case strings.Contains(low, "mac os x") || strings.Contains(low, "macintosh"):
		osName = "macOS"
	case strings.Contains(low, "linux"):
		osName = "Linux"
	default:
		osName = "未知系统"
	}
	return browser, osName
}

func (c *request) loginDeviceFingerprint(uid string) (fp, browser, osName string) {
	ua := ""
	if c != nil && c.r != nil {
		ua = c.r.UserAgent()
	}
	browser, osName = parseUserAgentSummary(ua)
	netPrefix := "unknown"
	if res := c.resolveClientIP(); res.effectiveOK {
		ip := res.effective.Unmap()
		if ip.Is4() {
			netPrefix = netip.PrefixFrom(ip, 24).Masked().String()
		} else {
			netPrefix = netip.PrefixFrom(ip, 48).Masked().String()
		}
	}
	return digest("device:" + uid + ":" + browser + ":" + osName + ":" + netPrefix), browser, osName
}

func (c *request) login(uid, method string) M {
	return c.startSessionWithRemember(uid, method, false, true)
}
func (c *request) startSession(uid, method string, second bool) M {
	return c.startSessionWithRemember(uid, method, second, true)
}
func (c *request) startSessionWithRemember(uid, method string, second, remember bool) M {
	u := c.user(uid)
	if u.s("status") != "active" {
		switch u.s("status") {
		case "pending":
			fail(403, "account_pending", "账号正在等待管理员审核，审核通过后方可登录使用")
		case "disabled":
			fail(403, "account_disabled", "账号已停用，请联系管理员")
		case "pending_delete":
			fail(403, "account_pending_delete", "账号已进入删除等待期，无法登录，请联系管理员")
		default:
			deny()
		}
	}
	if u.b("totp") && !second {
		t := id()
		payload := method
		if !remember {
			payload = method + "|session"
		}
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'totp',$2,$3,now()+interval '5 minutes')", digest(t), uid, payload)
		c.status = 202
		return M{"challengeId": t}
	}
	sid := id()
	t := id()
	c.rows("delete from sessions where id=$1 or expires<=now()", c.sid)
	if c.sid != "" {
		c.rows("delete from challenges where digest=$1 and purpose='totp-setup'", totpSetupDigest(c.sid))
	}
	expExpr := "now()+interval '7 days'"
	cookieAge := 604800
	if !remember {
		expExpr = "now()+interval '24 hours'"
		cookieAge = 0
	}
	c.rows("insert into sessions(id,digest,uid,agent,method,expires) values($1,$2,$3,left($4,200),$5,"+expExpr+")", sid, digest(t), uid, c.r.UserAgent(), method)
	reqPolicy := c.db.userTotpPolicyRequired(u.s("role"))
	needSetup := reqPolicy && !u.b("totp")
	if needSetup {
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'totp-setup',$2,'',"+expExpr+") on conflict(digest) do update set expires=excluded.expires", totpSetupDigest(sid), uid)
	}
	c.set("drive", t, cookieAge)
	c.uid = uid
	c.sid = sid
	c.role = u.s("role")
	// Only a completed sign-in counts, including the final TOTP step.
	// Keep the channel name, never the external subject or profile.
	if vendorLabels[method] != "" || method == "wechat-union" || method == "oidc" || method == "oauth2" {
		c.auditWith("login", uid, "success", M{"provider": method})
	} else {
		c.audit("login", uid)
	}
	fp, browser, osName := c.loginDeviceFingerprint(uid)
	if inserted := c.one(`insert into known_devices(uid,fingerprint,browser,os) values($1,$2,$3,$4)
		on conflict(uid,fingerprint) do nothing returning fingerprint`, uid, fp, browser, osName); inserted != nil {
		c.notify(uid, fmt.Sprintf("检测到新设备登录（%s / %s），如非本人操作请立即修改密码并退出其他设备", browser, osName))
		c.auditWith("login-new-device", uid, "success", M{"browser": browser, "os": osName})
		if u.b("verified") && validEmailFormat(u.s("email")) && c.settings("smtp").b("enabled") {
			toEmail := strings.TrimSpace(u.s("email"))
			brand, logo := c.siteBrandAndLogo()
			rm := renderMailTemplate(mailKindSecurity, c.mailLangForUser(uid), brand, mailTemplateParams{
				SecurityEvent: "new_device",
				DeviceBrowser: browser,
				DeviceOS:      osName,
			}, logo != nil)
			c.onCommit = append(c.onCommit, func() {
				sendSecurityNoticeMIMEBestEffort(toEmail, rm, logo, uid)
			})
		}
	} else {
		c.rows("update known_devices set last_seen=now() where uid=$1 and fingerprint=$2", uid, fp)
	}
	u["totpRequired"] = reqPolicy
	u["totpSetupRequired"] = needSetup
	return sanitizeSelfUser(u)
}

var rates = map[string][]time.Time{}
var rateLock sync.Mutex

func limit(k string, n int) {
	rateLock.Lock()
	defer rateLock.Unlock()
	a := rates[k]
	for len(a) > 0 && time.Since(a[0]) > time.Minute {
		a = a[1:]
	}
	if len(a) >= n {
		fail(429, "limited", "稍后再试")
	}
	rates[k] = append(a, time.Now())
}
func (c *request) recent() {
	if c.one("select id from sessions where id=$1 and renewed>now()-interval '10 minutes'", c.sid) == nil {
		fail(403, "reauth", "请重新验证")
	}
}
func (c *request) checkPassword(p string) {
	limit("password", 16)
	u := c.one("select password from users where id=$1", c.uid)
	if !verify(p, u.s("password")) {
		deny()
	}
}
//go:embed migrations/install_001.sql
var installMigration string

func (d *db) installSchema() {
	if d.one("select v from storage_revision where v=5") == nil {
		d.rows(installMigration)
		d.rows("insert into storage_revision values(5)")
	}
}

func recordSetupFailure(setupKey string) {
	d := connect()
	defer d.close()
	d.rows("BEGIN")
	until := time.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339Nano)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	d.rows(`insert into login_attempts(subject,failures,until_at,next_at) values($1,1,$2,$3)
		on conflict(subject) do update set
			failures=case when login_attempts.until_at<=now() then 1 else login_attempts.failures+1 end,
			until_at=excluded.until_at,
			next_at=case when (case when login_attempts.until_at<=now() then 1 else login_attempts.failures+1 end)>=10 then excluded.until_at else excluded.next_at end`,
		setupKey, until, now)
	d.rows("COMMIT")
}

func (c *request) verifySetupToken(tok string, invalidStatus int) {
	reject := func() {
		if invalidStatus == 404 {
			missing()
		}
		deny()
	}
	if token == "" || c.one("select id from users limit 1") != nil {
		reject()
	}
	setupKey := "setup:" + c.peerKey()
	att := c.getAttempt(setupKey)
	if time.Now().Before(att.next) {
		fail(429, "limited", "验证失败次数过多，请稍后再试")
	}
	if !hmac.Equal([]byte(token), []byte(tok)) {
		recordSetupFailure(setupKey)
		reject()
	}
	if att.count > 0 {
		c.rows("delete from login_attempts where subject=$1", setupKey)
	}
}

func (c *request) setupEntry() any {
	if c.method != "GET" || c.path != "/_public_setup" {
		missing()
	}
	c.verifySetupToken(c.q("token"), 404)
	c.after = func() {
		c.w.Header().Set("Content-Type", "text/html; charset=utf-8")
		c.w.Header().Set("Cache-Control", "private, no-store")
		c.w.Header().Set("X-Accel-Redirect", "/_internal/index.html")
		c.w.WriteHeader(200)
	}
	return nil
}

func (c *request) loadSetupProgress(tok string) M {
	row := c.one("select step,draft from install_state where singleton and completed_at is null and token_digest=$1", digest(tok))
	if row == nil {
		return nil
	}
	draft, _ := row["draft"].(map[string]any)
	if draft == nil {
		draft = M{}
	}
	rev := M(draft).n("_rev")
	if rev < 1 {
		rev = 1
	}
	out := M{
		"step":            row.n("step"),
		"version":         rev,
		"siteName":        "",
		"registration":    false,
		"approval":        true,
		"backup":          false,
		"intervalHours":   int64(24),
		"retainDays":      int64(14),
		"hardwareProfile": "",
		"benchSkipped":    false,
	}
	if v, ok := draft["siteName"].(string); ok {
		out["siteName"] = v
	}
	if v, ok := draft["registration"].(bool); ok {
		out["registration"] = v
	}
	if v, ok := draft["approval"].(bool); ok {
		out["approval"] = v
	}
	if v, ok := draft["backup"].(bool); ok {
		out["backup"] = v
	}
	if v, ok := draft["benchSkipped"].(bool); ok {
		out["benchSkipped"] = v
	}
	if v, ok := draft["hardwareProfile"].(string); ok && (v == "" || isValidHardwareProfileID(v)) {
		out["hardwareProfile"] = v
	}
	if v := M(draft).n("intervalHours"); v >= 1 && v <= 168 {
		out["intervalHours"] = v
	}
	if v := M(draft).n("retainDays"); v >= 1 && v <= 365 {
		out["retainDays"] = v
	}
	return out
}

func (c *request) saveSetupProgress(tok string, m M) M {
	for k := range m {
		switch k {
		case "token", "step", "version", "siteName", "registration", "approval", "backup", "intervalHours", "retainDays", "hardwareProfile", "benchSkipped":
		default:
			bad()
		}
	}
	if !m.has("step") || m["step"] == nil {
		bad()
	}
	step := m.n("step")
	if step < 0 || step > 5 {
		bad()
	}
	cur := c.loadSetupProgress(tok)
	var curRev, curStep int64
	if cur != nil {
		curRev = cur.n("version")
		curStep = cur.n("step")
	}
	if m.has("version") {
		if m["version"] == nil {
			bad()
		}
		ver := m.n("version")
		if ver < 0 {
			bad()
		}
		if ver != curRev {
			conflict()
		}
	} else if cur != nil && step < curStep {
		conflict()
	}
	if cur == nil {
		cur = M{
			"siteName":        "",
			"registration":    false,
			"approval":        true,
			"backup":          false,
			"intervalHours":   int64(24),
			"retainDays":      int64(14),
			"hardwareProfile": "",
			"benchSkipped":    false,
		}
	}
	if m.has("siteName") {
		raw, ok := m["siteName"].(string)
		if !ok {
			bad()
		}
		sn := strings.TrimSpace(raw)
		if utf8.RuneCountInString(sn) > 80 {
			bad()
		}
		cur["siteName"] = sn
	}
	if m.has("hardwareProfile") {
		raw, ok := m["hardwareProfile"].(string)
		if !ok || (raw != "" && !isValidHardwareProfileID(raw)) {
			bad()
		}
		cur["hardwareProfile"] = raw
	}
	for _, bk := range []string{"registration", "approval", "backup", "benchSkipped"} {
		if m.has(bk) {
			bv, ok := m[bk].(bool)
			if !ok {
				bad()
			}
			cur[bk] = bv
		}
	}
	if m.has("intervalHours") {
		if m["intervalHours"] == nil {
			bad()
		}
		iv := m.n("intervalHours")
		if iv < 1 || iv > 168 {
			bad()
		}
		cur["intervalHours"] = iv
	}
	if m.has("retainDays") {
		if m["retainDays"] == nil {
			bad()
		}
		rv := m.n("retainDays")
		if rv < 1 || rv > 365 {
			bad()
		}
		cur["retainDays"] = rv
	}
	nextRev := curRev + 1
	draft := M{
		"_rev":            nextRev,
		"siteName":        cur["siteName"],
		"registration":    cur["registration"],
		"approval":        cur["approval"],
		"backup":          cur["backup"],
		"intervalHours":   cur["intervalHours"],
		"retainDays":      cur["retainDays"],
		"hardwareProfile": cur["hardwareProfile"],
		"benchSkipped":    cur["benchSkipped"],
	}
	c.rows(`insert into install_state(singleton,token_digest,step,draft,updated,completed_at)
		values(true,$1,$2,$3::jsonb,now(),null)
		on conflict(singleton) do update set
			token_digest=excluded.token_digest,
			step=case when install_state.token_digest=excluded.token_digest then greatest(install_state.step,excluded.step) else excluded.step end,
			draft=excluded.draft,
			updated=now(),
			completed_at=null`, digest(tok), step, jsonStr(draft))
	return c.loadSetupProgress(tok)
}

var knownDriveEnv = map[string]bool{
	"DRIVE_STATE":        true,
	"DRIVE_BACKUP":       true,
	"DRIVE_RECOVERY":     true,
	"DRIVE_PG_SOCKET":    true,
	"DRIVE_PG_PORT":      true,
	"DRIVE_PG_DATABASE":  true,
	"DRIVE_PORT":              true,
	"DRIVE_ORIGIN":            true,
	"DRIVE_PROXY_PORT":        true,
	"DRIVE_TRUST_LOCAL_PROXY": true,
	"DRIVE_UID":          true,
	"DRIVE_GID":          true,
	"DRIVE_POOLS":        true,
	"DRIVE_VENDORS":      true,
	"DRIVE_CAPTCHA":      true,
	"DRIVE_SMTP":         true,
	"DRIVE_FROM":         true,
	"DRIVE_OAUTH_BASE":   true,
	"DRIVE_OAUTH_CLIENT": true,
	"DRIVE_OAUTH_SECRET": true,
	"DRIVE_OAUTH_SUB":    true,
	"DRIVE_OIDC":         true,
}

func ignoredEnvSwitches() []string {
	names := []string{}
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || !strings.HasPrefix(name, "DRIVE_") || knownDriveEnv[name] {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func fsTypeName(magic int64) string {
	if magic == 0 {
		return "unknown"
	}
	switch uint64(magic) & 0xffffffff {
	case 0xef53:
		return "ext4/ext3/ext2"
	case 0x58465342:
		return "xfs"
	case 0x9123683e:
		return "btrfs"
	case 0x2fc12fc1:
		return "zfs"
	case 0x01021994:
		return "tmpfs"
	case 0x794c7630:
		return "overlayfs"
	case 0x6969:
		return "nfs"
	case 0xff534d42, 0xfe534d42:
		return "smb"
	case 0x65735546:
		return "fuse"
	case 0xf2f52010:
		return "f2fs"
	case 0xca451a4e:
		return "bcachefs"
	case 0x4d44:
		return "vfat"
	case 0x5346544e, 0x7366746e:
		return "ntfs"
	default:
		return fmt.Sprintf("0x%x", uint64(magic))
	}
}

func (c *request) checkMasterKeyEnv() (string, string, M) {
	if box == nil {
		return "fail", "unloaded", M{}
	}
	stateDir := resolvedStateDir()
	if stateDir == "" {
		return "unknown", "state_env_unset", M{}
	}
	dir, err := filepath.EvalSymlinks(stateDir)
	if err != nil {
		return "fail", "unreadable", M{}
	}
	keyPath := filepath.Join(dir, "master.key")
	info, err := os.Lstat(keyPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "fail", "missing", M{}
		}
		return "fail", "unreadable", M{}
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "fail", "permissions", M{"mode": fmt.Sprintf("%04o", info.Mode().Perm())}
	}
	k, err := os.ReadFile(keyPath)
	if err != nil {
		return "fail", "unreadable", M{}
	}
	if (len(k) != 16 && len(k) != 24 && len(k) != 32) || c.one("select singleton from installation where key_id=$1", digest(string(k))) == nil {
		return "fail", "mismatch", M{}
	}
	return "pass", "ok", M{"mode": fmt.Sprintf("%04o", info.Mode().Perm())}
}

type backupPoolFS struct {
	id    string
	name  string
	hasFS bool
	dev   uint64
}

func (d *db) localPoolFSList() []backupPoolFS {
	rows := d.rows("select id,name,marker from pools where driver='local' order by (id<>'default'),created,id")
	if len(rows) == 0 {
		rows = []M{{"id": "default", "name": "default"}}
	}
	bulkRootFS, bulkRootErr := statPoolFS(bulk.Name())
	bulkRootOK := bulkRootErr == nil
	out := make([]backupPoolFS, 0, len(rows))
	for _, r := range rows {
		pid := r.s("id")
		if !simple.MatchString(pid) {
			continue
		}
		marker := r.s("marker")
		markerOK := poolSentinelMatches(pid, marker)
		pfs, perr := statPoolFS(filepath.Join(bulk.Name(), pid))
		mountStatus := evaluateLocalMount(pid, markerOK, bulkRootOK, bulkRootFS.dev, perr == nil, pfs.dev)
		// Never trust a parent mountpoint dev when the pool is deterministically known mount_lost
		// or fails its .drive sentinel check, so backup separation never asserts separate_fs
		// against a detached pool's parent directory.
		hasFS := perr == nil && mountStatus != "mount_lost" && (marker == "" || markerOK)
		out = append(out, backupPoolFS{
			id:    pid,
			name:  fallback(r.s("name"), pid),
			hasFS: hasFS,
			dev:   pfs.dev,
		})
	}
	return out
}

func checkBackupDirEnv(hasPoolFS bool, poolDev uint64) (bool, bool, string, string, M) {
	return checkBackupDirEnvPools([]backupPoolFS{{id: "default", name: "default", hasFS: hasPoolFS, dev: poolDev}})
}

func checkBackupDirEnvPools(pools []backupPoolFS) (bool, bool, string, string, M) {
	bp := os.Getenv("DRIVE_BACKUP")
	if bp == "" {
		return false, false, "warn", "not_configured", M{}
	}
	if !filepath.IsAbs(bp) || bp == "/" {
		return false, false, "warn", "invalid_path", M{}
	}
	bdir, err := filepath.EvalSymlinks(bp)
	if err != nil {
		return false, false, "warn", "unreadable", M{}
	}
	st, err := os.Stat(bdir)
	if err != nil || !st.IsDir() {
		return false, false, "warn", "not_dir", M{}
	}
	if st.Mode().Perm()&0077 != 0 {
		return false, false, "warn", "permissions", M{"mode": fmt.Sprintf("%04o", st.Mode().Perm())}
	}
	if st.Mode().Perm()&0700 != 0700 || checkDirAccess(bdir, backupAccessRW) != nil {
		return false, false, "warn", "unreadable", M{}
	}
	for _, other := range []string{bulk.Name(), resolvedStateDir()} {
		if other == "" {
			continue
		}
		resolved, rerr := filepath.EvalSymlinks(other)
		if rerr != nil {
			return false, false, "warn", "unreadable", M{}
		}
		if strings.HasPrefix(bdir+"/", resolved+"/") || strings.HasPrefix(resolved+"/", bdir+"/") {
			return false, false, "warn", "overlap", M{}
		}
	}
	bfs, berr := statPoolFS(bdir)
	if berr != nil {
		if backupMountLost(bp, false, 0) {
			return false, false, "warn", "mount_lost", M{}
		}
		return true, false, "unknown", "stat_failed", M{}
	}
	if backupMountLost(bp, true, bfs.dev) {
		return false, false, "warn", "mount_lost", M{"backupFs": fsTypeName(bfs.fsType), "free": bfs.free}
	}
	samePools := []M{}
	unknownPools := []M{}
	for _, p := range pools {
		if !p.hasFS {
			unknownPools = append(unknownPools, M{"id": p.id, "name": fallback(p.name, p.id)})
			continue
		}
		if bfs.dev == p.dev {
			samePools = append(samePools, M{"id": p.id, "name": fallback(p.name, p.id)})
		}
	}
	sameState, stateUnknown := false, false
	if sd := resolvedStateDir(); sd == "" {
		stateUnknown = true
	} else if sfs, serr := statPoolFS(sd); serr != nil {
		stateUnknown = true
	} else if bfs.dev == sfs.dev {
		sameState = true
	}
	sameFast, fastUnknown := false, false
	if rawFast := os.Getenv("FAST_DIR"); rawFast != "" {
		if !filepath.IsAbs(rawFast) {
			fastUnknown = true
		} else if resolvedFast, ferr := filepath.EvalSymlinks(rawFast); ferr != nil {
			fastUnknown = true
		} else if ffs, ferr := statPoolFS(resolvedFast); ferr != nil {
			fastUnknown = true
		} else if bfs.dev == ffs.dev {
			sameFast = true
		}
	}
	facts := M{
		"backupFs": fsTypeName(bfs.fsType),
		"free":     bfs.free,
	}
	if len(unknownPools) > 0 {
		facts["unknownPools"] = unknownPools
	}
	if stateUnknown || fastUnknown {
		facts["stateUnknown"] = true
	}
	if sameState {
		facts["sameDiskAsState"] = true
	}
	if sameFast {
		facts["sameDiskAsFast"] = true
	}
	if len(samePools) > 0 {
		facts["sameDiskAsBulk"] = true
		facts["sameDiskPools"] = samePools
		return true, true, "warn", "same_fs_as_bulk", facts
	}
	if sameState || sameFast {
		facts["sameDiskAsBulk"] = false
		return true, true, "warn", "same_fs_as_state", facts
	}
	if len(pools) == 0 || len(unknownPools) > 0 || stateUnknown || fastUnknown {
		return true, false, "unknown", "stat_failed", facts
	}
	facts["sameDiskAsBulk"] = false
	facts["sameDiskAsState"] = false
	return true, false, "pass", "separate_fs", facts
}

func schemaLedgerComplete(row M, expected int64) bool {
	if row == nil || expected <= 0 {
		return false
	}
	return row.n("n") == expected && row.n("min_v") == 1 && row.n("max_v") == expected
}

func (c *request) requireSetupEnvReady() {
	c.checkPool("default", true)
	expSchema := expectedSchemaVersion()
	expStorage := expectedStorageRevision()
	schemaRow := c.one("select count(*) n, coalesce(min(v),0) min_v, coalesce(max(v),0) max_v from schema_version")
	storRow := c.one("select count(*) n, coalesce(min(v),0) min_v, coalesce(max(v),0) max_v from storage_revision")
	if !schemaLedgerComplete(schemaRow, expSchema) || !schemaLedgerComplete(storRow, expStorage) {
		fail(503, "database", "数据库迁移未完成，请先排查启动日志后重试")
	}
	if mkStatus, _, _ := c.checkMasterKeyEnv(); mkStatus != "pass" {
		fail(503, "storage", "主密钥不可用、未通过核验或与当前数据库不匹配，请先修复后重试")
	}
	if _, err := statPoolFS(filepath.Join(bulk.Name(), "default")); err != nil {
		fail(503, "storage", "默认存储目录不可用")
	}
}

// Linux mount IDs distinguish bind mounts even when st_dev is unchanged.
// Read only our pinned descriptors, never the host's mount table or device names.
func setupMountID(fd int) uint64 {
	data, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", fd))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if raw, ok := strings.CutPrefix(line, "mnt_id:"); ok {
			if id, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64); err == nil {
				return id
			}
		}
	}
	return 0
}

// A blocked filesystem syscall cannot be interrupted by context cancellation.
// Keep the only slot until the scan actually exits, even after the caller leaves.
var setupMountSlot = make(chan struct{}, 1)

func setupPoolMounts(parent context.Context) M {
	unknown := M{"status": "unknown", "items": []string{}}
	select {
	case setupMountSlot <- struct{}{}:
	default:
		return unknown
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	result := make(chan M, 1)
	go func() {
		defer func() { <-setupMountSlot }()
		result <- scanSetupPoolMounts(ctx)
	}()
	select {
	case mounts := <-result:
		if ctx.Err() == nil {
			return mounts
		}
	case <-ctx.Done():
	}
	return unknown
}

// INS-06: report direct mounts only. This is neither a readiness check nor a pool probe.
func scanSetupPoolMounts(ctx context.Context) M {
	report := M{"status": "unknown", "items": []string{}}
	root := strings.TrimRight(fallback(os.Getenv("POOL_MOUNT_ROOT"), "/pools"), "/")
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return report
	}
	for _, other := range []string{
		bulk.Name(), stateDir, os.Getenv("FAST_DIR"), os.Getenv("DRIVE_BACKUP"),
		fallback(os.Getenv("DR_MOUNT"), "/dr"), os.Getenv("IMPORT_MOUNT"), "/proc", "/sys", "/dev",
	} {
		if other != "" && pathOverlaps(root, filepath.Clean(other)) {
			return report
		}
	}
	if ctx.Err() != nil {
		return report
	}
	fd, err := syscall.Open("/", pathDirFlags, 0)
	if err != nil {
		return report
	}
	for _, part := range strings.Split(root[1:], "/") {
		if ctx.Err() != nil {
			syscall.Close(fd)
			return report
		}
		next, err := syscall.Openat(fd, part, pathDirFlags, 0)
		syscall.Close(fd)
		if err != nil {
			if err == syscall.ENOENT {
				report["status"] = "missing"
			}
			return report
		}
		fd = next
	}
	defer syscall.Close(fd)
	parentID := setupMountID(fd)
	if parentID == 0 || ctx.Err() != nil {
		return report
	}
	listFD, err := syscall.Openat(fd, ".", syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return report
	}
	dir := os.NewFile(uintptr(listFD), "pool mounts")
	defer dir.Close()
	items := []string{}
	status := "ok"
	for ctx.Err() == nil {
		names, err := dir.Readdirnames(1)
		if err == io.EOF {
			sort.Strings(items)
			return M{"status": status, "items": items}
		}
		if err != nil || len(names) != 1 || ctx.Err() != nil {
			return report
		}
		name := names[0]
		child, err := syscall.Openat(fd, name, pathDirFlags, 0)
		if err == syscall.ENOTDIR {
			continue
		}
		if err != nil {
			status = "partial"
			continue
		}
		id := setupMountID(child)
		syscall.Close(child)
		if id == parentID {
			continue
		}
		if id == 0 || !validSinglePathElem(name) || !utf8.ValidString(name) || strings.TrimSpace(name) == "" ||
			strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			status = "partial"
			continue
		}
		items = append(items, name)
	}
	return report
}

func (c *request) setupEnvReport(tok string) M {
	checks := make([]M, 0, 8)

	// 1. Database version and migrations (blocking)
	expSchema := expectedSchemaVersion()
	expStorage := expectedStorageRevision()
	verRow := c.one("select current_setting('server_version') v")
	schemaRow := c.one("select count(*) n, coalesce(min(v),0) min_v, coalesce(max(v),0) max_v from schema_version")
	storRow := c.one("select count(*) n, coalesce(min(v),0) min_v, coalesce(max(v),0) max_v from storage_revision")
	pgVer := verRow.s("v")
	dbStatus, dbCode := "pass", "ok"
	if pgVer == "" || !schemaLedgerComplete(schemaRow, expSchema) || !schemaLedgerComplete(storRow, expStorage) {
		dbStatus, dbCode = "fail", "migrations_incomplete"
	}
	checks = append(checks, M{
		"id":     "database",
		"level":  "blocking",
		"status": dbStatus,
		"code":   dbCode,
		"facts": M{
			"pgVersion":               pgVer,
			"schemaVersion":           schemaRow.n("max_v"),
			"storageRevision":         storRow.n("max_v"),
			"expectedStorageRevision": expStorage,
		},
	})

	// 2. Master key readability, mode, and DB binding (blocking)
	mkStatus, mkCode, mkFacts := c.checkMasterKeyEnv()
	checks = append(checks, M{
		"id":     "master_key",
		"level":  "blocking",
		"status": mkStatus,
		"code":   mkCode,
		"facts":  mkFacts,
	})

	// 3. Default pool record and .drive sentinel (blocking)
	p := c.one(`select id,name,status,marker,budget,
		(select vals->'enabled' from settings where section='backup') "backupEnabled",
		exists(select 1 from pools where driver<>'local' and status='active') "remoteEnabled"
		from pools where id='default'`)
	poolName := "默认池"
	sentinelOK := false
	sentStatus, sentCode := "fail", "pool_missing"
	sentFacts := M{"sentinelOk": false}
	if p != nil {
		poolName = p.s("name")
		sentinelOK = poolSentinelMatches("default", p.s("marker"))
		sentFacts = M{"poolStatus": p.s("status"), "sentinelOk": sentinelOK}
		if p.s("status") != "active" {
			sentStatus, sentCode = "fail", "pool_not_active"
		} else if !sentinelOK {
			if _, merr := bulk.Lstat("default/.drive"); os.IsNotExist(merr) {
				sentStatus, sentCode = "fail", "sentinel_missing"
			} else {
				sentStatus, sentCode = "fail", "sentinel_mismatch"
			}
		} else {
			sentStatus, sentCode = "pass", "ok"
		}
	}
	checks = append(checks, M{
		"id":     "default_sentinel",
		"level":  "blocking",
		"status": sentStatus,
		"code":   sentCode,
		"facts":  sentFacts,
	})

	// 4. Default storage FS, free/writable space, and state/bulk mount separation
	rfs, rerr := statPoolFS(bulk.Name())
	pfs, perr := statPoolFS(filepath.Join(bulk.Name(), "default"))
	mountStatus := evaluateLocalMount("default", sentinelOK, rerr == nil, rfs.dev, perr == nil, pfs.dev)
	defaultPool := M{
		"id":          "default",
		"name":        poolName,
		"sentinelOk":  sentinelOK,
		"mountStatus": mountStatus,
	}
	if rerr != nil || perr != nil || mountStatus == "mount_lost" {
		code := "stat_failed"
		if mountStatus == "mount_lost" {
			code = "mount_lost"
		}
		checks = append(checks, M{
			"id":     "storage_separation",
			"level":  "blocking",
			"status": "fail",
			"code":   code,
			"facts":  M{"mountStatus": mountStatus},
		})
	} else {
		bulkFs := fsTypeName(pfs.fsType)
		writable := max(int64(0), pfs.rawWritable)
		defaultPool["free"] = pfs.free
		defaultPool["writable"] = writable
		defaultPool["fsType"] = bulkFs
		// INS-06.1: planned user capacity, independent of current free space and reservations.
		if backup, known := p["backupEnabled"].(bool); sentStatus == "pass" && pfs.total > 0 && known {
			total, reserve := pfs.total, pfs.reserve
			if budget := p.n("budget"); budget > 0 && budget < total {
				total, reserve = budget, budget/10
			}
			system := defaultThumbnailCacheBytes + defaultOfficeCacheBytes + defaultHLSCacheBytes + defaultTmpCacheBytes
			if backup {
				system += 200_000_000_000 // STO-03: recovery budget, decimal bytes
			}
			if p.b("remoteEnabled") {
				system += remoteStagingBudget
			}
			defaultPool["allocatable"] = max(int64(0), total-reserve-system)
		}
		sf := M{
			"bulkFs":      bulkFs,
			"free":        pfs.free,
			"writable":    writable,
			"mountStatus": mountStatus,
		}
		stStatus, stCode := "unknown", "state_env_unset"
		if stateDir := resolvedStateDir(); stateDir != "" {
			if sfs, serr := statPoolFS(stateDir); serr != nil {
				stStatus, stCode = "unknown", "state_stat_failed"
			} else {
				sf["stateFs"] = fsTypeName(sfs.fsType)
				sf["separateMount"] = sfs.dev != pfs.dev
				if sfs.dev == pfs.dev {
					stStatus, stCode = "warn", "same_fs_as_state"
				} else if writable <= 0 {
					stStatus, stCode = "warn", "low_writable_space"
				} else {
					stStatus, stCode = "pass", "separate_fs"
				}
			}
		} else if writable <= 0 {
			stStatus, stCode = "warn", "low_writable_space"
		}
		checks = append(checks, M{
			"id":     "storage_separation",
			"level":  "advisory",
			"status": stStatus,
			"code":   stCode,
			"facts":  sf,
		})
	}

	// 5. Physical disk media type (SSD/HDD) & optional ~60s benchmark (read-only view; never auto-starts writes)
	prog := c.loadSetupProgress(tok)
	hwView := c.hardwareProfileView(prog.s("hardwareProfile"), prog.b("benchSkipped"))
	benchMap, _ := hwView["benchmark"].(M)
	benchStatus := benchMap.s("status")
	bulkMedia, fastMedia, fastConfigured := "unknown", "unknown", false
	if ts, ok := hwView["targets"].([]M); ok {
		for _, t := range ts {
			if t.s("target") == "bulk" {
				bulkMedia = fallback(t.s("media"), "unknown")
			}
			if t.s("target") == "fast" {
				fastConfigured = t.b("configured")
				fastMedia = fallback(t.s("media"), "unknown")
			}
		}
	}
	benchCheckStatus, benchCheckCode := "unknown", "not_executed"
	switch benchStatus {
	case "completed":
		benchCheckStatus, benchCheckCode = "pass", "benchmark_completed"
	case "running":
		benchCheckStatus, benchCheckCode = "unknown", "benchmark_running"
	case "failed", "cancelled":
		benchCheckStatus, benchCheckCode = "warn", "benchmark_fallback"
	default:
		if prog != nil && prog.b("benchSkipped") {
			benchCheckStatus, benchCheckCode = "unknown", "benchmark_skipped"
		}
	}
	checks = append(checks, M{
		"id":     "disk_media_and_benchmark",
		"level":  "advisory",
		"status": benchCheckStatus,
		"code":   benchCheckCode,
		"facts": M{
			"diskType":       bulkMedia,
			"bulkMedia":      bulkMedia,
			"fastConfigured": fastConfigured,
			"fastMedia":      fastMedia,
			"benchmark":      fallback(benchStatus, "not_executed"),
		},
	})

	// 6. Isolated backup directory & same-disk check (advisory)
	backupReady, backupSameDisk, bkStatus, bkCode, bkFacts := checkBackupDirEnvPools(c.localPoolFSList())
	checks = append(checks, M{
		"id":     "backup_dir",
		"level":  "advisory",
		"status": bkStatus,
		"code":   bkCode,
		"facts":  bkFacts,
	})

	// 7. Hardware & optional helper tools (advisory)
	var hw M
	if rerr == nil {
		hw = hardware()
	} else {
		hw = M{"cpu": runtime.NumCPU(), "os": runtime.GOOS, "arch": runtime.GOARCH, "tools": M{}}
	}
	availTools, missTools := []string{}, []string{}
	if tm, ok := hw["tools"].(M); ok {
		for k, v := range tm {
			if v == true {
				availTools = append(availTools, k)
			} else {
				missTools = append(missTools, k)
			}
		}
	}
	sort.Strings(availTools)
	sort.Strings(missTools)
	toolStatus, toolCode := "pass", "all_present"
	if len(availTools) == 0 && len(missTools) == 0 {
		toolStatus, toolCode = "unknown", "not_inspected"
	} else if len(missTools) > 0 {
		toolStatus, toolCode = "warn", "optional_missing"
	}
	mediaCfg := c.settings("media")
	offStatus := officeRuntimeStatus(mediaCfg.b("office"), officeMaxBytes(mediaCfg))
	if hw != nil {
		hw["officeStatus"] = offStatus
	}
	checks = append(checks, M{
		"id":     "media_tools",
		"level":  "advisory",
		"status": toolStatus,
		"code":   toolCode,
		"facts": M{
			"available":           availTools,
			"missing":             missTools,
			"officeSetting":       offStatus.b("settingEnabled"),
			"officeRuntimeStatus": offStatus.s("runtimeStatus"),
			"officeMissingTools":  offStatus["missingTools"],
			"officeVerified":      false,
		},
	})

	// 8. Unrecognized DRIVE_* env vars / feature switches (advisory, names only, never values)
	ignored := ignoredEnvSwitches()
	envStatus, envCode := "pass", "none"
	if len(ignored) > 0 {
		envStatus, envCode = "warn", "ignored_drive_env"
	}
	checks = append(checks, M{
		"id":     "env_switches",
		"level":  "advisory",
		"status": envStatus,
		"code":   envCode,
		"facts":  M{"ignored": ignored},
	})

	ready := true
	for _, item := range checks {
		if item.s("level") == "blocking" && item.s("status") != "pass" {
			ready = false
			break
		}
	}
	storageState := "ready"
	if sentStatus != "pass" || rerr != nil || perr != nil || mountStatus == "mount_lost" {
		storageState = "error"
	}
	report := M{
		"ready":           ready,
		"storage":         storageState,
		"hardware":        hw,
		"hardwareProfile": hwView,
		"backupReady":     backupReady,
		"backupSameDisk":  backupSameDisk,
		"defaultPool":     defaultPool,
		"checks":          checks,
		"progress":        prog,
	}
	// Only the advisory listing runs after COMMIT releases the global write lock.
	c.onCommit = append(c.onCommit, func() {
		report["poolMounts"] = setupPoolMounts(c.r.Context())
	})
	return report
}
var allowedReturnTopRoutes = map[string]bool{
	"files": true, "recent": true, "favorites": true, "shared": true,
	"trash": true, "links": true, "space": true, "uploads": true,
	"notifications": true, "settings": true, "verify": true,
}

var allowedReturnAdminRoutes = map[string]bool{
	"dashboard": true, "users": true, "invites": true, "links": true,
	"auth": true, "storage": true, "media": true, "site": true,
	"pages": true, "backup": true, "audit": true, "jobs": true,
	"access": true, "providers": true, "smtp": true, "captcha": true,
	"performance": true, "hardware": true, "history": true, "nodes": true,
}

// sanitizeInternalReturnPath enforces AUTH-01.3 / IDP-05.3: only allowlisted
// intra-site relative routes are accepted; external URLs, protocol-relative URLs,
// non-HTTP schemes, control characters, path traversal, and auth-loop routes return "".
func sanitizeInternalReturnPath(raw string, allowAdmin bool) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 512 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x1f || s[i] == 0x7f || s[i] == '\\' {
			return ""
		}
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "//") || strings.Contains(low, "://") ||
		strings.HasPrefix(low, "javascript:") || strings.HasPrefix(low, "data:") || strings.HasPrefix(low, "vbscript:") ||
		strings.HasPrefix(low, "%2f%2f") || strings.HasPrefix(low, "/%2f") {
		return ""
	}
	if u, err := url.Parse(s); err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return ""
	}
	if idx := strings.IndexByte(s, '?'); idx >= 0 {
		s = s[:idx]
	}
	switch {
	case strings.HasPrefix(s, "/#/"):
		s = s[3:]
	case strings.HasPrefix(s, "#/"):
		s = s[2:]
	case strings.HasPrefix(s, "/"):
		s = s[1:]
	case strings.HasPrefix(s, "#"):
		s = s[1:]
	}
	s = strings.TrimSuffix(s, "/")
	if s == "" || strings.HasPrefix(s, "/") || strings.Contains(s, "//") || strings.Contains(s, ":") {
		return ""
	}
	segs := strings.Split(s, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || strings.Contains(seg, "@") {
			return ""
		}
	}
	if len(segs) == 1 && allowedReturnTopRoutes[segs[0]] {
		return "/#/" + segs[0]
	}
	if len(segs) == 2 && segs[0] == "files" {
		return "/#/files/" + segs[1]
	}
	if (len(segs) == 2 || len(segs) == 3) && segs[0] == "search" {
		return "/#/" + strings.Join(segs, "/")
	}
	if len(segs) == 2 && segs[0] == "admin" && allowAdmin && allowedReturnAdminRoutes[segs[1]] {
		return "/#/admin/" + segs[1]
	}
	return ""
}

func (c *request) auth() any {
	m := c.data
	a := c.settings("auth")
	site := c.settings("site")
	key := c.method + " " + c.path
	if c.method == "GET" && strings.HasPrefix(c.path, "/invite/") {
		tok := strings.TrimPrefix(c.path, "/invite/")
		if tok == "" || strings.Contains(tok, "/") {
			bad()
		}
		limit("peek-token:"+c.peerKey(), 60)
		_, invMeta, ok := c.peekInvite(tok)
		if !ok {
			fail(410, "invite_invalid", "邀请无效或已过期")
		}
		out := M{"valid": true}
		if invMeta.Email != "" {
			out["email"] = invMeta.Email
		}
		if invMeta.Domain != "" {
			out["domain"] = invMeta.Domain
		}
		return out
	}
	if c.method == "GET" && strings.HasPrefix(c.path, "/reset/") {
		tok := strings.TrimPrefix(c.path, "/reset/")
		if tok == "" || strings.Contains(tok, "/") {
			bad()
		}
		limit("peek-token:"+c.peerKey(), 60)
		if c.one("select subject from challenges where digest=$1 and purpose='reset-token' and expires>now()", digest(tok)) == nil {
			fail(410, "reset_link_expired", "重置链接已失效或已使用，请联系管理员重新签发")
		}
		return M{"valid": true}
	}
	switch key {
	case "GET /captcha":
		return c.challenge()
	case "GET /site/logo":
		return c.getSiteLogo()
	case "POST /site/language":
		langVal := validateLanguagePref(m["language"])
		setGuestLangCookie(c.w, langVal)
		return M{"language": langVal}
	case "GET /setup", "GET /site":
		addVaryHeader(c.w.Header(), "Accept-Language", "Cookie")
		c.ensureDuePagesActivated(false)
		site["installed"] = c.one("select id from users limit 1") != nil
		site["registration"] = a.b("registration")
		provCfg := c.settings("providers")
		siteProviders := providerOptionsWithSettings(c.r.UserAgent(), provCfg)
		site["oauthAutoRegister"] = a.b("registration") && a.b("oauthAutoRegister") && anyProviderAllowsPublicRegister(provCfg, siteProviders)
		if a.b("registration") {
			site["registrationApproval"] = a.b("approval")
			if doms := extractAllowedEmailDomains(a); len(doms) > 0 {
				site["registrationEmailDomains"] = doms
			}
		}
		site["providers"] = siteProviders
		smtpOn := c.settings("smtp").b("enabled")
		site["emailLogin"] = a.b("emailLogin") && smtpOn
		site["emailReset"] = smtpOn && authEmailResetEnabled(a)
		site["minPasswordLength"] = authMinPasswordLength(a)
		site["shareByName"] = a.b("shareByName")
		site["termsVersion"] = c.currentEffectiveTermsVersion()
		site["officePreview"] = officePublicAvailability(c.optionalSettings("media"))
		site["detectedLanguage"] = detectedSiteLocale(c.r.Header.Get("Accept-Language"), site.s("locale"))
		if c.uid == "" {
			if gl := readGuestLangCookie(c.r); gl != "" {
				setGuestLangCookie(c.w, gl)
				site["guestLanguage"] = gl
			}
		}
		c.attachSiteLogo(site)
		sanitizePublicSiteAnnouncement(site, c.uid != "")
		if p := strings.TrimSpace(site.s("primary")); p != "" {
			if pt, failedPair := computeCustomPrimaryTheme(p); failedPair == "" && pt != nil {
				site["primaryTheme"] = pt
			} else {
				delete(site, "primary")
				delete(site, "primaryTheme")
			}
		} else {
			delete(site, "primaryTheme")
		}
		return site
	case "GET /setup/benchmark":
		tok := fallback(c.r.Header.Get("X-Setup-Token"), c.q("token"))
		c.verifySetupToken(tok, 403)
		prog := c.loadSetupProgress(tok)
		return c.hardwareProfileView(prog.s("hardwareProfile"), prog.b("benchSkipped"))
	case "POST /setup/benchmark":
		tok := fallback(c.r.Header.Get("X-Setup-Token"), m.s("token"))
		c.verifySetupToken(tok, 403)
		return c.startHardwareBenchmark("setup")
	case "DELETE /setup/benchmark":
		tok := fallback(c.r.Header.Get("X-Setup-Token"), m.s("token"))
		c.verifySetupToken(tok, 403)
		return M{"benchmark": cancelActiveBenchmark("setup")}
	case "PUT /setup/progress":
		tok := fallback(m.s("token"), c.r.Header.Get("X-Setup-Token"))
		c.verifySetupToken(tok, 403)
		return c.saveSetupProgress(tok, m)
	case "DELETE /setup/progress":
		tok := fallback(c.r.Header.Get("X-Setup-Token"), m.s("token"))
		c.verifySetupToken(tok, 403)
		cancelActiveBenchmark("setup")
		c.rows("delete from install_state where singleton and completed_at is null")
		return nil
	case "POST /setup/check", "POST /setup":
		c.verifySetupToken(m.s("token"), 403)
		if c.path == "/setup/check" {
			return c.setupEnvReport(m.s("token"))
		}
		c.requireSetupEnvReady()
		if m.has("hardwareProfile") && m.s("hardwareProfile") != "" && !isValidHardwareProfileID(m.s("hardwareProfile")) {
			bad()
		}
		if m.has("siteName") {
			sn := strings.TrimSpace(m.s("siteName"))
			if sn == "" || utf8.RuneCountInString(sn) > 80 {
				bad()
			}
			site["siteName"] = sn
		}
		if m.has("locale") && m.s("locale") != "" {
			switch m.s("locale") {
			case "zh-CN", "en", "ja":
				site["locale"] = m.s("locale")
			default:
				bad()
			}
		}
		cancelActiveBenchmark("setup")
		prog := c.loadSetupProgress(m.s("token"))
		chosenProfile := fallback(m.s("hardwareProfile"), prog.s("hardwareProfile"))
		benchSkipped := m.b("benchSkipped") || prog.b("benchSkipped")
		perf := c.settings("performance")
		perf["hardwareProfile"] = c.buildAppliedHardwareProfile(chosenProfile, benchSkipped)
		c.rows("update settings set vals=$1 where section='site'", jsonStr(site))
		c.rows("update settings set vals=$1 where section='performance'", jsonStr(perf))
		u := c.create("superadmin", "active")
		c.uid = u.s("id")
		c.audit("setup", u.s("id"))
		c.rows("insert into install_state(singleton,token_digest,step,draft,updated,completed_at) values(true,'',6,'{}'::jsonb,now(),now()) on conflict(singleton) do update set token_digest='',step=6,draft='{}'::jsonb,updated=now(),completed_at=now()")
		c.rows("delete from login_attempts where subject like 'setup:%'")
		c.onCommit = append(c.onCommit, func() { token = "" })
		return u
	case "POST /login":
		limit("login", 24)
		ident := strings.TrimSpace(m.s("username"))
		cands := c.rows(`select id,password,username,verified from users
			where lower(username)=lower($1) or (email<>'' and lower(email)=lower($1))
			order by (lower(username)=lower($1)) desc, verified desc limit 2`, ident)
		var u M
		if len(cands) == 1 || (len(cands) > 1 && (strings.EqualFold(cands[0].s("username"), ident) || cands[0].b("verified"))) {
			u = cands[0]
		}
		account := fallback(u.s("id"), "unknown")
		a := c.getAttempt(account)
		if time.Now().Before(a.next) {
			rem := time.Until(a.next)
			secs := max(int64(1), int64((rem+time.Second-1)/time.Second))
			mins := max(int64(1), int64((rem+time.Minute-1)/time.Minute))
			c.w.Header().Set("Retry-After", fmt.Sprintf("%d", secs))
			failExtra(429, "locked", fmt.Sprintf("密码登录暂时锁定，请 %d 分钟后再试", mins), M{"retryAfterSeconds": secs, "retryAfterMinutes": mins})
		}
		if a.count >= int(c.settings("auth").n("loginChallenge")) || c.getAttempt(c.peerKey()).count >= 10 || c.settings("captcha").b("attack") {
			c.proof("login")
		}
		if !verify(m.s("password"), fallback(u.s("password"), dummy)) || u == nil {
			c.failedLogin(account, u.s("id"))
			fail(401, "credentials", "用户名或密码错误")
		}
		c.rows("delete from login_attempts where subject=$1", account)
		remember := true
		if m.has("remember") {
			remember = m.b("remember")
		}
		res := c.startSessionWithRemember(u.s("id"), "password", false, remember)
		if m.has("returnTo") && !res.has("challengeId") {
			safeRet := sanitizeInternalReturnPath(m.s("returnTo"), res.s("role") != "user")
			res["redirect"] = fallback(safeRet, "/#/files")
		}
		return res
	case "POST /login/totp":
		chDigest := digest(m.s("challengeId"))
		x := c.one("select subject,payload from challenges where digest=$1 and purpose='totp' and expires>now()", chDigest)
		if x == nil {
			fail(410, "totp_challenge_expired", "二次验证已过期或已作废，请重新登录")
		}
		uid := x.s("subject")
		failKey := "totp-ch:" + chDigest
		usedRecovery, remaining, ok := c.trySecond(uid, m.s("code"))
		if !ok {
			count := c.getAttempt(failKey).count + 1
			if count >= 5 {
				c.rows("delete from challenges where digest=$1 and purpose='totp'", chDigest)
				c.rows("delete from login_attempts where subject=$1", failKey)
				c.failedLogin(uid, uid)
				fail(403, "totp_challenge_invalidated", "二次验证连续错误 5 次，本次登录已作废，请重新输入第一因素登录")
			}
			nowStr := time.Now().UTC().Format(time.RFC3339Nano)
			untilStr := time.Now().Add(5 * time.Minute).UTC().Format(time.RFC3339Nano)
			c.rows("insert into login_attempts(subject,failures,until_at,next_at) values($1,$2,$3,$4) on conflict(subject) do update set failures=excluded.failures,until_at=excluded.until_at,next_at=excluded.next_at",
				failKey, count, untilStr, nowStr)
			c.rows("COMMIT")
			rem := 5 - count
			failExtra(403, "forbidden", fmt.Sprintf("验证码错误，本次登录还可重试 %d 次", rem), M{"attemptsRemaining": rem})
		}
		if c.one("delete from challenges where digest=$1 and purpose='totp' and expires>now() returning subject", chDigest) == nil {
			fail(410, "totp_challenge_expired", "二次验证已过期或已作废，请重新登录")
		}
		c.rows("delete from login_attempts where subject=$1", failKey)
		rawPayload := fallback(x.s("payload"), "password")
		remember := true
		if strings.HasSuffix(rawPayload, "|session") {
			remember = false
			rawPayload = fallback(strings.TrimSuffix(rawPayload, "|session"), "password")
		}
		u := c.startSessionWithRemember(uid, rawPayload, true, remember)
		u["recoveryCodesRemaining"] = remaining
		if usedRecovery {
			u["recoveryUsed"] = true
			c.audit("totp-recovery-use", uid)
			if remaining < 3 {
				c.notify(uid, fmt.Sprintf("登录时使用了一次性恢复码，当前仅剩 %d 个，请尽快在个人设置中重新生成", remaining))
			} else {
				c.notify(uid, fmt.Sprintf("登录时使用了一次性恢复码，当前剩余 %d 个", remaining))
			}
		}
		return u
	case "POST /register":
		submittedTermsVer, hasSubmittedTermsVer := parseSubmittedTermsVersion(m)
		inviteTok := m.s("invite")
		if m.s("nonce") == "" {
			if inviteTok == "" && !a.b("registration") {
				deny()
			}
			curVer, curEff := c.pendingEffectiveTermsInfo()
			if !hasSubmittedTermsVer || submittedTermsVer != curVer {
				failTermsUpdated(hasSubmittedTermsVer, submittedTermsVer, curVer, curEff)
			}
		}
		c.proof("register")
		a = c.settings("auth")
		status := "active"
		var inviteQuota *int64
		if inviteTok != "" {
			_, invMeta, ok := c.peekInvite(inviteTok)
			if !ok {
				fail(404, "invite_invalid", "邀请无效或已过期")
			}
			validateInviteEmailConstraint(invMeta, m.s("email"))
			inviteQuota = invMeta.Quota
		} else {
			if !a.b("registration") {
				deny()
			}
			if allowedDomains := extractAllowedEmailDomains(a); len(allowedDomains) > 0 {
				regEmail := strings.ToLower(strings.TrimSpace(m.s("email")))
				if !validEmailFormat(regEmail) {
					fail(403, "email_domain_not_allowed", "该站点已启用公开注册邮箱域名白名单，请填写允许域名下的有效邮箱")
				}
				_, dom, ok := strings.Cut(regEmail, "@")
				matched := false
				if ok {
					for _, ad := range allowedDomains {
						if strings.EqualFold(dom, ad) {
							matched = true
							break
						}
					}
				}
				if !matched {
					fail(403, "email_domain_not_allowed", "该邮箱域名不在站点允许的公开注册白名单内")
				}
			}
			if a.b("approval") {
				status = "pending"
			}
		}
		// Inside this single commit transaction (holding pg_advisory_xact_lock(915277)),
		// activate any due scheduled terms version first, then verify the submitted termsVersion
		// strictly matches the live effective version before consuming the invite or creating
		// the account (never silently recording agreement to an unseen newer version).
		c.activateDueScheduledPages()
		termsVer, termsEff := c.currentEffectiveTermsInfo()
		if !hasSubmittedTermsVer || submittedTermsVer != termsVer {
			failTermsUpdated(hasSubmittedTermsVer, submittedTermsVer, termsVer, termsEff)
		}
		if inviteTok != "" {
			_, invMeta, ok := c.consumeInvite(inviteTok)
			if !ok {
				fail(409, "invite_invalid", "邀请无效或已过期")
			}
			validateInviteEmailConstraint(invMeta, m.s("email"))
			inviteQuota = invMeta.Quota
		}
		termsLang := normalizePageLang(fallback(m.s("termsLang"), m.s("lang")))
		if termsLang == "" && c.r != nil {
			termsLang = parsePageLangFromAccept(c.r.Header.Get("Accept-Language"))
		}
		if termsLang == "" {
			termsLang = fallback(normalizePageLang(site.s("locale")), "zh")
		}
		createdUser := c.createWithTermsQuota("user", status, &termsVer, termsLang, inviteQuota)
		if status == "pending" {
			c.notifyRole("admin+", fmt.Sprintf("新用户「%s」已提交注册，等待审核", createdUser.s("username")))
			return sanitizeSelfUser(createdUser)
		}
		// ACC-02 / ACC-02.3: active registration rotates any prior session and auto-signs in cleanly
		// without emitting a spurious new-device login alarm for the registering device.
		if c.sid != "" {
			c.rows("delete from sessions where id=$1", c.sid)
		}
		fp, browser, osName := c.loginDeviceFingerprint(createdUser.s("id"))
		c.rows(`insert into known_devices(uid,fingerprint,browser,os) values($1,$2,$3,$4) on conflict(uid,fingerprint) do nothing`,
			createdUser.s("id"), fp, browser, osName)
		res := c.startSessionWithRemember(createdUser.s("id"), "password", false, true)
		if c.queueRegistrationVerifyOTP(createdUser.s("id"), createdUser.s("email"), termsLang) {
			res["verificationEmailQueued"] = true
		}
		return res
	case "POST /reset", "POST /email/send", "POST /email/verify", "POST /login/code":
		return c.mail()
	case "POST /logout":
		c.rows("delete from sessions where id=$1", c.sid)
		if c.sid != "" {
			c.rows("delete from challenges where digest=$1 and purpose='totp-setup'", totpSetupDigest(c.sid))
		}
		c.queueEvictSession(c.sid, "logout")
		c.set("drive", "", -1)
		return nil
	case "GET /me":
		u := c.user(c.uid)
		u["linkPolicy"] = c.linkPolicy()
		u["recentAuth"] = c.one("select id from sessions where id=$1 and renewed>now()-interval '10 minutes'", c.sid) != nil
		u["emailVerificationAvailable"] = c.settings("smtp").b("enabled")
		u["unreadNotifications"] = c.unreadNotificationCount()
		u["recoveryCodesRemaining"] = c.recoveryCodesRemaining(c.uid)
		u["totpRequired"] = c.db.userTotpPolicyRequired(u.s("role"))
		u["totpSetupRequired"] = c.isTotpSetupRestricted()
		if u.s("role") != "user" {
			u["adminIdleMinutes"] = c.settings("auth").n("adminIdle")
		}
		return sanitizeSelfUser(u)
	case "GET /me/avatar":
		return c.getUserAvatar(c.uid)
	case "PUT /me/avatar":
		return c.putMyAvatar()
	case "DELETE /me/avatar":
		return c.deleteMyAvatar()
	case "PATCH /me":
		prefs := M{}
		if m.has("preferences") {
			v, ok := m["preferences"].(map[string]any)
			if !ok {
				bad()
			}
			validatePreferences(v)
			prefs = v
		}
		nextDisplayName := ""
		if m.has("displayName") {
			nextDisplayName = validateDisplayName(m.s("displayName"))
		}
		c.rows("update users set display_name=coalesce(nullif($2,''),display_name),preferences=preferences||$3::jsonb where id=$1", c.uid, nextDisplayName, jsonStr(prefs))
		return sanitizeSelfUser(c.user(c.uid))
	case "POST /me/password":
		curRow := c.one("select password,email from users where id=$1", c.uid)
		isFirstSet := curRow != nil && curRow.s("password") == ""
		newPwd := m.s("newPassword")
		if isFirstSet {
			c.recent()
			if strings.TrimSpace(curRow.s("email")) == "" {
				fail(400, "email_required", "请先为账号添加邮箱后再设置密码")
			}
		} else {
			a := c.getAttempt(c.uid)
			if time.Now().Before(a.next) {
				rem := time.Until(a.next)
				secs := max(int64(1), int64((rem+time.Second-1)/time.Second))
				mins := max(int64(1), int64((rem+time.Minute-1)/time.Minute))
				c.w.Header().Set("Retry-After", fmt.Sprintf("%d", secs))
				failExtra(429, "locked", fmt.Sprintf("密码验证暂时锁定，请 %d 分钟后再试", mins), M{"retryAfterSeconds": secs, "retryAfterMinutes": mins})
			}
			limit("password", 16)
			curPwd := m.s("password")
			if curRow == nil || !verify(curPwd, curRow.s("password")) {
				c.failedLogin(c.uid, c.uid)
				fail(403, "invalid_password", "当前密码错误")
			}
			c.rows("delete from login_attempts where subject=$1", c.uid)
			if newPwd == curPwd {
				fail(400, "password_same", "新密码不能与当前密码相同")
			}
		}
		u := c.user(c.uid)
		hashed := c.hashPassword(newPwd, u)
		hadTotpSetup := c.one("select 1 x from challenges where digest=$1 and purpose='totp-setup' and subject=$2 and expires>now()", totpSetupDigest(c.sid), c.uid) != nil
		newSID := id()
		newTok := id()
		c.rows("update users set password=$2 where id=$1", c.uid, hashed)
		inserted := c.one(`insert into sessions(id,digest,uid,agent,method,created,seen,renewed,expires)
			select $1,$2,uid,agent,method,created,now(),now(),expires from sessions where id=$3 and uid=$4
			returning id, (expires - created) > interval '25 hours' persistent`,
			newSID, digest(newTok), c.sid, c.uid)
		if inserted == nil {
			fail(401, "unauthorized", "请重新登录")
		}
		c.rows("delete from sessions where uid=$1 and id<>$2", c.uid, newSID)
		c.rows("delete from challenges where subject=$1", c.uid)
		if hadTotpSetup {
			c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'totp-setup',$2,'',now()+interval '7 days') on conflict(digest) do update set expires=excluded.expires", totpSetupDigest(newSID), c.uid)
		}
		rotAge := 0
		if inserted.b("persistent") {
			rotAge = 604800
		}
		c.set("drive", newTok, rotAge)
		c.sid = newSID
		c.queueEvictOtherSessions(c.uid, newSID, "auth_changed")
		if isFirstSet {
			c.audit("password-set", c.uid)
			c.notify(c.uid, "已为账号设置本地密码，现在可使用邮箱和密码登录；其他登录设备已全部下线")
		} else {
			c.audit("password-change", c.uid)
			c.notify(c.uid, "账号密码已修改，其他登录设备已全部下线")
		}
		return nil
	case "POST /reauth":
		uReauth := c.one("select password,totp from users where id=$1", c.uid)
		var usedRecovery bool
		var remaining int64
		if uReauth != nil && uReauth.s("password") == "" {
			if uReauth.s("totp") == "" {
				fail(403, "reauth_method_required", "当前账号尚未设置本地密码或二次验证，请重新登录第三方账号以刷新近期身份验证")
			}
			usedRecovery, remaining = c.second(c.uid, m.s("code"))
		} else {
			c.checkPassword(m.s("password"))
			if uReauth != nil && uReauth.s("totp") != "" {
				usedRecovery, remaining = c.second(c.uid, m.s("code"))
			}
		}
		c.rows("update sessions set renewed=now() where id=$1", c.sid)
		if usedRecovery {
			c.audit("totp-recovery-use", c.uid)
			if remaining < 3 {
				c.notify(c.uid, fmt.Sprintf("身份验证使用了一次性恢复码，当前仅剩 %d 个，请尽快在个人设置中重新生成", remaining))
			}
		}
		return nil
	case "GET /sessions":
		return M{
			"items":     c.rows(`select id,method,agent,created "createdAt",seen "lastSeen",id=$2 "current",'unknown'::text region from sessions where uid=$1 and expires>now() order by seen desc`, c.uid, c.sid),
			"geoStatus": offlineGeoStatus(),
		}
	case "GET /notifications":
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
		unreadOnly := c.q("unread") == "true" || c.q("unread") == "1"
		rows := c.rows(`select n.id::text,n.message,coalesce(n.seen,false) "read",n.created "createdAt"
			from notifications n
			where n.uid=$1
			and ($2::bigint=0 or n.id<$2::bigint)
			and (not $3 or not coalesce(n.seen,false))
			order by n.id desc limit $4`, c.uid, before, unreadOnly, lim+1)
		hasMore := int64(len(rows)) > lim
		nextBefore := ""
		if hasMore {
			rows = rows[:lim]
			nextBefore = rows[len(rows)-1].s("id")
		}
		return M{
			"items":      rows,
			"unread":     c.unreadNotificationCount(),
			"hasMore":    hasMore,
			"nextBefore": nextBefore,
		}
	case "POST /totp/start":
		c.recent()
		u := c.user(c.uid)
		if u.b("totp") {
			conflict()
		}
		secret := id()[:32]
		enrollDigest := digest(c.sid)
		c.rows("insert into challenges values($1,'enroll',$2,$3,now()+interval '10 minutes') on conflict(digest) do update set payload=excluded.payload,expires=excluded.expires", enrollDigest, c.uid, seal(secret))
		c.rows("delete from login_attempts where subject=$1", "totp-enroll:"+enrollDigest)
		return M{
			"secret": secret,
			"uri":    "otpauth://totp/UntitledDrive:" + url.PathEscape(u.s("username")) + "?secret=" + secret + "&issuer=UntitledDrive&algorithm=SHA1&digits=6&period=30",
		}
	case "POST /totp/confirm":
		c.recent()
		u := c.user(c.uid)
		if u.b("totp") {
			conflict()
		}
		enrollDigest := digest(c.sid)
		x := require(c.one("select payload from challenges where digest=$1 and purpose='enroll' and expires>now()", enrollDigest))
		oldSecret := unseal(x.s("payload"))
		failKey := "totp-enroll:" + enrollDigest
		step, ok := verifyTotpCode(oldSecret, strings.TrimSpace(m.s("code")))
		if !ok {
			count := c.getAttempt(failKey).count + 1
			if count >= 5 {
				newSecret := id()[:32]
				for newSecret == oldSecret {
					newSecret = id()[:32]
				}
				c.rows("update challenges set payload=$2,expires=now()+interval '10 minutes' where digest=$1 and purpose='enroll'", enrollDigest, seal(newSecret))
				c.rows("delete from login_attempts where subject=$1", failKey)
				c.rows("COMMIT")
				newURI := "otpauth://totp/UntitledDrive:" + url.PathEscape(u.s("username")) + "?secret=" + newSecret + "&issuer=UntitledDrive&algorithm=SHA1&digits=6&period=30"
				failExtra(403, "totp_secret_regenerated", "验证码连续错误 5 次，已重新生成新的绑定密钥，请重新添加验证器后再试", M{
					"secret":      newSecret,
					"uri":         newURI,
					"regenerated": true,
				})
			}
			nowStr := time.Now().UTC().Format(time.RFC3339Nano)
			untilStr := time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339Nano)
			c.rows("insert into login_attempts(subject,failures,until_at,next_at) values($1,$2,$3,$4) on conflict(subject) do update set failures=excluded.failures,until_at=excluded.until_at,next_at=excluded.next_at",
				failKey, count, untilStr, nowStr)
			c.rows("COMMIT")
			rem := 5 - count
			failExtra(403, "forbidden", fmt.Sprintf("验证码错误，再错 %d 次将重新生成密钥", rem), M{"attemptsRemaining": rem})
		}
		require(c.one("delete from challenges where digest=$1 and purpose='enroll' and expires>now() returning payload", enrollDigest))
		c.rows("delete from login_attempts where subject=$1", failKey)
		codes, hashes := generateRecoveryCodes()
		c.rows("update users set totp=$2,last_step=$3,recovery=$4 where id=$1", c.uid, x.s("payload"), step, jsonStr(hashes))
		wasSetup := c.one("delete from challenges where digest=$1 and purpose='totp-setup' returning subject", totpSetupDigest(c.sid)) != nil
		c.rows("delete from challenges where subject=$1 and purpose='totp-setup'", c.uid)
		if wasSetup {
			oldSess := c.one("select method,agent from sessions where id=$1", c.sid)
			sessMethod := "password"
			sessAgent := c.r.UserAgent()
			if oldSess != nil {
				sessMethod = fallback(oldSess.s("method"), "password")
				sessAgent = oldSess.s("agent")
			}
			newSID := id()
			newTok := id()
			c.rows("insert into sessions(id,digest,uid,agent,method,renewed,expires) values($1,$2,$3,left($4,200),$5,now(),now()+interval '7 days')", newSID, digest(newTok), c.uid, sessAgent, sessMethod)
			c.rows("delete from sessions where id=$1", c.sid)
			c.queueEvictSession(c.sid, "session_revoked")
			c.sid = newSID
			c.set("drive", newTok, 604800)
		}
		c.revokeOthers()
		c.audit("totp-enable", c.uid)
		c.notify(c.uid, "已开启账号二次验证，并生成了 10 个一次性恢复码")
		return M{"recoveryCodes": codes, "remaining": int64(len(codes)), "totp": true, "totpSetupRequired": false}
	case "POST /totp/rotate/start":
		c.recent()
		u := c.one("select username,totp from users where id=$1", c.uid)
		if u == nil || u.s("totp") == "" {
			fail(409, "totp_not_enabled", "尚未开启二次验证")
		}
		oldSecret := unseal(u.s("totp"))
		secret := id()[:32]
		for secret == oldSecret {
			secret = id()[:32]
		}
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'totp-rotate',$2,$3,now()+interval '10 minutes') on conflict(digest) do update set subject=excluded.subject,payload=excluded.payload,expires=excluded.expires", digest("totp-rotate:"+c.sid), c.uid, seal(secret))
		return M{
			"secret": secret,
			"uri":    "otpauth://totp/UntitledDrive:" + url.PathEscape(u.s("username")) + "?secret=" + secret + "&issuer=UntitledDrive&algorithm=SHA1&digits=6&period=30",
		}
	case "POST /totp/rotate/confirm":
		c.recent()
		u := c.one("select totp from users where id=$1", c.uid)
		if u == nil || u.s("totp") == "" {
			fail(409, "totp_not_enabled", "尚未开启二次验证")
		}
		x := c.one("delete from challenges where digest=$1 and purpose='totp-rotate' and subject=$2 and expires>now() returning payload", digest("totp-rotate:"+c.sid), c.uid)
		if x == nil {
			fail(410, "totp_rotate_expired", "更换验证器会话已过期或已取消，请重新发起更换")
		}
		step := totp(unseal(x.s("payload")), strings.TrimSpace(m.s("code")))
		c.rows("update users set totp=$2,last_step=$3 where id=$1 and totp<>''", c.uid, x.s("payload"), step)
		c.rows("delete from challenges where subject=$1 and purpose='totp-rotate'", c.uid)
		c.revokeOthers()
		c.audit("totp-rotate", c.uid)
		c.notify(c.uid, "已更换账号二次验证器，原有验证器已失效，当前剩余恢复码保持不变")
		return M{"totp": true, "recoveryCodesRemaining": c.recoveryCodesRemaining(c.uid)}
	case "DELETE /totp/rotate":
		c.rows("delete from challenges where digest=$1 and purpose='totp-rotate' and subject=$2", digest("totp-rotate:"+c.sid), c.uid)
		return nil
	case "POST /totp/recovery":
		c.recent()
		if !c.user(c.uid).b("totp") {
			fail(409, "totp_not_enabled", "尚未开启二次验证")
		}
		codes, hashes := generateRecoveryCodes()
		c.rows("update users set recovery=$2 where id=$1", c.uid, jsonStr(hashes))
		c.audit("totp-recovery-regenerate", c.uid)
		c.notify(c.uid, "已重新生成二次验证恢复码，原有恢复码已全部失效")
		return M{"recoveryCodes": codes, "remaining": int64(len(codes))}
	case "DELETE /totp":
		c.recent()
		if c.db.userTotpPolicyRequired(c.role) {
			fail(403, "totp_required", "站点已开启普通用户强制二次验证，当前无法关闭；如需更换设备请使用「更换验证器」，验证器丢失请联系管理员重置")
		}
		had := c.user(c.uid).b("totp")
		c.rows("update users set totp='',last_step=-1,recovery='[]' where id=$1", c.uid)
		c.rows("delete from challenges where subject=$1 and purpose in ('enroll','totp-rotate')", c.uid)
		c.revokeOthers()
		if had {
			c.audit("totp-disable", c.uid)
			c.notify(c.uid, "已关闭账号二次验证")
		}
		return nil
	}
	if c.path == "/setup/diagnose" || strings.HasPrefix(c.path, "/setup/diagnose/") {
		return c.diagnose("/setup/diagnose")
	}
	if strings.HasPrefix(key, "GET /pages/") {
		return c.publicPages(strings.TrimPrefix(c.path, "/pages/"))
	}
	if strings.HasPrefix(key, "DELETE /sessions/") {
		v := strings.TrimPrefix(c.path, "/sessions/")
		if v == "others" {
			c.rows("delete from challenges where subject=$1 and purpose='totp-setup' and digest<>$2", c.uid, totpSetupDigest(c.sid))
			c.revokeOthers()
		} else {
			c.rows("delete from sessions where uid=$1 and id=$2", c.uid, v)
			c.rows("delete from challenges where digest=$1 and purpose='totp-setup' and subject=$2", totpSetupDigest(v), c.uid)
			c.queueEvictSession(v, "session_revoked")
		}
		return nil
	}
	if strings.HasPrefix(key, "PATCH /notifications/") {
		target := strings.TrimPrefix(c.path, "/notifications/")
		if target == "" || strings.Contains(target, "/") {
			bad()
		}
		readVal := m.b("read")
		if target == "all" {
			c.rows("update notifications set seen=$2 where uid=$1 and coalesce(seen,false)<>$2", c.uid, readVal)
		} else {
			nid := number(target)
			if nid <= 0 {
				bad()
			}
			require(c.one("update notifications set seen=$3 where uid=$1 and id=$2 returning id", c.uid, nid, readVal))
		}
		unread := c.unreadNotificationCount()
		c.queueNotifyRead(c.uid, unread)
		return M{"unread": unread}
	}
	unavailable()
	return nil
}
func parseSubmittedTermsVersion(m M) (int64, bool) {
	if !m.has("termsVersion") {
		return 0, false
	}
	raw := m["termsVersion"]
	if raw == nil {
		bad()
	}
	num, ok := raw.(json.Number)
	if !ok {
		bad()
	}
	v, err := num.Int64()
	if err != nil || v < 0 {
		bad()
	}
	return v, true
}

func failTermsUpdated(hasSubmitted bool, submittedVer, currentVer int64, effectiveAt string) {
	extra := M{
		"currentTermsVersion": currentVer,
		"effectiveAt":         effectiveAt,
	}
	msg := "服务条款已更新，请先查看新版服务条款后再重新提交注册"
	if hasSubmitted {
		extra["submittedTermsVersion"] = submittedVer
	} else {
		msg = "请先查看当前生效的服务条款后再提交注册"
	}
	failExtra(409, "terms_updated", msg, extra)
}

func (c *request) unreadNotificationCount() int64 {
	return c.one("select count(*) n from notifications where uid=$1 and not coalesce(seen,false)", c.uid).n("n")
}
func (c *request) revokeOthers() {
	c.rows("delete from sessions where uid=$1 and id<>$2", c.uid, c.sid)
	c.queueEvictOtherSessions(c.uid, c.sid, "session_revoked")
}
func (c *request) resetPassword(uid, p string) {
	c.rows("update users set password=$2 where id=$1", uid, c.hashPassword(p, c.user(uid)))
	c.rows("delete from sessions where uid=$1", uid)
	c.rows("delete from challenges where subject=$1", uid)
	c.rows("delete from login_attempts where subject=$1", uid)
	c.queueEvictUser(uid, "auth_changed")
	c.audit("password-reset", uid)
	c.notify(uid, "账号密码已重置，所有登录设备均已下线")
	c.queueAccountSecurityEmail(uid, "password_reset")
}
func verifyTotpCode(secret, code string) (int64, bool) {
	limit("otp", 12)
	key, e := base32.StdEncoding.DecodeString(secret)
	if e != nil || len(key) == 0 {
		return 0, false
	}
	for i := int64(-1); i <= 1; i++ {
		t := time.Now().Unix()/30 + i
		h := hmac.New(sha1.New, key)
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(t)))
		s := h.Sum(nil)
		n := binary.BigEndian.Uint32(s[s[19]&15:]) & 0x7fffffff
		if hmac.Equal([]byte(code), []byte(fmt.Sprintf("%06d", n%1000000))) {
			return t, true
		}
	}
	return 0, false
}
func totp(secret, code string) int64 {
	step, ok := verifyTotpCode(secret, code)
	if !ok {
		deny()
	}
	return step
}
func (d *db) recoveryCodesRemaining(uid string) int64 {
	return d.one("select case when totp<>'' then jsonb_array_length(recovery) else 0 end n from users where id=$1", uid).n("n")
}
func normalizeRecoveryCode(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r == '-' || r == ' ' || r == '\t' {
			continue
		}
		if r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}
func generateRecoveryCodes() ([]string, []string) {
	codes, hashes := make([]string, 0, 10), make([]string, 0, 10)
	seen := map[string]bool{}
	for len(codes) < 10 {
		raw := rand.Text()[:10]
		if seen[raw] {
			continue
		}
		seen[raw] = true
		codes = append(codes, raw[:5]+"-"+raw[5:])
		hashes = append(hashes, digest(raw))
	}
	return codes, hashes
}
func (c *request) trySecond(uid, code string) (bool, int64, bool) {
	trimmed := strings.TrimSpace(code)
	x := c.one("select totp from users where id=$1", uid)
	if x == nil || x.s("totp") == "" {
		return false, 0, false
	}
	if len(trimmed) > 6 {
		limit("recovery", 10)
		norm := normalizeRecoveryCode(trimmed)
		row := c.one("update users set recovery=recovery-$2::text where id=$1 and totp<>'' and recovery ? $2 returning jsonb_array_length(recovery) remaining", uid, digest(norm))
		if row == nil && norm != trimmed {
			row = c.one("update users set recovery=recovery-$2::text where id=$1 and totp<>'' and recovery ? $2 returning jsonb_array_length(recovery) remaining", uid, digest(trimmed))
		}
		if row == nil {
			return false, 0, false
		}
		return true, row.n("remaining"), true
	}
	step, ok := verifyTotpCode(unseal(x.s("totp")), trimmed)
	if !ok {
		return false, 0, false
	}
	if c.one("update users set last_step=$2 where id=$1 and last_step<$2 returning id", uid, step) == nil {
		return false, 0, false
	}
	return false, c.recoveryCodesRemaining(uid), true
}
func (c *request) second(uid, code string) (bool, int64) {
	usedRecovery, remaining, ok := c.trySecond(uid, code)
	if !ok {
		deny()
	}
	return usedRecovery, remaining
}
