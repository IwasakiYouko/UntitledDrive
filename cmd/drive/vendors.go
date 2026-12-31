// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type vendor struct{ Base, Client, Secret, Team, KeyID, PrivateKey, PublicKey, Group, Tenant string }

type externalIdentity struct {
	Label         string
	Subject       string
	Nickname      string
	Email         string
	EmailVerified bool
	TenantID      string
}

type providerSpec struct {
	ID                   string
	Name                 string
	Group                string
	DefaultRegion        string
	DefaultOrder         int64
	ConfigSource         string
	Envs                 []string
	QualificationNote    string
	SupportsEmailDomains bool
}

var vendors = map[string]vendor{}
var vendorLabels = map[string]string{
	"google":    "Google",
	"microsoft": "Microsoft",
	"github":    "GitHub",
	"wechat":    "微信扫码",
	"wechat-in": "微信",
	"qq":        "QQ",
	"alipay":    "支付宝",
	"apple":     "Apple",
}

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
		case "microsoft":
			if v.Secret == "" || (v.Tenant != "" && !msTenantPattern.MatchString(v.Tenant)) {
				bad()
			}
		default:
			if v.Secret == "" {
				bad()
			}
		}
	}
}

func allProviderSpecs() []providerSpec {
	proto := protocol()
	return []providerSpec{
		{
			ID:                   proto,
			Name:                 strings.ToUpper(proto),
			Group:                "generic",
			DefaultRegion:        "all",
			DefaultOrder:         10,
			ConfigSource:         "DRIVE_OAUTH_BASE",
			Envs:                 []string{"desktop", "mobile", "wechat_in"},
			QualificationNote:    "loopback_test_only",
			SupportsEmailDomains: true,
		},
		{
			ID:                   "google",
			Name:                 vendorLabels["google"],
			Group:                "international",
			DefaultRegion:        "international",
			DefaultOrder:         20,
			ConfigSource:         "DRIVE_VENDORS",
			Envs:                 []string{"desktop", "mobile", "wechat_in"},
			QualificationNote:    "google_oauth_verification",
			SupportsEmailDomains: true,
		},
		{
			ID:                   "microsoft",
			Name:                 vendorLabels["microsoft"],
			Group:                "international",
			DefaultRegion:        "international",
			DefaultOrder:         30,
			ConfigSource:         "DRIVE_VENDORS",
			Envs:                 []string{"desktop", "mobile", "wechat_in"},
			QualificationNote:    "external_qualification_required",
			SupportsEmailDomains: true,
		},
		{
			ID:                   "github",
			Name:                 vendorLabels["github"],
			Group:                "international",
			DefaultRegion:        "international",
			DefaultOrder:         40,
			ConfigSource:         "DRIVE_VENDORS",
			Envs:                 []string{"desktop", "mobile", "wechat_in"},
			QualificationNote:    "external_qualification_required",
			SupportsEmailDomains: true,
		},
		{
			ID:                   "apple",
			Name:                 vendorLabels["apple"],
			Group:                "international",
			DefaultRegion:        "international",
			DefaultOrder:         50,
			ConfigSource:         "DRIVE_VENDORS",
			Envs:                 []string{"desktop", "mobile", "wechat_in"},
			QualificationNote:    "apple_app_store_prerequisite",
			SupportsEmailDomains: false,
		},
		{
			ID:                   "wechat",
			Name:                 vendorLabels["wechat"],
			Group:                "domestic",
			DefaultRegion:        "domestic",
			DefaultOrder:         60,
			ConfigSource:         "DRIVE_VENDORS",
			Envs:                 []string{"desktop"},
			QualificationNote:    "external_qualification_required",
			SupportsEmailDomains: false,
		},
		{
			ID:                   "wechat-in",
			Name:                 vendorLabels["wechat-in"],
			Group:                "domestic",
			DefaultRegion:        "domestic",
			DefaultOrder:         70,
			ConfigSource:         "DRIVE_VENDORS",
			Envs:                 []string{"wechat_in"},
			QualificationNote:    "external_qualification_required",
			SupportsEmailDomains: false,
		},
		{
			ID:                   "qq",
			Name:                 vendorLabels["qq"],
			Group:                "domestic",
			DefaultRegion:        "domestic",
			DefaultOrder:         80,
			ConfigSource:         "DRIVE_VENDORS",
			Envs:                 []string{"desktop", "mobile", "wechat_in"},
			QualificationNote:    "external_qualification_required",
			SupportsEmailDomains: false,
		},
		{
			ID:                   "alipay",
			Name:                 vendorLabels["alipay"],
			Group:                "domestic",
			DefaultRegion:        "domestic",
			DefaultOrder:         90,
			ConfigSource:         "DRIVE_VENDORS",
			Envs:                 []string{"desktop", "mobile", "wechat_in"},
			QualificationNote:    "external_qualification_required",
			SupportsEmailDomains: false,
		},
	}
}

