// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConversion(t *testing.T) {
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, e := exec.LookPath(bin); e != nil {
			t.Skip(bin + " missing")
		}
	}
	ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	dir := t.TempDir()
	input := filepath.Join(dir, "fixture.mkv")
	output := filepath.Join(dir, "preview.mp4")
	if b, e := command(ctx, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=size=64x48:duration=0.25:rate=8", "-c:v", "mpeg4", "-threads", "1", input).CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, b)
	}
	convertMedia(ctx, input, output, "transcode", 480)
	if v, _ := codecs(probeMedia(ctx, output)); v != "h264" {
		t.Fatal(v)
	}
	hls(ctx, output, dir)
	if !exists(filepath.Join(dir, "stream.ts")) {
		t.Fatal("HLS stream missing")
	}
	poster := filepath.Join(dir, "frame.jpg")
	convertMedia(ctx, output, poster, "poster", 0)
	b, e := os.ReadFile(poster)
	if e != nil || len(b) < 3 || b[0] != 255 || b[1] != 216 {
		t.Fatal("missing JPEG")
	}
	args := strings.Join(officeArgs("/in/source.docx", "/out"), " ")
	for _, part := range []string{"--unshare-all", "--cap-drop ALL", "--remount-ro /", "--headless", "--convert-to pdf"} {
		if !strings.Contains(args, part) {
			t.Fatal(part)
		}
	}
}

func TestAppleCallbackCancellation(t *testing.T) {
	for provider, want := range map[string]string{"apple": "oauth_declined", "github": "forbidden"} {
		t.Run(provider, func(t *testing.T) {
			defer func() {
				p, ok := recover().(problem)
				if !ok || p.status != 403 || p.code != want {
					t.Fatalf("expected 403 %s, got %+v", want, p)
				}
			}()
			checkVendorCallbackError(provider, "user_cancelled_authorize")
		})
	}
}

func TestProviderRequests(t *testing.T) {
	secret, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	data, e := x509.MarshalPKCS8PrivateKey(secret)
	if e != nil {
		t.Fatal(e)
	}
	v := vendor{Client: "test", Base: "https://127.0.0.1:9443", Team: "local", KeyID: "fixture", PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: data}))}
	for key := range vendorLabels {
		u, e := url.Parse(v.authorize(key, "http://127.0.0.1:8080/callback", "state", "nonce"))
		if e != nil || u.Query().Get("state") != "state" || u.Hostname() != "127.0.0.1" {
			t.Fatal(key)
		}
	}
	parts := strings.Split(v.appleSecret(), ".")
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	sig := jwtBytes(parts[2])
	if len(sig) != 64 || !ecdsa.Verify(&secret.PublicKey, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("invalid Apple client assertion")
	}
}
