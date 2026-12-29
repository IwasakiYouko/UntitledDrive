// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	_ "embed"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed migrations/pages_001.sql
var pagesMigration string

//go:embed migrations/pages_002.sql
var pagesHistoryMigration string

//go:embed migrations/pages_003.sql
var pagesBuiltinMigration string

const (
	officialProjectName = "UntitledDrive"
	officialProjectURL  = "https://github.com/IwasakiYouko/UntitledDrive"
	officialLicenseID   = "AGPL-3.0-only"
	officialLicenseFull = "GNU Affero General Public License v3.0 only"
	maxPageTitleRunes   = 120
	maxPageBodyRunes    = 5000
)

var pageLangOrder = []string{"zh", "en", "ja"}

func (d *db) pagesSchema() {
	for _, rev := range []int64{9, 14, 15} {
		d.applyStorageRevision(rev)
	}
	d.syncBuiltinLegalPages(false)
}

var builtinLegalBodiesProvider = defaultBuiltinLegalBodies

func defaultBuiltinLegalBodies(slug string) M {
	switch slug {
	case "privacy":
		return M{
			"zh": "- 账号与文件数据：本站点仅在运营者管理的服务器及已配置存储池内保存账号信息、文件与版本、站内共享与分享链接记录；不提供端到端加密。\n- 访问记录与 Cookie：登录与加密分享解锁使用必要的功能 Cookie；公开分享页会按站点设置记录访问时间、操作、来源地址（可在后台开启截断）与浏览器类型。\n- 语言偏好：未手动选择语言时仅按当前浏览器请求匹配界面语言，不保存浏览器语言列表。",
			"en": "- Account & file data: accounts, files, versions, shares, and link records are stored on servers and storage pools managed by the site operator; end-to-end encryption is not provided.\n- Visit logs & cookies: essential functional cookies are used for sessions and encrypted-share unlock; public share pages log visit time, action, source IP (truncatable in admin settings), and browser type.\n- Language preference: automatic language selection matches the browser language without storing browser language lists.",
			"ja": "- アカウント・ファイルデータ：アカウント、ファイル、履歴、共有記録は運営者が管理するサーバーとストレージに保存されます（エンドツーエンド暗号化は非対応）。\n- アクセス記録とCookie：ログインと保護共有解除に必要な機能Cookieを使用します。公開共有では日時・操作・接続元IP（設定により短縮可）・ブラウザ種別を記録します。\n- 言語設定：「自動」時はブラウザ言語に合わせるのみで、ブラウザの言語一覧は保存しません。",
		}
	case "terms":
		return M{
			"zh": "- 服务提供方：本站点由站点运营者独立运行与管理；UntitledDrive 软件作者不是本站点的服务提供者。\n- 账号与内容责任：请妥善保管登录凭据，确保上传与分享的内容拥有合法权利且不违反适用法律；对外分享后的已下载内容无法单方收回。\n- 配额、可用性与备份：站点受空间配额与服务器资源限制，不默认提供异地自动备份，重要文件请自行保留额外备份。\n- 责任边界：本提示不排除法律不允许排除的责任。",
			"en": "- Service provider: this site is independently operated by its site operator; the UntitledDrive software authors are not the service provider.\n- Account & content responsibility: safeguard your credentials and ensure you have rights to upload and share content; already downloaded shared content cannot be recalled.\n- Quotas, availability & backups: storage quotas and server limits apply; automatic off-site backup is not assumed, so keep separate copies of important files.\n- Liability boundary: nothing in this notice excludes liability that cannot be excluded by law.",
			"ja": "- サービス提供者：本サイトは運営者が独自に運用しています。UntitledDrive の開発者はサービス提供者ではありません。\n- アカウントと内容の責任：認証情報を適切に管理し、正当な権利のある内容のみ保存・共有してください。共有先でダウンロード済みの内容は回収できません。\n- 容量・可用性・バックアップ：容量制限があり、遠隔地自動バックアップは前提とされていません。重要なデータは別途バックアップしてください。\n- 責任の範囲：法律上排除できない責任は免除されません。",
		}
	default:
		return M{}
	}
}

func currentBuiltinLegal(slug string) (string, M) {
	if !pageSupportsHistoryAndSchedule(slug) {
		return "", M{}
	}
	raw := builtinLegalBodiesProvider(slug)
	out := M{}
	var canonical strings.Builder
	canonical.WriteString(slug)
	for _, l := range pageLangOrder {
		v := raw.s(l)
		out[l] = v
		canonical.WriteString("\x00")
		canonical.WriteString(l)
		canonical.WriteString("\x00")
		canonical.WriteString(v)
	}
	return "builtin-" + digest(canonical.String())[:12], out
}

func legalSlugLabelZh(slug string) string {
	switch slug {
	case "privacy":
		return "隐私政策"
	case "terms":
		return "服务条款"
	default:
		return slug
	}
}

func splitDiffLines(s string) []string {
	norm := strings.ReplaceAll(s, "\r\n", "\n")
	if norm == "" {
		return nil
	}
	return strings.Split(norm, "\n")
}

