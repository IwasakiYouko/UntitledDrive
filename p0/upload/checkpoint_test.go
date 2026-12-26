// SPDX-License-Identifier: AGPL-3.0-only

package upload

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestResume(t *testing.T) {
	// The binary sample's expected digest was computed with sha256sum.
	for _, tc := range []struct {
		name string
		data []byte
		hex  string
	}{
		{"empty", nil, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{"abc", []byte("abc"), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		{"padding", []byte("abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq"),
			"248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1"},
		{"binary", bytes.Repeat([]byte{0, 0xff, 0x80, 1, 7}, 53),
			"c5fd6958b77cbefd60cfb9f17e5be6920645e7e67a8c7a6a5fe21f81433cbcd6"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := sha256.Sum256(tc.data)
			if fmt.Sprintf("%x", want) != tc.hex {
				t.Fatalf("whole-file SHA-256 = %x, want %s", want, tc.hex)
			}
			// Includes both sides of padding and 64-byte block boundaries.
			for i := 0; i <= len(tc.data); i++ {
				h := sha256.New()
				h.Write(tc.data[:i])
				c, err := save(h, int64(i))
				if err != nil {
					t.Fatalf("save at %d: %v", i, err)
				}
				h.Reset()
				resumed, err := c.restore(int64(i))
				if err != nil {
					t.Fatalf("restore at %d: %v", i, err)
				}
				resumed.Write(tc.data[i:])
				if got := resumed.Sum(nil); !bytes.Equal(got, want[:]) {
					t.Fatalf("split %d: got %x, want %x", i, got, want)
				}
			}
		})
	}
}

func TestRepeatedResume(t *testing.T) {
	data := bytes.Repeat([]byte{0, 1, 0xff}, 100)
	h := sha256.New()
	start := 0
	for _, end := range []int{1, 55, 56, 63, 64, 64, 65, 127, 128, 129, 256, len(data)} {
		h.Write(data[start:end])
		c, err := save(h, int64(end))
		if err != nil {
			t.Fatal(err)
		}
		h, err = c.restore(int64(end))
		if err != nil {
			t.Fatal(err)
		}
		start = end
	}
	want := sha256.Sum256(data)
	if got := h.Sum(nil); !bytes.Equal(got, want[:]) {
		t.Fatalf("got %x, want %x", got, want)
	}
}

func TestInvalidCheckpoint(t *testing.T) {
	h := sha256.New()
	h.Write([]byte("abc"))
	if _, err := save(h, -1); err == nil {
		t.Fatal("negative offset accepted")
	}
	c, err := save(h, 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int64{-1, 0, 2, 4} {
		if _, err := c.restore(offset); err == nil {
			t.Fatalf("accepted offset %d", offset)
		}
	}
	damaged := c
	damaged.state = bytes.Clone(c.state)
	damaged.state[len(damaged.state)/2] ^= 1
	changedOffset := c
	changedOffset.offset++
	wrongHash, err := save(sha256.New224(), 0)
	if err != nil {
		t.Fatal(err)
	}
	// Recompute the outer check so invalid formats reach UnmarshalBinary.
	short := c
	short.state = c.state[:len(c.state)-1]
	short.check = short.checksum()
	long := c
	long.state = append(bytes.Clone(c.state), 0)
	long.check = long.checksum()
	for name, bad := range map[string]checkpoint{
		"missing": {}, "corrupt": damaged, "offset": changedOffset,
		"sha224": wrongHash, "truncated": short, "extended": long,
	} {
		if got, err := bad.restore(bad.offset); err == nil || got != nil {
			t.Errorf("%s: expected error and no hash, got %v, %v", name, got, err)
		}
	}
}
