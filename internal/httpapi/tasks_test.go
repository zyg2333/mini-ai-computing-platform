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
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

type taskView struct {
	ID, Name, Status    string
	RequestedGPUs       int
	SubmittedAt         string
	AdmittedAt, EndedAt *string
	Placement           *placement
	Execution           map[string]any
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

func submitSingleGPUTasks(t *testing.T, h http.Handler, count int) []taskView {
	t.Helper()
	tasks := make([]taskView, count)
	for i := range tasks {
		tasks[i] = submitTask(t, h, fmt.Sprintf("T%d", i+1), 1)
	}
	return tasks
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
	Items           []taskView
	Total, PageSize int
	Page            int64
	StatusCounts    map[string]int
}

func listTasks(t *testing.T, h http.Handler) taskList {
	t.Helper()
	return listTasksWith(t, h, "")
}

func listTasksWith(t *testing.T, h http.Handler, query string) taskList {
	t.Helper()
	var page taskList
	req := httptest.NewRequest("GET", "/api/tasks", nil)
	req.URL.RawQuery = query
	if got := serveContractJSON(t, h, req, &page); got != 200 {
		t.Fatalf("GET %s returned %d, want 200", req.URL, got)
	}
	return page
}

func TestDefaultTaskPageCountsAllStatusesAndReturnsNewestTwenty(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	empty := listTasks(t, h)
	if empty.Items == nil || len(empty.Items) != 0 || empty.Total != 0 ||
		!reflect.DeepEqual(empty.StatusCounts, map[string]int{"QUEUED": 0, "RUNNING": 0, "COMPLETED": 0, "CANCELED": 0, "CANCELING": 0, "FAILED": 0}) {
		t.Fatalf("empty page = %+v", empty)
	}
	// All timestamps tie. Only submission order determines the first page.
	submissions := submitSingleGPUTasks(t, h, 25)
	page := listTasks(t, h)
	if page.Page != 1 || page.PageSize != 20 || len(page.Items) != 20 || page.Total != 25 ||
		!reflect.DeepEqual(page.StatusCounts, map[string]int{"QUEUED": 19, "RUNNING": 6, "COMPLETED": 0, "CANCELED": 0, "CANCELING": 0, "FAILED": 0}) {
		t.Fatalf("default page = %+v", page)
	}
	for i, task := range page.Items {
		if want := submissions[24-i]; !reflect.DeepEqual(task, want) {
			t.Errorf("item %d = %+v, want %+v", i, task, want)
		}
	}
	second := listTasksWith(t, h, "page=2")
	if second.Page != 2 || second.PageSize != 20 || second.Total != 25 || len(second.Items) != 5 ||
		second.Items[0].Name != "T5" || second.Items[4].Name != "T1" {
		t.Fatalf("second page = %+v", second)
	}
	for _, number := range []int64{3, 1<<60 + 1} {
		last := listTasksWith(t, h, fmt.Sprintf("page=%d", number))
		if last.Page != number || last.Total != 25 || last.Items == nil || len(last.Items) != 0 {
			t.Errorf("past last page = %+v", last)
		}
	}
}

func TestTaskListFiltersBeforePagingButCountsAllStatuses(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	tasks := submitSingleGPUTasks(t, h, 25)
	first := changeTask(t, h, tasks[0].ID, "complete", true)
	changeTask(t, h, tasks[24].ID, "cancel", true)
	all := listTasks(t, h)
	active := listTasksWith(t, h, "status=QUEUED&status=RUNNING")
	second := listTasksWith(t, h, "status=QUEUED&status=RUNNING&page=2")
	completed := listTasksWith(t, h, "status=COMPLETED")
	queued := listTasksWith(t, h, "status=QUEUED&status=QUEUED&pageSize=100")
	want := map[string]int{"QUEUED": 17, "RUNNING": 6, "COMPLETED": 1, "CANCELED": 1, "CANCELING": 0, "FAILED": 0}
	for _, page := range []taskList{all, active, second, completed, queued} {
		if !reflect.DeepEqual(page.StatusCounts, want) {
			t.Errorf("statusCounts = %v, want %v", page.StatusCounts, want)
		}
	}
	if all.Total != 25 || active.Total != 23 || second.Total != 23 || len(active.Items) != 20 || len(second.Items) != 3 {
		t.Fatalf("unexpected totals or page sizes: all %d, active %d/%d, second %d/%d",
			all.Total, len(active.Items), active.Total, len(second.Items), second.Total)
	}
	for i, task := range append(active.Items, second.Items...) {
		if task.ID != tasks[23-i].ID || (task.Status != "QUEUED" && task.Status != "RUNNING") {
			t.Errorf("unexpected active item %d: %+v", i, task)
		}
	}
	if completed.Total != 1 || !reflect.DeepEqual(completed.Items, []taskView{first}) {
		t.Errorf("completed = %+v", completed)
	}
	if queued.Total != 17 || len(queued.Items) != 17 || queued.PageSize != 100 {
		t.Errorf("duplicate status filter = %+v", queued)
	}
}

func TestTaskListBreaksTiesBySubmissionSequence(t *testing.T) {
	p := testPlatformWith(t, nil, servicetest.WithTaskIDs(3, 2, 1))
	h := p.handler(httpapi.Options{})
	x := submitTask(t, h, "X", 1)
	y := submitTask(t, h, "Y", 1)
	z := submitTask(t, h, "Z", 2)
	if x.SubmittedAt != y.SubmittedAt || x.ID <= y.ID {
		t.Fatal("expected equal timestamps and Y's ID to precede X's")
	}
	for _, tc := range []struct {
		query string
		want  []taskView
	}{
		{"sort=submitted&order=asc", []taskView{x, y, z}},
		{"sort=requestedGpus", []taskView{z, x, y}},
		{"sort=requestedGpus&order=asc", []taskView{x, y, z}},
		{"sort=requestedGpus&pageSize=1&page=2", []taskView{x}},
	} {
		if got := listTasksWith(t, h, tc.query).Items; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s returned %+v, want %+v", tc.query, got, tc.want)
		}
	}
}