func findProviderSpec(pid string) (providerSpec, bool) {
	for _, sp := range allProviderSpecs() {
		if sp.ID == pid {
			return sp, true
		}
	}
	if pid == "oauth2" || pid == "oidc" {
		return providerSpec{
			ID:                   pid,
			Name:                 strings.ToUpper(pid),
			Group:                "generic",
			DefaultRegion:        "all",
			DefaultOrder:         10,
			ConfigSource:         "DRIVE_OAUTH_BASE",
			Envs:                 []string{"desktop", "mobile", "wechat_in"},
			QualificationNote:    "loopback_test_only",
			SupportsEmailDomains: true,
		}, true
	}
	return providerSpec{}, false
}

func isProviderServerConfigured(pid string) bool {
	if pid == protocol() {
		return oauthConfigured()
	}
	_, ok := vendors[pid]
	return ok
}

func hasAnyConfiguredProvider() bool {
	return oauthConfigured() || len(vendors) > 0
}

func providerConfigFingerprint(pid string) string {
	if pid == protocol() {
		if !oauthConfigured() {
			return ""
		}
		return digest(fmt.Sprintf("%s#%s#%s#%t#%s", pid, os.Getenv("DRIVE_OAUTH_BASE"), os.Getenv("DRIVE_OAUTH_CLIENT"), os.Getenv("DRIVE_OAUTH_SECRET") != "", os.Getenv("DRIVE_OAUTH_SUB")))
	}
	v, ok := vendors[pid]
	if !ok {
		return ""
	}
	return digest(fmt.Sprintf("%s#%s#%s#%s#%s#%s#%t#%t#%t", pid, v.Base, v.Client, v.Team, v.KeyID, v.Tenant, v.Secret != "", v.PrivateKey != "", v.PublicKey != "") + "#" + v.Group)
}

func providerItemsMap(cfg M) (map[string]M, bool) {
	if cfg == nil {
		return nil, false
	}
	raw, exists := cfg["items"]
	if !exists || raw == nil {
		return nil, false
	}
	var m map[string]any
	switch x := raw.(type) {
	case map[string]any:
		m = x
	case M:
		m = map[string]any(x)
	default:
		return nil, false
	}
	out := make(map[string]M, len(m))
	for k, val := range m {
		if vm, ok := val.(map[string]any); ok {
			out[k] = M(vm)
		} else if vm, ok := val.(M); ok {
			out[k] = vm
		}
	}
	return out, true
}

func cloneProviderItems(src map[string]M) M {
	out := M{}
	for k, item := range src {
		cp := M{}
		for ik, iv := range item {
			cp[ik] = iv
		}
		out[k] = cp
	}
	return out
}

func isProviderEffectivelyEnabled(pid string, cfg M) bool {
	if !cfg.b("enabled") {
		return false
	}
	if pid == "wechat-union" {
		return isProviderEffectivelyEnabled("wechat", cfg) || isProviderEffectivelyEnabled("wechat-in", cfg)
	}
	if !isProviderServerConfigured(pid) {
		return false
	}
	items, hasItems := providerItemsMap(cfg)
	if !hasItems {
		return true
	}
	item, ok := items[pid]
	return ok && item.b("enabled")
}

func isProviderAutoRegisterAllowed(pid string, cfg M) bool {
	if pid == "wechat-union" {
		return isProviderAutoRegisterAllowed("wechat", cfg) || isProviderAutoRegisterAllowed("wechat-in", cfg)
	}
	items, hasItems := providerItemsMap(cfg)
	if !hasItems {
		return true
	}
	item, ok := items[pid]
	return ok && item.b("allowRegister")
}

func providerEmailDomainWhitelist(pid string, cfg M) []string {
	items, hasItems := providerItemsMap(cfg)
	if !hasItems {
		return nil
	}
	item, ok := items[pid]
	if !ok {
		return nil
	}
	return extractAllowedEmailDomains(item)
}

func emailMatchesProviderDomains(email string, domains []string) bool {
	if len(domains) == 0 {
		return true
	}
	at := strings.LastIndex(email, "@")
	if at < 0 || at == len(email)-1 {
		return false
	}
	dom := strings.ToLower(strings.TrimSpace(email[at+1:]))
	for _, d := range domains {
		if dom == d {
			return true
		}
	}
	return false
}

func providerDisplayName(pid string, cfg M) string {
	sp, ok := findProviderSpec(pid)
	defName := pid
	if ok {
		defName = sp.Name
	}
	if items, hasItems := providerItemsMap(cfg); hasItems {
		if item, exists := items[pid]; exists {
			if custom := strings.TrimSpace(item.s("displayName")); custom != "" {
				return custom
			}
		}
	}
	return defName
}

func providerSortOrder(pid string, cfg M) int64 {
	sp, ok := findProviderSpec(pid)
	defOrder := int64(500)
	if ok {
		defOrder = sp.DefaultOrder
	}
	if items, hasItems := providerItemsMap(cfg); hasItems {
		if item, exists := items[pid]; exists && item.has("order") {
			return item.n("order")
		}
	}
	return defOrder
}

