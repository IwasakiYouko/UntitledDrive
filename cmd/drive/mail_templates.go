// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"mime"
	"strings"
)

const (
	mailKindOTP       = "otp"
	mailKindInvite    = "invite"
	mailKindResetLink = "reset_link"
	mailKindSecurity  = "security"
)

type mailInlineLogo struct {
	ContentType string
	Data        []byte
}

type mailTemplateParams struct {
	OTPPurpose    string
	Code          string
	URL           string
	SecurityEvent string
	DeviceBrowser string
	DeviceOS      string
	CustomDetail  string
	ValidMinutes  int64
	ValidHours    int64
}

type renderedMail struct {
	Subject string
	Text    string
	HTML    string
}

// resolveMailLang implements LANG-04 mail language priority:
// explicit user language preference -> active request/page language -> Accept-Language -> site fallback locale -> zh.
func resolveMailLang(userPrefLang, reqLang, acceptLang, siteLocale string) string {
	trimmedPref := strings.TrimSpace(userPrefLang)
	if trimmedPref != "" && !strings.EqualFold(trimmedPref, "auto") {
		if l := normalizePageLang(trimmedPref); l != "" {
			return l
		}
	}
	if l := normalizePageLang(reqLang); l != "" {
		return l
	}
	if l := parsePageLangFromAccept(acceptLang); l != "" {
		return l
	}
	if l := normalizePageLang(siteLocale); l != "" {
		return l
	}
	return "zh"
}

func (c *request) siteBrandAndLogo() (string, *mailInlineLogo) {
	site := c.optionalSettings("site")
	brand := fallback(strings.TrimSpace(site.s("siteName")), "UntitledDrive")
	var logo *mailInlineLogo
	if bulk != nil {
		if row := c.one("select asset_id from site_assets where kind='logo'"); row != nil {
			if rel := siteLogoRel(row.s("asset_id"), 64); rel != "" {
				if data, err := bulk.ReadFile(rel); err == nil && len(data) > 0 && len(data) <= 256*1024 {
					logo = &mailInlineLogo{ContentType: "image/png", Data: data}
				}
			}
		}
	}
	return brand, logo
}

func (c *request) mailLangForUser(uid string) string {
	userPref := ""
	if uid != "" {
		if row := c.one("select coalesce(preferences->>'language','') lang from users where id=$1", uid); row != nil {
			userPref = row.s("lang")
		}
	}
	reqLang := ""
	if c.data != nil {
		reqLang = c.data.s("lang")
	}
	accept := ""
	if c.r != nil {
		accept = c.r.Header.Get("Accept-Language")
	}
	site := c.optionalSettings("site")
	return resolveMailLang(userPref, reqLang, accept, site.s("locale"))
}

func localizedOTPPurpose(purpose, lang string) string {
	switch purpose {
	case "login":
		switch lang {
		case "en":
			return "Sign-in verification"
		case "ja":
			return "ログイン確認"
		default:
			return "登录验证"
		}
	case "reset":
		switch lang {
		case "en":
			return "Password reset"
		case "ja":
			return "パスワード再設定"
		default:
			return "重设密码"
		}
	case "verify":
		switch lang {
		case "en":
			return "Email verification"
		case "ja":
			return "メールアドレス確認"
		default:
			return "邮箱验证"
		}
	case "register":
		switch lang {
		case "en":
			return "Account registration"
		case "ja":
			return "アカウント登録確認"
		default:
			return "注册验证"
		}
	default:
		switch lang {
		case "en":
			return "Identity verification"
		case "ja":
			return "本人確認"
		default:
			return "身份验证"
		}
	}
}

