package service_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

func TestSameConfigRestartPreservesCompletedAndRunningTasks(t *testing.T) {
	p, full := startFullCluster(t, "")
	a, b, c := full.Tasks[0], full.Tasks[1], full.Tasks[2]
	before := completeAAndCheckAdmissionOfC(t, p.svc, a, b, c, fixedTime)

	restarted := p.restart(t, nil, servicetest.WithTaskIDs(4), withAdvancingClock(fixedTime.Add(time.Hour)))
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
			if seed > defaultSeeds {
				t.Logf("replay: TASK_RELIABILITY_EXTRA_SEEDS=%d go test -count=1 -v ./internal/service -run '^%s$'", seed-defaultSeeds, t.Name())
			}
			runTaskSequence(t, seed)
		})
	}
}

func runTaskSequence(t *testing.T, seed uint64) {
	const stepsPerSeed = 50
	rng := rand.New(rand.NewPCG(seed, 0))
	nodes := make([]string, 1+rng.IntN(3))
	limit := 0
	for i := range nodes {
		capacity := 1 + rng.IntN(6)
		nodes[i] = fmt.Sprintf("gpu-%d:%d", i+1, capacity)
		limit = max(limit, capacity)
	}

	topology := strings.Join(nodes, ",")
	ids := servicetest.WithTaskIDs()
	now := fixedTime
	clock := service.WithClock(func() time.Time { return now })
	policies := domain.DefaultSchedulingPolicies()
	args := func() []string {
		return []string{
			"--nodes=" + topology,
			"--queue-policy=" + string(policies.Queue),
			"--placement=" + string(policies.Placement),
		}
	}

	t.Logf("seed=%d start %s %s %s", seed, topology, policies.Queue, policies.Placement)
	p := startPlatform(t, "", args(), ids, clock)
	servicetest.CheckInvariants(t, p.svc, policies.Queue)
	for step := 1; step <= stepsPerSeed; step++ {
		now = now.Add(time.Second)
		switch rng.IntN(10) {
		case 0, 1, 2, 3:
			randomSubmit(t, rng, p.svc, step, limit)
		case 4, 5, 6, 7:
			randomEndTask(t, rng, p.svc, step, now)
		case 8:
			t.Logf("%02d restart same-config %s %s", step, policies.Queue, policies.Placement)
			before := servicetest.ReadSnapshot(t, p.svc)
			p = p.restart(t, args(), ids, clock)
			requireUnchanged(t, p.svc, before)
		case 9:
			next := differentPolicies(rng, policies)
			t.Logf("%02d restart change-policy %s %s -> %s %s", step, policies.Queue, policies.Placement, next.Queue, next.Placement)
			policies = next
			p = p.restart(t, args(), ids, clock)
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

	requireRejectedGPURequest(t, svc, name, gpus, limit)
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
		// WithTaskIDs assigns suffixes from 1, leaving this valid UUID unused.
		const missingID = "00000000-0000-4000-8000-000000000000"
		t.Logf("%02d %s missing id=%s", step, op, missingID)
		_, err := end(t.Context(), missingID)
		if notFound, ok := errors.AsType[*service.TaskNotFoundError](err); !ok || notFound.ID != missingID {
			t.Errorf("got %#v, want task not found for %s", err, missingID)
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
		requireUnchangedTaskResult(t, task, result, err)
	default:
		want := service.StateConflictError{ID: task.ID, Status: task.Status, Operation: op}
		requireStateConflict(t, err, want, label)
	}
	requireUnchanged(t, svc, before)
}
