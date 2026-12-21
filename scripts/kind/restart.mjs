// Invoked by test-restart.sh. All platform processes share startup parameters
// and a database. The driver's watches span all three scenarios.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { closeSync, openSync, readFileSync } from "node:fs";
import { DatabaseSync } from "node:sqlite";
import { containerRunningState, controlledBy, createPodTracker, runningContainer } from "./design-pod.mjs";
import { resultSync } from "./job-patch.mjs";
import {
    checkWatches, kubectl, log, namespace, now, objects, observe, platformAPI, prefix, receivedAt, report, save, stopWatches, taskKey, wait,
} from "./platform-run.mjs";

const tmp = process.argv[3];
const database = tmp + "/platform.db";
const args = ["--mode=k8s", "--kube-context=kind-" + namespace, "--namespace=" + namespace,
    "--run-seconds=60", "--addr=127.0.0.1:0", "--db=" + database];
let platform;

async function start(stage, timeout) {
    const path = report + "/" + stage + ".log";
    const fd = openSync(path, "wx");
    const launched = now();
    platform = spawn(tmp + "/platform", args, { stdio: ["ignore", fd, fd] });
    closeSync(fd);
    await once(platform, "spawn");
    const deadline = Date.parse(launched) + timeout;
    const address = await wait(stage + " HTTP address", deadline, () => {
        assert.ok(platform.exitCode === null && !platform.signalCode, "platform exited, see " + path);
        return readFileSync(path, "utf8").match(/ addr=(127\.0\.0\.1:\d+) /)?.[1];
    }, 50);
    const api = platformAPI("http://" + address);
    await api.quota(stage + ".quota");
    const ready = now();
    save(stage, { pid: platform.pid, args, launched, address, ready });
    log(stage, platform.pid, "launched", launched, "HTTP ready", ready, address);
    return { api, deadline };
}

async function stop(signal, file) {
    const pid = platform.pid;
    const exit = once(platform, "exit");
    const sent = now();
    assert.ok(platform.kill(signal));
    const [code, received] = await exit;
    const time = now();
    platform = undefined;
    log(pid, "exited", code, received);
    if (signal === "SIGKILL") {
        save(file, { pid, sent, time, code, signal: received });
        assert.equal(received, signal);
    } else {
        assert.equal(code, 0);
    }
}

function snapshot(id, file) {
    const start = now();
    const list = objects("jobs,pods", taskKey + "=" + id);
    save(file, { start, time: now(), id, ...list });
    return list.items;
}

function confirmEmpty(id, file) {
    assert.deepEqual(snapshot(id, file), []);
}

async function waitRunning(api, id, name, jobs, pods) {
    await wait(name + " Pod Running", Date.now() + 60000, async () => {
        const { execution, events } = await api.detail(id);
        const pod = pods.get(id)?.object;
        return execution.podPhase === "Running" && execution.jobUid && runningContainer(pod, "task") &&
            controlledBy(pod, execution.jobUid) && jobs.get(id)?.object.metadata.uid === execution.jobUid &&
            (name !== "C" || events.some(e => e.kind === "POD_STARTED"));
    });
}

// Reproduce the missing write-back only in the stopped experiment database.
function inject(id, uid) {
    const db = new DatabaseSync(database);
    let after;
    try {
        const task = db.prepare("SELECT * FROM tasks WHERE id = ?");
        const events = db.prepare("SELECT * FROM task_events WHERE task_id = ? ORDER BY event_seq");
        const snapshot = () => ({ time: now(), task: task.get(id), events: events.all(id) });
        db.exec("BEGIN IMMEDIATE");
        save("C.original", snapshot());
        const changes = {};
        const update = db.prepare(`UPDATE tasks SET job_uid = NULL, pod_phase = NULL, pod_node = NULL, observed_at = NULL
            WHERE id = ? AND status = 'RUNNING' AND execution_round = 1 AND job_uid = ? AND pod_phase = 'Running'`);
        changes.task = update.run(id, uid).changes;
        const remove = db.prepare("DELETE FROM task_events WHERE task_id = ? AND kind = ?");
        for (const kind of ["JOB_CREATED", "POD_STARTED"]) changes[kind] = remove.run(id, kind).changes;
        after = { ...snapshot(), changes };
        log("S1 database injection", changes);
        assert.deepEqual(changes, { task: 1, JOB_CREATED: 1, POD_STARTED: 1 }, "invalid injection: row counts");
        assert.equal(after.task.status, "RUNNING", "invalid injection: status");
        for (const key of ["job_uid", "pod_phase", "pod_node", "observed_at"]) {
            assert.equal(after.task[key], null, "invalid injection: " + key);
        }
        assert.deepEqual(after.events.map(e => e.kind), ["SUBMITTED", "ADMITTED"], "invalid injection: events");
        db.exec("COMMIT");
        save("C.injected", after);
    } catch (error) {
        if (after && db.isTransaction) save("C.injection-failed", { ...after, committed: false });
        throw error;
    } finally {
        db.close(); // Rolls back an uncommitted injection on any failed assertion.
    }
}

