#!/usr/bin/env bash
# Check that a real run passes and damaged copies of its watch stream fail.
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
cp "$run"/*.json "$tmp/"
node scripts/kind/check-watch.mjs "$run"
job=$(node -p 'require("./" + process.argv[1] + "/created.json").metadata.name' "$run")
result=0
for change in \
    '/kind=Pod type=ADDED /d' \
    '/phase=Running /s/type=MODIFIED/type=DELETED/' \
    '/kind=Job type=ADDED /s/active=0/active=5/' \
    "0,/name=$job .*active=1 /s/active=1 succeeded=0 failed=0/active=1 succeeded=0 failed=1/" \
    '/kind=Pod type=ADDED /s/node=[^ ]*/node=wrong-node/' \
    '/kind=Node .*capacity=3 allocatable=2$/{p;s/type=MODIFIED/type=DELETED/;}' \
    '/capacity=3 allocatable=3/d' \
    '/kind=Pod type=DELETED /d'; do
    sed "$change" "$run/watch.log" > "$tmp/watch.log"
    if node scripts/kind/check-watch.mjs "$tmp" > "$tmp/result" 2>&1; then
        echo "Unexpected pass: $change" >&2
        result=1
    else
        grep -q AssertionError "$tmp/result"
        echo "Rejected: $change"
    fi
done
exit "$result"
