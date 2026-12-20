package main

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

func TestRunRejectsInvalidArgumentsBeforeStartup(t *testing.T) {
	for _, tc := range []struct {
		arg  string
		want string
	}{
		{"--unknown", "unknown"},
		{"--log-level=invalid", "log-level"},
		{"unexpected", "unexpected"},
		{"--db=", "db"},
		{"--addr=", "addr"},
		{"--mode=unknown", "unknown"},
		{"--mode=", "sim"},
		{"--queue-policy=unknown", "--queue-policy"},
		{"--queue-policy=", "--queue-policy"},
		{"--queue-policy=" + string(domain.NodeProtection), "--queue-policy"},
		{"--placement=unknown", "first-fit"},
		{"--placement=", "best-fit"},
	} {
		t.Run(tc.arg, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			err := run(t.Context(), []string{"--addr", "invalid", "--db", path, tc.arg})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("run returned %v, want argument error containing %q", err, tc.want)
			}
			if strings.HasPrefix(tc.arg, "--queue-policy=") && !strings.HasSuffix(err.Error(), "请选择 runnable-first 或 strict-fifo") {
				t.Fatalf("expected only the two online queue policies in the error, got %v", err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected no database file, stat returned %v", err)
			}
		})
	}
}

func TestRunRejectsInvalidKubernetesFlagsOnlyInKubernetesMode(t *testing.T) {
	for _, tc := range []struct {
		arg  string
		want string
	}{
		{"--namespace=", "--namespace"},
		{"--namespace=Platform_NS", "--namespace"},
		{"--run-seconds=0", "--run-seconds"},
		{"--run-seconds=-1", "--run-seconds"},
		{"--run-seconds=9223372036854775748", "--run-seconds"},
		{"--run-seconds=9223372036854775808", "--run-seconds"},
		{"--run-seconds=1.5", "--run-seconds"},
		{"--run-seconds=", "--run-seconds"},
	} {
		t.Run(tc.arg, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			err := run(t.Context(), []string{"--addr", "invalid", "--db", path, "--mode=k8s", tc.arg})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("run returned %v, want argument error containing %q", err, tc.want)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected no database file, stat returned %v", err)
			}
		})
	}
	// Sim mode ignores Kubernetes flags, even values Kubernetes mode would reject
	// or could not parse.
	for _, value := range []string{"0", "1.5", "", "08", "9223372036854775808"} {
		t.Run("sim ignores --run-seconds="+value, func(t *testing.T) {
			requireStartup(t, filepath.Join(t.TempDir(), "platform.db"),
				"--namespace=Platform_NS", "--run-seconds="+value, "--kube-context=")
		})
	}
}

func TestHelpListsOnlineQueuePolicies(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), os.Args[0], "run-platform",
		"--db", filepath.Join(t.TempDir(), "platform.db"), "--addr=invalid", "--help")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--help: %v\n%s", err, output)
	}
	usage := strings.Join(strings.Fields(string(output)), " ")
	if !strings.Contains(usage, "-queue-policy string queue policy (runnable-first, strict-fifo)") {
		t.Fatalf("expected only the two online queue policies in --help:\n%s", output)
	}
	for _, flag := range []string{"-kube-context string", "-namespace string", "-run-seconds seconds"} {
		if !strings.Contains(usage, flag) {
			t.Errorf("expected %s in --help:\n%s", flag, output)
		}
	}
	// The developer preview switch stays out of user-facing help.
	if strings.Contains(usage, previewEnv) || strings.Contains(strings.ToLower(usage), "preview") {
		t.Errorf("--help mentions the preview switch:\n%s", output)
	}
}

func TestRunRejectsInvalidTopologyBeforeOpeningDatabase(t *testing.T) {
	for _, tc := range []struct {
		nodes   string
		item    string
		problem string
	}{
		{"", "--nodes", "至少一个节点"},
		{"a:1,a:2", "a:2", "重复"},
		{"GPU_Node1:4", "GPU_Node1", "DNS-1123"},
		{"a:1,-b:2", "-b", "DNS-1123"},
		{"a-:2", "a-", "DNS-1123"},
		{"a.b:2", "a.b", "DNS-1123"},
		{strings.Repeat("x", 64) + ":1", strings.Repeat("x", 64), "DNS-1123"},
		{":4", ":4", "DNS-1123"},
		{"a:1,b:0", "b:0", "容量"},
		{"a:65", "a:65", "容量"},
		{"a:-1", "a:-1", "容量"},
		{"a:1.5", "a:1.5", "容量"},
		{"a:", "a:", "容量"},
		{"a:1,b", "第 2 项", "名称:容量"},
		{"a:1,", "第 2 项", "名称:容量"},
		{"a:1:2", "a:1:2", "名称:容量"},
	} {
		t.Run(tc.nodes, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			err := run(t.Context(), []string{"--addr=invalid", "--db", path, "--nodes=" + tc.nodes})
			if err == nil || !strings.Contains(err.Error(), tc.item) || !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("run returned %v, want %q and %q", err, tc.item, tc.problem)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected no database file, stat returned %v", err)
			}
		})
	}
}

func TestRunRejectsUnopenableDatabaseBeforeListening(t *testing.T) {
	dir := t.TempDir()
	// The invalid address would produce a different error if run listened first.
	err := run(t.Context(), []string{"--addr", "invalid", "--db", dir})
	if err == nil || !strings.Contains(err.Error(), dir) {
		t.Fatalf("run returned %v, want database error for %q", err, dir)
	}
}

func TestRunRequiresIndexFileBeforeListening(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(t.TempDir(), "platform.db")
	args := []string{"--addr", "invalid", "--db", db, "--web-dir", dir}
	if err := run(t.Context(), args); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "index.html") {
		t.Fatalf("run returned %v, want missing index.html", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "index.html"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "index.html") {
		t.Fatalf("run returned %v, want invalid index.html", err)
	}
}

func TestRunRejectsIndexOutsideWebDirectory(t *testing.T) {
	dir := t.TempDir()
	web := filepath.Join(dir, "web")
	if err := os.Mkdir(web, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "outside.html"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside.html", filepath.Join(web, "index.html")); err != nil {
		t.Fatal(err)
	}
	err := run(t.Context(), []string{"--addr", "invalid", "--db", filepath.Join(dir, "platform.db"), "--web-dir", web})
	if err == nil || !strings.Contains(err.Error(), "index.html") {
		t.Fatalf("run returned %v, want rejection of index.html outside --web-dir", err)
	}
}

func TestRunReturnsListenErrorForOccupiedPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	path := filepath.Join(t.TempDir(), "platform.db")
	err = run(t.Context(), []string{"--addr", listener.Addr().String(), "--db", path, "--nodes=x:1"})
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("run returned %v, want address already in use", err)
	}
	if got := checkInvariantsAndReadSnapshot(t, path).Nodes; len(got) != 0 {
		t.Errorf("failed listen saved nodes: %+v", got)
	}
	// With no committed mode, k8s must still report that the mode is not ready.
	t.Setenv(previewEnv, "")
	err = run(t.Context(), []string{"--addr", listener.Addr().String(), "--db", path, "--mode=k8s"})
	if err == nil || !strings.Contains(err.Error(), "尚未就绪") {
		t.Errorf("run returned %v, want k8s mode not ready on a fresh database", err)
	}
	requireStartup(t, path)
}
