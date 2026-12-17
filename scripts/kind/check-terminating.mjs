// Replay the two Pods in informer receipt order. Events explain the failure only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const read = file => readFileSync(process.argv[2] + "/" + file, "utf8").trim();
const json = name => JSON.parse(read(name + ".json"));
const worker = "mini-ai-gate-worker";
const gpu = "nvidia.com/gpu";

function jobPod(job, stage) {
    const { items } = json(stage);
    assert.equal(items.length, 1, stage);
    const [pod] = items;
    assert.ok(pod.metadata.ownerReferences.some(ref => ref.uid === job.uid && ref.controller));
    assert.ok(pod.metadata.uid && pod.metadata.name.startsWith(job.name + "-"), job.name);
    const { spec } = pod;
    assert.equal(spec.containers.length, 1);
    assert.equal(spec.containers[0].resources.requests[gpu], "4");
    assert.equal(spec.containers[0].resources.limits[gpu], "4");
    assert.equal(spec.terminationGracePeriodSeconds, 60);
    assert.deepEqual(spec.nodeSelector, { "mini-ai-platform.io/gpu-node": "true" });
    assert.equal(spec.nodeName, worker);
    return pod;
}

const jobs = [json("r1").metadata, json("r2").metadata];
const oldPod = jobPod(jobs[0], "terminal");
const newPod = jobPod(jobs[1], "running");
assert.notEqual(oldPod.metadata.uid, newPod.metadata.uid);
assert.equal(oldPod.status.phase, "Failed");
assert.equal(newPod.status.phase, "Running");

assert.equal(read("watch.err"), "watch ready", "watch failed or reported a gap");
const log = read("watch.log").split("\n").map(line =>
    Object.fromEntries(line.split(" ").map(pair => pair.split("="))));
const pods = log.filter(e => e.kind === "Pod" && jobs.some(job => e.name.startsWith(job.name + "-")));
let lastTime = 0;
for (const e of pods) {
    assert.ok(Date.parse(e.time) >= lastTime, e.time);
    lastTime = Date.parse(e.time);
    const expected = e.name === oldPod.metadata.name ? oldPod : newPod;
    assert.equal(e.name, expected.metadata.name, "unexpected replacement Pod");
    assert.equal(e.uid, expected.metadata.uid);
}
for (const pod of [oldPod, newPod]) {
    const updates = pods.filter(e => e.uid === pod.metadata.uid);
    assert.equal(updates.shift()?.type, "ADDED");
    if (pod === oldPod) assert.equal(updates.pop()?.type, "DELETED");
    for (const e of updates) assert.equal(e.type, "MODIFIED");
}

const firstIndex = (pod, matches) => pods.findIndex(e => e.uid === pod.metadata.uid && matches(e));
const scheduled = pod => pod.status.conditions.find(c => c.type === "PodScheduled");
function checkedUpdateIndex(pod) {
    const index = firstIndex(pod, e => e.resourceVersion === pod.metadata.resourceVersion);
    const e = pods[index];
    assert.equal(e?.type, "MODIFIED", "missing Pod update " + pod.metadata.resourceVersion);
    assert.equal(e.phase, pod.status.phase);
    assert.equal(e.node, pod.spec.nodeName ?? "");
    assert.equal(e.deletionTimestamp, pod.metadata.deletionTimestamp ?? "-");
    assert.equal(e.scheduled, scheduled(pod)?.status);
    return index;
}

const started = firstIndex(oldPod, e => e.phase === "Running" && e.deletionTimestamp === "-");
const terminating = firstIndex(oldPod, e => e.deletionTimestamp !== "-");
const added = firstIndex(newPod, e => e.type === "ADDED");
const stopped = checkedUpdateIndex(oldPod);
const removed = firstIndex(oldPod, e => e.type === "DELETED");
const bound = firstIndex(newPod, e => e.node);
const active = checkedUpdateIndex(newPod);
assert.ok(0 <= started && started < terminating && terminating < added && added < bound && bound <= active,
    "expected old Running → terminating → new ADDED → bound → Running");
assert.ok(terminating < stopped && stopped < removed, "expected old Failed before DELETED");
assert.equal(pods[terminating].phase, "Running");
assert.equal(firstIndex(newPod, e => e.scheduled === "True"), bound);
assert.equal(pods[bound].node, worker);
const deadline = Date.parse(pods[terminating].deletionTimestamp);
const exit = oldPod.status.containerStatuses[0].state.terminated;
assert.equal(exit.exitCode, 137);
assert.ok(Date.parse(exit.finishedAt) >= deadline, "container exited before its grace deadline");
assert.match(read("old.log"), / SIGTERM$/m);
assert.deepEqual(json("cleanup").items, []);

