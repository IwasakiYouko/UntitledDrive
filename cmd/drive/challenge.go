// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"net/netip"
	"os"
	"strings"
	"time"
)

type attempt struct {
	count       int
	until, next time.Time
}

func (c *request) getAttempt(k string) attempt {
	r := c.one("select failures,next_at from login_attempts where subject=$1 and until_at>now()", k)
	next, _ := time.Parse(time.RFC3339Nano, r.s("next_at"))
	return attempt{count: int(r.n("failures")), next: next}
}
type clientIPResolution struct {
	peer                netip.Addr
	peerOK              bool
	effective           netip.Addr
	effectiveOK         bool
	trustedProxyEnabled bool
	peerIsTrustedProxy  bool
	usedForwarded       bool
	forwardedForInvalid bool
}

func trustLocalProxy() bool {
	v := strings.TrimSpace(os.Getenv("DRIVE_TRUST_LOCAL_PROXY"))
	return v == "1" || strings.EqualFold(v, "true")
}

func parseRemoteIP(remoteAddr string) (netip.Addr, bool) {
	raw := strings.TrimSpace(remoteAddr)
	if raw == "" {
		return netip.Addr{}, false
	}
	if ap, err := netip.ParseAddrPort(raw); err == nil {
		return ap.Addr().Unmap().WithZone(""), true
	}
	if ip, err := netip.ParseAddr(strings.Trim(raw, "[]")); err == nil {
		return ip.Unmap().WithZone(""), true
	}
	return netip.Addr{}, false
}

func isLocalProxyPeer(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip == netip.AddrFrom4([4]byte{127, 0, 0, 1}) || ip == netip.IPv6Loopback()
}

// parseSingleForwardedIP accepts ONLY a single normalized bare IP overwritten by the
// trusted in-stack loopback proxy (e.g. nginx `proxy_set_header X-Forwarded-For $remote_addr;`).
// Multiple header lines, comma-separated chains, ports, IPv6 zones, or malformed values are rejected.
func parseSingleForwardedIP(vals []string) (netip.Addr, bool, bool) {
	if len(vals) == 0 {
		return netip.Addr{}, false, false
	}
	if len(vals) > 1 {
		return netip.Addr{}, false, true
	}
	candidate := strings.TrimSpace(vals[0])
	if candidate == "" {
		return netip.Addr{}, false, false
	}
	if strings.Contains(candidate, ",") {
		return netip.Addr{}, false, true
	}
	ip, err := netip.ParseAddr(candidate)
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}, false, true
	}
	return ip.Unmap(), true, false
}

// resolveClientIP returns direct TCP peer by default (never trusting client headers).
// Only when DRIVE_TRUST_LOCAL_PROXY=1 AND the direct TCP peer is loopback (127.0.0.1 / ::1)
// does it accept a single normalized bare IP from X-Forwarded-For; otherwise it falls back
// strictly to the direct peer. External proxy CIDR lists remain gated on ADR 0009.
func (c *request) resolveClientIP() clientIPResolution {
	res := clientIPResolution{
		trustedProxyEnabled: trustLocalProxy(),
	}
	if c == nil || c.r == nil {
		return res
	}
	peer, ok := parseRemoteIP(c.r.RemoteAddr)
	if !ok {
		return res
	}
	res.peer = peer
	res.peerOK = true
	res.effective = peer
	res.effectiveOK = true
	if !res.trustedProxyEnabled || !isLocalProxyPeer(peer) {
		return res
	}
	res.peerIsTrustedProxy = true
	ip, fOK, invalid := parseSingleForwardedIP(c.r.Header.Values("X-Forwarded-For"))
	res.forwardedForInvalid = invalid
	if fOK {
		res.effective = ip
		res.usedForwarded = true
	}
	return res
}

func (c *request) clientIPString() string {
	res := c.resolveClientIP()
	if !res.effectiveOK {
		return ""
	}
	return res.effective.String()
}

func (c *request) peerKey() string {
	res := c.resolveClientIP()
	if !res.effectiveOK {
		return "peer:local"
	}
	ip := res.effective.Unmap()
	prefix := 64
	if ip.Is4() {
		prefix = 24
	}
	return "peer:" + digest(netip.PrefixFrom(ip, prefix).Masked().String())
}

