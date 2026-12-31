// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type capturedMail struct {
	rcpt string
	body string
}

func startFakeLoopbackSMTP(t *testing.T) (string, func() []capturedMail) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback smtp: %v", err)
	}
	var mu sync.Mutex
	var msgs []capturedMail
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				r := bufio.NewReader(c)
				_, _ = fmt.Fprintf(c, "220 localhost ESMTP\r\n")
				var rcpt string
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					upper := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
						_, _ = fmt.Fprintf(c, "250 localhost\r\n")
					case strings.HasPrefix(upper, "MAIL FROM:"):
						_, _ = fmt.Fprintf(c, "250 OK\r\n")
					case strings.HasPrefix(upper, "RCPT TO:"):
						rcpt = strings.TrimSpace(line[len("RCPT TO:"):])
						_, _ = fmt.Fprintf(c, "250 OK\r\n")
					case upper == "DATA":
						_, _ = fmt.Fprintf(c, "354 End data with <CR><LF>.<CR><LF>\r\n")
						var body strings.Builder
						for {
							dl, derr := r.ReadString('\n')
							if derr != nil {
								return
							}
							if strings.TrimRight(dl, "\r\n") == "." {
								break
							}
							body.WriteString(dl)
						}
						mu.Lock()
						msgs = append(msgs, capturedMail{rcpt: rcpt, body: body.String()})
						mu.Unlock()
						_, _ = fmt.Fprintf(c, "250 OK\r\n")
					case upper == "QUIT":
						_, _ = fmt.Fprintf(c, "221 Bye\r\n")
						return
					default:
						_, _ = fmt.Fprintf(c, "250 OK\r\n")
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().String(), func() []capturedMail {
		mu.Lock()
		defer mu.Unlock()
		out := make([]capturedMail, len(msgs))
		copy(out, msgs)
		return out
	}
}

