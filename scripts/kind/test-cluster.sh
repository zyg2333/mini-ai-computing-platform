#!/usr/bin/env bash
# One destructive, manually triggered round of condition 1.
set -euo pipefail
source "$(dirname "$0")/gate.bash"

if [[ ! ${1:-} =~ ^[0-9]{3,}$ || $# -gt 2 || ( $# == 2 && $2 != --restart ) ]]; then
    echo "Usage: $0 RUN_NUMBER [--restart]" >&2
    exit 1
fi
cd "$(dirname "$0")/../.."
run=".local/reports/k8s-gate/$1"
mkdir -p .local/reports/k8s-gate
mkdir "$run" # Never overwrite evidence or delete a cluster on a reused number.
exec > >(tee "$run/run.log") 2>&1

step() {
    echo "[$(date -Is)] $*"
    "$@"
}

step git rev-parse HEAD
step git status --short -- deploy/kind scripts/kind
step sha256sum deploy/kind/cluster.yaml scripts/kind/*
step kind version
step kubectl version --client
step docker version --format '{{.Client.Version}} {{.Server.Version}}'
step node --version

# Use a private config for the whole round. Deleting the cluster also removes
# its context, so seed the name here before creation, never in clean.sh.
export KUBECONFIG="$PWD/.local/k8s-gate.kubeconfig"
if [[ ! -e $KUBECONFIG ]]; then
    kubectl config set current-context "$context"
fi
step scripts/kind/clean.sh
echo "[$(date -Is)] kind get clusters"
clusters=$(kind get clusters)
printf '%s\n' "$clusters"
if grep -Fxq "$cluster" <<<"$clusters"; then
    echo "$cluster still exists after cleanup" >&2
    exit 1
fi
kubectl config set current-context "$context"
step scripts/kind/up.sh
step gate_kubectl get namespace "$cluster"
step scripts/kind/setup-gpu.sh
step scripts/kind/verify.sh
gate_kubectl get nodes -o json > "$run/nodes-initial.json"

verify_restarted() {
    scripts/kind/verify.sh && return 0
    # Only retry an old heartbeat or a worker still becoming Ready.
    [[ $? == 2 ]] || exit 1
    return 1
}

if [[ ${2:-} == --restart ]]; then
    step scripts/kind/setup-gpu.sh
    step scripts/kind/verify.sh
    gate_kubectl get nodes -o json > "$run/nodes-before-restart.json"
    for name in "${workers[@]}"; do
        owner=$(docker inspect --type container --format '{{index .Config.Labels "io.x-k8s.kind.cluster"}}' "$name")
        [[ $owner == "$cluster" ]] || { echo "Refusing to restart $name" >&2; exit 1; }
    done
    step docker restart "${workers[@]}"
    step wait_for_nodes 360 verify_restarted "fresh Ready heartbeats from both workers"
    gate_kubectl get nodes -o json > "$run/nodes-after-restart.json"
fi
echo "[$(date -Is)] Run $1 passed"
