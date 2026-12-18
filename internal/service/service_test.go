package service_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/config"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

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
				t.Run(stage, func(t *testing.T) {
					db, err := store.Open(t.Context(), path, store.Migrations())
					if err != nil {
						t.Fatal(err)
					}
					defer db.Close()
					svc := service.New(db)
					if err := svc.Start(t.Context(), cfg.Mode, cfg.Topology); err != nil {
						t.Fatal(err)
					}
					got, err := svc.NodeOccupancy(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(got, tc.want) {
						t.Fatalf("node occupancy = %+v, want %+v", got, tc.want)
					}
				})
			}
		})
	}
}
