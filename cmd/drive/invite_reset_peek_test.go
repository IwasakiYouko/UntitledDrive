// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestInviteAndResetReadOnlyPeekUnifiedInvalidAndRegisterDisplayName(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	cookieSuper := seedUserSession(d, "u-peek-sup", "superadmin", 64<<20)
	_ = seedUserSession(d, "u-peek-usr", "user", 64<<20)
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Valid exact-email invite: repeated GET /invite/<tok> peeks do NOT consume remaining=1.
	inv := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper,
		jsonPayload(M{"email": "alice-peek@example.test", "maxUses": 1}), jsonHdr))
	invTok := inv.s("token")
	for i := 0; i < 3; i++ {
		pr := callDrive("GET", "/api/v1/invite/"+invTok, "", nil, nil)
		if pr.Code != 200 {
			t.Fatalf("peek #%d expected 200, got %d %s", i+1, pr.Code, pr.Body.String())
		}
		pj := decodeJSON(t, pr)
		if !pj.b("valid") || pj.s("email") != "alice-peek@example.test" || pj.has("token") || pj.has("remaining") {
			t.Fatalf("unexpected invite peek payload: %v", pj)
		}
	}

	// 2. ACC-02 displayName validation on POST /register: reject >40 runes and control chars; accept valid CJK displayName.
	seedRegisterProof(d, "peek-dn-bad1")
	if r := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username":     "alice_dn",
		"displayName":  strings.Repeat("名", 41),
		"email":        "alice-peek@example.test",
		"password":     "Str0ng-Invite-Pass!",
		"invite":       invTok,
		"nonce":        "peek-dn-bad1",
		"answer":       "0",
		"termsVersion": 0,
	}), jsonHdr); r.Code != 400 {
		t.Fatalf(">40 rune displayName expected 400, got %d %s", r.Code, r.Body.String())
	}
	seedRegisterProof(d, "peek-dn-bad2")
	if r := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username":     "alice_dn",
		"displayName":  "Bad\x07Name",
		"email":        "alice-peek@example.test",
		"password":     "Str0ng-Invite-Pass!",
		"invite":       invTok,
		"nonce":        "peek-dn-bad2",
		"answer":       "0",
		"termsVersion": 0,
	}), jsonHdr); r.Code != 400 {
		t.Fatalf("control-char displayName expected 400, got %d %s", r.Code, r.Body.String())
	}
	seedRegisterProof(d, "peek-dn-ok")
	regRec := callDrive("POST", "/api/v1/register", "", jsonPayload(M{
		"username":     "alice_dn",
		"displayName":  "爱丽丝 Alice",
		"email":        "alice-peek@example.test",
		"password":     "Str0ng-Invite-Pass!",
		"invite":       invTok,
		"nonce":        "peek-dn-ok",
		"answer":       "0",
		"termsVersion": 0,
	}), jsonHdr)
	if regRec.Code != 200 || decodeJSON(t, regRec).s("displayName") != "爱丽丝 Alice" {
		t.Fatalf("valid invite register with displayName expected 200, got %d %s", regRec.Code, regRec.Body.String())
	}

	// 3. UI-11.1: exhausted, revoked, expired, and bogus invite tokens all return unified 410 invite_invalid with identical message.
	revInv := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{}), jsonHdr))
	if r := callDrive("DELETE", "/api/v1/admin/invites/"+revInv.s("id"), cookieSuper, nil, nil); r.Code != 204 {
		t.Fatalf("revoke invite: %d", r.Code)
	}
	expInv := decodeJSON(t, callDrive("POST", "/api/v1/admin/invites", cookieSuper, jsonPayload(M{}), jsonHdr))
	d.rows("update challenges set expires=now()-interval '1 minute' where purpose='invite' and subject=$1", expInv.s("id"))

	var invRefMsg string
	for label, tok := range map[string]string{
		"exhausted": invTok,
		"revoked":   revInv.s("token"),
		"expired":   expInv.s("token"),
		"bogus":     "no-such-invite-token-ui11",
	} {
		rec := callDrive("GET", "/api/v1/invite/"+tok, "", nil, nil)
		body := decodeJSON(t, rec)
		if rec.Code != 410 || body.s("code") != "invite_invalid" {
			t.Fatalf("%s invite peek expected 410 invite_invalid, got %d %s", label, rec.Code, rec.Body.String())
		}
		if invRefMsg == "" {
			invRefMsg = body.s("message")
		} else if body.s("message") != invRefMsg {
			t.Fatalf("invite invalid messages must be unified (UI-11.1): %q vs %q", invRefMsg, body.s("message"))
		}
	}

	// 4. UI-11.1: Admin reset link read-only peek does NOT consume single-use token; used/expired/bogus return unified 410 reset_link_expired.
	// Renew superadmin recent auth to issue reset link.
	d.rows("update sessions set renewed=now() where uid='u-peek-sup'")
	rstRec := callDrive("POST", "/api/v1/admin/users/u-peek-usr/reset", cookieSuper, jsonPayload(M{"reason": "ui11 test"}), jsonHdr)
	if rstRec.Code != 200 {
		t.Fatalf("issue reset link expected 200, got %d %s", rstRec.Code, rstRec.Body.String())
	}
	rst := decodeJSON(t, rstRec)
	rstTok := rst.s("token")
	if rstTok == "" {
		_, rstTok, _ = strings.Cut(rst.s("url"), "token=")
	}
	for i := 0; i < 3; i++ {
		pr := callDrive("GET", "/api/v1/reset/"+rstTok, "", nil, nil)
		if pr.Code != 200 || !decodeJSON(t, pr).b("valid") {
			t.Fatalf("reset peek #%d expected 200 valid=true, got %d %s", i+1, pr.Code, pr.Body.String())
		}
	}
	// Reset still succeeds after multiple read-only peeks.
	if useRec := callDrive("POST", "/api/v1/reset", "", jsonPayload(M{"token": rstTok, "password": "New-Reset-Pass-987!"}), jsonHdr); useRec.Code != 204 {
		t.Fatalf("POST /reset after peeks expected 204, got %d %s", useRec.Code, useRec.Body.String())
	}
	var rstRefMsg string
	for label, tok := range map[string]string{
		"used":  rstTok,
		"bogus": "no-such-reset-token-ui11",
	} {
		rec := callDrive("GET", "/api/v1/reset/"+tok, "", nil, nil)
		body := decodeJSON(t, rec)
		if rec.Code != 410 || body.s("code") != "reset_link_expired" {
			t.Fatalf("%s reset peek expected 410 reset_link_expired, got %d %s", label, rec.Code, rec.Body.String())
		}
		if rstRefMsg == "" {
			rstRefMsg = body.s("message")
		} else if body.s("message") != rstRefMsg {
			t.Fatalf("reset invalid messages must be unified (UI-11.1): %q vs %q", rstRefMsg, body.s("message"))
		}
	}
}
