package service_test

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

const concurrentRounds = 200

func TestConcurrentCompleteAndCancel(t *testing.T) {
	var completed, canceled int
	for i := range concurrentRounds {
		t.Run(strconv.Itoa(i+1), func(t *testing.T) {
			p, before := startFullCluster(t, "")
			aID := before.Tasks[0].ID
			complete, cancel := endConcurrently(t, aID, p.svc.Complete, p.svc.Cancel)
			if complete.change.Changed {
				want := service.StateConflictError{ID: aID, Status: domain.Completed, Operation: service.OperationCancel}
				requireStateConflict(t, cancel.err, want, "取消")
				requireAEndedOnce(t, p.svc, before, complete, domain.Completed)
				completed++
			} else {
				want := service.StateConflictError{ID: aID, Status: domain.Canceled, Operation: service.OperationComplete}
				requireStateConflict(t, complete.err, want, "完成")
				requireAEndedOnce(t, p.svc, before, cancel, domain.Canceled)
				canceled++
			}
			p.checkAndClose()
		})
	}
	t.Logf("winners: complete=%d cancel=%d", completed, canceled)
}

func TestConcurrentCompletions(t *testing.T) {
	for i := range concurrentRounds {
		t.Run(strconv.Itoa(i+1), func(t *testing.T) {
			p, before := startFullCluster(t, "")
			aID := before.Tasks[0].ID
			winner, repeat := endConcurrently(t, aID, p.svc.Complete, p.svc.Complete)
			if repeat.change.Changed {
				winner, repeat = repeat, winner
			}
			if repeat.err != nil || !reflect.DeepEqual(repeat.change.Task, winner.change.Task) {
				t.Errorf("repeat completion = %+v, %v, want unchanged task %+v", repeat.change, repeat.err, winner.change.Task)
			}
			requireAEndedOnce(t, p.svc, before, winner, domain.Completed)
			p.checkAndClose()
		})
	}
}

type endOperation func(context.Context, string) (service.TaskChange, error)

type endResult struct {
	change service.TaskChange
	err    error
}

func endConcurrently(t *testing.T, id string, first, second endOperation) (endResult, endResult) {
	t.Helper()
	ctx := t.Context()
	var results [2]endResult
	var ready, done sync.WaitGroup
	ready.Add(2)
	start := make(chan struct{})
	for i, end := range [2]endOperation{first, second} {
		done.Go(func() {
			ready.Done()
			<-start
			results[i].change, results[i].err = end(ctx, id)
		})
	}
	ready.Wait()
	close(start)
	done.Wait()

	if results[0].change.Changed == results[1].change.Changed {
		t.Fatalf("concurrent requests = %+v, want exactly one change", results)
	}
	return results[0], results[1]
}

func requireAEndedOnce(t *testing.T, svc *service.Service, before servicetest.Snapshot, winner endResult, status domain.TaskStatus) {
	t.Helper()
	want := snapshotAfterEndingA(before, status)
	requireTaskChanged(t, svc, want.Tasks[0], winner.change, winner.err)
	if got := servicetest.ReadSnapshot(t, svc); !reflect.DeepEqual(got, want) {
		t.Errorf("after concurrent requests = %+v, want %+v", got, want)
	}
}

// startFullCluster submits A, B, C in order. Only A, C and node-a may change.
func snapshotAfterEndingA(before servicetest.Snapshot, status domain.TaskStatus) servicetest.Snapshot {
	want := servicetest.Snapshot{
		Tasks:   slices.Clone(before.Tasks),
		Nodes:   slices.Clone(before.Nodes),
		History: maps.Clone(before.History),
	}
	a, c := &want.Tasks[0], &want.Tasks[2]
	a.Status, a.EndedAt, a.Placement = status, &fixedTime, nil
	endEvent := map[domain.TaskStatus]domain.EventKind{
		domain.Completed: domain.TaskCompleted,
		domain.Canceled:  domain.TaskCanceled,
	}[status]
	want.History[a.ID] = append(slices.Clone(before.History[a.ID]), domain.TaskEvent{
		Kind: endEvent, OccurredAt: fixedTime, Details: domain.EventDetails{NodeName: "node-a", SlotNumbers: []int{0, 1, 2, 3}},
	})
	c.Status, c.AdmittedAt, c.QueueReason = domain.Running, &fixedTime, nil
	c.Placement = &domain.Placement{NodeName: "node-a", SlotNumbers: []int{0}}
	want.History[c.ID] = append(slices.Clone(before.History[c.ID]), domain.TaskEvent{
		Kind: domain.Admitted, OccurredAt: fixedTime, Details: domain.EventDetails{NodeName: "node-a", SlotNumbers: []int{0}},
	})
	want.Nodes[0] = domain.NodeOccupancy{Name: "node-a", Capacity: 4, Free: 3, Slots: []domain.Slot{
		{Number: 0, TaskID: c.ID}, {Number: 1}, {Number: 2}, {Number: 3},
	}}
	return want
}
