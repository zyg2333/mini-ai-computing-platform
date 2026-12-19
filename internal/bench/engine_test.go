package bench_test

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/bench"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

type handCase struct {
	Name     string
	Topology domain.Topology
	Workload []struct {
		Name string
		bench.Task
	}
	Runs []handRun
}

type handRun struct {
	Policies domain.SchedulingPolicies
	bench.Result
}

func handCases(t *testing.T) []handCase {
	t.Helper()
	data, err := os.ReadFile("testdata/hand_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []handCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	// Convert the fixture's integer seconds to durations once. Metrics stay in seconds.
	for index := range cases {
		c := &cases[index]
		if c.Topology == nil {
			c.Topology = domain.Topology{"node-a": 4, "node-b": 2}
		}
		for i := range c.Workload {
			c.Workload[i].Arrival *= time.Second
			c.Workload[i].Duration *= time.Second
		}
		for j := range c.Runs {
			run := &c.Runs[j]
			run.Policies.ProtectionThreshold *= time.Second
			for i := range run.Tasks {
				run.Tasks[i].AdmittedAt *= time.Second
				run.Tasks[i].CompletedAt *= time.Second
			}
			for i := range run.Reservations {
				run.Reservations[i].ReservedAt *= time.Second
				run.Reservations[i].ReleasedAt *= time.Second
			}
		}
	}
	return cases
}

func (c handCase) tasks() []bench.Task {
	tasks := make([]bench.Task, len(c.Workload))
	for i, item := range c.Workload {
		tasks[i] = item.Task
	}
	return tasks
}

func TestRunHandCases(t *testing.T) {
	for _, c := range handCases(t) {
		for _, run := range c.Runs {
			t.Run(c.Name+"/"+string(run.Policies.Queue)+"/"+string(run.Policies.Placement), func(t *testing.T) {
				got, err := bench.Run(c.Topology, run.Policies, c.tasks())
				if err != nil {
					t.Fatal(err)
				}
				if len(got.Tasks) != len(c.Workload) || len(run.Tasks) != len(c.Workload) {
					t.Fatalf("got %d results and %d expectations for %d tasks", len(got.Tasks), len(run.Tasks), len(c.Workload))
				}
				for i, want := range run.Tasks {
					if !reflect.DeepEqual(got.Tasks[i], want) {
						t.Errorf("%s: got %+v, want %+v", c.Workload[i].Name, got.Tasks[i], want)
					}
				}
				checkReservations(t, got.Reservations, run.Reservations)
				if got.Metrics != run.Metrics {
					t.Errorf("metrics: got %+v, want %+v", got.Metrics, run.Metrics)
				}
			})
		}
	}
}

func TestRunKeepsNanosecondPrecision(t *testing.T) {
	// Adjacent nanoseconds at this offset cannot both be represented by float64.
	const arrival = 1 << 53 * time.Nanosecond
	tasks := []bench.Task{
		{RequestedGPUs: 1, Duration: arrival + time.Nanosecond},
		{Arrival: arrival, RequestedGPUs: 1, Duration: time.Nanosecond},
	}
	got, err := bench.Run(domain.Topology{"single": 1}, domain.DefaultSchedulingPolicies(), tasks)
	if err != nil {
		t.Fatal(err)
	}
	if second := got.Tasks[1]; second.AdmittedAt != arrival+1 || second.CompletedAt != arrival+2 {
		t.Errorf("second task should wait 1 ns and run for 1 ns: %+v", second)
	}
	if got.Metrics.MeanWait != 0.5e-9 || got.Metrics.MaxWait != 1e-9 {
		t.Errorf("mean and max wait should be 0.5 ns and 1 ns: %+v", got.Metrics)
	}
}

func TestRunReservesAtNanosecondThresholdAndRechecksNextRound(t *testing.T) {
	// T-1 and T are adjacent completion events beyond float64 nanosecond precision.
	const threshold = 1<<58*time.Nanosecond + 1
	topology := domain.Topology{"node-a": 3, "node-b": 3, "node-c": 1}
	policies := domain.SchedulingPolicies{
		Queue: domain.NodeProtection, Placement: domain.BestFit, ProtectionThreshold: threshold,
	}
	tasks := []bench.Task{
		{RequestedGPUs: 3, Duration: threshold + 2}, // a/0–2
		{RequestedGPUs: 2, Duration: threshold + 5}, // b/0–1
		{RequestedGPUs: 1, Duration: threshold},     // b/2
		{RequestedGPUs: 1, Duration: threshold - 1}, // c/0
		{RequestedGPUs: 2, Duration: 4},
		{RequestedGPUs: 2, Duration: 4},
		{Arrival: threshold + 3, RequestedGPUs: 1, Duration: 4},
	}
	got, err := bench.Run(topology, policies, tasks)
	if err != nil {
		t.Fatal(err)
	}
	// At T only b has a free slot and enough capacity. At T+2 the first
	// head starts on a. The next round sees one free slot on both a and b.
	checkReservations(t, got.Reservations, []bench.Reservation{
		{NodeName: "node-b", ReservedAt: threshold, ReleasedAt: threshold + 2},
		{NodeName: "node-a", ReservedAt: threshold + 3, ReleasedAt: threshold + 5},
	})
}

func checkReservations(t *testing.T, got, want []bench.Reservation) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("reservations: got %+v, want %+v", got, want)
	}
}

