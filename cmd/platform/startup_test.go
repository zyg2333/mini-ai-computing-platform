package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/config"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/k8s"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

// Graceful shutdown waits for connections the client keeps open.
var startupClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

// Run the real entry point in a child process so startup tests can check
// both the exit status and stderr, including the choice of log format.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "run-platform" {
		os.Args = os.Args[1:]
		main()
		return
	}
	os.Exit(m.Run())
}

func requireStartupFailure(t *testing.T, path, arg string) string {
	t.Helper()
	// Listening first would fail on the invalid address and hide the intended error.
	cmd := exec.CommandContext(t.Context(), os.Args[0], "run-platform", "--db", path, "--addr=invalid", arg)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 1 {
		t.Fatalf("startup returned %v, want exit 1, stderr: %s", err, stderr.String())
	}
	return stderr.String()
}

// Wait for the server to be ready before asking run to shut down. The served
// system information must report the startup flags.
func requireStartup(t *testing.T, path string, flags ...string) {
	t.Helper()
	requireStartupWith(t, cluster{newClient: k8s.NewClient}, nil, path, flags...)
}

// requireStartupWith also runs check against the ready server, if given.
func requireStartupWith(t *testing.T, kube cluster, check func(ctx context.Context, addr string) error, path string, flags ...string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--addr", addr, "--db", path}, flags...)
	done := make(chan error, 1)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	go func() { done <- runWith(ctx, args, kube) }()

	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case err := <-done:
			t.Fatalf("run with %v exited before readiness: %v", flags, err)
		case <-ctx.Done():
			t.Fatalf("run with %v never became ready: %v", flags, ctx.Err())
		case <-poll.C:
			resp, err := startupClient.Do(req)
			if err != nil {
				continue
			}
			resp.Body.Close()
			var settingsErr error
			if resp.StatusCode == http.StatusOK {
				settingsErr = checkSystemSettings(ctx, addr, flags)
				if settingsErr == nil && check != nil {
					settingsErr = check(ctx, addr)
				}
			}
			// Let run release the database before any failure ends the test.
			cancel()
			if err := <-done; err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("run with %v returned %v, /healthz returned %s", flags, err, resp.Status)
			}
			if settingsErr != nil {
				t.Fatalf("run with %v: %v", flags, settingsErr)
			}
			return
		}
	}
}

func checkSystemSettings(ctx context.Context, addr string, flags []string) error {
	cfg, err := config.Parse(flags)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/api/system", nil)
	if err != nil {
		return err
	}
	resp, err := startupClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var got struct {
		Mode        domain.ExecutionMode
		QueuePolicy domain.QueuePolicy
		Placement   domain.PlacementPolicy
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		return fmt.Errorf("decode /api/system: %w", err)
	}
	matches := cfg.Mode == got.Mode && cfg.Policies.Queue == got.QueuePolicy && cfg.Policies.Placement == got.Placement
	if resp.StatusCode != http.StatusOK || !matches {
		return fmt.Errorf("/api/system returned %s %+v, want %s %+v", resp.Status, got, cfg.Mode, cfg.Policies)
	}
	return nil
}

func TestRunServesConfiguredModeAndSchedulingPolicies(t *testing.T) {
	requireStartup(t, filepath.Join(t.TempDir(), "platform.db"), "--queue-policy=strict-fifo", "--placement=first-fit")
}

// Observe the saved state before another startup can initialize it.
func checkInvariantsAndReadSnapshot(t *testing.T, path string) servicetest.Snapshot {
	t.Helper()
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := service.New(db)
	servicetest.CheckInvariants(t, svc, domain.RunnableFirst)
	return servicetest.ReadSnapshot(t, svc)
}

func requireUnchangedStartupState(t *testing.T, path string, before servicetest.Snapshot) {
	t.Helper()
	if got := checkInvariantsAndReadSnapshot(t, path); !reflect.DeepEqual(got, before) {
		t.Fatalf("state changed: before %+v, after %+v", before, got)
	}
}

