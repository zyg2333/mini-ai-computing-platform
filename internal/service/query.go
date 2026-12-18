package service

import (
	"context"
	"fmt"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/scheduler"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func (s *Service) GetTask(ctx context.Context, id string) (domain.Task, error) {
	if !canonicalID(id) {
		return domain.Task{}, &TaskNotFoundError{ID: id}
	}
	tasks, err := s.readTasks(ctx, &id)
	if err != nil {
		return domain.Task{}, err
	}
	if len(tasks) == 0 {
		return domain.Task{}, &TaskNotFoundError{ID: id}
	}
	return tasks[0], nil
}

func (s *Service) TaskEvents(ctx context.Context, id string) ([]domain.TaskEvent, error) {
	if !canonicalID(id) {
		return nil, &TaskNotFoundError{ID: id}
	}
	events, err := s.db.TaskEvents(ctx, id)
	if err != nil {
		return nil, &InternalError{cause: err}
	}
	// Each task and its submission event are committed together.
	if len(events) == 0 {
		return nil, &TaskNotFoundError{ID: id}
	}
	return events, nil
}

func (s *Service) ListTasks(ctx context.Context) ([]domain.Task, error) {
	return s.readTasks(ctx, nil)
}

func (s *Service) readTasks(ctx context.Context, id *string) ([]domain.Task, error) {
	var tasks []domain.Task
	err := s.db.Read(ctx, func(tx *store.Tx) error {
		var err error
		tasks, err = tx.Tasks(ctx, id)
		if err != nil || len(tasks) == 0 {
			return err
		}
		nodes, err := tx.NodeOccupancy(ctx)
		if err != nil {
			return err
		}
		return attachPlacementsAndQueueReasons(tasks, nodes, s.policies.Queue)
	})
	if err != nil {
		return nil, &InternalError{cause: err}
	}
	return tasks, nil
}

func attachPlacementsAndQueueReasons(tasks []domain.Task, nodes []domain.NodeOccupancy, policy domain.QueuePolicy) error {
	reasons := scheduler.QueueReasons(nodes, tasks, policy)
	running := make(map[string]*domain.Task)
	for i, task := range tasks {
		if task.Status == domain.Running {
			running[task.ID] = &tasks[i]
		}
		tasks[i].QueueReason = reasons[task.ID]
		if task.Status == domain.Queued && tasks[i].QueueReason == nil {
			return fmt.Errorf("queued task %s fits under queue policy %q, check startup scheduling", task.ID, policy)
		}
	}
	for _, node := range nodes {
		for _, slot := range node.Slots {
			task := running[slot.TaskID]
			if task == nil {
				continue
			}
			if task.Placement == nil {
				task.Placement = &domain.Placement{NodeName: node.Name}
			}
			p := task.Placement
			p.SlotNumbers = append(p.SlotNumbers, slot.Number)
		}
	}
	return nil
}
