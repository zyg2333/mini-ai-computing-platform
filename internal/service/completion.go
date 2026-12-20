package service

import (
	"context"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

type TaskChange struct {
	Task    domain.Task
	Changed bool
}

func (s *Service) Complete(ctx context.Context, id string) (TaskChange, error) {
	return s.endTask(ctx, id, domain.Completed, OperationComplete)
}

func (s *Service) Cancel(ctx context.Context, id string) (TaskChange, error) {
	return s.endTask(ctx, id, domain.Canceled, OperationCancel)
}

func (s *Service) endTask(ctx context.Context, id string, target domain.TaskStatus, operation TaskOperation) (TaskChange, error) {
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
		if s.mode == domain.ModeK8s && operation == OperationComplete {
			rejection = &CompleteNotSupportedError{}
			return rejection
		}
		current := tasks[0]
		result.Task = current
		if s.mode == domain.ModeK8s && operation == OperationCancel {
			switch current.Status {
			case domain.Canceling:
				return nil
			case domain.Running:
				if err := result.Task.TransitionTo(s.mode, domain.Canceling); err != nil {
					return err
				}
				result.Changed = true
				if s.enqueue != nil {
					tx.AfterCommit(func() { s.enqueue(id) })
				}
				return tx.RequestCancellation(ctx, id, s.now().UTC())
			}
		}
		result.Changed, err = result.Task.EndAs(s.mode, target)
		if err != nil {
			rejection = &StateConflictError{ID: id, Status: current.Status, Operation: operation}
			return rejection
		}
		if !result.Changed {
			return nil
		}
		at := s.now().UTC()
		if err := tx.EndTask(ctx, current, target, at); err != nil {
			return err
		}
		result.Task.EndedAt = &at
		return s.schedule(ctx, tx, at, nil)
	})
	if err != nil {
		return TaskChange{}, taskWriteError(err, rejection)
	}
	if result.Changed && result.Task.Status.IsTerminal() {
		s.scheduled = s.observed
	}
	return result, nil
}
