package service_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/config"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

var fixedTime = time.Date(2026, 12, 18, 10, 30, 25, 123456789, time.UTC)

func sequentialIDs() service.Option {
	next := 0
	return service.WithIDGenerator(func() (string, error) {
		next++
		return fmt.Sprintf("00000000-0000-4000-8000-%012d", next), nil
	})
}

func fixedIDs(ids ...string) service.Option {
	return service.WithIDGenerator(func() (string, error) {
		if len(ids) == 0 {
			return "", errors.New("no more test IDs")
		}
		id := ids[0]
		ids = ids[1:]
		return id, nil
	})
}

func startTasks(t *testing.T, nodes string, options ...service.Option) *service.Service {
	t.Helper()
	svc, _ := startTasksWithStore(t, nodes, options...)
	return svc
}

func startTasksWithStore(t *testing.T, nodes string, options ...service.Option) (*service.Service, *store.Store) {
	t.Helper()
	var args []string
	if nodes != "" {
		args = []string{"--nodes=" + nodes}
	}
	cfg, err := config.Parse(args)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "platform.db"), store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	svc := service.New(db, append(options, service.WithClock(func() time.Time { return fixedTime }))...)
	if err := svc.Start(t.Context(), cfg.Mode, cfg.Topology); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { checkInvariants(t, svc) })
	return svc, db
}

func submit(t *testing.T, svc *service.Service, name string, gpus int) domain.Task {
	t.Helper()
	task, err := svc.Submit(t.Context(), name, gpus)
	if err != nil {
		t.Fatalf("submit %s: %v", name, err)
	}
	return task
}

func TestSubmitAndAdmit(t *testing.T) {
	svc := startTasks(t, "", sequentialIDs())
	a := submit(t, svc, "A", 4)
	want := domain.Task{
		ID: "00000000-0000-4000-8000-000000000001", Name: "A", RequestedGPUs: 4,
		Status: domain.Running, SubmittedAt: fixedTime, AdmittedAt: &fixedTime,
		Placement: &domain.Placement{NodeName: "node-a", SlotNumbers: []int{0, 1, 2, 3}},
	}
	if !reflect.DeepEqual(a, want) {
		t.Fatalf("submitted A = %+v, want %+v", a, want)
	}
	nodes, err := svc.NodeOccupancy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantNodes := []domain.NodeOccupancy{
		{Name: "node-a", Capacity: 4, Free: 0, Slots: []domain.Slot{
			{Number: 0, TaskID: a.ID}, {Number: 1, TaskID: a.ID}, {Number: 2, TaskID: a.ID}, {Number: 3, TaskID: a.ID},
		}},
		{Name: "node-b", Capacity: 2, Free: 2, Slots: []domain.Slot{{Number: 0}, {Number: 1}}},
	}
	if !reflect.DeepEqual(nodes, wantNodes) {
		t.Fatalf("occupancy = %+v, want %+v", nodes, wantNodes)
	}
}

func getTask(t *testing.T, svc *service.Service, id string) domain.Task {
	t.Helper()
	task, err := svc.GetTask(t.Context(), id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	return task
}

func listTasks(t *testing.T, svc *service.Service) []domain.Task {
	t.Helper()
	tasks, err := svc.ListTasks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return tasks
}

func TestQueueWhenFull(t *testing.T) {
	svc := startTasks(t, "", sequentialIDs())
	a := submit(t, svc, "A", 4)
	requirePlacement(t, a, "node-a", 0, 1, 2, 3)
	b := submit(t, svc, "B", 2)
	requirePlacement(t, b, "node-b", 0, 1)
	c := submit(t, svc, "C", 1)
	wantC := domain.Task{
		ID: "00000000-0000-4000-8000-000000000003", Name: "C", RequestedGPUs: 1,
		Status: domain.Queued, SubmittedAt: fixedTime,
		QueueReason: &domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 0},
	}
	if !reflect.DeepEqual(c, wantC) {
		t.Fatalf("submitted C = %+v, reason %+v, want %+v", c, c.QueueReason, wantC)
	}
	want := []domain.Task{a, b, wantC}
	for _, task := range want {
		if got := getTask(t, svc, task.ID); !reflect.DeepEqual(got, task) {
			t.Errorf("get %s = %+v, want %+v", task.Name, got, task)
		}
	}
	if got := listTasks(t, svc); !reflect.DeepEqual(got, want) {
		t.Errorf("list = %+v, want %+v", got, want)
	}
}

