package domain

type ExecutionMode string

const (
	ModeSim ExecutionMode = "sim"
	ModeK8s ExecutionMode = "k8s"
)

// Topology maps each node name to its GPU capacity.
type Topology map[string]int

// NodeCapacityChange uses zero for the capacity of an absent node.
type NodeCapacityChange struct {
	Name   string
	Before int
	After  int
}

func (c NodeCapacityChange) AddsNode() bool {
	return c.Before == 0
}

func (c NodeCapacityChange) RemovesNode() bool {
	return c.After == 0
}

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
