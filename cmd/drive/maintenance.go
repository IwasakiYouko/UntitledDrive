// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func (d *db) checkFsckPool(pid, driver string) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	d.checkPool(pid, false)
	if driver == "smb" || driver == "nfs" {
		prof, remote := d.remote(pid)
		if !remote {
			return false
		}
		mfs, err := statPoolFS(prof.Mount)
		if err != nil || !mountMagicOK(prof.Driver, mfs.fsType) {
			return false
		}
	}
	return true
}

type fsckSummary struct {
	checked        int
	failed         int
	packViolations int
	localOK        int
	cacheSynced    int
	cachePending   int
	remoteReadback int
	hasRemote      bool
}

func (d *db) runFsckReport(pool string) fsckSummary {
	var targetPools []M
	if pool != "" {
		targetPools = []M{require(d.one("select id,driver from pools where id=$1", pool))}
	} else {
		targetPools = d.rows("select id,driver from pools order by id")
	}
	var out fsckSummary
	badPools := map[string]bool{}
	poolDrivers := make(map[string]string, len(targetPools))
	for _, p := range targetPools {
		pid, drv := p.s("id"), p.s("driver")
		poolDrivers[pid] = drv
		if drv != "local" {
			out.hasRemote = true
		}
		if !d.checkFsckPool(pid, drv) {
			badPools[pid] = true
			out.failed++
			fmt.Println("sentinel", pid)
		}
	}
	for _, b := range d.rows("select id,pool,hash,size from blobs where pool=$1 or $1='' union all select b.id,r.pool,b.hash,b.size from blobs b join replicas r on r.blob=b.id where r.pool=$1 or $1='' ", pool) {
		pid := b.s("pool")
		if badPools[pid] {
			continue
		}
		ok, src := d.verifyBlobSource(pid, poolDrivers[pid], b.s("id"), b.s("hash"), b.n("size"))
		out.checked++
		if !ok {
			out.failed++
			fmt.Println("mismatch", pid, b.s("id"))
			continue
		}
		switch src {
		case "local_cache_synced":
			out.cacheSynced++
		case "local_cache_pending":
			out.cachePending++
			fmt.Println("local_cache_unconfirmed_remote", pid, b.s("id"))
		case "remote_readback":
			out.remoteReadback++
		default:
			out.localOK++
		}
	}
	for _, row := range d.rows(`select pe.pool entry_pool,pk.pool pack_pool,pe.pack,pe.blob
		from pack_entries pe join packs pk on pk.id=pe.pack
		where pe.pool<>pk.pool and ($1='' or pe.pool=$1 or pk.pool=$1)
		order by pe.pack,pe.pool,pe.blob`, pool) {
		out.packViolations++
		out.failed++
		fmt.Println("cross_pool_pack", row.s("pack"), row.s("pack_pool"), row.s("entry_pool"), row.s("blob"))
	}
	for _, row := range d.rows(`select pe.pool entry_pool,pe.pack,pe.blob
		from pack_entries pe
		where ($1='' or pe.pool=$1)
		  and not exists(select 1 from blobs b where b.id=pe.blob and b.pool=pe.pool)
		  and not exists(select 1 from replicas r where r.blob=pe.blob and r.pool=pe.pool)
		  and not exists(select 1 from garbage g where g.object=pe.blob and g.pool=pe.pool)
		  and not exists(select 1 from packed_staging ps where ps.blob=pe.blob and ps.pool=pe.pool)
		  and (exists(select 1 from blobs b2 where b2.id=pe.blob and b2.pool<>pe.pool)
		    or exists(select 1 from replicas r2 where r2.blob=pe.blob and r2.pool<>pe.pool))
		order by pe.pool,pe.pack,pe.blob`, pool) {
		out.packViolations++
		out.failed++
		fmt.Println("cross_pool_pack_ref", row.s("entry_pool"), row.s("pack"), row.s("blob"))
	}
	for _, row := range d.rows(`select pe.pool,pe.pack,pe.blob
		from pack_entries pe join packs pk on pk.id=pe.pack
		where pe.pool=pk.pool and ($1='' or pe.pool=$1)
		  and (pe.start_pos<0 or pe.length<0 or pe.start_pos+$2+pe.length>pk.bytes)
		order by pe.pool,pe.pack,pe.start_pos`, pool, int64(packHeaderSize)) {
		out.packViolations++
		out.failed++
		fmt.Println("pack_bounds", row.s("pool"), row.s("pack"), row.s("blob"))
	}
	fmt.Println("checked", out.checked, "failed", out.failed)
	if out.packViolations > 0 {
		fmt.Println("pack_violations", out.packViolations)
	}
	if out.hasRemote {
		fmt.Printf("scope local=%d local_cache_only=%d local_cache_unconfirmed_remote=%d remote_readback=%d\n",
			out.localOK, out.cacheSynced, out.cachePending, out.remoteReadback)
	}
	return out
}

