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
	Canceling TaskStatus = "CANCELING"
	Failed    TaskStatus = "FAILED"
	Completed TaskStatus = "COMPLETED"
	Canceled  TaskStatus = "CANCELED"
)

// TaskStatuses lists the public values shared by filters and counts in both modes.
func TaskStatuses() []TaskStatus {
	return []TaskStatus{Queued, Running, Canceling, Completed, Canceled, Failed}
}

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
	k8sNext  []TaskStatus // Overrides next where the modes differ.
	terminal bool
}{
	"":        {next: []TaskStatus{Queued, Running}},
	Queued:    {next: []TaskStatus{Running, Canceled}},
	Running:   {next: []TaskStatus{Completed, Canceled}, k8sNext: []TaskStatus{Completed, Failed, Canceling}},
	Canceling: {k8sNext: []TaskStatus{Canceled}},
	Failed:    {terminal: true},
	Completed: {terminal: true},
	Canceled:  {terminal: true},
}

func (s TaskStatus) IsTerminal() bool {
	return states[s].terminal
}

// IsJobResult excludes cancellation, which is decided by the platform.
func (s TaskStatus) IsJobResult() bool {
	return s == Completed || s == Failed
}

type Placement struct {
	NodeName    string
	SlotNumbers []int
}

type Task struct {
	ID            string
	Name          string
	RequestedGPUs int64
	Status        TaskStatus
	SubmittedAt   time.Time
	AdmittedAt    *time.Time
	EndedAt       *time.Time
	Round         int64 // Zero until admitted in Kubernetes mode.
	JobUID        string
	PodPhase      string
	PodNode       string
	FailureReason string
	ObservedAt    *time.Time
	Placement     *Placement
	QueueReason   *QueueReason
}

func (t *Task) TransitionTo(mode ExecutionMode, next TaskStatus) error {
	state := states[t.Status]
	allowed := state.next
	if mode == ModeK8s && state.k8sNext != nil {
		allowed = state.k8sNext
	}
	if !slices.Contains(allowed, next) {
		return fmt.Errorf("invalid task transition %q to %q", t.Status, next)
	}
	t.Status = next
	return nil
}

// EndAs treats a repeated request for the same terminal status as a no-op.
func (t *Task) EndAs(mode ExecutionMode, next TaskStatus) (bool, error) {
	if !next.IsTerminal() {
		return false, fmt.Errorf("nonterminal task status %q", next)
	}
	if t.Status == next {
		return false, nil
	}
	err := t.TransitionTo(mode, next)
	return err == nil, err
}

type QueueReasonKind string

const (
	InsufficientTotal QueueReasonKind = "INSUFFICIENT_TOTAL"
	Fragmented        QueueReasonKind = "FRAGMENTED"
	BlockedByHead     QueueReasonKind = "BLOCKED_BY_HEAD"
)

type QueueReason struct {
	Kind               QueueReasonKind
	TotalFree          int  // Remaining quota in Kubernetes mode, otherwise free slots for insufficient or fragmented capacity.
	MaxNodeFree        int  // Only for Fragmented.
	MaxNodeAllocatable *int // Only in Kubernetes mode, including zero.
}

type EventKind string

const (
	Submitted       EventKind = "SUBMITTED"
	Admitted        EventKind = "ADMITTED"
	JobCreated      EventKind = "JOB_CREATED"
	PodStarted      EventKind = "POD_STARTED"
	CancelRequested EventKind = "CANCEL_REQUESTED"
	TaskCompleted   EventKind = "COMPLETED"
	TaskFailed      EventKind = "FAILED"
	TaskCanceled    EventKind = "CANCELED"
)

type TaskEvent struct {
	Kind       EventKind
	OccurredAt time.Time
	Details    EventDetails
}

// EventDetails records the request, resource change or execution observed at the event.
type EventDetails struct {
	FailureReason string `json:"failureReason,omitempty"`
	JobUID        string `json:"jobUID,omitempty"`
	Round         int64  `json:"round,omitempty"`
	GPUs          int    `json:"gpus,omitempty"`
	Name          string `json:"name,omitempty"`
	RequestedGPUs int64  `json:"requestedGPUs,omitempty"`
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
