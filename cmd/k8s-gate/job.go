package main

import (
	"fmt"
	"strconv"
)

const (
	managedByLabel  = "mini-ai-platform.io/managed-by"
	managedByValue  = "mini-ai-gate"
	managedSelector = managedByLabel + "=" + managedByValue
	taskIDLabel     = "mini-ai-platform.io/task-id"
	roundLabel      = "mini-ai-platform.io/round"
	gpuNodeLabel    = "mini-ai-platform.io/gpu-node"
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
		managedByLabel: managedByValue,
		taskIDLabel:    id.TaskID,
		roundLabel:     strconv.Itoa(id.Round),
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