// computeLineDiff builds a deterministic offline line-by-line diff between oldText and newText.
func computeLineDiff(oldText, newText string) []M {
	a := splitDiffLines(oldText)
	b := splitDiffLines(newText)
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return []M{}
	}
	if n*m > 160000 {
		out := make([]M, 0, n+m)
		for _, line := range a {
			out = append(out, M{"op": "remove", "line": line})
		}
		for _, line := range b {
			out = append(out, M{"op": "add", "line": line})
		}
		return out
	}
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	out := make([]M, 0, n+m)
	i, j := 0, 0
	for i < n && j < m {
		if a[i] == b[j] {
			out = append(out, M{"op": "equal", "line": a[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			out = append(out, M{"op": "remove", "line": a[i]})
			i++
		} else {
			out = append(out, M{"op": "add", "line": b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, M{"op": "remove", "line": a[i]})
	}
	for ; j < m; j++ {
		out = append(out, M{"op": "add", "line": b[j]})
	}
	return out
}

// syncBuiltinLegalPages records the running binary's built-in legal copy fingerprint in page_builtin_state.
// Fresh installs and unpublished pages never trigger update notices. On upgrades where built-in legal copy
// genuinely changed for an already-published page, published content, drafts, scheduled versions, and
// users.accepted_terms_* remain untouched while superadmins receive a single deduplicated notice per revision.
func (d *db) syncBuiltinLegalPages(allowNotify bool) {
	for _, slug := range []string{"privacy", "terms"} {
		curRev, curBodies := currentBuiltinLegal(slug)
		curJSON := jsonStr(curBodies)
		pageRow := d.one("select published,builtin_rev from pages where slug=$1", slug)
		published := pageRow != nil && pageRow.b("published")
		st := d.one("select current_rev,current_bodies,previous_rev,previous_bodies,acked_rev,notified_rev from page_builtin_state where slug=$1", slug)
		if st == nil {
			d.rows(`insert into page_builtin_state(slug,current_rev,current_bodies,previous_rev,previous_bodies,acked_rev,notified_rev,updated)
				values($1,$2,$3::jsonb,'','{}'::jsonb,$2,'',now())`,
				slug, curRev, curJSON)
			if published && pageRow.s("builtin_rev") == "" {
				d.rows("update pages set builtin_rev=$2,builtin_bodies=$3::jsonb where slug=$1 and published and builtin_rev=''",
					slug, curRev, curJSON)
			}
			continue
		}
		storedCurRev := st.s("current_rev")
		ackedRev := st.s("acked_rev")
		notifiedRev := st.s("notified_rev")
		if storedCurRev != curRev {
			prevRev := storedCurRev
			prevJSON := jsonStr(decodePageMap(st["current_bodies"]))
			if !published {
				ackedRev = curRev
			}
			d.rows(`update page_builtin_state
				set previous_rev=$2,
					previous_bodies=$3::jsonb,
					current_rev=$4,
					current_bodies=$5::jsonb,
					acked_rev=$6,
					updated=now()
				where slug=$1`,
				slug, prevRev, prevJSON, curRev, curJSON, ackedRev)
		} else if !published && ackedRev != curRev {
			ackedRev = curRev
			d.rows("update page_builtin_state set acked_rev=$2,updated=now() where slug=$1", slug, curRev)
		}
		if published && pageRow.s("builtin_rev") == "" {
			// Preserve the previously active built-in text if known, else current baseline.
			snapRev := st.s("current_rev")
			snapBodies := decodePageMap(st["current_bodies"])
			if snapRev == "" || len(snapBodies) == 0 {
				snapRev = curRev
				snapBodies = curBodies
			}
			d.rows("update pages set builtin_rev=$2,builtin_bodies=$3::jsonb where slug=$1 and published and builtin_rev=''",
				slug, snapRev, jsonStr(snapBodies))
		}
		if allowNotify && published && ackedRev != curRev && notifiedRev != curRev {
			marked := d.one("update page_builtin_state set notified_rev=$2,updated=now() where slug=$1 and notified_rev<>$2 returning slug", slug, curRev)
			if marked != nil {
				d.notifyRole("superadmin", fmt.Sprintf("软件更新带来了新版「%s」默认正文，网站已发布内容保持不变，请前往「站点页面」查看差异后决定是否更新", legalSlugLabelZh(slug)))
			}
		}
	}
}

func (d *db) pendingLegalBuiltinSlugs() []string {
	rows := d.rows(`select s.slug
		from page_builtin_state s
		join pages p on p.slug=s.slug
		where p.published and s.current_rev<>'' and s.acked_rev<>s.current_rev
		order by s.slug`)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.s("slug"))
	}
	return out
}

func (c *request) buildBuiltinUpdateView(slug string, published bool, pubBuiltinRev string, pubBuiltinBodies M) M {
	if c.role != "superadmin" || !published || !pageSupportsHistoryAndSchedule(slug) {
		return nil
	}
	st := c.one(`select current_rev,current_bodies,previous_rev,previous_bodies,acked_rev,acked_at "ackedAt",acked_by "ackedBy",updated "updatedAt" from page_builtin_state where slug=$1`, slug)
	if st == nil {
		return nil
	}
	curRev := st.s("current_rev")
	ackedRev := st.s("acked_rev")
	if curRev == "" || ackedRev == curRev {
		return nil
	}
	curBodies := decodePageMap(st["current_bodies"])
	if len(curBodies) == 0 {
		_, curBodies = currentBuiltinLegal(slug)
	}
	baseRev := pubBuiltinRev
	baseBodies := pubBuiltinBodies
	if len(baseBodies) == 0 {
		baseRev = st.s("previous_rev")
		baseBodies = decodePageMap(st["previous_bodies"])
	}
	diffByLang := M{}
	changedLangs := []string{}
	for _, l := range pageLangOrder {
		oldStr := baseBodies.s(l)
		newStr := curBodies.s(l)
		diffByLang[l] = computeLineDiff(oldStr, newStr)
		if oldStr != newStr {
			changedLangs = append(changedLangs, l)
		}
	}
	return M{
		"available":         true,
		"slug":              slug,
		"currentRevision":   curRev,
		"previousRevision":  st.s("previous_rev"),
		"publishedRevision": baseRev,
		"previousBodies":    baseBodies,
		"currentBodies":     curBodies,
		"changedLanguages":  changedLangs,
		"diff":              diffByLang,
		"updatedAt":         st.s("updatedAt"),
	}
}

func pageSupportsHistoryAndSchedule(slug string) bool {
	return slug == "privacy" || slug == "terms"
}

var (
	acceptLangTagRe = regexp.MustCompile(`^[A-Za-z]{1,8}(?:[-_][A-Za-z0-9]{1,8})*$`)
	acceptLangQRe   = regexp.MustCompile(`^(?:0(?:\.[0-9]{0,3})?|1(?:\.0{0,3})?)$`)
)

func addVaryHeader(h http.Header, tokens ...string) {
	if h == nil {
		return
	}
	existing := map[string]bool{}
	for _, raw := range h.Values("Vary") {
		for _, part := range strings.Split(raw, ",") {
			if tok := strings.ToLower(strings.TrimSpace(part)); tok != "" {
				existing[tok] = true
			}
		}
	}
	for _, tok := range tokens {
		low := strings.ToLower(strings.TrimSpace(tok))
		if low != "" && !existing[low] {
			h.Add("Vary", tok)
			existing[low] = true
		}
	}
}

// parsePageLangFromAccept implements LANG-02 RFC 9110 Accept-Language negotiation:
// case-insensitive zh*/en*/ja*, highest q-weight wins (ties keep earliest order),
// q=0 entries are excluded, and wildcard '*' or malformed tags/weights are ignored.
func parsePageLangFromAccept(header string) string {
	bestLang := ""
	bestQ := -1.0
	for _, part := range strings.Split(header, ",") {
		seg := strings.TrimSpace(part)
		if seg == "" {
			continue
		}
		fields := strings.Split(seg, ";")
		tag := strings.TrimSpace(fields[0])
		if tag == "" || tag == "*" || !acceptLangTagRe.MatchString(tag) {
			continue
		}
		q := 1.0
		malformed := false
		for _, param := range fields[1:] {
			p := strings.TrimSpace(param)
			if p == "" {
				continue
			}
			k, v, ok := strings.Cut(p, "=")
			if !ok {
				malformed = true
				break
			}
			if strings.EqualFold(strings.TrimSpace(k), "q") {
				qv := strings.TrimSpace(v)
				if !acceptLangQRe.MatchString(qv) {
					malformed = true
					break
				}
				parsed, err := strconv.ParseFloat(qv, 64)
				if err != nil || parsed < 0 || parsed > 1 {
					malformed = true
					break
				}
				q = parsed
			}
		}
		if malformed || q <= 0 {
			continue
		}
		if l := normalizePageLang(tag); l != "" && q > bestQ {
			bestLang = l
			bestQ = q
		}
	}
	return bestLang
}

func detectedSiteLocale(acceptLang, fallbackLocale string) string {
	toLocale := func(code string) string {
		switch code {
		case "ja":
			return "ja"
		case "en":
			return "en"
		case "zh":
			return "zh-CN"
		default:
			return ""
		}
	}
	if l := toLocale(parsePageLangFromAccept(acceptLang)); l != "" {
		return l
	}
	if l := toLocale(normalizePageLang(fallbackLocale)); l != "" {
		return l
	}
	return "zh-CN"
}

func (d *db) snapshotOperatorPublic() M {
	row := d.one(`select title,body,titles,bodies,updated "updatedAt",published from pages where slug='operator'`)
	if row == nil || !row.b("published") {
		return M{"configured": false}
	}
	titles := decodePageMap(row["titles"])
	bodies := decodePageMap(row["bodies"])
	legTitle, legBody := row.s("title"), row.s("body")
	if len(titles) == 0 && len(bodies) == 0 && legTitle == "" && legBody == "" {
		return M{"configured": false}
	}
	return M{
		"configured":  true,
		"updatedAt":   row.s("updatedAt"),
		"titles":      titles,
		"bodies":      bodies,
		"legacyTitle": legTitle,
		"legacyBody":  legBody,
	}
}

// backfillLivePageVersion preserves any already-published privacy/terms row in page_versions
// (including rows seeded directly into pages) before advancing to a newer version.
func (d *db) backfillLivePageVersion(slug string) {
	if !pageSupportsHistoryAndSchedule(slug) {
		return
	}
	cur := d.one(`select title,body,version,updated,effective_at "effectiveAt",published,titles,bodies,builtin_rev,builtin_bodies from pages where slug=$1`, slug)
	if cur == nil || !cur.b("published") || cur.n("version") < 1 {
		return
	}
	eff := fallback(cur.s("effectiveAt"), cur.s("updated"))
	d.rows(`insert into page_versions(slug,version,state,title,body,titles,bodies,effective_at,published_by,notify_all,notified_at,operator_snapshot,created,activated_at,builtin_rev,builtin_bodies)
		values($1,$2,'published',$3,$4,$5::jsonb,$6::jsonb,$7::timestamptz,'',false,null,'{}'::jsonb,$8::timestamptz,$8::timestamptz,$9,$10::jsonb)
		on conflict do nothing`,
		slug, cur.n("version"), cur.s("title"), cur.s("body"),
		jsonStr(decodePageMap(cur["titles"])), jsonStr(decodePageMap(cur["bodies"])),
		eff, cur.s("updated"), cur.s("builtin_rev"), jsonStr(decodePageMap(cur["builtin_bodies"])))
}

// activateDueScheduledPages transitions due scheduled legal versions (effective_at <= now())
// to published atomically. Caller must hold pg_advisory_xact_lock(915277) inside an active transaction.
func (d *db) activateDueScheduledPages() int {
	due := d.rows(`select id,slug,version,title,body,titles,bodies,effective_at "effectiveAt",published_by "publishedBy",notify_all "notifyAll",builtin_rev,builtin_bodies
		from page_versions
		where state='scheduled' and effective_at<=now()
		order by effective_at asc, version asc`)
	activated := 0
	for _, row := range due {
		slug := row.s("slug")
		ver := row.n("version")
		d.backfillLivePageVersion(slug)
		opSnap := d.snapshotOperatorPublic()
		upd := d.one(`update page_versions
			set state='published',
				activated_at=now(),
				operator_snapshot=$2::jsonb,
				notified_at=case when notify_all then now() else null end
			where id=$1 and state='scheduled'
			returning id`, row.n("id"), jsonStr(opSnap))
		if upd == nil {
			continue
		}
		titlesJSON := jsonStr(decodePageMap(row["titles"]))
		bodiesJSON := jsonStr(decodePageMap(row["bodies"]))
		bRev := row.s("builtin_rev")
		bBodiesJSON := jsonStr(decodePageMap(row["builtin_bodies"]))
		// Activate into live pages without discarding any newer private draft saved after scheduling.
		d.rows(`insert into pages(slug,title,body,version,updated,published,titles,bodies,effective_at,builtin_rev,builtin_bodies)
			values($1,$2,$3,$4,now(),true,$5::jsonb,$6::jsonb,$7::timestamptz,$8,$9::jsonb)
			on conflict(slug) do update set
				title=excluded.title,
				body=excluded.body,
				version=excluded.version,
				updated=now(),
				published=true,
				titles=excluded.titles,
				bodies=excluded.bodies,
				effective_at=excluded.effective_at,
				builtin_rev=case when excluded.builtin_rev<>'' then excluded.builtin_rev else pages.builtin_rev end,
				builtin_bodies=case when excluded.builtin_rev<>'' then excluded.builtin_bodies else pages.builtin_bodies end`,
			slug, row.s("title"), row.s("body"), ver, titlesJSON, bodiesJSON, row.s("effectiveAt"), bRev, bBodiesJSON)
		if bRev != "" {
			d.rows(`update page_builtin_state set acked_rev=$2,acked_at=now(),acked_by=$3,updated=now() where slug=$1 and current_rev=$2`,
				slug, bRev, row.s("publishedBy"))
		}
		if row.b("notifyAll") {
			label := fallback(row.s("title"), slug)
			d.notifyAllUsers(label + " 新版本已生效")
		}
		actor := fallback(row.s("publishedBy"), "system")
		role := "system"
		if row.s("publishedBy") != "" {
			role = "superadmin"
		}
		summary := M{"version": ver, "effectiveAt": row.s("effectiveAt"), "notifyAll": row.b("notifyAll")}
		d.rows("insert into audit(actor,role,ip,action,target,result,summary) values($1,$2,'','page-publish-scheduled',$3,'success',$4::jsonb)",
			actor, role, slug, jsonStr(summary))
		activated++
	}
	return activated
}

func activateDueScheduledPagesStandalone() {
	defer func() { _ = recover() }()
	d := connect()
	defer d.close()
	d.rows("BEGIN")
	d.rows("select pg_advisory_xact_lock(915277)")
	d.activateDueScheduledPages()
	d.rows("COMMIT")
	d.flushNotifications()
}

func (c *request) ensureDuePagesActivated(writeLocked bool) {
	if c.one("select 1 x from page_versions where state='scheduled' and effective_at<=now() limit 1") == nil {
		return
	}
	if writeLocked {
		c.activateDueScheduledPages()
		return
	}
	activateDueScheduledPagesStandalone()
}

func (d *db) currentEffectiveTermsInfo() (int64, string) {
	row := d.one(`select version,published,coalesce(effective_at,updated) "effectiveAt" from pages where slug='terms'`)
	if row != nil && row.b("published") && row.n("version") >= 1 {
		return row.n("version"), row.s("effectiveAt")
	}
	return 0, ""
}

// pendingEffectiveTermsInfo reports the effective terms version and timestamp that apply now
// (including any due scheduled version with effective_at <= now()) without mutating state.
// Used only for read-only pre-checks prior to captcha verification; authoritative checks
// always run inside the commit transaction after activateDueScheduledPages().
func (d *db) pendingEffectiveTermsInfo() (int64, string) {
	if due := d.one(`select version,effective_at "effectiveAt" from page_versions where slug='terms' and state='scheduled' and effective_at<=now() order by effective_at desc, version desc limit 1`); due != nil {
		return due.n("version"), due.s("effectiveAt")
	}
	return d.currentEffectiveTermsInfo()
}

func (d *db) currentEffectiveTermsVersion() int64 {
	v, _ := d.currentEffectiveTermsInfo()
	return v
}

func (c *request) publicPages(rest string) any {
	addVaryHeader(c.w.Header(), "Accept-Language", "Cookie")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 1 {
		return c.publicPage(parts[0])
	}
	if len(parts) == 2 && parts[1] == "history" {
		return c.publicPageHistory(parts[0])
	}
	if len(parts) == 3 && parts[1] == "versions" {
		return c.publicPageVersion(parts[0], parts[2])
	}
	missing()
	return nil
}

func validPageSlug(slug string) bool {
	switch slug {
	case "about", "privacy", "terms", "operator":
		return true
	}
	return false
}

func normalizePageLang(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case s == "zh" || strings.HasPrefix(s, "zh-") || strings.HasPrefix(s, "zh_"):
		return "zh"
	case s == "en" || strings.HasPrefix(s, "en-") || strings.HasPrefix(s, "en_"):
		return "en"
	case s == "ja" || strings.HasPrefix(s, "ja-") || strings.HasPrefix(s, "ja_"):
		return "ja"
	default:
		return ""
	}
}

func pageFallbackOrder(reqLang, siteLocale string) []string {
	out := make([]string, 0, 4)
	seen := map[string]bool{}
	add := func(l string) {
		if l != "" && !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	add(normalizePageLang(reqLang))
	add(fallback(normalizePageLang(siteLocale), "zh"))
	for _, l := range pageLangOrder {
		add(l)
	}
	return out
}

func hasForbiddenPageRune(s string) bool {
	for _, r := range s {
		if r == 0 || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			return true
		}
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' {
			return true
		}
	}
	return false
}

