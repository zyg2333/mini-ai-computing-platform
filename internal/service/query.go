package service

import (
	"context"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/scheduler"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func (s *Service) GetTask(ctx context.Context, id string) (domain.Task, error) {
	if !canonicalID(id) {
		return domain.Task{}, &TaskNotFoundError{ID: id}
	}
	tasks, err := s.readTasks(ctx, id)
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
	return s.readTasks(ctx, "")
}

func (s *Service) readTasks(ctx context.Context, id string) ([]domain.Task, error) {
	var tasks []domain.Task
	err := s.db.Read(ctx, func(tx *store.Tx) error {
		var err error
		tasks, err = tx.Tasks(ctx, id)
		if err != nil {
			return err
		}
		nodes, err := tx.NodeOccupancy(ctx)
		if err != nil {
			return err
		}
		placements := make(map[string]*domain.Placement)
		for _, node := range nodes {
			for _, slot := range node.Slots {
				if slot.TaskID == "" {
					continue
				}
				if placements[slot.TaskID] == nil {
					placements[slot.TaskID] = &domain.Placement{NodeName: node.Name}
				}
				p := placements[slot.TaskID]
				p.SlotNumbers = append(p.SlotNumbers, slot.Number)
			}
		}
		reasons := scheduler.QueueReasons(nodes, tasks)
		for i, task := range tasks {
			tasks[i].Placement = placements[task.ID]
			tasks[i].QueueReason = reasons[task.ID]
		}
		return nil
	})
	if err != nil {
		return nil, &InternalError{cause: err}
	}
	return tasks, nil
}
