package service

import (
	"errors"
	"fmt"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

type TopologyConflictError struct {
	Changes    []domain.NodeCapacityChange
	Violations []TopologyViolation
}

func (e *TopologyConflictError) Error() string {
	return fmt.Sprintf("拓扑变化影响 %d 项任务，拒绝启动", len(e.Violations))
}

type TopologyViolationReason string

const (
	OccupiesRemovedSlots TopologyViolationReason = "占用被删除的槽位"
	ExceedsNewLimit      TopologyViolationReason = "超过新的单任务上限"
)

type TopologyViolation struct {
	TaskID        string
	TaskName      string
	Status        domain.TaskStatus
	Reason        TopologyViolationReason
	Placement     domain.Placement // Running tasks retain their full placement in the report.
	RemovedSlots  []int
	RequestedGPUs int64 // Queued tasks are checked against the new limit.
	Limit         int
}

type InvalidRequestError struct {
	Field  string
	Reason string
}

func (e *InvalidRequestError) Error() string {
	return fmt.Sprintf("请求不合法，%s %s", e.Field, e.Reason)
}

type LimitExceededError struct {
	Limit int
}

func (e *LimitExceededError) Error() string {
	return fmt.Sprintf("申请 GPU 数超出上限，单节点最多 %d 个", e.Limit)
}

type TaskNotFoundError struct {
	ID string
}

func (e *TaskNotFoundError) Error() string {
	return "任务不存在"
}

type TaskOperation string

const (
	OperationComplete TaskOperation = "complete"
	OperationCancel   TaskOperation = "cancel"
)

type CompleteNotSupportedError struct{}

func (*CompleteNotSupportedError) Error() string {
	return "Kubernetes 模式下任务由集群结束"
}

type StateConflictError struct {
	ID        string
	Status    domain.TaskStatus
	Operation TaskOperation
}

func (e *StateConflictError) Error() string {
	message := fmt.Sprintf("状态冲突，任务当前为 %s", e.Status)
	switch e.Operation {
	case OperationComplete:
		return message + "，无法标记为完成"
	case OperationCancel:
		return message + "，无法取消"
	}
	return message
}

// InternalError keeps the underlying cause available to diagnostics only.
type InternalError struct {
	cause error
}

func (e *InternalError) Error() string { return "内部错误" }
func (e *InternalError) Unwrap() error { return e.cause }

// taskWriteError exposes only the rejection raised by this operation, even if wrapped.
func taskWriteError(err, rejection error) error {
	if errors.Is(err, rejection) {
		return rejection
	}
	return &InternalError{cause: err}
}
