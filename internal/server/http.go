// Package server exposes authenticated MCP tools over Streamable HTTP.
package server

import (
	"crypto/sha256"
	"net/http"
	"strings"
)

// Routes bind a key to a handler with access only to that user's databases.
type routes map[[sha256.Size]byte]http.Handler

func (users routes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// This is a server-to-server API. Do not accept browser origins.
	if len(r.Header.Values("Origin")) != 0 {
		http.Error(w, "browser origins are not allowed", http.StatusForbidden)
		return
	}
	scheme, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	handler, ok := users[sha256.Sum256([]byte(key))]
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(r.Header.Values("Authorization")) != 1 {
		w.Header().Set("WWW-Authenticate", `Bearer realm="pg-mcp"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	r.Header.Del("Authorization")
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	handler.ServeHTTP(w, r)
}

func newMux(users routes) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/mcp", users)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}