func requirePlacement(t *testing.T, task domain.Task, node string, numbers ...int) {
	t.Helper()
	want := &domain.Placement{NodeName: node, SlotNumbers: numbers}
	if task.Status != domain.Running || task.QueueReason != nil || !reflect.DeepEqual(task.Placement, want) {
		t.Fatalf("%s = %s on %+v, want running on %+v", task.Name, task.Status, task.Placement, want)
	}
}

func requireQueued(t *testing.T, task domain.Task, want domain.QueueReason) {
	t.Helper()
	if task.Status != domain.Queued || task.Placement != nil || task.AdmittedAt != nil ||
		task.QueueReason == nil || *task.QueueReason != want {
		t.Fatalf("%s = %s, reason %+v, want queued with %+v", task.Name, task.Status, task.QueueReason, want)
	}
}

func TestFragmentedCapacity(t *testing.T) {
	svc := startTasks(t, "", sequentialIDs())
	requirePlacement(t, submit(t, svc, "P", 3), "node-a", 0, 1, 2)
	r := submit(t, svc, "R", 3)
	want := domain.QueueReason{Kind: domain.Fragmented, TotalFree: 3, MaxNodeFree: 2}
	requireQueued(t, r, want)
	requireQueued(t, getTask(t, svc, r.ID), want)
	requireQueued(t, listTasks(t, svc)[1], want)

	requirePlacement(t, submit(t, svc, "S", 1), "node-a", 3)
	now := domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 2}
	requireQueued(t, getTask(t, svc, r.ID), now)
	requireQueued(t, listTasks(t, svc)[1], now)
}

func TestBestFit(t *testing.T) {
	for _, tc := range []struct {
		name, nodes string
		gpus        int
		node        string
		slots       []int
	}{
		{"tightest fit", "", 2, "node-b", []int{0, 1}},
		{"tie", "node-a:2,node-b:2", 1, "node-a", []int{0}},
		{"reversed", "node-b:2,node-a:2", 1, "node-a", []int{0}},
		{"byte order", "n2:2,n10:2", 1, "n10", []int{0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := startTasks(t, tc.nodes, sequentialIDs())
			task := submit(t, svc, "A", tc.gpus)
			requirePlacement(t, task, tc.node, tc.slots...)
			requirePlacement(t, getTask(t, svc, task.ID), tc.node, tc.slots...)
		})
	}
}

func TestRunnableFirst(t *testing.T) {
	svc := startTasks(t, "", sequentialIDs())
	requirePlacement(t, submit(t, svc, "A", 4), "node-a", 0, 1, 2, 3)
	requirePlacement(t, submit(t, svc, "B", 1), "node-b", 0)
	d := submit(t, svc, "D", 2)
	requireQueued(t, d, domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 1})
	requirePlacement(t, submit(t, svc, "E", 1), "node-b", 1)
	want := domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 0}
	requireQueued(t, getTask(t, svc, d.ID), want)
	requireQueued(t, listTasks(t, svc)[2], want)
	if got := events(t, svc, d.ID); len(got) != 1 || got[0].Kind != domain.Submitted {
		t.Errorf("D history = %+v, want only submission", got)
	}
}