func localizedSecurityEvent(event, browser, osName, customDetail, lang string) (title, body, advice string) {
	switch event {
	case "new_device":
		dev := strings.TrimSpace(browser + " / " + osName)
		if dev == "/" || dev == "" {
			switch lang {
			case "en":
				dev = "Unknown device"
			case "ja":
				dev = "不明な端末"
			default:
				dev = "未知设备"
			}
		}
		switch lang {
		case "en":
			return "New device sign-in alert",
				fmt.Sprintf("A sign-in from a new device was detected on your account (%s).", dev),
				"If this was not you, change your password immediately and sign out all other devices in Settings."
		case "ja":
			return "新しい端末からのログイン通知",
				fmt.Sprintf("ご利用のアカウントで新しい端末からのログインが検出されました（%s）。", dev),
				"ご本人による操作でない場合は、直ちにパスワードを変更し、個人設定から他の端末をログアウトしてください。"
		default:
			return "新设备登录安全通知",
				fmt.Sprintf("您的账号检测到新设备登录（%s）。", dev),
				"如非本人操作，请立即修改密码并在个人设置中注销其他设备。"
		}
	case "login_lock":
		switch lang {
		case "en":
			return "Account sign-in temporarily locked",
				"Your account password sign-in was temporarily locked after repeated failed attempts.",
				"If this was not you, change your password and enable two-step verification once unlocked."
		case "ja":
			return "アカウントのログイン一時ロック通知",
				"パスワードログインの連続失敗により、アカウントが一時ロックされました。",
				"ご本人による操作でない場合は、ロック解除後にパスワードを変更し二段階認証を有効にしてください。"
		default:
			return "账号登录暂时锁定通知",
				"您的账号因多次密码登录失败已暂时锁定。",
				"如非本人操作，请在解锁后修改密码并开启二次验证。"
		}
	case "password_reset":
		switch lang {
		case "en":
			return "Your password was reset",
				"Your account password was reset and all devices were signed out.",
				"If this was not you, contact an administrator immediately."
		case "ja":
			return "パスワードの再設定が完了しました",
				"パスワードが再設定され、すべての端末からログアウトしました。",
				"お心当たりがない場合は、直ちに管理者へご連絡ください。"
		default:
			return "密码重设成功",
				"您的账号密码已重设，所有设备均已退出登录。",
				"如非本人操作，请立即联系管理员。"
		}
	case "identity_bound":
		switch lang {
		case "en":
			return "New sign-in method linked",
				"A third-party account was linked to your account for sign-in.",
				"If this was not you, contact an administrator immediately."
		case "ja":
			return "外部アカウントの連携通知",
				"ログイン用の外部アカウントが新たに連携されました。",
				"お心当たりがない場合は、直ちに管理者へご連絡ください。"
		default:
			return "新增快捷登录方式",
				"您的账号已绑定新的第三方账号，可用于快捷登录。",
				"如非本人操作，请立即联系管理员。"
		}
	case "email_changed":
		switch lang {
		case "en":
			return "Account email address changed",
				"The verified email address bound to your account has been changed and all other devices were signed out.",
				"If this was not you, please contact an administrator immediately."
		case "ja":
			return "メールアドレス変更通知",
				"アカウントに登録されたメールアドレスが変更され、他の端末はすべてログアウトされました。",
				"ご本人による操作でない場合は、直ちに管理者へご連絡ください。"
		default:
			return "账号绑定邮箱变更通知",
				"您的账号绑定邮箱已更换，其他登录设备均已下线。",
				"如非本人操作，请联系管理员处理。"
		}
	case "admin_email_updated":
		switch lang {
		case "en":
			return "Account email updated by administrator",
				"An administrator updated the email address bound to your account.",
				"If you did not request this change or have any questions, please contact an administrator."
		case "ja":
			return "管理者によるメールアドレス変更通知",
				"管理者により、アカウントに登録されたメールアドレスが変更されました。",
				"お心当たりがない場合やご不明点がある場合は、管理者へご連絡ください。"
		default:
			return "管理员修改账号邮箱通知",
				"管理员已修改您账号绑定的邮箱。",
				"如非本人申请或存在疑问，请联系管理员。"
		}
	case "admin_clear_totp":
		switch lang {
		case "en":
			return "Two-step verification reset by administrator",
				"An administrator reset two-step verification on your account and signed out all devices.",
				"If you did not request this action, please contact an administrator immediately."
		case "ja":
			return "管理者による二段階認証リセット通知",
				"管理者によりアカウントの二段階認証が解除され、すべての端末からログアウトされました。",
				"ご本人による依頼でない場合は、直ちに管理者へご連絡ください。"
		default:
			return "二次验证重置安全通知",
				"管理员已重置您的账号二次验证并下线全部设备。",
				"如非本人申请，请立即联系管理员。"
		}
	case "account_approved":
		switch lang {
		case "en":
			return "Account registration approved",
				"Your account registration request has been approved by an administrator. You can now sign in.",
				"If you did not register this account, you can safely ignore this email or contact an administrator."
		case "ja":
			return "アカウント登録承認のお知らせ",
				"アカウント登録申請が管理者により承認されました。通常どおりログインしてご利用いただけます。",
				"お心当たりがない場合は、このメールを無視するか管理者へご連絡ください。"
		default:
			return "账号注册审核通过通知",
				"您的账号注册申请已通过管理员审核，现在可以正常登录使用。",
				"如非本人申请，请忽略此邮件或联系管理员。"
		}
	case "smtp_test":
		switch lang {
		case "en":
			return "SMTP test email",
				"This is a test email from the SMTP mail channel (sent only to the current administrator's own address).",
				"If you did not initiate this test, review your administrator sessions and audit log."
		case "ja":
			return "SMTP テストメール",
				"SMTP メールチャネルのテスト送信です（操作した管理者本人のメールアドレス宛のみ送信されます）。",
				"お心当たりがない場合は、管理者のログインセッションと監査ログを確認してください。"
		default:
			return "SMTP 邮件渠道测试",
				"这是一封通用 SMTP 邮件渠道测试邮件（仅发往当前操作者本人邮箱）。",
				"如非本人发起测试，请检查管理员登录会话与审计日志。"
		}
	default:
		detail := strings.TrimSpace(customDetail)
		switch lang {
		case "en":
			if detail == "" {
				detail = "A security-related event occurred on your account."
			}
			return "Account security notice", detail, "If this was not you, please contact an administrator."
		case "ja":
			if detail == "" {
				detail = "ご利用のアカウントでセキュリティに関する操作が行われました。"
			}
			return "アカウントセキュリティ通知", detail, "ご本人による操作でない場合は、管理者へご連絡ください。"
		default:
			if detail == "" {
				detail = "您的账号发生了一项安全相关变更。"
			}
			return "账号安全通知", detail, "如非本人操作，请联系管理员。"
		}
	}
}

