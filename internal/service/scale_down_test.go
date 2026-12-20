package service_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

func submitAndCheck(t *testing.T, svc *service.Service, name string, gpus int) domain.Task {
	t.Helper()
	task := submit(t, svc, name, gpus)
	servicetest.CheckInvariants(t, svc, domain.RunnableFirst)
	return task
}

func completeAndCheck(t *testing.T, svc *service.Service, task domain.Task) {
	t.Helper()
	completeTask(t, svc, task, fixedTime)
	servicetest.CheckInvariants(t, svc, domain.RunnableFirst)
}

func requireTopologyConflict(t *testing.T, err error, changes []domain.NodeCapacityChange, violations []service.TopologyViolation) {
	t.Helper()
	conflict, ok := errors.AsType[*service.TopologyConflictError](err)
	if !ok {
		t.Fatalf("expected a topology conflict, got %v", err)
	}
	if !reflect.DeepEqual(conflict.Changes, changes) {
		t.Errorf("changes = %+v, want %+v", conflict.Changes, changes)
	}
	if !reflect.DeepEqual(conflict.Violations, violations) {
		t.Errorf("violations = %+v, want %+v", conflict.Violations, violations)
	}
}

func TestScaleDownRejectedWithoutChanges(t *testing.T) {
	seedQueue := func(t *testing.T, svc *service.Service) (domain.Task, domain.Task, domain.Task) {
		t.Helper()
		p := submitAndCheck(t, svc, "P", 1)
		q := submitAndCheck(t, svc, "Q", 2)
		x := submitAndCheck(t, svc, "X", 4)
		requirePlacement(t, p, "node-b", 0)
		requirePlacement(t, q, "node-a", 0, 1)
		requireQueued(t, x, domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 3})
		return p, q, x
	}
	for _, tc := range []struct {
		name    string
		nodes   string
		changes []domain.NodeCapacityChange
		seed    func(*testing.T, *service.Service) []service.TopologyViolation
	}{
		{
			name:    "occupied high slot despite enough capacity",
			nodes:   "node-a:3,node-b:2",
			changes: []domain.NodeCapacityChange{{Name: "node-a", Before: 4, After: 3}},
			seed: func(t *testing.T, svc *service.Service) []service.TopologyViolation {
				submitAndCheck(t, svc, "P", 2)
				t1 := submitAndCheck(t, svc, "T1", 2)
				t2 := submitAndCheck(t, svc, "T2", 2)
				completeAndCheck(t, svc, t1)
				requirePlacement(t, t2, "node-a", 2, 3)
				return []service.TopologyViolation{{
					TaskID: t2.ID, TaskName: "T2", Status: domain.Running,
					Placement: domain.Placement{NodeName: "node-a", SlotNumbers: []int{2, 3}},
					Reason:    service.OccupiesRemovedSlots, RemovedSlots: []int{3},
				}}
			},
		},
		{
			name:    "report tasks by first occupied slot after reuse",
			nodes:   "node-a:2,node-b:2",
			changes: []domain.NodeCapacityChange{{Name: "node-a", Before: 4, After: 2}},
			seed: func(t *testing.T, svc *service.Service) []service.TopologyViolation {
				submitAndCheck(t, svc, "P", 2)
				t1 := submitAndCheck(t, svc, "T1", 1)
				t2 := submitAndCheck(t, svc, "T2", 2)
				completeAndCheck(t, svc, t1)
				t3 := submitAndCheck(t, svc, "T3", 2)
				// T3 reuses slot 0, so it precedes T2 despite its larger ID.
				requirePlacement(t, t3, "node-a", 0, 3)
				requirePlacement(t, t2, "node-a", 1, 2)
				return []service.TopologyViolation{
					{
						TaskID: t3.ID, TaskName: "T3", Status: domain.Running,
						Placement: domain.Placement{NodeName: "node-a", SlotNumbers: []int{0, 3}},
						Reason:    service.OccupiesRemovedSlots, RemovedSlots: []int{3},
					},
					{
						TaskID: t2.ID, TaskName: "T2", Status: domain.Running,
						Placement: domain.Placement{NodeName: "node-a", SlotNumbers: []int{1, 2}},
						Reason:    service.OccupiesRemovedSlots, RemovedSlots: []int{2},
					},
				}
			},
		},
		{
			name:    "only the queued request exceeds the limit",
			nodes:   "node-a:2,node-b:2",
			changes: []domain.NodeCapacityChange{{Name: "node-a", Before: 4, After: 2}},
			seed: func(t *testing.T, svc *service.Service) []service.TopologyViolation {
				_, _, x := seedQueue(t, svc)
				return []service.TopologyViolation{{
					TaskID: x.ID, TaskName: "X", Status: domain.Queued,
					Reason: service.ExceedsNewLimit, RequestedGPUs: 4, Limit: 2,
				}}
			},
		},
		{
			name:  "all affected tasks once each",
			nodes: "node-a:1",
			changes: []domain.NodeCapacityChange{
				{Name: "node-a", Before: 4, After: 1}, {Name: "node-b", Before: 2},
			},
			seed: func(t *testing.T, svc *service.Service) []service.TopologyViolation {
				p, q, x := seedQueue(t, svc)
				return []service.TopologyViolation{
					{
						TaskID: q.ID, TaskName: "Q", Status: domain.Running,
						Placement: domain.Placement{NodeName: "node-a", SlotNumbers: []int{0, 1}},
						Reason:    service.OccupiesRemovedSlots, RemovedSlots: []int{1},
					},
					{
						TaskID: p.ID, TaskName: "P", Status: domain.Running,
						Placement: domain.Placement{NodeName: "node-b", SlotNumbers: []int{0}},
						Reason:    service.OccupiesRemovedSlots, RemovedSlots: []int{0},
					},
					{
						TaskID: x.ID, TaskName: "X", Status: domain.Queued,
						Reason: service.ExceedsNewLimit, RequestedGPUs: 4, Limit: 1,
					},
				}
			},
		},
		{
			name:  "rename occupied node",
			nodes: "node-a:4,node-z:2",
			changes: []domain.NodeCapacityChange{
				{Name: "node-b", Before: 2}, {Name: "node-z", After: 2},
			},
			seed: func(t *testing.T, svc *service.Service) []service.TopologyViolation {
				submitAndCheck(t, svc, "A", 4)
				b := submitAndCheck(t, svc, "B", 2)
				return []service.TopologyViolation{{
					TaskID: b.ID, TaskName: "B", Status: domain.Running,
					Placement: domain.Placement{NodeName: "node-b", SlotNumbers: []int{0, 1}},
					Reason:    service.OccupiesRemovedSlots, RemovedSlots: []int{0, 1},
				}}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			p := startPlatform(t, path, nil, servicetest.WithTaskIDs())
			servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
			violations := tc.seed(t, p.svc)
			before := servicetest.ReadSnapshot(t, p.svc)
			p.checkAndClose()

			err := requireRejectedRestart(t, path, before, domain.RunnableFirst, "--nodes="+tc.nodes)
			requireTopologyConflict(t, err, tc.changes, violations)
			restored := startPlatform(t, path, nil)
			servicetest.CheckInvariants(t, restored.svc, domain.RunnableFirst)
			requireUnchanged(t, restored.svc, before)
		})
	}
}

