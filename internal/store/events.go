package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

func (t *Tx) appendEvent(ctx context.Context, id string, kind domain.EventKind, at time.Time, details domain.EventDetails) error {
	payload, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = t.tx.ExecContext(ctx, `
		INSERT INTO task_events (task_id, kind, occurred_at, payload)
		VALUES (?, ?, ?, ?)`, id, kind, at.Format(time.RFC3339Nano), string(payload))
	if err != nil {
		return fmt.Errorf("append %s event: %w", kind, err)
	}
	return nil
}

func (s *Store) TaskEvents(ctx context.Context, id string) ([]domain.TaskEvent, error) {
	return taskEvents(ctx, s.db, id)
}

func (t *Tx) TaskEvents(ctx context.Context, id string) ([]domain.TaskEvent, error) {
	return taskEvents(ctx, t.tx, id)
}

func taskEvents(ctx context.Context, q rowsQuerier, id string) ([]domain.TaskEvent, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT kind, occurred_at, payload FROM task_events
		WHERE task_id = ? ORDER BY event_seq`, id)
	if err != nil {
		return nil, fmt.Errorf("read task events: %w", err)
	}
	defer rows.Close()
	var events []domain.TaskEvent
	for rows.Next() {
		var event domain.TaskEvent
		var at string
		var payload []byte
		if err := rows.Scan(&event.Kind, &at, &payload); err != nil {
			return nil, err
		}
		event.OccurredAt, err = time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(payload, &event.Details); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}
