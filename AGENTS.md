# Repository Guidelines

## Project Structure

- `cmd/pg-mcp/main.go` handles startup, HTTP timeouts, and graceful shutdown.
- `internal/config` decodes and validates the YAML configuration.
- `internal/server` authenticates requests and exposes `list_databases` and `execute_sql` over Streamable HTTP at `/mcp`.
- `internal/postgres` runs read-only queries and enforces time, concurrency, row, and result size limits.

Keep tests beside the code they exercise. Update `config.example.yaml` and `README.md` together when changing configuration fields or defaults.

## Build and Development

Use Go 1.25 or newer. Run commands from the repository root.

- `go mod tidy` resolves dependencies and updates module checksums. Review changes to `go.mod` and `go.sum`.
- `go build ./cmd/pg-mcp` builds the local binary.
- `go run ./cmd/pg-mcp -config config.yaml` starts the server. Check liveness with `curl -fsS http://127.0.0.1:8080/healthz`.
- `docker build -t pg-mcp .` runs tests and builds the non-root image.

## Coding Style

Follow Google Go style. Run `gofmt -w cmd internal` for standard tab indentation and `go vet ./...` for static checks. Use lowercase package names, mixed-case Go identifiers such as `APIKey`, and snake_case YAML and JSON fields such as `api_key`.

## Testing

Use Go’s `testing` package and `net/http/httptest`. Name files `*_test.go` and functions by behavior, such as `TestQueryQueueTimeout`. Run `go test -race ./...` before submitting changes.

For PostgreSQL changes, set `PG_MCP_TEST_DSN` to a disposable database and run `go test -count=1 ./internal/postgres`. The integration test skips without that variable. Cover denied access, rejected writes, and result limits when changing those paths.

## Security and Configuration

Copy `config.example.yaml` to `config.yaml`. For local use, bind to `127.0.0.1:8080`. Generate each key with `openssl rand -hex 32`. Never commit credentials or log connection strings. Preserve both single-statement execution and PostgreSQL read-only transactions.

## Commits and Pull Requests

Use short, imperative commit subjects such as `Reject duplicate database grants`. Describe the behavior change, link relevant issues, and list checks run or skipped. Highlight changes to permissions, configuration, or tool responses.
