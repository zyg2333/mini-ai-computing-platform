package main

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

// Wait for the server to be ready before asking run to shut down.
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
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				continue
			}
			resp.Body.Close()
			cancel()
			if err := <-done; err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("run with %v returned %v, /healthz returned %s", flags, err, resp.Status)
			}
			return
		}
	}
}

// Observe the saved state before another startup can initialize it.
func nodeOccupancy(t *testing.T, path string) []domain.NodeOccupancy {
	t.Helper()
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nodes, err := service.New(db).NodeOccupancy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return nodes
}

func requireUnchangedOccupancy(t *testing.T, path string, before []domain.NodeOccupancy) {
	t.Helper()
	if got := nodeOccupancy(t, path); !reflect.DeepEqual(got, before) {
		t.Fatalf("occupancy changed from %+v to %+v", before, got)
	}
}

func TestRunRejectsUnimplementedModeWithoutInitializingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	err := run(t.Context(), []string{"--addr=invalid", "--db", path, "--mode=k8s"})
	if err == nil || !strings.Contains(err.Error(), "k8s") || !strings.Contains(err.Error(), "尚未实现") {
		t.Fatalf("run returned %v, want unimplemented k8s mode", err)
	}
	if got := nodeOccupancy(t, path); len(got) != 0 {
		t.Fatalf("rejected startup saved nodes: %+v", got)
	}

	name := strings.Repeat("x", 63)
	requireStartup(t, path, "--mode=sim", "--nodes="+name+":64")
	got := nodeOccupancy(t, path)
	if len(got) != 1 || got[0].Name != name || got[0].Capacity != 64 || got[0].Free != 64 || len(got[0].Slots) != 64 {
		t.Fatalf("unexpected occupancy after retry with sim: %+v", got)
	}
}

func TestRunRejectsModeChangeBeforeCheckingImplementation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	requireStartup(t, path, "--mode=sim")
	before := nodeOccupancy(t, path)
	err := run(t.Context(), []string{"--addr=invalid", "--db", path, "--mode=k8s"})
	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "另一个 --db") ||
		!strings.Contains(err.Error(), "sim") || !strings.Contains(err.Error(), "k8s") || strings.Contains(err.Error(), "尚未实现") {
		t.Fatalf("run returned %v, want mode mismatch for %q with a suggestion to change --db", err, path)
	}
	requireUnchangedOccupancy(t, path, before)
	requireStartup(t, path, "--mode=sim")
	requireUnchangedOccupancy(t, path, before)
}

func TestRunRejectsChangedTopologyAndPreservesOccupancy(t *testing.T) {
	for _, nodes := range []string{
		"node-a:4",
		"node-a:4,node-b:2,node-c:1",
		"node-a:4,node-c:2",
		"node-a:2,node-b:2",
		"node-a:2,node-b:4",
	} {
		t.Run(nodes, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			requireStartup(t, path)
			before := nodeOccupancy(t, path)
			err := run(t.Context(), []string{"--addr=invalid", "--db", path, "--nodes=" + nodes})
			if err == nil || !strings.Contains(err.Error(), "拓扑变化的对账尚未实现") {
				t.Fatalf("run returned %v, want rejection of topology change", err)
			}
			requireUnchangedOccupancy(t, path, before)
			requireStartup(t, path)
			requireUnchangedOccupancy(t, path, before)
		})
	}
}

func TestRunAcceptsReorderedTopology(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	requireStartup(t, path)
	before := nodeOccupancy(t, path)
	requireStartup(t, path, "--nodes=node-b:2,node-a:4")
	requireUnchangedOccupancy(t, path, before)
}
