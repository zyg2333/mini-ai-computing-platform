package store

import (
	"context"
	"fmt"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

func (t *Tx) RecordJob(ctx context.Context, id, uid string, at time.Time) error {
	result, err := t.tx.ExecContext(ctx, `
		UPDATE tasks SET job_uid = ?, observed_at = ? WHERE id = ? AND job_uid IS NULL`,
		uid, at.Format(time.RFC3339Nano), id)
	if err := requireOneRow(result, err); err != nil {
		return fmt.Errorf("record Job for task %s: %w", id, err)
	}
	return t.appendEvent(ctx, id, domain.JobCreated, at, domain.EventDetails{JobUID: uid})
}

// RecordPod keeps the last known observation when a Pod disappears. A start
// time may first appear after the phase and node were already persisted.
func (t *Tx) RecordPod(ctx context.Context, task domain.Task, pod domain.ObservedPod, at time.Time) error {
	started := false
	if !pod.StartedAt.IsZero() {
		err := t.tx.QueryRowContext(ctx, `
			SELECT NOT EXISTS(SELECT 1 FROM task_events WHERE task_id = ? AND kind = ?)`,
			task.ID, domain.PodStarted).Scan(&started)
		if err != nil {
			return err
		}
	}
	if !started && task.PodPhase == pod.Phase && task.PodNode == pod.Node {
		return nil
	}
	result, err := t.tx.ExecContext(ctx, `
		UPDATE tasks SET pod_phase = NULLIF(?, ''), pod_node = NULLIF(?, ''), observed_at = ? WHERE id = ?`,
		pod.Phase, pod.Node, at.Format(time.RFC3339Nano), task.ID)
	if err := requireOneRow(result, err); err != nil {
		return fmt.Errorf("record Pod for task %s: %w", task.ID, err)
	}
	if started {
		return t.appendEvent(ctx, task.ID, domain.PodStarted, pod.StartedAt.UTC(), domain.EventDetails{NodeName: pod.Node})
	}
	return nil
}

func (s *Store) ActiveTaskIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id FROM tasks WHERE status IN (?, ?) ORDER BY submission_seq`, domain.Running, domain.Canceling)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
