// Package scheduler computes admissions from a snapshot without modifying its inputs.
package scheduler

import (
	"cmp"
	"slices"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

type Admission struct {
	Task      domain.Task
	Placement domain.Placement
}

type Result struct {
	Admissions   []Admission
	Reasons      map[string]*domain.QueueReason
	ReservedNode string // Empty when no reservation remains after this round.
}

// Schedule visits tasks in submission order, stopping at the first task that
// cannot fit under strict FIFO. Online reasons reflect capacity after all admissions.
func Schedule(nodes []domain.NodeOccupancy, queue []domain.Task, policies domain.SchedulingPolicies, now time.Time, reservedNode string) Result {
	slots := freeSlots(nodes)
	var result Result
	if policies.Queue == domain.NodeProtection && len(queue) > 0 {
		head := queue[0]
		// A head that fits goes first, freeing any reservation for this entire
		// round. Otherwise it cannot fit later in the round as slots only fill.
		if !slots.fits(head.RequestedGPUs) {
			if reservedNode == "" && now.Sub(head.SubmittedAt) >= policies.ProtectionThreshold {
				reservedNode = slots.reservationCandidate(head.RequestedGPUs)
			}
			result.ReservedNode = reservedNode
			if reservedNode != "" {
				slots = slices.DeleteFunc(slots, func(node slotNode) bool { return node.name == reservedNode })
			}
		}
	}
	waiting := visitQueue(queue, policies.Queue, slots.fits, func(task domain.Task) {
		placement := slots.place(int(task.RequestedGPUs), policies.Placement)
		result.Admissions = append(result.Admissions, Admission{Task: task, Placement: placement})
	})
	if policies.Queue == domain.NodeProtection {
		return result
	}
	var capacity freeCapacity
	for _, node := range slots {
		capacity.addNode(len(node.free))
	}
	result.Reasons = capacity.reasons(waiting, policies.Queue)
	return result
}

func visitQueue(queue []domain.Task, policy domain.QueuePolicy, fits func(int64) bool, admit func(domain.Task)) []domain.Task {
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
	name     string
	capacity int
	free     []int
}

func freeSlots(nodes []domain.NodeOccupancy) slotModel {
	model := make(slotModel, len(nodes))
	for i, node := range nodes {
		model[i].name = node.Name
		model[i].capacity = node.Capacity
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

func (m slotModel) reservationCandidate(gpus int64) string {
	// Nodes are already in bytewise name order. Keep the first exact tie.
	var best *slotNode
	for i := range m {
		node := &m[i]
		if int64(node.capacity) < gpus {
			continue
		}
		if best == nil || len(node.free) > len(best.free) ||
			(len(node.free) == len(best.free) && node.capacity < best.capacity) {
			best = node
		}
	}
	if best == nil {
		return ""
	}
	return best.name
}

func (m slotModel) fits(gpus int64) bool {
	for _, node := range m {
		if int64(len(node.free)) >= gpus {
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
		if int64(c.totalFree) < task.RequestedGPUs {
			reasons[task.ID] = &domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: c.totalFree}
		} else if int64(c.maxNodeFree) < task.RequestedGPUs {
			reasons[task.ID] = &domain.QueueReason{Kind: domain.Fragmented, TotalFree: c.totalFree, MaxNodeFree: c.maxNodeFree}
		} else if policy == domain.StrictFIFO {
			reasons[task.ID] = &domain.QueueReason{Kind: domain.BlockedByHead}
		}
	}
	return reasons
}
