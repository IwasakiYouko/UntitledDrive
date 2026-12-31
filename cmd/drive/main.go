// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/001.sql
var migration string

//go:embed migrations/002.sql
var secondMigration string

//go:embed migrations/003.sql
var thirdMigration string

//go:embed migrations/004.sql
var fourthMigration string

type schemaMigrationStep struct {
	rev int64
	sql string
}

var schemaMigrations = []schemaMigrationStep{
	{rev: 1, sql: migration},
	{rev: 2, sql: secondMigration},
	{rev: 3, sql: thirdMigration},
	{rev: 4, sql: fourthMigration},
}

func expectedSchemaVersion() int64 {
	return int64(len(schemaMigrations))
}

type M map[string]any

func (m M) s(k string) string {
	if m[k] == nil {
		return ""
	}
	return fmt.Sprint(m[k])
}
func (m M) n(k string) int64 {
	switch v := m[k].(type) {
	case nil:
		return 0
	case int:
		return int64(v)
	case int64:
		return v
	case json.Number:
		return number(v.String())
	case float64:
		if !math.IsNaN(v) && !math.IsInf(v, 0) && math.Trunc(v) == v && v >= -9007199254740992 && v <= 9007199254740992 {
			return int64(v)
		}
		bad()
	}
	return number(m.s(k))
}
func (m M) b(k string) bool   { return m[k] == true }
func (m M) has(k string) bool { _, ok := m[k]; return ok }
func number(s string) int64 {
	n, e := strconv.ParseInt(s, 10, 64)
	if e != nil {
		bad()
	}
	return n
}
func fallback(a, b string) string {
	if a == "" {
		return b
	}
	return a
}
func decode(b []byte) any {
	var v any
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF {
		bad()
	}
	return v
}
func jsonStr(v any) string   { b, e := json.Marshal(v); must(e); return string(b) }
func id() string             { return rand.Text() + rand.Text() }
func digest(x string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(x))) }

type problem struct {
	status    int
	code, msg string
}

type problemDetail struct {
	problem
	extra         M
	retryAfterSec int
}

func fail(n int, c, s string)                   { panic(problem{n, c, s}) }
func failExtra(n int, c, s string, e M)         { panic(problemDetail{problem: problem{n, c, s}, extra: e}) }
func failRetryAfter(n int, c, s string, sec int) { panic(problemDetail{problem: problem{n, c, s}, retryAfterSec: sec}) }
func bad()                    { fail(400, "invalid", "参数不正确") }
func deny()                   { fail(403, "forbidden", "没有操作权限") }
func missing()                { fail(404, "not_found", "未找到资源") }
func conflict()               { fail(409, "conflict", "名称重复或内容已变更") }
func unavailable()            { fail(501, "unavailable", "此能力尚未接入") }
func must(e error) {
	if e != nil {
		log.Print(e)
		fail(503, "storage", "资源不可用")
	}
}
func require(m M) M {
	if m == nil {
		missing()
	}
	return m
}

var bulk *os.Root
var stateDir, token, origin, dummy string

func resolvedStateDir() string { return fallback(os.Getenv("DRIVE_STATE"), stateDir) }
var box cipher.AEAD
var codec = base64.RawURLEncoding

