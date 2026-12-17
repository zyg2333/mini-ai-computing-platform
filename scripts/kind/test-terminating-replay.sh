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
reject binding.json 's/"resourceVersion":"[^"]*"/"resourceVersion":"wrong"/g'
reject watch.err '$a pods watch lost continuity: relist required'
reject watch.log '/kind=Pod .*deletionTimestamp=[0-9]/s/phase=Running/phase=Failed/'
reject binding.json 's/"status":"True"/"status":"False"/g'
if [[ -f "$run/blocked.json" ]]; then
    reject failure.json 's|Insufficient nvidia.com/gpu|Insufficient cpu|g'
    reject failure.json 's/"firstTimestamp": "[^"]*"/"firstTimestamp": "1970-01-01T00:00:00Z"/'
    reject events.json 's|Insufficient nvidia.com/gpu|Insufficient cpu|g'
    reject blocked.json 's/"lastTransitionTime": "[^"]*"/"lastTransitionTime": "1970-01-01T00:00:00Z"/g'
    reject watch.log '/kind=Pod .*scheduled=False/s/type=MODIFIED/type=DELETED/'

    # Exercise PASS independently of the real outcome. In the copy, deliver
    # the bound Pod updates after deletion and remove the old Pod at binding.
    node - "$tmp" <<'NODE'
const fs = require("node:fs");
process.chdir(process.argv[2]);
const uid = JSON.parse(fs.readFileSync("running.json")).items[0].metadata.uid;
const binding = JSON.parse(fs.readFileSync("binding.json"));
binding.items = binding.items.filter(p => p.metadata.uid === uid);
fs.writeFileSync("binding.json", JSON.stringify(binding));
const lines = fs.readFileSync("watch.log", "utf8").trimEnd().split("\n");
const bound = line => line.includes(" uid=" + uid + " ") && line.includes(" scheduled=True");
const before = lines.filter(line => !bound(line));
const last = Date.parse(before.at(-1).split(" ")[0].slice(5));
const after = lines.filter(bound).map((line, i) =>
    line.replace(/^time=\S+/, "time=" + new Date(last + i + 1).toISOString()));
fs.writeFileSync("watch.log", [...before, ...after].join("\n"));
NODE
    node scripts/kind/check-terminating.mjs "$tmp" > "$tmp/result"
    grep -qF 'PASS: first binding followed old Pod DELETED' "$tmp/result"
    echo "PASS: synthetic deletion before binding accepted"
    cp "$run"/{watch.log,binding.json} "$tmp/"
fi

# A binding snapshot containing both Pods is a counterexample even if the
# scheduler never reported a failure. Simulate that case only in the copy.
if [[ $(node -p 'require("./"+process.argv[1]).items.length' "$run/binding.json") == 2 ]]; then
    [[ $result == 2 ]]
    sed '/kind=Pod .*name=.*-r2-.* scheduled=False/d' "$run/watch.log" > "$tmp/watch.log"
    node -e 'const events = require("./"+process.argv[1]);
        events.items = events.items.filter(e => e.reason !== "FailedScheduling");
        console.log(JSON.stringify(events))' "$run/events.json" > "$tmp/events.json"
    if [[ -f "$tmp/blocked.json" ]]; then
        mkdir "$tmp/unused"
        mv "$tmp"/{blocked,failure}.json "$tmp/unused/"
    fi
    status=0
    node scripts/kind/check-terminating.mjs "$tmp" > "$tmp/result" 2>&1 || status=$?
    [[ $status == 2 ]]
    grep -qF 'FAIL: first binding preceded' "$tmp/result"
    echo "Confirmed direct binding is also rejected"
fi
