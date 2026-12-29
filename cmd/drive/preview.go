// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxThumbWidth       = 8000
	maxThumbHeight      = 8000
	maxThumbPixels      = 24000000
	maxThumbSourceBytes = 32 << 20
	maxThumbFFmpegOut   = 2 << 20
	thumbMaxSide        = 320
)

var (
	thumbSlots            = make(chan struct{}, 2)
	errThumbFFmpegMissing = errors.New("ffmpeg unavailable")
	thumbFFmpeg           = runThumbnailFFmpeg

	defaultBundleMaxFiles   int64 = 100000
	defaultBundleMaxBytes   int64 = 50 * 1000 * 1000 * 1000
	maxSafeSettingInt       int64 = 9007199254740991
	bundleGlobalLimit             = 3
	bundlePerRequesterLimit       = 1
	bundleKeepaliveInterval       = 15 * time.Second

	bundleMu                  sync.Mutex
	bundleActive              = 0
	bundleByKey               = map[string]int{}
	bundleQueue               []*bundleWaiter
	bundleTickets             = map[string]*bundleTicket{}
	beforeBundleFileCopy      func(ctx context.Context, isPublic bool, fileID string)
	afterBundleOpenFile       func(fileID string, src blobReader) blobReader
	afterFileStreamOpen       func(fileID string, src blobReader) blobReader
	afterDerivativeStreamOpen func(mode, name string, src io.ReadSeeker) io.ReadSeeker
	onBundleScanResult        func(rootID string, res bundleScanResult)
	beforeBundleManifestQuery func(rootID string)
)

func parsePositiveSettingInt(raw any) (int64, bool) {
	if raw == nil {
		return 0, false
	}
	var n int64
	switch v := raw.(type) {
	case int:
		n = int64(v)
	case int64:
		n = v
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v < 1 || v > float64(maxSafeSettingInt) {
			return 0, false
		}
		n = int64(v)
	default:
		s := fmt.Sprint(raw)
		if _, isStr := raw.(string); isStr {
			return 0, false
		}
		if _, isBool := raw.(bool); isBool {
			return 0, false
		}
		parsed, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, false
		}
		n = parsed
	}
	if n < 1 || n > maxSafeSettingInt {
		return 0, false
	}
	return n, true
}

func effectiveBundleLimits(cfg M) (int64, int64) {
	maxF := defaultBundleMaxFiles
	maxB := defaultBundleMaxBytes
	if cfg != nil {
		if cfg.has("bundleMaxFiles") {
			if v, ok := parsePositiveSettingInt(cfg["bundleMaxFiles"]); ok {
				maxF = v
			}
		}
		if cfg.has("bundleMaxBytes") {
			if v, ok := parsePositiveSettingInt(cfg["bundleMaxBytes"]); ok {
				maxB = v
			}
		}
	}
	return maxF, maxB
}

func (d *db) bundleLimits() (int64, int64) {
	return effectiveBundleLimits(d.settings("links"))
}

func formatDecimalBytes(b int64) string {
	if b < 0 {
		return "0 B"
	}
	units := []struct {
		div  int64
		name string
	}{
		{1000 * 1000 * 1000 * 1000, "TB"},
		{1000 * 1000 * 1000, "GB"},
		{1000 * 1000, "MB"},
		{1000, "KB"},
	}
	for _, u := range units {
		if b >= u.div {
			if b%u.div == 0 {
				return fmt.Sprintf("%d %s", b/u.div, u.name)
			}
			s := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", float64(b)/float64(u.div)), "0"), ".")
			return s + " " + u.name
		}
	}
	return fmt.Sprintf("%d B", b)
}

type bundleScanResult struct {
	fileCount      int64
	totalBytes     int64
	visitedFolders int64
	visitedRows    int64
	exceeded       string // "" | "files" | "bytes"
	stoppedEarly   bool
}

func (c *request) scanBundleLimits(rootID string, maxFiles, maxBytes int64) bundleScanResult {
	var res bundleScanResult
	pending := []string{rootID}
	seen := map[string]struct{}{rootID: {}}
	for len(pending) > 0 {
		if c.r != nil && c.r.Context().Err() != nil {
			fail(499, "cancelled", "请求已取消")
		}
		cur := pending[0]
		pending = pending[1:]
		res.visitedFolders++
		afterID := ""
		for {
			if c.r != nil && c.r.Context().Err() != nil {
				fail(499, "cancelled", "请求已取消")
			}
			remFiles := maxFiles - res.fileCount + 1
			if remFiles < 1 {
				remFiles = 1
			}
			pageLimit := remFiles
			if pageLimit > 512 {
				pageLimit = 512
			}
			children := c.rows(`select f.id, f.kind, coalesce(b.size, 0) size
				from files f
				left join lateral (select blob from versions where file=f.id order by seq desc limit 1) v on f.kind='file'
				left join blobs b on b.id=v.blob
				where f.parent=$1 and f.deleted is null and ($2='' or f.id>$2)
				order by f.id asc
				limit $3`, cur, afterID, pageLimit)
			if len(children) == 0 {
				break
			}
			for i, ch := range children {
				res.visitedRows++
				cid := ch.s("id")
				afterID = cid
				if ch.s("kind") == "folder" {
					if _, dup := seen[cid]; !dup {
						seen[cid] = struct{}{}
						pending = append(pending, cid)
					}
					continue
				}
				if _, dup := seen[cid]; dup {
					continue
				}
				seen[cid] = struct{}{}
				res.fileCount++
				res.totalBytes += ch.n("size")
				if res.fileCount > maxFiles {
					res.exceeded = "files"
					res.stoppedEarly = i+1 < len(children) || int64(len(children)) == pageLimit || len(pending) > 0
					if onBundleScanResult != nil {
						onBundleScanResult(rootID, res)
					}
					return res
				}
				if res.totalBytes > maxBytes {
					res.exceeded = "bytes"
					res.stoppedEarly = i+1 < len(children) || int64(len(children)) == pageLimit || len(pending) > 0
					if onBundleScanResult != nil {
						onBundleScanResult(rootID, res)
					}
					return res
				}
			}
			if int64(len(children)) < pageLimit {
				break
			}
		}
	}
	if onBundleScanResult != nil {
		onBundleScanResult(rootID, res)
	}
	return res
}

func (c *request) scanBundleLimitsMulti(roots []M, maxFiles, maxBytes int64) bundleScanResult {
	var res bundleScanResult
	pending := make([]string, 0, len(roots))
	seen := make(map[string]struct{}, len(roots))
	for i, r := range roots {
		if c.r != nil && c.r.Context().Err() != nil {
			fail(499, "cancelled", "请求已取消")
		}
		rid := r.s("id")
		if _, dup := seen[rid]; dup {
			continue
		}
		seen[rid] = struct{}{}
		if r.s("kind") == "folder" {
			pending = append(pending, rid)
			continue
		}
		res.visitedRows++
		res.fileCount++
		res.totalBytes += r.n("size")
		if res.fileCount > maxFiles {
			res.exceeded = "files"
			res.stoppedEarly = i+1 < len(roots) || len(pending) > 0
			return res
		}
		if res.totalBytes > maxBytes {
			res.exceeded = "bytes"
			res.stoppedEarly = i+1 < len(roots) || len(pending) > 0
			return res
		}
	}
	for len(pending) > 0 {
		if c.r != nil && c.r.Context().Err() != nil {
			fail(499, "cancelled", "请求已取消")
		}
		cur := pending[0]
		pending = pending[1:]
		res.visitedFolders++
		afterID := ""
		for {
			if c.r != nil && c.r.Context().Err() != nil {
				fail(499, "cancelled", "请求已取消")
			}
			remFiles := maxFiles - res.fileCount + 1
			if remFiles < 1 {
				remFiles = 1
			}
			pageLimit := remFiles
			if pageLimit > 512 {
				pageLimit = 512
			}
			children := c.rows(`select f.id, f.kind, coalesce(b.size, 0) size
				from files f
				left join lateral (select blob from versions where file=f.id order by seq desc limit 1) v on f.kind='file'
				left join blobs b on b.id=v.blob
				where f.parent=$1 and f.deleted is null and ($2='' or f.id>$2)
				order by f.id asc
				limit $3`, cur, afterID, pageLimit)
			if len(children) == 0 {
				break
			}
			for i, ch := range children {
				res.visitedRows++
				cid := ch.s("id")
				afterID = cid
				if ch.s("kind") == "folder" {
					if _, dup := seen[cid]; !dup {
						seen[cid] = struct{}{}
						pending = append(pending, cid)
					}
					continue
				}
				if _, dup := seen[cid]; dup {
					continue
				}
				seen[cid] = struct{}{}
				res.fileCount++
				res.totalBytes += ch.n("size")
				if res.fileCount > maxFiles {
					res.exceeded = "files"
					res.stoppedEarly = i+1 < len(children) || int64(len(children)) == pageLimit || len(pending) > 0
					return res
				}
				if res.totalBytes > maxBytes {
					res.exceeded = "bytes"
					res.stoppedEarly = i+1 < len(children) || int64(len(children)) == pageLimit || len(pending) > 0
					return res
				}
			}
			if int64(len(children)) < pageLimit {
				break
			}
		}
	}
	return res
}

func failBundleTooLarge(fc, tb, maxFiles, maxBytes int64, exceeded string, stoppedEarly bool) {
	if exceeded == "" {
		if fc > maxFiles {
			exceeded = "files"
		} else if tb > maxBytes {
			exceeded = "bytes"
		}
	}
	var detail string
	if stoppedEarly {
		detail = fmt.Sprintf("已遍历至少 %d 个文件、%s 即超限并停止", fc, formatDecimalBytes(tb))
	} else {
		detail = fmt.Sprintf("本次含 %d 个文件、%s", fc, formatDecimalBytes(tb))
	}
	failExtra(413, "too_large",
		fmt.Sprintf("打包下载超出当前单次上限（最多 %d 个文件且总大小不超过 %s；%s），请分批下载",
			maxFiles, formatDecimalBytes(maxBytes), detail),
		M{
			"maxFiles":      maxFiles,
			"maxBytes":      maxBytes,
			"fileCount":     fc,
			"totalBytes":    tb,
			"limitExceeded": exceeded,
			"stoppedEarly":  stoppedEarly,
		})
}

