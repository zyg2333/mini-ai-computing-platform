// Invoked by test-design.sh with credentials from the dedicated kind control plane.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { createInterface } from "node:readline";
import { appendFileSync, writeFileSync } from "node:fs";
import { setTimeout as sleep } from "node:timers/promises";
import { beforeDeadline, observeDeadline, waitForHold } from "./design-deadline.mjs";
import { blockerStartedAt, controlledBy, createPodTracker, runningContainer, runKey, worker } from "./design-pod.mjs";

const [, , report, mode] = process.argv;
const namespace = "mini-ai-platform";
const prefix = "mini-ai-platform.io/";
const managedByKey = prefix + "managed-by";
const platformManager = "mini-ai-platform";
const resultSync = prefix + "result-sync";
const context = ["--context", "kind-mini-ai-gate"];
const abort = new AbortController();
const { signal } = abort;
for (const sig of ["SIGINT", "SIGTERM"]) {
    process.on(sig, () => abort.abort(new Error(sig)));
}

function kubectl(args, { input, timeout } = {}) {
    return execFileSync("kubectl", [...context, "--request-timeout=10s", ...args], {
        input, timeout, encoding: "utf8", stdio: ["pipe", "pipe", "inherit"],
    }).trim();
}
const get = (args, options) => kubectl(["-n", namespace, "get", ...args], options);
const getJSON = (args, options) => JSON.parse(get([...args, "-o", "json"], options));
const save = (file, data) => writeFileSync(report + "/" + file + ".json", JSON.stringify(data, null, 2) + "\n");
const now = () => new Date().toISOString();

function manifest(path) {
    return JSON.parse(kubectl(["create", "--dry-run=client", "-f", path, "-o", "json"]));
}

const sample = manifest("internal/jobmanifest/testdata/S1.yaml");
const managed = manifest("internal/jobmanifest/testdata/S2.yaml");
assert.equal(sample.metadata.namespace, namespace);
assert.equal(managed.metadata.namespace, namespace);
assert.equal(managed.metadata.name, sample.metadata.name);
assert.equal(managed.metadata.labels[managedByKey], platformManager);
assert.deepEqual(managed.metadata.finalizers, [resultSync]);
const resources = kubectl(["api-resources", "--verbs=list", "--namespaced", "-o", "name"]).split("\n");

function preflight(stage) {
    signal.throwIfAborted();
    assert.equal(get(["job", sample.metadata.name, "--ignore-not-found", "-o", "name"]), "", "same-name Job exists");
    const existing = get([resources.join(","), "-l", managedByKey + "=" + platformManager, "-o", "name"]);
    assert.equal(existing, "", "platform-managed objects exist");
    console.log(now(), stage, "no same-name Job or platform-managed objects");
}

// Keep the intended identity even if create succeeds but its reply is lost.
function prepareJob(source, key, id) {
    const job = structuredClone(source);
    job.metadata.namespace = namespace;
    job.metadata.name ??= job.metadata.generateName + id;
    for (const meta of [job.metadata, job.spec.template.metadata ??= {}]) {
        (meta.labels ??= {})[key] = id;
    }
    return { job, selector: key + "=" + id, name: job.metadata.name };
}

function checkIdentity(target, { metadata }) {
    assert.equal(metadata.namespace, namespace);
    assert.equal(metadata.name, target.name);
    assert.ok(metadata.uid);
    for (const [key, value] of Object.entries(target.job.metadata.labels)) {
        assert.equal(metadata.labels[key], value, key);
    }
    assert.equal(metadata.labels[managedByKey], target.job.metadata.labels[managedByKey]);
    if (target.uid) assert.equal(metadata.uid, target.uid);
}

