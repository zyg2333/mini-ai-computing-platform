package domain

import "time"

// ObservedNode is one node carrying the platform GPU node label in Kubernetes mode.
type ObservedNode struct {
	Name            string
	Ready           bool
	AllocatableGPUs int
	// Eligible nodes are Ready, labeled and have allocatable GPUs. Only they provide quota.
	Eligible bool
}

// ClusterCapacity is computed from one complete Node snapshot, with nodes in name order.
type ClusterCapacity struct {
	Nodes      []ObservedNode
	ObservedAt time.Time
}

func (c ClusterCapacity) TotalAllocatable() int {
	total := 0
	for _, node := range c.Nodes {
		if node.Eligible {
			total += node.AllocatableGPUs
		}
	}
	return total
}

// Remaining is the quota left after admitted GPUs. It never drops below zero,
// even after capacity falls under the admitted quota.
func (c ClusterCapacity) Remaining(admitted int) int {
	return c.Quota(admitted).Remaining()
}

// MaxNodeAllocatable is zero when no node is eligible.
func (c ClusterCapacity) MaxNodeAllocatable() int {
	largest := 0
	for _, node := range c.Nodes {
		if node.Eligible {
			largest = max(largest, node.AllocatableGPUs)
		}
	}
	return largest
}

func (c ClusterCapacity) SameQuotaLimits(other ClusterCapacity) bool {
	return c.TotalAllocatable() == other.TotalAllocatable() &&
		c.MaxNodeAllocatable() == other.MaxNodeAllocatable()
}

// Quota contains all the capacity information needed for admission without placement.
type Quota struct {
	TotalAllocatable   int
	MaxNodeAllocatable int
	Admitted           int
}

func (c ClusterCapacity) Quota(admitted int) Quota {
	return Quota{TotalAllocatable: c.TotalAllocatable(), MaxNodeAllocatable: c.MaxNodeAllocatable(), Admitted: admitted}
}

func (q Quota) Remaining() int {
	return max(q.TotalAllocatable-q.Admitted, 0)
}

func (q Quota) Fits(gpus int64) bool {
	return gpus <= int64(q.Remaining()) && gpus <= int64(q.MaxNodeAllocatable)
}