type bundleQueuePos struct {
	Position     int    `json:"position"`
	QueueLength  int    `json:"queueLength"`
	ActiveGlobal int    `json:"activeGlobal"`
	MaxGlobal    int    `json:"maxGlobal"`
	PerUserLimit int    `json:"perUserLimit"`
	Reason       string `json:"reason"`
}

type bundleWaiter struct {
	key        string
	promoted   chan func()
	posCh      chan bundleQueuePos
	lastPos    int
	lastLen    int
	lastReason string
	removed    bool
}

type bundleTicket struct {
	id          string
	isPublic    bool
	isMulti     bool
	reqKey      string
	fileID      string
	fileIDs     []string
	tokenDigest string
	cookieHash  string
	targetParam string
	visitorKey  string
	release     func()
	claimed     chan struct{}
}

type bundlePreflightInfo struct {
	isFolder    bool
	isPublic    bool
	isMulti     bool
	reqKey      string
	fileID      string
	fileIDs     []string
	folderName  string
	fileCount   int64
	totalBytes  int64
	maxFiles    int64
	maxBytes    int64
	tokenDigest string
	cookieHash  string
	targetParam string
	visitorKey  string
}

func makeBundleReleaseLocked(key string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			bundleMu.Lock()
			if bundleActive > 0 {
				bundleActive--
			}
			if bundleByKey[key] <= 1 {
				delete(bundleByKey, key)
			} else {
				bundleByKey[key]--
			}
			promoteBundleWaitersLocked()
			notifyBundlePositionsLocked()
			bundleMu.Unlock()
		})
	}
}

func promoteBundleWaitersLocked() {
	if len(bundleQueue) == 0 {
		return
	}
	kept := bundleQueue[:0]
	for _, w := range bundleQueue {
		if w.removed {
			continue
		}
		if bundleActive < bundleGlobalLimit && bundleByKey[w.key] < bundlePerRequesterLimit {
			bundleActive++
			bundleByKey[w.key]++
			w.removed = true
			w.promoted <- makeBundleReleaseLocked(w.key)
			continue
		}
		kept = append(kept, w)
	}
	for i := len(kept); i < len(bundleQueue); i++ {
		bundleQueue[i] = nil
	}
	bundleQueue = kept
}

func notifyBundlePositionsLocked() {
	qLen := len(bundleQueue)
	for i, w := range bundleQueue {
		if w.removed {
			continue
		}
		reason := "global"
		if bundleByKey[w.key] >= bundlePerRequesterLimit {
			reason = "requester"
		}
		pos := i + 1
		if pos == w.lastPos && qLen == w.lastLen && reason == w.lastReason {
			continue
		}
		w.lastPos, w.lastLen, w.lastReason = pos, qLen, reason
		upd := bundleQueuePos{
			Position:     pos,
			QueueLength:  qLen,
			ActiveGlobal: bundleActive,
			MaxGlobal:    bundleGlobalLimit,
			PerUserLimit: bundlePerRequesterLimit,
			Reason:       reason,
		}
		select {
		case <-w.posCh:
		default:
		}
		w.posCh <- upd
	}
}

// bundleEnqueue implements LNK-09 / LNK-09.3 FIFO queueing (1 per user/visitor, 3 global)
// with zero arbitrary timeouts and non-blocking position updates.
func bundleEnqueue(key string) (func(), *bundleWaiter, bundleQueuePos) {
	bundleMu.Lock()
	defer bundleMu.Unlock()
	if bundleActive < bundleGlobalLimit && bundleByKey[key] < bundlePerRequesterLimit {
		bundleActive++
		bundleByKey[key]++
		return makeBundleReleaseLocked(key), nil, bundleQueuePos{
			Position:     0,
			QueueLength:  len(bundleQueue),
			ActiveGlobal: bundleActive,
			MaxGlobal:    bundleGlobalLimit,
			PerUserLimit: bundlePerRequesterLimit,
		}
	}
	reason := "global"
	if bundleByKey[key] >= bundlePerRequesterLimit {
		reason = "requester"
	}
	w := &bundleWaiter{
		key:        key,
		promoted:   make(chan func(), 1),
		posCh:      make(chan bundleQueuePos, 1),
		lastPos:    len(bundleQueue) + 1,
		lastLen:    len(bundleQueue) + 1,
		lastReason: reason,
	}
	bundleQueue = append(bundleQueue, w)
	pos := bundleQueuePos{
		Position:     w.lastPos,
		QueueLength:  w.lastLen,
		ActiveGlobal: bundleActive,
		MaxGlobal:    bundleGlobalLimit,
		PerUserLimit: bundlePerRequesterLimit,
		Reason:       reason,
	}
	notifyBundlePositionsLocked()
	return nil, w, pos
}

func bundleCancelWaiter(w *bundleWaiter) {
	var promotedRelease func()
	bundleMu.Lock()
	if !w.removed {
		w.removed = true
		kept := bundleQueue[:0]
		for _, item := range bundleQueue {
			if item != w && !item.removed {
				kept = append(kept, item)
			}
		}
		for i := len(kept); i < len(bundleQueue); i++ {
			bundleQueue[i] = nil
		}
		bundleQueue = kept
		notifyBundlePositionsLocked()
	} else {
		select {
		case promotedRelease = <-w.promoted:
		default:
		}
	}
	bundleMu.Unlock()
	if promotedRelease != nil {
		promotedRelease()
	}
}

func bundleAcquireWait(ctx context.Context, key string) (func(), error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	release, w, _ := bundleEnqueue(key)
	if release != nil {
		return release, nil
	}
	select {
	case rel := <-w.promoted:
		if ctx.Err() != nil {
			rel()
			return nil, ctx.Err()
		}
		return rel, nil
	case <-ctx.Done():
		bundleCancelWaiter(w)
		return nil, ctx.Err()
	}
}

func tryAcquireBundleSlot(key string) (func(), bool) {
	bundleMu.Lock()
	if bundleActive >= bundleGlobalLimit || bundleByKey[key] >= bundlePerRequesterLimit {
		bundleMu.Unlock()
		return nil, false
	}
	bundleActive++
	bundleByKey[key]++
	rel := makeBundleReleaseLocked(key)
	bundleMu.Unlock()
	return rel, true
}

func bundleIssueTicket(pf bundlePreflightInfo, release func()) *bundleTicket {
	var copiedIDs []string
	if len(pf.fileIDs) > 0 {
		copiedIDs = append([]string(nil), pf.fileIDs...)
	}
	tk := &bundleTicket{
		id:          id(),
		isPublic:    pf.isPublic,
		isMulti:     pf.isMulti,
		reqKey:      pf.reqKey,
		fileID:      pf.fileID,
		fileIDs:     copiedIDs,
		tokenDigest: pf.tokenDigest,
		cookieHash:  pf.cookieHash,
		targetParam: pf.targetParam,
		visitorKey:  pf.visitorKey,
		release:     release,
		claimed:     make(chan struct{}),
	}
	bundleMu.Lock()
	bundleTickets[tk.id] = tk
	bundleMu.Unlock()
	return tk
}

func bundleClaimTicket(ticketID string, isPublic bool, fileID, tokenDigest, cookieHash, targetParam, visitorKey string) (func(), bool) {
	bundleMu.Lock()
	tk := bundleTickets[ticketID]
	if tk == nil || tk.isPublic != isPublic || tk.isMulti {
		bundleMu.Unlock()
		return nil, false
	}
	matched := false
	if isPublic {
		matched = tk.tokenDigest == tokenDigest && tk.targetParam == targetParam && tk.visitorKey == visitorKey
	} else {
		matched = tk.fileID == fileID && tk.cookieHash != "" && tk.cookieHash == cookieHash
	}
	if !matched {
		bundleMu.Unlock()
		return nil, false
	}
	delete(bundleTickets, ticketID)
	close(tk.claimed)
	rel := tk.release
	bundleMu.Unlock()
	return rel, true
}

func bundleClaimMultiTicket(ticketID, cookieHash string) (func(), []string, bool) {
	bundleMu.Lock()
	tk := bundleTickets[ticketID]
	if tk == nil || !tk.isMulti || tk.isPublic || tk.cookieHash == "" || tk.cookieHash != cookieHash || len(tk.fileIDs) == 0 {
		bundleMu.Unlock()
		return nil, nil, false
	}
	delete(bundleTickets, ticketID)
	close(tk.claimed)
	rel := tk.release
	ids := append([]string(nil), tk.fileIDs...)
	bundleMu.Unlock()
	return rel, ids, true
}

func bundleRevokeTicket(ticketID string) {
	var rel func()
	bundleMu.Lock()
	if tk := bundleTickets[ticketID]; tk != nil {
		delete(bundleTickets, ticketID)
		rel = tk.release
	}
	bundleMu.Unlock()
	if rel != nil {
		rel()
	}
}

func writeBundleSSE(w http.ResponseWriter, flusher http.Flusher, event string, payload any) bool {
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, jsonStr(payload)); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func (c *request) withReadTx(fn func()) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		fail(503, "busy", "请稍后再试")
	}
	d := connect()
	prev := c.db
	c.db = d
	defer func() {
		c.db = prev
		d.close()
	}()
	d.rows("BEGIN ISOLATION LEVEL REPEATABLE READ, READ ONLY")
	fn()
	d.rows("COMMIT")
}

