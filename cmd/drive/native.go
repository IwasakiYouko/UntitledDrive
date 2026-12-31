// SPDX-License-Identifier: AGPL-3.0-only
package main

/*
#cgo pkg-config: libpq libsodium
#ifndef _GNU_SOURCE
#define _GNU_SOURCE 1
#endif
#include <fcntl.h>
#ifndef _DEFAULT_SOURCE
#define _DEFAULT_SOURCE 1
#endif
#include <stdlib.h>
#include <errno.h>
#include <iconv.h>
#include <libpq-fe.h>
#include <sodium.h>
#include <sys/syscall.h>
#include <unistd.h>
static const char* state(PGresult *r){return PQresultErrorField(r, PG_DIAG_SQLSTATE);}
static int hashpass(char* dst, char* p, size_t n){
 return crypto_pwhash_str_alg(dst,p,n,3,67108864,crypto_pwhash_ALG_ARGON2ID13);
}
static int iconv_to_utf8(const char* enc, const char* src, size_t srclen, char* dst, size_t dstcap, size_t* outlen){
 iconv_t cd = iconv_open("UTF-8", enc);
 if (cd == (iconv_t)-1) return -2;
 char* inbuf = (char*)src;
 size_t inleft = srclen;
 char* outbuf = dst;
 size_t outleft = dstcap;
 while (inleft > 0) {
  size_t r = iconv(cd, &inbuf, &inleft, &outbuf, &outleft);
  if (r == (size_t)-1) {
   int err = errno;
   iconv_close(cd);
   return err == E2BIG ? -3 : -1;
  }
 }
 size_t r = iconv(cd, NULL, NULL, &outbuf, &outleft);
 int err = errno;
 iconv_close(cd);
 if (r == (size_t)-1) return err == E2BIG ? -3 : -1;
 *outlen = dstcap - outleft;
 return 0;
}
// Only expose an anonymous file after its ownership tag has been synced.
static int new_migration_file(int dirfd) {
 return openat(dirfd, ".", O_TMPFILE | O_RDWR | O_CLOEXEC, 0600);
}
static int link_migration_file(int dirfd, const char* fdpath, const char* name) {
 return linkat(AT_FDCWD, fdpath, dirfd, name, AT_SYMLINK_FOLLOW);
}
static int rename_noreplace_at(int dirfd, const char* oldname, const char* newname){
#ifdef SYS_renameat2
 errno = 0;
 if (syscall(SYS_renameat2, (long)dirfd, oldname, (long)dirfd, newname, (unsigned long)1) == 0) {
  return 0;
 }
 return errno ? errno : EIO;
#else
 (void)dirfd;
 (void)oldname;
 (void)newname;
 return ENOSYS;
#endif
}
*/
import "C"
import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type db struct {
	conn           *C.PGconn
	lastSQLState   string
	pendingNotifs  []notifSignal
	pendingEvicts  []evictSignal
	pendingChanges []changeSignal
}

func connect() *db {
	host := os.Getenv("DRIVE_PG_SOCKET")
	name := os.Getenv("DRIVE_PG_DATABASE")
	port := fallback(os.Getenv("DRIVE_PG_PORT"), "5432")
	if !filepath.IsAbs(host) || !regexp.MustCompile("^[a-zA-Z0-9_./-]+$").MatchString(host) || !regexp.MustCompile("^[a-zA-Z0-9_]+$").MatchString(name) || !regexp.MustCompile("^[0-9]{1,5}$").MatchString(port) || os.Getenv("PGSERVICE") != "" || os.Getenv("PGHOSTADDR") != "" {
		fail(503, "database", "请指定独立 PostgreSQL 本地套接字目录、库名和端口")
	}
	str := C.CString("host=" + host + " port=" + port + " dbname=" + name + " connect_timeout=3 options='-csearch_path=drive,pg_catalog -cDateStyle=ISO -ctimezone=UTC -cstatement_timeout=30000 -clock_timeout=5000'")
	defer C.free(unsafe.Pointer(str))
	d := &db{conn: C.PQconnectdb(str)}
	if C.PQstatus(d.conn) != C.CONNECTION_OK {
		d.close()
		fail(503, "database", "无法连接本地 PostgreSQL")
	}
	return d
}
func (d *db) close() {
	if d != nil && d.conn != nil {
		C.PQfinish(d.conn)
		d.conn = nil
	}
}

type txCommitOutcome int

const (
	txCommitNotAttempted txCommitOutcome = iota
	txCommitConfirmed
	txCommitRolledBack
	txCommitUncertain
)

