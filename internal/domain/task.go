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

type TaskSort string

const (
	SortSubmitted     TaskSort = "submitted"
	SortRequestedGPUs TaskSort = "requestedGpus"
	SortWaitSeconds   TaskSort = "waitSeconds"
)

type TaskQuery struct {
	Page      int64
	PageSize  int
	Statuses  []TaskStatus
	Sort      TaskSort
	Ascending bool
}

// The zero value represents a task before submission.
var states = map[TaskStatus]struct {
	next     []TaskStatus
	terminal bool
}{
	"":        {next: []TaskStatus{Queued, Running}},
	Queued:    {next: []TaskStatus{Running, Canceled}},
	Running:   {next: []TaskStatus{Completed, Canceled}},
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
	EndedAt       *time.Time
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

// EndAs treats a repeated request for the same terminal status as a no-op.
func (t *Task) EndAs(next TaskStatus) (bool, error) {
	if !next.IsTerminal() {
		return false, fmt.Errorf("nonterminal task status %q", next)
	}
	if t.Status == next {
		return false, nil
	}
	err := t.TransitionTo(next)
	return err == nil, err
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
	Submitted     EventKind = "SUBMITTED"
	Admitted      EventKind = "ADMITTED"
	TaskCompleted EventKind = "COMPLETED"
	TaskCanceled  EventKind = "CANCELED"
)

type TaskEvent struct {
	Kind       EventKind
	OccurredAt time.Time
	Details    EventDetails
}

// EventDetails records the request or the slots assigned or released at the time of the event.
type EventDetails struct {
	Name          string `json:"name,omitempty"`
	RequestedGPUs int    `json:"requestedGPUs,omitempty"`
	NodeName      string `json:"nodeName,omitempty"`
	SlotNumbers   []int  `json:"slotNumbers,omitempty"`
}

// WaitSeconds stops at admission, or at termination if never admitted.
func (t Task) WaitSeconds(observedAt time.Time) int64 {
	end := observedAt
	if t.AdmittedAt != nil {
		end = *t.AdmittedAt
	} else if t.EndedAt != nil {
		end = *t.EndedAt
	}
	return max(0, int64(end.Sub(t.SubmittedAt)/time.Second))
}