func TestRunRejectsUnreleasedModeWithoutInitializingDatabase(t *testing.T) {
	t.Setenv(previewEnv, "")
	path := filepath.Join(t.TempDir(), "platform.db")
	err := run(t.Context(), []string{"--addr=invalid", "--db", path, "--mode=k8s", "--kube-context=kind-a"})
	if err == nil || !strings.Contains(err.Error(), "k8s") || !strings.Contains(err.Error(), "尚未就绪") ||
		!strings.Contains(err.Error(), path) {
		t.Fatalf("run returned %v, want k8s mode not ready for %s", err, path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected the rejection after opening the database: %v", err)
	}
	if got := checkInvariantsAndReadSnapshot(t, path).Nodes; len(got) != 0 {
		t.Fatalf("rejected startup saved nodes: %+v", got)
	}

	name := strings.Repeat("x", 63)
	requireStartup(t, path, "--mode=sim", "--nodes="+name+":64")
	got := checkInvariantsAndReadSnapshot(t, path).Nodes
	if len(got) != 1 || got[0].Name != name || got[0].Capacity != 64 || got[0].Free != 64 || len(got[0].Slots) != 64 {
		t.Fatalf("unexpected occupancy after retry with sim: %+v", got)
	}
}

func TestRunRejectsModeChangeBeforeCheckingImplementation(t *testing.T) {
	t.Setenv(previewEnv, "")
	path := filepath.Join(t.TempDir(), "platform.db")
	requireStartup(t, path, "--mode=sim")
	before := checkInvariantsAndReadSnapshot(t, path)
	output := requireStartupFailure(t, path, "--mode=k8s")
	if !strings.Contains(output, `level=ERROR msg="platform failed" error=`) || !strings.Contains(output, path) ||
		!strings.Contains(output, "另一个 --db") || !strings.Contains(output, "sim") ||
		!strings.Contains(output, "k8s") || strings.Contains(output, "尚未就绪") {
		t.Fatalf("expected logged mode mismatch for %q with a suggestion to change --db, stderr: %s", path, output)
	}
	requireUnchangedStartupState(t, path, before)
	requireStartup(t, path, "--mode=sim")
	requireUnchangedStartupState(t, path, before)
}

func TestRunAcceptsScaleUp(t *testing.T) {
	const expandedNodes = "--nodes=node-a:4,node-b:2,node-c:1"
	path := filepath.Join(t.TempDir(), "platform.db")
	requireStartup(t, path)
	before := checkInvariantsAndReadSnapshot(t, path)
	requireStartup(t, path, expandedNodes)
	expanded := checkInvariantsAndReadSnapshot(t, path)
	want := append(before.Nodes, domain.NodeOccupancy{Name: "node-c", Capacity: 1, Free: 1, Slots: []domain.Slot{{Number: 0}}})
	if !reflect.DeepEqual(expanded.Nodes, want) {
		t.Fatalf("expanded occupancy = %+v, want %+v", expanded.Nodes, want)
	}
	requireStartup(t, path, expandedNodes)
	requireUnchangedStartupState(t, path, expanded)
}

func TestRunRejectsScaleDownWithReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	before := seedStartupTasks(t, path, nil, startupRequest{"P", 1}, startupRequest{"Q", 2}, startupRequest{"X", 4})
	output := requireStartupFailure(t, path, "--nodes=node-a:1")
	header, tasks, found := strings.Cut(output, "受影响任务\n")
	if !found || !strings.Contains(header, path) || !strings.Contains(header, "node-a 4 → 1") ||
		!strings.Contains(header, "node-b 2 → 无") || strings.Contains(output, "topology changed") {
		t.Errorf("expected database path and both changes before affected tasks, stderr:\n%s", output)
	}
	lines := strings.Split(strings.TrimSpace(tasks), "\n")
	if len(lines) != 3 {
		t.Errorf("expected three task lines, stderr:\n%s", output)
	}
	for i, details := range []string{
		`"P" RUNNING 占用 node-b 槽位 [0]，占用被删除的槽位 node-b/0`,
		`"Q" RUNNING 占用 node-a 槽位 [0 1]，占用被删除的槽位 node-a/1`,
		`"X" QUEUED 申请 4 个 GPU，超过新的单任务上限 1`,
	} {
		id := before.Tasks[i].ID
		if strings.Count(output, id) != 1 || !slices.ContainsFunc(lines, func(line string) bool {
			return strings.TrimSpace(line) == id+" "+details
		}) {
			t.Errorf("missing unique line for %s %s, stderr:\n%s", id, details, output)
		}
	}
	requireUnchangedStartupState(t, path, before)
	requireStartup(t, path)
	requireUnchangedStartupState(t, path, before)
}

func TestRunLogsScaleUpAndScaleDownBeforeListenFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	requireStartup(t, path)
	checkInvariantsAndReadSnapshot(t, path)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	restart := func(nodes string) string {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		stderr := os.Stderr
		os.Stderr = w
		defer func() { os.Stderr = stderr }()
		err = run(t.Context(), []string{"--addr", listener.Addr().String(), "--db", path, "--nodes", nodes, "--log-level=error"})
		w.Close()
		if !errors.Is(err, syscall.EADDRINUSE) {
			t.Fatalf("run returned %v, want address already in use", err)
		}
		output, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(output)
	}

	output := restart("node-c:1,node-a:6,node-b:2")
	expanded := checkInvariantsAndReadSnapshot(t, path)
	if len(expanded.Nodes) != 3 || expanded.Nodes[0].Capacity != 6 || expanded.Nodes[2].Name != "node-c" {
		t.Fatalf("scale-up did not commit before listen failure: %+v", expanded.Nodes)
	}
	changes, _, found := strings.Cut(output, "startup scheduling committed before listen failure")
	if !found || strings.Count(changes, "topology changed") != 2 ||
		!strings.Contains(changes, "node=node-a from=4 to=6") || !strings.Contains(changes, "node=node-c from=none to=1") ||
		strings.Count(changes, `level=INFO msg="topology changed"`) != 2 {
		t.Errorf("expected both topology changes at info level before listen failure, got %s", output)
	}
	if output := restart("node-a:6,node-b:2,node-c:1"); strings.Contains(output, "topology changed") {
		t.Errorf("unchanged topology logged a change: %s", output)
	}
	requireUnchangedStartupState(t, path, expanded)

	output = restart("node-a:4,node-b:2")
	if !strings.Contains(output, "node=node-a from=6 to=4") || !strings.Contains(output, "node=node-c from=1 to=none") {
		t.Errorf("missing capacity reduction or node removal in startup log: %s", output)
	}
	checkInvariantsAndReadSnapshot(t, path)
}