// runBundlePreflight performs a strictly read-only check (zero DB writes, zero row locks,
// zero downloads/visits billing) to validate auth/link/folder/limits before entering the bundle queue.
func (c *request) runBundlePreflight(p []string) bundlePreflightInfo {
	var info bundlePreflightInfo
	c.withReadTx(func() {
		if p[0] == "files" {
			rawCookie := c.cookie("drive")
			if rawCookie == "" {
				fail(401, "unauthorized", "请先登录")
			}
			ch := digest(rawCookie)
			sess := c.one("select s.uid,s.id,u.role from sessions s join users u on s.uid=u.id where u.status='active' and s.digest=$1 and s.expires>now() and (u.role='user' or s.seen>now()-make_interval(mins=> (select (vals->>'adminIdle')::int from settings where section='auth')))", ch)
			if sess == nil {
				fail(401, "unauthorized", "请先登录")
			}
			if c.db.isSessionTotpSetupRestricted(sess.s("id"), sess.s("uid"), sess.s("role")) {
				failTotpSetupRequired()
			}
			uid := sess.s("uid")
			f := require(c.one(visible+" and deleted is null and t.id=$2", uid, p[1]))
			if f.s("kind") != "folder" {
				return
			}
			c.checkPool("default", false)
			maxF, maxB := c.bundleLimits()
			scan := c.scanBundleLimits(f.s("id"), maxF, maxB)
			if scan.exceeded != "" {
				failBundleTooLarge(scan.fileCount, scan.totalBytes, maxF, maxB, scan.exceeded, scan.stoppedEarly)
			}
			c.db.checkBundleSubtreeAvailable([]string{f.s("id")})
			info = bundlePreflightInfo{
				isFolder:   true,
				isPublic:   false,
				reqKey:     "user:" + uid,
				fileID:     f.s("id"),
				folderName: f.s("name"),
				fileCount:  scan.fileCount,
				totalBytes: scan.totalBytes,
				maxFiles:   maxF,
				maxBytes:   maxB,
				cookieHash: ch,
			}
			return
		}
		tokHash := digest(p[1])
		l := require(c.one("select l.*,t.owner file_owner,t.name file_name,u.status owner_status,l.expires<=now() expired from links l join tree t on t.id=l.file join users u on u.id=t.owner where l.token=$1 and not t.trashed", tokHash))
		if l.b("expired") || l.has("revoked") || l.has("hidden_at") || l.s("owner_status") != "active" {
			fail(410, "gone", "链接已失效")
		}
		if p[0] == "d" && (!l.b("direct") || l.b("preview")) {
			deny()
		}
		if l.b("preview") {
			deny()
		}
		if l.s("password") != "" && c.one("select subject from challenges where digest=$1 and purpose='unlock' and subject=$2 and expires>now()", digest(c.cookie("link")), l.s("id")) == nil {
			c.w.Header().Set("X-Playback-Error", "password_required")
			fail(403, "password_required", "请输入分享密码")
		}
		root := l.s("file")
		targetParam := fallback(c.q("fileId"), c.q("parentId"))
		target := fallback(targetParam, root)
		f := require(c.one(`select id,name,kind,coalesce(size,0) size from tree where id=$1 and $2=any(ids) and not trashed`, target, root))
		if f.s("kind") != "folder" {
			return
		}
		cfg := c.settings("links")
		c.checkPublicReferer(cfg)
		if capLim := l.n("cap"); capLim > 0 && l.n("downloads") >= capLim {
			fail(410, "limit", "分享访问次数已用完")
		}
		if monthly := cfg.n("monthlyBytes"); monthly > 0 && c.ownerMonthlyTraffic(l.s("file_owner")) >= monthly {
			fail(429, "traffic", "本月分享流量已用完")
		}
		c.checkPool("default", false)
		maxF, maxB := effectiveBundleLimits(cfg)
		scan := c.scanBundleLimits(f.s("id"), maxF, maxB)
		if scan.exceeded != "" {
			failBundleTooLarge(scan.fileCount, scan.totalBytes, maxF, maxB, scan.exceeded, scan.stoppedEarly)
		}
		c.db.checkBundleSubtreeAvailable([]string{f.s("id")})
		vk := c.shareVisitorKey()
		info = bundlePreflightInfo{
			isFolder:    true,
			isPublic:    true,
			reqKey:      "link:" + l.s("id") + ":" + vk,
			fileID:      f.s("id"),
			folderName:  f.s("name"),
			fileCount:   scan.fileCount,
			totalBytes:  scan.totalBytes,
			maxFiles:    maxF,
			maxBytes:    maxB,
			tokenDigest: tokHash,
			targetParam: targetParam,
			visitorKey:  vk,
		}
	})
	return info
}

func (c *request) tryBundlePreflight(p []string) (info bundlePreflightInfo, errProb *problem, errExtra M) {
	defer func() {
		if x := recover(); x != nil {
			switch v := x.(type) {
			case problem:
				errProb = &v
			case problemDetail:
				errProb = &v.problem
				errExtra = v.extra
			default:
				p500 := problem{500, "server", "服务器错误"}
				errProb = &p500
			}
		}
	}()
	return c.runBundlePreflight(p), nil, nil
}

func parseMultiBundleIDs(raw any) []string {
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 || len(arr) > 1000 {
		bad()
	}
	seen := make(map[string]bool, len(arr))
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		s, ok := v.(string)
		if !ok || strings.TrimSpace(s) == "" {
			bad()
		}
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) == 0 || len(out) > 1000 {
		bad()
	}
	return out
}

func (c *request) resolveMultiBundleRoots(uid string, ids []string) ([]M, string) {
	rows := c.rows(`select t.id, t.owner "ownerId", t.name, t.kind, coalesce(t.size, 0) size,
		case when t.owner=$1 then 'owner' else s.permission end permission,
		coalesce(s.file, '') scope,
		array_to_json(t.ids)::text "idsJson"
		from tree t
		left join lateral (select file, permission from shares where file=any(t.ids) and uid=$1 order by permission desc, array_position(t.ids, file) limit 1) s on true
		where (t.owner=$1 or (s.file is not null and exists(select from users where id=t.owner and status='active')))
		  and not t.trashed
		  and t.id in (select jsonb_array_elements_text($2::jsonb))`, uid, jsonStr(ids))
	byID := make(map[string]M, len(rows))
	for _, r := range rows {
		byID[r.s("id")] = r
	}
	if len(byID) != len(ids) {
		missing()
	}
	ordered := make([]M, 0, len(ids))
	selectedSet := make(map[string]bool, len(ids))
	for _, fid := range ids {
		r := byID[fid]
		ordered = append(ordered, r)
		selectedSet[fid] = true
	}
	topRoots := make([]M, 0, len(ordered))
	for _, r := range ordered {
		var anc []string
		if raw := r.s("idsJson"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &anc); err != nil {
				fail(500, "server", "服务器错误")
			}
		}
		covered := false
		for _, aid := range anc {
			if aid != r.s("id") && selectedSet[aid] {
				covered = true
				break
			}
		}
		if !covered {
			topRoots = append(topRoots, r)
		}
	}
	if len(topRoots) == 0 {
		missing()
	}
	used := make(map[string]bool, len(topRoots))
	for _, r := range topRoots {
		orig := r.s("name")
		cand := orig
		if used[strings.ToLower(cand)] {
			for i := 1; ; i++ {
				cand = safeRenameNode(orig, r.s("kind"), i)
				if !used[strings.ToLower(cand)] {
					break
				}
			}
		}
		used[strings.ToLower(cand)] = true
		r["bundleEntry"] = cand
	}
	archiveName := topRoots[0].s("name") + ".zip"
	if len(topRoots) > 1 {
		archiveName = fmt.Sprintf("%s (%d).zip", topRoots[0].s("name"), len(topRoots))
	}
	return topRoots, archiveName
}

func (c *request) runMultiBundlePreflight(ids []string) bundlePreflightInfo {
	var info bundlePreflightInfo
	c.withReadTx(func() {
		rawCookie := c.cookie("drive")
		if rawCookie == "" {
			fail(401, "unauthorized", "请先登录")
		}
		ch := digest(rawCookie)
		sess := c.one("select s.uid,s.id,u.role from sessions s join users u on s.uid=u.id where u.status='active' and s.digest=$1 and s.expires>now() and (u.role='user' or s.seen>now()-make_interval(mins=> (select (vals->>'adminIdle')::int from settings where section='auth')))", ch)
		if sess == nil {
			fail(401, "unauthorized", "请先登录")
		}
		if c.db.isSessionTotpSetupRestricted(sess.s("id"), sess.s("uid"), sess.s("role")) {
			failTotpSetupRequired()
		}
		uid := sess.s("uid")
		topRoots, archiveName := c.resolveMultiBundleRoots(uid, ids)
		c.checkPool("default", false)
		maxF, maxB := c.bundleLimits()
		scan := c.scanBundleLimitsMulti(topRoots, maxF, maxB)
		if scan.exceeded != "" {
			failBundleTooLarge(scan.fileCount, scan.totalBytes, maxF, maxB, scan.exceeded, scan.stoppedEarly)
		}
		rootIDs := make([]string, 0, len(topRoots))
		for _, r := range topRoots {
			rootIDs = append(rootIDs, r.s("id"))
		}
		c.db.checkBundleSubtreeAvailable(rootIDs)
		info = bundlePreflightInfo{
			isFolder:   true,
			isPublic:   false,
			isMulti:    true,
			reqKey:     "user:" + uid,
			fileIDs:    append([]string(nil), ids...),
			folderName: archiveName,
			fileCount:  scan.fileCount,
			totalBytes: scan.totalBytes,
			maxFiles:   maxF,
			maxBytes:   maxB,
			cookieHash: ch,
		}
	})
	return info
}

func (c *request) tryMultiBundlePreflight(ids []string) (info bundlePreflightInfo, errProb *problem, errExtra M) {
	defer func() {
		if x := recover(); x != nil {
			switch v := x.(type) {
			case problem:
				errProb = &v
			case problemDetail:
				errProb = &v.problem
				errExtra = v.extra
			default:
				p500 := problem{500, "server", "服务器错误"}
				errProb = &p500
			}
		}
	}()
	return c.runMultiBundlePreflight(ids), nil, nil
}

