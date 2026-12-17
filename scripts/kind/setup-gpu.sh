#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/gate.bash"
use_gate_credentials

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
    local first second
    first=$(gpu_status "$cluster-worker") || exit 1
    second=$(gpu_status "$cluster-worker2") || exit 1
    echo "GPU capacity/allocatable: $cluster-worker=$first $cluster-worker2=$second"
    [[ $first == "$worker_gpu/$worker_gpu" && $second == "$worker2_gpu/$worker2_gpu" ]]
}

register_gpu "$cluster-worker" "$worker_gpu"
register_gpu "$cluster-worker2" "$worker2_gpu"
wait_for 90 gpu_ready "kubelet to report $worker_gpu and $worker2_gpu GPUs"
