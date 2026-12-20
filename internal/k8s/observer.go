package k8s

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	batchclient "k8s.io/client-go/kubernetes/typed/batch/v1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	batchlisters "k8s.io/client-go/listers/batch/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
)

// TaskSync is what the platform worker needs from the task service.
type TaskSync interface {
	// UpdateCapacity receives the capacity of one complete Node snapshot.
	UpdateCapacity(context.Context, domain.ClusterCapacity) error
	ActiveTaskIDs(context.Context) ([]string, error)
	SyncTask(context.Context, string, domain.TaskObservation) (domain.TaskAction, error)
}

type ObserverConfig struct {
	Namespace  string
	RunSeconds int64
	// SyncTimeout bounds the first sync of all three informers. Defaults to 30s.
	SyncTimeout time.Duration
	Now         func() time.Time
	Logger      *slog.Logger
}

// workItem is a task ID. The zero value asks the worker to recompute capacity.
type workItem struct{ taskID string }

var recomputeCapacity = workItem{}

func (w workItem) String() string {
	if w == recomputeCapacity {
		return "capacity"
	}
	return "task " + w.taskID
}

// Observer runs the platform's Job, Pod and Node informers and the single
// worker of its rate-limited work queue. Event handlers only enqueue work.
type Observer struct {
	sync     TaskSync
	cfg      ObserverConfig
	ctx      context.Context
	cancel   context.CancelFunc
	queue    workqueue.TypedRateLimitingInterface[workItem]
	nodes    cache.SharedIndexInformer
	jobs     batchclient.JobInterface
	pods     coreclient.PodInterface
	jobCache batchlisters.JobNamespaceLister
	podCache corelisters.PodNamespaceLister
	wg       sync.WaitGroup
	stop     sync.Once
}

// StartObserver waits for the first sync of the Job, Pod and Node informers,
// then hands the capacity of the complete Node snapshot to sync before
// returning. The worker does not run until RunWorker.
func StartObserver(ctx context.Context, client kubernetes.Interface, sync TaskSync, cfg ObserverConfig) (*Observer, error) {
	cfg.RunSeconds = cmp.Or(cfg.RunSeconds, jobmanifest.DefaultParameters().RunSeconds)
	cfg.SyncTimeout = cmp.Or(cfg.SyncTimeout, 30*time.Second)
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(ctx)
	o := &Observer{
		sync: sync, cfg: cfg, ctx: ctx, cancel: cancel,
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(workqueue.DefaultTypedControllerRateLimiter[workItem](),
			workqueue.TypedRateLimitingQueueConfig[workItem]{Name: "mini-ai-platform"}),
	}
	nodeScope, jobScope, podScope := observedScopes(cfg.Namespace, jobmanifest.DefaultParameters().ManagedBy)
	o.nodes = cache.NewSharedIndexInformer(
		scopedListWatch(client, client.CoreV1().Nodes(), nodeScope.selector), &corev1.Node{}, 0, cache.Indexers{})
	o.jobs = client.BatchV1().Jobs(jobScope.namespace)
	jobs := cache.NewSharedIndexInformer(
		scopedListWatch(client, o.jobs, jobScope.selector), &batchv1.Job{}, 0, cache.Indexers{})
	o.jobCache = batchlisters.NewJobLister(jobs.GetIndexer()).Jobs(cfg.Namespace)
	o.pods = client.CoreV1().Pods(podScope.namespace)
	pods := cache.NewSharedIndexInformer(
		scopedListWatch(client, o.pods, podScope.selector), &corev1.Pod{}, 0,
		cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	o.podCache = corelisters.NewPodLister(pods.GetIndexer()).Pods(cfg.Namespace)
	for _, informer := range []cache.SharedIndexInformer{jobs, pods} {
		if _, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
			AddFunc:    o.enqueueObject,
			UpdateFunc: func(_, obj any) { o.enqueueObject(obj) },
			DeleteFunc: o.enqueueObject,
		}); err != nil {
			o.Stop()
			return nil, err
		}
	}
	// Node events carry no decision: every change recomputes from the full snapshot.
	enqueue := func(any) { o.queue.Add(recomputeCapacity) }
	if _, err := o.nodes.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    enqueue,
		UpdateFunc: func(_, obj any) { enqueue(obj) },
		DeleteFunc: enqueue,
	}); err != nil {
		o.Stop()
		return nil, err
	}
	for _, informer := range []cache.SharedIndexInformer{o.nodes, jobs, pods} {
		o.wg.Go(func() { informer.RunWithContext(ctx) })
	}

	startup, stop := context.WithTimeout(ctx, cfg.SyncTimeout)
	synced := cache.WaitForCacheSync(startup.Done(), o.nodes.HasSynced, jobs.HasSynced, pods.HasSynced)
	stop()
	if !synced {
		// Report a canceled startup as such, before Stop cancels the context itself.
		err := ctx.Err()
		if err == nil {
			err = fmt.Errorf("Node、Job、Pod 观测未能在 %s 内完成首次同步", cfg.SyncTimeout)
		}
		o.Stop()
		return nil, err
	}
	if err := o.updateCapacity(ctx); err != nil {
		o.Stop()
		return nil, fmt.Errorf("初始化集群容量：%w", err)
	}
	if err := o.enqueueActive(ctx); err != nil {
		o.Stop()
		return nil, fmt.Errorf("启动时读取执行中的任务：%w", err)
	}
	return o, nil
}

