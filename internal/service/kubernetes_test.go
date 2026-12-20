package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

var observedNodes = domain.ClusterCapacity{
	ObservedAt: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC),
	Nodes: []domain.ObservedNode{
		{Name: "gpu-2", Ready: true, AllocatableGPUs: 2, Eligible: true},
		{Name: "gpu-4", Ready: true, AllocatableGPUs: 4, Eligible: true},
		{Name: "not-ready", AllocatableGPUs: 8},
	},
}

func openStore(t *testing.T, path string) *store.Store {
	t.Helper()
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func storedMode(t *testing.T, db *store.Store) domain.ExecutionMode {
	t.Helper()
	var mode domain.ExecutionMode
	err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		mode, err = tx.ExecutionMode(t.Context())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return mode
}

func TestKubernetesModeWritesTheModeOnlyAfterCapacityIsObserved(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "platform.db"))
	svc := service.New(db)
	if resumed, err := svc.Resume(t.Context(), domain.ModeK8s, nil); err != nil || resumed {
		t.Fatalf("Resume on a fresh database returned %t, %v", resumed, err)
	}
	if err := svc.Start(t.Context(), domain.ModeK8s, nil); err == nil {
		t.Fatal("Start initialized Kubernetes mode before any Node observation")
	}
	if _, err := svc.QuotaCluster(t.Context()); err == nil {
		t.Fatal("QuotaCluster answered before any Node observation")
	}
	if mode := storedMode(t, db); mode != "" {
		t.Fatalf("stored mode %q before startup completed", mode)
	}

	if err := svc.UpdateCapacity(t.Context(), observedNodes); err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(t.Context(), domain.ModeK8s, domain.Topology{"ignored": 4}); err != nil {
		t.Fatal(err)
	}
	if mode := storedMode(t, db); mode != domain.ModeK8s {
		t.Fatalf("stored mode %q, want k8s", mode)
	}
	// Kubernetes mode saves no topology, even when one is passed in.
	if nodes, err := svc.NodeOccupancy(t.Context()); err != nil || len(nodes) != 0 {
		t.Fatalf("node occupancy = %+v, %v, want none", nodes, err)
	}

	restarted := service.New(db)
	if resumed, err := restarted.Resume(t.Context(), domain.ModeK8s, nil); err != nil || !resumed {
		t.Fatalf("Resume on a Kubernetes database returned %t, %v", resumed, err)
	}
	if err := restarted.Start(t.Context(), domain.ModeK8s, nil); err == nil {
		t.Fatal("Start skipped the required observation on an existing database")
	}
	if err := restarted.Start(t.Context(), domain.ModeSim, domain.Topology{"x": 1}); !errors.Is(err, service.ErrModeMismatch) {
		t.Fatalf("Start in sim mode returned %v, want mode mismatch", err)
	}
	servicetest.CheckQuotaInvariants(t, svc)
}

func TestQuotaStartRechecksQueueAfterAnotherStartup(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := service.New(openStore(t, path))
	if resumed, err := svc.Resume(ctx, domain.ModeK8s, nil); err != nil || resumed {
		t.Fatalf("Resume = %t, %v, want fresh database", resumed, err)
	}
	if err := svc.UpdateCapacity(ctx, observedNodes); err != nil {
		t.Fatal(err)
	}
	// Another startup initializes the database while the first binds its port.
	other := startQuota(t, path, domain.RunnableFirst, domain.ClusterCapacity{})
	task := submit(t, other, "waiting", 4)
	var queued []string
	svc.SetTaskEnqueuer(func(id string) { queued = append(queued, id) })
	servicetest.InjectWriteFailure(t, path, eventFault("waiting", domain.Admitted).trigger, func() error {
		return svc.Start(ctx, domain.ModeK8s, nil)
	})
	if len(queued) != 0 {
		t.Fatalf("enqueued on failed startup: %v", queued)
	}
	if err := svc.Start(ctx, domain.ModeK8s, nil); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(queued, []string{task.ID}) {
		t.Fatalf("startup did not enqueue admission: %v", queued)
	}
	tasks, err := svc.ListTasks(ctx)
	if err != nil {
		t.Fatalf("list after startup: %v (%v)", err, errors.Unwrap(err))
	}
	if len(tasks) != 1 || tasks[0].ID != task.ID || tasks[0].Status != domain.Running || tasks[0].Round != 1 {
		t.Fatalf("tasks after startup = %+v, want waiting admitted once", tasks)
	}
}