func TestSubmitAdmitsMultipleTasksBeforeExplainingQueue(t *testing.T) {
	svc, db := startTasksWithStore(t, "", sequentialIDs())
	submit(t, svc, "P", 3)
	submit(t, svc, "R", 3)

	// Seed the backlog that strict FIFO would leave behind R. Normal
	// runnable-first submissions would admit E and F in separate rounds.
	const e = "00000000-0000-4000-8000-000000000005"
	const f = "00000000-0000-4000-8000-000000000004"
	ctx := t.Context()
	if err := db.Write(ctx, func(tx *store.Tx) error {
		for _, task := range []domain.Task{
			{ID: e, Name: "E", RequestedGPUs: 1, Status: domain.Queued, SubmittedAt: fixedTime},
			{ID: f, Name: "F", RequestedGPUs: 1, Status: domain.Queued, SubmittedAt: fixedTime},
		} {
			if err := tx.InsertTask(ctx, task); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	g := submit(t, svc, "G", 3)
	requirePlacement(t, getTask(t, svc, e), "node-a", 3)
	requirePlacement(t, getTask(t, svc, f), "node-b", 0)
	// The submission result must reflect the round's final free count.
	// A subsequent lookup alone would recompute it from the committed slots.
	requireQueued(t, g, domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 1})
}

type platformState struct {
	tasks   []domain.Task
	nodes   []domain.NodeOccupancy
	history map[string][]domain.TaskEvent
}

func snapshot(t *testing.T, svc *service.Service) platformState {
	t.Helper()
	nodes, err := svc.NodeOccupancy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	state := platformState{
		tasks: listTasks(t, svc), nodes: nodes,
		history: make(map[string][]domain.TaskEvent),
	}
	for _, task := range state.tasks {
		state.history[task.ID] = events(t, svc, task.ID)
	}
	return state
}

func requireUnchanged(t *testing.T, svc *service.Service, before platformState) {
	t.Helper()
	if after := snapshot(t, svc); !reflect.DeepEqual(before, after) {
		t.Errorf("state changed: before %+v, after %+v", before, after)
	}
}

func TestRequestedGPUs(t *testing.T) {
	for _, tc := range []struct {
		name, nodes string
		gpus, limit int
	}{
		{"zero", "", 0, 0},
		{"negative", "", -1, 0},
		{"above default limit", "", 5, 4},
		{"above configured limit", "node-a:2,node-b:2", 3, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := startTasks(t, tc.nodes, sequentialIDs())
			submit(t, svc, "A", 2)
			before := snapshot(t, svc)
			_, err := svc.Submit(t.Context(), "invalid", tc.gpus)
			if tc.gpus < 1 {
				if invalid, ok := errors.AsType[*service.InvalidRequestError](err); !ok ||
					invalid.Field != "requestedGPUs" || invalid.Reason == "" {
					t.Errorf("got %v, want invalid requestedGPUs with reason", err)
				}
			} else if exceeded, ok := errors.AsType[*service.LimitExceededError](err); !ok || exceeded.Limit != tc.limit {
				t.Errorf("got %v, want exceeded limit %d", err, tc.limit)
			} else if _, internal := errors.AsType[*service.InternalError](err); internal || err.Error() != exceeded.Error() {
				t.Errorf("expected public limit error, got %T: %v", err, err)
			}
			requireUnchanged(t, svc, before)
		})
	}
	t.Run("at limit when full", func(t *testing.T) {
		svc := startTasks(t, "", sequentialIDs())
		submit(t, svc, "A", 4)
		submit(t, svc, "B", 2)
		task := submit(t, svc, "C", 4)
		requireQueued(t, task, domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 0})
	})
}

func TestRandomIDIsCanonicalUUIDv4(t *testing.T) {
	svc := startTasks(t, "")
	task := submit(t, svc, "random", 1)
	canonical := regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")
	if !canonical.MatchString(task.ID) {
		t.Errorf("task ID %q is not a canonical UUID v4", task.ID)
	}
}

func TestIDGenerationFailure(t *testing.T) {
	cause := errors.New("sensitive generator details")
	for _, tc := range []struct {
		name string
		id   string
		err  error
	}{
		{name: "generator error", err: cause},
		{name: "generator wraps a limit error", err: fmt.Errorf("%v: %w", cause, &service.LimitExceededError{Limit: 1})},
		{name: "malformed ID", id: "not-a-uuid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := startTasks(t, "", service.WithIDGenerator(func() (string, error) {
				return tc.id, tc.err
			}))
			before := snapshot(t, svc)
			task, err := svc.Submit(t.Context(), "A", 1)
			if _, ok := errors.AsType[*service.InternalError](err); !ok ||
				strings.Contains(err.Error(), cause.Error()) || task.ID != "" {
				t.Errorf("submit returned %+v, %v, want internal error without details", task, err)
			}
			if tc.err != nil && !errors.Is(err, tc.err) {
				t.Errorf("lost generator error: %v", err)
			}
			requireUnchanged(t, svc, before)
		})
	}
}

