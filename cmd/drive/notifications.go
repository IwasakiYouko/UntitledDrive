// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	notificationRetentionDays = 90
	changeRetentionDays       = 30
	maxNotifStreamsPerUser    = 16
	maxNotifStreamsTotal      = 512
)

var (
	notifHeartbeatInterval  = 25 * time.Second
	notifRevalidateInterval = 60 * time.Second
	notifMaxStreamLifetime  = 10 * time.Minute
)

type notifSignal struct {
	uid       string
	role      string // "", "superadmin", "admin+" (admin & superadmin)
	all       bool
	reason    string // "new", "read", "refresh"
	latestID  int64
	hasUnread bool
	unread    int64
}

type evictSignal struct {
	uid          string
	sid          string
	exceptSID    string
	method       string
	nonLocalOnly bool
	reason       string // "logout", "session_revoked", "auth_changed"
}

type changeSignal struct {
	uid       string
	reason    string // "change", "share", "revoke", "favorite"
	changeID  int64
	resync    bool
	coalesced int
}

type notifEvent struct {
	event string
	id    string
	data  string
}

type notifSubscriber struct {
	uid       string
	sid       string
	role      string
	method    string
	wantFiles bool
	createdAt time.Time

	mu           sync.Mutex
	evicted      bool
	authPending  *notifEvent
	notifPending *notifSignal
	filesPending *changeSignal

	wake      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

func (s *notifSubscriber) close() {
	s.closeOnce.Do(func() { close(s.done) })
}

func (s *notifSubscriber) signalWake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func changeSignalCount(sig changeSignal) int {
	if sig.coalesced > 0 {
		return sig.coalesced
	}
	return 1
}

func mergeChangeSignal(cur, next changeSignal) changeSignal {
	if next.changeID > cur.changeID {
		cur.changeID = next.changeID
	}
	if next.resync {
		cur.resync = true
	}
	if changeReasonPriority(next.reason) > changeReasonPriority(cur.reason) {
		cur.reason = next.reason
	}
	cur.coalesced = changeSignalCount(cur) + changeSignalCount(next)
	return cur
}

func mergeNotifSignal(cur, next notifSignal) notifSignal {
	if next.latestID > cur.latestID {
		cur.latestID = next.latestID
	}
	if cur.reason == "read" && next.reason == "read" {
		if next.hasUnread {
			cur.hasUnread = true
			cur.unread = next.unread
		}
		return cur
	}
	// Once any non-"read" ("new"/"refresh") signal enters the coalesced slot, clear any
	// earlier read unread count so the client fetches the authoritative total from /notifications.
	cur.reason = "new"
	cur.hasUnread = false
	cur.unread = 0
	return cur
}

func (s *notifSubscriber) enqueueNotif(sig notifSignal) {
	select {
	case <-s.done:
		return
	default:
	}
	s.mu.Lock()
	if s.evicted {
		s.mu.Unlock()
		return
	}
	if s.notifPending == nil {
		cp := sig
		s.notifPending = &cp
	} else {
		merged := mergeNotifSignal(*s.notifPending, sig)
		s.notifPending = &merged
	}
	s.mu.Unlock()
	s.signalWake()
}

func (s *notifSubscriber) enqueueFileChange(sig changeSignal) {
	select {
	case <-s.done:
		return
	default:
	}
	s.mu.Lock()
	if s.evicted {
		s.mu.Unlock()
		return
	}
	if s.filesPending == nil {
		cp := sig
		cp.coalesced = changeSignalCount(cp)
		s.filesPending = &cp
	} else {
		merged := mergeChangeSignal(*s.filesPending, sig)
		s.filesPending = &merged
	}
	s.mu.Unlock()
	s.signalWake()
}

func (s *notifSubscriber) enqueueAuthInvalid(ev notifEvent) {
	s.mu.Lock()
	if s.authPending == nil {
		cp := ev
		s.authPending = &cp
	}
	s.evicted = true
	// Drop any queued non-auth frames once auth is revoked so invalidated sessions never
	// receive post-eviction notification or file signals before disconnecting.
	s.notifPending = nil
	s.filesPending = nil
	s.mu.Unlock()
	s.signalWake()
	s.close()
}

func (s *notifSubscriber) nextEvent() (ev notifEvent, isAuth bool, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.authPending != nil {
		ev = *s.authPending
		s.authPending = nil
		return ev, true, true
	}
	if s.evicted {
		return notifEvent{}, false, false
	}
	if s.notifPending != nil {
		sig := *s.notifPending
		s.notifPending = nil
		return buildNotifSyncEvent(s.uid, sig), false, true
	}
	if s.filesPending != nil {
		sig := *s.filesPending
		s.filesPending = nil
		return buildFileSyncEvent(s.uid, sig), false, true
	}
	return notifEvent{}, false, false
}

var (
	notifStreamWriteHookMu sync.RWMutex
	notifStreamWriteHook   func(sub *notifSubscriber, ev notifEvent)
)

func runNotifStreamWriteHook(sub *notifSubscriber, ev notifEvent) {
	notifStreamWriteHookMu.RLock()
	fn := notifStreamWriteHook
	notifStreamWriteHookMu.RUnlock()
	if fn != nil {
		fn(sub, ev)
	}
}

type notificationHub struct {
	mu     sync.Mutex
	byUser map[string][]*notifSubscriber
	total  int
}

var notifHub = &notificationHub{
	byUser: map[string][]*notifSubscriber{},
}

func (h *notificationHub) subscribe(uid, sid, role, method string, wantFiles bool) (*notifSubscriber, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.total >= maxNotifStreamsTotal {
		return nil, false
	}
	list := h.byUser[uid]
	for len(list) >= maxNotifStreamsPerUser {
		oldest := list[0]
		list = list[1:]
		h.total--
		oldest.close()
	}
	sub := &notifSubscriber{
		uid:       uid,
		sid:       sid,
		role:      role,
		method:    method,
		wantFiles: wantFiles,
		createdAt: time.Now(),
		wake:      make(chan struct{}, 1),
		done:      make(chan struct{}),
	}
	h.byUser[uid] = append(list, sub)
	h.total++
	return sub, true
}

func (h *notificationHub) unsubscribe(sub *notifSubscriber) {
	if sub == nil {
		return
	}
	h.mu.Lock()
	list := h.byUser[sub.uid]
	for i, cur := range list {
		if cur == sub {
			list = append(list[:i], list[i+1:]...)
			h.total--
			break
		}
	}
	if len(list) == 0 {
		delete(h.byUser, sub.uid)
	} else {
		h.byUser[sub.uid] = list
	}
	h.mu.Unlock()
	sub.close()
}

func buildNotifSyncEvent(uid string, sig notifSignal) notifEvent {
	payload := M{
		"type":   "sync",
		"reason": fallback(sig.reason, "new"),
		"uid":    uid,
	}
	evID := ""
	if sig.latestID > 0 {
		evID = strconv.FormatInt(sig.latestID, 10)
		payload["latestId"] = evID
	}
	if sig.hasUnread {
		payload["unread"] = sig.unread
	}
	b, _ := json.Marshal(payload)
	return notifEvent{
		event: "notification",
		id:    evID,
		data:  string(b),
	}
}

func buildFileSyncEvent(uid string, sig changeSignal) notifEvent {
	payload := M{
		"type":   "sync",
		"reason": fallback(sig.reason, "change"),
		"uid":    uid,
	}
	if sig.changeID > 0 {
		payload["latestChangeId"] = strconv.FormatInt(sig.changeID, 10)
	}
	if sig.resync {
		payload["resync"] = true
	}
	if sig.coalesced > 1 {
		payload["coalesced"] = sig.coalesced
	}
	b, _ := json.Marshal(payload)
	return notifEvent{
		event: "files",
		// Keep SSE id empty so EventSource Last-Event-ID stays dedicated to the notification sequence;
		// clients pass the file change cursor explicitly via ?afterChange=.
		data: string(b),
	}
}

func (h *notificationHub) publishChange(sig changeSignal) {
	if sig.uid == "" {
		return
	}
	h.mu.Lock()
	var targets []*notifSubscriber
	for _, sub := range h.byUser[sig.uid] {
		if sub.wantFiles {
			targets = append(targets, sub)
		}
	}
	h.mu.Unlock()
	for _, sub := range targets {
		// Never leak filenames, paths, or another user's identity over SSE; coalesce per-subscriber
		// in an isolated files lane so bursts never evict notification or auth_invalid signals.
		sub.enqueueFileChange(sig)
	}
}

func (h *notificationHub) publish(sig notifSignal) {
	h.mu.Lock()
	var targets []*notifSubscriber
	switch {
	case sig.all:
		for _, list := range h.byUser {
			targets = append(targets, list...)
		}
	case sig.role == "superadmin":
		for _, list := range h.byUser {
			for _, sub := range list {
				if sub.role == "superadmin" {
					targets = append(targets, sub)
				}
			}
		}
	case sig.role == "admin+":
		for _, list := range h.byUser {
			for _, sub := range list {
				if sub.role == "admin" || sub.role == "superadmin" {
					targets = append(targets, sub)
				}
			}
		}
	case sig.uid != "":
		targets = append(targets, h.byUser[sig.uid]...)
	}
	h.mu.Unlock()
	for _, sub := range targets {
		// Never leak another account's ID or message body: each subscriber receives only its own uid metadata.
		sub.enqueueNotif(sig)
	}
}

func isLocalAuthMethod(method string) bool {
	return method == "password" || method == "email" || method == "totp"
}

func (h *notificationHub) evict(sig evictSignal) {
	h.mu.Lock()
	var victims []*notifSubscriber
	match := func(sub *notifSubscriber) bool {
		if sig.nonLocalOnly {
			return !isLocalAuthMethod(sub.method)
		}
		if sig.sid != "" {
			return sub.sid == sig.sid
		}
		if sig.uid != "" {
			if sub.uid != sig.uid {
				return false
			}
			if sig.exceptSID != "" && sub.sid == sig.exceptSID {
				return false
			}
			if sig.method != "" && sub.method != sig.method {
				return false
			}
			return true
		}
		return false
	}
	if sig.uid != "" && !sig.nonLocalOnly {
		for _, sub := range h.byUser[sig.uid] {
			if match(sub) {
				victims = append(victims, sub)
			}
		}
	} else {
		for _, list := range h.byUser {
			for _, sub := range list {
				if match(sub) {
					victims = append(victims, sub)
				}
			}
		}
	}
	h.mu.Unlock()
	if len(victims) == 0 {
		return
	}
	b, _ := json.Marshal(M{"reason": fallback(sig.reason, "session_revoked")})
	ev := notifEvent{event: "auth_invalid", data: string(b)}
	for _, sub := range victims {
		sub.enqueueAuthInvalid(ev)
	}
}

func notificationCategory(text string) string {
	head := text
	if idx := strings.IndexByte(head, '\n'); idx >= 0 {
		head = head[:idx]
	}
	for _, kw := range []string{
		"新设备登录", "密码", "二次验证", "恢复码", "邮箱", "下线", "授权已撤销",
		"登录失败", "暂时锁定", "删除计划", "协议访问规则", "注册申请已通过", "快捷登录",
		"欢迎加入", "存储与灾备", "备份", "灾备", "快照", "存储池", "对账",
		"降低保护", "危险", "官方仓库", "安全设置", "管理员已撤销你的分享链接",
	} {
		if strings.Contains(head, kw) {
			return "security"
		}
	}
	for _, kw := range []string{"退出共享", "共享了文件夹", "共享文件夹"} {
		if strings.Contains(head, kw) {
			return "share"
		}
	}
	for _, kw := range []string{"分享链接", "我的分享"} {
		if strings.Contains(head, kw) {
			return "link"
		}
	}
	for _, kw := range []string{"等待审核", "导入", "迁移任务", "复制任务", "默认正文", "站点页面", "服务条款", "隐私政策"} {
		if strings.Contains(head, kw) {
			return "admin"
		}
	}
	return "security"
}

func notifPrefKeyForCategory(cat string) string {
	switch cat {
	case "share":
		return "notifShare"
	case "link":
		return "notifLink"
	case "admin":
		return "notifAdmin"
	default:
		return ""
	}
}

func (d *db) notify(uid, text string) {
	if uid == "" {
		return
	}
	if prefKey := notifPrefKeyForCategory(notificationCategory(text)); prefKey != "" {
		u := d.one("select coalesce(preferences->>$2,'true')<>'false' enabled from users where id=$1", uid, prefKey)
		if u != nil && !u.b("enabled") {
			return
		}
	}
	row := d.one("insert into notifications(uid,message) values($1,$2) returning id", uid, text)
	var lid int64
	if row != nil {
		lid = row.n("id")
	}
	d.pendingNotifs = append(d.pendingNotifs, notifSignal{uid: uid, reason: "new", latestID: lid})
}

func (d *db) notifyRole(role, text string) {
	prefKey := notifPrefKeyForCategory(notificationCategory(text))
	switch role {
	case "superadmin":
		if prefKey != "" {
			d.rows("insert into notifications(uid,message) select id,$1 from users where role='superadmin' and status='active' and coalesce(preferences->>$2,'true')<>'false'", text, prefKey)
		} else {
			d.rows("insert into notifications(uid,message) select id,$1 from users where role='superadmin' and status='active'", text)
		}
	case "admin+":
		if prefKey != "" {
			d.rows("insert into notifications(uid,message) select id,$1 from users where role in ('admin','superadmin') and status='active' and coalesce(preferences->>$2,'true')<>'false'", text, prefKey)
		} else {
			d.rows("insert into notifications(uid,message) select id,$1 from users where role in ('admin','superadmin') and status='active'", text)
		}
	default:
		return
	}
	d.pendingNotifs = append(d.pendingNotifs, notifSignal{role: role, reason: "new"})
}

func (d *db) notifyAllUsers(text string) {
	if prefKey := notifPrefKeyForCategory(notificationCategory(text)); prefKey != "" {
		d.rows("insert into notifications(uid,message) select id,$1 from users where coalesce(preferences->>$2,'true')<>'false'", text, prefKey)
	} else {
		d.rows("insert into notifications(uid,message) select id,$1 from users", text)
	}
	d.pendingNotifs = append(d.pendingNotifs, notifSignal{all: true, reason: "new"})
}

func (d *db) queueNotifyRead(uid string, unread int64) {
	if uid == "" {
		return
	}
	d.pendingNotifs = append(d.pendingNotifs, notifSignal{
		uid:       uid,
		reason:    "read",
		hasUnread: true,
		unread:    unread,
	})
}

func (d *db) queueEvictSession(sid, reason string) {
	if sid == "" {
		return
	}
	d.pendingEvicts = append(d.pendingEvicts, evictSignal{sid: sid, reason: reason})
}

func (d *db) queueEvictOtherSessions(uid, exceptSID, reason string) {
	if uid == "" {
		return
	}
	d.pendingEvicts = append(d.pendingEvicts, evictSignal{uid: uid, exceptSID: exceptSID, reason: reason})
}

func (d *db) queueEvictUser(uid, reason string) {
	if uid == "" {
		return
	}
	d.pendingEvicts = append(d.pendingEvicts, evictSignal{uid: uid, reason: reason})
}

func (d *db) queueEvictUserMethod(uid, method, reason string) {
	if uid == "" || method == "" {
		return
	}
	d.pendingEvicts = append(d.pendingEvicts, evictSignal{uid: uid, method: method, reason: reason})
}

func (d *db) queueEvictNonLocalSessions(reason string) {
	d.pendingEvicts = append(d.pendingEvicts, evictSignal{nonLocalOnly: true, reason: reason})
}

func (d *db) queueFileChange(uid string, changeID int64, reason string, resync bool) {
	if d == nil || uid == "" {
		return
	}
	d.pendingChanges = append(d.pendingChanges, changeSignal{
		uid:      uid,
		reason:   fallback(reason, "change"),
		changeID: changeID,
		resync:   resync,
	})
}

func changeReasonPriority(reason string) int {
	switch reason {
	case "revoke":
		return 4
	case "share":
		return 3
	case "change":
		return 2
	case "favorite":
		return 1
	default:
		return 0
	}
}

func (d *db) discardNotifications() {
	if d == nil {
		return
	}
	d.pendingNotifs = nil
	d.pendingEvicts = nil
	d.pendingChanges = nil
}

// flushNotifications delivers queued post-commit SSE signals and session evictions.
// Must ONLY be called after the enclosing PostgreSQL transaction has committed.
func (d *db) flushNotifications() {
	if d == nil {
		return
	}
	evicts := d.pendingEvicts
	notifs := d.pendingNotifs
	changes := d.pendingChanges
	d.pendingEvicts = nil
	d.pendingNotifs = nil
	d.pendingChanges = nil
	for _, ev := range evicts {
		notifHub.evict(ev)
	}
	if len(notifs) > 0 {
		mergedNotifs := map[string]notifSignal{}
		notifOrder := make([]string, 0, len(notifs))
		for _, sig := range notifs {
			key := ""
			switch {
			case sig.all:
				key = "all"
			case sig.role != "":
				key = "role:" + sig.role
			case sig.uid != "":
				key = "uid:" + sig.uid
			default:
				continue
			}
			cur, ok := mergedNotifs[key]
			if !ok {
				mergedNotifs[key] = sig
				notifOrder = append(notifOrder, key)
				continue
			}
			mergedNotifs[key] = mergeNotifSignal(cur, sig)
		}
		for _, key := range notifOrder {
			notifHub.publish(mergedNotifs[key])
		}
	}
	if len(changes) > 0 {
		merged := map[string]changeSignal{}
		order := make([]string, 0, len(changes))
		for _, sig := range changes {
			if sig.uid == "" {
				continue
			}
			cur, ok := merged[sig.uid]
			if !ok {
				sig.coalesced = changeSignalCount(sig)
				merged[sig.uid] = sig
				order = append(order, sig.uid)
				continue
			}
			merged[sig.uid] = mergeChangeSignal(cur, sig)
		}
		for _, uid := range order {
			notifHub.publishChange(merged[uid])
		}
	}
}

func (d *db) cleanExpiredNotifications() {
	d.rows("delete from notifications where created<now()-make_interval(days=>$1)", notificationRetentionDays)
}

func (d *db) cleanExpiredChanges() {
	d.rows("delete from changes where created<now()-make_interval(days=>$1)", changeRetentionDays)
}

// latestVisibleChangeID returns the user's highest visible change_log cursor.
func (d *db) latestVisibleChangeID(uid string) int64 {
	vis := d.one(`select coalesce(max(ch.id),0) latest_id
		from changes ch
		where ch.owner=$1
		   or (ch.file<>'' and exists(
			select 1 from tree t
			join shares s on s.file=any(t.ids) and s.uid=$1
			join users o on o.id=t.owner and o.status='active'
			where t.id=ch.file and t.owner=ch.owner
		   ))`, uid)
	if vis != nil {
		return vis.n("latest_id")
	}
	return 0
}

var (
	changesAfterStatsHookMu sync.RWMutex
	changesAfterStatsHook   func(uid string, after int64)
)

func runChangesAfterStatsHook(uid string, after int64) {
	changesAfterStatsHookMu.RLock()
	fn := changesAfterStatsHook
	changesAfterStatsHookMu.RUnlock()
	if fn != nil {
		fn(uid, after)
	}
}

// visibleChangeStats returns the user's highest visible change_log cursor together with the
// global min/max change IDs used solely to detect 30-day retention pruning or snapshot rollbacks.
// Reading all three values in a single statement guarantees a consistent MVCC snapshot even under
// READ COMMITTED (e.g. authenticateNotifStream after subscriber registration).
func (d *db) visibleChangeStats(uid string) (latestVisible, globalMin, globalMax int64) {
	m := d.one(`select
		coalesce((select min(id) from changes),0) min_id,
		coalesce((select max(id) from changes),0) max_id,
		coalesce((
			select max(ch.id)
			from changes ch
			where ch.owner=$1
			   or (ch.file<>'' and exists(
				select 1 from tree t
				join shares s on s.file=any(t.ids) and s.uid=$1
				join users o on o.id=t.owner and o.status='active'
				where t.id=ch.file and t.owner=ch.owner
			   ))
		),0) latest_id`, uid)
	if m != nil {
		return m.n("latest_id"), m.n("min_id"), m.n("max_id")
	}
	return 0, 0, 0
}

func changeCursorNeedsResync(after, globalMin, globalMax int64) bool {
	if after <= 0 {
		return false
	}
	if globalMax == 0 {
		return true
	}
	return after > globalMax || (globalMin > 0 && after < globalMin)
}

// authenticateNotifStream performs a brief read-only session check, registers the subscriber
// before reading unread/change cursors so concurrent post-commit signals cannot slip through
// the reconnect window, and releases both the concurrency slot and PostgreSQL connection
// immediately before streaming. It does NOT update sessions.seen so background SSE never
// defeats adminIdle.
func authenticateNotifStream(rawCookie string, wantFiles bool) (sub *notifSubscriber, uid, sid, role string, unread, latestID, latestChangeID, minChangeID, maxChangeID int64, ok, busy, totpSetup, hubFull bool) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return nil, "", "", "", 0, 0, 0, 0, 0, false, true, false, false
	}
	d := connect()
	defer d.close()
	defer func() {
		if sub != nil && !ok {
			notifHub.unsubscribe(sub)
			sub = nil
		}
	}()
	d.rows("BEGIN READ ONLY")
	m := d.one(`select s.uid,s.id,s.method,u.role
		from sessions s join users u on s.uid=u.id
		where u.status='active'
			and s.digest=$1
			and s.expires>now()
			and (u.role='user' or s.seen>now()-make_interval(mins=>(select (vals->>'adminIdle')::int from settings where section='auth')))`,
		digest(rawCookie))
	if m == nil {
		d.rows("COMMIT")
		return nil, "", "", "", 0, 0, 0, 0, 0, false, false, false, false
	}
	uid = m.s("uid")
	sid = m.s("id")
	role = m.s("role")
	method := m.s("method")
	if d.isSessionTotpSetupRestricted(sid, uid, role) {
		d.rows("COMMIT")
		return nil, "", "", "", 0, 0, 0, 0, 0, false, false, true, false
	}
	var joined bool
	sub, joined = notifHub.subscribe(uid, sid, role, method, wantFiles)
	if !joined {
		d.rows("COMMIT")
		return nil, "", "", "", 0, 0, 0, 0, 0, false, false, false, true
	}
	stat := d.one(`select count(*) filter (where not coalesce(seen,false)) unread, coalesce(max(id),0) latest_id from notifications where uid=$1`, uid)
	if stat != nil {
		unread = stat.n("unread")
		latestID = stat.n("latest_id")
	}
	if wantFiles {
		latestChangeID, minChangeID, maxChangeID = d.visibleChangeStats(uid)
	}
	d.rows("COMMIT")
	ok = true
	return sub, uid, sid, role, unread, latestID, latestChangeID, minChangeID, maxChangeID, true, false, false, false
}

