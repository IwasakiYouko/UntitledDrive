// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

//go:embed migrations/space_001.sql
var spaceMigration string

func (d *db) spaceSchema() {
	if d.one("select v from storage_revision where v=10") == nil {
		d.rows(spaceMigration)
		d.rows("insert into storage_revision values(10)")
	}
}

const visible = `select t.id,t.owner "ownerId",coalesce(parent,'') "parentId",name,kind,coalesce(size,0) size,created "createdAt",updated "updatedAt",deleted "deletedAt",version_id "versionId",hash,blob,pool,trashed,
 exists(select from favorites where uid=$1 and file=t.id) favorite,
 case when owner=$1 then 'owner' else s.permission end permission,s.file scope
 from tree t left join lateral (select file,permission from shares where file=any(t.ids) and uid=$1 order by permission desc,array_position(t.ids,file) limit 1) s on true
 where (owner=$1 or (s.file is not null and exists(select from users where id=t.owner and status='active'))) `

const visibleFolder = `select t.id,t.owner "ownerId",coalesce(parent,'') "parentId",name,lower(name) "_sortName",kind,coalesce(size,0) size,created "createdAt",updated "updatedAt",deleted "deletedAt",version_id "versionId",hash,blob,pool,trashed,
 exists(select from favorites where uid=$1 and file=t.id) favorite,
 case when owner=$1 then 'owner' else s.permission end permission,s.file scope
 from tree t left join lateral (select file,permission from shares where file=any(t.ids) and uid=$1 order by permission desc,array_position(t.ids,file) limit 1) s on true
 where (owner=$1 or (s.file is not null and exists(select from users where id=t.owner and status='active'))) `

const (
	folderPageDefaultLimit = 200
	folderPageMaxLimit     = 200
)

type folderPageCursor struct {
	V       int    `json:"v"`
	Parent  string `json:"p"`
	Sort    string `json:"s"`
	Order   string `json:"o"`
	Type    string `json:"t,omitempty"`
	Filter  string `json:"f,omitempty"`
	KindR   int    `json:"k"`
	Name    string `json:"n"`
	Size    int64  `json:"z,omitempty"`
	Updated string `json:"u,omitempty"`
	ID      string `json:"i"`
}

func folderKindRank(kind string) int {
	if kind == "folder" {
		return 0
	}
	return 1
}

func encodeFolderCursor(cur folderPageCursor) string {
	b, err := json.Marshal(cur)
	must(err)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeFolderCursor(raw, parent, sortKey, orderDir, typeFilter, nameFilterNorm string) folderPageCursor {
	if len(raw) == 0 || len(raw) > 2048 {
		bad()
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		bad()
	}
	var cur folderPageCursor
	if err := json.Unmarshal(b, &cur); err != nil {
		bad()
	}
	if cur.V != 1 || cur.Parent != parent || cur.Sort != sortKey || cur.Order != orderDir || (cur.KindR != 0 && cur.KindR != 1) || cur.ID == "" {
		bad()
	}
	if cur.Type != "" && cur.Type != typeFilter {
		bad()
	}
	if cur.Filter != "" && cur.Filter != nameFilterNorm {
		bad()
	}
	if sortKey == "updatedAt" {
		if _, err := time.Parse(time.RFC3339Nano, cur.Updated); err != nil {
			bad()
		}
	}
	return cur
}

const visibleShared = `select t.id,t.owner "ownerId",coalesce(parent,'') "parentId",name,kind,coalesce(size,0) size,t.created "createdAt",t.updated "updatedAt",deleted "deletedAt",version_id "versionId",hash,blob,pool,trashed,
 exists(select from favorites where uid=$1 and file=t.id) favorite,
 s.permission,s.file scope,sh.id "shareId",sh.created "sharedAt",sh.note "shareNote"
 from tree t
 join shares sh on sh.file=t.id and sh.uid=$1
 left join lateral (select file,permission from shares where file=any(t.ids) and uid=$1 order by permission desc,array_position(t.ids,file) limit 1) s on true
 where not trashed and t.owner<>$1 and s.file is not null and exists(select from users where id=t.owner and status='active') `

const visibleFavorites = `select t.id,t.owner "ownerId",coalesce(parent,'') "parentId",name,kind,coalesce(size,0) size,t.created "createdAt",t.updated "updatedAt",deleted "deletedAt",version_id "versionId",hash,blob,pool,trashed,
 true favorite,fav.created "favoritedAt",
 case when owner=$1 then 'owner' else s.permission end permission,s.file scope
 from tree t
 join favorites fav on fav.uid=$1 and fav.file=t.id
 left join lateral (select file,permission from shares where file=any(t.ids) and uid=$1 order by permission desc,array_position(t.ids,file) limit 1) s on true
 where (owner=$1 or (s.file is not null and exists(select from users where id=t.owner and status='active'))) `

const visibleTrash = `select t.id,t.owner "ownerId",coalesce(parent,'') "parentId",name,kind,coalesce(size,0) size,created "createdAt",updated "updatedAt",deleted "deletedAt",coalesce(t.deleted_by,'') "_deletedBy",version_id "versionId",hash,blob,pool,trashed,
 exists(select from favorites where uid=$1 and file=t.id) favorite,
 case when owner=$1 then 'owner' else s.permission end permission,s.file scope,
 coalesce((
  select string_agg(a.name,'/' order by p.ord)
  from unnest(t.ids) with ordinality as p(aid,ord)
  join files a on a.id=p.aid
  where p.ord<cardinality(t.ids)
    and p.ord>=(case when t.owner=$1 then 1 else array_position(t.ids,s.file) end)
 ),'') "path"
 from tree t left join lateral (select file,permission from shares where file=any(t.ids) and uid=$1 order by permission desc,array_position(t.ids,file) limit 1) s on true
 where (owner=$1 or (s.file is not null and exists(select from users where id=t.owner and status='active'))) `

const visibleWithPath = `select t.id,t.owner "ownerId",coalesce(parent,'') "parentId",name,kind,coalesce(size,0) size,created "createdAt",updated "updatedAt",deleted "deletedAt",version_id "versionId",hash,blob,pool,trashed,
 exists(select from favorites where uid=$1 and file=t.id) favorite,
 case when owner=$1 then 'owner' else s.permission end permission,s.file scope,
 coalesce((
  select string_agg(a.name,'/' order by p.ord)
  from unnest(t.ids) with ordinality as p(aid,ord)
  join files a on a.id=p.aid
  where p.ord<cardinality(t.ids)
    and p.ord>=(case when t.owner=$1 then 1 else array_position(t.ids,s.file) end)
 ),'') "path"
 from tree t left join lateral (select file,permission from shares where file=any(t.ids) and uid=$1 order by permission desc,array_position(t.ids,file) limit 1) s on true
 where (owner=$1 or (s.file is not null and exists(select from users where id=t.owner and status='active'))) `

func clean(m M) M {
	if scope := m.s("scope"); scope != "" {
		if scope == m.s("id") {
			m["parentId"] = ""
		}
		m["shareRootId"] = scope
	}
	for _, k := range []string{"blob", "pool", "trashed", "scope", "_deletedBy", "_sortName"} {
		delete(m, k)
	}
	return m
}
func (c *request) node(id string, trash bool) M {
	cond := " and not trashed"
	if trash {
		cond = " and deleted is not null and (owner=$1 or (deleted_by=$1 and s.permission='write' and not exists(select from files a where a.id=any(t.ids) and array_position(t.ids,a.id)<=array_position(t.ids,s.file) and a.deleted is not null)))"
	}
	return require(c.one(visible+cond+" and t.id=$2", c.uid, id))
}
func writable(f M) {
	if f.s("permission") == "read" {
		deny()
	}
}
func (c *request) folder(id string) M {
	if id == "" {
		return M{"ownerId": c.uid, "permission": "owner"}
	}
	f := c.node(id, false)
	if f.s("kind") != "folder" {
		bad()
	}
	return f
}
func nameOK(name string) string {
	if name == "" || name == "." || name == ".." || len(name) > 255 || !utf8.ValidString(name) || strings.ContainsAny(name, "/\\") || strings.TrimSpace(name) != name || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		bad()
	}
	return name
}
func (c *request) touch(file string) {
	if c.uid == "" || file == "" {
		return
	}
	c.rows("insert into recent(uid,file,seen) values($1,$2,now()) on conflict(uid,file) do update set seen=now()", c.uid, file)
}
func (c *request) shareesCovering(file string) []string {
	if file == "" {
		return nil
	}
	rows := c.rows(`select distinct s.uid
		from tree t
		join shares s on s.file=any(t.ids)
		join users o on o.id=t.owner and o.status='active'
		join users u on u.id=s.uid and u.status='active'
		where t.id=$1`, file)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if uid := r.s("uid"); uid != "" {
			out = append(out, uid)
		}
	}
	return out
}
func (c *request) shareesUnder(file string) []string {
	if file == "" {
		return nil
	}
	rows := c.rows(`select distinct s.uid
		from tree t
		join shares s on s.file=t.id
		join users o on o.id=t.owner and o.status='active'
		join users u on u.id=s.uid and u.status='active'
		where $1=any(t.ids)`, file)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if uid := r.s("uid"); uid != "" {
			out = append(out, uid)
		}
	}
	return out
}
func (c *request) change(owner, file, action string, extraRecipients ...string) int64 {
	if file != "" && action != "purge" && action != "delete" && action != "empty-trash" && action != "copy-job" && !strings.HasPrefix(action, "share") {
		c.touch(file)
	}
	row := c.one("insert into changes(owner,file,actor,action) values($1,$2,$3,$4) returning id", owner, file, c.uid, action)
	var cid int64
	if row != nil {
		cid = row.n("id")
	}
	reason := "change"
	resync := false
	switch action {
	case "share-revoke", "share-revoked":
		reason = "revoke"
		resync = true
	case "share", "share-update":
		reason = "share"
	}
	seenRecipients := map[string]bool{}
	queueRecipient := func(uid string) {
		if uid == "" || seenRecipients[uid] {
			return
		}
		seenRecipients[uid] = true
		c.db.queueFileChange(uid, cid, reason, resync)
	}
	queueRecipient(owner)
	for _, uid := range extraRecipients {
		queueRecipient(uid)
	}
	if file != "" && action != "share-revoke" && action != "share-revoked" {
		for _, uid := range c.shareesCovering(file) {
			queueRecipient(uid)
		}
	}
	return cid
}
func (c *request) newNode(owner, parent, name, kind string) string {
	file := id()
	c.rows("insert into files(id,owner,parent,name,kind,author) values($1,$2,nullif($3,''),$4,$5,$6)", file, owner, parent, nameOK(name), kind, c.uid)
	c.change(owner, file, "create")
	return file
}
const (
	defaultMaxVersions      int64 = 10
	maxVersionRetentionDays int64 = 365
)

