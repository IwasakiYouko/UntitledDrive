// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	_ "embed"
	"encoding"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

//go:embed migrations/storage_001.sql
var storageMigration string

//go:embed migrations/upload_001.sql
var uploadReceiptMigration string

//go:embed migrations/shares_001.sql
var shareNoteMigration string

//go:embed migrations/copy_001.sql
var copyJobsMigration string

//go:embed migrations/copy_002.sql
var copyPoolBindingMigration string

//go:embed migrations/auth_001.sql
var knownDevicesMigration string

//go:embed migrations/auth_002.sql
var userSoftDeleteMigration string

//go:embed migrations/favorites_001.sql
var favoritesCreatedMigration string

type storageMigrationStep struct {
	rev   int64
	apply func(*db)
}

var onStorageMigrationApply func(rev int64)

var storageMigrations = []storageMigrationStep{
	{rev: 1, apply: func(d *db) { d.rows(storageMigration) }},
	{rev: 2, apply: func(d *db) { d.rows(rlsMigration) }},
	{rev: 3, apply: func(d *db) { d.rows(assetsMigration) }},
	{rev: 4, apply: func(d *db) { d.rows(jobsMigration) }},
	{rev: 5, apply: func(d *db) { d.rows(installMigration) }},
	{rev: 6, apply: (*db).applyLinksRev6},
	{rev: 7, apply: func(d *db) { d.rows(linksHideMigration) }},
	{rev: 8, apply: func(d *db) { d.rows(linksRetentionMigration) }},
	{rev: 9, apply: func(d *db) { d.rows(pagesMigration) }},
	{rev: 10, apply: func(d *db) { d.rows(spaceMigration) }},
	{rev: 11, apply: func(d *db) { d.rows(auditMigration) }},
	{rev: 12, apply: func(d *db) { d.rows(mailMigration) }},
	{rev: 13, apply: func(d *db) { d.rows(linksRemindMigration) }},
	{rev: 14, apply: func(d *db) { d.rows(pagesHistoryMigration) }},
	{rev: 15, apply: func(d *db) { d.rows(pagesBuiltinMigration) }},
	{rev: 16, apply: func(d *db) { d.rows(repoSyncMigration) }},
	{rev: 17, apply: func(d *db) { d.rows(linksUserPolicyMigration) }},
	{rev: 18, apply: func(d *db) { d.rows(linksThrottleMigration) }},
	{rev: 19, apply: func(d *db) { d.rows(poolRulesMigration) }},
	{rev: 20, apply: func(d *db) { d.rows(poolWeightModeMigration) }},
	{rev: 21, apply: func(d *db) { d.rows(mediaMetaMigration) }},
	{rev: 22, apply: func(d *db) { d.rows(uploadReceiptMigration) }},
	{rev: 23, apply: func(d *db) { d.rows(shareNoteMigration) }},
	{rev: 24, apply: func(d *db) { d.rows(copyJobsMigration) }},
	{rev: 25, apply: func(d *db) { d.rows(copyPoolBindingMigration) }},
	{rev: 26, apply: func(d *db) { d.rows(knownDevicesMigration) }},
	{rev: 27, apply: func(d *db) { d.rows(userSoftDeleteMigration) }},
	{rev: 28, apply: func(d *db) { d.rows(favoritesCreatedMigration) }},
	{rev: 29, apply: func(d *db) { d.rows(mailInvitePurposeMigration) }},
	{rev: 30, apply: func(d *db) { d.rows(transferRedirectMigration) }},
	{rev: 31, apply: func(d *db) { d.rows(redirectClaimMigration) }},
	{rev: 32, apply: func(d *db) { d.rows(transferReviewMigration) }},
	{rev: 33, apply: func(d *db) { d.rows(migrationScopeMigration) }},
	{rev: 34, apply: func(d *db) { d.rows(migrationExpiryMigration) }},
	{rev: 35, apply: func(d *db) { d.rows(migrationReadbackMigration) }},
	{rev: 36, apply: func(d *db) { d.rows(migrationPlanMigration) }},
}

