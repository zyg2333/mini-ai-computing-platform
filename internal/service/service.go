package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

var ErrModeMismatch = errors.New("执行模式与数据库记录不一致")

type Service struct {
	db         *store.Store
	writeMu    sync.Mutex
	policies   domain.SchedulingPolicies
	startupLog *slog.Logger
	now        func() time.Time
	newID      func() (string, error)
}

type Option func(*Service)

func WithPolicies(policies domain.SchedulingPolicies) Option {
	return func(s *Service) { s.policies = policies }
}

func WithStartupLogger(logger *slog.Logger) Option {
	return func(s *Service) { s.startupLog = logger }
}

func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

func WithIDGenerator(newID func() (string, error)) Option {
	return func(s *Service) { s.newID = newID }
}

func New(db *store.Store, options ...Option) *Service {
	s := &Service{db: db, now: time.Now, newID: randomID, startupLog: slog.Default()}
	for _, opt := range options {
		opt(s)
	}
	defaults := domain.DefaultSchedulingPolicies()
	s.policies.Queue = cmp.Or(s.policies.Queue, defaults.Queue)
	s.policies.Placement = cmp.Or(s.policies.Placement, defaults.Placement)
	return s
}

func randomID() (string, error) {
	id, err := uuid.NewRandom()
	return id.String(), err
}

func canonicalID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.Version() == 4 && u.Variant() == uuid.RFC4122 && u.String() == id
}

func (s *Service) Start(ctx context.Context, mode domain.ExecutionMode, topology domain.Topology) error {
	_, err := s.start(ctx, mode, topology, true)
	return err
}

// Resume starts an existing platform. It returns false without initializing a fresh database.
func (s *Service) Resume(ctx context.Context, mode domain.ExecutionMode, topology domain.Topology) (bool, error) {
	return s.start(ctx, mode, topology, false)
}

func (s *Service) start(ctx context.Context, mode domain.ExecutionMode, topology domain.Topology, initialize bool) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var started bool
	var changes []domain.NodeCapacityChange
	err := s.db.Write(ctx, func(tx *store.Tx) error {
		stored, err := tx.ExecutionMode(ctx)
		if err != nil {
			return err
		}
		if stored != "" && stored != mode {
			return fmt.Errorf("%w（指定 %q，已记录 %q）", ErrModeMismatch, mode, stored)
		}
		if mode != domain.ModeSim {
			return fmt.Errorf("执行模式 %q 尚未实现", mode)
		}
		if stored == "" && !initialize {
			return nil
		}
		if stored == "" {
			err = tx.Initialize(ctx, mode, topology)
		} else {
			changes, err = reconcileTopology(ctx, tx, topology)
		}
		if err != nil {
			return err
		}
		started = true
		return s.schedule(ctx, tx, s.now().UTC(), nil)
	})
	if err != nil {
		return false, err
	}
	for _, change := range changes {
		from := "none"
		if !change.AddsNode() {
			from = strconv.Itoa(change.Before)
		}
		s.startupLog.InfoContext(ctx, "topology changed", "node", change.Name, "from", from, "to", change.After)
	}
	return started, nil
}

func reconcileTopology(ctx context.Context, tx *store.Tx, requested domain.Topology) ([]domain.NodeCapacityChange, error) {
	stored, err := tx.Topology(ctx)
	if err != nil {
		return nil, err
	}
	changes, err := planScaleUp(stored, requested)
	if err != nil {
		return nil, err
	}
	for _, change := range changes {
		if err := tx.CreateOrExpandNode(ctx, change); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

func planScaleUp(stored, requested domain.Topology) ([]domain.NodeCapacityChange, error) {
	for name, capacity := range stored {
		if requested[name] < capacity {
			return nil, errors.New("拓扑变化的对账尚未实现")
		}
	}
	var changes []domain.NodeCapacityChange
	for _, name := range slices.Sorted(maps.Keys(requested)) {
		if previous, exists := stored[name]; !exists || requested[name] != previous {
			changes = append(changes, domain.NodeCapacityChange{
				Name: name, Before: previous, After: requested[name],
			})
		}
	}
	return changes, nil
}

func (s *Service) NodeOccupancy(ctx context.Context) ([]domain.NodeOccupancy, error) {
	nodes, err := s.db.NodeOccupancy(ctx)
	if err != nil {
		return nil, &InternalError{cause: err}
	}
	return nodes, nil
}
