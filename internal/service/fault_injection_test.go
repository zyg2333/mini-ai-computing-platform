package service_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

type writeFault struct {
	name, trigger string
}

func injectWriteFailure(t *testing.T, path, trigger string, attempt func() error) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// ABORT fails only this statement. The service must roll back earlier writes.
	marker := "injected failure: " + t.Name()
	stmt := fmt.Sprintf("CREATE TRIGGER fail_write BEFORE %s BEGIN SELECT RAISE(ABORT, '%s'); END", trigger, marker)
	if _, err := db.ExecContext(t.Context(), stmt); err != nil {
		t.Fatal(err)
	}
	failure := attempt()
	if _, err := db.ExecContext(t.Context(), "DROP TRIGGER fail_write"); err != nil {
		t.Fatal(err)
	}
	for cause := failure; cause != nil; cause = errors.Unwrap(cause) {
		if strings.Contains(cause.Error(), marker) {
			return
		}
	}
	t.Fatalf("expected %q in error chain, got %v", marker, failure)
}

// Each fixture uses distinct names, including for tasks inserted during the operation.
func eventFault(task string, kind domain.EventKind) writeFault {
	return writeFault{
		"insert " + string(kind) + " event",
		fmt.Sprintf("INSERT ON task_events WHEN NEW.kind = '%s' AND NEW.task_id = (SELECT id FROM tasks WHERE name = '%s')", kind, task),
	}
}

func statusFault(task string, status domain.TaskStatus) writeFault {
	return writeFault{
		"set " + string(status),
		fmt.Sprintf("UPDATE OF status ON tasks WHEN NEW.name = '%s' AND NEW.status = '%s'", task, status),
	}
}

func admissionFaults(task string) []writeFault {
	return []writeFault{
		statusFault(task, domain.Running),
		{"assign slot", fmt.Sprintf("UPDATE OF task_id ON slots WHEN NEW.task_id = (SELECT id FROM tasks WHERE name = '%s')", task)},
		eventFault(task, domain.Admitted),
	}
}

func requireRetryMatchesCleanRun(t *testing.T, retry, clean servicetest.Snapshot) {
	t.Helper()
	if !reflect.DeepEqual(retry, clean) {
		t.Errorf("retry snapshot = %+v, want clean run %+v", retry, clean)
	}
}

func TestSubmitRollsBackAndCanRetry(t *testing.T) {
	// Skip the ID consumed by the failed submission in each clean run.
	for _, tc := range []struct {
		task        string
		gpus        int
		queued      bool
		baselineIDs []int
	}{
		{"A", 4, false, []int{2}},
		{"C", 1, true, []int{1, 2, 4}},
	} {
		start := func(t *testing.T, path string, ids ...int) *service.Service {
			t.Helper()
			svc := startPlatform(t, path, nil, servicetest.WithTaskIDs(ids...)).svc
			servicetest.CheckInvariants(t, svc, domain.RunnableFirst)
			if tc.queued {
				requirePlacement(t, submitAndCheck(t, svc, "A", 4), "node-a", 0, 1, 2, 3)
				requirePlacement(t, submitAndCheck(t, svc, "B", 2), "node-b", 0, 1)
			}
			return svc
		}
		faults := []writeFault{
			{"insert task", fmt.Sprintf("INSERT ON tasks WHEN NEW.name = '%s'", tc.task)},
			eventFault(tc.task, domain.Submitted),
		}
		baseline := start(t, "", tc.baselineIDs...)
		want := submitAndCheck(t, baseline, tc.task, tc.gpus)
		if tc.queued {
			requireQueued(t, want, domain.QueueReason{Kind: domain.InsufficientTotal})
		} else {
			requirePlacement(t, want, "node-a", 0, 1, 2, 3)
			faults = append(faults, admissionFaults(tc.task)...)
		}
		clean := servicetest.ReadSnapshot(t, baseline)
		for _, fault := range faults {
			t.Run(tc.task+"/"+fault.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "platform.db")
				svc := start(t, path)
				before := servicetest.ReadSnapshot(t, svc)
				injectWriteFailure(t, path, fault.trigger, func() error {
					_, err := svc.Submit(t.Context(), tc.task, int64(tc.gpus))
					internal, ok := errors.AsType[*service.InternalError](err)
					if !ok {
						t.Fatalf("submit %s returned %v, want internal error", tc.task, err)
					}
					return internal
				})
				requireUnchanged(t, svc, before)
				servicetest.CheckInvariants(t, svc, domain.RunnableFirst)
				if got := submitAndCheck(t, svc, tc.task, tc.gpus); !reflect.DeepEqual(got, want) {
					t.Errorf("retry = %+v, want clean submission %+v", got, want)
				}
				requireRetryMatchesCleanRun(t, servicetest.ReadSnapshot(t, svc), clean)
			})
		}
	}
}

