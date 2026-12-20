// Recheck the saved API objects without a cluster.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const [, , report, stage] = process.argv;
const read = name => readFileSync(report + "/" + name, "utf8").trim();
const json = name => JSON.parse(read(name + ".json"));
const events = resource => read(stage + "." + resource + ".jsonl").split("\n").map(line => JSON.parse(line));
const worker = "mini-ai-gate-worker";

function owned(pod, job) {
    assert.ok(pod.metadata.ownerReferences.some(ref => ref.controller && ref.uid === job.metadata.uid));
    assert.equal(pod.spec.containers[0].resources.requests["nvidia.com/gpu"], "4");
}

function podHistory(job) {
    const history = events("pods");
    assert.equal(history[0].type, "ADDED");
    assert.equal(history.at(-1).type, "DELETED");
    for (const { object: pod } of history) {
        owned(pod, job);
        assert.equal(pod.metadata.uid, history[0].object.metadata.uid, "unexpected replacement Pod");
    }
    for (const event of history.slice(1, -1)) assert.equal(event.type, "MODIFIED");
    return history;
}

function deadline(job) {
    const blocker = json("blocker.running");
    owned(blocker, json("blocker.created"));
    assert.equal(blocker.spec.nodeName, worker);
    assert.equal(blocker.status.phase, "Running");
    const history = podHistory(job);
    assert.ok(history.some(e => e.object.status.phase === "Pending"), "missing Pending observation");
    for (const { object: pod } of history) assert.ok(!pod.spec.nodeName, "FAIL deadline: Pod was bound");

    const final = json("deadline.final");
    assert.equal(final.metadata.uid, job.metadata.uid);
    const { startTime, conditions = [] } = final.status;
    const failures = conditions.filter(c => c.status === "True" && c.reason === "DeadlineExceeded" &&
        ["FailureTarget", "Failed"].includes(c.type));
    failures.sort((a, b) => Date.parse(a.lastTransitionTime) - Date.parse(b.lastTransitionTime));
    const failed = conditions.find(c => c.type === "Failed" && c.status === "True");
    assert.ok(failures.length, "FAIL deadline: no DeadlineExceeded failure condition");
    const first = failures[0];
    const seconds = (Date.parse(first.lastTransitionTime) - Date.parse(startTime)) / 1000;
    console.log("startTime=%s first=%s at=%s elapsed=%ds Failed=True at=%s",
        startTime, first.type, first.lastTransitionTime, seconds, failed?.lastTransitionTime);
    assert.ok(seconds >= 110 && seconds <= 130, "FAIL deadline: outside 120 ± 10s");
    assert.ok(failed?.lastTransitionTime, "missing Failed=True time");
    console.log("PASS deadline: Pod never bound, Job failed with DeadlineExceeded");
}

function grace(job) {
    const history = podHistory(job);
    const { requestedAt, uid } = json("grace.delete");
    assert.equal(uid, job.metadata.uid);
    const running = history.find(e => e.object.status.phase === "Running" &&
        e.object.status.containerStatuses?.some(c => c.name === "task" && c.state.running));
    assert.ok(running && running.time <= requestedAt, "Pod not running before deletion");
    const marked = history.find(e => e.object.metadata.deletionTimestamp);
    assert.ok(marked && requestedAt <= marked.time, "missing deletion mark after request");
    const { deletionTimestamp, deletionGracePeriodSeconds } = marked.object.metadata;
    const exit = history.map(e => e.object.status.containerStatuses?.find(c => c.name === "task")?.state.terminated)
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
if (stage === "deadline") deadline(job);
else if (stage === "grace") grace(job);
else assert.fail("unknown experiment " + stage);
