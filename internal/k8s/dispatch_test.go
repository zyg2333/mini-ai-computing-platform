package k8s_test

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/k8s"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

const (
	namespace = "dispatch-test"
	taskID    = "00000000-0000-4000-8000-000000000001"
	jobName   = "mini-ai-t" + taskID + "-r1"
)

func dispatchFixture(t *testing.T, opts ...service.Option) (*service.Service, *fake.Clientset, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dispatch.db")
	svc, client := dispatchAt(t, path, opts...)
	return svc, client, path
}

func dispatchAt(t *testing.T, path string, opts ...service.Option) (*service.Service, *fake.Clientset) {
	t.Helper()
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := service.New(db, append(opts, servicetest.WithTaskIDs())...)
	if _, err := svc.Resume(t.Context(), domain.ModeK8s, nil); err != nil {
		t.Fatal(err)
	}
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "gpu", Labels: map[string]string{"mini-ai-platform.io/gpu-node": "true"}},
		Status: corev1.NodeStatus{
			Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			Allocatable: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("4")},
		},
	}
	return svc, fake.NewSimpleClientset(node)
}

func managedJob() *batchv1.Job {
	return &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Name: jobName, Namespace: namespace, UID: "job-A",
		Labels: map[string]string{
			"mini-ai-platform.io/managed-by": "mini-ai-platform",
			"mini-ai-platform.io/task-id":    taskID,
			"mini-ai-platform.io/round":      "1",
		},
	}}
}

func observe(t *testing.T, svc *service.Service, client *fake.Clientset) *k8s.Observer {
	t.Helper()
	o, err := k8s.StartObserver(t.Context(), client, svc, k8s.ObserverConfig{Namespace: namespace, RunSeconds: 17})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(o.Stop)
	svc.SetTaskEnqueuer(o.Enqueue)
	return o
}

func awaitTask(t *testing.T, svc *service.Service, done func(domain.Task) bool) service.TaskDetail {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		detail, err := svc.TaskDetail(t.Context(), taskID)
		if err != nil {
			t.Fatal(err)
		}
		if done(detail.Task) {
			return detail
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %+v", detail)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestObserverDispatchesManagedJobAndReportsContainerStart(t *testing.T) {
	svc, client, _ := dispatchFixture(t)
	client.PrependReactor("create", "jobs", func(a ktesting.Action) (bool, runtime.Object, error) {
		a.(ktesting.CreateAction).GetObject().(*batchv1.Job).UID = "job-A"
		return false, nil, nil
	})
	o := observe(t, svc, client)
	o.RunWorker()
	ctx := t.Context()
	if err := svc.Start(ctx, domain.ModeK8s, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Submit(ctx, "demo", 2); err != nil {
		t.Fatal(err)
	}
	awaitTask(t, svc, func(task domain.Task) bool { return task.JobUID == "job-A" })
	job, err := client.BatchV1().Jobs(namespace).Get(ctx, jobName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	container := job.Spec.Template.Spec.Containers[0]
	gpu := container.Resources.Requests["nvidia.com/gpu"]
	if job.Labels["mini-ai-platform.io/managed-by"] != "mini-ai-platform" ||
		job.Labels["mini-ai-platform.io/task-id"] != taskID || job.Labels["mini-ai-platform.io/round"] != "1" ||
		!slices.Contains(job.Finalizers, "mini-ai-platform.io/result-sync") || gpu.Value() != 2 ||
		!slices.Equal(container.Command, []string{"sleep", "17"}) {
		t.Fatalf("managed Job: %+v", job)
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "short", Namespace: namespace, Labels: job.Spec.Template.Labels,
			OwnerReferences: []metav1.OwnerReference{{Kind: "Job", Name: jobName, UID: job.UID, Controller: new(true)}}},
		Status: corev1.PodStatus{Phase: corev1.PodPending},
	}
	pods := client.CoreV1().Pods(namespace)
	if _, err := pods.Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	awaitTask(t, svc, func(task domain.Task) bool { return task.PodPhase == "Pending" })
	pod.Spec.NodeName = "gpu"
	pod.Status.Phase = corev1.PodSucceeded
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{Name: "sidecar", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}}},
		{Name: "task", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{StartedAt: metav1.Unix(1760000000, 0)}}},
	}
	if _, err := pods.Update(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	detail := awaitTask(t, svc, func(task domain.Task) bool { return task.PodPhase == "Succeeded" })
	if detail.Task.Status != domain.Running || len(detail.Events) != 4 || detail.Events[3].Kind != domain.PodStarted ||
		detail.Events[3].Details.NodeName != "gpu" || detail.Events[3].OccurredAt.Unix() != 1760000000 {
		t.Fatalf("short task: %+v", detail)
	}
}