// tryServeBundleDownload handles folder ZIP queue SSE (?queue=1), single-use ticket claim
// (?bundleTicket=), multi-select ZIP bundle queue/claim (/files/download), and direct folder GET queueing
// BEFORE serve() acquires global slots or a DB tx.
// Returns true if the response was completely handled here; returns false to continue into serve().
func (c *request) tryServeBundleDownload() bool {
	if c.r == nil {
		return false
	}
	p := strings.Split(strings.Trim(c.path, "/"), "/")
	isFilesMultiDL := len(p) == 2 && p[0] == "files" && p[1] == "download"
	isFilesDL := len(p) == 3 && p[0] == "files" && p[1] != "" && p[2] == "download"
	isPublicDL := (len(p) == 3 && p[0] == "public" && p[1] != "" && p[2] == "download") || (len(p) >= 2 && p[0] == "d" && p[1] != "")
	if !isFilesMultiDL && !isFilesDL && !isPublicDL {
		return false
	}
	wantQueue := c.q("queue") == "1"
	ticketID := strings.TrimSpace(c.q("bundleTicket"))
	if isFilesMultiDL {
		if c.q("versionId") != "" || c.q("entry") != "" || (wantQueue && ticketID != "") {
			bad()
		}
		if c.r.Method == "GET" {
			if wantQueue || ticketID == "" {
				if wantQueue {
					bad()
				}
				fail(409, "bundle_ticket_invalid", "打包下载凭证无效或已失效，请重新发起下载")
			}
			rawCookie := c.cookie("drive")
			if rawCookie == "" {
				fail(401, "unauthorized", "请先登录")
			}
			rel, ids, ok := bundleClaimMultiTicket(ticketID, digest(rawCookie))
			if !ok {
				fail(409, "bundle_ticket_invalid", "打包下载凭证无效或已失效，请重新发起下载")
			}
			c.bundleRelease = rel
			c.bundleMultiIDs = ids
			c.onExit = append(c.onExit, rel)
			return false
		}
		if c.r.Method != "POST" || ticketID != "" {
			bad()
		}
		if o := c.r.Header.Get("Origin"); o != "http://"+c.r.Host && (o == "" || o != os.Getenv("DRIVE_ORIGIN")) {
			deny()
		}
		if c.r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			deny()
		}
		if !strings.HasPrefix(c.r.Header.Get("Content-Type"), "application/json") {
			bad()
		}
		b, e := io.ReadAll(http.MaxBytesReader(c.w, c.r.Body, 1<<20))
		if e != nil {
			bad()
		}
		m, ok := decode(b).(map[string]any)
		if !ok {
			bad()
		}
		c.data = m
		ids := parseMultiBundleIDs(m["ids"])
		pf := c.runMultiBundlePreflight(ids)
		if wantQueue {
			c.serveBundleQueueSSE(p, pf)
			return true
		}
		rel, err := bundleAcquireWait(c.r.Context(), pf.reqKey)
		if err != nil {
			return true
		}
		c.bundleRelease = rel
		c.bundleMultiIDs = ids
		c.onExit = append(c.onExit, rel)
		return false
	}
	if c.r.Method != "GET" {
		if wantQueue || ticketID != "" {
			bad()
		}
		return false
	}
	if c.q("versionId") != "" || c.q("entry") != "" {
		if wantQueue || ticketID != "" {
			bad()
		}
		return false
	}
	if wantQueue && ticketID != "" {
		bad()
	}
	if ticketID != "" {
		var rel func()
		var ok bool
		if isPublicDL {
			rel, ok = bundleClaimTicket(ticketID, true, "", digest(p[1]), "", fallback(c.q("fileId"), c.q("parentId")), c.shareVisitorKey())
		} else {
			rawCookie := c.cookie("drive")
			if rawCookie == "" {
				fail(401, "unauthorized", "请先登录")
			}
			rel, ok = bundleClaimTicket(ticketID, false, p[1], "", digest(rawCookie), "", "")
		}
		if !ok {
			fail(409, "bundle_ticket_invalid", "打包下载凭证无效或已失效，请重新发起下载")
		}
		c.bundleRelease = rel
		c.onExit = append(c.onExit, rel)
		return false
	}
	pf := c.runBundlePreflight(p)
	if !pf.isFolder {
		if wantQueue {
			fail(400, "invalid", "仅文件夹打包下载支持排队")
		}
		return false
	}
	if wantQueue {
		c.serveBundleQueueSSE(p, pf)
		return true
	}
	// Direct folder GET: wait in the shared FIFO queue WITHOUT holding any DB connection, tx, or slots.
	rel, err := bundleAcquireWait(c.r.Context(), pf.reqKey)
	if err != nil {
		return true
	}
	c.bundleRelease = rel
	c.onExit = append(c.onExit, rel)
	return false
}

