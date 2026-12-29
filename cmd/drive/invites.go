// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"encoding/json"
	"regexp"
	"strings"
)

var inviteDomainRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)

type inviteMeta struct {
	MaxUses   int64  `json:"maxUses"`
	Remaining int64  `json:"remaining"`
	Email     string `json:"email,omitempty"`
	Domain    string `json:"domain,omitempty"`
	Quota     *int64 `json:"quota,omitempty"`
	Creator   string `json:"creator,omitempty"`
}

func parseInviteMeta(raw string) inviteMeta {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return inviteMeta{MaxUses: 1, Remaining: 1}
	}
	var meta inviteMeta
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return inviteMeta{MaxUses: 1, Remaining: 1}
	}
	if meta.MaxUses < 1 {
		meta.MaxUses = 1
	}
	if meta.Remaining < 0 {
		meta.Remaining = 0
	}
	return meta
}

func encodeInviteMeta(meta inviteMeta) string {
	b, _ := json.Marshal(meta)
	return string(b)
}

func normalizeInviteDomain(raw string) string {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimPrefix(d, "@")
	if d == "" {
		return ""
	}
	if len(d) > 253 || !inviteDomainRe.MatchString(d) {
		fail(400, "invalid", "限定邮箱域名格式不正确（例如 example.com）")
	}
	return d
}

func (c *request) listInvites() M {
	rows := c.rows("select subject id,payload,expires,created from challenges where purpose='invite' and expires>now() order by created desc")
	items := make([]M, 0, len(rows))
	for _, r := range rows {
		meta := parseInviteMeta(r.s("payload"))
		if meta.Remaining <= 0 {
			continue
		}
		item := M{
			"id":        r.s("id"),
			"expires":   r["expires"],
			"created":   r["created"],
			"maxUses":   meta.MaxUses,
			"remaining": meta.Remaining,
		}
		if meta.Email != "" {
			item["email"] = meta.Email
		}
		if meta.Domain != "" {
			item["domain"] = meta.Domain
		}
		if meta.Quota != nil {
			item["quota"] = *meta.Quota
		}
		items = append(items, item)
	}
	return list(items)
}

func (c *request) createInvite() M {
	m := c.data
	expiresHours := int64(168)
	if m.has("expiresHours") && m["expiresHours"] != nil && m["expiresHours"] != "" {
		expiresHours = m.n("expiresHours")
		if expiresHours < 1 || expiresHours > 720 {
			fail(400, "invalid", "邀请有效期须在 1 至 720 小时（30 天）之间")
		}
	}
	maxUses := int64(1)
	if m.has("maxUses") && m["maxUses"] != nil && m["maxUses"] != "" {
		maxUses = m.n("maxUses")
		if maxUses < 1 || maxUses > 100 {
			fail(400, "invalid", "邀请可用次数须在 1 至 100 次之间")
		}
	}
	email := strings.ToLower(strings.TrimSpace(m.s("email")))
	domain := normalizeInviteDomain(m.s("domain"))
	if email != "" && domain != "" {
		fail(400, "invalid", "限定精确邮箱与限定邮箱域名不能同时设置")
	}
	if email != "" {
		address(email)
		if c.one("select id from users where email<>'' and lower(email)=lower($1)", email) != nil {
			fail(400, "email_in_use", "邮箱已被使用")
		}
	}
	var quotaPtr *int64
	if m.has("quota") && m["quota"] != nil && m["quota"] != "" {
		q := m.n("quota")
		if q < 0 {
			bad()
		}
		quotaPtr = &q
	}
	sendEmail := m.b("sendEmail")
	rawMailLang := strings.TrimSpace(m.s("mailLang"))
	if rawMailLang != "" && normalizePageLang(rawMailLang) == "" {
		bad()
	}
	mailLang := fallback(normalizePageLang(rawMailLang), fallback(normalizePageLang(c.optionalSettings("site").s("locale")), "zh"))
	if sendEmail {
		if email == "" {
			fail(400, "email_required", "发送邀请邮件须先填写限定精确邮箱")
		}
		if !c.settings("smtp").b("enabled") {
			fail(503, "smtp", "邮件渠道未开启")
		}
	}
	meta := inviteMeta{
		MaxUses:   maxUses,
		Remaining: maxUses,
		Email:     email,
		Domain:    domain,
		Quota:     quotaPtr,
		Creator:   c.uid,
	}
	t, x := id(), id()
	c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'invite',$2,$3,now()+make_interval(hours=>$4))",
		digest(t), x, encodeInviteMeta(meta), expiresHours)
	inviteURL := publicOrigin() + "/register?invite=" + t
	auditSum := M{"expiresHours": expiresHours, "maxUses": maxUses}
	if domain != "" {
		auditSum["domain"] = domain
	}
	if email != "" {
		auditSum["emailRestricted"] = true
	}
	if quotaPtr != nil {
		auditSum["quota"] = *quotaPtr
	}
	if sendEmail {
		brand, logo := c.siteBrandAndLogo()
		rm := renderMailTemplate(mailKindInvite, mailLang, brand, mailTemplateParams{URL: inviteURL, ValidHours: expiresHours}, logo != nil)
		sendLoggedMIME(email, rm, logo, "invite", c.uid)
		auditSum["emailed"] = true
		auditSum["mailLang"] = mailLang
	}
	c.auditWith("invite-create", x, "success", auditSum)
	out := M{
		"id":           x,
		"token":        t,
		"url":          inviteURL,
		"expiresHours": expiresHours,
		"maxUses":      maxUses,
		"remaining":    maxUses,
	}
	if email != "" {
		out["email"] = email
	}
	if domain != "" {
		out["domain"] = domain
	}
	if quotaPtr != nil {
		out["quota"] = *quotaPtr
	}
	if sendEmail {
		out["emailed"] = true
		out["mailLang"] = mailLang
	}
	return out
}

