// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func oauthConfigured() bool {
	base := os.Getenv("DRIVE_OAUTH_BASE")
	client := os.Getenv("DRIVE_OAUTH_CLIENT")
	u, e := url.Parse(base)
	return e == nil &&
		(u.Scheme == "https" || (protocol() != "oidc" && u.Scheme == "http")) &&
		u.Hostname() == "127.0.0.1" &&
		u.Port() != "" &&
		u.User == nil &&
		u.Path == "" &&
		u.RawQuery == "" &&
		u.Fragment == "" &&
		client != "" &&
		base != origin
}

// Only the operator's explicitly configured loopback test provider is reachable.
// The browser never supplies token exchange endpoints or client credentials.
func provider() (base, client string) {
	base = os.Getenv("DRIVE_OAUTH_BASE")
	client = os.Getenv("DRIVE_OAUTH_CLIENT")
	if !oauthConfigured() {
		fail(503, "provider", "未配置独立回环 OAuth2 服务")
	}
	return
}
// Test-only transport hook for ephemeral loopback HTTPS certificates in synthetic tests.
// Production always uses a fresh standard http.Transport with system TLS verification.
var oauthTransportFunc func() *http.Transport

// Only classify callback errors after checking the state and provider.
// access_denied can mean either cancellation or refusal of consent.
func checkOAuthResponseError(reason string) {
	switch reason {
	case "":
		return
	case "server_error", "temporarily_unavailable":
		fail(503, "provider", "授权服务暂时不可用")
	case "access_denied":
		fail(403, "oauth_declined", "授权已取消或未获同意")
	default:
		deny()
	}
}

func checkVendorCallbackError(provider, reason string) {
	if provider == "apple" && reason == "user_cancelled_authorize" {
		fail(403, "oauth_declined", "授权已取消")
	}
	checkOAuthResponseError(reason)
}

