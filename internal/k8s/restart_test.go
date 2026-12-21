package k8s_test

import (
	"bytes"
	"log/slog"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/k8s"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

func TestObserverRecoversResultAfterDowntime(t *testing.T) {
	for _, tc := range []struct {
		condition batchv1.JobConditionType
		want      domain.TaskStatus
		reason    string
	}{
		{batchv1.JobComplete, domain.Completed, ""},
		{batchv1.JobFailed, domain.Failed, "DeadlineExceeded"},
	} {
		t.Run(string(tc.condition), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				path, a, b := beforeDowntime(t)
				// Only the protected Job remains. No Pod or new watch event is needed.
				job := completedJob()
				job.DeletionTimestamp = new(metav1.Now())
				job.Status.Conditions[0].Type = tc.condition
				job.Status.Conditions[0].Reason = tc.reason
				svc, client := dispatchAt(t, path)
				if err := client.Tracker().Add(job); err != nil {
					t.Fatal(err)
				}
				client.PrependReactor("create", "jobs", func(action ktesting.Action) (bool, runtime.Object, error) {
					action.(ktesting.CreateAction).GetObject().(*batchv1.Job).UID = "job-B"
					return false, nil, nil
				})
				// Read through the service at the API boundary, before the fake applies the patch.
				var patches []ktesting.PatchAction
				client.PrependReactor("patch", "jobs", func(action ktesting.Action) (bool, runtime.Object, error) {
					patches = append(patches, action.(ktesting.PatchAction))
					done, errA := svc.GetTask(ctx, a.ID)
					admitted, errB := svc.GetTask(ctx, b.ID)
					if errA != nil || done.Status != tc.want || errB != nil || admitted.Status != domain.Running {
						t.Errorf("patch before commit: A=%+v (%v), B=%+v (%v)", done, errA, admitted, errB)
					}
					return false, nil, nil
				})
				var logs bytes.Buffer
				logger := slog.New(slog.NewTextHandler(&logs, nil))
				o, err := k8s.StartObserver(ctx, client, svc, k8s.ObserverConfig{Namespace: namespace, Logger: logger})
				if err != nil {
					t.Fatal(err)
				}
				defer o.Stop()
				svc.SetTaskEnqueuer(o.Enqueue)
				before := servicetest.ReadSnapshot(t, svc)
				// A failed admission must roll back A's result and keep the protection.
				servicetest.WithWriteFailure(t, path, "INSERT ON task_events WHEN NEW.kind='ADMITTED'", func(marker string) {
					o.RunWorker()
					synctest.Wait()
					if !bytes.Contains(logs.Bytes(), []byte(marker)) {
						t.Fatalf("missing injected admission failure: %s", logs.String())
					}
					requireOnlyListWatch(t, client.Actions())
					if !reflect.DeepEqual(before, servicetest.ReadSnapshot(t, svc)) {
						t.Fatal("partial commit after failed admission")
					}
				})
				servicetest.CheckQuotaInvariants(t, svc)
				time.Sleep(250 * time.Millisecond)
				synctest.Wait()
				o.Stop()

				result, err := svc.TaskDetail(ctx, a.ID)
				if err != nil || result.Task.Status != tc.want || result.Task.FailureReason != tc.reason ||
					result.Task.JobUID != a.JobUID || result.Task.EndedAt == nil || len(result.Events) != 4 ||
					result.Events[2].Kind != domain.JobCreated || result.Events[3].Details.Round != 1 || result.Events[3].Details.GPUs != 2 {
					t.Fatalf("recovered result: %+v, %v", result, err)
				}
				next, err := svc.TaskDetail(ctx, b.ID)
				if err != nil || next.Task.Status != domain.Running || next.Task.AdmittedAt == nil ||
					!next.Task.AdmittedAt.Equal(*result.Task.EndedAt) || len(next.Events) != 3 ||
					next.Events[1].Kind != domain.Admitted || !next.Events[1].OccurredAt.Equal(*result.Task.EndedAt) ||
					next.Events[2].Kind != domain.JobCreated {
					t.Fatalf("B after recovery: %+v, %v", next, err)
				}
				servicetest.CheckQuotaInvariants(t, svc)
				if len(patches) != 1 || patches[0].GetName() != jobName {
					t.Fatalf("expected one patch of A, got %+v", patches)
				}
				requireGuardedPatch(t, patches[0])
			})
		})
	}
}

func beforeDowntime(t *testing.T) (string, domain.Task, domain.Task) {
	t.Helper()
	ctx := t.Context()
	job := managedJob()
	job.Finalizers = []string{"example.com/other", protection}
	old := cachedDispatch(t, slog.Default(), job)
	old.observer.RunWorker()
	synctest.Wait()

	a, err := old.svc.GetTask(ctx, taskID)
	if err != nil || a.Status != domain.Running || a.JobUID != "job-A" {
		t.Fatalf("before downtime: %+v, %v", a, err)
	}
	b, err := old.svc.Submit(ctx, "B", 4)
	if err != nil || b.Status != domain.Queued || b.QueueReason == nil || b.QueueReason.Kind != domain.InsufficientTotal {
		t.Fatalf("expected B to wait for A's quota: %+v, %v", b, err)
	}
	servicetest.CheckQuotaInvariants(t, old.svc)
	old.observer.Stop()
	return old.dbPath, a, b
}
