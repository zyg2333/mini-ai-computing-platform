// Package k8s performs Kubernetes operations without accessing platform storage.
package k8s

const (
	managedByLabel = "mini-ai-platform.io/managed-by"
	taskIDLabel    = "mini-ai-platform.io/task-id"
	roundLabel     = "mini-ai-platform.io/round"
	GPUNodeLabel   = "mini-ai-platform.io/gpu-node"
)

func managedSelector(managedBy string) string {
	return managedByLabel + "=" + managedBy
}

// Ignore extra labels added by Kubernetes, but require all three ownership labels.
func matchesOwnership(want, actual map[string]string) bool {
	for _, key := range []string{managedByLabel, taskIDLabel, roundLabel} {
		if want[key] == "" || actual[key] != want[key] {
			return false
		}
	}
	return true
}
