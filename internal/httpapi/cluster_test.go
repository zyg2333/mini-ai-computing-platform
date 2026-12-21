package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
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
	assertOverLimit(t, h, `{"name":"X","requestedGpus":3}`, 2)
}

func TestNonDefaultTopologyTaskLifecycle(t *testing.T) {
	p := newTestPlatform(t, "--nodes=gpu-1:8,gpu-2:3,gpu-3:1")
	h := p.handler(httpapi.Options{})
	before := observe(t, h)
	assertOverLimit(t, h, `{"name":"J9","requestedGpus":9}`, 8)
	assertUnchanged(t, h, before)

	submitRunning := func(name string, gpus int, want placement) taskView {
		t.Helper()
		task := submitTask(t, h, name, gpus)
		p.checkInvariants(t)
		if task.Status != "RUNNING" || !reflect.DeepEqual(task.Placement, &want) {
			t.Fatalf("%s = %s %+v, want RUNNING %+v", name, task.Status, task.Placement, want)
		}
		return task
	}
	submitRunning("J8", 8, placement{"gpu-1", []int{0, 1, 2, 3, 4, 5, 6, 7}})
	j3 := submitRunning("J3", 3, placement{"gpu-2", []int{0, 1, 2}})
	submitRunning("J1", 1, placement{"gpu-3", []int{0}})
	k := submitTask(t, h, "K", 2)
	p.checkInvariants(t)
	if k.Status != "QUEUED" || !reflect.DeepEqual(k.QueueReason, &queueReason{"INSUFFICIENT_TOTAL", new(0), nil}) {
		t.Fatalf("K = %s %+v, want QUEUED with insufficient total and 0 free", k.Status, k.QueueReason)
	}
	if got := getCluster(t, h); len(got.Nodes) != 3 || got.TotalCapacity != 12 || got.TotalFree != 0 {
		t.Fatalf("cluster = %+v, want 3 nodes, 12 total and 0 free", got)
	}

	completed := changeTask(t, h, j3.ID, "complete", true)
	p.checkInvariants(t)
	if completed.Status != "COMPLETED" {
		t.Fatalf("J3 status = %s, want COMPLETED", completed.Status)
	}
	got := getTaskDetail(t, h, k.ID)
	if got.Status != "RUNNING" || got.QueueReason != nil || !reflect.DeepEqual(got.Placement, &placement{"gpu-2", []int{0, 1}}) {
		t.Errorf("K after completing J3 = %s placement=%+v queueReason=%+v, want RUNNING on gpu-2 slots 0–1 with no queue reason", got.Status, got.Placement, got.QueueReason)
	}
}

type quotaCluster struct {
	TotalAllocatable, Admitted, Remaining, MaxNodeAllocatable int
	ObservedAt                                                string
	Nodes                                                     []observedNode
}

type observedNode struct {
	Name            string
	Ready, Eligible bool
	AllocatableGPUs int `json:"allocatableGpus"`
}

func TestClusterInKubernetesModeReportsQuotaAndObservedNodes(t *testing.T) {
	p := newTestPlatform(t, "--mode=k8s", "--kube-context=kind-test")
	h := p.handler(httpapi.Options{})
	var got quotaCluster
	if status := serveContractJSON(t, h, httptest.NewRequest("GET", "/api/cluster", nil), &got); status != 200 {
		t.Fatalf("GET /api/cluster returned %d, want 200", status)
	}
	want := quotaCluster{
		TotalAllocatable: 6, Admitted: 0, Remaining: 6, MaxNodeAllocatable: 4,
		ObservedAt: "2026-01-01T09:59:30Z",
		Nodes: []observedNode{
			{"gpu-2", true, true, 2},
			{"gpu-4", true, true, 4},
			{"gpu-down", false, false, 1},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cluster = %+v, want %+v", got, want)
	}

	// No node may be eligible. The view still answers, with an empty quota.
	if err := p.tasks.UpdateCapacity(t.Context(), domain.ClusterCapacity{ObservedAt: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	got = quotaCluster{}
	serveContractJSON(t, h, httptest.NewRequest("GET", "/api/cluster", nil), &got)
	if want := (quotaCluster{ObservedAt: "2026-01-01T10:00:00Z", Nodes: []observedNode{}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("cluster without nodes = %+v, want %+v", got, want)
	}
}

func TestSystemReportsKubernetesMode(t *testing.T) {
	h := newTestPlatform(t, "--mode=k8s", "--kube-context=kind-test", "--placement=first-fit").handler(httpapi.Options{})
	var got struct{ Mode, Placement string }
	if status := serveContractJSON(t, h, httptest.NewRequest("GET", "/api/system", nil), &got); status != 200 ||
		got.Mode != "k8s" || got.Placement != "first-fit" {
		t.Fatalf("GET /api/system returned %d %+v, want k8s with the startup placement", status, got)
	}
}