func TestObserverClaimsOnlyMatchingLiveJobsAfterCreateError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout bool
		mutate  func(*batchv1.Job)
	}{
		{"already exists", false, nil},
		{"other manager", false, func(j *batchv1.Job) { j.Labels["mini-ai-platform.io/managed-by"] = "other" }},
		{"deleting", false, func(j *batchv1.Job) { j.DeletionTimestamp = new(metav1.Now()) }},
		{"timeout", true, nil},
		{"timeout with other task", true, func(j *batchv1.Job) { delete(j.Labels, "mini-ai-platform.io/task-id") }},
		{"other round", false, func(j *batchv1.Job) { j.Labels["mini-ai-platform.io/round"] = "2" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, client, _ := dispatchFixture(t)
			o := observe(t, svc, client)
			ctx := t.Context()
			if err := svc.Start(ctx, domain.ModeK8s, nil); err != nil {
				t.Fatal(err)
			}
			// Simulate an object visible on the API server before its watch event.
			var existing *batchv1.Job
			client.PrependReactor("create", "jobs", func(a ktesting.Action) (bool, runtime.Object, error) {
				existing = a.(ktesting.CreateAction).GetObject().(*batchv1.Job).DeepCopy()
				existing.UID = "existing"
				if tc.mutate != nil {
					tc.mutate(existing)
				}
				if tc.timeout {
					return true, nil, context.DeadlineExceeded
				}
				return true, nil, apierrors.NewAlreadyExists(batchv1.Resource("jobs"), jobName)
			})
			reads := make(chan struct{}, 10)
			client.PrependReactor("get", "jobs", func(a ktesting.Action) (bool, runtime.Object, error) {
				if a.(ktesting.GetAction).GetName() != jobName {
					t.Error("wrong Job name")
				}
				select {
				case reads <- struct{}{}:
				default:
				}
				return true, existing.DeepCopy(), nil
			})
			o.RunWorker()
			if _, err := svc.Submit(ctx, "demo", 2); err != nil {
				t.Fatal(err)
			}
			wantReads := 1
			if tc.mutate != nil {
				wantReads = 2
			} // unsafe claims must be retried
			for range wantReads {
				select {
				case <-reads:
				case <-time.After(time.Second):
					t.Fatal("missing direct read after create error")
				}
			}
			if tc.mutate == nil {
				awaitTask(t, svc, func(task domain.Task) bool { return task.JobUID == "existing" })
			}
			o.Stop()
			detail, err := svc.TaskDetail(ctx, taskID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.mutate != nil && (detail.Task.JobUID != "" || len(detail.Events) != 2) ||
				tc.mutate == nil && (len(detail.Events) != 3 || detail.Events[2].Kind != domain.JobCreated) {
				t.Fatalf("claim: %+v", detail)
			}
			creates := 0
			for _, a := range client.Actions() {
				if a.GetResource().Resource != "jobs" {
					continue
				}
				switch a.GetVerb() {
				case "create":
					creates++
				case "get", "watch", "list":
				default:
					t.Fatalf("unexpected %s on existing Job", a.GetVerb())
				}
			}
			if tc.mutate == nil && creates != 1 {
				t.Fatalf("created %d times", creates)
			}
		})
	}
}

type cachedDispatchFixture struct {
	svc      *service.Service
	client   *fake.Clientset
	observer *k8s.Observer
	dbPath   string
}

