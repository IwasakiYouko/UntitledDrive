// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"crypto/tls"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed migrations/repo_sync_001.sql
var repoSyncMigration string

// Fixed official repository identity (UPD-01 / D54). Never modifiable via settings,
// environment variables, CLI flags, database, import, or rollback.
const (
	officialRepoID         int64 = 1508058249
	officialOwnerID        int64 = 71520150
	officialRepoFullName         = "IwasakiYouko/UntitledDrive"
	officialRepoVisibility       = "public"
	officialAboutFilename        = "ABOUT.md"
	officialAPIBase              = "https://api.github.com"

	repoConnectTimeout    = 10 * time.Second
	repoRequestTimeout    = 30 * time.Second
	repoMaxAPIBytes       = 5 << 20   // 5 MiB per API response (§4.12.3)
	repoMaxAboutBytes     = 1 << 20   // 1 MiB for ABOUT.md (UPD-03)
	repoMaxNotesBytes     = 256 << 10 // 256 KiB release notes display cap (§4.12.3)
	repoMaxReleasePages   = 3
	repoDedupeWindow      = 60 * time.Second
	aboutHistoryKeepCount = 10
)

// Build version metadata. Formal release builds may inject these via -ldflags;
// unreleased builds honestly report 0.0.0-dev / unreleased without fabricating a release tag.
var (
	appVersion   = "0.0.0-dev"
	appBuild     = "unreleased"
	appBuildDate = ""
)

var (
	semverTagPattern    = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	langDelimiterLineRe = regexp.MustCompile(`^\s*<!--\s*lang:([a-zA-Z0-9_-]+)\s*-->\s*$`)
	mustacheVarRe       = regexp.MustCompile(`\{([a-zA-Z0-9_.-]+)\}`)
	inlineCodeSpanRe    = regexp.MustCompile("`[^`]*`")
	safeBranchNameRe    = regexp.MustCompile(`^[a-zA-Z0-9._/-]{1,128}$`)
)

// Test-only outbound fetch override. Nil in production builds so outbound calls
// always go through githubAPIFetch against the fixed official GitHub API host.
var repoHTTPFetch func(ctx context.Context, apiPath, etag string, maxBytes int64) (repoHTTPResponse, error)

// Test-only clock override for deterministic dedupe/schedule/rate-limit tests.
var repoClock = time.Now

type repoHTTPResponse struct {
	StatusCode  int
	Body        []byte
	ETag        string
	RetryAfter  string
	RateRemain  string
	RateReset   string
	NotModified bool
}

type semVer struct {
	Major int
	Minor int
	Patch int
}

func parseReleaseSemVer(tag string) (semVer, bool) {
	m := semverTagPattern.FindStringSubmatch(strings.TrimSpace(tag))
	if m == nil {
		return semVer{}, false
	}
	maj, err1 := strconv.Atoi(m[1])
	min, err2 := strconv.Atoi(m[2])
	pat, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return semVer{}, false
	}
	return semVer{Major: maj, Minor: min, Patch: pat}, true
}

func compareSemVer(a, b semVer) int {
	if a.Major != b.Major {
		if a.Major > b.Major {
			return 1
		}
		return -1
	}
	if a.Minor != b.Minor {
		if a.Minor > b.Minor {
			return 1
		}
		return -1
	}
	if a.Patch != b.Patch {
		if a.Patch > b.Patch {
			return 1
		}
		return -1
	}
	return 0
}

func currentAppSemVer() (semVer, bool) {
	return parseReleaseSemVer(appVersion)
}

func (d *db) repoSyncSchema() {
	if d.one("select v from storage_revision where v=16") == nil {
		d.rows(repoSyncMigration)
		d.rows("insert into storage_revision values(16)")
	}
}

func isPublicGlobalIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		// Reject 0.0.0.0/8, 100.64.0.0/10 (CGNAT), 192.0.0.0/24, 198.18.0.0/15, 240.0.0.0/4, broadcast.
		if v4[0] == 0 || (v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127) ||
			(v4[0] == 192 && v4[1] == 0 && v4[2] == 0) ||
			(v4[0] == 198 && (v4[1] == 18 || v4[1] == 19)) ||
			v4[0] >= 224 {
			return false
		}
	}
	return true
}

var allowedGitHubAPIHosts = map[string]bool{
	"api.github.com": true,
}

func validateGitHubAPIURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, errors.New("outbound url requires https")
	}
	if u.User != nil {
		return nil, errors.New("outbound url must not contain credentials")
	}
	host := strings.ToLower(u.Hostname())
	if !allowedGitHubAPIHosts[host] {
		return nil, fmt.Errorf("outbound host %q is not in fixed GitHub API allowlist", host)
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, fmt.Errorf("outbound port %q is not permitted", port)
	}
	if ip := net.ParseIP(host); ip != nil {
		return nil, errors.New("raw IP hosts are not permitted")
	}
	return u, nil
}

func githubAPIFetch(ctx context.Context, apiPath, etag string, maxBytes int64) (repoHTTPResponse, error) {
	if repoHTTPFetch != nil {
		return repoHTTPFetch(ctx, apiPath, etag, maxBytes)
	}
	if !strings.HasPrefix(apiPath, "/") {
		return repoHTTPResponse{}, errors.New("invalid api path")
	}
	fullURL := officialAPIBase + apiPath
	if _, err := validateGitHubAPIURL(fullURL); err != nil {
		return repoHTTPResponse{}, err
	}
	dialer := &net.Dialer{Timeout: repoConnectTimeout, KeepAlive: 0}
	tr := &http.Transport{
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   repoConnectTimeout,
		ResponseHeaderTimeout: repoRequestTimeout,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
		DialContext: func(dctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if !allowedGitHubAPIHosts[strings.ToLower(host)] || port != "443" {
				return nil, errors.New("dial target outside fixed GitHub API allowlist")
			}
			ips, err := net.DefaultResolver.LookupIPAddr(dctx, host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("resolve %s failed: %w", host, err)
			}
			var lastErr error
			for _, ipAddr := range ips {
				if !isPublicGlobalIP(ipAddr.IP) {
					return nil, errors.New("resolved non-public IP blocked")
				}
				conn, derr := dialer.DialContext(dctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
				if derr == nil {
					return conn, nil
				}
				lastErr = derr
			}
			if lastErr == nil {
				lastErr = errors.New("no reachable public IP")
			}
			return nil, lastErr
		},
	}
	client := &http.Client{
		Timeout:   repoRequestTimeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			if _, err := validateGitHubAPIURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, "GET", fullURL, nil)
	if err != nil {
		return repoHTTPResponse{}, err
	}
	// Strictly send product identifier only; never send cookies, tokens, site name, instance ID, or user data (UPD-02).
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", officialProjectName+"/"+appVersion)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := client.Do(req)
	if err != nil {
		return repoHTTPResponse{}, err
	}
	defer resp.Body.Close()
	out := repoHTTPResponse{
		StatusCode:  resp.StatusCode,
		ETag:        strings.TrimSpace(resp.Header.Get("ETag")),
		RetryAfter:  strings.TrimSpace(resp.Header.Get("Retry-After")),
		RateRemain:  strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")),
		RateReset:   strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset")),
		NotModified: resp.StatusCode == http.StatusNotModified,
	}
	if out.NotModified {
		return out, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return out, err
	}
	if int64(len(body)) > maxBytes {
		return out, fmt.Errorf("response exceeds %d byte limit", maxBytes)
	}
	out.Body = body
	return out, nil
}

func parseGitHubRateLimitUntil(resp repoHTTPResponse, now time.Time) (time.Time, bool) {
	isLimit := resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && (resp.RateRemain == "0" || resp.RetryAfter != "" || strings.Contains(strings.ToLower(string(resp.Body)), "rate limit")))
	if !isLimit {
		return time.Time{}, false
	}
	if resp.RetryAfter != "" {
		if secs, err := strconv.ParseInt(resp.RetryAfter, 10, 64); err == nil && secs > 0 {
			if secs > 86400 {
				secs = 86400
			}
			return now.Add(time.Duration(secs) * time.Second).UTC(), true
		}
		if at, err := http.ParseTime(resp.RetryAfter); err == nil && at.After(now) {
			return at.UTC(), true
		}
	}
	if resp.RateReset != "" {
		if unix, err := strconv.ParseInt(resp.RateReset, 10, 64); err == nil {
			at := time.Unix(unix, 0).UTC()
			if at.After(now) {
				if at.Sub(now) > 24*time.Hour {
					at = now.Add(24 * time.Hour).UTC()
				}
				return at, true
			}
		}
	}
	return now.Add(15 * time.Minute).UTC(), true
}

func decodeJSONMap(raw any) M {
	if raw == nil {
		return M{}
	}
	switch v := raw.(type) {
	case M:
		if v == nil {
			return M{}
		}
		return v
	case map[string]any:
		if v == nil {
			return M{}
		}
		return M(v)
	case string:
		if strings.TrimSpace(v) == "" {
			return M{}
		}
		dec := json.NewDecoder(strings.NewReader(v))
		dec.UseNumber()
		var m map[string]any
		if dec.Decode(&m) == nil && m != nil {
			return M(m)
		}
	case []byte:
		if len(v) == 0 {
			return M{}
		}
		dec := json.NewDecoder(strings.NewReader(string(v)))
		dec.UseNumber()
		var m map[string]any
		if dec.Decode(&m) == nil && m != nil {
			return M(m)
		}
	}
	return M{}
}

