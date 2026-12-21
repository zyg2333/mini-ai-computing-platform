import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";
import { platformAPI } from "./platform-run.mjs";

for (const received of [29996, 30000, 30001]) {
    test(`completion received at ${received} ms with a 5 ms poll write`, async t => {
        t.mock.timers.enable({ apis: ["Date"], now: 29990 });
        t.mock.method(globalThis, "fetch", async () => {
            t.mock.timers.tick(received - Date.now());
            return Response.json({ status: "COMPLETED" });
        });
        let recorded;
        t.mock.method(fs, "appendFileSync", (_, line) => {
            recorded = JSON.parse(line);
            t.mock.timers.tick(5);
        });

        const completion = platformAPI("http://localhost").waitForStatus("A", "COMPLETED", 30000);
        if (received <= 30000) await completion;
        else await assert.rejects(completion, /timed out waiting for A COMPLETED/);
        assert.equal(Date.parse(recorded.time), received);
        assert.equal(Date.now(), received + 5);
    });
}

test("external deletion records a conflict without weakening ordinary cancellation", async t => {
    const taskId = "00000000-0000-4000-8000-000000000004";
    const body = {
        code: "STATE_CONFLICT", message: "状态冲突，任务当前为 FAILED，无法取消",
        details: { taskId, operation: "cancel", status: "FAILED" },
    };
    t.mock.method(globalThis, "fetch", async () => Response.json(body, { status: 409 }));
    let recorded;
    t.mock.method(fs, "writeFileSync", (_, data) => { recorded = JSON.parse(data); });
    const api = platformAPI("http://localhost");
    await assert.rejects(api.cancel(taskId, "cancel"), /STATE_CONFLICT/);
    const attempt = await api.tryCancel(taskId, "D.cancel");
    assert.deepEqual(attempt, recorded);
    assert.equal(attempt.code, 409);
    assert.deepEqual(attempt.body, body);
});
