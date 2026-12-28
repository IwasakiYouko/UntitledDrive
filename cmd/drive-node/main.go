// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

func required(k string) string {
	s := os.Getenv("NODE_" + k)
	if s == "" {
		log.Fatal("NODE_" + k + " required")
	}
	return s
}
func main() {
	dir := required("ROOT")
	if !filepath.IsAbs(dir) || dir == "/" {
		log.Fatal("private node root required")
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		log.Fatal(e)
	}
	defer root.Close()
	ca, e := os.ReadFile(required("CA"))
	if e != nil {
		log.Fatal(e)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		log.Fatal("invalid CA")
	}
	pin, e := hex.DecodeString(required("CLIENT_SHA256"))
	if e != nil || len(pin) != 32 {
		log.Fatal("invalid client fingerprint")
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
			http.Error(w, "client", 403)
			return
		}
		sum := sha256.Sum256(r.TLS.PeerCertificates[0].Raw)
		if subtle.ConstantTimeCompare(sum[:], pin) != 1 {
			http.Error(w, "client", 403)
			return
		}
		objects(root, w, r)
	})
	srv := http.Server{Addr: "127.0.0.1:" + required("PORT"), Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Minute, IdleTimeout: 30 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}}
	log.Fatal(srv.ListenAndServeTLS(required("CERT"), required("KEY")))
}

var objectID = regexp.MustCompile("^[A-Za-z0-9_-]{20,100}$")

func objects(root *os.Root, w http.ResponseWriter, r *http.Request) {
	k := strings.TrimPrefix(r.URL.Path, "/")
	if k == "capacity" && r.Method == "GET" {
		var st syscall.Statfs_t
		if syscall.Statfs(root.Name(), &st) != nil {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"status":"ready","free":%d}`, st.Bavail*uint64(st.Bsize))
		return
	}
	if !objectID.MatchString(k) {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case "GET", "HEAD":
		f, e := root.Open(k)
		if e != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		fi, e := f.Stat()
		if e != nil || !fi.Mode().IsRegular() {
			w.WriteHeader(503)
			return
		}
		http.ServeContent(w, r, k, fi.ModTime(), f)
	case "PUT":
		tmp, e := os.CreateTemp(root.Name(), ".put-")
		if e != nil {
			w.WriteHeader(503)
			return
		}
		defer tmp.Close()
		defer os.Remove(tmp.Name())
		if _, e = io.Copy(tmp, r.Body); e != nil || tmp.Sync() != nil {
			w.WriteHeader(507)
			return
		}
		if e = root.Link(filepath.Base(tmp.Name()), k); e != nil {
			if os.IsExist(e) {
				w.WriteHeader(412)
			} else {
				w.WriteHeader(503)
			}
			return
		}
		dir, e := root.Open(".")
		if e != nil {
			w.WriteHeader(503)
			return
		}
		defer dir.Close()
		if dir.Sync() != nil {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(201)
	case "DELETE":
		if e := root.Remove(k); e != nil && !os.IsNotExist(e) {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}
