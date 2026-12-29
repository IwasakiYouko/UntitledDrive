// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const sharedFixturePort = "55433"

var (
	sharedFixtureOnce       sync.Once
	sharedFixtureBaseLog    sync.Once
	sharedFixtureMu         sync.Mutex
	sharedFixtureBin        string
	sharedFixtureRoot       string
	sharedFixtureDataRoot   string
	sharedFixtureDataDir    string
	sharedFixtureDataBase   string
	sharedFixtureStarted    bool
	sharedFixtureErr        error
	sharedFixtureSeq        atomic.Uint64
	sharedFixtureInitNs     atomic.Int64
	sharedFixtureClones     atomic.Int64
	sharedFixtureCreateDBNs atomic.Int64
	sharedFixtureCopyTreeNs atomic.Int64
	sharedFixtureDropDBNs   atomic.Int64
	sharedFixtureBodyNs     atomic.Int64
)

func TestMain(m *testing.M) {
	code := m.Run()
	if clones := sharedFixtureClones.Load(); clones > 0 {
		fmt.Printf("shared_fixture_timing clones=%d jit=off init_ms=%d create_db_ms=%d copy_tree_ms=%d test_body_ms=%d drop_db_ms=%d\n",
			clones,
			sharedFixtureInitNs.Load()/1e6,
			sharedFixtureCreateDBNs.Load()/1e6,
			sharedFixtureCopyTreeNs.Load()/1e6,
			sharedFixtureBodyNs.Load()/1e6,
			sharedFixtureDropDBNs.Load()/1e6,
		)
	}
	stopSharedFixtureCluster()
	os.Exit(code)
}

