package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
)

func submitABC(t *testing.T, h http.Handler) (a, b, c taskView) {
	t.Helper()
	a = submitTask(t, h, "A", 4)
	b = submitTask(t, h, "B", 2)
	c = submitTask(t, h, "C", 1)
	return
}

func changeTask(t *testing.T, h http.Handler, id, operation string, changed bool) taskView {
	t.Helper()
	return expectChange(t, h, id, operation, 200, changed)
}

func expectChange(t *testing.T, h http.Handler, id, operation string, want int, changed bool) taskView {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/tasks/"+id+"/"+operation, nil)
	var result struct {
		Changed bool
		Task    taskView
	}
	if status := serveContractJSON(t, h, req, &result); status != want || result.Changed != changed || result.Task.ID != id {
		t.Fatalf("%s returned %d %+v, want %d changed=%v", req.URL.Path, status, result, want, changed)
	}
	return result.Task
}

func TestCompleteAdmitsQueuedTaskOnReleasedSlot(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	a, b, c := submitABC(t, h)
	completed := changeTask(t, h, a.ID, "complete", true)
	if completed.Status != "COMPLETED" || completed.EndedAt == nil || completed.Placement != nil {
		t.Fatalf("completed A = %+v", completed)
	}
	c.Status, c.AdmittedAt, c.QueueReason = "RUNNING", completed.EndedAt, nil
	c.Placement = &placement{"node-a", []int{0}}
	if got := listTasks(t, h).Items; !reflect.DeepEqual(got, []taskView{c, b, completed}) {
		t.Errorf("tasks after completing A = %+v", got)
	}
	if free := getCluster(t, h).TotalFree; free != 3 {
		t.Errorf("after completing A totalFree = %d, want 3", free)
	}
}

func TestRepeatCompleteAndCancelReleaseSlotsOnlyOnce(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	a, b, c := submitABC(t, h)
	completed := changeTask(t, h, a.ID, "complete", true)
	check := func(free int) {
		t.Helper()
		state := observe(t, h)
		items := state.tasks.Items
		if state.cluster.TotalFree != free || len(items) != 3 || !reflect.DeepEqual(items[1], b) {
			t.Fatalf("want totalFree=%d and B unchanged, got %+v", free, state)
		}
	}
	check(3)
	if again := changeTask(t, h, a.ID, "complete", false); !reflect.DeepEqual(again, completed) {
		t.Errorf("repeat complete = %+v, want %+v", again, completed)
	}
	check(3)
	canceled := changeTask(t, h, c.ID, "cancel", true)
	if canceled.Status != "CANCELED" || canceled.EndedAt == nil || canceled.Placement != nil {
		t.Fatalf("canceled C = %+v", canceled)
	}
	check(4)
	if again := changeTask(t, h, c.ID, "cancel", false); !reflect.DeepEqual(again, canceled) {
		t.Errorf("repeat cancel = %+v, want %+v", again, canceled)
	}
	check(4)
}

func TestUnknownAndNonCanonicalTaskIDsLeaveStateUnchanged(t *testing.T) {
	ids := []string{
		"9d58a71a-76d6-49c9-8144-74a9054e33b6",
		"00000000-0000-4000-8000-000000000002",
		"00000000-0000-4000-8000-000000000003",
	}
	p := testPlatformWith(t, nil, service.WithIDGenerator(func() (string, error) {
		id := ids[0]
		ids = ids[1:]
		return id, nil
	}))
	h := p.handler(httpapi.Options{})
	a, _, _ := submitABC(t, h)
	getTaskDetail(t, h, a.ID)
	before := observe(t, h)
	for _, id := range []string{
		"00000000-0000-4000-8000-000000000004",
		strings.ToUpper(a.ID),
		strings.ReplaceAll(a.ID, "-", ""),
	} {
		for _, req := range []*http.Request{
			httptest.NewRequest("POST", "/api/tasks/"+id+"/complete", nil),
			httptest.NewRequest("POST", "/api/tasks/"+id+"/cancel", nil),
			httptest.NewRequest("GET", "/api/tasks/"+id, nil),
		} {
			var got struct{ Code string }
			if status := serveContractJSON(t, h, req, &got); status != 404 || got.Code != "TASK_NOT_FOUND" {
				t.Errorf("%s returned %d %+v, want 404 TASK_NOT_FOUND", req.URL.Path, status, got)
			}
			assertUnchanged(t, h, before)
		}
	}
}

