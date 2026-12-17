#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/gate.bash"

readonly node_image=kindest/node:v1.37.0
readonly busybox_image=busybox:latest
readonly busybox_ref=busybox@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5
docker image inspect "$node_image" >/dev/null
if ! docker image inspect "$busybox_image" --format '{{range .RepoDigests}}{{println .}}{{end}}' | grep -Fx "$busybox_ref"; then
    echo "Expected local $busybox_image to include $busybox_ref" >&2
    exit 1
fi

echo "kind create cluster --name $cluster $(date -Is)"
kind create cluster --name "$cluster" --image "$node_image" \
    --config "$(dirname "$0")/../../deploy/kind/cluster.yaml"
gate_tmp=$(mktemp -d)
trap 'rm -rf "$gate_tmp"' EXIT
use_gate_credentials "$gate_tmp"
gate_kubectl create namespace "$cluster"

nodes=("$cluster-control-plane" "${workers[@]}")
nodes_ready() {
    local ready
    ready=$(gate_kubectl get nodes "${nodes[@]}" --ignore-not-found \
        -o jsonpath='{.items[*].status.conditions[?(@.type=="Ready")].status}') || exit 1
    [[ $ready == "True True True" ]]
}
wait_for_nodes 120 nodes_ready "three Ready nodes"

check_image() {
    local node
    for node in "${nodes[@]}"; do
        docker exec "$node" crictl inspecti "docker.io/library/$busybox_ref" >/dev/null || return 1
        echo "$node: $busybox_ref"
    done
}

if ! kind load docker-image "$busybox_image" --name "$cluster" || ! check_image; then
    echo "Retrying with linux/amd64 archive and original BusyBox index" >&2
    archive="$gate_tmp/image"
    mkdir "$archive"
    docker image save --platform linux/amd64 "$busybox_image" | tar -C "$archive" -xf -
    # --platform replaces the pinned multi-platform index with the amd64
    # manifest. Restore just the original index, without other platforms.
    docker image save "$busybox_image" | tar -C "$archive" -xf - index.json "blobs/sha256/${busybox_ref##*:}"
    for node in "${nodes[@]}"; do
        tar -C "$archive" -cf - index.json oci-layout blobs |
            docker exec -i "$node" ctr -n k8s.io images import --local --platform linux/amd64 \
                --base-name docker.io/library/busybox --digests -
    done
    check_image
fi
