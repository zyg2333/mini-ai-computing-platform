// Replay the S2 timeline without a cluster, server or database.
import assert from "node:assert/strict";
import { controlledBy, runningContainer, worker } from "./design-pod.mjs";
import { resultSync } from "./job-patch.mjs";
import {
    ended, event, history, json, lines, quota, read, response, single, submission, taskEvents, time,
} from "./platform-evidence.mjs";

const initial = json("initial");
const stopped = json("stopped");
const restart = json("restart");
const down = time(stopped.time);
const up = time(restart.launched);
const deadline = up + 30000;
const polls = lines("poll");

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
    assert.equal(queued.status, "QUEUED");
    assert.equal(queued.queueReason.kind, "INSUFFICIENT_TOTAL");
    assert.equal(queued.admittedAt, null);
    assert.ok(!queued.events.some(e => e.kind === "ADMITTED"));
    const running = response("running");
    assert.equal(running.id, a);
    assert.equal(running.status, "RUNNING");
    assert.equal(running.execution.podPhase, "Running");
    assert.equal(running.execution.podNode, worker);
    assert.equal(event(running, "JOB_CREATED").details.jobUid, running.execution.jobUid);
    assert.ok(time(json("running").time) <= time(stopped.sent) && time(json("queued").time) <= time(stopped.sent));
    quota("before", 4);
    return { a, b, uid: running.execution.jobUid };
}

function afterShutdown(value, description) {
    const second = Math.floor(time(value) / 1000);
    const stoppedSecond = Math.floor(down / 1000);
    assert.notEqual(second, stoppedSecond, "insufficient evidence: " + description + " in shutdown second");
    assert.ok(second > stoppedSecond && time(value) < up, description + " outside downtime");
}

function checkPods(a, uid) {
    const pods = taskEvents("pods", a);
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
            assert.equal(end.exitCode, 0);
            if (id === running) finished = end.finishedAt;
        }
    }
    assert.ok(finished, "missing termination of the running task container");
    assert.equal(active.size, 0, "not all Pods were deleted");
    return finished;
}

function checkTTL(a, uid) {
    const jobs = history("jobs", a);
    const complete = job => job.status?.conditions?.find(c => c.type === "Complete" && c.status === "True");
    const first = jobs.find(e => complete(e.object));
    const transition = complete(first.object).lastTransitionTime;
    const completion = time(first.object.status.completionTime);
    afterShutdown(transition, "Job Complete");
    assert.ok(time(first.time) > down && time(first.time) <= up);
    assert.ok(up <= completion + 400000, "restart exceeded TTL wait");
    const finished = checkPods(a, uid);
    assert.ok(time(finished) <= time(transition));
    const gone = single(jobs.filter(e => e.type === "DELETED"));
    assert.equal(gone, jobs.at(-1));
    assert.ok(time(gone.time) >= up && time(gone.time) <= deadline, "Job DELETED outside restart window");
    const before = jobs.filter(e => time(e.time) <= up && e !== gone);
    const last = before.at(-1);
    assert.deepEqual(json("protected"), last);
    assert.ok(last.object.metadata.deletionTimestamp);
    assert.deepEqual(last.object.metadata.finalizers, [resultSync]);
    assert.equal(complete(last.object).lastTransitionTime, transition);
    assert.equal(time(last.object.status.completionTime), completion);
    for (const { object, time: received } of jobs) {
        const meta = object.metadata;
        assert.equal(meta.uid, uid);
        assert.equal(meta.name, "mini-ai-t" + a + "-r1");
        assert.equal(object.spec.ttlSecondsAfterFinished, 300);
        if (meta.deletionTimestamp) assert.ok(time(meta.deletionTimestamp) >= completion + 300000, "early TTL deletion");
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
    const samples = polls.filter(e => e.body.id === a && e.body.status === "COMPLETED");
    assert.ok(samples.length && time(samples[0].time) <= deadline, "late or missing HTTP completion");
    for (const task of [result, ...samples.map(e => e.body), response("final")]) {
        assert.equal(ended("COMPLETED", a, 4, task).endedAt, result.endedAt);
        assert.equal(task.execution.jobUid, uid);
        assert.equal(event(task, "JOB_CREATED").details.jobUid, uid);
    }
    checkEmpty(a, "A.empty", gone);
    quota("restart.quota", 4);
    const promoted = response("promoted");
    assert.equal(promoted.id, b);
    assert.equal(promoted.status, "RUNNING");
    quota("promoted.quota", 4);
    const cancel = response("cancel", 202);
    assert.equal(cancel.task.id, b);
    assert.equal(cancel.task.status, "CANCELING");
    const canceled = ended("CANCELED", b, 4, response("canceled"));
    for (const task of [promoted, ...polls.filter(e => e.body.id === b).map(e => e.body), canceled]) {
        assert.equal(task.admittedAt, result.endedAt);
        assert.equal(event(task, "ADMITTED").occurredAt, result.endedAt);
        if (task.status === "CANCELED") assert.equal(ended("CANCELED", b, 4, task).endedAt, canceled.endedAt);
    }
    checkEmpty(b, "B.empty", time(canceled.endedAt));
    quota("final.quota", 0);
    console.log("PASS A completed and B admitted once", result.endedAt, "DELETED", gone - up, "ms after restart");
    console.log("PASS B canceled", canceled.endedAt, "no remaining objects or held quota");
}

checkProcesses();
const { a, b, uid } = checkQueue();
checkRecovery(a, b, uid, checkTTL(a, uid));
