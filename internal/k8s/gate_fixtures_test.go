package k8s

import (
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
)

const (
	namespace      = "mini-ai-gate"
	managedByValue = "mini-ai-gate"
	testTaskID     = "6681de48-9bf7-4fb4-a16c-6be2c2ed9eab"
	testPrefix     = "mini-ai-t" + testTaskID + "-r"
)

func testIdentity(t *testing.T, round int64) jobmanifest.Identity {
	t.Helper()
	id, err := jobmanifest.NewIdentity(testTaskID, round, managedByValue)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
