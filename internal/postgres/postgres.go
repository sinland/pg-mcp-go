// Package postgres runs bounded, read-only queries against named databases.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"pg-mcp/internal/config"
)

// Database shares a concurrency limit across all users of one alias.
type Database struct {
	conn    *pgconn.Config
	timeout time.Duration
	maxRows int
	slots   chan struct{}
}

// New parses dsn without opening a network connection.
func New(dsn string, settings config.Server) (*Database, error) {
	conn, err := pgconn.ParseConfig(dsn)
	if err != nil {
		// Parse errors can include the entire connection string.
		return nil, errors.New("invalid PostgreSQL connection string or connection settings")
	}
	conn.RuntimeParams["default_transaction_read_only"] = "on"
	conn.RuntimeParams["statement_timeout"] = strconv.FormatInt(settings.QueryTimeout.Milliseconds(), 10)
	conn.RuntimeParams["client_encoding"] = "UTF8"
	conn.MaxProtocolMessageBodyLen = maxResultBytes
	return &Database{
		conn:    conn,
		timeout: settings.QueryTimeout,
		maxRows: settings.MaxRows,
		slots:   make(chan struct{}, settings.MaxConcurrentQueries),
	}, nil
}

// Query executes one read-only statement within the configured time and size limits.
func (db *Database) Query(ctx context.Context, sql string) (Result, error) {
	if !isQuery(sql) {
		return Result{}, errors.New("expected a single SELECT, WITH, TABLE, VALUES, SHOW or EXPLAIN query")
	}
	ctx, cancel := context.WithTimeout(ctx, db.timeout)
	defer cancel()
	select {
	case db.slots <- struct{}{}:
		defer func() { <-db.slots }()
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}

	// Never reuse a session across calls. Ending the connection also rolls
	// back the transaction on every exit path, even with unread rows.
	conn, err := pgconn.ConnectConfig(ctx, db.conn)
	if err != nil {
		return Result{}, &ConnectionError{Reason: connectionReason(err)}
	}
	defer func() { _ = conn.Close(ctx) }()
	if err := conn.Exec(ctx, "BEGIN READ ONLY").Close(); err != nil {
		return Result{}, errors.New("could not start a read-only transaction")
	}

	// The extended protocol's Parse message accepts only one statement.
	// Keep using ExecParams even with zero parameters. Never concatenate SQL.
	rows := conn.ExecParams(ctx, sql, nil, nil, nil, nil)
	result := Result{Columns: []string{}, Rows: [][]*string{}}
	remaining := maxResultBytes
	for _, field := range rows.FieldDescriptions() {
		result.Columns = append(result.Columns, field.Name)
		remaining -= len(field.Name) + 3
	}
	for rows.NextRow() {
		if len(result.Rows) == db.maxRows {
			result.Truncated = true
			return result, nil
		}
		if err := result.appendRow(rows.Values(), &remaining); err != nil {
			return Result{}, err
		}
	}
	if _, err := rows.Close(); err != nil {
		return Result{}, queryError(ctx, err)
	}
	return result, nil
}

func queryError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// Do not expose server error details, SQL text or connection parameters.
		switch pgErr.Code {
		case "25006":
			return errors.New("statement rejected by read-only transaction")
		case "57014":
			return errors.New("query canceled or timed out")
		default:
			return fmt.Errorf("PostgreSQL rejected query (SQLSTATE %s)", pgErr.Code)
		}
	}
	return errors.New("query failed or PostgreSQL response too large")
}