func renderMailHTML(siteName, heading, bodyLine, highlightLabel, highlightValue, metaLine, footerLine string, hasLogo bool) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html><head><meta charset=\"UTF-8\"></head>")
	b.WriteString("<body style=\"margin:0;padding:24px;background:#f8fafc;color:#0f172a;font-family:-apple-system,BlinkMacSystemFont,Segoe UI,sans-serif;\">")
	b.WriteString("<div style=\"max-width:560px;margin:0 auto;background:#ffffff;border:1px solid #e2e8f0;border-radius:12px;padding:24px;\">")
	b.WriteString("<div style=\"display:flex;align-items:center;gap:12px;margin-bottom:16px;\">")
	if hasLogo {
		b.WriteString("<img src=\"cid:site-logo\" alt=\"")
		b.WriteString(html.EscapeString(siteName))
		b.WriteString("\" width=\"32\" height=\"32\" style=\"border-radius:6px;display:block;\">")
	}
	b.WriteString("<strong style=\"font-size:18px;color:#0f172a;\">")
	b.WriteString(html.EscapeString(siteName))
	b.WriteString("</strong></div>")
	b.WriteString("<h2 style=\"margin:0 0 12px 0;font-size:16px;color:#0f172a;\">")
	b.WriteString(html.EscapeString(heading))
	b.WriteString("</h2>")
	b.WriteString("<p style=\"margin:0 0 12px 0;line-height:1.6;color:#2a3b4c;\">")
	b.WriteString(html.EscapeString(bodyLine))
	b.WriteString("</p>")
	if highlightValue != "" {
		b.WriteString("<div style=\"margin:16px 0;padding:12px 16px;background:#f1f5f9;border:1px solid #cbd5e1;border-radius:8px;\">")
		if highlightLabel != "" {
			b.WriteString("<div style=\"font-size:12px;color:#4a5568;margin-bottom:4px;\">")
			b.WriteString(html.EscapeString(highlightLabel))
			b.WriteString("</div>")
		}
		if strings.HasPrefix(highlightValue, "http://") || strings.HasPrefix(highlightValue, "https://") {
			esc := html.EscapeString(highlightValue)
			b.WriteString("<a href=\"")
			b.WriteString(esc)
			b.WriteString("\" style=\"color:#1d4ed8;word-break:break-all;\">")
			b.WriteString(esc)
			b.WriteString("</a>")
		} else {
			b.WriteString("<div style=\"font-size:24px;font-weight:700;letter-spacing:4px;color:#0f172a;\">")
			b.WriteString(html.EscapeString(highlightValue))
			b.WriteString("</div>")
		}
		b.WriteString("</div>")
	}
	if metaLine != "" {
		b.WriteString("<p style=\"margin:0 0 12px 0;font-size:13px;line-height:1.5;color:#4a5568;\">")
		b.WriteString(html.EscapeString(metaLine))
		b.WriteString("</p>")
	}
	b.WriteString("<hr style=\"border:none;border-top:1px solid #e2e8f0;margin:16px 0;\">")
	b.WriteString("<p style=\"margin:0;font-size:12px;line-height:1.5;color:#64748b;\">")
	b.WriteString(html.EscapeString(footerLine))
	b.WriteString("</p></div></body></html>")
	return b.String()
}

