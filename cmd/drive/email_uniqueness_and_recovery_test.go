// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestEmailUniquenessAdminEditAndRecoveryResetLink(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	smtpAddr, gotMails := startFakeLoopbackSMTP(t)
	t.Setenv("DRIVE_SMTP", smtpAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.test")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)

	supTok := seedUserSession(d, "u-em-sup", "superadmin", 64<<20)
	u1Tok := seedUserSession(d, "u-em-1", "user", 64<<20)
	d.rows("update users set email='old1@example.test',verified=true where id='u-em-1'")
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-em-2','em2','EM Two','taken-unv@example.test',false,$1,'user',$2)", passwordOp("StrongPwd!2026", ""), int64(64<<20))
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-em-lost','emlost','Lost OAuth','',false,'','user',$1)", int64(64<<20))
	d.rows("insert into identities(provider,subject,uid) values('oauth2','sub-lost-1','u-em-lost')")
	lostOAuthTok := id()
	d.rows("insert into sessions(id,digest,uid,agent,method,expires) values('s-lost-oa',$1,'u-em-lost','test','oauth2',now()+interval '7 days')", digest(lostOAuthTok))
	lostOAuthCookie := seal(lostOAuthTok)
	if r := callDrive("GET", "/api/v1/me", lostOAuthCookie, nil, nil); r.Code != 200 {
		t.Fatalf("lost oauth session must be active before unbind, got %d", r.Code)
	}

	// 1. ACC-06 & ACC-12: Self-service email send/verify rejects another user's email (even unverified!) with 409 conflict ("该邮箱不可用").
	seedSceneProof(d, "email", "em-dup-send")
	if r := callDrive("POST", "/api/v1/email/send", u1Tok, jsonPayload(M{"email": "TAKEN-UNV@example.test", "purpose": "verify", "nonce": "em-dup-send", "answer": "0"}), jsonHdr); r.Code != 409 || decodeJSON(t, r).s("code") != "conflict" {
		t.Fatalf("ACC-06 /email/send duplicate email expected 409 conflict, got %d %s", r.Code, r.Body.String())
	}
	d.rows("insert into challenges(digest,purpose,subject,expires) values($1,'verify','u-em-1',now()+interval '10 minutes')", digest("verify:u-em-1:taken-unv@example.test:123456"))
	if r := callDrive("POST", "/api/v1/email/verify", u1Tok, jsonPayload(M{"email": "taken-unv@example.test", "code": "123456"}), jsonHdr); r.Code != 409 || decodeJSON(t, r).s("code") != "conflict" {
		t.Fatalf("ACC-06 /email/verify duplicate email expected 409 conflict, got %d %s", r.Code, r.Body.String())
	}

	// 2. ACC-12 L440: Admin editing another user's email requires CR-06 recent auth, checks uniqueness,
	//    sets verified=false, notifies user in-app, and emails the previous verified email.
	d.rows("update sessions set renewed=now()-interval '15 minutes' where uid='u-em-sup'")
	if r := callDrive("PATCH", "/api/v1/admin/users/u-em-1", supTok, jsonPayload(M{"email": "fresh1@example.test"}), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "reauth" {
		t.Fatalf("admin email edit without recent auth expected 403 reauth, got %d %s", r.Code, r.Body.String())
	}
	d.rows("update sessions set renewed=now() where uid='u-em-sup'")
	if r := callDrive("PATCH", "/api/v1/admin/users/u-em-1", supTok, jsonPayload(M{"email": "taken-unv@example.test"}), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "email_in_use" {
		t.Fatalf("admin duplicate email edit expected 400 email_in_use, got %d %s", r.Code, r.Body.String())
	}
	ed := callDrive("PATCH", "/api/v1/admin/users/u-em-1", supTok, jsonPayload(M{"email": "Fresh1@Example.Test"}), jsonHdr)
	edUser := decodeJSON(t, ed)
	if ed.Code != 200 || edUser.s("email") != "fresh1@example.test" || edUser.b("verified") {
		t.Fatalf("admin email edit expected 200 lowercased unverified email, got %d %v", ed.Code, edUser)
	}
	if d.one("select id from audit where actor='u-em-sup' and action='admin-user-email-update' and target='u-em-1'") == nil {
		t.Fatal("expected admin-user-email-update audit record")
	}
	mails := gotMails()
	if len(mails) != 1 || !strings.Contains(mails[0].rcpt, "old1@example.test") {
		t.Fatalf("ACC-12 L440 expected security notice sent to previous verified email, got %+v", mails)
	}

	// 3. ACC-12.4 & AUTH-09: Passwordless + emailless OAuth account cannot issue reset link until admin sets email;
	//    unverified email rejects sendEmail=true; issuing with unbindProvider atomically unbinds lost identity & recovers account.
	if r := callDrive("POST", "/api/v1/admin/users/u-em-lost/reset", supTok, jsonPayload(M{"reason": "lost oauth"}), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "email_required" {
		t.Fatalf("AUTH-09 passwordless+emailless reset expected 400 email_required, got %d %s", r.Code, r.Body.String())
	}
	if r := callDrive("PATCH", "/api/v1/admin/users/u-em-lost", supTok, jsonPayload(M{"email": "recover-lost@example.test"}), jsonHdr); r.Code != 200 {
		t.Fatalf("admin set email on lost oauth user expected 200, got %d %s", r.Code, r.Body.String())
	}
	unlinkNotices := func() int64 {
		return d.one("select count(*) n from notifications where uid=$1 and message=$2", "u-em-lost", "管理员已解除快捷登录方式（oauth2）").n("n")
	}
	if r := callDrive("POST", "/api/v1/admin/users/u-em-lost/reset", supTok, jsonPayload(M{"reason": "send unverified", "sendEmail": true, "unbindProvider": "oauth2"}), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "email_unverified" {
		t.Fatalf("AUTH-09 sendEmail to unverified email expected 400 email_unverified, got %d %s", r.Code, r.Body.String())
	}
	if unlinkNotices() != 0 {
		t.Fatal("rolled-back recovery sent an unlink notification")
	}
	det := decodeJSON(t, callDrive("GET", "/api/v1/admin/users/u-em-lost", supTok, nil, nil))
	if idents, ok := det["identities"].([]any); !ok || len(idents) != 1 {
		t.Fatalf("GET /admin/users/:id expected bound identities list, got %v", det["identities"])
	}
	rec := callDrive("POST", "/api/v1/admin/users/u-em-lost/reset", supTok, jsonPayload(M{"reason": "核实身份恢复并解绑旧身份", "unbindProvider": "oauth2"}), jsonHdr)
	recBody := decodeJSON(t, rec)
	if rec.Code != 200 || recBody.s("token") == "" || recBody.s("unboundProvider") != "oauth2" {
		t.Fatalf("ACC-12.4 recovery reset with unbindProvider expected 200, got %d %v", rec.Code, recBody)
	}
	if d.one("select provider from identities where uid='u-em-lost' and provider='oauth2'") != nil {
		t.Fatal("lost oauth2 identity must be removed")
	}
	if r := callDrive("GET", "/api/v1/me", lostOAuthCookie, nil, nil); r.Code != 401 {
		t.Fatalf("session tied to unbound oauth2 identity must be detached, got %d", r.Code)
	}
	if unlinkNotices() != 1 {
		t.Fatal("expected one unlink notification for the affected user")
	}
	if r := callDrive("POST", "/api/v1/admin/users/u-em-lost/reset", supTok, jsonPayload(M{"unbindProvider": "oauth2"}), jsonHdr); r.Code != 404 || unlinkNotices() != 1 {
		t.Fatal("repeated recovery must not send another unlink notification")
	}
	// Complete password setup via the issued 15-min token and sign in with email + password.
	if r := callDrive("POST", "/api/v1/reset", "", jsonPayload(M{"token": recBody.s("token"), "password": "RecoveredPwd!2026"}), jsonHdr); r.Code != 204 {
		t.Fatalf("complete recovery reset expected 204, got %d %s", r.Code, r.Body.String())
	}
	if len(gotMails()) != len(mails) {
		t.Fatal("password reset must not email an unverified address")
	}
	if r := callDrive("POST", "/api/v1/login", "", jsonPayload(M{"username": "recover-lost@example.test", "password": "RecoveredPwd!2026"}), jsonHdr); r.Code != 200 {
		t.Fatalf("ACC-12.4 login with admin-set email + recovered password expected 200, got %d %s", r.Code, r.Body.String())
	}

	// 4. AUTH-09 sendEmail=true succeeds for verified email and delivers reset link over SMTP.
	d.rows("update users set verified=true where id='u-em-1'")
	mailRec := callDrive("POST", "/api/v1/admin/users/u-em-1/reset", supTok, jsonPayload(M{"reason": "verified email delivery", "sendEmail": true}), jsonHdr)
	mailBody := decodeJSON(t, mailRec)
	if mailRec.Code != 200 || !mailBody.b("emailed") {
		t.Fatalf("AUTH-09 sendEmail on verified user expected 200 emailed=true, got %d %v", mailRec.Code, mailBody)
	}
	mails = gotMails()
	if len(mails) != 2 || !strings.Contains(mails[1].rcpt, "fresh1@example.test") || !strings.Contains(mails[1].body, mailBody.s("token")) {
		t.Fatalf("AUTH-09 expected reset link email to fresh1@example.test, got %+v", mails)
	}

	// OTP-06.1: only a committed reset sends the account owner a separate notice.
	d.rows(`update users set preferences='{"language":"en"}' where id='u-em-1'`)
	reset := func(p string) int {
		return callDrive("POST", "/api/v1/reset", "", jsonPayload(M{"token": mailBody.s("token"), "password": p}), jsonHdr).Code
	}
	if reset("") != 400 || len(gotMails()) != len(mails) {
		t.Fatal("rejected reset must not send a security email")
	}
	if reset(id()) != 204 {
		t.Fatal("verified account password reset failed")
	}
	after := gotMails()
	if len(after) != len(mails)+1 || after[len(mails)].rcpt != "<fresh1@example.test>" ||
		!strings.Contains(extractPlainTextPart(t, after[len(mails)].body), "Your account password was reset") {
		t.Fatal("expected one password reset notice at the verified account address")
	}
}
