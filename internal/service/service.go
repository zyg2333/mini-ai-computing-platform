package service

import (
	"context"
	"fmt"
	"sync"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

type Service struct {
	db      *store.Store
	writeMu sync.Mutex
}

func New(db *store.Store) *Service {
	return &Service{db: db}
}

func (s *Service) Start(ctx context.Context, mode domain.ExecutionMode, topology domain.Topology) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.db.Write(ctx, func(tx *store.Tx) error {
		stored, err := tx.ExecutionMode(ctx)
		if err != nil {
			return err
		}
		if stored != "" && stored != mode {
			return fmt.Errorf("执行模式 %q 与数据库记录的 %q 不一致，请改用另一个 --db", mode, stored)
		}
		if mode != domain.ModeSim {
			return fmt.Errorf("执行模式 %q 尚未实现", mode)
		}
		if stored == "" {
			return tx.Initialize(ctx, mode, topology)
		}
		return tx.CheckTopology(ctx, topology)
	})
}

func (s *Service) NodeOccupancy(ctx context.Context) ([]domain.NodeOccupancy, error) {
	return s.db.NodeOccupancy(ctx)
}
