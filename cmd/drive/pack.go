// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	packHeaderSize   = 64
	packMaxBytes     = int64(1 << 30)
	packVersion      = uint32(1)
	batchMaxBuffer   = int64(128_000_000)
	batchFlushBytes  = int64(8 << 20)
	batchFlushWindow = 50 * time.Millisecond
	batchMaxItems    = 64
	batchOverhead    = int64(512)
)

var (
	patching   sync.Map
	packMagic  = [4]byte{'U', 'D', 'P', 'K'}
	castagnoli = crc32.MakeTable(crc32.Castagnoli)
)

func syncDirRel(rel string) {
	d, e := bulk.Open(rel)
	must(e)
	defer d.Close()
	must(d.Sync())
}

func syncDirRelBestEffort(rel string) {
	d, e := bulk.Open(rel)
	if e != nil {
		return
	}
	defer d.Close()
	_ = d.Sync()
}

type packRef struct {
	pool, pack, marker string
}

func packBusy(pid, packID string) bool {
	f, err := bulk.OpenFile(pid+"/packs/"+packID, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil
}

func (d *db) poolWritableHealthy(pid string) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	d.checkPool(pid, true)
	return true
}

func ensureDefaultDerivativesDir() string {
	if err := bulk.Mkdir("default/derivatives", 0700); err != nil && !errors.Is(err, os.ErrExist) {
		must(err)
	}
	return derivatives()
}

// Reclaim packs on one active local pool that have zero live/pending entries left.
// Callers must hold pg_advisory_xact_lock(915277) and unlink returned files
// ONLY AFTER COMMIT so a rolled-back transaction never deletes disk data.
func (d *db) reclaimEmptyPacksLocked(pid string) []packRef {
	rows := d.rows(`select pk.id,pk.pool,p.marker from packs pk join pools p on p.id=pk.pool
		where pk.pool=$1 and p.status='active' and p.driver='local' and (pk.dead>0 or pk.sealed)
		and not exists(select 1 from pack_entries e where e.pack=pk.id)
		limit 100 for update of pk`, pid)
	reclaimed := make([]packRef, 0, len(rows))
	for _, r := range rows {
		packID := r.s("id")
		if !d.poolWritableHealthy(pid) {
			break
		}
		if packBusy(pid, packID) {
			continue
		}
		d.rows("delete from packs where id=$1", packID)
		reclaimed = append(reclaimed, packRef{pool: pid, pack: packID, marker: r.s("marker")})
	}
	return reclaimed
}

func unlinkPacks(reclaimed []packRef) {
	if len(reclaimed) == 0 {
		return
	}
	touched := map[string]bool{}
	for _, r := range reclaimed {
		if !poolDirMatchesForCleanup(r.pool, "local", r.marker) {
			log.Printf("WARNING skipping post-commit empty pack unlink for %s/%s: sentinel mismatch or mount lost", r.pool, r.pack)
			continue
		}
		if err := bulk.Remove(r.pool + "/packs/" + r.pack); err == nil || errors.Is(err, os.ErrNotExist) {
			touched[r.pool] = true
		}
	}
	for pid := range touched {
		syncDirRelBestEffort(pid + "/packs")
	}
}

func cleanupRetiredPoolDir(pid, driver, expectedMarker string, packIDs []string) {
	if !poolDirMatchesForCleanup(pid, driver, expectedMarker) {
		log.Printf("WARNING skipping retired pool directory cleanup for %s: sentinel mismatch or mount lost; preserving existing directory/files", pid)
		return
	}
	for _, packID := range packIDs {
		_ = bulk.Remove(pid + "/packs/" + packID)
	}
	if len(packIDs) > 0 {
		syncDirRelBestEffort(pid + "/packs")
	}
	// Remove only known pool metadata/empty directories; never RemoveAll unknown files.
	_ = bulk.Remove(pid + "/packs")
	_ = bulk.Remove(pid + "/.drive")
	_ = bulk.Remove(pid)
	syncDirRelBestEffort(".")
}

func syncPool(pid string) { syncDirRel(pid) }