// Start with the informer cache populated, before the worker processes any item.
func cachedDispatch(t *testing.T, logger *slog.Logger, objects ...runtime.Object) cachedDispatchFixture {
	t.Helper()
	svc, client, path := dispatchFixture(t, service.WithLogger(logger))
	for _, obj := range objects {
		if err := client.Tracker().Add(obj); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	o, err := k8s.StartObserver(ctx, client, svc, k8s.ObserverConfig{Namespace: namespace, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(o.Stop)
	if err := svc.Start(ctx, domain.ModeK8s, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Submit(ctx, "demo", 2); err != nil {
		t.Fatal(err)
	}
	return cachedDispatchFixture{svc: svc, client: client, observer: o, dbPath: path}
}

func requireOnlyListWatch(t *testing.T, actions []ktesting.Action) {
	t.Helper()
	for _, action := range actions {
		if action.GetVerb() != "list" && action.GetVerb() != "watch" {
			t.Fatalf("unexpected cluster request: %v", action)
		}
	}
}

func TestObserverRetriesCachedIdentityConflictOnlyBeforeClaim(t *testing.T) {
	for _, uid := range []string{"job-A", ""} {
		t.Run("recordedUID="+uid, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logs bytes.Buffer
				logger := slog.New(slog.NewTextHandler(&logs, nil))
				job := managedJob()
				job.Labels["mini-ai-platform.io/round"] = "2"
				f := cachedDispatch(t, logger, job)
				if uid != "" {
					claim := domain.TaskObservation{Job: &domain.ObservedJob{Round: 1, UID: uid}}
					if _, err := f.svc.SyncTask(t.Context(), taskID, claim); err != nil {
						t.Fatal(err)
					}
				}
				synctest.Wait()
				f.observer.RunWorker()
				time.Sleep(250 * time.Millisecond)
				synctest.Wait()
				f.observer.Stop()

				warnings := bytes.Count(logs.Bytes(), []byte("level=WARN"))
				if !bytes.Contains(logs.Bytes(), []byte(taskID)) || (uid != "" && warnings != 1) || (uid == "" && warnings < 2) {
					t.Fatalf("unexpected warnings for recorded UID %q: %s", uid, logs.String())
				}
				if task, err := f.svc.GetTask(t.Context(), taskID); err != nil || task.JobUID != uid {
					t.Fatalf("unexpected claim: %+v, %v", task, err)
				}
				requireOnlyListWatch(t, f.client.Actions())
			})
		})
	}
}

func pendingPod(job *batchv1.Job) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "pod-aaa", Namespace: namespace, Labels: job.Labels, CreationTimestamp: metav1.Unix(1760000000, 0),
			OwnerReferences: []metav1.OwnerReference{{Kind: "Job", Name: jobName, UID: job.UID, Controller: new(true)}},
		},
		Spec:   corev1.PodSpec{NodeName: "old-node"},
		Status: corev1.PodStatus{Phase: corev1.PodPending},
	}
}

func TestObserverPrefersActivePodWhenCreationTimesTie(t *testing.T) {
	job := managedJob()
	old := pendingPod(job)
	replacement := old.DeepCopy()
	replacement.Name = "pod-zzz"
	replacement.Spec.NodeName = "new-node"
	replacement.Status.Phase = corev1.PodRunning
	replacement.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name: "task", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Unix(1760000002, 0)}},
	}}

	for _, state := range []string{"deleting", "failed"} {
		t.Run(state, func(t *testing.T) {
			predecessor := old.DeepCopy()
			if state == "deleting" {
				predecessor.DeletionTimestamp = new(metav1.Unix(1760000001, 0))
			} else {
				predecessor.Status.Phase = corev1.PodFailed
			}
			f := cachedDispatch(t, slog.Default(), job, predecessor, replacement)
			f.observer.RunWorker()
			detail := awaitTask(t, f.svc, func(task domain.Task) bool { return task.PodPhase != "" })
			if detail.Task.PodPhase != "Running" || detail.Task.PodNode != "new-node" ||
				len(detail.Events) != 4 || detail.Events[3].Kind != domain.PodStarted || detail.Events[3].Details.NodeName != "new-node" {
				t.Fatalf("snapshot=%s on %s, events=%+v", detail.Task.PodPhase, detail.Task.PodNode, detail.Events)
			}
		})
	}
}

