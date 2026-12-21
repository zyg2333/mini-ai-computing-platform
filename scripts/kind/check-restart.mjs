// Replay restart evidence without a cluster, server or database.
import assert from "node:assert/strict";
import { containerRunningState, controlledBy, runningContainer, worker } from "./design-pod.mjs";
import { resultSync } from "./job-patch.mjs";
import {
    ended, event, hasTask, json, lines, quota, read, response, single, singleUIDHistory, submission, time, watchEventsForTask,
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

function checkRecordedJob(task, gpus = 4) {
    assert.equal(task.requestedGpus, gpus);
    const uid = event(task, "JOB_CREATED").details.jobUid;
    assert.equal(task.execution.jobUid, uid);
    return uid;
}

function checkInjection() {
    const after = json("C.injected");
    assert.deepEqual(after.changes, { task: 1, JOB_CREATED: 1, POD_STARTED: 1 }, "invalid injection: row counts");
    const before = json("C.original");
    const { task, events } = before;
    const running = response("C.running");
    assert.equal(task.id, running.id);
    assert.equal(task.status, "RUNNING");
    assert.equal(task.execution_round, 1);
    assert.equal(task.requested_gpus, 2);
    assert.equal(task.job_uid, running.execution.jobUid);
    assert.equal(task.pod_phase, "Running");
    assert.ok(task.pod_node && task.pod_node === running.execution.podNode);
    assert.ok(task.observed_at);
    assert.deepEqual(events.map(e => e.kind), ["SUBMITTED", "ADMITTED", "JOB_CREATED", "POD_STARTED"]);
    assert.ok(events.every(e => e.task_id === task.id));
    assert.equal(JSON.parse(events[2].payload).jobUID, task.job_uid);
    assert.deepEqual(after.task, {
        ...task, job_uid: null, pod_phase: null, pod_node: null, observed_at: null,
    }, "invalid injection: task");
    assert.deepEqual(after.events, events.slice(0, 2), "invalid injection: events");
    assert.ok(time(json("C.stopped").time) <= time(before.time) && time(before.time) <= time(after.time) &&
        time(after.time) <= time(json("C.restart").launched));
}

function terminal(job) {
    return job.status?.conditions?.find(c => ["Complete", "Failed"].includes(c.type) && c.status === "True");
}

function checkClaimWatch(c, stopped, direct) {
    const name = "mini-ai-t" + c + "-r1";
    const jobs = singleUIDHistory("jobs", c);
    checkWatchTimes(jobs);
    // The task-label filter must not hide a conflicting update or a replacement.
    const added = single(jobs.filter(e => e.type === "ADDED"));
    assert.ok(time(added.time) <= time(stopped.sent));
    const uid = added.object.metadata.uid;
    for (const { object: { metadata } } of lines("jobs")) {
        if (metadata.name === name || metadata.uid === uid) {
            assert.equal(metadata.labels?.["mini-ai-platform.io/task-id"], c, "C Job identity changed");
        }
    }
    const pods = watchEventsForTask("pods", c);
    assert.ok(pods.some(e => time(e.time) <= time(stopped.sent) &&
        controlledBy(e.object, uid) && runningContainer(e.object, "task")));
    for (const { time: received, object } of jobs) {
        assert.equal(object.metadata.name, name);
        if (time(received) <= time(direct.start)) {
            assert.ok(!terminal(object), "insufficient evidence: C Job terminal before direct query");
            assert.ok(!object.metadata.deletionTimestamp);
        }
    }
    const { metadata } = direct.job;
    assert.equal(metadata.namespace, added.object.metadata.namespace);
    assert.equal(metadata.name, name);
    assert.equal(metadata.uid, uid);
    for (const key of ["managed-by", "task-id", "round"]) {
        const label = "mini-ai-platform.io/" + key;
        assert.equal(metadata.labels?.[label], added.object.metadata.labels[label], label);
    }
    assert.ok(!metadata.deletionTimestamp);
    const results = jobs.map(e => terminal(e.object)).filter(Boolean);
    assert.ok(results.length && results.every(condition => condition.type === "Complete"));
    // Kubernetes condition times have second precision. A direct read resolves
    // ties, but cannot agree with a condition from an earlier second.
    const querySecond = Math.floor(time(direct.start) / 1000);
    for (const condition of results) {
        assert.ok(time(condition.lastTransitionTime) >= querySecond * 1000,
            "insufficient evidence: C Job terminal before direct query");
    }
    return { uid, complete: time(results[0].lastTransitionTime) };
}

function checkRestart(prefix, firstTask, lastSample) {
    const first = json(prefix + "initial");
    const stopped = json(prefix + "stopped");
    const restart = json(prefix + "restart");
    assert.equal(first.pid, stopped.pid);
    assert.equal(stopped.signal, "SIGKILL");
    assert.equal(stopped.code, null);
    assert.deepEqual(first.args, restart.args);
    assert.ok(first.args.some(arg => arg.startsWith("--db=")));
    assert.ok(time(first.launched) <= time(first.ready) && time(first.ready) <= time(json(firstTask).start));
    assert.ok(time(json(lastSample).time) <= time(stopped.sent) && time(stopped.sent) <= time(stopped.time));
    assert.ok(time(stopped.time) < time(restart.launched));
    const quota = json(prefix + "restart.quota");
    assert.ok(time(restart.launched) <= time(quota.start) && time(quota.time) <= time(restart.ready));
    return { stopped, restart };
}

function checkClaim() {
    checkInjection();
    const { stopped, restart } = checkRestart("C.", "C", "C.running");
    const direct = json("C.job");
    assert.ok(!terminal(direct.job), "insufficient evidence: C Job already terminal");
    const c = submission("C", 2);
    const snapshot = json("C.claimed");
    assert.deepEqual(restart.args, initial.args);
    assert.ok(time(restart.ready) <= time(snapshot.start));
    assert.ok(time(json("C.completed.quota").time) <= time(initial.launched));
    const { uid, complete } = checkClaimWatch(c, stopped, direct);
    const running = response("C.running");
    const claimed = response("C.claimed");
    assert.equal(running.execution.podPhase, "Running");
    for (const file of ["C.running", "C.claimed", "C.completed"]) {
        const sample = json(file);
        assert.equal(sample.method, "GET");
        assert.equal(sample.path, "tasks/" + c);
    }
    for (const task of [running, claimed]) {
        assert.equal(task.id, c);
        checkActive(task, "RUNNING");
        assert.equal(checkRecordedJob(task, 2), uid);
    }
    const creation = event(claimed, "JOB_CREATED");
    const createdAt = time(creation.occurredAt);
    assert.ok(createdAt >= time(restart.launched) && createdAt <= time(snapshot.time));
    assert.notEqual(createdAt, time(restart.launched), "insufficient evidence: C JOB_CREATED in restart millisecond");
    const samples = polls.filter(e => e.body.id === c);
    const before = samples.filter(e => time(e.start) < time(stopped.time));
    const after = samples.slice(before.length);
    const completed = after.pop();
    assert.equal(completed.body.status, "COMPLETED");
    const waiting = after.filter(e => time(e.time) <= time(snapshot.start));
    const active = after.slice(waiting.length);
    inOrder("C.initial.quota", "C", ...before, "C.running", "C.restart.quota", ...waiting,
        snapshot, direct, ...active, completed, "C.completed", "C.completed.quota");
    for (const { body } of [...before, ...after]) {
        checkActive(body, "RUNNING");
        assert.equal(body.requestedGpus, 2);
        if (body.execution.jobUid !== null) assert.equal(checkRecordedJob(body, 2), uid);
        else assert.ok(!body.events.some(e => e.kind === "JOB_CREATED"));
    }
    const claimedPolls = waiting.filter(e => e.body.execution.jobUid !== null);
    for (const { body, time: received } of [...claimedPolls, ...active, completed, json("C.completed")]) {
        assert.equal(checkRecordedJob(body, 2), uid);
        assert.deepEqual(event(body, "JOB_CREATED"), creation);
        assert.ok(createdAt <= time(received), "creation after HTTP response");
    }
    const result = response("C.completed");
    for (const task of [completed.body, result]) {
        assert.equal(ended("COMPLETED", c, 2, task).endedAt, result.endedAt);
    }
    const end = time(result.endedAt);
    assert.ok(end >= complete, "C ended before Job Complete");
    const lastRunning = time(active.at(-1)?.start ?? direct.start);
    assert.ok(end >= lastRunning, "C ended before last RUNNING request");
    assert.notEqual(end, lastRunning, "insufficient evidence: C endedAt in last RUNNING request millisecond");
    assert.ok(end <= time(completed.time));
    quota("C.initial.quota", 0);
    checkQuota("C.restart.quota", claimed);
    checkQuota("C.completed.quota", result);
    console.log("PASS S1 database injection, claimed original Job", uid, creation.occurredAt, "completed", result.endedAt);
}

function checkProcesses() {
    assert.equal(read("preflight.txt"), "");
    checkRestart("", "A", "before");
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

// Historical S2-only reports have no C submission or injection.
if (hasTask("C")) checkClaim();
checkProcesses();
const { a, b, uid } = checkQueue();
checkRecovery(a, b, uid, checkTTL(a, uid));
if (hasTask("D")) checkExternalDeletion();

function checkExternalDeletion() {
    const id = submission("D", 2);
    assert.ok(![a, b, response("C", 201).id].includes(id));
    const running = response("D.running");
    assert.equal(running.id, id);
    checkActive(running, "RUNNING");
    assert.equal(running.execution.podPhase, "Running");
    checkQuota("D.running.quota", running);
    const uid = checkRecordedJob(running, 2);
    const watch = checkExternalWatch(id, uid);
    checkExternalSamples(id, running);
    const observed = response("D.observed.task");
    const final = response("D.final");
    assert.ok(["CANCELED", "COMPLETED", "FAILED"].includes(final.status));
    ended(final.status, id, 2, final);
    assert.ok(time(final.endedAt) <= time(json("D.final").time));
    checkTransitionQuota("D.observed.quota", final, observed.status === "RUNNING");
    checkQuota("D.final.quota", final);
    if (final.status === "CANCELED") checkExternalCancellation(id, final, watch);
    else checkExternalResult(id, final, observed, watch.jobs);
}

function writtenAfter(object, timestamp) {
    const limit = time(timestamp);
    const finished = object.status?.containerStatuses?.some(c => Date.parse(c.state.terminated?.finishedAt) > limit);
    return finished || Date.parse(terminal(object)?.lastTransitionTime) > limit ||
        object.metadata.managedFields?.some(field => Date.parse(field.time) > limit);
}

function checkDirectSnapshot(list, id, history) {
    assert.equal(list.id, id);
    for (const item of list.items) {
        const stream = history.filter(e => e.object.metadata.uid === item.metadata.uid);
        const index = stream.findIndex(e => e.type !== "DELETED" &&
            e.object.metadata.resourceVersion === item.metadata.resourceVersion);
        assert.ok(index >= 0, "missing watched version of " + item.kind);
        // A newer version already received before the request makes this
        // snapshot stale. The converse need not hold when delivery lags.
        assert.ok(!stream.slice(index + 1).some(e => time(e.time) < time(list.start)), "stale D " + item.kind);
        const copy = structuredClone(stream[index].object);
        assert.ok(!writtenAfter(copy, list.time), "future D " + item.kind);
        delete copy.metadata.managedFields; // omitted by kubectl get
        assert.deepEqual(item, copy);
    }
}

function checkExternalWatch(id, uid) {
    const name = "mini-ai-t" + id + "-r1";
    const jobs = singleUIDHistory("jobs", id);
    checkWatchTimes(jobs);
    single(jobs.filter(e => e.type === "ADDED"));
    for (const { object: { metadata } } of lines("jobs")) {
        if (metadata.name === name || metadata.uid === uid || metadata.labels["mini-ai-platform.io/task-id"] === id) {
            assert.equal(metadata.name, name);
            assert.equal(metadata.uid, uid);
            assert.equal(metadata.labels["mini-ai-platform.io/task-id"], id);
        }
    }
    const pods = watchEventsForTask("pods", id);
    checkWatchTimes(pods);
    const active = new Set();
    for (const { type, object } of pods) {
        assert.ok(controlledBy(object, uid));
        const key = object.metadata.uid;
        if (type === "ADDED") active.add(key);
        assert.ok(active.has(key));
        if (type === "DELETED") active.delete(key);
    }
    assert.equal(active.size, 0, "D Pod deletion missing");
    assert.equal(single(jobs.filter(e => e.type === "DELETED")), jobs.at(-1));
    const until = time(json("watched").until);
    assert.ok(until >= time(json("D.final.quota").time));
    for (const stream of [jobs, pods]) assert.ok(time(stream.at(-1).time) <= until);
    checkDeletionSnapshots(id, name, jobs, pods);
    return { jobs, pods };
}

function checkDeletionSnapshots(id, name, jobs, pods) {
    const before = json("D.before");
    const deletion = json("D.delete");
    const observed = json("D.observed");
    inOrder("D.running", "D.running.quota", before, deletion, observed, "D.observed.quota", "D.observed.task", "D.cancel");
    assert.deepEqual(deletion.args, ["delete", "job", name, "--cascade=background", "--wait=false"]);
    const history = [...jobs, ...pods];
    checkDirectSnapshot(before, id, history);
    checkDirectSnapshot(observed, id, history);
    for (const item of before.items) {
        const key = item.metadata.uid;
        if (observed.items.some(o => o.metadata.uid === key)) continue;
        // A later server write to this UID rules out disappearance, even
        // when the independent watch delivered its notifications late.
        assert.ok(!history.some(e => e.object.metadata.uid === key && writtenAfter(e.object, observed.time)),
            "D missing live " + item.kind);
    }
    const original = single(before.items.filter(o => o.kind === "Job"));
    assert.ok(!terminal(original) && !original.metadata.deletionTimestamp && original.metadata.finalizers?.includes(resultSync));
    const start = time(deletion.start);
    // A delayed notification may reveal a stop between the snapshot and
    // kubectl. A second-precision finishedAt in the request second is ambiguous.
    const requestSecond = Math.floor(start / 1000) * 1000;
    const candidates = new Set(before.items.filter(o => o.kind === "Pod" && runningContainer(o, "task")).map(o => o.metadata.uid));
    for (const { object, time: received } of pods) {
        if (!candidates.has(object.metadata.uid)) continue;
        const end = object.status.containerStatuses?.find(c => c.name === "task")?.state.terminated;
        if (end && (time(received) < start || Date.parse(end.finishedAt) < requestSecond)) {
            candidates.delete(object.metadata.uid);
        }
    }
    assert.ok(candidates.size, "insufficient evidence: D container stopped before deletion");
    const marker = jobs.find(e => e.object.metadata.deletionTimestamp);
    assert.ok(marker && time(marker.time) >= start && time(marker.time) <= time(observed.start));
    assert.ok(marker.object.metadata.finalizers?.includes(resultSync));
    const current = observed.items.find(o => o.kind === "Job");
    if (current) assert.ok(current.metadata.deletionTimestamp);
    const running = observed.items.some(o => o.kind === "Pod" && containerRunningState(o, "task"));
    const deleting = observed.items.some(o => o.kind === "Pod" && o.metadata.deletionTimestamp);
    console.log("D before cancel", original.metadata.uid, "Pod running", running, "deleting", deleting,
        "Job", current ? terminal(current)?.type ?? "nonterminal" : "absent");
}

function checkExternalTask(task, id, uid, received) {
    assert.equal(task.id, id);
    assert.equal(task.name, "D");
    assert.equal(task.requestedGpus, 2);
    assert.equal(task.execution.jobName, "mini-ai-t" + id + "-r1");
    assert.equal(task.execution.round, 1);
    assert.equal(task.execution.jobUid, uid);
    if (task.execution.observedAt !== null) {
        assert.ok(time(task.execution.observedAt) <= time(received), "future D execution observation");
    }
}

function checkExternalCancellation(id, final, { jobs, pods }) {
    const cancel = json("D.cancel");
    const { changed, task } = response("D.cancel", 202);
    assert.equal(changed, true);
    checkExternalTask(task, id, final.execution.jobUid, cancel.time);
    assert.equal(task.status, "CANCELING");
    assert.equal(task.endedAt, null);
    const requested = event(final, "CANCEL_REQUESTED");
    assert.ok(time(cancel.start) <= time(requested.occurredAt) && time(requested.occurredAt) <= time(cancel.time));
    assert.ok(time(requested.occurredAt) <= time(final.endedAt));
    checkActive(response("D.observed.task"), "RUNNING");
    const samples = polls.filter(e => e.body.id === id && time(e.start) >= time(cancel.time));
    inOrder(cancel, "D.cancel.quota", ...samples, "D.empty", "D.final", "D.final.quota");
    const first = samples.find(e => e.body.status === "CANCELED");
    assert.ok(first && time(first.time) <= time(cancel.time) + 30000, "D cancellation did not converge");
    assert.equal(first, samples.at(-1), "polling must stop at first CANCELED");
    assert.equal(ended("CANCELED", id, 2, first.body).endedAt, final.endedAt);
    assert.ok(time(final.endedAt) <= time(first.time), "D ended after the first CANCELED response");
    for (const sample of samples.slice(0, -1)) {
        checkActive(sample.body, "CANCELING");
        assert.ok(time(sample.start) <= time(final.endedAt));
    }
    for (const { body } of samples) assert.deepEqual(event(body, "CANCEL_REQUESTED"), requested);
    checkTransitionQuota("D.cancel.quota", final, samples.length > 1);
    checkEmpty(id, "D.empty", time(first.time));
    for (const stream of [jobs, pods]) {
        const gone = stream.at(-1);
        assert.equal(gone.type, "DELETED");
        assert.ok(time(gone.time) <= time(first.time), "insufficient evidence: D CANCELED observed before deletion notification");
        console.log("D", gone.object.kind, "DELETED", gone.time, "endedAt minus notification (ms)", time(final.endedAt) - time(gone.time));
    }
    console.log("PASS D cancellation first", final.endedAt, "first HTTP CANCELED", first.time, "no objects or held quota");
}

// A separate cluster read may straddle the commit. A later active detail
// establishes that quota was still held, even within the same millisecond.
function checkTransitionQuota(file, final, stillActive) {
    const sample = json(file);
    if (stillActive || time(sample.time) < time(final.endedAt)) quota(file, 2);
    else if (time(sample.start) > time(final.endedAt)) quota(file, 0);
    else quota(file, sample.body.admitted === 0 ? 0 : 2);
}

function checkExternalResult(id, final, observed, jobs) {
    const conflict = response("D.cancel", 409);
    assert.equal(conflict.code, "STATE_CONFLICT");
    assert.ok(conflict.message);
    assert.deepEqual(conflict.details, { taskId: id, operation: "cancel", status: final.status });
    assert.ok(!final.events.some(e => e.kind === "CANCEL_REQUESTED"));
    const end = time(final.endedAt);
    assert.ok(end <= time(json("D.cancel").time));
    // The condition can appear during a direct read. Its second-precision
    // timestamp cannot override an earlier read of the same nonterminal Job.
    const direct = json("D.observed");
    const job = direct.items.find(o => o.kind === "Job");
    const lastNonterminal = job && !terminal(job) ? direct : json("D.before");
    assert.ok(end >= time(lastNonterminal.start), "D ended before nonterminal Job query");
    if (observed.status === "RUNNING") {
        checkActive(observed, "RUNNING");
        assert.ok(end >= time(json("D.observed.task").start));
    } else {
        assert.equal(ended(final.status, id, 2, observed).endedAt, final.endedAt);
        assert.ok(end <= time(json("D.observed.task").time));
    }
    const conditions = jobs.map(e => terminal(e.object)).filter(Boolean);
    assert.ok(conditions.length, "D result without Job terminal condition");
    for (const condition of conditions) {
        assert.equal(condition.type, final.status === "COMPLETED" ? "Complete" : "Failed");
        assert.ok(time(condition.lastTransitionTime) <= end);
        for (const task of [observed, final]) {
            if (task.status !== "FAILED") continue;
            // Kubernetes omits an empty reason. The API preserves it as "".
            assert.equal(task.execution.failureReason, condition.reason ?? "");
            assert.equal(event(task, "FAILED").details.reason, condition.reason ?? "");
        }
    }
    console.log("PASS D result first", final.status, final.endedAt, "409; manual recovery not covered");
}

function checkExternalSamples(id, running) {
    const cancel = json("D.cancel");
    const path = "tasks/" + id;
    const quotas = ["D.running.quota", "D.observed.quota", "D.final.quota"];
    if (cancel.code === 202) quotas.push("D.cancel.quota");
    for (const file of quotas) {
        const sample = json(file);
        assert.equal(sample.method, "GET");
        assert.equal(sample.path, "cluster");
    }
    assert.equal(cancel.method, "POST");
    assert.equal(cancel.path, path + "/cancel");
    const samples = polls.filter(e => e.body.id === id || e.body.name === "D");
    const before = samples.filter(e => time(e.start) < time(cancel.time));
    if (cancel.code === 409) assert.equal(samples.length, before.length, "unexpected D poll after conflict");
    inOrder("final.quota", "D", ...before, "D.running");
    inOrder(cancel, "D.final", "D.final.quota");
    for (const { body } of before) checkActive(body, "RUNNING");
    const admission = event(running, "ADMITTED");
    assert.deepEqual(admission.details, { round: 1, gpus: 2 });
    for (const sample of [...samples, json("D.running"), json("D.observed.task"), json("D.final")]) {
        const task = sample.body;
        assert.equal(sample.method, "GET");
        assert.equal(sample.path, path);
        assert.equal(sample.code, 200);
        const pending = before.includes(sample) && task.execution.jobUid === null;
        checkExternalTask(task, id, pending ? null : running.execution.jobUid, sample.time);
        assert.deepEqual(event(task, "ADMITTED"), admission);
        if (pending) {
            assert.ok(!task.events.some(e => e.kind === "JOB_CREATED"));
        } else {
            assert.deepEqual(event(task, "JOB_CREATED"), event(running, "JOB_CREATED"));
        }
        if (task.status !== "CANCELING" && task.status !== "CANCELED") {
            assert.ok(!task.events.some(e => e.kind === "CANCEL_REQUESTED"));
        }
    }
}