func TestRejectedCapacityDoesNotInitializeQuotaCluster(t *testing.T) {
	ctx := t.Context()
	db := openStore(t, filepath.Join(t.TempDir(), "platform.db"))
	if err := service.New(db).Start(ctx, domain.ModeSim, domain.Topology{"n": 1}); err != nil {
		t.Fatal(err)
	}
	svc := service.New(db)
	if err := svc.UpdateCapacity(ctx, observedNodes); !errors.Is(err, service.ErrModeMismatch) {
		t.Fatalf("UpdateCapacity = %v, want mode mismatch", err)
	}
	if cluster, err := svc.QuotaCluster(ctx); err == nil {
		t.Fatalf("rejected observation became visible: %+v", cluster)
	}
}

func TestQuotaClusterFollowsTheLatestNodeObservation(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "platform.db"))
	svc := service.New(db)
	if err := svc.UpdateCapacity(t.Context(), observedNodes); err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(t.Context(), domain.ModeK8s, nil); err != nil {
		t.Fatal(err)
	}
	got, err := svc.QuotaCluster(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Capacity, observedNodes) || got.Admitted != 0 || got.Remaining() != 6 {
		t.Fatalf("quota cluster = %+v remaining %d, want the observation, 0 admitted and 6 remaining", got, got.Remaining())
	}

	// The service keeps its own copy of the node list.
	shrunk := observedNodes
	shrunk.Nodes = []domain.ObservedNode{{Name: "gpu-2", Ready: true, AllocatableGPUs: 2, Eligible: true}}
	shrunk.ObservedAt = shrunk.ObservedAt.Add(time.Minute)
	if err := svc.UpdateCapacity(t.Context(), shrunk); err != nil {
		t.Fatal(err)
	}
	shrunk.Nodes[0].AllocatableGPUs = 99
	got, err = svc.QuotaCluster(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Capacity.TotalAllocatable() != 2 || got.Capacity.MaxNodeAllocatable() != 2 || got.Remaining() != 2 ||
		!got.Capacity.ObservedAt.Equal(observedNodes.ObservedAt.Add(time.Minute)) {
		t.Fatalf("quota cluster after shrinking = %+v", got)
	}
}

func startQuota(t *testing.T, path string, policy domain.QueuePolicy, capacity domain.ClusterCapacity) *service.Service {
	t.Helper()
	svc := service.New(openStore(t, path), service.WithPolicies(domain.SchedulingPolicies{Queue: policy}))
	if err := svc.UpdateCapacity(t.Context(), capacity); err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(t.Context(), domain.ModeK8s, nil); err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestQuotaAdmissionAndHistory(t *testing.T) {
	svc := startQuota(t, filepath.Join(t.TempDir(), "platform.db"), domain.RunnableFirst, observedNodes)
	for _, r := range []struct {
		name string
		n    int
	}{{"A", 4}, {"B", 2}} {
		task := submit(t, svc, r.name, r.n)
		if task.Status != domain.Running || task.AdmittedAt == nil || task.Placement != nil || task.Round != 1 {
			t.Fatalf("quota admission = %+v", task)
		}
		detail, err := svc.TaskDetail(t.Context(), task.ID)
		if err != nil || !reflect.DeepEqual(detail.Task, task) || len(detail.Events) != 2 ||
			detail.Events[1].Kind != domain.Admitted || !reflect.DeepEqual(detail.Events[1].Details, domain.EventDetails{Round: 1, GPUs: r.n}) {
			t.Fatalf("admission history = %+v, %v", detail, err)
		}
	}
	c := submit(t, svc, "C", 1)
	requireQueued(t, c, domain.QueueReason{Kind: domain.InsufficientTotal, MaxNodeAllocatable: new(4)})
	if got := getTask(t, svc, c.ID); !reflect.DeepEqual(got, c) {
		t.Fatalf("queued task = %+v, want %+v", got, c)
	}
	got, err := svc.QuotaCluster(t.Context())
	if err != nil || got.Admitted != 6 || got.Remaining() != 0 {
		t.Fatalf("quota = %+v, %v", got, err)
	}
}

func TestQuotaCapacityChangesRespectQueueOrder(t *testing.T) {
	for _, policy := range []domain.QueuePolicy{domain.RunnableFirst, domain.StrictFIFO} {
		t.Run(string(policy), func(t *testing.T) {
			ctx := t.Context()
			svc := startQuota(t, filepath.Join(t.TempDir(), "platform.db"), policy, domain.ClusterCapacity{})
			x := submit(t, svc, "X", 5)
			y := submit(t, svc, "Y", 1)
			for _, task := range []domain.Task{x, y} {
				requireQueued(t, task, domain.QueueReason{Kind: domain.InsufficientTotal, MaxNodeAllocatable: new(0)})
			}
			if err := svc.UpdateCapacity(ctx, observedNodes); err != nil {
				t.Fatal(err)
			}
			remaining := 5
			if policy == domain.StrictFIFO {
				remaining = 6
				requireQueued(t, getTask(t, svc, y.ID), domain.QueueReason{Kind: domain.BlockedByHead, TotalFree: 6, MaxNodeAllocatable: new(4)})
			} else if got := getTask(t, svc, y.ID); got.Status != domain.Running || got.Round != 1 {
				t.Fatalf("Y after capacity change = %+v, want admitted in round 1", got)
			}
			requireQueued(t, getTask(t, svc, x.ID), domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: remaining, MaxNodeAllocatable: new(4)})
			_, err := svc.Submit(ctx, "oversized", 5)
			if limit, ok := errors.AsType[*service.LimitExceededError](err); !ok || limit.Limit != 4 {
				t.Fatalf("oversized submission = %v, want limit 4", err)
			}
			if changed, err := svc.Cancel(ctx, x.ID); err != nil || !changed.Changed || changed.Task.Status != domain.Canceled {
				t.Fatalf("cancel queued head = %+v, %v", changed, err)
			}
			if got := getTask(t, svc, y.ID); got.Status != domain.Running || got.Round != 1 {
				t.Fatalf("Y = %+v", got)
			}
		})
	}
}