func seal(s string) string { return codec.EncodeToString(box.Seal(nil, nil, []byte(s), nil)) }
func unseal(s string) string {
	b, e := codec.DecodeString(s)
	if e != nil {
		return ""
	}
	v, e := box.Open(nil, nil, b, nil)
	if e != nil {
		return ""
	}
	return string(v)
}
func main() {
	defer func() {
		if v := recover(); v != nil {
			log.Fatal(v)
		}
	}()
	dir := os.Getenv("DRIVE_STATE")
	data := os.Getenv("BULK_DIR")
	if !filepath.IsAbs(dir) || !filepath.IsAbs(data) {
		log.Fatal("absolute DRIVE_STATE and BULK_DIR required")
	}
	dir, e := filepath.EvalSymlinks(dir)
	must(e)
	stateDir = dir
	data, e = filepath.EvalSymlinks(data)
	must(e)
	if strings.HasPrefix(dir+"/", data+"/") || strings.HasPrefix(data+"/", dir+"/") || data == "/" || dir == "/" {
		log.Fatal("separate directories required")
	}
	bulk, e = os.OpenRoot(data)
	must(e)
	if len(os.Args) >= 2 && os.Args[1] == "wal" {
		archive(os.Args[2:])
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "dr" {
		// Isolate restored evidence before bootstrap can migrate or resume work.
		if os.Args[2] == "isolate-transfer-proofs" {
			if len(os.Args) != 4 || os.Args[3] != "--yes" {
				bad()
			}
			maintenance(os.Args[1:])
			return
		}
		if os.Args[2] == "base" && len(os.Args) == 4 && os.Args[3] == "--yes" {
			baseBackup()
			return
		}
		if os.Args[2] == "prepare" && len(os.Args) == 7 && os.Args[4] == "--to" && os.Args[6] == "--yes" {
			prepareRecovery(os.Args[3], os.Args[5])
			return
		}
	}
	if len(os.Args) > 2 && os.Args[1] == "fsck" {
		fsckReadOnlyCLI(dir, os.Args[2:])
		return
	}
	requireExistingMasterKeyForDR(dir, os.Args[1:])
	loadProfiles()
	loadVendors()
	loadCaptcha()
	if ignored := ignoredEnvSwitches(); len(ignored) > 0 {
		log.Printf("ignored DRIVE_* environment variables (%s): 请在管理后台设置", strings.Join(ignored, ", "))
	}
	runStartupBootstrap(dir)
	dummy = passwordOp(id(), "")
	addr := "127.0.0.1:" + fallback(os.Getenv("DRIVE_PORT"), "8080")
	origin = "http://" + addr
	if proxy := os.Getenv("DRIVE_ORIGIN"); proxy != "" {
		if !regexp.MustCompile(`^http://(127[.]0[.]0[.]1|localhost):[0-9]{1,5}$`).MatchString(proxy) {
			log.Fatal("DRIVE_ORIGIN requires a local HTTP origin")
		}
	}
	if raw := strings.TrimSpace(os.Getenv("DRIVE_TRUST_LOCAL_PROXY")); raw != "" && raw != "0" && raw != "1" && !strings.EqualFold(raw, "false") && !strings.EqualFold(raw, "true") {
		log.Fatal("DRIVE_TRUST_LOCAL_PROXY only accepts 0/1/false/true (external proxy CIDRs require ADR 0009)")
	}
	if len(os.Args) > 1 {
		maintenance(os.Args[1:])
		return
	}
	go worker()
	go copyWorker()
	go backupWorker()
	go videoWorker()
	go transferWorker()
	log.Print(origin)
	log.Fatal((&http.Server{Addr: addr, Handler: http.HandlerFunc(serve), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Minute, IdleTimeout: 60 * time.Second}).ListenAndServe())
}

func requireExistingMasterKeyForDR(dir string, args []string) {
	if len(args) < 2 || args[0] != "dr" || (args[1] != "verify" && args[1] != "restore") {
		return
	}
	key := filepath.Join(dir, "master.key")
	info, e := os.Lstat(key)
	if e != nil {
		fail(503, "storage", "缺少原实例 master.key，dr verify/restore 不会自动生成新密钥或初始化实例")
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		fail(503, "storage", "master.key 权限不符合要求")
	}
}

func runStartupBootstrap(dir string) {
	d := connect()
	var createdMasterKey, createdDefaultPool bool
	outcome := txCommitNotAttempted
	defer func() {
		cleanNew := func() {
			if createdDefaultPool {
				_ = bulk.Remove("default/.drive")
				_ = bulk.Remove("default")
			}
			if createdMasterKey {
				_ = os.Remove(filepath.Join(dir, "master.key"))
			}
		}
		switch outcome {
		case txCommitConfirmed:
		case txCommitNotAttempted:
			if d.rollbackExplicit() {
				cleanNew()
			} else if createdDefaultPool || createdMasterKey {
				log.Printf("WARNING startup bootstrap rollback unconfirmed on abnormal connection; preserving newly created bootstrap files")
			}
		case txCommitRolledBack:
			cleanNew()
		case txCommitUncertain:
			if createdDefaultPool || createdMasterKey {
				log.Printf("WARNING startup bootstrap commit outcome uncertain; preserving newly created bootstrap files")
			}
		}
		d.close()
	}()
	d.rows("BEGIN")
	d.rows("SELECT pg_advisory_xact_lock(915277)")
	d.rows("CREATE SCHEMA IF NOT EXISTS drive; CREATE TABLE IF NOT EXISTS drive.schema_version(v int primary key)")
	for i, step := range schemaMigrations {
		want := int64(i + 1)
		if step.rev != want {
			fail(500, "database", "基础迁移注册顺序不一致")
		}
		if d.one("select v from schema_version where v=$1", want) == nil {
			d.rows(step.sql)
			d.rows("insert into schema_version values($1)", want)
		}
	}
	existingInst := d.one("select key_id from installation")
	key := filepath.Join(dir, "master.key")
	if _, e := os.Lstat(key); os.IsNotExist(e) {
		if existingInst != nil {
			fail(503, "storage", "已有数据库缺少对应的 master.key，拒绝自动生成新密钥")
		}
		f, err := os.OpenFile(key, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		must(err)
		createdMasterKey = true
		keyBytes := make([]byte, 32)
		rand.Read(keyBytes)
		if _, err = f.Write(keyBytes); err != nil {
			_ = f.Close()
			must(err)
		}
		if err = f.Sync(); err != nil {
			_ = f.Close()
			must(err)
		}
		must(f.Close())
	} else if e != nil {
		must(e)
	}
	info, e := os.Lstat(key)
	must(e)
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		fail(503, "storage", "master.key requires private file permissions")
	}
	k, e := os.ReadFile(key)
	must(e)
	block, e := aes.NewCipher(k)
	must(e)
	box, e = cipher.NewGCMWithRandomNonce(block)
	must(e)
	if existingInst == nil {
		d.rows("insert into installation(key_id) values($1) on conflict do nothing", digest(string(k)))
	}
	if d.one("select singleton from installation where key_id=$1", digest(string(k))) == nil {
		fail(503, "storage", "master key mismatch")
	}
	d.storageSchema()
	d.recoverInterruptedCopyJobs()
	if d.one("select id from pools where id='default'") == nil {
		if existingInst != nil ||
			d.one("select id from pools limit 1") != nil ||
			d.one("select id from users limit 1") != nil ||
			d.one("select id from blobs limit 1") != nil {
			fail(503, "storage", "已有实例缺少默认存储池记录，拒绝自动重建默认目录")
		}
		if _, err := bulk.Lstat(".drive"); err == nil {
			fail(409, "pool_dir_exists", "BULK_DIR 根路径已含 .drive 哨兵，拒绝嵌套初始化默认池")
		} else if !errors.Is(err, os.ErrNotExist) {
			must(err)
		}
		d.addPool("default", "默认池", 0, 1)
		createdDefaultPool = true
	}
	hasUsers := d.one("select id from users limit 1") != nil
	d.syncBuiltinLegalPages(hasUsers)
	if !hasUsers {
		token = id()
		log.Print("setup token ", token)
	}
	outcome = txCommitUncertain
	var sqlstate string
	outcome, sqlstate = d.commitExplicit()
	switch outcome {
	case txCommitConfirmed:
		d.observeLocalPoolsAtStartup()
		observeBackupMountAtStartup()
		d.flushNotifications()
	case txCommitRolledBack:
		if sqlstate == "23505" || sqlstate == "23503" || sqlstate == "40001" || sqlstate == "40P01" {
			conflict()
		}
		fail(503, "database", "启动初始化事务已明确回滚")
	default:
		outcome = txCommitUncertain
		fail(503, "commit_uncertain", "启动初始化数据库提交结果不明，已保留本次创建的密钥与哨兵目录")
	}
}

type request struct {
	speed, monthly int64
	live           *liveResponse
	*db
	r                                  *http.Request
	w                                  http.ResponseWriter
	uid, sid, role, path, method, reqID, link, linkOwner string
	idleExpired                                   bool
	idleMinutes                                   int64
	data                                          M
	status                             int
	after                              func()
	rollback                           []func()
	onCommit                           []func()
	onExit                             []func()
	bundleRelease                      func()
	bundleMultiIDs                     []string
	packs                              map[string]*os.File
}

func (c *request) q(k string) string { return c.r.URL.Query().Get(k) }
func (c *request) cookie(name string) string {
	v, e := c.r.Cookie(name)
	if e != nil {
		return ""
	}
	return unseal(v.Value)
}
func (c *request) set(name, v string, age int) {
	http.SetCookie(c.w, &http.Cookie{Name: name, Value: seal(v), HttpOnly: true, Path: "/", SameSite: http.SameSiteLaxMode, MaxAge: age})
}
func (c *request) audit(action, target string) {
	c.auditWith(action, target, "success", nil)
}
func list(v []M) M { return M{"items": v} }

var slots = make(chan struct{}, 16)

func publicOrigin() string { return fallback(os.Getenv("DRIVE_ORIGIN"), origin) }
func serve(w http.ResponseWriter, r *http.Request) {
	reqStart := time.Now()
	reqID := newRequestID()
	mw := &metricsResponseWriter{ResponseWriter: w}
	w = mw
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	c := &request{r: r, w: w, method: r.Method, path: strings.TrimPrefix(r.URL.Path, "/api/v1"), reqID: reqID, data: M{}, status: 200}
	defer func() {
		dur := time.Since(reqStart)
		recordHTTPMetric(r.URL.Path, mw.status, dur)
		recordAppLog(r.Method, r.URL.Path, reqID, c.uid, mw.status, dur)
	}()
	defer func() {
		for i := len(c.onExit) - 1; i >= 0; i-- {
			c.onExit[i]()
		}
	}()
	defer func() {
		if x := recover(); x != nil {
			if x == http.ErrAbortHandler {
				panic(http.ErrAbortHandler)
			}
			for _, f := range c.rollback {
				f()
			}
			var p problem
			var extra M
			var errReqID string
			var retryAfterSec int
			switch v := x.(type) {
			case problem:
				p = v
			case problemDetail:
				p = v.problem
				extra = v.extra
				retryAfterSec = v.retryAfterSec
			default:
				errReqID = c.reqID
				log.Printf("error request_id=%s type=%T", errReqID, x)
				p = problem{500, "server", "服务器错误"}
			}
			if p.status >= 500 && errReqID == "" {
				errReqID = c.reqID
			}
			if errReqID != "" {
				w.Header().Set("X-Request-Id", errReqID)
			}
			w.Header().Del("Set-Cookie")
			if p.code == "admin_idle_expired" {
				c.set("drive", "", -1)
			}
			w.Header().Del("Upload-Offset")
			w.Header().Del("Upload-Length")
			w.Header().Del("Upload-Expires")
			w.Header().Del("Upload-File-Id")
			w.Header().Del("Upload-File-Name")
			w.Header().Del("Upload-Conflict-Copy")
			w.Header().Del("Upload-Conflict-Name")
			w.Header().Del("Location")
			if retryAfterSec > 0 && w.Header().Get("Retry-After") == "" {
				w.Header().Set("Retry-After", strconv.Itoa(retryAfterSec))
			}
			w.WriteHeader(p.status)
			body := M{"code": p.code, "message": p.msg}
			if errReqID != "" {
				body["requestId"] = errReqID
			}
			for k, v := range extra {
				body[k] = v
			}
			json.NewEncoder(w).Encode(body)
		}
	}()
	if "http://"+r.Host != os.Getenv("DRIVE_ORIGIN") && r.Host != strings.TrimPrefix(origin, "http://") && r.Host != strings.Replace(origin, "http://127.0.0.1", "localhost", 1) {
		deny()
	}
	if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
		serveHealthEndpoint(w, r)
		return
	}
	if r.URL.Path == "/metrics" {
		serveMetricsEndpoint(w, r)
		return
	}
	if r.URL.Path == "/api/upload/tus" || strings.HasPrefix(r.URL.Path, "/api/upload/tus/") {
		c.path = "/uploads" + strings.TrimPrefix(r.URL.Path, "/api/upload/tus")
	} else if r.URL.Path == "/setup" || strings.HasPrefix(r.URL.Path, "/setup/") {
		c.path = "/_public_setup" + strings.TrimPrefix(r.URL.Path, "/setup")
	} else if !strings.HasPrefix(r.URL.Path, "/api/v1/") && !strings.HasPrefix(r.URL.Path, "/d/") {
		missing()
	}
	if c.path == "/uploads" || strings.HasPrefix(c.path, "/uploads/") {
		if c.tusHeaders() {
			return
		}
		if r.Method == "PATCH" {
			key := strings.Trim(c.path, "/")
			if _, loaded := patching.LoadOrStore(key, true); loaded {
				conflict()
			}
			defer patching.Delete(key)
		}
	}
	if c.path == "/notifications/stream" {
		if r.Method != "GET" {
			fail(405, "invalid", "请求方法不受支持")
		}
		c.serveNotificationStream()
		return
	}
	if c.tryServeBundleDownload() {
		return
	}
	if r.Method == "HEAD" {
		c.method = "GET"
	}
	write := c.method != "GET"
	if write && c.path == "/auth/apple/callback" && r.Method == "POST" && vendors["apple"].Base != "" {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") || r.Header.Get("Origin") != vendors["apple"].Base {
			deny()
		}
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		if r.ParseForm() != nil {
			bad()
		}
	} else if write {
		noOriginOK := (c.path == "/auth/apple/notifications" && r.Method == "POST" && vendors["apple"].Base != "") ||
			(c.path == "/node-enrollment" && r.Method == "POST" && r.Header.Get("Cookie") == "")
		if o := r.Header.Get("Origin"); !(noOriginOK && o == "") && o != "http://"+r.Host && (o == "" || o != os.Getenv("DRIVE_ORIGIN")) {
			deny()
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			deny()
		}
		diagOctet := (c.path == "/setup/diagnose" || c.path == "/admin/diagnose") && r.Method == "POST" && strings.HasPrefix(r.Header.Get("Content-Type"), "application/octet-stream")
		if len(c.bundleMultiIDs) == 0 && r.ContentLength != 0 && !diagOctet && !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/offset+octet-stream") {
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				bad()
			}
			b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			if e != nil {
				bad()
			}
			m, ok := decode(b).(map[string]any)
			if !ok {
				bad()
			}
			c.data = m
		}
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		failRetryAfter(503, "busy", "请稍后再试", 5)
	}
	if c.batchUpload() {
		return
	}
	c.db = connect()
	defer c.close()
	c.rows("BEGIN")
	if write && c.path != "/files/download" && c.path != "/setup/diagnose" && c.path != "/admin/diagnose" && c.path != "/setup/benchmark" && c.path != "/admin/hardware/benchmark" &&
		c.path != "/admin/repo/verify" && c.path != "/admin/repo/about/refresh" && c.path != "/admin/repo/updates/check" {
		c.rows("select pg_advisory_xact_lock(915277)")
	}
	c.session()
	result := c.route()
	c.rollback = nil // a lost commit response must never delete a referenced object
	c.rows("COMMIT")
	c.db.flushNotifications()
	for _, f := range c.onCommit {
		f()
	}
	if c.status == http.StatusOK && strings.HasPrefix(c.path, "/auth/") && strings.HasSuffix(c.path, "/callback") && strings.Contains(r.Header.Get("Accept"), "text/html") {
		target := "/#/files"
		if data, ok := result.(M); ok {
			if data.b("testLogin") {
				target = "/#/admin/providers?tested=" + url.QueryEscape(data.s("provider"))
			} else if data.b("oauthRegister") {
				target = "/#/oauth-welcome"
			} else if data.s("provider") != "" {
				target = "/#/settings"
			} else if safeRet := sanitizeInternalReturnPath(data.s("returnTo"), data.s("role") != "user"); safeRet != "" {
				target = safeRet
			}
		}
		http.Redirect(w, r, publicOrigin()+target, 303)
		return
	}
	if c.after != nil {
		defer func() {
			if c.live != nil {
				c.live.bill(c.live.pending)
			}
		}()
		c.after()
		return
	}
	if result == nil {
		w.WriteHeader(204)
		return
	}
	w.WriteHeader(c.status)
	json.NewEncoder(w).Encode(result)
}
func (c *request) route() any {
	p := strings.Split(strings.Trim(c.path, "/"), "/")
	p = append(p, "", "", "", "")
	switch p[0] {
	case "_public_setup":
		return c.setupEntry()
	case "node-enrollment":
		return c.enrollNode()
	case "auth", "identities":
		if (p[0] == "identities" || (p[0] == "auth" && c.method == "POST" && p[2] == "start" && c.data.b("bind"))) && c.isTotpSetupRestricted() {
			failTotpSetupRequired()
		}
		return c.oauth(p)
	case "setup", "site", "pages", "login", "register", "invite", "reset", "email", "captcha":
		return c.auth()
	case "public", "d":
		return c.public(p)
	}
	if c.uid == "" {
		if c.idleExpired {
			failExtra(401, "admin_idle_expired", "后台会话因长时间未操作已过期，为了安全，请重新登录", M{"idleMinutes": c.idleMinutes})
		}
		fail(401, "unauthorized", "请先登录")
	}
	if c.isTotpSetupRestricted() {
		allowed := false
		switch c.method + " " + c.path {
		case "GET /me", "POST /logout", "POST /reauth", "POST /totp/start", "POST /totp/confirm":
			allowed = true
		case "PATCH /me":
			allowed = len(c.data) == 1 && c.data.has("preferences")
		}
		if !allowed {
			failTotpSetupRequired()
		}
	}
	switch p[0] {
	case "admin":
		if c.role == "user" {
			deny()
		}
		return c.admin(p[1:])
	case "files", "folders", "changes", "space", "trash":
		if c.method == "GET" && c.path == "/files" {
			c.restrictBrowse()
		}
		return c.files(p)
	case "shares", "links":
		return c.shares(p)
	case "uploads":
		return c.upload(p)
	case "users":
		return c.userAssets(p)
	case "devices", "connections":
		if c.method == "GET" {
			return M{"items": []M{}, "enabled": false, "permissions": c.permissions(c.uid)}
		}
		unavailable()
	}
	return c.auth()
}

