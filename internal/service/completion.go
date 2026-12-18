package service

import (
	"context"
	"errors"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

type TaskChange struct {
	Task    domain.Task
	Changed bool
}

func (s *Service) Complete(ctx context.Context, id string) (TaskChange, error) {
	if !canonicalID(id) {
		return TaskChange{}, &TaskNotFoundError{ID: id}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var result TaskChange
	var rejection error
	err := s.db.Write(ctx, func(tx *store.Tx) error {
		tasks, err := tx.Tasks(ctx, &id)
		if err != nil {
			return err
		}
		if len(tasks) == 0 {
			rejection = &TaskNotFoundError{ID: id}
			return rejection
		}
		result.Task = tasks[0]
		result.Changed, err = result.Task.TransitionTo(domain.Completed)
		if err != nil {
			rejection = &StateConflictError{ID: id, Status: result.Task.Status, Operation: "complete"}
			return rejection
		}
		if !result.Changed {
			return nil
		}
		at := s.now().UTC()
		if err := tx.Complete(ctx, id, result.Task.RequestedGPUs, at); err != nil {
			return err
		}
		result.Task.EndedAt = &at
		return s.schedule(ctx, tx, at, nil)
	})
	if err != nil {
		if errors.Is(err, rejection) {
			return TaskChange{}, rejection
		}
		return TaskChange{}, &InternalError{cause: err}
	}
	return result, nil
}
