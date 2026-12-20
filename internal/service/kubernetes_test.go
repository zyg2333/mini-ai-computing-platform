package service_test

import (
	"errors"
	"path/filepath"
	"reflect"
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
	if err := restarted.Start(t.Context(), domain.ModeSim, domain.Topology{"x": 1}); !errors.Is(err, service.ErrModeMismatch) {
		t.Fatalf("Start in sim mode returned %v, want mode mismatch", err)
	}
	servicetest.CheckInvariants(t, restarted, domain.RunnableFirst)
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

func TestQuotaClusterCountsRunningTasksAndNeverGoesNegative(t *testing.T) {
	p := startPlatform(t, "", nil)
	defer p.checkAndClose()
	for _, request := range []struct {
		name string
		gpus int
	}{{"A", 4}, {"B", 2}, {"C", 1}} {
		if _, err := p.svc.Submit(t.Context(), request.name, request.gpus); err != nil {
			t.Fatal(err)
		}
	}
	small := domain.ClusterCapacity{Nodes: []domain.ObservedNode{{Name: "n", Ready: true, AllocatableGPUs: 2, Eligible: true}}}
	if err := p.svc.UpdateCapacity(t.Context(), small); err != nil {
		t.Fatal(err)
	}
	got, err := p.svc.QuotaCluster(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// A and B are running, C is queued.
	if got.Admitted != 6 || got.Remaining() != 0 {
		t.Fatalf("admitted %d, remaining %d, want 6 and 0", got.Admitted, got.Remaining())
	}
}
