// Package scheduler computes admissions from a snapshot without modifying its inputs.
package scheduler

import (
	"cmp"
	"slices"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

type Admission struct {
	Task      domain.Task
	Placement domain.Placement
}

type Result struct {
	Admissions []Admission
	Reasons    map[string]*domain.QueueReason
}

// Schedule visits tasks in submission order, stopping at the first task that
// cannot fit under strict FIFO. Reasons reflect capacity after all admissions.
func Schedule(nodes []domain.NodeOccupancy, queue []domain.Task, policies domain.SchedulingPolicies) Result {
	slots := freeSlots(nodes)
	var admissions []Admission
	waiting := visitQueue(queue, policies.Queue, slots.fits, func(task domain.Task) {
		placement := slots.place(task.RequestedGPUs, policies.Placement)
		admissions = append(admissions, Admission{Task: task, Placement: placement})
	})
	var capacity freeCapacity
	for _, node := range slots {
		capacity.addNode(len(node.free))
	}
	return Result{Admissions: admissions, Reasons: capacity.reasons(waiting, policies.Queue)}
}

func visitQueue(queue []domain.Task, policy domain.QueuePolicy, fits func(int) bool, admit func(domain.Task)) []domain.Task {
	var waiting []domain.Task
	for i, task := range queue {
		if fits(task.RequestedGPUs) {
			admit(task)
		} else if policy == domain.StrictFIFO {
			return queue[i:]
		} else {
			waiting = append(waiting, task)
		}
	}
	return waiting
}

type slotModel []slotNode

type slotNode struct {
	name string
	free []int
}

func freeSlots(nodes []domain.NodeOccupancy) slotModel {
	model := make(slotModel, len(nodes))
	for i, node := range nodes {
		model[i].name = node.Name
		for _, slot := range node.Slots {
			if slot.TaskID == "" {
				model[i].free = append(model[i].free, slot.Number)
			}
		}
		slices.Sort(model[i].free)
	}
	slices.SortFunc(model, func(a, b slotNode) int { return cmp.Compare(a.name, b.name) })
	return model
}

func (m slotModel) fits(gpus int) bool {
	for _, node := range m {
		if len(node.free) >= gpus {
			return true
		}
	}
	return false
}

func (m slotModel) place(gpus int, policy domain.PlacementPolicy) domain.Placement {
	best := -1
	for i, node := range m {
		if len(node.free) < gpus {
			continue
		}
		if best < 0 || len(node.free) < len(m[best].free) {
			best = i
		}
		if policy == domain.FirstFit {
			break
		}
	}
	node := &m[best]
	numbers := node.free[:gpus:gpus]
	node.free = node.free[gpus:]
	return domain.Placement{NodeName: node.name, SlotNumbers: numbers}
}

// QueueReasons explains queued tasks using the committed capacity. A queued
// task without a reason is inconsistent with the queue policy (I8).
func QueueReasons(nodes []domain.NodeOccupancy, tasks []domain.Task, policy domain.QueuePolicy) map[string]*domain.QueueReason {
	var capacity freeCapacity
	for _, node := range nodes {
		capacity.addNode(node.Free)
	}
	return capacity.reasons(tasks, policy)
}

type freeCapacity struct {
	totalFree, maxNodeFree int
}

func (c *freeCapacity) addNode(free int) {
	c.totalFree += free
	c.maxNodeFree = max(c.maxNodeFree, free)
}

func (c freeCapacity) reasons(tasks []domain.Task, policy domain.QueuePolicy) map[string]*domain.QueueReason {
	reasons := make(map[string]*domain.QueueReason)
	for _, task := range tasks {
		if task.Status != domain.Queued {
			continue
		}
		if c.totalFree < task.RequestedGPUs {
			reasons[task.ID] = &domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: c.totalFree}
		} else if c.maxNodeFree < task.RequestedGPUs {
			reasons[task.ID] = &domain.QueueReason{Kind: domain.Fragmented, TotalFree: c.totalFree, MaxNodeFree: c.maxNodeFree}
		} else if policy == domain.StrictFIFO {
			reasons[task.ID] = &domain.QueueReason{Kind: domain.BlockedByHead}
		}
	}
	return reasons
}
