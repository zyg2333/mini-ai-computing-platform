package domain

import (
	"fmt"
	"slices"
	"time"
)

type TaskStatus string

const (
	Queued    TaskStatus = "QUEUED"
	Running   TaskStatus = "RUNNING"
	Completed TaskStatus = "COMPLETED"
	Canceled  TaskStatus = "CANCELED"
)

// The zero value represents a task before submission.
var states = map[TaskStatus]struct {
	next     []TaskStatus
	terminal bool
}{
	"":        {next: []TaskStatus{Queued, Running}},
	Queued:    {next: []TaskStatus{Running}},
	Running:   {},
	Completed: {terminal: true},
	Canceled:  {terminal: true},
}

func (s TaskStatus) IsTerminal() bool {
	return states[s].terminal
}

type Placement struct {
	NodeName    string
	SlotNumbers []int
}

type Task struct {
	ID            string
	Name          string
	RequestedGPUs int
	Status        TaskStatus
	SubmittedAt   time.Time
	AdmittedAt    *time.Time
	Placement     *Placement
	QueueReason   *QueueReason
}

func (t *Task) TransitionTo(next TaskStatus) error {
	if !slices.Contains(states[t.Status].next, next) {
		return fmt.Errorf("invalid task transition %q to %q", t.Status, next)
	}
	t.Status = next
	return nil
}

type QueueReasonKind string

const (
	InsufficientTotal QueueReasonKind = "INSUFFICIENT_TOTAL"
	Fragmented        QueueReasonKind = "FRAGMENTED"
	BlockedByHead     QueueReasonKind = "BLOCKED_BY_HEAD"
)

type QueueReason struct {
	Kind        QueueReasonKind
	TotalFree   int // For InsufficientTotal and Fragmented.
	MaxNodeFree int // Only for Fragmented.
}

type EventKind string

const (
	Submitted EventKind = "SUBMITTED"
	Admitted  EventKind = "ADMITTED"
)

type TaskEvent struct {
	Kind       EventKind
	OccurredAt time.Time
	Details    EventDetails
}

// EventDetails records the facts at the time of submission or admission.
type EventDetails struct {
	Name          string `json:"name,omitempty"`
	RequestedGPUs int    `json:"requestedGPUs,omitempty"`
	NodeName      string `json:"nodeName,omitempty"`
	SlotNumbers   []int  `json:"slotNumbers,omitempty"`
}