// The list RV is the first binding RV. Check presence independently of watch timing.
const binding = json("binding");
assert.equal(binding.metadata.resourceVersion, pods[bound].resourceVersion);
const placed = binding.items.find(p => p.metadata.uid === newPod.metadata.uid);
assert.equal(placed?.metadata.resourceVersion, pods[bound].resourceVersion);
for (const pod of binding.items) checkedUpdateIndex(pod);
const oldPodAtBinding = binding.items.some(p => p.metadata.uid === oldPod.metadata.uid);
assert.equal(oldPodAtBinding, bound < removed, "binding snapshot disagrees with watch order");
assert.equal(binding.items.length, oldPodAtBinding ? 2 : 1);

const events = json("events").items;
const assigned = events.find(e => e.involvedObject.uid === newPod.metadata.uid && e.reason === "Scheduled");
assert.ok(assigned, "missing Scheduled Event");
const finalFailures = events.filter(e => e.reason === "FailedScheduling");

function checkFailure() {
    const blocked = json("blocked").items;
    assert.equal(blocked.length, 2);
    const terminatingPod = blocked.find(p => p.metadata.uid === oldPod.metadata.uid);
    const pending = blocked.find(p => p.metadata.uid === newPod.metadata.uid);
    assert.ok(terminatingPod && pending, "expected both original Pod UIDs");
    assert.equal(terminatingPod.status.phase, "Running");
    assert.equal(terminatingPod.metadata.deletionGracePeriodSeconds, 60);
    assert.equal(terminatingPod.metadata.deletionTimestamp, pods[terminating].deletionTimestamp);
    const observed = checkedUpdateIndex(terminatingPod);
    assert.ok(terminating <= observed && observed < stopped);
    assert.equal(pending.status.phase, "Pending");
    assert.ok(!pending.spec.nodeName && !pending.metadata.deletionTimestamp);
    const failed = checkedUpdateIndex(pending);
    assert.ok(added < failed && failed < stopped && failed < bound, "failure outside termination");
    const condition = scheduled(pending);
    assert.equal(condition.status, "False");
    assert.equal(condition.reason, "Unschedulable");
    const created = Date.parse(newPod.metadata.creationTimestamp);
    const transition = Date.parse(condition.lastTransitionTime);
    assert.ok(created <= transition && transition < deadline, "condition outside the termination window");

    const failures = json("failure").items;
    assert.ok(failures.length, "missing FailedScheduling Event");
    for (const event of failures) {
        assert.ok(Date.parse(event.firstTimestamp) < deadline, "failure outside the termination window");
        const final = finalFailures.find(e => e.metadata.uid === event.metadata.uid);
        assert.equal(final?.firstTimestamp, event.firstTimestamp, "failure absent or changed in final Events");
        assert.equal(final.message, event.message);
    }
    for (const event of [...failures, ...finalFailures]) {
        assert.equal(event.involvedObject.uid, newPod.metadata.uid);
        assert.equal(event.reason, "FailedScheduling");
        assert.equal(event.reportingComponent, "default-scheduler");
        const time = Date.parse(event.firstTimestamp);
        assert.ok(created <= time && time <= Date.parse(assigned.firstTimestamp), "failure outside the scheduling window");
    }
    for (const message of [condition.message, ...finalFailures.map(e => e.message)]) {
        assert.match(message, /\b2 Insufficient nvidia\.com\/gpu\b/);
        assert.doesNotMatch(message, /Insufficient (cpu|memory)/i);
    }
    return failed;
}

const sequence = [terminating, stopped, removed, bound, active];
if (firstIndex(newPod, e => e.scheduled === "False") >= 0) {
    sequence.push(checkFailure());
} else {
    assert.equal(finalFailures.length, 0, "missing failure notification");
    assert.ok(oldPodAtBinding, "no evidence of a scheduling failure during termination");
}
for (const i of sequence.sort((a, b) => a - b)) {
    const e = pods[i];
    console.log(e.time, e.name, e.type, e.resourceVersion, e.phase, e.node || "-", "scheduled=" + e.scheduled);
}
if (oldPodAtBinding) {
    console.error("FAIL: first binding preceded old Pod DELETED by",
        Date.parse(pods[removed].time) - Date.parse(pods[bound].time), "ms");
    process.exitCode = 2;
} else {
    console.log("PASS: first binding followed old Pod DELETED");
}
