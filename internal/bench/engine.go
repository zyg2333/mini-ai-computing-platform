// Package bench replays workloads with the platform's scheduler and a virtual clock.
package bench

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/scheduler"
)

type Task struct {
	Arrival       time.Duration
	RequestedGPUs int
	Duration      time.Duration
}

type TaskResult struct {
	AdmittedAt time.Duration
	domain.Placement
	CompletedAt time.Duration
}

type Reservation struct {
	NodeName   string
	ReservedAt time.Duration
	ReleasedAt time.Duration
}

// Metrics are in workload units (one second each).
type Metrics struct {
	MeanWait float64
	MaxWait  float64
	Makespan float64
}

type Result struct {
	Tasks        []TaskResult  // In input order.
	Reservations []Reservation // In event order.
	Metrics      Metrics
}

type completion struct {
	at  time.Duration
	seq int
}

func compareCompletion(a, b completion) int {
	return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.seq, b.seq))
}

// Run replays a nonempty workload ordered by arrival from t=0, scheduling once
// after each event. An error leaves no partial timeline or metrics.
func Run(topology domain.Topology, policies domain.SchedulingPolicies, workload []Task) (*Result, error) {
	if err := validate(topology, policies, workload); err != nil {
		return nil, err
	}
	epoch := time.Unix(0, 0).UTC()
	nodes := emptyNodes(topology)
	results := make([]TaskResult, len(workload))
	var queue []domain.Task
	waiting := make(map[string]int)
	var completions []completion
	var reservedNode string
	var reservations []Reservation
	var now time.Duration
	next, finished := 0, 0
	for next < len(workload) || len(completions) > 0 {
		if len(completions) > 0 && (next == len(workload) || completions[0].at <= workload[next].Arrival) {
			event := completions[0]
			completions = completions[1:]
			now = event.at
			applySlotChange(nodes, results[event.seq].Placement, "")
			finished++
		} else {
			// Arrivals are consumed in input order, so their indices are submission sequences.
			seq := next
			next++
			task := workload[seq]
			now = task.Arrival
			id := strconv.Itoa(seq + 1)
			waiting[id] = seq
			queue = append(queue, domain.Task{
				ID: id, RequestedGPUs: int64(task.RequestedGPUs), Status: domain.Queued,
				SubmittedAt: epoch.Add(now),
			})
		}

		round := scheduler.Schedule(nodes, queue, policies, epoch.Add(now), reservedNode)
		if round.ReservedNode != reservedNode {
			if reservedNode != "" {
				reservations[len(reservations)-1].ReleasedAt = now
			}
			if round.ReservedNode != "" {
				reservations = append(reservations, Reservation{NodeName: round.ReservedNode, ReservedAt: now})
			}
			reservedNode = round.ReservedNode
		}
		for _, admission := range round.Admissions {
			id := admission.Task.ID
			seq := waiting[id]
			end := now + workload[seq].Duration
			if end < now {
				return nil, fmt.Errorf("task %d: completion time overflows time.Duration", seq+1)
			}
			delete(waiting, id)
			applySlotChange(nodes, admission.Placement, id)
			results[seq] = TaskResult{AdmittedAt: now, Placement: admission.Placement, CompletedAt: end}
			event := completion{at: end, seq: seq}
			i, _ := slices.BinarySearchFunc(completions, event, compareCompletion)
			completions = slices.Insert(completions, i, event)
		}
		queue = slices.DeleteFunc(queue, func(task domain.Task) bool {
			_, queued := waiting[task.ID]
			return !queued
		})
	}
	if finished != len(workload) {
		return nil, fmt.Errorf("events exhausted after completing %d of %d tasks", finished, len(workload))
	}
	return &Result{Tasks: results, Reservations: reservations, Metrics: metrics(workload, results, now)}, nil
}

