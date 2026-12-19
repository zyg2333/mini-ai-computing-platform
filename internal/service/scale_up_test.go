package service_test

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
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

func seedFullCluster(t *testing.T, path string) platformState {
	t.Helper()
	p := startPlatform(t, path, nil, servicetest.WithTaskIDs())
	servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
	a := submit(t, p.svc, "A", 4)
	servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
	requirePlacement(t, a, "node-a", 0, 1, 2, 3)
	b := submit(t, p.svc, "B", 2)
	servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
	requirePlacement(t, b, "node-b", 0, 1)
	c := submit(t, p.svc, "C", 1)
	servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
	requireQueued(t, c, domain.QueueReason{Kind: domain.InsufficientTotal})
	before := snapshot(t, p.svc)
	p.checkAndClose()
	return before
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
	if got := snapshot(t, p.svc).nodes; !reflect.DeepEqual(got, want) {
		t.Fatalf("occupancy after restart = %+v, want %+v", got, want)
	}
	task := submit(t, p.svc, "fits", 6)
	servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
	requirePlacement(t, task, "node-a", 0, 1, 2, 3, 4, 5)

	before := snapshot(t, p.svc)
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

	after := snapshot(t, p.svc)
	c := before.tasks[2]
	c.Status, c.QueueReason, c.AdmittedAt = domain.Running, nil, &at
	c.Placement = &domain.Placement{NodeName: "node-c", SlotNumbers: []int{0}}
	wantTasks := []domain.Task{before.tasks[0], before.tasks[1], c}
	if !reflect.DeepEqual(after.tasks, wantTasks) {
		t.Errorf("tasks after restart = %+v, want %+v", after.tasks, wantTasks)
	}
	wantNodes := append(before.nodes, domain.NodeOccupancy{
		Name: "node-c", Capacity: 1, Free: 0, Slots: []domain.Slot{{Number: 0, TaskID: c.ID}},
	})
	if !reflect.DeepEqual(after.nodes, wantNodes) {
		t.Errorf("occupancy after restart = %+v, want %+v", after.nodes, wantNodes)
	}
	wantHistory := before.history
	wantHistory[c.ID] = append(wantHistory[c.ID], domain.TaskEvent{
		Kind: domain.Admitted, OccurredAt: at, Details: domain.EventDetails{NodeName: "node-c", SlotNumbers: []int{0}},
	})
	if !reflect.DeepEqual(after.history, wantHistory) {
		t.Errorf("history after restart = %+v, want %+v", after.history, wantHistory)
	}
}

func requireRejectedRestart(t *testing.T, path, nodes string, before platformState) error {
	t.Helper()
	cfg, err := config.Parse([]string{"--nodes=" + nodes})
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var logs bytes.Buffer
	svc := service.New(db, service.WithClock(func() time.Time { return fixedTime.Add(time.Hour) }),
		service.WithStartupLogger(slog.New(slog.NewTextHandler(&logs, nil))))
	resumed, err := svc.Resume(t.Context(), cfg.Mode, cfg.Topology)
	if resumed || err == nil {
		t.Fatalf("Resume with %s = %v, %v, want startup failure", nodes, resumed, err)
	}
	if strings.Contains(logs.String(), "topology changed") {
		t.Errorf("rolled-back changes were logged: %s", logs.String())
	}
	requireUnchanged(t, svc, before)
	servicetest.CheckInvariants(t, svc, domain.RunnableFirst)
	return err
}

func TestScaleDownStillRejectedWithoutChanges(t *testing.T) {
	for _, nodes := range []string{
		"node-a:3,node-b:2",
		"node-a:4",
		"node-a:4,node-z:2",
		"node-a:2,node-b:4",
	} {
		t.Run(nodes, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			before := seedFullCluster(t, path)
			err := requireRejectedRestart(t, path, nodes, before)
			if err.Error() != "拓扑变化的对账尚未实现" {
				t.Fatalf("unexpected rejection: %v", err)
			}
		})
	}
}

func TestScaleUpRollsBackAndCanRetry(t *testing.T) {
	const addNode = "node-a:4,node-b:2,node-c:1"
	const growNode = "node-a:6,node-b:2"
	for _, tc := range []struct{ name, nodes, trigger string }{
		{"insert node", addNode, "INSERT ON nodes WHEN NEW.name = 'node-c'"},
		{"insert first slot", addNode, "INSERT ON slots WHEN NEW.node_name = 'node-c'"},
		{"update capacity", growNode, "UPDATE OF capacity ON nodes WHEN NEW.name = 'node-a'"},
		{"insert last slot", growNode, "INSERT ON slots WHEN NEW.node_name = 'node-a' AND NEW.slot_number = 5"},
		{"admission event", addNode, `INSERT ON task_events
			WHEN NEW.kind = 'ADMITTED' AND NEW.task_id = (SELECT id FROM tasks WHERE name = 'C')`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			restart := func(path string) platformState {
				t.Helper()
				p := startPlatform(t, path, []string{"--nodes=" + tc.nodes},
					service.WithClock(func() time.Time { return fixedTime.Add(time.Hour) }))
				servicetest.CheckInvariants(t, p.svc, domain.RunnableFirst)
				after := snapshot(t, p.svc)
				p.checkAndClose()
				return after
			}
			dir := t.TempDir()
			baseline := filepath.Join(dir, "baseline.db")
			seedFullCluster(t, baseline)
			want := restart(baseline)

			path := filepath.Join(dir, "platform.db")
			before := seedFullCluster(t, path)
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			// Fail only this statement. The service must roll back all earlier writes.
			marker := "injected failure: " + tc.name
			trigger := fmt.Sprintf("CREATE TRIGGER fail_scale_up BEFORE %s BEGIN SELECT RAISE(ABORT, '%s'); END", tc.trigger, marker)
			if _, err := db.ExecContext(t.Context(), trigger); err != nil {
				t.Fatal(err)
			}
			err = requireRejectedRestart(t, path, tc.nodes, before)
			if cause := errors.Unwrap(err); cause == nil || !strings.Contains(cause.Error(), marker) {
				t.Fatalf("startup failed for an unexpected reason: %v", err)
			}
			if _, err := db.ExecContext(t.Context(), "DROP TRIGGER fail_scale_up"); err != nil {
				t.Fatal(err)
			}
			if got := restart(path); !reflect.DeepEqual(got, want) {
				t.Errorf("retry = %+v, want clean restart %+v", got, want)
			}
		})
	}
}