func cleanPageText(raw string, maxRunes int, trimAll bool) string {
	if hasForbiddenPageRune(raw) {
		bad()
	}
	s := raw
	if trimAll {
		s = strings.TrimSpace(s)
	}
	if utf8.RuneCountInString(s) > maxRunes {
		bad()
	}
	return s
}

func cleanLocalizedPageMap(raw any, maxRunes int, trimAll bool) M {
	out := M{}
	if raw == nil {
		return out
	}
	src, ok := raw.(map[string]any)
	if !ok {
		bad()
	}
	for k, v := range src {
		if k != "zh" && k != "en" && k != "ja" {
			bad()
		}
		if v == nil {
			continue
		}
		str, ok := v.(string)
		if !ok {
			bad()
		}
		cleaned := cleanPageText(str, maxRunes, trimAll)
		if strings.TrimSpace(cleaned) != "" {
			out[k] = cleaned
		}
	}
	return out
}

func decodePageMap(v any) M {
	if m, ok := v.(map[string]any); ok && m != nil {
		return M(m)
	}
	return M{}
}

func resolveLocalizedPage(titles, bodies M, legacyTitle, legacyBody, reqLang, siteLocale string) (title, body, actualLang string, isFallback, isLegacy bool) {
	order := pageFallbackOrder(reqLang, siteLocale)
	want := normalizePageLang(reqLang)
	for _, l := range order {
		if titles.s(l) != "" {
			title = titles.s(l)
			break
		}
	}
	for _, l := range order {
		if bodies.s(l) != "" {
			body = bodies.s(l)
			actualLang = l
			isFallback = want != "" && actualLang != want
			break
		}
	}
	if title == "" {
		title = legacyTitle
	}
	if body == "" && len(bodies) == 0 && legacyBody != "" {
		body = legacyBody
		isLegacy = true
	} else if len(titles) == 0 && len(bodies) == 0 && (legacyTitle != "" || legacyBody != "") {
		isLegacy = true
	}
	if actualLang == "" && !isLegacy {
		for _, l := range order {
			if titles.s(l) != "" {
				actualLang = l
				isFallback = want != "" && actualLang != want
				break
			}
		}
	}
	return
}