func runSharedPG(pgBin, root, bin string, args ...string) (string, error) {
	cmd := exec.Command(filepath.Join(pgBin, bin), args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=" + root, "PGPASSFILE=/dev/null"}
	b, err := cmd.CombinedOutput()
	if err != nil {
		return string(b), fmt.Errorf("%s: %w %s", bin, err, b)
	}
	return string(b), nil
}

func sharedFixturePsqlDB(dbName, sql string) (string, error) {
	return runSharedPG(sharedFixtureBin, sharedFixtureRoot, "psql",
		"-h", sharedFixtureRoot, "-p", sharedFixturePort, "-U", "fixture", "-d", dbName,
		"-tA", "-v", "ON_ERROR_STOP=1", "-c", sql)
}

func sharedFixturePsql(sql string) (string, error) {
	return sharedFixturePsqlDB("postgres", sql)
}

func sharedFixtureTempBase() string {
	st, err := os.Stat("/dev/shm")
	if err != nil || !st.IsDir() {
		return "/tmp"
	}
	var sf syscall.Statfs_t
	if err := syscall.Statfs("/dev/shm", &sf); err != nil || sf.Bsize <= 0 {
		return "/tmp"
	}
	bsize := int64(sf.Bsize)
	avail := int64(sf.Bavail) * bsize
	reserve := int64(sf.Blocks/10) * bsize
	if avail-reserve >= 512<<20 {
		return "/dev/shm"
	}
	return "/tmp"
}

func initSharedFixtureCluster() {
	sharedFixtureOnce.Do(func() {
		initStart := time.Now()
		defer func() {
			sharedFixtureInitNs.Store(time.Since(initStart).Nanoseconds())
		}()
		out, err := exec.Command("pg_config", "--bindir").Output()
		if err != nil || os.Geteuid() == 0 {
			sharedFixtureErr = fmt.Errorf("requires pg_config, PostgreSQL server tools and a non-root runner")
			return
		}
		pgBin := strings.TrimSpace(string(out))
		// Keep the shared cluster socket/working root under /tmp/drive-pg-* as required by
		// protected TestDriveRegressionChild (playback_migration_test.go:85), while placing
		// PostgreSQL's -D data directory and per-test state/bulk roots on sharedFixtureTempBase()
		// (/dev/shm when sufficient headroom is available) to eliminate SSD WAL/clone I/O.
		root, err := os.MkdirTemp("/tmp", "drive-pg-shared-")
		if err != nil {
			sharedFixtureErr = err
			return
		}
		dataRoot := ""
		data := filepath.Join(root, "data")
		dataBase := "/tmp"
		if baseDir := sharedFixtureTempBase(); baseDir != "/tmp" {
			if dir, derr := os.MkdirTemp(baseDir, "drive-pg-data-"); derr == nil {
				dataRoot = dir
				data = filepath.Join(dir, "data")
				dataBase = baseDir
			}
		}
		sharedFixtureMu.Lock()
		sharedFixtureBin = pgBin
		sharedFixtureRoot = root
		sharedFixtureDataRoot = dataRoot
		sharedFixtureDataDir = data
		sharedFixtureDataBase = dataBase
		sharedFixtureMu.Unlock()

		if _, err := runSharedPG(pgBin, root, "initdb", "-D", data, "-U", "fixture", "-A", "trust", "-E", "UTF8", "--no-sync"); err != nil {
			sharedFixtureErr = err
			return
		}
		pgOpts := "-h '' -k " + root + " -p " + sharedFixturePort +
			" -F -c max_connections=128" +
			" -c synchronous_commit=off -c full_page_writes=off" +
			" -c wal_level=minimal -c max_wal_senders=0 -c max_replication_slots=0" +
			" -c autovacuum=off -c checkpoint_timeout=30min" +
			" -c max_wal_size=256MB -c min_wal_size=32MB -c shared_buffers=64MB" +
			" -c jit=off"
		if _, err := runSharedPG(pgBin, root, "pg_ctl", "-D", data, "-l", filepath.Join(root, "server.log"),
			"-o", pgOpts, "-w", "start"); err != nil {
			sharedFixtureErr = err
			return
		}
		sharedFixtureMu.Lock()
		sharedFixtureStarted = true
		sharedFixtureMu.Unlock()

		if _, err := sharedFixturePsql("CREATE DATABASE drive_tpl"); err != nil {
			sharedFixtureErr = err
			return
		}
		for _, dir := range []string{"state", "bulk"} {
			dp := filepath.Join(root, "drive_tpl", dir)
			if err := os.MkdirAll(dp, 0700); err != nil {
				sharedFixtureErr = err
				return
			}
			if err := os.Chmod(dp, 0700); err != nil {
				sharedFixtureErr = err
				return
			}
		}
		exe, err := os.Executable()
		if err != nil {
			sharedFixtureErr = err
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDriveRegressionChild$", "--", "startup")
		cmd.Dir = root
		cmd.Env = []string{
			"PATH=/usr/bin:/bin",
			"HOME=" + root,
			"PGUSER=fixture",
			"PGPASSFILE=/dev/null",
			"DRIVE_PG_SOCKET=" + root,
			"DRIVE_PG_PORT=" + sharedFixturePort,
			"DRIVE_PG_DATABASE=drive_tpl",
			"DRIVE_STATE=" + filepath.Join(root, "drive_tpl", "state"),
			"BULK_DIR=" + filepath.Join(root, "drive_tpl", "bulk"),
		}
		if b, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(b), "fixture completed") {
			sharedFixtureErr = fmt.Errorf("shared template startup: %v %s", err, b)
			return
		}
		if _, err := sharedFixturePsqlDB("drive_tpl", "ANALYZE"); err != nil {
			sharedFixtureErr = err
			return
		}
		if _, err := sharedFixturePsql("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = 'drive_tpl' AND pid <> pg_backend_pid()"); err != nil {
			sharedFixtureErr = err
			return
		}
		for i := 0; i < 40; i++ {
			cnt, err := sharedFixturePsql("SELECT count(*) FROM pg_stat_activity WHERE datname = 'drive_tpl'")
			if err != nil {
				sharedFixtureErr = err
				return
			}
			if strings.TrimSpace(cnt) == "0" {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if _, err := sharedFixturePsql("ALTER DATABASE drive_tpl ALLOW_CONNECTIONS false"); err != nil {
			sharedFixtureErr = err
			return
		}
		if _, err := sharedFixturePsql("ALTER DATABASE drive_tpl IS_TEMPLATE true"); err != nil {
			sharedFixtureErr = err
			return
		}
		if _, err := sharedFixturePsql("CHECKPOINT"); err != nil {
			sharedFixtureErr = err
			return
		}
	})
}

func stopSharedFixtureCluster() {
	sharedFixtureMu.Lock()
	pgBin := sharedFixtureBin
	root := sharedFixtureRoot
	dataRoot := sharedFixtureDataRoot
	dataDir := sharedFixtureDataDir
	started := sharedFixtureStarted
	sharedFixtureStarted = false
	sharedFixtureRoot = ""
	sharedFixtureDataRoot = ""
	sharedFixtureDataDir = ""
	sharedFixtureMu.Unlock()

	if root == "" && dataRoot == "" {
		return
	}
	if started && pgBin != "" && dataDir != "" {
		_, _ = runSharedPG(pgBin, root, "pg_ctl", "-D", dataDir, "-m", "immediate", "-w", "stop")
	}
	if dataRoot != "" {
		_ = os.RemoveAll(dataRoot)
	}
	if root != "" {
		_ = os.RemoveAll(root)
	}
}

func copyFixtureTree(src, dst string) error {
	if err := os.MkdirAll(dst, 0700); err != nil {
		return err
	}
	if err := os.Chmod(dst, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		sp := filepath.Join(src, e.Name())
		dp := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := copyFixtureTree(sp, dp); err != nil {
				return err
			}
			continue
		}
		b, err := os.ReadFile(sp)
		if err != nil {
			return err
		}
		if err := os.WriteFile(dp, b, 0600); err != nil {
			return err
		}
		if err := os.Chmod(dp, 0600); err != nil {
			return err
		}
	}
	return nil
}

// setupSharedDriveFixture provides an isolated per-test PostgreSQL database cloned
// from a real migrated template database plus isolated per-test state and bulk
// directories, avoiding repeated initdb/pg_ctl/migration startup per test without
// weakening any assertion or altering production durability.
func setupSharedDriveFixture(t *testing.T) (string, *db) {
	t.Helper()
	initSharedFixtureCluster()
	if sharedFixtureErr != nil {
		t.Fatal(sharedFixtureErr)
	}
	dbName := fmt.Sprintf("tdb_%d", sharedFixtureSeq.Add(1))
	createStart := time.Now()
	if _, err := sharedFixturePsql("CREATE DATABASE " + dbName + " TEMPLATE drive_tpl STRATEGY FILE_COPY"); err != nil {
		t.Fatalf("create template clone %s: %v", dbName, err)
	}
	sharedFixtureCreateDBNs.Add(time.Since(createStart).Nanoseconds())
	sharedFixtureClones.Add(1)
	// Register DROP DATABASE before d.close so LIFO cleanup closes connections first.
	t.Cleanup(func() {
		dropStart := time.Now()
		_, _ = sharedFixturePsql("DROP DATABASE IF EXISTS " + dbName + " WITH (FORCE)")
		sharedFixtureDropDBNs.Add(time.Since(dropStart).Nanoseconds())
	})

	var root string
	usedBase := "t.TempDir"
	if baseDir := sharedFixtureTempBase(); baseDir != "/tmp" {
		if dir, err := os.MkdirTemp(baseDir, "drive-test-"); err == nil {
			root = dir
			usedBase = baseDir
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
		}
	}
	if root == "" {
		root = t.TempDir()
	}
	sharedFixtureBaseLog.Do(func() {
		t.Logf("shared fixture temp root base=%s pg_data=%s socket=/tmp jit=off", usedBase, sharedFixtureDataBase)
	})
	copyStart := time.Now()
	for _, dir := range []string{"state", "bulk"} {
		if err := copyFixtureTree(filepath.Join(sharedFixtureRoot, "drive_tpl", dir), filepath.Join(root, "postgres", dir)); err != nil {
			t.Fatal(err)
		}
	}
	sharedFixtureCopyTreeNs.Add(time.Since(copyStart).Nanoseconds())
	for _, k := range []string{"PGSERVICE", "PGHOSTADDR", "PGPASSWORD", "PGOPTIONS"} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PGUSER", "fixture")
	t.Setenv("PGPASSFILE", "/dev/null")
	t.Setenv("DRIVE_PG_SOCKET", sharedFixtureRoot)
	t.Setenv("DRIVE_PG_PORT", sharedFixturePort)
	t.Setenv("DRIVE_PG_DATABASE", dbName)

	k, err := os.ReadFile(filepath.Join(root, "postgres", "state", "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(filepath.Join(root, "postgres", "bulk"))
	if err != nil {
		t.Fatal(err)
	}
	prevBulk, prevBox, prevOrigin := bulk, box, origin
	bulk, box, origin = r, aead, "http://127.0.0.1:8080"
	t.Cleanup(func() {
		r.Close()
		bulk, box, origin = prevBulk, prevBox, prevOrigin
	})
	d := connect()
	t.Cleanup(d.close)
	bodyStart := time.Now()
	t.Cleanup(func() {
		sharedFixtureBodyNs.Add(time.Since(bodyStart).Nanoseconds())
	})
	return root, d
}
