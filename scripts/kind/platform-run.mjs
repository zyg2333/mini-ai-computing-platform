// Shared by the manual platform experiments, each in its own CLI process.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import { setTimeout as sleep } from "node:timers/promises";
import { watchEvents } from "./watch-events.mjs";

export const report = process.argv[2];
export const namespace = "mini-ai-gate";
export const prefix = "mini-ai-platform.io/";
export const manager = prefix + "managed-by=mini-ai-platform";
export const taskKey = prefix + "task-id";
export const now = () => new Date().toISOString();
export const receivedAt = sample => Date.parse(sample.time);
export const log = (...args) => console.log(now(), ...args);
export const save = (file, data) => fs.writeFileSync(report + "/" + file + ".json", JSON.stringify(data, null, 2) + "\n");
const watches = [];
const abort = new AbortController();
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => abort.abort(new Error(sig)));

export function kubectl(args, input) {
    return execFileSync("kubectl", ["--context", "kind-mini-ai-gate", "-n", namespace, "--request-timeout=10s", ...args],
        { input, encoding: "utf8", stdio: ["pipe", "pipe", "inherit"] });
}

export const objects = (kind, selector) => JSON.parse(kubectl(["get", kind, "-l", selector, "-o", "json"]));

export async function wait(description, deadline, probe, interval = 300, observedAt = Date.now) {
    log("waiting for", description, "until", new Date(deadline).toISOString());
    for (;;) {
        abort.signal.throwIfAborted();
        checkWatches();
        const result = await probe();
        // A buffered watch event or a recorded HTTP response may predate this check.
        const at = result ? observedAt(result) : Date.now();
        if (!(at <= deadline)) throw new Error(now() + " timed out waiting for " + description);
        if (result) return result;
        await sleep(interval, null, { signal: abort.signal });
    }
}

export function waitForDeletions(id, deadline, jobs, pods, tracker) {
    return wait(id + " Job and Pod deletion notifications", deadline, () => {
        const job = jobs.get(id);
        return job.type === "DELETED" && tracker.allDeleted() && [job, pods.get(id)];
    }, 300, ([job, pod]) => Math.max(receivedAt(job), receivedAt(pod)));
}

export function platformAPI(url) {
    async function request(path, file, method = "GET", payload, allowConflict = false) {
        const start = now();
        const reply = await fetch(url + "/api/" + path, {
            method, signal: AbortSignal.timeout(5000),
            headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
        });
        const body = await reply.json();
        const entry = { start, time: now(), path, method, code: reply.status, body };
        if (file) save(file, entry);
        else fs.appendFileSync(report + "/poll.jsonl", JSON.stringify(entry) + "\n");
        assert.ok(reply.ok || (allowConflict && reply.status === 409), JSON.stringify(entry));
        return entry;
    }

    const api = async (...args) => (await request(...args)).body;

    async function submit(name, requestedGpus) {
        abort.signal.throwIfAborted();
        const task = await api("tasks", name, "POST", { name, requestedGpus });
        log(name, task.id, task.status);
        return task.id;
    }

    const detail = (id, file) => api("tasks/" + id, file);
    const quota = file => api("cluster", file);
    const cancel = (id, file) => api("tasks/" + id + "/cancel", file, "POST");

    const tryCancel = (id, file) => request("tasks/" + id + "/cancel", file, "POST", undefined, true);

    function waitForStatus(id, status, deadline) {
        return wait(id + " " + status, deadline, async () => {
            const sample = await request("tasks/" + id);
            return sample.body.status === status && sample;
        }, 300, receivedAt);
    }

    return { submit, detail, quota, cancel, tryCancel, waitForStatus };
}

// Start both watches at empty lists, before any measured submission. Retain
// independent arrival times even when two objects disappear between HTTP polls.
export function observe(kind, apiPath, { inspect, timeout } = {}) {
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
        inspect?.(event);
        if (event.type === "DELETED") console.log(event.time, kind, metadata.name, event.type);
    }, timeout));
    return latest;
}

export function checkWatches() {
    for (const watch of watches) watch.assertAlive();
}

export function stopWatches() {
    for (const watch of watches) watch.stop();
}
