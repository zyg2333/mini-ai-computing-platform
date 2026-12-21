#!/usr/bin/env bash
# Manual condition 5 experiment. Only this harness changes the fixtures.
set -euo pipefail
source "$(dirname "$0")/gate.bash"

if [[ $# != 1 && ! ( $# == 2 && $2 == --kubectl ) ]]; then
    echo "Usage: $0 RUN_NUMBER [--kubectl]" >&2
    exit 1
fi
open_gate_report "$1"
echo "Seed r4 with ${2:-claim}"
template=deploy/kind/manifests/reconcile.yaml.tmpl
record_gate_sources scripts/kind/{test-reconcile.sh,check-reconcile.mjs} "$template"
scripts/kind/verify.sh
gate_tmp=$(mktemp -d)
trap 'rm -rf "$gate_tmp"' EXIT
gate=$gate_tmp/k8s-gate
run_gate_tests ./internal/k8s TestReconcile TestReconcileEmptyManagedList TestReconcileInconclusiveList \
    TestReconcileRejectsInvalidExpectations TestReconcileJobState TestReconcileDifferentOwner TestReconcileDeletingJob
go build -buildvcs=false -o "$gate" ./cmd/k8s-gate
sha256sum "$gate" | awk '{print "k8s-gate SHA-256", $1}'
use_gate_credentials "$gate_tmp"
task=$(node -p 'crypto.randomUUID()')
prefix="mini-ai-t$task-r"
manager="mini-ai-platform.io/managed-by=mini-ai-gate"
selector="$manager,mini-ai-platform.io/task-id=$task"
cat > "$run/expected.json" <<JSON
[
  {"taskID":"$task","round":1,"name":"${prefix}1","state":"Running"},
  {"taskID":"$task","round":2,"name":"${prefix}2","state":"Running"},
  {"taskID":"$task","round":3,"name":"${prefix}3","state":"Running"},
  {"taskID":"$task","round":4,"name":"${prefix}4","state":"Succeeded"}
]
JSON

mark() {
    echo "$(date -Ins) $*" | tee -a "$run/operations.log"
}

snapshot() {
    gate_kubectl get jobs -l "$manager" -o json > "$run/$1.json"
}

assert_empty() {
    node -e 'require("node:assert/strict").deepEqual(JSON.parse(require("node:fs").readFileSync(0)).items, [])' \
        < "$run/$1.json"
}

probe() {
    local stage=$1 result=0
    KUBECONFIG="${2:-$KUBECONFIG}" "$gate" reconcile "$run/expected.json" \
        > "$run/$stage.json" 2> "$run/$stage.err" || result=$?
    echo "[$(date -Is)] $stage exit $result"
    cat "$run/$stage.json" "$run/$stage.err"
    [[ $result == "${3:-0}" ]]
}

create_running() {
    local round=$1
    sed -e "s/__TASK_ID__/$task/g" -e "s/__ROUND__/$round/g" "$template" | gate_kubectl create -f -
    gate_kubectl wait --timeout=60s --for='jsonpath={.status.ready}=1' "job/$prefix$round"
}

delete_job() {
    gate_kubectl delete jobs --field-selector "metadata.name=$prefix$1" \
        -l "$selector,mini-ai-platform.io/round=$1" --cascade=foreground --timeout=60s
}

cleanup() {
    local result=$?
    trap '' INT TERM
    if [[ -n ${pid:-} ]]; then
        kill "$pid" 2>/dev/null || true
        wait "$pid" || result=1
    fi
    if (( result != 0 )); then
        cat "$run/watch.err" >&2 || true
        gate_kubectl get jobs,pods -l "$selector" -o wide >&2 || true
    fi
    for round in 1 2 3 4 5; do
        delete_job "$round" || result=1
    done
    gate_kubectl get jobs,pods -l "$selector" -o json > "$run/cleanup.json" || result=1
    assert_empty cleanup || result=1
    if (( result == 0 )); then
        node scripts/kind/check-reconcile.mjs "$run" || result=1
    fi
    rm -rf "$gate_tmp"
    echo "[$(date -Is)] Run ${run##*/} exit $result"
    exit "$result"
}

# An empty, successful list is a separate negative control before seeding.
snapshot initial
assert_empty initial
probe empty
trap 'cleanup >&2' EXIT
trap 'exit 1' INT TERM
timeout --preserve-status -k 5s 360s "$gate" watch > "$run/watch.log" 2> "$run/watch.err" &
pid=$!
deadline=$((SECONDS + 35))
until grep -qx 'watch ready' "$run/watch.err"; do
    if ! kill -0 "$pid" 2>/dev/null || (( SECONDS >= deadline )); then
        echo "Watcher exited or timed out before ready" >&2
        exit 1
    fi
    sleep 0.1
done
mark watch ready
if [[ ${2:-} == --kubectl ]]; then
    # Independent of condition 3. Only use this run as route S evidence.
    create_running 4
    gate_kubectl exec "job/${prefix}4" -- touch /tmp/finish
else
    "$gate" claim "$task" 4 | tee "$run/claim.log"
fi
for round in 1 2 3; do create_running "$round"; done
gate_kubectl wait --timeout=60s --for=condition=Complete "job/${prefix}4"
snapshot baseline
kill "$pid"
wait "$pid"
pid=
mark watch stopped

mark finish r1
gate_kubectl exec "job/${prefix}1" -- touch /tmp/finish
gate_kubectl wait --timeout=60s --for=condition=Complete "job/${prefix}1"
mark completed r1
mark delete r2
delete_job 2
mark create r5
create_running 5
mark keep r3
snapshot before

mark restart
probe restart
snapshot after
# Break only the new client's connection, leaving kubectl and the API healthy.
cp "$KUBECONFIG" "$gate_tmp/offline"
kubectl --kubeconfig "$gate_tmp/offline" config set-cluster "$context" --proxy-url=http://127.0.0.1:0
mark inject failure
probe offline "$gate_tmp/offline" 1
mark restore
probe recovered
snapshot restored
scripts/kind/verify.sh