func expectedStorageRevision() int64 {
	return int64(len(storageMigrations))
}

func (d *db) applyStorageRevision(rev int64) {
	if rev < 1 || int(rev) > len(storageMigrations) || storageMigrations[rev-1].rev != rev {
		fail(500, "database", "存储迁移注册顺序不一致")
	}
	if d.one("select v from storage_revision where v=$1", rev) != nil {
		return
	}
	if onStorageMigrationApply != nil {
		onStorageMigrationApply(rev)
	}
	storageMigrations[rev-1].apply(d)
	d.rows("insert into storage_revision values($1)", rev)
}

func (d *db) storageSchema() {
	d.rows("create table if not exists drive.storage_revision(v int primary key)")
	for i, step := range storageMigrations {
		want := int64(i + 1)
		if step.rev != want {
			fail(500, "database", "存储迁移注册顺序不一致")
		}
		d.applyStorageRevision(want)
	}
	d.syncBuiltinLegalPages(false)
}

func checkConflictMode(mode string) {
	if mode != "" && mode != "rename" && mode != "overwrite" {
		bad()
	}
}

func (c *request) tusHeaders() bool {
	h := c.w.Header()
	h.Set("Tus-Resumable", "1.0.0")
	h.Set("Tus-Version", "1.0.0")
	if c.method == "OPTIONS" {
		h.Set("Tus-Extension", "creation,expiration,checksum,termination")
		h.Set("Tus-Checksum-Algorithm", "sha1")
		c.w.WriteHeader(204)
		return true
	}
	v := c.r.Header.Get("Tus-Resumable")
	if v != "1.0.0" && (v != "" || strings.HasPrefix(c.r.URL.Path, "/api/upload/tus") || c.r.Header.Get("Upload-Length") != "") {
		fail(412, "tus_version", "需要 Tus-Resumable 1.0.0")
	}
	return false
}

func (c *request) tusCreate() M {
	if c.r.ContentLength != 0 || c.r.Header.Get("Upload-Defer-Length") != "" || c.r.Header.Get("Upload-Concat") != "" {
		bad()
	}
	n, err := strconv.ParseUint(c.r.Header.Get("Upload-Length"), 10, 63)
	if err != nil {
		bad()
	}
	meta := M{}
	for _, item := range strings.Split(c.r.Header.Get("Upload-Metadata"), ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(item), " ")
		for i := 0; i < len(key); i++ {
			if key[i] <= ' ' || key[i] > 126 {
				bad()
			}
		}
		raw, err := base64.StdEncoding.DecodeString(value)
		if key == "" || meta.has(key) || err != nil || !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
			bad()
		}
		meta[key] = string(raw)
	}
	expected := strings.ToLower(meta.s("sha256"))
	if b, err := hex.DecodeString(expected); err != nil || expected != "" && len(b) != 32 {
		bad()
	}
	match := strings.Trim(strings.TrimSpace(fallback(c.r.Header.Get("If-Match"), meta.s("ifMatch"))), `"`)
	mode := meta.s("conflict")
	checkConflictMode(mode)
	u := c.reserve(meta.s("parentId"), fallback(meta.s("filename"), meta.s("name")), mode, int64(n))
	u = require(c.one("update uploads set tus=true,expected=$2,match_version=$3 where id=$1 returning *", u.s("id"), expected, match))
	c.status = 201
	c.w.Header().Set("Location", strings.TrimSuffix(c.r.URL.Path, "/")+"/"+u.s("id"))
	c.uploadHeaders(u)
	if n == 0 {
		result := c.complete(u)
		c.setUploadResultHeaders(result)
	}
	return M{"id": u.s("id"), "offset": 0}
}

