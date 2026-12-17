#!/usr/bin/env bash
# Manual condition 4 experiment. Only the gate's log drives the observations.
set -euo pipefail
source "$(dirname "$0")/gate.bash"

if [[ $# != 1 || ! $1 =~ ^[0-9]{3,}$ ]]; then
    echo "Usage: $0 RUN_NUMBER" >&2
    exit 1
fi
cd "$(dirname "$0")/../.."
run=".local/reports/k8s-gate/$1"
mkdir -p .local/reports/k8s-gate
mkdir "$run"
exec > >(trap '' INT TERM; exec tee "$run/run.log") 2>&1
echo "[$(date -Is)] $0 $1"
git rev-parse HEAD
git status --short -- cmd/k8s-gate go.mod go.sum scripts/kind
sha256sum cmd/k8s-gate/*.go go.mod go.sum scripts/kind/{test-watch.sh,check-watch.mjs,gate.bash}
scripts/kind/verify.sh

gate_tmp=$(mktemp -d)
trap 'rm -rf "$gate_tmp"' EXIT
go build -o "$gate_tmp/k8s-gate" ./cmd/k8s-gate
use_gate_credentials "$gate_tmp"
task=$(node -p 'crypto.randomUUID()')
job="mini-ai-t$task-r1"
selector="mini-ai-platform.io/task-id=$task,mini-ai-platform.io/managed-by=mini-ai-gate"
log=$run/watch.log
restore=false
submitted=false

patch_gpu() {
    gate_kubectl patch node "$worker2" --subresource=status --type=merge \
        --patch '{"status":{"capacity":{"nvidia.com/gpu":"'"$1"'"}}}' -o json
}

cleanup() {
    local result=$?
    trap '' INT TERM
    if [[ -n ${pid:-} ]]; then
        kill "$pid" 2>/dev/null || true
        wait "$pid" || result=1
    fi
    if $submitted; then
        gate_kubectl delete jobs -l "$selector" --cascade=foreground --timeout=60s || result=1
    fi
    if $restore; then
        scripts/kind/setup-gpu.sh || result=1
    fi
    rm -rf "$gate_tmp"
    echo "[$(date -Is)] Run ${run##*/} exit $result"
    exit "$result"
}

await_log() {
    local deadline=$((SECONDS + 60)) file=${2:-$log}
    until grep -Em1 "$1" "$file"; do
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
    patch_gpu "$count" > "$run/patch-$count.json"
    await_log "kind=Node type=MODIFIED name=$worker2 .* capacity=$count allocatable=$count$"
    gate_kubectl get node "$worker2" -o json > "$run/gpu-$count.json"
done
scripts/kind/verify.sh
restore=false

cat > "$run/job.yaml" <<EOF
apiVersion: batch/v1
kind: Job
metadata:
  name: $job
  namespace: $cluster
  labels: &ownership
    mini-ai-platform.io/managed-by: mini-ai-gate
    mini-ai-platform.io/task-id: "$task"
    mini-ai-platform.io/round: "1"
spec:
  backoffLimit: 0
  template:
    metadata:
      labels: *ownership
    spec:
      nodeSelector:
        mini-ai-platform.io/gpu-node: "true"
      restartPolicy: Never
      containers:
        - name: short
          image: busybox@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5
          imagePullPolicy: Never
          command: ["sleep", "5"]
EOF
echo "[$(date -Is)] create $job"
submitted=true
gate_kubectl create -f "$run/job.yaml" -o json > "$run/created.json"
for phase in Pending Running Succeeded; do
    await_log "kind=Pod .* name=$job-[^ ]+ .* phase=$phase "
    gate_kubectl get pods -l "$selector" -o json > "$run/$phase.json"
    if [[ $phase == Running ]]; then
        await_log "kind=Job .* name=$job .* active=1 succeeded=0 failed=0"
        gate_kubectl get job "$job" -o json > "$run/active.json"
    fi
done
await_log "kind=Job .* name=$job .* active=0 succeeded=1 failed=0"
gate_kubectl get job "$job" -o json > "$run/succeeded.json"
echo "[$(date -Is)] delete $job"
gate_kubectl delete jobs -l "$selector" --cascade=foreground --timeout=60s
submitted=false
await_log "kind=Pod type=DELETED name=$job-"
await_log "kind=Job type=DELETED name=$job "
gate_kubectl get jobs,pods -l "$selector" -o json > "$run/deleted.json"
kill "$pid"
wait "$pid"
pid=
node scripts/kind/check-watch.mjs "$run"