func TestTaskStateConflictReportsCurrentStatusAndLeavesStateUnchanged(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	a, _, c := submitABC(t, h)
	check := func(id, op, status string) {
		t.Helper()
		before := observe(t, h)
		req := httptest.NewRequest("POST", "/api/tasks/"+id+"/"+op, nil)
		type details struct{ TaskID, Status, Operation string }
		var got struct {
			Code, Message string
			Details       details
		}
		if code := serveContractJSON(t, h, req, &got); code != 409 || got.Code != "STATE_CONFLICT" ||
			got.Details != (details{id, status, op}) || !strings.Contains(got.Message, status) {
			t.Errorf("%s returned %d %+v, want 409 STATE_CONFLICT with status %s", req.URL.Path, code, got, status)
		}
		assertUnchanged(t, h, before)
	}
	check(c.ID, "complete", "QUEUED")
	changeTask(t, h, a.ID, "complete", true)
	check(a.ID, "cancel", "COMPLETED")
}

func TestCompletionsLeaveFreeGPUsFragmentedAcrossNodes(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	t1 := submitTask(t, h, "T1", 2)
	t2 := submitTask(t, h, "T2", 2)
	submitTask(t, h, "T3", 2)
	changeTask(t, h, t1.ID, "complete", true)
	changeTask(t, h, t2.ID, "complete", true)
	x := submitTask(t, h, "X", 4)
	want := &queueReason{"FRAGMENTED", new(4), new(2)}
	if x.Status != "QUEUED" || !reflect.DeepEqual(x.QueueReason, want) {
		t.Errorf("X = %s %+v, want QUEUED with 4 free, at most 2 on one node", x.Status, x.QueueReason)
	}
}

func TestTaskChangesKeepWaitSecondsAtAdmissionOrEnd(t *testing.T) {
	for _, tc := range []struct{ from, operation, status string }{
		{"QUEUED", "cancel", "CANCELED"},
		{"RUNNING", "cancel", "CANCELED"},
		{"RUNNING", "complete", "COMPLETED"},
	} {
		t.Run(tc.operation+" from "+tc.from, func(t *testing.T) {
			now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
			p := testPlatformWith(t, nil, withTickingClock(&now))
			h := p.handler(httpapi.Options{})
			a, _, c := submitABC(t, h)
			if c.Status != "QUEUED" || c.SubmittedAt != "2026-01-01T10:00:03Z" {
				t.Fatalf("submitted C = %+v", c)
			}
			// C stops waiting at second 4. If admitted, it runs for one more second.
			c.Status, c.QueueReason, c.WaitSeconds = tc.status, nil, 1
			c.EndedAt = new("2026-01-01T10:00:04Z")
			if tc.from == "RUNNING" {
				changeTask(t, h, a.ID, "complete", true)
				c.AdmittedAt, c.EndedAt = c.EndedAt, new("2026-01-01T10:00:05Z")
			}
			for _, changed := range []bool{true, false} {
				if got := changeTask(t, h, c.ID, tc.operation, changed); !reflect.DeepEqual(got, c) {
					t.Fatalf("%s C changed=%v: got %+v, want %+v", tc.operation, changed, got, c)
				}
			}
			if got := listTasks(t, h).Items; len(got) != 3 || !reflect.DeepEqual(got[0], c) {
				t.Errorf("tasks after %s = %+v, want C first with waitSeconds=1", tc.operation, got)
			}
		})
	}
}

func TestTaskChangesIgnoreRequestBody(t *testing.T) {
	for _, op := range []string{"complete", "cancel"} {
		h := newTestPlatform(t).handler(httpapi.Options{})
		task := submitTask(t, h, "A", 1)
		req := httptest.NewRequest("POST", "/api/tasks/"+task.ID+"/"+op, strings.NewReader("invalid JSON"))
		req.Header.Set("Content-Type", "application/json")
		var got struct{ Changed bool }
		if status := serveContractJSON(t, h, req, &got); status != 200 || !got.Changed {
			t.Errorf("%s with body returned %d %+v, want 200 changed=true", op, status, got)
		}
	}
}
