package service_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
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

func completeTask(t *testing.T, svc *service.Service, task domain.Task, at time.Time) {
	t.Helper()
	result, err := svc.Complete(t.Context(), task.ID)
	want := task
	want.Status, want.EndedAt, want.Placement = domain.Completed, &at, nil
	requireTaskChanged(t, svc, want, result, err)
}

func requireTaskChanged(t *testing.T, svc *service.Service, want domain.Task, result service.TaskChange, err error) {
	t.Helper()
	if err != nil || !result.Changed {
		t.Fatalf("end %s = %+v, %v, want changed to %s", want.Name, result, err, want.Status)
	}
	stored := getTask(t, svc, want.ID)
	if !reflect.DeepEqual(result.Task, want) || !reflect.DeepEqual(stored, want) {
		t.Errorf("end %s returned %+v, stored %+v, want %+v", want.Name, result.Task, stored, want)
	}
}

func taskByID(t *testing.T, tasks []domain.Task, id string) domain.Task {
	t.Helper()
	for _, task := range tasks {
		if task.ID == id {
			return task
		}
	}
	t.Fatalf("task %s missing from list", id)
	return domain.Task{}
}

func completeAAndCheckAdmissionOfC(t *testing.T, svc *service.Service, a, b, c domain.Task, endedAt time.Time) servicetest.Snapshot {
	t.Helper()
	bHistory := events(t, svc, b.ID)
	completeTask(t, svc, a, endedAt)
	requirePlacement(t, getTask(t, svc, c.ID), "node-a", 0)
	after := servicetest.ReadSnapshot(t, svc)
	if got := taskByID(t, after.Tasks, b.ID); !reflect.DeepEqual(got, b) || !reflect.DeepEqual(after.History[b.ID], bHistory) {
		t.Errorf("B changed: %+v, events %+v", got, after.History[b.ID])
	}
	requireTotalFree(t, after.Nodes, 3)
	slots := domain.EventDetails{NodeName: "node-a", SlotNumbers: []int{0, 1, 2, 3}}
	wantA := []domain.TaskEvent{
		{Kind: domain.Submitted, OccurredAt: a.SubmittedAt, Details: domain.EventDetails{Name: "A", RequestedGPUs: 4}},
		{Kind: domain.Admitted, OccurredAt: a.SubmittedAt, Details: slots},
		{Kind: domain.TaskCompleted, OccurredAt: endedAt, Details: slots},
	}
	if got := after.History[a.ID]; !reflect.DeepEqual(got, wantA) {
		t.Errorf("A events = %+v, want %+v", got, wantA)
	}
	wantC := []domain.TaskEvent{
		{Kind: domain.Submitted, OccurredAt: c.SubmittedAt, Details: domain.EventDetails{Name: "C", RequestedGPUs: 1}},
		{Kind: domain.Admitted, OccurredAt: endedAt, Details: domain.EventDetails{NodeName: "node-a", SlotNumbers: []int{0}}},
	}
	if got := after.History[c.ID]; !reflect.DeepEqual(got, wantC) {
		t.Errorf("C events = %+v, want %+v", got, wantC)
	}
	return after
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

	after := completeAAndCheckAdmissionOfC(t, svc, a, b, c, fixedTime.Add(4*time.Second))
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

func fillNodesWithTwoGPUTasks(t *testing.T, svc *service.Service) (domain.Task, domain.Task, domain.Task) {
	t.Helper()
	t1 := submit(t, svc, "T1", 2)
	t2 := submit(t, svc, "T2", 2)
	t3 := submit(t, svc, "T3", 2)
	requirePlacement(t, t1, "node-b", 0, 1)
	requirePlacement(t, t2, "node-a", 0, 1)
	requirePlacement(t, t3, "node-a", 2, 3)
	return t1, t2, t3
}

func requireQueuedInQueries(t *testing.T, svc *service.Service, id string, want domain.QueueReason) {
	t.Helper()
	requireQueued(t, getTask(t, svc, id), want)
	tasks := listTasks(t, svc)
	requireQueued(t, taskByID(t, tasks, id), want)
}

func TestCompleteUpdatesQueueReasonAfterEachRelease(t *testing.T) {
	svc := startTasks(t, "", servicetest.WithTaskIDs())
	t1, t2, t3 := fillNodesWithTwoGPUTasks(t, svc)
	x := submit(t, svc, "X", 4)
	requireQueued(t, x, domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 0})

	completeTask(t, svc, t1, fixedTime)
	requireQueuedInQueries(t, svc, x.ID, domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 2})

	completeTask(t, svc, t2, fixedTime)
	requireQueuedInQueries(t, svc, x.ID, domain.QueueReason{Kind: domain.Fragmented, TotalFree: 4, MaxNodeFree: 2})

	completeTask(t, svc, t3, fixedTime)
	requirePlacement(t, getTask(t, svc, x.ID), "node-a", 0, 1, 2, 3)
	want := []domain.TaskEvent{
		{Kind: domain.Submitted, OccurredAt: fixedTime, Details: domain.EventDetails{Name: "X", RequestedGPUs: 4}},
		{Kind: domain.Admitted, OccurredAt: fixedTime, Details: domain.EventDetails{NodeName: "node-a", SlotNumbers: []int{0, 1, 2, 3}}},
	}
	if got := events(t, svc, x.ID); !reflect.DeepEqual(got, want) {
		t.Errorf("X events = %+v, want %+v", got, want)
	}
}