func (o *Observer) enqueueActive(ctx context.Context) error {
	ids, err := o.sync.ActiveTaskIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		o.Enqueue(id)
	}
	return nil
}

// RunWorker starts the single worker. Call it once, after StartObserver.
func (o *Observer) RunWorker() {
	o.wg.Go(func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-o.ctx.Done():
				return
			case <-ticker.C:
				if err := o.enqueueActive(o.ctx); err != nil {
					o.cfg.Logger.WarnContext(o.ctx, "failed to scan active tasks", "error", err)
				}
			}
		}
	})
	o.wg.Go(func() {
		for o.processNext() {
		}
	})
}

// Stop cancels in-flight requests and returns once the worker and informers have exited.
func (o *Observer) Stop() {
	o.stop.Do(func() {
		o.cancel()
		o.queue.ShutDown()
		o.wg.Wait()
	})
}

func (o *Observer) processNext() bool {
	item, shutdown := o.queue.Get()
	if shutdown {
		return false
	}
	defer o.queue.Done(item)
	var err error
	if item == recomputeCapacity {
		err = o.updateCapacity(o.ctx)
	} else {
		err = o.syncTask(item.taskID)
	}
	if err != nil && o.ctx.Err() == nil {
		o.cfg.Logger.WarnContext(o.ctx, "work item failed, will retry", "item", item.String(), "error", err)
		o.queue.AddRateLimited(item)
		return true
	}
	o.queue.Forget(item)
	return true
}

func (o *Observer) updateCapacity(ctx context.Context) error {
	return o.sync.UpdateCapacity(ctx, capacityFromNodes(o.nodes.GetStore().List(), o.cfg.Now().UTC()))
}

func capacityFromNodes(objects []any, at time.Time) domain.ClusterCapacity {
	nodes := make([]domain.ObservedNode, 0, len(objects))
	for _, object := range objects {
		node, ok := object.(*corev1.Node)
		// The selector already filters on the label. Check it again so that an
		// object a watch failed to remove is neither listed nor counted.
		if !ok || node.Labels[GPUNodeLabel] != "true" {
			continue
		}
		observed := domain.ObservedNode{Name: node.Name, Ready: nodeReady(node), AllocatableGPUs: allocatableGPUs(node)}
		observed.Eligible = observed.Ready && observed.AllocatableGPUs > 0
		nodes = append(nodes, observed)
	}
	slices.SortFunc(nodes, func(a, b domain.ObservedNode) int { return cmp.Compare(a.Name, b.Name) })
	return domain.ClusterCapacity{Nodes: nodes, ObservedAt: at}
}

func nodeReady(node *corev1.Node) bool {
	for _, condition := range node.Status.Conditions {
		if condition.Type == corev1.NodeReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

func allocatableGPUs(node *corev1.Node) int {
	quantity, ok := node.Status.Allocatable[gpuResource]
	if !ok {
		return 0
	}
	return int(min(max(quantity.Value(), 0), math.MaxInt32))
}

type listWatcher[L runtime.Object] interface {
	List(context.Context, metav1.ListOptions) (L, error)
	Watch(context.Context, metav1.ListOptions) (watch.Interface, error)
}

// scopedListWatch lets client-go relist and resume after a broken watch,
// including 410 Expired. Unlike the gate, the platform keeps watching. Each
// list is bounded by requestTimeout so that a stalled relist fails and is
// retried; watches stay open until the informer stops.
func scopedListWatch[L runtime.Object](client any, resources listWatcher[L], selector string) cache.ListerWatcher {
	return cache.ToListWatcherWithWatchListSemantics(&cache.ListWatch{
		ListWithContextFunc: func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) {
			opts.LabelSelector = selector
			ctx, cancel := context.WithTimeout(ctx, requestTimeout)
			defer cancel()
			return resources.List(ctx, opts)
		},
		WatchFuncWithContext: func(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
			opts.LabelSelector = selector
			return resources.Watch(ctx, opts)
		},
	}, client)
}

func (o *Observer) enqueueObject(obj any) {
	if tombstone, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = tombstone.Obj
	}
	// Route a same-name Job to the original task even if its task label
	// changed. The worker checks the labels against the expected identity.
	if job, ok := obj.(*batchv1.Job); ok {
		if id := jobmanifest.TaskIDFromJobName(job.Name, dispatchRound); id != "" {
			o.Enqueue(id)
			return
		}
	}
	if meta, ok := obj.(metav1.Object); ok {
		o.Enqueue(meta.GetLabels()[taskIDLabel])
	}
}
