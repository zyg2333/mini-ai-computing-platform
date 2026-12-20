#!/usr/bin/env bash
# Manual experiments on the gate cluster. Use a new run number for each invocation.
set -euo pipefail
source "$(dirname "$0")/gate.bash"

usage="Usage: $0 RUN_NUMBER [--interrupt|--interrupt-ttl]"
if [[ $# != 1 && ! ( $# == 2 && ( $2 == --interrupt || $2 == --interrupt-ttl ) ) ]]; then
    echo "$usage" >&2
    exit 1
fi
open_kind_report k8s-design "$usage" "$1"
echo "mode=${2:-experiments}"
sha256sum scripts/kind/{gate.bash,verify.sh,test-design.sh,design.mjs,design-deadline.mjs,design-pod.mjs,watch-events.mjs,job-patch.mjs,check-design.mjs} \
    internal/jobmanifest/testdata/{S1,S2}.yaml deploy/kind/manifests/{gpu-4,control}.yaml
scripts/kind/verify.sh
gate_tmp=$(mktemp -d)
trap 'rm -rf "$gate_tmp"' EXIT
use_gate_credentials "$gate_tmp"
kind version
gate_kubectl version
docker version --format '{{.Client.Version}} {{.Server.Version}}'
node --version
existing=$(gate_kubectl get namespace mini-ai-platform --ignore-not-found -o name)
if [[ -z $existing ]]; then
    gate_kubectl create namespace mini-ai-platform
fi
gate_kubectl get nodes -o json > "$run/nodes.json"

# Keep kubectl cleanup requests outside the terminal's foreground process
# group. Forward interruptions only to the driver and wait for its cleanup.
set -m
interrupt() {
    trap '' INT TERM
    kill -TERM "$pid" 2>/dev/null || true
    wait "$pid" || true
    echo "[$(date -Is)] Run ${run##*/} interrupted"
    exit 1
}
node scripts/kind/design.mjs "$run" "${2:-}" &
pid=$!
trap interrupt INT TERM
result=0
wait "$pid" || result=$?
echo "[$(date -Is)] Run $1 exit $result"
exit "$result"
