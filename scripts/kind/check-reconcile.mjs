// Compare the gate's fresh lists with independently captured kubectl snapshots.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const run = process.argv[2];
const read = file => readFileSync(`${run}/${file}`, "utf8").trim();
const json = stage => JSON.parse(read(stage + ".json"));
const expected = json("expected");
const taskID = expected[0].taskID;
assert.ok(taskID);
const name = round => `mini-ai-t${taskID}-r${round}`;
assert.deepEqual(expected, [1, 2, 3, 4].map(round => ({
    taskID, round, name: name(round), state: round === 4 ? "Succeeded" : "Running",
})));

const operations = read("operations.log").split("\n").map(line => line.split(" "));
let previous = 0;
for (const [time] of operations) {
    // GNU date -Ins separates fractional seconds with a comma.
    const timestamp = Date.parse(time.replace(",", "."));
    assert.ok(timestamp >= previous, time);
    previous = timestamp;
}
assert.deepEqual(operations.map(([, ...args]) => args.join(" ")), [
    "watch ready", "watch stopped", "finish r1", "completed r1", "delete r2",
    "create r5", "keep r3", "restart", "inject failure", "restore",
]);
assert.match(read("watch.err"), /watch ready/);

function snapshot(stage, rounds) {
    const items = json(stage).items;
    assert.equal(items.length, rounds.length, stage);
    const jobs = new Map();
    for (const round of rounds) {
        const job = items.find(j => j.metadata.name === name(round));
        assert.ok(job, `${stage} r${round}`);
        const { metadata, status } = job;
        assert.equal(metadata.namespace, "mini-ai-gate");
        assert.ok(metadata.uid && metadata.resourceVersion && !metadata.deletionTimestamp);
        assert.equal(metadata.labels["mini-ai-platform.io/managed-by"], "mini-ai-gate");
        assert.equal(metadata.labels["mini-ai-platform.io/task-id"], taskID);
        assert.equal(metadata.labels["mini-ai-platform.io/round"], String(round));
        const complete = round === 4 || (round === 1 && stage !== "baseline");
        assert.equal(status.active ?? 0, complete ? 0 : 1);
        assert.equal(status.succeeded ?? 0, complete ? 1 : 0);
        assert.equal(status.failed ?? 0, 0);
        assert.equal(status.conditions?.some(c => c.type === "Complete" && c.status === "True") ?? false, complete);
        jobs.set(round, { uid: metadata.uid, resourceVersion: metadata.resourceVersion });
    }
    return jobs;
}

const baseline = snapshot("baseline", [1, 2, 3, 4]);
const current = snapshot("before", [1, 3, 4, 5]);
assert.equal(baseline.get(1).uid, current.get(1).uid);
for (const round of [3, 4]) assert.deepEqual(current.get(round), baseline.get(round));
for (const stage of ["after", "restored"]) {
    assert.deepEqual(snapshot(stage, [1, 3, 4, 5]), current, stage);
}
const rows = [
    { name: name(1), expected: "Running", actual: "Succeeded", outcome: "Mismatch", ...current.get(1) },
    { name: name(2), expected: "Running", outcome: "Missing" },
    { name: name(3), expected: "Running", actual: "Running", outcome: "Match", ...current.get(3) },
    { name: name(4), expected: "Succeeded", actual: "Succeeded", outcome: "Match", ...current.get(4) },
    { name: name(5), actual: "Running", outcome: "Extra", ...current.get(5) },
];
for (const stage of ["restart", "recovered"]) {
    const report = json(stage);
    assert.ok(report.listResourceVersion);
    assert.deepEqual(report.results, rows, stage);
    console.log("OK", stage, report.listResourceVersion, rows.map(r => r.outcome).join(" "));
}

assert.deepEqual(json("initial").items, []);
assert.ok(json("empty").listResourceVersion);
assert.match(read("offline.err"), /Get .*\/jobs\?.*(refused|timeout|deadline exceeded)/i);
const unknown = expected.map(({ name, state }) => ({ name, expected: state, outcome: "Unknown" }));
assert.deepEqual(json("empty").results, unknown);
assert.deepEqual(json("offline"), { results: unknown });
console.log("OK empty and failed lists each returned four Unknown results");