func topologyCapacity(topology domain.Topology) (total, largest int, err error) {
	if len(topology) == 0 {
		return 0, 0, errors.New("empty topology")
	}
	for name, capacity := range topology {
		if name == "" || capacity <= 0 {
			return 0, 0, fmt.Errorf("invalid node %q with capacity %d", name, capacity)
		}
		if capacity > math.MaxInt-total {
			return 0, 0, errors.New("total GPU capacity overflows int")
		}
		total += capacity
		largest = max(largest, capacity)
	}
	return total, largest, nil
}

func validate(topology domain.Topology, policies domain.SchedulingPolicies, workload []Task) error {
	switch policies.Queue {
	case domain.StrictFIFO, domain.RunnableFirst:
	case domain.NodeProtection:
		if policies.Placement != domain.BestFit {
			return errors.New("node protection requires best fit")
		}
	default:
		return fmt.Errorf("unsupported queue policy %q", policies.Queue)
	}
	if policies.Placement != domain.BestFit && policies.Placement != domain.FirstFit {
		return fmt.Errorf("unsupported placement policy %q", policies.Placement)
	}
	_, limit, err := topologyCapacity(topology)
	if err != nil {
		return err
	}
	if len(workload) == 0 {
		return errors.New("empty workload")
	}
	if workload[0].Arrival != 0 {
		return errors.New("task 1: workload must start at time zero")
	}
	for i, task := range workload {
		switch {
		case task.RequestedGPUs <= 0 || task.RequestedGPUs > limit:
			return fmt.Errorf("task %d: requested %d GPUs, want 1 to %d", i+1, task.RequestedGPUs, limit)
		case task.Duration <= 0:
			return fmt.Errorf("task %d: duration must be positive", i+1)
		case i > 0 && task.Arrival < workload[i-1].Arrival:
			return fmt.Errorf("task %d: arrival precedes previous task", i+1)
		}
	}
	return nil
}

func emptyNodes(topology domain.Topology) []domain.NodeOccupancy {
	nodes := make([]domain.NodeOccupancy, 0, len(topology))
	for name, capacity := range topology {
		slots := make([]domain.Slot, capacity)
		for i := range slots {
			slots[i].Number = i
		}
		nodes = append(nodes, domain.NodeOccupancy{Name: name, Capacity: capacity, Free: capacity, Slots: slots})
	}
	return nodes
}

// applySlotChange adjusts ownership and the free count once per admission or
// completion. An empty owner releases the slots.
func applySlotChange(nodes []domain.NodeOccupancy, placement domain.Placement, owner string) {
	for i := range nodes {
		node := &nodes[i]
		if node.Name != placement.NodeName {
			continue
		}
		for _, number := range placement.SlotNumbers {
			node.Slots[number].TaskID = owner
		}
		if owner == "" {
			node.Free += len(placement.SlotNumbers)
		} else {
			node.Free -= len(placement.SlotNumbers)
		}
		return
	}
}

func metrics(workload []Task, results []TaskResult, last time.Duration) Metrics {
	_, meanWait, maxWait := waitMetrics(workload, results, nil)
	return Metrics{
		MeanWait: meanWait,
		MaxWait:  maxWait,
		Makespan: (last - workload[0].Arrival).Seconds(),
	}
}

// A nil filter includes every task. Both wait metrics are in seconds.
func waitMetrics(workload []Task, results []TaskResult, include func(Task) bool) (count int, meanWait, maxWait float64) {
	// The sum can exceed time.Duration. Keep nanoseconds exact until the final division.
	var totalNS big.Int
	var longest time.Duration
	for i, task := range workload {
		if include != nil && !include(task) {
			continue
		}
		count++
		wait := results[i].AdmittedAt - task.Arrival
		totalNS.Add(&totalNS, big.NewInt(wait.Nanoseconds()))
		longest = max(longest, wait)
	}
	if count == 0 {
		return 0, 0, 0
	}
	divisor := new(big.Int).Mul(big.NewInt(int64(count)), big.NewInt(time.Second.Nanoseconds()))
	meanWait, _ = new(big.Rat).SetFrac(&totalNS, divisor).Float64()
	return count, meanWait, longest.Seconds()
}
