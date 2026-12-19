package servicetest

import (
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
)

type Snapshot struct {
	Tasks   []domain.Task
	Nodes   []domain.NodeOccupancy
	History map[string][]domain.TaskEvent
}

// ReadSnapshot collects all public state while the test has no concurrent writers.
func ReadSnapshot(t *testing.T, svc *service.Service) Snapshot {
	t.Helper()
	tasks, err := svc.ListTasks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := svc.NodeOccupancy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	history := make(map[string][]domain.TaskEvent, len(tasks))
	for _, task := range tasks {
		history[task.ID], err = svc.TaskEvents(t.Context(), task.ID)
		if err != nil {
			t.Fatalf("events for %s: %v", task.ID, err)
		}
	}
	return Snapshot{Tasks: tasks, Nodes: nodes, History: history}
}
