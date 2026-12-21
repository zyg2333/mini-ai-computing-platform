package scheduler_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestDependencyDirection(t *testing.T) {
	// Inspect the entire production graph, including dependencies of domain.
	const format = `{{if and .DepOnly (or (not .Standard) (eq .ImportPath "database/sql" "net/http"))}}{{.ImportPath}}{{end}}`
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "-f", format, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, out)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		if dep != "github.com/zyg2333/mini-ai-computing-platform/internal/domain" {
			t.Errorf("scheduler must not depend on %s", dep)
		}
	}
}
