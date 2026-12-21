package k8s

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
)

const platformNamespace = "mini-ai-platform"

var observedAt = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

func gpuNode(name string, ready bool, gpus int64) *corev1.Node {
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{GPUNodeLabel: "true"}},
		Status: corev1.NodeStatus{
			Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: status}},
			Allocatable: corev1.ResourceList{gpuResource: *resource.NewQuantity(gpus, resource.DecimalSI)},
		},
	}
}

func platformCluster(objects ...runtime.Object) *fake.Clientset {
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: platformNamespace}}
	return fake.NewSimpleClientset(append([]runtime.Object{namespace}, objects...)...)
}

// capacitySink records every capacity handed to the service.
type capacitySink struct {
	mu       sync.Mutex
	received []domain.ClusterCapacity
	changed  chan struct{}
	// block, when set, holds worker calls until it is closed.
	block chan struct{}
}

func newCapacitySink() *capacitySink {
	return &capacitySink{changed: make(chan struct{}, 1)}
}

func (s *capacitySink) UpdateCapacity(ctx context.Context, c domain.ClusterCapacity) error {
	s.mu.Lock()
	s.received = append(s.received, c)
	block := s.block
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
	if block != nil {
		<-block
	}
	return ctx.Err()
}

func (s *capacitySink) calls() []domain.ClusterCapacity {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]domain.ClusterCapacity(nil), s.received...)
}

// waitFor waits until the latest capacity satisfies done.
func (s *capacitySink) waitFor(t *testing.T, want string, done func(domain.ClusterCapacity) bool) domain.ClusterCapacity {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if calls := s.calls(); len(calls) > 0 && done(calls[len(calls)-1]) {
			return calls[len(calls)-1]
		}
		select {
		case <-s.changed:
		case <-deadline:
			calls := s.calls()
			t.Fatalf("capacity never reached %s; last %+v", want, calls[len(calls)-1])
		}
	}
}

// waitForTotals waits until the latest capacity has the wanted totals.
func (s *capacitySink) waitForTotals(t *testing.T, total, largest int) domain.ClusterCapacity {
	t.Helper()
	return s.waitFor(t, fmt.Sprintf("total %d, max %d", total, largest), func(c domain.ClusterCapacity) bool {
		return c.TotalAllocatable() == total && c.MaxNodeAllocatable() == largest
	})
}

func nodeNames(c domain.ClusterCapacity) []string {
	names := make([]string, 0, len(c.Nodes))
	for _, node := range c.Nodes {
		names = append(names, node.Name)
	}
	return names
}

func startObserver(t *testing.T, client *fake.Clientset, sink TaskSync, timeout time.Duration) (*Observer, error) {
	t.Helper()
	o, err := StartObserver(t.Context(), client, sink, ObserverConfig{
		Namespace: platformNamespace, SyncTimeout: timeout, Now: func() time.Time { return observedAt },
	})
	if err == nil {
		t.Cleanup(o.Stop)
	}
	return o, err
}

func TestStartObserverInitializesCapacityBeforeTheWorkerRuns(t *testing.T) {
	unlabeled := gpuNode("unlabeled", true, 8)
	unlabeled.Labels = nil
	noCondition := gpuNode("no-condition", true, 2)
	noCondition.Status.Conditions = nil
	client := platformCluster(
		gpuNode("gpu-4", true, 4), gpuNode("gpu-2", true, 2), gpuNode("not-ready", false, 1),
		gpuNode("no-gpu", true, 0), noCondition, unlabeled,
	)
	sink := newCapacitySink()
	if _, err := startObserver(t, client, sink, time.Second); err != nil {
		t.Fatal(err)
	}
	want := domain.ClusterCapacity{ObservedAt: observedAt, Nodes: []domain.ObservedNode{
		{Name: "gpu-2", Ready: true, AllocatableGPUs: 2, Eligible: true},
		{Name: "gpu-4", Ready: true, AllocatableGPUs: 4, Eligible: true},
		{Name: "no-condition", AllocatableGPUs: 2},
		{Name: "no-gpu", Ready: true},
		{Name: "not-ready", AllocatableGPUs: 1},
	}}
	// The informers have queued their initial events, but no worker runs yet.
	time.Sleep(50 * time.Millisecond)
	calls := sink.calls()
	if len(calls) != 1 || !reflect.DeepEqual(calls[0], want) {
		t.Fatalf("capacity before the worker = %+v, want only %+v", calls, want)
	}
	if got := calls[0]; got.TotalAllocatable() != 6 || got.MaxNodeAllocatable() != 4 {
		t.Fatalf("eligible total %d, max %d, want 6 and 4", got.TotalAllocatable(), got.MaxNodeAllocatable())
	}
}

