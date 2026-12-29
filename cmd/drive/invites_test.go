// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func seedRegisterProof(d *db, nonce string) {
	d.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'pow','register','0',now()+interval '5 minutes')", digest(nonce))
}

func TestInvitationConstraintsAndConcurrentConsumption(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	cookieSuper := seedUserSession(d, "u-inv-sup", "superadmin", 64<<20)
	d.rows("update users set email='taken@corp.example',verified=true where id='u-inv-sup'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Input validation on POST /admin/invites (expiresHours 1..720, maxUses 1..100, email/domain mutex, duplicate email 400).
	for _, badBody := range []M{
		{"expiresHours": 0},
		{"expiresHours": 721},
		{"maxUses": 0},
		{"maxUses": 101},
		{"email": "a@corp.example", "domain": "corp.example"},
		{"domain": "bad domain!"},
	} {
		if r := callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(badBody), jsonHdr); r.Code != 400 {
			t.Fatalf("bad invite payload %v expected 400, got %d %s", badBody, r.Code, r.Body.String())
		}
	}
	if dup := callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{"email": "TAKEN@corp.example"}), jsonHdr); dup.Code != 400 || decodeJSON(t, dup).s("code") != "email_in_use" {
		t.Fatalf("invite for existing email expected 400 email_in_use, got %d %s", dup.Code, dup.Body.String())
	}

	// 2. ACC-01.2: Domain-restricted invite with custom quota & maxUses=2.
	invDom := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper,
		jsonPayload(M{"expiresHours": 24, "maxUses": 2, "domain": "@corp.example", "quota": int64(16 << 20)}), jsonHdr))
	domTok := invDom.s("token")
	if domTok == "" || invDom.n("maxUses") != 2 || invDom.n("remaining") != 2 || invDom.s("domain") != "corp.example" {
		t.Fatalf("unexpected domain invite response: %v", invDom)
	}
	if d.one("select id from audit where actor='u-inv-sup' and action='invite-create' and target=$1", invDom.s("id")) == nil {
		t.Fatalf("expected invite-create audit record")
	}

	// Wrong domain rejected with 400 invite_domain_mismatch WITHOUT consuming uses.
	seedRegisterProof(d, "inv-dom-bad")
	badDom := callDrive("POST", "/api/v1/register", "",
		jsonPayload(M{"username": "baddom", "email": "bob@other.example", "password": "StrongInvite!2026", "invite": domTok, "termsVersion": 0, "nonce": "inv-dom-bad", "answer": "0"}), jsonHdr)
	if badDom.Code != 400 || decodeJSON(t, badDom).s("code") != "invite_domain_mismatch" {
		t.Fatalf("ACC-01.2 wrong domain expected 400 invite_domain_mismatch, got %d %s", badDom.Code, badDom.Body.String())
	}

	// Matching domain succeeds twice (with custom 16 MiB quota); 3rd attempt fails.
	for i := 1; i <= 2; i++ {
		nonce := fmt.Sprintf("inv-dom-ok-%d", i)
		seedRegisterProof(d, nonce)
		okReg := callDrive("POST", "/api/v1/register", "",
			jsonPayload(M{"username": fmt.Sprintf("corpu%d", i), "email": fmt.Sprintf("u%d@corp.example", i), "password": "StrongInvite!2026", "invite": domTok, "termsVersion": 0, "nonce": nonce, "answer": "0"}), jsonHdr)
		if okReg.Code != 200 {
			t.Fatalf("domain invite use #%d expected 200, got %d %s", i, okReg.Code, okReg.Body.String())
		}
		if gotQ := decodeJSON(t, okReg).n("quota"); gotQ != int64(16<<20) {
			t.Fatalf("expected invite custom quota 16MiB, got %d", gotQ)
		}
		if i == 1 {
			// Verify remaining decremented to 1 in GET /admin/invites.
			lst := decodeJSON(t, callDrive("GET", "/api/v1/admin/invites", cookieSuper, nil, nil))
			items, _ := lst["items"].([]any)
			found := false
			for _, raw := range items {
				it := M(raw.(map[string]any))
				if it.s("id") == invDom.s("id") && it.n("remaining") == 1 {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected remaining=1 after 1st use of maxUses=2 invite, got %v", lst)
			}
		}
	}
	seedRegisterProof(d, "inv-dom-3rd")
	third := callDrive("POST", "/api/v1/register", "",
		jsonPayload(M{"username": "corpu3", "email": "u3@corp.example", "password": "StrongInvite!2026", "invite": domTok, "termsVersion": 0, "nonce": "inv-dom-3rd", "answer": "0"}), jsonHdr)
	if third.Code != 404 && third.Code != 409 {
		t.Fatalf("exhausted invite expected 404/409, got %d %s", third.Code, third.Body.String())
	}

	// 3. Exact email restriction.
	invEmail := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper,
		jsonPayload(M{"email": "vip@corp.example"}), jsonHdr))
	seedRegisterProof(d, "inv-em-wrong")
	if r := callDrive("POST", "/api/v1/register", "",
		jsonPayload(M{"username": "notvip", "email": "other@corp.example", "password": "StrongInvite!2026", "invite": invEmail.s("token"), "termsVersion": 0, "nonce": "inv-em-wrong", "answer": "0"}), jsonHdr); r.Code != 400 || decodeJSON(t, r).s("code") != "invite_email_mismatch" {
		t.Fatalf("exact email mismatch expected 400 invite_email_mismatch, got %d %s", r.Code, r.Body.String())
	}
	seedRegisterProof(d, "inv-em-ok")
	if r := callDrive("POST", "/api/v1/register", "",
		jsonPayload(M{"username": "vipuser", "email": "VIP@corp.example", "password": "StrongInvite!2026", "invite": invEmail.s("token"), "termsVersion": 0, "nonce": "inv-em-ok", "answer": "0"}), jsonHdr); r.Code != 200 {
		t.Fatalf("exact email match expected 200, got %d %s", r.Code, r.Body.String())
	}

	// 4. ACC-01.1: Two concurrent registrations racing on the SAME 1-use invite -> exactly 1 succeeds.
	invRace := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{"maxUses": 1}), jsonHdr))
	raceTok := invRace.s("token")
	seedRegisterProof(d, "inv-race-1")
	seedRegisterProof(d, "inv-race-2")

	startCh := make(chan struct{})
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh
			rec := callDrive("POST", "/api/v1/register", "",
				jsonPayload(M{
					"username":     fmt.Sprintf("raceuser%d", idx+1),
					"email":        fmt.Sprintf("race%d@corp.example", idx+1),
					"password":     "StrongInvite!2026",
					"invite":       raceTok,
					"termsVersion": 0,
					"nonce":        fmt.Sprintf("inv-race-%d", idx+1),
					"answer":       "0",
				}), jsonHdr)
			codes[idx] = rec.Code
		}(i)
	}
	close(startCh)
	wg.Wait()

	okCount, failCount := 0, 0
	for _, code := range codes {
		if code == 200 {
			okCount++
		} else if code == 404 || code == 409 {
			failCount++
		}
	}
	if okCount != 1 || failCount != 1 {
		t.Fatalf("ACC-01.1 concurrent 1-use invite race expected exactly 1x200 and 1x404/409, got codes=%v", codes)
	}

	// 5. ACC-01.3: Revoking an invite immediately blocks registration and records invite-revoke audit.
	invRev := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{}), jsonHdr))
	if delRec := callDrive("DELETE", "/api/v1/admin/invites/"+invRev.s("id"), cookieSuper, nil, nil); delRec.Code != 204 {
		t.Fatalf("DELETE invite expected 204, got %d", delRec.Code)
	}
	if d.one("select id from audit where actor='u-inv-sup' and action='invite-revoke' and target=$1", invRev.s("id")) == nil {
		t.Fatalf("expected invite-revoke audit record")
	}
	seedRegisterProof(d, "inv-rev-use")
	if r := callDrive("POST", "/api/v1/register", "",
		jsonPayload(M{"username": "revuser", "email": "rev@corp.example", "password": "StrongInvite!2026", "invite": invRev.s("token"), "termsVersion": 0, "nonce": "inv-rev-use", "answer": "0"}), jsonHdr); r.Code != 404 {
		t.Fatalf("ACC-01.3 revoked invite expected 404, got %d %s", r.Code, r.Body.String())
	}
}
