// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/hmac"
	"crypto/rand"
	_ "embed"
	"fmt"
	"math/big"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
)

//go:embed migrations/mail_001.sql
var mailMigration string

//go:embed migrations/mail_002.sql
var mailInvitePurposeMigration string

const mailLogRetentionDays = 90

func (d *db) mailSchema() {
	if d.one("select v from storage_revision where v=12") == nil {
		d.rows(mailMigration)
		d.rows("insert into storage_revision values(12)")
	}
}

func (d *db) cleanExpiredMailLogs() {
	d.rows("delete from mail_logs where created<now()-make_interval(days=>$1)", mailLogRetentionDays)
}

func validEmailFormat(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n") {
		return false
	}
	a, e := mail.ParseAddress(trimmed)
	return e == nil && a.Address == trimmed
}

func maskEmail(raw string) string {
	trimmed := strings.TrimSpace(raw)
	local, domain, ok := strings.Cut(trimmed, "@")
	if !ok || local == "" || domain == "" {
		return "***"
	}
	runes := []rune(local)
	switch len(runes) {
	case 1:
		return "*@" + domain
	case 2:
		return string(runes[:1]) + "***@" + domain
	default:
		return string(runes[:2]) + "***@" + domain
	}
}

func smtpConfiguredStatus() (bool, string) {
	addr, from := os.Getenv("DRIVE_SMTP"), strings.TrimSpace(os.Getenv("DRIVE_FROM"))
	host, port, e := net.SplitHostPort(addr)
	if e != nil || host != "127.0.0.1" || port == "" || !validEmailFormat(from) {
		return false, ""
	}
	return true, maskEmail(from)
}

func smtpConfig() (string, string) {
	addr, from := os.Getenv("DRIVE_SMTP"), strings.TrimSpace(os.Getenv("DRIVE_FROM"))
	host, port, e := net.SplitHostPort(addr)
	if e != nil || host != "127.0.0.1" || port == "" || !validEmailFormat(from) {
		fail(503, "smtp", "未配置本地 SMTP 中继")
	}
	return addr, from
}
func address(s string) {
	if !validEmailFormat(s) {
		bad()
	}
}

func recordMailLog(to, purpose, status, errCode, actor string, durationMs int64) {
	switch purpose {
	case "test", "login", "reset", "verify", "security", "invite":
	default:
		purpose = "security"
	}
	if status != "sent" {
		status = "failed"
	}
	if durationMs < 0 {
		durationMs = 0
	}
	masked := maskEmail(to)
	defer func() { _ = recover() }()
	d := connect()
	defer d.close()
	d.rows("BEGIN")
	d.rows("insert into mail_logs(recipient_masked,purpose,channel,status,duration_ms,error_code,actor) values($1,$2,'smtp',$3,$4,$5,$6)",
		masked, purpose, status, durationMs, errCode, actor)
	d.rows("COMMIT")
}

