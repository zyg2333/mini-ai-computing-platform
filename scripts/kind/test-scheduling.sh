#!/usr/bin/env bash
# Manually triggered scheduling experiment (condition 2).
set -euo pipefail
source "$(dirname "$0")/gate.bash"

if [[ $# != 1 || ! $1 =~ ^[0-9]{3,}$ ]]; then
    echo "Usage: $0 RUN_NUMBER" >&2
    exit 1
fi
cd "$(dirname "$0")/../.."
run=".local/reports/k8s-gate/$1"
mkdir -p .local/reports/k8s-gate
mkdir "$run"
exec > >(tee "$run/run.log") 2>&1
echo "[$(date -Is)] $0 $1"
git rev-parse HEAD
git status --short -- deploy/kind scripts/kind
sha256sum deploy/kind/manifests/*.yaml scripts/kind/*
scripts/kind/verify.sh

gate_tmp=$(mktemp -d)
declare -A jobs=()
delete_jobs() {
    gate_kubectl delete job "$@" --ignore-not-found --cascade=foreground --wait --timeout=60s
}

cleanup() {
    local result=$?
    if (( ${#jobs[@]} )); then
        delete_jobs "${jobs[@]}" || result=1
        gate_kubectl get jobs,pods -o wide || result=1
    fi
    rm -rf "$gate_tmp"
    echo "[$(date -Is)] Run ${run##*/} exit $result"
    exit "$result"
}
trap cleanup EXIT
trap 'exit 1' INT TERM
use_gate_credentials "$gate_tmp"

submit() {
    local key=$1 manifest=$2
    echo "[$(date -Is)] create $key from $manifest.yaml"
    cp "deploy/kind/manifests/$manifest.yaml" "$run/$key.yaml"
    gate_kubectl create -f "$run/$key.yaml" -o json > "$run/$key.job.json"
    jobs[$key]=$(node -p 'require("./" + process.argv[1]).metadata.name' "$run/$key.job.json")
    echo "Created job/${jobs[$key]}"
}

observe() {
    local stage=$1 deadline=$((SECONDS + 90)) result
    shift
    echo "[$(date -Is)] $stage: $*"
    while true; do
        gate_kubectl get pods -A -o json > "$run/$stage.pods.json"
        gate_kubectl get nodes -o json > "$run/$stage.nodes.json"
        gate_kubectl get events -o json > "$run/$stage.events.json"
        result=0
        node scripts/kind/check-scheduling.mjs "$run" "$stage" "$@" || result=$?
        (( result == 2 && SECONDS < deadline )) || break
        sleep 1
    done
    gate_kubectl get pods -o wide | tee "$run/$stage.pods.txt"
    gate_kubectl describe nodes > "$run/$stage.nodes.txt"
    if (( result != 0 )); then
        if (( result == 2 )); then echo "Timed out waiting for $stage" >&2; fi
        gate_kubectl get events >&2
        exit 1
    fi
}

submit four gpu-4
observe four four:4:worker
submit two gpu-2
observe saturated four:4:worker two:2:worker2
submit one gpu-1
observe full four:4:worker two:2:worker2 one:1:pending
submit control control
observe control four:4:worker two:2:worker2 one:1:pending control:0:either

delete_jobs "${jobs[four]}"
unset 'jobs[four]'
observe released two:2:worker2 one:1:worker control:0:either

# Keep the rescheduled Pod on the first worker. Free the second worker.
delete_jobs "${jobs[two]}"
unset 'jobs[two]'
observe free one:1:worker control:0:either
submit fragment gpu-4
observe fragmented one:1:worker control:0:either fragment:4:pending
# Check again after another Pod has gone, without freeing any GPUs.
delete_jobs "${jobs[control]}"
unset 'jobs[control]'
observe rechecked one:1:worker fragment:4:pending