func (c *request) setUploadResultHeaders(result M) {
	if result == nil {
		return
	}
	c.w.Header().Set("Upload-File-Id", result.s("id"))
	if name := result.s("name"); name != "" {
		c.w.Header().Set("Upload-File-Name", url.PathEscape(name))
	}
	if result.b("conflictCopy") {
		c.w.Header().Set("Upload-Conflict-Copy", "1")
		c.w.Header().Set("Upload-Conflict-Name", url.PathEscape(result.s("name")))
	}
}

func (c *request) uploadHeaders(u M) {
	h := c.w.Header()
	h.Set("Upload-Length", u.s("size"))
	h.Set("Upload-Offset", u.s("pos"))
	if u.s("expires") != "" {
		expires, e := time.Parse(time.RFC3339Nano, u.s("expires"))
		must(e)
		h.Set("Upload-Expires", expires.UTC().Format(http.TimeFormat))
	}
}

func (c *request) receipt(key string) any {
	x := require(c.one("select size,size pos,file,version,conflict_copy,conflict_original_name,conflict_original_id from upload_receipts where uid=$1 and id=$2 and expires>now()", c.uid, key))
	if x.s("file") == "" {
		fail(410, "expired", "上传已过期或取消，请重新上传")
	}
	node := clean(c.node(x.s("file"), false))
	c.uploadHeaders(x)
	c.w.Header().Set("Upload-File-Id", x.s("file"))
	if name := node.s("name"); name != "" {
		c.w.Header().Set("Upload-File-Name", url.PathEscape(name))
	}
	if x.b("conflict_copy") {
		c.w.Header().Set("Upload-Conflict-Copy", "1")
		c.w.Header().Set("Upload-Conflict-Name", url.PathEscape(node.s("name")))
	}
	switch {
	case c.method == "GET" && c.path == "/uploads/"+key:
		out := M{
			"offset":   x.n("pos"),
			"fileId":   x.s("file"),
			"name":     node.s("name"),
			"parentId": node.s("parentId"),
		}
		if sr := node.s("shareRootId"); sr != "" {
			out["shareRootId"] = sr
		}
		if x.b("conflict_copy") {
			out["conflictCopy"] = true
			if orig := x.s("conflict_original_name"); orig != "" {
				out["conflictOriginalName"] = orig
			}
			if origID := x.s("conflict_original_id"); origID != "" {
				out["conflictOriginalId"] = origID
			}
		}
		return out
	case c.method == "PATCH" && c.r.ContentLength == 0 && c.r.Header.Get("Upload-Offset") == x.s("size"):
		return nil
	case c.method == "POST" && c.path == "/uploads/"+key+"/complete":
		if node.s("versionId") == x.s("version") {
			if x.b("conflict_copy") {
				node["conflictCopy"] = true
				if orig := x.s("conflict_original_name"); orig != "" {
					node["conflictOriginalName"] = orig
				}
				if origID := x.s("conflict_original_id"); origID != "" {
					node["conflictOriginalId"] = origID
				}
			}
			return node
		}
	}
	conflict()
	return nil
}

