// Replay the S2 timeline without a cluster, server or database.
import assert from "node:assert/strict";
import { controlledBy, runningContainer, worker } from "./design-pod.mjs";
import { resultSync } from "./job-patch.mjs";
import {
    ended, event, json, lines, quota, read, response, single, singleUIDHistory, submission, time, watchEventsForTask,
} from "./platform-evidence.mjs";

const initial = json("initial");
const stopped = json("stopped");
const restart = json("restart");
const down = time(stopped.time);
const up = time(restart.launched);
const deadline = up + 30000;
const polls = lines("poll");
for (const { path, body } of polls) assert.equal(path, "tasks/" + body.id);

function inOrder(...samples) {
    let previous = 0;
    for (const sample of samples) {
        const { start, time: received } = typeof sample === "string" ? json(sample) : sample;
        const at = time(start);
        assert.ok(previous <= at && at <= time(received), "out of order sample at " + start);
        previous = time(received);
    }
}

function checkQuota(name, ...tasks) {
    const held = tasks.filter(t => t.status === "RUNNING" || t.status === "CANCELING");
    quota(name, held.reduce((sum, t) => sum + t.requestedGpus, 0));
}

function checkActive(task, status) {
    assert.equal(task.status, status);
    assert.equal(task.endedAt, null);
    assert.ok(!task.events.some(e => ["COMPLETED", "CANCELED", "FAILED"].includes(e.kind)));
}

function checkRecordedJob(task) {
    assert.equal(task.requestedGpus, 4);
    const uid = event(task, "JOB_CREATED").details.jobUid;
    assert.equal(task.execution.jobUid, uid);
    return uid;
}

function checkProcesses() {
    assert.equal(read("preflight.txt"), "");
    assert.equal(initial.pid, stopped.pid);
    assert.equal(stopped.signal, "SIGKILL");
    assert.equal(stopped.code, null);
    assert.deepEqual(initial.args, restart.args);
    assert.ok(initial.args.some(arg => arg.startsWith("--db=")));
    assert.ok(time(initial.launched) <= time(initial.ready) && time(initial.ready) <= time(json("A").start));
    assert.ok(time(json("before").time) <= time(stopped.sent) && time(stopped.sent) <= down && down < up);
    assert.ok(up <= time(json("restart.quota").start) && time(json("restart.quota").time) <= time(restart.ready));
    assert.ok(time(restart.ready) <= deadline);
    assert.ok(time(json("watched").until) >= time(json("final.quota").time));
    assert.deepEqual(json("cleanup").items, []);
    console.log("PASS SIGKILL", stopped.time, "restart", restart.launched, "HTTP ready", restart.ready);
}

function checkQueue() {
    const initialQuota = response("initial.quota");
    assert.deepEqual(initialQuota.nodes.filter(n => n.ready && n.eligible).map(n => n.allocatableGpus).sort(), [2, 4]);
    quota("initial.quota", 0);
    const a = submission("A", 4);
    const b = submission("B", 4, 2);
    assert.notEqual(a, b);
    const queued = response("queued");
    assert.equal(queued.id, b);
    assert.equal(queued.requestedGpus, 4);
    checkActive(queued, "QUEUED");
    assert.equal(queued.queueReason.kind, "INSUFFICIENT_TOTAL");
    assert.equal(queued.admittedAt, null);
    assert.ok(!queued.events.some(e => e.kind === "ADMITTED"));
    const running = response("running");
    assert.equal(running.id, a);
    checkActive(running, "RUNNING");
    assert.equal(running.execution.podPhase, "Running");
    assert.equal(running.execution.podNode, worker);
    const uid = checkRecordedJob(running);
    assert.ok(time(json("running").time) <= time(stopped.sent) && time(json("queued").time) <= time(stopped.sent));
    const before = polls.filter(e => e.body.id === a && time(e.start) < down);
    for (const { body } of before) checkActive(body, "RUNNING");
    inOrder("initial.quota", "A", "B", ...before, "running", "queued", "before");
    checkQuota("before", running, queued);
    return { a, b, uid };
}

