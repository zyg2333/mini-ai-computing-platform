#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/gate.bash"

kind delete cluster --name "$cluster"
# kind also removes the current context. Keep the guard usable before creation.
kubectl config set current-context "$context"
