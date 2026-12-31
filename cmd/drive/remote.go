// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// Profiles are operator owned. Never accept URLs, local paths or credentials in API bodies.
type profile struct {
	Driver, URL, User, Secret, Region, Pin, CA, Cert, Key, Mount string
	Approved                                                     bool
	migrationRate                                                int64 // bytes/s, only on the claimed replica upload
}

var profiles = map[string]profile{}
var simple = regexp.MustCompile("^[A-Za-z0-9_-]{1,100}$")

func configFile(path string, v any) {
	st, e := os.Lstat(path)
	must(e)
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 1<<20 {
		deny()
	}
	buf, e := os.ReadFile(path)
	must(e)
	d := json.NewDecoder(bytes.NewReader(buf))
	d.DisallowUnknownFields()
	must(d.Decode(v))
}
func loadProfiles() {
	if path := os.Getenv("DRIVE_POOLS"); path != "" {
		configFile(path, &profiles)
	}
	for name, p := range profiles {
		if !simple.MatchString(name) {
			bad()
		}
		p.identity()
	}
}
func (p profile) identity() string {
	if p.Driver == "smb" || p.Driver == "nfs" {
		if !filepath.IsAbs(p.Mount) || filepath.Clean(p.Mount) != p.Mount || p.Mount == "/" {
			bad()
		}
		return digest(p.Mount)
	}
	u, e := url.Parse(p.URL)
	if e != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || !regexp.MustCompile(`^(/[a-zA-Z0-9_-]+)*$`).MatchString(u.Path) {
		bad()
	}
	switch p.Driver {
	case "sftp":
		if u.Scheme != "sftp" || p.Pin == "" || u.Path == "" {
			bad()
		}
	case "node":
		if u.Scheme != "https" || p.Cert == "" || p.Key == "" || p.CA == "" {
			bad()
		}
	case "s3", "webdav":
		if u.Scheme != "https" || u.Path == "" {
			bad()
		}
		if p.Driver == "s3" && !simple.MatchString(p.Region) {
			bad()
		}
	default:
		bad()
	}
	return digest(p.URL)
}
func (d *db) nodeApproved(ref, endpoint string) bool {
	return d.one("select id from node_enrollments where profile=$1 and endpoint=$2 and status='approved'", ref, endpoint) != nil
}
func (d *db) remote(pool string) (profile, bool) {
	x := require(d.one("select driver,profile,endpoint_id from pools where id=$1", pool))
	if x.s("driver") == "local" {
		return profile{}, false
	}
	p, ok := profiles[x.s("profile")]
	if !ok || !p.Approved || p.Driver != x.s("driver") || p.identity() != x.s("endpoint_id") {
		fail(503, "profile", "远端配置已变更或暂停")
	}
	if p.Driver == "node" && !d.nodeApproved(x.s("profile"), p.URL) {
		fail(503, "profile", "节点未批准或已撤销")
	}
	return p, true
}
func (d *db) tryRemote(pool string) (p profile, ok bool) {
	defer func() {
		if recover() != nil {
			p, ok = profile{}, false
		}
	}()
	return d.remote(pool)
}
func (d *db) drivers() []M {
	rows := []M{{"id": "local", "driver": "local", "available": true, "firstRelease": true}}
	names := []string{}
	for k := range profiles {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, key := range names {
		p := profiles[key]
		avail := p.Approved && (p.Driver != "node" || d.nodeApproved(key, p.URL))
		rows = append(rows, M{"id": "profile-" + key, "name": p.Driver + " / " + key, "driver": p.Driver, "available": avail, "firstRelease": true})
	}
	for i, k := range []string{"webdav", "sftp", "smb", "nfs", "s3", "node", "rclone", "azure", "ftps", "gcs"} {
		rows = append(rows, M{"driver": k, "available": false, "firstRelease": i < 6})
	}
	return rows
}
func (p profile) mounted() *os.Root {
	stat, err := statPoolFS(p.Mount)
	if err != nil || !mountMagicOK(p.Driver, stat.fsType) {
		fail(503, "mount", "共享目录未正确挂载")
	}
	r, e := os.OpenRoot(p.Mount)
	if e != nil {
		fail(503, "mount", "共享目录未正确挂载")
	}
	return r
}
var remoteExec = execCurlTransfer

func (p profile) supportsStagingRecovery() bool {
	return p.Driver == "s3" || p.Driver == "node" || p.Driver == "sftp"
}

func execCurlTransfer(p profile, op, key string, src *os.File, dst io.Writer) (string, int) {
	var pacedSeconds int64
	if op == "PUT" && p.migrationRate > 0 {
		st, err := src.Stat()
		must(err)
		// Preserve the normal timeout allowance in addition to pacing.
		pacedSeconds = min(st.Size()/p.migrationRate, (1<<63-1)/int64(time.Second)-900)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute+time.Duration(pacedSeconds)*time.Second)
	defer cancel()
	args := []string{"--disable", "--config", "-", "--silent", "--fail", "--noproxy", "*", "--connect-timeout", "5", "--max-time", fmt.Sprint(880 + pacedSeconds), "--proto", "=https,sftp"}
	if op == "PUT" && p.migrationRate > 0 {
		args = append(args, "--limit-rate", fmt.Sprint(p.migrationRate))
	}
	target := p.URL + "/" + key
	switch p.Driver {
	case "sftp":
		args = append(args, "--hostpubsha256", p.Pin)
		if op == "DELETE" {
			u, _ := url.Parse(target)
			args = append(args, "--quote", "rm "+u.Path, "--head")
			target = p.URL + "/"
		}
	case "s3":
		args = append(args, "--aws-sigv4", "aws:amz:"+p.Region+":s3")
	case "node":
		args = append(args, "--cert", p.Cert, "--key", p.Key)
	}
	if p.CA != "" {
		args = append(args, "--cacert", p.CA)
	}
	switch op {
	case "PUT":
		args = append(args, "--upload-file", "/proc/self/fd/3")
		if p.Driver != "sftp" {
			args = append(args, "--header", "If-None-Match: *")
		}
	case "DELETE":
		if p.Driver != "sftp" {
			args = append(args, "--request", "DELETE")
		}
	}
	writeOut := "%{stderr}%{response_code}"
	if p.supportsStagingRecovery() {
		// Private classification input only. Never log or persist curl diagnostics.
		writeOut += "\n%{errormsg}"
	}
	args = append(args, "--write-out", writeOut)
	cmd := exec.CommandContext(ctx, "curl", append(args, "--url", target)...)
	cmd.Env = []string{"HOME=/nonexistent", "LC_ALL=C"}
	if src != nil {
		cmd.ExtraFiles = []*os.File{src}
	}
	if p.User != "" {
		if strings.ContainsAny(p.User+p.Secret, "\r\n\x00") || strings.Contains(p.User, ":") {
			bad()
		}
		cmd.Stdin = strings.NewReader(fmt.Sprintf("user = %q\n", p.User+":"+p.Secret))
	}
	cmd.Stdout = dst
	var status bytes.Buffer
	cmd.Stderr = &status
	code := 0
	if err := cmd.Run(); err != nil {
		code = -1
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
	}
	return strings.TrimSpace(status.String()), code
}

func (p profile) transferStatus(op, key string, src *os.File, dst io.Writer, staging bool) (string, int) {
	if (op != "GET" && op != "PUT" && op != "DELETE") || !simple.MatchString(key) {
		bad()
	}
	if p.Driver == "smb" || p.Driver == "nfs" {
		root := p.mounted()
		defer root.Close()
		switch op {
		case "GET":
			f, e := root.Open(key)
			must(e)
			defer f.Close()
			_, e = io.Copy(dst, f)
			must(e)
		case "PUT":
			f, e := root.OpenFile(key, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			must(e)
			defer f.Close()
			var dst io.Writer = f
			if p.migrationRate > 0 {
				dst = pacedMigrationWriter{dst: f, rate: p.migrationRate}
			}
			_, e = io.Copy(dst, src)
			must(e)
			must(f.Sync())
		case "DELETE":
			if e := root.Remove(key); e != nil && !os.IsNotExist(e) {
				must(e)
			}
		default:
			bad()
		}
		return "200", 0
	}
	return p.guardCheck(op, staging, func() (string, int) {
		return remoteExec(p, op, key, src, dst)
	})
}

func remoteDeleteAccepted(driver, status string, code int) bool {
	return driver != "sftp" && code == 0 && status == "202"
}

func remoteDeleteCompleted(driver, status string, code int) bool {
	if code != 0 {
		return false
	}
	if driver == "sftp" {
		return true
	}
	return status == "200" || status == "204"
}

func (p profile) transfer(op, key string, src *os.File, dst io.Writer) {
	status, code := p.transferStatus(op, key, src, dst, false)
	if op == "DELETE" {
		if remoteDeleteAccepted(p.Driver, status, code) {
			fail(503, "remote_accepted", "远端删除仅异步受理，尚未确认完成，已保留账目待核")
		}
		if !remoteDeleteCompleted(p.Driver, status, code) {
			fail(503, "remote", "远端删除未确认完成，已保留账目待核")
		}
		return
	}
	if code != 0 || p.Driver != "sftp" && !strings.HasPrefix(status, "2") {
		fail(503, "remote", "远端传输失败")
	}
}

type boundedWriter struct {
	w    io.Writer
	left int64
}

func (b *boundedWriter) Write(v []byte) (int, error) {
	if int64(len(v)) > b.left {
		b.left = -1 // Keep evidence even if the transport reports only a write failure.
		return 0, io.ErrShortWrite
	}
	n, e := b.w.Write(v)
	b.left -= int64(n)
	return n, e
}
func (p profile) read(key string, size int64, hash string, w io.Writer) {
	h := sha256.New()
	b := &boundedWriter{io.MultiWriter(h, w), size}
	p.transfer("GET", key, nil, b)
	if b.left != 0 || fmt.Sprintf("%x", h.Sum(nil)) != hash {
		fail(503, "integrity", "远端回读校验失败")
	}
}
func (d *db) probeRemote(p profile) {
	d.checkPool("default", true)
	value := id()
	key := "probe-" + id()
	name := "default/.probe-" + id()
	tmp, e := bulk.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	must(e)
	defer func() {
		_ = tmp.Close()
		_ = bulk.Remove(name)
	}()
	_, e = tmp.WriteString(value)
	must(e)
	_, e = tmp.Seek(0, 0)
	must(e)
	p.transfer("PUT", key, tmp, io.Discard)
	defer p.transfer("DELETE", key, nil, io.Discard)
	p.read(key, int64(len(value)), digest(value), io.Discard)
}
func (d *db) probeLocalWrite(pool string) {
	value := id()
	name := pool + "/.probe-" + id()
	f, e := bulk.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		if errors.Is(e, os.ErrPermission) || errors.Is(e, syscall.EROFS) {
			fail(503, "storage", "存储池目录不可写，请检查挂载选项与目录权限")
		}
		must(e)
	}
	removed := false
	defer func() {
		_ = f.Close()
		if !removed {
			_ = bulk.Remove(name)
		}
	}()
	_, e = f.WriteString(value)
	must(e)
	must(f.Sync())
	_, e = f.Seek(0, 0)
	must(e)
	got, e := io.ReadAll(io.LimitReader(f, int64(len(value)+1)))
	must(e)
	if string(got) != value || digest(string(got)) != digest(value) {
		fail(503, "integrity", "存储池探测回读校验失败")
	}
	must(f.Close())
	must(bulk.Remove(name))
	removed = true
}
func (d *db) probeLocal(pool string) string {
	p := require(d.one("select status from pools where id=$1", pool))
	if p.s("status") != "active" {
		return "skipped_readonly"
	}
	d.probeLocalWrite(pool)
	return "passed"
}
func (d *db) verifyPoolActivation(pool, driver string) {
	if pool != "default" {
		d.checkPool("default", false)
	}
	d.checkPool(pool, false)
	if driver == "local" {
		d.probeLocalWrite(pool)
		return
	}
	p, _ := d.remote(pool)
	if d.one("select endpoint from remote_health where endpoint=$1 and halted", p.identity()) != nil {
		fail(503, "authorization_required", "远端已暂停，请更新授权后手动重试")
	}
	d.marker(p, pool)
	d.probeRemote(p)
}
func (d *db) probePool(pool string) string {
	d.checkPool(pool, false)
	if p, ok := d.remote(pool); ok {
		d.marker(p, pool)
		if d.one("select status from pools where id=$1", pool).s("status") != "active" {
			return "skipped_readonly"
		}
		d.probeRemote(p)
		return "passed"
	}
	return d.probeLocal(pool)
}
func (d *db) registerPool(key, name, driver string, budget, weight int64, onDirCreated func()) {
	d.checkPool("default", true)
	if driver == "local" {
		d.addPool(key, name, budget, weight)
		if onDirCreated != nil {
			onDirCreated()
		}
		return
	}
	ref, ok := strings.CutPrefix(driver, "profile-")
	p := profiles[ref]
	if !ok || !p.Approved {
		unavailable()
	}
	if p.Driver == "node" && !d.nodeApproved(ref, p.URL) {
		fail(503, "profile", "节点未完成登记审批或已撤销")
	}
	if budget <= 0 {
		bad()
	}
	d.probeRemote(p)
	d.addPool(key, name, budget, weight)
	if onDirCreated != nil {
		onDirCreated()
	}
	d.rows("update pools set driver=$1,profile=$2,endpoint_id=$3 where id=$4", p.Driver, ref, p.identity(), key)
	f, e := bulk.Open(key + "/.drive")
	must(e)
	defer f.Close()
	p.transfer("PUT", "drive-"+key, f, io.Discard)
	d.probePool(key)
}
func (d *db) marker(p profile, pool string) {
	m := require(d.one("select marker from pools where id=$1", pool)).s("marker")
	p.read("drive-"+pool, int64(len(m)), digest(m), io.Discard)
}
func (d *db) fetch(pool, obj string) {
	p, remote := d.remote(pool)
	if !remote {
		missing()
	}
	t := require(d.one("select b.size,b.hash,t.remote_name from transfers t join blobs b on t.object=b.id where t.pool=$1 and t.object=$2 and t.status='done'", pool, obj))
	d.marker(p, pool)
	tmp := pool + "/" + id()
	f, e := bulk.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	defer f.Close()
	defer bulk.Remove(tmp)
	p.read(t.s("remote_name"), t.n("size"), t.s("hash"), f)
	must(f.Sync())
	must(bulk.Rename(tmp, pool+"/"+obj))
	syncPool(pool)
}

// Only the staging worker requeues interruptions. The guard handles credential stops.
type stagingInterrupted struct{}

func (p profile) stagingRequest(op, key string, src *os.File, dst io.Writer) bool {
	status, code := p.transferStatus(op, key, src, dst, true)
	// --fail reports HTTP errors as exit 22. Never override a transport,
	// certificate or credential failure based on the response code alone.
	if p.Driver != "sftp" && (code == 0 || code == 22) {
		switch status {
		case "429", "500", "502", "503", "504", "522", "524":
			panic(stagingInterrupted{})
		}
	}
	if status == "" || status == "000" || strings.HasPrefix(status, "2") {
		switch code {
		case 6, 7, 18, 28, 55: // resolve, connect, partial response, timeout, send
			panic(stagingInterrupted{})
		}
	}
	if op == "GET" && (status == "404" && (code == 0 || code == 22) || p.Driver == "sftp" && code == 78) {
		return false
	}
	if op == "PUT" && status == "412" && (code == 0 || code == 22) {
		// A conditional create can race a late acknowledgement. Verify below.
		return false
	}
	if code != 0 || p.Driver != "sftp" && !strings.HasPrefix(status, "2") {
		fail(503, "remote", "远端传输失败")
	}
	return true
}

func (p profile) transferReadback(key string, size int64, hash string, b *boundedWriter) bool {
	h := sha256.New()
	*b = boundedWriter{h, size}
	if p.supportsStagingRecovery() {
		if !p.stagingRequest("GET", key, nil, b) {
			return false
		}
	} else {
		p.transfer("GET", key, nil, b)
	}
	if b.left != 0 || fmt.Sprintf("%x", h.Sum(nil)) != hash {
		fail(503, "integrity", "远端回读校验失败")
	}
	return true
}

// Use the same eligibility before LIMIT in both the worker count and claim.
// Only the exact pending handoff can constrain a transfer on this pool.
const readyTransfersSQL = `
		from transfers t join blobs b on b.id=t.object
		left join upload_routes u on u.object=t.object and u.target=t.pool join pools p on p.id=t.pool
		left join lateral (
			select min(j.id) filter(where j.status='queued') as sample_job,
				max((j."migrationPlan"->>'bytesPerSecond')::bigint) as rate,
				bool_and(j."migrationPlan" is null or (j.status='queued' and
					migration_window_open(j."migrationPlan",statement_timestamp()))) as ready
			from jobs j join migration_pending m on m.job=j.id and m.object=t.object
			where u.object is null and b.pool<>t.pool and j.kind='migrate' and j.tracked
				and j.status in ('queued','paused','failed') and j.source=b.pool and j.target=t.pool
				and m.skip_reason is null and m.size=b.size and m.hash=b.hash
				and (j."migrationScope" is null or j."migrationScope"->>'awaiting'=m.object)
			having count(*)=1
		) plan on true
		where plan.ready is not false and p.status='active' and not exists(select from remote_health h where h.endpoint=p.endpoint_id and halted)
		and (p.driver<>'node' or exists(select 1 from node_enrollments ne where ne.profile=p.profile
			and ne.status='approved' and encode(sha256(convert_to(ne.endpoint,'UTF8')),'hex')=p.endpoint_id))
		and t.status='queued' and not exists(select from live_redirect_claims where object=t.object)
		and t.retry_at<=now()`

// The returned cleanup is valid only after the worker commits the verified
// receipt. A rolled-back or uncertain commit must retain the readable file.
func (d *db) push() (release func()) {
	t := d.one(`select t.*,b.size,b.hash,case when u.stage<>u.target then u.stage end as stage,
		u.object is not null as ordinary,
		now() as receipt_time,p.endpoint_id,plan.sample_job,plan.rate,
		(select ticket from transfer_unissued where pool=t.pool and object=t.object) as ticket`+readyTransfersSQL+` order by t.retry_at limit 1 for update of t skip locked`)
	if t == nil {
		return
	}
	pool, obj := t.s("pool"), t.s("object")
	stage, token := t.s("stage"), ""
	var route M
	var checkingObject *boundedWriter
	if stage != "" {
		if !d.one("select pg_try_advisory_xact_lock(915277) ok").b("ok") ||
			d.one("select from live_redirect_claims where object=$1", obj) != nil {
			return
		}
	}
	defer func() {
		if v := recover(); v != nil {
			if token != "" {
				d.finishRedirectIO(obj, token)
			}
			pr, ok := v.(problem)
			if ok && (pr.code == "readonly" || pr.code == "offline") {
				return
			}
			_, interrupted := v.(stagingInterrupted)
			// curl and mounted reads wrap a rejected chunk as remote and storage respectively.
			oversize := checkingObject != nil && checkingObject.left < 0 && (pr.code == "remote" || pr.code == "storage")
			// Cap the existing linear backoff at its third step. Keep the
			// first failure time across network retries for the 24h alert.
			d.rows(`update transfers set attempts=attempts+1,readback_mismatch=$5,
				status=case when (attempts>=2 and not $3::boolean) or exists(select from pools p join remote_health h on h.endpoint=p.endpoint_id where p.id=$1 and h.halted) then 'failed' else 'queued' end,
				retry_at=case when $3::boolean then clock_timestamp() else now() end + make_interval(secs=>30*(least(attempts,2)+1)+random()*20),
				updated=case when $3::boolean and attempts>0 then updated else now() end
				where pool=$1 and object=$2 and status='queued' and remote_name=$4`, pool, obj, interrupted, t.s("remote_name"),
				checkingObject != nil && ok && pr.code == "integrity" || oversize)
		}
	}()
	d.checkPool(pool, true)
	p, _ := d.remote(pool)
	recoverable := p.supportsStagingRecovery()
	if stage != "" {
		route = d.deliveryRoute(t, p)
		st, err := bulk.Lstat(stage + "/" + obj)
		must(err)
		if !st.Mode().IsRegular() || st.Size() != t.n("size") {
			conflict()
		}
		d.rememberStage(stage, obj, st)
		token = d.startRedirectIO(obj, "", 0)
	}
	if recoverable {
		marker := require(d.one("select marker from pools where id=$1", pool)).s("marker")
		if !p.transferReadback("drive-"+pool, int64(len(marker)), digest(marker), &boundedWriter{}) {
			fail(503, "remote", "远端存储池标识不可用")
		}
	} else {
		d.marker(p, pool)
	}
	path := pool + "/" + obj
	if stage != "" {
		path = stage + "/" + obj
	}
	var f *os.File
	var e error
	if stage != "" {
		f, e = bulk.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	} else {
		f, e = bulk.Open(path)
	}
	must(e)
	defer f.Close()
	key := t.s("remote_name")
	var staged os.FileInfo
	if recoverable || stage != "" {
		staged, e = f.Stat()
		must(e)
	}
	if stage != "" && (!staged.Mode().IsRegular() || staged.Size() != t.n("size")) {
		fail(503, "integrity", "原暂存内容不可用")
	}
	if ticket := t.s("ticket"); ticket != "" {
		consumeUnissued(pool, obj, key, ticket)
	}
	// A marker mismatch or an invalid local staging file is not a bad remote object.
	readback := func() bool {
		checkingObject = &boundedWriter{}
		found := p.transferReadback(key, t.n("size"), t.s("hash"), checkingObject)
		checkingObject = nil
		return found
	}
	// A profile is a per-call copy. Neither the marker, readback nor any
	// other upload on this endpoint inherits the migration rate.
	sender := p
	if t.s("sample_job") != "" && remoteMigrationDriver(p.Driver) {
		sender.migrationRate = t.n("rate")
	}
	var writeStart time.Time
	if recoverable {
		// Reconcile the persisted name before retransmitting after a lost
		// reply. SFTP has no conditional create, so check even on first use.
		found := (t.n("attempts") > 0 || p.Driver == "sftp") && readback()
		if !found {
			writeStart = time.Now()
			if !sender.stagingRequest("PUT", key, f, io.Discard) {
				writeStart = time.Time{} // Conditional conflict: readback alone is not a write sample.
			}
			if !readback() {
				fail(503, "remote", "远端对象尚未确认")
			}
		}
	} else {
		found := false
		if t.b("ordinary") {
			root := p.mounted()
			defer root.Close()
			_, err := root.Lstat(key)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				must(err)
			}
			found = err == nil
		} else if t.n("attempts") > 0 {
			key = id()
		}
		if !found {
			writeStart = time.Now()
			sender.transfer("PUT", key, f, io.Discard)
		}
		readback()
	}
	verifiedAt := time.Now()
	if stage != "" {
		claim := token
		token = ""
		d.finishRedirectIO(obj, claim)
		if !maps.Equal(route, d.deliveryRoute(t, p)) {
			conflict()
		}
		cur, err := bulk.Lstat(path)
		if err != nil || !sameRedirectFile(staged, cur) {
			conflict()
		}
		d.rememberStage(stage, obj, cur)
		if _, err := bulk.Lstat(pool + "/" + obj); !errors.Is(err, os.ErrNotExist) {
			conflict()
		}
		d.rows("update blobs set pool=$2 where id=$1", obj, pool)
		d.sealStage(obj, pool, key)
		d.rows("delete from upload_routes where object=$1", obj)
	}
	if (p.Driver == "smb" || p.Driver == "nfs") && key != t.s("remote_name") {
		// Publish the verified retry and move only its outstanding expiry
		// binding. The worker still holds the original transfer's row lock.
		require(d.one(`with finished as (
			update transfers set remote_name=$3,status='done',readback_mismatch=false,updated=now()
			where pool=$1 and object=$2 and status='queued' and remote_name=$4
			returning pool,object,remote_name
		), rebound as (
			update migration_expiries e set remote_name=f.remote_name from finished f
			join garbage g on g.pool=f.pool and g.object=f.object
			where e.pool=f.pool and e.object=f.object and e.remote_name=$4 and not e.collected
		) select object from finished`, pool, obj, key, t.s("remote_name")))
	} else {
		d.rows("update transfers set remote_name=$3,status='done',readback_mismatch=false,updated=now() where pool=$1 and object=$2", pool, obj, key)
	}
	if job := t.s("sample_job"); job != "" && remoteMigrationDriver(p.Driver) && !writeStart.IsZero() && t.n("size") > 0 {
		// The receipt is usable only after the matching transfer and switch commit.
		rememberMigrationSample(job, migrationSample{
			object: obj, key: key, endpoint: t.s("endpoint_id"), receipt: t.s("receipt_time"),
			finished: verifiedAt, elapsed: verifiedAt.Sub(writeStart),
		})
	}
	if stage != "" {
		return func() { d.releaseStage(obj) }
	}
	if !recoverable {
		return nil
	}
	return func() {
		d.rows("begin")
		defer d.rows("rollback")
		// Do not unlink a replacement, a requeued object or an inactive pool.
		if d.one(`select t.object from transfers t join pools p on p.id=t.pool
			where t.pool=$1 and t.object=$2 and t.remote_name=$3 and t.status='done'
			and p.status='active' and p.endpoint_id=$4
			and exists(select from blobs b where b.id=t.object and (b.pool=t.pool
				or exists(select from replicas r where r.blob=b.id and r.pool=t.pool)))
			and not exists(select from remote_health where endpoint=p.endpoint_id and halted)
			for update of t,p`, pool, obj, key, p.identity()) == nil {
			return
		}
		d.checkPool(pool, true)
		d.remote(pool)
		if current, err := bulk.Lstat(path); err == nil && os.SameFile(staged, current) {
			must(bulk.Remove(path))
		}
	}
}
func (d *db) checkRemoteMarker(p profile, pool string) {
	defer func() {
		if v := recover(); v != nil {
			panic(poolError{v})
		}
	}()
	d.marker(p, pool)
}

