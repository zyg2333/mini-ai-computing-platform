package service_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

func requireTotalFree(t *testing.T, nodes []domain.NodeOccupancy, want int) {
	t.Helper()
	total := 0
	for _, node := range nodes {
		total += node.Free
	}
	if total != want {
		t.Errorf("free slots = %d, want %d", total, want)
	}
}

func TestCompleteReleasesSlotsAndAdmitsWaitingTask(t *testing.T) {
	// A second completion must preserve the first end time even as the clock advances.
	svc := startTasks(t, "", servicetest.WithTaskIDs(), withAdvancingClock(fixedTime))
	a := submit(t, svc, "A", 4)
	b := submit(t, svc, "B", 2)
	c := submit(t, svc, "C", 1)
	requirePlacement(t, a, "node-a", 0, 1, 2, 3)
	requirePlacement(t, b, "node-b", 0, 1)
	requireQueued(t, c, domain.QueueReason{Kind: domain.InsufficientTotal})
	bHistory := events(t, svc, b.ID)

	result, err := svc.Complete(t.Context(), a.ID)
	if err != nil || !result.Changed {
		t.Fatalf("complete A = %+v, %v, want changed", result, err)
	}
	want := a
	endedAt := fixedTime.Add(4 * time.Second)
	want.Status, want.EndedAt, want.Placement = domain.Completed, &endedAt, nil
	stored := getTask(t, svc, a.ID)
	if !reflect.DeepEqual(result.Task, want) || !reflect.DeepEqual(stored, want) {
		t.Errorf("completed A = %+v, stored %+v, want %+v", result.Task, stored, want)
	}
	requirePlacement(t, getTask(t, svc, c.ID), "node-a", 0)
	after := snapshot(t, svc)
	if got := after.tasks[1]; !reflect.DeepEqual(got, b) || !reflect.DeepEqual(after.history[b.ID], bHistory) {
		t.Errorf("B changed: %+v, events %+v", got, after.history[b.ID])
	}
	requireTotalFree(t, after.nodes, 3)
	slots := domain.EventDetails{NodeName: "node-a", SlotNumbers: []int{0, 1, 2, 3}}
	wantHistory := []domain.TaskEvent{
		{Kind: domain.Submitted, OccurredAt: a.SubmittedAt, Details: domain.EventDetails{Name: "A", RequestedGPUs: 4}},
		{Kind: domain.Admitted, OccurredAt: a.SubmittedAt, Details: slots},
		{Kind: domain.TaskCompleted, OccurredAt: endedAt, Details: slots},
	}
	if got := after.history[a.ID]; !reflect.DeepEqual(got, wantHistory) {
		t.Errorf("A events = %+v, want %+v", got, wantHistory)
	}

	repeated, err := svc.Complete(t.Context(), a.ID)
	if err != nil || repeated.Changed {
		t.Fatalf("repeat completion = %+v, %v, want unchanged", repeated, err)
	}
	if got := getTask(t, svc, a.ID); !reflect.DeepEqual(repeated.Task, got) {
		t.Errorf("repeat completion returned %+v, stored %+v", repeated.Task, got)
	}
	requireUnchanged(t, svc, after)
}