func TestQuotaDropAndRecoveryDoNotInterruptAdmittedTasks(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := startQuota(t, path, domain.RunnableFirst, observedNodes)
	a, b, c := submit(t, svc, "A", 4), submit(t, svc, "B", 2), submit(t, svc, "C", 4)
	for _, capacity := range []domain.ClusterCapacity{{Nodes: observedNodes.Nodes[:1]}, observedNodes} {
		if err := svc.UpdateCapacity(ctx, capacity); err != nil {
			t.Fatal(err)
		}
		got, err := svc.QuotaCluster(ctx)
		if err != nil || got.Admitted != 6 || got.Remaining() != 0 {
			t.Fatalf("quota=%+v, %v", got, err)
		}
		for _, task := range []domain.Task{a, b} {
			if after := getTask(t, svc, task.ID); !reflect.DeepEqual(after, task) {
				t.Fatalf("changed %+v to %+v", task, after)
			}
		}
		requireQueued(t, getTask(t, svc, c.ID), domain.QueueReason{Kind: domain.InsufficientTotal, MaxNodeAllocatable: new(capacity.MaxNodeAllocatable())})
		servicetest.CheckQuotaInvariants(t, svc)
	}

	var enqueued []string
	svc.SetTaskEnqueuer(func(id string) { enqueued = append(enqueued, id) })
	done := domain.TaskObservation{Job: &domain.ObservedJob{UID: "job-A", Round: 1, Result: domain.Completed, Protected: true}}
	before := servicetest.ReadSnapshot(t, svc)
	servicetest.InjectWriteFailure(t, path, eventFault("C", domain.Admitted).trigger, func() error {
		action, err := svc.SyncTask(ctx, a.ID, done)
		if action != (domain.TaskAction{}) {
			t.Errorf("cluster action on rollback: %+v", action)
		}
		return err
	})
	if len(enqueued) != 0 || !reflect.DeepEqual(servicetest.ReadSnapshot(t, svc), before) {
		t.Fatal("failed admission of C did not roll back completion of A")
	}
	for range 2 {
		if action, err := svc.SyncTask(ctx, a.ID, done); err != nil || action.Kind != domain.RemoveProtection {
			t.Fatalf("after commit: %+v, %v", action, err)
		}
		servicetest.CheckQuotaInvariants(t, svc)
	}
	tasks := listTasks(t, svc)
	if tasks[0].Status != domain.Completed || tasks[1].Status != domain.Running || tasks[2].Status != domain.Running ||
		!tasks[2].AdmittedAt.Equal(*tasks[0].EndedAt) || !reflect.DeepEqual(enqueued, []string{c.ID}) {
		t.Fatalf("completion and admission: %+v, enqueued %v", tasks, enqueued)
	}
	if view, err := svc.QuotaCluster(ctx); err != nil || view.Admitted != 6 || view.Remaining() != 0 {
		t.Fatalf("after admitting C: %+v, %v", view, err)
	}
}

