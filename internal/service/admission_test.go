package service_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/config"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

var fixedTime = time.Date(2026, 12, 18, 10, 30, 25, 123456789, time.UTC)

func withAdvancingClock(start time.Time) service.Option {
	return service.WithClock(func() time.Time {
		now := start
		start = start.Add(time.Second)
		return now
	})
}

func startTasks(t *testing.T, nodes string, options ...service.Option) *service.Service {
	t.Helper()
	var args []string
	if nodes != "" {
		args = []string{"--nodes=" + nodes}
	}
	return startPlatform(t, "", args, options...).svc
}

type testPlatform struct {
	svc           *service.Service
	db            *store.Store
	path          string
	checkAndClose func()
}

func startPlatform(t *testing.T, path string, args []string, options ...service.Option) testPlatform {
	t.Helper()
	return openPlatform(t, path, args, false, options...)
}

func (p testPlatform) restart(t *testing.T, args []string, options ...service.Option) testPlatform {
	t.Helper()
	p.checkAndClose()
	return openPlatform(t, p.path, args, true, options...)
}

func openPlatform(t *testing.T, path string, args []string, resume bool, options ...service.Option) testPlatform {
	t.Helper()
	cfg, err := config.Parse(args)
	if err != nil {
		t.Fatal(err)
	}
	if path == "" {
		path = filepath.Join(t.TempDir(), "platform.db")
	}
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defaultClock := service.WithClock(func() time.Time { return fixedTime })
	options = append([]service.Option{defaultClock}, options...)
	options = append(options, service.WithPolicies(cfg.Policies))
	svc := service.New(db, options...)
	if resume {
		var resumed bool
		resumed, err = svc.Resume(t.Context(), cfg.Mode, cfg.Topology)
		if err == nil && !resumed {
			err = errors.New("Resume did not recognize the existing database")
		}
	} else {
		err = svc.Start(t.Context(), cfg.Mode, cfg.Topology)
	}
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	// CheckInvariants can call t.Fatal. OnceFunc would turn Goexit into a panic.
	var once sync.Once
	finish := func() {
		defer func() {
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		}()
		servicetest.CheckInvariants(t, svc, cfg.Policies.Queue)
	}
	checkAndClose := func() { once.Do(finish) }
	t.Cleanup(checkAndClose)
	return testPlatform{svc: svc, db: db, path: path, checkAndClose: checkAndClose}
}

func submit(t *testing.T, svc *service.Service, name string, gpus int) domain.Task {
	t.Helper()
	task, err := svc.Submit(t.Context(), name, int64(gpus))
	if err != nil {
		t.Fatalf("submit %s: %v", name, err)
	}
	return task
}

func TestSubmitAndAdmit(t *testing.T) {
	svc := startTasks(t, "", servicetest.WithTaskIDs())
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
	svc := startTasks(t, "", servicetest.WithTaskIDs())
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

func requireSubmittedAt(t *testing.T, task domain.Task, want time.Time) {
	t.Helper()
	if task.SubmittedAt != want {
		t.Errorf("%s submitted at %v, want %v", task.Name, task.SubmittedAt, want)
	}
}

func requireAdmittedAt(t *testing.T, task domain.Task, want time.Time) {
	t.Helper()
	if task.AdmittedAt == nil || *task.AdmittedAt != want {
		t.Errorf("%s admitted at %v, want %v", task.Name, task.AdmittedAt, want)
	}
}

func requireQueued(t *testing.T, task domain.Task, want domain.QueueReason) {
	t.Helper()
	if task.Status != domain.Queued || task.Placement != nil || task.AdmittedAt != nil ||
		!reflect.DeepEqual(task.QueueReason, &want) {
		t.Fatalf("%s = %s, reason %+v, want queued with %+v", task.Name, task.Status, task.QueueReason, want)
	}
}

func TestFragmentedCapacity(t *testing.T) {
	svc := startTasks(t, "", servicetest.WithTaskIDs())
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
			svc := startTasks(t, tc.nodes, servicetest.WithTaskIDs())
			task := submit(t, svc, "A", tc.gpus)
			requirePlacement(t, task, tc.node, tc.slots...)
			requirePlacement(t, getTask(t, svc, task.ID), tc.node, tc.slots...)
		})
	}
}

