// Replay the platform HTTP responses and independent API server observations.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { blockerStartedAt, controlledBy, worker } from "./design-pod.mjs";

const report = process.argv[2];
const read = name => readFileSync(report + "/" + name, "utf8").trim();
const json = name => JSON.parse(read(name + ".json"));
const response = (name, status = 200) => {
    const { code, body } = json(name);
    assert.equal(code, status, name);
    return body;
};

function quota(name, admitted, cluster = response(name)) {
    assert.equal(cluster.totalAllocatable, 6);
    assert.equal(cluster.maxNodeAllocatable, 4);
    assert.equal(cluster.admitted, admitted, name);
    assert.equal(cluster.remaining, 6 - admitted, name);
}

function submission(name, gpus, remaining) {
    const task = response(name, 201);
    assert.equal(task.name, name);
    assert.equal(task.requestedGpus, gpus);
    assert.equal(task.status, remaining === undefined ? "RUNNING" : "QUEUED");
    if (remaining !== undefined) {
        assert.equal(task.queueReason.kind, "INSUFFICIENT_TOTAL");
        assert.equal(task.queueReason.totalFree, remaining);
    }
    return task.id;
}

quota("initial", 0);
submission("four", 4);
submission("two", 2);
submission("one", 1, 0);
quota("full", 6);
console.log("PASS 4 + 2 admitted, 1 queued with no remaining quota");

const prefix = "mini-ai-platform.io/";
const protection = prefix + "result-sync";
const lines = file => read(file + ".jsonl").split("\n").map(line => JSON.parse(line));
const polls = lines("poll");
const time = value => {
    assert.ok(Number.isFinite(Date.parse(value)), "invalid timestamp " + value);
    return Date.parse(value);
};
const single = matches => {
    assert.equal(matches.length, 1);
    return matches[0];
};
const event = (task, kind) => single(task.events.filter(e => e.kind === kind));
function history(kind, id) {
    const before = json(kind + ".before");
    assert.deepEqual(before.items, []);
    assert.ok(before.metadata.resourceVersion);
    const events = lines(kind).filter(e => e.object.metadata.labels[prefix + "task-id"] === id);
    assert.equal(events[0].type, "ADDED");
    for (const { object: { metadata } } of events) {
        assert.equal(metadata.namespace, "mini-ai-gate");
        assert.equal(metadata.labels[prefix + "managed-by"], "mini-ai-platform");
        assert.equal(metadata.labels[prefix + "round"], "1");
        assert.ok(metadata.uid);
        assert.equal(metadata.uid, events[0].object.metadata.uid);
    }
    return events;
}

function execution(name, phase, gpus) {
    const id = submission(name, gpus);
    const jobs = history("jobs", id);
    const pods = history("pods", id);
    const job = jobs[0].object;
    assert.equal(job.metadata.name, "mini-ai-t" + id + "-r1");
    assert.ok(job.metadata.finalizers.includes(protection));
    const task = response(name + ".observed");
    const exec = task.execution;
    assert.equal(task.id, id);
    assert.equal(task.status, "RUNNING");
    assert.equal(exec.jobName, job.metadata.name);
    assert.equal(exec.jobUid, job.metadata.uid);
    assert.equal(exec.podPhase, phase);
    time(exec.observedAt);
    assert.equal(event(task, "JOB_CREATED").details.jobUid, exec.jobUid);
    for (const { object: pod } of pods) {
        assert.ok(controlledBy(pod, exec.jobUid));
        assert.equal(pod.spec.containers[0].resources.requests["nvidia.com/gpu"], String(gpus));
    }
    if (phase === "Running") {
        const pod = pods.find(e => e.object.status.phase === phase).object;
        const started = pod.status.containerStatuses.find(c => c.name === "task").state.running.startedAt;
        assert.ok(Math.floor(time(task.admittedAt) / 1000) <= Math.floor(time(started) / 1000));
        const start = event(task, "POD_STARTED");
        assert.equal(time(start.occurredAt), time(started));
        assert.ok(exec.podNode);
        assert.equal(exec.podNode, pod.spec.nodeName);
        assert.equal(start.details.nodeName, exec.podNode);
        console.log("PASS", name, exec.jobUid, exec.podNode, task.admittedAt, started);
    }
    return { id, jobs, pods };
}

const success = execution("success", "Running", 2);

