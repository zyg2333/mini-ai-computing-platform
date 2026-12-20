package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"k8s.io/client-go/kubernetes"

	"github.com/zyg2333/mini-ai-computing-platform/internal/config"
	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/k8s"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

var version = "dev"

func main() {
	ctx := context.Background()
	if err := run(ctx, os.Args[1:]); err != nil {
		if conflict, ok := errors.AsType[*service.TopologyConflictError](err); ok {
			fmt.Fprintln(os.Stderr, err)
			printTopologyConflict(conflict)
		} else {
			newLogger(slog.LevelInfo).ErrorContext(ctx, "platform failed", "error", err)
		}
		os.Exit(1)
	}
}

func printTopologyConflict(conflict *service.TopologyConflictError) {
	capacity := func(n int) string {
		if n == 0 {
			return "无"
		}
		return strconv.Itoa(n)
	}
	fmt.Fprintln(os.Stderr, "节点容量（数据库记录 → 本次指定）")
	for _, c := range conflict.Changes {
		fmt.Fprintf(os.Stderr, "  %s %s → %s\n", c.Name, capacity(c.Before), capacity(c.After))
	}
	fmt.Fprintln(os.Stderr, "受影响任务")
	for _, v := range conflict.Violations {
		switch v.Reason {
		case service.OccupiesRemovedSlots:
			removed := make([]string, len(v.RemovedSlots))
			for i, number := range v.RemovedSlots {
				removed[i] = fmt.Sprintf("%s/%d", v.Placement.NodeName, number)
			}
			fmt.Fprintf(os.Stderr, "  %s %q %s 占用 %s 槽位 %v，%s %s\n",
				v.TaskID, v.TaskName, v.Status, v.Placement.NodeName, v.Placement.SlotNumbers, v.Reason, strings.Join(removed, "、"))
		case service.ExceedsNewLimit:
			fmt.Fprintf(os.Stderr, "  %s %q %s 申请 %d 个 GPU，%s %d\n",
				v.TaskID, v.TaskName, v.Status, v.RequestedGPUs, v.Reason, v.Limit)
		}
	}
}

func newLogger(level slog.Level) *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

// previewEnv lets developers start Kubernetes mode before it is released.
const previewEnv = "MINI_AI_K8S_PREVIEW"

// cluster holds what Kubernetes mode needs from outside the process.
type cluster struct {
	newClient   func(kubeContext string) (kubernetes.Interface, error)
	syncTimeout time.Duration // Zero uses the observer default.
}

func run(ctx context.Context, args []string) error {
	return runWith(ctx, args, cluster{newClient: k8s.NewClient})
}