// classifyCommitResult distinguishes a confirmed COMMIT, a definite server-side
// pre-WAL rollback on a healthy idle connection (positive PG16 allowlist only),
// and an uncertain commit outcome where PostgreSQL may have committed before
// the client lost or could not verify the reply.
func classifyCommitResult(connOK, txIdle, cmdOK bool, cmdTag, sqlstate string) txCommitOutcome {
	if !connOK || !txIdle {
		return txCommitUncertain
	}
	if cmdOK {
		switch strings.TrimSpace(cmdTag) {
		case "COMMIT":
			return txCommitConfirmed
		case "ROLLBACK":
			return txCommitRolledBack
		default:
			return txCommitUncertain
		}
	}
	// Only PG16 SQLSTATE codes that deterministically abort BEFORE RecordTransactionCommit()
	// on a healthy idle connection prove rollback. 40003 (statement_completion_unknown),
	// 08xxx, 53xxx, 57xxx, 58xxx, XXxxx, and any unlisted code remain txCommitUncertain.
	switch sqlstate {
	case "40000", "40001", "40002", "40P01",
		"23000", "23001", "23502", "23503", "23505", "23514", "23P01":
		return txCommitRolledBack
	default:
		return txCommitUncertain
	}
}

func (d *db) rollbackExplicit() bool {
	if d == nil || d.conn == nil || C.PQstatus(d.conn) != C.CONNECTION_OK {
		return false
	}
	s := C.CString("ROLLBACK")
	defer C.free(unsafe.Pointer(s))
	r := C.PQexec(d.conn, s)
	if r == nil {
		return false
	}
	defer C.PQclear(r)
	return C.PQresultStatus(r) == C.PGRES_COMMAND_OK &&
		C.PQstatus(d.conn) == C.CONNECTION_OK &&
		C.PQtransactionStatus(d.conn) == C.PQTRANS_IDLE
}

func (d *db) commitExplicit() (txCommitOutcome, string) {
	if d == nil || d.conn == nil || C.PQstatus(d.conn) != C.CONNECTION_OK {
		return txCommitUncertain, "08006"
	}
	s := C.CString("COMMIT")
	defer C.free(unsafe.Pointer(s))
	r := C.PQexec(d.conn, s)
	if r == nil {
		return txCommitUncertain, "08006"
	}
	defer C.PQclear(r)
	connOK := C.PQstatus(d.conn) == C.CONNECTION_OK
	txIdle := C.PQtransactionStatus(d.conn) == C.PQTRANS_IDLE
	st := C.PQresultStatus(r)
	cmdOK := st == C.PGRES_COMMAND_OK
	cmdTag := ""
	if cmdOK {
		cmdTag = C.GoString(C.PQcmdStatus(r))
	}
	sqlstate := ""
	if st == C.PGRES_FATAL_ERROR {
		sqlstate = C.GoString(C.state(r))
	}
	outcome := classifyCommitResult(connOK, txIdle, cmdOK, cmdTag, sqlstate)
	if outcome == txCommitConfirmed {
		return txCommitConfirmed, ""
	}
	errMsg := strings.Split(C.GoString(C.PQresultErrorMessage(r)), "\n")[0]
	if errMsg == "" {
		errMsg = strings.TrimSpace(cmdTag)
	}
	if sqlstate != "" {
		log.Printf("PostgreSQL COMMIT %s %s (outcome=%d)", sqlstate, errMsg, outcome)
	} else if errMsg != "" {
		log.Printf("PostgreSQL COMMIT %s (outcome=%d)", errMsg, outcome)
	}
	return outcome, sqlstate
}

func iconvDecodeToUTF8(enc string, raw []byte) (string, int) {
	if len(raw) == 0 {
		return "", 0
	}
	cEnc := C.CString(enc)
	defer C.free(unsafe.Pointer(cEnc))
	dst := make([]byte, len(raw)*4+16)
	var outLen C.size_t
	rc := C.iconv_to_utf8(
		cEnc,
		(*C.char)(unsafe.Pointer(&raw[0])),
		C.size_t(len(raw)),
		(*C.char)(unsafe.Pointer(&dst[0])),
		C.size_t(len(dst)),
		&outLen,
	)
	if rc != 0 {
		return "", int(rc)
	}
	return string(dst[:int(outLen)]), 0
}

// Pin a directory without opening its contents or following a symlink.
const pathDirFlags = C.O_PATH | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC

func anonymousMigrationFile(dir *os.File) (*os.File, error) {
	fd, err := C.new_migration_file(C.int(dir.Fd()))
	if fd < 0 {
		return nil, err
	}
	return os.NewFile(uintptr(fd), "migration"), nil
}

