package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
)

type taskView struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	RequestedGPUs int64             `json:"requestedGpus"`
	Status        domain.TaskStatus `json:"status"`
	SubmittedAt   time.Time         `json:"submittedAt"`
	AdmittedAt    *time.Time        `json:"admittedAt"`
	EndedAt       *time.Time        `json:"endedAt"`
	Execution     *taskExecution    `json:"execution"`
	Placement     *placement        `json:"placement"`
	QueueReason   *queueReason      `json:"queueReason"`
	WaitSeconds   int64             `json:"waitSeconds"`
}

type taskExecution struct {
	Round         *int64     `json:"round"`
	JobName       *string    `json:"jobName"`
	JobUID        *string    `json:"jobUid"`
	PodPhase      *string    `json:"podPhase"`
	PodNode       *string    `json:"podNode"`
	ObservedAt    *time.Time `json:"observedAt"`
	FailureReason *string    `json:"failureReason"`
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

type placement struct {
	NodeName string `json:"nodeName"`
	Slots    []int  `json:"slots"`
}

type queueReason struct {
	Kind               domain.QueueReasonKind `json:"kind"`
	TotalFree          *int                   `json:"totalFree"`
	MaxNodeFree        *int                   `json:"maxNodeFree"`
	MaxNodeAllocatable *int                   `json:"maxNodeAllocatable,omitempty"`
}

func (h *handler) viewTask(t domain.Task, asOf time.Time) taskView {
	view := taskView{
		ID: t.ID, Name: t.Name, RequestedGPUs: t.RequestedGPUs, Status: t.Status,
		SubmittedAt: t.SubmittedAt, AdmittedAt: t.AdmittedAt, EndedAt: t.EndedAt,
		WaitSeconds: t.WaitSeconds(asOf),
	}
	if h.opts.Mode == domain.ModeK8s {
		view.Execution = &taskExecution{
			JobUID: optionalString(t.JobUID), PodPhase: optionalString(t.PodPhase),
			PodNode: optionalString(t.PodNode), ObservedAt: t.ObservedAt,
		}
		if t.Status == domain.Failed {
			view.Execution.FailureReason = &t.FailureReason
		}
		if t.Round > 0 {
			view.Execution.Round = &t.Round
			view.Execution.JobName = new(jobmanifest.JobName(t.ID, t.Round))
		}
	} else if p := t.Placement; p != nil {
		view.Placement = viewPlacement(*p)
	}
	if r := t.QueueReason; r != nil {
		view.QueueReason = &queueReason{Kind: r.Kind, MaxNodeAllocatable: r.MaxNodeAllocatable}
		if r.MaxNodeAllocatable != nil || r.Kind == domain.InsufficientTotal || r.Kind == domain.Fragmented {
			view.QueueReason.TotalFree = &r.TotalFree
		}
		if r.Kind == domain.Fragmented {
			view.QueueReason.MaxNodeFree = &r.MaxNodeFree
		}
	}
	return view
}

func viewPlacement(p domain.Placement) *placement {
	return &placement{NodeName: p.NodeName, Slots: p.SlotNumbers}
}

func invalidArgument(field *string, reason string) apiError {
	return apiError{
		Code: "INVALID_ARGUMENT", Message: reason,
		Details: struct {
			Field  *string `json:"field"`
			Reason string  `json:"reason"`
		}{field, reason},
	}
}

func writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	switch e := err.(type) {
	case *service.InvalidRequestError:
		field := e.Field
		if field == "requestedGPUs" {
			field = "requestedGpus"
		}
		writeJSON(w, http.StatusBadRequest, invalidArgument(&field, e.Reason))
	case *service.LimitExceededError:
		writeJSON(w, http.StatusBadRequest, apiError{
			Code: "GPU_REQUEST_EXCEEDS_LIMIT", Message: "申请 GPU 数超出上限",
			Details: struct {
				Limit int `json:"limit"`
			}{e.Limit},
		})
	case *service.TaskNotFoundError:
		writeJSON(w, http.StatusNotFound, apiError{Code: "TASK_NOT_FOUND", Message: e.Error()})
	case *service.CompleteNotSupportedError:
		writeJSON(w, http.StatusConflict, apiError{Code: "COMPLETE_NOT_SUPPORTED", Message: e.Error()})
	case *service.StateConflictError:
		writeJSON(w, http.StatusConflict, apiError{
			Code: "STATE_CONFLICT", Message: e.Error(),
			Details: struct {
				TaskID    string                `json:"taskId"`
				Status    domain.TaskStatus     `json:"status"`
				Operation service.TaskOperation `json:"operation"`
			}{e.ID, e.Status, e.Operation},
		})
	case *service.InternalError:
		recordError(r, errors.Unwrap(e))
		writeError(w, http.StatusInternalServerError)
	default:
		recordError(r, err)
		writeError(w, http.StatusInternalServerError)
	}
}