async function submit(target, file, interrupt = false) {
    signal.throwIfAborted();
    save(file + ".input", target.job);
    console.log(now(), "create", target.name, target.selector);
    target.submitted = true;
    const reply = kubectl(["create", "-f", "-", "-o", interrupt ? "name" : "json"], { input: JSON.stringify(target.job) });
    if (interrupt) {
        console.log(now(), reply, "created, sending SIGINT before recording UID");
        process.kill(process.pid, "SIGINT");
        await sleep(2000, null, { signal });
        assert.fail("SIGINT not received");
    }
    const created = JSON.parse(reply);
    checkIdentity(target, created);
    target.uid = created.metadata.uid;
    save(file + ".created", created);
    console.log(now(), target.name, "uid=" + target.uid);
    return created;
}

function release(target, current, file) {
    checkIdentity(target, current);
    const { uid, labels, finalizers } = current.metadata;
    assert.equal(uid, target.uid);
    assert.equal(labels[managedByKey], platformManager);
    const index = finalizers.indexOf(resultSync);
    assert.ok(index >= 0);
    const path = "/metadata/finalizers/" + index;
    const patch = [
        { op: "test", path: "/metadata/uid", value: uid },
        { op: "test", path: "/metadata/labels", value: labels },
        { op: "test", path, value: resultSync },
        { op: "remove", path },
    ];
    const requestedAt = now();
    console.log(requestedAt, "patch", target.name, "uid=" + uid, JSON.stringify(patch));
    const updated = JSON.parse(kubectl(["-n", namespace, "patch", "job", target.name,
        "--type=json", "-p", JSON.stringify(patch), "-o", "json"]));
    save(file, { requestedAt, patch, updated });
    checkIdentity(target, updated);
    assert.ok(!updated.metadata.finalizers?.includes(resultSync));
    return { requestedAt, updated };
}

async function remove(target) {
    if (!target.submitted) return;
    const { name, selector } = target;
    if (!target.uid) {
        // A request interrupted at the client may still be in flight at the API server.
        const deadline = Date.now() + 10000;
        while (!target.uid) {
            const [found] = getJSON(["jobs", "-l", selector, "--field-selector", "metadata.name=" + name]).items;
            if (found) {
                checkIdentity(target, found);
                target.uid = found.metadata.uid;
                console.log(now(), "recovered", name, selector, "uid=" + target.uid);
                break;
            }
            if (Date.now() >= deadline) return;
            await sleep(500);
        }
    }
    const observed = get(["job", name, "--ignore-not-found", "-o", "json"]);
    if (!observed) return;
    let current = JSON.parse(observed);
    checkIdentity(target, current);
    if (target.job.metadata.finalizers?.includes(resultSync) && current.metadata.finalizers?.includes(resultSync)) {
        current = release(target, current, "cleanup.patch").updated;
    }
    if (current.metadata.deletionTimestamp) return;
    // kubectl delete by name alone cannot guard against replacement after GET.
    const options = { propagationPolicy: "Background", preconditions: { uid: target.uid } };
    const requestedAt = now();
    console.log(requestedAt, "delete", name, "uid=" + target.uid);
    kubectl(["delete", "--raw", "/apis/batch/v1/namespaces/" + namespace + "/jobs/" + name, "-f", "-"],
        { input: JSON.stringify(options) });
    return { requestedAt, uid: target.uid };
}

async function cleanup(stage, ...targets) {
    const { selector } = targets[0];
    const errors = [];
    for (const target of targets) {
        try {
            await remove(target);
            assert.equal(target.selector, selector, "clean up different run labels separately");
        } catch (error) { errors.push(error); }
    }
    const deadline = Date.now() + 60000;
    for (;;) {
        const left = getJSON(["jobs,pods", "-l", selector]);
        if (!left.items.length || errors.length || Date.now() >= deadline) {
            save(stage + ".cleanup", left);
            if (errors.length) throw new AggregateError(errors, "cleanup failed");
            assert.deepEqual(left.items, [], "residual objects");
            break;
        }
        await sleep(500);
    }
    console.log(now(), stage, "no remaining Jobs or Pods", selector);
    execFileSync("scripts/kind/verify.sh", { stdio: "inherit" });
}