function ended(status, id, gpus, task = response(status)) {
    assert.equal(task.id, id);
    assert.equal(task.status, status);
    const end = single(task.events.filter(e => ["COMPLETED", "FAILED", "CANCELED"].includes(e.kind)));
    assert.equal(end.kind, status);
    assert.equal(end.occurredAt, task.endedAt);
    assert.deepEqual(end.details.released, { round: 1, gpus });
    return task;
}

function deleted(events) {
    const last = events.at(-1);
    assert.equal(last.type, "DELETED");
    return time(last.time);
}

function checkSuccess({ id, jobs, pods }) {
    const task = ended("COMPLETED", id, 2);
    assert.equal(ended("COMPLETED", id, 2, response("success.final")).endedAt, task.endedAt);
    quota("COMPLETED.quota", 0);
    const job = json("unprotected");
    assert.equal(job.metadata.uid, jobs[0].object.metadata.uid);
    assert.ok(!job.metadata.finalizers?.includes(protection) && !job.metadata.deletionTimestamp);
    assert.equal(job.spec.ttlSecondsAfterFinished, 300);
    const completed = c => c.type === "Complete" && c.status === "True";
    const complete = jobs.find(e => e.object.status?.conditions?.some(completed));
    const transition = complete.object.status.conditions.find(completed).lastTransitionTime;
    assert.equal(job.status.conditions.find(completed).lastTransitionTime, transition);
    assert.ok(time(task.endedAt) >= time(transition), "completion recorded before Job Complete");
    const succeeded = pods.find(e => e.object.status.phase === "Succeeded");
    const end = succeeded.object.status.containerStatuses.find(c => c.name === "task").state.terminated;
    assert.ok(time(end.finishedAt) <= time(transition));
    assert.ok(time(succeeded.time) < time(complete.time),
        "insufficient evidence: Pod Succeeded not observed before Job Complete");
    assert.ok(complete.object.metadata.finalizers?.includes(protection));
    const released = jobs.find(e => !e.object.metadata.finalizers?.includes(protection));
    assert.ok(time(task.endedAt) <= time(released.time), "protection removed before recorded completion");
    assert.ok(jobs.indexOf(released) > jobs.indexOf(complete));
    assert.deepEqual(jobs.find(e => e.object.metadata.resourceVersion === job.metadata.resourceVersion)?.object, job);
    const expiry = time(job.status.completionTime) + 300000;
    for (const { object: { metadata } } of jobs) {
        if (metadata.deletionTimestamp) assert.ok(time(metadata.deletionTimestamp) >= expiry);
    }
    const gone = deleted(jobs);
    assert.ok(gone >= expiry && gone <= expiry + 60000);
    assert.deepEqual(json("ttl.empty").items, []);
    console.log("PASS success", end.finishedAt, succeeded.time, complete.time, transition, "TTL +", gone - expiry, "ms");
}
checkSuccess(success);

function checkFailure({ id, jobs, pods }) {
    const blocker = json("blocker");
    const holding = json("blocker.running");
    const after = json("blocker.after");
    assert.equal(holding.metadata.uid, after.metadata.uid);
    for (const pod of [holding, after]) {
        assert.ok(controlledBy(pod, blocker.metadata.uid));
        assert.equal(pod.spec.nodeName, worker);
        assert.equal(pod.spec.containers[0].resources.requests["nvidia.com/gpu"], "4");
        assert.ok(time(blockerStartedAt(pod)) <= time(jobs[0].object.metadata.creationTimestamp));
    }
    quota("blocked", 0);
    const b = submission("deadline-B", 3, 2);
    quota("pending", 4);
    for (const { object: pod } of pods) {
        assert.ok(!pod.spec.nodeName);
        assert.equal(pod.status.phase, "Pending");
    }
    const removed = deleted(pods);
    const observedAt = time(json("deadline-A.observed").time);
    const pending = polls.filter(e => e.body.id === id && time(e.start) >= observedAt
        && time(e.time) < removed);
    assert.ok(pending.length > 1, "missing stable Pending observations");
    for (const { body } of pending) {
        assert.equal(body.status, "RUNNING");
        assert.equal(body.execution.podPhase, "Pending");
        assert.equal(body.execution.podNode, null);
    }
    const start = json("deadline.start");
    assert.equal(start.metadata.uid, jobs[0].object.metadata.uid);
    assert.equal(start.spec.activeDeadlineSeconds, 120);
    const failed = jobs.flatMap(e => e.object.status?.conditions ?? []).find(c => c.type === "Failed" && c.status === "True");
    assert.equal(failed.reason, "DeadlineExceeded");
    const a = ended("FAILED", id, 4);
    assert.equal(a.execution.failureReason, failed.reason);
    assert.equal(event(a, "FAILED").details.reason, failed.reason);
    const elapsed = time(a.endedAt) - time(start.status.startTime);
    assert.ok(elapsed >= 120000 && elapsed <= 150000, elapsed + " ms");
    assert.ok(time(a.endedAt) >= time(failed.lastTransitionTime));
    const promoted = response("promoted");
    assert.equal(promoted.id, b);
    assert.equal(promoted.status, "RUNNING");
    assert.ok(time(promoted.admittedAt) >= time(a.endedAt));
    quota("FAILED.quota", 3);
    console.log("PASS DeadlineExceeded", elapsed, "ms, B admitted", promoted.admittedAt);
}
checkFailure(execution("deadline-A", "Pending", 4));

