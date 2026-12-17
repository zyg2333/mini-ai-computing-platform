#!/usr/bin/env bash
# Manual condition 3 experiment. Keep kubectl snapshots independent of the gate.
set -euo pipefail
source "$(dirname "$0")/gate.bash"

start_gate_run "$@"
template=deploy/kind/manifests/watch.yaml.tmpl
git status --short -- cmd/k8s-gate go.mod go.sum scripts/kind "$template"
sha256sum cmd/k8s-gate/*.go go.mod go.sum scripts/kind/{test-claim.sh,check-claim.mjs,gate.bash} "$template"
scripts/kind/verify.sh
gate_tmp=$(mktemp -d)
trap 'rm -rf "$gate_tmp"' EXIT
gate=$gate_tmp/k8s-gate
KUBECONFIG=/dev/null go test -count=1 -v -run 'Test(CreateOrClaim|ReleaseHold)' ./cmd/k8s-gate | tee "$run/fake.log"
go build -o "$gate" ./cmd/k8s-gate
sha256sum "$gate"
use_gate_credentials "$gate_tmp"
task=$(node -p 'crypto.randomUUID()')
echo "$task" > "$run/task"
prefix="mini-ai-t$task-r"
selector="mini-ai-platform.io/task-id=$task"
readonly managers=([1]="$cluster" [2]=claim-control [3]="$cluster")
held_uid=

snapshot() {
    gate_kubectl get jobs --field-selector "metadata.name=$prefix$1" -o json > "$run/$2.json"
}

# Match only this run's name, round, task and expected manager, including the
# deliberately foreign fixture. Never delete by the claimed name alone.
delete_job() {
    local round=$1
    shift
    gate_kubectl delete jobs "$@" --field-selector "metadata.name=$prefix$round" \
        -l "$selector,mini-ai-platform.io/round=$round,mini-ai-platform.io/managed-by=${managers[round]}"
}

release_hold() {
    echo "[$(date -Is)] release-hold $task 3 $held_uid"
    "$gate" release-hold "$task" 3 "$held_uid" || return 1
    held_uid=
    gate_kubectl wait --timeout=30s --for=delete "job/${prefix}3"
}

cleanup() {
    local result=$?
    trap '' INT TERM
    if (( result != 0 )); then
        gate_kubectl get jobs,pods -l "$selector" -o wide || true
        delete_job 3 --wait=false --cascade=background || result=1
        if [[ -n $held_uid ]]; then release_hold || result=1; fi
    fi
    for round in 1 2; do
        delete_job "$round" --cascade=foreground --timeout=60s || result=1
    done
    gate_kubectl get jobs,pods -l "$selector" -o json > "$run/cleanup.json" || result=1
    node -e 'require("node:assert/strict").deepEqual(JSON.parse(require("node:fs").readFileSync(process.argv[1])).items, [])' \
        "$run/cleanup.json" || result=1
    rm -rf "$gate_tmp"
    echo "[$(date -Is)] Run ${run##*/} exit $result"
    exit "$result"
}

probe() {
    local stage=$1 round=$2 expected_exit=$3 result=0
    snapshot "$round" "$stage.before"
    echo "[$(date -Is)] $stage: claim $task $round"
    KUBECONFIG="${4:-$KUBECONFIG}" "$gate" claim "$task" "$round" > "$run/$stage.log" || result=$?
    cat "$run/$stage.log"
    snapshot "$round" "$stage.after"
    [[ $result == "$expected_exit" ]]
}

# Suspend the controls so a controller update cannot mask changes by the gate.
fixture() {
    local round=$1 manager=${managers[$1]}
    sed -e "s/__TASK_ID__/$task/g" -e "s/-r1$/-r$round/" \
        -e "s|managed-by: mini-ai-gate|managed-by: $manager|" -e "s/round: \"1\"/round: \"$round\"/" \
        -e '/^spec:$/a\  suspend: true' "$template" > "$run/r$round.yaml"
    gate_kubectl create -f "$run/r$round.yaml" -o json > "$run/r$round.json"
    gate_kubectl wait --for=condition=Suspended --timeout=30s "job/$prefix$round"
}

trap 'cleanup >&2' EXIT
trap 'exit 1' INT TERM
# Fail only the gate's connection. Both snapshots still use the live API.
cp "$KUBECONFIG" "$gate_tmp/offline"
kubectl --kubeconfig "$gate_tmp/offline" config set-cluster "$context" --proxy-url=http://127.0.0.1:0
probe network 1 1 "$gate_tmp/offline"
probe create 1 0
# Leave the first Job in place and retry without passing its UID to the gate.
probe retry 1 0
fixture 2
probe conflict 2 1
fixture 3
held_uid=$(node -p 'JSON.parse(require("node:fs").readFileSync(process.argv[1])).metadata.uid' "$run/r3.json")
[[ -n $held_uid ]]
gate_kubectl patch job "${prefix}3" --type=strategic \
    -p '{"metadata":{"uid":"'"$held_uid"'","finalizers":["mini-ai-platform.io/gate-hold"]}}' -o json > "$run/held.json"
delete_job 3 --wait=false --cascade=background
probe terminating 3 1
release_hold
snapshot 3 released
node scripts/kind/check-claim.mjs "$run"
