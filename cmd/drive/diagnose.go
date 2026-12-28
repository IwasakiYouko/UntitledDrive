// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	diagnoseRangeSize = 4096
	diagnoseRangeETag = `"diag-range-v1"`
	diagnoseMaxBody   = 2 << 20
)

var diagnoseRangeBytes = func() []byte {
	b := make([]byte, diagnoseRangeSize)
	for i := range b {
		b[i] = byte((i*31 + 17) & 0xff)
	}
	return b
}()

func (c *request) checkSetupToken() {
	c.verifySetupToken(c.r.Header.Get("X-Setup-Token"), 403)
}

func (c *request) diagnose(prefix string) any {
	limit("diagnose", 60)
	if prefix == "/setup/diagnose" {
		c.checkSetupToken()
	}
	if strings.HasPrefix(c.path, prefix+"/path/") {
		if c.method != "GET" {
			bad()
		}
		sample := strings.TrimPrefix(c.path, prefix+"/path/")
		if sample == "" || len(sample) > 256 {
			bad()
		}
		return M{"received": sample}
	}
	if c.path != prefix {
		missing()
	}
	check := fallback(c.q("check"), "headers")
	if c.method == "POST" {
		if check != "body" {
			bad()
		}
		if !strings.HasPrefix(c.r.Header.Get("Content-Type"), "application/octet-stream") {
			fail(415, "content_type", "需要 application/octet-stream")
		}
		if c.r.ContentLength > diagnoseMaxBody {
			fail(413, "too_large", "诊断请求体超出限制")
		}
		c.after = func() {
			r := http.MaxBytesReader(c.w, c.r.Body, diagnoseMaxBody)
			h := sha256.New()
			buf := make([]byte, 32<<10)
			var total int64
			var firstAt, lastAt time.Time
			for {
				n, err := r.Read(buf)
				if n > 0 {
					now := time.Now()
					if firstAt.IsZero() {
						firstAt = now
					}
					lastAt = now
					total += int64(n)
					h.Write(buf[:n])
				}
				if err == io.EOF {
					break
				}
				if err != nil {
					var maxErr *http.MaxBytesError
					if errors.As(err, &maxErr) {
						c.w.WriteHeader(413)
						json.NewEncoder(c.w).Encode(M{"code": "too_large", "message": "诊断请求体超出限制"})
						return
					}
					c.w.WriteHeader(400)
					json.NewEncoder(c.w).Encode(M{"code": "invalid", "message": "读取诊断数据失败"})
					return
				}
			}
			var spanMs int64
			if !firstAt.IsZero() {
				spanMs = lastAt.Sub(firstAt).Milliseconds()
			}
			c.w.WriteHeader(200)
			json.NewEncoder(c.w).Encode(M{
				"received":      total,
				"sha256":        fmt.Sprintf("%x", h.Sum(nil)),
				"receiveSpanMs": spanMs,
			})
		}
		return nil
	}
	if c.method != "GET" {
		bad()
	}
	switch check {
	case "headers":
		return c.diagnoseHeaders()
	case "cache":
		return M{"nonce": id(), "time": time.Now().UTC().Format(time.RFC3339Nano)}
	case "range":
		c.w.Header().Set("Content-Type", "application/octet-stream")
		c.w.Header().Set("ETag", diagnoseRangeETag)
		c.after = func() {
			http.ServeContent(c.w, c.r, "diagnose.bin", time.Time{}, bytes.NewReader(diagnoseRangeBytes))
		}
		return nil
	case "stream":
		c.w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		c.w.Header().Set("Cache-Control", "private, no-store")
		c.after = func() {
			rc := http.NewResponseController(c.w)
			ctx := c.r.Context()
			for i := range 3 {
				if _, err := fmt.Fprintf(c.w, "chunk-%d\n", i); err != nil {
					return
				}
				_ = rc.Flush()
				if i < 2 {
					select {
					case <-time.After(350 * time.Millisecond):
					case <-ctx.Done():
						return
					}
				}
			}
		}
		return nil
	default:
		bad()
		return nil
	}
}

func joinHeaderValues(vals []string, maxLen int) (string, bool) {
	parts := make([]string, 0, len(vals))
	for _, raw := range vals {
		for _, item := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(item); s != "" {
				parts = append(parts, s)
			}
		}
	}
	joined := strings.Join(parts, ", ")
	if len(joined) > maxLen {
		joined = joined[:maxLen]
	}
	return joined, len(parts) > 1
}

func (c *request) diagnoseHeaders() M {
	res := c.resolveClientIP()
	peer := ""
	if res.peerOK {
		peer = res.peer.String()
	}
	clientIP := ""
	if res.effectiveOK {
		clientIP = res.effective.String()
	}
	xff, multiXFF := joinHeaderValues(c.r.Header.Values("X-Forwarded-For"), 256)
	xfp, multiProto := joinHeaderValues(c.r.Header.Values("X-Forwarded-Proto"), 64)
	xfh, multiHost := joinHeaderValues(c.r.Header.Values("X-Forwarded-Host"), 128)
	hasForwarded := xff != "" || xfp != "" || xfh != ""
	scope := "none"
	if res.trustedProxyEnabled {
		scope = "local_loopback_only"
	}
	return M{
		"remoteAddr":             peer,
		"clientIp":               clientIP,
		"host":                   c.r.Host,
		"origin":                 c.r.Header.Get("Origin"),
		"expectedOrigin":         publicOrigin(),
		"tls":                    c.r.TLS != nil,
		"forwardedFor":           xff,
		"forwardedProto":         xfp,
		"forwardedHost":          xfh,
		"hasForwarded":           hasForwarded,
		"ambiguousForwarded":     multiProto || multiHost || (res.peerIsTrustedProxy && (multiXFF || res.forwardedForInvalid)),
		"forwardedForInvalid":    res.peerIsTrustedProxy && res.forwardedForInvalid,
		"trustedProxyConfigured": res.trustedProxyEnabled,
		"trustedProxyScope":      scope,
		"clientIpFromProxy":      res.usedForwarded,
		"nonce":                  id(),
	}
}
