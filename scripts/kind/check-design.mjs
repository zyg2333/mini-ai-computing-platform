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

function podHistory(job, expectedGPUs) {
    const before = json(stage + ".before");
    assert.deepEqual(before.items, []);
    assert.ok(before.metadata.resourceVersion, "missing pre-create resourceVersion");
    const history = read(stage + ".pods.jsonl").split("\n").map(line => JSON.parse(line));
    assert.equal(history[0].type, "ADDED");
    assert.equal(history.at(-1).type, "DELETED");
    let previous = 0;
    for (const { object: pod, time } of history) {
        assert.ok(Date.parse(time) >= previous, "missing or out-of-order Pod observation time");
        previous = Date.parse(time);
        assertJobPod(pod, job, expectedGPUs);
        assert.equal(pod.metadata.uid, history[0].object.metadata.uid, "unexpected replacement Pod");
    }
    for (const event of history.slice(1, -1)) assert.equal(event.type, "MODIFIED");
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

const job = json(stage + ".created");
assert.ok(job.metadata.labels[runKey]);
if (stage === "deadline") deadline(job);
else if (stage === "grace") grace(job);
else assert.fail("unknown experiment " + stage);