func parseTimeRFC3339(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999-07", "2006-01-02 15:04:05-07", "2006-01-02 15:04:05.999999+00", "2006-01-02 15:04:05+00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func (d *db) readRepoSyncState() M {
	row := d.one(`select identity_status,identity_checked_at,identity_error,observed_repo,default_branch,
		repo_etag,about_etag,releases_etag,rate_limit_until,
		last_verify_at,last_about_refresh_at,last_update_check_at,
		about_schedule,update_schedule,
		about_status,about_checked_at,about_error,about_commit,about_pending,about_notified_commit,about_published_meta,
		update_status,update_checked_at,update_error,update_latest,highest_seen_tag,update_notified_tag,updated
		from repo_sync_state where singleton=true`)
	if row == nil {
		d.rows("insert into repo_sync_state(singleton) values(true) on conflict do nothing")
		row = d.one(`select identity_status,identity_checked_at,identity_error,observed_repo,default_branch,
			repo_etag,about_etag,releases_etag,rate_limit_until,
			last_verify_at,last_about_refresh_at,last_update_check_at,
			about_schedule,update_schedule,
			about_status,about_checked_at,about_error,about_commit,about_pending,about_notified_commit,about_published_meta,
			update_status,update_checked_at,update_error,update_latest,highest_seen_tag,update_notified_tag,updated
			from repo_sync_state where singleton=true`)
	}
	return row
}

func (d *db) repoGitHubDisclosureEnabled() bool {
	st := d.readRepoSyncState()
	if st == nil {
		return false
	}
	return st.s("about_schedule") != "off" || st.s("update_schedule") != "off"
}

func defaultAboutTitleForLang(l string) string {
	switch l {
	case "en":
		return "About {site}"
	case "ja":
		return "{site} について"
	default:
		return "关于 {site}"
	}
}

func defaultAboutBuiltinMarkdown(l string) string {
	switch l {
	case "en":
		return "{site} is a self-hosted cloud drive for storing and sharing your files. Sign in from a browser on another computer or phone to pick up where you left off.\n\n## What you can do here\n- **Store files.** Upload single files or whole folders; large resumable uploads continue after connection drops.\n- **Open in the browser.** Common images, documents, audio, and video open directly in the browser without saving locally first.\n- **Share on this site.** Share folders with people on this site as read-only or writable.\n- **Share by link.** Create links with optional passwords, expiry dates, or access limits, and revoke them anytime.\n- **Recover from mistakes.** Check Trash for deleted items and inspect earlier file versions.\n\n## How your files are managed\nFiles are stored and maintained by the site operator. Trash and earlier versions are kept only for a limited time, and uninterrupted availability is not guaranteed — keep independent copies of important files. See [Privacy Policy](/privacy) and [Terms of Service](/terms).\n\n## Who to ask for help\n- **Account, quota, files, or sharing:** contact {contact}.\n- **Software issues or suggestions:** visit the [official UntitledDrive project page](" + officialProjectURL + ") (public; never post passwords, private files, or share links).\n\n## {site} and UntitledDrive\n{site} is independently operated by its site operator; UntitledDrive is the open-source software used to run it and does not hold this site's accounts or files."
	case "ja":
		return "{site} は、ファイルを保存して共有するためのセルフホスト型クラウドドライブです。別の端末からブラウザーでログインして続きから利用できます。\n\n## ここでできること\n- **ファイルを保存する**：単体ファイルもフォルダーもアップロードでき、大きなファイルは接続回復後に再開できます。\n- **ブラウザーで開く**：一般的な画像・文書・音声・動画は端末へ保存せずにそのまま確認できます。\n- **サイト内で共有する**：フォルダーを閲覧のみ・編集可能の権限付きで共有できます。\n- **リンクで送る**：パスワード・有効期限・回数制限付きのリンクを作成し、いつでも取り消せます。\n- **誤操作から戻す**：ごみ箱や履歴バージョンから復元できます。\n\n## ファイルの管理について\nファイルの保管と運用はサイト運営者が行います。ごみ箱と履歴は一定期間のみ保持され、無停止やデータ保全を保証するものではありません。大切なデータは独立したバックアップを保管してください。詳細は[プライバシーポリシー](/privacy)と[利用規約](/terms)をご覧ください。\n\n## 困ったときの連絡先\n- **アカウント・容量・ファイル・共有**：{contact}にお問い合わせください。\n- **ソフトウェアの不具合や要望**：[UntitledDrive 公式プロジェクトページ](" + officialProjectURL + ")でお知らせください（公開のためパスワード・個人ファイル・共有リンクは記載しないでください）。\n\n## {site} と UntitledDrive の関係\n{site} は運営者が独自に運用するサイトであり、UntitledDrive は使用ソフトウェアです。ソフトウェアプロジェクトは本サイトのアカウントやファイルを管理していません。"
	default:
		return "{site} 是一个用于存放和分享文件的自建云盘站点，可在电脑或手机浏览器登录继续使用。\n\n## 你可以在这里做什么\n- **存文件**：支持单个文件与文件夹上传，大文件断网后可在恢复连接时续传。\n- **直接打开看**：常见图片、文档、音频与视频大多可在浏览器中直接查看，无需先保存到本地。\n- **站内协作共享**：可将文件夹按只读或可写权限共享给站内其他成员。\n- **链接分享**：支持按需设置密码、有效期或访问次数，随时可撤销。\n- **找回误操作**：误删文件可在回收站保留期内还原，覆盖文件可查看历史版本。\n\n## 你的文件怎么管理\n文件由本站运营者存放与维护。回收站与历史版本仅保留有限时间，本站不承诺永不中断或永不丢失，重要文件请自行保留独立备份。数据记录与服务披露见[隐私政策](/privacy)，使用规则见[服务条款](/terms)。\n\n## 遇到问题找谁\n- **账号、空间、文件或分享问题**：请联系{contact}。\n- **软件本身的问题或建议**：可前往 [UntitledDrive 官方项目页面](" + officialProjectURL + ") 反馈（公开页面，请勿发布密码、私人文件或分享链接）。\n\n## {site} 和 UntitledDrive 是什么关系\n{site} 由本站运营者独立运行与管理；UntitledDrive 是本站使用的开源软件，软件项目不保管本站的账号与文件。"
	}
}

type parsedAboutLang struct {
	Lang      string `json:"lang"`
	Status    string `json:"status"` // "ready" | "missing" | "error"
	Title     string `json:"title"`
	Markdown  string `json:"markdown"`
	Error     string `json:"error,omitempty"`
	ErrorLine int    `json:"errorLine,omitempty"`
}

type parsedAboutFile struct {
	FileError     string                      `json:"fileError,omitempty"`
	FileErrorLine int                         `json:"fileErrorLine,omitempty"`
	Languages     map[string]*parsedAboutLang `json:"languages"`
}

func isFenceLine(trimmed string) (byte, int, bool) {
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	return ch, n, true
}

// parseAboutMarkdown implements UPD-03 single-file ABOUT.md parsing and validation.
// Pure Chinese needs no markers; optional <!-- lang:en --> and <!-- lang:ja --> (in any order)
// split English and Japanese outside fenced code blocks. Duplicate or unknown lang markers
// invalidate the whole file with 1-based line numbers; unknown {var} placeholders invalidate
// only that specific language with 1-based line numbers.
func parseAboutMarkdown(raw []byte) parsedAboutFile {
	res := parsedAboutFile{
		Languages: map[string]*parsedAboutLang{
			"zh": {Lang: "zh", Status: "missing"},
			"en": {Lang: "en", Status: "missing"},
			"ja": {Lang: "ja", Status: "missing"},
		},
	}
	if len(raw) > repoMaxAboutBytes {
		res.FileError = "ABOUT.md 超出 1 MiB 大小限制"
		res.FileErrorLine = 1
		return res
	}
	if !utf8.Valid(raw) {
		res.FileError = "ABOUT.md 不是有效的 UTF-8 编码文本"
		res.FileErrorLine = 1
		return res
	}
	text := strings.TrimPrefix(string(raw), "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if strings.TrimSpace(text) == "" {
		res.FileError = "ABOUT.md 内容为空"
		res.FileErrorLine = 1
		return res
	}

	type lineEntry struct {
		num  int
		text string
	}
	sections := map[string][]lineEntry{
		"zh": {},
		"en": {},
		"ja": {},
	}
	seenMarkers := map[string]int{}
	curLang := "zh"
	var fenceChar byte
	fenceLen := 0

	lines := strings.Split(text, "\n")
	for idx, ln := range lines {
		lineNum := idx + 1
		trimmed := strings.TrimSpace(ln)
		if ch, n, ok := isFenceLine(trimmed); ok {
			if fenceLen == 0 {
				fenceChar, fenceLen = ch, n
			} else if ch == fenceChar && n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				fenceChar, fenceLen = 0, 0
			}
			sections[curLang] = append(sections[curLang], lineEntry{num: lineNum, text: ln})
			continue
		}
		if fenceLen == 0 {
			if m := langDelimiterLineRe.FindStringSubmatch(ln); m != nil {
				tag := strings.ToLower(m[1])
				if tag != "en" && tag != "ja" {
					res.FileError = fmt.Sprintf("第 %d 行包含不支持的语言分隔行（仅支持 lang:en 与 lang:ja）：%s", lineNum, tag)
					res.FileErrorLine = lineNum
					return res
				}
				if prevLine, dup := seenMarkers[tag]; dup {
					res.FileError = fmt.Sprintf("第 %d 行重复出现语言分隔行 lang:%s（首次出现于第 %d 行）", lineNum, tag, prevLine)
					res.FileErrorLine = lineNum
					return res
				}
				seenMarkers[tag] = lineNum
				curLang = tag
				continue
			}
		}
		sections[curLang] = append(sections[curLang], lineEntry{num: lineNum, text: ln})
	}

	for _, l := range pageLangOrder {
		entries := sections[l]
		// Trim leading and trailing blank lines.
		start := 0
		for start < len(entries) && strings.TrimSpace(entries[start].text) == "" {
			start++
		}
		end := len(entries)
		for end > start && strings.TrimSpace(entries[end-1].text) == "" {
			end--
		}
		if start >= end {
			res.Languages[l] = &parsedAboutLang{Lang: l, Status: "missing"}
			continue
		}
		trimmedEntries := entries[start:end]

		// Validate disallowed control chars and unknown {variable} tokens (outside fenced/inline code).
		var fCh byte
		fLen := 0
		var badErr string
		badLine := 0
		for _, e := range trimmedEntries {
			if hasForbiddenPageRune(e.text) {
				badErr = fmt.Sprintf("第 %d 行包含不允许的控制字符", e.num)
				badLine = e.num
				break
			}
			tr := strings.TrimSpace(e.text)
			if ch, n, ok := isFenceLine(tr); ok {
				if fLen == 0 {
					fCh, fLen = ch, n
				} else if ch == fCh && n >= fLen && strings.TrimSpace(tr[n:]) == "" {
					fCh, fLen = 0, 0
				}
				continue
			}
			if fLen > 0 {
				continue
			}
			stripped := inlineCodeSpanRe.ReplaceAllString(e.text, "")
			for _, vm := range mustacheVarRe.FindAllStringSubmatch(stripped, -1) {
				name := vm[1]
				if name != "site" && name != "contact" {
					badErr = fmt.Sprintf("第 %d 行使用了不支持的占位变量 {%s}（仅允许 {site} 与 {contact}）", e.num, name)
					badLine = e.num
					break
				}
			}
			if badErr != "" {
				break
			}
		}
		if badErr != "" {
			res.Languages[l] = &parsedAboutLang{
				Lang:      l,
				Status:    "error",
				Error:     badErr,
				ErrorLine: badLine,
			}
			continue
		}

		// Extract optional leading H1 title (UPD-03).
		titleText := defaultAboutTitleForLang(l)
		bodyEntries := trimmedEntries
		firstLine := strings.TrimSpace(trimmedEntries[0].text)
		if strings.HasPrefix(firstLine, "# ") && !strings.HasPrefix(firstLine, "##") {
			h1 := strings.TrimSpace(strings.TrimPrefix(firstLine, "# "))
			if h1 != "" {
				if utf8.RuneCountInString(h1) > maxPageTitleRunes {
					res.Languages[l] = &parsedAboutLang{
						Lang:      l,
						Status:    "error",
						Error:     fmt.Sprintf("第 %d 行一级标题超出 %d 字符限制", trimmedEntries[0].num, maxPageTitleRunes),
						ErrorLine: trimmedEntries[0].num,
					}
					continue
				}
				titleText = h1
				bodyEntries = trimmedEntries[1:]
				for len(bodyEntries) > 0 && strings.TrimSpace(bodyEntries[0].text) == "" {
					bodyEntries = bodyEntries[1:]
				}
			}
		}
		var bodyLines []string
		for _, e := range bodyEntries {
			bodyLines = append(bodyLines, e.text)
		}
		bodyText := strings.TrimSpace(strings.Join(bodyLines, "\n"))
		if bodyText == "" {
			res.Languages[l] = &parsedAboutLang{Lang: l, Status: "missing"}
			continue
		}
		res.Languages[l] = &parsedAboutLang{
			Lang:     l,
			Status:   "ready",
			Title:    titleText,
			Markdown: bodyText,
		}
	}
	return res
}