func (c *request) serveBundleQueueSSE(p []string, pf bundlePreflightInfo) {
	flusher, canFlush := c.w.(http.Flusher)
	if !canFlush {
		fail(501, "unavailable", "此能力尚未接入")
	}
	hdr := c.w.Header()
	hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
	hdr.Set("Cache-Control", "private, no-cache, no-store, no-transform")
	hdr.Set("X-Accel-Buffering", "no")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
	hdr.Set("Referrer-Policy", "no-referrer")
	c.w.WriteHeader(http.StatusOK)

	rel, waiter, pos := bundleEnqueue(pf.reqKey)
	if !writeBundleSSE(c.w, flusher, "info", M{
		"folderName":   pf.folderName,
		"fileCount":    pf.fileCount,
		"totalBytes":   pf.totalBytes,
		"maxFiles":     pf.maxFiles,
		"maxBytes":     pf.maxBytes,
		"activeGlobal": pos.ActiveGlobal,
		"maxGlobal":    pos.MaxGlobal,
		"perUserLimit": pos.PerUserLimit,
		"position":     pos.Position,
		"queueLength":  pos.QueueLength,
	}) {
		if rel != nil {
			rel()
		} else if waiter != nil {
			bundleCancelWaiter(waiter)
		}
		return
	}

	hb := time.NewTicker(bundleKeepaliveInterval)
	defer hb.Stop()

	if rel == nil {
		if !writeBundleSSE(c.w, flusher, "queue", pos) {
			bundleCancelWaiter(waiter)
			return
		}
		for rel == nil {
			select {
			case r := <-waiter.promoted:
				rel = r
			case upd := <-waiter.posCh:
				if !writeBundleSSE(c.w, flusher, "queue", upd) {
					bundleCancelWaiter(waiter)
					return
				}
			case <-hb.C:
				if _, err := fmt.Fprint(c.w, ": keepalive\n\n"); err != nil {
					bundleCancelWaiter(waiter)
					return
				}
				flusher.Flush()
			case <-c.r.Context().Done():
				bundleCancelWaiter(waiter)
				return
			}
		}
		if c.r.Context().Err() != nil {
			rel()
			return
		}
		// Re-check live permissions, link validity, quota, and limits right before handing off slot.
		var fresh bundlePreflightInfo
		var errProb *problem
		var errExtra M
		if pf.isMulti {
			fresh, errProb, errExtra = c.tryMultiBundlePreflight(pf.fileIDs)
		} else {
			fresh, errProb, errExtra = c.tryBundlePreflight(p)
		}
		if errProb != nil {
			rel()
			errPayload := M{
				"status":  errProb.status,
				"code":    errProb.code,
				"message": errProb.msg,
			}
			for k, v := range errExtra {
				errPayload[k] = v
			}
			writeBundleSSE(c.w, flusher, "error", errPayload)
			return
		}
		if !fresh.isMulti && !fresh.isFolder {
			rel()
			writeBundleSSE(c.w, flusher, "error", M{
				"status":  404,
				"code":    "not_found",
				"message": "文件夹不存在或已变更",
			})
			return
		}
		pf = fresh
	}

	if c.r.Context().Err() != nil {
		rel()
		return
	}
	tk := bundleIssueTicket(pf, rel)
	defer bundleRevokeTicket(tk.id)

	if !writeBundleSSE(c.w, flusher, "ready", M{
		"ticket":     tk.id,
		"folderName": pf.folderName,
		"fileCount":  pf.fileCount,
		"totalBytes": pf.totalBytes,
		"maxFiles":   pf.maxFiles,
		"maxBytes":   pf.maxBytes,
	}) {
		return
	}
	for {
		select {
		case <-tk.claimed:
			writeBundleSSE(c.w, flusher, "started", M{"ok": true})
			return
		case <-hb.C:
			if _, err := fmt.Fprint(c.w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-c.r.Context().Done():
			return
		}
	}
}

func (c *request) copyBundleFile(w io.Writer, m M) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = io.ErrClosedPipe
		}
	}()
	src := c.open(m)
	if afterBundleOpenFile != nil {
		src = afterBundleOpenFile(m.s("id"), src)
	}
	defer src.Close()
	expectedSize := src.Size()
	if m.has("size") && m["size"] != nil && m.s("size") != "" {
		if want := m.n("size"); want >= 0 && want != expectedSize {
			return io.ErrUnexpectedEOF
		}
	}
	expectedHash := m.s("hash")
	var h hash.Hash
	dst := w
	if expectedHash != "" {
		h = sha256.New()
		dst = io.MultiWriter(w, h)
	}
	n, err := io.Copy(dst, io.LimitReader(src, expectedSize+1))
	if err != nil {
		return err
	}
	if n != expectedSize {
		return io.ErrUnexpectedEOF
	}
	if h != nil && fmt.Sprintf("%x", h.Sum(nil)) != expectedHash {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func (c *request) finishBundleStream(z *zip.Writer, ok bool) {
	if ok {
		if err := z.Close(); err != nil {
			ok = false
		}
	}
	if ok {
		if fl, isFlusher := c.w.(http.Flusher); isFlusher {
			fl.Flush()
		}
		return
	}
	if c.r != nil && c.r.Context().Value(http.ServerContextKey) != nil {
		panic(http.ErrAbortHandler)
	}
}

type singleFileGuardWriter struct {
	http.ResponseWriter
	method       string
	expectedSize int64
	expectedHash string
	status       int
	contentLen   int64
	hasCL        bool
	verifyFull   bool
	h            hash.Hash
	seen         int64
	written      int64
	corrupt      bool
	writeErr     error
}

func (g *singleFileGuardWriter) WriteHeader(code int) {
	if g.status == 0 {
		g.status = code
		if rawCL := g.ResponseWriter.Header().Get("Content-Length"); rawCL != "" {
			if n, err := strconv.ParseInt(rawCL, 10, 64); err == nil && n >= 0 {
				g.contentLen = n
				g.hasCL = true
			}
		}
		if g.method == "GET" && code == http.StatusOK &&
			g.hasCL && g.contentLen == g.expectedSize && g.expectedSize > 0 &&
			g.expectedHash != "" &&
			g.ResponseWriter.Header().Get("Content-Range") == "" &&
			g.ResponseWriter.Header().Get("Content-Encoding") == "" {
			g.verifyFull = true
			g.h = sha256.New()
		}
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *singleFileGuardWriter) Write(b []byte) (int, error) {
	if g.status == 0 {
		g.WriteHeader(http.StatusOK)
	}
	if !g.verifyFull {
		n, err := g.ResponseWriter.Write(b)
		g.written += int64(n)
		if err != nil {
			g.writeErr = err
		}
		return n, err
	}
	if g.corrupt {
		return 0, io.ErrUnexpectedEOF
	}
	if len(b) == 0 {
		return 0, nil
	}
	nextSeen := g.seen + int64(len(b))
	if nextSeen > g.expectedSize {
		g.corrupt = true
		return 0, io.ErrUnexpectedEOF
	}
	if nextSeen < g.expectedSize {
		_, _ = g.h.Write(b)
		n, err := g.ResponseWriter.Write(b)
		g.seen += int64(n)
		g.written += int64(n)
		if err != nil {
			g.writeErr = err
		}
		return n, err
	}
	// Final chunk completing expectedSize bytes on a full 200 GET: verify full SHA-256
	// before writing the tail so corrupted content cannot complete Content-Length cleanly.
	_, _ = g.h.Write(b)
	if fmt.Sprintf("%x", g.h.Sum(nil)) != g.expectedHash {
		g.corrupt = true
		return 0, io.ErrUnexpectedEOF
	}
	n, err := g.ResponseWriter.Write(b)
	g.seen += int64(n)
	g.written += int64(n)
	if err != nil {
		g.writeErr = err
	}
	return n, err
}

func (c *request) serveSingleFile(w http.ResponseWriter, f M, name string, mod time.Time, src blobReader) {
	gw := &singleFileGuardWriter{
		ResponseWriter: c.guarded(w, f.s("id")),
		method:         c.r.Method,
		expectedSize:   src.Size(),
		expectedHash:   f.s("hash"),
	}
	http.ServeContent(gw, c.r, name, mod, src)
	if gw.corrupt {
		log.Printf("ALARM single-file stream integrity mismatch request_id=%s", c.reqID)
		if c.r != nil && c.r.Context().Value(http.ServerContextKey) != nil {
			panic(http.ErrAbortHandler)
		}
		return
	}
	if c.r.Method != "HEAD" && (gw.status == http.StatusOK || gw.status == http.StatusPartialContent) && gw.hasCL && gw.written < gw.contentLen {
		if c.r != nil && c.r.Context().Value(http.ServerContextKey) != nil {
			panic(http.ErrAbortHandler)
		}
	}
}

func (c *request) serveGuardedReadSeeker(w http.ResponseWriter, fileID, name string, mod time.Time, rs io.ReadSeeker) {
	gw := &singleFileGuardWriter{
		ResponseWriter: c.guarded(w, fileID),
		method:         c.r.Method,
	}
	http.ServeContent(gw, c.r, name, mod, rs)
	if c.r.Method != "HEAD" && (gw.status == http.StatusOK || gw.status == http.StatusPartialContent) && gw.hasCL && gw.written < gw.contentLen {
		if c.r != nil && c.r.Context().Value(http.ServerContextKey) != nil {
			panic(http.ErrAbortHandler)
		}
	}
}

func (c *request) serveGuardedBytes(w http.ResponseWriter, fileID string, payload []byte) {
	if c.r.Method == "HEAD" {
		w.WriteHeader(http.StatusOK)
		return
	}
	gw := c.guarded(w, fileID)
	n, err := gw.Write(payload)
	if (err != nil || n < len(payload)) && c.r != nil && c.r.Context().Value(http.ServerContextKey) != nil {
		panic(http.ErrAbortHandler)
	}
}

func (c *request) stream(f M, op string, public bool) any {
	if op != "download" && op != "preview" && op != "archive" && op != "thumbnail" && op != "media" && op != "playback" {
		missing()
	}
	if !public && f.s("kind") == "file" && (op == "preview" || op == "download" || op == "playback") && c.r.Method == "GET" {
		c.touch(f.s("id"))
	}
	if f.s("kind") == "folder" {
		if op != "download" {
			bad()
		}
		return c.bundle(f)
	}
	if v := c.q("versionId"); v != "" && !public {
		x := require(c.one("select b.id blob,b.pool,b.hash,b.size,v.created from versions v join blobs b on b.id=v.blob where v.id=$1 and v.file=$2", v, f.s("id")))
		for k, val := range x {
			f[k] = val
		}
		f["versionId"] = v
		f["updatedAt"] = x["created"]
	}
	if ok, res := c.playback(f, op); ok {
		return res
	}
	src := c.open(f)
	if afterFileStreamOpen != nil {
		src = afterFileStreamOpen(f.s("id"), src)
	}
	c.rollback = append(c.rollback, func() { src.Close() })
	if handled, result := c.converted(f, src, op); handled {
		return result
	}
	name := f.s("name")
	w := c.w
	if public && c.q("entry") != "" {
		deny()
	}
	if op == "archive" || c.q("entry") != "" {
		defer src.Close()
		guard := &archiveReadAtGuard{r: src, size: src.Size()}
		z, e := zip.NewReader(guard, src.Size())
		if guard.ioErr != nil {
			if c.r != nil && c.r.Context().Err() != nil {
				fail(499, "cancelled", "请求已取消")
			}
			fail(503, "archive_read_interrupted", "读取压缩包目录时连接或存储中断，请稍后重试")
		}
		if e != nil {
			fail(400, "invalid_archive", "无法解析该压缩包目录，文件可能不是有效的 ZIP 格式或已损坏")
		}
		if len(z.File) > 10000 {
			fail(400, "archive_too_many_entries", "压缩包内条目超过 10,000 项，暂不支持在线预览目录")
		}
		items := []M{}
		for _, a := range z.File {
			if !a.Mode().IsRegular() || !validEntry(a.Name) {
				continue
			}
			item := M{"name": a.Name, "size": a.UncompressedSize64}
			if !a.Modified.IsZero() {
				item["modifiedAt"] = a.Modified.UTC()
			}
			items = append(items, item)
			if c.q("entry") == a.Name && op != "archive" {
				if a.UncompressedSize64 > 64<<20 {
					bad()
				}
				r, e := a.Open()
				if e != nil {
					if guard.ioErr != nil {
						if c.r != nil && c.r.Context().Err() != nil {
							fail(499, "cancelled", "请求已取消")
						}
						fail(503, "archive_read_interrupted", "读取压缩包条目时连接或存储中断，请稍后重试")
					}
					must(e)
				}
				defer r.Close()
				data, e := io.ReadAll(io.LimitReader(r, (64<<20)+1))
				if e != nil {
					if guard.ioErr != nil {
						if c.r != nil && c.r.Context().Err() != nil {
							fail(499, "cancelled", "请求已取消")
						}
						fail(503, "archive_read_interrupted", "读取压缩包条目时连接或存储中断，请稍后重试")
					}
					must(e)
				}
				if len(data) > 64<<20 || (a.CompressedSize64 > 0 && uint64(len(data)) > 1<<20 && uint64(len(data))/a.CompressedSize64 > 100) {
					bad()
				}
				if uint64(len(data)) != a.UncompressedSize64 {
					fail(503, "archive_read_interrupted", "压缩包条目读取不完整，请稍后重试")
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(a.Name)}))
				w.Header().Set("Content-Length", strconv.Itoa(len(data)))
				c.after = func() { c.serveGuardedBytes(w, f.s("id"), data) }
				return nil
			}
		}
		if op != "archive" {
			missing()
		}
		return list(items)
	}
	if op == "thumbnail" {
		defer src.Close()
		dst := c.thumbnailImage(f, src)
		w.Header().Set("Content-Type", "image/jpeg")
		c.after = func() { _ = jpeg.Encode(w, dst, nil) }
		return nil
	}
	ext := strings.ToLower(path.Ext(name))
	typ := mime.TypeByExtension(ext)
	disp := "attachment"
	isTextPreview := false
	if op == "preview" {
		switch ext {
		case ".txt", ".md", ".go", ".js", ".json", ".csv", ".log", ".xml", ".css", ".py", ".yaml", ".yml", ".ts", ".srt", ".html", ".svg":
			typ = "text/plain; charset=utf-8"
			isTextPreview = true
		case ".pdf", ".bmp", ".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif", ".mp4", ".webm", ".mov", ".ogg", ".mp3", ".flac", ".wav", ".m4a":
		default:
			fail(415, "unsupported", "暂不支持此预览格式")
		}
		disp = "inline"
	}
	t, _ := time.Parse(time.RFC3339Nano, f.s("updatedAt"))
	if isTextPreview {
		c.after = func() { defer src.Close(); c.serveTextPreview(w, f, name, t, src) }
		return nil
	}
	w.Header().Set("Content-Type", fallback(typ, "application/octet-stream"))
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": name}))
	w.Header().Set("ETag", fmt.Sprintf("%q", f.s("hash")))
	if op == "preview" && (videoExt.MatchString(ext) || audioExt.MatchString(ext)) {
		releaseFG := acquireForegroundPlaybackStream()
		c.onExit = append(c.onExit, releaseFG)
		c.after = func() { defer releaseFG(); defer src.Close(); c.serveSingleFile(w, f, name, t, src) }
	} else {
		c.after = func() { defer src.Close(); c.serveSingleFile(w, f, name, t, src) }
	}
	return nil
}

const (
	textPreviewDefaultCap int64 = 512 << 10
	textPreviewMaxCap     int64 = 5 << 20
)

func parseZeroPrefixRange(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "bytes=") {
		return 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(s, "bytes="))
	if strings.Contains(spec, ",") {
		return 0, false
	}
	parts := strings.Split(spec, "-")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) != "0" {
		return 0, false
	}
	endStr := strings.TrimSpace(parts[1])
	if endStr == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || n < 0 || n >= textPreviewMaxCap {
		return 0, false
	}
	return n, true
}

func ifNoneMatchHits(header, etag string) bool {
	if etag == "" || etag == `""` {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		tok := strings.TrimSpace(part)
		if tok == "*" || tok == etag || strings.TrimPrefix(tok, "W/") == etag {
			return true
		}
	}
	return false
}

