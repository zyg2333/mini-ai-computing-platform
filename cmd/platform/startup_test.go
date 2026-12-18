package main

import (
	"errors"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

// Hold the port so run returns immediately after startup checks and initialization.
func requireStartup(t *testing.T, path string, flags ...string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	args := append([]string{"--addr", listener.Addr().String(), "--db", path}, flags...)
	if err := run(t.Context(), args); !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("run with %v returned %v, want startup to reach listen", flags, err)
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
	if got := nodeOccupancy(t, path); !reflect.DeepEqual(got, before) {
		t.Fatalf("mode change altered occupancy from %+v to %+v", before, got)
	}
	requireStartup(t, path, "--mode=sim")
	if got := nodeOccupancy(t, path); !reflect.DeepEqual(got, before) {
		t.Fatalf("retry altered occupancy from %+v to %+v", before, got)
	}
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
			if got := nodeOccupancy(t, path); !reflect.DeepEqual(got, before) {
				t.Fatalf("rejected topology altered occupancy from %+v to %+v", before, got)
			}
			requireStartup(t, path)
			if got := nodeOccupancy(t, path); !reflect.DeepEqual(got, before) {
				t.Fatalf("retry altered occupancy from %+v to %+v", before, got)
			}
		})
	}
}

func TestRunAcceptsReorderedTopology(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	requireStartup(t, path)
	before := nodeOccupancy(t, path)
	requireStartup(t, path, "--nodes=node-b:2,node-a:4")
	if got := nodeOccupancy(t, path); !reflect.DeepEqual(got, before) {
		t.Fatalf("reordering altered occupancy from %+v to %+v", before, got)
	}
}