func linkMigrationFile(dir, f *os.File, name string) error {
	if !migrationTempName(name) {
		return syscall.EINVAL
	}
	src := C.CString(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	dst := C.CString(name)
	defer C.free(unsafe.Pointer(src))
	defer C.free(unsafe.Pointer(dst))
	if rc, err := C.link_migration_file(C.int(dir.Fd()), src, dst); rc != 0 {
		return err
	}
	return nil
}

func renameNoReplaceAt(dirfd int, oldName, newName string) error {
	if oldName == "" || newName == "" ||
		oldName == "." || oldName == ".." ||
		newName == "." || newName == ".." ||
		strings.ContainsAny(oldName, "/\\\x00") ||
		strings.ContainsAny(newName, "/\\\x00") {
		return errors.New("invalid rename path element")
	}
	cOld := C.CString(oldName)
	defer C.free(unsafe.Pointer(cOld))
	cNew := C.CString(newName)
	defer C.free(unsafe.Pointer(cNew))
	rc := C.rename_noreplace_at(C.int(dirfd), cOld, cNew)
	if rc == 0 {
		return nil
	}
	return syscall.Errno(rc)
}

// Only the embedded migration has multiple statements. Runtime values always use parameters.
func (d *db) rows(sql string, args ...any) []M {
	d.lastSQLState = ""
	s := C.CString(sql)
	defer C.free(unsafe.Pointer(s))
	var r *C.PGresult
	if len(args) == 0 {
		r = C.PQexec(d.conn, s)
	} else {
		a := make([]*C.char, len(args))
		for i, x := range args {
			if x != nil {
				v := fmt.Sprint(x)
				if strings.IndexByte(v, 0) >= 0 {
					bad()
				}
				a[i] = C.CString(v)
				defer C.free(unsafe.Pointer(a[i]))
			}
		}
		r = C.PQexecParams(d.conn, s, C.int(len(a)), nil, &a[0], nil, nil, 0)
	}
	if r == nil {
		fail(503, "database", "连接中断")
	}
	defer C.PQclear(r)
	if st := C.PQresultStatus(r); st != C.PGRES_TUPLES_OK && st != C.PGRES_COMMAND_OK {
		state := C.GoString(C.state(r))
		d.lastSQLState = state
		switch state {
		case "23505", "23503", "40001", "40P01":
			conflict()
		case "23514", "22P02", "22003":
			bad()
		}
		log.Printf("PostgreSQL %s %s", state, strings.Split(C.GoString(C.PQresultErrorMessage(r)), "\n")[0])
		fail(503, "database", "数据库操作失败")
	}
	out := []M{}
	for i := C.int(0); i < C.PQntuples(r); i++ {
		m := M{}
		for j := C.int(0); j < C.PQnfields(r); j++ {
			if C.PQgetisnull(r, i, j) != 0 {
				continue
			}
			v := C.GoString(C.PQgetvalue(r, i, j))
			var value any = v
			switch C.PQftype(r, j) {
			case 16:
				value = v == "t"
			case 20, 21, 23, 1700:
				value = number(v)
			case 1184:
				t, e := time.Parse("2006-01-02 15:04:05Z07", v)
				must(e)
				value = t.UTC().Format(time.RFC3339Nano)
			case 3802, 114:
				value = decode([]byte(v))
			}
			m[C.GoString(C.PQfname(r, j))] = value
		}
		out = append(out, m)
	}
	return out
}
func (d *db) one(sql string, a ...any) M {
	rows := d.rows(sql, a...)
	if len(rows) == 0 {
		return nil
	}
	return rows[0]
}

var hashSlots = make(chan struct{}, 2)

func passwordOp(p, hash string) string {
	select {
	case hashSlots <- struct{}{}:
		defer func() { <-hashSlots }()
	case <-time.After(5 * time.Second):
		fail(503, "busy", "请稍后再试")
	}
	pw := C.CString(p)
	n := C.size_t(len(p))
	defer C.free(unsafe.Pointer(pw))
	defer C.sodium_memzero(unsafe.Pointer(pw), n)
	if hash != "" {
		h := C.CString(hash)
		defer C.free(unsafe.Pointer(h))
		if C.crypto_pwhash_str_verify(h, pw, C.ulonglong(n)) == 0 {
			return hash
		}
		return ""
	}
	var buf [C.crypto_pwhash_STRBYTES]C.char
	if C.hashpass(&buf[0], pw, n) != 0 {
		fail(503, "busy", "内存不足")
	}
	return C.GoString(&buf[0])
}
func verify(p, hash string) bool { return hash != "" && passwordOp(p, hash) != "" }
func init() {
	if C.sodium_init() < 0 {
		panic("libsodium unavailable")
	}
}