function checkCancellation({ id, jobs, pods }) {
    assert.equal(pods[0].object.spec.terminationGracePeriodSeconds, 5);
    const deleting = jobs.filter(e => e.object.metadata.deletionTimestamp &&
        e.object.metadata.finalizers?.includes("foregroundDeletion"));
    assert.ok(deleting.length && deleting[0].object.metadata.finalizers.includes(protection));
    assert.ok(deleting.some(e => !e.object.metadata.finalizers.includes(protection)));
    quota("cancel.before", 2);
    for (const [file, code, changed, status] of [
        ["accepted", 202, true, "CANCELING"], ["repeated", 202, false, "CANCELING"], ["again", 200, false, "CANCELED"],
    ]) {
        const result = response(file, code);
        assert.equal(result.changed, changed);
        assert.equal(result.task.id, id);
        assert.equal(result.task.status, status);
        if (code === 202) assert.equal(result.task.endedAt, null);
    }
    quota("cancel.during", 2);
    const acceptedAt = time(json("accepted").time);
    assert.ok(acceptedAt <= time(json("cancel.during").start));
    assert.ok(time(json("cancel.during").time) <= time(json("repeated").start));
    const task = ended("CANCELED", id, 2);
    event(task, "CANCEL_REQUESTED");
    const retry = json("again");
    assert.ok(time(json("CANCELED").time) <= time(retry.start));
    assert.equal(retry.body.task.endedAt, task.endedAt);
    const after = polls.filter(e => e.method === "GET" && e.path === "tasks/" + id && time(e.start) >= time(retry.time));
    assert.ok(after.length, "missing task detail after final cancellation retry");
    for (const { code, body } of after) {
        assert.equal(code, 200);
        assert.equal(ended("CANCELED", id, 2, body).endedAt, task.endedAt);
        event(body, "CANCEL_REQUESTED");
    }
    const canceled = polls.find(e => e.body.id === id && e.body.status === "CANCELED");
    assert.equal(canceled.body.endedAt, task.endedAt);
    // The server and driver share a host clock. A response in the same
    // millisecond as endedAt is ambiguous unless followed by CANCELING.
    const canceling = polls.filter(e => e.body.id === id && e.body.status === "CANCELING");
    assert.ok(canceling.length, "no CANCELING detail sample");
    const lastRequest = time(canceling.at(-1).start);
    const endedAt = time(task.endedAt);
    assert.ok(endedAt >= lastRequest, "ended before last CANCELING request");
    for (const entry of polls) {
        if (entry.path !== "cluster" || time(entry.start) < acceptedAt) continue;
        const received = time(entry.time);
        if (received <= lastRequest || received < endedAt) quota(entry.time, 2, entry.body);
    }
    const start = time(json("accepted").start);
    for (const events of [jobs, pods]) {
        const gone = deleted(events);
        assert.ok(gone >= start && gone - start <= 30000);
        // Watch delivery can lag the platform's direct List. Compare independent
        // observations, not delivery time against the server's transaction time.
        assert.ok(gone <= time(canceled.time), "insufficient evidence: CANCELED observed before deletion notification");
        if (gone > time(task.endedAt)) console.warn(events[0].object.kind, "delete notification arrived after endedAt");
    }
    assert.deepEqual(json("cancel.empty").items, []);
    quota("cancel.after", 0);
    console.log("PASS cancellation", deleted(jobs) - start, deleted(pods) - start, time(canceled.time) - start, "ms");
}
checkCancellation(execution("cancel", "Running", 2));
assert.equal(read("preflight.txt"), "");
assert.deepEqual(json("cleanup").items, []);
