package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"pg-mcp/internal/config"
	"pg-mcp/internal/postgres"
)

// queryFunc must return errors safe to report to both clients and logs.
type queryFunc func(context.Context, string) (postgres.Result, error)

// New builds the HTTP handler from a validated configuration.
func New(cfg *config.Config) (http.Handler, error) {
	dbs := make(map[string]queryFunc)
	for name, settings := range cfg.Databases {
		db, err := postgres.New(settings.ConnectionString, cfg.Server)
		if err != nil {
			return nil, fmt.Errorf("database %q: %w", name, err)
		}
		dbs[name] = db.Query
	}
	return newHandler(cfg.Users, dbs, slog.Default()), nil
}

func newHandler(users map[string]config.User, dbs map[string]queryFunc, logger *slog.Logger) http.Handler {
	handlers := make(routes)
	for name, user := range users {
		allowed := make(map[string]queryFunc)
		for _, alias := range user.Databases {
			allowed[alias] = dbs[alias]
		}
		clientLogger := logger.With("client", name)
		srv := newMCP(allowed, clientLogger)
		handlers[sha256.Sum256([]byte(user.APIKey))] = mcp.NewStreamableHTTPHandler(
			func(*http.Request) *mcp.Server { return srv },
			&mcp.StreamableHTTPOptions{Stateless: true, Logger: clientLogger},
		)
	}
	return newMux(handlers)
}

type listResult struct {
	Databases []string `json:"databases"`
}

type queryInput struct {
	Database string `json:"database" jsonschema:"Database alias from list_databases"`
	SQL      string `json:"sql" jsonschema:"One read-only PostgreSQL query"`
}

func newMCP(dbs map[string]queryFunc, logger *slog.Logger) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "pg-mcp", Version: "1.0.0"}, &mcp.ServerOptions{
		Logger: logger,
	})
	names := slices.Sorted(maps.Keys(dbs))
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_databases",
		Description: "List the PostgreSQL database aliases available to this API key.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, listResult, error) {
		return nil, listResult{Databases: names}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "execute_sql",
		Description: "Run one read-only query on a database alias. Returns columns and rows in order, with text or null values. Check truncated and use LIMIT for large results.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in queryInput) (*mcp.CallToolResult, postgres.Result, error) {
		start := time.Now()
		var result postgres.Result
		var err error
		if query, ok := dbs[in.Database]; ok {
			result, err = query(ctx, in.SQL)
		} else {
			err = errors.New("unknown or unauthorized database")
		}
		durationMS := float64(time.Since(start)) / float64(time.Millisecond)
		if err != nil {
			log := logger
			var connErr *postgres.ConnectionError
			if errors.As(err, &connErr) {
				log = log.With("database", in.Database, "connection_reason", connErr.Reason)
			}
			log.ErrorContext(ctx, "execute_sql", "duration_ms", durationMS, "status", "error", "error", err)
		} else {
			logger.InfoContext(ctx, "execute_sql", "duration_ms", durationMS, "status", "success")
		}
		return nil, result, err
	})
	return srv
}
