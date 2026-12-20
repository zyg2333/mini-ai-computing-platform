#!/usr/bin/env bash
set -euo pipefail

image=${1:?expected image}
version=${2:?expected Git version}
index=${3:?expected local index.html}
if [[ ! -f $index ]]; then
    echo "Missing $index. Run make deps and npm --prefix web run build first." >&2
    exit 1
fi

image_id=$(docker image inspect --format '{{.Id}}' "$image")
tmp=$(mktemp -d "${TMPDIR:-/tmp}/mini-ai-smoke.XXXXXXXXXX")
label="mini-ai.smoke=${tmp##*/}"
volume=
container=
cleanup() {
    local status=$?
    trap '' INT TERM HUP
    # Docker may have created a resource before the interrupted client printed its ID.
    if [[ -z $container ]]; then
        container=$(docker ps -aq --no-trunc --filter "label=$label") || status=1
    fi
    if [[ -z $volume ]]; then
        volume=$(docker volume ls -q --filter "label=$label") || status=1
    fi
    if [[ -n $container ]]; then
        docker logs "$container" >>"$tmp/containers.log" 2>&1 || status=1
        docker rm -fv "$container" >/dev/null || status=1
    fi
    if [[ -n $volume ]]; then
        docker volume rm "$volume" >/dev/null || status=1
    fi
    if (( status != 0 )) && [[ -f $tmp/containers.log ]]; then
        cat "$tmp/containers.log" >&2
    fi
    rm -rf "$tmp"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP

assert_http() {
    local expected=$1 path=$2 status
    shift 2
    status=$(curl -q --noproxy '*' --max-time 5 -sS -o "$tmp/body" \
        -w '%{http_code}' "$@" "http://$addr$path") || return 1
    echo "$path -> $status"
    [[ $status == "$expected" ]]
}

assert_field() {
    node -e '
        const [key, expected] = process.argv.slice(1);
        const actual = JSON.parse(require("node:fs").readFileSync(0, "utf8"))[key];
        if (actual !== expected) {
            console.error(`Expected ${key}=${expected}, got ${actual}`);
            process.exit(1);
        }
        console.log(`${key}=${actual}`);
    ' -- "$1" "$2" <"$tmp/body"
}

start_container() {
    container=$(docker create --label "$label" -p 127.0.0.1::8080 -v "$volume:/data" "$image_id")
    docker start "$container" >/dev/null
    addr=$(docker port "$container" 8080/tcp)
    echo "Started $container at $addr"
    local deadline=$((SECONDS + 15))
    until assert_http 200 /healthz 2>/dev/null; do
        if (( SECONDS >= deadline )); then
            echo "Timed out waiting for /healthz at $addr" >&2
            exit 1
        fi
        sleep 0.1
    done
}

volume=$(docker volume create --label "$label" "${tmp##*/}")
start_container
assert_http 200 /api/system
assert_field version "$version"
assert_http 200 /
cmp "$index" "$tmp/body"

assert_http 201 /api/tasks -H 'Content-Type: application/json' \
    -d '{"name":"image-smoke","requestedGpus":1}'
task_id=$(node -e '
    const { id } = JSON.parse(require("node:fs").readFileSync(0, "utf8"));
    if (typeof id !== "string" || !id) throw new Error("Missing task ID");
    console.log(id);
' <"$tmp/body")

docker stop "$container" >/dev/null
exit_code=$(docker inspect --format '{{.State.ExitCode}}' "$container")
echo "docker stop -> container exit $exit_code"
[[ $exit_code == 0 ]]

# Keep the first container's logs for diagnostics if the second one fails.
docker logs "$container" >"$tmp/containers.log" 2>&1
docker rm -v "$container" >/dev/null
container=

start_container
assert_http 200 "/api/tasks/$task_id"
assert_field id "$task_id"
