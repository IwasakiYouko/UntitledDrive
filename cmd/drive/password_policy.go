// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	defaultMinPasswordLength         = 10
	maxConfigurableMinPasswordLength = 64
)

func authMinPasswordLength(authCfg M) int {
	if authCfg == nil || !authCfg.has("minPasswordLength") {
		return defaultMinPasswordLength
	}
	if n, ok := parseNonNegativeSettingInt(authCfg["minPasswordLength"]); ok && n >= defaultMinPasswordLength && n <= maxConfigurableMinPasswordLength {
		return int(n)
	}
	return defaultMinPasswordLength
}

func authEmailResetEnabled(authCfg M) bool {
	if authCfg == nil || !authCfg.has("emailReset") {
		return true
	}
	return authCfg.b("emailReset")
}

func applyDefaultAuthSettings(raw map[string]any) {
	if raw == nil {
		return
	}
	if _, ok := raw["requireUserTotp"]; !ok {
		raw["requireUserTotp"] = false
	}
	if _, ok := raw["oauthAutoRegister"]; !ok {
		raw["oauthAutoRegister"] = false
	}
	if _, ok := raw["shareByName"]; !ok {
		raw["shareByName"] = false
	}
	if _, ok := raw["emailReset"]; !ok {
		raw["emailReset"] = true
	}
	if _, ok := raw["minPasswordLength"]; !ok {
		raw["minPasswordLength"] = int64(defaultMinPasswordLength)
	}
}

var commonWeakPasswords = map[string]struct{}{
	"password12":    {},
	"password123":   {},
	"password1234":  {},
	"password12345": {},
	"password123456": {},
	"passw0rd12":    {},
	"passw0rd123":   {},
	"p@ssw0rd12":    {},
	"p@ssw0rd123":   {},
	"1234567890":    {},
	"12345678901":   {},
	"123456789012":  {},
	"0123456789":    {},
	"9876543210":    {},
	"qwertyuiop":    {},
	"qwerty1234":    {},
	"qwerty12345":   {},
	"qwerty123456":  {},
	"1q2w3e4r5t":    {},
	"1qaz2wsx3edc":  {},
	"zaq12wsx3edc":  {},
	"admin12345":    {},
	"admin123456":   {},
	"welcome123":    {},
	"welcome1234":   {},
	"letmein123":    {},
	"iloveyou12":    {},
	"iloveyou123":   {},
	"iloveyou1234":  {},
	"changeme12":    {},
	"changeme123":   {},
	"abc1234567":    {},
	"abcd123456":    {},
	"football12":    {},
	"football123":   {},
	"sunshine12":    {},
	"sunshine123":   {},
	"princess12":    {},
	"princess123":   {},
	"dragon1234":    {},
	"monkey1234":    {},
	"shadow1234":    {},
	"master1234":    {},
	"trustno123":    {},
	"untitleddrive": {},
	"clouddrive":    {},
}

var weakPasswordPattern = regexp.MustCompile(`(?i)^(password|passw0rd|p@ssw0rd|admin|qwerty|letmein|welcome|iloveyou|changeme|abc)[0-9!@#$%^&*._-]*$|^(.)?1234567890*$`)

func isUniformOrSequentialRunes(p string) bool {
	rs := []rune(p)
	if len(rs) < 2 {
		return true
	}
	same := true
	asc := true
	desc := true
	for i := 1; i < len(rs); i++ {
		if rs[i] != rs[0] {
			same = false
		}
		if rs[i] != rs[i-1]+1 {
			asc = false
		}
		if rs[i] != rs[i-1]-1 {
			desc = false
		}
	}
	return same || asc || desc
}

func isCommonWeakPassword(p string) bool {
	norm := strings.ToLower(strings.TrimSpace(p))
	if norm == "" {
		return true
	}
	if _, ok := commonWeakPasswords[norm]; ok {
		return true
	}
	if isUniformOrSequentialRunes(norm) {
		return true
	}
	return weakPasswordPattern.MatchString(norm)
}

func validatePasswordPolicy(p string, u M) {
	validatePasswordPolicyWithMin(p, u, defaultMinPasswordLength)
}

func validatePasswordPolicyWithMin(p string, u M, minLen int) {
	if minLen < defaultMinPasswordLength || minLen > maxConfigurableMinPasswordLength {
		minLen = defaultMinPasswordLength
	}
	n := utf8.RuneCountInString(p)
	if n < minLen || n > 128 {
		fail(400, "password", fmt.Sprintf("密码长度须为 %d 至 128 个字符（按 Unicode 字符计，不强制字符种类）", minLen))
	}
	trimmed := strings.TrimSpace(p)
	if u != nil {
		for _, k := range []string{"displayName", "username", "email"} {
			v := strings.TrimSpace(u.s(k))
			if v != "" && (strings.EqualFold(p, v) || strings.EqualFold(trimmed, v)) {
				fail(400, "password", "密码不能与用户名、显示名称或邮箱相同")
			}
		}
		if em := strings.TrimSpace(u.s("email")); em != "" {
			if local, _, ok := strings.Cut(em, "@"); ok && utf8.RuneCountInString(local) >= 4 && strings.EqualFold(trimmed, local) {
				fail(400, "password", "密码不能与邮箱前缀相同")
			}
		}
	}
	if isCommonWeakPassword(p) {
		fail(400, "password", "该密码属于常见弱密码或连续/重复字符，请更换更安全的密码")
	}
}
