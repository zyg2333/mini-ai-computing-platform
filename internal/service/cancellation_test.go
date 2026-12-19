package service_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

func cancelTask(t *testing.T, svc *service.Service, task domain.Task, at time.Time) {
	t.Helper()
	result, err := svc.Cancel(t.Context(), task.ID)
	want := task
	want.Status, want.EndedAt = domain.Canceled, &at
	want.Placement, want.QueueReason = nil, nil
	requireTaskChanged(t, svc, want, result, err)
}

func TestCancelAfterCompletionReleasesSlotsOnlyOnce(t *testing.T) {
	svc := startTasks(t, "", servicetest.WithTaskIDs(), withAdvancingClock(fixedTime))
	a := submit(t, svc, "A", 4)
	b := submit(t, svc, "B", 2)
	c := submit(t, svc, "C", 1)
	requireQueued(t, c, domain.QueueReason{Kind: domain.InsufficientTotal})
	if result, err := svc.Complete(t.Context(), a.ID); err != nil || !result.Changed {
		t.Fatalf("complete A = %+v, %v, want changed", result, err)
	}
	c = getTask(t, svc, c.ID)
	requirePlacement(t, c, "node-a", 0)

	at := fixedTime.Add(5 * time.Second)
	cancelTask(t, svc, c, at)
	after := servicetest.ReadSnapshot(t, svc)
	requireTotalFree(t, after.Nodes, 4)
	if got := getTask(t, svc, b.ID); !reflect.DeepEqual(got, b) {
		t.Errorf("B changed: %+v, want %+v", got, b)
	}
	slots := domain.EventDetails{NodeName: "node-a", SlotNumbers: []int{0}}
	want := []domain.TaskEvent{
		{Kind: domain.Submitted, OccurredAt: c.SubmittedAt, Details: domain.EventDetails{Name: "C", RequestedGPUs: 1}},
		{Kind: domain.Admitted, OccurredAt: fixedTime.Add(4 * time.Second), Details: slots},
		{Kind: domain.TaskCanceled, OccurredAt: at, Details: slots},
	}
	if got := after.History[c.ID]; !reflect.DeepEqual(got, want) {
		t.Errorf("C events = %+v, want %+v", got, want)
	}

	repeated, err := svc.Cancel(t.Context(), c.ID)
	if err != nil || repeated.Changed {
		t.Fatalf("repeat cancellation = %+v, %v, want unchanged", repeated, err)
	}
	if got := getTask(t, svc, c.ID); !reflect.DeepEqual(repeated.Task, got) {
		t.Errorf("repeat cancellation returned %+v, stored %+v", repeated.Task, got)
	}
	requireUnchanged(t, svc, after)
}

func TestCancelRunningTaskAdmitsWaitingTaskAtTheSameTime(t *testing.T) {
	svc := startTasks(t, "", servicetest.WithTaskIDs(), withAdvancingClock(fixedTime))
	a := submit(t, svc, "A", 4)
	b := submit(t, svc, "B", 2)
	c := submit(t, svc, "C", 1)
	requirePlacement(t, a, "node-a", 0, 1, 2, 3)
	requirePlacement(t, b, "node-b", 0, 1)
	requireQueued(t, c, domain.QueueReason{Kind: domain.InsufficientTotal})

	at := fixedTime.Add(4 * time.Second)
	cancelTask(t, svc, a, at)
	c = getTask(t, svc, c.ID)
	requirePlacement(t, c, "node-a", 0)
	requireAdmittedAt(t, c, at)
	after := servicetest.ReadSnapshot(t, svc)
	requireTotalFree(t, after.Nodes, 3)
	want := domain.TaskEvent{
		Kind: domain.TaskCanceled, OccurredAt: at,
		Details: domain.EventDetails{NodeName: "node-a", SlotNumbers: []int{0, 1, 2, 3}},
	}
	if got := after.History[a.ID]; len(got) != 3 || !reflect.DeepEqual(got[2], want) {
		t.Errorf("A events = %+v, want final event %+v", got, want)
	}
}

func TestCancelQueueHead(t *testing.T) {
	for _, policy := range []domain.QueuePolicy{domain.StrictFIFO, domain.RunnableFirst} {
		t.Run(string(policy), func(t *testing.T) {
			args := []string{"--queue-policy=" + string(policy)}
			svc := startPlatform(t, "", args, servicetest.WithTaskIDs(), withAdvancingClock(fixedTime)).svc
			requirePlacement(t, submit(t, svc, "A", 4), "node-a", 0, 1, 2, 3)
			requirePlacement(t, submit(t, svc, "B", 1), "node-b", 0)
			d := submit(t, svc, "D", 2)
			requireQueued(t, d, domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 1})
			e := submit(t, svc, "E", 1)
			if policy == domain.StrictFIFO {
				requireQueued(t, e, domain.QueueReason{Kind: domain.BlockedByHead})
			} else {
				requirePlacement(t, e, "node-b", 1)
			}
			wantHistory := servicetest.ReadSnapshot(t, svc).History

			at := fixedTime.Add(5 * time.Second)
			cancelTask(t, svc, d, at)
			requirePlacement(t, getTask(t, svc, e.ID), "node-b", 1)
			after := servicetest.ReadSnapshot(t, svc)
			requireTotalFree(t, after.Nodes, 0)
			wantHistory[d.ID] = []domain.TaskEvent{
				{Kind: domain.Submitted, OccurredAt: d.SubmittedAt, Details: domain.EventDetails{Name: "D", RequestedGPUs: 2}},
				{Kind: domain.TaskCanceled, OccurredAt: at},
			}
			if policy == domain.StrictFIFO {
				wantHistory[e.ID] = append(wantHistory[e.ID], domain.TaskEvent{
					Kind: domain.Admitted, OccurredAt: at, Details: domain.EventDetails{NodeName: "node-b", SlotNumbers: []int{1}},
				})
			}
			if !reflect.DeepEqual(after.History, wantHistory) {
				t.Errorf("events after canceling D = %+v, want %+v", after.History, wantHistory)
			}
		})
	}
}

func TestCancelAndCompleteRejectConflictingTerminalStates(t *testing.T) {
	svc := startTasks(t, "", servicetest.WithTaskIDs())
	a := submit(t, svc, "A", 4)
	submit(t, svc, "B", 2)
	c := submit(t, svc, "C", 1)
	if result, err := svc.Complete(t.Context(), a.ID); err != nil || !result.Changed {
		t.Fatalf("complete A = %+v, %v, want changed", result, err)
	}

	before := servicetest.ReadSnapshot(t, svc)
	_, err := svc.Cancel(t.Context(), a.ID)
	want := service.StateConflictError{ID: a.ID, Status: domain.Completed, Operation: service.OperationCancel}
	requireStateConflict(t, err, want, "取消")
	requireUnchanged(t, svc, before)

	c = getTask(t, svc, c.ID)
	requirePlacement(t, c, "node-a", 0)
	cancelTask(t, svc, c, fixedTime)
	before = servicetest.ReadSnapshot(t, svc)
	_, err = svc.Complete(t.Context(), c.ID)
	want = service.StateConflictError{ID: c.ID, Status: domain.Canceled, Operation: service.OperationComplete}
	requireStateConflict(t, err, want, "完成")
	requireUnchanged(t, svc, before)
}

func TestCancelRequiresExactTaskID(t *testing.T) {
	testEndRequiresExactTaskID(t, (*service.Service).Cancel)
}
