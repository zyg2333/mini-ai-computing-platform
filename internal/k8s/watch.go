package k8s

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
)

// WatchResources verifies gate watch continuity. It ignores the initial list
// and fails on relist, so it must not drive the platform's work queue.
func WatchResources(parent context.Context, client kubernetes.Interface, namespace, managedBy string, out io.Writer) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var wg sync.WaitGroup
	// A signal can cancel the parent while a handler is reporting a failure.
	// Keep the first failure independently and join the handlers before returning.
	var firstFailure sync.Once
	var watchErr error
	fail := func(err error) {
		firstFailure.Do(func() {
			watchErr = err
			cancel()
		})
	}

	// Timestamp and write under the same lock across the three streams.
	var mu sync.Mutex
	emit := func(event watch.EventType, obj any) {
		mu.Lock()
		defer mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if err := writeNotification(out, event, obj); err != nil {
			fail(err)
		}
	}
	handler := cache.ResourceEventHandlerDetailedFuncs{
		AddFunc: func(obj any, initial bool) {
			if !initial {
				emit(watch.Added, obj)
			}
		},
		UpdateFunc: func(_, obj any) { emit(watch.Modified, obj) },
		DeleteFunc: func(obj any) { emit(watch.Deleted, obj) },
	}

	core := client.CoreV1().RESTClient()
	nodes, jobs, pods := observedScopes(namespace, managedBy)
	var ready []cache.DoneChecker
	for _, target := range []struct {
		client                        cache.Getter
		resource, namespace, selector string
		object                        runtime.Object
	}{
		{core, "nodes", nodes.namespace, nodes.selector, &corev1.Node{}},
		{client.BatchV1().RESTClient(), "jobs", jobs.namespace, jobs.selector, &batchv1.Job{}},
		{core, "pods", pods.namespace, pods.selector, &corev1.Pod{}},
	} {
		var informer cache.SharedInformer
		lw := cache.NewFilteredListWatchFromClient(target.client, target.resource, target.namespace, func(opts *metav1.ListOptions) {
			opts.LabelSelector = target.selector
			// A fresh LIST or streaming LIST can synthesize callbacks after a
			// watch gap. Only allow reconnecting from the last resourceVersion.
			if informer.HasSynced() && (!opts.Watch || (opts.SendInitialEvents != nil && *opts.SendInitialEvents)) {
				fail(fmt.Errorf("%s watch lost continuity: relist required", target.resource))
			}
		})
		informer = cache.NewSharedInformer(lw, target.object, 0)
		handle, err := informer.AddEventHandler(handler)
		if err != nil {
			fail(err)
			break
		}
		ready = append(ready, handle.HasSyncedChecker())
		wg.Go(func() { informer.RunWithContext(ctx) })
	}

	startup, stop := context.WithTimeout(ctx, 30*time.Second)
	synced := cache.WaitFor(startup, "", ready...)
	stop()
	if !synced && ctx.Err() == nil {
		fail(fmt.Errorf("timed out syncing Node, Job and Pod informers after 30s"))
	}
	if synced && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "watch ready")
		<-ctx.Done()
	}
	wg.Wait()
	return watchErr
}

func writeNotification(out io.Writer, event watch.EventType, obj any) error {
	var kind, fields string
	switch o := obj.(type) {
	case *corev1.Node:
		kind = "Node"
		fields = fmt.Sprintf("capacity=%s allocatable=%s", gpuCount(o.Status.Capacity), gpuCount(o.Status.Allocatable))
	case *batchv1.Job:
		kind = "Job"
		fields = fmt.Sprintf("active=%d succeeded=%d failed=%d", o.Status.Active, o.Status.Succeeded, o.Status.Failed)
	case *corev1.Pod:
		kind = "Pod"
		deletion, scheduled := "-", "-"
		if o.DeletionTimestamp != nil {
			deletion = o.DeletionTimestamp.UTC().Format(time.RFC3339)
		}
		for _, condition := range o.Status.Conditions {
			if condition.Type == corev1.PodScheduled {
				scheduled = string(condition.Status)
				break
			}
		}
		fields = fmt.Sprintf("phase=%s node=%s uid=%s deletionTimestamp=%s scheduled=%s",
			o.Status.Phase, o.Spec.NodeName, o.UID, deletion, scheduled)
	default:
		// A deletion inferred from a missing object has no watch notification.
		return fmt.Errorf("unexpected informer object %T", obj)
	}
	meta := obj.(metav1.Object)
	_, err := fmt.Fprintf(out, "time=%s kind=%s type=%s name=%s resourceVersion=%s %s\n",
		time.Now().UTC().Format(time.RFC3339Nano), kind, event, meta.GetName(), meta.GetResourceVersion(), fields)
	return err
}

func gpuCount(resources corev1.ResourceList) string {
	value, ok := resources[gpuResource]
	if !ok {
		return "-"
	}
	return value.String()
}
