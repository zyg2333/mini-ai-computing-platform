import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { DatabaseSync } from "node:sqlite";
import test from "node:test";

const prefix = "mini-ai-platform.io/";
const protection = prefix + "result-sync";
function managed(id, uid) {
    const labels = { [prefix + "managed-by"]: "mini-ai-platform", [prefix + "task-id"]: id, [prefix + "round"]: "1" };
    return { metadata: { name: "mini-ai-t" + id + "-r1", uid, labels, finalizers: ["other", protection] } };
}

// Exercise the cleanup CLI without sending any requests to a cluster.
function experiment(t) {
    const dir = mkdtempSync(tmpdir() + "/dispatch-");
    t.after(() => rmSync(dir, { recursive: true, force: true }));
    const path = dir + "/platform.db";
    const db = new DatabaseSync(path);
    db.exec("CREATE TABLE tasks (id TEXT, execution_round INTEGER, job_uid TEXT)");
    const save = (file, ...records) => writeFileSync(dir + "/" + file, records.map(r => JSON.stringify(r)).join("\n"));
    writeFileSync(dir + "/writes", "");
    writeFileSync(dir + "/kubectl", `#!${process.execPath}
const fs = require("node:fs");
const dir = __dirname;
const args = process.argv.slice(2);
if (args.includes("get")) {
    const items = args.includes("jobs") ? JSON.parse(fs.readFileSync(dir + "/jobs")) : [];
    const [key, value] = args[args.indexOf("-l") + 1].split("=");
    console.log(JSON.stringify({ items: items.filter(j => j.metadata.labels[key] === value) }));
} else {
    const patch = args.includes("patch");
    const body = patch ? args[args.indexOf("-p") + 1] : fs.readFileSync(0, "utf8");
    fs.appendFileSync(dir + "/writes", body + "\\n");
}
`, { mode: 0o755 });
    return {
        db, save,
        cleanup(...jobs) {
            db.close();
            save("jobs", jobs);
            const result = spawnSync(process.execPath, ["scripts/kind/dispatch.mjs", dir, "--cleanup", path],
                { encoding: "utf8", env: { PATH: dir } });
            const writes = readFileSync(dir + "/writes", "utf8").split("\n").filter(Boolean).map(JSON.parse);
            return { ...result, writes };
        },
    };
}

test("cleanup recovers an admitted task even if the first POST response was lost", t => {
    const { db, cleanup } = experiment(t);
    db.exec("INSERT INTO tasks VALUES ('lost', 1, 'original')");
    const result = cleanup(managed("lost", "original"));
    assert.equal(result.status, 0, result.stderr);
    const [patch, deletion] = result.writes;
    assert.deepEqual(patch, [
        { op: "test", path: "/metadata/uid", value: "original" },
        { op: "test", path: "/metadata/labels", value: managed("lost").metadata.labels },
        { op: "test", path: "/metadata/finalizers/1", value: protection },
        { op: "remove", path: "/metadata/finalizers/1" },
    ]);
    assert.deepEqual(deletion, { propagationPolicy: "Foreground", preconditions: { uid: "original" } });
});

test("cleanup skips replacements but still removes other Jobs from the run", t => {
    const { db, save, cleanup } = experiment(t);
    db.exec("INSERT INTO tasks VALUES ('recorded', 1, 'old'), ('observed', 1, NULL), ('lost', 1, NULL)");
    const first = managed("observed", "first");
    const replacement = managed("observed", "replacement");
    save("jobs.jsonl", { type: "ADDED", object: first }, { type: "DELETED", object: first },
        { type: "ADDED", object: replacement });
    const labels = { [prefix + "dispatch-run"]: "this-run" };
    const blocker = { metadata: { labels, name: "gpu-4-example", uid: "blocker" } };
    save("blocker.input.json", blocker);
    save("blocker.json", blocker);
    blocker.metadata.uid = "replacement";
    const result = cleanup(blocker, managed("recorded", "replacement"), replacement,
        managed("lost", "recovered"), managed("foreign", "foreign"));
    assert.deepEqual(result.writes.map(body => body.preconditions?.uid ?? body[0].value), ["recovered", "recovered"]);
    assert.equal(result.status, 1);
    for (const name of ["gpu-4-example", "mini-ai-trecorded-r1", "mini-ai-tobserved-r1"]) {
        assert.ok(result.stderr.includes(name), result.stderr);
    }
});
