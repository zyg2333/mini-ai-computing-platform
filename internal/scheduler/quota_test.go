package scheduler_test

import (
	"reflect"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/scheduler"
)

func TestQuotaAdmissionUsesRemainingAndSingleNodeLimit(t *testing.T) {
	task := func(id string, n int64) domain.Task {
		return domain.Task{ID: id, Status: domain.Queued, RequestedGPUs: n}
	}
	a, b, c, x := task("A", 4), task("B", 2), task("C", 1), task("X", 5)
	for _, tc := range []struct {
		name        string
		policy      domain.QueuePolicy
		admitted    int
		queue, want []domain.Task
		remaining   int
		waiting     map[string]domain.QueueReasonKind
	}{
		{"full cluster", domain.RunnableFirst, 0, []domain.Task{a, b, c}, []domain.Task{a, b}, 0, map[string]domain.QueueReasonKind{"C": domain.InsufficientTotal}},
		{"above new capacity", domain.StrictFIFO, 8, []domain.Task{a, c}, nil, 0, map[string]domain.QueueReasonKind{"A": domain.InsufficientTotal, "C": domain.InsufficientTotal}},
		{"skip oversized head", domain.RunnableFirst, 0, []domain.Task{x, c}, []domain.Task{c}, 5, map[string]domain.QueueReasonKind{"X": domain.InsufficientTotal}},
		{"only fitting tasks are blocked", domain.StrictFIFO, 3, []domain.Task{x, a, b}, nil, 3, map[string]domain.QueueReasonKind{"X": domain.InsufficientTotal, "A": domain.InsufficientTotal, "B": domain.BlockedByHead}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := domain.Quota{TotalAllocatable: 6, MaxNodeAllocatable: 4, Admitted: tc.admitted}
			got := scheduler.ScheduleQuota(q, tc.queue, tc.policy)
			if !reflect.DeepEqual(got.Admissions, tc.want) || len(got.Reasons) != len(tc.waiting) {
				t.Fatalf("unexpected result %+v", got)
			}
			for id, kind := range tc.waiting {
				want := &domain.QueueReason{Kind: kind, TotalFree: tc.remaining, MaxNodeAllocatable: new(4)}
				if !reflect.DeepEqual(got.Reasons[id], want) {
					t.Errorf("%s reason %+v, want %+v", id, got.Reasons[id], want)
				}
			}
		})
	}
}
