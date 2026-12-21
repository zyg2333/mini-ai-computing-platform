// Run with a completed test-restart.sh report. Never mutate original evidence.
import assert from "node:assert/strict";
import test from "node:test";
import { hasTask, json, lines } from "./platform-evidence.mjs";
import { replay } from "./replay.mjs";

const check = replay.bind(null, "scripts/kind/check-restart.mjs");
test("original evidence passes", t => check(t));

function rejects(description, change, reason = /AssertionError/) {
    test(description, t => check(t, change, reason));
}

function corrupt(file, change) {
    return ({ json, save }) => {
        const sample = json(file);
        change(sample);
        save(file, sample);
    };
}

// Reports recorded before the S1 experiment contain only A and B.
if (hasTask("C")) {
    rejects("missing all S1 snapshots", ({ omit }) => omit(/^C\./), /C.injected.json/);
    test("C can finish during the direct GET, before the first subsequent poll", t => check(t, ({ json, lines, edit, save }) => {
        const query = json("C.job");
        const snapshot = json("C.claimed");
        const { id } = snapshot.body;
        edit("poll", entries => {
            const first = entries.findIndex(e => e.body.id === id && e.start >= query.time);
            const done = entries.findIndex(e => e.body.id === id && e.body.status === "COMPLETED");
            query.time = entries[done].start;
            entries.splice(first, done - first);
        });
        // Place the two reads just before completion, without lengthening the GET by an entire run.
        const complete = lines("jobs").find(e => e.object.metadata.uid === query.job.metadata.uid &&
            e.object.status?.completionTime);
        const start = new Date(Date.parse(complete.object.status.completionTime) - 100).toISOString();
        if (start > query.start) snapshot.start = snapshot.time = query.start = start;
        save("C.claimed", snapshot);
        save("C.job", query);
    }));
    function changeEnd({ json, edit, save }, at) {
        const completed = json("C.completed");
        const moveEnd = task => {
            task.endedAt = at;
            task.events.find(e => e.kind === "COMPLETED").occurredAt = at;
        };
        moveEnd(completed.body);
        save("C.completed", completed);
        edit("poll", entries => {
            for (const { body } of entries) {
                if (body.id === completed.body.id && body.status === "COMPLETED") moveEnd(body);
            }
        });
    }
    rejects("C ended while still running", report => changeEnd(report, report.json("C.restart").launched),
        /C ended before/);
    rejects("C ended in the millisecond of the last RUNNING request", report => {
        const running = report.json("C.claimed");
        report.edit("poll", entries => {
            const done = entries.findIndex(e => e.body.id === running.body.id && e.body.status === "COMPLETED");
            running.start = running.time = entries[done].start;
            entries.splice(done, 0, running);
        });
        changeEnd(report, running.start);
    }, /insufficient evidence: C endedAt/);

    for (const key of ["task", "JOB_CREATED", "POD_STARTED"]) {
        rejects("wrong row count for " + key, corrupt("C.injected", s => { s.changes[key] = 0; }), /invalid injection/);
    }
    for (const key of ["job_uid", "pod_phase", "pod_node", "observed_at"]) {
        rejects("empty string instead of NULL for " + key,
            corrupt("C.injected", s => { s.task[key] = ""; }), /invalid injection/);
    }
    rejects("injection changed C's status",
        corrupt("C.injected", s => { s.task.status = "QUEUED"; }), /invalid injection/);
    rejects("injection retained POD_STARTED", ({ json, save }) => {
        const after = json("C.injected");
        after.events.push(json("C.original").events.find(e => e.kind === "POD_STARTED"));
        save("C.injected", after);
    }, /invalid injection/);

    for (const type of ["Failed", "Complete"]) {
        rejects("direct GET already " + type, corrupt("C.job", s => {
            s.job.status.conditions = [{ type, status: "True" }];
        }), /insufficient evidence: C Job already terminal/);
    }
    rejects("direct GET before C's HTTP snapshot", ({ json, save }) => {
        const query = json("C.job");
        query.start = json("C.restart").launched;
        save("C.job", query);
    }, /out of order/);
    rejects("direct GET of a replacement", corrupt("C.job", s => { s.job.metadata.uid = "replacement"; }));
    for (const key of ["managed-by", "task-id", "round"]) {
        rejects("direct GET with conflicting " + key, corrupt("C.job", s => {
            s.job.metadata.labels["mini-ai-platform.io/" + key] = "other";
        }));
    }
    rejects("C's Job loses its task label before the direct GET", ({ json, edit }) => {
        const { job } = json("C.job");
        edit("jobs", entries => {
            const seen = entries.find(e => e.object.metadata.resourceVersion === job.metadata.resourceVersion);
            seen.object.metadata.labels["mini-ai-platform.io/task-id"] = "other";
        });
    });
    rejects("direct GET in a different namespace", corrupt("C.job", s => { s.job.metadata.namespace = "other"; }));
    rejects("claim snapshot from another path", corrupt("C.claimed", s => { s.path = "tasks/other"; }));
    rejects("C Job terminal before restart despite later notification", ({ json, edit }) => {
        const name = json("C.job").job.metadata.name;
        const early = new Date(Date.parse(json("C.restart").launched) - 1000).toISOString();
        edit("jobs", entries => {
            for (const { object } of entries.filter(e => e.object.metadata.name === name)) {
                const complete = object.status?.conditions?.find(c => c.type === "Complete");
                if (complete) complete.lastTransitionTime = early;
            }
        });
    }, /insufficient evidence: C Job terminal/);
    rejects("second ADDED under C's name with a different task label", ({ json, edit }) => {
        const name = json("C.job").job.metadata.name;
        edit("jobs", entries => {
            const extra = structuredClone(entries.find(e => e.object.metadata.name === name));
            extra.object.metadata.labels["mini-ai-platform.io/task-id"] = "other";
            extra.object.metadata.uid = "replacement";
            entries.push(extra);
        });
    });
    rejects("C reuses the old creation event", ({ json, save }) => {
        const claimed = json("C.claimed");
        claimed.body.events = json("C.running").body.events;
        save("C.claimed", claimed);
    });
    const created = task => task.events.find(e => e.kind === "JOB_CREATED");
    function changeClaimTime({ json, edit, save }, timestamp) {
        const launch = json("C.restart").launched;
        const claim = json("C.claimed");
        edit("poll", entries => {
            const samples = entries.filter(e => e.body.id === claim.body.id && e.start >= launch && e.body.execution.jobUid);
            const at = timestamp(launch, samples[0]);
            for (const { body } of samples) created(body).occurredAt = at;
            for (const file of ["C.claimed", "C.completed"]) {
                const sample = json(file);
                created(sample.body).occurredAt = at;
                save(file, sample);
            }
        });
    }
    rejects("first claim poll still reports the deleted creation event", ({ json, edit }) => {
        const old = json("C.running").body;
        const launch = json("C.restart").launched;
        edit("poll", entries => {
            const first = entries.find(e => e.body.id === old.id && e.start >= launch && e.body.execution.jobUid);
            created(first.body).occurredAt = created(old).occurredAt;
        });
    });
    rejects("claim occurred after the first response containing it", report =>
        changeClaimTime(report, (_, first) => new Date(Date.parse(first.time) + 1).toISOString()));
    rejects("C creation in restart millisecond", report => changeClaimTime(report, launch => launch),
        /insufficient evidence: C JOB_CREATED/);
    for (const file of ["C.claimed", "C.completed"]) {
        rejects(file + " has a different UID", corrupt(file, s => { s.body.execution.jobUid = "replacement"; }));
        rejects(file + " creation event has a different UID", corrupt(file, s => {
            s.body.events.find(e => e.kind === "JOB_CREATED").details.jobUid = "replacement";
        }));
        rejects(file + " duplicate JOB_CREATED", corrupt(file, s => {
            s.body.events.push(s.body.events.find(e => e.kind === "JOB_CREATED"));
        }));
        rejects(file + " missing JOB_CREATED", corrupt(file, s => {
            s.body.events = s.body.events.filter(e => e.kind !== "JOB_CREATED");
        }));
    }
    rejects("C returned four GPUs", corrupt("C.completed", s => {
        s.body.events.find(e => e.kind === "COMPLETED").details.released.gpus = 4;
    }));
    rejects("C returned quota twice", corrupt("C.completed", s => {
        s.body.events.push(s.body.events.find(e => e.kind === "COMPLETED"));
    }));
}