func providerRegion(pid string, cfg M) string {
	sp, ok := findProviderSpec(pid)
	defReg := "all"
	if ok {
		defReg = sp.DefaultRegion
	}
	if items, hasItems := providerItemsMap(cfg); hasItems {
		if item, exists := items[pid]; exists {
			switch item.s("region") {
			case "domestic", "international", "all":
				return item.s("region")
			}
		}
	}
	return defReg
}

func providerCatalog(globalEnabled bool) []M {
	return providerCatalogWithSettings(M{"enabled": globalEnabled}, nil)
}

func providerCatalogWithSettings(cfg M, testRecords map[string]M) []M {
	globalEnabled := cfg.b("enabled")
	itemsMap, hasItems := providerItemsMap(cfg)
	specs := allProviderSpecs()
	out := make([]M, 0, len(specs))
	for _, sp := range specs {
		configured := isProviderServerConfigured(sp.ID)
		provEnabled := false
		if hasItems {
			if it, ok := itemsMap[sp.ID]; ok {
				provEnabled = it.b("enabled")
			}
		} else {
			provEnabled = globalEnabled && configured
		}
		allowReg := false
		if hasItems {
			if it, ok := itemsMap[sp.ID]; ok {
				allowReg = it.b("allowRegister")
			}
		}
		domains := providerEmailDomainWhitelist(sp.ID, cfg)
		if domains == nil {
			domains = []string{}
		}
		fp := providerConfigFingerprint(sp.ID)
		testPassed := false
		testedAt := ""
		var lastTestPreview M
		if configured && testRecords != nil {
			if rec, ok := testRecords[sp.ID]; ok && rec.s("configDigest") == fp && fp != "" {
				testPassed = true
				testedAt = rec.s("testedAt")
				lastTestPreview = M{
					"provider":       rec.s("provider"),
					"subjectPreview": rec.s("subjectPreview"),
					"nickname":       rec.s("nickname"),
					"emailMasked":    rec.s("emailMasked"),
					"emailVerified":  rec.b("emailVerified"),
				}
				if tid := rec.s("tenantId"); tid != "" {
					lastTestPreview["tenantId"] = tid
				}
			}
		}
		entry := M{
			"id":                   sp.ID,
			"name":                 sp.Name,
			"displayName":          providerDisplayName(sp.ID, cfg),
			"group":                sp.Group,
			"region":               providerRegion(sp.ID, cfg),
			"order":                providerSortOrder(sp.ID, cfg),
			"configured":           configured,
			"providerEnabled":      provEnabled,
			"enabled":              globalEnabled && configured && provEnabled,
			"allowRegister":        allowReg,
			"supportsEmailDomains": sp.SupportsEmailDomains,
			"emailDomains":         domains,
			"configSource":         sp.ConfigSource,
			"callbackPath":         "/api/v1/auth/" + sp.ID + "/callback",
			"environments":         sp.Envs,
			"verificationStatus":   "unverified",
			"externalApproved":     false,
			"loopbackOnly":         true,
			"qualificationNote":    sp.QualificationNote,
			"testPassed":           testPassed,
			"testedAt":             testedAt,
		}
		if lastTestPreview != nil {
			entry["lastTestPreview"] = lastTestPreview
		}
		if sp.ID == "wechat" || sp.ID == "wechat-in" {
			v, ok := vendors[sp.ID]
			entry["wechatUnionConfigured"] = ok && v.Group != ""
		}
		out = append(out, entry)
	}
	return out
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
	for _, k := range []string{"wechat", "wechat-in", "qq", "alipay", "apple", "google", "microsoft", "github"} {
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

func providerOptionsWithSettings(agent string, cfg M) []M {
	if !cfg.b("enabled") {
		return []M{}
	}
	wechat := strings.Contains(strings.ToLower(agent), "micromessenger")
	mobile := !wechat && isMobileUA(agent)
	type sortableOpt struct {
		row          M
		order        int64
		defaultOrder int64
	}
	specs := allProviderSpecs()
	collected := make([]sortableOpt, 0, len(specs))
	for _, sp := range specs {
		if !isProviderEffectivelyEnabled(sp.ID, cfg) {
			continue
		}
		if sp.ID == "wechat" && (wechat || mobile) {
			continue
		}
		if sp.ID == "wechat-in" && !wechat {
			continue
		}
		collected = append(collected, sortableOpt{
			row: M{
				"id":            sp.ID,
				"name":          sp.Name,
				"displayName":   providerDisplayName(sp.ID, cfg),
				"region":        providerRegion(sp.ID, cfg),
				"order":         providerSortOrder(sp.ID, cfg),
				"allowRegister": isProviderAutoRegisterAllowed(sp.ID, cfg),
			},
			order:        providerSortOrder(sp.ID, cfg),
			defaultOrder: sp.DefaultOrder,
		})
	}
	sort.SliceStable(collected, func(i, j int) bool {
		if collected[i].order != collected[j].order {
			return collected[i].order < collected[j].order
		}
		return collected[i].defaultOrder < collected[j].defaultOrder
	})
	rows := make([]M, 0, len(collected))
	for _, item := range collected {
		rows = append(rows, item.row)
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

func anyProviderAllowsPublicRegister(cfg M, opts []M) bool {
	if !cfg.b("enabled") {
		return false
	}
	if _, hasItems := providerItemsMap(cfg); !hasItems {
		return true
	}
	for _, o := range opts {
		if o.b("allowRegister") {
			return true
		}
	}
	return false
}

func enabledProvidersForPrivacy(cfg M) ([]string, []M) {
	ids := []string{}
	items := []M{}
	if !cfg.b("enabled") {
		return ids, items
	}
	type sortablePriv struct {
		sp           providerSpec
		order        int64
		defaultOrder int64
	}
	specs := allProviderSpecs()
	collected := make([]sortablePriv, 0, len(specs))
	seen := map[string]bool{}
	for _, sp := range specs {
		if seen[sp.ID] || !isProviderEffectivelyEnabled(sp.ID, cfg) {
			continue
		}
		seen[sp.ID] = true
		collected = append(collected, sortablePriv{
			sp:           sp,
			order:        providerSortOrder(sp.ID, cfg),
			defaultOrder: sp.DefaultOrder,
		})
	}
	sort.SliceStable(collected, func(i, j int) bool {
		if collected[i].order != collected[j].order {
			return collected[i].order < collected[j].order
		}
		return collected[i].defaultOrder < collected[j].defaultOrder
	})
	for _, entry := range collected {
		ids = append(ids, entry.sp.ID)
		items = append(items, M{
			"id":          entry.sp.ID,
			"name":        entry.sp.Name,
			"displayName": providerDisplayName(entry.sp.ID, cfg),
		})
	}
	return ids, items
}

func enabledProviderIDsForPrivacy(cfg M) []string {
	ids, _ := enabledProvidersForPrivacy(cfg)
	return ids
}

func (v vendor) authorize(k, redirect, state, nonce string) string {
	q := url.Values{"state": {state}, "redirect_uri": {redirect}, "response_type": {"code"}, "client_id": {v.Client}}
	switch k {
	case "google":
		q.Set("scope", "openid profile email")
		q.Set("nonce", nonce)
		return v.Base + "/o/oauth2/v2/auth?" + q.Encode()
	case "microsoft":
		q.Set("scope", "openid profile email")
		q.Set("nonce", nonce)
		return v.Base + "/oauth2/v2.0/authorize?" + q.Encode()
	case "github":
		q.Set("scope", "read:user user:email")
		return v.Base + "/login/oauth/authorize?" + q.Encode()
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

func (c *request) buildVendorAuthURL(k string, v vendor, redirect, state, verifier, nonce string) string {
	proof := sha256.Sum256([]byte(verifier))
	challenge := codec.EncodeToString(proof[:])
	switch k {
	case "google":
		meta := c.discovery(v.Base)
		q := url.Values{
			"response_type":         {"code"},
			"client_id":             {v.Client},
			"redirect_uri":          {redirect},
			"state":                 {state},
			"scope":                 {"openid profile email"},
			"nonce":                 {nonce},
			"code_challenge":        {challenge},
			"code_challenge_method": {"S256"},
		}
		return meta.s("authorization_endpoint") + "?" + q.Encode()
	case "microsoft":
		meta := c.discoveryMicrosoft(v.Base)
		q := url.Values{
			"response_type":         {"code"},
			"client_id":             {v.Client},
			"redirect_uri":          {redirect},
			"state":                 {state},
			"scope":                 {"openid profile email"},
			"nonce":                 {nonce},
			"code_challenge":        {challenge},
			"code_challenge_method": {"S256"},
		}
		return meta.s("authorization_endpoint") + "?" + q.Encode()
	case "github":
		q := url.Values{
			"client_id":             {v.Client},
			"redirect_uri":          {redirect},
			"state":                 {state},
			"scope":                 {"read:user user:email"},
			"code_challenge":        {challenge},
			"code_challenge_method": {"S256"},
		}
		return v.Base + "/login/oauth/authorize?" + q.Encode()
	default:
		return v.authorize(k, redirect, state, nonce)
	}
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
func parseGitHubNumericID(raw any) (int64, bool) {
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 1 || math.Trunc(v) != v || v > 9007199254740991 {
			return 0, false
		}
		return int64(v), true
	case int64:
		if v < 1 {
			return 0, false
		}
		return v, true
	case json.Number:
		n, err := v.Int64()
		return n, err == nil && n >= 1
	case string:
		s := strings.TrimSpace(v)
		if s == "" || len(s) > 19 || s[0] == '0' {
			return 0, false
		}
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return 0, false
			}
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil && n >= 1
	default:
		return 0, false
	}
}

func fetchGitHubPrimaryVerifiedEmail(ctx context.Context, base, access string) string {
	r, err := http.NewRequestWithContext(ctx, "GET", base+"/user/emails", nil)
	if err != nil {
		return ""
	}
	r.Header.Set("Authorization", "Bearer "+access)
	r.Header.Set("Accept", "application/vnd.github+json")
	transport := &http.Transport{DisableKeepAlives: true}
	if oauthTransportFunc != nil {
		transport = oauthTransportFunc()
	}
	client := http.Client{
		Timeout:   5 * time.Second,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Do(r)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(b) > 65536 {
		return ""
	}
	var list []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if json.Unmarshal(b, &list) != nil {
		return ""
	}
	for _, entry := range list {
		if entry.Primary && entry.Verified {
			em := strings.ToLower(strings.TrimSpace(entry.Email))
			if validEmailFormat(em) {
				return em
			}
		}
	}
	return ""
}

func (c *request) vendorIdentity(v vendor, k, code, redirect, verifier, nonce string) externalIdentity {
	req := func(route string, q url.Values, post bool, headers map[string]string) *http.Request {
		var body io.Reader
		method := "GET"
		if post {
			method = "POST"
			body = strings.NewReader(q.Encode())
		} else if len(q) > 0 {
			route += "?" + q.Encode()
		}
		targetURL := route
		if !strings.HasPrefix(targetURL, "https://") && !strings.HasPrefix(targetURL, "http://") {
			targetURL = v.Base + route
		}
		r, e := http.NewRequestWithContext(c.r.Context(), method, targetURL, body)
		if e != nil {
			bad()
		}
		if post {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for hk, hv := range headers {
			r.Header.Set(hk, hv)
		}
		return r
	}
	base := url.Values{"code": {code}, "grant_type": {"authorization_code"}, "client_id": {v.Client}, "redirect_uri": {redirect}}
	switch k {
	case "google":
		meta := c.discovery(v.Base)
		base.Set("client_secret", v.Secret)
		if verifier != "" {
			base.Set("code_verifier", verifier)
		}
		m := exchange(req(meta.s("token_endpoint"), base, true, nil))
		checkOAuthResponseError(m.s("error"))
		res := c.verifyOIDCClaims(m.s("id_token"), meta.s("issuer"), v.Client, nonce, meta.s("jwks_uri"), false, "")
		return externalIdentity{
			Label:         "google",
			Subject:       res.Subject,
			Nickname:      res.Nickname,
			Email:         res.Email,
			EmailVerified: res.EmailVerified,
		}
	case "microsoft":
		meta := c.discoveryMicrosoft(v.Base)
		base.Set("client_secret", v.Secret)
		if verifier != "" {
			base.Set("code_verifier", verifier)
		}
		m := exchange(req(meta.s("token_endpoint"), base, true, nil))
		checkOAuthResponseError(m.s("error"))
		res := c.verifyOIDCClaims(m.s("id_token"), meta.s("issuer"), v.Client, nonce, meta.s("jwks_uri"), true, v.Tenant)
		return externalIdentity{
			Label:         "microsoft",
			Subject:       res.Subject,
			Nickname:      res.Nickname,
			Email:         res.Email,
			EmailVerified: res.EmailVerified,
			TenantID:      res.TenantID,
		}
	case "github":
		base.Set("client_secret", v.Secret)
		if verifier != "" {
			base.Set("code_verifier", verifier)
		}
		m := exchange(req("/login/oauth/access_token", base, true, map[string]string{"Accept": "application/json"}))
		checkOAuthResponseError(m.s("error"))
		access, ok := m["access_token"].(string)
		if !ok || access == "" {
			deny()
		}
		if tt := m.s("token_type"); tt != "" && !strings.EqualFold(tt, "bearer") {
			deny()
		}
		info := exchange(req("/user", nil, false, map[string]string{
			"Authorization": "Bearer " + access,
			"Accept":        "application/vnd.github+json",
		}))
		uid, ok := parseGitHubNumericID(info["id"])
		if !ok {
			deny()
		}
		nick := strings.TrimSpace(info.s("name"))
		if nick == "" {
			nick = strings.TrimSpace(info.s("login"))
		}
		verifiedEmail := fetchGitHubPrimaryVerifiedEmail(c.r.Context(), v.Base, access)
		return externalIdentity{
			Label:         "github",
			Subject:       "gh:" + strconv.FormatInt(uid, 10),
			Nickname:      nick,
			Email:         verifiedEmail,
			EmailVerified: verifiedEmail != "",
		}
	case "apple":
		base.Set("client_secret", v.appleSecret())
		m := exchange(req("/auth/token", base, true, nil))
		return externalIdentity{
			Label:   k,
			Subject: c.oidcSubject(m.s("id_token"), "https://appleid.apple.com", v.Client, nonce, v.Base+"/auth/keys"),
		}
	case "wechat", "wechat-in":
		m := exchange(req("/sns/oauth2/access_token", url.Values{"appid": {v.Client}, "secret": {v.Secret}, "code": {code}, "grant_type": {"authorization_code"}}, false, nil))
		if m.s("access_token") == "" || m.s("openid") == "" || m.has("errcode") {
			deny()
		}
		if m.s("unionid") != "" && v.Group != "" {
			return externalIdentity{Label: "wechat-union", Subject: digest(v.Group) + m.s("unionid")}
		}
		return externalIdentity{Label: k, Subject: m.s("openid")}
	case "qq":
		base.Set("client_secret", v.Secret)
		base.Set("fmt", "json")
		m := exchange(req("/oauth2.0/token", base, false, nil))
		if m.s("access_token") == "" {
			deny()
		}
		who := exchange(req("/oauth2.0/me", url.Values{"access_token": {m.s("access_token")}, "fmt": {"json"}}, false, nil))
		if who.s("client_id") != v.Client || who.s("openid") == "" {
			deny()
		}
		return externalIdentity{Label: k, Subject: who.s("openid")}
	case "alipay":
		return externalIdentity{Label: k, Subject: v.aliSubject(exchangeBytes(req("/gateway.do", v.aliForm(code), true, nil)))}
	}
	deny()
	return externalIdentity{}
}

func (c *request) loadProviderTestRecords() map[string]M {
	out := map[string]M{}
	rows := c.rows("select subject,payload from challenges where purpose='provider-test-pass' and expires>now()")
	for _, r := range rows {
		raw := unseal(r.s("payload"))
		if pm, ok := decode([]byte(raw)).(map[string]any); ok {
			out[r.s("subject")] = M(pm)
		}
	}
	return out
}

func (c *request) providerTestPassed(pid string) bool {
	if !isProviderServerConfigured(pid) {
		return false
	}
	fp := providerConfigFingerprint(pid)
	if fp == "" {
		return false
	}
	row := c.one("select payload from challenges where digest=$1 and purpose='provider-test-pass' and subject=$2 and expires>now()", digest("provider-test-pass:"+pid), pid)
	if row == nil {
		return false
	}
	raw := unseal(row.s("payload"))
	pm, ok := decode([]byte(raw)).(map[string]any)
	return ok && M(pm).s("configDigest") == fp
}

func (c *request) startProviderTestLogin(pid string) M {
	c.super()
	if _, ok := findProviderSpec(pid); !ok || !isProviderServerConfigured(pid) {
		fail(503, "provider", "该快捷登录渠道尚未在服务器完成配置，无法执行测试登录")
	}
	cfgDigest := providerConfigFingerprint(pid)
	state, verifier := id(), id()
	nonce := digest(verifier)
	redirect := publicOrigin() + "/api/v1/auth/" + pid + "/callback"
	var scope, authURL string
	if pid == protocol() {
		base, client := provider()
		scope = "oauth2"
		key := digest(protocol() + "#" + base + "#" + client)
		proof := sha256.Sum256([]byte(verifier))
		q := url.Values{
			"response_type":         {"code"},
			"client_id":             {client},
			"redirect_uri":          {redirect},
			"state":                 {state},
			"code_challenge":        {codec.EncodeToString(proof[:])},
			"code_challenge_method": {"S256"},
		}
		endpoint := base + "/authorize"
		if protocol() == "oidc" {
			meta := c.discovery(base)
			endpoint = meta.s("authorization_endpoint")
			q.Set("scope", "openid profile email")
			q.Set("nonce", nonce)
		}
		authURL = endpoint + "?" + q.Encode()
		statePayload := seal(jsonStr(M{
			"mode":         "test",
			"provider":     pid,
			"key":          key,
			"verifier":     verifier,
			"nonce":        nonce,
			"configDigest": cfgDigest,
		}))
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,$2,$3,$4,now()+interval '5 minutes')", digest(state), scope, "test:"+c.sid, statePayload)
	} else {
		v := vendors[pid]
		scope = digest(pid + "#" + v.Base + "#" + v.Client)
		authURL = c.buildVendorAuthURL(pid, v, redirect, state, verifier, nonce)
		statePayload := seal(jsonStr(M{
			"mode":         "test",
			"provider":     pid,
			"verifier":     verifier,
			"nonce":        nonce,
			"configDigest": cfgDigest,
		}))
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,$2,$3,$4,now()+interval '5 minutes')", digest(state), scope, "test:"+c.sid, statePayload)
	}
	c.set("oauth", state, 300)
	c.auditWith("provider-test-start", pid, "success", M{"provider": pid})
	return M{"url": authURL, "provider": pid}
}

func (c *request) completeProviderTestLogin(pid, scope, cfgDigest string, ext externalIdentity) M {
	if c.role != "superadmin" {
		deny()
	}
	if cfgDigest == "" || cfgDigest != providerConfigFingerprint(pid) {
		fail(409, "conflict", "服务端提供方配置已变更，请重新发起测试登录")
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	subHash := digest(scope + ext.Subject)
	subPreview := subHash
	if len(subPreview) > 12 {
		subPreview = subPreview[:12]
	}
	cleanNick := sanitizeOAuthNickname(ext.Nickname)
	maskedEmail := ""
	if ext.Email != "" {
		maskedEmail = maskEmail(ext.Email)
	}
	record := M{
		"provider":       ext.Label,
		"configDigest":   cfgDigest,
		"testedAt":       nowStr,
		"subjectPreview": subPreview,
		"nickname":       cleanNick,
		"emailMasked":    maskedEmail,
		"emailVerified":  ext.EmailVerified,
	}
	if ext.TenantID != "" {
		record["tenantId"] = ext.TenantID
	}
	c.rows(`insert into challenges(digest,purpose,subject,payload,expires)
		values($1,'provider-test-pass',$2,$3,now()+interval '365 days')
		on conflict(digest) do update set subject=excluded.subject,payload=excluded.payload,expires=excluded.expires`,
		digest("provider-test-pass:"+pid), pid, seal(jsonStr(record)))
	mapped := M{
		"provider":       ext.Label,
		"subjectPreview": subPreview,
		"nickname":       cleanNick,
		"emailMasked":    maskedEmail,
		"emailVerified":  ext.EmailVerified,
	}
	if ext.TenantID != "" {
		mapped["tenantId"] = ext.TenantID
	}
	c.auditWith("provider-test-login", pid, "success", M{
		"provider":      pid,
		"mappedLabel":   ext.Label,
		"emailVerified": ext.EmailVerified,
	})
	return M{
		"testLogin": true,
		"ok":        true,
		"provider":  pid,
		"testedAt":  nowStr,
		"mapped":    mapped,
	}
}

func (c *request) detachProviderSessions(pid string, nextCfg M) {
	methods := []string{pid}
	if pid == "wechat" || pid == "wechat-in" {
		other := "wechat-in"
		if pid == "wechat-in" {
			other = "wechat"
		}
		if !isProviderEffectivelyEnabled(other, nextCfg) {
			methods = append(methods, "wechat-union")
		}
	}
	for _, m := range methods {
		c.rows("delete from sessions where method=$1", m)
		c.rows("delete from challenges where purpose='totp' and split_part(payload,'|',1)=$1", m)
		c.rows("delete from challenges where purpose='oauth-register' and subject like $1", m+":%")
	}
	c.queueEvictNonLocalSessions("session_revoked")
}

func (c *request) validateProviderSettings(v, oldVals M) M {
	rawEnabled, hasEnabled := v["enabled"]
	enabled := oldVals.b("enabled")
	if hasEnabled {
		b, ok := rawEnabled.(bool)
		if !ok {
			bad()
		}
		enabled = b
	}
	for k := range v {
		switch k {
		case "enabled", "items", "revokeSessions":
		case "providers":
			// Allow legacy migration-001 placeholder `{"providers":[]}` merged from existing settings or v1 rollback;
			// it is stripped from normalized output, while explicit incoming keys remain rejected in admin.go.
			if arr, ok := v[k].([]any); !ok || len(arr) != 0 {
				bad()
			}
		default:
			bad()
		}
	}
	if rawRevoke, hasRevoke := v["revokeSessions"]; hasRevoke {
		if _, ok := rawRevoke.(bool); !ok {
			bad()
		}
	}
	rawItems, hasItems := v["items"]
	if !hasItems {
		if enabled && !hasAnyConfiguredProvider() {
			provider()
		}
		out := M{"enabled": enabled}
		if oldItems, hasOld := providerItemsMap(oldVals); hasOld {
			out["items"] = cloneProviderItems(oldItems)
		}
		return out
	}
	var itemsObj map[string]any
	switch x := rawItems.(type) {
	case map[string]any:
		itemsObj = x
	case M:
		itemsObj = map[string]any(x)
	default:
		bad()
	}
	normItems := M{}
	for pid, rawItem := range itemsObj {
		sp, validID := findProviderSpec(pid)
		if !validID {
			bad()
		}
		var im M
		switch x := rawItem.(type) {
		case map[string]any:
			im = M(x)
		case M:
			im = x
		default:
			bad()
		}
		for fk := range im {
			switch fk {
			case "enabled", "displayName", "order", "region", "allowRegister", "emailDomains":
			default:
				bad()
			}
		}
		itemEnabled := false
		if rawEn, exists := im["enabled"]; exists {
			b, ok := rawEn.(bool)
			if !ok {
				bad()
			}
			itemEnabled = b
		}
		displayName := ""
		if rawName, exists := im["displayName"]; exists && rawName != nil {
			s, ok := rawName.(string)
			if !ok {
				bad()
			}
			s = strings.TrimSpace(s)
			if s != "" && (hasForbiddenPageRune(s) || utf8.RuneCountInString(s) > 20) {
				bad()
			}
			displayName = s
		}
		orderVal := sp.DefaultOrder
		if rawOrd, exists := im["order"]; exists && rawOrd != nil {
			n, ok := parseNonNegativeSettingInt(rawOrd)
			if !ok || n > 999 {
				bad()
			}
			orderVal = n
		}
		regionVal := sp.DefaultRegion
		if rawReg, exists := im["region"]; exists && rawReg != nil {
			s, ok := rawReg.(string)
			if !ok {
				bad()
			}
			s = strings.TrimSpace(s)
			switch s {
			case "":
			case "domestic", "international", "all":
				regionVal = s
			default:
				bad()
			}
		}
		allowReg := false
		if rawAR, exists := im["allowRegister"]; exists {
			b, ok := rawAR.(bool)
			if !ok {
				bad()
			}
			allowReg = b
		}
		domains := []string{}
		if rawDom, exists := im["emailDomains"]; exists && rawDom != nil {
			normDom, ok := validateAllowedEmailDomains(rawDom)
			if !ok {
				bad()
			}
			if len(normDom) > 0 && !sp.SupportsEmailDomains {
				bad()
			}
			domains = normDom
		}
		if itemEnabled {
			if !isProviderServerConfigured(pid) {
				fail(503, "provider", "该快捷登录渠道尚未在服务器完成配置")
			}
			if !c.providerTestPassed(pid) {
				fail(409, "test_login_required", "启用前请先完成该快捷登录渠道的测试登录")
			}
		}
		normItems[pid] = M{
			"enabled":       itemEnabled,
			"displayName":   displayName,
			"order":         orderVal,
			"region":        regionVal,
			"allowRegister": allowReg,
			"emailDomains":  domains,
		}
	}
	if enabled && !hasAnyConfiguredProvider() {
		provider()
	}
	return M{"enabled": enabled, "items": normItems}
}

func (c *request) vendorOAuth(k, op string, v vendor) any {
	redirect := publicOrigin() + "/api/v1/auth/" + k + "/callback"
	scope := digest(k + "#" + v.Base + "#" + v.Client)
	if op == "start" && c.method == "POST" {
		if !isProviderEffectivelyEnabled(k, c.settings("providers")) {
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
		nonce := digest(verifier)
		retTo := sanitizeInternalReturnPath(c.data.s("returnTo"), false)
		statePayload := seal(jsonStr(M{"verifier": verifier, "nonce": nonce, "invite": inviteTok, "returnTo": retTo}))
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,$2,$3,$4,now()+interval '5 minutes')", digest(state), scope, bind, statePayload)
		c.set("oauth", state, 300)
		return M{"url": c.buildVendorAuthURL(k, v, redirect, state, verifier, nonce)}
	}
	if op != "callback" || !(c.r.Method == "GET" && k != "apple" || c.r.Method == "POST" && k == "apple") {
		bad()
	}
	state, code := c.r.FormValue("state"), c.r.FormValue("code")
	if k == "alipay" {
		code = c.q("auth_code")
	}
	authError := c.r.FormValue("error")
	if state == "" || (code == "" && authError == "") || c.cookie("oauth") != state {
		deny()
	}
	x := require(c.one("delete from challenges where digest=$1 and purpose=$2 and expires>now() returning subject,payload", digest(state), scope))
	bind := x.s("subject")
	c.set("oauth", "", -1)
	nonce := x.s("payload")
	verifier := ""
	inviteTok := ""
	retTo := ""
	mode := ""
	cfgDigest := ""
	if raw := unseal(x.s("payload")); strings.HasPrefix(raw, "{") {
		if pm, ok := decode([]byte(raw)).(map[string]any); ok {
			m := M(pm)
			nonce = m.s("nonce")
			verifier = m.s("verifier")
			inviteTok = m.s("invite")
			retTo = sanitizeInternalReturnPath(m.s("returnTo"), false)
			mode = m.s("mode")
			cfgDigest = m.s("configDigest")
		}
	}
	if mode == "test" {
		if bind != "test:"+c.sid || c.role != "superadmin" {
			deny()
		}
		checkVendorCallbackError(k, authError)
		ext := c.vendorIdentity(v, k, code, redirect, verifier, nonce)
		effScope := scope
		if ext.Label == "wechat-union" {
			effScope = "wechat-union"
		}
		return c.completeProviderTestLogin(k, effScope, cfgDigest, ext)
	}
	provCfg := c.settings("providers")
	if !isProviderEffectivelyEnabled(k, provCfg) {
		unavailable()
	}
	if bind != "" && (bind != c.sid || c.role != "user") {
		deny()
	}
	checkVendorCallbackError(k, authError)
	ext := c.vendorIdentity(v, k, code, redirect, verifier, nonce)
	if domains := providerEmailDomainWhitelist(k, provCfg); len(domains) > 0 {
		if !ext.EmailVerified || !emailMatchesProviderDomains(ext.Email, domains) {
			fail(403, "email_domain_not_allowed", "该快捷登录账号的已验证邮箱不在本站允许的域名范围内")
		}
	}
	if ext.Label == "wechat-union" {
		scope = "wechat-union"
	}
	out := c.identityWithProvider(k, ext.Label, digest(scope+ext.Subject), bind, inviteTok, ext.Nickname)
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