func sendSMTPMIME(to string, rm renderedMail, logo *mailInlineLogo) (durationMs int64, errCode string, userMsg string) {
	start := time.Now()
	addr, from := os.Getenv("DRIVE_SMTP"), strings.TrimSpace(os.Getenv("DRIVE_FROM"))
	host, port, e := net.SplitHostPort(addr)
	if e != nil || host != "127.0.0.1" || port == "" || !validEmailFormat(from) {
		return 0, "smtp_unconfigured", "未配置本地 SMTP 中继"
	}
	elapsed := func() int64 { return time.Since(start).Milliseconds() }
	conn, e := net.DialTimeout("tcp", addr, 3*time.Second)
	if e != nil {
		return elapsed(), "smtp_connect_failed", "本地 SMTP 中继连接失败"
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	client, e := smtp.NewClient(conn, "127.0.0.1")
	if e != nil {
		return elapsed(), "smtp_delivery_failed", "邮件发送失败"
	}
	defer client.Close()
	if e = client.Mail(from); e != nil {
		return elapsed(), "smtp_delivery_failed", "邮件发送失败"
	}
	if e = client.Rcpt(to); e != nil {
		return elapsed(), "smtp_delivery_failed", "邮件发送失败"
	}
	w, e := client.Data()
	if e != nil {
		return elapsed(), "smtp_delivery_failed", "邮件发送失败"
	}
	raw := buildMIMEMessage(from, to, rm, logo)
	if _, e = w.Write(raw); e != nil {
		_ = w.Close()
		return elapsed(), "smtp_delivery_failed", "邮件发送失败"
	}
	if e = w.Close(); e != nil {
		return elapsed(), "smtp_delivery_failed", "邮件发送失败"
	}
	if e = client.Quit(); e != nil {
		return elapsed(), "smtp_delivery_failed", "邮件发送失败"
	}
	return elapsed(), "", ""
}

func sendSMTP(to, msg string) (durationMs int64, errCode string, userMsg string) {
	rm := renderMailTemplate(mailKindSecurity, "zh", "UntitledDrive", mailTemplateParams{CustomDetail: msg}, false)
	return sendSMTPMIME(to, rm, nil)
}

func sendLoggedMIME(to string, rm renderedMail, logo *mailInlineLogo, purpose, actor string) int64 {
	address(to)
	dur, errCode, userMsg := sendSMTPMIME(to, rm, logo)
	if errCode != "" {
		recordMailLog(to, purpose, "failed", errCode, actor, dur)
		fail(503, "smtp", userMsg)
	}
	recordMailLog(to, purpose, "sent", "", actor, dur)
	return dur
}

func sendLogged(to, msg, purpose, actor string) int64 {
	rm := renderMailTemplate(mailKindSecurity, "zh", "UntitledDrive", mailTemplateParams{CustomDetail: msg}, false)
	return sendLoggedMIME(to, rm, nil, purpose, actor)
}

func sendPurposeMIMEBestEffort(to string, rm renderedMail, logo *mailInlineLogo, purpose, actor string) {
	if !validEmailFormat(to) {
		return
	}
	dur, errCode, _ := sendSMTPMIME(to, rm, logo)
	if errCode != "" {
		recordMailLog(to, purpose, "failed", errCode, actor, dur)
		return
	}
	recordMailLog(to, purpose, "sent", "", actor, dur)
}

func sendSecurityNoticeMIMEBestEffort(to string, rm renderedMail, logo *mailInlineLogo, actor string) {
	sendPurposeMIMEBestEffort(to, rm, logo, "security", actor)
}

func (c *request) queueAccountSecurityEmail(uid, event string) {
	if configured, _ := smtpConfiguredStatus(); !configured || !c.optionalSettings("smtp").b("enabled") {
		return
	}
	// Only the account's verified address, never an address from the provider or request.
	u := c.one("select email from users where id=$1 and verified", uid)
	to := strings.TrimSpace(u.s("email"))
	if !validEmailFormat(to) {
		return
	}
	brand, logo := c.siteBrandAndLogo()
	rm := renderMailTemplate(mailKindSecurity, c.mailLangForUser(uid), brand, mailTemplateParams{SecurityEvent: event}, logo != nil)
	c.onCommit = append(c.onCommit, func() {
		sendSecurityNoticeMIMEBestEffort(to, rm, logo, uid)
	})
}

// queueRegistrationVerifyOTP implements ACC-02: when SMTP is enabled and the newly activated user
// provided a valid email, issue a 10-minute purpose='verify' OTP challenge and queue best-effort
// delivery after commit using the "register" OTP template without ever blocking registration.
func (c *request) queueRegistrationVerifyOTP(uid, rawEmail, reqLang string) bool {
	if uid == "" || !c.settings("smtp").b("enabled") {
		return false
	}
	email := strings.ToLower(strings.TrimSpace(rawEmail))
	if !validEmailFormat(email) {
		return false
	}
	emailHash := digest("email:" + email)
	coolKey := "otp-cool:" + emailHash
	emHourKey := "otp-em-h:" + emailHash
	emDayKey := "otp-em-d:" + emailHash
	ipHourKey := "otp-ip-h:" + c.peerKey()
	uidDayKey := "otp-uid-d:" + uid
	if c.getAttempt(coolKey).count >= 1 ||
		c.getAttempt(emHourKey).count >= 5 ||
		c.getAttempt(emDayKey).count >= 10 ||
		c.getAttempt(ipHourKey).count >= 10 ||
		c.getAttempt(uidDayKey).count >= 20 {
		return false
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	must(err)
	code := fmt.Sprintf("%06d", n.Int64())
	otpDigest := digest("otp:verify:" + uid)
	prefix := "verify:" + uid + ":" + email + ":"
	c.rows("delete from challenges where subject=$1 and purpose='verify'", uid)
	c.rows("delete from login_attempts where subject=$1", "otp-fail:verify:"+otpDigest)
	c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'verify',$2,$3,now()+interval '10 minutes')",
		otpDigest, uid, seal(digest(prefix+code)))
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	recordQuotaWindow := func(subj string, dur time.Duration) {
		untilStr := time.Now().Add(dur).UTC().Format(time.RFC3339Nano)
		c.rows(`insert into login_attempts(subject,failures,until_at,next_at) values($1,1,$2,$3)
			on conflict(subject) do update set
				failures=case when login_attempts.until_at<=now() then 1 else login_attempts.failures+1 end,
				until_at=case when login_attempts.until_at<=now() then excluded.until_at else login_attempts.until_at end,
				next_at=excluded.next_at`, subj, untilStr, nowStr)
	}
	recordQuotaWindow(coolKey, 60*time.Second)
	recordQuotaWindow(emHourKey, time.Hour)
	recordQuotaWindow(emDayKey, 24*time.Hour)
	recordQuotaWindow(ipHourKey, time.Hour)
	recordQuotaWindow(uidDayKey, 24*time.Hour)
	acceptLang := ""
	if c.r != nil {
		acceptLang = c.r.Header.Get("Accept-Language")
	}
	mailLang := resolveMailLang("", reqLang, acceptLang, c.settings("site").s("locale"))
	brand, logo := c.siteBrandAndLogo()
	rm := renderMailTemplate(mailKindOTP, mailLang, brand, mailTemplateParams{
		OTPPurpose:   "register",
		Code:         code,
		ValidMinutes: 10,
	}, logo != nil)
	c.onCommit = append(c.onCommit, func() {
		sendPurposeMIMEBestEffort(email, rm, logo, "verify", uid)
	})
	return true
}

