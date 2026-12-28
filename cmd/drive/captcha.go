// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func randBelow(n int) int {
	x, e := rand.Int(rand.Reader, big.NewInt(int64(n)))
	must(e)
	return int(x.Int64())
}
func graphic() (string, string) {
	pixels := image.NewRGBA(image.Rect(0, 0, 168, 60))
	palette := []color.RGBA{{34, 53, 97, 255}, {38, 92, 96, 255}, {83, 42, 99, 255}}
	for y := 0; y < 60; y++ {
		for x := 0; x < 168; x++ {
			pixels.SetRGBA(x, y, color.RGBA{243, 246, 247, 255})
		}
	}
	digits := [10]int{0x7b6f, 0x2492, 0x73e7, 0x73cf, 0x5bc9, 0x79cf, 0x79ef, 0x7249, 0x7bef, 0x7bcf}
	answer := ""
	for i := 0; i < 5; i++ {
		digit := randBelow(10)
		answer += fmt.Sprint(digit)
		dy, dx := randBelow(12), randBelow(6)
		ink := palette[randBelow(len(palette))]
		for y := 0; y < 35; y++ {
			for x := 0; x < 21; x++ {
				if digits[digit]&(1<<(14-(y/7*3+x/7))) != 0 {
					pixels.SetRGBA(6+i*32+x+dx+int(3*math.Sin(float64(y+dy)/8)), 6+dy+y, ink)
				}
			}
		}
	}
	for i := 0; i < 200; i++ {
		pixels.SetRGBA(randBelow(168), randBelow(60), palette[i%3])
	}
	var buf bytes.Buffer
	must(png.Encode(&buf, pixels))
	return answer, "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

type captchaProfile struct{ Endpoint, SiteKey, Secret, KeyID, Hostname, Region string }

var captchaProviders = map[string]captchaProfile{}

func loadCaptcha() {
	if p := os.Getenv("DRIVE_CAPTCHA"); p != "" {
		configFile(p, &captchaProviders)
	}
	for name, v := range captchaProviders {
		u, e := url.Parse(v.Endpoint)
		if e != nil || u.Scheme != "https" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || v.Secret == "" || v.SiteKey == "" {
			bad()
		}
		switch name {
		case "turnstile", "hcaptcha", "recaptcha", "friendly", "geetest":
		case "tencent", "aliyun":
			if v.KeyID == "" {
				bad()
			}
		default:
			bad()
		}
	}
}
func mac(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}
func (c *request) verifyCaptcha(channel, scene, token string, v captchaProfile) bool {
	if token == "" || len(token) > 32768 {
		return false
	}
	ctx, cancel := context.WithTimeout(c.r.Context(), 3*time.Second)
	defer cancel()
	var req *http.Request
	post := func(addr, content string, body io.Reader) *http.Request {
		r, e := http.NewRequestWithContext(ctx, "POST", addr, body)
		must(e)
		r.Header.Set("Content-Type", content)
		return r
	}
	q := url.Values{"secret": {v.Secret}, "response": {token}}
	switch channel {
	case "geetest":
		lot := c.data.s("lotNumber")
		if lot == "" {
			return false
		}
		q = url.Values{"lot_number": {lot}, "captcha_output": {c.data.s("captchaOutput")}, "pass_token": {token}, "gen_time": {c.data.s("genTime")}, "sign_token": {hex.EncodeToString(mac([]byte(v.Secret), lot))}}
		req = post(v.Endpoint+"?captcha_id="+url.QueryEscape(v.SiteKey), "application/x-www-form-urlencoded", strings.NewReader(q.Encode()))
	case "friendly":
		req = post(v.Endpoint, "application/x-www-form-urlencoded", strings.NewReader(url.Values{"sitekey": {v.SiteKey}, "response": {token}}.Encode()))
		req.Header.Set("X-API-Key", v.Secret)
	case "tencent":
		body := jsonStr(M{"CaptchaType": 9, "Ticket": token, "UserIp": "127.0.0.1", "Randstr": c.data.s("randstr"), "CaptchaAppId": number(v.SiteKey), "AppSecretKey": v.Secret})
		req = post(v.Endpoint, "application/json; charset=utf-8", strings.NewReader(body))
		now := time.Now().UTC()
		date := now.Format("2006-01-02")
		stamp := fmt.Sprint(now.Unix())
		scope := date + "/captcha/tc3_request"
		headers := "content-type;host"
		canonical := "POST\n/\n\ncontent-type:application/json; charset=utf-8\nhost:" + req.URL.Host + "\n\n" + headers + "\n" + digest(body)
		key := mac(mac(mac([]byte("TC3"+v.Secret), date), "captcha"), "tc3_request")
		sig := hex.EncodeToString(mac(key, "TC3-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+digest(canonical)))
		req.Header.Set("Authorization", "TC3-HMAC-SHA256 Credential="+v.KeyID+"/"+scope+", SignedHeaders="+headers+", Signature="+sig)
		req.Header.Set("X-TC-Action", "DescribeCaptchaResult")
		req.Header.Set("X-TC-Timestamp", stamp)
		req.Header.Set("X-TC-Version", "2019-07-22")
	case "aliyun":
		body := url.Values{"CaptchaVerifyParam": {token}, "SceneId": {v.SiteKey}}.Encode()
		req = post(v.Endpoint, "application/x-www-form-urlencoded", strings.NewReader(body))
		headers := map[string]string{"host": req.URL.Host, "x-acs-action": "VerifyIntelligentCaptcha", "x-acs-content-sha256": digest(body), "x-acs-date": time.Now().UTC().Format("2006-01-02T15:04:05Z"), "x-acs-signature-nonce": id(), "x-acs-version": "2023-03-05"}
		signed := "host;x-acs-action;x-acs-content-sha256;x-acs-date;x-acs-signature-nonce;x-acs-version"
		canonical := "POST\n/\n\n"
		for _, k := range strings.Split(signed, ";") {
			canonical += k + ":" + headers[k] + "\n"
			if k != "host" {
				req.Header.Set(k, headers[k])
			}
		}
		sig := hex.EncodeToString(mac([]byte(v.Secret), "ACS3-HMAC-SHA256\n"+digest(canonical+"\n"+signed+"\n"+digest(body))))
		req.Header.Set("Authorization", "ACS3-HMAC-SHA256 Credential="+v.KeyID+",SignedHeaders="+signed+",Signature="+sig)
	default:
		if channel == "hcaptcha" {
			q.Set("sitekey", v.SiteKey)
		}
		req = post(v.Endpoint, "application/x-www-form-urlencoded", strings.NewReader(q.Encode()))
	}
	result := exchange(req)
	if v.Hostname != "" && result.s("hostname") != v.Hostname {
		return false
	}
	if result.s("action") != "" && result.s("action") != scene {
		return false
	}
	switch channel {
	case "tencent":
		m, _ := result["Response"].(map[string]any)
		return M(m).s("CaptchaCode") == "1"
	case "aliyun":
		m, _ := result["Result"].(map[string]any)
		return M(m).b("VerifyResult")
	case "geetest":
		return result.s("result") == "success"
	case "recaptcha":
		if result.has("score") {
			var n float64
			if _, e := fmt.Sscan(result.s("score"), &n); e != nil || n < 0.5 {
				return false
			}
		}
	}
	return result.b("success")
}
