// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSettingsRollbackProtectionNotificationsAndValidation(t *testing.T) {
	_, d := setupSharedDriveFixture(t)
	rateLock.Lock()
	rates = map[string][]time.Time{}
	rateLock.Unlock()

	jsonHdr := map[string]string{"Content-Type": "application/json"}
	sup1Cookie := seedUserSession(d, "hr-sup1", "superadmin", 64<<20)
	_ = seedUserSession(d, "hr-sup2", "superadmin", 64<<20)
	admCookie := seedUserSession(d, "hr-adm", "admin", 64<<20)

	// 1. Ordinary admin cannot access or restore history.
	if r := callDrive("GET", "/api/v1/admin/history", admCookie, nil, nil); r.Code != 403 {
		t.Fatalf("ordinary admin GET /admin/history expected 403, got %d", r.Code)
	}

	// Prepare permissive links setting, then harden it via PATCH so history captures the permissive snapshot.
	d.rows(`update settings set vals=vals||'{"defaultDays":7,"maxDays":90,"allowPermanent":true,"blockHotlink":false}'::jsonb where section='links'`)
	curLinks := decodeJSON(t, callDrive("GET", "/api/v1/admin/settings/links", sup1Cookie, nil, nil))
	ver1 := curLinks.n("version")
	hardenedVals := M{
		"defaultDays":    int64(7),
		"maxDays":        int64(30),
		"allowPermanent": false,
		"blockHotlink":   true,
	}
	saveRec := callDrive("PATCH", "/api/v1/admin/settings/links", sup1Cookie, jsonPayload(M{"version": ver1, "values": hardenedVals}), jsonHdr)
	if saveRec.Code != 200 {
		t.Fatalf("harden links settings expected 200, got %d %s", saveRec.Code, saveRec.Body.String())
	}
	ver2 := decodeJSON(t, saveRec).n("version")
	histRow := d.one("select id::text id from history where section='links' order by id desc limit 1")
	if histRow == nil {
		t.Fatal("expected links history entry after save")
	}
	hid := histRow.s("id")

	// 2. Existing c.recent() guard on restore MUST remain strictly enforced (not weakened).
	d.rows("update sessions set renewed=now()-interval '20 minutes' where uid='hr-sup1'")
	if r := callDrive("POST", "/api/v1/admin/history/"+hid+"/restore", sup1Cookie, jsonPayload(M{"expectedVersion": ver2}), jsonHdr); r.Code != 403 || decodeJSON(t, r).s("code") != "reauth" {
		t.Fatalf("restore without recent auth expected 403 reauth, got %d %s", r.Code, r.Body.String())
	}
	d.rows("update sessions set renewed=now() where uid='hr-sup1'")

	// 3. Preview & rollback to the older permissive snapshot -> notifies ALL superadmins (hr-sup1 & hr-sup2) and writes history + audit.
	d.rows("delete from notifications")
	prev := decodeJSON(t, callDrive("GET", "/api/v1/admin/history/"+hid, sup1Cookie, nil, nil))
	if !prev.b("valid") {
		t.Fatalf("valid history snapshot preview expected valid=true, got %v", prev)
	}
	restRec := callDrive("POST", "/api/v1/admin/history/"+hid+"/restore", sup1Cookie, jsonPayload(M{"expectedVersion": ver2}), jsonHdr)
	if restRec.Code != 200 {
		t.Fatalf("valid history restore expected 200, got %d %s", restRec.Code, restRec.Body.String())
	}
	restData := decodeJSON(t, restRec)
	warns, _ := restData["protectionWarnings"].([]any)
	if len(warns) < 3 {
		t.Fatalf("expected >=3 protectionWarnings (allowPermanent, maxDays, blockHotlink), got %v", restData)
	}
	for _, supUID := range []string{"hr-sup1", "hr-sup2"} {
		notifs := d.rows("select message from notifications where uid=$1", supUID)
		joined := ""
		for _, n := range notifs {
			joined += n.s("message") + "\n"
		}
		if !strings.Contains(joined, "永久有效") || !strings.Contains(joined, "最长期限") || !strings.Contains(joined, "防热链") {
			t.Fatalf("ADM-10.1 superadmin %s missing lowered-protection rollback notifications, got %q", supUID, joined)
		}
	}
	if aud := d.one("select id from audit where actor='hr-sup1' and action='settings-restore' and target='links' order by id desc limit 1"); aud == nil {
		t.Fatal("expected settings-restore audit entry")
	}

	// 4. Invalid legacy history snapshot (audit retentionDays=10 < min 90) must report valid=false and reject restore without changing live settings.
	curAuditVer := d.one("select version from settings where section='audit'").n("version")
	badRow := d.one(`insert into history(section,actor,version,vals,ip) values('audit','hr-sup1',0,'{"retentionDays":10,"truncateIp":false}'::jsonb,'127.0.0.1') returning id::text id`)
	badID := badRow.s("id")
	badPrev := decodeJSON(t, callDrive("GET", "/api/v1/admin/history/"+badID, sup1Cookie, nil, nil))
	if badPrev.b("valid") || badPrev.s("validationError") == "" {
		t.Fatalf("invalid audit history preview expected valid=false with validationError, got %v", badPrev)
	}
	if r := callDrive("POST", "/api/v1/admin/history/"+badID+"/restore", sup1Cookie, jsonPayload(M{"expectedVersion": curAuditVer}), jsonHdr); r.Code != 400 {
		t.Fatalf("restoring invalid audit history expected 400, got %d %s", r.Code, r.Body.String())
	}
	if liveVer := d.one("select version from settings where section='audit'").n("version"); liveVer != curAuditVer {
		t.Fatalf("failed rollback must not change live audit version: want %d got %d", curAuditVer, liveVer)
	}
}