func (c *request) privacyServices() M {
	oauthProviders := []string{}
	if c.settings("providers").b("enabled") {
		if os.Getenv("DRIVE_OAUTH_BASE") != "" {
			oauthProviders = append(oauthProviders, protocol())
		}
		for _, k := range []string{"wechat", "wechat-in", "qq", "alipay", "apple"} {
			if _, ok := vendors[k]; ok {
				oauthProviders = append(oauthProviders, k)
			}
		}
	}
	captchaSet := map[string]bool{}
	if routes, ok := c.settings("captcha")["routes"].(map[string]any); ok {
		for _, raw := range routes {
			name, _ := raw.(string)
			if name != "" && name != "local" && name != "image" {
				if _, configured := captchaProviders[name]; configured {
					captchaSet[name] = true
				}
			}
		}
	}
	captchaChannels := make([]string, 0, len(captchaSet))
	for name := range captchaSet {
		captchaChannels = append(captchaChannels, name)
	}
	sort.Strings(captchaChannels)

	remoteRows := c.rows("select distinct driver from pools where driver<>'local' order by driver")
	remoteTypes := make([]string, 0, len(remoteRows))
	for _, r := range remoteRows {
		if drv := r.s("driver"); drv != "" {
			remoteTypes = append(remoteTypes, drv)
		}
	}
	return M{
		"oauthProviders":     oauthProviders,
		"captchaChannels":    captchaChannels,
		"emailEnabled":       c.settings("smtp").b("enabled"),
		"remoteStorageTypes": remoteTypes,
		"githubConnection":   c.repoGitHubDisclosureEnabled(),
	}
}

func (c *request) operatorConfigured() bool {
	return c.one("select 1 x from pages where slug='operator' and published and (title<>'' or body<>'' or titles<>'{}'::jsonb or bodies<>'{}'::jsonb)") != nil
}

