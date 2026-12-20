import timers from "node:timers/promises";
import assert from "node:assert/strict";
import test from "node:test";
import { beforeDeadline, observeDeadline } from "./design-deadline.mjs";
import { blockerStartedAt } from "./design-pod.mjs";

const startTime = "2026-12-20T07:54:03Z";
const started = { status: { startTime } };
const limit = Date.parse(startTime) + 300000;

test("an unfinished final GET preserves the latest Job when the observation budget expires", async t => {
    let now = limit - 1200;
    t.mock.method(Date, "now", () => now);
    t.mock.method(timers, "setTimeout", async ms => { now += ms; });
    const latest = { status: { startTime, active: 1 } };
    const result = await observeDeadline(started, limit, timeout => {
        if (now === limit - 1200) {
            now += 100;
            return latest;
        }
        assert.equal(timeout, 100);
        now += timeout;
        throw Object.assign(new Error("kubectl timed out"), { code: "ETIMEDOUT" });
    });
    assert.equal(now, limit);
    assert.deepEqual(result, latest);
});

test("API errors and early timeouts never count as reaching the deadline", async t => {
    t.mock.method(Date, "now", () => limit - 5000);
    for (const code of ["ETIMEDOUT", "EACCES", "ECONNRESET"]) {
        const failure = Object.assign(new Error(code), { code });
        await assert.rejects(observeDeadline(started, limit, () => { throw failure; }), failure);
    }
});

test("diagnostics share the Job observation limit and do not discard a successful GET", async t => {
    let now = limit - 150;
    t.mock.method(Date, "now", () => now);
    const latest = { status: { startTime, active: 1 } };
    const result = await observeDeadline(started, limit, () => {
        now += 100;
        beforeDeadline(limit, timeout => {
            assert.equal(timeout, 50);
            now += timeout;
            throw Object.assign(new Error("describe timed out"), { code: "ETIMEDOUT" });
        });
        beforeDeadline(limit, () => assert.fail("started another query after timeout"));
        return latest;
    });
    assert.equal(result, latest);
});

test("a late Failed condition is retained after FailureTarget", async t => {
    t.mock.method(Date, "now", () => limit - 100);
    const target = { type: "FailureTarget", status: "True", reason: "DeadlineExceeded" };
    const failed = { ...target, type: "Failed" };
    const final = { status: { startTime, conditions: [target, failed] } };
    const pending = { status: { startTime, conditions: [target] } };
    assert.deepEqual(await observeDeadline(pending, limit, () => final), final);
});

test("Running alone does not prove the 4-GPU holder is running", () => {
    const pod = { metadata: {}, status: { phase: "Running" } };
    assert.equal(blockerStartedAt(pod), undefined);
    const holder = { name: "hold", state: { waiting: {} } };
    pod.status.containerStatuses = [holder];
    assert.equal(blockerStartedAt(pod), undefined);
    holder.state = { running: { startedAt: startTime } };
    assert.equal(blockerStartedAt(pod), startTime);
    pod.metadata.deletionTimestamp = startTime;
    assert.equal(blockerStartedAt(pod), undefined);
});