func sendSecurityNoticeBestEffort(to, msg, actor string) {
	rm := renderMailTemplate(mailKindSecurity, "zh", "UntitledDrive", mailTemplateParams{CustomDetail: msg}, false)
	sendSecurityNoticeMIMEBestEffort(to, rm, nil, actor)
}

func send(to, msg string) {
	sendLogged(to, msg, "security", "")
}

func (c *request) mailLogStats() M {
	r := c.one(`select
		count(*) filter (where created>=date_trunc('day',now())) "todayTotal",
		count(*) filter (where created>=date_trunc('day',now()) and status='sent') "todaySent",
		count(*) filter (where created>=date_trunc('day',now()) and status='failed') "todayFailed",
		count(*) filter (where created>=date_trunc('month',now())) "monthTotal",
		count(*) filter (where created>=date_trunc('month',now()) and status='sent') "monthSent",
		count(*) filter (where created>=date_trunc('month',now()) and status='failed') "monthFailed"
		from mail_logs`)
	if r == nil {
		return M{"todayTotal": int64(0), "todaySent": int64(0), "todayFailed": int64(0), "monthTotal": int64(0), "monthSent": int64(0), "monthFailed": int64(0)}
	}
	return r
}

func (c *request) smtpStatusPayload() M {
	configured, fromMasked := smtpConfiguredStatus()
	u := c.one("select email,verified from users where id=$1", c.uid)
	ownEmail := strings.TrimSpace(u.s("email"))
	ownValid := validEmailFormat(ownEmail)
	ownMasked := ""
	if ownValid {
		ownMasked = maskEmail(ownEmail)
	}
	return M{
		"channel":           "smtp",
		"configured":        configured,
		"enabled":           c.settings("smtp").b("enabled"),
		"loopbackRelayOnly": true,
		"fromMasked":        fromMasked,
		"retentionDays":     int64(mailLogRetentionDays),
		"selfRecipient": M{
			"email":       ownEmail,
			"maskedEmail": ownMasked,
			"valid":       ownValid,
			"verified":    u.b("verified"),
		},
		"stats": c.mailLogStats(),
	}
}

