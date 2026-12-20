package store_test

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func TestQuotaMigrationPreservesHistoryAndOwnership(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "platform.db")
	const first = "001_task_lifecycle.sql"
	v1, err := fs.ReadFile(store.Migrations(), first)
	if err != nil {
		t.Fatal(err)
	}
	const seed = `
		INSERT INTO platform_metadata VALUES (1, 'sim');
		INSERT INTO nodes VALUES ('n', 1);
		INSERT INTO tasks VALUES
		  (7, 'done', 'old', 1, 'COMPLETED', '2026-01-01T00:00:00Z', '2026-01-01T00:00:01Z', '2026-01-01T00:00:02Z'),
		  (9, 'active', 'new', 1, 'RUNNING', '2026-01-01T00:00:03Z', '2026-01-01T00:00:03Z', NULL),
		  (10, 'removed', 'deleted', 1, 'QUEUED', '2026-01-01T00:00:04Z', NULL, NULL);
		DELETE FROM tasks WHERE id = 'removed';
		INSERT INTO slots VALUES ('n', 0, 'active');
		INSERT INTO task_events VALUES
		  (10, 'done', 'SUBMITTED', '2026-01-01T00:00:00Z', '{"name":"old","requestedGPUs":1}'),
		  (11, 'done', 'ADMITTED', '2026-01-01T00:00:01Z', '{"nodeName":"n","slotNumbers":[0]}'),
		  (12, 'done', 'COMPLETED', '2026-01-01T00:00:02Z', '{"nodeName":"n","slotNumbers":[0]}');
	`
	openAndCheckVersion(t, path, fstest.MapFS{first: {Data: append(v1, seed...)}}, 1)
	db, err := store.Open(ctx, path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	events, err := db.TaskEvents(ctx, "done")
	if err != nil || len(events) != 3 || events[0].Details.Name != "old" ||
		events[1].Kind != domain.Admitted || events[2].Kind != domain.TaskCompleted ||
		events[2].Details.NodeName != "n" || events[2].OccurredAt.Second() != 2 {
		t.Fatalf("historical events = %+v, %v", events, err)
	}
	nodes, err := db.NodeOccupancy(ctx)
	if err != nil || len(nodes) != 1 || nodes[0].Slots[0].TaskID != "active" {
		t.Fatalf("slot ownership = %+v, %v", nodes, err)
	}
	if err := db.Read(ctx, func(tx *store.Tx) error {
		tasks, err := tx.Tasks(ctx, nil)
		if err == nil && (len(tasks) != 2 || tasks[0].Status != domain.Completed || tasks[0].EndedAt.Second() != 2 || tasks[1].ID != "active") {
			t.Errorf("historical tasks = %+v", tasks)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	conn, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// The deleted task's sequence must not be reused after rebuilding tasks.
	var next int64
	if err := conn.QueryRowContext(ctx, `
		INSERT INTO tasks (id, name, requested_gpus, status, submitted_at)
		VALUES ('next', 'next', 1, 'QUEUED', '2026-01-01T00:00:05Z')
		RETURNING submission_seq`).Scan(&next); err != nil || next != 11 {
		t.Fatalf("first submission after migration = %d, %v, want 11", next, err)
	}
	for _, stmt := range []string{
		"DELETE FROM tasks WHERE id = 'done'",
		"DELETE FROM tasks WHERE id = 'active'",
		"DELETE FROM nodes WHERE name = 'n'",
		"UPDATE tasks SET status = 'INVALID'",
	} {
		if _, err := conn.ExecContext(ctx, stmt); err == nil {
			t.Errorf("lost constraint: %s succeeded", stmt)
		}
	}
	if _, err := conn.ExecContext(ctx, `
		UPDATE tasks SET status = 'CANCELING', execution_round = 1, job_uid = 'uid', pod_phase = 'Running',
		   pod_node = 'n', observed_at = '2026-01-01T00:00:04Z' WHERE submission_seq = 9;
		UPDATE tasks SET status = 'FAILED', failure_reason = 'DeadlineExceeded' WHERE submission_seq = 7`); err != nil {
		t.Fatal(err)
	}
}
