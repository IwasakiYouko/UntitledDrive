// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

type oidcClaimsResult struct {
	Subject       string
	Nickname      string
	Email         string
	EmailVerified bool
	TenantID      string
}

var msTenantPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func protocol() string {
	if os.Getenv("DRIVE_OIDC") == "1" {
		return "oidc"
	}
	return "oauth2"
}

type entry struct {
	data  M
	until time.Time
}

var discoveryCache sync.Map

func (c *request) metadata(endpoint string, refresh bool) M {
	if !refresh {
		if e, ok := discoveryCache.Load(endpoint); ok && time.Now().Before(e.(entry).until) {
			return e.(entry).data
		}
	}
	r, e := http.NewRequestWithContext(c.r.Context(), "GET", endpoint, nil)
	must(e)
	m := exchange(r)
	discoveryCache.Store(endpoint, entry{m, time.Now().Add(24 * time.Hour)})
	return m
}
func (c *request) discovery(base string) M {
	m := c.metadata(base+"/.well-known/openid-configuration", false)
	if m.s("issuer") != base {
		deny()
	}
	for _, k := range []string{"authorization_endpoint", "token_endpoint", "jwks_uri"} {
		u, e := url.Parse(m.s(k))
		if e != nil || u.User != nil || u.Scheme+"://"+u.Host != base || u.RawQuery != "" || u.Fragment != "" {
			deny()
		}
	}
	return m
}
func (c *request) discoveryMicrosoft(base string) M {
	m := c.metadata(base+"/.well-known/openid-configuration", false)
	iss := m.s("issuer")
	if iss == "" {
		deny()
	}
	if iss != base {
		if strings.Count(iss, "{tenantid}") != 1 {
			deny()
		}
		probe := strings.Replace(iss, "{tenantid}", "tenant", 1)
		u, e := url.Parse(probe)
		if e != nil || u.User != nil || u.Scheme+"://"+u.Host != base || u.RawQuery != "" || u.Fragment != "" {
			deny()
		}
	}
	for _, k := range []string{"authorization_endpoint", "token_endpoint", "jwks_uri"} {
		u, e := url.Parse(m.s(k))
		if e != nil || u.User != nil || u.Scheme+"://"+u.Host != base || u.RawQuery != "" || u.Fragment != "" {
			deny()
		}
	}
	return m
}
func jwtBytes(s string) []byte {
	b, e := codec.DecodeString(s)
	if e != nil {
		deny()
	}
	return b
}
func jwtPart(s string) M {
	m, ok := decode(jwtBytes(s)).(map[string]any)
	if !ok {
		deny()
	}
	return m
}
func signed(keys M, kid string, message, signature []byte) bool {
	entries, _ := keys["keys"].([]any)
	for _, v := range entries {
		raw, ok := v.(map[string]any)
		k := M(raw)
		if !ok || k.s("kid") != kid || k.s("kty") != "RSA" || fallback(k.s("alg"), "RS256") != "RS256" || fallback(k.s("use"), "sig") != "sig" {
			continue
		}
		n := new(big.Int).SetBytes(jwtBytes(k.s("n")))
		e := new(big.Int).SetBytes(jwtBytes(k.s("e")))
		if n.BitLen() < 2048 || n.BitLen() > 8192 || e.BitLen() > 31 || e.Int64() < 3 {
			continue
		}
		key := rsa.PublicKey{N: n, E: int(e.Int64())}
		sum := sha256.Sum256(message)
		if rsa.VerifyPKCS1v15(&key, crypto.SHA256, sum[:], signature) == nil {
			return true
		}
	}
	return false
}
func (c *request) verifiedClaims(token, jwks string) M {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		deny()
	}
	header := jwtPart(parts[0])
	kid := header.s("kid")
	if header.s("alg") != "RS256" || header.has("crit") || kid == "" {
		deny()
	}
	sig := jwtBytes(parts[2])
	message := []byte(parts[0] + "." + parts[1])
	if !signed(c.metadata(jwks, false), kid, message, sig) && !signed(c.metadata(jwks, true), kid, message, sig) {
		deny()
	}
	return jwtPart(parts[1])
}
func (c *request) verifyOIDCClaims(token, expectedIssuer, client, nonce, jwks string, microsoft bool, pinnedTenant string) oidcClaimsResult {
	claims := c.verifiedClaims(token, jwks)
	now := time.Now().Unix()
	aud := claims["aud"] == client
	if a, ok := claims["aud"].([]any); ok {
		for _, v := range a {
			if v == client && (len(a) == 1 || claims["azp"] == client) {
				aud = true
			}
		}
	}
	if !aud || claims.has("azp") && claims["azp"] != client || claims["nonce"] != nonce || claims.n("exp") <= now || claims.n("iat") < now-300 || claims.n("iat") > now+300 || claims.n("nbf") > now+300 {
		deny()
	}
	var res oidcClaimsResult
	if microsoft {
		tid := strings.TrimSpace(claims.s("tid"))
		oid := strings.TrimSpace(claims.s("oid"))
		if !msTenantPattern.MatchString(tid) || oid == "" {
			deny()
		}
		if pinnedTenant != "" && !strings.EqualFold(pinnedTenant, "common") && !strings.EqualFold(pinnedTenant, "organizations") && !strings.EqualFold(pinnedTenant, "consumers") {
			if !strings.EqualFold(tid, pinnedTenant) {
				deny()
			}
		}
		issWant := expectedIssuer
		if strings.Contains(issWant, "{tenantid}") {
			issWant = strings.Replace(issWant, "{tenantid}", tid, 1)
		}
		if claims["iss"] != issWant {
			deny()
		}
		res.Subject = "ms:" + tid + ":" + oid
		res.TenantID = tid
		em := strings.ToLower(strings.TrimSpace(claims.s("email")))
		if em != "" && validEmailFormat(em) && (claims.b("email_verified") || claims.b("xms_edov")) {
			res.Email = em
			res.EmailVerified = true
		}
	} else {
		sub, ok := claims["sub"].(string)
		if !ok || sub == "" || claims["iss"] != expectedIssuer {
			deny()
		}
		res.Subject = sub
		em := strings.ToLower(strings.TrimSpace(claims.s("email")))
		if em != "" && validEmailFormat(em) && claims.b("email_verified") {
			res.Email = em
			res.EmailVerified = true
		}
	}
	for _, k := range []string{"name", "preferred_username", "nickname", "given_name"} {
		if s := strings.TrimSpace(claims.s(k)); s != "" {
			res.Nickname = s
			break
		}
	}
	return res
}
func (c *request) oidcIdentity(token, issuer, client, nonce, jwks string) (string, string) {
	res := c.verifyOIDCClaims(token, issuer, client, nonce, jwks, false, "")
	return res.Subject, res.Nickname
}
func (c *request) oidcSubject(token, issuer, client, nonce, jwks string) string {
	sub, _ := c.oidcIdentity(token, issuer, client, nonce, jwks)
	return sub
}