async function drill(source) {
    preflight("interrupt");
    const control = prepareJob(manifest("deploy/kind/manifests/control.yaml"), prefix + "design-control", randomUUID());
    control.job.spec.suspend = true;
    const target = prepareJob(source, runKey, randomUUID());
    try {
        await submit(control, "control");
        try {
            await submit(target, "interrupt", true);
        } catch (error) {
            if (error.name !== "AbortError" || signal.reason?.message !== "SIGINT") throw error;
        } finally {
            await cleanup("interrupt", target);
        }
        assert.ok(target.uid, "did not recover the interrupted Job");
        const survivor = getJSON(["job", control.name]);
        checkIdentity(control, survivor);
        assert.equal(survivor.metadata.labels[runKey], undefined);
        assert.ok(!survivor.metadata.deletionTimestamp);
        save("control.survivor", survivor);
        console.log(now(), "PASS interrupt: control still present uid=" + control.uid);
    } finally {
        await cleanup("control", control);
    }
}

async function pollUntil(deadline, probe) {
    for (;;) {
        signal.throwIfAborted();
        const result = probe();
        if (result) return result;
        const remaining = deadline - Date.now();
        if (remaining <= 0) return;
        await sleep(Math.min(250, remaining), null, { signal });
    }
}

async function waitFor(description, deadline, probe) {
    const result = await pollUntil(deadline, probe);
    if (result) return result;
    throw new Error("Insufficient evidence: timed out waiting for " + description);
}

async function occupyWorker(blocker) {
    await submit(blocker, "blocker");
    const pod = await waitFor("4-GPU blocker Running", Date.now() + 90000, () => {
        const pods = getJSON(["pods", "-l", blocker.selector]).items;
        return pods.find(p => controlledBy(p, blocker.uid)
            && p.spec.nodeName === worker && blockerStartedAt(p)
            && p.spec.containers[0].resources.requests["nvidia.com/gpu"] === "4");
    });
    save("blocker.running", pod);
    console.log(now(), pod.metadata.name, "Running on", worker);
}

// Start from the empty list's resourceVersion before create. Polling could miss
// both a short-lived binding and the last container status before deletion.
function watchPods(stage, target) {
    const selector = target.selector + "," + prefix + "task-id=" + target.job.metadata.labels[prefix + "task-id"];
    // kubectl get -o json wraps an empty result in a generic List and loses its version.
    const path = "/api/v1/namespaces/" + namespace + "/pods?";
    const params = new URLSearchParams({ labelSelector: selector });
    const before = JSON.parse(kubectl(["get", "--raw", path + params]));
    save(stage + ".before", before);
    assert.deepEqual(before.items, []);
    assert.ok(before.metadata.resourceVersion, "missing pre-create resourceVersion");
    params.set("resourceVersion", before.metadata.resourceVersion);
    const tracker = createPodTracker();
    const watch = watchEvents(stage + ".pods", path, params, event => {
        const { time, type, object: pod } = event;
        assert.ok(controlledBy(pod, target.uid));
        tracker.observe(event);
        console.log(time, type, pod.metadata.name, pod.status.phase, pod.spec.nodeName ?? "unbound",
            "deletionTimestamp=" + (pod.metadata.deletionTimestamp ?? "-"));
    });
    return { ...watch, allDeleted: tracker.allDeleted };
}

