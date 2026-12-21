package httpapi_test

import (
	"cmp"
	"io/fs"
	"log/slog"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/config"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func openTestStore(t *testing.T, migrations fs.FS) *store.Store {
	t.Helper()
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "platform.db"), migrations)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

// testPlatform is assembled the way cmd/platform assembles it: parsed startup
// flags configure both the started task service and the HTTP layer.
type testPlatform struct {
	db    *store.Store
	tasks *service.Service
	cfg   config.Config
}

func newTestPlatform(t *testing.T, flags ...string) *testPlatform {
	t.Helper()
	return testPlatformWith(t, flags)
}

func (p *testPlatform) checkInvariants(t *testing.T) {
	t.Helper()
	servicetest.CheckInvariants(t, p.tasks, p.cfg.Policies.Queue)
}

// Advance one second per read. Tests can also move the clock backwards.
func withTickingClock(now *time.Time) service.Option {
	return service.WithClock(func() time.Time {
		at := *now
		*now = now.Add(time.Second)
		return at
	})
}

func testPlatformWith(t *testing.T, flags []string, options ...service.Option) *testPlatform {
	t.Helper()
	db := openTestStore(t, store.Migrations())
	cfg, err := config.Parse(flags)
	if err != nil {
		t.Fatal(err)
	}
	defaults := []service.Option{
		service.WithPolicies(cfg.Policies),
		service.WithClock(func() time.Time { return time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC) }),
		servicetest.WithTaskIDs(),
	}
	tasks := service.New(db, append(defaults, options...)...)
	if cfg.Mode == domain.ModeK8s {
		// Kubernetes mode observes the cluster before it starts.
		if err := tasks.UpdateCapacity(t.Context(), testCapacity); err != nil {
			t.Fatal(err)
		}
	}
	if err := tasks.Start(t.Context(), cfg.Mode, cfg.Topology); err != nil {
		t.Fatal(err)
	}
	return &testPlatform{db: db, tasks: tasks, cfg: cfg}
}

// testCapacity is the Node observation of a Kubernetes-mode test platform:
// eligible nodes of 4 and 2 GPUs, plus a node that is not ready.
var testCapacity = domain.ClusterCapacity{
	ObservedAt: time.Date(2026, 1, 1, 9, 59, 30, 0, time.UTC),
	Nodes: []domain.ObservedNode{
		{Name: "gpu-2", Ready: true, AllocatableGPUs: 2, Eligible: true},
		{Name: "gpu-4", Ready: true, AllocatableGPUs: 4, Eligible: true},
		{Name: "gpu-down", AllocatableGPUs: 1},
	},
}

// handler always reports the platform's own mode and policies, replacing any
// set in opts. Version defaults to dev and the logger discards output.
func (p *testPlatform) handler(opts httpapi.Options) http.Handler {
	return p.handlerOn(p.db, opts)
}

// handlerOn reports health and schema version from db instead of the platform's store.
func (p *testPlatform) handlerOn(db httpapi.Store, opts httpapi.Options) http.Handler {
	opts.Version = cmp.Or(opts.Version, "dev")
	opts.Mode, opts.Policies = p.cfg.Mode, p.cfg.Policies
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	return httpapi.NewHandler(db, p.tasks, opts)
}
