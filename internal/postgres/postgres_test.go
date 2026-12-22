package postgres

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"pg-mcp/internal/config"
)

func TestQueryError(t *testing.T) {
	for _, err := range []error{
		&pgconn.PgError{Code: "42501", Message: "secret"},
		errors.New("secret"),
	} {
		if strings.Contains(queryError(t.Context(), err).Error(), "secret") {
			t.Error("database detail leaked")
		}
	}
}

func TestQueryQueueTimeout(t *testing.T) {
	db := &Database{timeout: time.Millisecond, slots: make(chan struct{}, 1)}
	db.slots <- struct{}{}
	_, err := db.Query(t.Context(), "SELECT 1")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want deadline exceeded", err)
	}
}

func TestPostgreSQL(t *testing.T) {
	dsn := os.Getenv("PG_MCP_TEST_DSN")
	if dsn == "" {
		t.Skip("set PG_MCP_TEST_DSN to run integration tests against PostgreSQL")
	}
	db, err := New(dsn, config.Server{QueryTimeout: 5 * time.Second, MaxRows: 2, MaxConcurrentQueries: 1})
	if err != nil {
		t.Fatal(err)
	}
	result, err := db.Query(t.Context(), "SELECT current_setting('transaction_read_only'), NULL, ';' FROM generate_series(1,3)")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Truncated || len(result.Rows) != 2 || len(result.Columns) != 3 || *result.Rows[0][0] != "on" || result.Rows[0][1] != nil {
		t.Errorf("unexpected result %+v", result)
	}
	empty, err := db.Query(t.Context(), "SELECT 1 AS col WHERE false")
	if err != nil || len(empty.Columns) != 1 || empty.Columns[0] != "col" || len(empty.Rows) != 0 || empty.Truncated {
		t.Errorf("empty query: got %+v, %v", empty, err)
	}
	for _, sql := range []string{
		"SELECT 1; COMMIT; SELECT 2",
		"WITH d AS (DELETE FROM pg_catalog.pg_class WHERE false RETURNING oid) SELECT * FROM d",
	} {
		if _, err := db.Query(t.Context(), sql); err == nil {
			t.Errorf("accepted %q", sql)
		}
	}
}
