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

func (t *Tx) RequestCancellation(ctx context.Context, id string, at time.Time) error {
	result, err := t.tx.ExecContext(ctx, `
		UPDATE tasks SET status = ? WHERE id = ? AND status = ?`, domain.Canceling, id, domain.Running)
	if err := requireOneRow(result, err); err != nil {
		return fmt.Errorf("request cancellation for task %s: %w", id, err)
	}
	return t.appendEvent(ctx, id, domain.CancelRequested, at, domain.EventDetails{})
}

// Only a terminal result releases the task's quota.
func (t *Tx) RecordJobResult(ctx context.Context, task domain.Task, at time.Time) error {
	if !task.Status.IsJobResult() {
		return fmt.Errorf("invalid Job result %q for task %s", task.Status, task.ID)
	}
	kind := domain.TaskCompleted
	var reason *string
	if task.Status == domain.Failed {
		kind, reason = domain.TaskFailed, &task.FailureReason
	}
	stamp := at.Format(time.RFC3339Nano)
	result, err := t.tx.ExecContext(ctx, `
		UPDATE tasks SET status = ?, ended_at = ?, observed_at = ?, failure_reason = ?
		WHERE id = ? AND status = ? AND job_uid = ?`,
		task.Status, stamp, stamp, reason, task.ID, domain.Running, task.JobUID)
	if err := requireOneRow(result, err); err != nil {
		return fmt.Errorf("record Job result for task %s: %w", task.ID, err)
	}
	return t.appendEvent(ctx, task.ID, kind, at, domain.EventDetails{
		Round: task.Round, GPUs: int(task.RequestedGPUs), FailureReason: task.FailureReason,
	})
}

func (t *Tx) RecordPod(ctx context.Context, id string, pod domain.ObservedPod, at time.Time) error {
	result, err := t.tx.ExecContext(ctx, `
		UPDATE tasks SET pod_phase = NULLIF(?, ''), pod_node = NULLIF(?, ''), observed_at = ? WHERE id = ?`,
		pod.Phase, pod.Node, at.Format(time.RFC3339Nano), id)
	if err := requireOneRow(result, err); err != nil {
		return fmt.Errorf("record Pod for task %s: %w", id, err)
	}
	return nil
}

func (t *Tx) RecordPodStart(ctx context.Context, id string, pod domain.ObservedPod) error {
	var recorded bool
	err := t.tx.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM task_events WHERE task_id = ? AND kind = ?)`,
		id, domain.PodStarted).Scan(&recorded)
	if err != nil || recorded {
		return err
	}
	return t.appendEvent(ctx, id, domain.PodStarted, pod.StartedAt.UTC(), domain.EventDetails{NodeName: pod.Node})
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
