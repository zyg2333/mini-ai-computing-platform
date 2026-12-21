package httpapi_test

import (
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

func TestQuotaAdmissionContract(t *testing.T) {
	p := newTestPlatform(t, "--mode=k8s", "--kube-context=test")
	h := p.handler(httpapi.Options{})
	assertOverLimit(t, h, `{"name":"X","requestedGpus":5}`, 4)
	a := submitTask(t, h, "A", 4)
	b := submitTask(t, h, "B", 2)
	c := submitTask(t, h, "C", 1)
	if a.Status != "RUNNING" || a.Placement != nil || b.Status != "RUNNING" || b.Placement != nil || c.Status != "QUEUED" {
		t.Fatalf("unexpected admissions: %+v %+v %+v", a, b, c)
	}
	detail := getTaskDetail(t, h, a.ID)
	if len(detail.Events) != 2 || detail.Events[1].Kind != "ADMITTED" || string(compactEvents(t, detail.Events)[1].Details) != `{"gpus":4,"round":1}` {
		t.Fatalf("events: %+v", detail.Events)
	}
	want := map[string]int{"QUEUED": 1, "RUNNING": 2, "CANCELING": 0, "FAILED": 0, "CANCELED": 0, "COMPLETED": 0}
	if page := listTasksWith(t, h, "status=RUNNING"); !reflect.DeepEqual(page.StatusCounts, want) || page.Total != 2 {
		t.Fatalf("filtered list: %+v", page)
	}
	servicetest.CheckQuotaInvariants(t, p.tasks)
}

func TestQuotaResultContract(t *testing.T) {
	for _, tc := range []struct {
		status     domain.TaskStatus
		reason     string
		wantReason any
		details    string
	}{
		{domain.Completed, "", nil, `{"released":{"gpus":4,"round":1}}`},
		{domain.Failed, "DeadlineExceeded", "DeadlineExceeded", `{"reason":"DeadlineExceeded","released":{"gpus":4,"round":1}}`},
		{domain.Failed, "", "", `{"reason":"","released":{"gpus":4,"round":1}}`},
	} {
		t.Run(string(tc.status)+tc.reason, func(t *testing.T) {
			p := newTestPlatform(t, "--mode=k8s", "--kube-context=test")
			h := p.handler(httpapi.Options{})
			task := submitTask(t, h, "A", 4)
			job := &domain.ObservedJob{Round: 1, UID: "job-A", Result: tc.status, FailureReason: tc.reason}
			if _, err := p.tasks.SyncTask(t.Context(), task.ID, domain.TaskObservation{Job: job}); err != nil {
				t.Fatal(err)
			}
			detail := getTaskDetail(t, h, task.ID)
			events := compactEvents(t, detail.Events)
			if detail.Status != string(tc.status) || detail.Execution["failureReason"] != tc.wantReason || len(events) != 4 ||
				events[1].Kind != "ADMITTED" || string(events[1].Details) != `{"gpus":4,"round":1}` ||
				events[3].Kind != string(tc.status) || string(events[3].Details) != tc.details {
				t.Fatalf("result: %+v, events: %s", detail.taskView, events)
			}
			page := listTasks(t, h)
			want := map[string]int{"QUEUED": 0, "RUNNING": 0, "CANCELING": 0, "COMPLETED": 0, "CANCELED": 0, "FAILED": 0}
			want[string(tc.status)] = 1
			if !reflect.DeepEqual(page.StatusCounts, want) || len(page.Items) != 1 || !reflect.DeepEqual(page.Items[0], detail.taskView) {
				t.Fatalf("result page: %+v", page)
			}
			servicetest.CheckQuotaInvariants(t, p.tasks)
		})
	}
}

func TestQuotaQueueReasonContract(t *testing.T) {
	for _, policy := range []string{"strict-fifo", "runnable-first"} {
		t.Run(policy, func(t *testing.T) {
			p := newTestPlatform(t, "--mode=k8s", "--kube-context=test", "--queue-policy="+policy)
			h := p.handler(httpapi.Options{})
			if err := p.tasks.UpdateCapacity(t.Context(), domain.ClusterCapacity{ObservedAt: testCapacity.ObservedAt}); err != nil {
				t.Fatal(err)
			}
			var x struct {
				ID, Status  string
				QueueReason map[string]any
			}
			postTask(t, h, `{"name":"X","requestedGpus":5}`, 201, &x)
			reason := func(kind string, remaining, maxNode float64) map[string]any {
				return map[string]any{"kind": kind, "totalFree": remaining, "maxNodeFree": nil, "maxNodeAllocatable": maxNode}
			}
			if x.Status != "QUEUED" || !reflect.DeepEqual(x.QueueReason, reason("INSUFFICIENT_TOTAL", 0, 0)) {
				t.Fatalf("without nodes: %+v", x)
			}
			y := submitTask(t, h, "Y", 1)
			if y.Status != "QUEUED" {
				t.Fatalf("Y = %+v", y)
			}
			if err := p.tasks.UpdateCapacity(t.Context(), testCapacity); err != nil {
				t.Fatal(err)
			}
			var page struct {
				Items []struct {
					Status      string
					QueueReason map[string]any
				}
			}
			serveContractJSON(t, h, httptest.NewRequest("GET", "/api/tasks?order=asc", nil), &page)
			left := 5.0
			if len(page.Items) != 2 {
				t.Fatalf("page: %+v", page)
			}
			if policy == "strict-fifo" {
				left = 6
				if page.Items[1].Status != "QUEUED" || !reflect.DeepEqual(page.Items[1].QueueReason, reason("BLOCKED_BY_HEAD", 6, 4)) {
					t.Errorf("blocked Y: %+v", page.Items[1])
				}
			} else if page.Items[1].Status != "RUNNING" {
				t.Errorf("Y: %+v", page.Items[1])
			}
			if page.Items[0].Status != "QUEUED" || !reflect.DeepEqual(page.Items[0].QueueReason, reason("INSUFFICIENT_TOTAL", left, 4)) {
				t.Errorf("oversized X: %+v", page.Items[0])
			}
			servicetest.CheckQuotaInvariants(t, p.tasks)
		})
	}
}

func TestQuotaCancellationContract(t *testing.T) {
	now := testCapacity.ObservedAt
	p := testPlatformWith(t, []string{"--mode=k8s", "--kube-context=test"}, withTickingClock(&now))
	h := p.handler(httpapi.Options{})
	if err := p.tasks.UpdateCapacity(t.Context(), domain.ClusterCapacity{ObservedAt: now}); err != nil {
		t.Fatal(err)
	}
	a, _, queued := submitABC(t, h)
	// Capacity returns three clock ticks after A was submitted.
	if err := p.tasks.UpdateCapacity(t.Context(), testCapacity); err != nil {
		t.Fatal(err)
	}
	changeTask(t, h, queued.ID, "cancel", true)
	events := compactEvents(t, getTaskDetail(t, h, queued.ID).Events)
	if len(events) != 2 || events[1].Kind != "CANCELED" || string(events[1].Details) != `{"released":null}` {
		t.Fatalf("queued cancellation: %s", events)
	}
	// No cluster cleanup between requests.
	for _, changed := range []bool{true, false} {
		task := expectChange(t, h, a.ID, "cancel", 202, changed)
		if task.Status != "CANCELING" || task.EndedAt != nil || task.AdmittedAt == nil || task.WaitSeconds != 3 {
			t.Fatalf("canceling: %+v", task)
		}
		servicetest.CheckQuotaInvariants(t, p.tasks)
	}
	events = compactEvents(t, getTaskDetail(t, h, a.ID).Events)
	if len(events) != 3 || events[2].Kind != "CANCEL_REQUESTED" || string(events[2].Details) != "{}" {
		t.Fatalf("cancel request: %s", events)
	}
	if _, err := p.tasks.SyncTask(t.Context(), a.ID, domain.TaskObservation{FromDirectList: true}); err != nil {
		t.Fatal(err)
	}
	task := changeTask(t, h, a.ID, "cancel", false)
	events = compactEvents(t, getTaskDetail(t, h, a.ID).Events)
	if task.Status != "CANCELED" || task.EndedAt == nil || task.WaitSeconds != 3 || len(events) != 4 || events[3].Kind != "CANCELED" ||
		string(events[3].Details) != `{"released":{"gpus":4,"round":1}}` {
		t.Fatalf("finished cancellation: %+v, %s", task, events)
	}
	servicetest.CheckQuotaInvariants(t, p.tasks)
}

func TestKubernetesCompleteRejectsEveryExistingStatusBeforeConflicts(t *testing.T) {
	p := newTestPlatform(t, "--mode=k8s", "--kube-context=test")
	h := p.handler(httpapi.Options{})
	ctx := t.Context()
	for _, status := range []domain.TaskStatus{domain.Completed, domain.Failed} {
		task := submitTask(t, h, string(status), 2)
		job := &domain.ObservedJob{Round: 1, UID: "job-" + task.ID, Result: status}
		if _, err := p.tasks.SyncTask(ctx, task.ID, domain.TaskObservation{Job: job}); err != nil {
			t.Fatal(err)
		}
		var conflict struct{ Code string }
		req := httptest.NewRequest("POST", "/api/tasks/"+task.ID+"/cancel", nil)
		if code := serveContractJSON(t, h, req, &conflict); code != 409 || conflict.Code != "STATE_CONFLICT" {
			t.Errorf("cancel %s: %d %+v", status, code, conflict)
		}
		servicetest.CheckQuotaInvariants(t, p.tasks)
	}
	expectChange(t, h, submitTask(t, h, "canceling", 2).ID, "cancel", 202, true)
	submitTask(t, h, "A", 4)
	submitTask(t, h, "B", 1)
	c := submitTask(t, h, "C", 1)
	changeTask(t, h, c.ID, "cancel", true)
	before := listTasks(t, h)
	for _, status := range []string{"QUEUED", "RUNNING", "CANCELING", "COMPLETED", "FAILED", "CANCELED"} {
		page := listTasksWith(t, h, "status="+status)
		if page.Total != 1 || page.Items[0].Status != status || page.StatusCounts[status] != 1 {
			t.Fatalf("filter %s: %+v", status, page)
		}
		id := page.Items[0].ID
		var body struct{ Code string }
		req := httptest.NewRequest("POST", "/api/tasks/"+id+"/complete", nil)
		if code := serveContractJSON(t, h, req, &body); code != 409 || body.Code != "COMPLETE_NOT_SUPPORTED" {
			t.Errorf("complete %s: %d %+v", status, code, body)
		}
	}
	var body struct{ Code string }
	req := httptest.NewRequest("POST", "/api/tasks/00000000-0000-4000-8000-000000000999/complete", nil)
	if code := serveContractJSON(t, h, req, &body); code != 404 || body.Code != "TASK_NOT_FOUND" {
		t.Errorf("unknown task: %d %+v", code, body)
	}
	if got := listTasks(t, h); !reflect.DeepEqual(got, before) {
		t.Errorf("completion changed tasks: %+v", got)
	}
	servicetest.CheckQuotaInvariants(t, p.tasks)
}

func TestQuotaQueuesFullInt64RequestWithoutNodes(t *testing.T) {
	p := newTestPlatform(t, "--mode=k8s", "--kube-context=test")
	h := p.handler(httpapi.Options{})
	if err := p.tasks.UpdateCapacity(t.Context(), domain.ClusterCapacity{}); err != nil {
		t.Fatal(err)
	}
	const want int64 = 9223372036854775807
	var task struct {
		ID, Status    string
		RequestedGPUs int64
	}
	postTask(t, h, `{"name":"large","requestedGpus":9223372036854775807}`, 201, &task)
	if task.Status != "QUEUED" || task.RequestedGPUs != want {
		t.Fatalf("submitted %+v", task)
	}
	if err := p.tasks.UpdateCapacity(t.Context(), testCapacity); err != nil {
		t.Fatal(err)
	}
	var detail struct {
		Status        string
		RequestedGPUs int64
		Events        []struct{ Details struct{ RequestedGPUs int64 } }
	}
	req := httptest.NewRequest("GET", "/api/tasks/"+task.ID, nil)
	if status := serveContractJSON(t, h, req, &detail); status != 200 || detail.Status != "QUEUED" || detail.RequestedGPUs != want || len(detail.Events) != 1 || detail.Events[0].Details.RequestedGPUs != want {
		t.Fatalf("detail %d %+v", status, detail)
	}
}

func TestExecutionContract(t *testing.T) {
	sim := newTestPlatform(t).handler(httpapi.Options{})
	if task := submitTask(t, sim, "sim", 1); task.Execution != nil {
		t.Fatalf("simulation execution = %+v", task.Execution)
	}
	p := newTestPlatform(t, "--mode=k8s", "--kube-context=test")
	h := p.handler(httpapi.Options{})
	task := submitTask(t, h, "A", 4)
	queued := submitTask(t, h, "B", 4)
	want := map[string]any{
		"round": nil, "jobName": nil, "jobUid": nil, "podPhase": nil, "podNode": nil, "observedAt": nil, "failureReason": nil,
	}
	if !reflect.DeepEqual(queued.Execution, want) || !reflect.DeepEqual(changeTask(t, h, queued.ID, "cancel", true).Execution, want) {
		t.Fatalf("unadmitted execution: %+v", queued)
	}
	want["round"], want["jobName"] = 1.0, "mini-ai-t"+task.ID+"-r1"
	if !reflect.DeepEqual(task.Execution, want) {
		t.Fatalf("admitted execution: %+v", task.Execution)
	}
	_, err := p.tasks.SyncTask(t.Context(), task.ID, domain.TaskObservation{
		Job:  &domain.ObservedJob{Round: 1, UID: "job-A"},
		Pods: []domain.ObservedPod{{JobUID: "job-A", Node: "gpu-4", Phase: "Running", StartedAt: testCapacity.ObservedAt}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want["jobUid"], want["podPhase"], want["podNode"], want["observedAt"] = "job-A", "Running", "gpu-4", "2026-01-01T10:00:00Z"
	detail := getTaskDetail(t, h, task.ID)
	page := listTasksWith(t, h, "status=RUNNING")
	if !reflect.DeepEqual(detail.Execution, want) || !reflect.DeepEqual(page.Items[0].Execution, want) || detail.Placement != nil || page.Items[0].Placement != nil {
		t.Fatalf("execution in detail %+v, page %+v", detail, page)
	}
	events := compactEvents(t, detail.Events)
	if len(events) != 4 || events[2].Kind != "JOB_CREATED" || string(events[2].Details) != `{"jobUid":"job-A"}` ||
		events[3].Kind != "POD_STARTED" || string(events[3].Details) != `{"nodeName":"gpu-4"}` || events[3].OccurredAt != "2026-01-01T09:59:30Z" {
		t.Fatalf("execution events: %s", events)
	}
}
