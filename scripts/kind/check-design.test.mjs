import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import test from "node:test";

const labels = { "mini-ai-platform.io/design-run": "test" };
const startTime = "2026-12-20T08:16:41Z";

function pod(uid, phase) {
    return {
        metadata: { uid: uid + "-pod", labels, ownerReferences: [{ uid, controller: true }] },
        spec: { containers: [{ resources: { requests: { "nvidia.com/gpu": "4" } } }] },
        status: { phase },
    };
}

function report(t, stage) {
    const dir = mkdtempSync(tmpdir() + "/check-design-");
    t.after(() => rmSync(dir, { recursive: true, force: true }));
    const save = (key, value) => writeFileSync(dir + "/" + key + ".json", JSON.stringify(value));
    save(stage + ".created", { metadata: { uid: stage, labels, creationTimestamp: startTime } });
    save(stage + ".before", { metadata: { resourceVersion: "1" }, items: [] });
    return {
        save,
        replay(events, jobs) {
            if (jobs) writeFileSync(dir + "/ttl.jobs.jsonl", jobs.map(e => JSON.stringify(e)).join("\n"));
            const lines = events.map(([type, object, time = startTime]) => JSON.stringify({ type, object, time }));
            writeFileSync(dir + "/" + stage + ".pods.jsonl", lines.join("\n"));
            return spawnSync(process.execPath, ["scripts/kind/check-design.mjs", dir, stage], { encoding: "utf8" });
        },
    };
}

function deadline(t, conditions, deleted = true) {
    const { save, replay } = report(t, "deadline");
    const blocker = pod("blocker", "Running");
    blocker.spec.nodeName = "mini-ai-gate-worker";
    blocker.status.containerStatuses = [{ name: "hold", state: { running: { startedAt: startTime } } }];
    save("blocker.created", { metadata: { uid: "blocker", labels } });
    save("blocker.running", blocker);
    const metadata = { uid: "deadline" };
    save("deadline.start", { metadata, status: { startTime } });
    save("deadline.final", { metadata, status: { startTime, conditions } });
    const pending = pod("deadline", "Pending");
    const events = [["ADDED", pending]];
    if (deleted) events.push(["DELETED", pending]);
    return replay(events);
}

const target = { type: "FailureTarget", reason: "DeadlineExceeded", status: "True",
    lastTransitionTime: "2026-12-20T08:18:41Z" };
const failed = { ...target, type: "Failed", lastTransitionTime: "2026-12-20T08:18:42Z" };

test("a timely FailureTarget cannot mask a different final failure reason", t => {
    const result = deadline(t, [target, { ...failed, reason: "BackoffLimitExceeded" }]);
    assert.equal(result.status, 1);
    assert.match(result.stderr, /Failed=True reason/);
});

test("a successful deadline run still requires a complete watch", t => {
    const result = deadline(t, [target, failed]);
    assert.equal(result.status, 0, result.stderr);
    const incomplete = deadline(t, [target, failed], false);
    assert.equal(incomplete.status, 1);
    assert.match(incomplete.stderr, /DELETED/);
});

test("a timeout without a failure condition is reported before cleanup deletes the Pod", t => {
    const result = deadline(t, [], false);
    assert.equal(result.status, 1);
    assert.match(result.stderr, /no DeadlineExceeded failure condition/);
});

test("a task first seen running with a deletion mark does not prove it ran before deletion", t => {
    const { save, replay } = report(t, "grace");
    save("grace.delete", { uid: "grace", requestedAt: startTime });
    const marked = pod("grace", "Running");
    const finishedAt = "2026-12-20T08:16:46Z";
    Object.assign(marked.metadata, { deletionTimestamp: finishedAt, deletionGracePeriodSeconds: 5 });
    marked.status.containerStatuses = [{ name: "task", state: { running: { startedAt: startTime } } }];
    const deleted = structuredClone(marked);
    deleted.status.containerStatuses[0].state = { terminated: { finishedAt, exitCode: 137 } };
    const first = pod("grace", "Running");
    first.status.containerStatuses = [{ name: "task" }];
    const events = [["ADDED", first], ["MODIFIED", marked], ["DELETED", deleted, finishedAt]];
    const result = replay(events);
    assert.equal(result.status, 1);
    assert.match(result.stderr, /not running before deletion/);
    const running = pod("grace", "Running");
    running.status.containerStatuses = marked.status.containerStatuses;
    events.splice(1, 0, ["MODIFIED", running]);
    const complete = replay(events);
    assert.equal(complete.status, 0, complete.stderr);
});