func (c *request) aboutFixedInfo(siteName string) M {
	st := c.readRepoSyncState()
	pubMeta := decodeJSONMap(st["about_published_meta"])
	aboutSources := M{}
	for _, l := range pageLangOrder {
		lm := decodeJSONMap(pubMeta[l])
		if lm.s("source") != "" {
			aboutSources[l] = M{
				"source":    lm.s("source"),
				"commit":    lm.s("commit"),
				"updatedAt": lm.s("updatedAt"),
			}
		}
	}
	info := M{
		"siteName":           siteName,
		"projectName":        officialProjectName,
		"projectUrl":         officialProjectURL,
		"license":            officialLicenseID,
		"licenseFull":        officialLicenseFull,
		"repoSyncEnabled":    st.s("about_schedule") != "off",
		"updateCheckEnabled": st.s("update_schedule") != "off",
		"autoUpdateEnabled":  false,
		"aboutSources":       aboutSources,
	}
	// LEG-06: Visitors do NOT see version/build/update status; logged-in users see version/build;
	// superadmins additionally see cached update status (never triggers outbound network on view).
	if c.uid != "" {
		_, isRel := currentAppSemVer()
		info["version"] = appVersion
		info["build"] = appBuild
		info["buildDate"] = appBuildDate
		info["isReleasedBuild"] = isRel
	}
	if c.role == "superadmin" {
		latest := decodeJSONMap(st["update_latest"])
		info["updateSummary"] = M{
			"status":              st.s("update_status"),
			"checkedAt":           st.s("update_checked_at"),
			"latestTag":           latest.s("tag"),
			"latestPublishedAt":   latest.s("publishedAt"),
			"identityStatus":      st.s("identity_status"),
			"signatureConfigured": false,
			"canDownload":         false,
		}
	}
	return info
}

func (c *request) publicPage(slug string) M {
	if !validPageSlug(slug) {
		missing()
	}
	c.ensureDuePagesActivated(false)
	site := c.settings("site")
	siteName := fallback(site.s("siteName"), "阳子云空间")
	fbLocale := fallback(normalizePageLang(site.s("locale")), "zh")
	reqLang := normalizePageLang(c.q("lang"))

	row := c.one(`select title,body,version,updated "updatedAt",effective_at "effectiveAt",published,titles,bodies,builtin_rev,builtin_bodies from pages where slug=$1`, slug)
	published := row != nil && row.b("published")
	titles := M{}
	bodies := M{}
	pubBuiltinBodies := M{}
	legacyTitle, legacyBody, updatedAt, effectiveAt, pubBuiltinRev := "", "", "", "", ""
	var version int64
	if published {
		version = row.n("version")
		updatedAt = row.s("updatedAt")
		effectiveAt = fallback(row.s("effectiveAt"), updatedAt)
		titles = decodePageMap(row["titles"])
		bodies = decodePageMap(row["bodies"])
		legacyTitle = row.s("title")
		legacyBody = row.s("body")
		pubBuiltinRev = row.s("builtin_rev")
		pubBuiltinBodies = decodePageMap(row["builtin_bodies"])
	}
	title, body, bodyLang, isFallback, isLegacy := resolveLocalizedPage(titles, bodies, legacyTitle, legacyBody, reqLang, fbLocale)
	// Per UPD-03 (B1.14): unlike privacy/terms/operator, About has trilingual built-in copy
	// and never substitutes another language when the requested language is unpublished.
	if slug == "about" && published && !isLegacy && reqLang != "" && len(bodies) > 0 && bodies.s(reqLang) == "" {
		body = ""
		bodyLang = ""
		isFallback = false
	}
	supportsHistory := pageSupportsHistoryAndSchedule(slug)
	res := M{
		"slug":               slug,
		"published":          published,
		"version":            version,
		"updatedAt":          updatedAt,
		"effectiveAt":        effectiveAt,
		"supportsHistory":    supportsHistory,
		"historyCount":       int64(0),
		"siteName":           siteName,
		"fallbackLocale":     fbLocale,
		"operatorConfigured": c.operatorConfigured(),
		"title":              title,
		"body":               body,
		"bodyLang":           bodyLang,
		"fallback":           isFallback,
		"legacy":             isLegacy,
		"titles":             titles,
		"bodies":             bodies,
		"legacyTitle":        legacyTitle,
		"legacyBody":         legacyBody,
	}
	if supportsHistory {
		if published && len(pubBuiltinBodies) > 0 {
			res["builtinBodies"] = pubBuiltinBodies
			res["builtinRevision"] = pubBuiltinRev
		} else {
			curRev, curBodies := currentBuiltinLegal(slug)
			res["builtinBodies"] = curBodies
			res["builtinRevision"] = curRev
		}
		histCount := c.one("select count(*) n from page_versions where slug=$1 and state='published'", slug).n("n")
		if published && version >= 1 && c.one("select 1 x from page_versions where slug=$1 and version=$2 and state='published'", slug, version) == nil {
			histCount++
		}
		res["historyCount"] = histCount
		// Expose ONLY non-sensitive scheduled date/version metadata; never leak unreleased text.
		if up := c.one(`select version,effective_at "effectiveAt" from page_versions where slug=$1 and state='scheduled' and effective_at>now() order by effective_at asc limit 1`, slug); up != nil {
			res["upcoming"] = M{
				"version":     up.n("version"),
				"effectiveAt": up.s("effectiveAt"),
			}
		}
	}
	if slug == "privacy" {
		res["retention"] = c.privacyRetention()
		res["services"] = c.privacyServices()
	}
	if slug == "about" {
		res["fixed"] = c.aboutFixedInfo(siteName)
	}
	return res
}

func (c *request) publicPageHistory(slug string) M {
	if !pageSupportsHistoryAndSchedule(slug) {
		missing()
	}
	c.ensureDuePagesActivated(false)
	live := c.one(`select title,body,version,updated "updatedAt",effective_at "effectiveAt",published,titles,bodies from pages where slug=$1`, slug)
	curVer := int64(0)
	if live != nil && live.b("published") {
		curVer = live.n("version")
	}
	rows := c.rows(`select version,title,titles,effective_at "effectiveAt",coalesce(activated_at,created) "publishedAt",
		(titles='{}'::jsonb and bodies='{}'::jsonb and (title<>'' or body<>'')) legacy
		from page_versions
		where slug=$1 and state='published'
		order by version desc`, slug)
	items := make([]M, 0, len(rows)+1)
	seen := map[int64]bool{}
	for _, r := range rows {
		v := r.n("version")
		seen[v] = true
		items = append(items, M{
			"version":     v,
			"title":       r.s("title"),
			"titles":      decodePageMap(r["titles"]),
			"effectiveAt": r.s("effectiveAt"),
			"publishedAt": r.s("publishedAt"),
			"isCurrent":   v == curVer,
			"legacy":      r.b("legacy"),
		})
	}
	if curVer >= 1 && !seen[curVer] && live != nil {
		titles := decodePageMap(live["titles"])
		bodies := decodePageMap(live["bodies"])
		eff := fallback(live.s("effectiveAt"), live.s("updatedAt"))
		items = append([]M{{
			"version":     curVer,
			"title":       live.s("title"),
			"titles":      titles,
			"effectiveAt": eff,
			"publishedAt": live.s("updatedAt"),
			"isCurrent":   true,
			"legacy":      len(titles) == 0 && len(bodies) == 0 && (live.s("title") != "" || live.s("body") != ""),
		}}, items...)
	}
	return M{
		"slug":           slug,
		"currentVersion": curVer,
		"items":          items,
	}
}

