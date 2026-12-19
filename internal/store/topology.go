package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
)

// ExecutionMode returns the empty string until the first successful initialization.
func (t *Tx) ExecutionMode(ctx context.Context) (domain.ExecutionMode, error) {
	var mode domain.ExecutionMode
	err := t.tx.QueryRowContext(ctx, "SELECT execution_mode FROM platform_metadata").Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read execution mode: %w", err)
	}
	return mode, nil
}

func (t *Tx) Initialize(ctx context.Context, mode domain.ExecutionMode, topology domain.Topology) error {
	if _, err := t.tx.ExecContext(ctx, "INSERT INTO platform_metadata (singleton, execution_mode) VALUES (1, ?)", mode); err != nil {
		return fmt.Errorf("save execution mode: %w", err)
	}
	for name, capacity := range topology {
		if err := t.ApplyNodeChange(ctx, domain.NodeCapacityChange{Name: name, After: capacity}); err != nil {
			return err
		}
	}
	return nil
}

func (t *Tx) ApplyNodeChange(ctx context.Context, change domain.NodeCapacityChange) error {
	for number := change.After; number < change.Before; number++ {
		result, err := t.tx.ExecContext(ctx, "DELETE FROM slots WHERE node_name = ? AND slot_number = ? AND task_id IS NULL",
			change.Name, number)
		if err := requireOneRow(result, err); err != nil {
			return fmt.Errorf("delete slot %s/%d: %w", change.Name, number, err)
		}
	}
	switch {
	case change.RemovesNode():
		result, err := t.tx.ExecContext(ctx, "DELETE FROM nodes WHERE name = ? AND capacity = ?", change.Name, change.Before)
		if err := requireOneRow(result, err); err != nil {
			return fmt.Errorf("delete node %q: %w", change.Name, err)
		}
	case change.AddsNode():
		result, err := t.tx.ExecContext(ctx, "INSERT INTO nodes (name, capacity) VALUES (?, ?)", change.Name, change.After)
		if err := requireOneRow(result, err); err != nil {
			return fmt.Errorf("insert node %q: %w", change.Name, err)
		}
	default:
		result, err := t.tx.ExecContext(ctx, "UPDATE nodes SET capacity = ? WHERE name = ? AND capacity = ?",
			change.After, change.Name, change.Before)
		if err := requireOneRow(result, err); err != nil {
			return fmt.Errorf("resize node %q: %w", change.Name, err)
		}
	}
	for number := change.Before; number < change.After; number++ {
		result, err := t.tx.ExecContext(ctx, "INSERT INTO slots (node_name, slot_number) VALUES (?, ?)", change.Name, number)
		if err := requireOneRow(result, err); err != nil {
			return fmt.Errorf("insert slot %s/%d: %w", change.Name, number, err)
		}
	}
	return nil
}

func (t *Tx) Topology(ctx context.Context) (domain.Topology, error) {
	rows, err := t.tx.QueryContext(ctx, "SELECT name, capacity FROM nodes")
	if err != nil {
		return nil, fmt.Errorf("read topology: %w", err)
	}
	defer rows.Close()
	stored := make(domain.Topology)
	for rows.Next() {
		var name string
		var capacity int
		if err := rows.Scan(&name, &capacity); err != nil {
			return nil, err
		}
		stored[name] = capacity
	}
	return stored, rows.Err()
}

func (t *Tx) MaxNodeCapacity(ctx context.Context) (int, error) {
	var limit int
	if err := t.tx.QueryRowContext(ctx, "SELECT MAX(capacity) FROM nodes").Scan(&limit); err != nil {
		return 0, fmt.Errorf("read maximum node capacity: %w", err)
	}
	return limit, nil
}

func (s *Store) NodeOccupancy(ctx context.Context) ([]domain.NodeOccupancy, error) {
	return nodeOccupancy(ctx, s.db)
}

func (t *Tx) NodeOccupancy(ctx context.Context) ([]domain.NodeOccupancy, error) {
	return nodeOccupancy(ctx, t.tx)
}

type rowsQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func nodeOccupancy(ctx context.Context, q rowsQuerier) ([]domain.NodeOccupancy, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT n.name, n.capacity, s.slot_number, COALESCE(s.task_id, '')
		FROM nodes n JOIN slots s ON s.node_name = n.name
		ORDER BY n.name, s.slot_number`)
	if err != nil {
		return nil, fmt.Errorf("read node occupancy: %w", err)
	}
	defer rows.Close()

	var nodes []domain.NodeOccupancy
	for rows.Next() {
		var name string
		var capacity int
		var slot domain.Slot
		if err := rows.Scan(&name, &capacity, &slot.Number, &slot.TaskID); err != nil {
			return nil, err
		}
		if len(nodes) == 0 || nodes[len(nodes)-1].Name != name {
			nodes = append(nodes, domain.NodeOccupancy{Name: name, Capacity: capacity})
		}
		node := &nodes[len(nodes)-1]
		node.Slots = append(node.Slots, slot)
		if slot.TaskID == "" {
			node.Free++
		}
	}
	return nodes, rows.Err()
}

// SlotHolderNames maps the ID of each task holding a slot to its name.
func (t *Tx) SlotHolderNames(ctx context.Context) (map[string]string, error) {
	rows, err := t.tx.QueryContext(ctx, `
		SELECT DISTINCT t.id, t.name
		FROM slots s JOIN tasks t ON t.id = s.task_id`)
	if err != nil {
		return nil, fmt.Errorf("read slot holder names: %w", err)
	}
	defer rows.Close()
	names := make(map[string]string)
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}