func (d *db) discardRemote(pool, obj string) {
	t := d.one("select * from transfers where pool=$1 and object=$2 for update", pool, obj)
	if t == nil {
		return
	}
	if t.s("status") == "done" {
		p, _ := d.remote(pool)
		d.checkRemoteMarker(p, pool)
		p.transfer("DELETE", t.s("remote_name"), nil, io.Discard)
	}
	// Acknowledge only the exact expired transfer removed by this GC transaction.
	d.rows(`with removed as (
		delete from transfers where pool=$1 and object=$2 returning pool,object,remote_name
	) update migration_expiries e set collected=true from removed r
	where e.pool=r.pool and e.object=r.object and e.remote_name=r.remote_name`, pool, obj)
}

// Exit 35 also covers TLS negotiation and certificate failures. Accept only
// specific C-locale socket diagnostics, never a generic SSL error or alert.
func transportDisconnect(status string, code int, detail string) bool {
	if status != "" && status != "000" && (len(status) != 3 || status[0] != '2') {
		return false
	}
	switch code {
	case 52:
		return detail == "" || detail == "Empty reply from server"
	case 35, 56:
		switch detail {
		case "Recv failure: Connection reset by peer", "Send failure: Connection reset by peer",
			"Send failure: Broken pipe", "Recv failure: Connection timed out":
			return true
		}
		return strings.HasPrefix(detail, "OpenSSL SSL_connect: Connection reset by peer in connection to ") ||
			detail == "OpenSSL SSL_read: Connection reset by peer, errno 104"
	}
	return false
}