func (c *request) serveTextPreview(w http.ResponseWriter, f M, name string, mod time.Time, src blobReader) {
	rawRange := strings.TrimSpace(c.r.Header.Get("Range"))
	hasRange := rawRange != ""
	capLimit := textPreviewDefaultCap
	if hasRange {
		reqEnd, ok := parseZeroPrefixRange(rawRange)
		if !ok {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
			w.Header().Set("ETag", fmt.Sprintf("%q", f.s("hash")))
			c.serveSingleFile(w, f, name, mod, src)
			return
		}
		capLimit = reqEnd + 1
	}
	etag := fmt.Sprintf("%q", f.s("hash"))
	if inm := c.r.Header.Get("If-None-Match"); inm != "" && ifNoneMatchHits(inm, etag) {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	total := src.Size()
	if total < 0 {
		fail(503, "preview_read_interrupted", "读取预览内容时连接或存储中断，请稍后重试")
	}
	want := total
	truncated := false
	if want > capLimit {
		want = capLimit
		truncated = true
	}
	status := http.StatusOK
	if hasRange && total > 0 {
		status = http.StatusPartialContent
	}
	var buf []byte
	if c.r.Method != "HEAD" && want > 0 {
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			if c.r != nil && c.r.Context().Err() != nil {
				fail(499, "cancelled", "请求已取消")
			}
			fail(503, "preview_read_interrupted", "读取预览内容时连接或存储中断，请稍后重试")
		}
		buf = make([]byte, want)
		var off int64
		for off < want {
			if c.r != nil && c.r.Context().Err() != nil {
				fail(499, "cancelled", "请求已取消")
			}
			end := off + 32<<10
			if end > want {
				end = want
			}
			n, err := io.ReadFull(src, buf[off:end])
			off += int64(n)
			if err != nil {
				if c.r != nil && c.r.Context().Err() != nil {
					fail(499, "cancelled", "请求已取消")
				}
				fail(503, "preview_read_interrupted", "读取预览内容时连接或存储中断，请稍后重试")
			}
		}
		if !truncated && f.s("hash") != "" {
			if fmt.Sprintf("%x", sha256.Sum256(buf)) != f.s("hash") {
				fail(503, "corrupt", "文件内容校验失败")
			}
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
	w.Header().Set("ETag", etag)
	w.Header().Set("Accept-Ranges", "bytes")
	if truncated {
		w.Header().Set("X-Preview-Truncated", "1")
	} else {
		w.Header().Set("X-Preview-Truncated", "0")
	}
	w.Header().Set("X-Preview-Total-Bytes", strconv.FormatInt(total, 10))
	w.Header().Set("Content-Length", strconv.FormatInt(want, 10))
	if status == http.StatusPartialContent {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", want-1, total))
	}
	if !mod.IsZero() {
		w.Header().Set("Last-Modified", mod.UTC().Format(http.TimeFormat))
	}
	if c.r.Method == "HEAD" || want == 0 {
		w.WriteHeader(status)
		return
	}
	w.WriteHeader(status)
	c.serveGuardedBytes(w, f.s("id"), buf)
}
type archiveReadAtGuard struct {
	r     io.ReaderAt
	size  int64
	ioErr error
}

func (g *archiveReadAtGuard) ReadAt(p []byte, off int64) (int, error) {
	n, err := g.r.ReadAt(p, off)
	want := int64(len(p))
	if off >= 0 && off < g.size && off+want > g.size {
		want = g.size - off
	}
	if err != nil && !errors.Is(err, io.EOF) {
		if g.ioErr == nil {
			g.ioErr = err
		}
		return n, err
	}
	if off >= 0 && off < g.size && int64(n) < want {
		if g.ioErr == nil {
			g.ioErr = io.ErrUnexpectedEOF
		}
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}

func validEntry(s string) bool {
	return s != "" && s != "." && !path.IsAbs(s) && path.Clean(s) == s && s != ".." && !strings.HasPrefix(s, "../") && !strings.Contains(s, "\\")
}

func checkThumbDims(w, h int) {
	if w <= 0 || h <= 0 || w > maxThumbWidth || h > maxThumbHeight || int64(w)*int64(h) > maxThumbPixels {
		fail(400, "invalid", "图片尺寸超出缩略图限制")
	}
}

func blendOverWhite(col color.Color) color.RGBA {
	r, g, b, a := col.RGBA()
	if a == 0xffff {
		return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 255}
	}
	inv := 0xffff - a
	return color.RGBA{
		R: uint8((r + inv) >> 8),
		G: uint8((g + inv) >> 8),
		B: uint8((b + inv) >> 8),
		A: 255,
	}
}

func scaleThumbnailImage(img image.Image) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	checkThumbDims(w, h)
	step := (max(w, h) + thumbMaxSide - 1) / thumbMaxSide
	if step < 1 {
		step = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, (w+step-1)/step, (h+step-1)/step))
	for y := 0; y < h; y += step {
		for x := 0; x < w; x += step {
			dst.SetRGBA(x/step, y/step, blendOverWhite(img.At(b.Min.X+x, b.Min.Y+y)))
		}
	}
	return dst
}

type bmpHeaderInfo struct {
	w, h        int
	planes, bpp int
	compression uint32
	pixelOffset uint32
	dibSize     uint32
	topDown     bool
}

func parseBMPHeader(hdr []byte) (bmpHeaderInfo, bool) {
	if len(hdr) < 26 || hdr[0] != 'B' || hdr[1] != 'M' {
		return bmpHeaderInfo{}, false
	}
	pixelOffset := binary.LittleEndian.Uint32(hdr[10:14])
	dibSize := binary.LittleEndian.Uint32(hdr[14:18])
	if dibSize == 12 {
		return bmpHeaderInfo{
			w:           int(binary.LittleEndian.Uint16(hdr[18:20])),
			h:           int(binary.LittleEndian.Uint16(hdr[20:22])),
			planes:      int(binary.LittleEndian.Uint16(hdr[22:24])),
			bpp:         int(binary.LittleEndian.Uint16(hdr[24:26])),
			pixelOffset: pixelOffset,
			dibSize:     dibSize,
		}, true
	}
	if dibSize < 40 || len(hdr) < 34 {
		return bmpHeaderInfo{}, false
	}
	rawW := int32(binary.LittleEndian.Uint32(hdr[18:22]))
	rawH := int32(binary.LittleEndian.Uint32(hdr[22:26]))
	if rawW <= 0 || rawH == 0 || rawH == math.MinInt32 {
		return bmpHeaderInfo{}, false
	}
	topDown := rawH < 0
	if rawH < 0 {
		rawH = -rawH
	}
	return bmpHeaderInfo{
		w:           int(rawW),
		h:           int(rawH),
		planes:      int(binary.LittleEndian.Uint16(hdr[26:28])),
		bpp:         int(binary.LittleEndian.Uint16(hdr[28:30])),
		compression: binary.LittleEndian.Uint32(hdr[30:34]),
		pixelOffset: pixelOffset,
		dibSize:     dibSize,
		topDown:     topDown,
	}, true
}

func decodeBMPDirectThumb(src blobReader, info bmpHeaderInfo) (*image.RGBA, bool) {
	if info.dibSize < 40 || info.planes != 1 || info.compression != 0 || (info.bpp != 24 && info.bpp != 32) {
		return nil, false
	}
	bytesPerPixel := info.bpp / 8
	rowStride := ((int64(info.w)*int64(info.bpp) + 31) / 32) * 4
	if rowStride <= 0 || rowStride > 64<<20 {
		return nil, false
	}
	if int64(info.pixelOffset) < 14+int64(info.dibSize) || int64(info.pixelOffset)+rowStride*int64(info.h) > src.Size() {
		return nil, false
	}
	step := (max(info.w, info.h) + thumbMaxSide - 1) / thumbMaxSide
	if step < 1 {
		step = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, (info.w+step-1)/step, (info.h+step-1)/step))
	rowBuf := make([]byte, rowStride)
	for y := 0; y < info.h; y += step {
		srcRow := info.h - 1 - y
		if info.topDown {
			srcRow = y
		}
		off := int64(info.pixelOffset) + int64(srcRow)*rowStride
		if _, err := src.Seek(off, io.SeekStart); err != nil {
			return nil, false
		}
		if _, err := io.ReadFull(src, rowBuf); err != nil {
			return nil, false
		}
		for x := 0; x < info.w; x += step {
			p := x * bytesPerPixel
			dst.SetRGBA(x/step, y/step, color.RGBA{R: rowBuf[p+2], G: rowBuf[p+1], B: rowBuf[p], A: 255})
		}
	}
	return dst, true
}

func readISOBMFFBoxHeader(r io.ReadSeeker, pos, end int64) (typ string, hdrSize, boxSize int64, ok bool) {
	if pos < 0 || pos+8 > end {
		return "", 0, 0, false
	}
	if _, err := r.Seek(pos, io.SeekStart); err != nil {
		return "", 0, 0, false
	}
	var head [8]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return "", 0, 0, false
	}
	sz := int64(binary.BigEndian.Uint32(head[0:4]))
	typ = string(head[4:8])
	hdrSize = 8
	if sz == 1 {
		if pos+16 > end {
			return "", 0, 0, false
		}
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return "", 0, 0, false
		}
		u := binary.BigEndian.Uint64(ext[:])
		if u < 16 || u > uint64(end-pos) {
			return "", 0, 0, false
		}
		sz = int64(u)
		hdrSize = 16
	} else if sz == 0 {
		sz = end - pos
	}
	if sz < hdrSize || pos+sz > end {
		return "", 0, 0, false
	}
	return typ, hdrSize, sz, true
}

func isAVIFBrand(b []byte) bool {
	return len(b) == 4 && (string(b) == "avif" || string(b) == "avis")
}

