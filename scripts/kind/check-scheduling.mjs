// Check one captured PodList. Exit 2 only for states worth polling again.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const [run, stage, ...expected] = process.argv.slice(2);
const read = file => JSON.parse(readFileSync(`${run}/${file}.json`, "utf8"));
const pods = read(`${stage}.pods`).items;
const gpu = "nvidia.com/gpu";
const workers = new Map([["mini-ai-gate-worker", 4], ["mini-ai-gate-worker2", 2]]);
const expectedUsage = new Map();

function parseExpectation(value) {
    const fields = /^([a-z]+):(\d+):(worker2?|either|pending)$/.exec(value);
    assert.ok(fields, `Expected JOB:GPU:TARGET, got ${value}`);
    const [, key, count, target] = fields;
    return { key, count, target };
}

function checkAllocation() {
    const nodes = read(`${stage}.nodes`).items;
    assert.equal(nodes.length, 3);
    for (const { metadata: { name }, spec, status } of nodes) {
        const capacity = workers.get(name) ?? 0;
        assert.equal(Number(status.capacity[gpu] ?? 0), capacity, name);
        assert.equal(Number(status.allocatable[gpu] ?? 0), capacity, name);
        if (workers.has(name)) assert.deepEqual(spec.taints ?? [], [], name);

        let requests = 0;
        for (const pod of pods) {
            if (pod.spec.nodeName !== name || ["Succeeded", "Failed"].includes(pod.status.phase)) continue;
            // These experiments have no GPU init containers. Reject interference.
            for (const c of pod.spec.initContainers ?? []) assert.ok(!c.resources.requests?.[gpu], pod.metadata.name);
            for (const c of pod.spec.containers) requests += Number(c.resources.requests?.[gpu] ?? 0);
        }
        console.log(name, `GPU requests=${requests}/${capacity} free=${capacity - requests}`);
        assert.ok(requests <= capacity, `GPU overcommit on ${name}`);
        assert.equal(requests, expectedUsage.get(name) ?? 0, name);
    }
}

function gpuBlocked({ metadata, spec, status }) {
    assert.equal(status.phase, "Pending", metadata.name);
    assert.ok(!spec.nodeName, `${metadata.name} unexpectedly assigned to ${spec.nodeName}`);
    const scheduled = status.conditions?.find(c => c.type === "PodScheduled");
    if (!scheduled) return false;
    assert.equal(scheduled.status, "False");
    assert.equal(scheduled.reason, "Unschedulable");
    const failures = read(`${stage}.events`).items.filter(e =>
        e.involvedObject.uid === metadata.uid && e.reason === "FailedScheduling");
    if (!failures.length) return false;
    const messages = failures.map(event => event.message);
    console.log(metadata.name, "FailedScheduling:", ...messages);
    // Both workers must reject the request. The control plane has its own taint.
    for (const reason of [scheduled.message, ...messages]) {
        assert.match(reason, /\b2 Insufficient nvidia\.com\/gpu\b/);
        assert.doesNotMatch(reason, /Insufficient (cpu|memory)|image/i);
    }
    return true;
}

for (const { key, count, target } of expected.map(parseExpectation)) {
    const job = read(`${key}.job`).metadata;
    const belongsToJob = p => p.metadata.ownerReferences?.some(ref => ref.uid === job.uid);
    const owned = pods.filter(belongsToJob);
    if (!owned.length) {
        console.log(job.name, "waiting for Pod");
        process.exitCode = 2;
        continue;
    }
    assert.equal(owned.length, 1, job.name);
    const [{ metadata, spec: pod, status }] = owned;
    console.log(metadata.name, status.phase, pod.nodeName ?? "-");
    const initial = { one: "full", fragment: "fragmented" }[key];
    if (initial && stage !== initial) {
        const blocked = read(`${initial}.pods`).items.find(belongsToJob);
        assert.equal(metadata.uid, blocked.metadata.uid, "Pending Pod was replaced");
    }
    assert.equal(pod.containers[0].resources.requests?.[gpu] ?? "0", count, metadata.name);
    assert.ok(!metadata.deletionTimestamp && !["Failed", "Succeeded"].includes(status.phase), metadata.name);
    if (target === "pending") {
        if (!gpuBlocked(owned[0])) process.exitCode = 2;
        continue;
    }
    if (pod.nodeName) {
        assert.ok(workers.has(pod.nodeName), pod.nodeName);
        if (target !== "either") assert.equal(pod.nodeName, "mini-ai-gate-" + target);
        expectedUsage.set(pod.nodeName, (expectedUsage.get(pod.nodeName) ?? 0) + Number(count));
    }
    if (!pod.nodeName || status.phase !== "Running") process.exitCode = 2;
}

checkAllocation();
