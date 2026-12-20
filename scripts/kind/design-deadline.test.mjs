import timers from "node:timers/promises";
import assert from "node:assert/strict";
import test from "node:test";
import { beforeDeadline, observeDeadline, waitForHold } from "./design-deadline.mjs";
import { blockerStartedAt, createPodTracker } from "./design-pod.mjs";

const startTime = "2026-12-20T07:54:03Z";
const started = { status: { startTime } };
const limit = Date.parse(startTime) + 300000;

test("the live watch waits for a deletion for every observed Pod UID", () => {
    const pods = createPodTracker();
    const receive = (type, uid) => pods.observe({ type, object: { metadata: { uid } } });
    assert.equal(pods.allDeleted(), false);
    receive("ADDED", "a");
    receive("ADDED", "b");
    receive("DELETED", "a");
    assert.equal(pods.allDeleted(), false);
    receive("DELETED", "b");
    assert.equal(pods.allDeleted(), true);
    receive("ADDED", "c");
    assert.equal(pods.allDeleted(), false);
});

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

test("a 30s timer must not end the hold while the UTC evidence still shows 29.230s", async t => {
    let now = Date.parse(startTime);
    const delays = [];
    t.mock.method(Date, "now", () => now);
    t.mock.method(timers, "setTimeout", async ms => {
        delays.push(ms);
        now += ms - (delays.length === 1 ? 770 : 0);
    });
    const confirmedAt = await waitForHold(startTime);
    assert.equal(confirmedAt, "2026-12-20T07:54:33.000Z");
    assert.deepEqual(delays, [30000, 770]);
});

test("a stalled wall clock cannot keep a protected Job indefinitely", async t => {
    t.mock.method(Date, "now", () => Date.parse(startTime));
    t.mock.method(timers, "setTimeout", async () => {});
    await assert.rejects(waitForHold(startTime), /Insufficient evidence/);
});