func TestFirstFit(t *testing.T) {
	svc := startPlatform(t, "", []string{"--placement=first-fit"}, servicetest.WithTaskIDs()).svc
	task := submit(t, svc, "A", 2)
	requirePlacement(t, task, "node-a", 0, 1)
	requirePlacement(t, getTask(t, svc, task.ID), "node-a", 0, 1)
}

func TestFirstFitSkipsSmallNodesInByteOrder(t *testing.T) {
	args := []string{"--placement=first-fit", "--nodes=n2:2,n10:4,9:1"}
	svc := startPlatform(t, "", args, servicetest.WithTaskIDs()).svc
	requirePlacement(t, submit(t, svc, "A", 2), "n10", 0, 1)
	requirePlacement(t, submit(t, svc, "B", 2), "n10", 2, 3)
	requirePlacement(t, submit(t, svc, "C", 2), "n2", 0, 1)
}

func TestRunnableFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	platform := startPlatform(t, path, nil, servicetest.WithTaskIDs())
	svc := platform.svc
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

	before := servicetest.ReadSnapshot(t, svc)
	platform.checkAndClose()
	strict := startPlatform(t, path, []string{"--queue-policy=strict-fifo"})
	requireUnchanged(t, strict.svc, before)
}

func TestStrictFIFO(t *testing.T) {
	svc := startPlatform(t, "", []string{"--queue-policy=strict-fifo"}, servicetest.WithTaskIDs()).svc
	requirePlacement(t, submit(t, svc, "A", 4), "node-a", 0, 1, 2, 3)
	requirePlacement(t, submit(t, svc, "B", 1), "node-b", 0)
	insufficient := domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 1}
	requireQueued(t, submit(t, svc, "D", 2), insufficient)
	e := submit(t, svc, "E", 1)
	blocked := domain.QueueReason{Kind: domain.BlockedByHead}
	requireQueued(t, e, blocked)
	requireQueued(t, submit(t, svc, "F", 4), insufficient)
	requireQueued(t, getTask(t, svc, e.ID), blocked)
	tasks := listTasks(t, svc)
	requireQueued(t, tasks[2], insufficient)
	requireQueued(t, tasks[3], blocked)
	requireQueued(t, tasks[4], insufficient)
}

func TestStrictFIFOReportsFragmentationBehindHead(t *testing.T) {
	svc := startPlatform(t, "", []string{"--queue-policy=strict-fifo"}, servicetest.WithTaskIDs()).svc
	requirePlacement(t, submit(t, svc, "P", 3), "node-a", 0, 1, 2)
	requireQueued(t, submit(t, svc, "R", 4), domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 3})
	want := domain.QueueReason{Kind: domain.Fragmented, TotalFree: 3, MaxNodeFree: 2}
	task := submit(t, svc, "S", 3)
	requireQueued(t, task, want)
	requireQueued(t, getTask(t, svc, task.ID), want)
}

func startWithBlockedTask(t *testing.T, path string) (testPlatform, domain.Task) {
	t.Helper()
	strict := startPlatform(t, path, []string{"--queue-policy=strict-fifo"}, servicetest.WithTaskIDs())
	servicetest.CheckInvariants(t, strict.svc, domain.StrictFIFO)
	requirePlacement(t, submit(t, strict.svc, "P", 3), "node-a", 0, 1, 2)
	servicetest.CheckInvariants(t, strict.svc, domain.StrictFIFO)
	requireQueued(t, submit(t, strict.svc, "R", 3), domain.QueueReason{Kind: domain.Fragmented, TotalFree: 3, MaxNodeFree: 2})
	servicetest.CheckInvariants(t, strict.svc, domain.StrictFIFO)
	e := submit(t, strict.svc, "E", 1)
	servicetest.CheckInvariants(t, strict.svc, domain.StrictFIFO)
	requireQueued(t, e, domain.QueueReason{Kind: domain.BlockedByHead})
	return strict, e
}

