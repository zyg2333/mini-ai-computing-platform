package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
)

type taskDetail struct {
	taskView
	Events []taskEvent
}

type taskEvent struct {
	Kind, OccurredAt string
	Details          json.RawMessage
}

func getTaskDetail(t *testing.T, h http.Handler, id string) taskDetail {
	t.Helper()
	var detail taskDetail
	req := httptest.NewRequest("GET", "/api/tasks/"+id, nil)
	if status := serveContractJSON(t, h, req, &detail); status != 200 {
		t.Fatalf("GET %s returned %d, want 200", req.URL.Path, status)
	}
	return detail
}

func TestTaskDetailRecordsSlotsHeldUntilTheTaskEnds(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	at := "2026-01-01T10:00:00Z"
	a, _, _ := submitABC(t, h)
	completed := changeTask(t, h, a.ID, "complete", true)
	// C now runs on node-a slot 0, so D cannot fit and is canceled from the queue.
	d := submitTask(t, h, "D", 4)
	canceled := changeTask(t, h, d.ID, "cancel", true)
	for _, tc := range []struct {
		task   taskView
		events []taskEvent
	}{
		{completed, []taskEvent{
			{"SUBMITTED", at, json.RawMessage(`{"name":"A","requestedGpus":4}`)},
			{"ADMITTED", at, json.RawMessage(`{"nodeName":"node-a","slots":[0,1,2,3]}`)},
			{"COMPLETED", at, json.RawMessage(`{"released":{"nodeName":"node-a","slots":[0,1,2,3]}}`)},
		}},
		{canceled, []taskEvent{
			{"SUBMITTED", at, json.RawMessage(`{"name":"D","requestedGpus":4}`)},
			{"CANCELED", at, json.RawMessage(`{"released":null}`)},
		}},
	} {
		got := getTaskDetail(t, h, tc.task.ID)
		if !reflect.DeepEqual(got.taskView, tc.task) {
			t.Errorf("detail of %s = %+v, want %+v", tc.task.Name, got.taskView, tc.task)
		}
		if !reflect.DeepEqual(compactEvents(t, got.Events), tc.events) {
			t.Errorf("events of %s = %s, want %s", tc.task.Name, got.Events, tc.events)
		}
	}
	if canceled.AdmittedAt != nil {
		t.Errorf("D canceled from queue has admittedAt %s", *canceled.AdmittedAt)
	}
}

// compactEvents normalizes the whitespace in each event's details.
func compactEvents(t *testing.T, events []taskEvent) []taskEvent {
	t.Helper()
	out := make([]taskEvent, len(events))
	for i, event := range events {
		var details any
		if err := json.Unmarshal(event.Details, &details); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(details)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = taskEvent{event.Kind, event.OccurredAt, raw}
	}
	return out
}

func TestTaskDetailExplainsQueueAsTheListDoes(t *testing.T) {
	h := newTestPlatform(t, "--queue-policy=strict-fifo").handler(httpapi.Options{})
	submitTask(t, h, "A", 4)
	submitTask(t, h, "B", 1)
	d := submitTask(t, h, "D", 2)
	e := submitTask(t, h, "E", 1)
	for _, task := range []taskView{d, e} {
		listed := listTasks(t, h).Items
		i := slices.IndexFunc(listed, func(v taskView) bool { return v.ID == task.ID })
		if i < 0 {
			t.Fatalf("%s missing from list %+v", task.Name, listed)
		}
		if got := getTaskDetail(t, h, task.ID); !reflect.DeepEqual(got.taskView, listed[i]) {
			t.Errorf("detail of %s = %+v, list has %+v", task.Name, got.taskView, listed[i])
		}
	}
	if got := getTaskDetail(t, h, e.ID).QueueReason; got == nil || got.Kind != "BLOCKED_BY_HEAD" {
		t.Errorf("E queue reason = %+v, want BLOCKED_BY_HEAD", got)
	}
	page := listTasksWith(t, h, "status=QUEUED&sort=requestedGpus&order=asc&pageSize=1")
	if page.Page != 1 || page.Total != 2 || !reflect.DeepEqual(page.Items, []taskView{getTaskDetail(t, h, e.ID).taskView}) {
		t.Errorf("expected only E with the same reason as in its detail, got %+v", page)
	}
}
