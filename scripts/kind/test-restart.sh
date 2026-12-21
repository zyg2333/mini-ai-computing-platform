#!/usr/bin/env bash
# Manual REQ-021 restart exercise on the dedicated kind cluster.
set -euo pipefail
source "$(dirname "$0")/gate.bash"
open_kind_report k8s-reconcile "Usage: $0 RUN_NUMBER" "$@"
scripts/kind/verify.sh
gate_tmp=$(mktemp -d)
driver=
cleanup() {
    local result=$?
    trap '' INT TERM
    if [[ -n $driver ]]; then
        kill -TERM "$driver" || true
        wait "$driver" || true
    fi
    if [[ -f $gate_tmp/platform.db ]]; then
        node scripts/kind/dispatch.mjs "$run" --cleanup "$gate_tmp/platform.db" || result=1
    fi
    scripts/kind/verify.sh || result=1
    if (( result == 0 )); then
        node scripts/kind/check-restart.mjs "$run" || result=1
    fi
    rm -rf "$gate_tmp"
    echo "[$(date -Is)] Run ${run##*/} exit $result"
    exit "$result"
}
trap cleanup EXIT
trap 'exit 1' INT TERM
use_gate_credentials "$gate_tmp"
kind version
gate_kubectl version
node --version
go version
go build -buildvcs=false -o "$gate_tmp/platform" ./cmd/platform
sha256sum "$gate_tmp/platform" scripts/kind/{gate.bash,verify.sh,test-restart.sh,restart.mjs,platform-run.mjs,platform-evidence.mjs,dispatch.mjs,watch-events.mjs,design-pod.mjs,job-patch.mjs,check-restart.mjs}
check_platform_preflight

# Let the driver stop its current platform child before cleanup reads SQLite.
set -m
node scripts/kind/restart.mjs "$run" "$gate_tmp" &
driver=$!
result=0
wait "$driver" || result=$?
driver=
exit "$result"
