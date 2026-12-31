// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
)

//go:embed migrations/jobs_005.sql
var migrationPlanMigration string

// Strip only the optional plan. migrationSelection still checks that exactly
// one target form remains, including on requests from pre-v36 clients.
func (d *db) parseMigrationPlan(m M) M {
	if !m.has("migrationPlan") {
		return nil
	}
	raw, _ := m["migrationPlan"].(map[string]any)
	delete(m, "migrationPlan")
	rate, ok := parseNonNegativeSettingInt(raw["bytesPerSecond"])
	if !ok {
		bad()
	}
	plan := M{"bytesPerSecond": rate}
	if len(raw) == 1 {
		return plan
	}
	w, ok := raw["window"].(map[string]any)
	if len(raw) != 2 || !ok || len(w) != 3 {
		bad()
	}
	start, end := M(w).s("start"), M(w).s("end")
	for _, v := range []string{start, end} {
		parsed, err := time.Parse("15:04", v)
		if err != nil || parsed.Format("15:04") != v {
			bad()
		}
	}
	zone := validateTimezonePref(w["timezone"])
	if start == end || zone == "auto" || zone != w["timezone"] ||
		d.one("select 1 from pg_timezone_names where name=$1", zone) == nil {
		bad()
	}
	plan["window"] = M{"start": start, "end": end, "timezone": zone}
	return plan
}

// One tick of credit at most. A long pause cannot accumulate a burst. Use
// the database clock and the last committed step, never a client timestamp.
func (d *db) migrationAllowance(job string, rate, size int64) int64 {
	ms := d.one(`select greatest(0,least($2::bigint,
		floor(extract(epoch from statement_timestamp()-updated)*1000)::bigint)) elapsed
		from jobs where id=$1`, job, poolJobInterval.Milliseconds()).n("elapsed")
	return min(size, rate/1000*ms+(rate%1000)*ms/1000)
}

func migrationTempName(name string) bool {
	return strings.HasPrefix(name, ".migration-") && simple.MatchString(strings.TrimPrefix(name, ".migration-"))
}

const migrationTag = "user.drive.migration"

func partConflict() {
	fail(409, "migration_identity", "迁移临时文件身份无法核实，已停止并保留现场")
}

// Commit the private names and the allocation ticket in a separate worker
// step. Until then nothing has been created, even for the first segment.
func (d *db) reserveMigrationPart(j, b M) {
	require(d.one(`insert into migration_parts(job,object,pool,marker,source,size,hash,name,ticket,quarantine)
		select $1,$2,id,marker,$4,$5,$6,$7,$8,$9 from pools
		where id=$3 and status='active' and driver='local' returning job`,
		j.s("id"), b.s("id"), j.s("target"), j.s("source"), b.n("size"), b.s("hash"),
		".migration-"+id(), id(), ".migration-"+id()))
	d.rows("update jobs set updated=clock_timestamp() where id=$1", j.s("id"))
}

// Size, mtime and ctime all change during an interrupted append. Bind a
// separate random ticket to the actual inode before making it visible.
// Copying the xattr to a replacement inode cannot confer ownership.
func migrationTagFor(a M, st os.FileInfo) string {
	s := st.Sys().(*syscall.Stat_t)
	return digest(jsonStr([]any{a.s("ticket"), a.s("job"), a.s("object"), a.s("pool"),
		a.s("marker"), a.s("source"), a.s("hash"), a.n("size"), a.s("name"), s.Dev, s.Ino}))
}

// Only classify the operation's own errno. A wrapped path error may
// come from opening the directory before the operation was attempted.
func checkMigrationSupport(err error, operation string) {
	if err == syscall.EOPNOTSUPP {
		fail(503, "migration_unsupported", "目标池文件系统不支持限速迁移所需的"+operation+"，源文件已保留。请检查文件系统和挂载选项，确认支持后重试")
	}
}

