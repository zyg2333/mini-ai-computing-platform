package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"modernc.org/sqlite"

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

// AdmittedGPUs sums the GPUs requested by admitted tasks still holding quota.
func (t *Tx) AdmittedGPUs(ctx context.Context) (int, error) {
	var admitted int
	err := t.tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(requested_gpus), 0) FROM tasks WHERE status IN (?, ?)`,
		domain.Running, domain.Canceling).Scan(&admitted)
	if err != nil {
		return 0, fmt.Errorf("read admitted GPUs: %w", err)
	}
	return admitted, nil
}

func (t *Tx) Queue(ctx context.Context) ([]domain.Task, error) {
	return t.queryTasks(ctx, " WHERE status = ? ORDER BY submission_seq", domain.Queued)
}

// Tasks returns tasks in submission order, optionally filtered by ID.
func (t *Tx) Tasks(ctx context.Context, id *string) ([]domain.Task, error) {
	if id != nil {
		return t.queryTasks(ctx, " WHERE id = ?", *id)
	}
	return t.queryTasks(ctx, " ORDER BY submission_seq")
}

// Use the same nanosecond timestamps and domain rule as the response. SQLite's
// built-in date functions lose precision before the subtraction.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("task_wait_seconds", 4, taskWaitSeconds)
}

func taskWaitSeconds(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	var times [4]*time.Time
	for i, arg := range args {
		if arg == nil && (i == 1 || i == 2) {
			continue // admitted_at and ended_at are nullable.
		}
		value, ok := arg.(string)
		if !ok {
			return nil, fmt.Errorf("invalid task timestamp %T", arg)
		}
		at, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return nil, err
		}
		times[i] = &at
	}
	task := domain.Task{SubmittedAt: *times[0], AdmittedAt: times[1], EndedAt: times[2]}
	return task.WaitSeconds(*times[3]), nil
}

func (t *Tx) TaskPage(ctx context.Context, query domain.TaskQuery, observedAt time.Time) ([]domain.Task, error) {
	var clause string
	var args []any
	if n := len(query.Statuses); n > 0 {
		clause = " WHERE status IN (?" + strings.Repeat(",?", n-1) + ")"
		for _, status := range query.Statuses {
			args = append(args, status)
		}
	}
	clause += " ORDER BY "
	switch query.Sort {
	case domain.SortSubmitted:
		clause += "submission_seq"
	case domain.SortRequestedGPUs:
		clause += "requested_gpus"
	case domain.SortWaitSeconds:
		clause += "task_wait_seconds(submitted_at, admitted_at, ended_at, ?)"
		args = append(args, observedAt.Format(time.RFC3339Nano))
	default:
		return nil, fmt.Errorf("unknown task sort %q", query.Sort)
	}
	if !query.Ascending {
		clause += " DESC"
	}
	if query.Sort != domain.SortSubmitted {
		clause += ", submission_seq ASC"
	}
	offset := (query.Page - 1) * int64(query.PageSize)
	clause += " LIMIT ? OFFSET ?"
	return t.queryTasks(ctx, clause, append(args, query.PageSize, offset)...)
}

func (t *Tx) TaskStatusCounts(ctx context.Context) (map[domain.TaskStatus]int, error) {
	rows, err := t.tx.QueryContext(ctx, "SELECT status, COUNT(*) FROM tasks GROUP BY status")
	if err != nil {
		return nil, fmt.Errorf("count tasks by status: %w", err)
	}
	defer rows.Close()
	counts := make(map[domain.TaskStatus]int)
	for _, status := range domain.TaskStatuses() {
		counts[status] = 0
	}
	for rows.Next() {
		var status domain.TaskStatus
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, err
		}
		counts[status] = count
	}
	return counts, rows.Err()
}

func (t *Tx) queryTasks(ctx context.Context, clause string, args ...any) ([]domain.Task, error) {
	const query = `SELECT id, name, requested_gpus, status, submitted_at, admitted_at, ended_at,
		COALESCE(execution_round, 0), COALESCE(job_uid, ''), observed_at,
		COALESCE(pod_phase, ''), COALESCE(pod_node, ''), COALESCE(failure_reason, '') FROM tasks`
	rows, err := t.tx.QueryContext(ctx, query+clause, args...)
	if err != nil {
		return nil, fmt.Errorf("read tasks: %w", err)
	}
	defer rows.Close()
	var tasks []domain.Task
	for rows.Next() {
		var task domain.Task
		var submitted string
		var admitted, ended, observed *string
		if err := rows.Scan(&task.ID, &task.Name, &task.RequestedGPUs, &task.Status, &submitted, &admitted, &ended,
			&task.Round, &task.JobUID, &observed, &task.PodPhase, &task.PodNode, &task.FailureReason); err != nil {
			return nil, err
		}
		task.SubmittedAt, err = time.Parse(time.RFC3339Nano, submitted)
		if err != nil {
			return nil, err
		}
		task.AdmittedAt, err = parseOptionalTime(admitted)
		if err != nil {
			return nil, err
		}
		task.EndedAt, err = parseOptionalTime(ended)
		if err != nil {
			return nil, err
		}
		task.ObservedAt, err = parseOptionalTime(observed)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func parseOptionalTime(value *string) (*time.Time, error) {
	if value == nil {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339Nano, *value)
	if err != nil {
		return nil, err
	}
	return &at, nil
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
	return t.appendEvent(ctx, id, domain.Admitted, at, placementDetails(placement))
}

func (t *Tx) AdmitQuota(ctx context.Context, task domain.Task) error {
	result, err := t.tx.ExecContext(ctx, `
		UPDATE tasks SET status = ?, admitted_at = ?, execution_round = ? WHERE id = ? AND status = ?`,
		task.Status, task.AdmittedAt.Format(time.RFC3339Nano), task.Round, task.ID, domain.Queued)
	if err := requireOneRow(result, err); err != nil {
		return fmt.Errorf("admit task %s with quota: %w", task.ID, err)
	}
	return t.appendEvent(ctx, task.ID, domain.Admitted, *task.AdmittedAt, domain.EventDetails{
		Round: task.Round, GPUs: int(task.RequestedGPUs),
	})
}

func (t *Tx) EndTask(ctx context.Context, current domain.Task, target domain.TaskStatus, at time.Time) error {
	var kind domain.EventKind
	switch target {
	case domain.Completed:
		kind = domain.TaskCompleted
	case domain.Canceled:
		kind = domain.TaskCanceled
	default:
		return fmt.Errorf("unknown terminal status %q", target)
	}
	result, err := t.tx.ExecContext(ctx, `
		UPDATE tasks SET status = ?, ended_at = ? WHERE id = ? AND status = ?`,
		target, at.Format(time.RFC3339Nano), current.ID, current.Status)
	if err := requireOneRow(result, err); err != nil {
		return fmt.Errorf("end task %s: %w", current.ID, err)
	}
	var details domain.EventDetails
	if current.Status == domain.Running {
		released, err := t.releaseSlots(ctx, current.ID, current.RequestedGPUs)
		if err != nil {
			return fmt.Errorf("release slots for task %s: %w", current.ID, err)
		}
		details = placementDetails(released)
	} else if current.Status == domain.Canceling {
		details = domain.EventDetails{Round: current.Round, GPUs: int(current.RequestedGPUs)}
	}
	return t.appendEvent(ctx, current.ID, kind, at, details)
}

func placementDetails(p domain.Placement) domain.EventDetails {
	return domain.EventDetails{NodeName: p.NodeName, SlotNumbers: p.SlotNumbers}
}

func (t *Tx) releaseSlots(ctx context.Context, id string, requestedGPUs int64) (domain.Placement, error) {
	rows, err := t.tx.QueryContext(ctx, `
		UPDATE slots SET task_id = NULL WHERE task_id = ? RETURNING node_name, slot_number`, id)
	if err != nil {
		return domain.Placement{}, err
	}
	defer rows.Close()
	var released domain.Placement
	for rows.Next() {
		var node string
		var number int
		if err := rows.Scan(&node, &number); err != nil {
			return domain.Placement{}, err
		}
		if len(released.SlotNumbers) > 0 && released.NodeName != node {
			return domain.Placement{}, errors.New("slots span multiple nodes")
		}
		released.NodeName = node
		released.SlotNumbers = append(released.SlotNumbers, number)
	}
	if err := rows.Err(); err != nil {
		return domain.Placement{}, err
	}
	if n := len(released.SlotNumbers); int64(n) != requestedGPUs {
		return domain.Placement{}, fmt.Errorf("released %d slots, expected %d", n, requestedGPUs)
	}
	// SQLite does not guarantee the order of RETURNING rows.
	slices.Sort(released.SlotNumbers)
	return released, nil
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
