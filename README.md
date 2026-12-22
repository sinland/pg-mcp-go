# pg-mcp

A Go MCP server for read-only PostgreSQL queries over Streamable HTTP. Each API key has its own list of permitted database aliases.

The server writes application logs, HTTP server errors, and MCP diagnostics to stderr as one JSON object per line using Go's standard `slog` JSON handler.

Each `execute_sql` call that reaches the tool handler logs the configured username as `client`, elapsed time as `duration_ms`, and `status` as `success` or `error`. Timing includes waiting for a query slot, connecting, and reading results. Denied database access counts as an error. Query logs omit SQL text, API keys, results, and error details.

## Configure

Copy `config.example.yaml` to `config.yaml`. Replace the connection strings with PostgreSQL URLs or libpq-style keyword/value strings. Generate a separate key for each user with `openssl rand -hex 32`. The example keys intentionally fail validation. Remove any unused databases and users.

- Each user needs a unique `api_key` of at least 32 visible ASCII characters and a nonempty `databases` list.
- The optional `server` section defaults to `127.0.0.1:8080`, a 15s timeout, 500 rows, and 8 concurrent queries per database. The example listens on all container interfaces for Docker.
- Keep the YAML file private. The server reads it once on startup. Restart after rotating a key or changing a connection string.

Use a dedicated PostgreSQL login for each connection with only the required schema and table access. Check inherited grants, public privileges, and access to functions or extensions with external side effects. PostgreSQL [read-only transactions](https://www.postgresql.org/docs/current/sql-set-transaction.html) restrict writes but cannot make arbitrary user-defined functions safe. All users granted an alias share its database privileges. Prefer `sslmode=verify-full` for remote databases and mount the CA file if your DSN specifies `sslrootcert`.

## Docker

Prepare [`config.yaml`](#configure) in the repository root. Set `server.listen` to `"0.0.0.0:8080"` and use database hostnames reachable from the container.

### Docker Compose with HTTP on 9080 and HTTPS on 9443

Place a statically linked Linux executable for your Docker engine's architecture at `./pg-mcp`, beside `compose.yaml`, `Caddyfile`, and `config.yaml`. Compose mounts the binary and config read-only and skips compilation. To use a different binary path, set `PG_MCP_BINARY` in `.env`.

Use a public IP address you control. No domain or DNS record is required. Allow inbound TCP **9443** for HTTPS and optionally UDP **9443** for HTTP/3. Caddy proxies requests to `http://pg-mcp:8080` on the Compose network. Compose leaves host ports 80 and 443 free.

Local clients can use `http://127.0.0.1:9080/mcp` without an HTTPS redirect. Plain HTTP carries bearer tokens, queries, and results unencrypted. Keep the default loopback binding or set `HTTP_BIND_IP` in `.env` to a trusted VPN interface address. Use HTTPS for public access.

#### Route certificate validation

[Let's Encrypt HTTP-01 validation](https://letsencrypt.org/docs/challenge-types/#http-01-challenge) requires public TCP port 80 for issuance and renewal. **If upgrading, move the validation upstream from `127.0.0.1:9080` to `127.0.0.1:9081`** and update any explicit `ACME_HTTP_BIND` that uses port 9080.

- **Existing web server on port 80.** Forward only `/.well-known/acme-challenge/` for the public IP to `http://127.0.0.1:9081`. Preserve the original Host header and request path. Exclude this path from redirects and authentication. Leave other sites and port 443 unchanged.
- **Free port 80.** Set `ACME_HTTP_BIND=0.0.0.0:80` in `.env` to let Caddy handle validation and HTTP redirects directly on IPv4.

For example, add this location to the host Nginx server block that handles HTTP requests for the IP. If Nginx runs in another container, connect it to the same Docker network and use `http://caddy:80` as the upstream.

```nginx
location ^~ /.well-known/acme-challenge/ {
    proxy_set_header Host $http_host;
    proxy_pass http://127.0.0.1:9081;
}
```

Keep the route active for automatic renewal. If you cannot route public port 80 to Caddy, this configuration cannot obtain a public IP certificate on port 9443 alone.

#### Start the services

Replace `203.0.113.10` with your server's public IP. These commands assume your current user owns `config.yaml` and run pg-mcp with that user's UID and GID.

```sh
export PUBLIC_IP=203.0.113.10
export PG_MCP_USER="$(id -u):$(id -g)"
chmod +x ./pg-mcp
chmod 600 config.yaml
docker compose up -d
curl -fsS http://127.0.0.1:9080/healthz
docker compose logs caddy
```

Save `PUBLIC_IP` and the numeric `PG_MCP_USER` value in `.env` to reuse them across shells. The default UID and GID are both 65532. If you previously set `CADDY_DOMAIN`, remove it from your shell and `.env` to use the IP. An explicit `CADDY_DOMAIN` overrides `PUBLIC_IP` for deployments using a public hostname.

Caddy requests a [short-lived IP certificate from Let's Encrypt](https://letsencrypt.org/2026/01/15/6day-and-ip-general-availability) and renews it automatically. Preserve the `caddy_data` volume across restarts. Once issuance succeeds, check for `ok` and [connect your MCP client](#connect-an-mcp-client) to `https://203.0.113.10:9443/mcp` using your actual IP.

```sh
curl -fsS "https://${PUBLIC_IP}:9443/healthz"
```

For IPv6, set `PUBLIC_IP` to the bare address and use brackets in URLs, for example `https://[2001:db8::1]:9443/mcp`. Stop both services with `docker compose down`. For localhost or private IPs, use the standalone setup below.

#### Update a running deployment over SSH

Run this from the repository root with your SSH destination and the absolute path to the server's Compose directory.

```sh
./deploy.sh deploy@203.0.113.10 /opt/pg-mcp
```

The script detects the Docker host's architecture (amd64 or arm64), runs `make linux-build`, and verifies the uploaded binary's SHA-256 checksum before stopping `pg-mcp`. It replaces the mounted binary, including a custom `PG_MCP_BINARY`, and starts the service. Caddy stays up, and the server's configuration files are left untouched. If startup fails or `/healthz` fails ten checks from the Caddy container, the script restores the previous binary, restarts `pg-mcp`, and exits with an error.

Both machines need `sha256sum`. The SSH user needs access to Docker Compose, `flock`, and permission to replace the binary. Save the Compose settings in the server's `.env` so they are available over SSH.

### Standalone Docker over HTTP

Both standalone options below mount the config read-only, run as your UID/GID, and publish port 8080 only on the host's loopback interface.

#### Build and run the Docker image

The Dockerfile compiles pg-mcp and sets the default command to `/pg-mcp -config /etc/pg-mcp/config.yaml`. The build context excludes runtime configuration.

```sh
chmod 600 config.yaml
docker build -t pg-mcp .
docker run --rm --name pg-mcp --read-only --cap-drop=ALL \
  --user "$(id -u):$(id -g)" \
  --mount "type=bind,src=$PWD/config.yaml,dst=/etc/pg-mcp/config.yaml,readonly" \
  -p 127.0.0.1:8080:8080 pg-mcp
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
  -p 127.0.0.1:8080:8080 \
  --entrypoint /pg-mcp gcr.io/distroless/static-debian12:nonroot \
  -config /etc/pg-mcp/config.yaml
```

#### Check the running container

From another terminal, run `curl -fsS http://127.0.0.1:8080/healthz`. Expect `ok`, then [connect an MCP client](#connect-an-mcp-client). Stop the container with `docker stop pg-mcp`.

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

## Connect an MCP client

Start pg-mcp with `make run` or [Docker](#docker). The examples use the local [Streamable HTTP](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports) endpoint `http://127.0.0.1:8080/mcp`. For a remote server, substitute its HTTPS URL, including `/mcp`.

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