func (d *db) runFsck(pool string) {
	if s := d.runFsckReport(pool); s.failed != 0 {
		fail(503, "fsck", "内容核验失败")
	}
}

func existingInstanceKeyID(stateDir string) string {
	key := filepath.Join(stateDir, "master.key")
	info, e := os.Lstat(key)
	if e != nil {
		fail(503, "storage", "缺少 master.key，只读核验不会初始化实例")
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		fail(503, "storage", "master.key 权限不符合要求")
	}
	k, e := os.ReadFile(key)
	must(e)
	return digest(string(k))
}

// fsckReadOnlyCLI executes single-pool `drive fsck --pool <id>` strictly read-only before
// main() runs master.key generation, schema migrations, or default-pool initialization.
func fsckReadOnlyCLI(stateDir string, args []string) {
	f := flag.NewFlagSet("fsck", flag.ContinueOnError)
	pool := f.String("pool", "", "pool ID")
	if err := f.Parse(args); err != nil || f.NArg() != 0 || *pool == "" {
		bad()
	}
	keyID := existingInstanceKeyID(stateDir)
	loadProfiles()
	d := connect()
	defer d.close()
	d.rows("BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY")
	if !d.one("select to_regclass('drive.installation') is not null ok").b("ok") {
		fail(503, "database", "数据库尚未初始化，只读核验不会执行迁移或建池")
	}
	if d.one("select singleton from installation where key_id=$1", keyID) == nil {
		fail(503, "storage", "master.key 与数据库实例不匹配")
	}
	d.runFsck(*pool)
}

var (
	beforeMaintenanceCommit func()
	maintenanceCommitFn     = func(d *db) (txCommitOutcome, string) { return d.commitExplicit() }
	maintenanceRollbackFn   = func(d *db) bool { return d.rollbackExplicit() }
)

