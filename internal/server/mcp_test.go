package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"pg-mcp/internal/config"
	"pg-mcp/internal/postgres"
)

func TestStreamableHTTP(t *testing.T) {
	users := map[string]config.User{
		"alice": {APIKey: "a", Databases: []string{"reports"}},
		"bob":   {APIKey: "b", Databases: []string{"private"}},
	}
	h := newHandler(users, map[string]queryFunc{
		"reports": func(_ context.Context, sql string) (postgres.Result, error) {
			if sql != "select null" {
				t.Errorf("unexpected sql %q", sql)
			}
			return postgres.Result{Columns: []string{"value"}, Rows: [][]*string{{nil}}}, nil
		},
		"private": func(context.Context, string) (postgres.Result, error) {
			t.Error("queried private database")
			return postgres.Result{}, nil
		},
	}, slog.Default())
	tests := []struct {
		key, method, params, want string
	}{
		{"a", "initialize", `{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}`, `"name":"pg-mcp"`},
		{"a", "tools/list", `{}`, `"name":"execute_sql"`},
		{"a", "tools/call", `{"name":"list_databases","arguments":{}}`, `"databases":["reports"]`},
		{"b", "tools/call", `{"name":"list_databases","arguments":{}}`, `"databases":["private"]`},
		{"a", "tools/call", `{"name":"execute_sql","arguments":{"database":"private","sql":"select null"}}`, `"isError":true`},
		{"a", "tools/call", `{"name":"execute_sql","arguments":{"database":"reports","sql":"select null"}}`, `"rows":[[null]]`},
	}
	for _, tc := range tests {
		response := callMCP(t, h, tc.key, tc.method, tc.params)
		found := false
		for line := range strings.SplitSeq(response, "\n") {
			if payload, ok := strings.CutPrefix(line, "data:"); ok && json.Valid([]byte(payload)) && strings.Contains(payload, tc.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: expected %s in %s", tc.method, tc.want, response)
		}
	}
}

func callMCP(t *testing.T, h http.Handler, key, method, params string) string {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
	req := httptest.NewRequest("POST", "http://localhost/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("%s: expected SSE, got HTTP %d: %s", method, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func TestQueryLogs(t *testing.T) {
	const queryErr = "PostgreSQL rejected query (SQLSTATE 42501)"
	file, err := os.CreateTemp(t.TempDir(), "queries")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			t.Error(err)
		}
	}()
	users := map[string]config.User{
		"alice": {APIKey: "alice-key", Databases: []string{"reports"}},
		"bob":   {APIKey: "bob-key", Databases: []string{"private"}},
	}
	h := newHandler(users, map[string]queryFunc{
		"reports": func(context.Context, string) (postgres.Result, error) {
			return postgres.Result{Columns: []string{}, Rows: [][]*string{}}, nil
		},
		"private": func(context.Context, string) (postgres.Result, error) {
			return postgres.Result{}, errors.New(queryErr)
		},
	}, slog.New(slog.NewJSONHandler(file, nil)))
	const reports = `{"name":"execute_sql","arguments":{"database":"reports","sql":"select 123"}}`
	const private = `{"name":"execute_sql","arguments":{"database":"private","sql":"select 123"}}`
	callMCP(t, h, "alice-key", "tools/call", reports)
	callMCP(t, h, "bob-key", "tools/call", private)
	callMCP(t, h, "alice-key", "tools/call", private)

	data, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"alice-key", "bob-key", "select 123"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Errorf("log contains %q", secret)
		}
	}
	want := []struct{ client, level, status, message string }{
		{"alice", "INFO", "success", ""},
		{"bob", "ERROR", "error", queryErr},
		{"alice", "ERROR", "error", "unknown or unauthorized database"},
	}
	for line := range bytes.Lines(data) {
		var record struct {
			Msg, Client, Level, Status, Error string
			Duration                          *float64 `json:"duration_ms"`
		}
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		if record.Msg != "execute_sql" {
			continue
		}
		if len(want) == 0 || record.Client != want[0].client || record.Level != want[0].level ||
			record.Status != want[0].status || record.Error != want[0].message ||
			record.Duration == nil || *record.Duration < 0 {
			t.Fatalf("unexpected query log: %s", line)
		}
		want = want[1:]
	}
	if len(want) != 0 {
		t.Errorf("missing query logs: %v", want)
	}
}

func TestConnectionReasonOnlyInLogs(t *testing.T) {
	var logs bytes.Buffer
	h := newHandler(map[string]config.User{
		"alice": {APIKey: "alice-key", Databases: []string{"reports"}},
	}, map[string]queryFunc{
		"reports": func(context.Context, string) (postgres.Result, error) {
			return postgres.Result{}, &postgres.ConnectionError{Reason: "connection refused"}
		},
	}, slog.New(slog.NewJSONHandler(&logs, nil)))
	response := callMCP(t, h, "alice-key", "tools/call", `{"name":"execute_sql","arguments":{"database":"reports","sql":"select 1"}}`)
	if !strings.Contains(response, "database connection failed") || strings.Contains(response, "connection refused") {
		t.Errorf("unexpected client response: %s", response)
	}
	for _, field := range []string{`"database":"reports"`, `"connection_reason":"connection refused"`, `"error":"database connection failed"`} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("missing %s in %s", field, logs.String())
		}
	}
}
