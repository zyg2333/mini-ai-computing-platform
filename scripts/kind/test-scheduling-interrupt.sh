#!/usr/bin/env bash
# Manual Ctrl-C regression on the dedicated cluster. Use a fresh run number.
set -euo pipefail
source "$(dirname "$0")/gate.bash"
cd "$(dirname "$0")/../.."
if [[ $# != 1 || ! $1 =~ ^[0-9]{3,}$ || -e .local/reports/k8s-gate/$1 ]]; then
    echo "Usage: $0 NEW_RUN_NUMBER" >&2
    exit 1
fi
run=".local/reports/k8s-gate/$1"
gate_tmp=$(mktemp -d)
trap 'rm -rf "$gate_tmp"' EXIT
use_gate_credentials "$gate_tmp"

# Job control gives the script and its logger their own process group.
set -m
scripts/kind/test-scheduling.sh "$1" >/dev/null &
pid=$!
deadline=$((SECONDS + 90))
until [[ -s $run/full.pods.json ]]; do
    if ! kill -0 "$pid" || (( SECONDS >= deadline )); then
        echo "Did not reach the full cluster scenario. See $run/run.log" >&2
        kill -TERM -- "-$pid" 2>/dev/null || true
        exit 1
    fi
    sleep 0.1
done
kill -INT -- "-$pid"
result=0
wait "$pid" || result=$?
label=$(grep -m1 '^mini-ai-platform.io/scheduling-run=' "$run/run.log")
left=$(gate_kubectl get jobs -l "$label" -o name)
echo "SIGINT exit=$result remaining=${left:-none}"
if [[ -n $left ]]; then
    gate_kubectl delete jobs -l "$label" --cascade=foreground --timeout=60s
    exit 1
fi
[[ $result != 0 ]]
grep -F "Run $1 exit $result" "$run/run.log"