func storageVersionRetention(cfg M) (maxVersions int64, versionDays int64) {
	maxVersions = defaultMaxVersions
	if cfg != nil {
		if n := cfg.n("maxVersions"); n >= 1 {
			maxVersions = n
		}
		if cfg.has("versionDays") {
			if n, ok := parseNonNegativeSettingInt(cfg["versionDays"]); ok {
				if n > maxVersionRetentionDays {
					n = maxVersionRetentionDays
				}
				versionDays = n
			}
		}
	}
	return maxVersions, versionDays
}

func (c *request) version(file, blob string) string {
	vid := id()
	c.rows("insert into versions(id,file,blob,author) values($1,$2,$3,$4)", vid, file, blob, c.uid)
	c.rows("update files set updated=clock_timestamp() where id=$1", file)
	maxVersions, versionDays := storageVersionRetention(c.settings("storage"))
	if versionDays > 0 {
		// FILE-06 conservative union retention: keep current version (rn=1), the latest maxVersions
		// versions, and any version created OR superseded within versionDays (protecting both time
		// origins until explicitly narrowed by product policy).
		c.rows(`with ranked as (
			select id,
			       row_number() over (order by seq desc) as rn,
			       created,
			       lead(created) over (order by seq asc) as next_created
			from versions
			where file=$1
		)
		delete from versions
		where id in (
			select id from ranked
			where rn > $2
			  and created < now() - make_interval(days => $3)
			  and coalesce(next_created, created) < now() - make_interval(days => $3)
		)`, file, maxVersions, versionDays)
	} else {
		c.rows("delete from versions where id in (select id from versions where file=$1 order by seq desc offset $2)", file, maxVersions)
	}
	return vid
}
func (d *db) quota(uid string, extra int64) {
	u := d.user(uid)
	reserved := d.reservedQuota(uid)
	if extra > u.n("quota")-u.n("used")-reserved {
		fail(507, "quota", "空间不足，可在空间分析中清理")
	}
}
const (
	catImagesExt   = "jpg|jpeg|png|gif|webp|avif|bmp"
	catVideosExt   = "mp4|webm|mov|mkv|m4v|avi|ts"
	catAudioExt    = "mp3|wav|flac|ogg|m4a|aac"
	catDocsBaseExt = "txt|md|pdf|csv|docx?|xlsx?|pptx?|odt|ods|odp|rtf|go|js|json|log|xml|css|py|ya?ml|srt|html|svg"
	catDocsViewExt = catDocsBaseExt + "|ts"
	catArchivesExt = "zip|tar|gz|rar|7z"
	catAllKnownExt = catImagesExt + "|" + catVideosExt + "|" + catAudioExt + "|" + catDocsBaseExt + "|" + catArchivesExt
)

var (
	searchTimeout    = 3 * time.Second
	searchMaxResults = 500
	searchFetchBatch = 100
	searchBatchHook  func(c *request, batchIdx int, collected int)
)

func (c *request) runSearchBatch(sql string, args []any, budget time.Duration, batchIdx, collected int) (rows []M, timedOut bool) {
	if c.r != nil && c.r.Context().Err() != nil {
		fail(499, "cancelled", "请求已取消")
	}
	if budget <= 0 {
		return nil, true
	}
	remMs := int64((budget + time.Millisecond - 1) / time.Millisecond)
	if remMs < 1 {
		return nil, true
	}
	expected := time.Duration(remMs) * time.Millisecond
	slack := 5 * time.Millisecond
	if maxSlack := expected / 10; maxSlack < slack {
		slack = maxSlack
	}
	inBatchQuery := false
	var stmtStart time.Time
	c.rows("SAVEPOINT search_batch")
	defer func() {
		if x := recover(); x != nil {
			if c.r != nil && c.r.Context().Err() != nil {
				fail(499, "cancelled", "请求已取消")
			}
			var p problem
			switch v := x.(type) {
			case problem:
				p = v
			case problemDetail:
				p = v.problem
			default:
				panic(x)
			}
			// Only classify SQLSTATE 57014 as our own search statement_timeout when it occurred
			// during the batch query and elapsed time reached this batch's timeout budget
			// (independent of localized PostgreSQL error message text). Earlier 57014 cancels
			// (e.g. pg_cancel_backend) propagate as 503 database instead of partial 200.
			if inBatchQuery && p.status == 503 && p.code == "database" && c.db.lastSQLState == "57014" && time.Since(stmtStart)+slack >= expected {
				c.rows("ROLLBACK TO SAVEPOINT search_batch")
				c.rows("RELEASE SAVEPOINT search_batch")
				rows = nil
				timedOut = true
				return
			}
			panic(x)
		}
	}()
	c.rows(fmt.Sprintf("SET LOCAL statement_timeout = '%dms'", remMs))
	inBatchQuery = true
	stmtStart = time.Now()
	if searchBatchHook != nil {
		searchBatchHook(c, batchIdx, collected)
		stmtStart = time.Now()
	}
	rows = c.rows(sql, args...)
	inBatchQuery = false
	c.rows("SET LOCAL statement_timeout = DEFAULT")
	c.rows("RELEASE SAVEPOINT search_batch")
	return rows, false
}

func (c *request) searchFiles(where, order string, args []any) ([]M, bool, bool) {
	limit := searchMaxResults
	if limit <= 0 {
		limit = 500
	}
	batchSize := searchFetchBatch
	if batchSize <= 0 || batchSize > limit {
		batchSize = limit
	}
	budget := searchTimeout
	if budget <= 0 {
		budget = 3 * time.Second
	}
	deadline := time.Now().Add(budget)
	collected := []M{}
	seen := map[string]bool{}
	offset := 0
	batchIdx := 0
	for len(collected) < limit {
		if c.r != nil && c.r.Context().Err() != nil {
			fail(499, "cancelled", "请求已取消")
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return collected, true, true
		}
		want := batchSize
		if left := limit - len(collected); left < want {
			want = left
		}
		pLim := len(args) + 1
		pOff := len(args) + 2
		batchArgs := make([]any, 0, len(args)+2)
		batchArgs = append(batchArgs, args...)
		batchArgs = append(batchArgs, want, offset)
		sql := fmt.Sprintf("%s%s order by %s,t.id limit $%d offset $%d", visibleWithPath, where, order, pLim, pOff)
		batch, hitTimeout := c.runSearchBatch(sql, batchArgs, rem, batchIdx, len(collected))
		batchIdx++
		if c.r != nil && c.r.Context().Err() != nil {
			fail(499, "cancelled", "请求已取消")
		}
		if hitTimeout {
			return collected, true, true
		}
		for _, row := range batch {
			rid := row.s("id")
			if rid != "" && seen[rid] {
				continue
			}
			if rid != "" {
				seen[rid] = true
			}
			collected = append(collected, row)
		}
		if len(batch) < want {
			break
		}
		offset += len(batch)
	}
	return collected, false, false
}

