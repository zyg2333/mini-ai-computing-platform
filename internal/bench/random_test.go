package bench_test

import (
	"crypto/sha256"
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/bench"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

func TestRandomWorkloadRejectsInvalidTopology(t *testing.T) {
	for _, topology := range []domain.Topology{
		nil, {"a": 1}, {"": 4}, {"a": 4, "b": 0}, {"a": 4, "b": -4}, {"a": math.MaxInt, "b": 2},
	} {
		if tasks, err := bench.RandomWorkload(topology, 1); err == nil || tasks != nil {
			t.Errorf("%v: got %d tasks, err=%v, want no workload and an error", topology, len(tasks), err)
		}
	}
}

func checkedRandomTopologies(t *testing.T) []domain.Topology {
	t.Helper()
	topologies := bench.RandomTopologies()
	want := []domain.Topology{
		{"node-a": 4, "node-b": 2},
		{"node-a": 8, "node-b": 8, "node-c": 4, "node-d": 2},
	}
	if !reflect.DeepEqual(topologies, want) {
		t.Fatalf("random topologies = %v, want %v", topologies, want)
	}
	return topologies
}

func TestRandomWorkloadSeeds(t *testing.T) {
	seeds := bench.RandomSeeds()
	if !slices.Equal(seeds, []uint64{1, 2, 3, 4, 5}) {
		t.Fatalf("random seeds = %v, want 1 through 5", seeds)
	}
	for _, topology := range checkedRandomTopologies(t) {
		var previous []bench.Task
		for _, seed := range seeds {
			tasks, err := bench.RandomWorkload(topology, seed)
			if err != nil || len(tasks) != 200 {
				t.Fatalf("%v seed %d: got %d tasks, err=%v", topology, seed, len(tasks), err)
			}
			if slices.Equal(tasks, previous) {
				t.Errorf("%v seed %d: same workload as previous seed", topology, seed)
			}
			again, err := bench.RandomWorkload(topology, seed)
			if err != nil || !slices.Equal(tasks, again) {
				t.Errorf("%v seed %d: failed to reproduce workload, err=%v", topology, seed, err)
			}
			previous = tasks
		}
	}
}

func TestRandomWorkloadGolden(t *testing.T) {
	tasks, err := bench.RandomWorkload(domain.Topology{"node-a": 4, "node-b": 2}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 200 {
		t.Fatalf("got %d tasks, want 200", len(tasks))
	}
	want := [...]bench.Task{
		{Arrival: 0, RequestedGPUs: 4, Duration: 5_303_705_467},
		{Arrival: 6_836_285_599, RequestedGPUs: 1, Duration: 13_337_759_658},
		{Arrival: 8_600_422_408, RequestedGPUs: 4, Duration: 263_322_170},
		{Arrival: 22_995_980_314, RequestedGPUs: 4, Duration: 1_594_391_233},
		{Arrival: 23_820_469_475, RequestedGPUs: 4, Duration: 38_794_676_398},
	}
	for i, task := range want {
		if tasks[i] != task {
			t.Errorf("task %d: got %#v, want %#v", i+1, tasks[i], task)
		}
	}

	h := sha256.New()
	for _, task := range tasks {
		fmt.Fprintf(h, "%d,%d,%d\n", task.Arrival.Nanoseconds(), task.RequestedGPUs, task.Duration.Nanoseconds())
	}
	const wantDigest = "6ee7fe3bf0a88d55806dd48bf8eade3bc52653ee921017403d9a8791207cce1b"
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != wantDigest {
		t.Errorf("4+2 seed 1: workload SHA-256 = %s, want %s", got, wantDigest)
	}
}
