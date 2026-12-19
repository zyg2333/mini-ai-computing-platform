package bench_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/bench"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func TestHandCasesMatchOnline(t *testing.T) {
	topology := domain.Topology{"node-a": 4, "node-b": 2}
	for _, c := range handCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			checkOnlineAdmissions(t, topology, c.tasks())
		})
	}
}

func checkOnlineAdmissions(t *testing.T, topology domain.Topology, workload []bench.Task) {
	t.Helper()
	for _, queue := range []domain.QueuePolicy{domain.StrictFIFO, domain.RunnableFirst} {
		for _, placement := range []domain.PlacementPolicy{domain.BestFit, domain.FirstFit} {
			t.Run(string(queue)+"/"+string(placement), func(t *testing.T) {
				policies := domain.SchedulingPolicies{Queue: queue, Placement: placement}
				online := replayOnline(t, topology, policies, workload)
				result, err := bench.Run(topology, policies, workload)
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Tasks) != len(workload) || len(online) != len(workload) {
					t.Fatalf("%d tasks: benchmark returned %d, online returned %d", len(workload), len(result.Tasks), len(online))
				}
				for i, got := range result.Tasks {
					want := online[i]
					if got.AdmittedAt != want.AdmittedAt || got.NodeName != want.NodeName || !slices.Equal(got.SlotNumbers, want.SlotNumbers) {
						t.Errorf("task %d: benchmark @%v %+v, online @%v %+v", i+1, got.AdmittedAt, got.Placement, want.AdmittedAt, want.Placement)
					}
				}
			})
		}
	}
}

func replayOnline(t *testing.T, topology domain.Topology, policies domain.SchedulingPolicies, workload []bench.Task) []bench.TaskResult {
	t.Helper()
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "platform.db"), store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	epoch := time.Unix(0, 0).UTC()
	now := epoch
	svc := service.New(db, service.WithPolicies(policies), servicetest.WithTaskIDs(),
		service.WithClock(func() time.Time { return now }))
	if err := svc.Start(ctx, domain.ModeSim, topology); err != nil {
		t.Fatal(err)
	}

	results := make([]bench.TaskResult, len(workload))
	sequence := make(map[string]int)
	for completed := 0; completed < len(workload); {
		tasks, err := svc.ListTasks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// Input indices break completion ties in submission order, independent of query order.
		nextCompletionIndex := -1
		var nextCompletionID string
		var nextCompletionAt time.Duration
		for _, task := range tasks {
			if task.Status != domain.Running {
				continue
			}
			i, submitted := sequence[task.ID]
			if !submitted {
				t.Fatalf("running task %q was never submitted", task.ID)
			}
			if task.AdmittedAt == nil || task.Placement == nil {
				t.Fatalf("running task %d lacks admission details: %+v", i+1, task)
			}
			at := task.AdmittedAt.Sub(epoch)
			end := at + workload[i].Duration
			// A later query must not overwrite the decision observed at admission.
			current := bench.TaskResult{AdmittedAt: at, Placement: *task.Placement, CompletedAt: end}
			if previous := results[i]; previous.CompletedAt == 0 {
				results[i] = current
			} else if !reflect.DeepEqual(previous, current) {
				t.Fatalf("task %d: online admission changed from %+v to %+v", i+1, previous, current)
			}
			if nextCompletionIndex == -1 || end < nextCompletionAt || (end == nextCompletionAt && i < nextCompletionIndex) {
				nextCompletionIndex, nextCompletionID, nextCompletionAt = i, task.ID, end
			}
		}

		next := len(sequence)
		if next < len(workload) && (nextCompletionIndex == -1 || workload[next].Arrival < nextCompletionAt) {
			now = epoch.Add(workload[next].Arrival)
			task, err := svc.Submit(ctx, fmt.Sprintf("task-%d", next+1), workload[next].RequestedGPUs)
			if err != nil {
				t.Fatalf("submit task %d: %v", next+1, err)
			}
			sequence[task.ID] = next
			continue
		}
		if nextCompletionIndex == -1 {
			t.Fatalf("online events exhausted after completing %d of %d tasks", completed, len(workload))
		}
		now = epoch.Add(nextCompletionAt)
		change, err := svc.Complete(ctx, nextCompletionID)
		if err != nil || !change.Changed {
			t.Fatalf("complete task %d: changed=%t, err=%v", nextCompletionIndex+1, change.Changed, err)
		}
		completed++
	}
	return results
}
