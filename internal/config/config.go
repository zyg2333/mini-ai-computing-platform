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
)

type Config struct {
	Addr     string
	DBPath   string
	WebDir   string
	LogLevel slog.Level
	Topology domain.Topology
	Mode     domain.ExecutionMode
	Policies domain.SchedulingPolicies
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
	modes := []string{string(domain.ModeSim), string(domain.ModeK8s)}
	mode := flags.String("mode", string(domain.ModeSim), "execution mode ("+strings.Join(modes, ", ")+")")
	queues := []string{string(domain.RunnableFirst), string(domain.StrictFIFO)}
	queue := flags.String("queue-policy", string(domain.RunnableFirst), "queue policy ("+strings.Join(queues, ", ")+")")
	placements := []string{string(domain.BestFit), string(domain.FirstFit)}
	placement := flags.String("placement", string(domain.BestFit), "placement policy ("+strings.Join(placements, ", ")+")")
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
	topology, err := parseTopology(*nodes)
	if err != nil {
		return Config{}, err
	}
	cfg.Topology = topology
	if !slices.Contains(modes, *mode) {
		return Config{}, fmt.Errorf("--mode=%q 无效，请选择 %s", *mode, strings.Join(modes, " 或 "))
	}
	cfg.Mode = domain.ExecutionMode(*mode)
	if !slices.Contains(queues, *queue) {
		return Config{}, fmt.Errorf("--queue-policy=%q 无效，请选择 %s", *queue, strings.Join(queues, " 或 "))
	}
	if !slices.Contains(placements, *placement) {
		return Config{}, fmt.Errorf("--placement=%q 无效，请选择 %s", *placement, strings.Join(placements, " 或 "))
	}
	cfg.Policies = domain.SchedulingPolicies{
		Queue:     domain.QueuePolicy(*queue),
		Placement: domain.PlacementPolicy(*placement),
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
