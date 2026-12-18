CREATE TABLE platform_metadata (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    execution_mode TEXT NOT NULL CHECK (execution_mode IN ('sim', 'k8s'))
) STRICT;

CREATE TABLE nodes (
    name TEXT PRIMARY KEY,
    capacity INTEGER NOT NULL CHECK (capacity BETWEEN 1 AND 64)
) STRICT;

CREATE TABLE tasks (
    submission_seq INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    requested_gpus INTEGER NOT NULL CHECK (requested_gpus > 0),
    status TEXT NOT NULL CHECK (status IN ('QUEUED', 'RUNNING', 'COMPLETED', 'CANCELED')),
    submitted_at TEXT NOT NULL,
    admitted_at TEXT,
    ended_at TEXT
) STRICT;

-- Current placement is given by the slots owned by a task.
CREATE TABLE slots (
    node_name TEXT NOT NULL REFERENCES nodes(name),
    slot_number INTEGER NOT NULL CHECK (slot_number >= 0),
    task_id TEXT REFERENCES tasks(id),
    PRIMARY KEY (node_name, slot_number)
) STRICT;

CREATE INDEX slots_by_task ON slots(task_id) WHERE task_id IS NOT NULL;

CREATE TABLE task_events (
    event_seq INTEGER PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES tasks(id),
    kind TEXT NOT NULL,
    occurred_at TEXT NOT NULL,
    -- Snapshot the submitted request or the node and slots assigned or released.
    payload TEXT NOT NULL CHECK (json_valid(payload))
) STRICT;

CREATE INDEX task_events_by_task ON task_events(task_id, event_seq);
