package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

// InsertTask lets SQLite allocate the persistent submission sequence.
func (t *Tx) InsertTask(ctx context.Context, task domain.Task) error {
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO tasks (id, name, requested_gpus, status, submitted_at)
		VALUES (?, ?, ?, ?, ?)`,
		task.ID, task.Name, task.RequestedGPUs, task.Status, task.SubmittedAt.Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("insert task: %w", err)
	}
	return t.appendEvent(ctx, task.ID, domain.Submitted, task.SubmittedAt, domain.EventDetails{
		Name: task.Name, RequestedGPUs: task.RequestedGPUs,
	})
}

func (t *Tx) Queue(ctx context.Context) ([]domain.Task, error) {
	rows, err := t.tx.QueryContext(ctx, `
		SELECT id, requested_gpus FROM tasks WHERE status = ? ORDER BY submission_seq`, domain.Queued)
	if err != nil {
		return nil, fmt.Errorf("read queue: %w", err)
	}
	defer rows.Close()
	var queue []domain.Task
	for rows.Next() {
		task := domain.Task{Status: domain.Queued}
		if err := rows.Scan(&task.ID, &task.RequestedGPUs); err != nil {
			return nil, err
		}
		queue = append(queue, task)
	}
	return queue, rows.Err()
}

// Tasks returns the specified task or, for an empty id, all tasks in submission order.
func (t *Tx) Tasks(ctx context.Context, id string) ([]domain.Task, error) {
	query := "SELECT id, name, requested_gpus, status, submitted_at, admitted_at FROM tasks"
	var args []any
	if id != "" {
		query += " WHERE id = ?"
		args = append(args, id)
	}
	rows, err := t.tx.QueryContext(ctx, query+" ORDER BY submission_seq", args...)
	if err != nil {
		return nil, fmt.Errorf("read tasks: %w", err)
	}
	defer rows.Close()
	var tasks []domain.Task
	for rows.Next() {
		var task domain.Task
		var submitted string
		var admitted *string
		if err := rows.Scan(&task.ID, &task.Name, &task.RequestedGPUs, &task.Status, &submitted, &admitted); err != nil {
			return nil, err
		}
		task.SubmittedAt, err = time.Parse(time.RFC3339Nano, submitted)
		if err != nil {
			return nil, err
		}
		if admitted != nil {
			at, err := time.Parse(time.RFC3339Nano, *admitted)
			if err != nil {
				return nil, err
			}
			task.AdmittedAt = &at
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func (t *Tx) Admit(ctx context.Context, id string, placement domain.Placement, at time.Time) error {
	result, err := t.tx.ExecContext(ctx, `
		UPDATE tasks SET status = ?, admitted_at = ? WHERE id = ? AND status = ?`,
		domain.Running, at.Format(time.RFC3339Nano), id, domain.Queued)
	if err := requireOneRow(result, err); err != nil {
		return fmt.Errorf("admit task %s: %w", id, err)
	}
	for _, number := range placement.SlotNumbers {
		result, err := t.tx.ExecContext(ctx, `
			UPDATE slots SET task_id = ?
			WHERE node_name = ? AND slot_number = ? AND task_id IS NULL`,
			id, placement.NodeName, number)
		if err := requireOneRow(result, err); err != nil {
			return fmt.Errorf("claim slot %s/%d: %w", placement.NodeName, number, err)
		}
	}
	return t.appendEvent(ctx, id, domain.Admitted, at, domain.EventDetails{
		NodeName: placement.NodeName, SlotNumbers: placement.SlotNumbers,
	})
}

func requireOneRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("expected to update one row, updated %d", n)
	}
	return nil
}
