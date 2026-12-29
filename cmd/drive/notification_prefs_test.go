// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestUI07NotificationCategoryPreferencesAndMandatorySecurity(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	cookieOwner := seedUserSession(d, "np-owner", "user", 64<<20)
	cookieMember := seedUserSession(d, "np-member", "user", 64<<20)
	cookieAdmin := seedUserSession(d, "np-admin", "admin", 64<<20)
	d.rows("update users set email='np-member@example.test',verified=true where id='np-member'")
	jsonHdr := map[string]string{"Content-Type": "application/json"}

	// 1. Security notification category cannot be turned off via PATCH /me (400) and non-bool values are rejected.
	for _, badBody := range []string{
		`{"preferences":{"notifSecurity":false}}`,
		`{"preferences":{"notifSecurity":"off"}}`,
		`{"preferences":{"notifShare":"no"}}`,
		`{"preferences":{"notifLink":0}}`,
		`{"preferences":{"notifAdmin":"false"}}`,
	} {
		if rec := callDrive("PATCH", "/api/v1/me", cookieMember, strings.NewReader(badBody), jsonHdr); rec.Code != 400 {
			t.Fatalf("bad notif pref %s expected 400, got %d %s", badBody, rec.Code, rec.Body.String())
		}
	}

	// 2. Member disables notifShare and notifLink; Admin disables notifAdmin.
	if rec := callDrive("PATCH", "/api/v1/me", cookieMember, strings.NewReader(`{"preferences":{"notifShare":false,"notifLink":false}}`), jsonHdr); rec.Code != 200 {
		t.Fatalf("disable member share/link prefs expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := callDrive("PATCH", "/api/v1/me", cookieAdmin, strings.NewReader(`{"preferences":{"notifAdmin":false}}`), jsonHdr); rec.Code != 200 {
		t.Fatalf("disable admin notifAdmin expected 200, got %d %s", rec.Code, rec.Body.String())
	}

	// 3. Sharing a folder with member respects notifShare=false (no share notice delivered).
	dir := decodeJSON(t, callDrive("POST", "/api/v1/folders", cookieOwner, strings.NewReader(`{"name":"MutedShareDir"}`), jsonHdr))
	if rec := callDrive("POST", "/api/v1/shares", cookieOwner, strings.NewReader(fmt.Sprintf(`{"fileId":%q,"email":"np-member@example.test","permission":"read"}`, dir.s("id"))), jsonHdr); rec.Code != 200 {
		t.Fatalf("create share expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	if n := d.one("select count(*) n from notifications where uid='np-member'").n("n"); n != 0 {
		t.Fatalf("notifShare=false must suppress share notification, got count=%d", n)
	}

	// 4. Link expiry reminder is suppressed when notifLink=false, but share-password lockout (security)
	//    and account security notices are ALWAYS delivered regardless of toggles.
	d.notify("np-member", "分享链接「demo.txt」即将于 2026-12-31 到期，可前往「我的分享」一键延长")
	if n := d.one("select count(*) n from notifications where uid='np-member'").n("n"); n != 0 {
		t.Fatalf("notifLink=false must suppress link expiry reminder, got count=%d", n)
	}
	d.notify("np-member", "分享链接「demo.txt」因密码连续输错 5 次，已对异常来源暂时锁定 15 分钟（已验证访客及其他来源不受影响）")
	d.notify("np-member", "检测到新设备登录（Chrome / Linux），如非本人操作请立即修改密码并退出其他设备")
	if n := d.one("select count(*) n from notifications where uid='np-member'").n("n"); n != 2 {
		t.Fatalf("mandatory security notices must always be delivered, got count=%d", n)
	}

	// 5. Role broadcast: notifAdmin=false suppresses pending-review admin notice,
	//    while mandatory DR/security alerts to admins still deliver.
	d.notifyRole("admin+", "有新的公开注册申请等待审核（np_pending）")
	if n := d.one("select count(*) n from notifications where uid='np-admin'").n("n"); n != 0 {
		t.Fatalf("notifAdmin=false must suppress operational admin notice, got count=%d", n)
	}
	d.notifyRole("admin+", "灾备快照校验失败，请前往「存储与灾备」检查备份目录")
	if n := d.one("select count(*) n from notifications where uid='np-admin'").n("n"); n != 1 {
		t.Fatalf("mandatory DR/security role alert must always be delivered, got count=%d", n)
	}

	// 6. Re-enabling notifShare restores share notifications immediately.
	if rec := callDrive("PATCH", "/api/v1/me", cookieMember, strings.NewReader(`{"preferences":{"notifShare":true}}`), jsonHdr); rec.Code != 200 {
		t.Fatalf("re-enable notifShare expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	d.notify("np-member", "对方已退出共享文件夹「MutedShareDir」")
	if n := d.one("select count(*) n from notifications where uid='np-member'").n("n"); n != 3 {
		t.Fatalf("re-enabled notifShare expected count=3, got %d", n)
	}
}
