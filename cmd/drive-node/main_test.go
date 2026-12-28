// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestObject(t *testing.T) {
	dir := t.TempDir()
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	call := func(method string, status int) string {
		r := httptest.NewRequest(method, "/local-object-123456789", strings.NewReader("payload"))
		w := httptest.NewRecorder()
		objects(root, w, r)
		if w.Code != status {
			t.Fatalf("%s %d", method, w.Code)
		}
		return w.Body.String()
	}
	call("PUT", 201)
	root.Close()
	root, e = os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	if call("GET", 200) != "payload" {
		t.Fatal("content")
	}
	call("DELETE", 204)
}
