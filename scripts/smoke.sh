#!/usr/bin/env bash
set -euo pipefail

platform=${1:?expected platform binary}
web_dir=${2:?expected web directory}
tmp=$(mktemp -d)
log="$tmp/platform.log"
pid=
cleanup() {
    local status=$?
    if [[ -n $pid ]]; then
        kill -KILL "$pid" 2>/dev/null || true
        wait "$pid" 2>/dev/null || true
    fi
    if (( status != 0 )); then
        cat "$log" >&2
    fi
    rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

# Create the log before the parent starts polling it.
: >"$log"
"$platform" --addr 127.0.0.1:0 --db "$tmp/platform.db" --web-dir "$web_dir" >>"$log" 2>&1 &
pid=$!

# Read the port assigned to this listener without probing for a free port first.
for ((i = 0; i < 100; i++)); do
    if ! kill -0 "$pid" 2>/dev/null; then
        echo "Platform exited before reporting its address" >&2
        exit 1
    fi
    addr=$(sed -nE 's/.* addr=(127\.0\.0\.1:[0-9]+) .*/\1/p' "$log")
    [[ -n $addr ]] && break
    sleep 0.05
done
if [[ -z $addr ]]; then
    echo "Timed out waiting for the platform address" >&2
    exit 1
fi

assert_get() {
    local path=$1 type=$2 response
    response=$(curl -q --noproxy '*' --max-time 5 -sS -o "$tmp/body" \
        -w '%{http_code} %{content_type}' "http://$addr$path")
    echo "GET $path -> $response"
    [[ ${response%%;*} == "200 $type" ]]
}

assert_get /healthz application/json
assert_get /api/system application/json
node -e '
    const { version, schemaVersion } = JSON.parse(require("node:fs").readFileSync(0, "utf8"));
    if (!version || typeof version !== "string" || !Number.isInteger(schemaVersion)) {
        throw new Error("Invalid system information");
    }
' <"$tmp/body"
assert_get / text/html
cmp "$web_dir/index.html" "$tmp/body"
if ! grep -q 'id="root"' "$tmp/body"; then
    echo "Missing app root in index.html" >&2
    exit 1
fi

kill -TERM "$pid"
for ((i = 0; i < 100; i++)); do
    if ! kill -0 "$pid" 2>/dev/null; then
        status=0
        wait "$pid" || status=$?
        pid=
        echo "SIGTERM -> exit $status"
        exit "$status"
    fi
    sleep 0.1
done
echo "Timed out waiting for shutdown" >&2
exit 1