func (c *request) testSMTP() M {
	c.super()
	u := require(c.one("select email,verified from users where id=$1", c.uid))
	ownEmail := strings.TrimSpace(u.s("email"))
	reqEmail := strings.TrimSpace(c.data.s("email"))
	if reqEmail != "" && !strings.EqualFold(reqEmail, ownEmail) {
		fail(403, "self_email_only", "测试邮件只能发送给当前操作者本人邮箱，不能填写他人邮箱")
	}
	if !validEmailFormat(ownEmail) {
		fail(400, "self_email_missing", "当前操作者账号尚未设置合规邮箱，请先为本人账号配置有效邮箱后再发送测试邮件")
	}
	limit("smtp-test:"+c.uid, 5)
	brand, logo := c.siteBrandAndLogo()
	rm := renderMailTemplate(mailKindSecurity, c.mailLangForUser(c.uid), brand, mailTemplateParams{SecurityEvent: "smtp_test"}, logo != nil)
	dur := sendLoggedMIME(ownEmail, rm, logo, "test", c.uid)
	masked := maskEmail(ownEmail)
	c.auditWith("smtp-test", masked, "success", M{
		"channel":    "smtp",
		"status":     "sent",
		"durationMs": dur,
	})
	return M{
		"status":          "sent",
		"recipientMasked": masked,
		"channel":         "smtp",
		"durationMs":      dur,
	}
}

