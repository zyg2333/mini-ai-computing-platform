#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/gate.bash"
use_gate_credentials

# Evaluate a single snapshot so checks cannot accidentally mix node versions.
gate_kubectl get nodes -o json | node -e '
    const nodes = JSON.parse(require("node:fs").readFileSync(0, "utf8")).items;
    const cluster = process.argv[1];
    const expected = new Map([
        [cluster + "-control-plane", null],
        [cluster + "-worker", "4"],
        [cluster + "-worker2", "2"],
    ]);
    const controlRole = "node-role.kubernetes.io/control-plane";
    const gpu = "nvidia.com/gpu";
    let valid = nodes.length === expected.size;

    for (const {metadata, spec, status} of nodes) {
        const {name, labels = {}} = metadata;
        const count = expected.get(name);
        const control = Object.hasOwn(labels, controlRole);
        const label = labels["mini-ai-platform.io/gpu-node"];
        const ready = status.conditions?.find(c => c.type === "Ready")?.status;
        const capacity = status.capacity?.[gpu];
        const allocatable = status.allocatable?.[gpu];
        const taints = spec.taints ?? [];
        const matches = count === null
            ? control && label === undefined && !capacity && !allocatable &&
              taints.some(t => t.key === controlRole && t.effect === "NoSchedule")
            : !control && label === "true" && capacity === count && allocatable === count;
        const ok = expected.delete(name) && ready === "True" && matches;
        valid &&= ok;
        console.log(ok ? "OK" : "FAIL", name, "Ready=" + ready, "control=" + control,
            "gpu-node=" + (label ?? "-"), "capacity=" + (capacity ?? "-"),
            "allocatable=" + (allocatable ?? "-"), "taints=" + JSON.stringify(taints));
    }
    for (const name of expected.keys()) console.error("Missing node", name);
    if (!valid) process.exitCode = 1;
' "$cluster"
