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

// A heartbeat or status update can produce a new version with unchanged fields.
// Check the entire observed state history, then match the sampled versions.
function expectNotifications(kind, name, fields, allowedHistories) {
    const events = log.filter(e => e.kind === kind && e.name === name);
    if (kind === "Node") {
        for (const e of events) assert.equal(e.type, "MODIFIED", `Node ${e.resourceVersion}`);
    } else {
        assert.equal(events[0]?.type, "ADDED", `missing initial ${kind} notification`);
        assert.equal(events.at(-1)?.type, "DELETED", `missing final ${kind} notification`);
        for (const e of events.slice(1, -1)) assert.equal(e.type, "MODIFIED", `${kind} ${e.resourceVersion}`);
    }
    const states = events.map(e => fields.map(key => e[key]).join("/"));
    const history = states.filter((state, i) => state !== states[i - 1]).join(" ");
    assert.ok(allowedHistories.includes(history), `unexpected ${kind} transitions: ${history}`);
    assert.equal(new Set(events.map(e => e.resourceVersion)).size, events.length, `duplicate ${kind} version`);
    // resourceVersion is opaque. Compare for equality, never sort by it.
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
const expectNode = expectNotifications("Node", baseline.metadata.name, ["capacity", "allocatable"],
    ["3/2 3/3 2/3 2/2", "2/2 3/2 3/3 2/3 2/2"]);
for (const count of ["3", "2"]) {
    for (const stage of ["patch", "gpu"]) {
        const { metadata, status } = snapshot(`${stage}-${count}`);
        assert.equal(metadata.uid, baseline.metadata.uid);
        assert.equal(status.capacity[gpu], count);
        if (stage === "gpu") assert.equal(status.allocatable[gpu], count);
        expectNode({ resourceVersion: metadata.resourceVersion, capacity: count, allocatable: status.allocatable[gpu] });
    }
}

const created = snapshot("created").metadata;
// A Job may clear active before it increments succeeded.
const expectJob = expectNotifications("Job", created.name, ["active", "succeeded", "failed"],
    ["0/0/0 1/0/0 0/0/0 0/1/0", "0/0/0 1/0/0 0/1/0"]);
for (const [stage, expected] of Object.entries({ created: [0, 0, 0], active: [1, 0, 0], succeeded: [0, 1, 0] })) {
    const { metadata, status } = snapshot(stage);
    assert.equal(metadata.uid, created.uid);
    const counts = [status.active ?? 0, status.succeeded ?? 0, status.failed ?? 0];
    assert.deepEqual(counts, expected);
    if (stage === "succeeded") assert.ok(status.conditions.some(c => c.type === "Complete" && c.status === "True"));
    const [active, succeeded, failed] = counts.map(String);
    const type = stage === "created" ? "ADDED" : "MODIFIED";
    expectJob({ type, resourceVersion: metadata.resourceVersion, active, succeeded, failed });
}
expectJob({ type: "DELETED", active: "0", succeeded: "1", failed: "0" });

const pending = snapshot("Pending").items[0];
assert.ok(pending.metadata.ownerReferences.some(ref => ref.uid === created.uid));
const assigned = snapshot("Running").items[0].spec.nodeName;
assert.ok(assigned);
const expectPod = expectNotifications("Pod", pending.metadata.name, ["phase", "node"],
    [`Pending/ Pending/${assigned} Running/${assigned} Succeeded/${assigned}`]);
for (const phase of ["Pending", "Running", "Succeeded"]) {
    const { items } = snapshot(phase);
    assert.equal(items.length, 1);
    const { metadata, spec, status } = items[0];
    assert.equal(metadata.uid, pending.metadata.uid);
    assert.equal(status.phase, phase);
    // The Pending read can match the initial ADDED or a later MODIFIED.
    expectPod({ resourceVersion: metadata.resourceVersion, phase, node: spec.nodeName ?? "" });
}
expectPod({ type: "DELETED", phase: "Succeeded" });
assert.deepEqual(snapshot("deleted").items, []);
