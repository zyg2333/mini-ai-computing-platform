// Package servicetest provides deterministic task IDs and independent invariant
// checks for service and startup tests.
package servicetest

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
)

// CheckInvariants cross-checks the public views independently of the scheduler. Cleanup runs
// after t.Context is canceled, but before the test closes the database.
func CheckInvariants(t *testing.T, svc *service.Service, policy domain.QueuePolicy) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	nodes, err := svc.NodeOccupancy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := svc.ListTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}

	type slotKey struct {
		node   string
		number int
	}
	owners := make(map[slotKey]string)
	var maxCapacity, maxFree int
	for _, node := range nodes {
		used := 0
		for i, slot := range node.Slots {
			if slot.Number != i {
				t.Errorf("I1: %s slot %d has number %d", node.Name, i, slot.Number)
			}
			if slot.TaskID != "" {
				key := slotKey{node.Name, slot.Number}
				if _, exists := owners[key]; exists {
					t.Errorf("I1: duplicate slot %v", key)
				}
				owners[key] = slot.TaskID
				used++
			}
		}
		if len(node.Slots) != node.Capacity || node.Free+used != node.Capacity {
			t.Errorf("I4: inconsistent occupancy %+v", node)
		}
		maxCapacity = max(maxCapacity, node.Capacity)
		maxFree = max(maxFree, node.Capacity-used)
	}
	seenQueued := false
	for _, task := range tasks {
		history, err := svc.TaskEvents(ctx, task.ID)
		if err != nil {
			t.Fatalf("I6: events for %s: %v", task.ID, err)
		}
		checkTaskHistory(t, task, history)
		if !task.Status.IsTerminal() && task.RequestedGPUs > int64(maxCapacity) {
			t.Errorf("I5: %s requests %d, limit %d", task.Name, task.RequestedGPUs, maxCapacity)
		}
		if task.Status == domain.Queued {
			// In strict FIFO only the first queued task is eligible.
			if (policy != domain.StrictFIFO || !seenQueued) && task.RequestedGPUs <= int64(maxFree) {
				t.Errorf("I8: %s is queued but fits (%d free)", task.Name, maxFree)
			}
			seenQueued = true
		}
		p := task.Placement
		if task.Status != domain.Running {
			if p != nil {
				t.Errorf("I3/I6: %s in %s has placement %+v", task.Name, task.Status, p)
			}
			continue
		}
		if p == nil || int64(len(p.SlotNumbers)) != task.RequestedGPUs {
			t.Errorf("I2: %s requests %d, placement %+v", task.Name, task.RequestedGPUs, p)
			continue
		}
		for _, number := range p.SlotNumbers {
			key := slotKey{p.NodeName, number}
			if owner, ok := owners[key]; !ok || owner != task.ID {
				t.Errorf("I1/I2: %s claims %v, remaining owner %q", task.ID, key, owner)
			}
			delete(owners, key)
		}
	}
	if len(owners) != 0 {
		t.Errorf("I2/I3: occupied slots missing from running tasks: %v", owners)
	}
}