func TestStartObserverInitializesEmptyCapacity(t *testing.T) {
	sink := newCapacitySink()
	if _, err := startObserver(t, platformCluster(gpuNode("not-ready", false, 4)), sink, time.Second); err != nil {
		t.Fatal(err)
	}
	calls := sink.calls()
	if len(calls) != 1 || calls[0].TotalAllocatable() != 0 || calls[0].MaxNodeAllocatable() != 0 || len(calls[0].Nodes) != 1 {
		t.Fatalf("capacity = %+v, want one observation with no eligible node", calls)
	}
}

func TestObserverRecomputesCapacityWhenNodesChange(t *testing.T) {
	client := platformCluster(gpuNode("gpu-4", true, 4), gpuNode("gpu-2", true, 2))
	sink := newCapacitySink()
	o, err := startObserver(t, client, sink, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	o.RunWorker()
	nodes := client.CoreV1().Nodes()
	update := func(node *corev1.Node) {
		t.Helper()
		if _, err := nodes.Update(t.Context(), node, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct {
		name          string
		change        func()
		total, larges int
		nodes         []string
	}{
		{"gpu-4 not ready", func() { update(gpuNode("gpu-4", false, 4)) }, 2, 2, []string{"gpu-2", "gpu-4"}},
		{"gpu-4 ready again", func() { update(gpuNode("gpu-4", true, 4)) }, 6, 4, []string{"gpu-2", "gpu-4"}},
		{"gpu-2 allocatable grows", func() { update(gpuNode("gpu-2", true, 3)) }, 7, 4, []string{"gpu-2", "gpu-4"}},
		// A real API server ends a node's label-filtered watch with a deletion.
		// The fake one sends an update, so the observer must drop the node itself.
		{"gpu-4 loses the label", func() {
			node := gpuNode("gpu-4", true, 4)
			node.Labels = map[string]string{GPUNodeLabel: "false"}
			update(node)
		}, 3, 3, []string{"gpu-2"}},
		{"new node", func() {
			if _, err := nodes.Create(t.Context(), gpuNode("gpu-8", true, 8), metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
		}, 11, 8, []string{"gpu-2", "gpu-8"}},
		{"gpu-8 allocatable drops to zero", func() { update(gpuNode("gpu-8", true, 0)) }, 3, 3, []string{"gpu-2", "gpu-8"}},
		{"gpu-8 deleted", func() {
			if err := nodes.Delete(t.Context(), "gpu-8", metav1.DeleteOptions{}); err != nil {
				t.Fatal(err)
			}
		}, 3, 3, []string{"gpu-2"}},
	} {
		step.change()
		want := fmt.Sprintf("total %d, max %d, nodes %v after %s", step.total, step.larges, step.nodes, step.name)
		sink.waitFor(t, want, func(c domain.ClusterCapacity) bool {
			return c.TotalAllocatable() == step.total && c.MaxNodeAllocatable() == step.larges &&
				slices.Equal(nodeNames(c), step.nodes)
		})
	}
}

// A broken watch, including 410 Expired, must not stop the platform from
// observing nodes: client-go relists, and changes found by the relist are queued.
func TestObserverRelistsAfterExpiredWatch(t *testing.T) {
	client := platformCluster(gpuNode("gpu-4", true, 4))
	first := watch.NewFake()
	var watches atomic.Int32
	client.PrependWatchReactor("nodes", func(ktesting.Action) (bool, watch.Interface, error) {
		if watches.Add(1) == 1 {
			return true, first, nil
		}
		return false, nil, nil
	})
	sink := newCapacitySink()
	o, err := startObserver(t, client, sink, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	o.RunWorker()
	sink.waitForTotals(t, 4, 4)
	// The change happens while the first watch delivers nothing.
	gvr := corev1.SchemeGroupVersion.WithResource("nodes")
	if err := client.Tracker().Update(gvr, gpuNode("gpu-4", false, 4), ""); err != nil {
		t.Fatal(err)
	}
	first.Error(&apierrors.NewResourceExpired("too old resource version").ErrStatus)
	sink.waitForTotals(t, 0, 0)
	if _, err := client.CoreV1().Nodes().Update(t.Context(), gpuNode("gpu-4", true, 4), metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	sink.waitForTotals(t, 4, 4)
	if n := watches.Load(); n < 2 {
		t.Fatalf("watched nodes %d times, want a new watch after expiration", n)
	}
}

func TestStartObserverRejectsSlowFirstSync(t *testing.T) {
	client := platformCluster(gpuNode("gpu-4", true, 4))
	client.PrependReactor("list", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewServiceUnavailable("API unavailable")
	})
	sink := newCapacitySink()
	start := time.Now()
	_, err := startObserver(t, client, sink, 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "首次同步") {
		t.Fatalf("StartObserver returned %v, want a first sync timeout", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("StartObserver took %s to give up", elapsed)
	}
	if calls := sink.calls(); len(calls) != 0 {
		t.Fatalf("capacity reported without a complete sync: %+v", calls)
	}
}

// A canceled startup reports the cancellation, not a sync timeout.
func TestStartObserverReportsCanceledStartup(t *testing.T) {
	sink := newCapacitySink()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := StartObserver(ctx, platformCluster(), sink, ObserverConfig{Namespace: platformNamespace, SyncTimeout: time.Second})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("StartObserver returned %v, want canceled", err)
	}
}

func (*capacitySink) SyncTask(context.Context, string, domain.TaskObservation) (domain.TaskAction, error) {
	return domain.TaskAction{}, errors.New("unexpected task")
}

type rejectingSync struct{ *capacitySink }

func (rejectingSync) UpdateCapacity(context.Context, domain.ClusterCapacity) error {
	return errors.New("database is closed")
}

func TestStartObserverReturnsInitialCapacityError(t *testing.T) {
	_, err := startObserver(t, platformCluster(gpuNode("gpu-4", true, 4)), rejectingSync{}, time.Second)
	if err == nil || !strings.Contains(err.Error(), "初始化集群容量") || !strings.Contains(err.Error(), "database is closed") {
		t.Fatalf("StartObserver returned %v, want the initial capacity error", err)
	}
}

// listRecorder records the deadline of each request.
type listRecorder struct {
	listDeadline, watchDeadline time.Duration
}

func remaining(ctx context.Context) time.Duration {
	if deadline, ok := ctx.Deadline(); ok {
		return time.Until(deadline)
	}
	return 0
}

func (r *listRecorder) List(ctx context.Context, _ metav1.ListOptions) (*corev1.NodeList, error) {
	r.listDeadline = remaining(ctx)
	return &corev1.NodeList{}, nil
}

func (r *listRecorder) Watch(ctx context.Context, _ metav1.ListOptions) (watch.Interface, error) {
	r.watchDeadline = remaining(ctx)
	return watch.NewFake(), nil
}

// Each list, including the relist after a broken watch, is one cluster request
// with its own timeout. Watches stay open until the informer stops.
func TestScopedListWatchBoundsListsButNotWatches(t *testing.T) {
	recorder := &listRecorder{}
	lw := cache.ToListerWatcherWithContext(scopedListWatch(nil, recorder, "a=b"))
	if _, err := lw.ListWithContext(t.Context(), metav1.ListOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := lw.WatchWithContext(t.Context(), metav1.ListOptions{}); err != nil {
		t.Fatal(err)
	}
	if recorder.listDeadline <= 0 || recorder.listDeadline > requestTimeout {
		t.Errorf("list deadline in %s, want within %s", recorder.listDeadline, requestTimeout)
	}
	if recorder.watchDeadline != 0 {
		t.Errorf("watch deadline in %s, want none", recorder.watchDeadline)
	}
}

func TestObserverStopWaitsForTheWorker(t *testing.T) {
	client := platformCluster(gpuNode("gpu-4", true, 4))
	sink := newCapacitySink()
	o, err := startObserver(t, client, sink, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	sink.mu.Lock()
	sink.block = release
	sink.mu.Unlock()
	o.RunWorker()
	// The initial Node event reaches the worker, which then blocks in the service.
	deadline := time.After(5 * time.Second)
	for len(sink.calls()) < 2 {
		select {
		case <-sink.changed:
		case <-deadline:
			t.Fatal("worker never processed the initial Node event")
		}
	}
	stopped := make(chan struct{})
	go func() {
		o.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("Stop returned while the worker was still calling the service")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not return after the worker finished")
	}
	before := len(sink.calls())
	if _, err := client.CoreV1().Nodes().Update(t.Context(), gpuNode("gpu-4", false, 4), metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if after := len(sink.calls()); after != before {
		t.Fatalf("service called %d more times after Stop", after-before)
	}
}

func TestCheckNamespace(t *testing.T) {
	if err := CheckNamespace(t.Context(), platformCluster(), platformNamespace); err != nil {
		t.Fatalf("existing namespace: %v", err)
	}
	err := CheckNamespace(t.Context(), platformCluster(), "missing")
	if err == nil || !strings.Contains(err.Error(), `"missing"`) || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("missing namespace returned %v", err)
	}
	failing := platformCluster()
	failing.PrependReactor("get", "namespaces", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewServiceUnavailable("API unavailable")
	})
	if err := CheckNamespace(t.Context(), failing, platformNamespace); !apierrors.IsServiceUnavailable(err) {
		t.Fatalf("unavailable API returned %v", err)
	}
}

const kubeconfig = `apiVersion: v1
kind: Config
clusters:
- name: kind-a
  cluster: {server: "https://127.0.0.1:6443"}
- name: kind-b
  cluster: {server: "https://127.0.0.1:7443"}
users:
- name: dev
  user: {token: secret}
contexts:
- name: kind-a
  context: {cluster: kind-a, user: dev}
- name: kind-b
  context: {cluster: kind-b, user: dev}
current-context: kind-a
`

func TestNewClientUsesTheExplicitContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte(kubeconfig), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
	for _, tc := range []struct{ context, want string }{
		{"", `""`},
		{"kind-c", `"kind-c"`},
	} {
		if _, err := NewClient(tc.context); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("NewClient(%q) returned %v, want an error mentioning %s", tc.context, err, tc.want)
		}
	}
	client, err := NewClient("kind-b")
	if err != nil {
		t.Fatal(err)
	}
	// The explicit context wins over current-context.
	if host := client.CoreV1().RESTClient().Get().URL().Host; host != "127.0.0.1:7443" {
		t.Fatalf("client uses %s, want the kind-b server", host)
	}
}

func TestNewClientHasNoInClusterFallback(t *testing.T) {
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("KUBERNETES_SERVICE_PORT", "443")
	if _, err := NewClient("kind-a"); err == nil || !strings.Contains(err.Error(), `"kind-a"`) {
		t.Fatalf("NewClient returned %v, want a missing context error", err)
	}
}

func (*capacitySink) ActiveTaskIDs(context.Context) ([]string, error) { return nil, nil }

type scanSink struct {
	*capacitySink
	active []string
	synced chan string
}

const scanTaskID = "00000000-0000-4000-8000-000000000009"

func (s *scanSink) ActiveTaskIDs(context.Context) ([]string, error) { return s.active, nil }

func (s *scanSink) SyncTask(_ context.Context, id string, _ domain.TaskObservation) (domain.TaskAction, error) {
	s.synced <- id
	return domain.TaskAction{}, nil
}

func TestObserverScansAtStartupAndEveryMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sink := &scanSink{capacitySink: newCapacitySink(), active: []string{scanTaskID}, synced: make(chan string, 4)}
		o, err := startObserver(t, platformCluster(), sink, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer o.Stop()
		o.RunWorker()
		synctest.Wait()
		if len(sink.synced) != 1 || <-sink.synced != scanTaskID {
			t.Fatal("missing startup sync")
		}
		time.Sleep(59 * time.Second)
		synctest.Wait()
		if len(sink.synced) != 0 {
			t.Fatal("early sync")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(sink.synced) != 1 || <-sink.synced != scanTaskID {
			t.Fatal("missing periodic sync")
		}
	})
}

func TestJobWatchEnqueuesOnAddUpdateAndDelete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sink := &scanSink{capacitySink: newCapacitySink(), synced: make(chan string, 4)}
		client := platformCluster()
		o, err := startObserver(t, client, sink, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer o.Stop()
		ctx := t.Context()
		jobs := client.BatchV1().Jobs(platformNamespace)
		job, err := jobs.Create(ctx, &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
			Name: "mini-ai-t" + scanTaskID + "-r1", Namespace: platformNamespace, UID: "watched",
			Labels: map[string]string{managedByLabel: "mini-ai-platform", taskIDLabel: scanTaskID, roundLabel: "1"},
		}}, metav1.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(sink.synced) != 0 {
			t.Fatal("informer called service before worker started")
		}
		requireSync := func(event string) {
			t.Helper()
			synctest.Wait()
			if len(sink.synced) != 1 || <-sink.synced != scanTaskID {
				t.Fatalf("expected one sync after %s", event)
			}
		}
		o.RunWorker()
		requireSync("add")
		job.Status.Active = 1
		if _, err := jobs.UpdateStatus(ctx, job, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		requireSync("update")
		if err := jobs.Delete(ctx, job.Name, metav1.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		requireSync("delete")
	})
}
