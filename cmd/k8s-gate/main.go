package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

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
	if len(args) != 1 || args[0] != "watch" {
		return fmt.Errorf("usage: k8s-gate watch")
	}
	client, err := gateClient()
	if err != nil {
		return err
	}
	return WatchResources(ctx, client, os.Stdout)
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
