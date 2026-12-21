// Invoked by test-restart.sh. The two API servers share only their startup
// parameters and database. The driver's watches outlive both processes.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { closeSync, openSync, readFileSync } from "node:fs";
import { controlledBy, createPodTracker, runningContainer } from "./design-pod.mjs";
import { resultSync } from "./job-patch.mjs";
import {
    checkWatches, log, namespace, now, objects, observe, platformAPI, report, save, stopWatches, taskKey, wait,
} from "./platform-run.mjs";

const tmp = process.argv[3];
const args = ["--mode=k8s", "--kube-context=kind-" + namespace, "--namespace=" + namespace,
    "--run-seconds=60", "--addr=127.0.0.1:0", "--db=" + tmp + "/platform.db"];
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

async function stop(signal) {
    const pid = platform.pid;
    const exit = once(platform, "exit");
    const sent = now();
    assert.ok(platform.kill(signal));
    const [code, received] = await exit;
    const time = now();
    platform = undefined;
    log(pid, "exited", code, received);
    if (signal === "SIGKILL") {
        save("stopped", { pid, sent, time, code, signal: received });
        assert.equal(received, signal);
    } else {
        assert.equal(code, 0);
    }
}

function confirmEmpty(id, file) {
    const start = now();
    const list = objects("jobs,pods", taskKey + "=" + id);
    save(file, { start, time: now(), id, ...list });
    assert.deepEqual(list.items, []);
}

async function run() {
    const { api: before } = await start("initial", 60000);
    const timeout = 1200;
    const jobs = observe("jobs", "/apis/batch/v1", { timeout });
    const trackers = new Map();
    const pods = observe("pods", "/api/v1", { timeout, inspect(event) {
        const id = event.object.metadata.labels[taskKey];
        if (!trackers.has(id)) trackers.set(id, createPodTracker());
        trackers.get(id).observe(event);
    } });
    const a = await before.submit("A", 4);
    const b = await before.submit("B", 4);
    await wait("A Pod Running", Date.now() + 60000, async () => {
        const { execution } = await before.detail(a);
        const pod = pods.get(a)?.object;
        return execution.podPhase === "Running" && execution.jobUid && runningContainer(pod, "task") &&
            controlledBy(pod, execution.jobUid) && jobs.get(a)?.object.metadata.uid === execution.jobUid;
    });
    const running = await before.detail(a, "running");
    const queued = await before.detail(b, "queued");
    assert.equal(queued.queueReason.kind, "INSUFFICIENT_TOTAL");
    await before.quota("before");
    checkWatches();
    await stop("SIGKILL");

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
    await wait("A COMPLETED", deadline, async () => (await api.detail(a)).status === "COMPLETED");
    await wait("A Job DELETED", deadline, () => {
        const event = jobs.get(a);
        assert.equal(event.object.metadata.uid, running.execution.jobUid);
        return event.type === "DELETED" && event;
    }, 100, event => Date.parse(event.time));
    await api.detail(a, "completed");
    confirmEmpty(a, "A.empty");
    await api.detail(b, "promoted");
    await api.quota("promoted.quota");

    await api.cancel(b, "cancel");
    await wait("B canceled", Date.now() + 30000, async () => (await api.detail(b)).status === "CANCELED");
    confirmEmpty(b, "B.empty");
    await api.detail(b, "canceled");
    await api.detail(a, "final");
    await api.quota("final.quota");
    checkWatches();
    save("watched", { until: now(), timeout });
}

try {
    await run();
} finally {
    stopWatches();
    if (platform?.pid && platform.exitCode === null && !platform.signalCode) await stop("SIGTERM");
}
