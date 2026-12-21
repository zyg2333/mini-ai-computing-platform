package service

import (
	"context"
	"fmt"
	"slices"
	"time"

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

// TaskDetail reads the task and its events on one snapshot. A late Pod
// start can follow the terminal event in write order.
type TaskDetail struct {
	Task       domain.Task
	Events     []domain.TaskEvent
	ObservedAt time.Time
}

func (s *Service) TaskDetail(ctx context.Context, id string) (TaskDetail, error) {
	if !canonicalID(id) {
		return TaskDetail{}, &TaskNotFoundError{ID: id}
	}
	s.writeMu.RLock()
	defer s.writeMu.RUnlock()
	var detail TaskDetail
	var found bool
	err := s.db.Read(ctx, func(tx *store.Tx) error {
		tasks, err := tx.Tasks(ctx, &id)
		if err != nil || len(tasks) == 0 {
			return err
		}
		found = true
		detail.ObservedAt = s.now().UTC()
		// Queue reasons compare each task with the same free capacity, so
		// one task gets the same reason here as in the full list.
		if err := s.loadPlacementsAndQueueReasons(ctx, tx, tasks); err != nil {
			return err
		}
		detail.Task = tasks[0]
		detail.Events, err = tx.TaskEvents(ctx, id)
		return err
	})
	if err != nil {
		return TaskDetail{}, &InternalError{cause: err}
	}
	if !found {
		return TaskDetail{}, &TaskNotFoundError{ID: id}
	}
	return detail, nil
}

func (s *Service) ListTasks(ctx context.Context) ([]domain.Task, error) {
	return s.readTasks(ctx, nil)
}

type TaskPage struct {
	Items        []domain.Task
	Total        int
	Number       int64
	PageSize     int
	StatusCounts map[domain.TaskStatus]int
	ObservedAt   time.Time
}

func (s *Service) TaskPage(ctx context.Context, query domain.TaskQuery) (TaskPage, error) {
	s.writeMu.RLock()
	defer s.writeMu.RUnlock()
	page := TaskPage{Number: query.Page, PageSize: query.PageSize}
	err := s.db.Read(ctx, func(tx *store.Tx) error {
		page.ObservedAt = s.now().UTC()
		var err error
		page.StatusCounts, err = tx.TaskStatusCounts(ctx)
		if err != nil {
			return err
		}
		for status, count := range page.StatusCounts {
			if len(query.Statuses) == 0 || slices.Contains(query.Statuses, status) {
				page.Total += count
			}
		}
		// Check before multiplying: a valid page number can overflow OFFSET.
		if page.Total == 0 || page.Number-1 > int64((page.Total-1)/page.PageSize) {
			return nil
		}
		page.Items, err = tx.TaskPage(ctx, query, page.ObservedAt)
		if err != nil {
			return err
		}
		return s.loadPlacementsAndQueueReasons(ctx, tx, page.Items)
	})
	if err != nil {
		return TaskPage{}, &InternalError{cause: err}
	}
	return page, nil
}

// Cluster is the node occupancy read on one snapshot, with the name of the
// task holding each slot and the free capacity summary.
type Cluster struct {
	Nodes         []ClusterNode
	TotalCapacity int
	TotalFree     int
	MaxNodeFree   int
}

type ClusterNode struct {
	Name     string
	Capacity int
	Free     int
	Slots    []ClusterSlot
}

type ClusterSlot struct {
	Number   int
	TaskID   string // Empty when the slot is free, as is TaskName.
	TaskName string
}

func (s *Service) Cluster(ctx context.Context) (Cluster, error) {
	var nodes []domain.NodeOccupancy
	var names map[string]string
	err := s.db.Read(ctx, func(tx *store.Tx) error {
		var err error
		if nodes, err = tx.NodeOccupancy(ctx); err != nil {
			return err
		}
		names, err = tx.SlotHolderNames(ctx)
		return err
	})
	if err != nil {
		return Cluster{}, &InternalError{cause: err}
	}
	c := Cluster{Nodes: make([]ClusterNode, len(nodes))}
	for i, node := range nodes {
		c.TotalCapacity += node.Capacity
		c.TotalFree += node.Free
		c.MaxNodeFree = max(c.MaxNodeFree, node.Free)
		slots := make([]ClusterSlot, len(node.Slots))
		for j, slot := range node.Slots {
			slots[j] = ClusterSlot{slot.Number, slot.TaskID, names[slot.TaskID]}
		}
		c.Nodes[i] = ClusterNode{node.Name, node.Capacity, node.Free, slots}
	}
	return c, nil
}

func (s *Service) readTasks(ctx context.Context, id *string) ([]domain.Task, error) {
	s.writeMu.RLock()
	defer s.writeMu.RUnlock()
	var tasks []domain.Task
	err := s.db.Read(ctx, func(tx *store.Tx) error {
		var err error
		tasks, err = tx.Tasks(ctx, id)
		if err != nil {
			return err
		}
		return s.loadPlacementsAndQueueReasons(ctx, tx, tasks)
	})
	if err != nil {
		return nil, &InternalError{cause: err}
	}
	return tasks, nil
}

func (s *Service) loadPlacementsAndQueueReasons(ctx context.Context, tx *store.Tx, tasks []domain.Task) error {
	if len(tasks) == 0 {
		return nil
	}
	var nodes []domain.NodeOccupancy
	var reasons map[string]*domain.QueueReason
	var running map[string]*domain.Task
	if s.mode == domain.ModeK8s {
		capacity, err := requireCapacity(s.scheduled)
		if err != nil {
			return err
		}
		admitted, err := tx.AdmittedGPUs(ctx)
		if err != nil {
			return err
		}
		reasons = scheduler.QuotaReasons(capacity.Quota(admitted), tasks, s.policies.Queue)
	} else {
		var err error
		nodes, err = tx.NodeOccupancy(ctx)
		if err != nil {
			return err
		}
		reasons = scheduler.QueueReasons(nodes, tasks, s.policies.Queue)
		running = make(map[string]*domain.Task)
	}
	for i, task := range tasks {
		if running != nil && task.Status == domain.Running {
			running[task.ID] = &tasks[i]
		}
		tasks[i].QueueReason = reasons[task.ID]
		if task.Status == domain.Queued && tasks[i].QueueReason == nil {
			return fmt.Errorf("queued task %s fits under queue policy %q, check startup scheduling", task.ID, s.policies.Queue)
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
