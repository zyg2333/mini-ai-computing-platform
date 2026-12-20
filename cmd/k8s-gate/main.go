package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/k8s"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	batchclient "k8s.io/client-go/kubernetes/typed/batch/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

const (
	namespace      = "mini-ai-gate"
	managedByValue = "mini-ai-gate"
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
	var id jobmanifest.Identity
	if claim || release {
		round, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil {
			return fmt.Errorf("invalid round: %w", err)
		}
		if id, err = jobmanifest.NewIdentity(args[1], round, managedByValue); err != nil {
			return err
		}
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
		return k8s.WatchResources(ctx, client, namespace, managedByValue, os.Stdout)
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
		return k8s.Reconcile(ctx, client.Jobs(namespace), managedByValue, data, os.Stdout)
	}
	if release {
		client, err := batchclient.NewForConfig(config)
		if err != nil {
			return err
		}
		return k8s.ReleaseHold(ctx, client.Jobs(namespace), id, types.UID(args[3]))
	}
	return RunClaim(ctx, config, id, os.Stdout)
}

func RunClaim(ctx context.Context, config *rest.Config, id jobmanifest.Identity, out io.Writer) error {
	config = rest.CopyConfig(config)
	config.Wrap(k8s.TrackRequestStatus)
	client, err := batchclient.NewForConfig(config)
	if err != nil {
		return err
	}
	result, err := k8s.CreateOrClaim(ctx, client.Jobs(namespace), shortJob(id))
	if writeErr := json.NewEncoder(out).Encode(result); writeErr != nil {
		return writeErr
	}
	if err != nil {
		return err
	}
	if result.Outcome != k8s.JobCreated && result.Outcome != k8s.JobClaimed {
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