func (c *request) browseFolderPage(parent, ownerID, sortKey, orderDir, typeFilter, nameFilter string, lim int64, rawCursor string) ([]M, bool, string) {
	if typeFilter != "" && typeFilter != "audio" {
		bad()
	}
	if len(nameFilter) > 255 {
		bad()
	}
	nameFilterNorm := strings.ToLower(nameFilter)
	where := " and not trashed and coalesce(parent,'')=$2 and owner=$3"
	args := []any{c.uid, parent, ownerID}
	if typeFilter == "audio" {
		p := len(args) + 1
		where += fmt.Sprintf(" and t.kind='file' and t.name ~* $%d", p)
		args = append(args, "[.]("+catAudioExt+")$")
	}
	if nameFilter != "" {
		p := len(args) + 1
		where += fmt.Sprintf(" and strpos(lower(t.name),lower($%d))>0", p)
		args = append(args, nameFilter)
	}
	const krExpr = "(case when t.kind='folder' then 0 else 1 end)"
	desc := orderDir == "desc"
	var orderSQL string
	switch sortKey {
	case "size":
		if desc {
			orderSQL = krExpr + " asc,coalesce(t.size,0) desc,lower(t.name) asc,t.id asc"
		} else {
			orderSQL = krExpr + " asc,coalesce(t.size,0) asc,lower(t.name) asc,t.id asc"
		}
	case "updatedAt":
		if desc {
			orderSQL = krExpr + " asc,t.updated desc,lower(t.name) asc,t.id asc"
		} else {
			orderSQL = krExpr + " asc,t.updated asc,lower(t.name) asc,t.id asc"
		}
	default:
		sortKey = "name"
		if desc {
			orderSQL = krExpr + " asc,lower(t.name) desc,t.id asc"
		} else {
			orderSQL = krExpr + " asc,lower(t.name) asc,t.id asc"
		}
	}
	if rawCursor != "" {
		cur := decodeFolderCursor(rawCursor, parent, sortKey, orderDir, typeFilter, nameFilterNorm)
		p1 := len(args) + 1
		switch sortKey {
		case "size":
			cmp := ">"
			if desc {
				cmp = "<"
			}
			where += fmt.Sprintf(" and (%s>$%d::int or (%s=$%d::int and (coalesce(t.size,0)%s$%d::bigint or (coalesce(t.size,0)=$%d::bigint and (lower(t.name),t.id)>($%d::text,$%d::text)))))",
				krExpr, p1, krExpr, p1, cmp, p1+1, p1+1, p1+2, p1+3)
			args = append(args, cur.KindR, cur.Size, cur.Name, cur.ID)
		case "updatedAt":
			cmp := ">"
			if desc {
				cmp = "<"
			}
			where += fmt.Sprintf(" and (%s>$%d::int or (%s=$%d::int and (t.updated%s$%d::timestamptz or (t.updated=$%d::timestamptz and (lower(t.name),t.id)>($%d::text,$%d::text)))))",
				krExpr, p1, krExpr, p1, cmp, p1+1, p1+1, p1+2, p1+3)
			args = append(args, cur.KindR, cur.Updated, cur.Name, cur.ID)
		default:
			if desc {
				where += fmt.Sprintf(" and (%s>$%d::int or (%s=$%d::int and (lower(t.name)<$%d::text or (lower(t.name)=$%d::text and t.id>$%d::text))))",
					krExpr, p1, krExpr, p1, p1+1, p1+1, p1+2)
			} else {
				where += fmt.Sprintf(" and (%s,lower(t.name),t.id)>($%d::int,$%d::text,$%d::text)",
					krExpr, p1, p1+1, p1+2)
			}
			args = append(args, cur.KindR, cur.Name, cur.ID)
		}
	}
	pLim := len(args) + 1
	args = append(args, lim+1)
	rows := c.rows(visibleFolder+where+" order by "+orderSQL+fmt.Sprintf(" limit $%d", pLim), args...)
	hasMore := int64(len(rows)) > lim
	nextCursor := ""
	if hasMore {
		rows = rows[:lim]
		last := rows[len(rows)-1]
		cur := folderPageCursor{
			V:      1,
			Parent: parent,
			Sort:   sortKey,
			Order:  orderDir,
			Type:   typeFilter,
			Filter: nameFilterNorm,
			KindR:  folderKindRank(last.s("kind")),
			Name:   last.s("_sortName"),
			ID:     last.s("id"),
		}
		if sortKey == "size" {
			cur.Size = last.n("size")
		} else if sortKey == "updatedAt" {
			cur.Updated = last.s("updatedAt")
		}
		nextCursor = encodeFolderCursor(cur)
	}
	return rows, hasMore, nextCursor
}

