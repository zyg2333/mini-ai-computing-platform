// Run only via test-dispatch.sh with the dedicated kind credentials.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { appendFileSync, readFileSync, writeFileSync } from "node:fs";
import { setTimeout as sleep } from "node:timers/promises";
import { blockerStartedAt, controlledBy, worker } from "./design-pod.mjs";
import { watchEvents } from "./watch-events.mjs";

const [, , report, url] = process.argv;
const namespace = "mini-ai-gate";
const prefix = "mini-ai-platform.io/";
const manager = prefix + "managed-by=mini-ai-platform";
const taskKey = prefix + "task-id";
const now = () => new Date().toISOString();
const log = (...args) => console.log(now(), ...args);
const save = (file, data) => writeFileSync(report + "/" + file + ".json", JSON.stringify(data, null, 2) + "\n");
const tasks = [];
const watches = [];
const abort = new AbortController();
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => abort.abort(new Error(sig)));

function kubectl(args, input) {
    return execFileSync("kubectl", ["--context", "kind-mini-ai-gate", "-n", namespace, "--request-timeout=10s", ...args],
        { input, encoding: "utf8", stdio: ["pipe", "pipe", "inherit"] });
}

const objects = (kind, selector) => JSON.parse(kubectl(["get", kind, "-l", selector, "-o", "json"]));

async function wait(description, deadline, probe, interval = 300) {
    log("waiting for", description, "until", new Date(deadline).toISOString());
    for (;;) {
        abort.signal.throwIfAborted();
        for (const watch of watches) watch.assertAlive();
        const result = await probe();
        if (Date.now() > deadline) throw new Error(now() + " timed out waiting for " + description);
        if (result) return result;
        await sleep(interval, null, { signal: abort.signal });
    }
}

async function api(path, file, method = "GET", payload) {
    const start = now();
    const reply = await fetch(url + "/api/" + path, {
        method, signal: AbortSignal.timeout(5000),
        headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
    });
    const body = await reply.json();
    const entry = { start, time: now(), path, method, code: reply.status, body };
    if (file) save(file, entry);
    else appendFileSync(report + "/poll.jsonl", JSON.stringify(entry) + "\n");
    assert.ok(reply.ok, JSON.stringify(entry));
    return body;
}

async function submit(name, requestedGpus) {
    abort.signal.throwIfAborted();
    const task = await api("tasks", name, "POST", { name, requestedGpus });
    tasks.push(task.id);
    save("targets", { tasks, blockerID });
    log(name, task.id, task.status);
    return task.id;
}

const detail = (id, file) => api("tasks/" + id, file);
const quota = file => api("cluster", file);
const cancel = (id, file) => api("tasks/" + id + "/cancel", file, "POST");

async function stopTasks(...ids) {
    for (const id of ids) await cancel(id);
    await wait("cancellation " + ids, Date.now() + 30000, async () => {
        for (const id of ids) if ((await detail(id)).status !== "CANCELED") return false;
        return true;
    });
}

async function admission() {
    await quota("initial");
    const four = await submit("four", 4);
    const two = await submit("two", 2);
    const one = await submit("one", 1);
    await quota("full");
    await stopTasks(one, four, two);
}

// Start both watches at empty lists, before any measured submission. Retain
// independent arrival times even when two objects disappear between HTTP polls.
function observe(kind, apiPath) {
    const path = apiPath + "/namespaces/" + namespace + "/" + kind + "?";
    const params = new URLSearchParams({ labelSelector: manager });
    const before = JSON.parse(kubectl(["get", "--raw", path + params]));
    save(kind + ".before", before);
    assert.deepEqual(before.items, []);
    assert.ok(before.metadata.resourceVersion);
    params.set("resourceVersion", before.metadata.resourceVersion);
    const latest = new Map();
    watches.push(watchEvents(report, kind, path, params, event => {
        const { metadata } = event.object;
        latest.set(metadata.labels[taskKey], event);
        if (event.type === "DELETED") console.log(event.time, kind, metadata.name, event.type);
    }));
    return latest;
}

async function dispatch(name, gpus, phase) {
    const id = await submit(name, gpus);
    await wait(name + " Pod " + phase, Date.now() + 60000, async () =>
        (await detail(id)).execution.podPhase === phase);
    await detail(id, name + ".observed");
    log("observe in browser", url, name, phase);
    return id;
}

async function finish(id, status, deadline) {
    await wait(id + " " + status, deadline, async () => {
        const task = await detail(id);
        if (task.status === "RUNNING") return false;
        assert.equal(task.status, status);
        return true;
    }, 1000);
    log(id, status);
    await detail(id, status);
    await quota(status + ".quota");
}

const blockerKey = prefix + "dispatch-run";
const blockerID = randomUUID();
const blockerSelector = blockerKey + "=" + blockerID;