func (c *request) publicPageVersion(slug, verStr string) M {
	if !pageSupportsHistoryAndSchedule(slug) {
		missing()
	}
	ver := number(verStr)
	if ver < 1 {
		missing()
	}
	c.ensureDuePagesActivated(false)
	site := c.settings("site")
	siteName := fallback(site.s("siteName"), "阳子云空间")
	fbLocale := fallback(normalizePageLang(site.s("locale")), "zh")
	reqLang := normalizePageLang(c.q("lang"))

	live := c.one(`select version,published,title,body,updated "updatedAt",effective_at "effectiveAt",titles,bodies,builtin_rev,builtin_bodies from pages where slug=$1`, slug)
	curVer := int64(0)
	if live != nil && live.b("published") {
		curVer = live.n("version")
	}
	row := c.one(`select version,title,body,titles,bodies,effective_at "effectiveAt",coalesce(activated_at,created) "publishedAt",operator_snapshot "operatorSnapshot",builtin_rev,builtin_bodies
		from page_versions
		where slug=$1 and version=$2 and state='published'`, slug, ver)
	var titles, bodies, opSnap, verBuiltinBodies M
	var legacyTitle, legacyBody, effectiveAt, publishedAt, verBuiltinRev string
	if row != nil {
		titles = decodePageMap(row["titles"])
		bodies = decodePageMap(row["bodies"])
		legacyTitle = row.s("title")
		legacyBody = row.s("body")
		effectiveAt = row.s("effectiveAt")
		publishedAt = row.s("publishedAt")
		opSnap = decodePageMap(row["operatorSnapshot"])
		verBuiltinRev = row.s("builtin_rev")
		verBuiltinBodies = decodePageMap(row["builtin_bodies"])
	} else if live != nil && live.b("published") && curVer == ver {
		titles = decodePageMap(live["titles"])
		bodies = decodePageMap(live["bodies"])
		legacyTitle = live.s("title")
		legacyBody = live.s("body")
		publishedAt = live.s("updatedAt")
		effectiveAt = fallback(live.s("effectiveAt"), publishedAt)
		opSnap = M{}
		verBuiltinRev = live.s("builtin_rev")
		verBuiltinBodies = decodePageMap(live["builtin_bodies"])
	} else {
		// Unreleased scheduled, cancelled, or nonexistent versions strictly return 404.
		missing()
	}
	if len(verBuiltinBodies) == 0 {
		verBuiltinRev, verBuiltinBodies = currentBuiltinLegal(slug)
	}
	title, body, bodyLang, isFallback, isLegacy := resolveLocalizedPage(titles, bodies, legacyTitle, legacyBody, reqLang, fbLocale)
	return M{
		"slug":             slug,
		"published":        true,
		"historical":       true,
		"version":          ver,
		"currentVersion":   curVer,
		"isCurrent":        ver == curVer,
		"effectiveAt":      effectiveAt,
		"publishedAt":      publishedAt,
		"updatedAt":        publishedAt,
		"siteName":         siteName,
		"fallbackLocale":   fbLocale,
		"title":            title,
		"body":             body,
		"bodyLang":         bodyLang,
		"fallback":         isFallback,
		"legacy":           isLegacy,
		"titles":           titles,
		"bodies":           bodies,
		"legacyTitle":      legacyTitle,
		"legacyBody":       legacyBody,
		"operatorSnapshot": opSnap,
		"builtinRevision":  verBuiltinRev,
		"builtinBodies":    verBuiltinBodies,
	}
}