// The DB offset is authoritative. A failed request may leave a longer tail,
// but a shorter file must never be extended with zeroes to fake recovery.
func uploadFile(u M) *os.File {
	f, e := bulk.OpenFile(u.s("pool")+"/"+u.s("id"), os.O_RDWR, 0)
	if e != nil {
		fail(503, "upload_storage", "暂存文件不可用")
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() < u.n("pos") {
		f.Close()
		fail(410, "upload_short", "暂存数据不完整，请重新上传")
	}
	return f
}

func (c *request) appendPart(u M, src io.Reader, limit int64) int64 {
	return c.appendPartWithOverflow(u, src, limit, "")
}

func (c *request) appendPartWithOverflow(u M, src io.Reader, limit int64, overflowCode string) int64 {
	failOverflow := func() {
		switch overflowCode {
		case "quota":
			if u.s("owner") != "" && u.s("owner") != c.uid {
				fail(507, "quota", "目标文件夹所有者空间不足")
			}
			fail(507, "quota", "空间不足，可在空间分析中清理")
		case "capacity":
			fail(507, "capacity", "存储池空间不足")
		case "pool_staging_full":
			failRetryAfter(503, "pool_staging_full", "服务器正在处理较多文件，请稍后重试", 30)
		default:
			fail(413, "too_large", "上传超出限制")
		}
	}
	c.checkInFlightPool(u.s("pool"))
	f := uploadFile(u)
	defer f.Close()
	if e := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		conflict()
	}
	pos := u.n("pos")
	h := sha256.New()
	if u.s("sha_state") != "" {
		restoreHash(h, u)
	} else if pos > 0 {
		// Once only, for uploads started before hash checkpoints existed.
		_, e := io.CopyN(h, f, pos)
		must(e)
	}
	if limit < 0 {
		if overflowCode == "quota" || overflowCode == "pool_staging_full" {
			failOverflow()
		}
		fail(507, "capacity", "可用空间不足")
	}
	if c.r != nil && c.method == "PATCH" && c.r.ContentLength > limit {
		fail(413, "too_large", "上传超出限制")
	}
	if st, err := f.Stat(); err != nil {
		must(err)
	} else if st.Size() > pos {
		must(f.Truncate(pos))
		if u.n("size") > 4<<20 {
			if err := syscall.Fallocate(int(f.Fd()), 1, 0, u.n("size")); err != nil && err != syscall.EOPNOTSUPP && err != syscall.ENOSYS {
				fail(507, "capacity", "无法预分配上传空间")
			}
		}
	}
	_, e := f.Seek(pos, io.SeekStart)
	must(e)
	check := sha1.New()
	var expected []byte
	if c.r != nil && c.r.Header.Get("Upload-Checksum") != "" {
		alg, value, _ := strings.Cut(c.r.Header.Get("Upload-Checksum"), " ")
		expected, e = base64.StdEncoding.DecodeString(value)
		if alg != "sha1" || e != nil || len(expected) != sha1.Size {
			bad()
		}
	}
	w := io.MultiWriter(f, h, check)
	var written int64
	for {
		maxPart := min(int64(64<<20), limit-written)
		n, err := io.Copy(w, io.LimitReader(src, maxPart))
		must(err)
		written += n
		must(syscall.Fdatasync(int(f.Fd())))
		if written == limit {
			extra, err := io.CopyN(io.Discard, src, 1)
			if extra != 0 {
				failOverflow()
			}
			if err != io.EOF {
				must(err)
			}
			break
		}
		if n < maxPart {
			break
		}
		if expected == nil && c.r != nil && c.method == "PATCH" && c.packs == nil {
			state, err := h.(encoding.BinaryMarshaler).MarshalBinary()
			must(err)
			u["sha_state"] = seal(codec.EncodeToString(state))
			x := c.progress(u, pos+written)
			u["pos"] = x["pos"]
			u["expires"] = x["expires"]
			c.rows("commit")
			c.rows("begin")
			c.rows("select pg_advisory_xact_lock(915277)")
			require(c.one("select id from uploads where id=$1 and uid=$2 and pos=$3 and expires>now() and deadline>now() for update", u.s("id"), c.uid, pos+written))
			require(c.one("select s.id from sessions s join users u on u.id=s.uid where s.id=$1 and s.uid=$2 and u.status='active' and s.expires>now()", c.sid, c.uid))
			writable(c.folder(u.s("parent")))
			c.checkInFlightPool(u.s("pool"))
		}
	}
	if expected != nil && !bytes.Equal(check.Sum(nil), expected) {
		fail(460, "checksum", "分段校验失败")
	}
	state, e := h.(encoding.BinaryMarshaler).MarshalBinary()
	must(e)
	u["sha_state"] = seal(codec.EncodeToString(state))
	u["sum"] = fmt.Sprintf("%x", h.Sum(nil))
	return pos + written
}