func avifDimensions(r io.ReadSeeker, totalSize int64) (int, int, bool) {
	if totalSize < 16 {
		return 0, 0, false
	}
	ftypType, ftypHdr, ftypSize, ok := readISOBMFFBoxHeader(r, 0, totalSize)
	if !ok || ftypType != "ftyp" || ftypSize-ftypHdr < 8 || ftypSize > 4096 {
		return 0, 0, false
	}
	ftypBody := make([]byte, ftypSize-ftypHdr)
	if _, err := io.ReadFull(r, ftypBody); err != nil {
		return 0, 0, false
	}
	hasAVIF := isAVIFBrand(ftypBody[0:4])
	for i := 8; i+4 <= len(ftypBody) && !hasAVIF; i += 4 {
		hasAVIF = isAVIFBrand(ftypBody[i : i+4])
	}
	if !hasAVIF {
		return 0, 0, false
	}
	maxW, maxH := 0, 0
	found := false
	for pos, n := ftypSize, 0; pos+8 <= totalSize && n < 64; n++ {
		typ, hdr, sz, ok := readISOBMFFBoxHeader(r, pos, totalSize)
		if !ok {
			break
		}
		if typ == "meta" && sz >= hdr+4 {
			metaPos := pos + hdr + 4
			metaEnd := pos + sz
			for mp, mn := metaPos, 0; mp+8 <= metaEnd && mn < 64; mn++ {
				mt, mh, ms, mok := readISOBMFFBoxHeader(r, mp, metaEnd)
				if !mok {
					break
				}
				if mt == "iprp" {
					iprpEnd := mp + ms
					for rp, rn := mp+mh, 0; rp+8 <= iprpEnd && rn < 64; rn++ {
						rt, rh, rs, rok := readISOBMFFBoxHeader(r, rp, iprpEnd)
						if !rok {
							break
						}
						if rt == "ipco" {
							ipcoEnd := rp + rs
							for cp, cn := rp+rh, 0; cp+8 <= ipcoEnd && cn < 128; cn++ {
								ct, ch, cs, cok := readISOBMFFBoxHeader(r, cp, ipcoEnd)
								if !cok {
									break
								}
								if ct == "ispe" && cs >= ch+12 {
									var buf [12]byte
									if _, err := io.ReadFull(r, buf[:]); err != nil {
										return 0, 0, false
									}
									w := binary.BigEndian.Uint32(buf[4:8])
									h := binary.BigEndian.Uint32(buf[8:12])
									if w == 0 || h == 0 || w > maxThumbWidth || h > maxThumbHeight || uint64(w)*uint64(h) > maxThumbPixels {
										return int(min(w, uint32(math.MaxInt32))), int(min(h, uint32(math.MaxInt32))), true
									}
									if int(w) > maxW {
										maxW = int(w)
									}
									if int(h) > maxH {
										maxH = int(h)
									}
									found = true
								}
								cp += cs
							}
						}
						rp += rs
					}
				}
				mp += ms
			}
			break
		}
		pos += sz
	}
	return maxW, maxH, found
}

func runThumbnailFFmpeg(ctx context.Context, format string, raw []byte, filePath string) ([]byte, error) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, errThumbFFmpegMissing
	}
	scaleFilter := fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease", thumbMaxSide, thumbMaxSide)
	var args []string
	switch format {
	case "webp":
		args = []string{"-v", "error", "-nostdin", "-protocol_whitelist", "pipe", "-f", "webp_pipe", "-threads", "1", "-filter_threads", "1", "-i", "pipe:0", "-frames:v", "1", "-map_metadata", "-1", "-vf", scaleFilter, "-f", "image2pipe", "-vcodec", "png", "pipe:1"}
	case "bmp":
		args = []string{"-v", "error", "-nostdin", "-protocol_whitelist", "pipe", "-f", "bmp_pipe", "-threads", "1", "-filter_threads", "1", "-i", "pipe:0", "-frames:v", "1", "-map_metadata", "-1", "-vf", scaleFilter, "-f", "image2pipe", "-vcodec", "png", "pipe:1"}
	case "avif":
		args = []string{"-v", "error", "-nostdin", "-protocol_whitelist", "file", "-format_whitelist", "mov", "-threads", "1", "-filter_threads", "1", "-i", filePath, "-frames:v", "1", "-map_metadata", "-1", "-vf", scaleFilter, "-f", "image2pipe", "-vcodec", "png", "pipe:1"}
	default:
		return nil, errors.New("unsupported thumbnail format")
	}
	cmd := command(ctx, "ffmpeg", args...)
	if filePath == "" {
		cmd.Stdin = bytes.NewReader(raw)
	}
	var out bytes.Buffer
	cmd.Stdout = &boundedWriter{&out, maxThumbFFmpegOut}
	if err := cmd.Run(); err != nil || out.Len() == 0 {
		return nil, errors.New("thumbnail decode failed")
	}
	return out.Bytes(), nil
}

func (c *request) decodeThumbWithFFmpeg(format string, raw []byte, filePath string) *image.RGBA {
	slotCtx, slotCancel := context.WithTimeout(c.r.Context(), 5*time.Second)
	defer slotCancel()
	select {
	case thumbSlots <- struct{}{}:
		defer func() { <-thumbSlots }()
	case <-slotCtx.Done():
		fail(503, "busy", "缩略图服务繁忙")
	}
	ctx, cancel := context.WithTimeout(c.r.Context(), 10*time.Second)
	defer cancel()
	pngBytes, err := thumbFFmpeg(ctx, format, raw, filePath)
	if errors.Is(err, errThumbFFmpegMissing) {
		fail(503, "thumbnail_unavailable", "服务器未安装 FFmpeg，暂无法生成此格式缩略图")
	}
	if err != nil || len(pngBytes) == 0 {
		fail(415, "unsupported", "暂不支持生成此图片缩略图")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > thumbMaxSide || cfg.Height > thumbMaxSide {
		fail(415, "unsupported", "无法解析缩略图输出")
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		fail(415, "unsupported", "无法解析缩略图输出")
	}
	return scaleThumbnailImage(img)
}

func (c *request) thumbnailImage(f M, src blobReader) *image.RGBA {
	if src.Size() <= 0 {
		bad()
	}
	var head [64]byte
	n, _ := io.ReadFull(src, head[:])
	hdr := head[:n]
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		bad()
	}
	switch {
	case (len(hdr) >= 8 && bytes.Equal(hdr[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})) ||
		(len(hdr) >= 3 && hdr[0] == 0xff && hdr[1] == 0xd8 && hdr[2] == 0xff) ||
		(len(hdr) >= 6 && (string(hdr[:6]) == "GIF87a" || string(hdr[:6]) == "GIF89a")):
		cfg, _, err := image.DecodeConfig(src)
		if err != nil {
			bad()
		}
		checkThumbDims(cfg.Width, cfg.Height)
		if src.Size() > maxThumbSourceBytes {
			fail(413, "too_large", "图片文件过大，无法生成缩略图")
		}
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			bad()
		}
		img, _, err := image.Decode(src)
		if err != nil {
			bad()
		}
		return scaleThumbnailImage(img)

	case len(hdr) >= 2 && hdr[0] == 'B' && hdr[1] == 'M':
		info, ok := parseBMPHeader(hdr)
		if !ok {
			bad()
		}
		checkThumbDims(info.w, info.h)
		if src.Size() > maxThumbSourceBytes {
			fail(413, "too_large", "图片文件过大，无法生成缩略图")
		}
		if dst, directOK := decodeBMPDirectThumb(src, info); directOK {
			return dst
		}
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			bad()
		}
		raw, err := io.ReadAll(io.LimitReader(src, maxThumbSourceBytes+1))
		if err != nil || int64(len(raw)) > maxThumbSourceBytes {
			fail(413, "too_large", "图片文件过大，无法生成缩略图")
		}
		return c.decodeThumbWithFFmpeg("bmp", raw, "")

	case len(hdr) >= 12 && string(hdr[:4]) == "RIFF" && string(hdr[8:12]) == "WEBP":
		w, h, ok := webpDimensions(hdr)
		if !ok {
			fail(415, "unsupported", "无法识别 WebP 图片尺寸")
		}
		checkThumbDims(w, h)
		if src.Size() > maxThumbSourceBytes {
			fail(413, "too_large", "图片文件过大，无法生成缩略图")
		}
		raw, err := io.ReadAll(io.LimitReader(src, maxThumbSourceBytes+1))
		if err != nil || int64(len(raw)) > maxThumbSourceBytes {
			fail(413, "too_large", "图片文件过大，无法生成缩略图")
		}
		return c.decodeThumbWithFFmpeg("webp", raw, "")

	case len(hdr) >= 12 && string(hdr[4:8]) == "ftyp":
		w, h, ok := avifDimensions(src, src.Size())
		if !ok {
			fail(415, "unsupported", "暂不支持此图片缩略图")
		}
		checkThumbDims(w, h)
		if src.Size() > maxThumbSourceBytes {
			fail(413, "too_large", "图片文件过大，无法生成缩略图")
		}
		if fb, isLocal := src.(*fileBlob); isLocal {
			return c.decodeThumbWithFFmpeg("avif", nil, filepath.Join(bulk.Name(), fb.pool, f.s("blob")))
		}
		c.checkPool("default", true)
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			bad()
		}
		dir := ensureDefaultDerivativesDir()
		tmp, err := os.CreateTemp(dir, ".src-*")
		must(err)
		tmpPath := tmp.Name()
		defer os.Remove(tmpPath)
		nWritten, copyErr := io.Copy(tmp, io.LimitReader(src, maxThumbSourceBytes+1))
		closeErr := tmp.Close()
		if copyErr != nil || closeErr != nil {
			fail(503, "storage", "暂存图片失败")
		}
		if nWritten > maxThumbSourceBytes {
			fail(413, "too_large", "图片文件过大，无法生成缩略图")
		}
		return c.decodeThumbWithFFmpeg("avif", nil, tmpPath)

	default:
		fail(415, "unsupported", "暂不支持此图片缩略图")
		return nil
	}
}
func (c *request) bundle(f M) any {
	c.checkPool("default", false)
	maxF, maxB := c.bundleLimits()
	scan := c.scanBundleLimits(f.s("id"), maxF, maxB)
	if scan.exceeded != "" {
		failBundleTooLarge(scan.fileCount, scan.totalBytes, maxF, maxB, scan.exceeded, scan.stoppedEarly)
	}
	if c.r.Method == "HEAD" {
		c.db.checkBundleSubtreeAvailable([]string{f.s("id")})
		c.w.Header().Set("Content-Type", "application/zip")
		c.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.s("name") + ".zip"}))
		c.after = func() { c.w.WriteHeader(http.StatusOK) }
		return nil
	}
	if beforeBundleManifestQuery != nil {
		beforeBundleManifestQuery(f.s("id"))
	}
	rows := c.rows(`with recursive sub as (
		select f.id, f.name, f.kind, f.updated, f.name as entry
		from files f
		where f.id=$1 and f.deleted is null
		union all
		select f.id, f.name, f.kind, f.updated, s.entry || '/' || f.name as entry
		from files f
		join sub s on f.parent=s.id
		where f.deleted is null
	)
	select s.id, b.pool, b.id as blob, b.hash, coalesce(b.size,0) size, s.kind, s.updated, s.entry
	from sub s
	left join lateral (select blob from versions where file=s.id order by seq desc limit 1) v on s.kind='file'
	left join blobs b on b.id=v.blob
	left join pack_entries pe on pe.pool=b.pool and pe.blob=b.id
	order by (s.kind='folder') desc,coalesce(b.pool,'') asc,(pe.pack is null) asc,coalesce(pe.pack,'') asc,coalesce(pe.start_pos,0) asc,s.id asc`, f.s("id"))
	if len(rows) == 0 {
		missing()
	}
	maxF, maxB = c.bundleLimits()
	var fileCount, totalBytes int64
	for _, m := range rows {
		if m.s("kind") == "file" {
			fileCount++
			totalBytes += m.n("size")
		}
	}
	if fileCount > maxF || totalBytes > maxB {
		exceeded := "bytes"
		if fileCount > maxF {
			exceeded = "files"
		}
		failBundleTooLarge(fileCount, totalBytes, maxF, maxB, exceeded, false)
	}
	for _, m := range rows {
		if c.r != nil && c.r.Context().Err() != nil {
			fail(499, "cancelled", "请求已取消")
		}
		if m.s("kind") == "file" && m.s("pool") != "" {
			src := c.open(m)
			src.Close()
		}
	}
	if c.r != nil && c.r.Context().Err() != nil {
		fail(499, "cancelled", "请求已取消")
	}
	reqKey := "user:" + c.uid
	if c.link != "" {
		reqKey = "link:" + c.link + ":" + c.shareVisitorKey()
	}
	release := c.bundleRelease
	if release == nil {
		var ok bool
		release, ok = tryAcquireBundleSlot(reqKey)
		if !ok {
			c.w.Header().Set("Retry-After", "5")
			fail(503, "busy", "当前打包下载并发已满（每用户 1 个、全站 3 个），请稍后重试")
		}
		c.onExit = append(c.onExit, release)
	}
	c.w.Header().Set("Content-Type", "application/zip")
	c.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.s("name") + ".zip"}))
	c.after = func() {
		defer release()
		gw := c.guarded(c.w, f.s("id"))
		z := zip.NewWriter(gw)
		ok := true
		for _, m := range rows {
			if c.r != nil && c.r.Context().Err() != nil {
				ok = false
				break
			}
			if err := c.live.checkGrant(); err != nil {
				ok = false
				break
			}
			entry := m.s("entry")
			if m.s("kind") == "folder" {
				entry += "/"
			}
			hdr := &zip.FileHeader{Name: entry, Method: zip.Store}
			if mod, perr := time.Parse(time.RFC3339Nano, m.s("updated")); perr == nil {
				hdr.Modified = mod.UTC()
			}
			w, e := z.CreateHeader(hdr)
			if e != nil {
				ok = false
				break
			}
			if m.s("kind") == "file" {
				if c.one("select id from tree where id=$1 and $2=any(ids) and not trashed and blob=$3", m.s("id"), f.s("id"), m.s("blob")) == nil {
					ok = false
					break
				}
				if beforeBundleFileCopy != nil {
					beforeBundleFileCopy(c.r.Context(), c.link != "", m.s("id"))
					if c.r != nil && c.r.Context().Err() != nil {
						ok = false
						break
					}
				}
				if err := c.copyBundleFile(w, m); err != nil {
					ok = false
					break
				}
			}
		}
		c.finishBundleStream(z, ok)
	}
	return nil
}

