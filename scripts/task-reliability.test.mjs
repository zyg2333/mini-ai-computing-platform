import assert from "node:assert/strict";
import test from "node:test";
import { evaluate } from "./task-reliability.mjs";

const pkg = "example/internal/service";
const name = "TestConcurrentCompletions";
const baseline = new Map([[pkg, "pass"], [`${pkg}:${name}`, "pass"]]);

function failedRun(...outputs) {
    return evaluate([
        { Package: pkg, Action: "start" },
        { Package: pkg, Test: name, Action: "run" },
        ...outputs.map(output => ({ Package: pkg, Test: name, Action: "output", ...output })),
        { Package: pkg, Test: name, Action: "fail" },
        { Package: pkg, Action: "fail" },
    ], 1, baseline);
}

const locked = { OutputType: "error", Output: "repeat request: database is locked (5), want unchanged task\n" };

test("a completed assertion reporting SQLite lock contention detects a defect", () => {
    assert.deepEqual(failedRun(locked).failed, [`${pkg}:${name}`]);
});

test("a logged lock message alone is not a failed assertion", () => {
    assert.throws(() => failedRun({ Output: locked.Output }), /缺少断言/);
});

for (const message of [
    "main_test.go:131: run returned <nil>, want address already in use",
    "sqlite_test.go:48: busy_timeout = 0, want 5000",
]) {
    test(`an assertion is not an environment error: ${message}`, () => {
        assert.deepEqual(failedRun({ OutputType: "error", Output: message }).failed, [`${pkg}:${name}`]);
    });
}

test("an infrastructure failure or aborted test invalidates even a round with a failed assertion", () => {
    for (const message of [
        "listen tcp: operation not permitted",
        "database or disk is full (13)",
        "run returned permission denied, want address already in use",
        "address already in use",
        "read tcp: i/o timeout",
    ]) {
        assert.throws(() => failedRun(locked, { OutputType: "error", Output: message }),
            { message });
    }
    assert.throws(() => failedRun(locked, { Output: "panic: test timed out after 10m" }), /timed out/);
    assert.throws(() => failedRun(locked, { Output: "panic: unexpected nil" }), /unexpected nil/);
});

test("a data race detects a defect without another assertion", () => {
    const round = failedRun({ Output: "WARNING: DATA RACE\n" });
    assert.ok(round.failed.includes(`${pkg}:${name}`));
});
