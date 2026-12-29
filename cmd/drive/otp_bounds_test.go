// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestOtpSendCooldownIdempotencyAndFiveFailureInvalidation(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	smtpAddr, gotMails := startFakeLoopbackSMTP(t)
	t.Setenv("DRIVE_SMTP", smtpAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.test")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)
	d.rows(`update settings set vals=vals||'{"emailLogin":true}'::jsonb where section='auth'`)
	_ = seedUserSession(d, "u-otp-b", "user", 64<<20)
	d.rows("update users set email='otpb@example.test',verified=true where id='u-otp-b'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. OTP-02.1: 60s per-email cooldown rejects immediate second send.
	seedSceneProof(d, "email", "otp-send-1")
	if r := callDrive("POST", "/api/v1/email/send", "", jsonPayload(M{"email": "otpb@example.test", "purpose": "login", "nonce": "otp-send-1", "answer": "0"}), jsonHdr); r.Code != 204 {
		t.Fatalf("first OTP send expected 204, got %d %s", r.Code, r.Body.String())
	}
	if len(gotMails()) != 1 {
		t.Fatalf("expected 1 mail sent, got %d", len(gotMails()))
	}
	seedSceneProof(d, "email", "otp-send-2")
	if r := callDrive("POST", "/api/v1/email/send", "", jsonPayload(M{"email": "otpb@example.test", "purpose": "login", "nonce": "otp-send-2", "answer": "0"}), jsonHdr); r.Code != 429 || decodeJSON(t, r).s("code") != "limited" {
		t.Fatalf("OTP-02.1 immediate resend within 60s expected 429 limited, got %d %s", r.Code, r.Body.String())
	}
	if len(gotMails()) != 1 {
		t.Fatalf("cooldown-blocked send must not emit mail, got %d", len(gotMails()))
	}

	// 2. OTP-02.2: Same Idempotency-Key within 5 minutes sends only 1 email even on retries.
	d.rows("delete from login_attempts where subject like 'otp-cool:%'")
	idemHdr := map[string]string{"Content-Type": "application/json", "Idempotency-Key": "otp-idem-key-001"}
	seedSceneProof(d, "email", "otp-send-3")
	if r := callDrive("POST", "/api/v1/email/send", "", jsonPayload(M{"email": "otpb@example.test", "purpose": "login", "nonce": "otp-send-3", "answer": "0"}), idemHdr); r.Code != 204 {
		t.Fatalf("idempotent send #1 expected 204, got %d %s", r.Code, r.Body.String())
	}
	if len(gotMails()) != 2 {
		t.Fatalf("expected 2 mails after idempotent send #1, got %d", len(gotMails()))
	}
	seedSceneProof(d, "email", "otp-send-4")
	if r := callDrive("POST", "/api/v1/email/send", "", jsonPayload(M{"email": "otpb@example.test", "purpose": "login", "nonce": "otp-send-4", "answer": "0"}), idemHdr); r.Code != 204 {
		t.Fatalf("idempotent send #2 replay expected 204, got %d %s", r.Code, r.Body.String())
	}
	if len(gotMails()) != 2 {
		t.Fatalf("OTP-02.2 idempotent replay must not send duplicate mail, got %d", len(gotMails()))
	}

	// 3. OTP-03.2: No plaintext 6-digit code in DB challenges table.
	allMails := gotMails()
	mCode := regexp.MustCompile(`\b([0-9]{6})\b`).FindStringSubmatch(allMails[len(allMails)-1].body)
	if len(mCode) < 2 {
		t.Fatalf("failed to extract 6-digit OTP from %q", allMails[len(allMails)-1].body)
	}
	realCode := mCode[1]
	chRow := d.one("select digest,payload from challenges where subject='u-otp-b' and purpose='login'")
	if chRow == nil || strings.Contains(chRow.s("digest"), realCode) || strings.Contains(chRow.s("payload"), realCode) {
		t.Fatalf("OTP-03.2 plaintext code must not appear in challenges table: %v", chRow)
	}

	// 4. OTP-03.1: 5 consecutive wrong codes invalidate the OTP; 6th attempt with the CORRECT code is rejected.
	wrongCode := "000000"
	if wrongCode == realCode {
		wrongCode = "999999"
	}
	for i := 1; i <= 4; i++ {
		r := callDrive("POST", "/api/v1/login/code", "", jsonPayload(M{"email": "otpb@example.test", "code": wrongCode}), jsonHdr)
		if r.Code != 403 || decodeJSON(t, r).n("attemptsRemaining") != int64(5-i) {
			t.Fatalf("wrong OTP #%d expected 403 attemptsRemaining=%d, got %d %s", i, 5-i, r.Code, r.Body.String())
		}
	}
	r5 := callDrive("POST", "/api/v1/login/code", "", jsonPayload(M{"email": "otpb@example.test", "code": wrongCode}), jsonHdr)
	if r5.Code != 403 || decodeJSON(t, r5).s("code") != "otp_invalidated" {
		t.Fatalf("5th wrong OTP expected 403 otp_invalidated, got %d %s", r5.Code, r5.Body.String())
	}
	if r6 := callDrive("POST", "/api/v1/login/code", "", jsonPayload(M{"email": "otpb@example.test", "code": realCode}), jsonHdr); r6.Code != 403 {
		t.Fatalf("OTP-03.1 6th attempt with correct code after invalidation must be rejected 403, got %d %s", r6.Code, r6.Body.String())
	}

	// 5. OTP-02 per-email hourly limit (5/hr) rejects 6th send.
	d.rows("delete from login_attempts where subject like 'otp-cool:%'")
	d.rows("update login_attempts set failures=5,until_at=now()+interval '30 minutes' where subject=$1", "otp-em-h:"+digest("email:otpb@example.test"))
	seedSceneProof(d, "email", "otp-send-5")
	if r := callDrive("POST", "/api/v1/email/send", "", jsonPayload(M{"email": "otpb@example.test", "purpose": "login", "nonce": "otp-send-5", "answer": "0"}), jsonHdr); r.Code != 429 || decodeJSON(t, r).s("code") != "limited" {
		t.Fatalf("OTP-02 hourly email limit expected 429 limited, got %d %s", r.Code, r.Body.String())
	}
}