func (c *request) browse() M {
	// Capture the visible change_log cursor before reading rows so it is a safe lower bound
	// under READ COMMITTED when handing off from initial GET /files to SSE subscription.
	c.rows("reset role")
	changeCursor := c.db.latestVisibleChangeID(c.uid)
	c.restrictBrowse()
	parent, view, q := c.q("parentId"), c.q("view"), c.q("q")
	crumbs := []M{}
	where := " and not trashed"
	args := []any{c.uid}
	order := "kind desc,lower(name)"
	var current M
	var folderOwnerID string
	if parent != "" {
		f := c.folder(parent)
		folderOwnerID = f.s("ownerId")
		crumbs = c.rows("select a.id,a.name from tree t join files a on a.id=any(t.ids) where t.id=$1 and array_position(t.ids,a.id)>=coalesce(array_position(t.ids,$2),1) order by array_position(t.ids,a.id)", parent, f.s("scope"))
		current = M{
			"id":          f.s("id"),
			"name":        f.s("name"),
			"permission":  f.s("permission"),
			"ownerId":     f.s("ownerId"),
			"shareRootId": f.s("scope"),
		}
		if f.s("ownerId") != c.uid && f.s("scope") != "" {
			if sh := c.one("select id,created,note from shares where file=$1 and uid=$2", f.s("scope"), c.uid); sh != nil {
				current["shareId"] = sh.s("id")
				current["sharedAt"] = sh.s("created")
				if sh.s("note") != "" {
					current["shareNote"] = sh.s("note")
				}
			}
		}
	} else {
		folderOwnerID = c.uid
	}
	isNormalFolder := q == "" && view == ""
	var rows []M
	incomplete, timedOut := false, false
	folderHasMore := false
	folderNextCursor := ""
	if isNormalFolder {
		sortKey := "name"
		switch c.q("sort") {
		case "size", "updatedAt", "name":
			sortKey = c.q("sort")
		}
		orderDir := "asc"
		if c.q("order") == "desc" {
			orderDir = "desc"
		}
		lim := int64(folderPageDefaultLimit)
		if rawLim := c.q("limit"); rawLim != "" {
			lim = number(rawLim)
			if lim < 1 || lim > folderPageMaxLimit {
				bad()
			}
		}
		rows, folderHasMore, folderNextCursor = c.browseFolderPage(parent, folderOwnerID, sortKey, orderDir, c.q("type"), c.q("filter"), lim, c.q("cursor"))
	} else {
		if q != "" {
			if utf8.RuneCountInString(q) > 100 {
				bad()
			}
			order = "strpos(lower(name),lower($2)),updated desc"
			where += " and strpos(lower(name),lower($2))>0"
			args = append(args, q)
			if parent != "" {
				pIdx := len(args) + 1
				where += fmt.Sprintf(" and $%d=any(t.ids) and t.id<>$%d", pIdx, pIdx)
				args = append(args, parent)
			}
			switch strings.TrimSpace(c.q("type")) {
			case "":
			case "folder":
				where += " and t.kind='folder'"
			case "image":
				pIdx := len(args) + 1
				where += fmt.Sprintf(" and t.kind='file' and t.name ~* $%d", pIdx)
				args = append(args, "[.]("+catImagesExt+")$")
			case "video":
				pIdx := len(args) + 1
				where += fmt.Sprintf(" and t.kind='file' and t.name ~* $%d", pIdx)
				args = append(args, "[.]("+catVideosExt+")$")
			case "audio":
				pIdx := len(args) + 1
				where += fmt.Sprintf(" and t.kind='file' and t.name ~* $%d", pIdx)
				args = append(args, "[.]("+catAudioExt+")$")
			case "doc":
				pIdx := len(args) + 1
				where += fmt.Sprintf(" and t.kind='file' and t.name ~* $%d", pIdx)
				args = append(args, "[.]("+catDocsViewExt+")$")
			case "zip":
				pIdx := len(args) + 1
				where += fmt.Sprintf(" and t.kind='file' and t.name ~* $%d", pIdx)
				args = append(args, "[.]("+catArchivesExt+")$")
			case "other":
				pIdx := len(args) + 1
				where += fmt.Sprintf(" and t.kind='file' and t.name !~* $%d", pIdx)
				args = append(args, "[.]("+catAllKnownExt+")$")
			default:
				bad()
			}
		} else {
			switch view {
			case "trash":
				where = " and deleted is not null and (owner=$1 or (deleted_by=$1 and s.permission='write' and not exists(select from files a where a.id=any(t.ids) and array_position(t.ids,a.id)<=array_position(t.ids,s.file) and a.deleted is not null)))"
				if parent != "" {
					where += " and $2=any(t.ids) and t.id<>$2"
					args = append(args, parent)
				}
			case "favorites":
				order = "coalesce(fav.created,t.updated) desc"
			case "shared":
				order = "sh.created desc,lower(name)"
			case "recent":
				where += " and kind='file' and exists(select from recent r where r.uid=$1 and r.file=t.id and r.seen>now()-interval '30 days')"
				order = "(select r.seen from recent r where r.uid=$1 and r.file=t.id) desc"
			case "large":
				where += " and kind='file' and owner=$1"
				order = "size desc"
			case "images", "videos", "audio", "documents", "archives":
				ex := map[string]string{
					"images":    catImagesExt,
					"videos":    catVideosExt,
					"audio":     catAudioExt,
					"documents": catDocsViewExt,
					"archives":  catArchivesExt,
				}
				where += " and kind='file' and name ~* $2"
				args = append(args, "[.]("+ex[view]+")$")
			case "other":
				where += " and kind='file' and name !~* $2"
				args = append(args, "[.]("+catAllKnownExt+")$")
			default:
				where += " and coalesce(parent,'')=$2 and owner=$3"
				args = append(args, parent, folderOwnerID)
			}
		}
		sortCols := map[string]string{"name": "lower(name)", "updatedAt": "t.updated", "size": "size"}
		if q == "" && view == "shared" {
			sortCols["sharedAt"] = "sh.created"
		}
		if q == "" && view == "favorites" {
			sortCols["favoritedAt"] = "coalesce(fav.created,t.updated)"
		}
		if q == "" && view == "trash" {
			sortCols["deletedAt"] = "t.deleted"
		}
		if s := sortCols[c.q("sort")]; s != "" {
			order = s
			if c.q("order") == "desc" {
				order += " desc"
			}
		}
		if q != "" {
			rows, incomplete, timedOut = c.searchFiles(where, order, args)
		} else if view == "shared" {
			rows = c.rows(visibleShared+" order by "+order+",t.id", args...)
		} else if view == "favorites" {
			rows = c.rows(visibleFavorites+where+" order by "+order+",t.id", args...)
		} else if view == "trash" {
			rows = c.rows(visibleTrash+where+" order by "+order+",t.id", args...)
		} else {
			suffix := ""
			if view == "recent" {
				suffix = " limit 500"
			}
			rows = c.rows(visible+where+" order by "+order+",t.id"+suffix, args...)
		}
	}
	if view != "trash" && len(rows) > 0 {
		c.rows("reset role")
		c.db.annotateContentAvailability(rows, func(m M) bool { return m.s("kind") == "file" })
		c.restrictBrowse()
	}
	ownedFolders := []string{}
	rowDeletedBy := make([]string, len(rows))
	needDeleters := map[string]bool{}
	for i, m := range rows {
		if q == "" && view == "trash" {
			if delUID := m.s("_deletedBy"); delUID != "" {
				rowDeletedBy[i] = delUID
				needDeleters[delUID] = true
			}
		}
		clean(m)
		if m.has("shareNote") && m.s("shareNote") == "" {
			delete(m, "shareNote")
		}
		if view != "trash" && view != "shared" && m.s("ownerId") == c.uid && m.s("kind") == "folder" {
			ownedFolders = append(ownedFolders, m.s("id"))
		}
	}
	if len(ownedFolders) > 0 {
		counts := map[string]int64{}
		for _, r := range c.rows(`select s.file,count(*) n from shares s join users u on u.id=s.uid and u.status='active' where s.file in (select jsonb_array_elements_text($1::jsonb)) group by s.file`, jsonStr(ownedFolders)) {
			counts[r.s("file")] = r.n("n")
		}
		for _, m := range rows {
			if n := counts[m.s("id")]; n > 0 && m.s("ownerId") == c.uid && m.s("kind") == "folder" {
				m["shareCount"] = n
			}
		}
	}
	needOwners := map[string]bool{}
	if q == "" && (view == "shared" || view == "trash") {
		for _, m := range rows {
			if oid := m.s("ownerId"); oid != "" && oid != c.uid {
				needOwners[oid] = true
			}
		}
	}
	if current != nil {
		if oid := current.s("ownerId"); oid != "" && oid != c.uid {
			needOwners[oid] = true
		}
	}
	if len(needOwners) > 0 {
		ownerIDs := make([]string, 0, len(needOwners))
		for oid := range needOwners {
			ownerIDs = append(ownerIDs, oid)
		}
		c.rows("reset role")
		ownerNames := map[string]string{}
		for _, u := range c.rows(`select id,coalesce(nullif(display_name,''),username,'') name from users where status='active' and id in (select jsonb_array_elements_text($1::jsonb))`, jsonStr(ownerIDs)) {
			if nm := u.s("name"); nm != "" {
				ownerNames[u.s("id")] = nm
			}
		}
		c.restrictBrowse()
		if q == "" && (view == "shared" || view == "trash") {
			for _, m := range rows {
				if nm := ownerNames[m.s("ownerId")]; nm != "" {
					m["ownerName"] = nm
				}
			}
		}
		if current != nil {
			if nm := ownerNames[current.s("ownerId")]; nm != "" {
				current["ownerName"] = nm
			}
		}
	}
	if len(needDeleters) > 0 {
		deleterIDs := make([]string, 0, len(needDeleters))
		for uid := range needDeleters {
			deleterIDs = append(deleterIDs, uid)
		}
		c.rows("reset role")
		deleterNames := map[string]string{}
		for _, u := range c.rows(`select id,coalesce(nullif(display_name,''),username,'') name from users where id in (select jsonb_array_elements_text($1::jsonb))`, jsonStr(deleterIDs)) {
			if nm := u.s("name"); nm != "" {
				deleterNames[u.s("id")] = nm
			}
		}
		c.restrictBrowse()
		for i, m := range rows {
			delUID := rowDeletedBy[i]
			if delUID == "" {
				continue
			}
			nm := deleterNames[delUID]
			if nm == "" {
				continue
			}
			m["deletedByName"] = nm
			if delUID == c.uid {
				m["deletedBySelf"] = true
			} else {
				m["deletedByOther"] = true
			}
		}
	}
	if view != "trash" && len(rows) > 0 {
		rowIDs := make([]string, 0, len(rows))
		for _, m := range rows {
			if fid := m.s("id"); fid != "" {
				rowIDs = append(rowIDs, fid)
			}
		}
		if len(rowIDs) > 0 {
			c.rows("reset role")
			actorsByID := map[string][2]string{}
			for _, a := range c.rows(`select
				f.id,
				coalesce(nullif(cu.display_name,''),cu.username,'') "createdByName",
				coalesce(nullif(mu.display_name,''),mu.username,'') "updatedByName"
				from files f
				left join users cu on cu.id=f.author
				left join lateral (select author from versions where file=f.id order by seq desc limit 1) lv on true
				left join users mu on mu.id=coalesce(lv.author,f.author)
				where f.id in (select jsonb_array_elements_text($1::jsonb))`, jsonStr(rowIDs)) {
				actorsByID[a.s("id")] = [2]string{a.s("createdByName"), a.s("updatedByName")}
			}
			c.restrictBrowse()
			for _, m := range rows {
				if pair, ok := actorsByID[m.s("id")]; ok {
					if pair[0] != "" {
						m["createdByName"] = pair[0]
					}
					if pair[1] != "" {
						m["updatedByName"] = pair[1]
					}
				}
			}
		}
	}
	res := M{"items": rows, "breadcrumbs": crumbs, "changeCursor": strconv.FormatInt(changeCursor, 10)}
	if isNormalFolder {
		res["hasMore"] = folderHasMore
		if folderHasMore {
			res["nextCursor"] = folderNextCursor
		}
		c.rows("reset role")
		copyJobs := c.db.folderActiveCopyJobs(c.uid, folderOwnerID, parent)
		c.restrictBrowse()
		if len(copyJobs) > 0 {
			res["copyJobs"] = copyJobs
		}
	}
	if q != "" {
		res["incomplete"] = incomplete
		res["timedOut"] = timedOut
	}
	if current != nil {
		res["current"] = current
	}
	return res
}
func (c *request) files(p []string) any {
	m := c.data
	parent := m.s("parentId")
	switch c.method + " " + c.path {
	case "GET /files":
		return c.browse()
	case "GET /changes":
		if fileID := c.q("fileId"); fileID != "" {
			f := c.node(fileID, false)
			lim := int64(50)
			if rawLim := c.q("limit"); rawLim != "" {
				lim = number(rawLim)
				if lim < 1 || lim > 200 {
					bad()
				}
			}
			before := int64(0)
			if rawBefore := c.q("before"); rawBefore != "" {
				before = number(rawBefore)
				if before <= 0 {
					bad()
				}
			}
			extraCond := " and ch.action<>'copy-job'"
			if f.s("ownerId") != c.uid {
				extraCond += " and ch.action not in ('share','share-update','share-revoke','share-revoked')"
			}
			rows := c.rows(`select ch.id::text,ch.file "fileId",ch.actor,coalesce(nullif(u.display_name,''),u.username,'') "actorName",ch.action,ch.created "createdAt" from changes ch left join users u on u.id=ch.actor where ch.file=$1 and ch.owner=$2`+extraCond+` and ($3::bigint=0 or ch.id<$3) order by ch.id desc limit $4`, fileID, f.s("ownerId"), before, lim+1)
			hasMore := int64(len(rows)) > lim
			nextBefore := ""
			if hasMore {
				rows = rows[:lim]
				nextBefore = rows[len(rows)-1].s("id")
			}
			return M{"items": rows, "hasMore": hasMore, "nextBefore": nextBefore}
		}
		after := int64(0)
		if rawAfter := strings.TrimSpace(c.q("after")); rawAfter != "" {
			v, err := strconv.ParseInt(rawAfter, 10, 64)
			if err != nil || v < 0 {
				bad()
			}
			after = v
		}
		// Pin visibleChangeStats and the delta rows query to a single REPEATABLE READ, READ ONLY
		// snapshot so concurrent 30-day retention pruning (cleanExpiredChanges), new writes, or
		// share revocations committing between the two reads can never omit changes while advancing
		// cursor with resync=false.
		c.rows("COMMIT")
		c.rows("BEGIN ISOLATION LEVEL REPEATABLE READ, READ ONLY")
		latestVisible, globalMin, globalMax := c.db.visibleChangeStats(c.uid)
		runChangesAfterStatsHook(c.uid, after)
		if changeCursorNeedsResync(after, globalMin, globalMax) {
			latestStr := strconv.FormatInt(latestVisible, 10)
			return M{
				"items":   []M{},
				"cursor":  latestStr,
				"latest":  latestStr,
				"hasMore": false,
				"resync":  true,
			}
		}
		rows := c.rows(`select ch.id::text,ch.file "fileId",ch.actor,ch.action,ch.created "createdAt"
			from changes ch
			where ch.id>$2
			  and (
				ch.owner=$1
				or (ch.file<>'' and exists(
					select 1 from tree t
					join shares s on s.file=any(t.ids) and s.uid=$1
					join users o on o.id=t.owner and o.status='active'
					where t.id=ch.file and t.owner=ch.owner
				))
			  )
			order by ch.id
			limit 501`, c.uid, after)
		hasMore := len(rows) > 500
		if hasMore {
			rows = rows[:500]
		}
		latestStr := strconv.FormatInt(latestVisible, 10)
		cursor := latestStr
		if len(rows) > 0 {
			cursor = rows[len(rows)-1].s("id")
		} else if after > latestVisible {
			cursor = strconv.FormatInt(after, 10)
		}
		return M{
			"items":   rows,
			"cursor":  cursor,
			"latest":  latestStr,
			"hasMore": hasMore,
			"resync":  false,
		}
	case "GET /space":
		u := c.user(c.uid)
		v := c.one(`select
			coalesce(sum(b.size) filter(where not t.trashed and v.id=t.version_id),0) active,
			coalesce(sum(b.size) filter(where t.trashed),0) trash,
			coalesce(sum(b.size) filter(where not t.trashed and v.id<>t.version_id),0) versions
			from tree t join versions v on v.file=t.id join blobs b on v.blob=b.id where t.owner=$1`, c.uid)
		uploadReserved := c.uploadReservedQuota(c.uid)
		copyReserved := c.copyReservedQuota(c.uid)
		reserved := uploadReserved + copyReserved
		quotaVal := u.n("quota")
		usedVal := u.n("used")
		avail := quotaVal - usedVal - reserved
		if avail < 0 {
			avail = 0
		}
		v["quota"] = quotaVal
		v["used"] = usedVal
		v["reserved"] = reserved
		v["uploadReserved"] = uploadReserved
		v["copyReserved"] = copyReserved
		v["available"] = avail
		v["groups"] = c.rows(`select coalesce(lower(substring(name from '.+[.]([^.]+)$')),'') extension,
			coalesce(sum(coalesce(size,0)),0) size,
			count(*) count
			from tree
			where owner=$1 and not trashed and kind='file'
			group by 1
			order by 2 desc,3 desc,1 asc`, c.uid)
		v["categories"] = c.rows(fmt.Sprintf(`select
			case
				when name ~* '[.](%s)$' then 'images'
				when name ~* '[.](%s)$' then 'videos'
				when name ~* '[.](%s)$' then 'audio'
				when name ~* '[.](%s)$' then 'documents'
				when name ~* '[.](%s)$' then 'archives'
				else 'other'
			end category,
			coalesce(sum(coalesce(size,0)),0) size,
			count(*) count
			from tree
			where owner=$1 and not trashed and kind='file'
			group by 1
			order by 2 desc,3 desc,1 asc`, catImagesExt, catVideosExt, catAudioExt, catDocsBaseExt, catArchivesExt), c.uid)
		v["folders"] = c.rows(`with recursive top as (
			select fs.folder id,f.name,coalesce(f.parent,'') parent_id,fs.bytes size,fs.file_count
			from folder_stats fs
			join files f on f.id=fs.folder
			where fs.owner=$1 and not fs.trashed and fs.bytes>0
			order by fs.bytes desc,fs.file_count desc,fs.folder asc
			limit 20
		), anc as (
			select t.id root_id,f.id cur_id,f.parent,f.name,0 depth
			from top t join files f on f.id=t.id
			union all
			select a.root_id,p.id,p.parent,p.name,a.depth+1
			from anc a join files p on p.id=a.parent
			where a.depth<64
		)
		select t.id,t.name,t.parent_id "parentId",t.size,t.file_count "fileCount",
			coalesce((select string_agg(a.name,'/' order by a.depth desc) from anc a where a.root_id=t.id),t.name) path,
			exists(select 1 from anc a where a.root_id=t.id and a.cur_id<>t.id and a.cur_id in (select id from top)) "ancestorListed"
		from top t
		order by t.size desc,t.file_count desc,t.id asc`, c.uid)
		v["largestFiles"] = c.rows(`with recursive top as (
			select t.id,t.name,coalesce(t.parent,'') parent_id,coalesce(t.size,0) size,t.updated,t.version_id
			from tree t
			where t.owner=$1 and not t.trashed and t.kind='file'
			order by coalesce(t.size,0) desc,t.updated desc,t.id asc
			limit 20
		), anc as (
			select t.id root_id,f.parent cur_id,0 depth
			from top t join files f on f.id=t.id
			where f.parent is not null
			union all
			select a.root_id,p.parent,a.depth+1
			from anc a join files p on p.id=a.cur_id
			where p.parent is not null and a.depth<64
		), anc_names as (
			select a.root_id,p.name,a.depth
			from anc a join files p on p.id=a.cur_id
		)
		select t.id,t.name,t.parent_id "parentId",t.size,t.updated "updatedAt",
			coalesce((select string_agg(an.name,'/' order by an.depth desc)||'/'||t.name from anc_names an where an.root_id=t.id),t.name) path,
			coalesce((select count(*) from versions ver where ver.file=t.id),0) "versionCount",
			coalesce((select sum(b.size) from versions ver join blobs b on b.id=ver.blob where ver.file=t.id and ver.id<>t.version_id),0) "versionsBytes"
		from top t
		order by t.size desc,t.updated desc,t.id asc`, c.uid)
		v["topVersionedFiles"] = c.rows(`with recursive vf as (
			select t.id,t.name,coalesce(t.parent,'') parent_id,t.version_id,
				count(ver.id) version_count,
				coalesce(sum(b.size) filter(where ver.id<>t.version_id),0) versions_bytes
			from tree t
			join versions ver on ver.file=t.id
			join blobs b on b.id=ver.blob
			where t.owner=$1 and not t.trashed and t.kind='file'
			group by t.id,t.name,t.parent,t.version_id
			having count(ver.id)>1 and coalesce(sum(b.size) filter(where ver.id<>t.version_id),0)>0
			order by coalesce(sum(b.size) filter(where ver.id<>t.version_id),0) desc,count(ver.id) desc,t.id asc
			limit 20
		), anc as (
			select vf.id root_id,f.parent cur_id,0 depth
			from vf join files f on f.id=vf.id
			where f.parent is not null
			union all
			select a.root_id,p.parent,a.depth+1
			from anc a join files p on p.id=a.cur_id
			where p.parent is not null and a.depth<64
		), anc_names as (
			select a.root_id,p.name,a.depth
			from anc a join files p on p.id=a.cur_id
		)
		select vf.id,vf.name,vf.parent_id "parentId",vf.version_count "versionCount",vf.versions_bytes "versionsBytes",
			coalesce((select string_agg(an.name,'/' order by an.depth desc)||'/'||vf.name from anc_names an where an.root_id=vf.id),vf.name) path
		from vf
		order by vf.versions_bytes desc,vf.version_count desc,vf.id asc`, c.uid)
		v["foldersSource"] = "incremental"
		return v
	case "POST /folders":
		f := c.folder(parent)
		writable(f)
		ownerID := f.s("ownerId")
		wantName := nameOK(m.s("name"))
		if c.one("select id from files where owner=$1 and coalesce(parent,'')=$2 and lower(name)=lower($3) and deleted is null limit 1", ownerID, parent, wantName) != nil {
			suggested := safeRenameNode(wantName, "folder", 1)
			for i := 1; i <= 10000; i++ {
				cand := safeRenameNode(wantName, "folder", i)
				if c.one("select id from files where owner=$1 and coalesce(parent,'')=$2 and lower(name)=lower($3) and deleted is null limit 1", ownerID, parent, cand) == nil {
					suggested = cand
					break
				}
			}
			failExtra(409, "conflict", fmt.Sprintf("名称重复，建议使用「%s」", suggested), M{"suggestedName": suggested})
		}
		return clean(c.node(c.newNode(ownerID, parent, wantName, "folder"), false))
	case "POST /files":
		return c.multipart()
	case "DELETE /trash":
		affectedSharees := c.rows(`select distinct s.uid
			from tree t
			join shares s on s.file=any(t.ids) or s.file=t.id
			join users u on u.id=s.uid and u.status='active'
			where t.owner=$1 and t.trashed and s.uid<>$1`, c.uid)
		c.rows("delete from files where owner=$1 and deleted is not null", c.uid)
		c.change(c.uid, "", "empty-trash")
		for _, r := range affectedSharees {
			if su := r.s("uid"); su != "" {
				c.change(su, "", "share-revoked")
			}
		}
		c.audit("empty-trash", c.uid)
		return nil
	case "GET /files/download":
		if len(c.bundleMultiIDs) == 0 {
			fail(409, "bundle_ticket_invalid", "打包下载凭证无效或已失效，请重新发起下载")
		}
		return c.multiBundle(c.bundleMultiIDs)
	case "POST /files/download":
		if len(c.bundleMultiIDs) == 0 {
			bad()
		}
		return c.multiBundle(c.bundleMultiIDs)
	case "POST /files/batch":
		act := m.s("action")
		type batchSpec struct {
			id   string
			opts M
		}
		specs := []batchSpec{}
		if rawItems, hasItems := m["items"].([]any); hasItems {
			if len(rawItems) > 1000 {
				bad()
			}
			for _, raw := range rawItems {
				im, ok := raw.(map[string]any)
				if !ok {
					bad()
				}
				entry := M{}
				for k, val := range m {
					if k == "ids" || k == "items" || k == "action" || k == "partial" {
						continue
					}
					entry[k] = val
				}
				for k, val := range im {
					entry[k] = val
				}
				itemID := entry.s("id")
				if itemID == "" {
					bad()
				}
				specs = append(specs, batchSpec{id: itemID, opts: entry})
			}
		} else {
			ids, ok := m["ids"].([]any)
			if !ok || len(ids) > 1000 {
				bad()
			}
			for _, i := range ids {
				specs = append(specs, batchSpec{id: fmt.Sprint(i), opts: m})
			}
		}
		if act == "copy" {
			copySpecs := make([]batchCopySpec, len(specs))
			for i, sp := range specs {
				copySpecs[i] = batchCopySpec{id: sp.id, opts: sp.opts}
			}
			if res, handled := c.batchCopy(copySpecs, m.b("partial")); handled {
				return res
			}
		}
		if !m.b("partial") {
			for _, sp := range specs {
				c.mutateItem(sp.id, act, sp.opts)
			}
			return nil
		}
		switch act {
		case "delete", "purge", "restore", "move", "copy", "favorite", "unfavorite":
		default:
			bad()
		}
		seen := map[string]bool{}
		succeeded := []string{}
		failed := []M{}
		results := []M{}
		revokedLinks := 0
		for _, sp := range specs {
			if seen[sp.id] {
				continue
			}
			seen[sp.id] = true
			meta, revoked, errProb := c.tryMutateItem(sp.id, act, sp.opts)
			if errProb != nil {
				failed = append(failed, M{"id": sp.id, "status": errProb.status, "code": errProb.code, "message": errProb.msg})
				continue
			}
			succeeded = append(succeeded, sp.id)
			if meta != nil {
				results = append(results, meta)
			}
			revokedLinks += revoked
		}
		return M{"succeeded": succeeded, "failed": failed, "revokedLinks": revokedLinks, "results": results}
	}
	id := p[1]
	if id == "" {
		missing()
	}
	if id == "copy-jobs" && p[2] != "" && p[3] == "cancel" && c.method == "POST" {
		return c.cancelUserCopyJob(p[2])
	}
	if p[2] == "versions" {
		return c.versions(id, p[3], p[4])
	}
	if c.method == "GET" {
		if p[2] == "" {
			return c.fileDetail(id)
		}
		f := c.node(id, false)
		if p[2] == "subtitles" || p[2] == "subtitle" {
			return c.fileSubtitles(f, p[2])
		}
		return c.stream(f, p[2], false)
	}
	action := map[string]string{"DELETE ": "delete", "DELETE purge": "purge", "POST restore": "restore", "POST copy": "copy", "PATCH ": "edit"}[c.method+" "+p[2]]
	return c.mutate(id, action)
}
func (c *request) fileDetail(id string) M {
	f := require(c.one(visibleWithPath+" and not trashed and t.id=$2", c.uid, id))
	ownerID := f.s("ownerId")
	isOwner := ownerID == c.uid
	scope := f.s("scope")
	kind := f.s("kind")
	verID := f.s("versionId")
	blobID := f.s("blob")
	if kind == "file" {
		c.db.annotateContentAvailability([]M{f}, func(M) bool { return true })
	}
	node := clean(f)
	if kind != "file" {
		delete(node, "hash")
	} else if verID != "" && blobID != "" {
		if mm := c.one(`select container,video_codec "videoCodec",audio_codec "audioCodec",
			duration_ms "durationMs",width,height,audio_tracks "audioTracks",
			subtitle_tracks "subtitleTracks",probed_at "probedAt"
			from media_metadata
			where version_id=$1 and file_id=$2 and blob_id=$3`, verID, id, blobID); mm != nil {
			if info := formatMediaMetadataForAPI(mm); info != nil {
				node["mediaInfo"] = info
			}
		}
	}
	if actors := c.one(`select
		coalesce(nullif(cu.display_name,''),cu.username,'') "createdByName",
		coalesce(nullif(mu.display_name,''),mu.username,'') "updatedByName"
		from files f
		left join users cu on cu.id=f.author
		left join lateral (select author from versions where file=f.id order by seq desc limit 1) lv on true
		left join users mu on mu.id=coalesce(lv.author,f.author)
		where f.id=$1`, id); actors != nil {
		if v := actors.s("createdByName"); v != "" {
			node["createdByName"] = v
		}
		if v := actors.s("updatedByName"); v != "" {
			node["updatedByName"] = v
		}
	}
	if isOwner {
		stats := c.one(`select
			(select count(*) from shares s join users u on u.id=s.uid and u.status='active' where s.file=$1) "shareCount",
			exists(select 1 from tree t join shares s on s.file=any(t.ids) and s.file<>t.id join users u on u.id=s.uid and u.status='active' where t.id=$1) "inheritedShare",
			(select count(*) from links where file=$1 and revoked is null and hidden_at is null and (expires is null or expires>now()) and (cap=0 or downloads<cap)) "activeLinkCount"`, id)
		node["sharedWithMe"] = false
		if stats != nil {
			node["shareCount"] = stats.n("shareCount")
			node["inheritedShare"] = stats.b("inheritedShare")
			node["activeLinkCount"] = stats.n("activeLinkCount")
		} else {
			node["shareCount"] = int64(0)
			node["inheritedShare"] = false
			node["activeLinkCount"] = int64(0)
		}
	} else {
		node["sharedWithMe"] = true
		if scope == id {
			node["shareScope"] = "root"
		} else {
			node["shareScope"] = "inherited"
		}
		if ow := c.one("select coalesce(nullif(display_name,''),username,'') name from users where id=$1", ownerID); ow != nil && ow.s("name") != "" {
			node["ownerName"] = ow.s("name")
		}
		if scope != "" {
			if sh := c.one("select id,created,note from shares where file=$1 and uid=$2", scope, c.uid); sh != nil {
				node["sharedAt"] = sh.s("created")
				if sh.s("note") != "" {
					node["shareNote"] = sh.s("note")
				}
				if scope == id {
					node["shareId"] = sh.s("id")
				}
			}
		}
	}
	return node
}
func (c *request) checkFileGuards(f M, opts M, isTrash bool) {
	if opts == nil {
		return
	}
	if opts.has("expectedName") && f.s("name") != opts.s("expectedName") {
		fail(409, "modified", "无法操作：项目名称已被修改")
	}
	if opts.has("expectedParentId") && f.s("parentId") != opts.s("expectedParentId") {
		fail(409, "modified", "无法操作：项目位置已被移动")
	}
	if opts.has("expectedVersionId") && f.s("versionId") != opts.s("expectedVersionId") {
		fail(409, "modified", "无法操作：项目版本已被更新")
	}
	if opts.has("expectedUpdatedAt") && opts.s("expectedUpdatedAt") != "" && f.s("updatedAt") != opts.s("expectedUpdatedAt") {
		fail(409, "modified", "无法操作：项目已被修改")
	}
	if isTrash && opts.has("expectedDeletedAt") && opts.s("expectedDeletedAt") != "" && f.s("deletedAt") != opts.s("expectedDeletedAt") {
		fail(409, "modified", "无法操作：项目删除状态已变更")
	}
	if !isTrash && c.r != nil && c.method == "PATCH" {
		if ifm := strings.Trim(strings.TrimSpace(c.r.Header.Get("If-Match")), `"`); ifm != "" {
			ver := f.s("versionId")
			upd := f.s("updatedAt")
			if ifm != ver && ifm != upd {
				fail(409, "modified", "无法操作：项目已被修改")
			}
		}
	}
}
func safeRename(orig string, i int) string {
	return safeRenameNode(orig, "file", i)
}
func safeRenameNode(orig, kind string, i int) string {
	ext := ""
	if kind != "folder" {
		ext = path.Ext(orig)
		if ext == orig {
			ext = ""
		}
	}
	stem := strings.TrimSuffix(orig, ext)
	suffix := fmt.Sprintf(" (%d)", i)
	trimStem := func(s string, maxBytes int) string {
		for len(s) > maxBytes {
			_, sz := utf8.DecodeLastRuneInString(s)
			if sz <= 0 {
				break
			}
			s = s[:len(s)-sz]
		}
		return s
	}
	maxStem := 255 - len(ext) - len(suffix)
	if maxStem < 1 {
		ext = ""
		stem = orig
		maxStem = 255 - len(suffix)
	}
	stem = trimStem(stem, maxStem)
	if stem == "" && ext != "" {
		ext = ""
		stem = trimStem(orig, 255-len(suffix))
	}
	if stem == "" {
		stem = "file"
	}
	return stem + suffix + ext
}
func sanitizeConflictActor(raw string) string {
	var b strings.Builder
	lastSpace := true
	runes := 0
	for _, r := range strings.TrimSpace(raw) {
		if r == '/' || r == '\\' || r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
			r == '\u202a' || r == '\u202b' || r == '\u202c' || r == '\u202d' || r == '\u202e' ||
			r == '\u2066' || r == '\u2067' || r == '\u2068' || r == '\u2069' {
			r = ' '
		}
		if r == ' ' || r == '\t' {
			if !lastSpace && runes < 32 {
				b.WriteByte(' ')
				lastSpace = true
				runes++
			}
			continue
		}
		if runes >= 32 {
			break
		}
		b.WriteRune(r)
		lastSpace = false
		runes++
	}
	s := strings.TrimSpace(b.String())
	if s == "" || s == "." || s == ".." {
		return "用户"
	}
	return s
}
func conflictCopyName(orig, displayName string, ts time.Time, seq int) string {
	ext := path.Ext(orig)
	if ext == orig {
		ext = ""
	}
	stem := strings.TrimSuffix(orig, ext)
	actor := sanitizeConflictActor(displayName)
	tsStr := ts.UTC().Format("2006-01-02 1504")
	var suffix string
	if seq <= 0 {
		suffix = fmt.Sprintf(" (冲突副本 %s %s)", actor, tsStr)
	} else {
		suffix = fmt.Sprintf(" (冲突副本 %s %s %d)", actor, tsStr, seq+1)
	}
	trimStem := func(s string, maxBytes int) string {
		for len(s) > maxBytes {
			_, sz := utf8.DecodeLastRuneInString(s)
			if sz <= 0 {
				break
			}
			s = s[:len(s)-sz]
		}
		return s
	}
	maxStem := 255 - len(ext) - len(suffix)
	if maxStem < 1 {
		ext = ""
		stem = orig
		maxStem = 255 - len(suffix)
	}
	stem = trimStem(stem, maxStem)
	if stem == "" && ext != "" {
		ext = ""
		stem = trimStem(orig, 255-len(suffix))
	}
	if stem == "" {
		stem = "file"
	}
	return nameOK(stem + suffix + ext)
}
func (c *request) resolveUploadTarget(owner, parent, origName, conflictMode, matchVersion string) (fileID, finalName string, conflictCopy bool, conflictOf string) {
	match := strings.Trim(strings.TrimSpace(matchVersion), `"`)
	findLive := func(candidate string) M {
		return c.one(`select f.id,f.kind,coalesce(v.id,'') version_id
			from files f
			left join lateral (select id from versions where file=f.id order by seq desc limit 1) v on true
			where f.owner=$1 and coalesce(f.parent,'')=$2 and lower(f.name)=lower($3) and f.deleted is null`, owner, parent, candidate)
	}
	x := findLive(origName)
	// Mode 1: strict HTTP If-Match precondition without explicit conflict=overwrite (preserves 412 API contract).
	if match != "" && conflictMode == "" {
		if x == nil || x.s("kind") != "file" || x.s("version_id") != match {
			fail(412, "version", "目标版本已变化")
		}
		c.change(owner, x.s("id"), "overwrite")
		return x.s("id"), origName, false, ""
	}
	// Mode 2: FILE-07 overwrite with If-Match; on version mismatch save a conflict copy instead of overwriting.
	if match != "" && conflictMode == "overwrite" {
		if x == nil {
			return c.newNode(owner, parent, origName, "file"), origName, false, ""
		}
		if x.s("kind") == "file" && x.s("version_id") == match {
			c.change(owner, x.s("id"), "overwrite")
			return x.s("id"), origName, false, ""
		}
		actorRow := c.one("select coalesce(nullif(display_name,''),username,'') name from users where id=$1", c.uid)
		actorName := ""
		if actorRow != nil {
			actorName = actorRow.s("name")
		}
		now := time.Now().UTC()
		for seq := 0; ; seq++ {
			cand := conflictCopyName(origName, actorName, now, seq)
			if findLive(cand) == nil {
				return c.newNode(owner, parent, cand, "file"), cand, true, x.s("id")
			}
		}
	}
	// Mode 3 & 4: no If-Match (empty, rename, or legacy unconditional overwrite).
	if x == nil {
		return c.newNode(owner, parent, origName, "file"), origName, false, ""
	}
	if conflictMode == "rename" {
		for i := 1; ; i++ {
			cand := safeRenameNode(origName, "file", i)
			if findLive(cand) == nil {
				return c.newNode(owner, parent, cand, "file"), cand, false, ""
			}
		}
	}
	if conflictMode == "overwrite" && x.s("kind") == "file" {
		c.change(owner, x.s("id"), "overwrite")
		return x.s("id"), origName, false, ""
	}
	failExtra(409, "conflict", "名称重复", M{
		"conflictId":        x.s("id"),
		"conflictKind":      x.s("kind"),
		"conflictVersionId": x.s("version_id"),
	})
	return "", "", false, ""
}
func (c *request) tryMutateItem(file, act string, opts M) (meta M, revoked int, errProb *problem) {
	rbLen := len(c.rollback)
	notifLen := len(c.db.pendingNotifs)
	changeLen := len(c.db.pendingChanges)
	c.rows("SAVEPOINT batch_item")
	defer func() {
		if x := recover(); x != nil {
			var p problem
			switch v := x.(type) {
			case problem:
				p = v
			case problemDetail:
				p = v.problem
			default:
				panic(x)
			}
			if p.code == "database" {
				panic(x)
			}
			for i := len(c.rollback) - 1; i >= rbLen; i-- {
				c.rollback[i]()
			}
			c.rollback = c.rollback[:rbLen]
			c.db.pendingNotifs = c.db.pendingNotifs[:notifLen]
			c.db.pendingChanges = c.db.pendingChanges[:changeLen]
			c.rows("ROLLBACK TO SAVEPOINT batch_item")
			c.rows("RELEASE SAVEPOINT batch_item")
			errProb = &p
		}
	}()
	_, revoked, meta = c.mutateItem(file, act, opts)
	c.rows("RELEASE SAVEPOINT batch_item")
	return meta, revoked, nil
}
func (c *request) mutate(file, act string) any {
	res, _, _ := c.mutateItem(file, act, c.data)
	return res
}
func (c *request) mutateItem(file, act string, m M) (any, int, M) {
	if m == nil {
		m = M{}
	}
	f := c.node(file, act == "restore" || act == "purge")
	owner := f.s("ownerId")
	if act == "favorite" || act == "unfavorite" || act == "edit" && m.has("favorite") {
		favAct := "unfavorite"
		if act == "favorite" || act == "edit" && m.b("favorite") {
			favAct = "favorite"
			c.rows("insert into favorites(uid,file,created) values($1,$2,now()) on conflict(uid,file) do nothing", c.uid, file)
		} else {
			c.rows("delete from favorites where uid=$1 and file=$2", c.uid, file)
		}
		favRow := c.one("insert into changes(owner,file,actor,action) values($1,'',$2,$3) returning id", c.uid, c.uid, favAct)
		var favCID int64
		if favRow != nil {
			favCID = favRow.n("id")
		}
		c.db.queueFileChange(c.uid, favCID, "favorite", false)
		if act != "edit" || !m.has("name") && !m.has("parentId") {
			node := clean(c.node(file, false))
			return node, 0, M{"id": node.s("id"), "favorite": node.b("favorite")}
		}
	}
	if act != "copy" {
		writable(f)
		if file == f.s("scope") {
			deny()
		}
	}
	switch act {
	case "delete":
		c.checkFileGuards(f, m, false)
		under := c.shareesUnder(file)
		c.change(owner, file, act)
		for _, su := range under {
			if su != owner {
				c.change(su, "", "share-revoked")
			}
		}
		oldParent := f.s("parentId")
		delRow := c.one("update files set deleted=clock_timestamp(),deleted_by=$2 where id=$1 returning deleted", file, c.uid)
		revokedRows := c.rows("update links set revoked=now(),token_cipher='' where revoked is null and file in(select id from tree where $1=any(ids)) returning (expires is null or expires>now()) and (cap=0 or downloads<cap) active", file)
		revoked := 0
		if owner == c.uid {
			for _, rr := range revokedRows {
				if rr.b("active") {
					revoked++
				}
			}
		}
		meta := M{
			"id":        file,
			"name":      f.s("name"),
			"parentId":  oldParent,
			"deletedAt": delRow.s("deleted"),
			"versionId": f.s("versionId"),
		}
		return nil, revoked, meta
	case "purge":
		if owner != c.uid {
			deny()
		}
		c.checkFileGuards(f, m, true)
		affected := map[string]bool{}
		for _, su := range c.shareesCovering(file) {
			affected[su] = true
		}
		for _, su := range c.shareesUnder(file) {
			affected[su] = true
		}
		c.change(owner, file, act)
		c.rows("delete from files where id=$1", file)
		for su := range affected {
			if su != owner {
				c.change(su, "", "share-revoked")
			}
		}
		return nil, 0, nil
	case "restore":
		conflictMode := m.s("conflict")
		undoMode := m.b("undo")
		if conflictMode != "" && conflictMode != "rename" {
			bad()
		}
		if undoMode && conflictMode != "" {
			bad()
		}
		c.checkFileGuards(f, m, true)
		origParent := f.s("parentId")
		targetParent := origParent
		restoredToFallback := false
		if origParent != "" {
			parentAlive := c.one("select id from tree where id=$1 and kind='folder' and not trashed", origParent) != nil
			if !parentAlive {
				if undoMode {
					fail(409, "parent_missing", "无法撤销：原文件夹已不存在或已移入回收站")
				}
				targetParent = f.s("scope")
				restoredToFallback = true
			}
		}
		if targetParent != "" {
			dest := c.folder(targetParent)
			writable(dest)
			if owner != dest.s("ownerId") || f.s("scope") != dest.s("scope") {
				deny()
			}
		} else if f.s("scope") != "" {
			deny()
		}
		origName := f.s("name")
		targetName := origName
		renamedFrom := ""
		hasCollision := func(cand string) bool {
			return c.one("select id from files where owner=$1 and coalesce(parent,'')=$2 and lower(name)=lower($3) and deleted is null and id<>$4 limit 1", owner, targetParent, cand, file) != nil
		}
		if hasCollision(targetName) {
			if conflictMode != "rename" {
				conflict()
			}
			found := false
			for i := 1; i <= 10000; i++ {
				cand := safeRenameNode(origName, f.s("kind"), i)
				if !hasCollision(cand) {
					targetName = cand
					renamedFrom = origName
					found = true
					break
				}
			}
			if !found {
				conflict()
			}
		}
		beforeCover := map[string]bool{}
		for _, su := range c.shareesCovering(file) {
			beforeCover[su] = true
		}
		cid := c.change(owner, file, act)
		c.rows("update files set deleted=null,deleted_by=null,parent=nullif($2,''),name=$3,updated=clock_timestamp() where id=$1", file, targetParent, targetName)
		if targetParent != origParent {
			for _, su := range c.shareesCovering(file) {
				if !beforeCover[su] {
					c.db.queueFileChange(su, cid, "change", false)
				}
			}
		}
		for _, su := range c.shareesUnder(file) {
			if su != owner && !beforeCover[su] {
				c.change(su, "", "change")
			}
		}
		node := clean(c.node(file, false))
		if renamedFrom != "" {
			node["renamedFrom"] = renamedFrom
		}
		if restoredToFallback {
			node["restoredToFallback"] = true
		}
		meta := M{
			"id":                 node.s("id"),
			"name":               node.s("name"),
			"parentId":           node.s("parentId"),
			"updatedAt":          node.s("updatedAt"),
			"versionId":          node.s("versionId"),
			"restoredToFallback": restoredToFallback,
		}
		if renamedFrom != "" {
			meta["renamedFrom"] = renamedFrom
		}
		return node, 0, meta
	case "copy", "move", "edit":
		origFileID := file
		conflictMode := m.s("conflict")
		undoMode := m.b("undo")
		isPureRename := act == "edit" && !m.has("parentId")
		if isPureRename {
			if conflictMode != "" || undoMode {
				bad()
			}
		} else if act == "copy" {
			if undoMode {
				bad()
			}
			if conflictMode != "" && conflictMode != "rename" && conflictMode != "skip" && conflictMode != "overwrite" && conflictMode != "fail" {
				bad()
			}
		} else {
			if conflictMode != "" && conflictMode != "rename" && conflictMode != "skip" && conflictMode != "overwrite" && conflictMode != "fail" {
				bad()
			}
			if undoMode && conflictMode != "" && conflictMode != "fail" {
				bad()
			}
		}
		if act != "copy" {
			c.checkFileGuards(f, m, false)
		}
		oldParent := f.s("parentId")
		parent := m.s("parentId")
		if !m.has("parentId") && act == "edit" {
			parent = oldParent
		}
		effectiveConflict := conflictMode
		if undoMode {
			effectiveConflict = "fail"
		} else if effectiveConflict == "" {
			if act != "copy" && parent == oldParent {
				effectiveConflict = "fail"
			} else {
				effectiveConflict = "rename"
			}
		}
		dest := c.folder(parent)
		writable(dest)
		destOwner := dest.s("ownerId")
		if act == "copy" {
			if owner != destOwner {
				return c.admitSingleCrossOwnerCopy(file, m)
			}
		} else {
			if owner != destOwner || f.s("scope") != dest.s("scope") {
				deny()
			}
		}
		if parent != "" && c.one("select id from tree where id=$1 and $2=any(ids)", parent, file) != nil {
			fail(400, "invalid_target", "不能将文件夹移动或复制到自身或其子文件夹中")
		}
		name := f.s("name")
		if m.has("name") {
			name = nameOK(m.s("name"))
		}
		origName := name
		renamedFrom := ""
		overwriteTarget := ""
		excludeID := file
		if act == "copy" {
			excludeID = ""
		}
		findCollision := func(cand string) M {
			return c.one("select id,name,kind from files where owner=$1 and coalesce(parent,'')=$2 and lower(name)=lower($3) and deleted is null and id<>$4 limit 1", destOwner, parent, cand, excludeID)
		}
		if existing := findCollision(name); existing != nil {
			switch effectiveConflict {
			case "fail":
				conflict()
			case "skip":
				skipMeta := M{
					"id":           file,
					"name":         f.s("name"),
					"parentId":     oldParent,
					"oldParentId":  oldParent,
					"skipped":      true,
					"conflictWith": existing.s("id"),
				}
				return skipMeta, 0, skipMeta
			case "rename":
				found := false
				for i := 1; i <= 10000; i++ {
					cand := safeRenameNode(origName, f.s("kind"), i)
					if findCollision(cand) == nil {
						name = cand
						renamedFrom = origName
						found = true
						break
					}
				}
				if !found {
					conflict()
				}
			case "overwrite":
				if f.s("kind") != "file" || existing.s("kind") != "file" {
					fail(409, "conflict", "同名文件夹或类型不同的项目不支持覆盖，请改用自动改名或跳过")
				}
				if existing.s("id") == file {
					fail(400, "invalid_target", "不能将文件覆盖复制到自身")
				}
				overwriteTarget = existing.s("id")
			}
		}
		if act == "copy" {
			if overwriteTarget != "" {
				targetNode := c.node(overwriteTarget, false)
				writable(targetNode)
				srcBlob := f.s("blob")
				if srcBlob == "" {
					bad()
				}
				newVer := c.version(overwriteTarget, srcBlob)
				c.copyMediaMetadata(f.s("versionId"), overwriteTarget, newVer, srcBlob)
				c.quota(destOwner, 0)
				c.change(destOwner, overwriteTarget, "overwrite")
				node := clean(c.node(overwriteTarget, false))
				node["overwritten"] = true
				node["sourceId"] = origFileID
				meta := M{
					"id":          node.s("id"),
					"sourceId":    origFileID,
					"name":        node.s("name"),
					"parentId":    node.s("parentId"),
					"updatedAt":   node.s("updatedAt"),
					"versionId":   node.s("versionId"),
					"overwritten": true,
				}
				return node, 0, meta
			}
			subSize := c.one("select coalesce(sum(coalesce(size,0)),0) n from tree where $1=any(ids) and not trashed and kind='file'", file).n("n")
			if subSize > 0 {
				c.quota(destOwner, subSize)
			}
			c.change(owner, file, act)
			files := c.rows("select id,parent,name,kind,blob,version_id from tree where $1=any(ids) and not trashed order by cardinality(ids)", file)
			mapping := map[string]string{}
			for _, v := range files {
				par, n := mapping[v.s("parent")], v.s("name")
				if v.s("id") == file {
					par, n = parent, name
				}
				x := c.newNode(destOwner, par, n, v.s("kind"))
				mapping[v.s("id")] = x
				if v.s("blob") != "" {
					newVer := c.version(x, v.s("blob"))
					c.copyMediaMetadata(v.s("version_id"), x, newVer, v.s("blob"))
				}
			}
			file = mapping[file]
			c.quota(destOwner, 0)
			node := clean(c.node(file, false))
			if renamedFrom != "" {
				node["renamedFrom"] = renamedFrom
			}
			meta := M{
				"id":        node.s("id"),
				"sourceId":  origFileID,
				"name":      node.s("name"),
				"parentId":  node.s("parentId"),
				"updatedAt": node.s("updatedAt"),
				"versionId": node.s("versionId"),
			}
			if renamedFrom != "" {
				meta["renamedFrom"] = renamedFrom
			}
			return node, 0, meta
		}
		if overwriteTarget != "" {
			targetNode := c.node(overwriteTarget, false)
			writable(targetNode)
			srcBlob := f.s("blob")
			if srcBlob == "" {
				bad()
			}
			beforeCover := map[string]bool{}
			for _, su := range c.shareesCovering(file) {
				beforeCover[su] = true
			}
			afterCover := map[string]bool{}
			for _, su := range c.shareesCovering(overwriteTarget) {
				afterCover[su] = true
			}
			revokedRows := c.rows("update links set revoked=now(),token_cipher='' where revoked is null and file=$1 returning (expires is null or expires>now()) and (cap=0 or downloads<cap) active", file)
			revoked := 0
			if owner == c.uid {
				for _, rr := range revokedRows {
					if rr.b("active") {
						revoked++
					}
				}
			}
			newVer := c.version(overwriteTarget, srcBlob)
			c.copyMediaMetadata(f.s("versionId"), overwriteTarget, newVer, srcBlob)
			c.change(owner, file, act)
			c.rows("delete from files where id=$1", file)
			c.quota(owner, 0)
			c.change(owner, overwriteTarget, "overwrite")
			for su := range beforeCover {
				if su != owner && !afterCover[su] {
					c.change(su, "", "share-revoked")
				}
			}
			node := clean(c.node(overwriteTarget, false))
			node["overwritten"] = true
			node["sourceId"] = origFileID
			meta := M{
				"id":          node.s("id"),
				"sourceId":    origFileID,
				"name":        node.s("name"),
				"oldParentId": oldParent,
				"parentId":    node.s("parentId"),
				"updatedAt":   node.s("updatedAt"),
				"versionId":   node.s("versionId"),
				"overwritten": true,
			}
			return node, revoked, meta
		}
		beforeCover := map[string]bool{}
		if parent != oldParent {
			for _, su := range c.shareesCovering(file) {
				beforeCover[su] = true
			}
		}
		cid := c.change(owner, file, act)
		if parent == oldParent {
			// FILE-03: pure rename updates name without altering content modification time.
			c.rows("update files set name=$2 where id=$1", file, name)
		} else {
			c.rows("update files set name=$2,parent=nullif($3,''),updated=clock_timestamp() where id=$1", file, name, parent)
		}
		if parent != oldParent {
			afterCover := map[string]bool{}
			for _, su := range c.shareesCovering(file) {
				afterCover[su] = true
				if !beforeCover[su] {
					c.db.queueFileChange(su, cid, "change", false)
				}
			}
			for su := range beforeCover {
				if su != owner && !afterCover[su] {
					c.change(su, "", "share-revoked")
				}
			}
		}
		node := clean(c.node(file, false))
		if renamedFrom != "" {
			node["renamedFrom"] = renamedFrom
		}
		meta := M{
			"id":          node.s("id"),
			"name":        node.s("name"),
			"oldParentId": oldParent,
			"parentId":    node.s("parentId"),
			"updatedAt":   node.s("updatedAt"),
			"versionId":   node.s("versionId"),
		}
		if renamedFrom != "" {
			meta["renamedFrom"] = renamedFrom
		}
		return node, 0, meta
	default:
		bad()
	}
	return nil, 0, nil
}
func (c *request) versions(file, version, op string) any {
	f := c.node(file, false)
	if c.method == "GET" {
		vrows := c.rows(`select v.id,v.author,coalesce(nullif(u.display_name,''),u.username,'') "authorName",v.created "createdAt",b.size,b.hash,b.id blob,b.pool,v.id=$2 "current" from versions v join blobs b on v.blob=b.id left join users u on u.id=v.author where v.file=$1 order by seq desc`, file, f.s("versionId"))
		c.db.annotateContentAvailability(vrows, func(M) bool { return true })
		for _, vr := range vrows {
			delete(vr, "blob")
			delete(vr, "pool")
		}
		return list(vrows)
	}
	writable(f)
	v := require(c.one("select blob from versions where file=$1 and id=$2", file, version))
	if c.method == "POST" && op == "restore" {
		newVer := c.version(file, v.s("blob"))
		c.copyMediaMetadata(version, file, newVer, v.s("blob"))
		c.quota(f.s("ownerId"), 0)
	} else if c.method == "DELETE" && version != f.s("versionId") {
		c.rows("delete from versions where id=$1", version)
	} else {
		bad()
	}
	c.change(f.s("ownerId"), file, "version")
	return nil
}
func rename(name string, i int) string {
	ext := path.Ext(name)
	return fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext)
}
