package main

import (
	"fmt"
	"strconv"
)

const (
	managerLabel = "mini-ai-platform.io/managed-by"
	manager      = "mini-ai-gate"
)

// JobIdentity identifies one execution of a task in the gate experiments.
type JobIdentity struct {
	TaskID string
	Round  int
}

func (id JobIdentity) Name() (string, error) {
	name := fmt.Sprintf("mini-ai-t%s-r%d", id.TaskID, id.Round)
	if len(name) > 63 {
		return "", fmt.Errorf("job name %q exceeds 63 characters", name)
	}
	return name, nil
}

func (id JobIdentity) Labels() map[string]string {
	return map[string]string{
		managerLabel:                  manager,
		"mini-ai-platform.io/task-id": id.TaskID,
		"mini-ai-platform.io/round":   strconv.Itoa(id.Round),
	}
}

func (id JobIdentity) Matches(labels map[string]string) bool {
	for key, want := range id.Labels() {
		if value, ok := labels[key]; !ok || value != want {
			return false
		}
	}
	return true
}