function watchEvents(file, path, params, inspect) {
    params.set("watch", "true");
    params.set("timeoutSeconds", "660");
    const child = spawn("kubectl", [...context, "--request-timeout=670s", "get", "--raw", path + params],
        { stdio: ["ignore", "pipe", "inherit"] });
    const lines = createInterface({ input: child.stdout });
    let latest, error;
    child.on("error", err => { error = err; });
    lines.on("line", line => {
        try {
            const event = { time: now(), ...JSON.parse(line) };
            appendFileSync(report + "/" + file + ".jsonl", JSON.stringify(event) + "\n");
            assert.ok(["ADDED", "MODIFIED", "DELETED"].includes(event.type), "watch gap or error");
            inspect(event);
            latest = event;
        } catch (err) { error = err; }
    });
    function assertAlive() {
        if (error) throw error;
        if (child.exitCode !== null || child.signalCode) throw new Error(file + " watch ended prematurely");
    }
    return {
        assertAlive,
        latest() { assertAlive(); return latest; },
        stop() { child.kill(); },
    };
}

function inspectPending(pod, limit) {
    const { name, labels } = pod.metadata;
    const selector = ["task-id", "round"].map(key => prefix + key + "=" + labels[prefix + key]).join(",");
    const output = [];
    for (const query of [
        timeout => get(["pods", "-l", selector, "-o", "wide"], { timeout }),
        timeout => kubectl(["-n", namespace, "describe", "pod", name], { timeout }),
        timeout => get(["nodes", "-L", prefix + "gpu-node"], { timeout }),
        timeout => kubectl(["describe", "node", worker], { timeout }),
    ]) {
        const text = beforeDeadline(limit, query);
        if (text === undefined) return;
        output.push(text);
    }
    writeFileSync(report + "/pending.txt", output.join("\n") + "\n");
}

async function deadline(target, watch) {
    const readJob = timeout => {
        const current = getJSON(["job", target.name], { timeout });
        checkIdentity(target, current);
        return current;
    };
    const started = await waitFor("Job startTime", Date.now() + 60000, () => {
        const current = readJob();
        if (current.status?.startTime) return current;
    });
    save("deadline.start", started);
    const limit = Date.parse(started.status.startTime) + 300000;
    console.log(now(), "startTime=" + started.status.startTime, "limit=" + new Date(limit).toISOString());
    let inspected = false;
    const current = await observeDeadline(started, limit, remaining => {
        const snapshot = readJob(remaining);
        const event = watch.latest();
        if (!inspected && event?.object.status.conditions?.some(c => c.type === "PodScheduled" && c.status === "False")) {
            inspectPending(event.object, limit);
            inspected = true;
        }
        return snapshot;
    }, signal);
    save("deadline.final", current);
    if (!current.status.conditions?.some(c => ["FailureTarget", "Failed"].includes(c.type) && c.status === "True")) {
        throw new Error("FAIL deadline: no failure condition within 300s of startTime");
    }
    await waitFor("Pending Pod deletion", limit, () => watch.latest()?.type === "DELETED");
}

async function grace(target, watch) {
    const pod = await waitFor("S1 Running", Date.now() + 90000, () => {
        const current = watch.latest()?.object;
        if (runningContainer(current, "task")) return current;
    });
    save("grace.running", pod);
    const request = await remove(target);
    assert.ok(request, "S1 disappeared or was already being deleted");
    save("grace.delete", request);
    await waitFor("Pod deletion", Date.now() + 90000, () => watch.latest()?.type === "DELETED");
}

function associatedPods(target) {
    return getJSON(["pods"]).items.filter(p => controlledBy(p, target.uid));
}

function recordHeldSnapshot(target, file, { confirmedAt } = {}) {
    const pods = associatedPods(target);
    // A live Pod may still be ahead of its ADDED event on the watch stream.
    if (pods.length && !confirmedAt) return;
    const raw = get(["job", target.name, "--ignore-not-found", "-o", "json"]);
    const job = raw ? JSON.parse(raw) : null;
    const time = confirmedAt ?? now();
    save(file, { time, job, pods });
    assert.ok(job, "FAIL ttl: Job disappeared before patch");
    checkIdentity(target, job);
    assert.deepEqual(pods, [], "associated Pods remain");
    assert.ok(job.metadata.deletionTimestamp);
    assert.deepEqual(job.metadata.finalizers, [resultSync]);
    console.log(time, file, "only result-sync remains, no Pods");
    return { time, job };
}

