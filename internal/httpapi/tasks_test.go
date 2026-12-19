package httpapi_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
)

type taskView struct {
	ID, Name, Status    string
	RequestedGPUs       int
	SubmittedAt         string
	AdmittedAt, EndedAt *string
	Placement           *placement
	QueueReason         *queueReason
	WaitSeconds         int
}

type placement struct {
	NodeName string
	Slots    []int
}

type queueReason struct {
	Kind                   string
	TotalFree, MaxNodeFree *int
}

func postTask(t *testing.T, h http.Handler, body string, want int, out any) {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if got := serveContractJSON(t, h, req, out); got != want {
		t.Fatalf("POST /api/tasks %s returned %d, want %d: %+v", body, got, want, out)
	}
}

func submitTask(t *testing.T, h http.Handler, name string, gpus int) taskView {
	t.Helper()
	var task taskView
	postTask(t, h, fmt.Sprintf(`{"name":%q,"requestedGpus":%d}`, name, gpus), 201, &task)
	return task
}

func TestSubmitPlacesTasksThenExplainsQueue(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	at := "2026-01-01T10:00:00Z"
	zero := 0
	want := []taskView{
		{ID: "00000000-0000-4000-8000-000000000001", Name: "A", RequestedGPUs: 4, Status: "RUNNING", SubmittedAt: at, AdmittedAt: &at, Placement: &placement{"node-a", []int{0, 1, 2, 3}}},
		{ID: "00000000-0000-4000-8000-000000000002", Name: "B", RequestedGPUs: 2, Status: "RUNNING", SubmittedAt: at, AdmittedAt: &at, Placement: &placement{"node-b", []int{0, 1}}},
		{ID: "00000000-0000-4000-8000-000000000003", Name: "C", RequestedGPUs: 1, Status: "QUEUED", SubmittedAt: at, QueueReason: &queueReason{"INSUFFICIENT_TOTAL", &zero, nil}},
	}
	for _, task := range want {
		got := submitTask(t, h, " "+task.Name+" ", task.RequestedGPUs)
		if !reflect.DeepEqual(got, task) {
			t.Errorf("submitted %s = %+v, want %+v", task.Name, got, task)
		}
	}
}

type taskList struct {
	Items                 []taskView
	Total, Page, PageSize int
	StatusCounts          map[string]int
}

func listTasks(t *testing.T, h http.Handler) taskList {
	t.Helper()
	var page taskList
	req := httptest.NewRequest("GET", "/api/tasks", nil)
	if got := serveContractJSON(t, h, req, &page); got != 200 {
		t.Fatalf("GET /api/tasks returned %d, want 200", got)
	}
	return page
}

func TestDefaultTaskPageCountsAllStatusesAndReturnsNewestTwenty(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	empty := listTasks(t, h)
	if empty.Items == nil || len(empty.Items) != 0 || empty.Total != 0 ||
		!reflect.DeepEqual(empty.StatusCounts, map[string]int{"QUEUED": 0, "RUNNING": 0, "COMPLETED": 0, "CANCELED": 0}) {
		t.Fatalf("empty page = %+v", empty)
	}
	// All timestamps tie. Only submission order determines the first page.
	var submissions []taskView
	for i := 1; i <= 25; i++ {
		submissions = append(submissions, submitTask(t, h, fmt.Sprintf("T%d", i), 1))
	}
	page := listTasks(t, h)
	if page.Page != 1 || page.PageSize != 20 || len(page.Items) != 20 || page.Total != 25 ||
		!reflect.DeepEqual(page.StatusCounts, map[string]int{"QUEUED": 19, "RUNNING": 6, "COMPLETED": 0, "CANCELED": 0}) {
		t.Fatalf("default page = %+v", page)
	}
	for i, task := range page.Items {
		if want := submissions[24-i]; !reflect.DeepEqual(task, want) {
			t.Errorf("item %d = %+v, want %+v", i, task, want)
		}
	}
}

// platformState is everything a rejected request must leave unchanged.
type platformState struct {
	tasks   taskList
	cluster cluster
	details []taskDetail
}

func observe(t *testing.T, h http.Handler) platformState {
	t.Helper()
	state := platformState{tasks: listTasks(t, h), cluster: getCluster(t, h)}
	for _, task := range state.tasks.Items {
		state.details = append(state.details, getTaskDetail(t, h, task.ID))
	}
	return state
}

func assertUnchanged(t *testing.T, h http.Handler, before platformState) {
	t.Helper()
	if after := observe(t, h); !reflect.DeepEqual(before, after) {
		t.Errorf("state changed after rejection:\nbefore %+v\nafter  %+v", before, after)
	}
}

