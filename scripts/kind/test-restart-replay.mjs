// Run with a completed test-restart.sh report. Never mutate original evidence.
import test from "node:test";
import { replay } from "./replay.mjs";

const check = replay.bind(null, "scripts/kind/check-restart.mjs");
test("original evidence passes", t => check(t));

function rejects(description, change, reason = /AssertionError/) {
    test(description, t => check(t, change, reason));
}

rejects("container exit in shutdown second is inconclusive", ({ json, edit }) => {
    const stopped = json("stopped").time;
    edit("pods", events => {
        const end = events.find(e => e.object.status.containerStatuses?.[0].state.terminated);
        end.object.status.containerStatuses[0].state.terminated.finishedAt = stopped;
    });
}, /insufficient evidence: container finishedAt/);

rejects("Job Complete in shutdown second is inconclusive", ({ json, edit }) => {
    edit("jobs", events => {
        const conditions = events.flatMap(e => e.object.status?.conditions ?? []);
        conditions.find(c => c.type === "Complete").lastTransitionTime = json("stopped").time;
    });
}, /insufficient evidence: Job Complete/);

rejects("early deletion timestamp", ({ edit }) => {
    edit("jobs", events => {
        const deleting = events.find(e => e.object.metadata.deletionTimestamp);
        deleting.object.metadata.deletionTimestamp = deleting.object.status.completionTime;
    });
});

rejects("Pod still exists at restart", ({ json, edit }) => {
    const uid = json("running").body.execution.jobUid;
    edit("pods", events => {
        const deleted = events.find(e => e.type === "DELETED" && e.object.metadata.ownerReferences.some(ref => ref.uid === uid));
        deleted.type = "MODIFIED";
    });
}, /not all Pods were deleted/);

for (const delay of [-1, 30001]) {
    rejects("Job DELETED at restart " + delay + " ms", ({ json, edit }) => {
        const uid = json("running").body.execution.jobUid;
        edit("jobs", events => {
            const deleted = events.find(e => e.type === "DELETED" && e.object.metadata.uid === uid);
            deleted.time = new Date(Date.parse(json("restart").launched) + delay).toISOString();
        });
    }, /Job DELETED outside restart window/);
}

for (const [file, kind] of [["final", "JOB_CREATED"], ["final", "COMPLETED"], ["canceled", "ADMITTED"]]) {
    rejects("late duplicate " + kind, ({ json, save }) => {
        const detail = json(file);
        detail.body.events.push(detail.body.events.find(e => e.kind === kind));
        save(file, detail);
    });
}

rejects("quota returned without admitting B", ({ json, save }) => {
    const sample = json("promoted.quota");
    Object.assign(sample.body, { admitted: 0, remaining: 6 });
    save("promoted.quota", sample);
});

rejects("DELETED for a replacement Job", ({ json, edit }) => {
    const uid = json("running").body.execution.jobUid;
    edit("jobs", events => {
        const gone = events.find(e => e.object.metadata.uid === uid && e.type === "DELETED");
        gone.object.metadata.uid = "replacement";
    });
});

rejects("result timestamp before restart", ({ json, save }) => {
    const result = json("completed");
    const early = new Date(Date.parse(json("restart").launched) - 1).toISOString();
    result.body.endedAt = early;
    result.body.events.find(e => e.kind === "COMPLETED").occurredAt = early;
    save("completed", result);
}, /endedAt outside restart/);

rejects("completion observed after 30 seconds", ({ json, edit }) => {
    const late = new Date(Date.parse(json("restart").launched) + 30001).toISOString();
    const id = json("running").body.id;
    edit("poll", entries => {
        for (const entry of entries) {
            if (entry.body.id === id && entry.body.status === "COMPLETED") entry.time = late;
        }
    });
}, /late or missing HTTP completion/);

rejects("foreground deletion still blocking TTL", ({ json, edit, save }) => {
    const last = json("protected");
    last.object.metadata.finalizers.push("foregroundDeletion");
    save("protected", last);
    edit("jobs", events => {
        const seen = events.find(e => e.object.metadata.resourceVersion === last.object.metadata.resourceVersion);
        seen.object.metadata.finalizers = last.object.metadata.finalizers;
    });
});
