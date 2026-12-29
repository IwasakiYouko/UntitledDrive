// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestInviteEmailTemplateLanguageAndMailLogMasking(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	if d.one("select v from storage_revision where v=29") == nil {
		t.Fatal("expected storage_revision=29 for mail_002.sql")
	}

	cookieSuper := seedUserSession(d, "u-invm-sup", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Validation before sending: sendEmail without exact email -> 400 email_required;
	// invalid mailLang -> 400; SMTP disabled -> 503 smtp (no orphan invite created).
	if r := callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{"sendEmail": true}), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "email_required" {
		t.Fatalf("sendEmail without email expected 400 email_required, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{"email": "badlang@example.test", "sendEmail": true, "mailLang": "fr"}), jsonHdr); r.Code != 400 {
		t.Fatalf("invalid mailLang expected 400, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{"email": "off@example.test", "sendEmail": true}), jsonHdr); r.Code != 503 || decodeJSON(t, r).s("code") != "smtp" {
		t.Fatalf("sendEmail with SMTP disabled expected 503 smtp, got %d %s", r.Code, r.Body.String())
	}
	if n := d.one("select count(*) n from challenges where purpose='invite'").n("n"); n != 0 {
		t.Fatalf("failed invite email must not leave orphan invite rows, got %d", n)
	}

	// 2. Enable loopback fake SMTP and set site fallback locale to ja (LANG-04).
	smtpAddr, gotMails := startFakeLoopbackSMTP(t)
	t.Setenv("DRIVE_SMTP", smtpAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.test")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)
	d.rows(`update settings set vals=vals||'{"siteName":"InviteBrand","locale":"ja"}'::jsonb where section='site'`)

	// 2a. Omitting mailLang uses site fallback locale (ja) and OTP-05 invite template.
	recJa := callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{
		"email":        "guest-ja@example.test",
		"expiresHours": 48,
		"sendEmail":    true,
	}), jsonHdr)
	if recJa.Code != 200 {
		t.Fatalf("invite email (site default ja) expected 200, got %d %s", recJa.Code, recJa.Body.String())
	}
	outJa := decodeJSON(t, recJa)
	if !outJa.b("emailed") || outJa.s("mailLang") != "ja" || outJa.s("url") == "" {
		t.Fatalf("expected emailed=true mailLang=ja url!=empty, got %v", outJa)
	}

	// 2b. Explicit mailLang=en overrides site fallback locale.
	recEn := callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{
		"email":        "guest-en@example.test",
		"expiresHours": 24,
		"sendEmail":    true,
		"mailLang":     "en",
	}), jsonHdr)
	if recEn.Code != 200 {
		t.Fatalf("invite email (explicit en) expected 200, got %d %s", recEn.Code, recEn.Body.String())
	}
	outEn := decodeJSON(t, recEn)
	if !outEn.b("emailed") || outEn.s("mailLang") != "en" {
		t.Fatalf("expected emailed=true mailLang=en, got %v", outEn)
	}

	mails := gotMails()
	if len(mails) != 2 {
		t.Fatalf("expected 2 invite emails captured by fake loopback SMTP, got %d", len(mails))
	}
	if !strings.Contains(mails[0].body, "InviteBrand") || !strings.Contains(mails[0].body, outJa.s("url")) || !strings.Contains(mails[0].body, "multipart/alternative") || !strings.Contains(mails[0].body, "48 時間") {
		t.Fatalf("first invite email missing expected Japanese OTP-05 content: %s", mails[0].body)
	}
	if !strings.Contains(mails[1].body, "InviteBrand") || !strings.Contains(mails[1].body, outEn.s("url")) || !strings.Contains(mails[1].body, "multipart/alternative") || !strings.Contains(mails[1].body, "24 hours") {
		t.Fatalf("second invite email missing expected English OTP-05 content: %s", mails[1].body)
	}

	// 3. ADM-13: GET /admin/smtp/logs?purpose=invite returns masked recipients only (never raw email).
	logsRec := callDrive("GET", "/api/v1/admin/smtp/logs?purpose=invite&status=sent", cookieSuper, nil, nil)
	if logsRec.Code != 200 {
		t.Fatalf("GET /admin/smtp/logs?purpose=invite expected 200, got %d %s", logsRec.Code, logsRec.Body.String())
	}
	rawBody := logsRec.Body.String()
	if strings.Contains(rawBody, "guest-ja@example.test") || strings.Contains(rawBody, "guest-en@example.test") {
		t.Fatalf("mail logs must mask recipient emails, leaked raw email in: %s", rawBody)
	}
	logsJSON := decodeJSON(t, logsRec)
	items, _ := logsJSON["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected 2 invite mail log rows, got %d (%s)", len(items), rawBody)
	}
	for _, raw := range items {
		row := M(raw.(map[string]any))
		if row.s("purpose") != "invite" || row.s("status") != "sent" || !strings.Contains(row.s("recipientMasked"), "***@example.test") {
			t.Fatalf("unexpected invite mail log row: %v", row)
		}
	}
}