// Restrict mutations to A even when other tasks share the same watch.
function changeWatch({ json, edit }, kind, mutate) {
    const id = json("running").body.id;
    edit(kind, entries => mutate(entries.filter(e => e.object.metadata.labels["mini-ai-platform.io/task-id"] === id)));
}

function changeDeletion(report, kind, mutate) {
    changeWatch(report, kind, events => mutate(events.find(e => e.type === "DELETED")));
}

rejects("container exit in shutdown second is inconclusive", report => {
    const stopped = report.json("stopped").time;
    changeWatch(report, "pods", events => {
        const end = events.find(e => e.object.status.containerStatuses?.[0].state.terminated);
        end.object.status.containerStatuses[0].state.terminated.finishedAt = stopped;
    });
}, /insufficient evidence: container finishedAt/);

rejects("Job Complete in shutdown second is inconclusive", report => {
    changeWatch(report, "jobs", events => {
        const conditions = events.flatMap(e => e.object.status?.conditions ?? []);
        conditions.find(c => c.type === "Complete").lastTransitionTime = report.json("stopped").time;
    });
}, /insufficient evidence: Job Complete/);

rejects("early deletion timestamp", report => {
    changeWatch(report, "jobs", events => {
        const deleting = events.find(e => e.object.metadata.deletionTimestamp);
        deleting.object.metadata.deletionTimestamp = deleting.object.status.completionTime;
    });
});

