package domain_test

import (
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

func TestTaskTransitions(t *testing.T) {
	for _, tc := range []struct {
		mode    domain.ExecutionMode
		from    domain.TaskStatus
		allowed map[domain.TaskStatus]bool
	}{
		{domain.ModeSim, domain.Running, map[domain.TaskStatus]bool{domain.Completed: true, domain.Canceled: true}},
		{domain.ModeK8s, domain.Queued, map[domain.TaskStatus]bool{domain.Running: true, domain.Canceled: true}},
		{domain.ModeK8s, domain.Running, map[domain.TaskStatus]bool{domain.Completed: true, domain.Failed: true, domain.Canceling: true}},
		{domain.ModeK8s, domain.Canceling, map[domain.TaskStatus]bool{domain.Canceled: true}},
		{domain.ModeK8s, domain.Completed, nil},
		{domain.ModeK8s, domain.Canceled, nil},
		{domain.ModeK8s, domain.Failed, nil},
	} {
		if tc.from.IsTerminal() != (tc.allowed == nil) {
			t.Errorf("unexpected terminal classification for %s", tc.from)
		}
		for _, next := range []domain.TaskStatus{domain.Queued, domain.Running, domain.Canceling, domain.Completed, domain.Canceled, domain.Failed} {
			task := domain.Task{Status: tc.from}
			err := task.TransitionTo(tc.mode, next)
			if (err == nil) != tc.allowed[next] || (err == nil && task.Status != next) || (err != nil && task.Status != tc.from) {
				t.Errorf("%s %s → %s: got %s, %v", tc.mode, tc.from, next, task.Status, err)
			}
		}
	}
}
