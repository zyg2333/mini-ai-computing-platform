package k8s_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestDependencyDirection(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, out)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		switch dep {
		case "github.com/zyg2333/mini-ai-computing-platform/internal/store", "database/sql":
			t.Errorf("k8s must not depend on %s", dep)
		}
	}
}
