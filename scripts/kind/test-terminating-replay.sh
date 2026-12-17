#!/usr/bin/env bash
# Exercise the counterexamples on temporary copies of a completed run.
set -euo pipefail
source "$(dirname "$0")/gate.bash"
cd "$(dirname "$0")/../.."
if [[ $# != 1 || ! $1 =~ ^[0-9]{3,}$ ]]; then
    echo "Usage: $0 COMPLETED_RUN_NUMBER" >&2
    exit 1
fi
run=".local/reports/k8s-gate/$1"
result=0
node scripts/kind/check-terminating.mjs "$run" || result=$?
# Both a pass and a confirmed early binding are complete experiments.
[[ $result == 0 || $result == 2 ]]
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp "$run"/*.json "$run"/{watch.log,watch.err,old.log} "$tmp/"

reject() {
    local file=$1 change=$2
    sed "$change" "$run/$file" > "$tmp/$file"
    local status=0
    node scripts/kind/check-terminating.mjs "$tmp" > "$tmp/result" 2>&1 || status=$?
    if [[ $status != 1 ]] || ! grep -q AssertionError "$tmp/result"; then
        echo "Unexpected pass: $file $change" >&2
        cat "$tmp/result" >&2
        exit 1
    fi
    echo "Rejected: $file $change"
    cp "$run/$file" "$tmp/"
}

reject watch.log '/kind=Pod type=ADDED name=.*-r2-/s/node= /node=mini-ai-gate-worker /'
reject watch.log '/kind=Pod type=DELETED name=.*-r1-/d'
reject watch.log '/kind=Pod .*name=.*-r2-.* scheduled=True/d'
reject watch.log '/kind=Pod .*name=.*-r1-/s/deletionTimestamp=[^ ]*/deletionTimestamp=-/'
reject failure.json 's|Insufficient nvidia.com/gpu|Insufficient cpu|g'
reject failure.json 's/"firstTimestamp": "[^"]*"/"firstTimestamp": "1970-01-01T00:00:00Z"/'
reject binding.json 's/"resourceVersion":"[^"]*"/"resourceVersion":"wrong"/g'
