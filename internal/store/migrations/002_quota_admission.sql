-- Foreign keys stay enabled throughout the migration. Copy the children to
-- reference the new parent before dropping the old tables, children first.
CREATE TABLE tasks_v2 (
    submission_seq INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    requested_gpus INTEGER NOT NULL CHECK (requested_gpus > 0),
    status TEXT NOT NULL CHECK (status IN ('QUEUED', 'RUNNING', 'CANCELING', 'COMPLETED', 'CANCELED', 'FAILED')),
    submitted_at TEXT NOT NULL,
    admitted_at TEXT,
    ended_at TEXT,
    execution_round INTEGER CHECK (execution_round >= 1),
    job_uid TEXT,
    pod_phase TEXT,
    pod_node TEXT,
    observed_at TEXT,
    failure_reason TEXT
) STRICT;

INSERT INTO tasks_v2 (submission_seq, id, name, requested_gpus, status, submitted_at, admitted_at, ended_at)
SELECT submission_seq, id, name, requested_gpus, status, submitted_at, admitted_at, ended_at FROM tasks;

-- Preserve even a sequence above the largest surviving task.
UPDATE sqlite_sequence SET seq = (SELECT seq FROM sqlite_sequence WHERE name = 'tasks')
WHERE name = 'tasks_v2' AND EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'tasks');

CREATE TABLE slots_v2 (
    node_name TEXT NOT NULL REFERENCES nodes(name),
    slot_number INTEGER NOT NULL CHECK (slot_number >= 0),
    task_id TEXT REFERENCES tasks_v2(id),
    PRIMARY KEY (node_name, slot_number)
) STRICT;
INSERT INTO slots_v2 SELECT node_name, slot_number, task_id FROM slots;

CREATE TABLE task_events_v2 (
    event_seq INTEGER PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES tasks_v2(id),
    kind TEXT NOT NULL,
    occurred_at TEXT NOT NULL,
    payload TEXT NOT NULL CHECK (json_valid(payload))
) STRICT;
INSERT INTO task_events_v2 SELECT event_seq, task_id, kind, occurred_at, payload FROM task_events;

DROP TABLE task_events;
DROP TABLE slots;
DROP TABLE tasks;
ALTER TABLE tasks_v2 RENAME TO tasks;
ALTER TABLE slots_v2 RENAME TO slots;
ALTER TABLE task_events_v2 RENAME TO task_events;

CREATE INDEX slots_by_task ON slots(task_id) WHERE task_id IS NOT NULL;
CREATE INDEX task_events_by_task ON task_events(task_id, event_seq);