func (c *request) session() {
	if s := c.cookie("drive"); s != "" && c.path != "/auth/apple/notifications" {
		dg := digest(s)
		m := c.one("update sessions s set seen=now() from users u where s.uid=u.id and u.status='active' and s.digest=$1 and expires>now() and (u.role='user' or seen>now()-make_interval(mins=> (select (vals->>'adminIdle')::int from settings where section='auth'))) returning s.uid,s.id,u.role", dg)
		c.uid = m.s("uid")
		c.sid = m.s("id")
		c.role = m.s("role")
		if c.uid == "" {
			expired := c.one(`select s.id,(select (vals->>'adminIdle')::int from settings where section='auth') "idleMins"
				from sessions s join users u on u.id=s.uid
				where u.status='active' and u.role<>'user' and s.digest=$1 and s.expires>now()
				and s.seen<=now()-make_interval(mins=> (select (vals->>'adminIdle')::int from settings where section='auth'))`, dg)
			if expired != nil {
				c.idleExpired = true
				c.idleMinutes = expired.n("idleMins")
				expiredID := expired.s("id")
				c.onExit = append(c.onExit, func() {
					defer func() { _ = recover() }()
					d := connect()
					defer d.close()
					d.rows("BEGIN")
					d.rows("delete from sessions where id=$1", expiredID)
					d.rows("COMMIT")
				})
			}
		}
	}
}
