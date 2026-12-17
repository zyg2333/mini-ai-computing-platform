#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/gate.bash"

node_image=kindest/node:v1.37.0
image=busybox:latest
reference=busybox@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5
docker image inspect "$node_image" >/dev/null
if ! docker image inspect "$image" --format '{{range .RepoDigests}}{{println .}}{{end}}' | grep -Fx "$reference"; then
    echo "Expected local $image to include $reference" >&2
    exit 1
fi

echo "kind create cluster --name $cluster $(date -Is)"
kind create cluster --name "$cluster" --image "$node_image" \
    --config "$(dirname "$0")/../../deploy/kind/cluster.yaml"
use_gate_credentials
gate_kubectl create namespace "$cluster"

nodes=("$cluster-control-plane" "$cluster-worker" "$cluster-worker2")
deadline=$((SECONDS + 120))
while true; do
    ready=$(gate_kubectl get nodes "${nodes[@]}" --ignore-not-found \
        -o jsonpath='{.items[*].status.conditions[?(@.type=="Ready")].status}')
    [[ $ready == "True True True" ]] && break
    if (( SECONDS >= deadline )); then
        echo "Timed out waiting for three Ready nodes" >&2
        gate_kubectl get nodes >&2
        exit 1
    fi
    sleep 1
done

check_image() {
    local node
    for node in "${nodes[@]}"; do
        docker exec "$node" crictl inspecti "docker.io/library/$reference" >/dev/null || return 1
        echo "$node: $reference"
    done
}

if ! kind load docker-image "$image" --name "$cluster" || ! check_image; then
    echo "Retrying with linux/amd64 archive and original BusyBox index" >&2
    archive="$gate_tmp/image"
    mkdir "$archive"
    docker image save --platform linux/amd64 "$image" | tar -C "$archive" -xf -
    # --platform replaces the pinned multi-platform index with the amd64
    # manifest. Restore just the original index, without other platforms.
    docker image save "$image" | tar -C "$archive" -xf - index.json "blobs/sha256/${reference##*:}"
    for node in "${nodes[@]}"; do
        tar -C "$archive" -cf - index.json oci-layout blobs |
            docker exec -i "$node" ctr -n k8s.io images import --local --platform linux/amd64 \
                --base-name docker.io/library/busybox --digests -
    done
    check_image
fi
