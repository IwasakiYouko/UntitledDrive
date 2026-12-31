// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestMailTemplatesFourKindsThreeLanguagesAndNoExternalResources(t *testing.T) {
	brand := "TestBrand 云盘"
	fakeLogo := &mailInlineLogo{ContentType: "image/png", Data: []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00}}
	langs := []string{"zh", "en", "ja"}
	badTokens := []string{"%s", "%d", "{{", "}}", "reset 验证码", "login 验证码", "verify 验证码", "<script", "<link", "src=\"http://", "src=\"https://"}

	checkRendered := func(t *testing.T, label, lang string, rm renderedMail) {
		t.Helper()
		if strings.TrimSpace(rm.Subject) == "" || strings.TrimSpace(rm.Text) == "" || strings.TrimSpace(rm.HTML) == "" {
			t.Fatalf("%s (%s): empty subject/text/html: %+v", label, lang, rm)
		}
		if !strings.Contains(rm.Subject, brand) || !strings.Contains(rm.Text, brand) || !strings.Contains(rm.HTML, brand) {
			t.Fatalf("%s (%s): missing site brand %q", label, lang, brand)
		}
		for _, bad := range badTokens {
			if strings.Contains(rm.Subject, bad) || strings.Contains(rm.Text, bad) || strings.Contains(rm.HTML, bad) {
				t.Fatalf("%s (%s): disallowed token %q leaked into mail", label, lang, bad)
			}
		}
		if !strings.Contains(rm.HTML, `src="cid:site-logo"`) {
			t.Fatalf("%s (%s): expected inline cid:site-logo when logo present", label, lang)
		}
		raw := buildMIMEMessage("noreply@example.test", "user@example.test", rm, fakeLogo)
		parsed, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("%s (%s): mail.ReadMessage failed: %v", label, lang, err)
		}
		mt, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
		if err != nil || mt != "multipart/alternative" {
			t.Fatalf("%s (%s): expected multipart/alternative, got %q err=%v", label, lang, mt, err)
		}
		mr := multipart.NewReader(parsed.Body, params["boundary"])
		sawPlain, sawHTML, sawInlineLogo := false, false, false
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("%s (%s): NextPart failed: %v", label, lang, err)
			}
			pmt, pparams, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
			switch pmt {
			case "text/plain":
				b, _ := io.ReadAll(part)
				if strings.TrimSpace(string(b)) != "" {
					sawPlain = true
				}
			case "multipart/related":
				rmr := multipart.NewReader(part, pparams["boundary"])
				for {
					rp, rerr := rmr.NextPart()
					if rerr == io.EOF {
						break
					}
					if rerr != nil {
						t.Fatalf("%s (%s): related NextPart failed: %v", label, lang, rerr)
					}
					rmt, _, _ := mime.ParseMediaType(rp.Header.Get("Content-Type"))
					if rmt == "text/html" {
						sawHTML = true
					} else if rmt == "image/png" && rp.Header.Get("Content-ID") == "<site-logo>" {
						sawInlineLogo = true
					}
				}
			}
		}
		if !sawPlain || !sawHTML || !sawInlineLogo {
			t.Fatalf("%s (%s): MIME structure incomplete plain=%v html=%v logo=%v", label, lang, sawPlain, sawHTML, sawInlineLogo)
		}
	}

	// 1. All 4 template categories × 3 languages (OTP-05.1, OTP-05.2, OTP-05.3).
	for _, lg := range langs {
		for _, purp := range []string{"login", "reset", "verify", "register"} {
			rm := renderMailTemplate(mailKindOTP, lg, brand, mailTemplateParams{OTPPurpose: purp, Code: "482913", ValidMinutes: 10}, true)
			checkRendered(t, "otp:"+purp, lg, rm)
			if !strings.Contains(rm.Text, "482913") || !strings.Contains(rm.Text, "10") {
				t.Fatalf("otp:%s (%s) missing code or 10-minute validity: %s", purp, lg, rm.Text)
			}
			wantIgnore := map[string]string{"zh": "请忽略", "en": "ignore", "ja": "無視"}[lg]
			if !strings.Contains(rm.Text, wantIgnore) {
				t.Fatalf("otp:%s (%s) missing ignore notice %q: %s", purp, lg, wantIgnore, rm.Text)
			}
		}
		inv := renderMailTemplate(mailKindInvite, lg, brand, mailTemplateParams{URL: "https://drive.example.test/#/invite/tok", ValidHours: 72}, true)
		checkRendered(t, "invite", lg, inv)
		if !strings.Contains(inv.Text, "https://drive.example.test/#/invite/tok") || !strings.Contains(inv.Text, "72") {
			t.Fatalf("invite (%s) missing URL or validity", lg)
		}

		rst := renderMailTemplate(mailKindResetLink, lg, brand, mailTemplateParams{URL: "https://drive.example.test/reset?token=abc", ValidMinutes: 15}, true)
		checkRendered(t, "reset_link", lg, rst)
		if !strings.Contains(rst.Text, "https://drive.example.test/reset?token=abc") || !strings.Contains(rst.Text, "15") {
			t.Fatalf("reset_link (%s) missing URL or 15m validity", lg)
		}

		for _, ev := range []string{"new_device", "login_lock", "password_reset", "identity_bound", "email_changed", "admin_email_updated", "admin_clear_totp", "account_approved"} {
			sec := renderMailTemplate(mailKindSecurity, lg, brand, mailTemplateParams{SecurityEvent: ev, DeviceBrowser: "Chrome", DeviceOS: "Linux"}, true)
			checkRendered(t, "security:"+ev, lg, sec)
		}
	}

	// 2. LANG-04 language resolution priority + real loopback SMTP delivery with site brand.
	if got := resolveMailLang("ja", "en", "zh-CN", "zh-CN"); got != "ja" {
		t.Fatalf("explicit user language ja expected ja, got %s", got)
	}
	if got := resolveMailLang("auto", "en", "ja", "zh-CN"); got != "en" {
		t.Fatalf("auto user pref with reqLang=en expected en, got %s", got)
	}
	if got := resolveMailLang("", "", "", "ja"); got != "ja" {
		t.Fatalf("fallback site locale ja expected ja, got %s", got)
	}

	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	smtpAddr, gotMails := startFakeLoopbackSMTP(t)
	t.Setenv("DRIVE_SMTP", smtpAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.test")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)
	d.rows(`update settings set vals=vals||'{"emailLogin":true}'::jsonb where section='auth'`)
	d.rows(`update settings set vals=vals||'{"siteName":"BrandTestDrive","locale":"ja"}'::jsonb where section='site'`)

	_ = seedUserSession(d, "u-ml-ja", "user", 64<<20)
	d.rows(`update users set email='ml-ja@example.test',verified=true,preferences='{"language":"ja"}'::jsonb where id='u-ml-ja'`)
	seedSceneProof(d, "email", "ml-send-ja")
	if r := callDrive("POST", "/api/v1/email/send", "", jsonPayload(M{"email": "ml-ja@example.test", "purpose": "login", "nonce": "ml-send-ja", "answer": "0", "lang": "en"}), map[string]string{"Content-Type": "application/json"}); r.Code != 204 {
		t.Fatalf("ja user OTP send expected 204, got %d %s", r.Code, r.Body.String())
	}
	mails := gotMails()
	if len(mails) != 1 || !strings.Contains(mails[0].body, "BrandTestDrive") || !strings.Contains(mails[0].body, "確認コード") || !strings.Contains(mails[0].body, "multipart/alternative") {
		t.Fatalf("expected branded Japanese multipart/alternative OTP email, got %+v", mails)
	}
}