func TestDR10BackupProtectionNotifications(t *testing.T) {
	root, d := setupSharedDriveFixture(t)
	dir := filepath.Join(root, "backup")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRIVE_STATE", filepath.Join(root, "postgres", "state"))
	t.Setenv("DRIVE_BACKUP", dir)
	t.Cleanup(func() { clearObservedBackupMount(dir) })
	cookie := seedUserSession(d, "dr-sup1", "superadmin", 64<<20)
	seedUserSession(d, "dr-sup2", "superadmin", 64<<20)
	seedUserSession(d, "dr-admin", "admin", 64<<20)
	seedUserSession(d, "dr-user", "user", 64<<20)

	version := d.one("select version from settings where section='backup'").n("version")
	save := func(values M, status int, want ...string) {
		t.Helper()
		last := d.one("select coalesce(max(id),0) n from notifications").n("n")
		body := jsonPayload(M{"version": version, "values": values})
		r := callDrive("PATCH", "/api/v1/admin/settings/backup", cookie, body, map[string]string{"Content-Type": "application/json"})
		if r.Code != status {
			t.Fatalf("save %v: got %d, want %d", values, r.Code, status)
		}
		if status == 200 {
			version = decodeJSON(t, r).n("version")
		}
		rows := d.rows("select uid,message from notifications where id>$1 order by uid", last)
		if len(want) == 0 {
			if len(rows) != 0 {
				t.Fatalf("save %v: unexpected notifications %v", values, rows)
			}
			return
		}
		if len(rows) != 2 || rows[0].s("uid") != "dr-sup1" || rows[1].s("uid") != "dr-sup2" {
			t.Fatalf("save %v: expected one notification per superadmin only, got %v", values, rows)
		}
		for _, row := range rows {
			for _, part := range want {
				if !strings.Contains(row.s("message"), part) {
					t.Fatalf("save %v: missing %q in %v", values, part, row)
				}
			}
		}
	}

	save(M{"enabled": true}, 200)
	save(M{"retainDays": 3}, 200, "14 天缩短为 3 天")
	save(M{"intervalHours": 36}, 200, "24 小时延长为 36 小时")
	save(M{"retainDays": 14, "intervalHours": 24}, 200)
	save(M{"retainDays": 14, "intervalHours": 24}, 200)
	save(M{"retainDays": 3, "intervalHours": 169}, 400)
	save(M{"retainDays": 7, "intervalHours": 48}, 200, "14 天缩短为 7 天", "24 小时延长为 48 小时")
	save(M{"enabled": false}, 200, "已关闭自动备份")
	save(M{"enabled": true}, 200)
	save(M{"enabled": false, "retainDays": 3, "intervalHours": 72}, 200, "已关闭自动备份", "7 天缩短为 3 天", "48 小时延长为 72 小时")
}
