package domain

type ExecutionMode string

const (
	ModeSim ExecutionMode = "sim"
	ModeK8s ExecutionMode = "k8s"
)

// Topology maps each node name to its GPU capacity.
type Topology map[string]int

type Slot struct {
	Number int
	TaskID string // Empty when the slot is free.
}

type NodeOccupancy struct {
	Name     string
	Capacity int
	Free     int
	Slots    []Slot
}