async function claim(before, jobs, pods) {
    const c = await before.submit("C", 2);
    await waitRunning(before, c, "C", jobs, pods);
    const running = await before.detail(c, "C.running");
    const { name, uid } = jobs.get(c).object.metadata;
    assert.equal(running.execution.jobUid, uid);
    checkWatches();
    await stop("SIGKILL", "C.stopped");
    inject(c, uid);
    const { api, deadline } = await start("C.restart", 60000);
    await wait("C claimed before Job completion", deadline, async () => {
        const task = await api.detail(c);
        assert.equal(task.status, "RUNNING", "insufficient evidence: C ended before claim snapshot");
        return task.execution.jobUid;
    }, 100);
    const claimed = await api.detail(c, "C.claimed");
    const requested = now();
    const job = JSON.parse(kubectl(["get", "job", name, "-o", "json"]));
    save("C.job", { start: requested, time: now(), job });
    assert.equal(job.metadata.uid, uid);
    assert.ok(!job.status?.conditions?.some(c => ["Complete", "Failed"].includes(c.type) && c.status === "True"),
        "insufficient evidence: C Job already terminal");
    assert.equal(claimed.status, "RUNNING");
    assert.equal(claimed.execution.jobUid, uid);
    assert.deepEqual(claimed.events.filter(e => e.kind === "JOB_CREATED").map(e => e.details.jobUid), [uid]);
    await api.waitForStatus(c, "COMPLETED", Date.now() + 150000);
    await api.detail(c, "C.completed");
    await api.quota("C.completed.quota");
    await stop("SIGTERM");
}

async function externalDeletion(api, jobs, pods, trackers) {
    const id = await api.submit("D", 2);
    await waitRunning(api, id, "D", jobs, pods);
    const running = await api.detail(id, "D.running");
    await api.quota("D.running.quota");
    const before = snapshot(id, "D.before");
    const job = before.find(o => o.kind === "Job");
    const { name, uid, labels, finalizers, deletionTimestamp } = job.metadata;
    assert.equal(name, "mini-ai-t" + id + "-r1");
    assert.equal(uid, running.execution.jobUid);
    assert.equal(labels[taskKey], id);
    assert.equal(labels[prefix + "round"], "1");
    assert.equal(labels[prefix + "managed-by"], "mini-ai-platform");
    assert.ok(!deletionTimestamp && finalizers?.includes(resultSync));
    assert.ok(before.some(o => o.kind === "Pod" && controlledBy(o, uid) && runningContainer(o, "task")));
    checkWatches();
    const args = ["delete", "job", name, "--cascade=background", "--wait=false"];
    const start = now();
    const output = kubectl(args);
    save("D.delete", { start, time: now(), args, output });

    // A protected Job may retain its running Pod. Bound the observation
    // window without requiring either a terminal condition or Pod removal.
    const observeUntil = Date.now() + 5000;
    await wait("D deletion visible and Pod stopped, Job terminal or observation window elapsed", Date.now() + 15000, () => {
        const { type, object } = jobs.get(id);
        const pod = pods.get(id);
        return type === "DELETED" || (object.metadata.deletionTimestamp &&
            (pod.type === "DELETED" || !containerRunningState(pod.object, "task") || Date.now() >= observeUntil ||
             object.status?.conditions?.some(c => ["Complete", "Failed"].includes(c.type) && c.status === "True")));
    });
    const observed = snapshot(id, "D.observed");
    log("D after external deletion", observed.map(o => ({
        kind: o.kind, deleting: !!o.metadata.deletionTimestamp,
        ...(o.kind === "Pod" ? { running: !!containerRunningState(o, "task") } : { conditions: o.status?.conditions ?? [] }),
    })));
    await api.quota("D.observed.quota");
    await api.detail(id, "D.observed.task");
    const attempt = await api.tryCancel(id, "D.cancel");
    const deadline = Date.parse(attempt.time) + 30000;
    if (attempt.code === 202) {
        await api.quota("D.cancel.quota");
        await api.waitForStatus(id, "CANCELED", deadline);
        confirmEmpty(id, "D.empty");
    } else {
        assert.equal(attempt.code, 409);
    }
    await wait("D Job and Pod deletion notifications", deadline, () =>
        jobs.get(id).type === "DELETED" && trackers.get(id).allDeleted());
    await api.detail(id, "D.final");
    await api.quota("D.final.quota");
}

