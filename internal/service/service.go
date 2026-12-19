package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

var ErrModeMismatch = errors.New("执行模式与数据库记录不一致")

type Service struct {
	db       *store.Store
	writeMu  sync.Mutex
	policies domain.SchedulingPolicies
	now      func() time.Time
	newID    func() (string, error)
}

type Option func(*Service)

func WithPolicies(policies domain.SchedulingPolicies) Option {
	return func(s *Service) { s.policies = policies }
}

func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

func WithIDGenerator(newID func() (string, error)) Option {
	return func(s *Service) { s.newID = newID }
}

func New(db *store.Store, options ...Option) *Service {
	s := &Service{db: db, now: time.Now, newID: randomID}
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
			if err := tx.Initialize(ctx, mode, topology); err != nil {
				return err
			}
		} else if err := tx.CheckTopology(ctx, topology); err != nil {
			return err
		}
		started = true
		return s.schedule(ctx, tx, s.now().UTC(), nil)
	})
	return started && err == nil, err
}

func (s *Service) NodeOccupancy(ctx context.Context) ([]domain.NodeOccupancy, error) {
	nodes, err := s.db.NodeOccupancy(ctx)
	if err != nil {
		return nil, &InternalError{cause: err}
	}
	return nodes, nil
}
