package service_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

func TestSameConfigRestartPreservesCompletedAndRunningTasks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	p, full := startFullCluster(t, path)
	a, b, c := full.Tasks[0], full.Tasks[1], full.Tasks[2]
	before := completeAAndCheckAdmissionOfC(t, p.svc, a, b, c, fixedTime)
	p.checkAndClose()

	restarted := startPlatform(t, path, nil, servicetest.WithTaskIDs(4), withAdvancingClock(fixedTime.Add(time.Hour)))
	requireUnchanged(t, restarted.svc, before)
}

func TestRandomizedTaskInvariants(t *testing.T) {
	const defaultSeeds = 20
	var extra uint64
	if raw := os.Getenv("TASK_RELIABILITY_EXTRA_SEEDS"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 32)
		if err != nil {
			t.Fatalf("TASK_RELIABILITY_EXTRA_SEEDS must be a non-negative integer, got %q", raw)
		}
		extra = n
	}
	for seed := uint64(1); seed <= defaultSeeds+extra; seed++ {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			runTaskSequence(t, seed)
		})
	}
}

func runTaskSequence(t *testing.T, seed uint64) {
	rng := rand.New(rand.NewPCG(seed, 0))
	nodes := make([]string, 1+rng.IntN(3))
	limit := 0
	for i := range nodes {
		capacity := 1 + rng.IntN(6)
		nodes[i] = fmt.Sprintf("gpu-%d:%d", i+1, capacity)
		limit = max(limit, capacity)
	}

	path := filepath.Join(t.TempDir(), "platform.db")
	ids := servicetest.WithTaskIDs()
	now := fixedTime
	clock := service.WithClock(func() time.Time { return now })
	policies := domain.DefaultSchedulingPolicies()
	start := func() testPlatform {
		args := []string{
			"--nodes=" + strings.Join(nodes, ","),
			"--queue-policy=" + string(policies.Queue),
			"--placement=" + string(policies.Placement),
		}
		return startPlatform(t, path, args, ids, clock)
	}

	t.Logf("seed=%d start %s %s %s", seed, strings.Join(nodes, ","), policies.Queue, policies.Placement)
	p := start()
	servicetest.CheckInvariants(t, p.svc, policies.Queue)
	for step := 1; step <= 50; step++ {
		now = now.Add(time.Second)
		switch rng.IntN(10) {
		case 0, 1, 2, 3:
			randomSubmit(t, rng, p.svc, step, limit)
		case 4, 5, 6, 7:
			randomEndTask(t, rng, p.svc, step, now)
		case 8:
			t.Logf("%02d restart %s %s", step, policies.Queue, policies.Placement)
			before := servicetest.ReadSnapshot(t, p.svc)
			p.checkAndClose()
			p = start()
			requireUnchanged(t, p.svc, before)
		case 9:
			policies = differentPolicies(rng, policies)
			t.Logf("%02d restart %s %s", step, policies.Queue, policies.Placement)
			p.checkAndClose()
			p = start()
		}
		servicetest.CheckInvariants(t, p.svc, policies.Queue)
		if t.Failed() {
			return
		}
	}
}

func differentPolicies(rng *rand.Rand, current domain.SchedulingPolicies) domain.SchedulingPolicies {
	next := current
	for next == current {
		next.Queue = [...]domain.QueuePolicy{domain.RunnableFirst, domain.StrictFIFO}[rng.IntN(2)]
		next.Placement = [...]domain.PlacementPolicy{domain.BestFit, domain.FirstFit}[rng.IntN(2)]
	}
	return next
}

func randomSubmit(t *testing.T, rng *rand.Rand, svc *service.Service, step, limit int) {
	t.Helper()
	name := fmt.Sprintf("task-%d", step)
	gpus := 1 + rng.IntN(limit)
	switch rng.IntN(10) {
	case 0:
		gpus = 0
	case 1:
		gpus = limit + 1
	}
	t.Logf("%02d submit %s gpus=%d", step, name, gpus)
	if gpus > 0 && gpus <= limit {
		submit(t, svc, name, gpus)
		return
	}

	before := servicetest.ReadSnapshot(t, svc)
	_, err := svc.Submit(t.Context(), name, gpus)
	if gpus == 0 {
		if invalid, ok := errors.AsType[*service.InvalidRequestError](err); !ok || invalid.Field != "requestedGPUs" {
			t.Errorf("submit returned %v, want invalid requestedGPUs", err)
		}
	} else if exceeded, ok := errors.AsType[*service.LimitExceededError](err); !ok || exceeded.Limit != limit {
		t.Errorf("submit returned %v, want exceeded limit %d", err, limit)
	}
	requireUnchanged(t, svc, before)
}

func randomEndTask(t *testing.T, rng *rand.Rand, svc *service.Service, step int, now time.Time) {
	t.Helper()
	before := servicetest.ReadSnapshot(t, svc)
	missing := len(before.Tasks) == 0 || rng.IntN(5) == 0
	var task domain.Task
	if !missing {
		task = before.Tasks[rng.IntN(len(before.Tasks))]
	}
	end, op, target, label := svc.Complete, service.OperationComplete, domain.Completed, "完成"
	if rng.IntN(2) == 0 {
		end, op, target, label = svc.Cancel, service.OperationCancel, domain.Canceled, "取消"
	}
	if missing {
		const id = "00000000-0000-4000-8000-000000000000"
		t.Logf("%02d %s missing id=%s", step, op, id)
		_, err := end(t.Context(), id)
		if notFound, ok := errors.AsType[*service.TaskNotFoundError](err); !ok || notFound.ID != id {
			t.Errorf("got %#v, want task not found for %s", err, id)
		}
		requireUnchanged(t, svc, before)
		return
	}

	t.Logf("%02d %s %s id=%s status=%s", step, op, task.Name, task.ID, task.Status)
	result, err := end(t.Context(), task.ID)
	switch {
	case task.Status == domain.Running || (task.Status == domain.Queued && op == service.OperationCancel):
		want := task
		want.Status, want.EndedAt = target, &now
		want.Placement, want.QueueReason = nil, nil
		requireTaskChanged(t, svc, want, result, err)
		return
	case task.Status == target:
		if err != nil || result.Changed || !reflect.DeepEqual(result.Task, task) {
			t.Errorf("repeat request = %+v, %v, want unchanged task %+v", result, err, task)
		}
	default:
		want := service.StateConflictError{ID: task.ID, Status: task.Status, Operation: op}
		requireStateConflict(t, err, want, label)
	}
	requireUnchanged(t, svc, before)
}
