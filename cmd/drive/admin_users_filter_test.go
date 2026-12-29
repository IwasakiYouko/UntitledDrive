// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"testing"
)

func TestAdminUsersFilterByTotpUsageRoleStatusAndLastLogin(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieSuper := seedUserSession(d, "u-uf-sup", "superadmin", 1<<30)

	seedUserWithUsage := func(uid, role, status string, totp bool, quota, used int64, withSession bool) {
		totpVal := ""
		if totp {
			totpVal = seal("JBSWY3DPEHPK3PXP")
		}
		d.rows("insert into users(id,username,display_name,password,role,status,quota,totp) values($1,$2,$3,'invalid',$4,$5,$6,$7)",
			uid, uid, uid, role, status, quota, totpVal)
		if used > 0 {
			bid := id()
			fid := id()
			vid := id()
			d.rows("insert into blobs(id,pool,size,hash) values($1,'default',$2,$3)", bid, used, "h-"+bid)
			d.rows("insert into files(id,owner,name,kind,author) values($1,$2,$3,'file',$2)", fid, uid, "f-"+uid+".bin")
			d.rows("insert into versions(id,file,blob,author) values($1,$2,$3,$4)", vid, fid, bid, uid)
		}
		if withSession {
			d.rows("insert into sessions(id,digest,uid,method,agent,expires) values($1,$2,$3,'password','test',now()+interval '1 hour')",
				id(), digest(id()), uid)
		}
	}

	// Synthetic matrix covering ADM-02 filters: totp (enabled/disabled) x usage (critical/high/normal/unlimited) x role x status.
	seedUserWithUsage("u-uf-crit", "user", "active", true, 1000, 960, true)      // 96% -> critical & high, totp=enabled, has lastLoginAt
	seedUserWithUsage("u-uf-high", "user", "active", false, 1000, 820, false)    // 82% -> high only, totp=disabled
	seedUserWithUsage("u-uf-norm", "admin", "active", false, 1000, 100, false)   // 10% -> normal, role=admin
	seedUserWithUsage("u-uf-unlim", "user", "disabled", true, 0, 0, false)       // quota=0 -> unlimited, status=disabled, totp=enabled

	listIDs := func(qs string) (map[string]M, int64) {
		rec := callDrive("GET", "/api/v1/admin/users"+qs, cookieSuper, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET /admin/users%s expected 200, got %d %s", qs, rec.Code, rec.Body.String())
		}
		res := decodeJSON(t, rec)
		out := map[string]M{}
		items, _ := res["items"].([]any)
		for _, raw := range items {
			m := M(raw.(map[string]any))
			out[m.s("id")] = m
		}
		return out, res.n("total")
	}

	// 1. Invalid filter query values rejected with 400.
	if r := callDrive("GET", "/api/v1/admin/users?totp=maybe", cookieSuper, nil, nil); r.Code != 400 {
		t.Fatalf("invalid totp filter expected 400, got %d", r.Code)
	}
	if r := callDrive("GET", "/api/v1/admin/users?usage=huge", cookieSuper, nil, nil); r.Code != 400 {
		t.Fatalf("invalid usage filter expected 400, got %d", r.Code)
	}

	// 2. totp=enabled / totp=disabled (ADM-02 & ADR 0013).
	en, enTotal := listIDs("?q=u-uf-&totp=enabled")
	if enTotal != 2 || en["u-uf-crit"] == nil || en["u-uf-unlim"] == nil {
		t.Fatalf("totp=enabled mismatch: total=%d keys=%v", enTotal, en)
	}
	if en["u-uf-crit"].s("lastLoginAt") == "" {
		t.Fatalf("expected non-empty lastLoginAt for user with active session: %v", en["u-uf-crit"])
	}
	dis, disTotal := listIDs("?q=u-uf-&totp=disabled")
	if disTotal != 3 || dis["u-uf-high"] == nil || dis["u-uf-norm"] == nil || dis["u-uf-sup"] == nil {
		t.Fatalf("totp=disabled mismatch: total=%d keys=%v", disTotal, dis)
	}

	// 3. Space usage rate filters: critical (>=95%), high (>=80%), normal (<80%), unlimited (quota=0).
	crit, critTotal := listIDs("?q=u-uf-&usage=critical")
	if critTotal != 1 || crit["u-uf-crit"] == nil {
		t.Fatalf("usage=critical expected only u-uf-crit, got total=%d %v", critTotal, crit)
	}
	high, highTotal := listIDs("?q=u-uf-&usage=high")
	if highTotal != 2 || high["u-uf-crit"] == nil || high["u-uf-high"] == nil {
		t.Fatalf("usage=high expected u-uf-crit + u-uf-high, got total=%d %v", highTotal, high)
	}
	norm, normTotal := listIDs("?q=u-uf-&usage=normal&role=admin")
	if normTotal != 1 || norm["u-uf-norm"] == nil {
		t.Fatalf("usage=normal&role=admin expected only u-uf-norm, got total=%d %v", normTotal, norm)
	}
	unlim, unlimTotal := listIDs("?q=u-uf-&usage=unlimited")
	if unlimTotal != 1 || unlim["u-uf-unlim"] == nil {
		t.Fatalf("usage=unlimited expected only u-uf-unlim, got total=%d %v", unlimTotal, unlim)
	}

	// 4. Combined filter: role=user & status=active & totp=disabled & usage=high -> u-uf-high only.
	combo, comboTotal := listIDs("?q=u-uf-&role=user&status=active&totp=disabled&usage=high")
	if comboTotal != 1 || combo["u-uf-high"] == nil {
		t.Fatalf("combined filter expected only u-uf-high, got total=%d %v", comboTotal, combo)
	}
}
