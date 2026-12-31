// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

var tables = []string{"settings", "site_assets", "users", "user_groups", "user_group_members", "identities", "known_devices", "pages", "page_versions", "page_builtin_state", "repo_sync_state", "about_snapshots", "history", "audit", "mail_logs", "notifications", "files", "blobs", "versions", "media_metadata", "favorites", "recent", "shares", "links", "visits", "changes", "protocol_rules", "traffic"}

type snapshotRow struct {
	Table string
	Row   json.RawMessage
}

type snapshotAsset struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	SizePx int    `json:"sizePx,omitempty"`
	Rel    string `json:"rel"`
	File   string `json:"file"`
	Size   int64  `json:"size"`
	Hash   string `json:"hash"`
}

var hexSHA256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var linkFile = os.Link
var checkDirAccess = syscall.Access

const (
	backupAccessRO uint32 = 5 // R_OK | X_OK
	backupAccessRW uint32 = 7 // R_OK | W_OK | X_OK
)

var (
	backupMountMu     sync.Mutex
	observedBackupDev = map[string]uint64{}
)

func backupMountWatchKey(rawPath string) string {
	if !filepath.IsAbs(rawPath) || rawPath == "/" {
		return ""
	}
	return filepath.Clean(rawPath)
}

func clearObservedBackupMount(rawPath string) {
	key := backupMountWatchKey(rawPath)
	if key == "" {
		return
	}
	backupMountMu.Lock()
	delete(observedBackupDev, key)
	backupMountMu.Unlock()
}

func backupMountLost(rawPath string, hasFS bool, dev uint64) bool {
	key := backupMountWatchKey(rawPath)
	if key == "" {
		return false
	}
	backupMountMu.Lock()
	startDev, ok := observedBackupDev[key]
	backupMountMu.Unlock()
	return ok && (!hasFS || dev != startDev)
}

func recordOrMatchBackupMount(rawPath string, dev uint64) bool {
	key := backupMountWatchKey(rawPath)
	if key == "" {
		return false
	}
	backupMountMu.Lock()
	defer backupMountMu.Unlock()
	if startDev, ok := observedBackupDev[key]; ok {
		return dev == startDev
	}
	observedBackupDev[key] = dev
	return true
}