func maintenance(args []string) {
	d := connect()
	outcome := txCommitNotAttempted
	var c *request
	defer func() {
		switch outcome {
		case txCommitConfirmed:
		case txCommitNotAttempted:
			if maintenanceRollbackFn(d) {
				if c != nil {
					for i := len(c.rollback) - 1; i >= 0; i-- {
						c.rollback[i]()
					}
				}
			} else if c != nil && len(c.rollback) > 0 {
				log.Printf("WARNING maintenance rollback unconfirmed on abnormal connection; preserving newly installed files on disk for operator verification")
			}
		case txCommitRolledBack:
			if c != nil {
				for i := len(c.rollback) - 1; i >= 0; i-- {
					c.rollback[i]()
				}
			}
		case txCommitUncertain:
			if c != nil && len(c.rollback) > 0 {
				log.Printf("WARNING maintenance commit outcome uncertain; preserving newly installed files on disk (verify database state and run drive fsck --pool default)")
			}
		}
		d.close()
	}()
	isolate := len(args) == 3 && args[0] == "dr" && args[1] == "isolate-transfer-proofs" && args[2] == "--yes"
	d.rows("begin")
	d.rows("select pg_advisory_xact_lock(915277)")
	c = &request{db: d, uid: "console", role: "superadmin"}
	if args[0] == "fsck" {
		f := flag.NewFlagSet("fsck", flag.ContinueOnError)
		pool := f.String("pool", "", "pool ID")
		if err := f.Parse(args[1:]); err != nil || f.NArg() != 0 {
			bad()
		}
		d.runFsck(*pool)
		return
	}
	if !slices.Contains(args, "--yes") {
		fmt.Println("将执行", args, "，输入 yes 确认")
		var reply string
		fmt.Scanln(&reply)
		if reply != "yes" {
			return
		}
	} else {
		args = slices.DeleteFunc(args, func(s string) bool { return s == "--yes" })
	}
	if len(args) < 2 {
		bad()
	}
	output := "完成"
	switch args[0] {
	case "dr":
		if isolate {
			if d.one("select singleton from installation where key_id=$1", existingInstanceKeyID(stateDir)) == nil {
				fail(503, "storage", "master.key 与数据库实例不匹配")
			}
			output = fmt.Sprintf("已隔离 %d 条旧转存证明", c.isolateTransferProofs())
			break
		}
		if len(args) != 3 {
			bad()
		}
		switch args[1] {
		case "restore":
			c.rollback = append(c.rollback, d.restoreSnapshotWithRollback(args[2]))
		case "verify":
			inspectSnapshot(args[2], nil, "")
		default:
			bad()
		}
		c.audit("dr-"+args[1], args[2])
	case "admin":
		if len(args) != 3 {
			bad()
		}
		targetEmail := strings.TrimSpace(args[2])
		if targetEmail == "" {
			bad()
		}
		matches := d.rows("select id,verified from users where lower(email)=lower($1) order by verified desc,created asc", targetEmail)
		var uid string
		for _, r := range matches {
			if r.b("verified") {
				uid = r.s("id")
				break
			}
		}
		if uid == "" && len(matches) == 1 {
			uid = matches[0].s("id")
		}
		if uid == "" {
			missing()
		}
		switch args[1] {
		case "reset-2fa":
			d.rows("update users set totp='',recovery='[]' where id=$1", uid)
			d.rows("delete from sessions where uid=$1", uid)
			d.rows("delete from challenges where subject=$1", uid)
		case "issue-reset-link":
			t := id()
			d.rows("delete from challenges where subject=$1 and purpose='reset-token'", uid)
			d.rows("insert into challenges(digest,purpose,subject,expires) values($1,'reset-token',$2,now()+interval '15 minutes')", digest(t), uid)
			output = publicOrigin() + "/reset?token=" + t
		default:
			bad()
		}
		c.audit(args[1], uid)
	case "auth":
		if len(args) != 3 || args[1] != "disable-idp" || args[2] != "--all" {
			bad()
		}
		provRow := require(d.one("select version from settings where section='providers'"))
		c.save("providers", M{"enabled": false}, provRow.n("version"))
		d.rows("delete from sessions where method not in ('password','email','totp')")
		d.rows("delete from challenges where (purpose='totp' and split_part(payload,'|',1) not in ('password','email','')) or purpose='oauth-register'")
		c.audit("auth-disable-idp", "all")
		output = "已停用全部第三方快捷登录并注销非本地登录会话"
	case "settings":
		switch {
		case len(args) == 2 && args[1] == "safe-mode":
			capRow := require(d.one("select version from settings where section='captcha'"))
			safeCap := M{
				"mode":   "local",
				"attack": false,
				"routes": M{
					"login":    "local",
					"email":    "local",
					"register": "local",
					"reset":    "local",
					"unlock":   "local",
				},
			}
			c.save("captcha", safeCap, capRow.n("version"))
			if provRow := d.one("select version,vals from settings where section='providers'"); provRow != nil {
				if provVals, ok := provRow["vals"].(map[string]any); ok && M(provVals).b("enabled") {
					c.save("providers", M{"enabled": false}, provRow.n("version"))
				}
			}
			c.audit("settings-safe-mode", "captcha")
			output = "已进入安全模式：人机验证已恢复内置 PoW，受攻击模式与第三方快捷登录已关闭"
		case len(args) == 4 && args[1] == "rollback" && args[2] == "--to":
			x := require(d.one("select section,vals from history where id=$1", args[3]))
			section := x.s("section")
			curRow := require(d.one("select version,vals from settings where section=$1", section))
			curRaw, _ := curRow["vals"].(map[string]any)
			histRaw, _ := x["vals"].(map[string]any)
			mergedRaw, _, _, _ := buildRestoreTarget(section, curRaw, histRaw)
			c.save(section, mergedRaw, curRow.n("version"))
			c.audit("rollback", section)
		default:
			bad()
		}
	case "storage":
		if len(args) < 2 || args[1] != "reseal" {
			bad()
		}
		f := flag.NewFlagSet("reseal", flag.ContinueOnError)
		poolFlag := f.String("pool", "default", "local pool ID")
		if err := f.Parse(args[2:]); err != nil || f.NArg() != 0 {
			bad()
		}
		pid := strings.TrimSpace(*poolFlag)
		if pid == "" {
			pid = "default"
		}
		if !simple.MatchString(pid) {
			bad()
		}
		p := require(d.one("select id,driver,marker from pools where id=$1", pid))
		if p.s("driver") != "local" {
			fail(400, "invalid", "仅本地存储池支持重签 .drive 哨兵")
		}
		pInfo, err := bulk.Lstat(pid)
		if err != nil || !pInfo.IsDir() {
			fail(503, "storage", "存储池目录不存在或不是目录，请先核查挂载后再执行 reseal")
		}
		sentinelPath := pid + "/.drive"
		oldBytes, hadOld := []byte(nil), false
		if b, rerr := bulk.ReadFile(sentinelPath); rerr == nil {
			oldBytes = b
			hadOld = true
		}
		newMarker := id()
		tmpPath := pid + "/.drive.reseal." + id()
		tf, err := bulk.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			fail(503, "storage", "无法写入临时哨兵文件")
		}
		if _, err := tf.WriteString(newMarker); err != nil {
			_ = tf.Close()
			_ = bulk.Remove(tmpPath)
			fail(503, "storage", "写入哨兵文件失败")
		}
		if err := tf.Sync(); err != nil {
			_ = tf.Close()
			_ = bulk.Remove(tmpPath)
			fail(503, "storage", "同步哨兵文件失败")
		}
		if err := tf.Close(); err != nil {
			_ = bulk.Remove(tmpPath)
			fail(503, "storage", "关闭哨兵文件失败")
		}
		if err := bulk.Rename(tmpPath, sentinelPath); err != nil {
			_ = bulk.Remove(tmpPath)
			fail(503, "storage", "替换哨兵文件失败")
		}
		c.rollback = append(c.rollback, func() {
			if hadOld {
				if rf, rerr := bulk.OpenFile(sentinelPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600); rerr == nil {
					_, _ = rf.Write(oldBytes)
					_ = rf.Sync()
					_ = rf.Close()
				}
			} else {
				_ = bulk.Remove(sentinelPath)
			}
		})
		d.rows("update pools set marker=$2 where id=$1", pid, newMarker)
		c.audit("storage-reseal", pid)
		output = "已重签存储池哨兵: " + pid
	case "import":
		c.importFiles(args[1:])
	default:
		bad()
	}
	if beforeMaintenanceCommit != nil {
		beforeMaintenanceCommit()
	}
	outcome = txCommitUncertain
	var sqlstate string
	outcome, sqlstate = maintenanceCommitFn(d)
	switch outcome {
	case txCommitConfirmed:
		c.rollback = nil
		fmt.Println(output)
	case txCommitRolledBack:
		switch sqlstate {
		case "23505", "23503", "40001", "40P01":
			conflict()
		case "23514", "22P02", "22003":
			bad()
		default:
			fail(503, "database", "事务已明确回滚，已清理本次新建文件，修复后可重试")
		}
	default:
		outcome = txCommitUncertain
		if isolate {
			fail(503, "commit_uncertain", "隔离提交结果不明，请保持停写并重试隔离")
		}
		fail(503, "commit_uncertain", "数据库提交结果不明，已保留本次写入磁盘的文件以防误删，请先核查数据库状态并执行 drive fsck --pool default")
	}
}

