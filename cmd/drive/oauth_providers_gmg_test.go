// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func signSynthRS256JWT(t *testing.T, key *rsa.PrivateKey, kid string, claims M) string {
	t.Helper()
	enc := base64.RawURLEncoding.EncodeToString
	header := enc([]byte(jsonStr(M{"alg": "RS256", "typ": "JWT", "kid": kid})))
	payload := enc([]byte(jsonStr(claims)))
	msg := header + "." + payload
	sum := sha256.Sum256([]byte(msg))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatalf("sign rs256 jwt: %v", err)
	}
	return msg + "." + enc(sig)
}

func synthRSAJWK(key *rsa.PublicKey, kid string) M {
	enc := base64.RawURLEncoding.EncodeToString
	eBytes := big.NewInt(int64(key.E)).Bytes()
	return M{
		"keys": []M{{
			"kty": "RSA",
			"alg": "RS256",
			"use": "sig",
			"kid": kid,
			"n":   enc(key.N.Bytes()),
			"e":   enc(eBytes),
		}},
	}
}

// TestGoogleMicrosoftGitHubCoexistencePerChannelConfigAndBindFlow verifies IDP-01..03 / ADM-12
// using strictly loopback HTTPS synthetic providers (127.0.0.1 only, pinned ephemeral TLS certs,
// zero external network calls or real vendor accounts/credentials).
func TestGoogleMicrosoftGitHubCoexistencePerChannelConfigAndBindFlow(t *testing.T) {
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)

	origVendors := vendors
	origTransport := oauthTransportFunc
	t.Cleanup(func() {
		vendors = origVendors
		oauthTransportFunc = origTransport
		discoveryCache = sync.Map{}
	})
	discoveryCache = sync.Map{}

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	jwksJSON := jsonStr(synthRSAJWK(&rsaKey.PublicKey, "kid-synth-1"))

	type authCodeRec struct {
		nonce     string
		challenge string
	}
	var mu sync.Mutex
	codeStore := map[string]authCodeRec{}
	saveCode := func(code, nonce, challenge string) {
		mu.Lock()
		defer mu.Unlock()
		codeStore[code] = authCodeRec{nonce: nonce, challenge: challenge}
	}
	verifyPKCEAndGetNonce := func(code, verifier string) (string, bool) {
		mu.Lock()
		rec, ok := codeStore[code]
		mu.Unlock()
		if !ok {
			return "", false
		}
		if rec.challenge != "" {
			sum := sha256.Sum256([]byte(verifier))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != rec.challenge {
				return "", false
			}
		}
		return rec.nonce, true
	}

	// 1. Generic OIDC synthetic loopback HTTPS server.
	var oidcBase string
	oidcSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_, _ = fmt.Fprint(w, jsonStr(M{
				"issuer":                 oidcBase,
				"authorization_endpoint": oidcBase + "/authorize",
				"token_endpoint":         oidcBase + "/token",
				"jwks_uri":               oidcBase + "/jwks",
			}))
		case "/jwks":
			_, _ = fmt.Fprint(w, jwksJSON)
		case "/token":
			_ = r.ParseForm()
			nonce, ok := verifyPKCEAndGetNonce(r.FormValue("code"), r.FormValue("code_verifier"))
			if !ok {
				w.WriteHeader(400)
				return
			}
			now := time.Now().Unix()
			tok := signSynthRS256JWT(t, rsaKey, "kid-synth-1", M{
				"iss":            oidcBase,
				"aud":            "generic-oidc-client",
				"sub":            "generic-sub-1",
				"name":           "Generic OIDC User",
				"email":          "generic@corp.example",
				"email_verified": true,
				"nonce":          nonce,
				"iat":            now,
				"exp":            now + 300,
			})
			_, _ = fmt.Fprint(w, jsonStr(M{"access_token": "tok-oidc", "token_type": "Bearer", "id_token": tok}))
		default:
			w.WriteHeader(404)
		}
	}))
	defer oidcSrv.Close()
	oidcBase = oidcSrv.URL

	// 2. Google OIDC synthetic loopback HTTPS server.
	var googleBase string
	var discoveryStatus atomic.Int32
	googleUsers := map[string]M{
		"g-ok":    {"sub": "google-sub-1001", "name": "Google Corp", "email": "alice@corp.example", "email_verified": true},
		"g-bad":   {"sub": "google-sub-1002", "name": "Google External", "email": "bob@other.example", "email_verified": true},
		"g-unver": {"sub": "google-sub-1003", "name": "Google Unverified", "email": "carol@corp.example", "email_verified": false},
	}
	googleSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			if status := discoveryStatus.Load(); status != 0 {
				w.WriteHeader(int(status))
				return
			}
			_, _ = fmt.Fprint(w, jsonStr(M{
				"issuer":                 googleBase,
				"authorization_endpoint": googleBase + "/o/oauth2/v2/auth",
				"token_endpoint":         googleBase + "/token",
				"jwks_uri":               googleBase + "/jwks",
			}))
		case "/jwks":
			_, _ = fmt.Fprint(w, jwksJSON)
		case "/token":
			_ = r.ParseForm()
			code := r.FormValue("code")
			u, exists := googleUsers[code]
			nonce, ok := verifyPKCEAndGetNonce(code, r.FormValue("code_verifier"))
			if !exists || !ok || r.FormValue("client_secret") != "google-synth-secret" {
				w.WriteHeader(400)
				return
			}
			now := time.Now().Unix()
			claims := M{
				"iss":            googleBase,
				"aud":            "google-synth-client",
				"sub":            u.s("sub"),
				"name":           u.s("name"),
				"email":          u.s("email"),
				"email_verified": u.b("email_verified"),
				"nonce":          nonce,
				"iat":            now,
				"exp":            now + 300,
			}
			_, _ = fmt.Fprint(w, jsonStr(M{"access_token": "tok-g", "token_type": "Bearer", "id_token": signSynthRS256JWT(t, rsaKey, "kid-synth-1", claims)}))
		default:
			w.WriteHeader(404)
		}
	}))
	defer googleSrv.Close()
	googleBase = googleSrv.URL

	// 3. Microsoft multi-tenant OIDC synthetic loopback HTTPS server ({tenantid} issuer + tid/oid).
	var msBase string
	msUsers := map[string]M{
		"ms-ta":   {"tid": "tenant-alpha", "oid": "oid-shared-1", "name": "MS Alpha", "email": "alice@alpha.example", "xms_edov": true},
		"ms-tb":   {"tid": "tenant-beta", "oid": "oid-shared-1", "name": "MS Beta", "email": "alice@beta.example", "xms_edov": true},
		"ms-evil": {"tid": "tenant-alpha", "oid": "oid-shared-1", "issOverride": "wrong-tenant", "name": "MS Spoof"},
	}
	msSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_, _ = fmt.Fprint(w, jsonStr(M{
				"issuer":                 msBase + "/{tenantid}/v2.0",
				"authorization_endpoint": msBase + "/oauth2/v2.0/authorize",
				"token_endpoint":         msBase + "/oauth2/v2.0/token",
				"jwks_uri":               msBase + "/discovery/v2.0/keys",
			}))
		case "/discovery/v2.0/keys":
			_, _ = fmt.Fprint(w, jwksJSON)
		case "/oauth2/v2.0/token":
			_ = r.ParseForm()
			code := r.FormValue("code")
			u, exists := msUsers[code]
			nonce, ok := verifyPKCEAndGetNonce(code, r.FormValue("code_verifier"))
			if !exists || !ok || r.FormValue("client_secret") != "ms-synth-secret" {
				w.WriteHeader(400)
				return
			}
			now := time.Now().Unix()
			issTenant := u.s("tid")
			if ov := u.s("issOverride"); ov != "" {
				issTenant = ov
			}
			claims := M{
				"iss":      msBase + "/" + issTenant + "/v2.0",
				"aud":      "ms-synth-client",
				"sub":      "ms-pairwise-" + code,
				"tid":      u.s("tid"),
				"oid":      u.s("oid"),
				"name":     u.s("name"),
				"email":    u.s("email"),
				"xms_edov": u.b("xms_edov"),
				"nonce":    nonce,
				"iat":      now,
				"exp":      now + 300,
			}
			_, _ = fmt.Fprint(w, jsonStr(M{"access_token": "tok-ms", "token_type": "Bearer", "id_token": signSynthRS256JWT(t, rsaKey, "kid-synth-1", claims)}))
		default:
			w.WriteHeader(404)
		}
	}))
	defer msSrv.Close()
	msBase = msSrv.URL

	// 4. GitHub OAuth2 synthetic loopback HTTPS server (numeric id + primary/verified email + rename stability).
	var ghMu sync.Mutex
	ghLoginName := "octo-old"
	ghSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = r.ParseForm()
			code := r.FormValue("code")
			if _, ok := verifyPKCEAndGetNonce(code, r.FormValue("code_verifier")); !ok || r.FormValue("client_secret") != "gh-synth-secret" {
				w.WriteHeader(400)
				return
			}
			_, _ = fmt.Fprint(w, jsonStr(M{"access_token": "gh-tok-" + code, "token_type": "bearer"}))
		case "/user":
			auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			switch auth {
			case "gh-tok-gh-ok":
				ghMu.Lock()
				curLogin := ghLoginName
				ghMu.Unlock()
				// Numeric id stays immutable across login rename; public email is intentionally unverified noise.
				_, _ = fmt.Fprint(w, jsonStr(M{"id": 900123, "login": curLogin, "name": "Octo Synth", "email": "public-noise@unverified.example"}))
			case "gh-tok-gh-bad-id":
				// Non-numeric ID must be rejected (IDP-03).
				_, _ = fmt.Fprint(w, jsonStr(M{"id": "mutable-login-only", "login": "mutable-login-only"}))
			default:
				w.WriteHeader(401)
			}
		case "/user/emails":
			if r.Header.Get("Authorization") != "Bearer gh-tok-gh-ok" {
				w.WriteHeader(401)
				return
			}
			_, _ = fmt.Fprint(w, `[
				{"email":"secondary@corp.example","primary":false,"verified":true},
				{"email":"unverified-primary@corp.example","primary":true,"verified":false},
				{"email":"primary-verified@gh.example","primary":true,"verified":true}
			]`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer ghSrv.Close()

	// Pin ONLY the 4 ephemeral loopback test server certificates (no InsecureSkipVerify).
	pool := x509.NewCertPool()
	for _, srv := range []*httptest.Server{oidcSrv, googleSrv, msSrv, ghSrv} {
		pool.AddCert(srv.Certificate())
	}
	oauthTransportFunc = func() *http.Transport {
		return &http.Transport{
			DisableKeepAlives: true,
			TLSClientConfig:   &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		}
	}

	// Configure generic OIDC AND Google, Microsoft, GitHub simultaneously.
	t.Setenv("DRIVE_OIDC", "1")
	t.Setenv("DRIVE_OAUTH_BASE", oidcSrv.URL)
	t.Setenv("DRIVE_OAUTH_CLIENT", "generic-oidc-client")
	t.Setenv("DRIVE_OAUTH_SECRET", "generic-oidc-secret")
	vendors = map[string]vendor{
		"google":    {Base: googleSrv.URL, Client: "google-synth-client", Secret: "google-synth-secret"},
		"microsoft": {Base: msSrv.URL, Client: "ms-synth-client", Secret: "ms-synth-secret", Tenant: "common"},
		"github":    {Base: ghSrv.URL, Client: "gh-synth-client", Secret: "gh-synth-secret"},
	}

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	cookieSuper := seedUserSession(d, "gmg-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "gmg-admin", "admin", 64<<20)
	cookieUser := seedUserSession(d, "gmg-user", "user", 64<<20)

	cookieVal := func(rec *httptest.ResponseRecorder, name string) string {
		for _, ck := range rec.Result().Cookies() {
			if ck.Name == name && ck.Value != "" {
				return ck.Value
			}
		}
		return ""
	}

	// Permission boundary: ordinary admin stays 403 on A12 settings and test-login start.
	if r := callDrive("POST", "/api/v1/admin/providers/google/test/start", cookieAdmin, strings.NewReader(`{}`), jsonHdr); r.Code != 403 {
		t.Fatalf("ordinary admin test-login start expected 403, got %d %s", r.Code, r.Body.String())
	}

	// Unconfigured provider returns 503 on test-login start.
	if r := callDrive("POST", "/api/v1/admin/providers/qq/test/start", cookieSuper, strings.NewReader(`{}`), jsonHdr); r.Code != 503 {
		t.Fatalf("unconfigured qq test-login start expected 503, got %d %s", r.Code, r.Body.String())
	}

	// IDP-01.1: enabling Google before passing test login MUST be rejected 409 test_login_required.
	pGet0 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/providers", cookieSuper, nil, nil))
	if strings.Contains(jsonStr(pGet0), "google-synth-secret") || strings.Contains(jsonStr(pGet0), "ms-synth-secret") || strings.Contains(jsonStr(pGet0), "gh-synth-secret") || strings.Contains(jsonStr(pGet0), googleSrv.URL) {
		t.Fatalf("A12 provider catalog leaked secrets or loopback URL: %v", pGet0)
	}
	if r := callDrive("PATCH", "/api/v1/admin/settings/providers", cookieSuper, jsonPayload(M{
		"version": pGet0.n("version"),
		"values": M{
			"enabled": true,
			"items": M{
				"google": M{"enabled": true},
			},
		},
	}), jsonHdr); r.Code != 409 || decodeJSON(t, r).s("code") != "test_login_required" {
		t.Fatalf("enabling google without test login expected 409 test_login_required, got %d %s", r.Code, r.Body.String())
	}
	// Reject forbidden credential / admin-bypass keys in PATCH payload.
	if r := callDrive("PATCH", "/api/v1/admin/settings/providers", cookieSuper, jsonPayload(M{
		"version": pGet0.n("version"),
		"values": M{
			"enabled": false,
			"items":   M{"google": M{"enabled": false, "clientSecret": "never-store"}},
		},
	}), jsonHdr); r.Code != 400 {
		t.Fatalf("forbidden secret key in provider settings expected 400, got %d %s", r.Code, r.Body.String())
	}

	// Helper to run admin pre-save test login for any provider (works while disabled, creates zero user sessions).
	runAdminTestLogin := func(pid, code, accept string) *httptest.ResponseRecorder {
		st := callDrive("POST", "/api/v1/admin/providers/"+pid+"/test/start", cookieSuper, strings.NewReader(`{}`), jsonHdr)
		if st.Code != 200 {
			t.Fatalf("test/start %s expected 200, got %d %s", pid, st.Code, st.Body.String())
		}
		au, err := url.Parse(decodeJSON(t, st).s("url"))
		if err != nil {
			t.Fatalf("invalid test auth url for %s: %v", pid, err)
		}
		state := au.Query().Get("state")
		saveCode(code, au.Query().Get("nonce"), au.Query().Get("code_challenge"))
		oauthCk := cookieVal(st, "oauth")
		hdr := map[string]string{"Cookie": "oauth=" + oauthCk}
		if accept != "" {
			hdr["Accept"] = accept
		}
		return callDrive("GET", "/api/v1/auth/"+pid+"/callback?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(code), cookieSuper, nil, hdr)
	}

	// Run pre-save test login for all 4 coexisting providers while providers.enabled == false.
	sessBefore := d.one("select count(*) n from sessions").n("n")
	for _, tc := range []struct {
		pid, code, wantTenant string
		wantEmailVer          bool
	}{
		{"oidc", "oidc-test-1", "", true},
		{"google", "g-ok", "", true},
		{"microsoft", "ms-ta", "tenant-alpha", true},
		{"github", "gh-ok", "", true},
	} {
		rec := runAdminTestLogin(tc.pid, tc.code, "")
		if rec.Code != 200 {
			t.Fatalf("admin test login %s expected 200, got %d %s", tc.pid, rec.Code, rec.Body.String())
		}
		body := decodeJSON(t, rec)
		mapped := M(body["mapped"].(map[string]any))
		if !body.b("testLogin") || !body.b("ok") || body.s("provider") != tc.pid || mapped.s("subjectPreview") == "" || mapped.b("emailVerified") != tc.wantEmailVer || mapped.s("tenantId") != tc.wantTenant {
			t.Fatalf("unexpected test login result for %s: %v", tc.pid, body)
		}
	}
	if sessAfter := d.one("select count(*) n from sessions").n("n"); sessAfter != sessBefore {
		t.Fatalf("admin test login must not create any session: before=%d after=%d", sessBefore, sessAfter)
	}
	if cnt := d.one("select count(*) n from identities").n("n"); cnt != 0 {
		t.Fatalf("admin test login must not create any identity binding, got %d", cnt)
	}
	// Verify HTML browser callback on test login redirects 303 -> /#/admin/providers?tested=google.
	if htmlTest := runAdminTestLogin("google", "g-ok", "text/html"); htmlTest.Code != 303 || !strings.HasSuffix(htmlTest.Header().Get("Location"), "/#/admin/providers?tested=google") {
		t.Fatalf("HTML test login callback expected 303 -> /#/admin/providers?tested=google, got %d loc=%q", htmlTest.Code, htmlTest.Header().Get("Location"))
	}
	// Configured + test-passed providers MUST NOT appear on /pages/privacy while disabled (LEG-03.1).
	privPre := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))
	privPreSvc := M(privPre["services"].(map[string]any))
	if len(privPreSvc["oauthProviders"].([]any)) != 0 || len(privPreSvc["oauthProviderItems"].([]any)) != 0 {
		t.Fatalf("configured/tested-only providers must not be disclosed on /pages/privacy before enabling, got %v", privPreSvc)
	}

	// Enable Microsoft (order 10), GitHub (order 20), Google (order 30, custom displayName + emailDomains=["corp.example"]),
	// while keeping generic OIDC independently disabled (enabled=false).
	pGet1 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/providers", cookieSuper, nil, nil))
	patchProv := callDrive("PATCH", "/api/v1/admin/settings/providers", cookieSuper, jsonPayload(M{
		"version": pGet1.n("version"),
		"values": M{
			"enabled": true,
			"items": M{
				"oidc":      M{"enabled": false, "order": 40, "region": "all", "allowRegister": false, "emailDomains": []string{}},
				"microsoft": M{"enabled": true, "order": 10, "region": "international", "allowRegister": false, "emailDomains": []string{}},
				"github":    M{"enabled": true, "order": 20, "region": "international", "allowRegister": false, "emailDomains": []string{"gh.example"}},
				"google":    M{"enabled": true, "displayName": "Google Workspace", "order": 30, "region": "international", "allowRegister": false, "emailDomains": []string{"corp.example"}},
			},
		},
	}), jsonHdr)
	if patchProv.Code != 200 {
		t.Fatalf("save per-provider config expected 200, got %d %s", patchProv.Code, patchProv.Body.String())
	}

	// GET /site reflects exact sort order [microsoft, github, google], custom displayName, and omits disabled oidc & unconfigured vendors.
	site := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	provs := site["providers"].([]any)
	if len(provs) != 3 {
		t.Fatalf("expected 3 enabled providers on /site, got %v", provs)
	}
	gotOrder := []string{M(provs[0].(map[string]any)).s("id"), M(provs[1].(map[string]any)).s("id"), M(provs[2].(map[string]any)).s("id")}
	if strings.Join(gotOrder, ",") != "microsoft,github,google" {
		t.Fatalf("provider sort order mismatch: got %v want [microsoft github google]", gotOrder)
	}
	if M(provs[2].(map[string]any)).s("displayName") != "Google Workspace" {
		t.Fatalf("expected custom displayName 'Google Workspace', got %v", provs[2])
	}
	// Disabled generic OIDC is blocked at /auth/oidc/start even though global providers.enabled=true.
	if r := callDrive("POST", "/api/v1/auth/oidc/start", "", strings.NewReader(`{"bind":false}`), jsonHdr); r.Code != 501 || decodeJSON(t, r).s("code") != "unavailable" {
		t.Fatalf("disabled oidc start expected 501 unavailable, got %d %s", r.Code, r.Body.String())
	}
	// Privacy disclosure lists exact enabled providers in A12 sort order with custom displayName (omitting disabled oidc).
	priv := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))
	privSvc := M(priv["services"].(map[string]any))
	privOAuth := privSvc["oauthProviders"].([]any)
	if len(privOAuth) != 3 || privOAuth[0] != "microsoft" || privOAuth[1] != "github" || privOAuth[2] != "google" {
		t.Fatalf("privacy oauthProviders expected [microsoft github google], got %v", privOAuth)
	}
	privItems := privSvc["oauthProviderItems"].([]any)
	if len(privItems) != 3 || M(privItems[2].(map[string]any)).s("id") != "google" || M(privItems[2].(map[string]any)).s("displayName") != "Google Workspace" {
		t.Fatalf("privacy oauthProviderItems expected Google Workspace custom displayName, got %v", privItems)
	}

	// Helper to run end-to-end user OAuth flow (bind or login).
	runUserOAuth := func(pid, code, userCk string) *httptest.ResponseRecorder {
		st := callDrive("POST", "/api/v1/auth/"+pid+"/start", userCk, jsonPayload(M{"bind": userCk != ""}), jsonHdr)
		if st.Code != 200 {
			t.Fatalf("start %s expected 200, got %d %s", pid, st.Code, st.Body.String())
		}
		au, err := url.Parse(decodeJSON(t, st).s("url"))
		if err != nil {
			t.Fatalf("parse auth url %s: %v", pid, err)
		}
		state := au.Query().Get("state")
		saveCode(code, au.Query().Get("nonce"), au.Query().Get("code_challenge"))
		oauthCk := cookieVal(st, "oauth")
		return callDrive("GET", "/api/v1/auth/"+pid+"/callback?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(code), userCk, nil, map[string]string{"Cookie": "oauth=" + oauthCk})
	}

	// Only explicit transient responses should disable the affected button.
	discoveryCache.Delete(googleBase + "/.well-known/openid-configuration")
	for _, tc := range []struct {
		upstream, want int
		code           string
	}{{503, 503, "provider"}, {429, 503, "provider"}, {403, 403, "forbidden"}, {400, 403, "forbidden"}} {
		discoveryStatus.Store(int32(tc.upstream))
		r := callDrive("POST", "/api/v1/auth/google/start", "", strings.NewReader("{}"), jsonHdr)
		if r.Code != tc.want || decodeJSON(t, r).s("code") != tc.code {
			t.Fatalf("discovery HTTP %d: unexpected classification HTTP %d", tc.upstream, r.Code)
		}
	}
	discoveryStatus.Store(0)
	for _, tc := range []struct {
		reason, code string
		want         int
	}{{"access_denied", "oauth_declined", 403}, {"temporarily_unavailable", "provider", 503}, {"invalid_request", "forbidden", 403}} {
		st := callDrive("POST", "/api/v1/auth/github/start", "", strings.NewReader("{}"), jsonHdr)
		u, err := url.Parse(decodeJSON(t, st).s("url"))
		if err != nil || st.Code != 200 {
			t.Fatal("GitHub start failed")
		}
		callback := "/api/v1/auth/github/callback?state=" + url.QueryEscape(u.Query().Get("state")) + "&error=" + tc.reason
		r := callDrive("GET", callback, "", nil, map[string]string{"Cookie": "oauth=" + cookieVal(st, "oauth")})
		if r.Code != tc.want || decodeJSON(t, r).s("code") != tc.code {
			t.Fatalf("callback %s: unexpected classification HTTP %d", tc.reason, r.Code)
		}
	}

	// Cross-provider callback confusion attack (IDP-05.2): state from Google sent to GitHub callback -> 404 not_found (challenge scope mismatch).
	stCross := callDrive("POST", "/api/v1/auth/google/start", "", strings.NewReader(`{"bind":false}`), jsonHdr)
	auCross, _ := url.Parse(decodeJSON(t, stCross).s("url"))
	if r := callDrive("GET", "/api/v1/auth/github/callback?state="+url.QueryEscape(auCross.Query().Get("state"))+"&code=gh-ok", "", nil, map[string]string{"Cookie": "oauth=" + cookieVal(stCross, "oauth")}); r.Code != 404 || decodeJSON(t, r).s("code") != "not_found" {
		t.Fatalf("cross-provider callback expected 404 not_found, got %d %s", r.Code, r.Body.String())
	}

	// Google email domain whitelist enforcement: external domain & unverified email rejected 403.
	if r := runUserOAuth("google", "g-bad", cookieUser); r.Code != 403 || decodeJSON(t, r).s("code") != "email_domain_not_allowed" {
		t.Fatalf("google disallowed email domain expected 403 email_domain_not_allowed, got %d %s", r.Code, r.Body.String())
	}
	if r := runUserOAuth("google", "g-unver", cookieUser); r.Code != 403 || decodeJSON(t, r).s("code") != "email_domain_not_allowed" {
		t.Fatalf("google unverified email expected 403 email_domain_not_allowed, got %d %s", r.Code, r.Body.String())
	}

	// Bind Google, Microsoft (Tenant A), and GitHub (numeric id 900123, primary verified gh.example) to gmg-user.
	for _, b := range []struct{ pid, code string }{
		{"google", "g-ok"},
		{"microsoft", "ms-ta"},
		{"github", "gh-ok"},
	} {
		rec := runUserOAuth(b.pid, b.code, cookieUser)
		if rec.Code != 200 || decodeJSON(t, rec).s("provider") != b.pid {
			t.Fatalf("bind %s expected 200, got %d %s", b.pid, rec.Code, rec.Body.String())
		}
	}
	idents := decodeJSON(t, callDrive("GET", "/api/v1/identities", cookieUser, nil, nil))["items"].([]any)
	if len(idents) != 3 {
		t.Fatalf("expected 3 distinct bound identities, got %v", idents)
	}

	for _, raw := range idents {
		it := M(raw.(map[string]any))
		if it.s("createdAt") == "" || it["lastUsedAt"] != nil {
			t.Fatal("binding must not count as a login")
		}
	}

	// Login via Google & Microsoft Tenant A both sign into gmg-user.
	gLogin := runUserOAuth("google", "g-ok", "")
	if gLogin.Code != 200 || decodeJSON(t, gLogin).s("id") != "gmg-user" {
		t.Fatalf("google login expected gmg-user, got %d %s", gLogin.Code, gLogin.Body.String())
	}
	googleSessCookie := cookieVal(gLogin, "drive")

	msALogin := runUserOAuth("microsoft", "ms-ta", "")
	if msALogin.Code != 200 || decodeJSON(t, msALogin).s("id") != "gmg-user" {
		t.Fatalf("microsoft tenant-alpha login expected gmg-user, got %d %s", msALogin.Code, msALogin.Body.String())
	}

	// IDP-02.2: Microsoft Tenant B (different tid, same oid) passes multi-tenant issuer check
	// and is isolated as a distinct identity (unbound -> 403 unbound, never colliding with Tenant A!).
	if msB := runUserOAuth("microsoft", "ms-tb", ""); msB.Code != 403 || decodeJSON(t, msB).s("code") != "unbound" {
		t.Fatalf("microsoft tenant-beta must be isolated from tenant-alpha (expected 403 unbound), got %d %s", msB.Code, msB.Body.String())
	}
	// Spoofed Microsoft issuer mismatching tid MUST be rejected 403.
	if msEvil := runUserOAuth("microsoft", "ms-evil", ""); msEvil.Code != 403 {
		t.Fatalf("microsoft issuer/tid mismatch expected 403, got %d %s", msEvil.Code, msEvil.Body.String())
	}

	// IDP-03.2: GitHub login rename (octo-old -> octo-renamed) with unchanged numeric id 900123 still signs into gmg-user!
	ghMu.Lock()
	ghLoginName = "octo-renamed"
	ghMu.Unlock()
	ghLogin := runUserOAuth("github", "gh-ok", "")
	if ghLogin.Code != 200 || decodeJSON(t, ghLogin).s("id") != "gmg-user" {
		t.Fatalf("renamed github user expected same gmg-user account, got %d %s", ghLogin.Code, ghLogin.Body.String())
	}
	githubSessCookie := cookieVal(ghLogin, "drive")
	// GitHub non-numeric id must be rejected 403.
	if ghBad := runUserOAuth("github", "gh-bad-id", ""); ghBad.Code != 403 {
		t.Fatalf("github non-numeric id expected 403, got %d %s", ghBad.Code, ghBad.Body.String())
	}

	// Independent channel disable + revokeSessions: turn GitHub OFF and OIDC ON; verify GitHub session revoked while Google session remains valid.
	pGet2 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/providers", cookieSuper, nil, nil))
	patchToggle := callDrive("PATCH", "/api/v1/admin/settings/providers", cookieSuper, jsonPayload(M{
		"version": pGet2.n("version"),
		"values": M{
			"enabled":        true,
			"revokeSessions": true,
			"items": M{
				"oidc":      M{"enabled": true, "order": 5, "region": "all", "allowRegister": false, "emailDomains": []string{}},
				"microsoft": M{"enabled": true, "order": 10, "region": "international", "allowRegister": false, "emailDomains": []string{}},
				"github":    M{"enabled": false, "order": 20, "region": "international", "allowRegister": false, "emailDomains": []string{"gh.example"}},
				"google":    M{"enabled": true, "displayName": "Google Workspace", "order": 30, "region": "international", "allowRegister": false, "emailDomains": []string{"corp.example"}},
			},
		},
	}), jsonHdr)
	if patchToggle.Code != 200 {
		t.Fatalf("independent toggle patch expected 200, got %d %s", patchToggle.Code, patchToggle.Body.String())
	}
	if r := callDrive("GET", "/api/v1/me", githubSessCookie, nil, nil); r.Code != 401 {
		t.Fatalf("disabled github session expected 401 revoked, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/me", googleSessCookie, nil, nil); r.Code != 200 {
		t.Fatalf("still-enabled google session expected 200, got %d %s", r.Code, r.Body.String())
	}
	siteAfter := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	provsAfter := siteAfter["providers"].([]any)
	gotAfter := make([]string, len(provsAfter))
	for i, item := range provsAfter {
		gotAfter[i] = M(item.(map[string]any)).s("id")
	}
	if strings.Join(gotAfter, ",") != "oidc,microsoft,google" {
		t.Fatalf("expected [oidc microsoft google] after toggling github off & oidc on, got %v", gotAfter)
	}
	privAfter := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))
	privAfterOAuth := M(privAfter["services"].(map[string]any))["oauthProviders"].([]any)
	if len(privAfterOAuth) != 3 || privAfterOAuth[0] != "oidc" || privAfterOAuth[1] != "microsoft" || privAfterOAuth[2] != "google" {
		t.Fatalf("privacy oauthProviders after disabling github expected [oidc microsoft google], got %v", privAfterOAuth)
	}

	// Generic OIDC now works end-to-end alongside Google & Microsoft.
	smtpAddr, gotMails := startFakeLoopbackSMTP(t)
	t.Setenv("DRIVE_SMTP", smtpAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.test")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)
	d.rows(`update users set email='owner@example.test',verified=true,preferences='{"language":"ja"}' where id='gmg-user'`)
	if bOidc := runUserOAuth("oidc", "oidc-bind-1", cookieUser); bOidc.Code != 200 || decodeJSON(t, bOidc).s("provider") != "oidc" {
		t.Fatalf("bind generic oidc expected 200, got %d %s", bOidc.Code, bOidc.Body.String())
	}
	// OTP-06.1: never use the provider's email or notify twice for the same binding.
	mails := gotMails()
	if len(mails) != 1 || mails[0].rcpt != "<owner@example.test>" ||
		!strings.Contains(extractPlainTextPart(t, mails[0].body), "外部アカウントが新たに連携されました") {
		t.Fatal("expected one binding notice at the verified account address")
	}
	if r := runUserOAuth("oidc", "oidc-bind-2", cookieUser); r.Code != 200 || len(gotMails()) != 1 {
		t.Fatal("repeating an existing binding must not send another notice")
	}
	if lOidc := runUserOAuth("oidc", "oidc-login-1", ""); lOidc.Code != 200 || decodeJSON(t, lOidc).s("id") != "gmg-user" {
		t.Fatalf("login generic oidc expected gmg-user, got %d %s", lOidc.Code, lOidc.Body.String())
	}

	// A revoked session must not erase the login time for its binding.
	idents = decodeJSON(t, callDrive("GET", "/api/v1/identities", cookieUser, nil, nil))["items"].([]any)
	for _, raw := range idents {
		if M(raw.(map[string]any)).s("lastUsedAt") == "" {
			t.Fatal("missing successful provider login time")
		}
	}
	for range 2 {
		if r := callDrive("DELETE", "/api/v1/identities/google", cookieUser, nil, nil); r.Code != 204 {
			t.Fatalf("unlink google: HTTP %d", r.Code)
		}
	}
	if d.one("select count(*) n from notifications where uid=$1 and message=$2", "gmg-user", "已解除快捷登录方式（google）").n("n") != 1 {
		t.Fatal("expected one security notification for one unlink")
	}
	// OTP-06.2: a rejected notification is logged without undoing the new binding.
	failAddr, closeSMTP := startMockSMTP(t, true)
	defer closeSMTP()
	t.Setenv("DRIVE_SMTP", failAddr)
	if r := runUserOAuth("google", "g-ok", cookieUser); r.Code != 200 {
		t.Fatalf("relink google: HTTP %d", r.Code)
	}
	if d.one("select count(*) n from mail_logs where actor='gmg-user' and purpose='security' and status='failed'").n("n") != 1 {
		t.Fatal("expected one failed security email log after relinking")
	}
	idents = decodeJSON(t, callDrive("GET", "/api/v1/identities", cookieUser, nil, nil))["items"].([]any)
	var relinked M
	for _, raw := range idents {
		if it := M(raw.(map[string]any)); it.s("provider") == "google" {
			relinked = it
		}
	}
	if relinked == nil || relinked["lastUsedAt"] != nil {
		t.Fatal("expected a fresh Google link without the previous binding's login")
	}

	// Global disable (like disable-idp --all) hides all buttons while preserving per-provider items config (IDP-11).
	pGet3 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/providers", cookieSuper, nil, nil))
	if r := callDrive("PATCH", "/api/v1/admin/settings/providers", cookieSuper, jsonPayload(M{
		"version": pGet3.n("version"),
		"values":  M{"enabled": false},
	}), jsonHdr); r.Code != 200 {
		t.Fatalf("global disable providers expected 200, got %d %s", r.Code, r.Body.String())
	}
	siteOff := decodeJSON(t, callDrive("GET", "/api/v1/site", "", nil, nil))
	if len(siteOff["providers"].([]any)) != 0 {
		t.Fatalf("global disable expected 0 providers on /site, got %v", siteOff["providers"])
	}
	pGet4 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/providers", cookieSuper, nil, nil))
	if !pGet4.b("perProviderMode") {
		t.Fatalf("global disable must preserve per-provider items configuration, got %v", pGet4)
	}
	var foundGoogleCustom bool
	for _, raw := range pGet4["providerCatalog"].([]any) {
		it := M(raw.(map[string]any))
		if it.s("id") == "google" && it.s("displayName") == "Google Workspace" && it.b("providerEnabled") && !it.b("enabled") {
			foundGoogleCustom = true
		}
	}
	if !foundGoogleCustom {
		t.Fatalf("expected google per-provider config preserved while globally disabled, got %v", pGet4["providerCatalog"])
	}
}