func exchangeBytes(r *http.Request) []byte {
	transport := &http.Transport{DisableKeepAlives: true}
	if oauthTransportFunc != nil {
		transport = oauthTransportFunc()
	}
	client := http.Client{Timeout: 5 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(r)
	if e != nil {
		fail(503, "provider", "授权服务不可用")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK, http.StatusBadRequest:
		// OAuth errors can also arrive as a bounded JSON response.
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		fail(503, "provider", "授权服务暂时不可用")
	default:
		deny()
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, 65537))
	if e != nil {
		fail(503, "provider", "授权服务暂时不可用")
	}
	if len(b) > 65536 {
		deny()
	}
	if res.StatusCode == http.StatusBadRequest {
		var reply struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(b, &reply) == nil {
			checkOAuthResponseError(reply.Error)
		}
		deny()
	}
	return b
}
func exchange(r *http.Request) M {
	b := exchangeBytes(r)
	m, ok := decode(b).(map[string]any)
	if !ok {
		deny()
	}
	return m
}
func (c *request) oauth(p []string) any {
	if c.method == "POST" && c.path == "/auth/apple/notifications" && vendors["apple"].Base != "" {
		return c.appleEvent(vendors["apple"])
	}
	if p[0] == "identities" {
		if c.uid == "" {
			deny()
		}
		if c.method == "GET" {
			return list(c.rows(`select i.provider,i.created "createdAt",
				(select max(a.created) from audit a where a.actor=i.uid and a.target=i.uid
				 and a.action='login' and a.result='success' and a.summary->>'provider'=i.provider
				 and a.created>=i.created) "lastUsedAt"
				from identities i where i.uid=$1 order by i.created,i.provider`, c.uid))
		}
		if c.method == "DELETE" {
			c.recent()
			uRow := c.one("select password from users where id=$1", c.uid)
			hasPassword := uRow != nil && uRow.s("password") != ""
			otherCount := c.one("select count(*) n from identities where uid=$1 and provider<>$2", c.uid, p[1]).n("n")
			if !hasPassword && otherCount == 0 {
				fail(409, "last_login_method", "这是你唯一的登录方式，无法解绑；请先绑定其他登录方式或联系管理员协助")
			}
			if c.one("delete from identities where uid=$1 and provider=$2 returning provider", c.uid, p[1]) != nil {
				c.notify(c.uid, fmt.Sprintf("已解除快捷登录方式（%s）", p[1]))
			}
			c.detach(c.uid, p[1])
			c.audit("unbind", p[1])
			return nil
		}
		bad()
	}
	if p[0] == "auth" && p[1] == "pending" && p[2] == "" {
		switch c.method {
		case "GET":
			return c.oauthPending()
		case "DELETE":
			return c.oauthCancelPending()
		}
		bad()
	}
	if p[0] == "auth" && p[1] == "complete" && p[2] == "" && c.method == "POST" {
		return c.oauthComplete()
	}
	if v, ok := vendors[p[1]]; ok {
		return c.vendorOAuth(p[1], p[2], v)
	}
	if p[1] != protocol() {
		unavailable()
	}
	base, client := provider()
	callback := publicOrigin() + "/api/v1/auth/" + protocol() + "/callback"
	key := digest(protocol() + "#" + base + "#" + client)
	if c.method == "POST" && p[2] == "start" {
		if !isProviderEffectivelyEnabled(protocol(), c.settings("providers")) {
			unavailable()
		}
		bind := ""
		inviteTok := strings.TrimSpace(c.data.s("invite"))
		if c.data.b("bind") {
			if inviteTok != "" || c.role != "user" {
				deny()
			}
			c.recent()
			bind = c.sid
		} else if inviteTok != "" {
			c.validateOAuthInviteStart(inviteTok)
		}
		state, verifier := id(), id()
		proof := sha256.Sum256([]byte(verifier))
		retTo := sanitizeInternalReturnPath(c.data.s("returnTo"), false)
		statePayload := seal(jsonStr(M{"key": key, "verifier": verifier, "invite": inviteTok, "returnTo": retTo}))
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'oauth2',$2,$3,now()+interval '5 minutes')", digest(state), bind, statePayload)
		c.set("oauth", state, 300)
		query := url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {callback}, "state": {state}, "code_challenge": {codec.EncodeToString(proof[:])}, "code_challenge_method": {"S256"}}
		authURL := base + "/authorize"
		if protocol() == "oidc" {
			authURL = c.discovery(base).s("authorization_endpoint")
			query.Set("scope", "openid profile email")
			query.Set("nonce", digest(verifier))
		}
		return M{"url": authURL + "?" + query.Encode()}
	}
	if c.method != "GET" || p[2] != "callback" || c.r.Method == "HEAD" {
		bad()
	}
	state := c.q("state")
	if state == "" || state != c.cookie("oauth") || (c.q("code") == "" && c.q("error") == "") {
		deny()
	}
	x := require(c.one("delete from challenges where digest=$1 and purpose='oauth2' and expires>now() returning subject,payload", digest(state)))
	payload := unseal(x.s("payload"))
	var verifier, inviteTok, retTo, mode, cfgDigest string
	if strings.HasPrefix(payload, "{") {
		pm, ok := decode([]byte(payload)).(map[string]any)
		if !ok || M(pm).s("key") != key || M(pm).s("verifier") == "" {
			deny()
		}
		m := M(pm)
		verifier = m.s("verifier")
		inviteTok = m.s("invite")
		retTo = sanitizeInternalReturnPath(m.s("returnTo"), false)
		mode = m.s("mode")
		cfgDigest = m.s("configDigest")
	} else {
		if !strings.HasPrefix(payload, key) {
			deny()
		}
		verifier = strings.TrimPrefix(payload, key)
	}
	bind := x.s("subject")
	c.set("oauth", "", -1)
	if mode == "test" {
		if bind != "test:"+c.sid || c.role != "superadmin" {
			deny()
		}
	} else {
		if !isProviderEffectivelyEnabled(protocol(), c.settings("providers")) {
			unavailable()
		}
		if bind != "" && (bind != c.sid || c.role != "user") {
			deny()
		}
	}
	checkOAuthResponseError(c.q("error"))
	tokenURL := base + "/token"
	var metadata M
	if protocol() == "oidc" {
		metadata = c.discovery(base)
		tokenURL = metadata.s("token_endpoint")
	}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {client}, "code": {c.q("code")}, "redirect_uri": {callback}, "code_verifier": {verifier}}
	req, e := http.NewRequestWithContext(c.r.Context(), "POST", tokenURL, strings.NewReader(form.Encode()))
	must(e)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if secret := os.Getenv("DRIVE_OAUTH_SECRET"); secret != "" {
		req.SetBasicAuth(client, secret)
	}
	result := exchange(req)
	checkOAuthResponseError(result.s("error"))
	var ext externalIdentity
	ext.Label = protocol()
	if metadata != nil {
		res := c.verifyOIDCClaims(result.s("id_token"), base, client, digest(verifier), metadata.s("jwks_uri"), false, "")
		ext.Subject = res.Subject
		ext.Nickname = res.Nickname
		ext.Email = res.Email
		ext.EmailVerified = res.EmailVerified
	} else {
		access, ok := result["access_token"].(string)
		if !ok || access == "" || !strings.EqualFold(result.s("token_type"), "bearer") {
			deny()
		}
		req, e = http.NewRequestWithContext(c.r.Context(), "GET", base+"/userinfo", nil)
		must(e)
		req.Header.Set("Authorization", "Bearer "+access)
		info := exchange(req)
		subject, ok := info[fallback(os.Getenv("DRIVE_OAUTH_SUB"), "sub")].(string)
		if !ok || subject == "" {
			deny()
		}
		ext.Subject = subject
		for _, k := range []string{"name", "preferred_username", "nickname", "login"} {
			if s := strings.TrimSpace(info.s(k)); s != "" {
				ext.Nickname = s
				break
			}
		}
		em := strings.ToLower(strings.TrimSpace(info.s("email")))
		if em != "" && validEmailFormat(em) && info.b("email_verified") {
			ext.Email = em
			ext.EmailVerified = true
		}
	}
	if mode == "test" {
		return c.completeProviderTestLogin(protocol(), key, cfgDigest, ext)
	}
	if domains := providerEmailDomainWhitelist(protocol(), c.settings("providers")); len(domains) > 0 {
		if !ext.EmailVerified || !emailMatchesProviderDomains(ext.Email, domains) {
			fail(403, "email_domain_not_allowed", "该快捷登录账号的已验证邮箱不在本站允许的域名范围内")
		}
	}
	out := c.identityWithProvider(protocol(), ext.Label, digest(key+ext.Subject), bind, inviteTok, ext.Nickname)
	if retTo != "" {
		if om, ok := out.(M); ok && !om.b("oauthRegister") && om.s("provider") == "" {
			om["returnTo"] = retTo
		}
	}
	return out
}

