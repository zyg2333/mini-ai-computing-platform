// Run a platform evidence checker against a temporary, optionally altered copy.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { copyFileSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";

const report = process.argv[2];
assert.ok(report, "Usage: node " + process.argv[1] + " REPORT_DIRECTORY");

export function replay(checker, t, mutate, reason) {
    const dir = mkdtempSync(tmpdir() + "/kind-replay-");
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
    const omit = pattern => {
        for (const file of readdirSync(dir)) {
            if (pattern.test(file)) rmSync(dir + "/" + file);
        }
    };
    mutate?.({ json, lines, edit, save, omit });
    const result = spawnSync(process.execPath, [checker, dir], { encoding: "utf8" });
    assert.equal(result.status, reason ? 1 : 0, result.stdout + result.stderr);
    if (reason) assert.match(result.stderr, reason);
    return result.stdout;
}
