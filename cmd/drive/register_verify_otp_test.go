// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"regexp"
	"strings"
	"testing"
	"time"
)

func extractPlainTextPart(t *testing.T, raw string) string {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader([]byte(raw)))
	if err != nil {
		t.Fatalf("mail.ReadMessage: %v", err)
	}
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mt, "multipart/") {
		b, _ := io.ReadAll(msg.Body)
		return string(b)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("NextPart: %v", err)
		}
		pmt, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		if pmt == "text/plain" {
			b, _ := io.ReadAll(p)
			return string(b)
		}
	}
	t.Fatalf("text/plain part not found in MIME email")
	return ""
}

func TestRegisterAutoVerificationEmailAndCrossPurposeIsolation(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	cookieSuper := seedUserSession(d, "u-regotp-sup", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. ACC-02.4: When SMTP is disabled, active invite registration succeeds without requiring or queuing email verification.
	invOff := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{}), jsonHdr))
	seedRegisterProof(d, "reg-otp-off")
	recOff := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username":     "reg_no_smtp",
		"email":        "nosmtp@example.test",
		"password":     "RegNoSmtp-Pass-2026!",
		"invite":       invOff.s("token"),
		"nonce":        "reg-otp-off",
		"answer":       "0",
		"termsVersion": 0,
	}), jsonHdr)
	if recOff.Code != 200 {
		t.Fatalf("ACC-02.4 register with SMTP off expected 200, got %d %s", recOff.Code, recOff.Body.String())
	}
	uOff := decodeJSON(t, recOff)
	if uOff.b("verificationEmailQueued") || uOff.b("verified") {
		t.Fatalf("SMTP off must not queue verification email or auto-verify: %v", uOff)
	}
	if n := d.one("select count(*) n from challenges where purpose='verify' and subject=$1", uOff.s("id")).n("n"); n != 0 {
		t.Fatalf("SMTP off must not create verify challenge, got %d", n)
	}

	// 2. ACC-02: Enable loopback mock SMTP -> active invite registration auto-sends registration verification OTP email.
	smtpAddr, gotMails := startFakeLoopbackSMTP(t)
	t.Setenv("DRIVE_SMTP", smtpAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.test")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)
	d.rows(`update settings set vals=vals||'{"siteName":"RegVerifyDrive"}'::jsonb where section='site'`)

	invOn := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{}), jsonHdr))
	seedRegisterProof(d, "reg-otp-on")
	recOn := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username":     "reg_with_smtp",
		"email":        "withsmtp@example.test",
		"password":     "RegWithSmtp-Pass-2026!",
		"invite":       invOn.s("token"),
		"nonce":        "reg-otp-on",
		"answer":       "0",
		"termsVersion": 0,
		"termsLang":    "ja",
	}), jsonHdr)
	if recOn.Code != 200 {
		t.Fatalf("ACC-02 register with SMTP on expected 200, got %d %s", recOn.Code, recOn.Body.String())
	}
	uOn := decodeJSON(t, recOn)
	if !uOn.b("verificationEmailQueued") || uOn.b("verified") {
		t.Fatalf("ACC-02 active register with SMTP on expected verificationEmailQueued=true, verified=false: %v", uOn)
	}
	regCookie := ""
	for _, sc := range recOn.Result().Cookies() {
		if sc.Name == "drive" && sc.Value != "" {
			regCookie = sc.Value
		}
	}
	if regCookie == "" {
		t.Fatal("active registration must return drive session cookie")
	}
	mails := gotMails()
	if len(mails) != 1 {
		t.Fatalf("expected 1 auto registration verification email, got %d", len(mails))
	}
	plainBody := extractPlainTextPart(t, mails[0].body)
	if !strings.Contains(plainBody, "RegVerifyDrive") || !strings.Contains(plainBody, "アカウント登録確認") {
		t.Fatalf("expected branded Japanese registration-verify email, got: %s", plainBody)
	}
	codeMatch := regexp.MustCompile(`\b([0-9]{6})\b`).FindStringSubmatch(plainBody)
	if len(codeMatch) < 2 {
		t.Fatalf("could not extract 6-digit OTP code from registration email: %s", plainBody)
	}
	otpCode := codeMatch[1]
	if n := d.one("select count(*) n from mail_logs where purpose='verify' and status='sent' and actor=$1", uOn.s("id")).n("n"); n != 1 {
		t.Fatalf("expected 1 sent verify mail_logs entry for registering user, got %d", n)
	}

	// 3. ACC-04.2: Registration verification code MUST NOT work for password reset (cross-purpose blocked).
	seedSceneProof(d, "reset", "reg-otp-xpurp")
	if r := callDrive("POST", "/api/v1/reset", "", jsonPayload(M{
		"email":    "withsmtp@example.test",
		"code":     otpCode,
		"password": "Another-Strong-Password-99!",
		"nonce":    "reg-otp-xpurp",
		"answer":   "0",
	}), jsonHdr); r.Code != 403 {
		t.Fatalf("ACC-04.2 registration-verify OTP used for /reset expected 403, got %d %s", r.Code, r.Body.String())
	}

	// 4. ACC-04: Fresh registration session verifies email directly with the auto-sent 6-digit OTP code.
	if r := callDrive("POST", "/api/v1/email/verify", regCookie, jsonPayload(M{
		"email": "withsmtp@example.test",
		"code":  otpCode,
	}), jsonHdr); r.Code != 204 {
		t.Fatalf("POST /email/verify with auto-sent registration code expected 204, got %d %s", r.Code, r.Body.String())
	}
	if !d.one("select verified from users where id=$1", uOn.s("id")).b("verified") {
		t.Fatal("user email should be verified=true after confirming auto-sent registration code")
	}

	// 5. Pending approval public registration does NOT auto-send verification OTP before approval.
	d.rows(`update settings set vals=vals||'{"registration":true,"approval":true}'::jsonb where section='auth'`)
	seedRegisterProof(d, "reg-otp-pend")
	recPend := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username":     "reg_pending_u",
		"email":        "pendingreg@example.test",
		"password":     "RegPending-Pass-2026!",
		"nonce":        "reg-otp-pend",
		"answer":       "0",
		"termsVersion": 0,
	}), jsonHdr)
	if recPend.Code != 200 || decodeJSON(t, recPend).s("status") != "pending" {
		t.Fatalf("pending registration expected 200 status=pending, got %d %s", recPend.Code, recPend.Body.String())
	}
	if len(gotMails()) != 1 {
		t.Fatalf("pending registration must not auto-send verification OTP, total mails=%d", len(gotMails()))
	}
}
