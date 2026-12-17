#!/usr/bin/env bash
# Each expected Job needs its own pre-shutdown watch notification.
set -euo pipefail
source "$(dirname "$0")/gate.bash"
cd "$(dirname "$0")/../.."
if [[ $# != 1 || ! $1 =~ ^[0-9]{3,}$ ]]; then
    echo "Usage: $0 COMPLETED_RUN_NUMBER" >&2
    exit 1
fi
run=".local/reports/k8s-gate/$1"
node scripts/kind/check-reconcile.mjs "$run"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp "$run"/*.json "$run"/{operations.log,watch.err,offline.err} "$tmp/"
result=0
for round in 1 2 3 4; do
    sed "/kind=Job type=ADDED name=.*-r$round /d" "$run/watch.log" > "$tmp/watch.log"
    if node scripts/kind/check-reconcile.mjs "$tmp" > "$tmp/result" 2>&1; then
        echo "Accepted a missing Job ADDED for r$round" >&2
        result=1
    else
        grep -q "missing Job ADDED for .*-r$round before shutdown" "$tmp/result"
        echo "Rejected missing Job ADDED for r$round"
    fi
done
exit "$result"
