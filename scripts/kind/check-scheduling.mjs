// Check one captured PodList. Exit 2 only for states worth polling again.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const [run, cluster, stage, previousStage, ...expected] = process.argv.slice(2);
const read = file => JSON.parse(readFileSync(`${run}/${file}.json`, "utf8"));
const pods = read(`${stage}.pods`).items;
const previousPods = previousStage ? read(`${previousStage}.pods`).items : [];
const gpu = "nvidia.com/gpu";
const workers = new Map([[`${cluster}-worker`, 4], [`${cluster}-worker2`, 2]]);
const expectedUsage = new Map();
const finished = pod => ["Succeeded", "Failed"].includes(pod.status.phase);

function parseExpectation(value) {
    const fields = /^([a-z]+):(\d+):(worker2?|either|pending|pending-again)$/.exec(value);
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
            if (pod.spec.nodeName !== name || finished(pod)) continue;
            // These experiments have no GPU init containers. Reject interference.
            for (const c of pod.spec.initContainers ?? []) assert.ok(!c.resources.requests?.[gpu], pod.metadata.name);
            for (const c of pod.spec.containers) requests += Number(c.resources.requests?.[gpu] ?? 0);
        }
        console.log(name, `GPU requests=${requests}/${capacity} free=${capacity - requests}`);
        assert.ok(requests <= capacity, `GPU overcommit on ${name}`);
        assert.equal(requests, expectedUsage.get(name) ?? 0, name);
    }
}

function schedulingFailures(snapshot, podUID) {
    return read(`${snapshot}.events`).items.filter(e =>
        e.involvedObject.uid === podUID && e.reason === "FailedScheduling");
}

function gpuBlocked({ metadata, spec, status }, again) {
    assert.equal(status.phase, "Pending", metadata.name);
    assert.ok(!spec.nodeName, `${metadata.name} unexpectedly assigned to ${spec.nodeName}`);
    const scheduled = status.conditions?.find(c => c.type === "PodScheduled");
    if (!scheduled) return false;
    assert.equal(scheduled.status, "False");
    assert.equal(scheduled.reason, "Unschedulable");
    const failures = schedulingFailures(stage, metadata.uid);
    if (!failures.length) return false;
    const messages = failures.map(event => event.message);
    console.log(metadata.name, "FailedScheduling:", ...messages);
    // Both workers must reject the request. The control plane has its own taint.
    for (const reason of [scheduled.message, ...messages]) {
        assert.match(reason, /\b2 Insufficient nvidia\.com\/gpu\b/);
        assert.doesNotMatch(reason, /Insufficient (cpu|memory)/i);
    }
    if (again) {
        // A retry can update an aggregated Event or produce a new one.
        const count = event => event.series?.count ?? event.count ?? 1;
        const before = new Map(schedulingFailures(previousStage, metadata.uid)
            .map(event => [event.metadata.uid, count(event)]));
        assert.ok(before.size, "Missing initial scheduling failure for this Pod");
        const retried = failures.some(event => count(event) > (before.get(event.metadata.uid) ?? 0));
        if (!retried) console.log(metadata.name, "waiting for another scheduling failure");
        return retried;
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
    const [pod] = owned;
    const { metadata, spec, status } = pod;
    console.log(metadata.name, status.phase, spec.nodeName ?? "-");
    const previous = previousPods.find(belongsToJob);
    if (previous) assert.equal(metadata.uid, previous.metadata.uid, "Job Pod was replaced");
    assert.equal(spec.containers[0].resources.requests?.[gpu] ?? "0", count, metadata.name);
    assert.ok(!metadata.deletionTimestamp && !finished(pod), metadata.name);
    if (target === "pending" || target === "pending-again") {
        if (!gpuBlocked(pod, target === "pending-again")) process.exitCode = 2;
        continue;
    }
    if (spec.nodeName) {
        assert.ok(workers.has(spec.nodeName), spec.nodeName);
        if (target !== "either") assert.equal(spec.nodeName, `${cluster}-${target}`);
        expectedUsage.set(spec.nodeName, (expectedUsage.get(spec.nodeName) ?? 0) + Number(count));
    }
    if (!spec.nodeName || status.phase !== "Running") process.exitCode = 2;
}

checkAllocation();