func (h *handler) submitTask(w http.ResponseWriter, r *http.Request) {
	// Decode exact keys: encoding/json matches struct fields case-insensitively.
	decoder := json.NewDecoder(r.Body)
	var fields map[string]json.RawMessage
	if err := decoder.Decode(&fields); err != nil || fields == nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeJSON(w, http.StatusBadRequest, invalidArgument(nil, "请求体必须是一个 JSON 对象"))
		return
	}
	// Report the lexicographically first unknown key, independent of map order.
	var unknown *string
	for field := range fields {
		if field == "name" || field == "requestedGpus" {
			continue
		}
		if unknown == nil || field < *unknown {
			unknown = &field
		}
	}
	if unknown != nil {
		writeJSON(w, http.StatusBadRequest, invalidArgument(unknown, "请求包含未定义的字段"))
		return
	}
	var name *string
	if err := json.Unmarshal(fields["name"], &name); err != nil || name == nil {
		writeJSON(w, http.StatusBadRequest, invalidArgument(new("name"), "任务名称必填且必须是字符串"))
		return
	}
	var gpus *int64
	if err := json.Unmarshal(fields["requestedGpus"], &gpus); err != nil || gpus == nil {
		writeJSON(w, http.StatusBadRequest, invalidArgument(new("requestedGpus"), "申请 GPU 数必填且必须是整数"))
		return
	}
	task, err := h.tasks.Submit(r.Context(), *name, *gpus)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, h.viewTask(task, task.SubmittedAt))
}

func (h *handler) changeTask(change func(context.Context, string) (service.TaskChange, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		result, err := change(r.Context(), r.PathValue("id"))
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		status := http.StatusOK
		if result.Task.Status == domain.Canceling {
			status = http.StatusAccepted
		}
		// Only queued tasks need an observation time. WaitSeconds uses the
		// stored admission or end time for every successful change response.
		writeJSON(w, status, struct {
			Changed bool     `json:"changed"`
			Task    taskView `json:"task"`
		}{result.Changed, h.viewTask(result.Task, time.Time{})})
	}
}

type eventView struct {
	Kind       domain.EventKind `json:"kind"`
	OccurredAt time.Time        `json:"occurredAt"`
	Details    any              `json:"details"`
}

func eventResources(d domain.EventDetails) any {
	if d.Round > 0 {
		return struct {
			Round int64 `json:"round"`
			GPUs  int   `json:"gpus"`
		}{d.Round, d.GPUs}
	}
	if len(d.SlotNumbers) > 0 {
		return placement{NodeName: d.NodeName, Slots: d.SlotNumbers}
	}
	return nil // Canceled while queued.
}

func viewEvent(e domain.TaskEvent) (eventView, error) {
	view := eventView{Kind: e.Kind, OccurredAt: e.OccurredAt}
	d := e.Details
	switch e.Kind {
	case domain.Submitted:
		view.Details = struct {
			Name          string `json:"name"`
			RequestedGPUs int64  `json:"requestedGpus"`
		}{d.Name, d.RequestedGPUs}
	case domain.Admitted:
		view.Details = eventResources(d)
	case domain.JobCreated:
		view.Details = struct {
			JobUID string `json:"jobUid"`
		}{d.JobUID}
	case domain.PodStarted:
		view.Details = struct {
			NodeName string `json:"nodeName"`
		}{d.NodeName}
	case domain.CancelRequested:
		view.Details = struct{}{}
	case domain.TaskCompleted, domain.TaskCanceled, domain.TaskFailed:
		var reason *string
		if e.Kind == domain.TaskFailed {
			reason = &d.FailureReason
		}
		view.Details = struct {
			Released any     `json:"released"`
			Reason   *string `json:"reason,omitempty"`
		}{eventResources(d), reason}
	default:
		return eventView{}, fmt.Errorf("unknown task event kind %q", e.Kind)
	}
	return view, nil
}

func (h *handler) getTask(w http.ResponseWriter, r *http.Request) {
	detail, err := h.tasks.TaskDetail(r.Context(), r.PathValue("id"))
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	events := make([]eventView, len(detail.Events))
	for i, event := range detail.Events {
		if events[i], err = viewEvent(event); err != nil {
			recordError(r, err)
			writeError(w, http.StatusInternalServerError)
			return
		}
	}
	writeJSON(w, http.StatusOK, struct {
		taskView
		Events []eventView `json:"events"`
	}{h.viewTask(detail.Task, detail.ObservedAt), events})
}

func (h *handler) listTasks(w http.ResponseWriter, r *http.Request) {
	query, invalid := parseTaskQuery(r.URL.RawQuery)
	if invalid != nil {
		writeJSON(w, http.StatusBadRequest, invalid)
		return
	}
	page, err := h.tasks.TaskPage(r.Context(), query)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	items := make([]taskView, len(page.Items))
	for i, task := range page.Items {
		items[i] = h.viewTask(task, page.ObservedAt)
	}
	writeJSON(w, http.StatusOK, struct {
		Items        []taskView                `json:"items"`
		Total        int                       `json:"total"`
		Page         int64                     `json:"page"`
		PageSize     int                       `json:"pageSize"`
		StatusCounts map[domain.TaskStatus]int `json:"statusCounts"`
	}{items, page.Total, page.Number, page.PageSize, page.StatusCounts})
}
