// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var walFile = regexp.MustCompile(`^([0-9A-F]{24}([.][0-9A-F]{8}[.]backup)?|[0-9A-F]{8}[.]history)$`)
var safePath = regexp.MustCompile(`^/[a-zA-Z0-9_./-]+$`)

// Managed only by the local PostgreSQL archive/restore commands. No SQL,
// network connection, migration or web server is started on this path.
func archive(args []string) {
	if len(args) != 3 || !walFile.MatchString(args[1]) {
		bad()
	}
	mode, key, local := args[0], args[1], args[2]
	if !regexp.MustCompile(`^pg_wal/[A-Za-z0-9._-]+$`).MatchString(local) || filepath.Clean(local) != local {
		bad()
	}
	if mode != "get" && (mode != "push" || local != "pg_wal/"+key) {
		bad()
	}
	var root string
	if mode == "push" {
		root = filepath.Join(backupRootWritable(), "wal")
		must(os.MkdirAll(root, 0700))
	} else {
		root = filepath.Join(backupRoot(), "wal")
	}
	target := filepath.Join(root, key+".gz")
	if mode == "get" {
		src, e := os.Open(target)
		must(e)
		defer src.Close()
		gz, e := gzip.NewReader(src)
		must(e)
		defer gz.Close()
		tmp, e := os.CreateTemp("pg_wal", ".restore-")
		must(e)
		defer tmp.Close()
		defer os.Remove(tmp.Name())
		_, e = io.Copy(tmp, gz)
		must(e)
		must(tmp.Sync())
		must(os.Rename(tmp.Name(), local))
		syncDir("pg_wal")
		return
	}
	if mode != "push" || local != "pg_wal/"+key {
		bad()
	}
	src, e := os.Open(local)
	must(e)
	defer src.Close()
	tmp, e := os.CreateTemp(root, ".wal-")
	must(e)
	defer tmp.Close()
	defer os.Remove(tmp.Name())
	gz, e := gzip.NewWriterLevel(tmp, gzip.BestSpeed)
	must(e)
	h := sha256.New()
	_, e = io.Copy(io.MultiWriter(gz, h), src)
	must(e)
	must(gz.Close())
	must(tmp.Sync())
	if e = os.Link(tmp.Name(), target); os.IsExist(e) {
		prior, e := os.Open(target)
		must(e)
		defer prior.Close()
		z, e := gzip.NewReader(prior)
		must(e)
		defer z.Close()
		check := sha256.New()
		_, e = io.Copy(check, z)
		must(e)
		if string(check.Sum(nil)) != string(h.Sum(nil)) {
			conflict()
		}
	} else {
		must(e)
	}
	syncDir(root)
}
func pgTool(tool string, args ...string) {
	cmd := exec.Command(tool, args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin", "PGCONNECT_TIMEOUT=5"}
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	must(cmd.Run())
}
func baseBackup() {
	host := os.Getenv("DRIVE_PG_SOCKET")
	port := fallback(os.Getenv("DRIVE_PG_PORT"), "5432")
	if !safePath.MatchString(host) || !regexp.MustCompile("^[0-9]{1,5}$").MatchString(port) {
		bad()
	}
	root := backupRootWritable()
	dir, e := os.MkdirTemp(root, ".base-")
	must(e)
	defer os.RemoveAll(dir)
	pgTool("pg_basebackup", "-h", host, "-p", port, "--no-password", "--checkpoint=spread", "--wal-method=stream", "--pgdata="+dir)
	pgTool("pg_verifybackup", dir)
	key := "base-" + id()
	must(os.Rename(dir, filepath.Join(root, key)))
	syncDir(root)
	fmt.Println(key)
}

// Stage an offline physical recovery in a never-before-used directory.
// Operator controls when to run PostgreSQL and checks the final recovery LSN.
func prepareRecovery(key, target string) {
	if !simple.MatchString(key) || !strings.HasPrefix(key, "base-") {
		bad()
	}
	instant, e := time.Parse(time.RFC3339, target)
	must(e)
	src := filepath.Join(backupRoot(), key)
	pgTool("pg_verifybackup", src)
	dir := os.Getenv("DRIVE_RECOVERY")
	exe, e := os.Executable()
	must(e)
	if !safePath.MatchString(dir) || !safePath.MatchString(exe) || filepath.Clean(dir) != dir {
		bad()
	}
	must(os.Mkdir(dir, 0700))
	must(filepath.WalkDir(src, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if path == src {
			return nil
		}
		rel, e := filepath.Rel(src, path)
		if e != nil {
			return e
		}
		to := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.Mkdir(to, 0700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unsupported tablespace or symlink")
		}
		in, e := os.Open(path)
		if e != nil {
			return e
		}
		defer in.Close()
		out, e := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		defer out.Close()
		if _, e = io.Copy(out, in); e != nil {
			return e
		}
		return out.Sync()
	}))
	f, e := os.OpenFile(filepath.Join(dir, "postgresql.auto.conf"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	must(e)
	defer f.Close()
	_, e = fmt.Fprintf(f, "\nlisten_addresses = ''\nunix_socket_directories = '%s'\ndata_directory = '%s'\narchive_mode = off\nprimary_conninfo = ''\nrestore_command = '%s wal get %%f %%p'\nrecovery_target_time = '%s'\nrecovery_target_action = 'pause'\n", dir, dir, exe, instant.UTC().Format(time.RFC3339))
	must(e)
	must(f.Sync())
	must(os.WriteFile(filepath.Join(dir, "recovery.signal"), nil, 0600))
	syncDir(dir)
}