// truncateReleaseNotes truncates Markdown release notes at <= maxBytes on a paragraph boundary
// without breaking fenced code blocks or tables (§4.12.3).
func truncateReleaseNotes(raw string, maxBytes int) (string, bool) {
	norm := strings.ReplaceAll(strings.TrimPrefix(raw, "\uFEFF"), "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	norm = strings.TrimSpace(norm)
	if len(norm) <= maxBytes {
		return norm, false
	}
	lines := strings.Split(norm, "\n")
	var kept []string
	var lastSafeLen int
	size := 0
	var fenceChar byte
	fenceLen := 0
	inTable := false

	for _, ln := range lines {
		add := len(ln) + 1
		if size+add > maxBytes {
			break
		}
		kept = append(kept, ln)
		size += add
		tr := strings.TrimSpace(ln)
		if ch, n, ok := isFenceLine(tr); ok {
			if fenceLen == 0 {
				fenceChar, fenceLen = ch, n
			} else if ch == fenceChar && n >= fenceLen && strings.TrimSpace(tr[n:]) == "" {
				fenceChar, fenceLen = 0, 0
			}
			continue
		}
		if fenceLen == 0 {
			if strings.HasPrefix(tr, "|") && strings.HasSuffix(tr, "|") {
				inTable = true
				continue
			}
			if tr == "" {
				inTable = false
				lastSafeLen = len(kept)
			} else if !inTable {
				lastSafeLen = len(kept)
			}
		}
	}
	if lastSafeLen > 0 {
		kept = kept[:lastSafeLen]
	} else if fenceLen > 0 {
		kept = append(kept, strings.Repeat(string(fenceChar), fenceLen))
	}
	return strings.TrimSpace(strings.Join(kept, "\n")), true
}

var forbiddenRepoOverrideKeys = map[string]bool{
	"repo": true, "repository": true, "repourl": true, "repo_url": true, "url": true,
	"owner": true, "branch": true, "ref": true, "file": true, "filename": true,
	"filepath": true, "file_path": true, "path": true, "endpoint": true,
	"baseurl": true, "base_url": true, "apiurl": true, "api_url": true,
	"host": true, "token": true, "githubtoken": true, "github_token": true,
	"pubkey": true, "publickey": true, "public_key": true,
	"ignoresignature": true, "ignore_signature": true,
	"allowdowngrade": true, "allow_downgrade": true,
}

func (c *request) rejectRepoOverrideParams() {
	for k := range c.r.URL.Query() {
		if forbiddenRepoOverrideKeys[strings.ToLower(strings.TrimSpace(k))] {
			fail(400, "invalid", "官方仓库地址、分支、文件路径与验证规则已随程序固定，不允许通过参数修改")
		}
	}
	for k := range c.data {
		if forbiddenRepoOverrideKeys[strings.ToLower(strings.TrimSpace(k))] {
			fail(400, "invalid", "官方仓库地址、分支、文件路径与验证规则已随程序固定，不允许通过参数修改")
		}
	}
}

type repoIdentityOutcome struct {
	Status        string // "verified" | "mismatch" | "rate_limited" | "offline" | "error"
	DefaultBranch string
	Observed      M
	ETag          string
	ErrorMsg      string
	RetryAfterAt  time.Time
}

func verifyOfficialRepoIdentity(ctx context.Context, prevETag, prevDefaultBranch string, prevObserved M, now time.Time) repoIdentityOutcome {
	resp, err := githubAPIFetch(ctx, "/repos/"+officialRepoFullName, prevETag, repoMaxAPIBytes)
	if err != nil {
		return repoIdentityOutcome{Status: "offline", ErrorMsg: "连接官方仓库失败：" + err.Error()}
	}
	if until, limited := parseGitHubRateLimitUntil(resp, now); limited {
		return repoIdentityOutcome{
			Status:       "rate_limited",
			ErrorMsg:     "GitHub API 请求达到限流，请在冷却时间后再试",
			RetryAfterAt: until,
		}
	}
	if resp.NotModified && prevDefaultBranch != "" && len(prevObserved) > 0 {
		// Re-confirm cached identity values strictly match built-in constants.
		if prevObserved.n("id") == officialRepoID &&
			prevObserved.n("ownerId") == officialOwnerID &&
			prevObserved.s("fullName") == officialRepoFullName &&
			prevObserved.s("visibility") == officialRepoVisibility &&
			!prevObserved.b("private") {
			return repoIdentityOutcome{
				Status:        "verified",
				DefaultBranch: prevDefaultBranch,
				Observed:      prevObserved,
				ETag:          fallback(resp.ETag, prevETag),
			}
		}
	}
	if resp.StatusCode == http.StatusNotFound {
		return repoIdentityOutcome{
			Status:   "mismatch",
			Observed: M{"exists": false, "httpStatus": 404},
			ErrorMsg: "GitHub 返回官方仓库不存在（HTTP 404）",
		}
	}
	if resp.StatusCode != http.StatusOK {
		return repoIdentityOutcome{
			Status:   "error",
			ErrorMsg: fmt.Sprintf("官方仓库接口返回异常状态码 HTTP %d", resp.StatusCode),
		}
	}
	var payload struct {
		ID            int64  `json:"id"`
		FullName      string `json:"full_name"`
		Private       bool   `json:"private"`
		Visibility    string `json:"visibility"`
		DefaultBranch string `json:"default_branch"`
		Owner         struct {
			ID    int64  `json:"id"`
			Login string `json:"login"`
		} `json:"owner"`
	}
	if err := json.Unmarshal(resp.Body, &payload); err != nil {
		return repoIdentityOutcome{Status: "error", ErrorMsg: "无法解析官方仓库元数据"}
	}
	vis := strings.ToLower(strings.TrimSpace(payload.Visibility))
	if vis == "" && !payload.Private {
		vis = "public"
	}
	observed := M{
		"exists":        true,
		"id":            payload.ID,
		"ownerId":       payload.Owner.ID,
		"ownerLogin":    payload.Owner.Login,
		"fullName":      payload.FullName,
		"private":       payload.Private,
		"visibility":    vis,
		"defaultBranch": payload.DefaultBranch,
	}
	var diffs []string
	if payload.ID != officialRepoID {
		diffs = append(diffs, fmt.Sprintf("仓库 ID 不符（期望 %d，实际 %d）", officialRepoID, payload.ID))
	}
	if payload.Owner.ID != officialOwnerID {
		diffs = append(diffs, fmt.Sprintf("所有者 ID 不符（期望 %d，实际 %d）", officialOwnerID, payload.Owner.ID))
	}
	if payload.FullName != officialRepoFullName {
		diffs = append(diffs, fmt.Sprintf("仓库全名不符（期望 %s，实际 %s）", officialRepoFullName, payload.FullName))
	}
	if payload.Private || vis != officialRepoVisibility {
		diffs = append(diffs, fmt.Sprintf("仓库可见性不符（期望 %s，实际 private=%v visibility=%s）", officialRepoVisibility, payload.Private, vis))
	}
	if len(diffs) > 0 {
		return repoIdentityOutcome{
			Status:   "mismatch",
			Observed: observed,
			ErrorMsg: strings.Join(diffs, "；"),
		}
	}
	branch := strings.TrimSpace(payload.DefaultBranch)
	if !safeBranchNameRe.MatchString(branch) {
		return repoIdentityOutcome{Status: "error", Observed: observed, ErrorMsg: "官方仓库默认分支名无效"}
	}
	return repoIdentityOutcome{
		Status:        "verified",
		DefaultBranch: branch,
		Observed:      observed,
		ETag:          resp.ETag,
	}
}

func (d *db) applyRepoIdentityMismatch(obs M, errMsg string, now time.Time, auditActor, auditRole, auditIP string) {
	d.rows(`update repo_sync_state set
		identity_status='mismatch',
		identity_checked_at=$1::timestamptz,
		identity_error=$2,
		observed_repo=$3::jsonb,
		about_schedule='off',
		update_schedule='off',
		about_status='repo_mismatch',
		about_pending='{}'::jsonb,
		update_status='repo_mismatch',
		updated=$1::timestamptz
		where singleton=true`,
		now.Format(time.RFC3339Nano), errMsg, jsonStr(obs))
	summary := M{
		"expectedFullName": officialRepoFullName,
		"expectedRepoId":   officialRepoID,
		"expectedOwnerId":  officialOwnerID,
		"observed":         obs,
		"reason":           errMsg,
	}
	d.rows("insert into audit(actor,role,action,target,ip,result,summary) values($1,$2,'repo-identity-mismatch',$3,$4,'failure',$5::jsonb)",
		auditActor, auditRole, officialRepoFullName, auditIP, jsonStr(summary))
	// Notify all superadmins (UPD-01 / UPD-08).
	d.notifyRole("superadmin", "官方仓库身份核对不通过，已停用关于同步与更新检查并关闭定时开关；已发布页面与当前运行版本不受影响。")
}

func (d *db) applyRepoRateLimit(until time.Time, scope string, now time.Time) {
	msg := fmt.Sprintf("GitHub 限制了请求次数，请在 %s 后再试", until.Format(time.RFC3339))
	if scope == "about" {
		d.rows(`update repo_sync_state set rate_limit_until=$1::timestamptz,about_status='rate_limited',about_checked_at=$2::timestamptz,about_error=$3,updated=$2::timestamptz where singleton=true`,
			until.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), msg)
	} else if scope == "updates" {
		d.rows(`update repo_sync_state set rate_limit_until=$1::timestamptz,update_status='rate_limited',update_checked_at=$2::timestamptz,update_error=$3,updated=$2::timestamptz where singleton=true`,
			until.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), msg)
	} else {
		d.rows(`update repo_sync_state set rate_limit_until=$1::timestamptz,identity_checked_at=$2::timestamptz,identity_error=$3,updated=$2::timestamptz where singleton=true`,
			until.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), msg)
	}
}

