package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

type cluster struct {
	TotalCapacity, TotalFree, MaxNodeFree int
	Nodes                                 []node
}

type node struct {
	Name           string
	Capacity, Free int
	Slots          []slot
}

type slot struct {
	Index            int
	TaskID, TaskName *string
}

func getCluster(t *testing.T, h http.Handler) cluster {
	t.Helper()
	var got cluster
	if status := serveContractJSON(t, h, httptest.NewRequest("GET", "/api/cluster", nil), &got); status != 200 {
		t.Fatalf("GET /api/cluster returned %d, want 200", status)
	}
	return got
}

func TestClusterNamesTheTaskInEachSlot(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	a := submitTask(t, h, "A", 4)
	b := submitTask(t, h, "B", 2)
	held := func(task taskView, index int) slot { return slot{index, &task.ID, &task.Name} }
	want := cluster{
		TotalCapacity: 6, TotalFree: 0, MaxNodeFree: 0,
		Nodes: []node{
			{"node-a", 4, 0, []slot{held(a, 0), held(a, 1), held(a, 2), held(a, 3)}},
			{"node-b", 2, 0, []slot{held(b, 0), held(b, 1)}},
		},
	}
	if got := getCluster(t, h); !reflect.DeepEqual(got, want) {
		t.Errorf("cluster = %+v, want %+v", got, want)
	}
}

func TestClusterFreeCapacityFollowsSubmissions(t *testing.T) {
	h := newTestPlatform(t).handler(httpapi.Options{})
	for _, step := range []struct {
		name       string
		gpus, free int
	}{{"A", 4, 2}, {"B", 2, 0}, {"C", 1, 0}} {
		submitTask(t, h, step.name, step.gpus)
		if got := getCluster(t, h).TotalFree; got != step.free {
			t.Errorf("after %s totalFree = %d, want %d", step.name, got, step.free)
		}
	}
}

func TestClusterAndLimitFollowConfiguredTopology(t *testing.T) {
	h := newTestPlatform(t, "--nodes=node-b:2,node-a:2").handler(httpapi.Options{})
	free := func(index int) slot { return slot{Index: index} }
	want := cluster{
		TotalCapacity: 4, TotalFree: 4, MaxNodeFree: 2,
		Nodes: []node{
			{"node-a", 2, 2, []slot{free(0), free(1)}},
			{"node-b", 2, 2, []slot{free(0), free(1)}},
		},
	}
	if got := getCluster(t, h); !reflect.DeepEqual(got, want) {
		t.Errorf("cluster = %+v, want %+v", got, want)
	}
	var rejected struct {
		Code    string
		Details struct{ Limit int }
	}
	postTask(t, h, `{"name":"X","requestedGpus":3}`, 400, &rejected)
	if rejected.Code != "GPU_REQUEST_EXCEEDS_LIMIT" || rejected.Details.Limit != 2 {
		t.Errorf("over limit response = %+v", rejected)
	}
}

func TestNonDefaultTopologyTaskLifecycle(t *testing.T) {
	p := newTestPlatform(t, "--nodes=gpu-1:8,gpu-2:3,gpu-3:1")
	h := p.handler(httpapi.Options{})
	before := observe(t, h)
	var rejected struct {
		Code    string
		Details struct{ Limit int }
	}
	postTask(t, h, `{"name":"J9","requestedGpus":9}`, 400, &rejected)
	if rejected.Code != "GPU_REQUEST_EXCEEDS_LIMIT" || rejected.Details.Limit != 8 {
		t.Fatalf("J9 rejection = %+v, want GPU_REQUEST_EXCEEDS_LIMIT with limit 8", rejected)
	}
	assertUnchanged(t, h, before)

	submitRunning := func(name string, gpus int, want placement) taskView {
		t.Helper()
		task := submitTask(t, h, name, gpus)
		servicetest.CheckInvariants(t, p.tasks, p.cfg.Policies.Queue)
		if task.Status != "RUNNING" || !reflect.DeepEqual(task.Placement, &want) {
			t.Fatalf("%s = %s %+v, want RUNNING %+v", name, task.Status, task.Placement, want)
		}
		return task
	}
	submitRunning("J8", 8, placement{"gpu-1", []int{0, 1, 2, 3, 4, 5, 6, 7}})
	j3 := submitRunning("J3", 3, placement{"gpu-2", []int{0, 1, 2}})
	submitRunning("J1", 1, placement{"gpu-3", []int{0}})
	k := submitTask(t, h, "K", 2)
	servicetest.CheckInvariants(t, p.tasks, p.cfg.Policies.Queue)
	if k.Status != "QUEUED" || !reflect.DeepEqual(k.QueueReason, &queueReason{"INSUFFICIENT_TOTAL", new(0), nil}) {
		t.Fatalf("K = %s %+v, want QUEUED with insufficient total and 0 free", k.Status, k.QueueReason)
	}
	if got := getCluster(t, h); len(got.Nodes) != 3 || got.TotalCapacity != 12 || got.TotalFree != 0 {
		t.Fatalf("cluster = %+v, want 3 nodes, 12 total and 0 free", got)
	}

	completed := changeTask(t, h, j3.ID, "complete", true)
	servicetest.CheckInvariants(t, p.tasks, p.cfg.Policies.Queue)
	if completed.Status != "COMPLETED" {
		t.Fatalf("J3 status = %s, want COMPLETED", completed.Status)
	}
	got := getTaskDetail(t, h, k.ID)
	if got.Status != "RUNNING" || got.QueueReason != nil || !reflect.DeepEqual(got.Placement, &placement{"gpu-2", []int{0, 1}}) {
		t.Errorf("K after completing J3 = %s %+v, want RUNNING on gpu-2 slots 0–1", got.Status, got.Placement)
	}
}