func TestRejectedResumePreservesBlockedQueue(t *testing.T) {
	for _, arg := range []string{"--mode=k8s", "--nodes=node-a:2,node-b:3"} {
		t.Run(arg, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			strict, _ := startWithBlockedTask(t, path)
			before := servicetest.ReadSnapshot(t, strict.svc)
			strict.checkAndClose()

			// E could run under the new policy if startup committed a round.
			err := requireRejectedRestart(t, path, before, domain.StrictFIFO, arg, "--queue-policy=runnable-first")
			if arg == "--mode=k8s" {
				if !errors.Is(err, service.ErrModeMismatch) {
					t.Fatalf("Resume returned %v, want mode mismatch", err)
				}
			} else {
				requireTopologyConflict(t, err, []domain.NodeCapacityChange{
					{Name: "node-a", Before: 4, After: 2}, {Name: "node-b", Before: 2, After: 3},
				}, []service.TopologyViolation{{
					TaskID: before.Tasks[0].ID, TaskName: "P", Status: domain.Running,
					Placement: domain.Placement{NodeName: "node-a", SlotNumbers: []int{0, 1, 2}},
					Reason:    service.OccupiesRemovedSlots, RemovedSlots: []int{2},
				}})
			}

			restored := startPlatform(t, path, []string{"--queue-policy=strict-fifo"})
			servicetest.CheckInvariants(t, restored.svc, domain.StrictFIFO)
			requireUnchanged(t, restored.svc, before)
		})
	}
}

func TestQueriesRejectHeadBlockingUnderRunnableFirst(t *testing.T) {
	strict, e := startWithBlockedTask(t, "")
	before := servicetest.ReadSnapshot(t, strict.svc)

	// A reader configured for runnable-first has not yet run startup scheduling.
	reader := service.New(strict.db)
	task, getErr := reader.GetTask(t.Context(), e.ID)
	if internal, ok := errors.AsType[*service.InternalError](getErr); !ok {
		t.Errorf("GetTask returned reason %+v, error %v, want inconsistent snapshot error", task.QueueReason, getErr)
	} else if cause := errors.Unwrap(internal); cause == nil || !strings.Contains(cause.Error(), "runnable-first") {
		t.Errorf("diagnostic %v does not identify the default queue policy", cause)
	}
	_, listErr := reader.ListTasks(t.Context())
	if _, ok := errors.AsType[*service.InternalError](listErr); !ok {
		t.Errorf("ListTasks returned %v, want inconsistent snapshot error", listErr)
	}
	requireUnchanged(t, strict.svc, before)
}