func packHeader(blob string, length int64, crc uint32, sumHex string) [packHeaderSize]byte {
	var hdr [packHeaderSize]byte
	copy(hdr[0:4], packMagic[:])
	binary.BigEndian.PutUint32(hdr[4:8], packVersion)
	binary.BigEndian.PutUint64(hdr[8:16], uint64(length))
	binary.BigEndian.PutUint32(hdr[16:20], crc)
	bid := sha256.Sum256([]byte(blob))
	copy(hdr[20:32], bid[:12])
	raw, err := hex.DecodeString(sumHex)
	if err != nil || len(raw) != 32 {
		bad()
	}
	copy(hdr[32:64], raw)
	return hdr
}

func verifyPackHeader(hdr []byte, blob string, length int64, crc uint32, sumHex string) bool {
	if len(hdr) != packHeaderSize || !bytes.Equal(hdr[0:4], packMagic[:]) {
		return false
	}
	if binary.BigEndian.Uint32(hdr[4:8]) != packVersion ||
		binary.BigEndian.Uint64(hdr[8:16]) != uint64(length) ||
		binary.BigEndian.Uint32(hdr[16:20]) != crc {
		return false
	}
	bid := sha256.Sum256([]byte(blob))
	if !bytes.Equal(hdr[20:32], bid[:12]) {
		return false
	}
	raw, err := hex.DecodeString(sumHex)
	return err == nil && len(raw) == 32 && bytes.Equal(hdr[32:64], raw)
}