func (d *db) recordManualAboutSnapshot(titles, bodies M, actor string) {
	st := d.readRepoSyncState()
	meta := decodeJSONMap(st["about_published_meta"])
	nowStr := repoClock().UTC().Format(time.RFC3339)
	for _, l := range pageLangOrder {
		body := strings.TrimSpace(bodies.s(l))
		if body == "" {
			continue
		}
		title := fallback(strings.TrimSpace(titles.s(l)), defaultAboutTitleForLang(l))
		snap := d.one(`insert into about_snapshots(repo_id,commit_sha,lang,source,title,markdown,status,published_by)
			values($1,'',$2,'custom',$3,$4,'published',$5) returning id`,
			officialRepoID, l, title, body, actor)
		d.trimAboutSnapshots(l)
		meta[l] = M{
			"source":     "custom",
			"commit":     "",
			"updatedAt":  nowStr,
			"snapshotId": snap.n("id"),
		}
	}
	d.rows("update repo_sync_state set about_published_meta=$1::jsonb,updated=now() where singleton=true", jsonStr(meta))
}

func (d *db) trimAboutSnapshots(l string) {
	d.rows(`delete from about_snapshots where lang=$1 and id not in (
		select id from about_snapshots where lang=$1 and status='published' order by id desc limit $2
	)`, l, aboutHistoryKeepCount)
}

func (d *db) liveAboutContentByLang() (titles M, bodies M, published bool, legacyTitle, legacyBody string) {
	row := d.one("select title,body,published,titles,bodies from pages where slug='about'")
	if row == nil || !row.b("published") {
		return M{}, M{}, false, "", ""
	}
	return decodePageMap(row["titles"]), decodePageMap(row["bodies"]), true, row.s("title"), row.s("body")
}

func (d *db) buildAdminRepoView(isSuper bool) M {
	st := d.readRepoSyncState()
	now := repoClock().UTC()
	curVer, curIsRel := currentAppSemVer()
	_, liveBodies, livePub, _, _ := d.liveAboutContentByLang()
	pubMeta := decodeJSONMap(st["about_published_meta"])
	pending := decodeJSONMap(st["about_pending"])
	observed := decodeJSONMap(st["observed_repo"])
	latestRel := decodeJSONMap(st["update_latest"])

	canRollback := M{}
	langSummary := M{}
	for _, l := range pageLangOrder {
		cnt := d.one("select count(*) n from about_snapshots where lang=$1 and status='published'", l).n("n")
		canRollback[l] = cnt > 0
		lm := decodeJSONMap(pubMeta[l])
		src := lm.s("source")
		hasLive := livePub && strings.TrimSpace(liveBodies.s(l)) != ""
		if !hasLive {
			src = "builtin"
		} else if src == "" {
			src = "custom"
		}
		langSummary[l] = M{
			"source":    src,
			"commit":    lm.s("commit"),
			"updatedAt": lm.s("updatedAt"),
		}
	}

	rateLimitUntil := st.s("rate_limit_until")
	rateLimitedNow := false
	if tUntil, ok := parseTimeRFC3339(rateLimitUntil); ok && tUntil.After(now) {
		rateLimitedNow = true
	} else {
		rateLimitUntil = ""
	}

	// Build diff against live content for each pending language (superadmin only).
	var pendingOut any = nil
	if isSuper && len(pending) > 0 {
		pCopy := M{}
		for k, v := range pending {
			pCopy[k] = v
		}
		rawLangs := decodeJSONMap(pending["languages"])
		if len(rawLangs) > 0 {
			diffs := M{}
			changed := M{}
			for _, l := range pageLangOrder {
				entry := decodeJSONMap(rawLangs[l])
				if entry.s("status") != "ready" {
					continue
				}
				oldText := defaultAboutBuiltinMarkdown(l)
				if livePub && strings.TrimSpace(liveBodies.s(l)) != "" {
					oldText = liveBodies.s(l)
				}
				newText := entry.s("markdown")
				diffs[l] = computeLineDiff(oldText, newText)
				changed[l] = strings.TrimSpace(oldText) != strings.TrimSpace(newText)
			}
			pCopy["diffs"] = diffs
			pCopy["changed"] = changed
		}
		pendingOut = pCopy
	}

	updateOut := M{
		"status":              st.s("update_status"),
		"checkedAt":           st.s("update_checked_at"),
		"error":               st.s("update_error"),
		"schedule":            st.s("update_schedule"),
		"highestSeenTag":      st.s("highest_seen_tag"),
		"signatureConfigured": false,
		"canDownload":         false,
		"downloadBlockedCode": "signing_key_pending_x27",
	}
	if len(latestRel) > 0 {
		if isSuper {
			updateOut["latest"] = latestRel
		} else {
			// Normal admin sees summary only (ADM-08: 当前版本、是否有新版本).
			updateOut["latest"] = M{
				"tag":         latestRel.s("tag"),
				"publishedAt": latestRel.s("publishedAt"),
				"htmlUrl":     latestRel.s("htmlUrl"),
			}
		}
	}

	return M{
		"readOnly": !isSuper,
		"repository": M{
			"name":          officialProjectName,
			"fullName":      officialRepoFullName,
			"url":           officialProjectURL,
			"repoId":        officialRepoID,
			"ownerId":       officialOwnerID,
			"visibility":    officialRepoVisibility,
			"aboutFile":     officialAboutFilename,
			"defaultBranch": st.s("default_branch"),
			"fixed":         true,
		},
		"identity": M{
			"status":    st.s("identity_status"),
			"checkedAt": st.s("identity_checked_at"),
			"error":     st.s("identity_error"),
			"observed":  observed,
		},
		"rateLimit": M{
			"active":       rateLimitedNow,
			"retryAfterAt": rateLimitUntil,
		},
		"currentBuild": M{
			"version":         appVersion,
			"build":           appBuild,
			"buildDate":       appBuildDate,
			"isReleasedBuild": curIsRel,
			"semver":          fmt.Sprintf("%d.%d.%d", curVer.Major, curVer.Minor, curVer.Patch),
			"os":              runtime.GOOS,
			"arch":            runtime.GOARCH,
			"license":         officialLicenseID,
		},
		"about": M{
			"status":      st.s("about_status"),
			"checkedAt":   st.s("about_checked_at"),
			"error":       st.s("about_error"),
			"commit":      st.s("about_commit"),
			"schedule":    st.s("about_schedule"),
			"languages":   langSummary,
			"canRollback": canRollback,
			"pending":     pendingOut,
		},
		"updates": updateOut,
	}
}

func (c *request) withNoTx(fn func()) {
	c.rows("COMMIT")
	reopened := false
	defer func() {
		if !reopened {
			c.rows("BEGIN")
		}
	}()
	fn()
	c.rows("BEGIN")
	reopened = true
}

func (c *request) checkRateLimitAndDedupe(st M, lastOpCol string, now time.Time) (deduped bool) {
	if until, ok := parseTimeRFC3339(st.s("rate_limit_until")); ok && until.After(now) {
		secs := int64(until.Sub(now).Seconds())
		if secs < 1 {
			secs = 1
		}
		c.w.Header().Set("Retry-After", strconv.FormatInt(secs, 10))
		failExtra(429, "rate_limited", fmt.Sprintf("GitHub 限制了请求次数，请在 %s 后再试", until.Format(time.RFC3339)), M{
			"retryAfterAt": until.Format(time.RFC3339),
		})
	}
	if lastOpCol != "" {
		if lastAt, ok := parseTimeRFC3339(st.s(lastOpCol)); ok && now.Sub(lastAt) < repoDedupeWindow {
			return true
		}
	}
	return false
}

type fetchedAboutOutcome struct {
	Status       string // "ready" | "up_to_date" | "missing" | "rate_limited" | "offline" | "error"
	CommitSHA    string
	ETag         string
	ErrorMsg     string
	RetryAfterAt time.Time
	Parsed       parsedAboutFile
}