func TestRunWaitSumCanExceedDurationRange(t *testing.T) {
	const long = 5_000_000_000 * time.Second
	tasks := []bench.Task{
		{RequestedGPUs: 1, Duration: long},
		{RequestedGPUs: 1, Duration: time.Second},
		{Arrival: time.Second, RequestedGPUs: 1, Duration: time.Second},
	}
	got, err := bench.Run(domain.Topology{"single": 1}, domain.DefaultSchedulingPolicies(), tasks)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metrics.MeanWait != 10_000_000_000.0/3 {
		t.Errorf("two tasks each wait %v: %+v", long, got.Metrics)
	}
}

func TestRunRoundsOnlyAfterAveragingWaits(t *testing.T) {
	tasks := make([]bench.Task, 200)
	for i := range tasks {
		tasks[i] = bench.Task{RequestedGPUs: 1, Duration: 6*time.Hour + 4*time.Nanosecond}
	}
	got, err := bench.Run(domain.Topology{"single": 1}, domain.DefaultSchedulingPolicies(), tasks)
	if err != nil {
		t.Fatal(err)
	}
	// On one slot the waits span 0 to 199 task durations, averaging 99.5.
	const want = 2_149_200.000000398
	if got.Metrics.MeanWait != want {
		t.Errorf("mean wait = %v, want %v", got.Metrics.MeanWait, want)
	}
}

func requireRunError(t *testing.T, topology domain.Topology, policies domain.SchedulingPolicies, tasks []bench.Task) error {
	t.Helper()
	got, err := bench.Run(topology, policies, tasks)
	if err == nil || got != nil {
		t.Fatalf("Run = (%+v, %v), want no result and an error", got, err)
	}
	return err
}

func TestRunRejectsCompletionOverflow(t *testing.T) {
	tasks := []bench.Task{
		{RequestedGPUs: 1, Duration: math.MaxInt64},
		{RequestedGPUs: 1, Duration: time.Nanosecond},
	}
	requireRunError(t, domain.Topology{"single": 1}, domain.DefaultSchedulingPolicies(), tasks)
}

func TestRunRejectsInvalidWorkload(t *testing.T) {
	topology := domain.Topology{"node-a": 4, "node-b": 2}
	valid := bench.Task{RequestedGPUs: 1, Duration: time.Second}
	for _, tc := range []struct {
		name  string
		tasks []bench.Task
	}{
		{"zero GPUs", []bench.Task{valid, {RequestedGPUs: 0, Duration: time.Second}}},
		{"exceeds largest node", []bench.Task{valid, {RequestedGPUs: 5, Duration: time.Second}}},
		{"zero duration", []bench.Task{valid, {RequestedGPUs: 1}}},
		{"out of order", []bench.Task{valid, {Arrival: time.Second, RequestedGPUs: 1, Duration: time.Second}, valid}},
		{"nonzero start", []bench.Task{{Arrival: time.Second, RequestedGPUs: 1, Duration: time.Second}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := requireRunError(t, topology, domain.DefaultSchedulingPolicies(), tc.tasks)
			// Each workload ends with the invalid task. An exhausted replay would
			// also fail for an oversized request, but would not identify that input.
			if !strings.Contains(err.Error(), fmt.Sprintf("task %d:", len(tc.tasks))) {
				t.Errorf("error does not identify invalid task: %v", err)
			}
		})
	}
}

func TestRunRejectsInvalidSetup(t *testing.T) {
	topology := domain.Topology{"node": 1}
	policies := domain.DefaultSchedulingPolicies()
	tasks := []bench.Task{{RequestedGPUs: 1, Duration: time.Second}}
	for _, tc := range []struct {
		name     string
		topology domain.Topology
		policies domain.SchedulingPolicies
		tasks    []bench.Task
	}{
		{"unknown queue", topology, domain.SchedulingPolicies{Queue: "unknown", Placement: domain.BestFit}, tasks},
		{"unknown placement", topology, domain.SchedulingPolicies{Queue: domain.StrictFIFO, Placement: "unknown"}, tasks},
		{"node protection with first fit", topology, domain.SchedulingPolicies{Queue: domain.NodeProtection, Placement: domain.FirstFit}, tasks},
		{"invalid capacity", domain.Topology{"a": 1, "b": 0}, policies, tasks},
		{"empty workload", topology, policies, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireRunError(t, tc.topology, tc.policies, tc.tasks)
		})
	}
}
