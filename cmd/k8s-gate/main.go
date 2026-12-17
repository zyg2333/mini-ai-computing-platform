package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	batchclient "k8s.io/client-go/kubernetes/typed/batch/v1"
	"k8s.io/client-go/rest"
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
	reconcile := len(args) == 2 && args[0] == "reconcile"
	claim := len(args) == 3 && args[0] == "claim"
	release := len(args) == 4 && args[0] == "release-hold"
	if !watch && !reconcile && !claim && !release {
		return fmt.Errorf("usage: k8s-gate watch | reconcile EXPECTED.json | claim TASK_ID ROUND | release-hold TASK_ID ROUND UID")
	}
	config, err := gateConfig()
	if err != nil {
		return err
	}
	if watch {
		client, err := kubernetes.NewForConfig(config)
		if err != nil {
			return err
		}
		return WatchResources(ctx, client, os.Stdout)
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if reconcile {
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		client, err := batchclient.NewForConfig(config)
		if err != nil {
			return err
		}
		return Reconcile(ctx, client.Jobs(namespace), data, os.Stdout)
	}
	round, err := strconv.Atoi(args[2])
	if err != nil || round < 0 || args[1] == "" {
		return fmt.Errorf("expected a task ID and a non-negative round")
	}
	id := JobIdentity{TaskID: args[1], Round: round}
	if release {
		client, err := batchclient.NewForConfig(config)
		if err != nil {
			return err
		}
		return ReleaseHold(ctx, client.Jobs(namespace), id, types.UID(args[3]))
	}
	return RunClaim(ctx, config, id, os.Stdout)
}

func RunClaim(ctx context.Context, config *rest.Config, id JobIdentity, out io.Writer) error {
	config = rest.CopyConfig(config)
	config.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return statusTransport{next}
	})
	client, err := batchclient.NewForConfig(config)
	if err != nil {
		return err
	}
	result, err := CreateOrClaim(ctx, client.Jobs(namespace), id)
	if result.Outcome == "" {
		return err
	}
	if writeErr := json.NewEncoder(out).Encode(result); writeErr != nil {
		return writeErr
	}
	if err != nil {
		return err
	}
	if result.Outcome != jobCreated && result.Outcome != jobClaimed {
		return fmt.Errorf("cannot claim %s: %s", result.Name, result.Outcome)
	}
	return nil
}

func gateConfig() (*rest.Config, error) {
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
	return clientcmd.NewDefaultClientConfig(*cfg, &clientcmd.ConfigOverrides{}).ClientConfig()
}