func TestAccountEmailChangeAndDisabledOwnerSecurity(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	smtpAddr, gotMails := startFakeLoopbackSMTP(t)
	t.Setenv("DRIVE_SMTP", smtpAddr)
	t.Setenv("DRIVE_FROM", "noreply@example.test")
	d.rows(`update settings set vals=vals||'{"enabled":true}'::jsonb where section='smtp'`)

	// Seed user with verified old email and 2 active sessions (current + other device).
	d.rows("insert into users(id,username,display_name,email,verified,password,role,quota) values('u-acc','accuser','Acc User','old-acc@example.test',true,'invalid','user',$1)", int64(64<<20))
	tok1, tok2 := id(), id()
	d.rows("insert into sessions(id,digest,uid,method,agent,renewed,expires) values($1,$2,'u-acc','password','dev-1',now(),now()+interval '1 hour')", id(), digest(tok1))
	d.rows("insert into sessions(id,digest,uid,method,agent,renewed,expires) values($1,$2,'u-acc','password','dev-2',now(),now()+interval '1 hour')", id(), digest(tok2))
	cookie1, cookie2 := seal(tok1), seal(tok2)

	cookieSup1 := seedUserSession(d, "u-sup1", "superadmin", 64<<20)
	_ = seedUserSession(d, "u-sup2", "superadmin", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. ACC-06: Changing verified email revokes other sessions, keeps current session,
	//    notifies old verified email via SMTP & writes in-app security notification.
	newEmail := "new-acc@example.test"
	verifyCode := "135791"
	d.rows("insert into challenges(digest,purpose,subject,expires) values($1,'verify','u-acc',now()+interval '10 minutes')",
		digest("verify:u-acc:"+newEmail+":"+verifyCode))
	verRec := callDrive("POST", "/api/v1/email/verify", cookie1,
		jsonPayload(M{"email": newEmail, "code": verifyCode}), jsonHdr)
	if verRec.Code != 204 {
		t.Fatalf("email verify change expected 204, got %d %s", verRec.Code, verRec.Body.String())
	}
	if cur := callDrive("GET", "/api/v1/me", cookie1, nil, nil); cur.Code != 200 || decodeJSON(t, cur).s("email") != newEmail {
		t.Fatalf("current session must stay active with new email, got %d %s", cur.Code, cur.Body.String())
	}
	if other := callDrive("GET", "/api/v1/me", cookie2, nil, nil); other.Code != 401 {
		t.Fatalf("ACC-06.3 other device session must be revoked after email change, got %d", other.Code)
	}
	mails := gotMails()
	foundOldNotice := false
	for _, m := range mails {
		if strings.Contains(m.rcpt, "old-acc@example.test") && strings.Contains(m.body, "邮箱已更换") && strings.Contains(m.body, "联系管理员") {
			foundOldNotice = true
			break
		}
	}
	if !foundOldNotice {
		t.Fatalf("ACC-06.2 expected security email to old verified address, got %+v", mails)
	}
	if d.one("select id from notifications where uid='u-acc' and message like '%绑定邮箱已更换%'") == nil {
		t.Fatalf("expected in-app security notification after email change")
	}

	t.Run("unverified_old_email", func(t *testing.T) {
		const uid, next = "acc-unverified", "changed@example.test"
		current := seedUserSession(d, uid, "user", 64<<20)
		d.rows("update users set email='unverified@example.test',verified=false where id=$1", uid)
		other := id()
		d.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,$3,'password','other',now()+interval '1 hour')", id(), digest(other), uid)
		d.rows("insert into challenges(digest,purpose,subject,expires) values($1,'verify',$2,now()+interval '10 minutes')",
			digest("verify:"+uid+":"+next+":"+verifyCode), uid)
		if r := callDrive("POST", "/api/v1/email/verify", current, jsonPayload(M{"email": next, "code": verifyCode}), jsonHdr); r.Code != 204 {
			t.Fatalf("change from unverified email: expected 204, got %d", r.Code)
		}
		if r := callDrive("GET", "/api/v1/me", current, nil, nil); r.Code != 200 || decodeJSON(t, r).s("email") != next {
			t.Fatal("current session must retain access with the new email")
		}
		if r := callDrive("GET", "/api/v1/me", seal(other), nil, nil); r.Code != 401 {
			t.Fatalf("ACC-06.3 other session must expire even when old email was unverified, got %d", r.Code)
		}
		if len(gotMails()) != len(mails) {
			t.Fatal("unverified old address must not receive a change notice")
		}
	})

	// 2. ACC-08.1: Disabling owner makes public share links, direct downloads & folder bundle return 410 gone.
	d.rows("insert into files(id,owner,name,kind,author) values('acc-fld','u-acc','AccDocs','folder','u-acc')")
	up := callDrive("POST", "/api/upload/tus", cookie1, nil, map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   "0",
		"Upload-Metadata": tusMeta(map[string]string{"filename": "note.txt", "parentId": "acc-fld"}),
	})
	if up.Code != 201 {
		t.Fatalf("seed file upload failed: %d %s", up.Code, up.Body.String())
	}
	fileID := up.Header().Get("Upload-File-Id")
	linkFile := callDrive("POST", "/api/v1/links", cookie1, jsonPayload(M{"fileId": fileID, "direct": true}), jsonHdr)
	if linkFile.Code != 200 {
		t.Fatalf("create file link failed: %d %s", linkFile.Code, linkFile.Body.String())
	}
	fileTok := decodeJSON(t, linkFile).s("token")
	linkFld := callDrive("POST", "/api/v1/links", cookie1, jsonPayload(M{"fileId": "acc-fld"}), jsonHdr)
	if linkFld.Code != 200 {
		t.Fatalf("create folder link failed: %d %s", linkFld.Code, linkFld.Body.String())
	}
	fldTok := decodeJSON(t, linkFld).s("token")

	if r := callDrive("GET", "/api/v1/public/"+fileTok, "", nil, nil); r.Code != 200 {
		t.Fatalf("active owner public link expected 200, got %d", r.Code)
	}
	if r := callDrive("GET", "/d/"+fileTok, "", nil, nil); r.Code != 200 {
		t.Fatalf("active owner direct link expected 200, got %d", r.Code)
	}

	// Disable u-acc.
	dis := callDrive("PATCH", "/api/v1/admin/users/u-acc", cookieSup1, jsonPayload(M{"status": "disabled"}), jsonHdr)
	if dis.Code != 200 {
		t.Fatalf("disable user expected 200, got %d %s", dis.Code, dis.Body.String())
	}
	if sess := callDrive("GET", "/api/v1/me", cookie1, nil, nil); sess.Code != 401 {
		t.Fatalf("disabled user session must be revoked immediately, got %d", sess.Code)
	}
	if pub := callDrive("GET", "/api/v1/public/"+fileTok, "", nil, nil); pub.Code != 410 || decodeJSON(t, pub).s("code") != "gone" {
		t.Fatalf("ACC-08.1 disabled owner public link expected 410 gone, got %d %s", pub.Code, pub.Body.String())
	}
	if dirDL := callDrive("GET", "/d/"+fileTok, "", nil, nil); dirDL.Code != 410 || decodeJSON(t, dirDL).s("code") != "gone" {
		t.Fatalf("ACC-08.1 disabled owner direct link expected 410 gone, got %d %s", dirDL.Code, dirDL.Body.String())
	}
	if fldDL := callDrive("GET", "/api/v1/public/"+fldTok+"/download", "", nil, nil); fldDL.Code != 410 || decodeJSON(t, fldDL).s("code") != "gone" {
		t.Fatalf("ACC-08.1 disabled owner public folder bundle expected 410 gone, got %d %s", fldDL.Code, fldDL.Body.String())
	}

	// Re-enabling restores public link access.
	if en := callDrive("PATCH", "/api/v1/admin/users/u-acc", cookieSup1, jsonPayload(M{"status": "active"}), jsonHdr); en.Code != 200 {
		t.Fatalf("re-enable user expected 200, got %d %s", en.Code, en.Body.String())
	}
	if pubBack := callDrive("GET", "/api/v1/public/"+fileTok, "", nil, nil); pubBack.Code != 200 {
		t.Fatalf("re-enabled owner public link expected 200, got %d", pubBack.Code)
	}

	// 3. ACC-08.2: Last active superadmin cannot be disabled, demoted, or deleted.
	if disSup2 := callDrive("PATCH", "/api/v1/admin/users/u-sup2", cookieSup1, jsonPayload(M{"status": "disabled"}), jsonHdr); disSup2.Code != 200 {
		t.Fatalf("disabling second superadmin while first stays active expected 200, got %d %s", disSup2.Code, disSup2.Body.String())
	}
	if selfDis := callDrive("PATCH", "/api/v1/admin/users/u-sup1", cookieSup1, jsonPayload(M{"status": "disabled"}), jsonHdr); selfDis.Code != 403 {
		t.Fatalf("self-disable superadmin via HTTP expected 403, got %d", selfDis.Code)
	}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		req := &request{db: d, uid: "console", role: "superadmin"}
		req.guardLastActiveSuperadmin(d.user("u-sup1"))
	}()
	prob, ok := recovered.(problem)
	if !ok || prob.status != 409 || prob.code != "last_superadmin" {
		t.Fatalf("ACC-08.2 expected 409 last_superadmin when guarding sole active superadmin, got %#v", recovered)
	}
}