func TestRestartWithRunnableFirstAdmitsInSubmissionOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	strict := startPlatform(t, path, []string{"--queue-policy=strict-fifo"}, servicetest.WithTaskIDs(1, 2, 4, 3))
	p := submit(t, strict.svc, "P", 3)
	requirePlacement(t, p, "node-a", 0, 1, 2)
	r := submit(t, strict.svc, "R", 3)
	requireQueued(t, r, domain.QueueReason{Kind: domain.Fragmented, TotalFree: 3, MaxNodeFree: 2})
	e := submit(t, strict.svc, "E", 1)
	f := submit(t, strict.svc, "F", 1)
	if f.ID >= e.ID {
		t.Fatalf("expected F's ID %q to sort before E's ID %q", f.ID, e.ID)
	}
	requireQueued(t, e, domain.QueueReason{Kind: domain.BlockedByHead})
	requireQueued(t, f, domain.QueueReason{Kind: domain.BlockedByHead})
	before := servicetest.ReadSnapshot(t, strict.svc)
	strict.checkAndClose()

	restartTime := fixedTime.Add(time.Hour)
	clock := withAdvancingClock(restartTime)
	restarted := startPlatform(t, path, nil, clock)
	svc := restarted.svc
	admittedE := getTask(t, svc, e.ID)
	admittedF := getTask(t, svc, f.ID)
	requirePlacement(t, admittedE, "node-a", 3)
	requirePlacement(t, admittedF, "node-b", 0)
	requireAdmittedAt(t, admittedE, restartTime)
	requireAdmittedAt(t, admittedF, restartTime)
	requireQueued(t, getTask(t, svc, r.ID), domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 1})
	if got := getTask(t, svc, p.ID); !reflect.DeepEqual(got, p) {
		t.Errorf("running task changed on restart: %+v", got)
	}
	after := servicetest.ReadSnapshot(t, svc)
	wantHistory := before.History
	wantHistory[e.ID] = append(wantHistory[e.ID], domain.TaskEvent{
		Kind: domain.Admitted, OccurredAt: restartTime, Details: domain.EventDetails{NodeName: "node-a", SlotNumbers: []int{3}},
	})
	wantHistory[f.ID] = append(wantHistory[f.ID], domain.TaskEvent{
		Kind: domain.Admitted, OccurredAt: restartTime, Details: domain.EventDetails{NodeName: "node-b", SlotNumbers: []int{0}},
	})
	if !reflect.DeepEqual(after.History, wantHistory) {
		t.Errorf("history after restart = %+v, want %+v", after.History, wantHistory)
	}
	restarted.checkAndClose()

	// I7: repeating the round must not add admissions or events.
	again := startPlatform(t, path, nil, clock, servicetest.WithTaskIDs(5))
	requireUnchanged(t, again.svc, after)

	// Both restarts share the clock. The next submission should get its third tick.
	g := submit(t, again.svc, "G", 1)
	requireSubmittedAt(t, g, restartTime.Add(2*time.Second))
}

