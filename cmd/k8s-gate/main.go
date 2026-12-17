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
	namespace   = "mini-ai-gate"
	gateContext = "kind-mini-ai-gate"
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
	return watchResources(ctx, client)
}

func gateClient() (*kubernetes.Clientset, error) {
	// Validate and use the same snapshot, without an in-cluster fallback.
	cfg, err := clientcmd.NewDefaultClientConfigLoadingRules().Load()
	if err != nil {
		return nil, err
	}
	current := cfg.Contexts[cfg.CurrentContext]
	if cfg.CurrentContext != gateContext || current == nil || current.Cluster != gateContext {
		return nil, fmt.Errorf("refusing to run: expected context and cluster %q, current context %q", gateContext, cfg.CurrentContext)
	}
	config, err := clientcmd.NewDefaultClientConfig(*cfg, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		return nil, err
	}
	return kubernetes.NewForConfig(config)
}
