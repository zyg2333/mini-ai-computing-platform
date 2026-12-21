// Run only via test-dispatch.sh with the dedicated kind credentials.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { existsSync, readFileSync } from "node:fs";
import { blockerStartedAt, controlledBy, worker } from "./design-pod.mjs";
import { resultSync, resultSyncPatch } from "./job-patch.mjs";
import {
    kubectl, log, manager, namespace, objects, observe, platformAPI, prefix, report, save, stopWatches, taskKey, wait,
} from "./platform-run.mjs";

const url = process.argv[3];
const { submit, detail, quota, cancel } = platformAPI(url);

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
    save("blocker.input", job);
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
    await detail(id);
    await quota("cancel.after");
}

// Run after the server has stopped, including on HTTP failure. Never remove
// a replacement Job by name, or a finalizer owned by another controller.
function removeJob({ metadata }, recorded, observed) {
    const { name, uid } = metadata;
    assert.ok(uid && (!recorded || uid === recorded) && (!observed || uid === observed),
        "refusing to remove " + name + " with unexpected UID " + uid);
    const patch = resultSyncPatch(metadata);
    if (patch) kubectl(["patch", "job", name, "--type=json", "-p", JSON.stringify(patch)]);
    if (!metadata.deletionTimestamp) {
        log("cleanup", name, uid);
        kubectl(["delete", "--raw", "/apis/batch/v1/namespaces/" + namespace + "/jobs/" + name, "-f", "-"],
            JSON.stringify({ propagationPolicy: "Foreground", preconditions: { uid } }));
    }
}

async function cleanup(path) {
    // A POST may commit even when the caller never receives the task ID.
    const { DatabaseSync } = await import("node:sqlite");
    const db = new DatabaseSync(path, { readOnly: true });
    const tasks = new Map(db.prepare("SELECT id, job_uid FROM tasks WHERE execution_round = 1")
        .all().map(row => [row.id, row.job_uid]));
    db.close();
    const errors = [];
    // The watch can see a Job before the worker persists its UID.
    const first = new Map();
    if (existsSync(report + "/jobs.jsonl")) {
        for (const line of readFileSync(report + "/jobs.jsonl", "utf8").trim().split("\n")) {
            const { name, uid } = JSON.parse(line).object.metadata;
            if (!first.has(name)) first.set(name, uid);
        }
    }
    const selectors = [manager];
    let blocker;
    if (existsSync(report + "/blocker.input.json")) {
        const input = JSON.parse(readFileSync(report + "/blocker.input.json", "utf8"));
        selectors.unshift(blockerKey + "=" + input.metadata.labels[blockerKey]);
        if (existsSync(report + "/blocker.json")) {
            blocker = JSON.parse(readFileSync(report + "/blocker.json", "utf8")).metadata;
        }
    }
    for (const selector of selectors) {
        try {
            for (const job of objects("jobs", selector).items) {
                const { name, labels } = job.metadata;
                const id = labels[taskKey];
                try {
                    if (selector === manager) {
                        if (!tasks.has(id) || labels[prefix + "round"] !== "1" || name !== "mini-ai-t" + id + "-r1") continue;
                        removeJob(job, tasks.get(id), first.get(name));
                    } else {
                        if (blocker) assert.equal(name, blocker.name);
                        removeJob(job, blocker?.uid);
                    }
                } catch (error) { errors.push(error); }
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
        if (job?.status?.completionTime && !job.metadata.finalizers?.includes(resultSync)) return job;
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

if (url === "--cleanup") await cleanup(process.argv[4]);
else await run().finally(stopWatches);