rejects("deletion marker received before TTL expiry", report => {
    changeWatch(report, "jobs", events => {
        const deleting = events.find(e => e.object.metadata.deletionTimestamp);
        deleting.time = new Date(Date.parse(deleting.object.status.completionTime) + 240007).toISOString();
    });
}, /insufficient evidence: deletion marker before TTL/);

rejects("restart before TTL expiry", ({ json, save }) => {
    const restart = json("restart");
    restart.launched = new Date(Date.parse(json("protected").object.status.completionTime) + 299999).toISOString();
    save("restart", restart);
}, /insufficient evidence: restart before TTL/);

rejects("Pod still exists at restart", report => {
    changeDeletion(report, "pods", e => { e.type = "MODIFIED"; });
}, /not all Pods were deleted/);

for (const delay of [-1, 30001]) {
    rejects("Job DELETED at restart " + delay + " ms", report => {
        changeDeletion(report, "jobs", e => {
            e.time = new Date(Date.parse(report.json("restart").launched) + delay).toISOString();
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

rejects("DELETED for a replacement Job", report => {
    changeDeletion(report, "jobs", e => { e.object.metadata.uid = "replacement"; });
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

rejects("Job DELETED in the same millisecond as endedAt is inconclusive", report => {
    changeDeletion(report, "jobs", e => { e.time = new Date(report.json("completed").body.endedAt).toISOString(); });
}, /insufficient evidence: endedAt/);

rejects("quota contradicts the promoted task's request", ({ json, save }) => {
    const promoted = json("promoted");
    promoted.body.requestedGpus = 2;
    promoted.body.events.find(e => e.kind === "ADMITTED").details.gpus = 2;
    save("promoted", promoted);
});

rejects("final quota sampled during cancellation", ({ json, save }) => {
    const sample = json("final.quota");
    sample.start = sample.time = json("cancel").time;
    save("final.quota", sample);
});

rejects("completion poll during downtime", ({ json, edit }) => {
    const id = json("running").body.id;
    edit("poll", entries => {
        const done = entries.find(e => e.body.id === id && e.body.status === "COMPLETED");
        done.start = done.time = json("stopped").time;
    });
});

// The worker can commit before HTTP is ready. Move readiness ahead of
// the commit to exercise a legitimate RUNNING response after restart.
function runningAfterRestart({ json, save, edit }, change) {
    const restart = json("restart");
    const quota = json("restart.quota");
    const running = json("running");
    restart.ready = quota.start = quota.time = restart.launched;
    save("restart", restart);
    save("restart.quota", quota);
    running.start = running.time = restart.ready;
    change?.(running.body);
    edit("poll", entries => {
        const index = entries.findIndex(e => e.start >= restart.ready);
        entries.splice(index, 0, running);
    });
}

test("A can still be RUNNING after restart", t => check(t, runningAfterRestart));

for (const [problem, change] of [
    ["wrong task in A's response", task => { task.id = "other"; }],
    ["duplicate JOB_CREATED", task => task.events.push(task.events.find(e => e.kind === "JOB_CREATED"))],
    ["replaced UID", task => { task.execution.jobUid = "replacement"; }],
    ["replacement matching its creation event", task => {
        task.execution.jobUid = "replacement";
        task.events.find(e => e.kind === "JOB_CREATED").details.jobUid = "replacement";
    }],
    ["missing UID and creation event", task => {
        task.execution.jobUid = null;
        task.events = task.events.filter(e => e.kind !== "JOB_CREATED");
    }],
    ["changed GPU request", task => { task.requestedGpus = 2; }],
]) {
    rejects(problem + " while A is RUNNING after restart", report => runningAfterRestart(report, change));
}

rejects("unexpected failure before completion", ({ json, edit }) => {
    const id = json("running").body.id;
    edit("poll", entries => {
        const index = entries.findIndex(e => e.body.id === id && e.body.status === "COMPLETED");
        const failure = structuredClone(entries[index]);
        failure.time = failure.start;
        failure.body.status = "FAILED";
        failure.body.events.find(e => e.kind === "COMPLETED").kind = "FAILED";
        entries.splice(index, 0, failure);
    });
});

rejects("inconsistent Complete transition in intermediate watch event", report => {
    changeWatch(report, "jobs", events => {
        const complete = events.filter(e => e.object.status?.completionTime);
        complete[1].object.status.conditions.find(c => c.type === "Complete").lastTransitionTime = report.json("stopped").time;
    });
});

rejects("completionTime before shutdown", report => {
    const last = report.json("protected");
    const early = report.json("running").body.admittedAt;
    last.object.status.completionTime = early;
    report.save("protected", last);
    changeWatch(report, "jobs", events => {
        for (const { object } of events) {
            if (object.status?.completionTime) object.status.completionTime = early;
        }
    });
});

rejects("Pod DELETED before termination", report => {
    changeDeletion(report, "pods", e => { e.time = report.json("stopped").time; });
});

const external = hasTask("D");
const accepted = external && json("D.cancel").code === 202;

if (external) {
    for (const [field, value] of [["round", 2], ["gpus", 4]]) {
        rejects("D consistently wrong admission " + field, report => {
            const id = report.json("D").body.id;
            const change = ({ body }) => {
                if (body.id === id) body.events.find(e => e.kind === "ADMITTED").details[field] = value;
            };
            report.edit("poll", entries => entries.forEach(change));
            for (const file of ["D.running", "D.observed.task", "D.final"]) corrupt(file, change)(report);
        });
    }
    rejects("D observed quota from an unrelated endpoint", corrupt("D.observed.quota", s => { s.path = "other"; }));
    rejects("missing all external deletion snapshots", ({ omit }) => omit(/^D\./), /D.json/);
    rejects("D deleted without protection", corrupt("D.before", s => {
        s.items.find(o => o.kind === "Job").metadata.finalizers = [];
    }));
    rejects("D replacement hidden by a changed task label", ({ json, edit }) => {
        const name = json("D.running").body.execution.jobName;
        edit("jobs", entries => {
            const extra = structuredClone(entries.find(e => e.object.metadata.name === name));
            extra.object.metadata.uid = "replacement";
            extra.object.metadata.labels["mini-ai-platform.io/task-id"] = "other";
            entries.push(extra);
        });
    });
    rejects("D deletion in foreground", corrupt("D.delete", s => { s.args[3] = "--cascade=foreground"; }));
    rejects("D wrong task in post-delete snapshot", corrupt("D.observed.task", s => { s.body.id = "other"; }));
    rejects("D inconsistent post-delete Job observation", corrupt("D.observed", s => {
        s.items.push({ kind: "Job", metadata: { resourceVersion: "unknown" } });
    }));
    rejects("D mismatched GPU return", corrupt("D.final", s => {
        s.body.events.find(e => e.kind === s.body.status).details.released.gpus = 4;
    }));
    rejects("D quota not released", corrupt("D.final.quota", s => {
        Object.assign(s.body, { admitted: 2, remaining: 4 });
    }));
    rejects("D returned quota twice", corrupt("D.final", s => {
        s.body.events.push(s.body.events.find(e => e.kind === s.body.status));
    }));
}

if (external && json("D.observed.task").body.status === "RUNNING") {
    rejects("D released quota before cancellation or result", corrupt("D.observed.quota", s => {
        Object.assign(s.body, { admitted: 0, remaining: 6 });
    }));
}

function delayNotice(kind, milliseconds) {
    return ({ json, lines, edit }) => {
        const id = json("D").body.id;
        const first = lines("poll").find(e => e.body.id === id && e.body.status === "CANCELED");
        edit(kind, entries => {
            const gone = entries.findLast(e => e.object.metadata.labels["mini-ai-platform.io/task-id"] === id);
            gone.time = new Date(Date.parse(first.time) + milliseconds).toISOString();
        });
    };
}

if (accepted) {
    rejects("D cancellation identifies another task name", corrupt("D.cancel", s => { s.body.task.name = "OTHER"; }));
    rejects("D cancellation contains a future Pod observation", corrupt("D.cancel", s => {
        s.body.task.execution.observedAt = new Date(Date.parse(s.time) + 1).toISOString();
    }), /future D execution observation/);
    rejects("D cancellation identifies another Job", corrupt("D.cancel", s => { s.body.task.execution.jobName = "other"; }));
    for (const kind of ["jobs", "pods"]) {
        rejects("D CANCELED observed before " + kind + " deletion", delayNotice(kind, 1),
            /insufficient evidence: D CANCELED/);
    }
    for (const kind of ["Job", "Pod"]) {
        rejects("D " + kind + " still present after cancellation", corrupt("D.empty", s => { s.items.push({ kind }); }));
    }
    rejects("D cancel accepted with a different task", corrupt("D.cancel", s => { s.body.task.id = "other"; }));
    rejects("D no cancellation decision", corrupt("D.final", s => {
        s.body.events = s.body.events.filter(e => e.kind !== "CANCEL_REQUESTED");
    }));
    rejects("D ended after first CANCELED response", ({ json, edit, save }) => {
        const final = json("D.final");
        edit("poll", entries => {
            const first = entries.find(e => e.body.id === final.body.id && e.body.status === "CANCELED");
            const late = new Date(Date.parse(first.time) + 1).toISOString();
            for (const task of [first.body, final.body]) {
                task.endedAt = task.events.find(e => e.kind === "CANCELED").occurredAt = late;
            }
        });
        save("D.final", final);
    });
    rejects("D never reached CANCELED", ({ json, edit }) => {
        const id = json("D").body.id;
        edit("poll", entries => {
            entries.splice(entries.findIndex(e => e.body.id === id && e.body.status === "CANCELED"), 1);
        });
    });
    test("D notification after endedAt but by first CANCELED is sufficient", t => check(t, delayNotice("jobs", 0)));
    test("D cancellation wins despite a Job result", t => check(t, report => setJobResult(report, "Complete")));
}

// A valid 202 report may already contain an uncommitted terminal condition.
// Keep the direct read and every watched version consistent when changing it.
function setJobResult({ json, edit, save }, type, reason) {
    const uid = json("D.final").body.execution.jobUid;
    const condition = { type, status: "True", reason, lastTransitionTime: json("D.delete").start };
    function update(job) {
        if (job.metadata.uid !== uid) return;
        const existing = job.status?.conditions?.some(c => ["Complete", "Failed"].includes(c.type) && c.status === "True");
        if (job.metadata.deletionTimestamp || existing) job.status.conditions = [condition];
    }
    edit("jobs", entries => entries.forEach(e => update(e.object)));
    const observed = json("D.observed");
    observed.items.forEach(update);
    save("D.observed", observed);
}

// By default the result commits between the last RUNNING read and the
// cancellation response. An earlier result is visible in the pre-cancel reads.
function resultFirst(report, status, observedEnd, reason = "BackoffLimitExceeded") {
    const { json, save, omit, edit } = report;
    const cancel = json("D.cancel");
    const final = json("D.final");
    const task = final.body;
    task.events = task.events.filter(e => e.kind !== "CANCEL_REQUESTED");
    const end = task.events.find(e => e.kind === "CANCELED");
    task.status = end.kind = status;
    task.endedAt = end.occurredAt = observedEnd ?? cancel.start;
    if (status === "FAILED") task.execution.failureReason = end.details.reason = reason;
    save("D.final", final);
    if (observedEnd) {
        corrupt("D.observed.task", ({ body }) => {
            body.status = status;
            body.endedAt = observedEnd;
            body.execution.failureReason = task.execution.failureReason;
            body.events.push(end);
        })(report);
        corrupt("D.observed.quota", s => Object.assign(s.body, { admitted: 0, remaining: 6 }))(report);
    }
    cancel.code = 409;
    cancel.body = {
        code: "STATE_CONFLICT", message: "状态冲突，任务当前为 " + status + "，无法取消",
        details: { taskId: task.id, operation: "cancel", status },
    };
    save("D.cancel", cancel);
    omit(/^D\.(empty|cancel\.quota)\.json$/);
    edit("poll", entries => {
        const index = entries.findIndex(e => e.body.id === task.id && e.body.status !== "RUNNING");
        entries.splice(index);
    });
    setJobResult(report, status === "FAILED" ? "Failed" : "Complete", end.details.reason || undefined);
}

if (accepted) {
    for (const status of ["COMPLETED", "FAILED"]) {
        test("D result first " + status, t => check(t, report => resultFirst(report, status)));
        rejects("D result first " + status + " without 409", report => {
            resultFirst(report, status);
            corrupt("D.cancel", s => { s.code = 200; })(report);
        });
    }
    rejects("D result first contradicts a canceled poll", report => {
        const sample = report.lines("poll").find(e => e.body.name === "D" && e.body.status === "CANCELED");
        resultFirst(report, "COMPLETED");
        report.edit("poll", entries => entries.push(sample));
    });
    rejects("D outcome disagrees with Job", report => {
        resultFirst(report, "FAILED");
        setJobResult(report, "Complete");
    });
    rejects("D pre-cancel detail contains a future Pod observation", report => {
        resultFirst(report, "COMPLETED", report.json("D.observed").time);
        corrupt("D.observed.task", s => {
            s.body.execution.observedAt = new Date(Date.parse(s.time) + 1).toISOString();
        })(report);
    }, /future D execution observation/);
    test("D result already observed when canceling", t => check(t, report => {
        resultFirst(report, "COMPLETED", report.json("D.observed").time);
    }));
    test("D Failed condition without reason yields empty strings", t => check(t, report => {
        resultFirst(report, "FAILED", report.json("D.observed").time, "");
    }));
    for (const field of ["execution", "event"]) {
        rejects("D pre-cancel failure reason changed in " + field, report => {
            resultFirst(report, "FAILED", report.json("D.observed").time);
            corrupt("D.observed.task", ({ body }) => {
                if (field === "execution") body.execution.failureReason = "WRONG_REASON";
                else body.events.find(e => e.kind === "FAILED").details.reason = "WRONG_REASON";
            })(report);
        });
    }
}

if (external) {
    const list = json("D.observed");
    const running = o => o.kind === "Pod" && o.status.containerStatuses?.some(c => c.name === "task" && c.state.running);
    const uid = json("D.before").items.find(running).metadata.uid;
    const terminated = pod => pod.metadata.uid === uid &&
        pod.status.containerStatuses?.find(c => c.name === "task")?.state.terminated;
    // Use the long observation window only if the original container was
    // still reported running and its termination arrived in a later version.
    if (Date.parse(list.start) >= Date.parse(json("D.delete").time) + 2000 &&
        list.items.some(o => o.metadata.uid === uid && running(o)) && lines("pods").some(e => terminated(e.object))) {
        function delayedTermination(report, offset) {
            const deletion = report.json("D.delete");
            const start = Date.parse(deletion.start) + 2000;
            const second = Math.floor(start / 1000) * 1000;
            deletion.start = new Date(start).toISOString();
            deletion.time = new Date(Date.parse(deletion.time) + 2000).toISOString();
            report.save("D.delete", deletion);
            const mark = job => {
                if (job.metadata.name !== deletion.args[2] || !job.metadata.deletionTimestamp) return false;
                job.metadata.deletionTimestamp = new Date(second).toISOString();
                return true;
            };
            report.edit("jobs", entries => {
                for (const e of entries) if (mark(e.object) && e.time < deletion.time) e.time = deletion.time;
            });
            corrupt("D.observed", s => s.items.forEach(mark))(report);
            report.edit("pods", entries => {
                for (const { object } of entries) {
                    const end = terminated(object);
                    if (end) end.finishedAt = new Date(second + offset).toISOString();
                }
            });
        }
        rejects("D original container stopped before deletion despite delayed notice",
            report => delayedTermination(report, -1000), /D container stopped before deletion/);
        test("D termination in the deletion second is not proof of an earlier stop",
            t => check(t, report => delayedTermination(report, 0)));
    }
    for (const object of list.items) {
        const stream = lines(object.kind === "Job" ? "jobs" : "pods").filter(e => e.object.metadata.uid === object.metadata.uid);
        if (accepted && object.kind === "Job" && !object.status.conditions?.some(c =>
            ["Complete", "Failed"].includes(c.type) && c.status === "True")) {
            // The first terminal version follows the direct read. Its second-precision
            // condition time alone cannot order the platform commit against that read.
            const start = Date.parse(list.start);
            const during = Math.floor((start + Date.parse(list.time)) / 2);
            const result = ms => report => {
                resultFirst(report, "FAILED", new Date(ms).toISOString());
                report.save("D.observed", list);
                report.edit("jobs", entries => {
                    const jobs = entries.filter(e => e.object.metadata.uid === object.metadata.uid);
                    const read = jobs.findIndex(e => e.object.metadata.resourceVersion === object.metadata.resourceVersion);
                    const transition = new Date(Math.floor(ms / 1000) * 1000).toISOString();
                    jobs.forEach((e, i) => {
                        if (i <= read) e.object = stream[i].object;
                        else e.object.status.conditions[0].lastTransitionTime = transition;
                    });
                });
            };
            rejects("D failed before a nonterminal direct read", result(start - 1), /D ended before nonterminal/);
            test("D can finish during a nonterminal direct read", t => check(t, result(during)));
        }
        if (stream.some(e => e.object.metadata.managedFields?.some(f => Date.parse(f.time) > Date.parse(list.time)))) {
            rejects("D missing still present " + object.kind, corrupt("D.observed", s => {
                s.items = s.items.filter(o => o.metadata.uid !== object.metadata.uid);
            }));
        }
        if (object.kind !== "Pod") continue;
        const version = object.metadata.resourceVersion;
        const original = json("D.before").items.some(o => o.metadata.resourceVersion === version);
        if (!original && object.status.containerStatuses?.some(c => c.name === "task" && c.state.running)) {
            test("D deleting Pod can still have a running container", t => {
                const output = check(t, ({ json, edit, save }) => {
                    const observed = json("D.observed");
                    const mark = pod => { pod.metadata.deletionTimestamp = observed.start; };
                    mark(observed.items.find(o => o.metadata.resourceVersion === version));
                    save("D.observed", observed);
                    edit("pods", events => mark(events.find(e => e.object.metadata.resourceVersion === version).object));
                });
                assert.match(output, /Pod running true deleting true/);
            });
        }
        const pending = stream.find(e => e.object.status.phase === "Pending");
        const future = stream.find(e => e.object.status.containerStatuses?.some(c =>
            Date.parse(c.state.terminated?.finishedAt) > Date.parse(list.time)));
        for (const [label, version] of [["stale", pending], ["future", future]]) {
            if (!version || version.object.metadata.resourceVersion === object.metadata.resourceVersion) continue;
            rejects("D " + label + " Pod in post-delete snapshot", corrupt("D.observed", s => {
                const replacement = structuredClone(version.object);
                delete replacement.metadata.managedFields;
                s.items[s.items.findIndex(o => o.metadata.uid === object.metadata.uid)] = replacement;
            }));
        }
    }
}
