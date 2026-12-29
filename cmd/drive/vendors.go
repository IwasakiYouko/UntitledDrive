// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

type vendor struct{ Base, Client, Secret, Team, KeyID, PrivateKey, PublicKey, Group string }

var vendors = map[string]vendor{}
var vendorLabels = map[string]string{"wechat": "微信扫码", "wechat-in": "微信", "qq": "QQ", "alipay": "支付宝", "apple": "Apple"}

func loadVendors() {
	if file := os.Getenv("DRIVE_VENDORS"); file != "" {
		configFile(file, &vendors)
	}
	for k, v := range vendors {
		u, e := url.Parse(v.Base)
		if e != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Scheme != "https" || v.Base != "https://"+u.Host || vendorLabels[k] == "" || v.Client == "" {
			bad()
		}
		switch k {
		case "apple":
			if v.PrivateKey == "" || v.Team == "" || v.KeyID == "" {
				bad()
			}
		case "alipay":
			if v.PrivateKey == "" || v.PublicKey == "" {
				bad()
			}
		default:
			if v.Secret == "" {
				bad()
			}
		}
	}
}
func providerCatalog(globalEnabled bool) []M {
	proto := protocol()
	genericConfigured := oauthConfigured()
	items := []M{
		{
			"id":                 proto,
			"name":               strings.ToUpper(proto),
			"group":              "generic",
			"configured":         genericConfigured,
			"enabled":            globalEnabled && genericConfigured,
			"configSource":       "DRIVE_OAUTH_BASE",
			"callbackPath":       "/api/v1/auth/" + proto + "/callback",
			"environments":       []string{"desktop", "mobile", "wechat_in"},
			"verificationStatus": "unverified",
			"externalApproved":   false,
			"loopbackOnly":       true,
			"qualificationNote":  "loopback_test_only",
		},
	}
	specs := []struct {
		id    string
		group string
		envs  []string
		qual  string
	}{
		{"wechat", "domestic", []string{"desktop"}, "external_qualification_required"},
		{"wechat-in", "domestic", []string{"wechat_in"}, "external_qualification_required"},
		{"qq", "domestic", []string{"desktop", "mobile", "wechat_in"}, "external_qualification_required"},
		{"alipay", "domestic", []string{"desktop", "mobile", "wechat_in"}, "external_qualification_required"},
		{"apple", "international", []string{"desktop", "mobile", "wechat_in"}, "apple_app_store_prerequisite"},
	}
	for _, sp := range specs {
		v, ok := vendors[sp.id]
		entry := M{
			"id":                 sp.id,
			"name":               vendorLabels[sp.id],
			"group":              sp.group,
			"configured":         ok,
			"enabled":            globalEnabled && ok,
			"configSource":       "DRIVE_VENDORS",
			"callbackPath":       "/api/v1/auth/" + sp.id + "/callback",
			"environments":       sp.envs,
			"verificationStatus": "unverified",
			"externalApproved":   false,
			"loopbackOnly":       true,
			"qualificationNote":  sp.qual,
		}
		if sp.id == "wechat" || sp.id == "wechat-in" {
			entry["wechatUnionConfigured"] = ok && v.Group != ""
		}
		items = append(items, entry)
	}
	return items
}
func isMobileUA(agent string) bool {
	ua := strings.ToLower(agent)
	if ua == "" {
		return false
	}
	return strings.Contains(ua, "iphone") ||
		strings.Contains(ua, "ipod") ||
		strings.Contains(ua, "windows phone") ||
		strings.Contains(ua, "mobile") ||
		(strings.Contains(ua, "android") && !strings.Contains(ua, "tablet"))
}
func isAppleDeviceUA(agent string) bool {
	ua := strings.ToLower(agent)
	return strings.Contains(ua, "iphone") ||
		strings.Contains(ua, "ipad") ||
		strings.Contains(ua, "ipod") ||
		strings.Contains(ua, "macintosh") ||
		strings.Contains(ua, "mac os x")
}
func providerOptions(agent string) []M {
	rows := []M{}
	if oauthConfigured() {
		rows = append(rows, M{"id": protocol(), "name": strings.ToUpper(protocol())})
	}
	wechat := strings.Contains(strings.ToLower(agent), "micromessenger")
	mobile := !wechat && isMobileUA(agent)
	for _, k := range []string{"wechat", "wechat-in", "qq", "alipay", "apple"} {
		if _, ok := vendors[k]; !ok || k == "wechat" && (wechat || mobile) || k == "wechat-in" && !wechat {
			continue
		}
		rows = append(rows, M{"id": k, "name": vendorLabels[k]})
	}
	if isAppleDeviceUA(agent) && len(rows) > 1 {
		for i, r := range rows {
			if r.s("id") == "apple" && i > 0 {
				appleRow := rows[i]
				copy(rows[1:i+1], rows[0:i])
				rows[0] = appleRow
				break
			}
		}
	}
	return rows
}
func (v vendor) authorize(k, redirect, state, nonce string) string {
	q := url.Values{"state": {state}, "redirect_uri": {redirect}, "response_type": {"code"}, "client_id": {v.Client}}
	switch k {
	case "wechat", "wechat-in":
		q.Del("client_id")
		q.Set("appid", v.Client)
		if k == "wechat" {
			q.Set("scope", "snsapi_login")
			return v.Base + "/connect/qrconnect?" + q.Encode() + "#wechat_redirect"
		}
		q.Set("scope", "snsapi_userinfo")
		return v.Base + "/connect/oauth2/authorize?" + q.Encode() + "#wechat_redirect"
	case "qq":
		return v.Base + "/oauth2.0/authorize?" + q.Encode()
	case "alipay":
		q.Del("client_id")
		q.Del("response_type")
		q.Set("app_id", v.Client)
		q.Set("scope", "auth_base")
		return v.Base + "/oauth2/publicAppAuthorize.htm?" + q.Encode()
	case "apple":
		q.Set("nonce", nonce)
		q.Set("response_mode", "form_post")
		return v.Base + "/auth/authorize?" + q.Encode()
	}
	bad()
	return ""
}
func privateKey(s string) any {
	b, _ := pem.Decode([]byte(s))
	if b == nil {
		bad()
	}
	k, e := x509.ParsePKCS8PrivateKey(b.Bytes)
	must(e)
	return k
}
func (v vendor) appleSecret() string {
	k, ok := privateKey(v.PrivateKey).(*ecdsa.PrivateKey)
	if !ok || k.Curve.Params().Name != "P-256" {
		bad()
	}
	now := time.Now().Unix()
	part := func(m M) string { return codec.EncodeToString([]byte(jsonStr(m))) }
	head := part(M{"alg": "ES256", "kid": v.KeyID}) + "." + part(M{"iss": v.Team, "sub": v.Client, "aud": "https://appleid.apple.com", "iat": now, "exp": now + 300})
	h := sha256.Sum256([]byte(head))
	r, s, e := ecdsa.Sign(rand.Reader, k, h[:])
	must(e)
	return head + "." + codec.EncodeToString(append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...))
}
func (v vendor) aliForm(code string) url.Values {
	q := url.Values{"app_id": {v.Client}, "method": {"alipay.system.oauth.token"}, "format": {"json"}, "charset": {"utf-8"}, "sign_type": {"RSA2"}, "version": {"1.0"}, "grant_type": {"authorization_code"}, "code": {code}, "timestamp": {time.Now().In(time.FixedZone("CST", 28800)).Format("2006-01-02 15:04:05")}}
	var fields []string
	for k := range q {
		fields = append(fields, k+"="+q.Get(k))
	}
	sort.Strings(fields)
	key, ok := privateKey(v.PrivateKey).(*rsa.PrivateKey)
	if !ok || key.N.BitLen() < 2048 {
		bad()
	}
	h := sha256.Sum256([]byte(strings.Join(fields, "&")))
	sig, e := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, h[:])
	must(e)
	q.Set("sign", base64.StdEncoding.EncodeToString(sig))
	return q
}
func (v vendor) aliSubject(body []byte) string {
	var result struct {
		Response json.RawMessage `json:"alipay_system_oauth_token_response"`
		Sign     string          `json:"sign"`
	}
	if json.Unmarshal(body, &result) != nil || len(result.Response) == 0 {
		deny()
	}
	block, _ := pem.Decode([]byte(v.PublicKey))
	if block == nil {
		bad()
	}
	raw, e := x509.ParsePKIXPublicKey(block.Bytes)
	must(e)
	key, ok := raw.(*rsa.PublicKey)
	if !ok || key.N.BitLen() < 2048 {
		bad()
	}
	sig, e := base64.StdEncoding.DecodeString(result.Sign)
	h := sha256.Sum256(result.Response)
	if e != nil || rsa.VerifyPKCS1v15(key, crypto.SHA256, h[:], sig) != nil {
		deny()
	}
	x := M(decode(result.Response).(map[string]any))
	if x.s("access_token") == "" {
		deny()
	}
	if x.s("open_id") != "" {
		return "open:" + x.s("open_id")
	}
	if x.s("user_id") == "" {
		deny()
	}
	return "user:" + x.s("user_id")
}
func (c *request) vendorSubject(v vendor, k, code, redirect, nonce string) (string, string) {
	req := func(route string, q url.Values, post bool) *http.Request {
		var body io.Reader
		method := "GET"
		if post {
			method = "POST"
			body = strings.NewReader(q.Encode())
		} else {
			route += "?" + q.Encode()
		}
		r, e := http.NewRequestWithContext(c.r.Context(), method, v.Base+route, body)
		if e != nil {
			bad()
		}
		if post {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		return r
	}
	base := url.Values{"code": {code}, "grant_type": {"authorization_code"}, "client_id": {v.Client}, "redirect_uri": {redirect}}
	switch k {
	case "apple":
		base.Set("client_secret", v.appleSecret())
		m := exchange(req("/auth/token", base, true))
		return k, c.oidcSubject(m.s("id_token"), "https://appleid.apple.com", v.Client, nonce, v.Base+"/auth/keys")
	case "wechat", "wechat-in":
		m := exchange(req("/sns/oauth2/access_token", url.Values{"appid": {v.Client}, "secret": {v.Secret}, "code": {code}, "grant_type": {"authorization_code"}}, false))
		if m.s("access_token") == "" || m.s("openid") == "" || m.has("errcode") {
			deny()
		}
		if m.s("unionid") != "" && v.Group != "" {
			return "wechat-union", digest(v.Group) + m.s("unionid")
		}
		return k, m.s("openid")
	case "qq":
		base.Set("client_secret", v.Secret)
		base.Set("fmt", "json")
		m := exchange(req("/oauth2.0/token", base, false))
		if m.s("access_token") == "" {
			deny()
		}
		who := exchange(req("/oauth2.0/me", url.Values{"access_token": {m.s("access_token")}, "fmt": {"json"}}, false))
		if who.s("client_id") != v.Client || who.s("openid") == "" {
			deny()
		}
		return k, who.s("openid")
	case "alipay":
		return k, v.aliSubject(exchangeBytes(req("/gateway.do", v.aliForm(code), true)))
	}
	deny()
	return "", ""
}
func (c *request) vendorOAuth(k, op string, v vendor) any {
	redirect := publicOrigin() + "/api/v1/auth/" + k + "/callback"
	scope := digest(k + "#" + v.Base + "#" + v.Client)
	if op == "start" && c.method == "POST" {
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
		state, nonce := id(), id()
		retTo := sanitizeInternalReturnPath(c.data.s("returnTo"), false)
		statePayload := seal(jsonStr(M{"nonce": nonce, "invite": inviteTok, "returnTo": retTo}))
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,$2,$3,$4,now()+interval '5 minutes')", digest(state), scope, bind, statePayload)
		c.set("oauth", state, 300)
		return M{"url": v.authorize(k, redirect, state, nonce)}
	}
	if op != "callback" || !(c.r.Method == "GET" && k != "apple" || c.r.Method == "POST" && k == "apple") {
		bad()
	}
	state, code := c.r.FormValue("state"), c.r.FormValue("code")
	if k == "alipay" {
		code = c.q("auth_code")
	}
	if state == "" || code == "" || c.cookie("oauth") != state {
		deny()
	}
	x := require(c.one("delete from challenges where digest=$1 and purpose=$2 and expires>now() returning subject,payload", digest(state), scope))
	bind := x.s("subject")
	if bind != "" && (bind != c.sid || c.role != "user") {
		deny()
	}
	c.set("oauth", "", -1)
	nonce := x.s("payload")
	inviteTok := ""
	retTo := ""
	if raw := unseal(x.s("payload")); strings.HasPrefix(raw, "{") {
		if pm, ok := decode([]byte(raw)).(map[string]any); ok {
			nonce = M(pm).s("nonce")
			inviteTok = M(pm).s("invite")
			retTo = sanitizeInternalReturnPath(M(pm).s("returnTo"), false)
		}
	}
	label, subject := c.vendorSubject(v, k, code, redirect, nonce)
	if label == "wechat-union" {
		scope = "wechat-union"
	}
	out := c.identity(label, digest(scope+subject), bind, inviteTok, "")
	if retTo != "" {
		if om, ok := out.(M); ok && !om.b("oauthRegister") && om.s("provider") == "" {
			om["returnTo"] = retTo
		}
	}
	return out
}

