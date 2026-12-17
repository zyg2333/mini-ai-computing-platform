package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

var version = "dev"

func main() {
	ctx := context.Background()
	if err := run(ctx, os.Args[1:]); err != nil {
		newLogger(slog.LevelInfo).ErrorContext(ctx, "platform failed", "error", err)
		os.Exit(1)
	}
}

func newLogger(level slog.Level) *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

func run(ctx context.Context, args []string) (err error) {
	flags := flag.NewFlagSet("platform", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	addr := flags.String("addr", ":8080", "HTTP listen address")
	dbPath := flags.String("db", ".local/data/platform.db", "SQLite database path")
	webDir := flags.String("web-dir", "", "static web directory containing index.html (empty for API only)")
	logLevel := flags.String("log-level", "info", "minimum runtime log level (debug, info, warn, error)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(os.Stderr)
			flags.Usage()
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if *addr == "" || *dbPath == "" {
		return errors.New("--addr and --db must not be empty")
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(*logLevel)); err != nil {
		return fmt.Errorf("invalid --log-level: %w", err)
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := store.Open(ctx, *dbPath, store.Migrations())
	if err != nil {
		return fmt.Errorf("open database %q: %w", *dbPath, err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	schemaVersion, err := db.SchemaVersion(ctx)
	if err != nil {
		return err
	}

	var web fs.FS
	if *webDir != "" {
		root, err := os.OpenRoot(*webDir)
		if err != nil {
			return fmt.Errorf("open --web-dir %q: %w", *webDir, err)
		}
		defer root.Close()
		web = root.FS()
		index, err := fs.Stat(web, "index.html")
		if err != nil {
			return fmt.Errorf("check --web-dir %q: %w", *webDir, err)
		}
		if !index.Mode().IsRegular() {
			return fmt.Errorf("index.html in --web-dir %q is not a regular file", *webDir)
		}
	}

	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("listen on %q: %w", *addr, err)
	}
	logger := newLogger(level)
	server := &http.Server{
		Handler:           httpapi.NewHandler(db, version, logger, web),
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	newLogger(slog.LevelInfo).InfoContext(ctx, "platform started",
		"version", version, "addr", listener.Addr().String(), "db", *dbPath,
		"schemaVersion", schemaVersion, "web-dir", *webDir)
	if err := serve(ctx, server, listener); err != nil {
		return err
	}
	logger.DebugContext(ctx, "HTTP server stopped")
	return nil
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