func TestSimAcceptsKubernetesStatusFilters(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	submitTask(t, h, "active", 1)
	for _, query := range []string{"status=CANCELING", "status=FAILED", "status=CANCELING&status=FAILED"} {
		if page := listTasksWith(t, h, query); page.Total != 0 || len(page.Items) != 0 || page.StatusCounts["RUNNING"] != 1 {
			t.Errorf("%s returned %+v", query, page)
		}
	}
}

func TestTaskListRejectsInvalidQueryParameters(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	for _, query := range []string{
		"pageSize=0", "pageSize=101", "pageSize=1.5", "page=0", "page=-1", "page=",
		"page=1&page=2", "page=9223372036854775808", "sort=name", "order=up",
		"status=UNKNOWN", "status=QUEUED&status=UNKNOWN", "status=", "unknown=1", "sort=%zz",
	} {
		t.Run(query, func(t *testing.T) {
			field, _, _ := strings.Cut(query, "=")
			var got struct {
				Code    string
				Details struct{ Field, Reason string }
			}
			req := httptest.NewRequest("GET", "/api/tasks?"+query, nil)
			status := serveContractJSON(t, h, req, &got)
			if status != 400 || got.Code != "INVALID_ARGUMENT" || got.Details.Field != field || got.Details.Reason == "" {
				t.Errorf("got %d %+v, want 400 INVALID_ARGUMENT for %s", status, got, field)
			}
		})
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

func assertOverLimit(t *testing.T, h http.Handler, body string, wantLimit int) {
	t.Helper()
	var got struct {
		Code    string
		Details struct{ Limit int }
	}
	postTask(t, h, body, 400, &got)
	if got.Code != "GPU_REQUEST_EXCEEDS_LIMIT" || got.Details.Limit != wantLimit {
		t.Errorf("POST /api/tasks %s returned %+v, want GPU_REQUEST_EXCEEDS_LIMIT with limit %d", body, got, wantLimit)
	}
}

func TestSubmissionAboveLimitReportsCapacityAndLeavesStateUnchanged(t *testing.T) {
	for _, gpus := range []string{"5", "2147483648", "9223372036854775807"} {
		t.Run(gpus, func(t *testing.T) {
			h := newTestPlatform(t).handler(httpapi.Options{})
			submitTask(t, h, "existing", 1)
			before := observe(t, h)
			assertOverLimit(t, h, `{"name":"X","requestedGpus":`+gpus+`}`, 4)
			assertUnchanged(t, h, before)
		})
	}
}

func TestWaitSecondsUsesOneClockReadingPerRequest(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	p := testPlatformWith(t, nil, withTickingClock(&now))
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

func TestWaitSortUsesOneObservationForQueuedAndCanceledTasks(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	p := testPlatformWith(t, nil, withTickingClock(&now))
	h := p.handler(httpapi.Options{})
	a, b, c := submitABC(t, h) // startup at 0, submissions at 1, 2, 3
	c.WaitSeconds = 1
	if got := listTasksWith(t, h, "sort=waitSeconds&order=desc").Items; !reflect.DeepEqual(got, []taskView{c, a, b}) {
		t.Fatalf("waiting at second 4 = %+v, want C (1s), A (0s), B (0s)", got)
	}
	d := submitTask(t, h, "D", 1)
	d = changeTask(t, h, d.ID, "cancel", true)
	c.WaitSeconds = 4
	if got := listTasksWith(t, h, "sort=waitSeconds&order=asc").Items; !reflect.DeepEqual(got, []taskView{a, b, d, c}) {
		t.Fatalf("waiting at second 7 = %+v, want A, B, D (1s), C (4s)", got)
	}
	now = now.Add(-time.Minute)
	c.WaitSeconds = 0
	if got := listTasksWith(t, h, "sort=waitSeconds").Items; !reflect.DeepEqual(got, []taskView{d, a, b, c}) {
		t.Fatalf("after clock rollback = %+v, want D (1s), A, B, C (0s)", got)
	}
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
	sorted := listTasksWith(t, h, "sort=waitSeconds&order=desc").Items
	if len(sorted) != 3 || sorted[0].Name != "A" || sorted[1].Name != "B" || sorted[2].Name != "C" ||
		sorted[0].WaitSeconds != 0 || sorted[1].WaitSeconds != 0 || sorted[2].WaitSeconds != 0 {
		t.Errorf("expected A, B, C tied at 0 seconds, got %+v", sorted)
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