async function failure() {
    const job = JSON.parse(kubectl(["create", "--dry-run=client", "-f", "deploy/kind/manifests/gpu-4.yaml", "-o", "json"]));
    for (const meta of [job.metadata, job.spec.template.metadata ??= {}]) {
        (meta.labels ??= {})[blockerKey] = blockerID;
    }
    const created = JSON.parse(kubectl(["create", "-f", "-", "-o", "json"], JSON.stringify(job)));
    save("blocker", created);
    const running = () => objects("pods", blockerSelector).items.find(pod =>
        controlledBy(pod, created.metadata.uid) && pod.spec.nodeName === worker && blockerStartedAt(pod));
    save("blocker.running", await wait("4-GPU blocker", Date.now() + 60000, running));
    await quota("blocked");
    const a = await dispatch("deadline-A", 4, "Pending");
    const b = await submit("deadline-B", 3);
    await quota("pending");
    const { items: [current] } = objects("jobs", manager + "," + taskKey + "=" + a);
    save("deadline.start", current);
    await finish(a, "FAILED", Date.parse(current.status.startTime) + 150000);
    await detail(b, "promoted");
    const blocker = running();
    assert.ok(blocker);
    save("blocker.after", blocker);
    await stopTasks(b);
}

async function cancellation(jobs, pods) {
    const id = await dispatch("cancel", 2, "Running");
    await quota("cancel.before");
    const deadline = Date.now() + 30000;
    await cancel(id, "accepted");
    await quota("cancel.during");
    await cancel(id, "repeated");
    await wait("CANCELED and both delete notifications", deadline, async () => {
        const task = await detail(id);
        await quota();
        return task.status === "CANCELED" && jobs.get(id)?.type === "DELETED" && pods.get(id)?.type === "DELETED";
    }, 100);
    save("cancel.empty", objects("jobs,pods", manager + "," + taskKey + "=" + id));
    await detail(id, "CANCELED");
    await cancel(id, "again");
    await quota("cancel.after");
}

// Run after the server has stopped, including on HTTP failure. Never remove
// a replacement Job by name, or a finalizer owned by another controller.
function removeJob({ metadata }) {
    const { name, uid, labels, finalizers = [] } = metadata;
    const index = finalizers.indexOf(prefix + "result-sync");
    if (index >= 0) {
        const path = "/metadata/finalizers/" + index;
        kubectl(["patch", "job", name, "--type=json", "-p", JSON.stringify([
            { op: "test", path: "/metadata/uid", value: uid },
            { op: "test", path: "/metadata/labels", value: labels },
            { op: "test", path, value: prefix + "result-sync" },
            { op: "remove", path },
        ])]);
    }
    if (!metadata.deletionTimestamp) {
        log("cleanup", name, uid);
        kubectl(["delete", "--raw", "/apis/batch/v1/namespaces/" + namespace + "/jobs/" + name, "-f", "-"],
            JSON.stringify({ propagationPolicy: "Foreground", preconditions: { uid } }));
    }
}

async function cleanup() {
    const targets = JSON.parse(readFileSync(report + "/targets.json", "utf8"));
    const errors = [];
    const selectors = [blockerKey + "=" + targets.blockerID, manager];
    for (const selector of selectors) {
        try {
            for (const job of objects("jobs", selector).items) {
                const { name, labels } = job.metadata;
                const id = labels[taskKey];
                if (selector === manager && !(targets.tasks.includes(id) && labels[prefix + "round"] === "1" &&
                    name === "mini-ai-t" + id + "-r1")) continue;
                try { removeJob(job); } catch (error) { errors.push(error); }
            }
        } catch (error) { errors.push(error); }
    }
    await wait("cleanup of blocker and platform objects", Date.now() + 30000, () => {
        const items = selectors.flatMap(selector => objects("jobs,pods", selector).items);
        save("cleanup", { items });
        return errors.length || !items.length;
    });
    if (errors.length) throw new AggregateError(errors, "cleanup failed");
    log("no managed Jobs or Pods");
}

async function run() {
    await admission();
    const jobs = observe("jobs", "/apis/batch/v1");
    const pods = observe("pods", "/api/v1");
    const success = await dispatch("success", 2, "Running");
    await finish(success, "COMPLETED", Date.now() + 120000);
    const completed = await wait("unprotected completed Job", Date.now() + 15000, () => {
        const job = jobs.get(success)?.object;
        if (job?.status?.completionTime && !job.metadata.finalizers?.includes(prefix + "result-sync")) return job;
    });
    save("unprotected", completed);
    log("waiting for TTL while exercising deadline and cancellation");
    await failure();
    await cancellation(jobs, pods);
    await wait("TTL deletion", Date.parse(completed.status.completionTime) + 360000, () =>
        jobs.get(success)?.type === "DELETED" && pods.get(success)?.type === "DELETED");
    save("ttl.empty", objects("jobs,pods", manager + "," + taskKey + "=" + success));
    await detail(success, "success.final");
}

if (url === "--cleanup") await cleanup();
else await run().finally(() => {
    for (const watch of watches) watch.stop();
});
