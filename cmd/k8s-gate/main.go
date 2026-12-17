package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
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
	claim := len(args) == 3 && args[0] == "claim"
	release := len(args) == 4 && args[0] == "release-hold"
	if !watch && !claim && !release {
		return fmt.Errorf("usage: k8s-gate watch | claim TASK_ID ROUND | release-hold TASK_ID ROUND UID")
	}
	config, err := gateConfig()
	if err != nil {
		return err
	}
	var postCode atomic.Int32
	if claim {
		config.Wrap(func(next http.RoundTripper) http.RoundTripper {
			return createTransport{next, &postCode}
		})
	}
	client, err := kubernetes.NewForConfig(config)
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
	if err == nil {
		result.StatusCode = postCode.Load()
	}
	if writeErr := json.NewEncoder(os.Stdout).Encode(result); writeErr != nil {
		return writeErr
	}
	if err != nil {
		return err
	}
	if result.Outcome != created && result.Outcome != claimed {
		return fmt.Errorf("cannot claim %s: %s", result.Name, result.Outcome)
	}
	return nil
}

// The typed client returns a Job without the HTTP status. Record the actual
// POST response for this claim, independently of a subsequent GET.
type createTransport struct {
	http.RoundTripper
	code *atomic.Int32
}

func (t createTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.RoundTripper.RoundTrip(req)
	if req.Method == http.MethodPost && resp != nil {
		t.code.Store(int32(resp.StatusCode))
	}
	return resp, err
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
