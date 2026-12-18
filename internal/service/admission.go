package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/scheduler"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func (s *Service) Submit(ctx context.Context, name string, gpus int) (domain.Task, error) {
	if gpus < 1 {
		return domain.Task{}, &InvalidRequestError{Field: "requestedGPUs", Reason: "申请 GPU 数至少为 1"}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var task domain.Task
	err := s.db.Write(ctx, func(tx *store.Tx) error {
		limit, err := tx.MaxNodeCapacity(ctx)
		if err != nil {
			return err
		}
		if gpus > limit {
			return &LimitExceededError{Limit: limit}
		}
		id, err := s.newID()
		if err != nil {
			return fmt.Errorf("generate task ID: %w", err)
		}
		if !canonicalID(id) {
			return errors.New("generator returned a noncanonical task ID")
		}
		task = domain.Task{
			ID: id, Name: name, RequestedGPUs: gpus,
			SubmittedAt: s.now().UTC(),
		}
		if err := task.TransitionTo(domain.Queued); err != nil {
			return err
		}
		if err := tx.InsertTask(ctx, task); err != nil {
			return err
		}
		nodes, err := tx.NodeOccupancy(ctx)
		if err != nil {
			return err
		}
		queue, err := tx.Queue(ctx)
		if err != nil {
			return err
		}
		result := scheduler.Schedule(nodes, queue)
		task.QueueReason = result.Reasons[id]
		for _, admission := range result.Admissions {
			admitted := admission.Task
			if err := admitted.TransitionTo(domain.Running); err != nil {
				return err
			}
			at := s.now().UTC()
			if err := tx.Admit(ctx, admitted.ID, admission.Placement, at); err != nil {
				return err
			}
			if admitted.ID == id {
				task = admitted
				task.AdmittedAt = &at
				task.Placement = &admission.Placement
			}
		}
		return nil
	})
	if err != nil {
		if _, ok := err.(*LimitExceededError); ok {
			return domain.Task{}, err
		}
		return domain.Task{}, &InternalError{cause: err}
	}
	return task, nil
}