func TestRunAcceptsReorderedTopology(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	requireStartup(t, path)
	before := checkInvariantsAndReadSnapshot(t, path)
	requireStartup(t, path, "--nodes=node-b:2,node-a:4")
	requireUnchangedStartupState(t, path, before)
}

type startupRequest struct {
	name string
	gpus int
}

func seedStartupTasks(t *testing.T, path string, flags []string, requests ...startupRequest) servicetest.Snapshot {
	t.Helper()
	cfg, err := config.Parse(flags)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := service.New(db, service.WithPolicies(cfg.Policies), servicetest.WithTaskIDs(),
		service.WithClock(func() time.Time { return time.Unix(0, 0) }))
	if err := svc.Start(t.Context(), cfg.Mode, cfg.Topology); err != nil {
		t.Fatal(err)
	}
	servicetest.CheckInvariants(t, svc, cfg.Policies.Queue)
	for _, request := range requests {
		if _, err := svc.Submit(t.Context(), request.name, int64(request.gpus)); err != nil {
			t.Fatal(err)
		}
		servicetest.CheckInvariants(t, svc, cfg.Policies.Queue)
	}
	return servicetest.ReadSnapshot(t, svc)
}

func seedBlockedTask(t *testing.T, path string) string {
	t.Helper()
	before := seedStartupTasks(t, path, []string{"--queue-policy=strict-fifo", "--placement=first-fit"},
		startupRequest{"P", 1}, startupRequest{"R", 4}, startupRequest{"E", 2})
	p, r, e := before.Tasks[0], before.Tasks[1], before.Tasks[2]
	if !reflect.DeepEqual(p.Placement, &domain.Placement{NodeName: "node-a", SlotNumbers: []int{0}}) ||
		r.Status != domain.Queued || e.Status != domain.Queued {
		t.Fatalf("expected P on node-a/0 and R, E queued, got %+v %+v %+v", p, r, e)
	}
	return e.ID
}

func TestRunSchedulesBeforeListeningWithConfiguredPolicies(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for _, tc := range []struct {
		name  string
		flags []string
		want  *domain.Placement
	}{
		{"strict first fit", []string{"--queue-policy=strict-fifo", "--placement=first-fit"}, nil},
		{"runnable first fit", []string{"--queue-policy=runnable-first", "--placement=first-fit"},
			&domain.Placement{NodeName: "node-a", SlotNumbers: []int{1, 2}}},
		{"runnable best fit", []string{"--queue-policy=runnable-first", "--placement=best-fit"},
			&domain.Placement{NodeName: "node-b", SlotNumbers: []int{0, 1}}},
		{"defaults", nil, &domain.Placement{NodeName: "node-b", SlotNumbers: []int{0, 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			id := seedBlockedTask(t, path)
			args := append([]string{"--addr", listener.Addr().String(), "--db", path}, tc.flags...)
			if err := run(t.Context(), args); !errors.Is(err, syscall.EADDRINUSE) {
				t.Fatalf("run returned %v, want address already in use", err)
			}

			// Read the result of run without starting another scheduling round.
			cfg, err := config.Parse(tc.flags)
			if err != nil {
				t.Fatal(err)
			}
			db, err := store.Open(t.Context(), path, store.Migrations())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			svc := service.New(db, service.WithPolicies(cfg.Policies))
			e, err := svc.GetTask(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == nil {
				if e.Status != domain.Queued || e.QueueReason == nil || e.QueueReason.Kind != domain.BlockedByHead {
					t.Errorf("E = %s, reason %+v, want blocked by head", e.Status, e.QueueReason)
				}
			} else if e.Status != domain.Running || !reflect.DeepEqual(e.Placement, tc.want) {
				t.Errorf("E = %s on %+v, want running on %+v", e.Status, e.Placement, tc.want)
			}
			servicetest.CheckInvariants(t, svc, cfg.Policies.Queue)
		})
	}
}