// Reservation and cleanup callers must still treat an unreadable tag as unverified.
func ownedMigrationPart(a M, f *os.File, name string) (int64, bool) {
	return inspectMigrationPart(a, f, name, false)
}

func requireMigrationPartSize(a M, f *os.File, name string) int64 {
	size, ok := inspectMigrationPart(a, f, name, true)
	if !ok {
		partConflict()
	}
	return size
}

func inspectMigrationPart(a M, f *os.File, name string, reportUnsupported bool) (int64, bool) {
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Nlink != 1 ||
		st.Size() < a.n("pos") || st.Size() > a.n("size") || !simple.MatchString(a.s("ticket")) {
		return 0, false
	}
	var tag [64]byte
	n, err := syscall.Getxattr(fmt.Sprintf("/proc/self/fd/%d", f.Fd()), migrationTag, tag[:])
	if reportUnsupported {
		checkMigrationSupport(err, "用户扩展属性")
	}
	if err != nil || n != len(tag) || string(tag[:]) != migrationTagFor(a, st) {
		return 0, false
	}
	cur, err := bulk.Lstat(a.s("pool") + "/" + name)
	return st.Size(), err == nil && os.SameFile(st, cur)
}

// The file is anonymous until its tag is durable. A crash before linkat
// leaves only a zero-offset reservation. Unsupported filesystems fail closed.
func createMigrationPart(a M) {
	dir, err := bulk.OpenFile(a.s("pool"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	must(err)
	defer dir.Close()
	f, err := anonymousMigrationFile(dir)
	checkMigrationSupport(err, "匿名临时文件")
	must(err)
	defer f.Close()
	st, err := f.Stat()
	must(err)
	err = syscall.Setxattr(fmt.Sprintf("/proc/self/fd/%d", f.Fd()), migrationTag, []byte(migrationTagFor(a, st)), 1)
	checkMigrationSupport(err, "用户扩展属性")
	must(err)
	must(f.Sync())
	err = linkMigrationFile(dir, f, a.s("name"))
	checkMigrationSupport(err, "硬链接")
	must(err)
	must(dir.Sync())
}

func openMigrationPart(a M, name string, flags int) (*os.File, error) {
	if !migrationTempName(name) {
		return nil, syscall.EINVAL
	}
	path := a.s("pool") + "/" + name
	st, err := bulk.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, syscall.EINVAL
	}
	return bulk.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func (d *db) lockMigrationPart(j, b M) M {
	a := d.one(`select a.*,p.marker=a.marker and p.status='active' and p.driver='local' as writable
		from migration_parts a join pools p on p.id=a.pool
		where a.job=$1 and a.object=$2 for update of a`, j.s("id"), b.s("id"))
	if a == nil {
		return nil
	}
	if !a.b("writable") || a.s("pool") != j.s("target") || a.s("source") != j.s("source") ||
		b.s("pool") != a.s("source") || b.s("hash") != a.s("hash") || b.n("size") != a.n("size") {
		partConflict()
	}
	return a
}

// A rolled-back pack repair can leave the tagged inode at its final name
// while the database still points to the damaged pack. Never adopt a loose
// file by content alone or try to resume writes through the published path.
func (d *db) recoverPackedRepair(j, b M) bool {
	blob, pool := b.s("id"), j.s("target")
	if !simple.MatchString(blob) {
		partConflict()
	}
	path := pool + "/" + blob
	st, err := bulk.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil || !st.Mode().IsRegular() {
		partConflict()
	}
	a := d.lockMigrationPart(j, b)
	if a == nil {
		partConflict()
	}
	for _, name := range []string{a.s("name"), a.s("quarantine")} {
		if !migrationTempName(name) {
			partConflict()
		}
		if _, err := bulk.Lstat(pool + "/" + name); !errors.Is(err, os.ErrNotExist) {
			partConflict()
		}
	}
	f, err := bulk.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		partConflict()
	}
	defer f.Close()
	if requireMigrationPartSize(a, f, blob) != b.n("size") || !localPoolBlobMatches(f, b.s("hash"), b.n("size")) {
		fail(500, "corrupt", "目标副本校验失败")
	}
	syncJobPoolFn(pool)
	if requireMigrationPartSize(a, f, blob) != b.n("size") {
		partConflict()
	}
	d.finishMigrationPart(a)
	return true
}

func (d *db) finishMigrationPart(a M) {
	require(d.one("delete from migration_parts where job=$1 and object=$2 and ticket=$3 returning job", a.s("job"), a.s("object"), a.s("ticket")))
}

func (d *db) migrationPart(j, b M) (M, *os.File) {
	a := d.lockMigrationPart(j, b)
	if a == nil {
		return nil, nil
	}
	name := a.s("name")
	f, err := openMigrationPart(a, name, os.O_RDWR)
	if errors.Is(err, os.ErrNotExist) && a.n("pos") == 0 {
		createMigrationPart(a)
		f, err = openMigrationPart(a, name, os.O_RDWR)
	}
	if err != nil {
		partConflict()
	}
	keep := false
	defer func() {
		if !keep {
			f.Close()
		}
	}()
	size := requireMigrationPartSize(a, f, name)
	// Only the database offset was committed. Discard a speculative suffix
	// on this pinned descriptor, never by reopening a path for truncation.
	if size > a.n("pos") {
		must(f.Truncate(a.n("pos")))
		must(f.Sync())
		a["trimmed"] = true
	}
	keep = true
	return a, f
}

func (d *db) saveMigrationPart(a M, pos int64) {
	syncPool(a.s("pool"))
	require(d.one(`update migration_parts set pos=$4 where job=$1 and object=$2
		and ticket=$3 and pos=$5 returning job`, a.s("job"), a.s("object"), a.s("ticket"), pos, a.n("pos")))
	d.rows("update jobs set updated=clock_timestamp() where id=$1", a.s("job"))
}

// A committed quarantine name covers a second interruption during cleanup.
// Never unlink a replacement raced into the original path.
func removeMigrationPart(a M) bool {
	pool, name, quarantine := a.s("pool"), a.s("name"), a.s("quarantine")
	if !migrationTempName(name) || !migrationTempName(quarantine) || !poolDirMatchesForCleanup(pool, "local", a.s("marker")) {
		return false
	}
	renamed := false
	f, err := openMigrationPart(a, quarantine, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		f, err = openMigrationPart(a, name, os.O_RDONLY)
		if errors.Is(err, os.ErrNotExist) {
			// Publication may have reached disk before its transaction
			// committed. Never release the last record for an unaccounted
			// public path or grant cleanup authority over that path.
			if a.b("accounted") {
				return true
			}
			_, err = bulk.Lstat(pool + "/" + a.s("object"))
			return errors.Is(err, os.ErrNotExist)
		}
		if err != nil {
			return false
		}
		defer f.Close()
		if _, ok := ownedMigrationPart(a, f, name); !ok || renameNoReplaceInPool(pool, name, quarantine) != nil {
			return false
		}
		renamed = true
	} else if err != nil {
		return false
	} else {
		defer f.Close()
	}
	if _, ok := ownedMigrationPart(a, f, quarantine); !ok {
		if renamed {
			_ = renameNoReplaceInPool(pool, quarantine, name)
		}
		return false
	}
	if bulk.Remove(pool+"/"+quarantine) != nil {
		return false
	}
	_, err = bulk.Lstat(pool + "/" + name)
	return errors.Is(err, os.ErrNotExist)
}

func (d *db) cleanMigrationParts() {
	for _, a := range d.rows(`select a.*,
		exists(select from blobs where pool=a.pool and id=a.object)
			or exists(select from replicas where pool=a.pool and blob=a.object) as accounted
		from migration_parts a
		join jobs j on j.id=a.job and j.target=a.pool and j.source=a.source
		join pools p on p.id=a.pool and p.marker=a.marker
		where p.status='active' and p.driver='local' and (j.status in ('cancelled','done')
			or exists(select from migration_pending m where m.job=a.job and m.object=a.object and m.skip_reason is not null)
			or exists(select from job_objects o where o.job=a.job and o.object=a.object))
		for update of a skip locked`) {
		if removeMigrationPart(a) {
			syncPool(a.s("pool"))
			d.rows("delete from migration_parts where job=$1 and object=$2", a.s("job"), a.s("object"))
		}
	}
}

func migrationPartBytes(a M) int64 {
	for _, name := range []string{a.s("name"), a.s("quarantine")} {
		f, err := openMigrationPart(a, name, os.O_RDONLY)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return a.n("pos")
		}
		n, ok := ownedMigrationPart(a, f, name)
		f.Close()
		if !ok {
			return a.n("pos")
		}
		return n
	}
	// A pending pack repair can have both the old pack and the published
	// replacement on disk. Do not reserve the replacement's bytes again.
	if a.b("published") || (a.b("replica") && !(a.b("pending") && a.has("packed"))) {
		return 0 // Already accounted by the normal pool usage query.
	}
	// The last rename may have preceded an interrupted switch transaction.
	name := a.s("object")
	if simple.MatchString(name) {
		f, err := bulk.OpenFile(a.s("pool")+"/"+name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err == nil {
			defer f.Close()
			if n, ok := ownedMigrationPart(a, f, name); ok {
				return n
			}
		}
	}
	return 0
}

// A failed job can resume and keeps its reservation. An uncommitted tail
// already reduces statfs free space, but must never advance the DB offset.
type migrationReservation struct{ budget, left int64 }

func (d *db) migrationReservations(job, object string) map[string]migrationReservation {
	res := map[string]migrationReservation{}
	if !d.one("select to_regclass('drive.migration_parts') is not null as present").b("present") {
		return res
	}
	for _, a := range d.rows(`select a.*,p.marker=a.marker as mounted,
		r.blob is not null as replica, b.pool=a.pool as published, pe.length as packed,
		j.status in ('queued','paused','failed') and b.pool=a.source and b.size=a.size and b.hash=a.hash
			and exists(select from versions where blob=a.object)
			and not exists(select from migration_pending m where m.job=a.job and m.object=a.object and m.skip_reason is not null) as pending
		from migration_parts a join jobs j on j.id=a.job join pools p on p.id=a.pool
		left join blobs b on b.id=a.object left join replicas r on r.blob=a.object and r.pool=a.pool
		left join pack_entries pe on pe.blob=a.object and pe.pool=a.pool
		where (a.job,a.object)<>($1::text,$2::text)`, job, object) {
		pool, written := a.s("pool"), a.n("pos")
		if a.b("mounted") && poolDirMatchesForCleanup(pool, "local", a.s("marker")) {
			written = migrationPartBytes(a)
		}
		v := res[pool]
		if a.b("pending") {
			v.left += a.n("size") - written
			if !a.b("replica") {
				v.budget += a.n("size")
			}
			if a.has("packed") {
				v.budget += a.n("packed") + packHeaderSize
			}
		} else {
			// No more writes. Only the private bytes still awaiting removal.
			v.budget += written
		}
		res[pool] = v
	}
	return res
}

// Mounted uploads run in the existing transfer worker, outside the global
// writer lock. Bound each write, including the first one.
type pacedMigrationWriter struct {
	dst  io.Writer
	rate int64
}

func (w pacedMigrationWriter) Write(p []byte) (int, error) {
	sent := 0
	start := time.Now()
	for len(p) > 0 {
		n := min(len(p), int(max(int64(1), w.rate/8)), 65536)
		due := time.Duration(float64(sent+n) * float64(time.Second) / float64(w.rate))
		if wait := due - time.Since(start); wait > 0 {
			time.Sleep(wait)
		}
		written, err := w.dst.Write(p[:n])
		sent += written
		if err != nil {
			return sent, err
		}
		if written != n {
			return sent, io.ErrShortWrite
		}
		p = p[n:]
	}
	return sent, nil
}