func TestObserverKeepsLateSuccessfulReplacementPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		job := completedJob()
		old := pendingPod(job)
		replacement := old.DeepCopy()
		old.DeletionTimestamp = new(metav1.Unix(1760000001, 0))
		f := cachedDispatch(t, slog.Default(), job, old)
		f.observer.RunWorker()
		synctest.Wait()
		if task, err := f.svc.GetTask(ctx, taskID); err != nil || task.Status != domain.Completed || task.PodPhase != "Pending" {
			t.Fatalf("before replacement: %+v, %v", task, err)
		}

		replacement.Name = "pod-zzz"
		replacement.Spec.NodeName = "new-node"
		replacement.Status.Phase = corev1.PodSucceeded
		replacement.Status.ContainerStatuses = []corev1.ContainerStatus{{
			Name: "task", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{StartedAt: metav1.Unix(1760000002, 0)}},
		}}
		pods := f.client.CoreV1().Pods(namespace)
		if _, err := pods.Create(ctx, replacement, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		detail, err := f.svc.TaskDetail(ctx, taskID)
		if err != nil {
			t.Fatal(err)
		}
		if detail.Task.Status != domain.Completed || len(detail.Events) != 5 || detail.Events[3].Kind != domain.TaskCompleted ||
			detail.Events[4].Kind != domain.PodStarted || detail.Events[4].Details.NodeName != "new-node" {
			t.Fatalf("late start: %+v", detail)
		}
		servicetest.CheckQuotaInvariants(t, f.svc)
		if detail.Task.PodPhase != "Succeeded" || detail.Task.PodNode != "new-node" {
			t.Fatalf("snapshot=%s on %s, POD_STARTED on %s", detail.Task.PodPhase, detail.Task.PodNode, detail.Events[4].Details.NodeName)
		}

		if err := pods.Delete(ctx, replacement.Name, metav1.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if task, err := f.svc.GetTask(ctx, taskID); err != nil || task.PodPhase != "Succeeded" || task.PodNode != "new-node" {
			t.Fatalf("after deleting successful Pod: %+v, %v", task, err)
		}
	})
}

// Acceptance example 20. The API server has the Job but the SQLite transaction
// that was meant to record it failed. Startup now sees it in the informer.
func TestObserverRecoversClaimFromCacheWithoutAnotherCreate(t *testing.T) {
	svc, client, path := dispatchFixture(t)
	ctx := t.Context()
	o := observe(t, svc, client)
	if err := svc.Start(ctx, domain.ModeK8s, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Submit(ctx, "demo", 2); err != nil {
		t.Fatal(err)
	}
	o.Stop()
	job := managedJob()
	job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
	if _, err := client.BatchV1().Jobs(namespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	servicetest.InjectWriteFailure(t, path, "INSERT ON task_events WHEN NEW.kind='JOB_CREATED'", func() error {
		_, err := svc.SyncTask(ctx, taskID, domain.TaskObservation{Job: &domain.ObservedJob{Round: 1, UID: "job-A"}})
		return err
	})
	if task, err := svc.GetTask(ctx, taskID); err != nil || task.JobUID != "" {
		t.Fatalf("claim persisted after rollback: %+v %v", task, err)
	}
	client.ClearActions()
	resumed := observe(t, svc, client)
	resumed.RunWorker()
	detail := awaitTask(t, svc, func(task domain.Task) bool { return task.JobUID == "job-A" })
	resumed.Stop()
	if detail.Task.Status != domain.Completed || detail.Task.EndedAt == nil ||
		len(detail.Events) != 4 || detail.Events[2].Kind != domain.JobCreated || detail.Events[2].Details.JobUID != "job-A" ||
		detail.Events[3].Kind != domain.TaskCompleted || detail.Events[3].Details.Round != 1 || detail.Events[3].Details.GPUs != 2 {
		t.Fatalf("recovered claim and result: %+v", detail)
	}
	servicetest.CheckQuotaInvariants(t, svc)
	for _, action := range client.Actions() {
		if action.GetVerb() == "create" || action.GetVerb() == "get" {
			t.Fatalf("unnecessary cluster request: %v", action)
		}
	}
}