func (c *request) adminMailLogs() M {
	c.super()
	if c.method != "GET" {
		bad()
	}
	status := strings.TrimSpace(c.q("status"))
	switch status {
	case "", "sent", "failed":
	default:
		bad()
	}
	purpose := strings.TrimSpace(c.q("purpose"))
	switch purpose {
	case "", "test", "login", "reset", "verify", "security", "invite":
	default:
		bad()
	}
	from, to := strings.TrimSpace(c.q("from")), strings.TrimSpace(c.q("to"))
	var fromT, toT time.Time
	var err error
	if from != "" {
		fromT, err = time.Parse(time.RFC3339Nano, from)
		if err != nil {
			bad()
		}
	}
	if to != "" {
		toT, err = time.Parse(time.RFC3339Nano, to)
		if err != nil {
			bad()
		}
	}
	if from != "" && to != "" && !toT.After(fromT) {
		bad()
	}
	var before int64
	if rawBefore := c.q("before"); rawBefore != "" {
		before = number(rawBefore)
		if before <= 0 {
			bad()
		}
	}
	lim := int64(50)
	if rawLim := c.q("limit"); rawLim != "" {
		lim = number(rawLim)
		if lim < 1 || lim > 200 {
			bad()
		}
	}
	rows := c.rows(`select m.id::text,m.recipient_masked "recipientMasked",m.purpose,m.channel,m.status,m.duration_ms "durationMs",m.error_code "errorCode",m.actor,coalesce(nullif(u.display_name,''),u.username,'') "actorName",m.created "createdAt"
		from mail_logs m
		left join users u on u.id=m.actor
		where ($1='' or m.status=$1)
		and ($2='' or m.purpose=$2)
		and ($3='' or m.created>=nullif($3,'')::timestamptz)
		and ($4='' or m.created<nullif($4,'')::timestamptz)
		and ($5::bigint=0 or m.id<$5::bigint)
		order by m.id desc limit $6`,
		status, purpose, from, to, before, lim+1)
	hasMore := int64(len(rows)) > lim
	if hasMore {
		rows = rows[:lim]
	}
	nextBefore := ""
	if hasMore && len(rows) > 0 {
		nextBefore = rows[len(rows)-1].s("id")
	}
	return M{
		"items":         rows,
		"hasMore":       hasMore,
		"nextBefore":    nextBefore,
		"retentionDays": int64(mailLogRetentionDays),
		"stats":         c.mailLogStats(),
	}
}
func (c *request) mail() any {
	m := c.data
	if c.path == "/reset" && m.s("token") != "" {
		x := c.one("delete from challenges where digest=$1 and purpose='reset-token' and expires>now() returning subject", digest(m.s("token")))
		if x == nil {
			fail(410, "reset_link_expired", "重置链接已失效或已使用，请联系管理员重新签发")
		}
		c.resetPassword(x.s("subject"), m.s("password"))
		return nil
	}
	purpose := m.s("purpose")
	switch c.path {
	case "/login/code":
		purpose = "login"
	case "/email/verify":
		purpose = "verify"
	case "/reset":
		purpose = "reset"
	}
	if purpose != "login" && purpose != "verify" && purpose != "reset" {
		bad()
	}
	if purpose == "verify" {
		if c.uid == "" {
			fail(401, "unauthorized", "请先登录")
		}
		if c.isTotpSetupRestricted() {
			failTotpSetupRequired()
		}
		c.recent()
	}
	if !c.settings("smtp").b("enabled") {
		if purpose == "verify" {
			fail(503, "smtp", "邮件未开启")
		}
		missing()
	}
	if purpose == "login" && !c.settings("auth").b("emailLogin") {
		missing()
	}
	if purpose == "reset" && !authEmailResetEnabled(c.settings("auth")) {
		missing()
	}
	if c.path == "/reset" {
		c.proof("reset")
	}
	if c.path == "/email/send" {
		c.proof("email")
	}
	email := strings.ToLower(strings.TrimSpace(m.s("email")))
	address(email)
	u := c.one("select id,role from users where verified and lower(email)=$1 and status='active'", email)
	uid := u.s("id")
	if purpose == "verify" {
		uid = c.uid
	}
	limit("mail", 20)
	if purpose == "verify" && c.one("select id from users where id<>$1 and email<>'' and lower(email)=lower($2)", uid, email) != nil {
		fail(409, "conflict", "该邮箱不可用")
	}
	if uid == "" || purpose == "login" && u.s("role") != "user" {
		if c.path == "/email/send" {
			return nil
		}
		deny()
	}
	prefix := purpose + ":" + uid + ":" + email + ":"
	otpDigest := digest("otp:" + purpose + ":" + uid)
	if c.path == "/email/send" {
		idemKey := strings.TrimSpace(c.r.Header.Get("Idempotency-Key"))
		if len(idemKey) > 128 {
			bad()
		}
		var idemDigest string
		if idemKey != "" {
			idemDigest = digest("otp-idem:" + purpose + ":" + uid + ":" + email + ":" + idemKey)
			if c.one("select digest from challenges where digest=$1 and purpose='otp-idem' and expires>now()", idemDigest) != nil {
				return nil
			}
		}
		emailHash := digest("email:" + email)
		coolKey := "otp-cool:" + emailHash
		emHourKey := "otp-em-h:" + emailHash
		emDayKey := "otp-em-d:" + emailHash
		ipHourKey := "otp-ip-h:" + c.peerKey()
		uidDayKey := "otp-uid-d:" + uid
		if c.getAttempt(coolKey).count >= 1 {
			fail(429, "limited", "验证码发送过于频繁，请 60 秒后再试")
		}
		if c.getAttempt(emHourKey).count >= 5 || c.getAttempt(emDayKey).count >= 10 || c.getAttempt(ipHourKey).count >= 10 || c.getAttempt(uidDayKey).count >= 20 {
			fail(429, "limited", "验证码发送次数已达上限，请稍后再试")
		}
		n, e := rand.Int(rand.Reader, big.NewInt(1000000))
		must(e)
		code := fmt.Sprintf("%06d", n.Int64())
		c.rows("delete from challenges where subject=$1 and purpose=$2", uid, purpose)
		c.rows("delete from login_attempts where subject=$1", "otp-fail:"+purpose+":"+otpDigest)
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,$2,$3,$4,now()+interval '10 minutes')",
			otpDigest, purpose, uid, seal(digest(prefix+code)))
		if idemDigest != "" {
			c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'otp-idem',$2,'',now()+interval '5 minutes') on conflict(digest) do update set expires=excluded.expires",
				idemDigest, uid)
		}
		nowStr := time.Now().UTC().Format(time.RFC3339Nano)
		recordQuotaWindow := func(subj string, dur time.Duration) {
			untilStr := time.Now().Add(dur).UTC().Format(time.RFC3339Nano)
			c.rows(`insert into login_attempts(subject,failures,until_at,next_at) values($1,1,$2,$3)
				on conflict(subject) do update set
					failures=case when login_attempts.until_at<=now() then 1 else login_attempts.failures+1 end,
					until_at=case when login_attempts.until_at<=now() then excluded.until_at else login_attempts.until_at end,
					next_at=excluded.next_at`, subj, untilStr, nowStr)
		}
		recordQuotaWindow(coolKey, 60*time.Second)
		recordQuotaWindow(emHourKey, time.Hour)
		recordQuotaWindow(emDayKey, 24*time.Hour)
		recordQuotaWindow(ipHourKey, time.Hour)
		recordQuotaWindow(uidDayKey, 24*time.Hour)
		brand, logo := c.siteBrandAndLogo()
		rm := renderMailTemplate(mailKindOTP, c.mailLangForUser(uid), brand, mailTemplateParams{
			OTPPurpose:   purpose,
			Code:         code,
			ValidMinutes: 10,
		}, logo != nil)
		sendLoggedMIME(email, rm, logo, purpose, uid)
		return nil
	}
	limit("verify:"+uid, 12)
	x := c.one("select digest,payload from challenges where purpose=$1 and subject=$2 and expires>now() order by created desc limit 1", purpose, uid)
	if x == nil {
		deny()
	}
	codeHash := digest(prefix + strings.TrimSpace(m.s("code")))
	matched := false
	if payload := x.s("payload"); payload != "" {
		expected := unseal(payload)
		matched = expected != "" && hmac.Equal([]byte(expected), []byte(codeHash))
	} else {
		matched = hmac.Equal([]byte(x.s("digest")), []byte(codeHash))
	}
	failKey := "otp-fail:" + purpose + ":" + x.s("digest")
	if !matched {
		count := c.getAttempt(failKey).count + 1
		if count >= 5 {
			c.rows("delete from challenges where digest=$1 and purpose=$2", x.s("digest"), purpose)
			c.rows("delete from login_attempts where subject=$1", failKey)
			c.rows("COMMIT")
			fail(403, "otp_invalidated", "验证码连续错误 5 次已作废，请重新获取验证码")
		}
		nowStr := time.Now().UTC().Format(time.RFC3339Nano)
		untilStr := time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339Nano)
		c.rows("insert into login_attempts(subject,failures,until_at,next_at) values($1,$2,$3,$4) on conflict(subject) do update set failures=excluded.failures,until_at=excluded.until_at,next_at=excluded.next_at",
			failKey, count, untilStr, nowStr)
		c.rows("COMMIT")
		rem := 5 - count
		failExtra(403, "forbidden", fmt.Sprintf("验证码错误，还可重试 %d 次", rem), M{"attemptsRemaining": rem})
	}
	if c.one("delete from challenges where digest=$1 and purpose=$2 and subject=$3 and expires>now() returning subject", x.s("digest"), purpose, uid) == nil {
		deny()
	}
	c.rows("delete from login_attempts where subject=$1", failKey)
	switch purpose {
	case "login":
		return c.login(uid, "email")
	case "reset":
		c.resetPassword(uid, m.s("password"))
	case "verify":
		prev := c.one("select email,verified from users where id=$1", uid)
		c.rows("update users set email=$2,verified=true where id=$1", uid, email)
		c.audit("email-verify", uid)
		oldEmail := strings.TrimSpace(prev.s("email"))
		if oldEmail != "" && !strings.EqualFold(oldEmail, email) {
			c.rows("delete from sessions where uid=$1 and id<>$2", uid, c.sid)
			c.queueEvictOtherSessions(uid, c.sid, "auth_changed")
			if prev.b("verified") {
				c.notify(uid, "账号绑定邮箱已更换，其他登录设备已全部下线；如非本人操作请联系管理员")
				brand, logo := c.siteBrandAndLogo()
				rm := renderMailTemplate(mailKindSecurity, c.mailLangForUser(uid), brand, mailTemplateParams{SecurityEvent: "email_changed"}, logo != nil)
				c.onCommit = append(c.onCommit, func() {
					sendSecurityNoticeMIMEBestEffort(oldEmail, rm, logo, uid)
				})
			}
		}
	}
	return nil
}