func (c *request) adminPage(slug, op string) any {
	if !validPageSlug(slug) {
		bad()
	}
	if op != "" && op != "draft" && op != "schedule" && op != "builtin-ack" {
		bad()
	}
	c.ensureDuePagesActivated(c.method != "GET")
	site := c.settings("site")
	siteName := fallback(site.s("siteName"), "阳子云空间")
	fbLocale := fallback(normalizePageLang(site.s("locale")), "zh")
	supportsSchedule := pageSupportsHistoryAndSchedule(slug)

	readAdminView := func() M {
		row := c.one(`select title,body,version,updated "updatedAt",effective_at "effectiveAt",published,titles,bodies,draft,draft_updated "draftUpdatedAt",builtin_rev,builtin_bodies from pages where slug=$1`, slug)
		published := row != nil && row.b("published")
		titles := M{}
		bodies := M{}
		pubBuiltinBodies := M{}
		legacyTitle, legacyBody, updatedAt, effectiveAt, pubBuiltinRev := "", "", "", "", ""
		var version int64
		if published {
			version = row.n("version")
			updatedAt = row.s("updatedAt")
			effectiveAt = fallback(row.s("effectiveAt"), updatedAt)
			titles = decodePageMap(row["titles"])
			bodies = decodePageMap(row["bodies"])
			legacyTitle = row.s("title")
			legacyBody = row.s("body")
			pubBuiltinRev = row.s("builtin_rev")
			pubBuiltinBodies = decodePageMap(row["builtin_bodies"])
		}
		res := M{
			"slug":               slug,
			"published":          published,
			"version":            version,
			"updatedAt":          updatedAt,
			"effectiveAt":        effectiveAt,
			"supportsSchedule":   supportsSchedule,
			"historyCount":       int64(0),
			"history":            []M{},
			"scheduled":          nil,
			"siteName":           siteName,
			"fallbackLocale":     fbLocale,
			"operatorConfigured": c.operatorConfigured(),
			"title":              legacyTitle,
			"body":               legacyBody,
			"titles":             titles,
			"bodies":             bodies,
			"legacyTitle":        legacyTitle,
			"legacyBody":         legacyBody,
			"draft":              nil,
			"draftUpdatedAt":     "",
		}
		if c.role == "superadmin" && row != nil && row["draft"] != nil {
			res["draft"] = row["draft"]
			res["draftUpdatedAt"] = row.s("draftUpdatedAt")
		}
		if supportsSchedule {
			if published && len(pubBuiltinBodies) > 0 {
				res["builtinBodies"] = pubBuiltinBodies
				res["builtinRevision"] = pubBuiltinRev
			} else {
				curRev, curBodies := currentBuiltinLegal(slug)
				res["builtinBodies"] = curBodies
				res["builtinRevision"] = curRev
			}
			if bu := c.buildBuiltinUpdateView(slug, published, pubBuiltinRev, pubBuiltinBodies); bu != nil {
				res["builtinUpdate"] = bu
			}
			hRows := c.rows(`select pv.version,pv.title,pv.titles,pv.effective_at "effectiveAt",coalesce(pv.activated_at,pv.created) "publishedAt",
				pv.published_by "publishedBy",coalesce(u.username,'') "publishedByName",pv.notify_all "notifyAll",
				(pv.titles='{}'::jsonb and pv.bodies='{}'::jsonb and (pv.title<>'' or pv.body<>'')) legacy
				from page_versions pv left join users u on u.id=pv.published_by
				where pv.slug=$1 and pv.state='published'
				order by pv.version desc`, slug)
			hist := make([]M, 0, len(hRows)+1)
			seen := map[int64]bool{}
			for _, hr := range hRows {
				v := hr.n("version")
				seen[v] = true
				hist = append(hist, M{
					"version":         v,
					"title":           hr.s("title"),
					"titles":          decodePageMap(hr["titles"]),
					"effectiveAt":     hr.s("effectiveAt"),
					"publishedAt":     hr.s("publishedAt"),
					"publishedBy":     hr.s("publishedBy"),
					"publishedByName": hr.s("publishedByName"),
					"notifyAll":       hr.b("notifyAll"),
					"isCurrent":       v == version,
					"legacy":          hr.b("legacy"),
				})
			}
			if published && version >= 1 && !seen[version] {
				hist = append([]M{{
					"version":         version,
					"title":           legacyTitle,
					"titles":          titles,
					"effectiveAt":     effectiveAt,
					"publishedAt":     updatedAt,
					"publishedBy":     "",
					"publishedByName": "",
					"notifyAll":       false,
					"isCurrent":       true,
					"legacy":          len(titles) == 0 && len(bodies) == 0 && (legacyTitle != "" || legacyBody != ""),
				}}, hist...)
			}
			res["history"] = hist
			res["historyCount"] = int64(len(hist))
			if sched := c.one(`select pv.version,pv.title,pv.body,pv.titles,pv.bodies,pv.effective_at "effectiveAt",pv.notify_all "notifyAll",
				pv.created "createdAt",pv.published_by "publishedBy",coalesce(u.username,'') "publishedByName"
				from page_versions pv left join users u on u.id=pv.published_by
				where pv.slug=$1 and pv.state='scheduled'
				order by pv.effective_at asc limit 1`, slug); sched != nil {
				res["upcoming"] = M{
					"version":     sched.n("version"),
					"effectiveAt": sched.s("effectiveAt"),
				}
				if c.role == "superadmin" {
					res["scheduled"] = M{
						"version":         sched.n("version"),
						"effectiveAt":     sched.s("effectiveAt"),
						"notifyAll":       sched.b("notifyAll"),
						"title":           sched.s("title"),
						"body":            sched.s("body"),
						"titles":          decodePageMap(sched["titles"]),
						"bodies":          decodePageMap(sched["bodies"]),
						"createdAt":       sched.s("createdAt"),
						"publishedBy":     sched.s("publishedBy"),
						"publishedByName": sched.s("publishedByName"),
					}
				}
			}
		}
		if slug == "privacy" {
			res["retention"] = c.privacyRetention()
			res["services"] = c.privacyServices()
		}
		if slug == "about" {
			res["fixed"] = c.aboutFixedInfo(siteName)
		}
		return res
	}

	switch c.method {
	case "GET":
		if op != "" {
			bad()
		}
		return readAdminView()
	case "PATCH":
		if op != "" {
			bad()
		}
		c.super()
		return c.savePageDraft(slug, fbLocale, readAdminView)
	case "DELETE":
		c.super()
		if op == "draft" {
			cur := c.one("select published from pages where slug=$1", slug)
			if cur != nil {
				if !cur.b("published") {
					c.rows("delete from pages where slug=$1 and not published", slug)
				} else {
					c.rows("update pages set draft=null,draft_updated=null where slug=$1", slug)
				}
			}
			c.audit("page-draft-discard", slug)
			return nil
		}
		if op == "schedule" {
			if !supportsSchedule {
				bad()
			}
			cancelled := c.one(`update page_versions set state='cancelled' where slug=$1 and state='scheduled' returning version,effective_at "effectiveAt"`, slug)
			if cancelled == nil {
				missing()
			}
			c.auditWith("page-schedule-cancel", slug, "success", M{
				"version":     cancelled.n("version"),
				"effectiveAt": cancelled.s("effectiveAt"),
			})
			return nil
		}
		bad()
	case "POST":
		c.super()
		if op != "builtin-ack" || !supportsSchedule {
			bad()
		}
		action := fallback(strings.TrimSpace(c.data.s("action")), "keep")
		if action != "keep" {
			bad()
		}
		reqRev := strings.TrimSpace(c.data.s("revision"))
		if reqRev == "" {
			bad()
		}
		st := c.one("select current_rev from page_builtin_state where slug=$1", slug)
		if st == nil || st.s("current_rev") != reqRev {
			conflict()
		}
		c.rows("update page_builtin_state set acked_rev=$2,acked_at=now(),acked_by=$3,updated=now() where slug=$1", slug, reqRev, c.uid)
		c.auditWith("page-builtin-keep", slug, "success", M{"revision": reqRev})
		return readAdminView()
	case "PUT":
		c.super()
		if op == "draft" {
			return c.savePageDraft(slug, fbLocale, readAdminView)
		}
		if op != "" {
			bad()
		}
		m := c.data
		cur := c.one("select version,published,builtin_rev,builtin_bodies from pages where slug=$1", slug)
		curVer := int64(0)
		wasPublished := cur != nil && cur.b("published")
		if wasPublished {
			curVer = cur.n("version")
		}
		if m.has("version") && m["version"] != nil {
			if m.n("version") != curVer {
				conflict()
			}
		}
		if supportsSchedule && c.one("select 1 x from page_versions where slug=$1 and state='scheduled'", slug) != nil {
			fail(409, "scheduled_exists", "当前已有待生效的计划版本，请先取消后再发布或重新安排")
		}
		adoptRev := strings.TrimSpace(m.s("adoptBuiltinRevision"))
		targetBuiltinRev := ""
		targetBuiltinBodies := M{}
		adoptedCurrentBuiltin := false
		if supportsSchedule {
			binRev, binBodies := currentBuiltinLegal(slug)
			if adoptRev != "" {
				if adoptRev != binRev {
					conflict()
				}
				targetBuiltinRev = binRev
				targetBuiltinBodies = binBodies
				adoptedCurrentBuiltin = true
			} else if !wasPublished || cur.s("builtin_rev") == "" {
				targetBuiltinRev = binRev
				targetBuiltinBodies = binBodies
				if !wasPublished {
					adoptedCurrentBuiltin = true
				}
			} else {
				targetBuiltinRev = cur.s("builtin_rev")
				targetBuiltinBodies = decodePageMap(cur["builtin_bodies"])
			}
		} else if adoptRev != "" {
			bad()
		}
		var titles, bodies M
		var primaryTitle, primaryBody string
		if m.has("titles") || m.has("bodies") {
			titles = cleanLocalizedPageMap(m["titles"], maxPageTitleRunes, true)
			bodies = cleanLocalizedPageMap(m["bodies"], maxPageBodyRunes, false)
			if len(titles) == 0 {
				bad()
			}
			primaryTitle, primaryBody, _, _, _ = resolveLocalizedPage(titles, bodies, "", "", fbLocale, fbLocale)
		} else {
			primaryTitle = cleanPageText(m.s("title"), maxPageTitleRunes, true)
			primaryBody = cleanPageText(m.s("body"), maxPageBodyRunes, false)
			if primaryTitle == "" {
				bad()
			}
			titles = M{}
			bodies = M{}
		}
		notify := !m.has("notify") || m.b("notify")
		rawEff := strings.TrimSpace(m.s("effectiveAt"))
		now := time.Now().UTC()
		if rawEff != "" {
			if !supportsSchedule {
				bad()
			}
			effTime, err := time.Parse(time.RFC3339Nano, rawEff)
			if err != nil {
				effTime, err = time.Parse(time.RFC3339, rawEff)
			}
			if err != nil {
				fail(400, "invalid_effective_at", "生效时间格式无效，请使用 RFC3339 时间")
			}
			effTime = effTime.UTC()
			if !effTime.After(now) || effTime.After(now.Add(3650*24*time.Hour)) {
				fail(400, "invalid_effective_at", "定时生效时间必须晚于当前时间且在 10 年以内（立即发布请留空生效时间）")
			}
			c.backfillLivePageVersion(slug)
			nextVer := curVer + 1
			if maxRow := c.one("select coalesce(max(version),0) mv from page_versions where slug=$1 and state='published'", slug); maxRow != nil && maxRow.n("mv") >= nextVer {
				nextVer = maxRow.n("mv") + 1
			}
			c.rows(`insert into page_versions(slug,version,state,title,body,titles,bodies,effective_at,published_by,notify_all,operator_snapshot,builtin_rev,builtin_bodies)
				values($1,$2,'scheduled',$3,$4,$5::jsonb,$6::jsonb,$7::timestamptz,$8,$9,'{}'::jsonb,$10,$11::jsonb)`,
				slug, nextVer, primaryTitle, primaryBody, jsonStr(titles), jsonStr(bodies), effTime.Format(time.RFC3339Nano), c.uid, notify, targetBuiltinRev, jsonStr(targetBuiltinBodies))
			// Clear private draft without altering live published pages row.
			if cur != nil {
				if !cur.b("published") {
					c.rows("delete from pages where slug=$1 and not published", slug)
				} else {
					c.rows("update pages set draft=null,draft_updated=null where slug=$1", slug)
				}
			}
			c.auditWith("page-schedule", slug, "success", M{
				"version":     nextVer,
				"effectiveAt": effTime.Format(time.RFC3339),
				"notifyAll":   notify,
			})
			return readAdminView()
		}

		// Immediate publish (atomic inside request transaction).
		c.backfillLivePageVersion(slug)
		nextVer := curVer + 1
		if supportsSchedule {
			if maxRow := c.one("select coalesce(max(version),0) mv from page_versions where slug=$1 and state='published'", slug); maxRow != nil && maxRow.n("mv") >= nextVer {
				nextVer = maxRow.n("mv") + 1
			}
			opSnap := c.snapshotOperatorPublic()
			var notifiedArg any
			if notify {
				notifiedArg = now.Format(time.RFC3339Nano)
			}
			c.rows(`insert into page_versions(slug,version,state,title,body,titles,bodies,effective_at,published_by,notify_all,notified_at,operator_snapshot,created,activated_at,builtin_rev,builtin_bodies)
				values($1,$2,'published',$3,$4,$5::jsonb,$6::jsonb,$7::timestamptz,$8,$9,$10::timestamptz,$11::jsonb,$7::timestamptz,$7::timestamptz,$12,$13::jsonb)`,
				slug, nextVer, primaryTitle, primaryBody, jsonStr(titles), jsonStr(bodies), now.Format(time.RFC3339Nano), c.uid, notify, notifiedArg, jsonStr(opSnap), targetBuiltinRev, jsonStr(targetBuiltinBodies))
		}
		c.rows(`insert into pages(slug,title,body,version,updated,published,titles,bodies,draft,draft_updated,effective_at,builtin_rev,builtin_bodies)
			values($1,$2,$3,$4,$7::timestamptz,true,$5::jsonb,$6::jsonb,null,null,$7::timestamptz,$8,$9::jsonb)
			on conflict(slug) do update set
				title=excluded.title,
				body=excluded.body,
				version=excluded.version,
				updated=excluded.updated,
				published=true,
				titles=excluded.titles,
				bodies=excluded.bodies,
				draft=null,
				draft_updated=null,
				effective_at=excluded.effective_at,
				builtin_rev=excluded.builtin_rev,
				builtin_bodies=excluded.builtin_bodies`,
			slug, primaryTitle, primaryBody, nextVer, jsonStr(titles), jsonStr(bodies), now.Format(time.RFC3339Nano), targetBuiltinRev, jsonStr(targetBuiltinBodies))
		if supportsSchedule && adoptedCurrentBuiltin && targetBuiltinRev != "" {
			c.rows("update page_builtin_state set acked_rev=$2,acked_at=now(),acked_by=$3,updated=now() where slug=$1 and current_rev=$2", slug, targetBuiltinRev, c.uid)
		}
		if slug == "about" {
			c.recordManualAboutSnapshot(titles, bodies, c.uid)
		}
		c.auditWith("page-publish", slug, "success", M{
			"version":              nextVer,
			"effectiveAt":          now.Format(time.RFC3339),
			"notifyAll":            notify,
			"adoptBuiltinRevision": adoptRev,
		})
		if notify {
			c.notifyAllUsers(fmt.Sprintf("%s 已更新", primaryTitle))
		}
		return readAdminView()
	}
	bad()
	return nil
}

func (c *request) savePageDraft(slug, fbLocale string, readAdminView func() M) M {
	m := c.data
	var titles, bodies M
	if m.has("titles") || m.has("bodies") {
		titles = cleanLocalizedPageMap(m["titles"], maxPageTitleRunes, true)
		bodies = cleanLocalizedPageMap(m["bodies"], maxPageBodyRunes, false)
	} else {
		titles = M{}
		bodies = M{}
		if t := cleanPageText(m.s("title"), maxPageTitleRunes, true); t != "" {
			titles[fbLocale] = t
		}
		if b := cleanPageText(m.s("body"), maxPageBodyRunes, false); strings.TrimSpace(b) != "" {
			bodies[fbLocale] = b
		}
	}
	draft := M{"titles": titles, "bodies": bodies}
	c.rows(`insert into pages(slug,title,body,version,updated,published,titles,bodies,draft,draft_updated)
		values($1,'','',0,now(),false,'{}'::jsonb,'{}'::jsonb,$2::jsonb,now())
		on conflict(slug) do update set
			draft=excluded.draft,
			draft_updated=now()`,
		slug, jsonStr(draft))
	c.audit("page-draft-save", slug)
	return readAdminView()
}