function afterShutdown(value, description) {
    const second = Math.floor(time(value) / 1000);
    const stoppedSecond = Math.floor(down / 1000);
    assert.notEqual(second, stoppedSecond, "insufficient evidence: " + description + " in shutdown second");
    assert.ok(second > stoppedSecond && time(value) < up, description + " outside downtime");
}

function checkWatchTimes(events) {
    let previous = 0;
    for (const e of events) {
        assert.ok(["ADDED", "MODIFIED", "DELETED"].includes(e.type));
        const received = time(e.time);
        assert.ok(received >= previous, "watch events out of order");
        previous = received;
    }
}

function checkPods(a, uid) {
    const pods = watchEventsForTask("pods", a);
    checkWatchTimes(pods);
    const active = new Set();
    let running, finished;
    for (const { type, time: received, object: pod } of pods) {
        assert.ok(time(received) <= up, "Pod still present at restart");
        assert.ok(controlledBy(pod, uid));
        const id = pod.metadata.uid;
        if (type === "ADDED") active.add(id);
        assert.ok(active.has(id));
        if (type === "DELETED") active.delete(id);
        if (runningContainer(pod, "task") && time(received) <= time(stopped.sent)) running = id;
        const end = pod.status.containerStatuses?.find(c => c.name === "task")?.state.terminated;
        if (end) {
            afterShutdown(end.finishedAt, "container finishedAt");
            assert.ok(time(end.finishedAt) <= time(received));
            assert.equal(end.exitCode, 0);
            if (id === running) {
                finished ??= end.finishedAt;
                assert.equal(end.finishedAt, finished);
            }
        }
    }
    assert.ok(finished, "missing termination of the running task container");
    assert.equal(active.size, 0, "not all Pods were deleted");
    return finished;
}

function checkTTL(a, uid) {
    const jobs = singleUIDHistory("jobs", a);
    const complete = job => job.status?.conditions?.find(c => c.type === "Complete" && c.status === "True");
    const first = jobs.find(e => complete(e.object));
    const transition = complete(first.object).lastTransitionTime;
    const completion = time(first.object.status.completionTime);
    const ttlExpiry = completion + 300000;
    afterShutdown(transition, "Job Complete");
    afterShutdown(first.object.status.completionTime, "Job completionTime");
    assert.ok(completion <= time(first.time) && time(transition) <= time(first.time));
    assert.ok(time(first.time) > down && time(first.time) <= up);
    assert.ok(up >= ttlExpiry, "insufficient evidence: restart before TTL expiry");
    assert.ok(up <= completion + 400000, "restart exceeded TTL wait");
    const finished = checkPods(a, uid);
    assert.ok(time(finished) <= time(transition));
    const gone = single(jobs.filter(e => e.type === "DELETED"));
    assert.equal(gone, jobs.at(-1));
    assert.ok(time(gone.time) >= up && time(gone.time) <= deadline, "Job DELETED outside restart window");
    checkWatchTimes(jobs);
    const before = jobs.filter(e => time(e.time) <= up && e !== gone);
    const last = before.at(-1);
    assert.deepEqual(json("protected"), last);
    assert.ok(last.object.metadata.deletionTimestamp);
    assert.deepEqual(last.object.metadata.finalizers, [resultSync]);
    for (const { object } of jobs.slice(jobs.indexOf(first))) {
        assert.equal(complete(object)?.lastTransitionTime, transition, "inconsistent Job Complete");
        assert.equal(time(object.status.completionTime), completion);
    }
    for (const { object, time: received } of jobs) {
        const meta = object.metadata;
        assert.equal(meta.uid, uid);
        assert.equal(meta.name, "mini-ai-t" + a + "-r1");
        assert.equal(object.spec.ttlSecondsAfterFinished, 300);
        if (meta.deletionTimestamp) {
            assert.ok(time(meta.deletionTimestamp) >= ttlExpiry, "early TTL deletion");
            assert.ok(time(received) >= ttlExpiry, "insufficient evidence: deletion marker before TTL expiry");
        }
        if (time(received) < up) assert.ok(meta.finalizers?.includes(resultSync), "lost protection during downtime");
    }
    console.log("PASS TTL", uid, finished, transition, last.object.metadata.deletionTimestamp, "protected", last.time);
    return time(gone.time);
}

