// Replay the independent kubectl reads against notifications in receipt order.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const run = process.argv[2];
const read = file => readFileSync(`${run}/${file}`, "utf8");
const snapshot = name => JSON.parse(read(name + ".json"));
const log = read("watch.log").trimEnd().split("\n").map(line =>
    Object.fromEntries(line.split(" ").map(pair => pair.split("="))));
let lastTime = 0;
for (const event of log) {
    assert.ok(Date.parse(event.time) >= lastTime, `out of order: ${event.time}`);
    lastTime = Date.parse(event.time);
    assert.ok(["ADDED", "MODIFIED", "DELETED"].includes(event.type));
    assert.ok(["Node", "Job", "Pod"].includes(event.kind));
    assert.ok(event.name && event.resourceVersion);
}

// resourceVersion is opaque. Compare for equality, never sort by it.
function sequence(kind, name) {
    const events = log.filter(e => e.kind === kind && e.name === name);
    return fields => {
        const index = events.findIndex(e => Object.entries(fields).every(([key, value]) => e[key] === value));
        assert.ok(index >= 0, `missing or out of order: ${kind} ${name} ${JSON.stringify(fields)}`);
        console.log("OK", kind, name, events[index].type, events[index].resourceVersion);
        events.splice(0, index + 1);
    };
}

const gpu = "nvidia.com/gpu";
const baseline = snapshot("before");
assert.equal(baseline.status.capacity[gpu], "2");
assert.equal(baseline.status.allocatable[gpu], "2");
const node = sequence("Node", baseline.metadata.name);
for (const count of ["3", "2"]) {
    for (const stage of ["patch", "gpu"]) {
        const { metadata, status } = snapshot(`${stage}-${count}`);
        assert.equal(metadata.uid, baseline.metadata.uid);
        assert.equal(status.capacity[gpu], count);
        if (stage === "gpu") assert.equal(status.allocatable[gpu], count);
        node({ type: "MODIFIED", resourceVersion: metadata.resourceVersion, capacity: count, allocatable: status.allocatable[gpu] });
    }
}

const created = snapshot("created").metadata;
const job = sequence("Job", created.name);
job({ type: "ADDED", resourceVersion: created.resourceVersion });
for (const stage of ["active", "succeeded"]) {
    const { metadata, status } = snapshot(stage);
    assert.equal(metadata.uid, created.uid);
    const counts = [status.active ?? 0, status.succeeded ?? 0, status.failed ?? 0];
    assert.deepEqual(counts, stage === "active" ? [1, 0, 0] : [0, 1, 0]);
    const [active, succeeded, failed] = counts.map(String);
    job({ type: "MODIFIED", resourceVersion: metadata.resourceVersion, active, succeeded, failed });
}
job({ type: "DELETED" });

const pending = snapshot("Pending").items[0];
assert.ok(pending.metadata.ownerReferences.some(ref => ref.uid === created.uid));
const pod = sequence("Pod", pending.metadata.name);
for (const phase of ["Pending", "Running", "Succeeded"]) {
    const { items } = snapshot(phase);
    assert.equal(items.length, 1);
    const { metadata, spec, status } = items[0];
    assert.equal(metadata.uid, pending.metadata.uid);
    assert.equal(status.phase, phase);
    pod({ resourceVersion: metadata.resourceVersion, phase, node: spec.nodeName ?? "" });
}
pod({ type: "DELETED", phase: "Succeeded" });
assert.deepEqual(snapshot("deleted").items, []);