func restoreHash(h any, u M) {
	raw := unseal(u.s("sha_state"))
	if raw == "" {
		fail(410, "upload_corrupt", "上传校验状态损坏，请重新上传")
	}
	state, err := codec.DecodeString(raw)
	if err != nil || h.(encoding.BinaryUnmarshaler).UnmarshalBinary(state) != nil {
		fail(410, "upload_corrupt", "上传校验状态损坏，请重新上传")
	}
}

func (c *request) upload(p []string) any {
	if p[3] != "" || p[2] != "" && (c.method != "POST" || p[2] != "complete") {
		missing()
	}
	if p[1] == "" {
		switch c.method {
		case "GET":
			return list(c.rows(`select id,name,parent "parentId",size,pos "offset",expires,tus from uploads where uid=$1 and expires>now() and deadline>now()`, c.uid))
		case "POST":
			if c.r.Header.Get("Tus-Resumable") != "" {
				return c.tusCreate()
			}
			m := c.data
			checkConflictMode(m.s("conflict"))
			u := c.reserve(m.s("parentId"), m.s("name"), m.s("conflict"), m.n("size"))
			if match := strings.Trim(strings.TrimSpace(fallback(c.r.Header.Get("If-Match"), m.s("ifMatch"))), `"`); match != "" {
				c.rows("update uploads set match_version=$2 where id=$1", u.s("id"), match)
			}
			return M{"id": u.s("id"), "offset": 0}
		}
		bad()
	}
	sql := "select *,(expires<=clock_timestamp() or deadline<=clock_timestamp()) expired from uploads where id=$1 and uid=$2"
	if c.method != "GET" {
		sql += " for update"
	}
	u := c.one(sql, p[1], c.uid)
	if u == nil {
		return c.receipt(p[1])
	}
	if u.b("expired") {
		fail(410, "expired", "上传已过期，请重新上传")
	}
	if c.method == "DELETE" {
		c.rows("delete from uploads where id=$1", p[1])
		return nil
	}
	writable(c.folder(u.s("parent")))
	c.checkInFlightPool(u.s("pool"))
	if u.b("tus") && c.r.Header.Get("Tus-Resumable") != "1.0.0" {
		fail(412, "tus_version", "需要 Tus-Resumable 1.0.0")
	}
	switch c.method {
	case "GET":
		uploadFile(u).Close()
		c.uploadHeaders(u)
		return M{"offset": u.n("pos")}
	case "PATCH":
		if c.r.Header.Get("Content-Type") != "application/offset+octet-stream" {
			fail(415, "content_type", "需要 application/offset+octet-stream")
		}
		gotOffset, err := strconv.ParseInt(c.r.Header.Get("Upload-Offset"), 10, 64)
		if err != nil || gotOffset < 0 {
			bad()
		}
		if gotOffset != u.n("pos") {
			conflict()
		}
		pos := c.appendPart(u, c.r.Body, u.n("size")-u.n("pos"))
		u = c.progress(u, pos)
		c.uploadHeaders(u)
		if u.b("tus") && pos == u.n("size") {
			result := c.complete(u)
			c.setUploadResultHeaders(result)
		}
		return nil
	case "POST":
		if p[2] == "complete" {
			result := c.complete(u)
			c.setUploadResultHeaders(result)
			return result
		}
	}
	bad()
	return nil
}

func (c *request) progress(u M, pos int64) M {
	x := c.one(`update uploads set pos=$2,sha_state=$3,
		expires=case when pos=$2 then expires else least(deadline,clock_timestamp()+interval '24 hours') end
		where id=$1 and pos=$4 and uid=$5 and deadline>clock_timestamp() returning *`,
		u.s("id"), pos, u.s("sha_state"), u.n("pos"), c.uid)
	if x == nil {
		fail(410, "expired", "上传已过期")
	}
	return x
}
