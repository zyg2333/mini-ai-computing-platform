// Package k8s performs Kubernetes operations without accessing platform storage.
package k8s

const (
	managedByLabel = "mini-ai-platform.io/managed-by"
	taskIDLabel    = "mini-ai-platform.io/task-id"
	roundLabel     = "mini-ai-platform.io/round"
	GPUNodeLabel   = "mini-ai-platform.io/gpu-node"
	gpuResource    = "nvidia.com/gpu"
)

func managedSelector(managedBy string) string {
	return managedByLabel + "=" + managedBy
}

// observedScope is the namespace and label selector of one watched resource.
// The gate watch and the platform informers share only these parameters.
type observedScope struct {
	namespace, selector string
}

func observedScopes(namespace, managedBy string) (nodes, jobs, pods observedScope) {
	managed := observedScope{namespace, managedSelector(managedBy)}
	return observedScope{"", GPUNodeLabel + "=true"}, managed, managed
}

// Claim checks and conditional patches must agree on every ownership label.
var ownershipLabels = [...]string{managedByLabel, taskIDLabel, roundLabel}

// Ignore extra labels added by Kubernetes, but require all three ownership labels.
func matchesOwnership(want, actual map[string]string) bool {
	for _, key := range ownershipLabels {
		if want[key] == "" || actual[key] != want[key] {
			return false
		}
	}
	return true
}