// verifyNotifStreamSession performs a short read-only check that the bound session is still active
// and its user role has not changed, without holding any DB connection across stream lifetime.
func verifyNotifStreamSession(uid, sid, expectedRole string) (valid bool, reason string, skipped bool) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return true, "", true
	}
	d := connect()
	defer d.close()
	defer func() {
		if recover() != nil {
			valid = true
			skipped = true
		}
	}()
	d.rows("BEGIN READ ONLY")
	m := d.one(`select u.role
		from sessions s join users u on s.uid=u.id
		where s.id=$1
			and s.uid=$2
			and u.status='active'
			and s.expires>now()
			and (u.role='user' or s.seen>now()-make_interval(mins=>(select (vals->>'adminIdle')::int from settings where section='auth')))`,
		sid, uid)
	d.rows("COMMIT")
	if m == nil {
		return false, "session_revoked", false
	}
	if m.s("role") != expectedRole {
		return false, "auth_changed", false
	}
	return true, "", false
}

func parseStreamCursor(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func writeSSEFrame(w http.ResponseWriter, flusher http.Flusher, writeFn func() error) bool {
	rc := http.NewResponseController(w)
	if notifHeartbeatInterval > 0 {
		if err := rc.SetWriteDeadline(time.Now().Add(notifHeartbeatInterval)); err == nil {
			defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
		}
	}
	if err := writeFn(); err != nil {
		return false
	}
	if err := rc.Flush(); err != nil {
		if !errors.Is(err, http.ErrNotSupported) {
			return false
		}
		flusher.Flush()
	}
	return true
}

func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, ev notifEvent) bool {
	return writeSSEFrame(w, flusher, func() error {
		if ev.id != "" {
			if _, err := fmt.Fprintf(w, "id: %s\n", ev.id); err != nil {
				return err
			}
		}
		if ev.event != "" {
			if _, err := fmt.Fprintf(w, "event: %s\n", ev.event); err != nil {
				return err
			}
		}
		_, err := fmt.Fprintf(w, "data: %s\n\n", ev.data)
		return err
	})
}