func TestLookupRequiresExactTaskID(t *testing.T) {
	const id = "9d58a71a-76d6-49c9-8144-74a9054e33b6"
	svc := startTasks(t, "", fixedIDs(id))
	task := submit(t, svc, "A", 1)
	if task.ID != id || !reflect.DeepEqual(getTask(t, svc, id), task) {
		t.Fatalf("expected submitted task at %s", id)
	}
	before := snapshot(t, svc)
	for _, key := range []string{
		strings.ToUpper(id), strings.ReplaceAll(id, "-", ""), "",
		"00000000-0000-4000-8000-000000000001",
	} {
		_, getErr := svc.GetTask(t.Context(), key)
		_, eventsErr := svc.TaskEvents(t.Context(), key)
		for op, err := range map[string]error{"GetTask": getErr, "TaskEvents": eventsErr} {
			if missing, ok := errors.AsType[*service.TaskNotFoundError](err); !ok || missing.ID != key {
				t.Errorf("%s(%q) returned %v, want task not found", op, key, err)
			}
		}
		requireUnchanged(t, svc, before)
	}
}

func TestSubmissionOrderWithEqualTimestamps(t *testing.T) {
	svc := startTasks(t, "", fixedIDs(
		"00000000-0000-4000-8000-000000000001",
		"00000000-0000-4000-8000-000000000002",
		"00000000-0000-4000-8000-000000000004",
		"00000000-0000-4000-8000-000000000003",
	))
	a := submit(t, svc, "A", 4)
	b := submit(t, svc, "B", 2)
	x := submit(t, svc, "X", 1)
	y := submit(t, svc, "Y", 1)
	if x.Status != domain.Queued || y.Status != domain.Queued || x.ID <= y.ID ||
		x.SubmittedAt != fixedTime || y.SubmittedAt != fixedTime {
		t.Fatalf("expected X and Y queued with equal times and reversed IDs, got %+v %+v", x, y)
	}
	if got := listTasks(t, svc); !reflect.DeepEqual(got, []domain.Task{a, b, x, y}) {
		t.Errorf("list = %+v, want A B X Y", got)
	}
}

func events(t *testing.T, svc *service.Service, id string) []domain.TaskEvent {
	t.Helper()
	history, err := svc.TaskEvents(t.Context(), id)
	if err != nil {
		t.Fatalf("events for %s: %v", id, err)
	}
	return history
}

func TestSubmissionAndAdmissionHistory(t *testing.T) {
	svc := startTasks(t, "", sequentialIDs())
	a := submit(t, svc, "A", 4)
	wantA := []domain.TaskEvent{
		{Kind: domain.Submitted, OccurredAt: fixedTime, Details: domain.EventDetails{Name: "A", RequestedGPUs: 4}},
		{Kind: domain.Admitted, OccurredAt: fixedTime, Details: domain.EventDetails{NodeName: "node-a", SlotNumbers: []int{0, 1, 2, 3}}},
	}
	if got := events(t, svc, a.ID); !reflect.DeepEqual(got, wantA) {
		t.Fatalf("A events = %+v, want %+v", got, wantA)
	}
	b := submit(t, svc, "B", 2)
	wantB := []domain.TaskEvent{
		{Kind: domain.Submitted, OccurredAt: fixedTime, Details: domain.EventDetails{Name: "B", RequestedGPUs: 2}},
		{Kind: domain.Admitted, OccurredAt: fixedTime, Details: domain.EventDetails{NodeName: "node-b", SlotNumbers: []int{0, 1}}},
	}
	if got := events(t, svc, b.ID); !reflect.DeepEqual(got, wantB) {
		t.Fatalf("B events = %+v, want %+v", got, wantB)
	}
	if got := events(t, svc, a.ID); !reflect.DeepEqual(got, wantA) {
		t.Fatalf("A history changed after B: %+v", got)
	}
	c := submit(t, svc, "C", 1)
	wantC := []domain.TaskEvent{
		{Kind: domain.Submitted, OccurredAt: fixedTime, Details: domain.EventDetails{Name: "C", RequestedGPUs: 1}},
	}
	for id, want := range map[string][]domain.TaskEvent{a.ID: wantA, b.ID: wantB, c.ID: wantC} {
		if got := events(t, svc, id); !reflect.DeepEqual(got, want) {
			t.Errorf("events after C for %s = %+v, want %+v", id, got, want)
		}
	}
}