function checkEmpty(id, file, after) {
    const list = json(file);
    assert.equal(list.id, id);
    assert.ok(time(list.start) >= after && time(list.time) >= time(list.start));
    assert.deepEqual(list.items, []);
}

function checkRecovery(a, b, uid, gone) {
    const result = ended("COMPLETED", a, 4, response("completed"));
    const at = time(result.endedAt);
    assert.ok(up <= at && at <= gone, "endedAt outside restart to DELETED interval");
    // The driver records milliseconds. Date.parse truncates the platform's
    // fractional milliseconds, so a tie cannot establish order.
    assert.ok(at !== up && at !== gone, "insufficient evidence: endedAt shares a millisecond with restart or DELETED");
    const samples = polls.filter(e => e.body.id === a && time(e.start) >= down);
    const first = samples.findIndex(e => e.body.status === "COMPLETED");
    assert.ok(first >= 0 && time(samples[first].time) <= deadline, "late or missing HTTP completion");
    inOrder("restart.quota", ...samples, "completed", "A.empty");
    for (const sample of samples.slice(0, first)) {
        checkActive(sample.body, "RUNNING");
        assert.equal(checkRecordedJob(sample.body), uid);
        assert.ok(time(sample.start) <= at, "A still running after endedAt");
    }
    assert.ok(time(samples[first].time) >= at);
    for (const task of [result, ...samples.slice(first).map(e => e.body), response("final")]) {
        assert.equal(checkRecordedJob(task), uid);
        assert.equal(ended("COMPLETED", a, 4, task).endedAt, result.endedAt);
    }
    checkEmpty(a, "A.empty", gone);
    console.log("PASS A completed", result.endedAt, "DELETED", gone - up, "ms after restart");
    checkPromotion(b, result);
}

function checkPromotion(b, result) {
    const promoted = response("promoted");
    assert.equal(promoted.id, b);
    checkActive(promoted, "RUNNING");
    // Across the atomic handoff either A or B holds the same four GPUs.
    checkQuota("restart.quota", result, promoted);
    checkQuota("promoted.quota", result, promoted);
    const cancel = response("cancel", 202);
    assert.equal(cancel.task.id, b);
    assert.equal(cancel.task.status, "CANCELING");
    assert.equal(cancel.task.requestedGpus, 4);
    assert.equal(cancel.task.admittedAt, result.endedAt);
    const canceled = ended("CANCELED", b, 4, response("canceled"));
    const samples = polls.filter(e => e.body.id === b);
    assert.equal(samples.at(-1)?.body.status, "CANCELED");
    for (const sample of samples.slice(0, -1)) checkActive(sample.body, "CANCELING");
    for (const task of [promoted, ...samples.map(e => e.body), canceled]) {
        assert.equal(task.requestedGpus, 4);
        assert.equal(task.admittedAt, result.endedAt);
        const admission = event(task, "ADMITTED");
        assert.equal(admission.occurredAt, result.endedAt);
        assert.deepEqual(admission.details, { round: 1, gpus: 4 });
        if (task.status === "CANCELED") assert.equal(ended("CANCELED", b, 4, task).endedAt, canceled.endedAt);
    }
    checkEmpty(b, "B.empty", time(canceled.endedAt));
    inOrder("A.empty", "promoted", "promoted.quota", "cancel", ...samples, "B.empty", "canceled", "final", "final.quota");
    checkQuota("final.quota", result, canceled);
    console.log("PASS B admitted once", promoted.admittedAt);
    console.log("PASS B canceled", canceled.endedAt, "no remaining objects or held quota");
}

checkProcesses();
const { a, b, uid } = checkQueue();
checkRecovery(a, b, uid, checkTTL(a, uid));
