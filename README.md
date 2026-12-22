# pg-mcp

A Go MCP server for read-only PostgreSQL queries over Streamable HTTP. Each API key has its own list of permitted database aliases.

The server writes application logs, HTTP server errors, and MCP diagnostics to stderr as one JSON object per line using Go's standard `slog` JSON handler.

Each `execute_sql` call that reaches the tool handler logs the configured username as `client`, elapsed time as `duration_ms`, and `status` as `success` or `error`. Timing includes waiting for a query slot, connecting, and reading results. Failed calls, including denied database access, also log the sanitized message returned to the client in the `error` field. Query logs omit SQL text, API keys, results, connection strings, and raw PostgreSQL error details.

Connection failures include the configured alias as `database` and a sanitized `connection_reason` in the server log. The MCP client still receives `database connection failed`.

## Configure

Copy `config.example.yaml` to `config.yaml`. Replace the connection strings with PostgreSQL URLs or libpq-style keyword/value strings. Generate a separate key for each user with `openssl rand -hex 32`. The example keys intentionally fail validation. Remove any unused databases and users.

- Each user needs a unique `api_key` of at least 32 visible ASCII characters and a nonempty `databases` list.
- The optional `server` section defaults to `127.0.0.1:8080`, a 15s timeout, 500 rows, and 8 concurrent queries per database. The example uses `127.0.0.1:9000` for Docker. The `-listen` command-line flag overrides `server.listen`.
- Keep the YAML file private. The server reads it once on startup. Restart after rotating a key or changing a connection string.