func TestScaleDownAppliesChanges(t *testing.T) {
	for _, tc := range []struct {
		name  string
		nodes string
		seed  func(*testing.T, *service.Service) servicetest.Snapshot
		limit int
	}{
		{
			name:  "delete idle node and recompute queue reason without changing history",
			nodes: "node-a:4",
			seed: func(t *testing.T, svc *service.Service) servicetest.Snapshot {
				t1 := submitAndCheck(t, svc, "T1", 2)
				t2 := submitAndCheck(t, svc, "T2", 2)
				t3 := submitAndCheck(t, svc, "T3", 2)
				completeAndCheck(t, svc, t1)
				completeAndCheck(t, svc, t2)
				x := submitAndCheck(t, svc, "X", 4)
				requireQueued(t, x, domain.QueueReason{Kind: domain.Fragmented, TotalFree: 4, MaxNodeFree: 2})
				requirePlacement(t, t3, "node-a", 2, 3)
				want := servicetest.ReadSnapshot(t, svc)
				slots := domain.EventDetails{NodeName: "node-b", SlotNumbers: []int{0, 1}}
				for _, event := range want.History[t1.ID][1:] {
					if !reflect.DeepEqual(event.Details, slots) {
						t.Fatalf("T1 %s details = %+v, want %+v", event.Kind, event.Details, slots)
					}
				}
				want.Nodes = want.Nodes[:1]
				want.Tasks[3].QueueReason = &domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 2}
				return want
			},
			limit: 4,
		},
		{
			name:  "shrink, expand and add nodes together",
			nodes: "node-a:2,node-b:3,node-c:1",
			seed: func(t *testing.T, svc *service.Service) servicetest.Snapshot {
				p := submitAndCheck(t, svc, "P", 1)
				q := submitAndCheck(t, svc, "Q", 2)
				want := servicetest.ReadSnapshot(t, svc)
				want.Nodes = []domain.NodeOccupancy{
					{Name: "node-a", Capacity: 2, Slots: []domain.Slot{
						{Number: 0, TaskID: q.ID}, {Number: 1, TaskID: q.ID},
					}},
					{Name: "node-b", Capacity: 3, Free: 2, Slots: []domain.Slot{
						{Number: 0, TaskID: p.ID}, {Number: 1}, {Number: 2},
					}},
					{Name: "node-c", Capacity: 1, Free: 1, Slots: []domain.Slot{{Number: 0}}},
				}
				return want
			},
			limit: 3,
		},
		{
			name:  "rename idle node",
			nodes: "node-a:4,node-z:2",
			seed: func(t *testing.T, svc *service.Service) servicetest.Snapshot {
				a := submitAndCheck(t, svc, "A", 4)
				requirePlacement(t, a, "node-a", 0, 1, 2, 3)
				want := servicetest.ReadSnapshot(t, svc)
				want.Nodes[1].Name = "node-z"
				return want
			},
			limit: 4,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			p := startPlatform(t, path, nil, servicetest.WithTaskIDs())
			servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
			want := tc.seed(t, p.svc)
			p.checkAndClose()

			restarted := startPlatform(t, path, []string{"--nodes=" + tc.nodes}, servicetest.WithTaskIDs(10))
			servicetest.CheckInvariants(t, restarted.svc, domain.RunnableFirst)
			before := servicetest.ReadSnapshot(t, restarted.svc)
			if !reflect.DeepEqual(before, want) {
				t.Fatalf("after restart = %+v, want %+v", before, want)
			}
			_, err := restarted.svc.Submit(t.Context(), "too large", int64(tc.limit+1))
			if exceeded, ok := errors.AsType[*service.LimitExceededError](err); !ok || exceeded.Limit != tc.limit {
				t.Fatalf("oversized request returned %v, want limit %d", err, tc.limit)
			}
			requireUnchanged(t, restarted.svc, before)
			servicetest.CheckInvariants(t, restarted.svc, domain.RunnableFirst)
		})
	}
}
