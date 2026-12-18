package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
)

type Config struct {
	Addr     string
	DBPath   string
	WebDir   string
	LogLevel slog.Level
}

func Parse(args []string) (Config, error) {
	var cfg Config
	flags := flag.NewFlagSet("platform", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&cfg.Addr, "addr", ":8080", "HTTP listen address")
	flags.StringVar(&cfg.DBPath, "db", ".local/data/platform.db", "SQLite database path")
	flags.StringVar(&cfg.WebDir, "web-dir", "", "static web directory containing index.html (empty for API only)")
	logLevel := flags.String("log-level", "info", "minimum runtime log level (debug, info, warn, error)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(os.Stderr)
			flags.Usage()
		}
		return Config{}, err
	}
	if flags.NArg() != 0 {
		return Config{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if cfg.Addr == "" || cfg.DBPath == "" {
		return Config{}, errors.New("--addr and --db must not be empty")
	}
	if err := cfg.LogLevel.UnmarshalText([]byte(*logLevel)); err != nil {
		return Config{}, fmt.Errorf("invalid --log-level: %w", err)
	}
	return cfg, nil
}
