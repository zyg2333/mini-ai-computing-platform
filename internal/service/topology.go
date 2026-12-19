package service

import (
	"context"
	"maps"
	"slices"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func reconcileTopology(ctx context.Context, tx *store.Tx, requested domain.Topology) ([]domain.NodeCapacityChange, error) {
	stored, err := tx.Topology(ctx)
	if err != nil {
		return nil, err
	}
	changes, shrinking := topologyChanges(stored, requested)
	if shrinking {
		nodes, err := tx.NodeOccupancy(ctx)
		if err != nil {
			return nil, err
		}
		names, err := tx.SlotHolderNames(ctx)
		if err != nil {
			return nil, err
		}
		queue, err := tx.Queue(ctx)
		if err != nil {
			return nil, err
		}
		violations := topologyViolations(requested, nodes, names, queue)
		if len(violations) != 0 {
			return nil, &TopologyConflictError{Changes: changes, Violations: violations}
		}
	}
	for _, change := range changes {
		if err := tx.ApplyNodeChange(ctx, change); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

func topologyChanges(stored, requested domain.Topology) ([]domain.NodeCapacityChange, bool) {
	all := maps.Clone(stored)
	maps.Copy(all, requested)
	var changes []domain.NodeCapacityChange
	shrinking := false
	for _, name := range slices.Sorted(maps.Keys(all)) {
		before, after := stored[name], requested[name]
		if before != after {
			changes = append(changes, domain.NodeCapacityChange{Name: name, Before: before, After: after})
			shrinking = shrinking || after < before
		}
	}
	return changes, shrinking
}

func topologyViolations(requested domain.Topology, nodes []domain.NodeOccupancy, names map[string]string, queue []domain.Task) []TopologyViolation {
	var violations []TopologyViolation
	for _, node := range nodes {
		capacity := requested[node.Name]
		if capacity >= node.Capacity {
			continue
		}
		occupied := make(map[string][]int)
		for _, slot := range node.Slots {
			if slot.TaskID != "" {
				occupied[slot.TaskID] = append(occupied[slot.TaskID], slot.Number)
			}
		}
		for _, id := range slices.Sorted(maps.Keys(occupied)) {
			slots := occupied[id]
			// Slots are read in number order and need not be contiguous.
			first, _ := slices.BinarySearch(slots, capacity)
			if first < len(slots) {
				violations = append(violations, TopologyViolation{
					TaskID: id, TaskName: names[id], Status: domain.Running,
					Placement: domain.Placement{NodeName: node.Name, SlotNumbers: slots},
					Reason:    OccupiesRemovedSlots, RemovedSlots: slots[first:],
				})
			}
		}
	}
	limit := 0
	for _, capacity := range requested {
		limit = max(limit, capacity)
	}
	for _, task := range queue {
		if task.RequestedGPUs > limit {
			violations = append(violations, TopologyViolation{
				TaskID: task.ID, TaskName: task.Name, Status: task.Status,
				Reason: ExceedsNewLimit, RequestedGPUs: task.RequestedGPUs, Limit: limit,
			})
		}
	}
	return violations
}