func fetchOfficialAbout(ctx context.Context, branch, prevETag, prevCommit string, now time.Time) fetchedAboutOutcome {
	// 1. Resolve current HEAD commit SHA of the verified default branch.
	brResp, err := githubAPIFetch(ctx, "/repos/"+officialRepoFullName+"/branches/"+url.PathEscape(branch), "", repoMaxAPIBytes)
	if err != nil {
		return fetchedAboutOutcome{Status: "offline", ErrorMsg: "获取官方仓库默认分支提交失败：" + err.Error()}
	}
	if until, limited := parseGitHubRateLimitUntil(brResp, now); limited {
		return fetchedAboutOutcome{Status: "rate_limited", ErrorMsg: "GitHub API 请求达到限流", RetryAfterAt: until}
	}
	if brResp.StatusCode != http.StatusOK {
		return fetchedAboutOutcome{Status: "error", ErrorMsg: fmt.Sprintf("获取官方仓库分支信息失败（HTTP %d）", brResp.StatusCode)}
	}
	var brPayload struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	if err := json.Unmarshal(brResp.Body, &brPayload); err != nil || strings.TrimSpace(brPayload.Commit.SHA) == "" {
		return fetchedAboutOutcome{Status: "error", ErrorMsg: "无法解析官方仓库默认分支提交号"}
	}
	commitSHA := strings.TrimSpace(brPayload.Commit.SHA)

	// 2. Fetch exact root ABOUT.md pinned at commitSHA (never reads README.md, About.md, about.md, or subdirectories).
	contentPath := "/repos/" + officialRepoFullName + "/contents/" + officialAboutFilename + "?ref=" + url.QueryEscape(commitSHA)
	cResp, err := githubAPIFetch(ctx, contentPath, prevETag, repoMaxAPIBytes)
	if err != nil {
		return fetchedAboutOutcome{Status: "offline", CommitSHA: commitSHA, ErrorMsg: "读取官方仓库 ABOUT.md 失败：" + err.Error()}
	}
	if until, limited := parseGitHubRateLimitUntil(cResp, now); limited {
		return fetchedAboutOutcome{Status: "rate_limited", CommitSHA: commitSHA, ErrorMsg: "GitHub API 请求达到限流", RetryAfterAt: until}
	}
	if cResp.NotModified && prevCommit != "" {
		return fetchedAboutOutcome{Status: "up_to_date", CommitSHA: commitSHA, ETag: fallback(cResp.ETag, prevETag)}
	}
	if cResp.StatusCode == http.StatusNotFound {
		return fetchedAboutOutcome{Status: "missing", CommitSHA: commitSHA, ErrorMsg: "官方仓库默认分支根目录尚无 ABOUT.md，保留当前已发布或内置文案"}
	}
	if cResp.StatusCode != http.StatusOK {
		return fetchedAboutOutcome{Status: "error", CommitSHA: commitSHA, ErrorMsg: fmt.Sprintf("读取 ABOUT.md 失败（HTTP %d）", cResp.StatusCode)}
	}
	var fileObj struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Path     string `json:"path"`
		Size     int64  `json:"size"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := json.Unmarshal(cResp.Body, &fileObj); err != nil {
		return fetchedAboutOutcome{Status: "error", CommitSHA: commitSHA, ErrorMsg: "无法解析 ABOUT.md 接口响应"}
	}
	if fileObj.Type != "file" || fileObj.Name != officialAboutFilename || fileObj.Path != officialAboutFilename {
		return fetchedAboutOutcome{Status: "missing", CommitSHA: commitSHA, ErrorMsg: "根目录 ABOUT.md 不是常规文件或名称大小写不符，已忽略"}
	}
	if fileObj.Size > repoMaxAboutBytes {
		return fetchedAboutOutcome{Status: "error", CommitSHA: commitSHA, ErrorMsg: "ABOUT.md 超出 1 MiB 大小限制"}
	}
	var raw []byte
	switch strings.ToLower(strings.TrimSpace(fileObj.Encoding)) {
	case "base64":
		cleaned := strings.ReplaceAll(strings.ReplaceAll(fileObj.Content, "\n", ""), "\r", "")
		dec, err := base64.StdEncoding.DecodeString(cleaned)
		if err != nil {
			return fetchedAboutOutcome{Status: "error", CommitSHA: commitSHA, ErrorMsg: "ABOUT.md Base64 解码失败"}
		}
		raw = dec
	case "":
		raw = []byte(fileObj.Content)
	default:
		return fetchedAboutOutcome{Status: "error", CommitSHA: commitSHA, ErrorMsg: "不支持的 ABOUT.md 传输编码"}
	}
	parsed := parseAboutMarkdown(raw)
	if parsed.FileError != "" {
		return fetchedAboutOutcome{
			Status:    "error",
			CommitSHA: commitSHA,
			ETag:      cResp.ETag,
			ErrorMsg:  parsed.FileError,
			Parsed:    parsed,
		}
	}
	return fetchedAboutOutcome{
		Status:    "ready",
		CommitSHA: commitSHA,
		ETag:      cResp.ETag,
		Parsed:    parsed,
	}
}

type fetchedReleasesOutcome struct {
	Status       string // "latest" | "available" | "no_release" | "rate_limited" | "offline" | "error"
	ETag         string
	ErrorMsg     string
	RetryAfterAt time.Time
	Latest       M
	HighestTag   string
	NotModified  bool
}

func fetchOfficialReleases(ctx context.Context, prevETag string, now time.Time) fetchedReleasesOutcome {
	type ghRelease struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		Draft       bool   `json:"draft"`
		Prerelease  bool   `json:"prerelease"`
		PublishedAt string `json:"published_at"`
		HTMLURL     string `json:"html_url"`
		Body        string `json:"body"`
	}
	type scoredRelease struct {
		ver semVer
		rel ghRelease
	}
	var candidates []scoredRelease
	var firstETag string

	for page := 1; page <= repoMaxReleasePages; page++ {
		apiPath := fmt.Sprintf("/repos/%s/releases?per_page=100&page=%d", officialRepoFullName, page)
		etag := ""
		if page == 1 {
			etag = prevETag
		}
		resp, err := githubAPIFetch(ctx, apiPath, etag, repoMaxAPIBytes)
		if err != nil {
			return fetchedReleasesOutcome{Status: "offline", ErrorMsg: "连接官方仓库发布列表失败：" + err.Error()}
		}
		if until, limited := parseGitHubRateLimitUntil(resp, now); limited {
			return fetchedReleasesOutcome{Status: "rate_limited", ErrorMsg: "GitHub API 请求达到限流", RetryAfterAt: until}
		}
		if page == 1 && resp.NotModified {
			return fetchedReleasesOutcome{NotModified: true, ETag: fallback(resp.ETag, prevETag)}
		}
		if resp.StatusCode != http.StatusOK {
			return fetchedReleasesOutcome{Status: "error", ErrorMsg: fmt.Sprintf("获取官方正式版本失败（HTTP %d）", resp.StatusCode)}
		}
		if page == 1 {
			firstETag = resp.ETag
		}
		var items []ghRelease
		if err := json.Unmarshal(resp.Body, &items); err != nil {
			return fetchedReleasesOutcome{Status: "error", ErrorMsg: "无法解析官方发布列表"}
		}
		for _, r := range items {
			if r.Draft || r.Prerelease {
				continue
			}
			v, ok := parseReleaseSemVer(r.TagName)
			if !ok {
				continue
			}
			candidates = append(candidates, scoredRelease{ver: v, rel: r})
		}
		if len(items) < 100 {
			break
		}
	}
	if len(candidates) == 0 {
		return fetchedReleasesOutcome{
			Status: "no_release",
			ETag:   firstETag,
		}
	}
	// Strictly compare by numeric SemVer (UPD-04: never rely on GitHub's "latest" flag).
	sort.Slice(candidates, func(i, j int) bool {
		return compareSemVer(candidates[i].ver, candidates[j].ver) > 0
	})
	top := candidates[0]
	notes, truncated := truncateReleaseNotes(top.rel.Body, repoMaxNotesBytes)
	safeURL := officialProjectURL + "/releases/tag/" + url.PathEscape(top.rel.TagName)
	latestMap := M{
		"tag":                 top.rel.TagName,
		"name":                strings.TrimSpace(top.rel.Name),
		"publishedAt":         strings.TrimSpace(top.rel.PublishedAt),
		"htmlUrl":             safeURL,
		"notes":               notes,
		"notesTruncated":      truncated,
		"signatureConfigured": false,
		"canDownload":         false,
		"downloadBlockedCode": "signing_key_pending_x27",
	}

	curVer, curIsRel := currentAppSemVer()
	status := "available"
	if curIsRel && compareSemVer(top.ver, curVer) <= 0 {
		status = "latest"
	}
	return fetchedReleasesOutcome{
		Status:     status,
		ETag:       firstETag,
		Latest:     latestMap,
		HighestTag: top.rel.TagName,
	}
}

func higherSemVerTag(a, b string) string {
	va, oka := parseReleaseSemVer(a)
	vb, okb := parseReleaseSemVer(b)
	switch {
	case oka && okb:
		if compareSemVer(va, vb) >= 0 {
			return a
		}
		return b
	case oka:
		return a
	case okb:
		return b
	default:
		return ""
	}
}

func (c *request) adminRepo(p []string) any {
	c.rejectRepoOverrideParams()
	if len(p) > 2 && p[2] != "" {
		bad()
	}
	seg1, seg2 := p[0], p[1]
	now := repoClock().UTC()

	// GET /admin/repo — read-only for both admin and superadmin (zero outbound network).
	if seg1 == "" && seg2 == "" && c.method == "GET" {
		return c.buildAdminRepoView(c.role == "superadmin")
	}

	// All write/network actions are strictly superadmin-only (UPD-01.3 / ADM-08).
	c.super()

	// PATCH /admin/repo/schedules
	if seg1 == "schedules" && seg2 == "" && c.method == "PATCH" {
		st := c.readRepoSyncState()
		aboutSch := st.s("about_schedule")
		updateSch := st.s("update_schedule")
		if c.data.has("aboutCheckSchedule") {
			v := strings.TrimSpace(c.data.s("aboutCheckSchedule"))
			if v != "off" && v != "daily" {
				bad()
			}
			aboutSch = v
		}
		if c.data.has("updateCheckSchedule") {
			v := strings.TrimSpace(c.data.s("updateCheckSchedule"))
			if v != "off" && v != "daily" && v != "weekly" {
				bad()
			}
			updateSch = v
		}
		if st.s("identity_status") == "mismatch" && (aboutSch != "off" || updateSch != "off") {
			fail(409, "repo_mismatch", "官方仓库身份核对异常，须先重新核对通过后才能开启定时检查")
		}
		c.rows(`update repo_sync_state set about_schedule=$1,update_schedule=$2,updated=$3::timestamptz where singleton=true`,
			aboutSch, updateSch, now.Format(time.RFC3339Nano))
		c.auditWith("repo-schedule-update", officialRepoFullName, "success", M{
			"aboutCheckSchedule":  aboutSch,
			"updateCheckSchedule": updateSch,
		})
		return c.buildAdminRepoView(true)
	}

	// POST /admin/repo/verify — superadmin explicit re-verification of fixed official repository.
	if seg1 == "verify" && seg2 == "" && c.method == "POST" {
		st := c.readRepoSyncState()
		if c.checkRateLimitAndDedupe(st, "last_verify_at", now) && st.s("identity_status") != "unverified" {
			view := c.buildAdminRepoView(true)
			view["actionResult"] = M{"ok": st.s("identity_status") == "verified", "status": st.s("identity_status"), "deduped": true}
			return view
		}
		prevETag := st.s("repo_etag")
		if st.s("identity_status") == "mismatch" {
			prevETag = "" // Always do a fresh check when recovering from mismatch.
		}
		prevBranch := st.s("default_branch")
		prevObs := decodeJSONMap(st["observed_repo"])

		var outcome repoIdentityOutcome
		c.withNoTx(func() {
			outcome = verifyOfficialRepoIdentity(c.r.Context(), prevETag, prevBranch, prevObs, now)
		})
		c.rows("select pg_advisory_xact_lock(915278)")
		switch outcome.Status {
		case "verified":
			c.rows(`update repo_sync_state set
				identity_status='verified',
				identity_checked_at=$1::timestamptz,
				identity_error='',
				observed_repo=$2::jsonb,
				default_branch=$3,
				repo_etag=$4,
				last_verify_at=$1::timestamptz,
				about_status=case when about_status='repo_mismatch' then 'never' else about_status end,
				update_status=case when update_status='repo_mismatch' then 'never' else update_status end,
				updated=$1::timestamptz
				where singleton=true`,
				now.Format(time.RFC3339Nano), jsonStr(outcome.Observed), outcome.DefaultBranch, outcome.ETag)
			c.auditWith("repo-identity-verify", officialRepoFullName, "success", M{
				"expectedRepoId":  officialRepoID,
				"expectedOwnerId": officialOwnerID,
				"observed":        outcome.Observed,
			})
		case "mismatch":
			c.applyRepoIdentityMismatch(outcome.Observed, outcome.ErrorMsg, now, c.uid, c.role, c.auditIP())
			c.rows("update repo_sync_state set last_verify_at=$1::timestamptz where singleton=true", now.Format(time.RFC3339Nano))
		case "rate_limited":
			c.applyRepoRateLimit(outcome.RetryAfterAt, "verify", now)
			c.auditWith("repo-identity-verify", officialRepoFullName, "failure", M{"status": "rate_limited", "retryAfterAt": outcome.RetryAfterAt.Format(time.RFC3339)})
		default:
			c.rows(`update repo_sync_state set identity_checked_at=$1::timestamptz,identity_error=$2,last_verify_at=$1::timestamptz,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), outcome.ErrorMsg)
			c.auditWith("repo-identity-verify", officialRepoFullName, "failure", M{"status": outcome.Status, "error": outcome.ErrorMsg})
		}
		view := c.buildAdminRepoView(true)
		view["actionResult"] = M{
			"ok":           outcome.Status == "verified",
			"status":       outcome.Status,
			"error":        outcome.ErrorMsg,
			"retryAfterAt": formatOptionalTime(outcome.RetryAfterAt),
		}
		return view
	}

	// POST /admin/repo/about/refresh
	if seg1 == "about" && seg2 == "refresh" && c.method == "POST" {
		st := c.readRepoSyncState()
		if st.s("identity_status") == "mismatch" {
			fail(409, "repo_mismatch", "官方仓库身份核对不通过，已停用关于正文刷新；请先点击「重新核对」")
		}
		if c.checkRateLimitAndDedupe(st, "last_about_refresh_at", now) && st.s("about_status") != "never" {
			view := c.buildAdminRepoView(true)
			view["actionResult"] = M{"ok": true, "status": st.s("about_status"), "deduped": true}
			return view
		}
		prevRepoETag := st.s("repo_etag")
		prevBranch := st.s("default_branch")
		prevObs := decodeJSONMap(st["observed_repo"])
		prevAboutETag := st.s("about_etag")
		prevCommit := st.s("about_commit")

		var idOut repoIdentityOutcome
		var abOut fetchedAboutOutcome
		c.withNoTx(func() {
			idOut = verifyOfficialRepoIdentity(c.r.Context(), prevRepoETag, prevBranch, prevObs, now)
			if idOut.Status == "verified" {
				abOut = fetchOfficialAbout(c.r.Context(), idOut.DefaultBranch, prevAboutETag, prevCommit, now)
			}
		})
		c.rows("select pg_advisory_xact_lock(915278)")
		if idOut.Status == "mismatch" {
			c.applyRepoIdentityMismatch(idOut.Observed, idOut.ErrorMsg, now, c.uid, c.role, c.auditIP())
			view := c.buildAdminRepoView(true)
			view["actionResult"] = M{"ok": false, "status": "repo_mismatch", "error": idOut.ErrorMsg}
			return view
		}
		if idOut.Status == "rate_limited" {
			c.applyRepoRateLimit(idOut.RetryAfterAt, "about", now)
			c.auditWith("about-sync-refresh", officialRepoFullName, "failure", M{"status": "rate_limited"})
			view := c.buildAdminRepoView(true)
			view["actionResult"] = M{"ok": false, "status": "rate_limited", "error": idOut.ErrorMsg, "retryAfterAt": formatOptionalTime(idOut.RetryAfterAt)}
			return view
		}
		if idOut.Status != "verified" {
			c.rows(`update repo_sync_state set about_status='error',about_checked_at=$1::timestamptz,about_error=$2,last_about_refresh_at=$1::timestamptz,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), idOut.ErrorMsg)
			c.auditWith("about-sync-refresh", officialRepoFullName, "failure", M{"status": idOut.Status, "error": idOut.ErrorMsg})
			view := c.buildAdminRepoView(true)
			view["actionResult"] = M{"ok": false, "status": idOut.Status, "error": idOut.ErrorMsg}
			return view
		}
		// Identity verified; persist identity fields first.
		c.rows(`update repo_sync_state set identity_status='verified',identity_checked_at=$1::timestamptz,identity_error='',observed_repo=$2::jsonb,default_branch=$3,repo_etag=$4,last_about_refresh_at=$1::timestamptz,updated=$1::timestamptz where singleton=true`,
			now.Format(time.RFC3339Nano), jsonStr(idOut.Observed), idOut.DefaultBranch, idOut.ETag)

		switch abOut.Status {
		case "rate_limited":
			c.applyRepoRateLimit(abOut.RetryAfterAt, "about", now)
			c.auditWith("about-sync-refresh", officialRepoFullName, "failure", M{"status": "rate_limited", "commit": abOut.CommitSHA})
		case "up_to_date":
			c.rows(`update repo_sync_state set about_status='up_to_date',about_checked_at=$1::timestamptz,about_error='',about_commit=$2,about_etag=$3,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), abOut.CommitSHA, abOut.ETag)
			c.auditWith("about-sync-refresh", officialRepoFullName, "success", M{"status": "up_to_date", "commit": abOut.CommitSHA})
		case "ready":
			pending := M{
				"commit":        abOut.CommitSHA,
				"defaultBranch": idOut.DefaultBranch,
				"fetchedAt":     now.Format(time.RFC3339),
				"fileError":     abOut.Parsed.FileError,
				"fileErrorLine": abOut.Parsed.FileErrorLine,
				"languages":     abOut.Parsed.Languages,
			}
			c.rows(`update repo_sync_state set about_status='ready',about_checked_at=$1::timestamptz,about_error='',about_commit=$2,about_etag=$3,about_pending=$4::jsonb,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), abOut.CommitSHA, abOut.ETag, jsonStr(pending))
			c.auditWith("about-sync-refresh", officialRepoFullName, "success", M{"status": "ready", "commit": abOut.CommitSHA})
		case "missing":
			c.rows(`update repo_sync_state set about_status='missing',about_checked_at=$1::timestamptz,about_error=$2,about_commit=$3,about_pending='{}'::jsonb,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), abOut.ErrorMsg, abOut.CommitSHA)
			c.auditWith("about-sync-refresh", officialRepoFullName, "failure", M{"status": "missing", "commit": abOut.CommitSHA})
		default:
			// Store fileError details in pending when parse failed so UI can show exact line numbers; live /about is untouched.
			pendingJSON := "{}"
			if abOut.Parsed.FileError != "" {
				pendingJSON = jsonStr(M{
					"commit":        abOut.CommitSHA,
					"defaultBranch": idOut.DefaultBranch,
					"fetchedAt":     now.Format(time.RFC3339),
					"fileError":     abOut.Parsed.FileError,
					"fileErrorLine": abOut.Parsed.FileErrorLine,
					"languages":     abOut.Parsed.Languages,
				})
			}
			c.rows(`update repo_sync_state set about_status='error',about_checked_at=$1::timestamptz,about_error=$2,about_commit=$3,about_pending=$4::jsonb,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), abOut.ErrorMsg, abOut.CommitSHA, pendingJSON)
			c.auditWith("about-sync-refresh", officialRepoFullName, "failure", M{"status": abOut.Status, "commit": abOut.CommitSHA, "error": abOut.ErrorMsg})
		}
		view := c.buildAdminRepoView(true)
		view["actionResult"] = M{
			"ok":           abOut.Status == "ready" || abOut.Status == "up_to_date",
			"status":       abOut.Status,
			"commit":       abOut.CommitSHA,
			"error":        abOut.ErrorMsg,
			"retryAfterAt": formatOptionalTime(abOut.RetryAfterAt),
		}
		return view
	}

	// POST /admin/repo/about/publish — publish selected valid languages from pending ABOUT.md candidate.
	if seg1 == "about" && seg2 == "publish" && c.method == "POST" {
		st := c.readRepoSyncState()
		if st.s("identity_status") == "mismatch" {
			fail(409, "repo_mismatch", "官方仓库身份核对异常，禁止发布来自仓库的待预览正文")
		}
		pending := decodeJSONMap(st["about_pending"])
		if len(pending) == 0 || pending.s("commit") == "" {
			fail(400, "invalid", "当前没有可发布的官方仓库 ABOUT.md 待预览内容，请先刷新内容")
		}
		if pending.s("fileError") != "" {
			fail(400, "invalid", pending.s("fileError"))
		}
		if wantCommit := strings.TrimSpace(c.data.s("commit")); wantCommit != "" && wantCommit != pending.s("commit") {
			conflict()
		}
		rawLangs, ok := c.data["languages"].([]any)
		if !ok || len(rawLangs) == 0 {
			bad()
		}
		pendingLangs := decodeJSONMap(pending["languages"])
		selected := make([]string, 0, len(rawLangs))
		seen := map[string]bool{}
		for _, item := range rawLangs {
			l := strings.TrimSpace(fmt.Sprint(item))
			if l != "zh" && l != "en" && l != "ja" {
				bad()
			}
			if seen[l] {
				continue
			}
			seen[l] = true
			entry := decodeJSONMap(pendingLangs[l])
			if entry.s("status") != "ready" || strings.TrimSpace(entry.s("markdown")) == "" {
				errTxt := entry.s("error")
				if errTxt == "" {
					errTxt = fmt.Sprintf("语言 %s 在本次 ABOUT.md 中不存在或未通过校验，无法发布", l)
				}
				fail(400, "invalid", errTxt)
			}
			selected = append(selected, l)
		}

		curTitles, curBodies, wasPub, _, _ := c.liveAboutContentByLang()
		curVer := int64(0)
		if row := c.one("select version from pages where slug='about'"); row != nil && wasPub {
			curVer = row.n("version")
		}
		meta := decodeJSONMap(st["about_published_meta"])
		commitSHA := pending.s("commit")
		nowStr := now.Format(time.RFC3339)

		for _, l := range selected {
			entry := decodeJSONMap(pendingLangs[l])
			titleText := fallback(strings.TrimSpace(entry.s("title")), defaultAboutTitleForLang(l))
			mdText := entry.s("markdown")
			curTitles[l] = titleText
			curBodies[l] = mdText
			snap := c.one(`insert into about_snapshots(repo_id,commit_sha,lang,source,title,markdown,status,published_by)
				values($1,$2,$3,'repo',$4,$5,'published',$6) returning id`,
				officialRepoID, commitSHA, l, titleText, mdText, c.uid)
			c.trimAboutSnapshots(l)
			meta[l] = M{
				"source":     "repo",
				"commit":     commitSHA,
				"updatedAt":  nowStr,
				"snapshotId": snap.n("id"),
			}
		}

		site := c.settings("site")
		fbLocale := fallback(normalizePageLang(site.s("locale")), "zh")
		primaryTitle, primaryBody, _, _, _ := resolveLocalizedPage(curTitles, curBodies, "", "", fbLocale, fbLocale)
		nextVer := curVer + 1
		c.rows(`insert into pages(slug,title,body,version,updated,published,titles,bodies,effective_at)
			values('about',$1,$2,$3,$6::timestamptz,true,$4::jsonb,$5::jsonb,$6::timestamptz)
			on conflict(slug) do update set
				title=excluded.title,
				body=excluded.body,
				version=excluded.version,
				updated=excluded.updated,
				published=true,
				titles=excluded.titles,
				bodies=excluded.bodies,
				effective_at=excluded.effective_at`,
			primaryTitle, primaryBody, nextVer, jsonStr(curTitles), jsonStr(curBodies), now.Format(time.RFC3339Nano))
		c.rows("update repo_sync_state set about_published_meta=$1::jsonb,updated=$2::timestamptz where singleton=true",
			jsonStr(meta), now.Format(time.RFC3339Nano))
		c.auditWith("about-sync-publish", officialRepoFullName, "success", M{
			"commit":    commitSHA,
			"languages": selected,
			"version":   nextVer,
		})
		return c.buildAdminRepoView(true)
	}

	// POST /admin/repo/about/rollback — offline per-language rollback among last 10 snapshots (UPD-03).
	if seg1 == "about" && seg2 == "rollback" && c.method == "POST" {
		l := strings.TrimSpace(c.data.s("lang"))
		if l != "zh" && l != "en" && l != "ja" {
			bad()
		}
		snaps := c.rows("select id,commit_sha,source,title,markdown,created from about_snapshots where lang=$1 and status='published' order by id desc limit 2", l)
		if len(snaps) == 0 {
			fail(409, "conflict", "该语言尚无历史快照可撤回")
		}
		curSnap := snaps[0]
		c.rows("update about_snapshots set status='reverted' where id=$1", curSnap.n("id"))
		var prevSnap M
		if len(snaps) > 1 {
			prevSnap = snaps[1]
		}
		c.applyAboutLangState(l, prevSnap, now)
		c.auditWith("about-sync-rollback", officialRepoFullName, "success", M{
			"lang":            l,
			"revertedSnapId":  curSnap.n("id"),
			"restoredSource":  snapshotSourceOrBuiltin(prevSnap),
			"restoredCommit":  snapshotCommitOrEmpty(prevSnap),
		})
		return c.buildAdminRepoView(true)
	}

	// POST /admin/repo/about/restore-builtin — offline restore of a language to built-in copy, reversible (UPD-08).
	if seg1 == "about" && seg2 == "restore-builtin" && c.method == "POST" {
		l := strings.TrimSpace(c.data.s("lang"))
		if l != "zh" && l != "en" && l != "ja" {
			bad()
		}
		snap := c.one(`insert into about_snapshots(repo_id,commit_sha,lang,source,title,markdown,status,published_by)
			values($1,'',$2,'builtin','','','published',$3) returning id,commit_sha,source,title,markdown,created`,
			officialRepoID, l, c.uid)
		c.trimAboutSnapshots(l)
		c.applyAboutLangState(l, snap, now)
		c.auditWith("about-restore-builtin", officialRepoFullName, "success", M{
			"lang":       l,
			"snapshotId": snap.n("id"),
		})
		return c.buildAdminRepoView(true)
	}

	// POST /admin/repo/updates/check — superadmin explicit check of official GitHub Releases (UPD-04 / UPD-05 / X-27).
	if seg1 == "updates" && seg2 == "check" && c.method == "POST" {
		st := c.readRepoSyncState()
		if st.s("identity_status") == "mismatch" {
			fail(409, "repo_mismatch", "官方仓库身份核对不通过，已停用更新检查；请先点击「重新核对」")
		}
		if c.checkRateLimitAndDedupe(st, "last_update_check_at", now) && st.s("update_status") != "never" {
			view := c.buildAdminRepoView(true)
			view["actionResult"] = M{"ok": true, "status": st.s("update_status"), "deduped": true}
			return view
		}
		prevRepoETag := st.s("repo_etag")
		prevBranch := st.s("default_branch")
		prevObs := decodeJSONMap(st["observed_repo"])
		prevRelETag := st.s("releases_etag")
		prevHighest := st.s("highest_seen_tag")
		prevNotified := st.s("update_notified_tag")

		var idOut repoIdentityOutcome
		var relOut fetchedReleasesOutcome
		c.withNoTx(func() {
			idOut = verifyOfficialRepoIdentity(c.r.Context(), prevRepoETag, prevBranch, prevObs, now)
			if idOut.Status == "verified" {
				relOut = fetchOfficialReleases(c.r.Context(), prevRelETag, now)
			}
		})
		c.rows("select pg_advisory_xact_lock(915278)")
		if idOut.Status == "mismatch" {
			c.applyRepoIdentityMismatch(idOut.Observed, idOut.ErrorMsg, now, c.uid, c.role, c.auditIP())
			view := c.buildAdminRepoView(true)
			view["actionResult"] = M{"ok": false, "status": "repo_mismatch", "error": idOut.ErrorMsg}
			return view
		}
		if idOut.Status == "rate_limited" {
			c.applyRepoRateLimit(idOut.RetryAfterAt, "updates", now)
			c.auditWith("repo-update-check", officialRepoFullName, "failure", M{"status": "rate_limited"})
			view := c.buildAdminRepoView(true)
			view["actionResult"] = M{"ok": false, "status": "rate_limited", "error": idOut.ErrorMsg, "retryAfterAt": formatOptionalTime(idOut.RetryAfterAt)}
			return view
		}
		if idOut.Status != "verified" {
			c.rows(`update repo_sync_state set update_status=$1,update_checked_at=$2::timestamptz,update_error=$3,last_update_check_at=$2::timestamptz,updated=$2::timestamptz where singleton=true`,
				idOut.Status, now.Format(time.RFC3339Nano), idOut.ErrorMsg)
			c.auditWith("repo-update-check", officialRepoFullName, "failure", M{"status": idOut.Status, "error": idOut.ErrorMsg})
			view := c.buildAdminRepoView(true)
			view["actionResult"] = M{"ok": false, "status": idOut.Status, "error": idOut.ErrorMsg}
			return view
		}

		c.rows(`update repo_sync_state set identity_status='verified',identity_checked_at=$1::timestamptz,identity_error='',observed_repo=$2::jsonb,default_branch=$3,repo_etag=$4,last_update_check_at=$1::timestamptz,updated=$1::timestamptz where singleton=true`,
			now.Format(time.RFC3339Nano), jsonStr(idOut.Observed), idOut.DefaultBranch, idOut.ETag)

		if relOut.NotModified {
			c.rows(`update repo_sync_state set update_checked_at=$1::timestamptz,update_error='',releases_etag=$2,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), relOut.ETag)
			c.auditWith("repo-update-check", officialRepoFullName, "success", M{"status": st.s("update_status"), "notModified": true})
			view := c.buildAdminRepoView(true)
			view["actionResult"] = M{"ok": true, "status": st.s("update_status"), "notModified": true}
			return view
		}

		switch relOut.Status {
		case "rate_limited":
			c.applyRepoRateLimit(relOut.RetryAfterAt, "updates", now)
			c.auditWith("repo-update-check", officialRepoFullName, "failure", M{"status": "rate_limited"})
		case "no_release":
			c.rows(`update repo_sync_state set update_status='no_release',update_checked_at=$1::timestamptz,update_error='',releases_etag=$2,update_latest='{}'::jsonb,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), relOut.ETag)
			c.auditWith("repo-update-check", officialRepoFullName, "success", M{"status": "no_release"})
		case "latest", "available":
			newHighest := higherSemVerTag(prevHighest, relOut.HighestTag)
			notifiedTag := prevNotified
			if relOut.Status == "available" && relOut.HighestTag != "" && relOut.HighestTag != prevNotified {
				c.notifyRole("superadmin", fmt.Sprintf("官方项目发布了新版本 %s，请在管理后台「站点与代理 → 版本与更新」查看发行说明（不自动下载或安装）。", relOut.HighestTag))
				notifiedTag = relOut.HighestTag
			}
			c.rows(`update repo_sync_state set update_status=$1,update_checked_at=$2::timestamptz,update_error='',releases_etag=$3,update_latest=$4::jsonb,highest_seen_tag=$5,update_notified_tag=$6,updated=$2::timestamptz where singleton=true`,
				relOut.Status, now.Format(time.RFC3339Nano), relOut.ETag, jsonStr(relOut.Latest), newHighest, notifiedTag)
			c.auditWith("repo-update-check", officialRepoFullName, "success", M{"status": relOut.Status, "latestTag": relOut.HighestTag})
		default:
			c.rows(`update repo_sync_state set update_status=$1,update_checked_at=$2::timestamptz,update_error=$3,updated=$2::timestamptz where singleton=true`,
				relOut.Status, now.Format(time.RFC3339Nano), relOut.ErrorMsg)
			c.auditWith("repo-update-check", officialRepoFullName, "failure", M{"status": relOut.Status, "error": relOut.ErrorMsg})
		}
		view := c.buildAdminRepoView(true)
		view["actionResult"] = M{
			"ok":           relOut.Status == "latest" || relOut.Status == "available" || relOut.Status == "no_release",
			"status":       relOut.Status,
			"latestTag":    relOut.HighestTag,
			"error":        relOut.ErrorMsg,
			"retryAfterAt": formatOptionalTime(relOut.RetryAfterAt),
		}
		return view
	}

	bad()
	return nil
}

func snapshotSourceOrBuiltin(snap M) string {
	if snap == nil || snap.s("source") == "" {
		return "builtin"
	}
	return snap.s("source")
}

func snapshotCommitOrEmpty(snap M) string {
	if snap == nil {
		return ""
	}
	return snap.s("commit_sha")
}

func (c *request) applyAboutLangState(l string, snap M, now time.Time) {
	st := c.readRepoSyncState()
	meta := decodeJSONMap(st["about_published_meta"])
	curTitles, curBodies, wasPub, _, _ := c.liveAboutContentByLang()
	curVer := int64(0)
	if row := c.one("select version from pages where slug='about'"); row != nil && wasPub {
		curVer = row.n("version")
	}
	if snap == nil || snap.s("source") == "builtin" || strings.TrimSpace(snap.s("markdown")) == "" {
		delete(curTitles, l)
		delete(curBodies, l)
		meta[l] = M{"source": "builtin", "commit": "", "updatedAt": now.Format(time.RFC3339)}
	} else {
		curTitles[l] = fallback(strings.TrimSpace(snap.s("title")), defaultAboutTitleForLang(l))
		curBodies[l] = snap.s("markdown")
		meta[l] = M{
			"source":     snap.s("source"),
			"commit":     snap.s("commit_sha"),
			"updatedAt":  fallback(snap.s("created"), now.Format(time.RFC3339)),
			"snapshotId": snap.n("id"),
		}
	}
	hasAny := false
	for _, k := range pageLangOrder {
		if strings.TrimSpace(curBodies.s(k)) != "" {
			hasAny = true
			break
		}
	}
	site := c.settings("site")
	fbLocale := fallback(normalizePageLang(site.s("locale")), "zh")
	primaryTitle, primaryBody, _, _, _ := resolveLocalizedPage(curTitles, curBodies, "", "", fbLocale, fbLocale)
	nextVer := curVer + 1
	if !hasAny {
		if c.one("select 1 x from pages where slug='about'") != nil {
			c.rows(`update pages set title='',body='',published=false,titles='{}'::jsonb,bodies='{}'::jsonb,updated=$1::timestamptz where slug='about'`,
				now.Format(time.RFC3339Nano))
		}
	} else {
		c.rows(`insert into pages(slug,title,body,version,updated,published,titles,bodies,effective_at)
			values('about',$1,$2,$3,$6::timestamptz,true,$4::jsonb,$5::jsonb,$6::timestamptz)
			on conflict(slug) do update set
				title=excluded.title,
				body=excluded.body,
				version=excluded.version,
				updated=excluded.updated,
				published=true,
				titles=excluded.titles,
				bodies=excluded.bodies,
				effective_at=excluded.effective_at`,
			primaryTitle, primaryBody, nextVer, jsonStr(curTitles), jsonStr(curBodies), now.Format(time.RFC3339Nano))
	}
	c.rows("update repo_sync_state set about_published_meta=$1::jsonb,updated=$2::timestamptz where singleton=true",
		jsonStr(meta), now.Format(time.RFC3339Nano))
}

func formatOptionalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// runScheduledRepoChecks runs optional background checks ONLY when the superadmin has explicitly
// enabled about_schedule or update_schedule (both default to 'off', UPD-02). Never auto-publishes
// ABOUT.md and never downloads or installs software updates.
func (d *db) runScheduledRepoChecks() {
	now := repoClock().UTC()
	st := d.readRepoSyncState()
	if st == nil || st.s("identity_status") == "mismatch" {
		return
	}
	if until, ok := parseTimeRFC3339(st.s("rate_limit_until")); ok && until.After(now) {
		return
	}
	aboutDue := false
	if st.s("about_schedule") == "daily" {
		last, ok := parseTimeRFC3339(st.s("about_checked_at"))
		if !ok || now.Sub(last) >= 24*time.Hour {
			aboutDue = true
		}
	}
	updateDue := false
	switch st.s("update_schedule") {
	case "daily":
		last, ok := parseTimeRFC3339(st.s("update_checked_at"))
		if !ok || now.Sub(last) >= 24*time.Hour {
			updateDue = true
		}
	case "weekly":
		last, ok := parseTimeRFC3339(st.s("update_checked_at"))
		if !ok || now.Sub(last) >= 7*24*time.Hour {
			updateDue = true
		}
	}
	if !aboutDue && !updateDue {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), repoRequestTimeout*2)
	defer cancel()

	idOut := verifyOfficialRepoIdentity(ctx, st.s("repo_etag"), st.s("default_branch"), decodeJSONMap(st["observed_repo"]), now)
	if idOut.Status == "mismatch" {
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915278)")
		d.applyRepoIdentityMismatch(idOut.Observed, idOut.ErrorMsg, now, "system", "system", "")
		d.rows("commit")
		d.flushNotifications()
		return
	}
	if idOut.Status == "rate_limited" {
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915278)")
		d.applyRepoRateLimit(idOut.RetryAfterAt, "verify", now)
		d.rows("commit")
		return
	}
	if idOut.Status != "verified" {
		return
	}

	if aboutDue {
		abOut := fetchOfficialAbout(ctx, idOut.DefaultBranch, st.s("about_etag"), st.s("about_commit"), now)
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915278)")
		d.rows(`update repo_sync_state set identity_status='verified',identity_checked_at=$1::timestamptz,identity_error='',observed_repo=$2::jsonb,default_branch=$3,repo_etag=$4,updated=$1::timestamptz where singleton=true`,
			now.Format(time.RFC3339Nano), jsonStr(idOut.Observed), idOut.DefaultBranch, idOut.ETag)
		switch abOut.Status {
		case "rate_limited":
			d.applyRepoRateLimit(abOut.RetryAfterAt, "about", now)
		case "up_to_date":
			d.rows(`update repo_sync_state set about_status='up_to_date',about_checked_at=$1::timestamptz,about_error='',about_commit=$2,about_etag=$3,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), abOut.CommitSHA, abOut.ETag)
		case "ready":
			pending := M{
				"commit":        abOut.CommitSHA,
				"defaultBranch": idOut.DefaultBranch,
				"fetchedAt":     now.Format(time.RFC3339),
				"fileError":     abOut.Parsed.FileError,
				"fileErrorLine": abOut.Parsed.FileErrorLine,
				"languages":     abOut.Parsed.Languages,
			}
			notifiedCommit := st.s("about_notified_commit")
			if abOut.CommitSHA != "" && abOut.CommitSHA != notifiedCommit && abOut.CommitSHA != st.s("about_commit") {
				d.notifyRole("superadmin", "官方仓库 ABOUT.md 检测到新内容（已存为待预览草稿，不会自动发布），请在「站点与代理 → 官方仓库」预览后决定是否发布。")
				notifiedCommit = abOut.CommitSHA
			}
			d.rows(`update repo_sync_state set about_status='ready',about_checked_at=$1::timestamptz,about_error='',about_commit=$2,about_etag=$3,about_pending=$4::jsonb,about_notified_commit=$5,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), abOut.CommitSHA, abOut.ETag, jsonStr(pending), notifiedCommit)
		case "missing":
			d.rows(`update repo_sync_state set about_status='missing',about_checked_at=$1::timestamptz,about_error=$2,about_commit=$3,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), abOut.ErrorMsg, abOut.CommitSHA)
		default:
			d.rows(`update repo_sync_state set about_status='error',about_checked_at=$1::timestamptz,about_error=$2,about_commit=$3,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), abOut.ErrorMsg, abOut.CommitSHA)
		}
		d.rows("commit")
		d.flushNotifications()
	}

	if updateDue {
		relOut := fetchOfficialReleases(ctx, st.s("releases_etag"), now)
		d.rows("begin")
		d.rows("select pg_advisory_xact_lock(915278)")
		d.rows(`update repo_sync_state set identity_status='verified',identity_checked_at=$1::timestamptz,identity_error='',observed_repo=$2::jsonb,default_branch=$3,repo_etag=$4,updated=$1::timestamptz where singleton=true`,
			now.Format(time.RFC3339Nano), jsonStr(idOut.Observed), idOut.DefaultBranch, idOut.ETag)
		if relOut.NotModified {
			d.rows(`update repo_sync_state set update_checked_at=$1::timestamptz,update_error='',releases_etag=$2,updated=$1::timestamptz where singleton=true`,
				now.Format(time.RFC3339Nano), relOut.ETag)
		} else {
			switch relOut.Status {
			case "rate_limited":
				d.applyRepoRateLimit(relOut.RetryAfterAt, "updates", now)
			case "no_release":
				d.rows(`update repo_sync_state set update_status='no_release',update_checked_at=$1::timestamptz,update_error='',releases_etag=$2,update_latest='{}'::jsonb,updated=$1::timestamptz where singleton=true`,
					now.Format(time.RFC3339Nano), relOut.ETag)
			case "latest", "available":
				newHighest := higherSemVerTag(st.s("highest_seen_tag"), relOut.HighestTag)
				notifiedTag := st.s("update_notified_tag")
				if relOut.Status == "available" && relOut.HighestTag != "" && relOut.HighestTag != notifiedTag {
					d.notifyRole("superadmin", fmt.Sprintf("官方项目发布了新版本 %s，请在管理后台「站点与代理 → 版本与更新」查看发行说明（不自动下载或安装）。", relOut.HighestTag))
					notifiedTag = relOut.HighestTag
				}
				d.rows(`update repo_sync_state set update_status=$1,update_checked_at=$2::timestamptz,update_error='',releases_etag=$3,update_latest=$4::jsonb,highest_seen_tag=$5,update_notified_tag=$6,updated=$2::timestamptz where singleton=true`,
					relOut.Status, now.Format(time.RFC3339Nano), relOut.ETag, jsonStr(relOut.Latest), newHighest, notifiedTag)
			default:
				d.rows(`update repo_sync_state set update_status=$1,update_checked_at=$2::timestamptz,update_error=$3,updated=$2::timestamptz where singleton=true`,
					relOut.Status, now.Format(time.RFC3339Nano), relOut.ErrorMsg)
			}
		}
		d.rows("commit")
		d.flushNotifications()
	}
}

func (d *db) repoDashboardNotice() M {
	st := d.readRepoSyncState()
	if st == nil {
		return nil
	}
	out := M{}
	if st.s("identity_status") == "mismatch" {
		out["identityMismatch"] = true
		out["identityError"] = st.s("identity_error")
	}
	if st.s("update_status") == "available" {
		latest := decodeJSONMap(st["update_latest"])
		if tag := latest.s("tag"); tag != "" {
			out["updateAvailableTag"] = tag
			out["updatePublishedAt"] = latest.s("publishedAt")
		}
	}
	pending := decodeJSONMap(st["about_pending"])
	if st.s("about_status") == "ready" && pending.s("commit") != "" && pending.s("fileError") == "" {
		pubMeta := decodeJSONMap(st["about_published_meta"])
		allSameCommit := true
		for _, l := range pageLangOrder {
			pl := decodeJSONMap(decodeJSONMap(pending["languages"])[l])
			if pl.s("status") == "ready" && decodeJSONMap(pubMeta[l]).s("commit") != pending.s("commit") {
				allSameCommit = false
				break
			}
		}
		if !allSameCommit {
			out["aboutPendingCommit"] = pending.s("commit")
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