func TestCompleteLeavesFragmentedCapacityForNewSubmission(t *testing.T) {
	svc := startTasks(t, "", servicetest.WithTaskIDs())
	t1, t2, _ := fillNodesWithTwoGPUTasks(t, svc)
	completeTask(t, svc, t1, fixedTime)
	completeTask(t, svc, t2, fixedTime)

	x := submit(t, svc, "X", 4)
	want := domain.QueueReason{Kind: domain.Fragmented, TotalFree: 4, MaxNodeFree: 2}
	requireQueued(t, x, want)
	requireQueuedInQueries(t, svc, x.ID, want)
}

func TestCompleteRollsBackWhenAdmissionEventFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := startPlatform(t, path, nil, servicetest.WithTaskIDs(), withAdvancingClock(fixedTime)).svc
	a := submit(t, svc, "A", 4)
	b := submit(t, svc, "B", 2)
	c := submit(t, svc, "C", 1)
	requirePlacement(t, a, "node-a", 0, 1, 2, 3)
	requirePlacement(t, b, "node-b", 0, 1)
	requireQueued(t, c, domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 0})
	before := servicetest.ReadSnapshot(t, svc)

	// ABORT fails only the INSERT, leaving the service responsible for rollback.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const failure = "injected C admission failure"
	trigger := fmt.Sprintf(`
		CREATE TRIGGER fail_c_admission BEFORE INSERT ON task_events
		WHEN NEW.task_id = '%s' AND NEW.kind = '%s'
		BEGIN
			SELECT RAISE(ABORT, '%s');
		END`, c.ID, domain.Admitted, failure)
	if _, err := db.ExecContext(t.Context(), trigger); err != nil {
		t.Fatal(err)
	}

	result, err := svc.Complete(t.Context(), a.ID)
	internal, ok := errors.AsType[*service.InternalError](err)
	if !ok || result.Changed {
		t.Fatalf("complete A = %+v, %v, want internal error without change", result, err)
	}
	if cause := errors.Unwrap(internal); cause == nil || !strings.Contains(cause.Error(), failure) {
		t.Fatalf("completion failed for an unexpected reason: %v", cause)
	}
	requireUnchanged(t, svc, before)
	requirePlacement(t, getTask(t, svc, a.ID), "node-a", 0, 1, 2, 3)
	requireQueued(t, getTask(t, svc, c.ID), domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 0})
	servicetest.CheckInvariants(t, svc, domain.RunnableFirst)

	if _, err := db.ExecContext(t.Context(), "DROP TRIGGER fail_c_admission"); err != nil {
		t.Fatal(err)
	}
	// Startup, three submissions and the failed completion precede the retry.
	completeAAndCheckAdmissionOfC(t, svc, a, b, c, fixedTime.Add(5*time.Second))
}

func TestCompleteAdmitsInSubmissionOrderWithEqualTimestamps(t *testing.T) {
	testCompleteAdmitsInSubmissionOrder(t, fixedTime)
}

func TestCompleteAdmitsInSubmissionOrderWhenClockMovesBack(t *testing.T) {
	testCompleteAdmitsInSubmissionOrder(t, fixedTime.Add(-time.Second))
}

func testCompleteAdmitsInSubmissionOrder(t *testing.T, ySubmittedAt time.Time) {
	t.Helper()
	now := fixedTime
	clock := service.WithClock(func() time.Time { return now })
	svc := startTasks(t, "", servicetest.WithTaskIDs(1, 2, 3, 5, 4), clock)
	requirePlacement(t, submit(t, svc, "A", 3), "node-a", 0, 1, 2)
	requirePlacement(t, submit(t, svc, "B", 2), "node-b", 0, 1)
	z := submit(t, svc, "Z", 1)
	requirePlacement(t, z, "node-a", 3)

	x := submit(t, svc, "X", 1)
	now = ySubmittedAt
	y := submit(t, svc, "Y", 1)
	requireSubmittedAt(t, x, fixedTime)
	requireSubmittedAt(t, y, ySubmittedAt)
	if y.ID >= x.ID {
		t.Fatalf("expected Y's ID %q to sort before X's ID %q", y.ID, x.ID)
	}
	full := domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 0}
	requireQueued(t, x, full)
	requireQueued(t, y, full)

	now = fixedTime
	completeTask(t, svc, z, fixedTime)
	requirePlacement(t, getTask(t, svc, x.ID), "node-a", 3)
	requireQueued(t, getTask(t, svc, y.ID), full)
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
	before := servicetest.ReadSnapshot(t, svc)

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
	before := servicetest.ReadSnapshot(t, svc)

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