// A separate connection records a refusal even when the caller rolls back.
// One advisory lock serializes authentication to the same endpoint.
func (p profile) guardCheck(op string, staging bool, run func() (string, int)) (string, int) {
	key := p.identity()
	d := connect()
	defer d.close()
	d.rows("select pg_advisory_lock(hashtextextended($1, 983))", key)
	if d.one("select endpoint from remote_health where endpoint=$1 and halted", key) != nil {
		fail(503, "authorization_required", "远端已暂停，请更新授权后手动重试")
	}
	status, code := run()
	var detail string
	if p.supportsStagingRecovery() {
		status, detail, _ = strings.Cut(status, "\n")
		// A 2xx reply proves HTTP authentication finished. A receive failure
		// can still leave the write or deletion unconfirmed.
		interruptedReply := (p.Driver == "s3" || p.Driver == "node") && code == 56 && strings.HasPrefix(status, "2")
		if (staging || op == "GET" || interruptedReply) && transportDisconnect(status, code, detail) {
			if staging {
				panic(stagingInterrupted{})
			}
			// Fail once without pausing unrelated work on the endpoint.
			return status, code
		}
	}
	reason := ""
	switch {
	case code == 51 || code == 60 || code == 90 || code == 35:
		reason = "certificate"
	case status == "401" || status == "403" || code == 67 || code == 79 || code == 9 || code == 52 || code == 56:
		reason = "authorization"
	}
	if reason != "" {
		d.rows("begin")
		d.rows("insert into remote_health(endpoint,halted,reason) values($1,true,$2) on conflict(endpoint) do update set halted=true,reason=excluded.reason,updated=now()", key, reason)
		d.rows("insert into remote_denials(endpoint) values($1)", key)
		d.rows("insert into audit(actor,action,target) values('system',$1,$2)", "remote-"+reason, key)
		d.rows("commit")
		fail(503, "authorization_required", "远端拒绝访问或证书验证失败，已暂停自动重连")
	}
	return status, code
}
func (p profile) resume(confirm bool) {
	key := p.identity()
	d := connect()
	defer d.close()
	d.rows("select pg_advisory_lock(hashtextextended($1, 983))", key)
	if d.one("select endpoint from remote_health where endpoint=$1 and halted", key) == nil {
		return
	}
	if !confirm {
		fail(409, "confirmation", "远端曾拒绝授权，请检查凭据后明确确认重试")
	}
	x := d.one("select count(*) filter(where created>now()-interval '15 minutes') short,count(*) daily from remote_denials where endpoint=$1 and created>now()-interval '24 hours'", key)
	if x.n("short") >= 3 || x.n("daily") >= 10 {
		fail(429, "cooldown", "远端登录冷却中")
	}
	d.rows("update remote_health set halted=false,reason='',updated=now() where endpoint=$1", key)
}

// Remote I/O must not stall expiration or trash cleanup. Claim one object
// per transaction. PostgreSQL releases the row lock if the process exits.
func transferWorker() {
	var active atomic.Int32
	for range time.Tick(3 * time.Second) {
		func() {
			defer func() {
				if r := recover(); r != nil {
					fmt.Println("transfer scheduler", r)
				}
			}()
			if len(profiles) == 0 {
				return
			}
			d := connect()
			defer d.close()
			workers := min(8, d.settings("performance").n("workers"))
			capacity := workers - int64(active.Load())
			if capacity <= 0 {
				return
			}
			n := d.one("select count(*) n from (select 1"+readyTransfersSQL+" limit $1) x", capacity).n("n")
			for range n {
				active.Add(1)
				go func() {
					defer active.Add(-1)
					defer func() {
						if r := recover(); r != nil {
							fmt.Println("transfer", r)
						}
					}()
					task := connect()
					defer task.close()
					task.rows("begin")
					release := task.push()
					task.rows("commit")
					if release != nil {
						release()
					}
				}()
			}
		}()
	}
}
