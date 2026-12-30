// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestCaptchaSevenChannelsVerificationReplayAndAntiDowngrade verifies CAP-01..07 / ADM-05
// using strictly loopback HTTPS synthetic verification endpoints (127.0.0.1 only, pinned
// ephemeral TLS cert, zero external network calls or real vendor credentials).
func TestCaptchaSevenChannelsVerificationReplayAndAntiDowngrade(t *testing.T) {
	// 1. Validate same-origin scriptUrl & prefix guards (CSP script-src 'self' boundary).
	for _, good := range []string{"", "/captcha/turnstile.js", "/assets/vendor/aliyun-2.0.js"} {
		if !isValidCaptchaScriptURL(good) {
			t.Fatalf("expected valid same-origin scriptUrl %q", good)
		}
	}
	for _, badURL := range []string{
		"https://challenges.cloudflare.com/turnstile/v0/api.js",
		"http://127.0.0.1/a.js",
		"//cdn.example.com/a.js",
		"captcha/rel.js",
		"/captcha/../etc/passwd",
		"/captcha/a.js?x=1",
		"/captcha/a.js#frag",
		"/captcha/a\\b.js",
		"/captcha/has space.js",
	} {
		if isValidCaptchaScriptURL(badURL) {
			t.Fatalf("expected invalid scriptUrl %q to be rejected", badURL)
		}
	}
	if !isValidCaptchaPrefix("") || !isValidCaptchaPrefix("synth-prefix-01") || isValidCaptchaPrefix(strings.Repeat("a", 65)) || isValidCaptchaPrefix("bad prefix") {
		t.Fatalf("unexpected isValidCaptchaPrefix validation result")
	}

	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()
	_, d := setupSharedDriveFixture(t)

	origProviders := captchaProviders
	origTransport := oauthTransportFunc
	origTimeout := captchaVerifyTimeout
	t.Cleanup(func() {
		captchaProviders = origProviders
		oauthTransportFunc = origTransport
		captchaVerifyTimeout = origTimeout
		rateLock.Lock()
		rates = map[string][]time.Time{}
		rateLock.Unlock()
	})

	// 2. Single loopback HTTPS synthetic server implementing all 7 verification protocols.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/turnstile":
			_ = r.ParseForm()
			tok := r.FormValue("response")
			if tok == "tok-timeout" {
				<-r.Context().Done()
				return
			}
			if tok == "tok-500" {
				w.WriteHeader(500)
				return
			}
			if r.FormValue("secret") != "ts-synth-secret" {
				_, _ = fmt.Fprint(w, `{"success":false}`)
				return
			}
			switch tok {
			case "tok-ts-test-ok":
				_, _ = fmt.Fprint(w, `{"success":true,"hostname":"drive.local","action":"test"}`)
			case "tok-ts-reg-ok":
				_, _ = fmt.Fprint(w, `{"success":true,"hostname":"drive.local","action":"register"}`)
			case "tok-ts-wrong-scene":
				_, _ = fmt.Fprint(w, `{"success":true,"hostname":"drive.local","action":"login"}`)
			case "tok-ts-wrong-host":
				_, _ = fmt.Fprint(w, `{"success":true,"hostname":"evil.example","action":"test"}`)
			default:
				_, _ = fmt.Fprint(w, `{"success":false}`)
			}
		case "/hcaptcha":
			_ = r.ParseForm()
			tok := r.FormValue("response")
			if tok == "tok-timeout" {
				<-r.Context().Done()
				return
			}
			if r.FormValue("secret") == "hc-synth-secret" && r.FormValue("sitekey") == "hc-site-key" && tok == "tok-hc-ok" {
				_, _ = fmt.Fprint(w, `{"success":true,"hostname":"drive.local"}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"success":false}`)
		case "/recaptcha":
			_ = r.ParseForm()
			tok := r.FormValue("response")
			if tok == "tok-timeout" {
				<-r.Context().Done()
				return
			}
			if r.FormValue("secret") != "rc-synth-secret" {
				_, _ = fmt.Fprint(w, `{"success":false}`)
				return
			}
			switch tok {
			case "tok-rc-ok":
				_, _ = fmt.Fprint(w, `{"success":true,"score":0.9,"action":"test"}`)
			case "tok-rc-low-score":
				_, _ = fmt.Fprint(w, `{"success":true,"score":0.2,"action":"test"}`)
			default:
				_, _ = fmt.Fprint(w, `{"success":false}`)
			}
		case "/friendly":
			_ = r.ParseForm()
			tok := r.FormValue("response")
			if tok == "tok-timeout" {
				<-r.Context().Done()
				return
			}
			if r.Header.Get("X-API-Key") == "fr-synth-secret" && r.FormValue("sitekey") == "fr-site-key" && tok == "tok-fr-ok" {
				_, _ = fmt.Fprint(w, `{"success":true}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"success":false}`)
		case "/tencent":
			var body M
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				w.WriteHeader(400)
				return
			}
			tok := body.s("Ticket")
			if tok == "tok-timeout" {
				<-r.Context().Done()
				return
			}
			auth := r.Header.Get("Authorization")
			if strings.HasPrefix(auth, "TC3-HMAC-SHA256 Credential=tc-key-id/") &&
				r.Header.Get("X-TC-Action") == "DescribeCaptchaResult" &&
				body.n("CaptchaAppId") == 1900123456 &&
				body.s("AppSecretKey") == "tc-synth-secret" &&
				body.s("Randstr") == "@rnd1" &&
				tok == "tok-tc-ok" {
				_, _ = fmt.Fprint(w, `{"Response":{"CaptchaCode":1}}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"Response":{"CaptchaCode":8}}`)
		case "/aliyun":
			_ = r.ParseForm()
			tok := r.FormValue("CaptchaVerifyParam")
			if tok == "tok-timeout" {
				<-r.Context().Done()
				return
			}
			auth := r.Header.Get("Authorization")
			if strings.HasPrefix(auth, "ACS3-HMAC-SHA256 Credential=ali-key-id,") &&
				r.Header.Get("x-acs-action") == "VerifyIntelligentCaptcha" &&
				r.FormValue("SceneId") == "ali-scene-id" &&
				tok == "tok-ali-ok" {
				_, _ = fmt.Fprint(w, `{"Result":{"VerifyResult":true}}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"Result":{"VerifyResult":false}}`)
		case "/geetest":
			_ = r.ParseForm()
			tok := r.FormValue("pass_token")
			if tok == "tok-timeout" {
				<-r.Context().Done()
				return
			}
			lot := r.FormValue("lot_number")
			wantSig := hex.EncodeToString(mac([]byte("gt-synth-secret"), lot))
			if r.URL.Query().Get("captcha_id") == "gt-captcha-id" &&
				lot == "lot-01" &&
				r.FormValue("captcha_output") == "out-01" &&
				r.FormValue("gen_time") == "1700000000" &&
				r.FormValue("sign_token") == wantSig &&
				tok == "tok-gt-ok" {
				_, _ = fmt.Fprint(w, `{"result":"success"}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"result":"fail"}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	oauthTransportFunc = func() *http.Transport {
		return &http.Transport{
			DisableKeepAlives: true,
			TLSClientConfig:   &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		}
	}

	captchaProviders = map[string]captchaProfile{
		"turnstile": {Endpoint: srv.URL + "/turnstile", SiteKey: "ts-site-key", Secret: "ts-synth-secret", Hostname: "drive.local", ScriptURL: "/captcha/synth-turnstile.js"},
		"hcaptcha":  {Endpoint: srv.URL + "/hcaptcha", SiteKey: "hc-site-key", Secret: "hc-synth-secret", Hostname: "drive.local", ScriptURL: "/captcha/synth-hcaptcha.js"},
		"recaptcha": {Endpoint: srv.URL + "/recaptcha", SiteKey: "rc-site-key", Secret: "rc-synth-secret", ScriptURL: "/captcha/synth-recaptcha.js"},
		"friendly":  {Endpoint: srv.URL + "/friendly", SiteKey: "fr-site-key", Secret: "fr-synth-secret", ScriptURL: "/captcha/synth-friendly.js"},
		"tencent":   {Endpoint: srv.URL + "/tencent", SiteKey: "1900123456", Secret: "tc-synth-secret", KeyID: "tc-key-id", ScriptURL: "/captcha/synth-tencent.js"},
		"aliyun":    {Endpoint: srv.URL + "/aliyun", SiteKey: "ali-scene-id", Secret: "ali-synth-secret", KeyID: "ali-key-id", ScriptURL: "/captcha/synth-aliyun.js", Prefix: "synth-prefix"},
		"geetest":   {Endpoint: srv.URL + "/geetest", SiteKey: "gt-captcha-id", Secret: "gt-synth-secret", ScriptURL: "/captcha/synth-geetest.js"},
	}

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	cookieSuper := seedUserSession(d, "cap-super", "superadmin", 64<<20)
	cookieAdmin := seedUserSession(d, "cap-admin", "admin", 64<<20)

	// 3. Permission & metadata contract on GET /api/v1/admin/captcha (zero secret leakage).
	if r := callDrive("GET", "/api/v1/admin/captcha", cookieAdmin, nil, nil); r.Code != 403 {
		t.Fatalf("ordinary admin GET /admin/captcha expected 403, got %d", r.Code)
	}
	listRec := callDrive("GET", "/api/v1/admin/captcha", cookieSuper, nil, nil)
	if listRec.Code != 200 {
		t.Fatalf("superadmin GET /admin/captcha expected 200, got %d %s", listRec.Code, listRec.Body.String())
	}
	rawBody := listRec.Body.String()
	for _, secret := range []string{
		"ts-synth-secret", "hc-synth-secret", "rc-synth-secret", "fr-synth-secret",
		"tc-synth-secret", "ali-synth-secret", "gt-synth-secret",
		"tc-key-id", "ali-key-id", srv.URL,
	} {
		if strings.Contains(rawBody, secret) {
			t.Fatalf("GET /admin/captcha leaked sensitive field %q in body", secret)
		}
	}
	var listResp struct {
		Items []M `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode /admin/captcha: %v", err)
	}
	byID := map[string]M{}
	for _, item := range listResp.Items {
		byID[item.s("id")] = item
	}
	for _, sp := range captchaChannelSpecs() {
		item, ok := byID[sp.ID]
		if !ok {
			t.Fatalf("missing channel %q in GET /admin/captcha", sp.ID)
		}
		if !item.b("configured") || item.s("group") != sp.Group || item.s("strength") != "S3" {
			t.Fatalf("channel %q metadata mismatch: %#v", sp.ID, item)
		}
		if item.s("scriptUrl") != "/captcha/synth-"+sp.ID+".js" || item.s("siteKey") == "" {
			t.Fatalf("channel %q public scriptUrl/siteKey missing: %#v", sp.ID, item)
		}
		if item.s("verificationStatus") != "unverified" || item.b("externalApproved") || !item.b("loopbackOnly") {
			t.Fatalf("channel %q admission flags mismatch: %#v", sp.ID, item)
		}
	}
	if byID["aliyun"].s("prefix") != "synth-prefix" {
		t.Fatalf("aliyun prefix missing: %#v", byID["aliyun"])
	}

	// 4. Test all 7 providers via POST /api/v1/admin/captcha/{id}/test: pass, reject, timeout fail-closed, upstream 500.
	type provCase struct {
		id         string
		okPayload  M
		badPayload M
		toPayload  M
	}
	cases := []provCase{
		{"turnstile", M{"token": "tok-ts-test-ok"}, M{"token": "tok-ts-wrong-host"}, M{"token": "tok-timeout"}},
		{"hcaptcha", M{"token": "tok-hc-ok"}, M{"token": "tok-hc-bad"}, M{"token": "tok-timeout"}},
		{"recaptcha", M{"token": "tok-rc-ok"}, M{"token": "tok-rc-low-score"}, M{"token": "tok-timeout"}},
		{"friendly", M{"token": "tok-fr-ok"}, M{"token": "tok-fr-bad"}, M{"token": "tok-timeout"}},
		{"tencent", M{"token": "tok-tc-ok", "randstr": "@rnd1"}, M{"token": "tok-tc-bad", "randstr": "@rnd1"}, M{"token": "tok-timeout", "randstr": "@rnd1"}},
		{"aliyun", M{"token": "tok-ali-ok"}, M{"token": "tok-ali-bad"}, M{"token": "tok-timeout"}},
		{"geetest", M{"token": "tok-gt-ok", "lotNumber": "lot-01", "captchaOutput": "out-01", "genTime": "1700000000"}, M{"token": "tok-gt-bad", "lotNumber": "lot-01", "captchaOutput": "out-01", "genTime": "1700000000"}, M{"token": "tok-timeout", "lotNumber": "lot-01", "captchaOutput": "out-01", "genTime": "1700000000"}},
	}
	captchaVerifyTimeout = 100 * time.Millisecond
	for _, tc := range cases {
		t.Run("admin_test_"+tc.id, func(t *testing.T) {
			recOK := callDrive("POST", "/api/v1/admin/captcha/"+tc.id+"/test", cookieSuper, strings.NewReader(jsonStr(tc.okPayload)), jsonHdr)
			var respOK M
			if recOK.Code != 200 || json.Unmarshal(recOK.Body.Bytes(), &respOK) != nil || !respOK.b("ok") {
				t.Fatalf("%s ok test failed: code=%d body=%s", tc.id, recOK.Code, recOK.Body.String())
			}

			recBad := callDrive("POST", "/api/v1/admin/captcha/"+tc.id+"/test", cookieSuper, strings.NewReader(jsonStr(tc.badPayload)), jsonHdr)
			var respBad M
			if recBad.Code != 200 || json.Unmarshal(recBad.Body.Bytes(), &respBad) != nil || respBad.b("ok") || respBad.s("reason") != "rejected" {
				t.Fatalf("%s reject test failed: code=%d body=%s", tc.id, recBad.Code, recBad.Body.String())
			}

			recTO := callDrive("POST", "/api/v1/admin/captcha/"+tc.id+"/test", cookieSuper, strings.NewReader(jsonStr(tc.toPayload)), jsonHdr)
			var respTO M
			if recTO.Code != 200 || json.Unmarshal(recTO.Body.Bytes(), &respTO) != nil || respTO.b("ok") || respTO.s("reason") != "timeout" {
				t.Fatalf("%s timeout fail-closed test failed: code=%d body=%s", tc.id, recTO.Code, recTO.Body.String())
			}
		})
	}
	// Upstream HTTP 500 returns upstream_error cleanly without panicking.
	rec500 := callDrive("POST", "/api/v1/admin/captcha/turnstile/test", cookieSuper, strings.NewReader(jsonStr(M{"token": "tok-500"})), jsonHdr)
	var resp500 M
	if rec500.Code != 200 || json.Unmarshal(rec500.Body.Bytes(), &resp500) != nil || resp500.b("ok") || resp500.s("reason") != "upstream_error" {
		t.Fatalf("turnstile 500 test failed: code=%d body=%s", rec500.Code, rec500.Body.String())
	}
	// Configured + test-only captcha channels must NOT appear on /pages/privacy before being assigned to a scene (LEG-03.1).
	privCapPre := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))
	if got := M(privCapPre["services"].(map[string]any))["captchaChannels"].([]any); len(got) != 0 {
		t.Fatalf("configured/tested-only captcha channels must not appear on /pages/privacy, got %v", got)
	}

	// 5. Configure scene routing via PATCH /api/v1/admin/settings/captcha and verify GET /api/v1/captcha.
	curCfgRec := callDrive("GET", "/api/v1/admin/settings/captcha", cookieSuper, nil, nil)
	if curCfgRec.Code != 200 {
		t.Fatalf("GET /admin/settings/captcha failed: %d %s", curCfgRec.Code, curCfgRec.Body.String())
	}
	var curCfg M
	if err := json.Unmarshal(curCfgRec.Body.Bytes(), &curCfg); err != nil {
		t.Fatalf("decode captcha settings: %v", err)
	}
	patchRec := callDrive("PATCH", "/api/v1/admin/settings/captcha", cookieSuper, strings.NewReader(jsonStr(M{
		"version": curCfg.n("version"),
		"values": M{
			"mode":   "local",
			"attack": false,
			"routes": M{
				"register": "turnstile",
				"login":    "aliyun",
				"unlock":   "geetest",
				"email":    "local",
				"reset":    "local",
			},
		},
	})), jsonHdr)
	if patchRec.Code != 200 {
		t.Fatalf("PATCH /admin/settings/captcha failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	// Privacy disclosure reflects strictly active routed channels in canonical order (excludes local & unselected channels).
	privCapActive := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))
	if got := M(privCapActive["services"].(map[string]any))["captchaChannels"].([]any); len(got) != 3 || got[0] != "turnstile" || got[1] != "aliyun" || got[2] != "geetest" {
		t.Fatalf("privacy captchaChannels expected [turnstile aliyun geetest], got %v", got)
	}

	getChallenge := func(scene, extraQuery string) M {
		t.Helper()
		rec := callDrive("GET", "/api/v1/captcha?scene="+scene+extraQuery, "", nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /captcha?scene=%s failed: %d %s", scene, rec.Code, rec.Body.String())
		}
		var out M
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode /captcha: %v", err)
		}
		return out
	}

	// Anti-downgrade check: even with ?mode=image, routed external scene never returns image/pow.
	chReg := getChallenge("register", "&mode=image")
	if chReg.s("provider") != "turnstile" || chReg.s("siteKey") != "ts-site-key" || chReg.s("scriptUrl") != "/captcha/synth-turnstile.js" || chReg.s("nonce") == "" || chReg.s("image") != "" || chReg.n("bits") != 0 {
		t.Fatalf("unexpected external register challenge: %#v", chReg)
	}
	chLogin := getChallenge("login", "")
	if chLogin.s("provider") != "aliyun" || chLogin.s("siteKey") != "ali-scene-id" || chLogin.s("scriptUrl") != "/captcha/synth-aliyun.js" || chLogin.s("prefix") != "synth-prefix" {
		t.Fatalf("unexpected external login challenge: %#v", chLogin)
	}
	chEmail := getChallenge("email", "")
	if chEmail.s("provider") != "" || chEmail.n("bits") == 0 {
		t.Fatalf("expected local PoW for email scene, got: %#v", chEmail)
	}

	// 6. End-to-end proof("register"): pass -> replay rejected -> cross-scene rejected -> timeout rejected -> forged PoW rejected.
	postReg := func(nonce, answer string) (int, M) {
		t.Helper()
		rec := callDrive("POST", "/api/v1/register", "", strings.NewReader(jsonStr(M{
			"invite": "nonexistent-synth-invite",
			"nonce":  nonce,
			"answer": answer,
		})), jsonHdr)
		var out M
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// Valid external token passes proof("register") and reaches invite lookup (404 invite_invalid).
	code, body := postReg(chReg.s("nonce"), "tok-ts-reg-ok")
	if code != 404 || body.s("code") != "invite_invalid" {
		t.Fatalf("valid external register proof expected 404 invite_invalid, got %d %#v", code, body)
	}

	// Replay same external token with a brand-new nonce must be rejected (CAP-07.1), even though previous POST rolled back on 404.
	chReg2 := getChallenge("register", "")
	code, body = postReg(chReg2.s("nonce"), "tok-ts-reg-ok")
	if code != 403 || body.s("code") != "challenge_required" {
		t.Fatalf("replayed external token expected 403 challenge_required, got %d %#v", code, body)
	}

	// Cross-scene action token ("login" submitted to "register") must be rejected (CAP-03.2 / CAP-07.2).
	chReg3 := getChallenge("register", "")
	code, body = postReg(chReg3.s("nonce"), "tok-ts-wrong-scene")
	if code != 403 || body.s("code") != "challenge_required" {
		t.Fatalf("cross-scene token expected 403 challenge_required, got %d %#v", code, body)
	}

	// Timeout on verification must fail closed (CAP-06.1).
	chReg4 := getChallenge("register", "")
	code, body = postReg(chReg4.s("nonce"), "tok-timeout")
	if code != 403 || body.s("code") != "challenge_required" {
		t.Fatalf("timed-out external token expected 403 challenge_required, got %d %#v", code, body)
	}

	// Forged local answer against external challenge must be rejected (CAP-05.2).
	chReg5 := getChallenge("register", "")
	code, body = postReg(chReg5.s("nonce"), "000000")
	if code != 403 || body.s("code") != "challenge_required" {
		t.Fatalf("forged local answer against external route expected 403 challenge_required, got %d %#v", code, body)
	}

	// 7. Duplicate-scene selection deduplicates cleanly and removed channels disappear from /pages/privacy immediately.
	curCfg2 := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/captcha", cookieSuper, nil, nil))
	patchDedup := callDrive("PATCH", "/api/v1/admin/settings/captcha", cookieSuper, strings.NewReader(jsonStr(M{
		"version": curCfg2.n("version"),
		"values": M{
			"mode":   "local",
			"attack": false,
			"routes": M{
				"register": "turnstile",
				"login":    "turnstile",
				"unlock":   "local",
				"email":    "local",
				"reset":    "local",
			},
		},
	})), jsonHdr)
	if patchDedup.Code != 200 {
		t.Fatalf("PATCH dedup captcha routes failed: %d %s", patchDedup.Code, patchDedup.Body.String())
	}
	privCapDedup := decodeJSON(t, callDrive("GET", "/api/v1/pages/privacy", "", nil, nil))
	if got := M(privCapDedup["services"].(map[string]any))["captchaChannels"].([]any); len(got) != 1 || got[0] != "turnstile" {
		t.Fatalf("privacy captchaChannels expected deduplicated [turnstile], got %v", got)
	}
}
