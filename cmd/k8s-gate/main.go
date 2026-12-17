package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

const (
	namespace = "mini-ai-gate"
	// kind gives its kubeconfig cluster entry and context the same name.
	gateCluster = "kind-mini-ai-gate"
	gateContext = gateCluster
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	watch := len(args) == 1 && args[0] == "watch"
	claim := len(args) == 3 && args[0] == "claim"
	release := len(args) == 4 && args[0] == "release-hold"
	if !watch && !claim && !release {
		return fmt.Errorf("usage: k8s-gate watch | claim TASK_ID ROUND | release-hold TASK_ID ROUND UID")
	}
	client, err := gateClient()
	if err != nil {
		return err
	}
	if watch {
		return WatchResources(ctx, client, os.Stdout)
	}

	round, err := strconv.Atoi(args[2])
	if err != nil || round < 0 || args[1] == "" {
		return fmt.Errorf("expected a task ID and a non-negative round")
	}
	id := JobIdentity{TaskID: args[1], Round: round}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	jobs := client.BatchV1().Jobs(namespace)
	if release {
		return ReleaseHold(ctx, jobs, id, types.UID(args[3]))
	}
	result, err := CreateOrClaim(ctx, jobs, id)
	if result.Outcome == "" {
		return err
	}
	if writeErr := json.NewEncoder(os.Stdout).Encode(result); writeErr != nil {
		return writeErr
	}
	if err != nil {
		return err
	}
	if result.Outcome != "Created" && result.Outcome != "Claimed" {
		return fmt.Errorf("cannot claim %s: %s", result.Name, result.Outcome)
	}
	return nil
}

func gateClient() (*kubernetes.Clientset, error) {
	// Validate and use the same snapshot, without an in-cluster fallback.
	cfg, err := clientcmd.NewDefaultClientConfigLoadingRules().Load()
	if err != nil {
		return nil, err
	}
	current := cfg.Contexts[cfg.CurrentContext]
	if cfg.CurrentContext != gateContext || current == nil {
		return nil, fmt.Errorf("refusing to run: expected context %q, got %q", gateContext, cfg.CurrentContext)
	}
	if current.Cluster != gateCluster {
		return nil, fmt.Errorf("refusing to run: expected cluster %q, got %q", gateCluster, current.Cluster)
	}
	config, err := clientcmd.NewDefaultClientConfig(*cfg, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		return nil, err
	}
	return kubernetes.NewForConfig(config)
}
