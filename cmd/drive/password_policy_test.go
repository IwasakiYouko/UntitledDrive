// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func catchProblemCode(fn func()) (status int, code string) {
	defer func() {
		if x := recover(); x != nil {
			switch v := x.(type) {
			case problem:
				status, code = v.status, v.code
			case problemDetail:
				status, code = v.status, v.code
			default:
				panic(x)
			}
		}
	}()
	fn()
	return 0, ""
}

func TestPasswordPolicyRulesAndConcurrencyCap(t *testing.T) {
	user := M{"username": "alice_user", "displayName": "Alice Chen", "email": "alice.chen@example.test"}

	// ACC-11.1: Common weak passwords, uniform/sequential patterns, and identity-matching passwords rejected with 400 password.
	weakCases := []string{
		"password123",
		"Password1234!",
		"1234567890",
		"0123456789",
		"9876543210",
		"abcdefghij",
		"aaaaaaaaaa",
		"qwerty123456",
		"admin12345",
		"untitleddrive",
		"alice_user",
		"Alice Chen",
		"alice.chen@example.test",
		"alice.chen",
	}
	for _, wp := range weakCases {
		st, code := catchProblemCode(func() { validatePasswordPolicy(wp, user) })
		if st != 400 || code != "password" {
			t.Fatalf("ACC-11.1 weak password %q expected 400 password, got %d %q", wp, st, code)
		}
	}

	// ACC-11.2: Length counted by Unicode runes (9 rejected, 10 CJK accepted without forcing character mix, 128 accepted, 129 rejected).
	if st, code := catchProblemCode(func() { validatePasswordPolicy("一二三四五六七八九", user) }); st != 400 || code != "password" {
		t.Fatalf("9-rune password expected 400 password, got %d %q", st, code)
	}
	if st, code := catchProblemCode(func() { validatePasswordPolicy("秋风吹落海边月色星河", user) }); st != 0 || code != "" {
		t.Fatalf("10-rune CJK passphrase without ASCII mix must be accepted, got %d %q", st, code)
	}
	if st, code := catchProblemCode(func() { validatePasswordPolicy(strings.Repeat("云海星辰", 32), user) }); st != 0 || code != "" {
		t.Fatalf("128-rune password must be accepted, got %d %q", st, code)
	}
	if st, code := catchProblemCode(func() { validatePasswordPolicy(strings.Repeat("云海星辰", 32)+"月", user) }); st != 400 || code != "password" {
		t.Fatalf("ACC-11.2 129-rune password expected 400 password, got %d %q", st, code)
	}

	// ACC-11.3: Argon2id concurrency semaphore strictly caps in-flight hashes at 2.
	if cap(hashSlots) != 2 {
		t.Fatalf("ACC-11.3 hashSlots capacity expected 2, got %d", cap(hashSlots))
	}
	var cur, peak atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			hashSlots <- struct{}{}
			n := cur.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			cur.Add(-1)
			<-hashSlots
		}(i)
	}
	wg.Wait()
	if peak.Load() > 2 {
		t.Fatalf("ACC-11.3 hash concurrency exceeded 2: peak=%d", peak.Load())
	}
}
