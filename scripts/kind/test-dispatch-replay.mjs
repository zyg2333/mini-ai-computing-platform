// Replay counterexamples on temporary copies of a completed dispatch run.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { copyFileSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import test from "node:test";

const report = process.argv[2];
assert.ok(report, "Usage: node scripts/kind/test-dispatch-replay.mjs REPORT_DIRECTORY");

function replay(t, mutate, reason) {
    const dir = mkdtempSync(tmpdir() + "/dispatch-replay-");
    t.after(() => rmSync(dir, { recursive: true, force: true }));
    for (const file of readdirSync(report)) {
        if (/\.jsonl?$/.test(file) || file === "preflight.txt") copyFileSync(report + "/" + file, dir + "/" + file);
    }
    const read = file => readFileSync(dir + "/" + file, "utf8").trim();
    const json = name => JSON.parse(read(name + ".json"));
    const lines = name => read(name + ".jsonl").split("\n").map(JSON.parse);
    const edit = (name, change) => {
        const entries = lines(name);
        change(entries);
        writeFileSync(dir + "/" + name + ".jsonl", entries.map(e => JSON.stringify(e)).join("\n"));
    };
    const save = (name, data) => writeFileSync(dir + "/" + name + ".json", JSON.stringify(data));
    mutate?.({ json, lines, edit, save });
    const result = spawnSync(process.execPath, ["scripts/kind/check-dispatch.mjs", dir], { encoding: "utf8" });
    assert.equal(result.status, reason ? 1 : 0, result.stdout + result.stderr);
    if (reason) assert.match(result.stderr, reason);
}

test("original evidence passes", t => replay(t));

for (const delay of [0, 1]) {
    test("Pod Succeeded observed " + delay + " ms after Complete is inconclusive", t => {
        replay(t, ({ lines, edit }) => {
            const complete = lines("jobs").find(e => e.object.status?.conditions?.some(
                c => c.type === "Complete" && c.status === "True"));
            edit("pods", events => {
                for (const e of events) {
                    if (e.object.status.phase === "Succeeded" && e.time <= complete.time) {
                        e.time = new Date(Date.parse(complete.time) + delay).toISOString();
                    }
                }
            });
        }, /insufficient evidence: Pod Succeeded/);
    });
}

test("success cannot be recorded before the Complete condition", t => {
    replay(t, ({ json, save }) => {
        const condition = json("unprotected").status.conditions.find(c => c.type === "Complete");
        for (const name of ["COMPLETED", "success.final"]) {
            const detail = json(name);
            const early = new Date(Date.parse(condition.lastTransitionTime) - 1).toISOString();
            detail.body.endedAt = early;
            detail.body.events.find(e => e.kind === "COMPLETED").occurredAt = early;
            save(name, detail);
        }
    }, /completion recorded before Job Complete/);
});

for (const change of ["duplicate", "wrong release", "missing"]) {
    test("cancellation detail after final retry: " + change, t => {
        replay(t, ({ json, edit }) => {
            const retry = json("again");
            edit("poll", entries => {
                const after = entries.filter(e => e.body.id === retry.body.task.id && e.start >= retry.time);
                assert.ok(after.length);
                for (const entry of after) {
                    const end = entry.body.events.find(e => e.kind === "CANCELED");
                    if (change === "duplicate") entry.body.events.push(end);
                    if (change === "wrong release") end.details.released.gpus = 1;
                    if (change === "missing") entries.splice(entries.indexOf(entry), 1);
                }
            });
        }, /AssertionError/);
    });
}

for (const crosses of [false, true]) {
    test(crosses ? "a quota request spanning endedAt is ambiguous" : "last quota response before endedAt is still held", t => {
        replay(t, ({ json, edit }) => {
            const { id, endedAt } = json("CANCELED").body;
            edit("poll", entries => {
                const last = entries.findLastIndex(e => e.body.id === id && e.body.status === "CANCELING");
                const sample = entries[last + 1];
                assert.equal(sample.path, "cluster");
                const at = offset => new Date(Date.parse(endedAt) + offset).toISOString();
                entries[last].start = at(-4);
                entries[last].time = at(-3);
                sample.start = at(-2);
                sample.time = at(crosses ? 1 : -1);
                Object.assign(sample.body, { admitted: 0, remaining: 6 });
            });
        }, crosses ? undefined : /AssertionError/);
    });
}
