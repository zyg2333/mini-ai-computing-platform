// Package scheduler computes admissions from a snapshot without modifying its inputs.
package scheduler

import (
	"slices"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

type Admission struct {
	TaskID    string
	Placement domain.Placement
}

type Result struct {
	Admissions []Admission
	Reasons    map[string]*domain.QueueReason
}

// Schedule visits the queue in submission order.
func Schedule(nodes []domain.NodeOccupancy, queue []domain.Task) Result {
	slots := freeSlots(nodes)
	var admissions []Admission
	waiting := runnableFirst(queue, slots.fits, func(task domain.Task) {
		placement := slots.bestFit(task.RequestedGPUs)
		admissions = append(admissions, Admission{TaskID: task.ID, Placement: placement})
	})
	return Result{Admissions: admissions, Reasons: slots.reasons(waiting)}
}

func runnableFirst(queue []domain.Task, fits func(int) bool, admit func(domain.Task)) []domain.Task {
	var waiting []domain.Task
	for _, task := range queue {
		if fits(task.RequestedGPUs) {
			admit(task)
		} else {
			waiting = append(waiting, task)
		}
	}
	return waiting
}

type slotModel []struct {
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

func (m slotModel) bestFit(gpus int) domain.Placement {
	best := -1
	for i, node := range m {
		if len(node.free) < gpus {
			continue
		}
		if best < 0 || len(node.free) < len(m[best].free) ||
			(len(node.free) == len(m[best].free) && node.name < m[best].name) {
			best = i
		}
	}
	node := &m[best]
	numbers := node.free[:gpus:gpus]
	node.free = node.free[gpus:]
	return domain.Placement{NodeName: node.name, SlotNumbers: numbers}
}

// QueueReasons explains tasks still queued in a committed snapshot.
func QueueReasons(nodes []domain.NodeOccupancy, tasks []domain.Task) map[string]*domain.QueueReason {
	return freeSlots(nodes).reasons(tasks)
}

func (m slotModel) reasons(tasks []domain.Task) map[string]*domain.QueueReason {
	var total, largest int
	for _, node := range m {
		total += len(node.free)
		largest = max(largest, len(node.free))
	}
	reasons := make(map[string]*domain.QueueReason)
	for _, task := range tasks {
		if task.Status != domain.Queued {
			continue
		}
		if total < task.RequestedGPUs {
			reasons[task.ID] = &domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: total}
		} else if largest < task.RequestedGPUs {
			reasons[task.ID] = &domain.QueueReason{Kind: domain.Fragmented, TotalFree: total, MaxNodeFree: largest}
		}
	}
	return reasons
}
