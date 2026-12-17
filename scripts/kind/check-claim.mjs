// Replay the gate's decisions against independent, name-filtered kubectl lists.
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";

const run = process.argv[2];
const read = file => readFileSync(`${run}/${file}`, "utf8").trim();
const task = read("task");
const items = stage => JSON.parse(read(stage + ".json")).items;
const decision = stage => JSON.parse(read(stage + ".log"));

function single(stage, round) {
    const jobs = items(stage);
    assert.equal(jobs.length, 1, stage);
    const { metadata } = jobs[0];
    assert.equal(metadata.namespace, "mini-ai-gate");
    assert.equal(metadata.name, `mini-ai-t${task}-r${round}`);
    assert.ok(metadata.uid && metadata.resourceVersion);
    const manager = round === 2 ? "claim-control" : "mini-ai-gate";
    for (const { labels } of [metadata, jobs[0].spec.template.metadata]) {
        assert.equal(labels["mini-ai-platform.io/managed-by"], manager);
        assert.equal(labels["mini-ai-platform.io/task-id"], task);
        assert.equal(labels["mini-ai-platform.io/round"], String(round));
    }
    assert.equal(Boolean(metadata.deletionTimestamp), round === 3);
    if (round === 3) assert.ok(metadata.finalizers.includes("mini-ai-platform.io/gate-hold"));
    return metadata;
}

// Reports 053 and 054 predate the connection failure probe.
if (existsSync(`${run}/network.before.json`) || existsSync(`${run}/network.log`)) {
    assert.deepEqual(items("network.before"), []);
    assert.deepEqual(items("network.after"), []);
    const { reason, ...result } = decision("network");
    assert.ok(["TransportError", "Timeout"].includes(reason), reason);
    assert.deepEqual(result, {
        outcome: "Unknown", statusCode: 0,
        name: `mini-ai-t${task}-r1`, uid: "", resourceVersion: "",
    });
    console.log("OK network Unknown", reason);
}
assert.deepEqual(items("create.before"), []);
for (const [stage, round, outcome] of [
    ["create", 1, "Created"],
    ["retry", 1, "Claimed"],
    ["conflict", 2, "Conflict"],
    ["terminating", 3, "Terminating"],
]) {
    const after = single(stage + ".after", round);
    const result = decision(stage);
    assert.equal(result.name, after.name);
    assert.equal(result.uid, after.uid);
    assert.ok(result.resourceVersion);
    assert.equal(result.outcome, outcome);
    assert.equal(result.statusCode, stage === "create" ? 201 : 409);
    assert.equal(result.reason, stage === "create" ? "Created" : "AlreadyExists");
    if (stage !== "create") {
        const before = single(stage + ".before", round);
        assert.equal(before.uid, after.uid);
        const seed = stage === "retry" ? decision("create") : JSON.parse(read(`r${round}.json`)).metadata;
        assert.equal(seed.uid, before.uid);
        if (stage === "conflict") assert.equal(before.resourceVersion, after.resourceVersion);
        // While a Job is running the controller can update it between reads.
        if (before.resourceVersion === after.resourceVersion) {
            assert.equal(result.resourceVersion, before.resourceVersion);
        }
    }
    console.log("OK", stage, outcome, after.uid, "resourceVersion=" + result.resourceVersion);
}
assert.deepEqual(items("released"), []);
console.log("OK released");