func (c *request) revokeInvite(key string) {
	c.rows("delete from challenges where purpose='invite' and subject=$1", key)
	c.audit("invite-revoke", key)
}

func (c *request) peekInvite(tok string) (string, inviteMeta, bool) {
	row := c.one("select subject,payload from challenges where digest=$1 and purpose='invite' and expires>now()", digest(tok))
	if row == nil {
		return "", inviteMeta{}, false
	}
	meta := parseInviteMeta(row.s("payload"))
	if meta.Remaining <= 0 {
		return "", inviteMeta{}, false
	}
	return row.s("subject"), meta, true
}

func validateInviteEmailConstraint(meta inviteMeta, rawEmail string) {
	email := strings.ToLower(strings.TrimSpace(rawEmail))
	if meta.Email != "" {
		if !strings.EqualFold(email, meta.Email) {
			fail(400, "invite_email_mismatch", "该邀请仅限指定邮箱使用")
		}
		return
	}
	if meta.Domain != "" {
		if email == "" || !validEmailFormat(email) {
			fail(400, "invite_domain_mismatch", "该邀请仅限指定邮箱域名使用")
		}
		_, dom, ok := strings.Cut(email, "@")
		if !ok || !strings.EqualFold(dom, meta.Domain) {
			fail(400, "invite_domain_mismatch", "该邀请仅限指定邮箱域名使用")
		}
	}
}

// consumeInvite atomically decrements an invitation's remaining uses under row-level FOR UPDATE lock
// (in addition to the write transaction lock), deleting the row when remaining reaches 0.
func (c *request) consumeInvite(tok string) (string, inviteMeta, bool) {
	dig := digest(tok)
	row := c.one("select subject,payload from challenges where digest=$1 and purpose='invite' and expires>now() for update", dig)
	if row == nil {
		return "", inviteMeta{}, false
	}
	meta := parseInviteMeta(row.s("payload"))
	if meta.Remaining <= 0 {
		c.rows("delete from challenges where digest=$1 and purpose='invite'", dig)
		return "", inviteMeta{}, false
	}
	if meta.Remaining <= 1 {
		c.rows("delete from challenges where digest=$1 and purpose='invite'", dig)
		meta.Remaining = 0
	} else {
		meta.Remaining--
		c.rows("update challenges set payload=$2 where digest=$1 and purpose='invite'", dig, encodeInviteMeta(meta))
	}
	return row.s("subject"), meta, true
}