// Caller holds the maintenance writer lock. The operator must keep all
// writers stopped throughout recovery, including between CLI invocations.
func (c *request) isolateTransferProofs() int64 {
	c.rows("lock table transfers, transfer_holds, transfer_unissued, redirect_claims in exclusive mode nowait")
	if c.one(`select from pg_stat_activity where datname=current_database() and pid<>pg_backend_pid()
		and (backend_type='client backend' or backend_type is null) union all select from live_redirect_claims limit 1`) != nil {
		fail(409, "busy", "请先停止服务和后台任务，断开其他数据库连接")
	}
	// Keep the full record and its unique ticket. Redirects update next_*
	// but cannot remove the quarantine, even if they refresh both xmin values.
	n := c.one(`with isolated as (
		update transfer_unissued set ticket=$1||ticket where not starts_with(ticket,$1) returning 1
	) select count(*) n from isolated`, isolatedTicketPrefix).n("n")
	c.auditWith("dr-isolate-transfer-proofs", "transfer_unissued", "success", M{"count": n})
	return n
}

type importNameIssue struct {
	Path      string `json:"path"`
	Suggested string `json:"suggested"`
	Reason    string `json:"reason"`
}

type importPreflightReport struct {
	Files               int               `json:"files"`
	TotalBytes          int64             `json:"totalBytes"`
	QuotaAvailable      int64             `json:"quotaAvailable"`
	QuotaOK             bool              `json:"quotaOk"`
	HDDBytesAvailable   int64             `json:"hddBytesAvailable"`
	HDDOK               bool              `json:"hddOk"`
	NameConflicts       []string          `json:"nameConflicts"`
	IllegalNames        []importNameIssue `json:"illegalNames"`
	OutOfBoundsSymlinks []string          `json:"outOfBoundsSymlinks"`
	SkippedNonRegular   []string          `json:"skippedNonRegular"`
	entries             []string
}