// shareVisitorKey isolates share-password unlock counters per IPv4 host (/32) and IPv6 /64 prefix
// (stored only as SHA-256 digest in login_attempts), preventing visitors behind the same proxy
// or on the same IPv4 /24 LAN from sharing lockout state while blocking IPv6 SLAAC rotation.
func (c *request) shareVisitorKey() string {
	res := c.resolveClientIP()
	if !res.effectiveOK {
		return "peer:local"
	}
	ip := res.effective.Unmap()
	if ip.Is4() {
		return "ip:" + digest(ip.String())
	}
	return "ip:" + digest(netip.PrefixFrom(ip, 64).Masked().String())
}
func (c *request) failedLogin(k, uid string) {
	cfg := c.settings("auth")
	for _, key := range []string{k, c.peerKey()} {
		a := c.getAttempt(key)
		a.count++
		a.next = time.Now()
		a.until = a.next.Add(time.Duration(cfg.n("lockMinutes")) * time.Minute)
		if key == k {
			if a.count >= 5 {
				a.next = a.next.Add(time.Second << min(5, a.count-5))
			}
			if a.count >= int(cfg.n("loginLock")) {
				a.next = a.until
				if uid != "" {
					c.notify(uid, "密码登录失败次数过多，已暂时锁定")
					c.audit("login-lock", uid)
					if a.count == int(cfg.n("loginLock")) && c.settings("smtp").b("enabled") {
						if uRow := c.one("select email,verified from users where id=$1", uid); uRow != nil && uRow.b("verified") && validEmailFormat(uRow.s("email")) {
							toEmail := strings.TrimSpace(uRow.s("email"))
							brand, logo := c.siteBrandAndLogo()
							rm := renderMailTemplate(mailKindSecurity, c.mailLangForUser(uid), brand, mailTemplateParams{SecurityEvent: "login_lock"}, logo != nil)
							c.onExit = append(c.onExit, func() {
								defer func() { _ = recover() }()
								sendSecurityNoticeMIMEBestEffort(toEmail, rm, logo, uid)
							})
						}
					}
				}
			}
		} else {
			a.until = time.Now().Add(time.Hour)
			if a.count == 50 {
				c.audit("suspected-credential-abuse", key)
				c.notifyRole("superadmin", "同一来源一小时内已累计 50 次验证失败")
			}
		}
		c.rows("insert into login_attempts values($1,$2,$3,$4) on conflict(subject) do update set failures=excluded.failures,until_at=excluded.until_at,next_at=excluded.next_at", key, a.count, a.until.UTC().Format(time.RFC3339Nano), a.next.UTC().Format(time.RFC3339Nano))
	}
	c.auditWith("authentication-failed", k, "failure", nil)
	c.rows("COMMIT")
}
func (c *request) channel(scene string) string {
	routes, _ := c.settings("captcha")["routes"].(map[string]any)
	v, _ := routes[scene].(string)
	return fallback(v, "local")
}
func (c *request) challenge() M {
	scene := c.q("scene")
	switch scene {
	case "login", "register", "email", "reset", "unlock":
	default:
		bad()
	}
	limit("challenge", 60)
	v := id()
	channel := c.channel(scene)
	if channel != "local" {
		vConfig, ok := captchaProviders[channel]
		if !ok {
			unavailable()
		}
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'external',$2,$3,now()+interval '2 minutes')", digest(v), scene, channel)
		out := M{"nonce": v, "scene": scene, "provider": channel, "siteKey": vConfig.SiteKey, "expiresIn": 120}
		if vConfig.ScriptURL != "" {
			out["scriptUrl"] = vConfig.ScriptURL
		}
		if vConfig.Prefix != "" {
			out["prefix"] = vConfig.Prefix
		}
		return out
	}
	if c.q("mode") == "image" && !c.settings("captcha").b("attack") {
		answer, data := graphic()
		c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'image',$2,$3,now()+interval '2 minutes')", digest(v), scene, digest(v+answer))
		return M{"nonce": v, "scene": scene, "image": data, "expiresIn": 120}
	}
	bits := 16
	if c.settings("captcha").b("attack") {
		bits = 20
	}
	c.rows("insert into challenges(digest,purpose,subject,payload,expires) values($1,'pow',$2,$3,now()+interval '2 minutes')", digest(v), scene, bits)
	return M{"nonce": v, "scene": scene, "bits": bits, "expiresIn": 120}
}
func (c *request) proof(scene string) {
	nonce := c.data.s("nonce")
	answer := c.data.s("answer")
	x := c.one("delete from challenges where digest=$1 and subject=$2 and purpose in ('pow','image','external') and expires>now() returning purpose,payload", digest(nonce), scene)
	if x == nil {
		fail(403, "challenge_required", "请完成人机验证")
	}
	channel := c.channel(scene)
	attack := c.settings("captcha").b("attack")
	externalTokenFresh := false
	if x.s("purpose") == "external" && x.s("payload") == channel && answer != "" && len(answer) <= 32768 {
		usedDigest := digest("captcha-used:" + channel + ":" + answer)
		c.rows("delete from challenges where digest=$1 and purpose='captcha-used' and expires<=now()", usedDigest)
		externalTokenFresh = c.one("insert into challenges(digest,purpose,subject,payload,expires) values($1,'captcha-used',$2,$3,now()+interval '5 minutes') on conflict(digest) do nothing returning digest", usedDigest, scene, channel) != nil
	}
	c.rows("COMMIT")
	c.rows("BEGIN")
	c.rows("select pg_advisory_xact_lock(915277)")
	valid := false
	switch x.s("purpose") {
	case "external":
		if p, ok := captchaProviders[channel]; ok && externalTokenFresh {
			valid = c.verifyCaptcha(channel, scene, answer, p)
		}
	case "image":
		valid = channel == "local" && !attack && digest(nonce+answer) == x.s("payload")
	case "pow":
		valid = channel == "local" && (!attack || x.n("payload") >= 20) && answer != "" && strings.HasPrefix(digest(nonce+":"+answer), strings.Repeat("0", int(x.n("payload")/4)))
	}
	if !valid {
		fail(403, "challenge_required", "请重新完成人机验证")
	}
}
