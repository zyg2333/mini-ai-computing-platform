#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/gate.bash"
gate_tmp=$(mktemp -d)
trap 'rm -rf "$gate_tmp"' EXIT
use_gate_credentials "$gate_tmp"

# Ready and GPU counts can still describe the previous kubelet after a restart.
starts=$(docker inspect --type container --format '{{.Name}} {{.State.StartedAt}}' "${workers[@]}")

# Evaluate a single snapshot so checks cannot accidentally mix node versions.
gate_kubectl get nodes -o json | node -e '
    const nodes = JSON.parse(require("node:fs").readFileSync(0, "utf8")).items;
    const cluster = process.argv[1];
    const starts = new Map(process.argv[2].split("\n").map(line => line.slice(1).split(" ")));
    const expected = new Map([
        [cluster + "-control-plane", null],
        [cluster + "-worker", "4"],
        [cluster + "-worker2", "2"],
    ]);
    const controlRole = "node-role.kubernetes.io/control-plane";
    const gpu = "nvidia.com/gpu";
    let valid = nodes.length === expected.size;
    let pending = false;

    for (const {metadata, spec, status} of nodes) {
        const {name, labels = {}} = metadata;
        const count = expected.get(name);
        const control = Object.hasOwn(labels, controlRole);
        const label = labels["mini-ai-platform.io/gpu-node"];
        const ready = status.conditions?.find(c => c.type === "Ready");
        const started = starts.get(name);
        const fresh = count === null || Date.parse(ready?.lastHeartbeatTime) > Date.parse(started);
        const capacity = status.capacity?.[gpu];
        const allocatable = status.allocatable?.[gpu];
        const taints = spec.taints ?? [];
        const matches = count === null
            ? control && label === undefined && !capacity && !allocatable &&
              taints.some(t => t.key === controlRole && t.effect === "NoSchedule")
            : !control && label === "true" && capacity === count && allocatable === count;
        const ok = expected.delete(name) && ready?.status === "True" && fresh && matches;
        if (started && (!fresh || ready?.status !== "True")) pending = true;
        valid &&= ok;
        console.log(ok ? "OK" : "FAIL", name, "Ready=" + ready?.status, "control=" + control,
            "gpu-node=" + (label ?? "-"), "capacity=" + (capacity ?? "-"),
            "allocatable=" + (allocatable ?? "-"), "taints=" + JSON.stringify(taints),
            "heartbeat=" + ready?.lastHeartbeatTime, "started=" + (started ?? "-"));
    }
    for (const name of expected.keys()) console.error("Missing node", name);
    // Only a worker still reporting old or non-Ready status warrants a retry.
    if (!valid) process.exitCode = pending ? 2 : 1;
' "$cluster" "$starts"
