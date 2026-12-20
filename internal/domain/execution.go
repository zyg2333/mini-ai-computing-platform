package domain

import "time"

// ObservedJob has already passed the name and ownership label checks.
type ObservedJob struct {
	Round         int64
	UID           string
	Deleting      bool
	Protected     bool
	Result        TaskStatus // Empty until a true terminal Job condition is observed.
	FailureReason string
}

type ObservedPod struct {
	JobUID    string // UID of the controlling Job, empty for an unowned Pod.
	Phase     string
	Node      string
	StartedAt time.Time // Zero until the task container has a start time.
}

type TaskObservation struct {
	Pods []ObservedPod // Newest first, with stable ordering for ties.
	Job  *ObservedJob
	// JobConflict distinguishes a rejected same-name Job from a cache miss.
	JobConflict error
	// FromDirectList means both namespaced lists succeeded after any create returned.
	FromDirectList bool
}

type TaskActionKind uint8

const (
	NoAction TaskActionKind = iota
	CreateJob
	RemoveProtection
	DeleteJob  // Foreground deletion followed by removal of protection.
	DirectList // Confirm absence of both Job and Pods outside the cache.
)

// TaskAction is performed after the synchronization transaction commits.
// The zero value requires no cluster request.
type TaskAction struct {
	Kind TaskActionKind
	Task *Task // Input for CreateJob only.
}
