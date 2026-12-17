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
# A terminal interrupt reaches the whole process group. Keep the pipe open
# until the EXIT trap has finished deleting Jobs and logging the result.
exec > >(trap '' INT TERM; exec tee "$run/run.log") 2>&1
echo "[$(date -Is)] $0 $1"
git rev-parse HEAD
git status --short -- deploy/kind scripts/kind
sha256sum deploy/kind/manifests/*.yaml scripts/kind/*
scripts/kind/verify.sh

# Identify the run before creation so cleanup also covers lost create responses.
run_label="mini-ai-platform.io/scheduling-run=$(node -p 'crypto.randomUUID()')"
case_key=mini-ai-platform.io/scheduling-case
echo "$run_label"

delete_jobs() {
    local selector=$run_label remaining deadline=$((SECONDS + 60))
    if (( $# )); then selector+=",$case_key=$1"; fi
    gate_kubectl delete jobs -l "$selector" --cascade=foreground --wait=false || return 1
    while true; do
        remaining=$(gate_kubectl get jobs -l "$selector" -o name) || return 1
        [[ -n $remaining ]] || return 0
        if (( SECONDS >= deadline )); then
            echo "Timed out deleting $remaining" >&2
            gate_kubectl get jobs,pods -o wide >&2
            return 1
        fi
        sleep 1
    done
}

cleanup() {
    local result=$?
    trap '' INT TERM
    delete_jobs || result=1
    gate_kubectl get jobs,pods -o wide || result=1
    rm -rf "$gate_tmp"
    echo "[$(date -Is)] Run ${run##*/} exit $result"
    exit "$result"
}
gate_tmp=$(mktemp -d)
trap 'rm -rf "$gate_tmp"' EXIT
use_gate_credentials "$gate_tmp"

# Immediately after a restart, Ready can precede removal of NoExecute.
workers_untainted() {
    local taints
    taints=$(gate_kubectl get nodes "${workers[@]}" -o jsonpath='{.items[*].spec.taints[*].key}') || exit 1
    [[ -n $taints ]] || return 0
    echo "Waiting for worker taints to clear: $taints"
    return 1
}
wait_for_nodes 90 workers_untainted "untainted workers"

trap 'cleanup >&2' EXIT
trap 'exit 1' INT TERM

submit() {
    local key=$1 manifest=$2
    echo "[$(date -Is)] create $key from $manifest.yaml"
    gate_kubectl label --local -f "deploy/kind/manifests/$manifest.yaml" \
        "$run_label" "$case_key=$key" -o yaml > "$run/$key.yaml"
    gate_kubectl create -f "$run/$key.yaml" -o json > "$run/$key.job.json"
}

previous_stage=
observe() {
    local stage=$1 deadline=$((SECONDS + 90)) result
    shift
    echo "[$(date -Is)] $stage: $*"
    while true; do
        gate_kubectl get pods -A -o json > "$run/$stage.pods.json"
        gate_kubectl get nodes -o json > "$run/$stage.nodes.json"
        gate_kubectl get events -o json > "$run/$stage.events.json"
        result=0
        node scripts/kind/check-scheduling.mjs "$run" "$cluster" "$stage" "$previous_stage" "$@" || result=$?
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
    previous_stage=$stage
}

submit four gpu-4
observe four four:4:worker
submit two gpu-2
observe saturated four:4:worker two:2:worker2
submit one gpu-1
observe full four:4:worker two:2:worker2 one:1:pending
submit control control
observe control four:4:worker two:2:worker2 one:1:pending control:0:either

delete_jobs four
observe released two:2:worker2 one:1:worker control:0:either

# Keep the rescheduled Pod on the first worker. Free the second worker.
delete_jobs two
observe free one:1:worker control:0:either
submit fragment gpu-4
observe fragmented one:1:worker control:0:either fragment:4:pending
# Check again after another Pod has gone, without freeing any GPUs.
delete_jobs control
observe rechecked one:1:worker fragment:4:pending-again
