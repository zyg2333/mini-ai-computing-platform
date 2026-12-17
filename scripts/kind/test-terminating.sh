#!/usr/bin/env bash
# Optional condition 5 experiment on the dedicated kind cluster.
set -euo pipefail
source "$(dirname "$0")/gate.bash"
open_gate_report "$@"

template=deploy/kind/manifests/terminating.yaml.tmpl
sources=(cmd/k8s-gate/*.go go.mod go.sum scripts/kind/{test-terminating.sh,check-terminating.mjs,gate.bash,verify.sh} "$template")
echo "Input file changes (empty if clean):"
git status --porcelain -- "${sources[@]}"
sha256sum "${sources[@]}"
scripts/kind/verify.sh
gate_tmp=$(mktemp -d)
trap 'rm -rf "$gate_tmp"' EXIT
go build -buildvcs=false -o "$gate_tmp/k8s-gate" ./cmd/k8s-gate
sha256sum "$gate_tmp/k8s-gate" | awk '{print "k8s-gate SHA-256", $1}'
use_gate_credentials "$gate_tmp"
task=$(node -p 'crypto.randomUUID()')
prefix="mini-ai-t$task-r"
selector="mini-ai-platform.io/managed-by=mini-ai-gate,mini-ai-platform.io/task-id=$task"
for round in 1 2; do
    sed -e "s/__TASK_ID__/$task/g" -e "s/__ROUND__/$round/g" "$template" > "$run/r$round.yaml"
done

delete_job() {
    gate_kubectl delete jobs --field-selector "metadata.name=$prefix$1" \
        -l "$selector,mini-ai-platform.io/round=$1" --cascade=foreground --wait=false
}

cleanup() {
    local result=$? deadline=$((SECONDS + 100)) remaining
    trap '' INT TERM
    if [[ -n ${pid:-} ]]; then
        kill "$pid" 2>/dev/null || true
        wait "$pid" || result=1
    fi
    if (( result != 0 )); then
        cat "$run/watch.err" "$run/watch.log" >&2 || true
        gate_kubectl get jobs,pods -l "$selector" -o wide >&2 || true
        gate_kubectl get events >&2 || true
    fi
    for round in 1 2; do delete_job "$round" || result=1; done
    while true; do
        remaining=$(gate_kubectl get jobs,pods -l "$selector" -o name) || { result=1; break; }
        [[ -n $remaining ]] || break
        if (( SECONDS >= deadline )); then
            echo "Timed out deleting $remaining" >&2
            result=1
            break
        fi
        sleep 1
    done
    gate_kubectl get jobs,pods -l "$selector" -o json > "$run/cleanup.json" || result=1
    if (( result == 0 )); then
        node scripts/kind/check-terminating.mjs "$run" || result=$?
    fi
    rm -rf "$gate_tmp"
    echo "[$(date -Is)] Run ${run##*/} exit $result"
    exit "$result"
}

await_log() {
    local deadline=$((SECONDS + $1)) pattern=$2 file=${3:-$run/watch.log}
    until [[ -s $file ]] && grep -Eq "$pattern" "$file"; do
        if ! kill -0 "$pid" 2>/dev/null; then
            echo "Watcher exited before observing $pattern" >&2
            exit 1
        fi
        if (( SECONDS >= deadline )); then
            echo "Timed out after ${1}s waiting for $pattern" >&2
            exit 1
        fi
        sleep 0.1
    done
}

await_output() {
    local deadline=$((SECONDS + 15)) file=$1 pattern=$2
    shift 2
    while true; do
        gate_kubectl "$@" > "$gate_tmp/$file"
        if grep -qF "$pattern" "$gate_tmp/$file"; then
            mv "$gate_tmp/$file" "$run/$file"
            return 0
        fi
        if (( SECONDS >= deadline )); then
            echo "Timed out waiting for $pattern in $file" >&2
            mv "$gate_tmp/$file" "$run/$file"
            cat "$run/$file" >&2
            exit 1
        fi
        sleep 0.5
    done
}

# Read a consistent PodList at the first matching informer notification.
snapshot_at() {
    local line rv query
    line=$(grep -Em1 "$3" "$run/watch.log") || { echo "Missing notification: $3" >&2; exit 1; }
    rv=${line#*resourceVersion=}
    query=$(node -p 'new URLSearchParams({labelSelector:process.argv[1], resourceVersion:process.argv[2], resourceVersionMatch:"Exact"}).toString()' "$2" "${rv%% *}")
    gate_kubectl get --raw "/api/v1/namespaces/$cluster/pods?$query" > "$run/$1.json"
}

submit() {
    echo "[$(date -Ins)] create $prefix$1"
    gate_kubectl create -f "$run/r$1.yaml" -o json > "$run/r$1.json"
}

trap 'cleanup >&2' EXIT
trap 'exit 1' INT TERM
# Allow for 410s of bounded waits plus kubectl requests and process startup.
timeout --preserve-status -k 5s 540s "$gate_tmp/k8s-gate" watch > "$run/watch.log" 2> "$run/watch.err" &
pid=$!
await_log 35 '^watch ready$' "$run/watch.err"
submit 1
await_log 60 "kind=Pod type=MODIFIED name=${prefix}1-.* phase=Running node=$worker "
old=$(gate_kubectl get pods -l "$selector" -o jsonpath='{.items[0].metadata.name}')
echo "[$(date -Ins)] delete ${prefix}1"
delete_job 1
await_log 30 "kind=Pod type=MODIFIED name=$old .* deletionTimestamp=[0-9]"
submit 2
await_output old.log ' SIGTERM' logs "$old" --timestamps
failure="kind=Pod .* name=${prefix}2-.* scheduled=False"
binding="kind=Pod .* name=${prefix}2-.* node=[^ ]+ "
await_log 90 "$failure|$binding"

# A direct binding before deletion is itself a counterexample.
uid=$(gate_kubectl get pods -l "$selector,mini-ai-platform.io/round=2" -o jsonpath='{.items[0].metadata.uid}')
[[ -n $uid ]]
if grep -Eq "$failure" "$run/watch.log"; then
    # Read the failure first, then both Pods together while the old one is still running.
    await_output failure.json '"reason": "FailedScheduling"' get events \
        --field-selector "involvedObject.uid=$uid,reason=FailedScheduling" -o json
    gate_kubectl get pods -l "$selector" -o json > "$run/blocked.json"
fi

await_log 90 "kind=Pod type=DELETED name=$old "
await_log 60 "kind=Pod type=MODIFIED name=${prefix}2-.* phase=Running node=$worker "
gate_kubectl get pods -l "$selector" -o json > "$run/running.json"
await_output events.json '"reason": "Scheduled"' get events --field-selector "involvedObject.uid=$uid" -o json
kill "$pid"
wait "$pid"
pid=
snapshot_at terminal "$selector,mini-ai-platform.io/round=1" "kind=Pod type=MODIFIED name=$old .* phase=Failed "
snapshot_at binding "$selector" "$binding"
# Let r2 leave its loop on the next check, even if cleanup has already sent TERM.
gate_kubectl exec "job/${prefix}2" -- touch /tmp/finish
