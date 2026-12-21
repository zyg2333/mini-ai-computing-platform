// Read-only checks shared by the platform kind experiments.
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";

const report = process.argv[2];
const read = name => readFileSync(report + "/" + name, "utf8").trim();
const json = name => JSON.parse(read(name + ".json"));
const response = (name, status = 200) => {
    const { code, body } = json(name);
    assert.equal(code, status, name);
    return body;
};

function quota(name, admitted, cluster = response(name)) {
    assert.equal(cluster.totalAllocatable, 6);
    assert.equal(cluster.maxNodeAllocatable, 4);
    assert.equal(cluster.admitted, admitted, name);
    assert.equal(cluster.remaining, 6 - admitted, name);
}

function submission(name, gpus, remaining) {
    const task = response(name, 201);
    assert.equal(task.name, name);
    assert.equal(task.requestedGpus, gpus);
    assert.equal(task.status, remaining === undefined ? "RUNNING" : "QUEUED");
    if (remaining !== undefined) {
        assert.equal(task.queueReason.kind, "INSUFFICIENT_TOTAL");
        assert.equal(task.queueReason.totalFree, remaining);
    }
    return task.id;
}

const prefix = "mini-ai-platform.io/";
const lines = file => read(file + ".jsonl").split("\n").map(line => JSON.parse(line));
// Losing all per-task files must not turn a new run into a legacy report.
export function hasTask(name) {
    return readdirSync(report).some(file => file.startsWith(name + ".")) ||
        lines("poll").some(e => e.body.name === name) ||
        lines("jobs").some(e => e.object.metadata.annotations?.[prefix + "task-name"] === name);
}
const time = value => {
    assert.ok(Number.isFinite(Date.parse(value)), "invalid timestamp " + value);
    return Date.parse(value);
};
const single = matches => {
    assert.equal(matches.length, 1);
    return matches[0];
};
const event = (task, kind) => single(task.events.filter(e => e.kind === kind));

function watchEventsForTask(kind, id) {
    const before = json(kind + ".before");
    assert.deepEqual(before.items, []);
    assert.ok(before.metadata.resourceVersion);
    const events = lines(kind).filter(e => e.object.metadata.labels[prefix + "task-id"] === id);
    assert.equal(events[0].type, "ADDED");
    for (const { object: { metadata } } of events) {
        assert.equal(metadata.namespace, "mini-ai-gate");
        assert.equal(metadata.labels[prefix + "managed-by"], "mini-ai-platform");
        assert.equal(metadata.labels[prefix + "round"], "1");
        assert.ok(metadata.uid);
    }
    return events;
}

function singleUIDHistory(kind, id) {
    const events = watchEventsForTask(kind, id);
    for (const { object: { metadata } } of events) {
        assert.equal(metadata.uid, events[0].object.metadata.uid);
    }
    return events;
}

function ended(status, id, gpus, task = response(status)) {
    assert.equal(task.id, id);
    assert.equal(task.status, status);
    const end = single(task.events.filter(e => ["COMPLETED", "FAILED", "CANCELED"].includes(e.kind)));
    assert.equal(end.kind, status);
    assert.equal(end.occurredAt, task.endedAt);
    assert.deepEqual(end.details.released, { round: 1, gpus });
    return task;
}

export { ended, event, json, lines, quota, read, response, single, singleUIDHistory, submission, time, watchEventsForTask };
