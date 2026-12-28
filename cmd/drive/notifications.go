// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"encoding/json"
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
	uid      string
	reason   string // "change", "share", "revoke", "favorite"
	changeID int64
	resync   bool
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
	ch        chan notifEvent
	done      chan struct{}
	closeOnce sync.Once
}

func (s *notifSubscriber) close() {
	s.closeOnce.Do(func() { close(s.done) })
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
		ch:        make(chan notifEvent, 16),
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

func enqueueNotifEvent(sub *notifSubscriber, ev notifEvent) {
	select {
	case <-sub.done:
		return
	default:
	}
	select {
	case sub.ch <- ev:
		return
	default:
	}
	// Channel full under burst: drop oldest stale signal and push latest non-sensitive sync trigger.
	select {
	case <-sub.ch:
	default:
	}
	select {
	case sub.ch <- ev:
	default:
	}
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
		// Never leak filenames, paths, or another user's identity over SSE.
		enqueueNotifEvent(sub, buildFileSyncEvent(sub.uid, sig))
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
		enqueueNotifEvent(sub, buildNotifSyncEvent(sub.uid, sig))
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
		enqueueNotifEvent(sub, ev)
		sub.close()
	}
}

func (d *db) notify(uid, text string) {
	if uid == "" {
		return
	}
	row := d.one("insert into notifications(uid,message) values($1,$2) returning id", uid, text)
	var lid int64
	if row != nil {
		lid = row.n("id")
	}
	d.pendingNotifs = append(d.pendingNotifs, notifSignal{uid: uid, reason: "new", latestID: lid})
}

func (d *db) notifyRole(role, text string) {
	switch role {
	case "superadmin":
		d.rows("insert into notifications(uid,message) select id,$1 from users where role='superadmin' and status='active'", text)
	case "admin+":
		d.rows("insert into notifications(uid,message) select id,$1 from users where role in ('admin','superadmin') and status='active'", text)
	default:
		return
	}
	d.pendingNotifs = append(d.pendingNotifs, notifSignal{role: role, reason: "new"})
}

func (d *db) notifyAllUsers(text string) {
	d.rows("insert into notifications(uid,message) select id,$1 from users", text)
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
	for _, sig := range notifs {
		notifHub.publish(sig)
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
				merged[sig.uid] = sig
				order = append(order, sig.uid)
				continue
			}
			if sig.changeID > cur.changeID {
				cur.changeID = sig.changeID
			}
			if sig.resync {
				cur.resync = true
			}
			if changeReasonPriority(sig.reason) > changeReasonPriority(cur.reason) {
				cur.reason = sig.reason
			}
			merged[sig.uid] = cur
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

// visibleChangeStats returns the user's highest visible change_log cursor together with the
// global min/max change IDs used solely to detect 30-day retention pruning or snapshot rollbacks.
func (d *db) visibleChangeStats(uid string) (latestVisible, globalMin, globalMax int64) {
	bounds := d.one(`select coalesce(min(id),0) min_id, coalesce(max(id),0) max_id from changes`)
	if bounds != nil {
		globalMin = bounds.n("min_id")
		globalMax = bounds.n("max_id")
	}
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
		latestVisible = vis.n("latest_id")
	}
	return latestVisible, globalMin, globalMax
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

// authenticateNotifStream performs a brief read-only session check and unread/change cursor snapshot,
// releasing both the concurrency slot and PostgreSQL connection immediately before streaming.
// Crucially, it does NOT update sessions.seen so background SSE connections never defeat adminIdle.
func authenticateNotifStream(rawCookie string, wantFiles bool) (uid, sid, role, method string, unread, latestID, latestChangeID, minChangeID, maxChangeID int64, ok, busy bool) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return "", "", "", "", 0, 0, 0, 0, 0, false, true
	}
	d := connect()
	defer d.close()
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
		return "", "", "", "", 0, 0, 0, 0, 0, false, false
	}
	uid = m.s("uid")
	sid = m.s("id")
	role = m.s("role")
	method = m.s("method")
	stat := d.one(`select count(*) filter (where not coalesce(seen,false)) unread, coalesce(max(id),0) latest_id from notifications where uid=$1`, uid)
	if stat != nil {
		unread = stat.n("unread")
		latestID = stat.n("latest_id")
	}
	if wantFiles {
		latestChangeID, minChangeID, maxChangeID = d.visibleChangeStats(uid)
	}
	d.rows("COMMIT")
	return uid, sid, role, method, unread, latestID, latestChangeID, minChangeID, maxChangeID, true, false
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

func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, ev notifEvent) bool {
	if ev.id != "" {
		if _, err := fmt.Fprintf(w, "id: %s\n", ev.id); err != nil {
			return false
		}
	}
	if ev.event != "" {
		if _, err := fmt.Fprintf(w, "event: %s\n", ev.event); err != nil {
			return false
		}
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", ev.data); err != nil {
		return false
	}
	flusher.Flush()
	return true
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
	uid, sid, role, method, unread, latestID, latestChangeID, minChangeID, maxChangeID, ok, busy := authenticateNotifStream(rawCookie, wantFiles)
	if busy {
		fail(503, "busy", "请稍后再试")
	}
	if !ok {
		fail(401, "unauthorized", "请先登录")
	}
	flusher, canFlush := c.w.(http.Flusher)
	if !canFlush {
		fail(501, "unavailable", "此能力尚未接入")
	}
	afterID := parseStreamCursor(c.r.Header.Get("Last-Event-ID"))
	if afterID == 0 {
		afterID = parseStreamCursor(c.q("after"))
	}
	afterChange := parseStreamCursor(c.q("afterChange"))
	sub, joined := notifHub.subscribe(uid, sid, role, method, wantFiles)
	if !joined {
		fail(503, "busy", "实时通知连接数已达上限，请稍后再试")
	}
	defer notifHub.unsubscribe(sub)

	hdr := c.w.Header()
	hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
	hdr.Set("Cache-Control", "private, no-cache, no-store, no-transform")
	hdr.Set("X-Accel-Buffering", "no")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hdr.Set("Referrer-Policy", "no-referrer")
	c.w.WriteHeader(http.StatusOK)

	if _, err := fmt.Fprint(c.w, "retry: 5000\n\n"); err != nil {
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
		readyObj["changesMissed"] = changesResync || (afterChange > 0 && latestChangeID > afterChange)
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
	for {
		select {
		case <-ctx.Done():
			return
		case <-sub.done:
			for {
				select {
				case ev := <-sub.ch:
					if !writeSSEEvent(c.w, flusher, ev) {
						return
					}
				default:
					return
				}
			}
		case ev := <-sub.ch:
			if !writeSSEEvent(c.w, flusher, ev) {
				return
			}
		case <-hb.C:
			if _, err := fmt.Fprint(c.w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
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
