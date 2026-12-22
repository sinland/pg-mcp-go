#!/bin/sh
set -eu

if [ "$#" -ne 2 ] || [ -z "$1" ] || [ -z "$2" ]; then
    echo "Usage: $0 [user@]host /path/to/compose-directory" >&2
    exit 2
fi
host=$1
dir=$2
case "$dir" in
    *"'"*) echo "Single quotes in the deployment directory are unsupported." >&2; exit 2 ;;
    /*) ;;
    *) echo "Use an absolute deployment directory." >&2; exit 2 ;;
esac

cd "$(dirname "$0")"
arch=$(ssh -n -- "$host" "docker version --format '{{.Server.Arch}}'")
case "$arch" in
    amd64|arm64) ;;
    *) echo "Unsupported Docker architecture: $arch" >&2; exit 1 ;;
esac
make linux-build LINUX_ARCH="$arch"
binary=./bin/pg-mcp-linux
checksum=$(sha256sum "$binary")

# Send the binary on stdin so the server can stage it beside the mounted file.
remote=$(cat <<'REMOTE'
set -eu
exec 3<&0 </dev/null
exec 9<.
flock -n 9 || { echo "Another deployment is in progress." >&2; exit 1; }

[ -f compose.yaml ] || { echo "Missing compose.yaml in $PWD." >&2; exit 1; }
container=$(docker compose ps -q pg-mcp)
[ -n "$container" ] || { echo "pg-mcp is not running." >&2; exit 1; }
binary=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/pg-mcp"}}{{.Source}}{{end}}{{end}}' "$container")
if [ ! -f "$binary" ] || [ -L "$binary" ]; then
    echo "Expected a regular file mounted at /pg-mcp." >&2
    exit 1
fi

stage=$(mktemp -d "$binary.update.XXXXXXXX")
rollback=false
cleanup() {
    if [ "$rollback" = true ]; then
        echo "Deployment failed. Restoring the previous binary." >&2
        if [ ! "$stage/previous" -ef "$binary" ]; then
            mv "$stage/previous" "$binary"
        fi
        docker compose restart pg-mcp
    fi
    rm -f "$stage/update" "$stage/previous"
    rmdir "$stage"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

cat <&3 > "$stage/update"
printf '%s  %s\n' "$checksum" "$stage/update" | sha256sum -c -
chmod 755 "$stage/update"
ln "$binary" "$stage/previous"

rollback=true
docker compose stop pg-mcp
mv "$stage/update" "$binary"
docker compose start pg-mcp
for attempt in 1 2 3 4 5 6 7 8 9 10; do
    if docker compose exec -T caddy wget -q -T 2 -O - http://pg-mcp:8080/healthz | grep -qx ok; then
        rollback=false
        echo "pg-mcp is healthy."
        exit 0
    fi
    sleep 1
done
exit 1
REMOTE
)
echo "Uploading pg-mcp to $host..."
ssh -T -- "$host" "cd '$dir' || exit 1
checksum=${checksum%% *}
$remote" < "$binary"