// renderMailTemplate produces OTP-05 compliant Subject, text/plain, and text/html bodies
// for all 4 mail categories (otp, invite, reset_link, security) in zh / en / ja.
func renderMailTemplate(kind, rawLang, siteName string, p mailTemplateParams, hasLogo bool) renderedMail {
	lang := fallback(normalizePageLang(rawLang), "zh")
	brand := fallback(strings.TrimSpace(siteName), "UntitledDrive")
	switch kind {
	case mailKindOTP:
		mins := p.ValidMinutes
		if mins <= 0 {
			mins = 10
		}
		purposeName := localizedOTPPurpose(p.OTPPurpose, lang)
		switch lang {
		case "en":
			subj := fmt.Sprintf("[%s] %s code", brand, purposeName)
			body := fmt.Sprintf("You requested a one-time verification code for %s on %s.", purposeName, brand)
			meta := fmt.Sprintf("This code is valid for %d minutes and can only be used once.", mins)
			foot := "If you did not request this, you can safely ignore this email."
			text := fmt.Sprintf("%s\n\n%s\n\nVerification code: %s\n%s\n\n%s", brand, body, p.Code, meta, foot)
			return renderedMail{Subject: subj, Text: text, HTML: renderMailHTML(brand, purposeName, body, "Verification code", p.Code, meta, foot, hasLogo)}
		case "ja":
			subj := fmt.Sprintf("[%s] %sの確認コード", brand, purposeName)
			body := fmt.Sprintf("%s の「%s」のための使い捨て確認コードをお送りします。", brand, purposeName)
			meta := fmt.Sprintf("この確認コードの有効期限は %d 分間で、1 回のみ使用できます。", mins)
			foot := "お心当たりがない場合は、このメールを無視してください。"
			text := fmt.Sprintf("%s\n\n%s\n\n確認コード: %s\n%s\n\n%s", brand, body, p.Code, meta, foot)
			return renderedMail{Subject: subj, Text: text, HTML: renderMailHTML(brand, purposeName, body, "確認コード", p.Code, meta, foot, hasLogo)}
		default:
			subj := fmt.Sprintf("[%s] %s验证码", brand, purposeName)
			body := fmt.Sprintf("您正在 %s 进行「%s」，本次一次性验证码如下：", brand, purposeName)
			meta := fmt.Sprintf("有效期 %d 分钟，仅限本次使用。", mins)
			foot := "如非本人操作，请忽略此邮件。"
			text := fmt.Sprintf("%s\n\n%s\n\n验证码：%s\n%s\n\n%s", brand, body, p.Code, meta, foot)
			return renderedMail{Subject: subj, Text: text, HTML: renderMailHTML(brand, purposeName, body, "验证码", p.Code, meta, foot, hasLogo)}
		}
	case mailKindInvite:
		hours := p.ValidHours
		if hours <= 0 {
			hours = 168
		}
		switch lang {
		case "en":
			subj := fmt.Sprintf("[%s] You are invited to join", brand)
			body := fmt.Sprintf("An administrator invited you to create an account on %s. Open the link below to register:", brand)
			meta := fmt.Sprintf("This invitation link is valid for %d hours.", hours)
			foot := "If you were not expecting this invitation, you can safely ignore this email."
			text := fmt.Sprintf("%s\n\n%s\n\n%s\n%s\n\n%s", brand, body, p.URL, meta, foot)
			return renderedMail{Subject: subj, Text: text, HTML: renderMailHTML(brand, "Account invitation", body, "Invitation link", p.URL, meta, foot, hasLogo)}
		case "ja":
			subj := fmt.Sprintf("[%s] アカウント登録のご招待", brand)
			body := fmt.Sprintf("管理者から %s のアカウント作成へ招待されました。下のリンクから登録を完了してください：", brand)
			meta := fmt.Sprintf("この招待リンクの有効期限は %d 時間です。", hours)
			foot := "お心当たりがない場合は、このメールを無視してください。"
			text := fmt.Sprintf("%s\n\n%s\n\n%s\n%s\n\n%s", brand, body, p.URL, meta, foot)
			return renderedMail{Subject: subj, Text: text, HTML: renderMailHTML(brand, "アカウント招待", body, "招待リンク", p.URL, meta, foot, hasLogo)}
		default:
			subj := fmt.Sprintf("[%s] 邀请您注册账号", brand)
			body := fmt.Sprintf("管理员邀请您加入 %s，请打开下方链接完成注册：", brand)
			meta := fmt.Sprintf("此邀请链接有效期为 %d 小时。", hours)
			foot := "如非本人受邀，请忽略此邮件。"
			text := fmt.Sprintf("%s\n\n%s\n\n%s\n%s\n\n%s", brand, body, p.URL, meta, foot)
			return renderedMail{Subject: subj, Text: text, HTML: renderMailHTML(brand, "账号注册邀请", body, "邀请链接", p.URL, meta, foot, hasLogo)}
		}
	case mailKindResetLink:
		mins := p.ValidMinutes
		if mins <= 0 {
			mins = 15
		}
		switch lang {
		case "en":
			subj := fmt.Sprintf("[%s] One-time password reset link", brand)
			body := fmt.Sprintf("An administrator issued a one-time password reset link for your %s account:", brand)
			meta := fmt.Sprintf("This link expires in %d minutes and can only be used once.", mins)
			foot := "If you did not request this reset link, please ignore this email and contact an administrator."
			text := fmt.Sprintf("%s\n\n%s\n\n%s\n%s\n\n%s", brand, body, p.URL, meta, foot)
			return renderedMail{Subject: subj, Text: text, HTML: renderMailHTML(brand, "Password reset link", body, "Reset link", p.URL, meta, foot, hasLogo)}
		case "ja":
			subj := fmt.Sprintf("[%s] 使い捨てパスワード再設定リンク", brand)
			body := fmt.Sprintf("管理者により %s の使い捨てパスワード再設定リンクが発行されました：", brand)
			meta := fmt.Sprintf("このリンクの有効期限は %d 分間で、1 回のみ使用できます。", mins)
			foot := "お心当たりがない場合は、このメールを無視し管理者へご連絡ください。"
			text := fmt.Sprintf("%s\n\n%s\n\n%s\n%s\n\n%s", brand, body, p.URL, meta, foot)
			return renderedMail{Subject: subj, Text: text, HTML: renderMailHTML(brand, "パスワード再設定リンク", body, "再設定リンク", p.URL, meta, foot, hasLogo)}
		default:
			subj := fmt.Sprintf("[%s] 一次性密码重置链接", brand)
			body := fmt.Sprintf("管理员已为您签发 %s 的一次性密码重置链接，请打开下方链接设置新密码：", brand)
			meta := fmt.Sprintf("该链接 %d 分钟内有效，仅可使用一次。", mins)
			foot := "如非本人申请，请忽略此邮件并联系管理员。"
			text := fmt.Sprintf("%s\n\n%s\n\n%s\n%s\n\n%s", brand, body, p.URL, meta, foot)
			return renderedMail{Subject: subj, Text: text, HTML: renderMailHTML(brand, "密码重置链接", body, "重置链接", p.URL, meta, foot, hasLogo)}
		}
	default: // mailKindSecurity
		title, body, advice := localizedSecurityEvent(p.SecurityEvent, p.DeviceBrowser, p.DeviceOS, p.CustomDetail, lang)
		subj := fmt.Sprintf("[%s] %s", brand, title)
		text := fmt.Sprintf("%s\n\n%s\n\n%s", brand, body, advice)
		return renderedMail{Subject: subj, Text: text, HTML: renderMailHTML(brand, title, body, "", "", "", advice, hasLogo)}
	}
}