func sanitizeImportName(name string) (string, bool, string) {
	orig := name
	reasons := []string{}
	if !utf8.ValidString(name) {
		name = strings.ToValidUTF8(name, "_")
		reasons = append(reasons, "invalid_utf8")
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		var b strings.Builder
		b.Grow(len(name))
		for _, r := range name {
			if !unicode.IsControl(r) {
				b.WriteRune(r)
			}
		}
		name = b.String()
		reasons = append(reasons, "control_chars")
	}
	if strings.ContainsAny(name, "/\\") {
		name = strings.NewReplacer("/", "_", "\\", "_").Replace(name)
		reasons = append(reasons, "path_separator")
	}
	if trimmed := strings.TrimSpace(name); trimmed != name {
		name = trimmed
		reasons = append(reasons, "surrounding_whitespace")
	}
	if name == "" || name == "." || name == ".." {
		name = "unnamed"
		reasons = append(reasons, "reserved_name")
	}
	if len(name) > 255 {
		ext := path.Ext(name)
		if len(ext) > 32 || len(ext) == len(name) {
			ext = ""
		}
		maxStem := 255 - len(ext)
		stem := name[:len(name)-len(ext)]
		for len(stem) > maxStem {
			_, sz := utf8.DecodeLastRuneInString(stem)
			stem = stem[:len(stem)-sz]
		}
		stem = strings.TrimSpace(stem)
		if stem == "" {
			stem = "unnamed"
		}
		name = stem + ext
		reasons = append(reasons, "too_long")
	}
	if name == orig && len(reasons) == 0 {
		return name, false, ""
	}
	return name, true, strings.Join(reasons, ",")
}