func TestRejectedSubmissionsIdentifyInvalidFieldsAndLeaveStateUnchanged(t *testing.T) {
	for _, tc := range []struct {
		body  string
		field any
	}{
		{`{"name":"X","requestedGpus":0}`, "requestedGpus"},
		{`{"name":"X","requestedGpus":-1}`, "requestedGpus"},
		{`{"name":"!","requestedGpus":1}`, "name"},
		{`{"name":"X","requestedGpus":1,"runSeconds":60}`, "runSeconds"},
		{`{"name":"X","requestedGpus":1,"runSeconds":1,"priority":2}`, "priority"},
		{`{"priority":2,"runSeconds":1,"name":"X","requestedGpus":1}`, "priority"},
		{`{"name":"X","requestedGPUs":1}`, "requestedGPUs"},
		{`{"name":"X","requestedGpus":"4"}`, "requestedGpus"},
		{`{"name":"X","requestedGpus":4.5}`, "requestedGpus"},
		{`{"name":"X","requestedGpus":9223372036854775808}`, "requestedGpus"},
		{`{"name":"X","requestedGpus":null}`, "requestedGpus"},
		{`{"name":42,"requestedGpus":1}`, "name"},
		{`{"name":null,"requestedGpus":1}`, "name"},
		{`{"name":"X"}`, "requestedGpus"},
		{`{"requestedGpus":1}`, "name"},
		{`{"name":`, nil},
		{`{"name":"X","requestedGpus":1} {}`, nil},
		{`[]`, nil},
		{`null`, nil},
	} {
		t.Run(tc.body, func(t *testing.T) {
			h := newTestPlatform(t).handler(httpapi.Options{})
			submitTask(t, h, "existing", 1)
			before := observe(t, h)
			var got struct {
				Code, Message string
				Details       struct {
					Field  any
					Reason string
				}
			}
			postTask(t, h, tc.body, 400, &got)
			if got.Code != "INVALID_ARGUMENT" || got.Details.Field != tc.field || got.Details.Reason == "" {
				t.Errorf("invalid argument = %+v, want field %v and reason", got, tc.field)
			}
			assertUnchanged(t, h, before)
		})
	}
}

func TestSubmissionAboveLimitReportsCapacityAndLeavesStateUnchanged(t *testing.T) {
	for _, gpus := range []string{"5", "2147483648", "9223372036854775807"} {
		t.Run(gpus, func(t *testing.T) {
			h := newTestPlatform(t).handler(httpapi.Options{})
			submitTask(t, h, "existing", 1)
			before := observe(t, h)
			var got struct {
				Code    string
				Details struct{ Limit int }
			}
			postTask(t, h, `{"name":"X","requestedGpus":`+gpus+`}`, 400, &got)
			if got.Code != "GPU_REQUEST_EXCEEDS_LIMIT" || got.Details.Limit != 4 {
				t.Errorf("over limit response = %+v", got)
			}
			assertUnchanged(t, h, before)
		})
	}
}

func TestWaitSecondsUsesOneClockReadingPerRequest(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	p := testPlatformWith(t, nil, service.WithClock(func() time.Time {
		at := now
		now = now.Add(time.Second)
		return at
	}))
	h := p.handler(httpapi.Options{})
	// Startup uses second 0, then A, B, C use seconds 1, 2, 3.
	submitTask(t, h, "A", 4)
	submitTask(t, h, "B", 2)
	c := submitTask(t, h, "C", 1)
	if c.SubmittedAt != "2026-01-01T10:00:03Z" || c.WaitSeconds != 0 {
		t.Fatalf("submitted C = %+v", c)
	}
	assertWait := func(want ...int) {
		t.Helper()
		var got []int
		for _, task := range listTasks(t, h).Items {
			got = append(got, task.WaitSeconds)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("wait seconds (newest first) = %v, want %v", got, want)
		}
	}
	assertWait(1, 0, 0) // second 4
	submitTask(t, h, "D", 1)
	assertWait(1, 3, 0, 0) // D and C both observed at second 6
	changeTask(t, h, c.ID, "cancel", true)
	assertWait(3, 4, 0, 0) // C stopped waiting at second 7
	assertWait(4, 4, 0, 0)
	now = now.Add(-time.Minute)
	assertWait(0, 4, 0, 0) // rollback cannot produce negative waits
}

func TestWaitSecondsAcrossSecondBoundary(t *testing.T) {
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	now := base
	p := testPlatformWith(t, nil, service.WithClock(func() time.Time { return now }))
	h := p.handler(httpapi.Options{})
	a := submitTask(t, h, "A", 4)
	submitTask(t, h, "B", 2)
	now = base.Add(900 * time.Millisecond)
	submitTask(t, h, "C", 1)
	now = base.Add(1100 * time.Millisecond)
	changeTask(t, h, a.ID, "complete", true)
	items := listTasks(t, h).Items
	if len(items) != 3 {
		t.Fatalf("tasks = %+v", items)
	}
	c := items[0]
	if c.Name != "C" || c.SubmittedAt != "2026-01-01T10:00:00.9Z" || c.AdmittedAt == nil || *c.AdmittedAt != "2026-01-01T10:00:01.1Z" {
		t.Fatalf("expected C to wait from 10:00:00.9 to 10:00:01.1, got %+v", c)
	}
	for _, task := range items {
		if task.WaitSeconds != 0 {
			t.Errorf("%s waited %d seconds, want 0", task.Name, task.WaitSeconds)
		}
	}
}

func TestTaskInternalErrorsOnlyDiscloseCauseInLog(t *testing.T) {
	var logs bytes.Buffer
	p := testPlatformWith(t, nil, service.WithIDGenerator(func() (string, error) {
		return "", errors.New("private ID generation failure")
	}))
	h := p.handler(httpapi.Options{Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	check := func(body json.RawMessage, cause string) {
		t.Helper()
		var apiErr struct{ Code string }
		if err := json.Unmarshal(body, &apiErr); err != nil || apiErr.Code != "INTERNAL" || strings.Contains(string(body), cause) || !strings.Contains(logs.String(), cause) {
			t.Fatalf("expected INTERNAL and cause only in log, response %s, log %s", body, &logs)
		}
	}
	var body json.RawMessage
	postTask(t, h, `{"name":"X","requestedGpus":1}`, 500, &body)
	check(body, "private ID generation failure")
	if err := p.db.Close(); err != nil {
		t.Fatal(err)
	}
	if status := serveContractJSON(t, h, httptest.NewRequest("GET", "/api/tasks", nil), &body); status != 500 {
		t.Fatalf("GET /api/tasks returned %d, want 500", status)
	}
	check(body, "database is closed")
}
