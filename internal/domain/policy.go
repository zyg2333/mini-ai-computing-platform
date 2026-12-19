package domain

import "time"

type QueuePolicy string

const (
	RunnableFirst  QueuePolicy = "runnable-first"
	StrictFIFO     QueuePolicy = "strict-fifo"
	NodeProtection QueuePolicy = "node-protection" // Offline benchmarks only.
)

type PlacementPolicy string

const (
	BestFit  PlacementPolicy = "best-fit"
	FirstFit PlacementPolicy = "first-fit"
)

type SchedulingPolicies struct {
	Queue               QueuePolicy
	Placement           PlacementPolicy
	ProtectionThreshold time.Duration // Only used by NodeProtection.
}

func DefaultSchedulingPolicies() SchedulingPolicies {
	return SchedulingPolicies{Queue: RunnableFirst, Placement: BestFit}
}
