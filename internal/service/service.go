package service

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

var ErrModeMismatch = errors.New("执行模式与数据库记录不一致")

type Service struct {
	db      *store.Store
	writeMu sync.Mutex
}

func New(db *store.Store) *Service {
	return &Service{db: db}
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
		started = true
		if stored == "" {
			return tx.Initialize(ctx, mode, topology)
		}
		return tx.CheckTopology(ctx, topology)
	})
	return started && err == nil, err
}

func (s *Service) NodeOccupancy(ctx context.Context) ([]domain.NodeOccupancy, error) {
	return s.db.NodeOccupancy(ctx)
}
