// Recheck the saved API objects without a cluster.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { blockerStartedAt, controlledBy, runningContainer, runKey, worker } from "./design-pod.mjs";

const [, , report, stage] = process.argv;
const read = name => readFileSync(report + "/" + name, "utf8").trim();
const json = name => JSON.parse(read(name + ".json"));

function assertJobPod(pod, job, expectedGPUs) {
    assert.ok(job.metadata.uid && pod.metadata.uid);
    assert.ok(controlledBy(pod, job.metadata.uid));
    assert.equal(pod.metadata.labels[runKey], job.metadata.labels[runKey]);
    assert.equal(pod.spec.containers[0].resources.requests["nvidia.com/gpu"], expectedGPUs);
}

function readEvents(file) {
    const history = read(file).split("\n").map(line => JSON.parse(line));
    let previous = 0;
    for (const { time } of history) {
        assert.ok(Date.parse(time) >= previous, "missing or out-of-order observation time in " + file);
        previous = Date.parse(time);
    }
    return history;
}

function podHistory(job, expectedGPUs, { singlePod = true } = {}) {
    const before = json(stage + ".before");
    assert.deepEqual(before.items, []);
    assert.ok(before.metadata.resourceVersion, "missing pre-create resourceVersion");
    const history = readEvents(stage + ".pods.jsonl");
    for (const { object: pod } of history) assertJobPod(pod, job, expectedGPUs);
    const byPod = Map.groupBy(history, event => event.object.metadata.uid);
    if (singlePod) assert.equal(byPod.size, 1, "unexpected replacement Pod");
    for (const events of byPod.values()) {
        assert.equal(events[0].type, "ADDED");
        assert.equal(events.at(-1).type, "DELETED");
        for (const event of events.slice(1, -1)) assert.equal(event.type, "MODIFIED");
    }
    return history;
}

function deadline(job) {
    const blocker = json("blocker.running");
    assertJobPod(blocker, json("blocker.created"), "4");
    assert.equal(blocker.metadata.labels[runKey], job.metadata.labels[runKey], "blocker from another run");
    assert.equal(blocker.spec.nodeName, worker);
    const startedAt = blockerStartedAt(blocker);
    assert.ok(startedAt, "Insufficient evidence: missing running 4-GPU holder or its start time");
    assert.ok(Date.parse(startedAt) <= Date.parse(job.metadata.creationTimestamp),
        "4-GPU blocker started after S1 creation");
    const final = json("deadline.final");
    assert.equal(final.metadata.uid, job.metadata.uid);
    const { startTime, conditions = [] } = final.status;
    const initial = json("deadline.start");
    assert.equal(initial.metadata.uid, job.metadata.uid);
    assert.equal(startTime, initial.status.startTime);
    const failures = conditions.filter(c => c.status === "True" && c.reason === "DeadlineExceeded" &&
        ["FailureTarget", "Failed"].includes(c.type));
    failures.sort((a, b) => Date.parse(a.lastTransitionTime) - Date.parse(b.lastTransitionTime));
    const failed = conditions.find(c => c.type === "Failed" && c.status === "True");
    // On timeout the driver saves the Job and stops watching before cleanup deletes the Pod.
    assert.ok(failures.length, "FAIL deadline: no DeadlineExceeded failure condition");
    const history = podHistory(job, "4");
    assert.ok(history.some(e => e.object.status.phase === "Pending"), "missing Pending observation");
    for (const { object: pod } of history) assert.ok(!pod.spec.nodeName, "FAIL deadline: Pod was bound");

    const first = failures[0];
    const seconds = (Date.parse(first.lastTransitionTime) - Date.parse(startTime)) / 1000;
    console.log("startTime=%s first=%s at=%s elapsed=%ds Failed=True at=%s",
        startTime, first.type, first.lastTransitionTime, seconds, failed?.lastTransitionTime);
    assert.ok(seconds >= 110 && seconds <= 130, "FAIL deadline: outside 120 ± 10s");
    assert.ok(Number.isFinite(Date.parse(failed?.lastTransitionTime)), "missing Failed=True time");
    assert.equal(failed.reason, "DeadlineExceeded", "Inconsistent evidence: unexpected Failed=True reason");
    console.log("PASS deadline: Pod never bound, Job failed with DeadlineExceeded");
}

function grace(job) {
    const history = podHistory(job, "4");
    const { requestedAt, uid } = json("grace.delete");
    assert.equal(uid, job.metadata.uid);
    assert.ok(Number.isFinite(Date.parse(requestedAt)), "missing deletion request time");
    const running = history.find(e => runningContainer(e.object, "task"));
    assert.ok(running && running.time <= requestedAt, "Pod not running before deletion");
    const marked = history.find(e => e.object.metadata.deletionTimestamp);
    assert.ok(marked && requestedAt <= marked.time, "missing deletion mark after request");
    const { deletionTimestamp, deletionGracePeriodSeconds } = marked.object.metadata;
    const exit = history.map(e => e.object.status.containerStatuses?.find(c => c.name === "task")?.state?.terminated)
        .find(Boolean);
    assert.ok(exit?.finishedAt && Number.isInteger(exit.exitCode), "missing termination status");
    const disappeared = history.at(-1).time;
    const delta = (Date.parse(exit.finishedAt) - Date.parse(deletionTimestamp)) / 1000;
    console.log({ requestedAt, firstObserved: marked.time, deletionGracePeriodSeconds, deletionTimestamp,
        finishedAt: exit.finishedAt, exitCode: exit.exitCode, disappeared, delta,
        elapsedMs: Date.parse(disappeared) - Date.parse(requestedAt) });
    assert.equal(deletionGracePeriodSeconds, 5);
    assert.equal(exit.exitCode, 137);
    assert.ok(Math.abs(delta) <= 3, "FAIL grace: finishedAt outside ±3s of deletionTimestamp");
    console.log("PASS grace: 5s, exit 137, finished within 3s of the grace deadline");
}