func observeBackupMountAtStartup() {
	bp := os.Getenv("DRIVE_BACKUP")
	key := backupMountWatchKey(bp)
	if key == "" {
		return
	}
	bdir, err := filepath.EvalSymlinks(bp)
	if err != nil || bdir == "/" {
		return
	}
	st, err := os.Stat(bdir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 || st.Mode().Perm()&0500 != 0500 || checkDirAccess(bdir, backupAccessRO) != nil {
		return
	}
	for _, other := range []string{bulk.Name(), resolvedStateDir()} {
		if other == "" {
			continue
		}
		resolved, rerr := filepath.EvalSymlinks(other)
		if rerr != nil || strings.HasPrefix(bdir+"/", resolved+"/") || strings.HasPrefix(resolved+"/", bdir+"/") {
			return
		}
	}
	bfs, berr := statPoolFS(bdir)
	if berr != nil {
		log.Printf("WARNING backup directory %s stat failed at startup: %v", bp, berr)
		return
	}
	backupMountMu.Lock()
	observedBackupDev[key] = bfs.dev
	backupMountMu.Unlock()
}

func installStagedFile(src, dst string) error {
	err := linkFile(src, dst)
	if err == nil || !errors.Is(err, syscall.EXDEV) {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".install-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Link(tmpName, dst)
}

func backupRoot() string {
	p := os.Getenv("DRIVE_BACKUP")
	if !filepath.IsAbs(p) || p == "/" {
		fail(503, "backup", "请配置独立的备份目录")
	}
	dir, e := filepath.EvalSymlinks(p)
	if e != nil {
		fail(503, "backup", "备份目录不可用，请核查挂载点与权限")
	}
	if dir == "/" {
		fail(503, "backup", "请配置独立的备份目录")
	}
	st, e := os.Stat(dir)
	if e != nil {
		fail(503, "backup", "备份目录不可用，请核查挂载点与权限")
	}
	if !st.IsDir() {
		fail(503, "backup", "备份目录路径不是有效目录，请核查挂载点与配置")
	}
	if st.Mode().Perm()&0077 != 0 {
		fail(503, "backup", "备份目录权限过宽，必须为 0700")
	}
	if st.Mode().Perm()&0500 != 0500 || checkDirAccess(dir, backupAccessRO) != nil {
		fail(503, "backup", "备份目录不可读取，请核查挂载点与属主权限")
	}
	for _, other := range []string{bulk.Name(), resolvedStateDir()} {
		if other == "" {
			continue
		}
		resolved, re := filepath.EvalSymlinks(other)
		if re != nil {
			fail(503, "backup", "备份目录校验失败，无法核对存储或状态目录路径")
		}
		if strings.HasPrefix(dir+"/", resolved+"/") || strings.HasPrefix(resolved+"/", dir+"/") {
			fail(503, "backup", "备份目录不可与状态目录或数据目录重叠")
		}
	}
	bfs, berr := statPoolFS(dir)
	if berr != nil {
		if backupMountLost(p, false, 0) {
			fail(503, "backup", "备份目录挂载设备不可用或已变更，已阻止访问或写入以防误写父盘，请核查宿主机与容器挂载")
		}
		fail(503, "backup", "无法核验备份目录文件系统状态，请核查挂载点与权限")
	}
	if backupMountLost(p, true, bfs.dev) {
		fail(503, "backup", "备份目录挂载设备已变更，已阻止访问或写入以防误写父盘，请核查宿主机与容器挂载")
	}
	return dir
}
func backupRootWritable() string {
	dir := backupRoot()
	st, e := os.Stat(dir)
	if e != nil || !st.IsDir() {
		fail(503, "backup", "备份目录不可用，请核查挂载点与权限")
	}
	if st.Mode().Perm()&0700 != 0700 || checkDirAccess(dir, backupAccessRW) != nil {
		fail(503, "backup", "备份目录不可写入，请核查挂载点、只读状态与 0700 属主权限")
	}
	bfs, berr := statPoolFS(dir)
	if berr != nil {
		fail(503, "backup", "无法核验备份目录文件系统状态，请核查挂载点与权限")
	}
	if !recordOrMatchBackupMount(os.Getenv("DRIVE_BACKUP"), bfs.dev) {
		fail(503, "backup", "备份目录挂载设备已变更，已阻止访问或写入以防误写父盘，请核查宿主机与容器挂载")
	}
	return dir
}
func copyChecked(src io.Reader, dst string, hash string, size int64) {
	var w io.Writer = io.Discard
	var file *os.File
	if dst != "" {
		var e error
		file, e = os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		must(e)
		defer file.Close()
		w = file
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(w, h), io.LimitReader(src, size+1))
	must(e)
	if n != size || fmt.Sprintf("%x", h.Sum(nil)) != hash {
		fail(503, "integrity", "备份文件校验失败")
	}
	if file != nil {
		must(file.Sync())
	}
}
func copyHashed(src io.Reader, dst string, maxBytes int64) (int64, string) {
	file, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	defer file.Close()
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(file, h), io.LimitReader(src, maxBytes+1))
	must(e)
	if n <= 0 || n > maxBytes {
		fail(503, "integrity", "备份文件大小异常")
	}
	must(file.Sync())
	return n, fmt.Sprintf("%x", h.Sum(nil))
}
func syncDir(path string) { dir, e := os.Open(path); must(e); defer dir.Close(); must(dir.Sync()) }
func (d *db) snapshot(key string) int64 {
	if !simple.MatchString(key) {
		bad()
	}
	root := backupRootWritable()
	if _, err := os.Lstat(filepath.Join(root, key)); !os.IsNotExist(err) {
		conflict()
	}
	d.checkPool("default", false)
	dir, e := os.MkdirTemp(root, ".creating-")
	must(e)
	defer os.RemoveAll(dir)
	info, e := os.OpenFile(filepath.Join(dir, "manifest"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	defer info.Close()
	h := sha256.New()
	writer := io.MultiWriter(info, h)
	var size int64
	copiedAssets := map[string]bool{}
	copyAsset := func(kind, assetID string, sizePx int, bulkRel, rel, snapFile string) {
		if copiedAssets[rel] {
			return
		}
		var n int64
		var sum string
		func() {
			f, err := bulk.Open(bulkRel)
			must(err)
			defer f.Close()
			n, sum = copyHashed(f, filepath.Join(dir, snapFile), maxAssetUploadBytes*2)
		}()
		size += n
		copiedAssets[rel] = true
		assetRow := snapshotRow{"_asset", json.RawMessage(jsonStr(snapshotAsset{
			Kind: kind, ID: assetID, SizePx: sizePx, Rel: rel, File: snapFile, Size: n, Hash: sum,
		}))}
		_, err := fmt.Fprintln(writer, seal(jsonStr(assetRow)))
		must(err)
	}
	for _, table := range tables {
		q := "select * from " + table
		if table == "files" {
			q = "select f.* from files f join tree t on f.id=t.id order by cardinality(t.ids),t.id"
		}
		d.rows("declare backup_cursor no scroll cursor for select row_to_json(r)::text as data from (" + q + ") r")
		for {
			rows := d.rows("fetch forward 100 from backup_cursor")
			if len(rows) == 0 {
				break
			}
			for _, r := range rows {
				row := snapshotRow{table, json.RawMessage(r.s("data"))}
				if table == "blobs" {
					b := M(decode(row.Row).(map[string]any))
					size += b.n("size")
					obj := b.s("id")
					if !simple.MatchString(obj) {
						bad()
					}
					func() {
						src := d.open(M{"pool": b.s("pool"), "blob": obj, "hash": b.s("hash"), "size": b.n("size")})
						defer src.Close()
						copyChecked(src, filepath.Join(dir, obj), b.s("hash"), b.n("size"))
					}()
				}
				_, e = fmt.Fprintln(writer, seal(jsonStr(row)))
				must(e)
				switch table {
				case "users":
					u := M(decode(row.Row).(map[string]any))
					if aid := u.s("avatar_id"); aid != "" {
						if !assetIDPattern.MatchString(aid) {
							bad()
						}
						copyAsset("avatar", aid, 0, avatarRel(aid), "avatars/"+aid+".png", "asset-avatar-"+aid+".png")
					}
				case "site_assets":
					sa := M(decode(row.Row).(map[string]any))
					if sa.s("kind") != "logo" {
						bad()
					}
					bid := sa.s("asset_id")
					if !assetIDPattern.MatchString(bid) {
						bad()
					}
					for _, sz := range siteLogoSizes {
						copyAsset("brand", bid, sz, siteLogoRel(bid, sz), fmt.Sprintf("brand/%s-%d.png", bid, sz), fmt.Sprintf("asset-brand-%s-%d.png", bid, sz))
					}
				}
			}
		}
		d.rows("close backup_cursor")
	}
	must(info.Sync())
	must(os.WriteFile(filepath.Join(dir, "seal"), []byte(seal(key+":"+fmt.Sprintf("%x", h.Sum(nil)))), 0600))
	syncDir(dir)
	root = backupRootWritable()
	must(os.Rename(dir, filepath.Join(root, key)))
	syncDir(root)
	return size
}

// The recovery target is always a new, empty installation. Collapse remote
// locations into the local pool. Never replay a session, job or remote write.
func inspectSnapshot(key string, insert func(snapshotRow), out string) int64 {
	total, _ := inspectSnapshotAssets(key, insert, out)
	return total
}
func inspectSnapshotAssets(key string, insert func(snapshotRow), out string) (int64, []snapshotAsset) {
	if !simple.MatchString(key) {
		bad()
	}
	root, e := os.OpenRoot(filepath.Join(backupRoot(), key))
	must(e)
	defer root.Close()
	file, e := root.Open("manifest")
	must(e)
	defer file.Close()
	signature, e := root.ReadFile("seal")
	must(e)
	h := sha256.New()
	_, e = io.Copy(h, file)
	must(e)
	if unseal(string(signature)) != key+":"+fmt.Sprintf("%x", h.Sum(nil)) {
		fail(503, "integrity", "清单签名无效或密钥不符")
	}
	_, e = file.Seek(0, 0)
	must(e)
	reader := bufio.NewScanner(file)
	reader.Buffer(make([]byte, 65536), 16<<20)
	var total int64
	expectedAvatars := map[string]bool{}
	expectedBrand := map[string]bool{}
	seenAssets := map[string]bool{}
	assets := []snapshotAsset{}
	for reader.Scan() {
		var row snapshotRow
		must(json.Unmarshal([]byte(unseal(reader.Text())), &row))
		if row.Table == "_asset" {
			var a snapshotAsset
			must(json.Unmarshal(row.Row, &a))
			if !assetIDPattern.MatchString(a.ID) || !hexSHA256Pattern.MatchString(a.Hash) || a.Size <= 0 || a.Size > maxAssetUploadBytes*2 {
				bad()
			}
			var wantRel, wantFile string
			switch a.Kind {
			case "avatar":
				if a.SizePx != 0 {
					bad()
				}
				wantRel = "avatars/" + a.ID + ".png"
				wantFile = "asset-avatar-" + a.ID + ".png"
			case "brand":
				validSize := false
				for _, sz := range siteLogoSizes {
					if a.SizePx == sz {
						validSize = true
						break
					}
				}
				if !validSize {
					bad()
				}
				wantRel = fmt.Sprintf("brand/%s-%d.png", a.ID, a.SizePx)
				wantFile = fmt.Sprintf("asset-brand-%s-%d.png", a.ID, a.SizePx)
			default:
				bad()
			}
			if a.Rel != wantRel || a.File != wantFile || seenAssets[a.Rel] {
				bad()
			}
			dst := ""
			if out != "" {
				dst = filepath.Join(out, a.File)
			}
			func() {
				f, err := root.Open(a.File)
				must(err)
				defer f.Close()
				copyChecked(f, dst, a.Hash, a.Size)
			}()
			total += a.Size
			seenAssets[a.Rel] = true
			assets = append(assets, a)
			continue
		}
		allowed := false
		for _, name := range tables {
			if row.Table == name {
				allowed = true
				break
			}
		}
		if !allowed {
			bad()
		}
		m := M(decode(row.Row).(map[string]any))
		switch row.Table {
		case "blobs":
			obj := m.s("id")
			if !simple.MatchString(obj) {
				bad()
			}
			dst := ""
			if out != "" {
				dst = filepath.Join(out, obj)
			}
			func() {
				f, e := root.Open(obj)
				must(e)
				defer f.Close()
				copyChecked(f, dst, m.s("hash"), m.n("size"))
			}()
			total += m.n("size")
			m["pool"] = "default"
		case "users":
			m["pool"] = nil
			if !m.has("avatar_id") || m["avatar_id"] == nil {
				m["avatar_id"] = ""
			}
			if !m.has("accepted_terms_lang") || m["accepted_terms_lang"] == nil {
				m["accepted_terms_lang"] = ""
			}
			if !m.has("link_policy") || m["link_policy"] == nil {
				m["link_policy"] = M{}
			}
			if aid := m.s("avatar_id"); aid != "" {
				if !assetIDPattern.MatchString(aid) {
					bad()
				}
				expectedAvatars[aid] = true
			}
		case "site_assets":
			if m.s("kind") != "logo" {
				bad()
			}
			bid := m.s("asset_id")
			if !assetIDPattern.MatchString(bid) {
				bad()
			}
			expectedBrand[bid] = true
		case "links":
			if !m.has("token_cipher") {
				if tok := m.s("token"); tok != "" {
					m["token"] = digest(tok)
				}
			}
			if !m.has("revoked") || m["revoked"] == nil || m.s("revoked") == "" {
				m["revoked"] = time.Now().UTC().Format(time.RFC3339)
			}
			if !m.has("speed_bytes") || m["speed_bytes"] == nil {
				m["speed_bytes"] = int64(0)
			}
			m["token_cipher"] = ""
		case "visits":
			for _, col := range []string{"file", "file_name", "owner", "ip", "agent"} {
				if !m.has(col) || m[col] == nil {
					m[col] = ""
				}
			}
		case "traffic":
			if !m.has("owner") || m["owner"] == nil {
				m["owner"] = ""
			}
		case "audit":
			if !m.has("role") || m["role"] == nil {
				m["role"] = ""
			}
			if !m.has("ip") || m["ip"] == nil {
				m["ip"] = ""
			}
			if !m.has("result") || m["result"] == nil {
				m["result"] = ""
			}
			if !m.has("summary") || m["summary"] == nil {
				m["summary"] = M{}
			}
		case "history":
			if !m.has("ip") || m["ip"] == nil {
				m["ip"] = ""
			}
			if !m.has("after_vals") {
				m["after_vals"] = nil
			}
		case "pages":
			if !m.has("published") || m["published"] == nil {
				m["published"] = true
			}
			if !m.has("titles") || m["titles"] == nil {
				m["titles"] = M{}
			}
			if !m.has("bodies") || m["bodies"] == nil {
				m["bodies"] = M{}
			}
			if !m.has("builtin_rev") || m["builtin_rev"] == nil {
				m["builtin_rev"] = ""
			}
			if !m.has("builtin_bodies") || m["builtin_bodies"] == nil {
				m["builtin_bodies"] = M{}
			}
			m["draft"] = nil
			m["draft_updated"] = nil
		case "page_versions":
			for _, col := range []string{"title", "body", "published_by", "builtin_rev"} {
				if !m.has(col) || m[col] == nil {
					m[col] = ""
				}
			}
			for _, col := range []string{"titles", "bodies", "operator_snapshot", "builtin_bodies"} {
				if !m.has(col) || m[col] == nil {
					m[col] = M{}
				}
			}
			if !m.has("notify_all") || m["notify_all"] == nil {
				m["notify_all"] = false
			}
		case "page_builtin_state":
			for _, col := range []string{"current_rev", "previous_rev", "acked_rev", "acked_by", "notified_rev"} {
				if !m.has(col) || m[col] == nil {
					m[col] = ""
				}
			}
			for _, col := range []string{"current_bodies", "previous_bodies"} {
				if !m.has(col) || m[col] == nil {
					m[col] = M{}
				}
			}
		case "repo_sync_state":
			// Restored instances always start offline (scheduled checks off, pending draft cleared).
			m["singleton"] = true
			m["about_schedule"] = "off"
			m["update_schedule"] = "off"
			m["about_pending"] = M{}
			for _, col := range []string{"identity_error", "default_branch", "repo_etag", "about_etag", "releases_etag", "about_error", "about_commit", "about_notified_commit", "update_error", "highest_seen_tag", "update_notified_tag"} {
				if !m.has(col) || m[col] == nil {
					m[col] = ""
				}
			}
			for _, col := range []string{"observed_repo", "about_published_meta", "update_latest"} {
				if !m.has(col) || m[col] == nil {
					m[col] = M{}
				}
			}
			if !m.has("identity_status") || m["identity_status"] == nil || m.s("identity_status") == "" {
				m["identity_status"] = "unverified"
			}
			if !m.has("about_status") || m["about_status"] == nil || m.s("about_status") == "" {
				m["about_status"] = "never"
			}
			if !m.has("update_status") || m["update_status"] == nil || m.s("update_status") == "" {
				m["update_status"] = "never"
			}
			if !m.has("updated") || m["updated"] == nil || m.s("updated") == "" {
				m["updated"] = time.Now().UTC().Format(time.RFC3339)
			}
		case "known_devices":
			for _, col := range []string{"browser", "os"} {
				if !m.has(col) || m[col] == nil {
					m[col] = ""
				}
			}
		case "media_metadata":
			for _, col := range []string{"container", "video_codec", "audio_codec"} {
				if !m.has(col) || m[col] == nil {
					m[col] = ""
				}
			}
			for _, col := range []string{"duration_ms", "width", "height"} {
				if !m.has(col) || m[col] == nil {
					m[col] = int64(0)
				}
			}
			for _, col := range []string{"audio_tracks", "subtitle_tracks"} {
				if !m.has(col) || m[col] == nil {
					m[col] = []any{}
				}
			}
		case "about_snapshots":
			if !m.has("commit_sha") || m["commit_sha"] == nil {
				m["commit_sha"] = ""
			}
			if !m.has("published_by") || m["published_by"] == nil {
				m["published_by"] = ""
			}
		case "shares":
			if !m.has("note") || m["note"] == nil {
				m["note"] = ""
			}
		case "settings":
			switch m.s("section") {
			case "smtp", "providers", "backup", "auth":
				v := m["vals"].(map[string]any)
				v["enabled"] = false
				if m.s("section") == "auth" {
					v["registration"] = false
					v["emailLogin"] = false
					v["oauthAutoRegister"] = false
					if _, exists := v["requireUserTotp"]; !exists {
						v["requireUserTotp"] = false
					}
				}
			case "links":
				if v, ok := m["vals"].(map[string]any); ok {
					if _, exists := v["allowCreate"]; !exists {
						v["allowCreate"] = true
					}
					if _, exists := v["monthlyAction"]; !exists {
						v["monthlyAction"] = "reject"
					}
					if _, exists := v["visitDays"]; !exists {
						v["visitDays"] = int64(90)
					}
					if _, exists := v["truncateIp"]; !exists {
						v["truncateIp"] = false
					}
					if _, exists := v["bundleMaxFiles"]; !exists {
						v["bundleMaxFiles"] = defaultBundleMaxFiles
					}
					if _, exists := v["bundleMaxBytes"]; !exists {
						v["bundleMaxBytes"] = defaultBundleMaxBytes
					}
					if _, exists := v["blockHotlink"]; !exists {
						v["blockHotlink"] = false
					}
					if _, exists := v["refererWhitelist"]; !exists {
						v["refererWhitelist"] = []string{}
					}
				}
			case "storage":
				if v, ok := m["vals"].(map[string]any); ok {
					if _, exists := v["versionDays"]; !exists {
						v["versionDays"] = int64(0)
					}
				}
			}
		}
		if insert != nil {
			row.Row = json.RawMessage(jsonStr(m))
			insert(row)
		}
	}
	must(reader.Err())
	expectedCount := 0
	for aid := range expectedAvatars {
		if !seenAssets["avatars/"+aid+".png"] {
			fail(503, "integrity", "备份缺少头像文件")
		}
		expectedCount++
	}
	for bid := range expectedBrand {
		for _, sz := range siteLogoSizes {
			if !seenAssets[fmt.Sprintf("brand/%s-%d.png", bid, sz)] {
				fail(503, "integrity", "备份缺少站点标志文件")
			}
			expectedCount++
		}
	}
	if len(seenAssets) != expectedCount {
		fail(503, "integrity", "备份资源清单不一致")
	}
	return total, assets
}
func (d *db) restoreSnapshot(key string) {
	_ = d.restoreSnapshotWithRollback(key)
}

func (d *db) restoreSnapshotWithRollback(key string) func() {
	if d.one(`select id from users
		union all select id from files
		union all select id from blobs
		union all select version_id from media_metadata
		union all select id from packs
		union all select blob from pack_entries
		union all select blob from packed_staging
		union all select id from uploads
		union all select blob from replicas
		union all select object from garbage
		union all select object from transfers
		union all select id from jobs
		union all select job from copy_jobs
		union all select id from copy_items
		union all select id from node_enrollments
		union all select id from sessions
		union all select id from pools where id<>'default'
		union all select kind from site_assets
		union all select slug from pages
		union all select id::text from history
		union all select id::text from audit where not (actor='console' and action='dr-verify')
		union all select provider from identities
		union all select fingerprint from known_devices
		union all select id::text from notifications
		union all select id::text from changes
		union all select protocol from protocol_rules
		union all select id::text from visits
		union all select id::text from mail_logs
		union all select id::text from page_versions
		union all select id::text from about_snapshots
		union all select link from traffic
		union all select id from user_groups
		union all select uid from user_group_members
		union all select scope from pool_rules
		limit 1`) != nil {
		fail(409, "nonempty", "恢复只允许使用全新的空实例")
	}
	d.checkPool("default", true)
	backupRoot()
	defaultDir := filepath.Join(bulk.Name(), "default")
	dir, e := os.MkdirTemp(defaultDir, ".restore-")
	must(e)
	defer os.RemoveAll(dir)
	preVerifyAudits := d.rows("select actor,role,ip,action,target,result,summary::text summary,created from audit where actor='console' and action='dr-verify' order by id")
	if len(preVerifyAudits) > 0 {
		d.rows("delete from audit where actor='console' and action='dr-verify'")
	}
	d.rows("delete from settings")
	d.rows("delete from page_builtin_state")
	d.rows("delete from repo_sync_state")
	_, assets := inspectSnapshotAssets(key, func(r snapshotRow) {
		d.rows("insert into "+r.Table+" select * from json_populate_record(null::"+r.Table+",$1::json)", string(r.Row))
	}, dir)
	d.rows(`insert into settings(section,vals) values('audit','{"retentionDays":365,"truncateIp":false}'::jsonb) on conflict(section) do nothing`)
	d.rows("insert into repo_sync_state(singleton) values(true) on conflict do nothing")
	d.syncBuiltinLegalPages(false)
	if d.one("select id from users where role='superadmin' and status='active'") == nil {
		bad()
	}
	for _, name := range []string{"history", "audit", "mail_logs", "notifications", "versions", "visits", "changes", "page_versions", "about_snapshots"} {
		col := "id"
		if name == "versions" {
			col = "seq"
		}
		d.rows("select setval(pg_get_serial_sequence('" + name + "','" + col + "'),coalesce(max(" + col + "),0)+1,false) from " + name)
	}
	for _, a := range preVerifyAudits {
		d.rows("insert into audit(actor,role,ip,action,target,result,summary,created) values($1,$2,$3,$4,$5,$6,$7::jsonb,$8::timestamptz)",
			a.s("actor"), a.s("role"), a.s("ip"), a.s("action"), a.s("target"), a.s("result"), fallback(a.s("summary"), "{}"), a.s("created"))
	}
	d.rows("select rebuild_folder_stats()")
	d.checkPool("default", true)
	linked := []string{}
	createdDirs := []string{}
	touchedDirs := map[string]bool{"default": true}
	cleanupInstalled := func() {
		for i := len(linked) - 1; i >= 0; i-- {
			_ = os.Remove(linked[i])
		}
		for i := len(createdDirs) - 1; i >= 0; i-- {
			_ = bulk.Remove(createdDirs[i])
		}
		for rel := range touchedDirs {
			syncDirRelBestEffort(rel)
		}
	}
	installed := false
	defer func() {
		if !installed {
			cleanupInstalled()
		}
	}()
	for _, b := range d.rows("select id from blobs") {
		src := filepath.Join(dir, b.s("id"))
		dst := filepath.Join(defaultDir, b.s("id"))
		must(installStagedFile(src, dst))
		linked = append(linked, dst)
	}
	syncDirs := map[string]bool{defaultDir: true}
	for _, a := range assets {
		sub := "avatars"
		if a.Kind == "brand" {
			sub = "brand"
		}
		relDir := "default/" + sub
		if err := bulk.Mkdir(relDir, 0700); err == nil {
			createdDirs = append(createdDirs, relDir)
		} else if errors.Is(err, os.ErrExist) {
			st, lerr := bulk.Lstat(relDir)
			if lerr != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
				fail(503, "storage", "恢复目标目录异常，拒绝覆盖")
			}
		} else {
			must(err)
		}
		touchedDirs[relDir] = true
		src := filepath.Join(dir, a.File)
		dst := filepath.Join(defaultDir, a.Rel)
		must(installStagedFile(src, dst))
		linked = append(linked, dst)
		syncDirs[filepath.Join(bulk.Name(), relDir)] = true
	}
	for p := range syncDirs {
		syncDir(p)
	}
	installed = true
	return cleanupInstalled
}
func (c *request) backup(p []string) any {
	c.super()
	if c.method == "GET" {
		return M{
			"items":        c.rows(`select id,status,size,created "createdAt",verified "verifiedAt",error from snapshots order by created desc`),
			"backupStatus": c.backupStatusSummary(),
		}
	}
	if c.method != "POST" {
		bad()
	}
	if p[1] == "" {
		backupRootWritable()
		return c.one("insert into snapshots(id,status) values($1,'queued') returning id,status", id())
	}
	if p[2] == "verify" {
		backupRoot()
		size := inspectSnapshot(p[1], nil, "")
		c.rows("update snapshots set verified=now() where id=$1", p[1])
		return M{"size": size, "verified": true}
	}
	bad()
	return nil
}
func backupWorker() {
	for {
		time.Sleep(30 * time.Second)
		runBackupWorkerStep()
	}
}

// The caller holds a short READ COMMITTED transaction. Keep the lock attempt
// separate so the interval check sees the previous lock holder's commit.
func (d *db) tryQueueScheduledSnapshot() M {
	locked := d.one("select pg_try_advisory_xact_lock(915277) ok").b("ok")
	cfg := d.settings("backup")
	if locked && cfg.b("enabled") {
		d.rows("insert into snapshots(id,status) select $1,'queued' where not exists(select from snapshots where created>now()-make_interval(hours=>$2))", id(), cfg.n("intervalHours"))
	}
	return cfg
}

func runBackupWorkerStep() {
	var key string
	defer func() {
		if r := recover(); r != nil && key != "" {
			errMsg := "校验或备份失败"
			switch p := r.(type) {
			case problem:
				if (p.code == "backup" || p.code == "integrity") && p.msg != "" {
					errMsg = p.msg
				}
			case problemDetail:
				if (p.code == "backup" || p.code == "integrity") && p.msg != "" {
					errMsg = p.msg
				}
			}
			func() {
				defer func() { recover() }()
				d := connect()
				defer d.close()
				d.rows("begin")
				d.rows("update snapshots set status='failed',error=$2 where id=$1", key, errMsg)
				d.notifyRole("superadmin", "定时备份或快照校验失败，请前往「存储与灾备」排查")
				d.rows("commit")
				d.flushNotifications()
			}()
		}
	}()
	d := connect()
	defer d.close()
	d.rows("begin isolation level read committed")
	cfg := d.tryQueueScheduledSnapshot()
	d.rows("commit")

	d.rows("begin isolation level repeatable read")
	d.rows("select pg_advisory_xact_lock(915277)")
	j := d.one("select id from snapshots where status='queued' order by created limit 1 for update skip locked")
	if j != nil {
		key = j.s("id")
		size := d.snapshot(key)
		inspectSnapshot(key, nil, "")
		d.rows("update snapshots set status='ready',size=$2,verified=now() where id=$1", key, size)
	}
	d.rows("commit")
	key = ""
	if cfg.b("enabled") {
		// Verify backup directory availability before touching any existing ready snapshot status.
		backupRoot()
		if v := d.one("select id from snapshots where status='ready' and verified<now()-interval '7 days' order by verified limit 1"); v != nil {
			key = v.s("id")
			inspectSnapshot(key, nil, "")
			d.rows("update snapshots set verified=now() where id=$1", key)
			key = ""
		}
		expired := d.rows("select id from snapshots where status='ready' and created<now()-make_interval(days=>$1) and id<>(select id from snapshots where status='ready' order by created desc limit 1)", cfg.n("retainDays"))
		if len(expired) > 0 {
			root := backupRootWritable()
			for _, s := range expired {
				if !simple.MatchString(s.s("id")) {
					continue
				}
				dir := filepath.Join(root, s.s("id"))
				if _, e := os.Lstat(filepath.Join(dir, "seal")); e == nil {
					inspectSnapshot(s.s("id"), nil, "")
					must(os.RemoveAll(dir))
					d.rows("delete from snapshots where id=$1", s.s("id"))
				}
			}
		}
	}
}
