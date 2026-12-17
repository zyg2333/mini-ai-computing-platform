#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/gate.bash"
gate_tmp=$(mktemp -d)
trap 'rm -rf "$gate_tmp"' EXIT
use_gate_credentials "$gate_tmp"

readonly worker_gpu=4 worker2_gpu=2

register_gpu() {
    local node=$1 count=$2
    gate_kubectl patch node "$node" --subresource=status --type=merge \
        --patch '{"status":{"capacity":{"nvidia.com/gpu":"'"$count"'"}}}'
}

gpu_status() {
    gate_kubectl get node "$1" -o jsonpath='{.status.capacity.nvidia\.com/gpu}/{.status.allocatable.nvidia\.com/gpu}'
}

gpu_ready() {
    local worker_status worker2_status
    worker_status=$(gpu_status "$worker") || exit 1
    worker2_status=$(gpu_status "$worker2") || exit 1
    echo "GPU capacity/allocatable: $worker=$worker_status $worker2=$worker2_status"
    [[ $worker_status == "$worker_gpu/$worker_gpu" && $worker2_status == "$worker2_gpu/$worker2_gpu" ]]
}

register_gpu "$worker" "$worker_gpu"
register_gpu "$worker2" "$worker2_gpu"
wait_for_nodes 90 gpu_ready "kubelet to report $worker_gpu and $worker2_gpu GPUs"