func TestQuotaAdmissionRollbackAndRetryAfterMaxNodeChange(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := startQuota(t, path, domain.RunnableFirst, domain.ClusterCapacity{})
	submit(t, svc, "A", 3)
	submit(t, svc, "B", 3)
	small := observedNodes.Nodes[0]
	if err := svc.UpdateCapacity(ctx, domain.ClusterCapacity{Nodes: []domain.ObservedNode{small, small, small}}); err != nil {
		t.Fatal(err)
	}
	var queued []string
	svc.SetTaskEnqueuer(func(id string) { queued = append(queued, id) })
	before := servicetest.ReadSnapshot(t, svc)
	servicetest.InjectWriteFailure(t, path, eventFault("B", domain.Admitted).trigger, func() error { return svc.UpdateCapacity(ctx, observedNodes) })
	if got := servicetest.ReadSnapshot(t, svc); len(queued) != 0 || !reflect.DeepEqual(got, before) {
		t.Fatalf("rollback changed snapshot: %+v", got)
	}
	servicetest.CheckQuotaInvariants(t, svc)
	if err := svc.UpdateCapacity(ctx, observedNodes); err != nil {
		t.Fatal(err)
	}
	tasks := listTasks(t, svc)
	if !reflect.DeepEqual(queued, []string{tasks[0].ID, tasks[1].ID}) {
		t.Fatalf("capacity retry enqueued %v", queued)
	}
	for _, task := range tasks {
		events, err := svc.TaskEvents(ctx, task.ID)
		if err != nil || len(events) != 2 || task.Round != 1 || task.Status != domain.Running {
			t.Fatalf("retry = %+v, events %+v, %v", task, events, err)
		}
	}
	servicetest.CheckQuotaInvariants(t, svc)
}

func TestConcurrentQuotaSubmissionsDuringCapacityChange(t *testing.T) {
	ctx := t.Context()
	svc := startQuota(t, filepath.Join(t.TempDir(), "platform.db"), domain.RunnableFirst, domain.ClusterCapacity{})
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Go(func() {
		<-start
		if err := svc.UpdateCapacity(ctx, observedNodes); err != nil {
			t.Error(err)
		}
	})
	for range 20 {
		wg.Go(func() {
			<-start
			if _, err := svc.Submit(ctx, "task", 1); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	page, err := svc.TaskPage(ctx, domain.TaskQuery{Page: 1, PageSize: 20, Sort: domain.SortSubmitted})
	if err != nil || page.StatusCounts[domain.Running] != 6 || page.StatusCounts[domain.Queued] != 14 {
		t.Fatalf("concurrent admissions: %v, %v", page.StatusCounts, err)
	}
	servicetest.CheckQuotaInvariants(t, svc)
}

func TestQuotaSubmissionUsesLatestObservationDuringRetry(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := startQuota(t, path, domain.RunnableFirst, domain.ClusterCapacity{Nodes: observedNodes.Nodes[1:2]})
	submit(t, svc, "A", 4)
	b := submit(t, svc, "B", 2)
	resized := domain.ClusterCapacity{Nodes: []domain.ObservedNode{
		{Name: "n1", Ready: true, Eligible: true, AllocatableGPUs: 3},
		{Name: "n2", Ready: true, Eligible: true, AllocatableGPUs: 3},
	}}
	servicetest.InjectWriteFailure(t, path, eventFault("B", domain.Admitted).trigger, func() error { return svc.UpdateCapacity(ctx, resized) })
	_, err := svc.Submit(ctx, "oversized", 4)
	if limit, ok := errors.AsType[*service.LimitExceededError](err); !ok || limit.Limit != 3 {
		t.Fatalf("submission during retry: %v, want limit 3", err)
	}
	c := submit(t, svc, "C", 1)
	requireQueued(t, c, domain.QueueReason{Kind: domain.InsufficientTotal, MaxNodeAllocatable: new(3)})
	if got := getTask(t, svc, b.ID); got.Status != domain.Running {
		t.Fatalf("B: %+v", got)
	}
	servicetest.CheckQuotaInvariants(t, svc)
}

func TestFailedCapacityDropCannotAdmitUsingOldQuota(t *testing.T) {
	svc := startQuota(t, filepath.Join(t.TempDir(), "platform.db"), domain.RunnableFirst, observedNodes)
	submit(t, svc, "A", 4)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := svc.UpdateCapacity(ctx, domain.ClusterCapacity{Nodes: observedNodes.Nodes[:1]}); err == nil {
		t.Fatal("expected canceled transaction")
	}
	requireQueued(t, submit(t, svc, "B", 1), domain.QueueReason{Kind: domain.InsufficientTotal, MaxNodeAllocatable: new(2)})
	servicetest.CheckQuotaInvariants(t, svc)
}
