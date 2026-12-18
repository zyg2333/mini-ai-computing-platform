package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
)

// Cross-check the two public views independently of the scheduler. Cleanup runs
// after t.Context is canceled, but before the test closes the database.
func checkInvariants(t *testing.T, svc *service.Service) {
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
	for _, task := range tasks {
		if !task.Status.IsTerminal() && task.RequestedGPUs > maxCapacity {
			t.Errorf("I5: %s requests %d, limit %d", task.Name, task.RequestedGPUs, maxCapacity)
		}
		if task.Status == domain.Queued && task.RequestedGPUs <= maxFree {
			t.Errorf("I8: %s is queued but fits (%d free)", task.Name, maxFree)
		}
		p := task.Placement
		if task.Status != domain.Running {
			if p != nil {
				t.Errorf("I3: %s in %s has placement %+v", task.Name, task.Status, p)
			}
			continue
		}
		if p == nil || len(p.SlotNumbers) != task.RequestedGPUs {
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
