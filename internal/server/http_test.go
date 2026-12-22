package server

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoutes(t *testing.T) {
	user := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" {
				t.Error("key forwarded to MCP")
			}
			if _, err := w.Write([]byte(name)); err != nil {
				t.Error(err)
			}
		}
	}
	h := newMux(routes{
		sha256.Sum256([]byte("one")): user("alice"),
		sha256.Sum256([]byte("two")): user("bob"),
	})
	for _, tc := range []struct {
		method, path, auth, origin string
		code                       int
		want                       string
	}{
		{"GET", "/healthz", "", "", 200, "ok\n"},
		{"GET", "/mcp", "", "", 401, "unauthorized\n"},
		{"POST", "/mcp?key=one", "", "", 401, "unauthorized\n"},
		{"DELETE", "/mcp", "Bearer invalid", "", 401, "unauthorized\n"},
		{"POST", "/mcp", "Basic one", "", 401, "unauthorized\n"},
		{"POST", "/mcp", "Bearer one", "https://example.org", 403, "browser origins are not allowed\n"},
		{"POST", "/mcp", "Bearer one", "", 200, "alice"},
		{"POST", "/mcp", "bearer two", "", 200, "bob"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.code || rec.Body.String() != tc.want {
			t.Errorf("%s %s got %d %q, want %d %q", tc.method, tc.path, rec.Code, rec.Body.String(), tc.code, tc.want)
		}
	}
}
