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
	return max(c.TotalAllocatable()-admitted, 0)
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
