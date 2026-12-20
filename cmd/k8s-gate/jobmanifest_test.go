package main

import (
	"maps"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
)

// Remove after the gate switches to the shared identity constructor in 08K.
func TestGateAndPlatformJobIdentity(t *testing.T) {
	gate := JobIdentity{TaskID: "9d58a71a-76d6-49c9-8144-74a9054e33b6", Round: 7}
	name, err := gate.Name()
	if err != nil {
		t.Fatal(err)
	}
	platform, err := jobmanifest.NewIdentity(gate.TaskID, int64(gate.Round), jobmanifest.DefaultParameters().ManagedBy)
	if err != nil {
		t.Fatal(err)
	}
	if name != platform.Name {
		t.Errorf("gate name %q, platform name %q", name, platform.Name)
	}
	const managedByKey = "mini-ai-platform.io/managed-by"
	labels := gate.Labels()
	if len(labels) != 3 || labels[managedByKey] != "mini-ai-gate" || platform.Labels[managedByKey] != "mini-ai-platform" {
		t.Fatalf("unexpected ownership: gate %v, platform %v", labels, platform.Labels)
	}
	labels[managedByKey] = platform.Labels[managedByKey]
	if !maps.Equal(labels, platform.Labels) {
		t.Errorf("identity differs after normalizing owner: gate %v, platform %v", labels, platform.Labels)
	}
}
