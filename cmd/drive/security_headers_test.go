// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"testing"
)

func TestSecurityResponseHeaders(t *testing.T) {
	_, _ = setupSharedDriveFixture(t)

	for _, target := range []string{"/healthz", "/readyz", "/api/v1/site"} {
		rec := callDrive("GET", target, "", nil, nil)
		if rec.Code != 200 {
			t.Fatalf("GET %s expected 200, got %d %s", target, rec.Code, rec.Body.String())
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if csp == "" || strings.Contains(strings.ToLower(csp), "unsafe-inline") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Fatalf("SEC-03 %s invalid CSP: %q", target, csp)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("SEC-03 %s expected X-Content-Type-Options=nosniff, got %q", target, got)
		}
		if got := rec.Header().Get("Referrer-Policy"); got == "" {
			t.Fatalf("SEC-03 %s missing Referrer-Policy", target)
		}
		if got := rec.Header().Get("Permissions-Policy"); got == "" {
			t.Fatalf("SEC-03 %s missing Permissions-Policy", target)
		}
	}
}
