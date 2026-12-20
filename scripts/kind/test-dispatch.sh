#!/usr/bin/env bash
# Manual REQ-021 exercise. Use a dedicated cluster and a new database for each run.
set -euo pipefail
source "$(dirname "$0")/gate.bash"
open_kind_report k8s-dispatch "Usage: $0 RUN_NUMBER" "$@"
scripts/kind/verify.sh
gate_tmp=$(mktemp -d)
platform=
driver=
cleanup() {
    local result=$?
    trap '' INT TERM
    if [[ -n $driver ]]; then
        kill -TERM "$driver" || true
        wait "$driver" || true
    fi
    if [[ -n $platform ]]; then
        kill -TERM "$platform" || result=1
        wait "$platform" || result=1
    fi
    if [[ -s $run/targets.json ]]; then
        node scripts/kind/dispatch.mjs "$run" --cleanup || result=1
    fi
    scripts/kind/verify.sh || result=1
    if (( result == 0 )); then
        node scripts/kind/check-dispatch.mjs "$run" || result=1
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
sha256sum "$gate_tmp/platform" scripts/kind/{gate.bash,verify.sh,test-dispatch.sh,dispatch.mjs,watch-events.mjs,design-pod.mjs,check-dispatch.mjs} \
    deploy/kind/manifests/gpu-4.yaml web/dist/index.html web/dist/assets/*
gate_kubectl get nodes -o json > "$run/nodes.json"
resources=$(gate_kubectl api-resources --namespaced --verbs=list -o name | paste -sd,)
gate_kubectl get "$resources" -l mini-ai-platform.io/managed-by=mini-ai-platform -o name > "$run/preflight.txt"
if [[ -s $run/preflight.txt ]]; then
    echo "Refusing to start with platform-managed objects"
    cat "$run/preflight.txt"
    exit 1
fi

# Keep the server alive while the driver cleans up after an interrupt.
set -m
"$gate_tmp/platform" --mode=k8s --kube-context="$context" --namespace="$cluster" --run-seconds=60 \
    --addr=127.0.0.1:0 --db="$gate_tmp/platform.db" --web-dir=web/dist > "$run/platform.log" 2>&1 &
platform=$!
deadline=$((SECONDS + 60))
until addr=$(sed -nE 's/.* addr=(127\.0\.0\.1:[0-9]+) .*/\1/p' "$run/platform.log") && [[ -n $addr ]]; do
    if ! kill -0 "$platform" || (( SECONDS >= deadline )); then
        echo "[$(date -Is)] Platform failed to start within 60s"
        cat "$run/platform.log"
        exit 1
    fi
    sleep 0.2
done
echo "[$(date -Is)] Open http://$addr/ to observe success and deadline-A"
node scripts/kind/dispatch.mjs "$run" "http://$addr" &
driver=$!
result=0
wait "$driver" || result=$?
driver=
exit "$result"
