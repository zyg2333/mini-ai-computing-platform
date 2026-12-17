#!/usr/bin/env bash
# Replay the last two snapshots of a successful scheduling run, without writes to the cluster.
set -euo pipefail
source "$(dirname "$0")/gate.bash"
cd "$(dirname "$0")/../.."
if [[ $# != 1 || ! $1 =~ ^[0-9]{3,}$ ]]; then
    echo "Usage: $0 COMPLETED_RUN_NUMBER" >&2
    exit 1
fi
run=".local/reports/k8s-gate/$1"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp "$run"/{one.job,fragment.job,fragmented.pods,fragmented.events,rechecked.pods,rechecked.events,rechecked.nodes}.json "$tmp/"
mv "$tmp/one.job.json" "$tmp/renamed.job.json"

check() {
    local result=0
    node scripts/kind/check-scheduling.mjs "$tmp" "$cluster" rechecked fragmented \
        renamed:1:worker fragment:4:pending-again || result=$?
    echo "expected=$1 actual=$result"
    [[ $result == "$1" ]]
}

check 0
# Reusing the first failure is not evidence of a second scheduling attempt.
cp "$tmp/fragmented.events.json" "$tmp/rechecked.events.json"
check 2

# A new Pod under the same Job must fail even if the case name changed.
cp "$run/rechecked.events.json" "$tmp/"
node --input-type=module - "$tmp" <<'NODE'
import { readFileSync, writeFileSync } from "node:fs";
const read = file => JSON.parse(readFileSync(process.argv[2] + "/" + file));
const job = read("renamed.job.json");
const pods = read("rechecked.pods.json");
const pod = pods.items.find(p => p.metadata.ownerReferences?.some(o => o.uid === job.metadata.uid));
pod.metadata.uid = "replacement";
writeFileSync(process.argv[2] + "/rechecked.pods.json", JSON.stringify(pods));
NODE
check 1 2>"$tmp/replaced.log"
grep -Fq "Job Pod was replaced" "$tmp/replaced.log"
echo "PASS: new failure accepted, stale Event retried, replacement Pod rejected"
