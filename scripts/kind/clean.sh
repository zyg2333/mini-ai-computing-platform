#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/gate.bash"

kind delete cluster --name "$cluster"