func sanitizeHeaderAddr(s string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(strings.TrimSpace(s))
}

func wrapBase64Lines(raw []byte) string {
	encoded := base64.StdEncoding.EncodeToString(raw)
	var b strings.Builder
	for i := 0; i < len(encoded); i += 76 {
		end := i + 76
		if end > len(encoded) {
			end = len(encoded)
		}
		b.WriteString(encoded[i:end])
		b.WriteString("\r\n")
	}
	return b.String()
}

func buildMIMEMessage(from, to string, rm renderedMail, logo *mailInlineLogo) []byte {
	const altBound = "ud-alt-boundary-a7f3c9b2"
	const relBound = "ud-rel-boundary-d4e8b1f6"
	cleanFrom := sanitizeHeaderAddr(from)
	cleanTo := sanitizeHeaderAddr(to)
	encSubj := mime.BEncoding.Encode("utf-8", sanitizeHeaderAddr(rm.Subject))

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "From: %s\r\n", cleanFrom)
	fmt.Fprintf(&buf, "To: %s\r\n", cleanTo)
	fmt.Fprintf(&buf, "Subject: %s\r\n", encSubj)
	fmt.Fprintf(&buf, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&buf, "Content-Type: multipart/alternative; boundary=\"%s\"\r\n\r\n", altBound)

	// Part 1: plain text
	fmt.Fprintf(&buf, "--%s\r\n", altBound)
	fmt.Fprintf(&buf, "Content-Type: text/plain; charset=UTF-8\r\n")
	fmt.Fprintf(&buf, "Content-Transfer-Encoding: 8bit\r\n\r\n")
	buf.WriteString(strings.ReplaceAll(strings.ReplaceAll(rm.Text, "\r\n", "\n"), "\n", "\r\n"))
	buf.WriteString("\r\n")

	// Part 2: HTML (or multipart/related with inline CID logo)
	fmt.Fprintf(&buf, "--%s\r\n", altBound)
	if logo != nil && len(logo.Data) > 0 {
		fmt.Fprintf(&buf, "Content-Type: multipart/related; boundary=\"%s\"\r\n\r\n", relBound)
		fmt.Fprintf(&buf, "--%s\r\n", relBound)
		fmt.Fprintf(&buf, "Content-Type: text/html; charset=UTF-8\r\n")
		fmt.Fprintf(&buf, "Content-Transfer-Encoding: 8bit\r\n\r\n")
		buf.WriteString(rm.HTML)
		buf.WriteString("\r\n")
		fmt.Fprintf(&buf, "--%s\r\n", relBound)
		fmt.Fprintf(&buf, "Content-Type: %s; name=\"logo.png\"\r\n", fallback(logo.ContentType, "image/png"))
		fmt.Fprintf(&buf, "Content-Transfer-Encoding: base64\r\n")
		fmt.Fprintf(&buf, "Content-ID: <site-logo>\r\n")
		fmt.Fprintf(&buf, "Content-Disposition: inline; filename=\"logo.png\"\r\n\r\n")
		buf.WriteString(wrapBase64Lines(logo.Data))
		fmt.Fprintf(&buf, "--%s--\r\n", relBound)
	} else {
		fmt.Fprintf(&buf, "Content-Type: text/html; charset=UTF-8\r\n")
		fmt.Fprintf(&buf, "Content-Transfer-Encoding: 8bit\r\n\r\n")
		buf.WriteString(rm.HTML)
		buf.WriteString("\r\n")
	}
	fmt.Fprintf(&buf, "--%s--\r\n", altBound)
	return buf.Bytes()
}