func TestCompleteAdmitsMultipleTasksAtTheSameTime(t *testing.T) {
	start := fixedTime.Add(time.Hour)
	svc := startTasks(t, "", servicetest.WithTaskIDs(), withAdvancingClock(start))
	a := submit(t, svc, "A", 4)
	b := submit(t, svc, "B", 2)
	c := submit(t, svc, "C", 1)
	d := submit(t, svc, "D", 2)
	e := submit(t, svc, "E", 2)
	for _, task := range []domain.Task{c, d, e} {
		requireQueued(t, task, domain.QueueReason{Kind: domain.InsufficientTotal})
	}

	// Startup and five submissions consume the first six ticks.
	at := start.Add(6 * time.Second)
	result, err := svc.Complete(t.Context(), a.ID)
	if err != nil || !result.Changed {
		t.Fatalf("complete A = %+v, %v, want changed", result, err)
	}
	requireAdmittedAt(t, result.Task, start.Add(time.Second))
	if result.Task.EndedAt == nil || *result.Task.EndedAt != at {
		t.Errorf("A ended at %v, want %v", result.Task.EndedAt, at)
	}
	if got := getTask(t, svc, b.ID); !reflect.DeepEqual(got, b) {
		t.Errorf("B changed: %+v, want %+v", got, b)
	}
	c = getTask(t, svc, c.ID)
	d = getTask(t, svc, d.ID)
	requirePlacement(t, c, "node-a", 0)
	requirePlacement(t, d, "node-a", 1, 2)
	requireAdmittedAt(t, c, at)
	requireAdmittedAt(t, d, at)
	requireQueued(t, getTask(t, svc, e.ID), domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 1})
	for _, task := range []domain.Task{a, c, d} {
		history := events(t, svc, task.ID)
		if got := history[len(history)-1].OccurredAt; got != at {
			t.Errorf("%s last event at %v, want %v", task.Name, got, at)
		}
	}
	requireSubmittedAt(t, submit(t, svc, "F", 2), at.Add(time.Second))
}

func requireStateConflict(t *testing.T, err error, want service.StateConflictError, operationName string) {
	t.Helper()
	conflict, ok := errors.AsType[*service.StateConflictError](err)
	if !ok || *conflict != want {
		t.Errorf("error = %#v, want %+v", err, want)
		return
	}
	msg := err.Error()
	if !strings.Contains(msg, string(want.Status)) || !strings.Contains(msg, operationName) ||
		strings.Contains(msg, string(want.Operation)) {
		t.Errorf("conflict message %q should include %q and %q and omit %q", msg, want.Status, operationName, want.Operation)
	}
}

func TestCompleteQueuedTaskReportsConflict(t *testing.T) {
	svc := startTasks(t, "", servicetest.WithTaskIDs())
	submit(t, svc, "A", 4)
	submit(t, svc, "B", 2)
	c := submit(t, svc, "C", 1)
	requireQueued(t, c, domain.QueueReason{Kind: domain.InsufficientTotal})
	before := snapshot(t, svc)

	_, err := svc.Complete(t.Context(), c.ID)
	want := service.StateConflictError{ID: c.ID, Status: domain.Queued, Operation: service.OperationComplete}
	requireStateConflict(t, err, want, "完成")
	requireUnchanged(t, svc, before)
}

func TestCompleteRequiresExactTaskID(t *testing.T) {
	testEndRequiresExactTaskID(t, (*service.Service).Complete)
}

func testEndRequiresExactTaskID(t *testing.T, end func(*service.Service, context.Context, string) (service.TaskChange, error)) {
	t.Helper()
	const id = "9d58a71a-76d6-49c9-8144-74a9054e33b6"
	ids := []string{id, "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003"}
	svc := startTasks(t, "", service.WithIDGenerator(func() (string, error) {
		next := ids[0]
		ids = ids[1:]
		return next, nil
	}))
	if a := submit(t, svc, "A", 4); a.ID != id {
		t.Fatalf("A has ID %q, want %q", a.ID, id)
	}
	submit(t, svc, "B", 2)
	submit(t, svc, "C", 1)
	before := snapshot(t, svc)

	for _, key := range []string{
		"00000000-0000-4000-8000-000000000004",
		strings.ToUpper(id), strings.ReplaceAll(id, "-", ""),
	} {
		_, err := end(svc, t.Context(), key)
		if missing, ok := errors.AsType[*service.TaskNotFoundError](err); !ok || missing.ID != key {
			t.Errorf("end %q returned %T: %v, want task not found", key, err, err)
		}
		requireUnchanged(t, svc, before)
	}
}
