// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/sha256"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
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
func exchangeBytes(r *http.Request) []byte {
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(r)
	if e != nil {
		fail(503, "provider", "授权服务不可用")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		deny()
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, 65537))
	if e != nil || len(b) > 65536 {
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
			return list(c.rows(`select provider,created "createdAt" from identities where uid=$1`, c.uid))
		}
		if c.method == "DELETE" {
			c.recent()
			c.rows("delete from identities where uid=$1 and provider=$2", c.uid, p[1])
			c.detach(c.uid, p[1])
			c.audit("unbind", p[1])
			return nil
		}
		bad()
	}
	if !c.settings("providers").b("enabled") {
		unavailable()
	}
	if v, ok := vendors[p[1]]; ok {
		return c.vendorOAuth(p[1], p[2], v)
	}
	if p[1] != protocol() {
		unavailable()
	}
	base, client := provider()
	callback := publicOrigin() + "/api/v1/auth/" + protocol() + "/callback"
	authURL, tokenURL := base+"/authorize", base+"/token"
	var metadata M
	if protocol() == "oidc" {
		metadata = c.discovery(base)
		authURL = metadata.s("authorization_endpoint")
		tokenURL = metadata.s("token_endpoint")
	}
	key := digest(protocol() + "#" + base + "#" + client)
	if c.method == "POST" && p[2] == "start" {
		bind := ""
		if c.data.b("bind") {
			if c.role != "user" {
				deny()
			}
			c.recent()
			bind = c.sid
		}
		state, verifier := id(), id()
		proof := sha256.Sum256([]byte(verifier))
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'oauth2',$2,$3,now()+interval '5 minutes')", digest(state), bind, seal(key+verifier))
		c.set("oauth", state, 300)
		query := url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {callback}, "state": {state}, "code_challenge": {codec.EncodeToString(proof[:])}, "code_challenge_method": {"S256"}}
		if metadata != nil {
			query.Set("scope", "openid")
			query.Set("nonce", digest(verifier))
		}
		return M{"url": authURL + "?" + query.Encode()}
	}
	if c.method != "GET" || p[2] != "callback" || c.r.Method == "HEAD" {
		bad()
	}
	state := c.q("state")
	if state == "" || state != c.cookie("oauth") || c.q("code") == "" {
		deny()
	}
	x := require(c.one("delete from challenges where digest=$1 and purpose='oauth2' and expires>now() returning subject,payload", digest(state)))
	payload := unseal(x.s("payload"))
	if !strings.HasPrefix(payload, key) {
		deny()
	}
	bind := x.s("subject")
	if bind != "" && (bind != c.sid || c.role != "user") {
		deny()
	}
	c.set("oauth", "", -1)
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {client}, "code": {c.q("code")}, "redirect_uri": {callback}, "code_verifier": {strings.TrimPrefix(payload, key)}}
	req, e := http.NewRequestWithContext(c.r.Context(), "POST", tokenURL, strings.NewReader(form.Encode()))
	must(e)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if secret := os.Getenv("DRIVE_OAUTH_SECRET"); secret != "" {
		req.SetBasicAuth(client, secret)
	}
	result := exchange(req)
	var subject string
	if metadata != nil {
		subject = c.oidcSubject(result.s("id_token"), base, client, digest(strings.TrimPrefix(payload, key)), metadata.s("jwks_uri"))
	} else {
		access, ok := result["access_token"].(string)
		if !ok || access == "" || !strings.EqualFold(result.s("token_type"), "bearer") {
			deny()
		}
		req, e = http.NewRequestWithContext(c.r.Context(), "GET", base+"/userinfo", nil)
		must(e)
		req.Header.Set("Authorization", "Bearer "+access)
		subject, ok = exchange(req)[fallback(os.Getenv("DRIVE_OAUTH_SUB"), "sub")].(string)
		if !ok || subject == "" {
			deny()
		}
	}
	return c.identity(protocol(), digest(key+subject), bind)
}
func (c *request) identity(label, sub, bind string) any {
	if bind != "" {
		c.recent()
		c.rows("insert into identities(provider,subject,uid) values($3,$1,$2)", sub, c.uid, label)
		c.audit("bind", label)
		return M{"provider": label}
	}
	x := c.one("select i.uid from identities i join users u on u.id=i.uid where i.provider=$2 and i.subject=$1 and u.role='user'", sub, label)
	if x == nil {
		fail(403, "unbound", "请先使用本地账号登录并绑定")
	}
	return c.login(x.s("uid"), label)
}
