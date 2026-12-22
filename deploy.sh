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

# Only ship the binary and public deployment files. Credentials stay on the host.
remote=$(cat <<'REMOTE'
set -eu
exec 9<.
flock -n 9 || { echo "Another deployment is in progress." >&2; exit 1; }

[ -f config.yaml ] || { echo "Create $PWD/config.yaml with your database and API keys first." >&2; exit 1; }
command -v curl >/dev/null || { echo "Install curl on the Docker host." >&2; exit 1; }

upload=$(mktemp -d ./.pg-mcp-upload.XXXXXXXX)
stage=
rollback=false
was_running=false
created=false
container=
cleanup() {
    if [ "$rollback" = true ]; then
        echo "Deployment failed. Restoring the previous state." >&2
        if [ -n "$container" ]; then
            docker stop "$container" >/dev/null || true
            if [ "$created" = true ]; then
                docker rm "$container" >/dev/null
            fi
        fi
        if [ -f "$stage/previous" ]; then
            if [ ! "$stage/previous" -ef "$binary" ]; then
                mv "$stage/previous" "$binary"
            fi
        else
            rm -f "$binary"
        fi
        if [ "$was_running" = true ]; then
            docker start "$container"
        fi
    fi
    if [ -n "$stage" ]; then
        rm -f "$stage/update" "$stage/previous"
        rmdir "$stage"
    fi
    rm -f "$upload/pg-mcp-linux" "$upload/compose.yaml"
    rmdir "$upload"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

tar -xf - -C "$upload" pg-mcp-linux compose.yaml
exec </dev/null
printf '%s  %s\n' "$checksum" "$upload/pg-mcp-linux" | sha256sum -c -
if [ ! -e compose.yaml ]; then
    ln "$upload/compose.yaml" compose.yaml
fi

# Match the actual directory even when SSH and Compose used different symlinks.
ids=$(docker ps -aq --filter label=com.docker.compose.service=pg-mcp \
    --filter label=com.docker.compose.oneoff=False)
for id in $ids; do
    workdir=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$id")
    [ "$workdir" -ef . ] || continue
    [ -z "$container" ] || { echo "Multiple pg-mcp containers in $PWD." >&2; exit 1; }
    container=$id
done

if [ -n "$container" ]; then
    network=$(docker inspect -f '{{.HostConfig.NetworkMode}}' "$container")
    if [ "$network" != host ]; then
        echo "Migrate pg-mcp to host networking before deploying." >&2
        exit 1
    fi
    binary=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/pg-mcp"}}{{.Source}}{{end}}{{end}}' "$container")
    was_running=$(docker inspect -f '{{.State.Running}}' "$container")
else
    existing=$(docker compose ps -aq pg-mcp)
    if [ -n "$existing" ]; then
        echo "Compose found pg-mcp outside $PWD. Check the directory and COMPOSE_PROJECT_NAME." >&2
        exit 1
    fi
    # Compose resolves .env and relative bind paths before the first container exists.
    command -v python3 >/dev/null || { echo "Install Python 3 on the Docker host for the first deployment." >&2; exit 1; }
    binary=$(docker compose config --format json | python3 -c '
import json, sys
service = json.load(sys.stdin)["services"]["pg-mcp"]
if service.get("network_mode") != "host":
    sys.exit("Install the host-network compose.yaml before deploying.")
paths = [v["source"] for v in service["volumes"] if v["type"] == "bind" and v["target"] == "/pg-mcp"]
if len(paths) != 1:
    sys.exit("Expected one binary bind mount at /pg-mcp.")
print(paths[0])')
fi
if [ -z "$binary" ] || [ -L "$binary" ] || { [ -e "$binary" ] && [ ! -f "$binary" ]; }; then
    echo "Expected a regular file mounted at /pg-mcp." >&2
    exit 1
fi

stage=$(mktemp -d "$binary.update.XXXXXXXX")
mv "$upload/pg-mcp-linux" "$stage/update"
chmod 755 "$stage/update"
if [ -f "$binary" ]; then
    ln "$binary" "$stage/previous"
fi

rollback=true
if [ "$was_running" = true ]; then
    docker stop "$container"
fi
if curl -q -fs --noproxy '*' --max-time 2 http://127.0.0.1:9000/healthz >/dev/null; then
    echo "Another service is already responding on 127.0.0.1:9000." >&2
    exit 1
fi
mv "$stage/update" "$binary"
if [ -z "$container" ]; then
    docker compose create --no-recreate pg-mcp
    container=$(docker compose ps -aq pg-mcp)
    created=true
fi
docker start "$container"
for attempt in 1 2 3 4 5 6 7 8 9 10; do
    if curl -q -fs --noproxy '*' --max-time 2 http://127.0.0.1:9000/healthz | grep -qx ok; then
        rollback=false
        echo "pg-mcp is healthy."
        exit 0
    fi
    sleep 1
done
echo "pg-mcp failed its health check at 127.0.0.1:9000." >&2
exit 1
REMOTE
)
echo "Uploading pg-mcp to $host..."
# USTAR omits macOS extended attributes that GNU tar warns about.
COPYFILE_DISABLE=1 tar --format=ustar -cf - compose.yaml -C bin pg-mcp-linux |
ssh -T -- "$host" "cd '$dir' || exit 1
checksum=${checksum%% *}
$remote"