func checkTaskHistory(t *testing.T, task domain.Task, history []domain.TaskEvent) {
	t.Helper()
	var want []domain.EventKind
	switch task.Status {
	case domain.Queued:
		want = []domain.EventKind{domain.Submitted}
	case domain.Running:
		want = []domain.EventKind{domain.Submitted, domain.Admitted}
	case domain.Completed:
		want = []domain.EventKind{domain.Submitted, domain.Admitted, domain.TaskCompleted}
	case domain.Canceled:
		if task.AdmittedAt == nil {
			want = []domain.EventKind{domain.Submitted, domain.TaskCanceled}
		} else {
			want = []domain.EventKind{domain.Submitted, domain.Admitted, domain.TaskCanceled}
		}
	default:
		t.Errorf("I6: %s has unknown status %q", task.ID, task.Status)
		return
	}
	kinds := make([]domain.EventKind, len(history))
	for i, event := range history {
		kinds[i] = event.Kind
	}
	if !slices.Equal(kinds, want) {
		t.Errorf("I6: %s in %s has events %v, want %v", task.ID, task.Status, kinds, want)
		return
	}

	var assigned domain.EventDetails
	if len(history) > 1 && history[1].Kind == domain.Admitted {
		admission := history[1]
		if task.AdmittedAt == nil || *task.AdmittedAt != admission.OccurredAt {
			t.Errorf("I6: %s admitted at %v, event at %v", task.ID, task.AdmittedAt, admission.OccurredAt)
		}
		assigned = admission.Details
		if assigned.NodeName == "" || int64(len(assigned.SlotNumbers)) != task.RequestedGPUs {
			t.Errorf("I6: %s requested %d GPUs, admission %+v", task.ID, task.RequestedGPUs, assigned)
		}
	} else if task.AdmittedAt != nil {
		t.Errorf("I6: %s has admission time %v without admission", task.ID, task.AdmittedAt)
	}

	if task.Status == domain.Queued || task.Status == domain.Running {
		if task.EndedAt != nil {
			t.Errorf("I6: %s in %s has end time %v", task.ID, task.Status, task.EndedAt)
		}
		return
	}
	end := history[len(history)-1]
	if task.EndedAt == nil || *task.EndedAt != end.OccurredAt {
		t.Errorf("I6: %s ended at %v, event at %v", task.ID, task.EndedAt, end.OccurredAt)
	}
	if end.Details.NodeName != assigned.NodeName || !slices.Equal(end.Details.SlotNumbers, assigned.SlotNumbers) {
		t.Errorf("I6: %s released %+v, assigned %+v", task.ID, end.Details, assigned)
	}
}

// CheckQuotaInvariants reconciles the resource view with individual tasks
// without using the scheduler or the store's aggregate. Call between writes.
func CheckQuotaInvariants(t *testing.T, svc *service.Service) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tasks, err := svc.ListTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var held int
	for _, task := range tasks {
		if task.Placement != nil {
			t.Errorf("Kubernetes task %s owns slots: %+v", task.ID, task.Placement)
		}
		if task.Status == domain.Running || task.Status == domain.Canceling {
			held += int(task.RequestedGPUs)
		}
		events, err := svc.TaskEvents(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		checkQuotaEnd(t, task, events)
	}
	view, err := svc.QuotaCluster(ctx)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, node := range view.Capacity.Nodes {
		if node.Eligible {
			total += node.AllocatableGPUs
		}
	}
	if view.Admitted != held || view.Remaining() != max(0, total-held) {
		t.Errorf("admitted %d, remaining %d for %d held out of %d", view.Admitted, view.Remaining(), held, total)
	}
}

// A late POD_STARTED can follow the one terminal event.
func checkQuotaEnd(t *testing.T, task domain.Task, events []domain.TaskEvent) {
	t.Helper()
	ends := 0
	for _, event := range events {
		switch event.Kind {
		case domain.TaskCompleted, domain.TaskFailed, domain.TaskCanceled:
			ends++
		default:
			continue
		}
		if string(event.Kind) != string(task.Status) || task.EndedAt == nil || !event.OccurredAt.Equal(*task.EndedAt) {
			t.Errorf("%s in %s ended at %v, event %+v", task.ID, task.Status, task.EndedAt, event)
		}
		var released int64
		if task.AdmittedAt != nil {
			released = task.RequestedGPUs
		}
		d := event.Details
		if d.Round != task.Round || int64(d.GPUs) != released || d.NodeName != "" || len(d.SlotNumbers) > 0 || d.FailureReason != task.FailureReason {
			t.Errorf("unexpected end details for %+v: %+v", task, d)
		}
	}
	if task.Status.IsTerminal() && ends != 1 || !task.Status.IsTerminal() && ends != 0 {
		t.Errorf("%s in %s has %d end events", task.ID, task.Status, ends)
	}
}