func (c *request) serveNotificationStream() {
	if c.r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		deny()
	}
	rawCookie := c.cookie("drive")
	if rawCookie == "" {
		fail(401, "unauthorized", "请先登录")
	}
	wantFiles := c.q("files") == "1" || c.q("files") == "true" || strings.TrimSpace(c.q("afterChange")) != ""
	sub, uid, sid, role, unread, latestID, latestChangeID, minChangeID, maxChangeID, ok, busy, totpSetup, hubFull := authenticateNotifStream(rawCookie, wantFiles)
	if busy {
		fail(503, "busy", "请稍后再试")
	}
	if totpSetup {
		failTotpSetupRequired()
	}
	if hubFull {
		fail(503, "busy", "实时通知连接数已达上限，请稍后再试")
	}
	if !ok {
		fail(401, "unauthorized", "请先登录")
	}
	defer notifHub.unsubscribe(sub)
	flusher, canFlush := c.w.(http.Flusher)
	if !canFlush {
		fail(501, "unavailable", "此能力尚未接入")
	}
	afterID := parseStreamCursor(c.r.Header.Get("Last-Event-ID"))
	if afterID == 0 {
		afterID = parseStreamCursor(c.q("after"))
	}
	rawAfterChange := strings.TrimSpace(c.q("afterChange"))
	afterChange := parseStreamCursor(rawAfterChange)
	hasAfterChange := rawAfterChange == "0" || afterChange > 0

	hdr := c.w.Header()
	hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
	hdr.Set("Cache-Control", "private, no-cache, no-store, no-transform")
	hdr.Set("X-Accel-Buffering", "no")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
	hdr.Set("Referrer-Policy", "no-referrer")
	c.w.WriteHeader(http.StatusOK)

	select {
	case <-sub.done:
		if ev, isAuth, has := sub.nextEvent(); has && isAuth {
			runNotifStreamWriteHook(sub, ev)
			writeSSEEvent(c.w, flusher, ev)
		}
		return
	default:
	}

	if !writeSSEFrame(c.w, flusher, func() error {
		_, err := fmt.Fprint(c.w, "retry: 5000\n\n")
		return err
	}) {
		return
	}
	readyObj := M{
		"uid":      uid,
		"role":     role,
		"unread":   unread,
		"latestId": strconv.FormatInt(latestID, 10),
		"missed":   afterID > 0 && latestID > afterID,
	}
	if wantFiles {
		changesResync := changeCursorNeedsResync(afterChange, minChangeID, maxChangeID)
		readyObj["latestChangeId"] = strconv.FormatInt(latestChangeID, 10)
		readyObj["changesMissed"] = changesResync || (hasAfterChange && latestChangeID > afterChange)
		readyObj["changesResync"] = changesResync
	}
	readyData, _ := json.Marshal(readyObj)
	readyEv := notifEvent{
		event: "ready",
		id:    strconv.FormatInt(latestID, 10),
		data:  string(readyData),
	}
	if !writeSSEEvent(c.w, flusher, readyEv) {
		return
	}

	hb := time.NewTicker(notifHeartbeatInterval)
	defer hb.Stop()
	reval := time.NewTicker(notifRevalidateInterval)
	defer reval.Stop()
	life := time.NewTimer(notifMaxStreamLifetime)
	defer life.Stop()

	ctx := c.r.Context()
	drainPending := func() bool {
		for {
			select {
			case <-ctx.Done():
				return false
			default:
			}
			ev, isAuth, ok := sub.nextEvent()
			if !ok {
				return true
			}
			runNotifStreamWriteHook(sub, ev)
			if !writeSSEEvent(c.w, flusher, ev) {
				return false
			}
			if isAuth {
				return false
			}
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-sub.done:
			if ev, isAuth, ok := sub.nextEvent(); ok && isAuth {
				runNotifStreamWriteHook(sub, ev)
				writeSSEEvent(c.w, flusher, ev)
			}
			return
		case <-sub.wake:
			if !drainPending() {
				return
			}
		case <-hb.C:
			if !writeSSEFrame(c.w, flusher, func() error {
				_, err := fmt.Fprint(c.w, ": keepalive\n\n")
				return err
			}) {
				return
			}
		case <-reval.C:
			valid, reason, skipped := verifyNotifStreamSession(uid, sid, role)
			if !skipped && !valid {
				b, _ := json.Marshal(M{"reason": fallback(reason, "session_revoked")})
				writeSSEEvent(c.w, flusher, notifEvent{event: "auth_invalid", data: string(b)})
				return
			}
		case <-life.C:
			return
		}
	}
}