Use a dedicated PostgreSQL login for each connection with only the required schema and table access. Check inherited grants, public privileges, and access to functions or extensions with external side effects. PostgreSQL [read-only transactions](https://www.postgresql.org/docs/current/sql-set-transaction.html) restrict writes but cannot make arbitrary user-defined functions safe. All users granted an alias share its database privileges. Prefer `sslmode=verify-full` for remote databases and mount the CA file if your DSN specifies `sslrootcert`.

## Docker

The Linux deployment uses [host networking](https://docs.docker.com/engine/network/drivers/host/). The pg-mcp container shares the host's network namespace and can reach its loopback services. Use this setup on a trusted host. Docker port publishing and service-name DNS are unnecessary.

Prepare [`config.yaml`](#configure) with the database connection strings and API keys. For PostgreSQL on the Docker host, use `127.0.0.1` in the connection strings for both deployment options.

| PostgreSQL deployment | Port to use in the connection string |
| --- | --- |
| Native PostgreSQL listening on `127.0.0.1:5432` | `5432` |
| Container published with `127.0.0.1:5432:5432` | `5432` |
| Second container published with `127.0.0.1:5433:5432` | `5433` |

Keep the database bound to loopback. With `sslmode=verify-full`, the server certificate must cover the address or hostname in the connection string.

### Docker Compose with HTTP on all interfaces

Place a statically linked Linux executable for your Docker engine's architecture at `./pg-mcp`, beside `compose.yaml` and `config.yaml`. Compose mounts the binary and config read-only and skips compilation. To use a different binary path, set `PG_MCP_BINARY` in `.env`.

Compose runs a single pg-mcp service. It overrides `server.listen` with `-listen 0.0.0.0:9000` to accept connections on all host interfaces. Remote clients use `http://<host>:9000/mcp` with the Docker host's reachable IP address or DNS name.

Plain HTTP leaves API keys, queries, and results unencrypted in transit. Restrict inbound TCP port 9000 to trusted networks. Use a VPN or HTTPS proxy for traffic over untrusted networks.

#### Start the service

For a first deployment from your development machine, see [Deploy over SSH](#deploy-over-ssh). To start directly on the Docker host, use the commands below.

These commands assume your current user owns `config.yaml` and run pg-mcp with that user's UID and GID.

```sh
export PG_MCP_USER="$(id -u):$(id -g)"
chmod +x ./pg-mcp
chmod 600 config.yaml
docker compose up -d
curl -fsS http://127.0.0.1:9000/healthz
docker compose logs pg-mcp
```

Save the numeric `PG_MCP_USER` value in `.env` to reuse it across shells. The default UID and GID are both 65532. Stop the service with `docker compose down`.

To upgrade an existing host-network deployment, replace `compose.yaml` on the host and run `docker compose up -d --remove-orphans` in the same Compose project. This applies the new listener and removes the old proxy container. Switch clients from port 9080 to port 9000.

#### Migrate an existing bridge deployment

1. Build the new binary with `make linux-build LINUX_ARCH=amd64` (or `arm64` for an ARM server). Stage it on the server alongside the current binary under a different filename. The previous binary does not support `-listen`.
2. Update `config.yaml` to use `127.0.0.1` and each database's host port. Keep the existing API keys, permissions, and Compose project name. Remove any `COMPOSE_FILE` entry for `compose.postgres.yaml`, `PG_MCP_DB_NETWORK`, `HTTP_BIND_IP`, and `ACME_HTTP_BIND`.
3. Replace `compose.yaml`, then move the staged binary into place at `./pg-mcp` or the configured `PG_MCP_BINARY` path. Run `docker compose up -d --force-recreate --remove-orphans` once with the original user settings.
4. Check `curl -fsS http://127.0.0.1:9000/healthz`, then run `SELECT 1` through `execute_sql` on each database. The health endpoint does not connect to PostgreSQL.

#### Deploy over SSH

The same command handles a first installation, a stopped service, and a running service. Prepare the deployment directory on the Docker host with a valid `config.yaml`. Keep credentials on the server. If the file is private to your non-root SSH user, set `PG_MCP_USER` in the server's `.env` to that user's numeric UID and GID, for example `PG_MCP_USER=1000:1000`. Otherwise the container defaults to `65532:65532`.

From the repository root, supply the SSH destination and absolute path to the deployment directory.

```sh
./deploy.sh deploy@203.0.113.10 /opt/pg_mcp
```

The script builds for the Docker host's architecture (amd64 or arm64), uploads the binary and `compose.yaml`, and verifies the binary's SHA-256 checksum. It installs `compose.yaml` only if missing and never uploads `config.yaml` or `.env`.

On a fresh host, the script reads the binary path from the resolved Compose configuration, installs the executable, and starts pg-mcp. For an existing container, it replaces the mounted binary and starts or restarts pg-mcp.

If startup fails or `http://127.0.0.1:9000/healthz` fails ten checks, the script restores the previous binary and running state. On a failed first start it removes the new pg-mcp container and binary so you can correct the configuration and retry.

Both machines need `tar` and `sha256sum`. The SSH user needs Docker and Compose access, `curl`, `flock`, and write access to the deployment and binary directories. The first deployment also uses Python 3 on the Docker host to read the resolved Compose JSON.

### Standalone Docker over HTTP

Both Linux options below use host networking, mount the config read-only, and run as your UID/GID. They serve plain HTTP only on the host loopback address.

#### Build and run the Docker image

The Dockerfile compiles pg-mcp and sets the default command to `/pg-mcp -config /etc/pg-mcp/config.yaml`. The build context excludes runtime configuration.

```sh
chmod 600 config.yaml
docker build -t pg-mcp .
docker run --rm --name pg-mcp --read-only --cap-drop=ALL \
  --user "$(id -u):$(id -g)" \
  --mount "type=bind,src=$PWD/config.yaml,dst=/etc/pg-mcp/config.yaml,readonly" \
  --network host pg-mcp -config /etc/pg-mcp/config.yaml -listen 127.0.0.1:9000
```

The image defaults to UID/GID 65532. You can omit `--user` if that user can read the mounted config.

#### Run a prebuilt pg-mcp binary in Docker

If you already have a statically linked Linux binary for your Docker engine's architecture, place it at `./bin/pg-mcp-linux` and skip the build step. Otherwise, build one from the repository root.

```sh
make linux-build
```

The target builds for Linux amd64 by default. To match your Docker engine's architecture, run `make linux-build LINUX_ARCH="$(docker version --format '{{.Server.Arch}}')"`.

Mount the binary and config directly into a runtime container. This skips `docker build`.

```sh
chmod +x ./bin/pg-mcp-linux
chmod 600 config.yaml
docker run --rm --name pg-mcp --read-only --cap-drop=ALL \
  --user "$(id -u):$(id -g)" \
  --mount "type=bind,src=$PWD/bin/pg-mcp-linux,dst=/pg-mcp,readonly" \
  --mount "type=bind,src=$PWD/config.yaml,dst=/etc/pg-mcp/config.yaml,readonly" \
  --network host \
  --entrypoint /pg-mcp gcr.io/distroless/static-debian12:nonroot \
  -config /etc/pg-mcp/config.yaml -listen 127.0.0.1:9000
```

#### Check the running container

From another terminal, run `curl -fsS http://127.0.0.1:9000/healthz`. Expect `ok`, then [connect an MCP client](#connect-an-mcp-client). Stop the container with `docker stop pg-mcp`.

For remote clients, terminate HTTPS at a reverse proxy, forward `Authorization`, and disable response buffering for SSE. The server itself serves plain HTTP.

## Local development

Use Go 1.25 or newer. Set `server.listen` to `127.0.0.1:8080` for local use.

Run `make build` to compile the native binary at `./bin/pg-mcp`.

```sh
go mod tidy
go test ./...
go run ./cmd/pg-mcp -config config.yaml
```

Set `PG_MCP_TEST_DSN` to a disposable PostgreSQL database connection string and run `go test -count=1 ./internal/postgres` for the optional integration test. It checks read-only mode, rejection of multiple statements and a data-modifying CTE, empty results, NULLs, and row truncation.

### Continuous integration

Pull requests and pushes to `main` run formatting and module checks, Go vet, golangci-lint, actionlint, and race tests with coverage on Go 1.25, 1.26, and the latest stable release. CI runs the integration test against disposable PostgreSQL 16, 17, and 18 services. It also builds Linux amd64 and arm64 binaries, validates Compose, and checks the Docker image's `/healthz` endpoint using temporary keys.

Run the core checks locally before opening a pull request.

```sh
gofmt -l cmd internal
go mod tidy -diff
go mod verify
go vet ./...
make test
docker compose config --quiet
```

The Go security workflow runs `govulncheck` on pull requests, pushes to `main`, and weekly. Dependency review fails a pull request if it introduces a dependency with a known high or critical vulnerability. Dependabot checks for Go module, Docker image, and GitHub Actions updates weekly.

## Connect an MCP client

Start pg-mcp with `make run` or [Docker](#docker). The examples use the local [Streamable HTTP](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports) endpoint `http://127.0.0.1:8080/mcp`. On the Docker host, use `http://127.0.0.1:9000/mcp`. From another machine, connect to the Compose service at `http://<host>:9000/mcp`.

In the terminal where you'll launch the client, enter your user's `api_key` from `config.yaml` at the prompt. This Bash or Zsh command keeps the key out of shell history. Repeat it in each new shell.

```sh
printf 'pg-mcp API key: ' && read -rs PG_MCP_KEY && export PG_MCP_KEY && echo
```

Run the setup for your client once. Keep the single quotes as shown so the client reads the key from the environment at startup.

### Claude Code

From your project root, add pg-mcp to [Claude Code's project configuration](https://code.claude.com/docs/en/mcp) (`.mcp.json`).

```sh
claude mcp add --scope project --transport http pg-mcp http://127.0.0.1:8080/mcp \
  --header 'Authorization: Bearer ${PG_MCP_KEY}'
```

Start `claude`, approve the project server when prompted, and run `/mcp` to check its status.

### Codex

Register the server in your [Codex configuration](https://developers.openai.com/codex/mcp/) (`~/.codex/config.toml`). Codex adds the `Bearer` prefix automatically.

```sh
codex mcp add pg-mcp --url http://127.0.0.1:8080/mcp \
  --bearer-token-env-var PG_MCP_KEY
```

Start `codex` and run `/mcp` to check that pg-mcp is connected.

### OpenCode

From your project root, add pg-mcp as a [remote MCP server](https://opencode.ai/docs/mcp-servers/#remote) and check its status.

```sh
opencode mcp add pg-mcp --url http://127.0.0.1:8080/mcp \
  --header 'Authorization=Bearer {env:PG_MCP_KEY}'
opencode mcp list
```

### Verify the connection

Try this prompt in your client.

> Use pg-mcp to call `list_databases` and show my database aliases.

You should see only the aliases granted to your key. This checks authentication without opening a PostgreSQL connection. To test a database, ask the client to run `SELECT 1` with `execute_sql` on one of those aliases.

If you get `401 Unauthorized`, check that `PG_MCP_KEY` contains the raw API key and restart the client from the same shell. Each request must send `Authorization: Bearer <api_key>`. The server rejects requests with an `Origin` header. The unauthenticated `GET /healthz` endpoint checks only that the server is running.

## Tools

| Tool | Arguments | Result |
| --- | --- | --- |
| `list_databases` | `{}` | Sorted database aliases available to the caller |
| `execute_sql` | `{"database":"reports","sql":"SELECT current_database(), now()"}` | Ordered `columns`, positional `rows`, and a `truncated` flag |

Each query runs on a fresh connection in a read-only transaction. PostgreSQL parses exactly one statement using the extended query protocol. Start with SELECT, WITH, TABLE, VALUES, SHOW, or EXPLAIN. The timeout includes waiting for a query slot and connecting. Results use PostgreSQL text values and JSON null for SQL NULL. This preserves numeric precision and duplicate column names. A 1 MiB budget applies to result data before JSON escaping. Use a narrower projection or a smaller LIMIT if a result exceeds the budget.

### Test tool discovery with curl

The transport is stateless and supports SSE responses to POST requests. With `PG_MCP_KEY` set, run the following to list the tools directly.

```sh
curl -fsS -N http://127.0.0.1:8080/mcp \
  -H "Authorization: Bearer $PG_MCP_KEY" \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -H 'MCP-Protocol-Version: 2025-06-18' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'
```
