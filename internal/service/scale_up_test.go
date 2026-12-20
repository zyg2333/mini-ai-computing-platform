package service_test

import (
	"bytes"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/config"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func seedFullCluster(t *testing.T, path string) servicetest.Snapshot {
	t.Helper()
	p, before := startFullCluster(t, path)
	p.checkAndClose()
	return before
}

func startFullCluster(t *testing.T, path string) (testPlatform, servicetest.Snapshot) {
	t.Helper()
	p := startPlatform(t, path, nil, servicetest.WithTaskIDs())
	servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
	a := submitAndCheck(t, p.svc, "A", 4)
	requirePlacement(t, a, "node-a", 0, 1, 2, 3)
	b := submitAndCheck(t, p.svc, "B", 2)
	requirePlacement(t, b, "node-b", 0, 1)
	c := submitAndCheck(t, p.svc, "C", 1)
	requireQueued(t, c, domain.QueueReason{Kind: domain.InsufficientTotal})
	return p, servicetest.ReadSnapshot(t, p.svc)
}

func TestScaleUpExtendsSlotsAndRaisesLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	initial := startPlatform(t, path, nil, servicetest.WithTaskIDs())
	initial.checkAndClose()

	p := startPlatform(t, path, []string{"--nodes=node-a:6,node-b:2"},
		servicetest.WithTaskIDs(), service.WithClock(func() time.Time { return fixedTime.Add(time.Hour) }))
	servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
	want := []domain.NodeOccupancy{
		{Name: "node-a", Capacity: 6, Free: 6, Slots: []domain.Slot{
			{Number: 0}, {Number: 1}, {Number: 2}, {Number: 3}, {Number: 4}, {Number: 5},
		}},
		{Name: "node-b", Capacity: 2, Free: 2, Slots: []domain.Slot{{Number: 0}, {Number: 1}}},
	}
	if got := servicetest.ReadSnapshot(t, p.svc).Nodes; !reflect.DeepEqual(got, want) {
		t.Fatalf("occupancy after restart = %+v, want %+v", got, want)
	}
	task := submit(t, p.svc, "fits", 6)
	servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
	requirePlacement(t, task, "node-a", 0, 1, 2, 3, 4, 5)

	before := servicetest.ReadSnapshot(t, p.svc)
	_, err := p.svc.Submit(t.Context(), "too large", 7)
	if exceeded, ok := errors.AsType[*service.LimitExceededError](err); !ok || exceeded.Limit != 6 {
		t.Fatalf("request for 7 GPUs returned %v, want limit 6", err)
	}
	requireUnchanged(t, p.svc, before)
	servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
}

func TestScaleUpAdmitsQueuedTaskOnNewNode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	before := seedFullCluster(t, path)
	at := fixedTime.Add(time.Hour)
	p := startPlatform(t, path, []string{"--nodes=node-a:4,node-b:2,node-c:1"},
		service.WithClock(func() time.Time { return at }))
	servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)

	after := servicetest.ReadSnapshot(t, p.svc)
	c := before.Tasks[2]
	c.Status, c.QueueReason, c.AdmittedAt = domain.Running, nil, &at
	c.Placement = &domain.Placement{NodeName: "node-c", SlotNumbers: []int{0}}
	wantTasks := []domain.Task{before.Tasks[0], before.Tasks[1], c}
	if !reflect.DeepEqual(after.Tasks, wantTasks) {
		t.Errorf("tasks after restart = %+v, want %+v", after.Tasks, wantTasks)
	}
	wantNodes := append(before.Nodes, domain.NodeOccupancy{
		Name: "node-c", Capacity: 1, Free: 0, Slots: []domain.Slot{{Number: 0, TaskID: c.ID}},
	})
	if !reflect.DeepEqual(after.Nodes, wantNodes) {
		t.Errorf("occupancy after restart = %+v, want %+v", after.Nodes, wantNodes)
	}
	wantHistory := before.History
	wantHistory[c.ID] = append(wantHistory[c.ID], domain.TaskEvent{
		Kind: domain.Admitted, OccurredAt: at, Details: domain.EventDetails{NodeName: "node-c", SlotNumbers: []int{0}},
	})
	if !reflect.DeepEqual(after.History, wantHistory) {
		t.Errorf("history after restart = %+v, want %+v", after.History, wantHistory)
	}
}

func resumeAndCheck(t *testing.T, path string, queueOnFailure domain.QueuePolicy, args ...string) (servicetest.Snapshot, error) {
	t.Helper()
	cfg, err := config.Parse(args)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	var logs bytes.Buffer
	svc := service.New(db, service.WithPolicies(cfg.Policies), service.WithClock(func() time.Time { return fixedTime.Add(time.Hour) }),
		service.WithStartupLogger(slog.New(slog.NewTextHandler(&logs, nil))))
	resumed, err := svc.Resume(t.Context(), cfg.Mode, cfg.Topology)
	if resumed != (err == nil) {
		t.Fatalf("Resume on existing database with %v = %v, %v", args, resumed, err)
	}
	queue := cfg.Policies.Queue
	if err != nil {
		if strings.Contains(logs.String(), "topology changed") {
			t.Errorf("rolled-back changes were logged: %s", logs.String())
		}
		// A rejected policy change must leave the original queue valid.
		queue = queueOnFailure
		svc = service.New(db, service.WithPolicies(domain.SchedulingPolicies{Queue: queue}))
	}
	servicetest.CheckInvariants(t, svc, queue)
	return servicetest.ReadSnapshot(t, svc), err
}

func requireRejectedRestart(t *testing.T, path string, before servicetest.Snapshot, originalQueue domain.QueuePolicy, args ...string) error {
	t.Helper()
	after, err := resumeAndCheck(t, path, originalQueue, args...)
	if err == nil {
		t.Fatalf("Resume with %v succeeded, want startup failure", args)
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("state changed on failed restart: before %+v, after %+v", before, after)
	}
	return err
}

func TestScaleUpRollsBackAndCanRetry(t *testing.T) {
	addNode := []writeFault{
		{"insert node", "INSERT ON nodes WHEN NEW.name = 'node-c'"},
		{"insert first slot", "INSERT ON slots WHEN NEW.node_name = 'node-c'"},
	}
	testScaleUpRollback(t, "node-a:4,node-b:2,node-c:1", append(addNode, admissionFaults("C")...))
	testScaleUpRollback(t, "node-a:6,node-b:2", []writeFault{
		{"update capacity", "UPDATE OF capacity ON nodes WHEN NEW.name = 'node-a'"},
		{"insert last slot", "INSERT ON slots WHEN NEW.node_name = 'node-a' AND NEW.slot_number = 5"},
	})
}

func testScaleUpRollback(t *testing.T, nodes string, faults []writeFault) {
	t.Helper()
	arg := "--nodes=" + nodes
	restart := func(t *testing.T, path string) servicetest.Snapshot {
		t.Helper()
		after, err := resumeAndCheck(t, path, domain.RunnableFirst, arg)
		if err != nil {
			t.Fatal(err)
		}
		return after
	}
	baseline := filepath.Join(t.TempDir(), "baseline.db")
	seedFullCluster(t, baseline)
	clean := restart(t, baseline)
	for _, fault := range faults {
		t.Run(fault.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			before := seedFullCluster(t, path)
			servicetest.InjectWriteFailure(t, path, fault.trigger, func() error {
				return requireRejectedRestart(t, path, before, domain.RunnableFirst, arg)
			})
			requireRetryMatchesCleanRun(t, restart(t, path), clean)
		})
	}
}
