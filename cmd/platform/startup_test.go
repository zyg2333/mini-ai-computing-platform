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
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/config"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

// Graceful shutdown waits for connections the client keeps open.
var startupClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

// Wait for the server to be ready before asking run to shut down. The served
// system information must report the startup flags.
func requireStartup(t *testing.T, path string, flags ...string) {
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
	go func() { done <- run(ctx, args) }()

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
func checkInvariantsAndReadOccupancy(t *testing.T, path string) []domain.NodeOccupancy {
	t.Helper()
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := service.New(db)
	servicetest.CheckInvariants(t, svc, domain.RunnableFirst)
	nodes, err := svc.NodeOccupancy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return nodes
}

func requireUnchangedOccupancy(t *testing.T, path string, before []domain.NodeOccupancy) {
	t.Helper()
	if got := checkInvariantsAndReadOccupancy(t, path); !reflect.DeepEqual(got, before) {
		t.Fatalf("occupancy changed from %+v to %+v", before, got)
	}
}

func TestRunRejectsUnimplementedModeWithoutInitializingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	err := run(t.Context(), []string{"--addr=invalid", "--db", path, "--mode=k8s"})
	if err == nil || !strings.Contains(err.Error(), "k8s") || !strings.Contains(err.Error(), "尚未实现") {
		t.Fatalf("run returned %v, want unimplemented k8s mode", err)
	}
	if got := checkInvariantsAndReadOccupancy(t, path); len(got) != 0 {
		t.Fatalf("rejected startup saved nodes: %+v", got)
	}

	name := strings.Repeat("x", 63)
	requireStartup(t, path, "--mode=sim", "--nodes="+name+":64")
	got := checkInvariantsAndReadOccupancy(t, path)
	if len(got) != 1 || got[0].Name != name || got[0].Capacity != 64 || got[0].Free != 64 || len(got[0].Slots) != 64 {
		t.Fatalf("unexpected occupancy after retry with sim: %+v", got)
	}
}

func TestRunRejectsModeChangeBeforeCheckingImplementation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	requireStartup(t, path, "--mode=sim")
	before := checkInvariantsAndReadOccupancy(t, path)
	err := run(t.Context(), []string{"--addr=invalid", "--db", path, "--mode=k8s"})
	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "另一个 --db") ||
		!strings.Contains(err.Error(), "sim") || !strings.Contains(err.Error(), "k8s") || strings.Contains(err.Error(), "尚未实现") {
		t.Fatalf("run returned %v, want mode mismatch for %q with a suggestion to change --db", err, path)
	}
	requireUnchangedOccupancy(t, path, before)
	requireStartup(t, path, "--mode=sim")
	requireUnchangedOccupancy(t, path, before)
}

func TestRunAcceptsScaleUpAndRejectsScaleDown(t *testing.T) {
	const expandedNodes = "--nodes=node-a:4,node-b:2,node-c:1"
	path := filepath.Join(t.TempDir(), "platform.db")
	requireStartup(t, path)
	before := checkInvariantsAndReadOccupancy(t, path)
	requireStartup(t, path, expandedNodes)
	expanded := checkInvariantsAndReadOccupancy(t, path)
	want := append(before, domain.NodeOccupancy{Name: "node-c", Capacity: 1, Free: 1, Slots: []domain.Slot{{Number: 0}}})
	if !reflect.DeepEqual(expanded, want) {
		t.Fatalf("expanded occupancy = %+v, want %+v", expanded, want)
	}
	err := run(t.Context(), []string{"--addr=invalid", "--db", path, "--nodes=node-a:3,node-b:2,node-c:1"})
	if err == nil || !strings.Contains(err.Error(), "拓扑变化的对账尚未实现") {
		t.Fatalf("run returned %v, want rejection of scale-down", err)
	}
	requireUnchangedOccupancy(t, path, expanded)
	requireStartup(t, path, expandedNodes)
	requireUnchangedOccupancy(t, path, expanded)
}

func TestRunLogsScaleUpBeforeListenFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	requireStartup(t, path)
	checkInvariantsAndReadOccupancy(t, path)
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
	expanded := checkInvariantsAndReadOccupancy(t, path)
	if len(expanded) != 3 || expanded[0].Capacity != 6 || expanded[2].Name != "node-c" {
		t.Fatalf("scale-up did not commit before listen failure: %+v", expanded)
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
	requireUnchangedOccupancy(t, path, expanded)
}

func TestRunAcceptsReorderedTopology(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	requireStartup(t, path)
	before := checkInvariantsAndReadOccupancy(t, path)
	requireStartup(t, path, "--nodes=node-b:2,node-a:4")
	requireUnchangedOccupancy(t, path, before)
}

func seedBlockedTask(t *testing.T, path string) string {
	t.Helper()
	cfg, err := config.Parse([]string{"--queue-policy=strict-fifo", "--placement=first-fit"})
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
	submit := func(name string, gpus int) domain.Task {
		t.Helper()
		task, err := svc.Submit(t.Context(), name, gpus)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	p, r, e := submit("P", 1), submit("R", 4), submit("E", 2)
	if !reflect.DeepEqual(p.Placement, &domain.Placement{NodeName: "node-a", SlotNumbers: []int{0}}) ||
		r.Status != domain.Queued || e.Status != domain.Queued {
		t.Fatalf("expected P on node-a/0 and R, E queued, got %+v %+v %+v", p, r, e)
	}
	servicetest.CheckInvariants(t, svc, domain.StrictFIFO)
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
