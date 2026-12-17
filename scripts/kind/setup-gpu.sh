#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/gate.bash"
use_gate_credentials

register_gpu() {
    local node=$1 count=$2
    gate_kubectl patch node "$node" --subresource=status --type=merge \
        --patch '{"status":{"capacity":{"nvidia.com/gpu":"'"$count"'"}}}'
}

gpu_status() {
    gate_kubectl get node "$1" -o jsonpath='{.status.capacity.nvidia\.com/gpu}/{.status.allocatable.nvidia\.com/gpu}'
}

register_gpu "$cluster-worker" 4
register_gpu "$cluster-worker2" 2

deadline=$((SECONDS + 90))
while true; do
    first=$(gpu_status "$cluster-worker")
    second=$(gpu_status "$cluster-worker2")
    echo "GPU capacity/allocatable: $cluster-worker=$first $cluster-worker2=$second"
    if [[ $first == 4/4 && $second == 2/2 ]]; then
        exit 0
    fi
    if (( SECONDS >= deadline )); then
        echo "Timed out waiting for kubelet to report 4/4 and 2/2" >&2
        exit 1
    fi
    sleep 1
done