const sync = "mini-ai-platform.io/result-sync";
function ttl(t, { hold = 30000, delay = 60000, remaining = [sync], pods = [], ttlSeconds = 300,
    deletedUID = "ttl", patchUID = "ttl", completeStatus = "True", secondPod, missingLabel,
    timeoutJobs, disappearedDuringHold = false } = {}) {
    const { save, replay } = report(t, "ttl");
    const at = ms => new Date(Date.parse(startTime) + ms).toISOString();
    const metadata = { uid: "ttl", labels: { ...labels, "mini-ai-platform.io/managed-by": "mini-ai-platform",
        "mini-ai-platform.io/task-id": "9d58a71a-76d6-49c9-8144-74a9054e33b6",
        "mini-ai-platform.io/round": "1" }, finalizers: [sync] };
    if (missingLabel) delete metadata.labels["mini-ai-platform.io/" + missingLabel];
    const job = { metadata, spec: { ttlSecondsAfterFinished: 300 } };
    save("ttl.created", job);
    const status = { completionTime: at(60000), conditions: [{ type: "Complete", status: completeStatus }] };
    const complete = { ...job, status };
    const marked = { ...metadata, deletionTimestamp: at(60000 + ttlSeconds * 1000) };
    const held = { ...complete, metadata: { ...marked, finalizers: remaining } };
    const updated = { ...complete, metadata: { ...marked, finalizers: [] } };
    const request = 361000 + hold;
    const patch = [
        { op: "test", path: "/metadata/uid", value: patchUID },
        { op: "test", path: "/metadata/labels", value: metadata.labels },
        { op: "test", path: "/metadata/finalizers/0", value: sync },
        { op: "remove", path: "/metadata/finalizers/0" },
    ];
    save("ttl.hold", { time: at(361000), job: held, pods });
    save("ttl.confirm", { time: at(request), job: disappearedDuringHold ? null : held, pods: [] });
    if (!disappearedDuringHold) {
        save("ttl.patch", { requestedAt: at(request), patch, updated });
        save("ttl.gone", { queriedAt: at(request + delay), time: at(request + delay + 100),
            jobs: timeoutJobs?.map(uid => ({ metadata: { uid } })) ?? [], pods: [] });
    }
    const task = pod("ttl", "Succeeded");
    task.spec.containers[0].resources.requests["nvidia.com/gpu"] = "2";
    const events = [["ADDED", task], ["DELETED", task, at(360500)]];
    if (secondPod) {
        const other = structuredClone(task);
        other.metadata.uid = "second";
        events.splice(1, 0, ["ADDED", other, at(1000)]);
        if (secondPod.deletedAtMs !== undefined) events.push(["DELETED", other, at(secondPod.deletedAtMs)]);
    }
    const jobs = [
        { type: "MODIFIED", time: at(60000), object: complete },
        { type: "MODIFIED", time: at(360600), object: held },
    ];
    if (disappearedDuringHold) jobs.push({ type: "DELETED", time: at(request - 1000), object: held });
    else if (!timeoutJobs) jobs.push({ type: "DELETED", time: at(request + delay),
        object: { ...updated, metadata: { ...updated.metadata, uid: deletedUID } } });
    return replay(events, jobs);
}

test("a missing deletion event needs a post-deadline read of the original UID to prove failure", t => {
    const remaining = ttl(t, { timeoutJobs: ["ttl"] });
    assert.equal(remaining.status, 1);
    assert.match(remaining.stderr, /FAIL ttl: .*60s/);
    for (const options of [{ timeoutJobs: [] }, { timeoutJobs: ["other"] }, { timeoutJobs: ["ttl"], delay: 59999 }]) {
        const unknown = ttl(t, options);
        assert.equal(unknown.status, 1);
        assert.match(unknown.stderr, /Insufficient evidence/);
    }
});

test("a Job that vanished during the hold fails before patch evidence is required", t => {
    const result = ttl(t, { disappearedDuringHold: true });
    assert.equal(result.status, 1);
    assert.match(result.stderr, /FAIL ttl: Job disappeared before patch/);
});

test("a managed Job held for 30s after Pod removal can disappear up to 60s after patch", t => {
    const result = ttl(t);
    assert.equal(result.status, 0, result.stderr);
});

test("matching snapshots and patch cannot compensate for missing S2 identity labels", t => {
    for (const missingLabel of ["task-id", "round"]) {
        const result = ttl(t, { missingLabel });
        assert.equal(result.status, 1);
        assert.match(result.stderr, new RegExp(missingLabel));
    }
});

test("the hold starts only after every Pod of the managed Job has disappeared", t => {
    const complete = ttl(t, { secondPod: { deletedAtMs: 360900 } });
    assert.equal(complete.status, 0, complete.stderr);
    const missing = ttl(t, { secondPod: {} });
    assert.equal(missing.status, 1);
    assert.match(missing.stderr, /DELETED/);
    const late = ttl(t, { secondPod: { deletedAtMs: 361001 } });
    assert.equal(late.status, 1);
    assert.match(late.stderr, /hold began before Pod deletion/);
});

test("TTL replay excludes foreground deletion, remaining Pods and missed time limits", t => {
    for (const [options, reason] of [
        [{ remaining: [sync, "foregroundDeletion"] }, /only finalizer/],
        [{ pods: [pod("ttl", "Succeeded")] }, /associated Pods remain/],
        [{ ttlSeconds: 299 }, /before TTL/],
        [{ hold: 29999 }, /30s hold/],
        [{ delay: 60001 }, /outside 60s/],
        [{ deletedUID: "replacement" }, /unexpected Job UID/],
        [{ patchUID: "replacement" }, /replacement/],
        [{ completeStatus: "False" }, /Complete/],
    ]) {
        const result = ttl(t, options);
        assert.equal(result.status, 1);
        assert.match(result.stderr, reason);
    }
});