func withinResolvedDir(baseDir, candidate string) bool {
	if candidate == baseDir {
		return true
	}
	return strings.HasPrefix(candidate, baseDir+string(os.PathSeparator))
}

// preflightImport performs a strictly read-only IMP-01/IMP-02 scan under the
// whitelisted IMPORT_MOUNT root, checking symlink escape bounds, CR-16 name
// legality, destination conflicts, user quota, and HDD free space without
// writing any database rows or storage files.
func (c *request) preflightImport(resolvedMountDir string, root *os.Root, fromRel, targetParentID string) importPreflightReport {
	rep := importPreflightReport{
		NameConflicts:       []string{},
		IllegalNames:        []importNameIssue{},
		OutOfBoundsSymlinks: []string{},
		SkippedNonRegular:   []string{},
	}
	// Use PostgreSQL lower() per segment, just like live_name. Keep the
	// same target paths across batches, including folders not yet in the DB.
	type target struct{ name, kind, id string }
	targets := make(map[string]target)
	type candidate struct {
		rel   string
		parts []string
	}
	var pending []candidate
	checkBatch := func() {
		if len(pending) == 0 {
			return
		}
		var names []string
		for _, file := range pending {
			names = append(names, file.parts...)
		}
		folded := make(map[string]string)
		for _, row := range c.rows("select name,lower(name) folded from jsonb_array_elements_text($1::jsonb) as parts(name)", jsonStr(names)) {
			folded[row.s("name")] = row.s("folded")
		}
		for _, file := range pending {
			parent, key := targetParentID, ""
			for i, name := range file.parts {
				key += "/" + folded[name]
				leaf := i == len(file.parts)-1
				child, exists := targets[key]
				if !exists {
					// An empty parent ID means the root only for the first segment.
					var row M
					if i == 0 || parent != "" {
						row = c.one("select id,name,kind from files where owner=$1 and coalesce(parent,'')=$2 and lower(name)=$3 and deleted is null", c.uid, parent, folded[name])
					}
					if row != nil {
						child = target{row.s("name"), row.s("kind"), row.s("id")}
						exists = true
					} else {
						child = target{name: name, kind: "folder"}
						if leaf {
							child.kind = "file"
						}
					}
					targets[key] = child
				}
				// importFiles reuses only an exact-name folder. Any other
				// occupied slot, including a file used as a parent, conflicts.
				if exists && (leaf || child.kind != "folder" || child.name != name) {
					rep.NameConflicts = append(rep.NameConflicts, file.rel)
					break
				}
				parent = child.id
			}
		}
		pending = pending[:0]
	}
	must(fs.WalkDir(root.FS(), fromRel, func(n string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&fs.ModeSymlink != 0 {
			absEntry := filepath.Join(resolvedMountDir, filepath.FromSlash(n))
			resolved, err := filepath.EvalSymlinks(absEntry)
			if err != nil || !withinResolvedDir(resolvedMountDir, resolved) {
				rep.OutOfBoundsSymlinks = append(rep.OutOfBoundsSymlinks, n)
			} else {
				rep.SkippedNonRegular = append(rep.SkippedNonRegular, n)
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			rep.SkippedNonRegular = append(rep.SkippedNonRegular, n)
			return nil
		}
		rel := n
		if fromRel != "." {
			if n == fromRel {
				rel = path.Base(n)
			} else {
				rel = strings.TrimPrefix(n, fromRel+"/")
			}
		}
		parts := strings.Split(rel, "/")
		cleanParts := make([]string, len(parts))
		var changedReasons []string
		for i, seg := range parts {
			cleanSeg, changed, reason := sanitizeImportName(seg)
			cleanParts[i] = cleanSeg
			if changed {
				changedReasons = append(changedReasons, reason)
			}
		}
		cleanRel := strings.Join(cleanParts, "/")
		if len(changedReasons) > 0 {
			rep.IllegalNames = append(rep.IllegalNames, importNameIssue{
				Path:      rel,
				Suggested: cleanRel,
				Reason:    strings.Join(changedReasons, ";"),
			})
		}
		pending = append(pending, candidate{rel, cleanParts})
		if len(pending) == 256 {
			checkBatch()
		}
		rep.Files++
		rep.TotalBytes += info.Size()
		rep.entries = append(rep.entries, n)
		return nil
	}))
	checkBatch()
	u := c.user(c.uid)
	quotaAvail := max(int64(0), u.n("quota")-u.n("used")-c.reservedQuota(c.uid))
	hddAvail := free()
	rep.QuotaAvailable = quotaAvail
	rep.QuotaOK = rep.TotalBytes <= quotaAvail
	rep.HDDBytesAvailable = hddAvail
	rep.HDDOK = rep.TotalBytes <= hddAvail
	return rep
}

func (c *request) importFiles(args []string) {
	f := flag.NewFlagSet("import", flag.ExitOnError)
	from := f.String("from", ".", "source")
	to := f.String("to-path", "/", "target")
	user := f.String("to-user", "", "verified email")
	mode := f.String("mode", "copy", "copy")
	dry := f.Bool("dry-run", false, "preflight")
	must(f.Parse(args))
	dir := os.Getenv("IMPORT_MOUNT")
	if !filepath.IsAbs(dir) || dir == "/" || !fs.ValidPath(*from) || *mode != "copy" {
		bad()
	}
	dir, e := filepath.EvalSymlinks(dir)
	must(e)
	for _, other := range []string{bulk.Name(), os.Getenv("DRIVE_STATE")} {
		other, e = filepath.EvalSymlinks(other)
		must(e)
		if strings.HasPrefix(dir+"/", other+"/") || strings.HasPrefix(other+"/", dir+"/") {
			bad()
		}
	}
	root, e := os.OpenRoot(dir)
	must(e)
	defer root.Close()
	c.uid = require(c.one("select id from users where verified and lower(email)=lower($1) and status='active'", *user)).s("id")
	parent := ""
	for _, part := range strings.Split(strings.Trim(*to, "/"), "/") {
		if part != "" {
			parent = require(c.one("select id from tree where owner=$1 and coalesce(parent,'')=$2 and name=$3 and kind='folder' and not trashed", c.uid, parent, nameOK(part))).s("id")
		}
	}
	rep := c.preflightImport(dir, root, *from, parent)
	if *dry {
		fmt.Println(jsonStr(rep))
		return
	}
	for _, sym := range rep.OutOfBoundsSymlinks {
		fmt.Printf("skip out-of-bounds symlink %q\n", sym)
	}
	for _, sk := range rep.SkippedNonRegular {
		fmt.Printf("skip non-regular %q\n", sk)
	}
	c.quota(c.uid, rep.TotalBytes)
	if rep.TotalBytes > free() {
		conflict()
	}
	fmt.Println("files", rep.Files, "bytes", rep.TotalBytes)
	for _, n := range rep.entries {
		par := parent
		relative := strings.TrimPrefix(n, *from+"/")
		if n == *from {
			relative = path.Base(n)
		}
		for _, part := range strings.Split(path.Dir(relative), "/") {
			if part == "." {
				continue
			}
			folder := c.one("select id from files where owner=$1 and coalesce(parent,'')=$2 and name=$3 and kind='folder' and deleted is null", c.uid, par, part)
			if folder == nil {
				par = c.newNode(c.uid, par, part, "folder")
			} else {
				par = folder.s("id")
			}
		}
		func() {
			src, err := root.Open(n)
			must(err)
			defer src.Close()
			info, err := src.Stat()
			must(err)
			if !info.Mode().IsRegular() {
				bad()
			}
			u := c.reserve(par, path.Base(n), "", info.Size())
			u["pos"] = c.appendPart(u, src, info.Size())
			c.complete(u)
		}()
	}
	c.audit("import", parent)
}
