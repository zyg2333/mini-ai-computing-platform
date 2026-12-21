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
		var holders []string
		for _, slot := range node.Slots {
			id := slot.TaskID
			if id == "" {
				continue
			}
			// Slots arrive in number order. Keep each task's first appearance.
			if _, seen := occupied[id]; !seen {
				holders = append(holders, id)
			}
			occupied[id] = append(occupied[id], slot.Number)
		}
		for _, id := range holders {
			slots := occupied[id]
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
		if task.RequestedGPUs > int64(limit) {
			violations = append(violations, TopologyViolation{
				TaskID: task.ID, TaskName: task.Name, Status: task.Status,
				Reason: ExceedsNewLimit, RequestedGPUs: task.RequestedGPUs, Limit: limit,
			})
		}
	}
	return violations
}