async function run() {
    const { api: first } = await start("C.initial", 60000);
    const timeout = 1200;
    const jobs = observe("jobs", "/apis/batch/v1", { timeout });
    const trackers = new Map();
    const pods = observe("pods", "/api/v1", { timeout, inspect(event) {
        const id = event.object.metadata.labels[taskKey];
        if (!trackers.has(id)) trackers.set(id, createPodTracker());
        trackers.get(id).observe(event);
    } });
    await claim(first, jobs, pods);
    const { api: before } = await start("initial", 60000);
    const a = await before.submit("A", 4);
    const b = await before.submit("B", 4);
    await waitRunning(before, a, "A", jobs, pods);
    const running = await before.detail(a, "running");
    const queued = await before.detail(b, "queued");
    assert.equal(queued.queueReason.kind, "INSUFFICIENT_TOTAL");
    await before.quota("before");
    checkWatches();
    await stop("SIGKILL", "stopped");

    const job = () => {
        const event = jobs.get(a);
        assert.notEqual(event.type, "DELETED", "A disappeared during downtime");
        assert.equal(event.object.metadata.uid, running.execution.jobUid);
        return event.object;
    };
    const complete = () => job().status?.conditions?.some(c => c.type === "Complete" && c.status === "True");
    const completion = await wait("A Complete", Date.now() + 150000, () => complete() && job().status.completionTime);
    log("A completed", completion);
    await wait("TTL deletion blocked only by result-sync, no Pods", Date.parse(completion) + 400000, () => {
        const { deletionTimestamp, finalizers } = job().metadata;
        return complete() && deletionTimestamp && finalizers?.length === 1 && finalizers[0] === resultSync &&
            trackers.get(a).allDeleted();
    });
    checkWatches();
    save("protected", jobs.get(a));
    const { api, deadline } = await start("restart", 30000);
    await api.waitForStatus(a, "COMPLETED", deadline);
    await wait("A Job DELETED", deadline, () => {
        const event = jobs.get(a);
        assert.equal(event.object.metadata.uid, running.execution.jobUid);
        return event.type === "DELETED" && event;
    }, 100, receivedAt);
    await api.detail(a, "completed");
    confirmEmpty(a, "A.empty");
    await api.detail(b, "promoted");
    await api.quota("promoted.quota");

    await api.cancel(b, "cancel");
    await api.waitForStatus(b, "CANCELED", Date.now() + 30000);
    confirmEmpty(b, "B.empty");
    await api.detail(b, "canceled");
    await api.detail(a, "final");
    await api.quota("final.quota");
    await externalDeletion(api, jobs, pods, trackers);
    checkWatches();
    save("watched", { until: now(), timeout });
}

try {
    await run();
} finally {
    stopWatches();
    if (platform?.pid && platform.exitCode === null && !platform.signalCode) await stop("SIGTERM");
}
