package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
)

type Config struct {
	Addr     string
	DBPath   string
	WebDir   string
	LogLevel slog.Level
	Topology domain.Topology // Nil in Kubernetes mode, which ignores --nodes.
	Mode     domain.ExecutionMode
	Policies domain.SchedulingPolicies
	// Kubernetes mode only. The required context is checked after the mode.
	KubeContext string
	Namespace   string
	RunSeconds  int64
	// Explicit records the flags given on the command line.
	Explicit map[string]bool
}

func Parse(args []string) (Config, error) {
	var cfg Config
	flags := flag.NewFlagSet("platform", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&cfg.Addr, "addr", ":8080", "HTTP listen address")
	flags.StringVar(&cfg.DBPath, "db", ".local/data/platform.db", "SQLite database path")
	flags.StringVar(&cfg.WebDir, "web-dir", "", "static web directory containing index.html (empty for API only)")
	logLevel := flags.String("log-level", "info", "minimum runtime log level (debug, info, warn, error)")
	nodes := flags.String("nodes", "node-a:4,node-b:2", "comma-separated node names and GPU capacities (name:capacity)")
	flags.StringVar(&cfg.KubeContext, "kube-context", "", "kubeconfig context to use, required with --mode=k8s")
	flags.StringVar(&cfg.Namespace, "namespace", "mini-ai-platform", "namespace of the platform's Jobs with --mode=k8s")
	// Parsed only in Kubernetes mode, so that sim mode ignores any value.
	runSeconds := flags.String("run-seconds", "60", "`seconds` each task runs with --mode=k8s")
	defaults := domain.DefaultSchedulingPolicies()
	mode, queue, placement := string(domain.ModeSim), string(defaults.Queue), string(defaults.Placement)
	choices := []struct {
		name, description string
		value             *string
		allowed           []string
	}{
		{"mode", "execution mode", &mode, []string{string(domain.ModeSim), string(domain.ModeK8s)}},
		{"queue-policy", "queue policy", &queue, []string{string(domain.RunnableFirst), string(domain.StrictFIFO)}},
		{"placement", "placement policy", &placement, []string{string(domain.BestFit), string(domain.FirstFit)}},
	}
	for _, choice := range choices {
		usage := choice.description + " (" + strings.Join(choice.allowed, ", ") + ")"
		flags.StringVar(choice.value, choice.name, *choice.value, usage)
	}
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
	cfg.Explicit = make(map[string]bool)
	flags.Visit(func(f *flag.Flag) { cfg.Explicit[f.Name] = true })
	if cfg.Addr == "" || cfg.DBPath == "" {
		return Config{}, errors.New("--addr and --db must not be empty")
	}
	if err := cfg.LogLevel.UnmarshalText([]byte(*logLevel)); err != nil {
		return Config{}, fmt.Errorf("invalid --log-level: %w", err)
	}
	// --placement stays checked in both modes: /api/system reports it as given.
	for _, choice := range choices {
		if !slices.Contains(choice.allowed, *choice.value) {
			return Config{}, fmt.Errorf("--%s=%q 无效，请选择 %s", choice.name, *choice.value, strings.Join(choice.allowed, " 或 "))
		}
	}
	cfg.Mode = domain.ExecutionMode(mode)
	// Each mode ignores the other's flags, including values it would reject.
	if cfg.Mode == domain.ModeK8s {
		if !dnsLabel.MatchString(cfg.Namespace) {
			return Config{}, fmt.Errorf("--namespace=%q 不符合 DNS-1123 label 规则", cfg.Namespace)
		}
		seconds, err := strconv.ParseInt(*runSeconds, 10, 64)
		if err == nil {
			err = jobmanifest.ValidateRunSeconds(seconds)
		}
		if err != nil {
			return Config{}, fmt.Errorf("--run-seconds=%q 无效，须为正整数且加上 60 秒截止余量后不溢出", *runSeconds)
		}
		cfg.RunSeconds = seconds
	} else {
		topology, err := parseTopology(*nodes)
		if err != nil {
			return Config{}, err
		}
		cfg.Topology = topology
	}
	cfg.Policies = domain.SchedulingPolicies{
		Queue:     domain.QueuePolicy(queue),
		Placement: domain.PlacementPolicy(placement),
	}
	return cfg, nil
}

const maxNodeCapacity = 64

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

func parseTopology(value string) (domain.Topology, error) {
	if value == "" {
		return nil, errors.New("--nodes 需要至少一个节点")
	}
	topology := make(domain.Topology)
	for i, entry := range strings.Split(value, ",") {
		name, raw, ok := strings.Cut(entry, ":")
		if !ok || strings.Contains(raw, ":") {
			return nil, fmt.Errorf("--nodes 第 %d 项 %q 应为 名称:容量", i+1, entry)
		}
		if !dnsLabel.MatchString(name) {
			return nil, fmt.Errorf("--nodes 第 %d 项 %q 的节点名不符合 DNS-1123 label 规则", i+1, entry)
		}
		if _, exists := topology[name]; exists {
			return nil, fmt.Errorf("--nodes 第 %d 项 %q 的节点名重复", i+1, entry)
		}
		capacity, err := strconv.ParseUint(raw, 10, 8)
		if err != nil || capacity < 1 || capacity > maxNodeCapacity {
			return nil, fmt.Errorf("--nodes 第 %d 项 %q 的容量必须是 1 到 %d 的整数", i+1, entry, maxNodeCapacity)
		}
		topology[name] = int(capacity)
	}
	return topology, nil
}
