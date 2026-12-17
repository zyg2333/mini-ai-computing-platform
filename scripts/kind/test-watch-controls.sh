#!/usr/bin/env bash
# Run the actual watch experiment with an interrupt or extra labelled Jobs.
set -euo pipefail
source "$(dirname "$0")/gate.bash"
cd "$(dirname "$0")/../.."
if [[ $# != 2 || ! $1 =~ ^[0-9]{3,}$ || -e .local/reports/k8s-gate/$1 ||
      ! $2 =~ ^(interrupt-gpu|interrupt-job|labels)$ ]]; then
    echo "Usage: $0 NEW_RUN_NUMBER interrupt-gpu|interrupt-job|labels" >&2
    exit 1
fi
run=".local/reports/k8s-gate/$1"
gate_tmp=$(mktemp -d)
pid=
controls=
cleanup() {
    local result=$?
    trap '' INT TERM
    if [[ -n $pid ]]; then
        kill -TERM -- "-$pid" 2>/dev/null || true
        wait "$pid" || true
    fi
    if [[ -n $controls ]]; then
        gate_kubectl delete jobs -l "$controls" --cascade=foreground --timeout=60s || result=1
    fi
    rm -rf "$gate_tmp"
    exit "$result"
}
trap cleanup EXIT
trap 'exit 1' INT TERM
use_gate_credentials "$gate_tmp"

stage=patch-3
if [[ $2 == interrupt-job ]]; then stage=active; fi
# A separate process group lets SIGINT reach the driver and its tee together.
set -m
scripts/kind/test-watch.sh "$1" >/dev/null &
pid=$!
deadline=$((SECONDS + 120))
until [[ -s "$run/$stage.json" ]]; do
    if ! kill -0 "$pid" || (( SECONDS >= deadline )); then
        echo "Did not reach $stage. See $run/run.log" >&2
        exit 1
    fi
    sleep 0.05
done
exec > >(tee "$run/controls.log") 2>&1
echo "[$(date -Is)] $0 $*"
sha256sum "$0"
if [[ $2 != labels ]]; then
    kill -INT -- "-$pid"
    result=0
    wait "$pid" || result=$?
    pid=
    [[ $result != 0 ]]
    grep -F "Run $1 exit $result" "$run/run.log"
    scripts/kind/verify.sh
    task=$(gate_kubectl create --dry-run=client -f "$run/job.yaml" -o jsonpath='{.metadata.labels.mini-ai-platform\.io/task-id}')
    [[ -n $task ]]
    gate_kubectl get jobs,pods -l "mini-ai-platform.io/task-id=$task" -o json > "$run/remaining.json"
    node -e 'require("node:assert/strict").deepEqual(require("./"+process.argv[1]).items, [])' "$run/remaining.json"
    echo "PASS: interrupted at $stage, no remaining objects for task $task"
    exit 0
fi

# Use a unique extra label so even a failed assertion only cleans up these controls.
id=$(node -p 'crypto.randomUUID()')
key=mini-ai-platform.io/watch-control
controls="$key=$id"
sed "/labels: &ownership/a\    $key: $id" "$run/job.yaml" > "$gate_tmp/base.yaml"
sed -e 's/-r1$/-r2/' -e 's@/round: "1"@/round: "2"@' "$gate_tmp/base.yaml" > "$run/round2.yaml"
gate_kubectl create -f "$run/round2.yaml"
for owner in mini-ai-gate other; do
    sed -e "s/^  name:.*/  name: filter-$owner-$id/" -e "s/managed-by: mini-ai-gate/managed-by: $owner/" \
        -e '/mini-ai-platform.io\/task-id:/d' -e '/mini-ai-platform.io\/round:/d' \
        -e 's/"sleep", "5"/"true"/' "$gate_tmp/base.yaml" > "$run/$owner.yaml"
    gate_kubectl create -f "$run/$owner.yaml"
done
filters="$controls,!mini-ai-platform.io/round"
gate_kubectl wait --for=condition=complete jobs -l "$filters" --timeout=30s
gate_kubectl get jobs,pods -l "$filters" -o wide
gate_kubectl delete jobs -l "$filters" --cascade=foreground --timeout=60s
wait "$pid"
pid=
gate_kubectl get -f "$run/round2.yaml" -o wide
for kind in Job Pod; do
    for type in ADDED DELETED; do
        grep -F "kind=$kind type=$type name=filter-mini-ai-gate-$id" "$run/watch.log"
    done
done
if grep -F "name=filter-other-$id" "$run/watch.log"; then exit 1; fi
echo "PASS: only managed controls observed, round 2 preserved"
