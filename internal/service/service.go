package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	enqueue    func(string)
	writeMu    sync.RWMutex
	mode       domain.ExecutionMode
	policies   domain.SchedulingPolicies
	startupLog *slog.Logger
	logger     *slog.Logger
	now        func() time.Time
	newID      func() (string, error)
	// A failed scheduling transaction leaves the queue at its last committed
	// snapshot. New submissions must still use the latest observation.
	observed, scheduled *domain.ClusterCapacity
}

type Option func(*Service)

func WithPolicies(policies domain.SchedulingPolicies) Option {
	return func(s *Service) { s.policies = policies }
}

func WithStartupLogger(logger *slog.Logger) Option {
	return func(s *Service) { s.startupLog = logger }
}

func WithLogger(logger *slog.Logger) Option {
	return func(s *Service) { s.logger = logger }
}

func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

func WithIDGenerator(newID func() (string, error)) Option {
	return func(s *Service) { s.newID = newID }
}

func New(db *store.Store, options ...Option) *Service {
	s := &Service{db: db, now: time.Now, newID: randomID, startupLog: slog.Default(), logger: slog.Default()}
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
// In Kubernetes mode it only checks the mode, so it can run before the cluster is observed.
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
		if stored == "" && !initialize {
			return nil
		}
		started = true
		if mode == domain.ModeK8s {
			if !initialize { // Resume precedes the first Node observation.
				return nil
			}
			if s.observed == nil {
				return errors.New("集群容量尚未初始化")
			}
			if stored == "" {
				return tx.Initialize(ctx, mode, nil)
			}
			// The database may have been initialized since the observation.
			return s.scheduleQuota(ctx, tx, *s.observed, s.now().UTC(), nil)
		}
		if stored == "" {
			err = tx.Initialize(ctx, mode, topology)
		} else {
			changes, err = reconcileTopology(ctx, tx, topology)
		}
		if err != nil {
			return err
		}
		return s.scheduleSlots(ctx, tx, s.now().UTC(), nil)
	})
	if err != nil {
		return false, err
	}
	s.mode = mode
	if mode == domain.ModeK8s && initialize {
		s.scheduled = s.observed
	}
	for _, change := range changes {
		s.startupLog.InfoContext(ctx, "topology changed", "node", change.Name,
			"from", loggedCapacity(change.Before), "to", loggedCapacity(change.After))
	}
	return started, nil
}

func loggedCapacity(capacity int) string {
	if capacity == 0 {
		return "none"
	}
	return strconv.Itoa(capacity)
}

// UpdateCapacity schedules on the first complete observation (startup) and
// whenever the quota limits change. Compare with the last committed round so
// the worker can retry a failed round even when the observation is unchanged.
func (s *Service) UpdateCapacity(ctx context.Context, capacity domain.ClusterCapacity) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.mode == domain.ModeSim {
		return ErrModeMismatch
	}
	capacity.Nodes = slices.Clone(capacity.Nodes)
	if s.scheduled == nil || !s.scheduled.SameQuotaLimits(capacity) {
		err := s.db.Write(ctx, func(tx *store.Tx) error {
			mode, err := tx.ExecutionMode(ctx)
			if err != nil {
				return err
			}
			if mode == "" {
				return nil // A new database is initialized only after listen succeeds.
			}
			if mode != domain.ModeK8s {
				return ErrModeMismatch
			}
			return s.scheduleQuota(ctx, tx, capacity, s.now().UTC(), nil)
		})
		if err != nil {
			// Keep the latest limit for submissions even if scheduling failed,
			// but never expose a rejected observation or assume an unknown mode.
			if s.mode == domain.ModeK8s && !errors.Is(err, ErrModeMismatch) {
				s.observed = &capacity
			}
			return err
		}
	}
	s.observed = &capacity
	s.scheduled = s.observed
	return nil
}

func requireCapacity(snapshot *domain.ClusterCapacity) (domain.ClusterCapacity, error) {
	if snapshot == nil {
		return domain.ClusterCapacity{}, errors.New("cluster capacity is not initialized")
	}
	return *snapshot, nil
}

// QuotaCluster is the Kubernetes-mode resource view: the latest Node
// observation and the GPUs held by admitted tasks.
type QuotaCluster struct {
	Capacity domain.ClusterCapacity
	Admitted int
}

func (c QuotaCluster) Remaining() int {
	return c.Capacity.Remaining(c.Admitted)
}

func (s *Service) QuotaCluster(ctx context.Context) (QuotaCluster, error) {
	s.writeMu.RLock()
	defer s.writeMu.RUnlock()
	capacity, err := requireCapacity(s.observed)
	if err != nil {
		return QuotaCluster{}, &InternalError{cause: err}
	}
	var admitted int
	err = s.db.Read(ctx, func(tx *store.Tx) error {
		var err error
		admitted, err = tx.AdmittedGPUs(ctx)
		return err
	})
	if err != nil {
		return QuotaCluster{}, &InternalError{cause: err}
	}
	capacity.Nodes = slices.Clone(capacity.Nodes)
	return QuotaCluster{Capacity: capacity, Admitted: admitted}, nil
}

func (s *Service) NodeOccupancy(ctx context.Context) ([]domain.NodeOccupancy, error) {
	nodes, err := s.db.NodeOccupancy(ctx)
	if err != nil {
		return nil, &InternalError{cause: err}
	}
	return nodes, nil
}
