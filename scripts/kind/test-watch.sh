#!/usr/bin/env bash
# Manual condition 4 experiment. Only the gate's log drives the observations.
set -euo pipefail
source "$(dirname "$0")/gate.bash"

start_gate_run "$@"
template=deploy/kind/manifests/watch.yaml.tmpl
git status --short -- cmd/k8s-gate go.mod go.sum scripts/kind "$template"
sha256sum cmd/k8s-gate/*.go go.mod go.sum scripts/kind/{test-watch.sh,check-watch.mjs,gate.bash} "$template"
scripts/kind/verify.sh

gate_tmp=$(mktemp -d)
trap 'rm -rf "$gate_tmp"' EXIT
go build -o "$gate_tmp/k8s-gate" ./cmd/k8s-gate
sha256sum "$gate_tmp/k8s-gate"
for name in "" kind-unrelated "$context"; do
    cfg="$gate_tmp/rejected-$name"
    if [[ -n $name ]]; then
        kubectl --kubeconfig "$cfg" config set-context "$name" --cluster=kind-unrelated
        kubectl --kubeconfig "$cfg" config use-context "$name"
    fi
    result=0
    message=$(KUBECONFIG="$cfg" timeout 5s "$gate_tmp/k8s-gate" watch 2>&1) || result=$?
    echo "context=$name exit=$result $message"
    [[ $result == 1 && $message == "refusing to run:"* ]] || exit 1
done
use_gate_credentials "$gate_tmp"
task=$(node -p 'crypto.randomUUID()')
sed "s/__TASK_ID__/$task/g" "$template" > "$run/job.yaml"
# Derive the cleanup selector from all three ownership labels before creation.
identity=$(gate_kubectl create --dry-run=client -f "$run/job.yaml" \
    -o go-template='{{.metadata.name}} {{range $key, $value := .metadata.labels}}{{$key}}={{$value}},{{end}}')
read -r job selector <<< "${identity%,}"
[[ $job == *"$task"* && $selector == *"$task"* ]] || exit 1
log=$run/watch.log
restore=false
submitted=false

delete_job() {
    gate_kubectl delete jobs -l "$selector" --cascade=foreground --timeout=60s
}

cleanup() {
    local result=$?
    trap '' INT TERM
    if [[ -n ${pid:-} ]]; then
        kill "$pid" 2>/dev/null || true
        wait "$pid" || result=1
    fi
    if $submitted; then
        delete_job || result=1
    fi
    if $restore; then
        scripts/kind/setup-gpu.sh || result=1
    fi
    rm -rf "$gate_tmp"
    echo "[$(date -Is)] Run ${run##*/} exit $result"
    exit "$result"
}

await_log() {
    local deadline=$((SECONDS + 60)) file=${2:-$log} start=${3:-1}
    until tail -n "+$start" "$file" | grep -E "$1"; do
        if ! kill -0 "$pid" 2>/dev/null || (( SECONDS >= deadline )); then
            echo "Watcher exited or timed out waiting for $1" >&2
            cat "$run/watch.err" "$log" >&2
            gate_kubectl get nodes,jobs,pods -o wide >&2
            exit 1
        fi
        sleep 0.05
    done
}

trap 'cleanup >&2' EXIT
trap 'exit 1' INT TERM
timeout --preserve-status -k 5s 360s "$gate_tmp/k8s-gate" watch >"$log" 2>"$run/watch.err" &
pid=$!
await_log '^watch ready$' "$run/watch.err"
gate_kubectl get node "$worker2" -o json > "$run/before.json"
restore=true
for count in 3 2; do
    echo "[$(date -Is)] register $count GPUs"
    # A heartbeat before the first patch can already contain 2/2.
    start=$(( $(wc -l < "$log") + 1 ))
    register_gpu "$worker2" "$count" -o json > "$run/patch-$count.json"
    await_log "kind=Node type=MODIFIED name=$worker2 .* capacity=$count allocatable=$count$" "$log" "$start"
    gate_kubectl get node "$worker2" -o json > "$run/gpu-$count.json"
done
scripts/kind/verify.sh
restore=false

echo "[$(date -Is)] create $job"
submitted=true
gate_kubectl create -f "$run/job.yaml" -o json > "$run/created.json"
await_log "kind=Pod type=ADDED name=$job-[^ ]+ .* phase=Pending "
for phase in Running Succeeded; do
    await_log "kind=Pod .* name=$job-[^ ]+ .* phase=$phase "
    gate_kubectl get pods -l "$selector" -o json > "$run/$phase.json"
    if [[ $phase == Running ]]; then
        await_log "kind=Job .* name=$job .* active=1 succeeded=0 failed=0"
        gate_kubectl get job "$job" -o json > "$run/active.json"
    fi
done
# Pending may be over before kubectl starts. Read its exact API snapshot
# after Succeeded so the experiment also exercises a delayed read.
pending=$(grep -m1 "kind=Pod type=ADDED name=$job-" "$log")
rv=${pending#*resourceVersion=}
query=$(node -p 'new URLSearchParams({labelSelector:process.argv[1], resourceVersion:process.argv[2], resourceVersionMatch:"Exact"}).toString()' "$selector" "${rv%% *}")
gate_kubectl get --raw "/api/v1/namespaces/$cluster/pods?$query" > "$run/Pending.json"
await_log "kind=Job .* name=$job .* active=0 succeeded=1 failed=0"
gate_kubectl get job "$job" -o json > "$run/succeeded.json"
echo "[$(date -Is)] delete $job"
delete_job
submitted=false
await_log "kind=Pod type=DELETED name=$job-"
await_log "kind=Job type=DELETED name=$job "
gate_kubectl get jobs,pods -l "$selector" -o json > "$run/deleted.json"
kill "$pid"
wait "$pid"
pid=
node scripts/kind/check-watch.mjs "$run"
