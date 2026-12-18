package service_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/config"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func TestStartReportsModeConflictWithoutCLIAdvice(t *testing.T) {
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "platform.db"), store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := service.New(db)
	topology := domain.Topology{"x": 1}
	if err := svc.Start(t.Context(), domain.ModeSim, topology); err != nil {
		t.Fatal(err)
	}
	err = svc.Start(t.Context(), domain.ModeK8s, topology)
	if !errors.Is(err, service.ErrModeMismatch) || strings.Contains(err.Error(), "--db") {
		t.Fatalf("Start returned %v, want mode conflict without CLI advice", err)
	}
	servicetest.CheckInvariants(t, svc, domain.RunnableFirst)
}

func TestNodeOccupancyAcrossRestarts(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []domain.NodeOccupancy
	}{
		{
			name: "default",
			want: []domain.NodeOccupancy{
				{Name: "node-a", Capacity: 4, Free: 4, Slots: []domain.Slot{{Number: 0}, {Number: 1}, {Number: 2}, {Number: 3}}},
				{Name: "node-b", Capacity: 2, Free: 2, Slots: []domain.Slot{{Number: 0}, {Number: 1}}},
			},
		},
		{
			name: "equal capacities",
			args: []string{"--nodes=node-a:2,node-b:2"},
			want: []domain.NodeOccupancy{
				{Name: "node-a", Capacity: 2, Free: 2, Slots: []domain.Slot{{Number: 0}, {Number: 1}}},
				{Name: "node-b", Capacity: 2, Free: 2, Slots: []domain.Slot{{Number: 0}, {Number: 1}}},
			},
		},
		{
			name: "byte order",
			args: []string{"--nodes=n2:1,n10:1,9:1"},
			want: []domain.NodeOccupancy{
				{Name: "9", Capacity: 1, Free: 1, Slots: []domain.Slot{{Number: 0}}},
				{Name: "n10", Capacity: 1, Free: 1, Slots: []domain.Slot{{Number: 0}}},
				{Name: "n2", Capacity: 1, Free: 1, Slots: []domain.Slot{{Number: 0}}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			cfg, err := config.Parse(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			for _, stage := range []string{"initial startup", "restart"} {
				got := occupancyAfterStartup(t, path, cfg)
				if !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("%s: node occupancy = %+v, want %+v", stage, got, tc.want)
				}
			}
		})
	}
}

func occupancyAfterStartup(t *testing.T, path string, cfg config.Config) []domain.NodeOccupancy {
	t.Helper()
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	svc := service.New(db)
	if err := svc.Start(t.Context(), cfg.Mode, cfg.Topology); err != nil {
		t.Fatal(err)
	}
	nodes, err := svc.NodeOccupancy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	servicetest.CheckInvariants(t, svc, cfg.Policies.Queue)
	return nodes
}