function ttl(job) {
    const history = podHistory(job, "2", { singlePod: false });
    const held = json("ttl.hold");
    assert.notEqual(held.job, null, "FAIL ttl: Job disappeared before patch");
    const confirmed = json("ttl.confirm");
    assert.notEqual(confirmed.job, null, "FAIL ttl: Job disappeared before patch");
    const { requestedAt, patch, updated } = json("ttl.patch");
    const gone = json("ttl.gone");
    const { uid, labels } = job.metadata;
    const sync = "mini-ai-platform.io/result-sync";
    assert.equal(labels["mini-ai-platform.io/managed-by"], "mini-ai-platform");
    assert.equal(labels["mini-ai-platform.io/task-id"], "9d58a71a-76d6-49c9-8144-74a9054e33b6", "S2 task-id");
    assert.equal(labels["mini-ai-platform.io/round"], "1", "S2 round");
    assert.deepEqual(job.metadata.finalizers, [sync]);
    assert.equal(job.spec.ttlSecondsAfterFinished, 300);
    const { completionTime } = held.job.status;
    const { deletionTimestamp } = held.job.metadata;
    for (const { job: current, pods } of [held, confirmed]) {
        assert.equal(current.metadata.uid, uid);
        assert.deepEqual(current.metadata.labels, labels);
        assert.equal(current.status.completionTime, completionTime);
        assert.ok(current.status.conditions.some(c => c.type === "Complete" && c.status === "True"));
        assert.equal(current.metadata.deletionTimestamp, deletionTimestamp);
        assert.deepEqual(current.metadata.finalizers, [sync], "result-sync must be the only finalizer");
        assert.deepEqual(pods, [], "associated Pods remain");
    }
    assert.ok(Date.parse(deletionTimestamp) - Date.parse(completionTime) >= 300000, "deletion before TTL");
    const podDeleted = history.at(-1).time;
    assert.ok(Date.parse(held.time) >= Date.parse(podDeleted), "hold began before Pod deletion");
    const heldMs = Date.parse(confirmed.time) - Date.parse(held.time);
    assert.ok(heldMs >= 30000, "FAIL ttl: insufficient 30s hold");
    assert.ok(Date.parse(requestedAt) >= Date.parse(confirmed.time), "early patch");
    assert.deepEqual(patch, [
        { op: "test", path: "/metadata/uid", value: uid },
        { op: "test", path: "/metadata/labels", value: labels },
        { op: "test", path: "/metadata/finalizers/0", value: sync },
        { op: "remove", path: "/metadata/finalizers/0" },
    ]);
    assert.equal(updated.metadata.uid, uid);
    assert.deepEqual(updated.metadata.finalizers ?? [], []);
    const events = readEvents("ttl.jobs.jsonl");
    if (events.at(-1).type !== "DELETED") {
        if (Date.parse(gone.queriedAt) >= Date.parse(requestedAt) + 60000 &&
            gone.jobs.some(job => job.metadata.uid === uid)) {
            assert.fail("FAIL ttl: original Job still present after 60s");
        }
        assert.fail("Insufficient evidence: missing Job DELETED event");
    }
    assert.deepEqual(gone.jobs, []);
    assert.deepEqual(gone.pods, []);
    for (const event of events) {
        assert.equal(event.object.metadata.uid, uid, "unexpected Job UID");
        assert.equal(event.type, event === events.at(-1) ? "DELETED" : "MODIFIED");
    }
    const marked = events.find(e => e.object.metadata.deletionTimestamp);
    assert.equal(marked?.object.metadata.deletionTimestamp, deletionTimestamp);
    assert.ok(Date.parse(marked.time) <= Date.parse(held.time), "hold began before deletion mark");
    const jobDeleted = events.at(-1).time;
    assert.ok(Date.parse(gone.time) >= Date.parse(jobDeleted));
    const elapsedMs = Date.parse(jobDeleted) - Date.parse(requestedAt);
    assert.ok(elapsedMs >= 0 && elapsedMs <= 60000, "FAIL ttl: deletion outside 60s");
    console.log({ completionTime, deletionTimestamp, podDeleted, heldMs, requestedAt, jobDeleted, elapsedMs });
    console.log("PASS ttl: only result-sync held the Job after Pod deletion");
}

const job = json(stage + ".created");
assert.ok(job.metadata.labels[runKey]);
if (stage === "deadline") deadline(job);
else if (stage === "grace") grace(job);
else if (stage === "ttl") ttl(job);
else assert.fail("unknown experiment " + stage);