func (c *request) multiBundle(ids []string) any {
	c.checkPool("default", false)
	topRoots, archiveName := c.resolveMultiBundleRoots(c.uid, ids)
	maxF, maxB := c.bundleLimits()
	scan := c.scanBundleLimitsMulti(topRoots, maxF, maxB)
	if scan.exceeded != "" {
		failBundleTooLarge(scan.fileCount, scan.totalBytes, maxF, maxB, scan.exceeded, scan.stoppedEarly)
	}
	rootSpecs := make([]M, 0, len(topRoots))
	rootIDs := make([]string, 0, len(topRoots))
	for _, r := range topRoots {
		rootSpecs = append(rootSpecs, M{"id": r.s("id"), "entry": r.s("bundleEntry")})
		rootIDs = append(rootIDs, r.s("id"))
	}
	rows := c.rows(`with recursive seed as (
		select x->>'id' id, x->>'entry' entry
		from jsonb_array_elements($1::jsonb) x
	), sub as (
		select f.id, f.name, f.kind, f.updated, seed.entry, f.id root_id
		from seed
		join files f on f.id=seed.id
		where f.deleted is null
		union all
		select f.id, f.name, f.kind, f.updated, s.entry || '/' || f.name as entry, s.root_id
		from files f
		join sub s on f.parent=s.id
		where f.deleted is null
	)
	select s.id, s.root_id "rootId", b.pool, b.id as blob, b.hash, coalesce(b.size,0) size, s.kind, s.updated, s.entry
	from sub s
	left join lateral (select blob from versions where file=s.id order by seq desc limit 1) v on s.kind='file'
	left join blobs b on b.id=v.blob
	left join pack_entries pe on pe.pool=b.pool and pe.blob=b.id
	order by (s.kind='folder') desc,coalesce(b.pool,'') asc,(pe.pack is null) asc,coalesce(pe.pack,'') asc,coalesce(pe.start_pos,0) asc,s.id asc`, jsonStr(rootSpecs))
	if len(rows) == 0 {
		missing()
	}
	maxF, maxB = c.bundleLimits()
	var fileCount, totalBytes int64
	for _, m := range rows {
		if m.s("kind") == "file" {
			fileCount++
			totalBytes += m.n("size")
		}
	}
	if fileCount > maxF || totalBytes > maxB {
		exceeded := "bytes"
		if fileCount > maxF {
			exceeded = "files"
		}
		failBundleTooLarge(fileCount, totalBytes, maxF, maxB, exceeded, false)
	}
	for _, m := range rows {
		if c.r != nil && c.r.Context().Err() != nil {
			fail(499, "cancelled", "请求已取消")
		}
		if m.s("kind") == "file" && m.s("pool") != "" {
			src := c.open(m)
			src.Close()
		}
	}
	if c.r != nil && c.r.Context().Err() != nil {
		fail(499, "cancelled", "请求已取消")
	}
	reqKey := "user:" + c.uid
	release := c.bundleRelease
	if release == nil {
		var ok bool
		release, ok = tryAcquireBundleSlot(reqKey)
		if !ok {
			c.w.Header().Set("Retry-After", "5")
			fail(503, "busy", "当前打包下载并发已满（每用户 1 个、全站 3 个），请稍后重试")
		}
		c.onExit = append(c.onExit, release)
	}
	c.auditWith("bundle-download", rootIDs[0], "success", M{"itemCount": len(rootIDs), "fileCount": fileCount, "totalBytes": totalBytes})
	c.w.Header().Set("Content-Type", "application/zip")
	c.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": archiveName}))
	c.after = func() {
		defer release()
		gw := c.guardedMulti(c.w, rootIDs)
		z := zip.NewWriter(gw)
		ok := true
		for _, m := range rows {
			if c.r != nil && c.r.Context().Err() != nil {
				ok = false
				break
			}
			if err := c.live.checkGrant(); err != nil {
				ok = false
				break
			}
			entry := m.s("entry")
			if m.s("kind") == "folder" {
				entry += "/"
			}
			hdr := &zip.FileHeader{Name: entry, Method: zip.Store}
			if mod, perr := time.Parse(time.RFC3339Nano, m.s("updated")); perr == nil {
				hdr.Modified = mod.UTC()
			}
			w, e := z.CreateHeader(hdr)
			if e != nil {
				ok = false
				break
			}
			if m.s("kind") == "file" {
				if c.one(visible+" and not trashed and t.id=$2 and $3=any(t.ids) and t.blob=$4", c.uid, m.s("id"), m.s("rootId"), m.s("blob")) == nil {
					ok = false
					break
				}
				if beforeBundleFileCopy != nil {
					beforeBundleFileCopy(c.r.Context(), false, m.s("id"))
					if c.r != nil && c.r.Context().Err() != nil {
						ok = false
						break
					}
				}
				if err := c.copyBundleFile(w, m); err != nil {
					ok = false
					break
				}
			}
		}
		c.finishBundleStream(z, ok)
	}
	return nil
}

// Long responses outlive their initial SQL transaction. Recheck live grants
// before sending another chunk, including during ZIP streaming.
type liveResponse struct {
	pending   int64
	sentBytes int64
	start     time.Time
	http.ResponseWriter
	req   *request
	file  string
	files []string
	next  time.Time
}

func (c *request) guarded(w http.ResponseWriter, file string) http.ResponseWriter {
	c.live = &liveResponse{ResponseWriter: w, req: c, file: file, next: time.Now().Add(25 * time.Second)}
	return c.live
}

func (c *request) guardedMulti(w http.ResponseWriter, files []string) http.ResponseWriter {
	c.live = &liveResponse{ResponseWriter: w, req: c, files: append([]string(nil), files...), next: time.Now().Add(25 * time.Second)}
	return c.live
}

func (w *liveResponse) checkGrant() error {
	if !time.Now().After(w.next) {
		return nil
	}
	c := w.req
	if len(w.files) > 0 {
		n := c.one(
			"select count(*) n from ("+visible+" and not trashed and t.id in (select jsonb_array_elements_text($2::jsonb))) q where exists(select from sessions x join users u on x.uid=u.id where x.id=$3 and u.status='active' and x.expires>now())",
			c.uid, jsonStr(w.files), c.sid,
		).n("n")
		if n != int64(len(w.files)) {
			return io.ErrClosedPipe
		}
		w.next = time.Now().Add(25 * time.Second)
		return nil
	}
	var grant M
	if c.link != "" {
		grant = c.one("select l.id from links l join tree t on l.file=any(t.ids) join users u on t.owner=u.id where t.id=$1 and l.id=$2 and not t.trashed and u.status='active' and l.revoked is null and l.hidden_at is null and (expires is null or expires>now()) and (l.password='' or exists(select from challenges ch where ch.digest=$3 and ch.purpose='unlock' and ch.subject=l.id and ch.expires>now()))", w.file, c.link, digest(c.cookie("link")))
	} else {
		grant = c.one(visible+" and t.id=$2 and not trashed and exists(select from sessions x join users u on x.uid=u.id where x.id=$3 and u.status='active' and x.expires>now())", c.uid, w.file, c.sid)
	}
	if grant == nil {
		return io.ErrClosedPipe
	}
	w.next = time.Now().Add(25 * time.Second)
	return nil
}
func (w *liveResponse) Write(b []byte) (int, error) {
	if err := w.checkGrant(); err != nil {
		return 0, err
	}
	return w.send(b)
}