func runWith(ctx context.Context, args []string, kube cluster) (err error) {
	cfg, err := config.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := store.Open(ctx, cfg.DBPath, store.Migrations())
	if err != nil {
		return fmt.Errorf("open database %q: %w", cfg.DBPath, err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	schemaVersion, err := db.SchemaVersion(ctx)
	if err != nil {
		return err
	}

	var web fs.FS
	if cfg.WebDir != "" {
		root, err := os.OpenRoot(cfg.WebDir)
		if err != nil {
			return fmt.Errorf("open --web-dir %q: %w", cfg.WebDir, err)
		}
		defer root.Close()
		web = root.FS()
		index, err := fs.Stat(web, "index.html")
		if err != nil {
			return fmt.Errorf("check --web-dir %q: %w", cfg.WebDir, err)
		}
		if !index.Mode().IsRegular() {
			return fmt.Errorf("index.html in --web-dir %q is not a regular file", cfg.WebDir)
		}
	}

	startupAttrs := []any{"db", cfg.DBPath, "queue-policy", cfg.Policies.Queue}
	if cfg.Mode == domain.ModeK8s {
		startupAttrs = append(startupAttrs, "kube-context", cfg.KubeContext, "namespace", cfg.Namespace, "run-seconds", cfg.RunSeconds)
	} else {
		startupAttrs = append(startupAttrs, "placement", cfg.Policies.Placement)
	}
	startupLog := newLogger(slog.LevelInfo).With(startupAttrs...)
	logger := newLogger(cfg.LogLevel)
	tasks := service.New(db, service.WithPolicies(cfg.Policies), service.WithStartupLogger(startupLog), service.WithLogger(logger))
	resumed, err := tasks.Resume(ctx, cfg.Mode, cfg.Topology)
	if err != nil {
		return taskStartupError(cfg.DBPath, err)
	}
	if cfg.Mode == domain.ModeK8s {
		observer, err := observeCluster(ctx, cfg, kube, tasks, startupLog, logger)
		if err != nil {
			return taskStartupError(cfg.DBPath, err)
		}
		// Deferred after the database, so the worker and informers stop first.
		defer observer.Stop()
		tasks.SetTaskEnqueuer(observer.Enqueue)
		observer.RunWorker()
	}

	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		if resumed {
			startupLog.InfoContext(ctx, "startup scheduling committed before listen failure", "addr", cfg.Addr)
		}
		return fmt.Errorf("listen on %q: %w", cfg.Addr, err)
	}
	if !resumed {
		// Only commit the first topology once the port is ours. Start rechecks
		// the database in case another process initialized it while we bound it.
		if err := tasks.Start(ctx, cfg.Mode, cfg.Topology); err != nil {
			listener.Close()
			return taskStartupError(cfg.DBPath, err)
		}
	}
	server := &http.Server{
		Handler: httpapi.NewHandler(db, tasks, httpapi.Options{
			Version:  version,
			Mode:     cfg.Mode,
			Policies: cfg.Policies,
			Logger:   logger,
			Web:      web,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	startupLog.InfoContext(ctx, "platform started",
		"version", version, "addr", listener.Addr().String(),
		"schemaVersion", schemaVersion, "web-dir", cfg.WebDir)
	if err := serve(ctx, server, listener); err != nil {
		return err
	}
	logger.DebugContext(ctx, "HTTP server stopped")
	return nil
}

// observeCluster connects to the cluster and returns once capacity is
// initialized from the first complete Node snapshot.
func observeCluster(ctx context.Context, cfg config.Config, kube cluster, tasks *service.Service, startupLog, logger *slog.Logger) (*k8s.Observer, error) {
	if os.Getenv(previewEnv) != "1" {
		return nil, fmt.Errorf("执行模式 %q 尚未就绪", cfg.Mode)
	}
	for _, name := range []string{"nodes", "placement"} {
		if cfg.Explicit[name] {
			startupLog.InfoContext(ctx, "flag ignored in k8s mode", "flag", "--"+name)
		}
	}
	// An explicit context keeps the platform off whatever cluster kubeconfig currently selects.
	if cfg.KubeContext == "" {
		return nil, errors.New("--kube-context 在 Kubernetes 模式下必须指定")
	}
	client, err := kube.newClient(cfg.KubeContext)
	if err != nil {
		return nil, err
	}
	if err := k8s.CheckNamespace(ctx, client, cfg.Namespace); err != nil {
		return nil, err
	}
	return k8s.StartObserver(ctx, client, tasks, k8s.ObserverConfig{
		Namespace: cfg.Namespace, RunSeconds: cfg.RunSeconds, SyncTimeout: kube.syncTimeout, Logger: logger,
	})
}

func taskStartupError(path string, err error) error {
	if errors.Is(err, service.ErrModeMismatch) {
		err = fmt.Errorf("%w，请改用另一个 --db", err)
	}
	return fmt.Errorf("使用数据库 %q 启动任务服务失败，%w", path, err)
}

func serve(ctx context.Context, server *http.Server, listener net.Listener) error {
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		server.Close()
		return fmt.Errorf("shut down HTTP: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve HTTP: %w", err)
	}
	return nil
}