func TestSubmitAdmitsMultipleTasksBeforeExplainingQueue(t *testing.T) {
	platform := startPlatform(t, "", nil, servicetest.WithTaskIDs())
	svc, db := platform.svc, platform.db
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

func requireUnchanged(t *testing.T, svc *service.Service, before servicetest.Snapshot) {
	t.Helper()
	if after := servicetest.ReadSnapshot(t, svc); !reflect.DeepEqual(before, after) {
		t.Errorf("state changed: before %+v, after %+v", before, after)
	}
}

func requireRejectedGPURequest(t *testing.T, svc *service.Service, name string, gpus, limit int) {
	t.Helper()
	before := servicetest.ReadSnapshot(t, svc)
	_, err := svc.Submit(t.Context(), name, int64(gpus))
	if gpus < 1 {
		if invalid, ok := errors.AsType[*service.InvalidRequestError](err); !ok ||
			invalid.Field != "requestedGPUs" || invalid.Reason == "" {
			t.Errorf("got %v, want invalid requestedGPUs with reason", err)
		}
	} else if exceeded, ok := errors.AsType[*service.LimitExceededError](err); !ok || exceeded.Limit != limit {
		t.Errorf("got %v, want exceeded limit %d", err, limit)
	} else if _, internal := errors.AsType[*service.InternalError](err); internal || err.Error() != exceeded.Error() {
		t.Errorf("expected public limit error, got %T: %v", err, err)
	}
	requireUnchanged(t, svc, before)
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
			svc := startTasks(t, tc.nodes, servicetest.WithTaskIDs())
			submit(t, svc, "A", 2)
			requireRejectedGPURequest(t, svc, "invalid", tc.gpus, tc.limit)
		})
	}
	t.Run("at limit when full", func(t *testing.T) {
		svc := startTasks(t, "", servicetest.WithTaskIDs())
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
			before := servicetest.ReadSnapshot(t, svc)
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
	svc := startTasks(t, "", service.WithIDGenerator(func() (string, error) { return id, nil }))
	task := submit(t, svc, "A", 1)
	if task.ID != id || !reflect.DeepEqual(getTask(t, svc, id), task) {
		t.Fatalf("expected submitted task at %s", id)
	}
	before := servicetest.ReadSnapshot(t, svc)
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
	path := filepath.Join(t.TempDir(), "platform.db")
	platform := startPlatform(t, path, nil, servicetest.WithTaskIDs(1, 2, 4, 3))
	svc := platform.svc
	a := submit(t, svc, "A", 4)
	b := submit(t, svc, "B", 2)
	x := submit(t, svc, "X", 1)
	y := submit(t, svc, "Y", 1)
	if x.Status != domain.Queued || y.Status != domain.Queued || x.ID <= y.ID ||
		x.SubmittedAt != fixedTime || y.SubmittedAt != fixedTime {
		t.Fatalf("expected X and Y queued with equal times and reversed IDs, got %+v %+v", x, y)
	}
	want := []domain.Task{a, b, x, y}
	if got := listTasks(t, svc); !reflect.DeepEqual(got, want) {
		t.Errorf("list = %+v, want A B X Y", got)
	}
	platform.checkAndClose()
	restarted := startPlatform(t, path, nil)
	if got := listTasks(t, restarted.svc); !reflect.DeepEqual(got, want) {
		t.Errorf("list after restart = %+v, want A B X Y", got)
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
	startedAt := fixedTime.Add(time.Hour)
	svc := startTasks(t, "", servicetest.WithTaskIDs(), withAdvancingClock(startedAt))
	// Startup uses the first tick. Each submission takes the next one.
	atA := startedAt.Add(time.Second)
	a := submit(t, svc, "A", 4)
	requireSubmittedAt(t, a, atA)
	requireAdmittedAt(t, a, atA)
	if got := getTask(t, svc, a.ID); !reflect.DeepEqual(got, a) {
		t.Errorf("stored A = %+v, want %+v", got, a)
	}
	wantA := []domain.TaskEvent{
		{Kind: domain.Submitted, OccurredAt: atA, Details: domain.EventDetails{Name: "A", RequestedGPUs: 4}},
		{Kind: domain.Admitted, OccurredAt: atA, Details: domain.EventDetails{NodeName: "node-a", SlotNumbers: []int{0, 1, 2, 3}}},
	}
	if got := events(t, svc, a.ID); !reflect.DeepEqual(got, wantA) {
		t.Fatalf("A events = %+v, want %+v", got, wantA)
	}
	atB := atA.Add(time.Second)
	b := submit(t, svc, "B", 2)
	wantB := []domain.TaskEvent{
		{Kind: domain.Submitted, OccurredAt: atB, Details: domain.EventDetails{Name: "B", RequestedGPUs: 2}},
		{Kind: domain.Admitted, OccurredAt: atB, Details: domain.EventDetails{NodeName: "node-b", SlotNumbers: []int{0, 1}}},
	}
	if got := events(t, svc, b.ID); !reflect.DeepEqual(got, wantB) {
		t.Fatalf("B events = %+v, want %+v", got, wantB)
	}
	if got := events(t, svc, a.ID); !reflect.DeepEqual(got, wantA) {
		t.Fatalf("A history changed after B: %+v", got)
	}
	atC := atB.Add(time.Second)
	c := submit(t, svc, "C", 1)
	wantC := []domain.TaskEvent{
		{Kind: domain.Submitted, OccurredAt: atC, Details: domain.EventDetails{Name: "C", RequestedGPUs: 1}},
	}
	for id, want := range map[string][]domain.TaskEvent{a.ID: wantA, b.ID: wantB, c.ID: wantC} {
		if got := events(t, svc, id); !reflect.DeepEqual(got, want) {
			t.Errorf("events after C for %s = %+v, want %+v", id, got, want)
		}
	}

	// C stayed queued. An extra clock read during its submission would delay D's timestamp.
	d := submit(t, svc, "D", 2)
	requireSubmittedAt(t, d, atC.Add(time.Second))
}