// A notification has its own signature, audience and replay check.
// It never authenticates the request as the owner of the linked account.
func (c *request) appleEvent(v vendor) any {
	limit("apple-event", 20)
	claims := c.verifiedClaims(c.data.s("payload"), v.Base+"/auth/keys")
	now := time.Now().Unix()
	if claims["iss"] != "https://appleid.apple.com" || claims["aud"] != v.Client || claims.s("jti") == "" || claims.n("iat") > now+300 || claims.n("iat") < now-86400 || claims.has("exp") && claims.n("exp") <= now {
		deny()
	}
	var event M
	if json.Unmarshal([]byte(claims.s("events")), &event) != nil || event.s("sub") == "" {
		deny()
	}
	if c.one("insert into identity_events(event) values($1) on conflict do nothing returning event", digest(claims.s("jti"))) == nil {
		return nil
	}
	switch event.s("type") {
	case "consent-revoked", "account-delete":
		sub := digest(digest("apple#"+v.Base+"#"+v.Client) + event.s("sub"))
		user := c.one("delete from identities where provider='apple' and subject=$1 returning uid", sub)
		if user != nil {
			c.detach(user.s("uid"), "apple")
			c.notify(user.s("uid"), "Apple 授权已撤销，请用本地账号登录。")
			c.audit("apple-revoked", user.s("uid"))
		}
	}
	return nil
}
func (c *request) detach(uid, provider string) {
	c.rows("delete from sessions where uid=$1 and method=$2", uid, provider)
	c.rows("delete from challenges where subject=$1 and purpose='totp' and payload=$2", uid, provider)
	c.queueEvictUserMethod(uid, provider, "session_revoked")
}
