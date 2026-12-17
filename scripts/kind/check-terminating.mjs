// Replay the two Pods in informer receipt order. Events explain the failure only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const read = file => readFileSync(process.argv[2] + "/" + file, "utf8").trim();
const json = name => JSON.parse(read(name + ".json"));
const worker = "mini-ai-gate-worker";
const gpu = "nvidia.com/gpu";
const blocked = json("blocked").items;
assert.equal(blocked.length, 2);

function jobPod(job) {
    const pod = blocked.find(p => p.metadata.ownerReferences.some(ref => ref.uid === job.uid && ref.controller));
    assert.ok(pod && pod.metadata.uid && pod.metadata.name.startsWith(job.name + "-"), job.name);
    const { spec } = pod;
    assert.equal(spec.containers.length, 1);
    assert.equal(spec.containers[0].resources.requests[gpu], "4");
    assert.equal(spec.containers[0].resources.limits[gpu], "4");
    assert.equal(spec.terminationGracePeriodSeconds, 60);
    assert.deepEqual(spec.nodeSelector, { "mini-ai-platform.io/gpu-node": "true" });
    return pod;
}

const jobs = [json("r1").metadata, json("r2").metadata];
const [old, next] = jobs.map(jobPod);
assert.notEqual(old.metadata.uid, next.metadata.uid);
assert.equal(old.status.phase, "Running");
assert.equal(old.spec.nodeName, worker);
assert.equal(old.metadata.deletionGracePeriodSeconds, 60);
const deadline = Date.parse(old.metadata.deletionTimestamp);
assert.ok(deadline);
assert.equal(next.status.phase, "Pending");
assert.ok(!next.spec.nodeName && !next.metadata.deletionTimestamp);
const condition = next.status.conditions.find(c => c.type === "PodScheduled");
assert.equal(condition.status, "False");
assert.equal(condition.reason, "Unschedulable");
const failures = json("failure").items;
assert.ok(failures.length, "missing FailedScheduling Event");
const events = json("events").items;
const assigned = events.find(e => e.involvedObject.uid === next.metadata.uid && e.reason === "Scheduled");
assert.ok(assigned, "missing Scheduled Event");
for (const event of failures) {
    assert.equal(event.involvedObject.uid, next.metadata.uid);
    assert.equal(event.reason, "FailedScheduling");
    assert.equal(event.reportingComponent, "default-scheduler");
    assert.ok(events.some(e => e.metadata.uid === event.metadata.uid), "failure absent from final Events");
    const time = Date.parse(event.firstTimestamp);
    assert.ok(Date.parse(next.metadata.creationTimestamp) <= time && time < deadline &&
        time <= Date.parse(assigned.firstTimestamp), "failure outside the termination window");
}
for (const message of [condition.message, ...failures.map(e => e.message)]) {
    assert.match(message, /\b2 Insufficient nvidia\.com\/gpu\b/);
    assert.doesNotMatch(message, /Insufficient (cpu|memory)/i);
}

function singlePod(stage, original) {
    const { items } = json(stage);
    assert.equal(items.length, 1, stage);
    assert.equal(items[0].metadata.uid, original.metadata.uid, stage);
    return items[0];
}
const terminal = singlePod("terminal", old);
assert.equal(terminal.status.phase, "Failed");
const exit = terminal.status.containerStatuses[0].state.terminated;
assert.equal(exit.exitCode, 137);
assert.ok(Date.parse(exit.finishedAt) >= deadline, "container exited before its grace deadline");
assert.match(read("old.log"), / SIGTERM$/m);
const running = singlePod("running", next);
assert.equal(running.status.phase, "Running");
assert.equal(running.spec.nodeName, worker);

assert.match(read("watch.err"), /^watch ready$/m);
const log = read("watch.log").split("\n").map(line =>
    Object.fromEntries(line.split(" ").map(pair => pair.split("="))));
const pods = log.filter(e => e.kind === "Pod" && jobs.some(job => e.name.startsWith(job.name + "-")));
let lastTime = 0;
for (const e of pods) {
    assert.ok(Date.parse(e.time) >= lastTime, e.time);
    lastTime = Date.parse(e.time);
    const expected = e.name === old.metadata.name ? old : next;
    assert.equal(e.name, expected.metadata.name, "unexpected replacement Pod");
    assert.equal(e.uid, expected.metadata.uid);
}

// Use the first binding, never a later Running update that could hide an early bind.
const first = (pod, matches) => pods.findIndex(e => e.uid === pod.metadata.uid && matches(e));
const atVersion = pod => first(pod, e => e.resourceVersion === pod.metadata.resourceVersion);
const started = first(old, e => e.phase === "Running" && e.deletionTimestamp === "-");
const terminating = first(old, e => e.deletionTimestamp !== "-");
const added = first(next, () => true);
const failed = atVersion(next);
const stopped = atVersion(terminal);
const removed = first(old, e => e.type === "DELETED");
const bound = first(next, e => e.node || e.scheduled === "True");
const active = atVersion(running);
assert.ok(0 <= started && started < terminating && terminating < added && added < failed,
    "expected old Running → terminating → new ADDED → blocked");
assert.ok(terminating <= atVersion(old) && atVersion(old) < stopped && failed < stopped && stopped < removed,
    "expected both Pods before old Failed → DELETED");
assert.ok(failed < bound && bound <= active, "missing binding after the scheduling failure");
assert.equal(pods[terminating].deletionTimestamp, old.metadata.deletionTimestamp);
assert.equal(pods[added].type, "ADDED");
assert.equal(pods[failed].phase, "Pending");
assert.equal(pods[failed].scheduled, "False");
assert.equal(pods[stopped].phase, "Failed");
assert.equal(pods[bound].node, worker);
assert.equal(pods[bound].scheduled, "True");
assert.equal(pods[active].phase, "Running");
assert.deepEqual(json("cleanup").items, []);

// The list RV is the first binding RV. Check presence independently of watch timing.
const binding = json("binding");
assert.equal(binding.metadata.resourceVersion, pods[bound].resourceVersion);
const placed = binding.items.find(p => p.metadata.uid === next.metadata.uid);
assert.equal(placed?.metadata.resourceVersion, pods[bound].resourceVersion);
assert.equal(placed.spec.nodeName, worker);
const present = binding.items.some(p => p.metadata.uid === old.metadata.uid);
assert.equal(present, bound < removed, "binding snapshot disagrees with watch order");
assert.equal(binding.items.length, present ? 2 : 1);
for (const i of [terminating, failed, stopped, removed, bound, active].sort((a, b) => a - b)) {
    const e = pods[i];
    console.log(e.time, e.name, e.type, e.resourceVersion, e.phase, e.node || "-", "scheduled=" + e.scheduled);
}
if (present) {
    console.error("FAIL: first binding preceded old Pod DELETED by",
        Date.parse(pods[removed].time) - Date.parse(pods[bound].time), "ms");
    process.exitCode = 2;
} else {
    console.log("PASS: first binding followed old Pod DELETED");
}
