package domain

type QueuePolicy string

const (
	RunnableFirst QueuePolicy = "runnable-first"
	StrictFIFO    QueuePolicy = "strict-fifo"
)

type PlacementPolicy string

const (
	BestFit  PlacementPolicy = "best-fit"
	FirstFit PlacementPolicy = "first-fit"
)

type SchedulingPolicies struct {
	Queue     QueuePolicy
	Placement PlacementPolicy
}

func DefaultSchedulingPolicies() SchedulingPolicies {
	return SchedulingPolicies{Queue: RunnableFirst, Placement: BestFit}
}