func (c *request) openPackForWrite(pid string, need int64) (string, *os.File, int64) {
	p := c.one("select id,bytes from packs where pool=$1 and not sealed order by created desc limit 1 for update", pid)
	if p != nil {
		packID, cur := p.s("id"), p.n("bytes")
		if cur+need <= packMaxBytes {
			if c.packs != nil {
				if pf := c.packs[packID]; pf != nil {
					if st, err := pf.Stat(); err == nil && st.Mode().IsRegular() && st.Size() == cur {
						return packID, pf, cur
					}
					must(syscall.Fdatasync(int(pf.Fd())))
					pf.Close()
					delete(c.packs, packID)
					c.rows("update packs set sealed=true where id=$1", packID)
					goto create
				}
			}
			pf, err := bulk.OpenFile(pid+"/packs/"+packID, os.O_RDWR, 0)
			if err == nil {
				if e := syscall.Flock(int(pf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
					pf.Close()
					fail(503, "busy", "存储包正忙")
				}
				if st, serr := pf.Stat(); serr == nil && st.Mode().IsRegular() && st.Size() == cur {
					if c.packs != nil {
						c.packs[packID] = pf
					}
					return packID, pf, cur
				}
				pf.Close()
			}
			// Never overwrite an uncommitted tail or short pack; seal it and rotate.
			c.rows("update packs set sealed=true where id=$1", packID)
		} else {
			if c.packs != nil {
				if pf := c.packs[packID]; pf != nil {
					must(syscall.Fdatasync(int(pf.Fd())))
					pf.Close()
					delete(c.packs, packID)
				}
			}
			c.rows("update packs set sealed=true where id=$1", packID)
		}
	}
create:
	if err := bulk.Mkdir(pid+"/packs", 0700); err == nil {
		syncPool(pid)
	} else if !errors.Is(err, os.ErrExist) {
		must(err)
	}
	packID := id()
	pf, err := bulk.OpenFile(pid+"/packs/"+packID, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	must(err)
	if err := syscall.Flock(int(pf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		pf.Close()
		fail(503, "busy", "存储包正忙")
	}
	must(pf.Sync())
	syncDirRel(pid + "/packs")
	c.rows("insert into packs(id,pool,bytes) values($1,$2,0)", packID, pid)
	if c.packs != nil {
		c.packs[packID] = pf
	}
	return packID, pf, 0
}

func (c *request) packBytes(pid, blob string, data []byte, sum string) bool {
	n := int64(len(data))
	if n < 0 || n > 16<<20 {
		return false
	}
	p := c.one("select driver,status from pools where id=$1", pid)
	if p == nil || p.s("driver") != "local" || p.s("status") != "active" {
		return false
	}
	c.checkPool(pid, true)
	limit := c.settings("storage").n("packMiB")
	if limit <= 0 {
		limit = 4
	}
	if n > limit<<20 {
		return false
	}
	crc := crc32.Checksum(data, castagnoli)
	hdr := packHeader(blob, n, crc, sum)
	need := int64(packHeaderSize) + n
	packID, pf, startPos := c.openPackForWrite(pid, need)
	if c.packs == nil {
		defer pf.Close()
	}
	nw, err := pf.WriteAt(hdr[:], startPos)
	if err == nil && nw != packHeaderSize {
		err = io.ErrShortWrite
	}
	must(err)
	if n > 0 {
		nw, err = pf.WriteAt(data, startPos+packHeaderSize)
		if err == nil && int64(nw) != n {
			err = io.ErrShortWrite
		}
		must(err)
	}
	if c.packs == nil {
		must(syscall.Fdatasync(int(pf.Fd())))
	}
	c.rows("insert into pack_entries(pool,blob,pack,start_pos,length,crc) values($1,$2,$3,$4,$5,$6)", pid, blob, packID, startPos, n, int64(crc))
	c.rows("update packs set bytes=bytes+$2 where id=$1", packID, need)
	return true
}

func (c *request) packSmall(pid, blob string, f *os.File, n int64, sum string) bool {
	if n < 0 || n > 16<<20 {
		return false
	}
	p := c.one("select driver,status from pools where id=$1", pid)
	if p == nil || p.s("driver") != "local" || p.s("status") != "active" {
		return false
	}
	c.checkPool(pid, true)
	limit := c.settings("storage").n("packMiB")
	if limit <= 0 {
		limit = 4
	}
	if n > limit<<20 {
		return false
	}
	_, e := f.Seek(0, io.SeekStart)
	must(e)
	data := make([]byte, n)
	_, e = io.ReadFull(f, data)
	must(e)
	if fmt.Sprintf("%x", sha256.Sum256(data)) != sum {
		fail(500, "corrupt", "文件内容校验失败")
	}
	return c.packBytes(pid, blob, data, sum)
}

func (d *db) cleanStaging() {
	for _, m := range d.rows("select s.pool,s.blob from packed_staging s join pools p on p.id=s.pool where p.status='active' limit 100") {
		pid, blob := m.s("pool"), m.s("blob")
		if !d.poolWritableHealthy(pid) {
			continue
		}
		if d.one("select blob from pack_entries where pool=$1 and blob=$2", pid, blob) == nil &&
			d.one("select id from blobs where pool=$1 and id=$2", pid, blob) != nil {
			continue
		}
		if err := bulk.Remove(pid + "/" + blob); err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		d.rows("delete from packed_staging where pool=$1 and blob=$2", pid, blob)
	}
}

type blobReader interface {
	io.ReadCloser
	io.Seeker
	io.ReaderAt
	Size() int64
}

type fileBlob struct {
	*os.File
	size int64
	pool string
}

func (b *fileBlob) Size() int64 { return b.size }

type packBlob struct {
	*bytes.Reader
}

func (b *packBlob) Close() error { return nil }

func (d *db) openFromPool(pid, blob, expectedHash string, expectedSize int64, verifyFull bool) blobReader {
	d.checkPool(pid, false)
	pe := d.one("select pe.pack,pe.start_pos,pe.length,pe.crc,p.bytes,b.hash from pack_entries pe join packs p on p.id=pe.pack join blobs b on b.id=pe.blob where pe.pool=$1 and pe.blob=$2", pid, blob)
	if pe != nil {
		if expectedHash != "" && pe.s("hash") != "" && expectedHash != pe.s("hash") {
			log.Printf("ALARM pack hash mismatch pool=%s pack=%s blob=%s", pid, pe.s("pack"), blob)
			fail(500, "corrupt", "文件内容校验失败")
		}
		hash := fallback(expectedHash, pe.s("hash"))
		start, length := pe.n("start_pos"), pe.n("length")
		if expectedSize >= 0 && length != expectedSize {
			log.Printf("ALARM pack size mismatch pool=%s pack=%s blob=%s", pid, pe.s("pack"), blob)
			fail(500, "corrupt", "文件内容校验失败")
		}
		if start < 0 || length < 0 || start+packHeaderSize+length > pe.n("bytes") {
			log.Printf("ALARM pack bounds mismatch pool=%s pack=%s blob=%s", pid, pe.s("pack"), blob)
			fail(500, "corrupt", "文件内容校验失败")
		}
		pf, err := bulk.Open(pid + "/packs/" + pe.s("pack"))
		if err != nil {
			log.Printf("ALARM pack open error pool=%s pack=%s blob=%s: %v", pid, pe.s("pack"), blob, err)
			fail(503, "storage", "资源不可用")
		}
		defer pf.Close()
		rec := make([]byte, packHeaderSize+length)
		if _, err := pf.ReadAt(rec, start); err != nil {
			log.Printf("ALARM pack read error pool=%s pack=%s blob=%s: %v", pid, pe.s("pack"), blob, err)
			fail(500, "corrupt", "文件内容校验失败")
		}
		hdr, payload := rec[:packHeaderSize], rec[packHeaderSize:]
		crc := uint32(pe.n("crc"))
		if !verifyPackHeader(hdr, blob, length, crc, hash) ||
			crc32.Checksum(payload, castagnoli) != crc ||
			fmt.Sprintf("%x", sha256.Sum256(payload)) != hash {
			log.Printf("ALARM pack integrity failure pool=%s pack=%s blob=%s", pid, pe.s("pack"), blob)
			fail(500, "corrupt", "文件内容校验失败")
		}
		return &packBlob{bytes.NewReader(payload)}
	}
	src, e := bulk.Open(pid + "/" + blob)
	if os.IsNotExist(e) {
		d.fetch(pid, blob)
		src, e = bulk.Open(pid + "/" + blob)
	}
	must(e)
	st, e := src.Stat()
	if e != nil || !st.Mode().IsRegular() {
		src.Close()
		if e != nil {
			must(e)
		}
		fail(500, "corrupt", "文件内容校验失败")
	}
	if expectedSize >= 0 && st.Size() != expectedSize {
		src.Close()
		fail(500, "corrupt", "文件内容校验失败")
	}
	if verifyFull {
		if expectedHash == "" || expectedSize < 0 {
			src.Close()
			fail(500, "corrupt", "副本校验失败")
		}
		h := sha256.New()
		n, herr := io.Copy(h, io.LimitReader(src, expectedSize+1))
		if herr != nil || n != expectedSize || fmt.Sprintf("%x", h.Sum(nil)) != expectedHash {
			src.Close()
			log.Printf("ALARM replica integrity failure pool=%s blob=%s", pid, blob)
			fail(500, "corrupt", "副本校验失败")
		}
		if _, serr := src.Seek(0, io.SeekStart); serr != nil {
			src.Close()
			must(serr)
		}
	}
	return &fileBlob{File: src, size: st.Size(), pool: pid}
}

func (d *db) tryOpenFromPool(pid, blob, expectedHash string, expectedSize int64, verifyFull bool) (r blobReader, caught any) {
	defer func() {
		if x := recover(); x != nil {
			caught = x
		}
	}()
	return d.openFromPool(pid, blob, expectedHash, expectedSize, verifyFull), nil
}

func (d *db) replicaAuthorized(pid, driver string) bool {
	if driver == "local" {
		return true
	}
	prof, ok := d.tryRemote(pid)
	if !ok {
		return false
	}
	if prof.Driver == "smb" || prof.Driver == "nfs" {
		mfs, err := statPoolFS(prof.Mount)
		if err != nil || !mountMagicOK(prof.Driver, mfs.fsType) {
			return false
		}
	}
	return true
}

func (d *db) open(f M) blobReader {
	d.checkPool("default", false)
	pid, blob, hash := f.s("pool"), f.s("blob"), f.s("hash")
	hasSize := f.has("size") && f["size"] != nil && f.s("size") != ""
	expectedSize := int64(-1)
	if hasSize {
		expectedSize = f.n("size")
		if expectedSize < 0 {
			fail(500, "corrupt", "文件内容校验失败")
		}
	}
	if hash == "" || !hasSize {
		if b := d.one("select hash,size from blobs where id=$1", blob); b != nil {
			if hash == "" {
				hash = b.s("hash")
			}
			if !hasSize && b["size"] != nil {
				expectedSize = b.n("size")
				hasSize = true
			}
		}
	}
	r, err := d.tryOpenFromPool(pid, blob, hash, expectedSize, false)
	if err == nil {
		return r
	}
	// Non-default pools may fail over to an authorized, healthy, verified replica without mutating blobs.pool.
	if pid != "default" && hash != "" && hasSize && expectedSize >= 0 {
		if p, ok := err.(problem); ok && (p.status == 503 || p.status == 404 || (p.status == 500 && p.code == "corrupt")) {
			reps := d.rows(`select r.pool,p.driver from replicas r join pools p on p.id=r.pool
				where r.blob=$1 and r.pool<>$2 and p.status in ('active','readonly')
				and (
					r.keep_until is null
					or r.keep_until>now()
					or exists(
						select 1 from blobs b join pools bp on bp.id=b.pool
						where b.id=r.blob and bp.driver<>'local'
						and not exists(select 1 from transfers t where t.pool=b.pool and t.object=b.id and t.status='done')
					)
				)
				and not exists(select 1 from remote_health h where h.endpoint=p.endpoint_id and h.halted)
				and (p.driver<>'node' or exists(select 1 from node_enrollments ne where ne.profile=p.profile and ne.status='approved' and encode(sha256(convert_to(ne.endpoint,'UTF8')),'hex')=p.endpoint_id))
				order by case when p.driver='local' then 0 else 1 end,r.pool`, blob, pid)
			for _, rep := range reps {
				rpid, drv := rep.s("pool"), rep.s("driver")
				if !d.replicaAuthorized(rpid, drv) {
					continue
				}
				if alt, aerr := d.tryOpenFromPool(rpid, blob, hash, expectedSize, true); aerr == nil {
					return alt
				}
			}
		}
	}
	panic(err)
}

func (d *db) materialize(f M) (string, func()) {
	blob := f.s("blob")
	src := d.open(f)
	if fb, ok := src.(*fileBlob); ok {
		p := filepath.Join(bulk.Name(), fb.pool, blob)
		src.Close()
		return p, func() {}
	}
	defer src.Close()
	d.checkPool("default", true)
	dir := ensureDefaultDerivativesDir()
	lim := effectiveMediaCacheLimits(d.settings("media"))
	used := measureActiveTempBytes(dir)
	if lim.tmp <= 0 || used >= lim.tmp {
		failTempLimit(lim.tmp)
	}
	avail := lim.tmp - used
	if sz := src.Size(); sz > avail {
		failTempLimit(lim.tmp)
	}
	tmp, err := os.CreateTemp(dir, ".src-*")
	must(err)
	tmpPath := tmp.Name()
	n, budgetHit, copyErr := copyWithinTempBudget(tmp, src, dir, lim.tmp, avail)
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(tmpPath)
		if copyErr != nil {
			must(copyErr)
		}
		must(closeErr)
	}
	if budgetHit || n > avail || measureActiveTempBytes(dir) > lim.tmp {
		os.Remove(tmpPath)
		failTempLimit(lim.tmp)
	}
	return tmpPath, func() { os.Remove(tmpPath) }
}

func (d *db) verifyBlobSource(pid, driver, blob, hash string, size int64) (ok bool, source string) {
	defer func() {
		if recover() != nil {
			ok, source = false, ""
		}
	}()
	d.checkPool(pid, false)
	if pe := d.one("select pe.pack from pack_entries pe where pe.pool=$1 and pe.blob=$2", pid, blob); pe != nil {
		src := d.openFromPool(pid, blob, hash, size, false)
		defer src.Close()
		h := sha256.New()
		n, err := io.Copy(h, src)
		if err == nil && n == size && fmt.Sprintf("%x", h.Sum(nil)) == hash {
			return true, "local"
		}
		return false, ""
	}
	src, e := bulk.Open(pid + "/" + blob)
	if e == nil {
		defer src.Close()
		st, serr := src.Stat()
		if serr != nil || !st.Mode().IsRegular() || st.Size() != size {
			return false, ""
		}
		h := sha256.New()
		n, err := io.Copy(h, src)
		if err != nil || n != size || fmt.Sprintf("%x", h.Sum(nil)) != hash {
			return false, ""
		}
		if driver == "" {
			if p := d.one("select driver from pools where id=$1", pid); p != nil {
				driver = p.s("driver")
			}
		}
		if driver == "" || driver == "local" {
			return true, "local"
		}
		if t := d.one("select status from transfers where pool=$1 and object=$2", pid, blob); t != nil && t.s("status") == "done" {
			return true, "local_cache_synced"
		}
		return true, "local_cache_pending"
	}
	if !os.IsNotExist(e) {
		return false, ""
	}
	p, remote := d.remote(pid)
	if !remote {
		return false, ""
	}
	t := d.one("select remote_name from transfers where pool=$1 and object=$2 and status='done'", pid, blob)
	if t == nil {
		return false, ""
	}
	d.marker(p, pid)
	p.read(t.s("remote_name"), size, hash, io.Discard)
	return true, "remote_readback"
}

func (d *db) verifyBlob(pid, blob, hash string, size int64) bool {
	ok, _ := d.verifyBlobSource(pid, "", blob, hash, size)
	return ok
}

type batchResult struct {
	val M
	err any
}

type batchItem struct {
	req      *request
	parentId string
	filename string
	conflict string
	data     []byte
	done     chan batchResult
}

type smallBatchGroup struct {
	mu       sync.Mutex
	buffered int64
	in       chan *batchItem
	once     sync.Once
}

var smallBatcher smallBatchGroup

func (g *smallBatchGroup) start() {
	g.once.Do(func() {
		g.in = make(chan *batchItem, 128)
		go g.loop()
	})
}

func (g *smallBatchGroup) acquire(cost int64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.buffered+cost > batchMaxBuffer {
		return false
	}
	g.buffered += cost
	return true
}

func (g *smallBatchGroup) release(cost int64) {
	g.mu.Lock()
	g.buffered -= cost
	g.mu.Unlock()
}

func (g *smallBatchGroup) loop() {
	for first := range g.in {
		batch := []*batchItem{first}
		total := int64(len(first.data))
		timer := time.NewTimer(batchFlushWindow)
		for len(batch) < batchMaxItems && total < batchFlushBytes {
			select {
			case next := <-g.in:
				if len(batch) > 0 && total+int64(len(next.data)) > batchFlushBytes && total > 0 {
					timer.Stop()
					flushBatch(batch)
					batch = []*batchItem{next}
					total = int64(len(next.data))
					timer.Reset(batchFlushWindow)
					continue
				}
				batch = append(batch, next)
				total += int64(len(next.data))
			case <-timer.C:
				goto flush
			}
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	flush:
		flushBatch(batch)
	}
}

func flushBatch(items []*batchItem) {
	results := make([]batchResult, len(items))
	packs := map[string]*os.File{}
	var rollbacks []func()
	closePacks := func() {
		for k, pf := range packs {
			pf.Close()
			delete(packs, k)
		}
	}
	defer closePacks()
	failAll := func(x any) {
		for _, fn := range rollbacks {
			fn()
		}
		for i := range items {
			if results[i].err == nil {
				results[i] = batchResult{err: x}
			}
		}
	}
	func() {
		defer func() {
			if x := recover(); x != nil {
				failAll(x)
			}
		}()
		d := connect()
		defer d.close()
		d.rows("BEGIN")
		d.rows("select pg_advisory_xact_lock(915277)")
		for i, it := range items {
			sp := fmt.Sprintf("sp_%d", i)
			nLen := len(d.pendingNotifs)
			chLen := len(d.pendingChanges)
			d.rows("savepoint " + sp)
			var val M
			var itemErr any
			func() {
				defer func() {
					if x := recover(); x != nil {
						itemErr = x
					}
				}()
				val = it.req.processBatchedItem(d, packs, it)
			}()
			if itemErr != nil {
				for _, fn := range it.req.rollback {
					fn()
				}
				it.req.rollback = nil
				d.pendingNotifs = d.pendingNotifs[:nLen]
				d.pendingChanges = d.pendingChanges[:chLen]
				d.rows("rollback to savepoint " + sp)
				results[i] = batchResult{err: itemErr}
			} else {
				d.rows("release savepoint " + sp)
				rollbacks = append(rollbacks, it.req.rollback...)
				it.req.rollback = nil
				results[i] = batchResult{val: val}
			}
		}
		for _, pf := range packs {
			must(syscall.Fdatasync(int(pf.Fd())))
		}
		closePacks()
		rollbacks = nil
		d.rows("COMMIT")
		d.flushNotifications()
	}()
	for i, it := range items {
		it.done <- results[i]
	}
}

func (c *request) processBatchedItem(d *db, packs map[string]*os.File, it *batchItem) M {
	c.db = d
	c.packs = packs
	c.uid, c.sid, c.role = "", "", ""
	c.session()
	if c.uid == "" {
		fail(401, "unauthorized", "请先登录")
	}
	if c.isTotpSetupRestricted() {
		failTotpSetupRequired()
	}
	checkConflictMode(it.conflict)
	name := nameOK(it.filename)
	dest := c.folder(it.parentId)
	writable(dest)
	owner := dest.s("ownerId")
	n := int64(len(it.data))
	c.quota(owner, n)
	pid := c.choose(owner, n)
	c.checkPool(pid, true)
	var file string
	for i := 1; ; i++ {
		x := c.one("select id,kind from files where owner=$1 and coalesce(parent,'')=$2 and lower(name)=lower($3) and deleted is null", owner, it.parentId, name)
		if x == nil {
			file = c.newNode(owner, it.parentId, name, "file")
			break
		}
		if it.conflict == "rename" {
			name = rename(it.filename, i)
			continue
		}
		if it.conflict != "overwrite" || x.s("kind") != "file" {
			conflict()
		}
		file = x.s("id")
		c.change(owner, file, "overwrite")
		break
	}
	blob := id()
	sum := fmt.Sprintf("%x", sha256.Sum256(it.data))
	c.rows("insert into blobs values($1,$2,$3,$4)", blob, pid, n, sum)
	if !c.packBytes(pid, blob, it.data, sum) {
		loc := pid + "/" + blob
		f, err := bulk.OpenFile(loc, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		must(err)
		c.rollback = append(c.rollback, func() { bulk.Remove(loc) })
		if n > 0 {
			nw, werr := f.Write(it.data)
			if werr == nil && int64(nw) != n {
				werr = io.ErrShortWrite
			}
			if werr != nil {
				f.Close()
				must(werr)
			}
		}
		if err := syscall.Fdatasync(int(f.Fd())); err != nil {
			f.Close()
			must(err)
		}
		must(f.Close())
		syncPool(pid)
	}
	verID := c.version(file, blob)
	c.enqueueMediaProbe(file, verID, name, n)
	c.quota(owner, 0)
	return clean(c.node(file, false))
}

func (c *request) batchUpload() bool {
	if c.method != "POST" || c.path != "/files" || !strings.HasPrefix(c.r.Header.Get("Content-Type"), "multipart/form-data") {
		return false
	}
	if c.r.ContentLength <= 0 || c.r.ContentLength > 16<<20 {
		return false
	}
	if c.cookie("drive") == "" {
		fail(401, "unauthorized", "请先登录")
	}
	reader, e := c.r.MultipartReader()
	if e != nil {
		bad()
	}
	p, e := reader.NextPart()
	if e != nil || p.FormName() != "parentId" {
		bad()
	}
	b, e := io.ReadAll(io.LimitReader(p, 129))
	if e != nil || len(b) > 128 {
		bad()
	}
	p, e = reader.NextPart()
	if e != nil || p.FormName() != "file" {
		bad()
	}
	_, params, e := mime.ParseMediaType(p.Header.Get("Content-Disposition"))
	if e != nil {
		bad()
	}
	data, e := io.ReadAll(io.LimitReader(p, (16<<20)+1))
	if e != nil || len(data) > 16<<20 {
		bad()
	}
	cost := int64(len(data)) + batchOverhead
	smallBatcher.start()
	if !smallBatcher.acquire(cost) {
		fail(503, "busy", "上传缓冲已满，请稍后再试")
	}
	defer smallBatcher.release(cost)
	item := &batchItem{
		req:      c,
		parentId: string(b),
		filename: params["filename"],
		conflict: c.q("conflict"),
		data:     data,
		done:     make(chan batchResult, 1),
	}
	smallBatcher.in <- item
	res := <-item.done
	if res.err != nil {
		panic(res.err)
	}
	c.w.WriteHeader(c.status)
	json.NewEncoder(c.w).Encode(res.val)
	return true
}