func startBlockedQueue(t *testing.T, path string) (testPlatform, servicetest.Snapshot) {
	t.Helper()
	p := startPlatform(t, path, []string{"--queue-policy=strict-fifo"}, servicetest.WithTaskIDs())
	servicetest.CheckInvariants(t, p.svc, domain.StrictFIFO)
	add := func(name string, gpus int) domain.Task {
		t.Helper()
		task := submit(t, p.svc, name, gpus)
		servicetest.CheckInvariants(t, p.svc, domain.StrictFIFO)
		return task
	}
	requirePlacement(t, add("A", 4), "node-a", 0, 1, 2, 3)
	requirePlacement(t, add("B", 1), "node-b", 0)
	requireQueued(t, add("D", 2), domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 1})
	requireQueued(t, add("E", 1), domain.QueueReason{Kind: domain.BlockedByHead})
	return p, servicetest.ReadSnapshot(t, p.svc)
}

func TestEndTaskRollsBackAndCanRetry(t *testing.T) {
	releaseA := writeFault{"release slots", `UPDATE OF task_id ON slots
		WHEN OLD.task_id = (SELECT id FROM tasks WHERE name = 'A') AND NEW.task_id IS NULL`}
	for _, tc := range []struct {
		name       string
		start      func(*testing.T, string) (testPlatform, servicetest.Snapshot)
		policy     domain.QueuePolicy
		targetName string
		end        func(*service.Service, context.Context, string) (service.TaskChange, error)
		faults     []writeFault
	}{
		{
			name: "complete running", start: startFullCluster, policy: domain.RunnableFirst,
			targetName: "A", end: (*service.Service).Complete,
			faults: append([]writeFault{
				statusFault("A", domain.Completed), releaseA, eventFault("A", domain.TaskCompleted),
			}, admissionFaults("C")...),
		},
		{
			name: "cancel running", start: startFullCluster, policy: domain.RunnableFirst,
			targetName: "A", end: (*service.Service).Cancel,
			faults: append([]writeFault{
				statusFault("A", domain.Canceled), releaseA, eventFault("A", domain.TaskCanceled),
			}, admissionFaults("C")...),
		},
		{
			name: "cancel queue head", start: startBlockedQueue, policy: domain.StrictFIFO,
			targetName: "D", end: (*service.Service).Cancel,
			faults: append([]writeFault{
				statusFault("D", domain.Canceled), eventFault("D", domain.TaskCanceled),
			}, admissionFaults("E")...),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			baseline, initial := tc.start(t, "")
			target := slices.IndexFunc(initial.Tasks, func(task domain.Task) bool {
				return task.Name == tc.targetName
			})
			if target < 0 {
				t.Fatalf("missing target task %q in initial snapshot", tc.targetName)
			}
			id := initial.Tasks[target].ID
			want, err := tc.end(baseline.svc, t.Context(), id)
			if err != nil || !want.Changed {
				t.Fatalf("clean operation = %+v, %v, want changed", want, err)
			}
			servicetest.CheckInvariants(t, baseline.svc, tc.policy)
			clean := servicetest.ReadSnapshot(t, baseline.svc)

			for _, fault := range tc.faults {
				t.Run(fault.name, func(t *testing.T) {
					path := filepath.Join(t.TempDir(), "platform.db")
					p, before := tc.start(t, path)
					injectWriteFailure(t, path, fault.trigger, func() error {
						result, err := tc.end(p.svc, t.Context(), id)
						internal, ok := errors.AsType[*service.InternalError](err)
						if !ok || result.Changed {
							t.Fatalf("end task = %+v, %v, want internal error without change", result, err)
						}
						return internal
					})
					requireUnchanged(t, p.svc, before)
					servicetest.CheckInvariants(t, p.svc, tc.policy)
					got, err := tc.end(p.svc, t.Context(), id)
					requireTaskChanged(t, p.svc, want.Task, got, err)
					servicetest.CheckInvariants(t, p.svc, tc.policy)
					requireRetryMatchesCleanRun(t, servicetest.ReadSnapshot(t, p.svc), clean)
				})
			}
		})
	}
}