async function ttl(target, pods, created) {
    const path = "/apis/batch/v1/namespaces/" + namespace + "/jobs?";
    const params = new URLSearchParams({
        fieldSelector: "metadata.name=" + target.name, resourceVersion: created.metadata.resourceVersion,
    });
    const jobs = watchEvents("ttl.jobs", path, params, ({ time, type, object: job }) => {
        checkIdentity(target, job);
        console.log(time, type, target.name, "completionTime=" + (job.status?.completionTime ?? "-"),
            "deletionTimestamp=" + (job.metadata.deletionTimestamp ?? "-"), job.metadata.finalizers ?? []);
    });
    try {
        const complete = await waitFor("S2 Complete", Date.now() + 150000, () => {
            const job = jobs.latest()?.object;
            if (job?.status?.conditions?.some(c => c.type === "Complete" && c.status === "True")) return job;
        });
        assert.equal(complete.spec.ttlSecondsAfterFinished, 300);
        const expiry = Date.parse(complete.status.completionTime) + 300000;
        assert.ok(Number.isFinite(expiry));
        const held = await waitFor("TTL deletion and foreground cleanup", expiry + 90000, () => {
            const { type, object: job } = jobs.latest();
            assert.notEqual(type, "DELETED", "FAIL ttl: Job disappeared before patch");
            const { deletionTimestamp, finalizers } = job.metadata;
            if (!deletionTimestamp) return;
            assert.ok(Date.parse(deletionTimestamp) >= expiry, "deletion before TTL");
            pods.assertAlive();
            if (finalizers?.length === 1 && finalizers[0] === resultSync && pods.allDeleted()) {
                return recordHeldSnapshot(target, "ttl.hold");
            }
        });
        // Measure from the end of the initial reads to the start of the confirming reads.
        const confirmedAt = await waitForHold(held.time, signal);
        const { job: current } = recordHeldSnapshot(target, "ttl.confirm", { confirmedAt });
        jobs.assertAlive();
        pods.assertAlive();
        const { requestedAt } = release(target, current, "ttl.patch");
        const limit = Date.parse(requestedAt) + 60000;
        // A quiet watch alone cannot distinguish a slow deletion from a delayed event.
        await pollUntil(limit, () => jobs.latest()?.type === "DELETED");
        const queriedAt = now();
        const remaining = getJSON(["jobs", "--field-selector", "metadata.name=" + target.name]).items;
        save("ttl.gone", { queriedAt, time: now(), jobs: remaining, pods: associatedPods(target) });
        pods.assertAlive();
    } finally {
        jobs.stop();
    }
}

async function experiment(stage, observe, source = sample) {
    preflight(stage);
    const id = randomUUID();
    const target = prepareJob(source, runKey, id);
    const targets = [target];
    let watch;
    try {
        if (stage === "deadline") {
            const blocker = prepareJob(manifest("deploy/kind/manifests/gpu-4.yaml"), runKey, id);
            targets.push(blocker);
            await occupyWorker(blocker);
        }
        watch = watchPods(stage, target);
        const created = await submit(target, stage);
        await observe(target, watch, created);
        execFileSync(process.execPath, ["scripts/kind/check-design.mjs", report, stage], { stdio: "inherit" });
    } catch (error) {
        // A negative result in one experiment shouldn't suppress the other.
        // Interrupts, dirty initial state and cleanup failures still stop the run.
        signal.throwIfAborted();
        console.error(stage, error);
        process.exitCode = 1;
    } finally {
        watch?.stop();
        await cleanup(stage, ...targets);
    }
}

if (mode === "--interrupt") await drill(sample);
else if (mode === "--interrupt-ttl") await drill(managed);
else {
    await experiment("deadline", deadline);
    await experiment("grace", grace);
    await experiment("ttl", ttl, managed);
}