var oauthUsernamePattern = regexp.MustCompile(`^[\pL\pN_.-]{1,64}$`)

func sanitizeOAuthNickname(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x200e || r == 0x200f {
			continue
		}
		b.WriteRune(r)
		count++
		if count >= 40 {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

func suggestOAuthUsername(nick string) string {
	s := strings.TrimSpace(nick)
	if s == "" {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			if count > 0 {
				b.WriteByte('_')
				count++
			}
		} else if unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || r == '.' || r == '-' {
			b.WriteRune(r)
			count++
		}
		if count >= 32 {
			break
		}
	}
	out := strings.Trim(b.String(), "_.-")
	if !oauthUsernamePattern.MatchString(out) {
		return ""
	}
	return out
}

func (c *request) validateOAuthInviteStart(inviteTok string) {
	if c.uid != "" {
		fail(409, "already_signed_in", "你当前已登录，使用邀请注册新账号前请先退出登录")
	}
	if _, _, ok := c.peekInvite(inviteTok); !ok {
		fail(404, "not_found", "邀请链接无效或已过期")
	}
}

func (c *request) decodeOAuthPendingTicket() (regTok string, ticket M) {
	regTok = c.cookie("oauth_reg")
	if regTok == "" {
		fail(410, "oauth_register_expired", "首次登录注册会话已过期或不存在，请重新发起快捷登录")
	}
	row := c.one("select payload from challenges where digest=$1 and purpose='oauth-register' and expires>now()", digest(regTok))
	if row == nil {
		fail(410, "oauth_register_expired", "首次登录注册会话已过期或已完成，请重新发起快捷登录")
	}
	raw := unseal(row.s("payload"))
	pm, ok := decode([]byte(raw)).(map[string]any)
	if !ok {
		fail(410, "oauth_register_expired", "首次登录注册会话无效，请重新发起快捷登录")
	}
	ticket = M(pm)
	if ticket.s("provider") == "" || ticket.s("sub") == "" {
		fail(410, "oauth_register_expired", "首次登录注册会话无效，请重新发起快捷登录")
	}
	return regTok, ticket
}

func (c *request) oauthUpcomingTerms() M {
	if up := c.one(`select version,effective_at "effectiveAt" from page_versions where slug='terms' and state='scheduled' and effective_at>now() order by effective_at asc, version asc limit 1`); up != nil {
		return M{"version": up.n("version"), "effectiveAt": up.s("effectiveAt")}
	}
	return nil
}

func (c *request) oauthPending() any {
	provCfg := c.settings("providers")
	if !provCfg.b("enabled") {
		unavailable()
	}
	_, ticket := c.decodeOAuthPendingTicket()
	label := ticket.s("provider")
	provKey := fallback(ticket.s("providerKey"), label)
	if !isProviderEffectivelyEnabled(provKey, provCfg) {
		unavailable()
	}
	sub := ticket.s("sub")
	inviteTok := ticket.s("invite")
	nick := sanitizeOAuthNickname(ticket.s("nickname"))
	if existing := c.one("select i.uid,u.role from identities i join users u on u.id=i.uid where i.provider=$2 and i.subject=$1", sub, label); existing != nil {
		if existing.s("role") != "user" {
			fail(403, "admin_local_only", "管理员不能使用快捷登录，请使用本地账号和密码登录")
		}
		fail(410, "oauth_register_expired", "该第三方账号已完成关联，请返回直接登录")
	}
	invited := inviteTok != ""
	a := c.settings("auth")
	if invited {
		if _, _, ok := c.peekInvite(inviteTok); !ok {
			fail(404, "not_found", "邀请链接无效或已过期")
		}
	} else if !a.b("registration") || !a.b("oauthAutoRegister") || !isProviderAutoRegisterAllowed(provKey, provCfg) {
		fail(403, "unbound", "这个第三方账号还没有绑定到本站账号。已有账号请先登录并在个人设置中绑定；没有账号请使用邀请链接")
	}
	c.ensureDuePagesActivated(false)
	termsVer, termsEff := c.currentEffectiveTermsInfo()
	out := M{
		"provider":          label,
		"nickname":          nick,
		"suggestedUsername": suggestOAuthUsername(nick),
		"invited":           invited,
		"approvalRequired":  !invited && a.b("approval"),
		"requireUserTotp":   a.b("requireUserTotp"),
		"termsVersion":      termsVer,
		"termsEffectiveAt":  termsEff,
	}
	if up := c.oauthUpcomingTerms(); up != nil {
		out["upcomingTerms"] = up
	}
	return out
}

func (c *request) oauthCancelPending() any {
	if regTok := c.cookie("oauth_reg"); regTok != "" {
		c.rows("delete from challenges where digest=$1 and purpose='oauth-register'", digest(regTok))
	}
	c.set("oauth_reg", "", -1)
	return nil
}

func (c *request) oauthComplete() any {
	provCfgPre := c.settings("providers")
	if !provCfgPre.b("enabled") {
		unavailable()
	}
	m := c.data
	regTok, ticket := c.decodeOAuthPendingTicket()
	label := ticket.s("provider")
	provKey := fallback(ticket.s("providerKey"), label)
	if !isProviderEffectivelyEnabled(provKey, provCfgPre) {
		unavailable()
	}
	sub := ticket.s("sub")
	inviteTok := ticket.s("invite")
	nick := sanitizeOAuthNickname(ticket.s("nickname"))

	username := strings.TrimSpace(m.s("username"))
	if !oauthUsernamePattern.MatchString(username) {
		bad()
	}
	displayName := strings.TrimSpace(m.s("displayName"))
	if displayName == "" {
		displayName = fallback(nick, username)
	}
	if hasForbiddenPageRune(displayName) || utf8.RuneCountInString(displayName) > 40 {
		bad()
	}
	submittedTermsVer, hasSubmittedTermsVer := parseSubmittedTermsVersion(m)
	if m.s("nonce") == "" {
		aPre := c.settings("auth")
		if inviteTok == "" && (!aPre.b("registration") || !aPre.b("oauthAutoRegister") || !isProviderAutoRegisterAllowed(provKey, provCfgPre)) {
			fail(403, "unbound", "这个第三方账号还没有绑定到本站账号。已有账号请先登录并在个人设置中绑定；没有账号请使用邀请链接")
		}
		curVer, curEff := c.pendingEffectiveTermsInfo()
		if !hasSubmittedTermsVer || submittedTermsVer != curVer {
			failTermsUpdated(hasSubmittedTermsVer, submittedTermsVer, curVer, curEff)
		}
	}
	c.proof("register")
	provCfg := c.settings("providers")
	if !isProviderEffectivelyEnabled(provKey, provCfg) {
		unavailable()
	}
	// Inside the write-locked commit transaction, first guard against concurrent completion/binding
	// for the exact same third-party identity so duplicate accounts or double invite consumption never occur.
	if existing := c.one("select i.uid,u.role,u.status from identities i join users u on u.id=i.uid where i.provider=$2 and i.subject=$1", sub, label); existing != nil {
		c.rows("delete from challenges where digest=$1 and purpose='oauth-register'", digest(regTok))
		c.set("oauth_reg", "", -1)
		if existing.s("role") != "user" {
			fail(403, "admin_local_only", "管理员不能使用快捷登录，请使用本地账号和密码登录")
		}
		if existing.s("status") == "pending" {
			return M{"status": "pending", "duplicate": true}
		}
		if existing.s("status") != "active" {
			deny()
		}
		return c.login(existing.s("uid"), label)
	}
	a := c.settings("auth")
	status := "active"
	if inviteTok != "" {
		if _, _, ok := c.peekInvite(inviteTok); !ok {
			fail(404, "not_found", "邀请链接无效或已过期")
		}
	} else {
		if !a.b("registration") || !a.b("oauthAutoRegister") || !isProviderAutoRegisterAllowed(provKey, provCfg) {
			fail(403, "unbound", "这个第三方账号还没有绑定到本站账号。已有账号请先登录并在个人设置中绑定；没有账号请使用邀请链接")
		}
		if a.b("approval") {
			status = "pending"
		}
	}
	c.activateDueScheduledPages()
	termsVer, termsEff := c.currentEffectiveTermsInfo()
	if !hasSubmittedTermsVer || submittedTermsVer != termsVer {
		failTermsUpdated(hasSubmittedTermsVer, submittedTermsVer, termsVer, termsEff)
	}
	// Never auto-merge with an existing account sharing the same username (IDP-06 / ACC-12).
	if c.one("select id from users where lower(username)=lower($1)", username) != nil {
		fail(409, "conflict", "该用户名不可用，请更换其他用户名；如已有本站账号请取消后先用本地账号登录，再到个人设置中绑定快捷登录")
	}
	var invQuota *int64
	invEmail := ""
	if inviteTok != "" {
		_, invMeta, ok := c.consumeInvite(inviteTok)
		if !ok {
			fail(409, "conflict", "邀请链接已失效或已被使用")
		}
		invQuota = invMeta.Quota
		invEmail = invMeta.Email
		if invEmail != "" && c.one("select id from users where email<>'' and lower(email)=lower($1)", invEmail) != nil {
			fail(409, "conflict", "该邀请绑定的邮箱已被使用")
		}
	}
	if c.one("delete from challenges where digest=$1 and purpose='oauth-register' and expires>now() returning subject", digest(regTok)) == nil {
		fail(410, "oauth_register_expired", "首次登录注册会话已过期或已完成，请重新发起快捷登录")
	}
	site := c.settings("site")
	termsLang := normalizePageLang(fallback(m.s("termsLang"), m.s("lang")))
	if termsLang == "" && c.r != nil {
		termsLang = parsePageLangFromAccept(c.r.Header.Get("Accept-Language"))
	}
	if termsLang == "" {
		termsLang = fallback(normalizePageLang(site.s("locale")), "zh")
	}
	// Third-party created accounts start without a local password (password="") and only populate
	// users.email (unverified) when an invitation explicitly restricted an exact email (ACC-12).
	uid := id()
	quota := a.n("defaultQuota")
	if invQuota != nil && *invQuota >= 0 {
		quota = *invQuota
	}
	c.rows("insert into users(id,username,display_name,password,email,verified,role,status,quota,accepted_terms_version,accepted_terms_at,accepted_terms_lang) values($1,$2,$3,'',$4,false,'user',$5,$6,$7,now(),$8)",
		uid, username, displayName, invEmail, status, quota, termsVer, termsLang)
	c.rows("insert into identities(provider,subject,uid) values($1,$2,$3)", label, sub, uid)
	c.set("oauth_reg", "", -1)
	c.auditWith("oauth-register", uid, "success", M{
		"provider":     label,
		"invited":      inviteTok != "",
		"status":       status,
		"termsVersion": termsVer,
		"termsLang":    termsLang,
	})
	if status == "pending" {
		c.notifyRole("admin+", fmt.Sprintf("新用户「%s」通过快捷登录提交注册，等待审核", username))
		return M{"status": "pending", "user": sanitizeSelfUser(c.user(uid))}
	}
	c.notify(uid, fmt.Sprintf("欢迎加入，已通过快捷登录（%s）创建账号并完成关联", label))
	return c.login(uid, label)
}

func (c *request) identity(label, sub, bind, inviteTok, nickname string) any {
	return c.identityWithProvider(label, label, sub, bind, inviteTok, nickname)
}

func (c *request) identityWithProvider(providerKey, label, sub, bind, inviteTok, nickname string) any {
	if bind != "" {
		c.recent()
		if existing := c.one("select uid from identities where provider=$2 and subject=$1", sub, label); existing != nil {
			if existing.s("uid") == c.uid {
				return M{"provider": label}
			}
			fail(409, "conflict", "这个第三方账号不能绑定，请换一个")
		}
		if c.one("select subject from identities where uid=$1 and provider=$2", c.uid, label) != nil {
			fail(409, "conflict", "当前账号已绑定同类型快捷登录，请先解绑后再重新绑定")
		}
		c.rows("insert into identities(provider,subject,uid) values($3,$1,$2)", sub, c.uid, label)
		c.audit("bind", label)
		c.notify(c.uid, fmt.Sprintf("已绑定快捷登录方式（%s）", label))
		c.queueAccountSecurityEmail(c.uid, "identity_bound")
		return M{"provider": label}
	}
	x := c.one("select i.uid,u.role,u.status from identities i join users u on u.id=i.uid where i.provider=$2 and i.subject=$1", sub, label)
	if x != nil {
		if x.s("role") != "user" {
			fail(403, "admin_local_only", "管理员不能使用快捷登录，请使用本地账号和密码登录")
		}
		if x.s("status") != "active" {
			deny()
		}
		return c.login(x.s("uid"), label)
	}
	invited := inviteTok != ""
	a := c.settings("auth")
	provCfg := c.settings("providers")
	if invited {
		if _, _, ok := c.peekInvite(inviteTok); !ok {
			fail(404, "not_found", "邀请链接无效或已过期")
		}
	} else if !a.b("registration") || !a.b("oauthAutoRegister") || !isProviderAutoRegisterAllowed(providerKey, provCfg) {
		fail(403, "unbound", "这个第三方账号还没有绑定到本站账号。已有账号请先登录并在个人设置中绑定；没有账号请使用邀请链接")
	}
	cleanNick := sanitizeOAuthNickname(nickname)
	regTok := id()
	regPayload := seal(jsonStr(M{"provider": label, "providerKey": providerKey, "sub": sub, "nickname": cleanNick, "invite": inviteTok}))
	c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'oauth-register',$2,$3,now()+interval '10 minutes')", digest(regTok), label+":"+sub, regPayload)
	c.set("oauth_reg", regTok, 600)
	c.ensureDuePagesActivated(false)
	termsVer, termsEff := c.currentEffectiveTermsInfo()
	out := M{
		"oauthRegister":     true,
		"provider":          label,
		"nickname":          cleanNick,
		"suggestedUsername": suggestOAuthUsername(cleanNick),
		"invited":           invited,
		"approvalRequired":  !invited && a.b("approval"),
		"requireUserTotp":   a.b("requireUserTotp"),
		"termsVersion":      termsVer,
		"termsEffectiveAt":  termsEff,
	}
	if up := c.oauthUpcomingTerms(); up != nil {
		out["upcomingTerms"] = up
	}
	return out
}
