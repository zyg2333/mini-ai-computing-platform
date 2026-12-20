package k8s

import (
	"context"
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// requestTimeout bounds each platform request. Informer watches are long-lived
// and are bounded by their context instead of a client-wide timeout.
const requestTimeout = 10 * time.Second

// NewClient uses the standard kubeconfig loading rules with an explicit
// context. It never falls back to in-cluster configuration.
func NewClient(kubeContext string) (kubernetes.Interface, error) {
	if kubeContext == "" {
		return nil, errors.New("--kube-context 在 Kubernetes 模式下必须指定")
	}
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	cfg, err := rules.Load()
	if err != nil {
		return nil, fmt.Errorf("加载 kubeconfig：%w", err)
	}
	if cfg.Contexts[kubeContext] == nil {
		return nil, fmt.Errorf("kubeconfig 中没有上下文 %q", kubeContext)
	}
	rest, err := clientcmd.NewNonInteractiveClientConfig(*cfg, kubeContext, &clientcmd.ConfigOverrides{}, rules).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("读取上下文 %q：%w", kubeContext, err)
	}
	return kubernetes.NewForConfig(rest)
}

// CheckNamespace rejects a missing namespace before any informer starts.
func CheckNamespace(ctx context.Context, client kubernetes.Interface, namespace string) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	_, err := client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return fmt.Errorf("命名空间 %q 不存在", namespace)
	}
	if err != nil {
		return fmt.Errorf("检查命名空间 %q：%w", namespace, err)
	}
	return nil
}
