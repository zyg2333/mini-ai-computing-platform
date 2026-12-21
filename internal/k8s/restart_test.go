package k8s_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi/httpapitest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/k8s"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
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
				assignCreatedJobUID(client, "job-B")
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

// A timer can start another worker iteration without a channel send from
// the test. Synchronize reads with those future writes as well.
type restartLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *restartLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *restartLog) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	logs := l.buf.String()
	l.buf.Reset()
	return logs
}

// Leave the observer synchronized but the worker stopped so each test can
// control the first request and distinguish startup from the minute scan.
func restartDispatch(t *testing.T, path string, logs io.Writer, objects ...runtime.Object) cachedDispatchFixture {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(logs, nil))
	svc, client := dispatchAt(t, path, service.WithLogger(logger))
	for _, obj := range objects {
		if err := client.Tracker().Add(obj); err != nil {
			t.Fatal(err)
		}
	}
	o, err := k8s.StartObserver(t.Context(), client, svc, k8s.ObserverConfig{Namespace: namespace, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(o.Stop)
	svc.SetTaskEnqueuer(o.Enqueue)
	synctest.Wait()
	return cachedDispatchFixture{svc: svc, client: client, observer: o, dbPath: path}
}

func requireRestartTask(t *testing.T, svc *service.Service, status domain.TaskStatus, uid string) {
	t.Helper()
	detail, err := svc.TaskDetail(t.Context(), taskID)
	if err != nil || detail.Task.Status != status || detail.Task.JobUID != uid || detail.Task.RequestedGPUs != 2 {
		t.Fatalf("want %s with UID %q and 2 GPUs, got %+v, %v", status, uid, detail, err)
	}
	created := 0
	for _, event := range detail.Events {
		if event.Kind == domain.JobCreated {
			created++
			if event.Details.JobUID != uid {
				t.Fatalf("unexpected Job identity: %+v", event)
			}
		}
	}
	if uid == "" && created != 0 || uid != "" && created != 1 {
		t.Fatalf("UID %q with %d creation events: %+v", uid, created, detail.Events)
	}
	servicetest.CheckQuotaInvariants(t, svc)
}

func interruptedBeforeUID(t *testing.T) string {
	t.Helper()
	old := cachedDispatch(t, slog.Default())
	old.observer.Stop()
	requireRestartTask(t, old.svc, domain.Running, "")
	return old.dbPath
}

func assignCreatedJobUID(client *fake.Clientset, uid types.UID) {
	client.PrependReactor("create", "jobs", func(a ktesting.Action) (bool, runtime.Object, error) {
		a.(ktesting.CreateAction).GetObject().(*batchv1.Job).UID = uid
		return false, nil, nil
	})
}

func requireProtectionRemoved(t *testing.T, f cachedDispatchFixture) {
	t.Helper()
	job, err := f.client.BatchV1().Jobs(namespace).Get(t.Context(), jobName, metav1.GetOptions{})
	if err != nil || job.UID != "job-A" || !slices.Equal(job.Finalizers, []string{"example.com/other"}) {
		t.Fatalf("expected original Job with only the unrelated finalizer: %+v, %v", job, err)
	}
}

func requireJobWrites(t *testing.T, actions []ktesting.Action, want ...string) {
	t.Helper()
	var got []string
	for _, action := range actions {
		switch action.GetVerb() {
		case "get", "list", "watch":
			continue
		case "patch":
			patch := action.(ktesting.PatchAction)
			if patch.GetName() != jobName {
				t.Fatalf("patched unexpected Job: %v", patch)
			}
			requireGuardedPatch(t, patch)
		}
		if action.GetResource().Resource != "jobs" || action.GetNamespace() != namespace {
			t.Fatalf("unexpected cluster write: %v", action)
		}
		got = append(got, action.GetVerb())
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Job writes: got %v, want %v", got, want)
	}
}

func TestObserverRestartBeforeCreate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := restartDispatch(t, interruptedBeforeUID(t), io.Discard)
		assignCreatedJobUID(f.client, "job-new")
		f.observer.RunWorker()
		synctest.Wait()
		requireRestartTask(t, f.svc, domain.Running, "job-new")
		requireJobWrites(t, f.client.Actions(), "create")
	})
}

func TestObserverRestartClaimsExistingJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		job := managedJob()
		job.Finalizers = []string{protection}
		f := restartDispatch(t, interruptedBeforeUID(t), io.Discard, job)
		f.observer.RunWorker()
		synctest.Wait()
		requireRestartTask(t, f.svc, domain.Running, "job-A")
		requireJobWrites(t, f.client.Actions())
	})
}

func TestObserverRestartAfterResultCommit(t *testing.T) {
	for _, deleting := range []bool{false, true} {
		name := "waiting for TTL"
		if deleting {
			name = "deleting"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				old := cachedDispatch(t, slog.Default())
				// Interrupt between the service commit and the worker's PATCH.
				result := &domain.ObservedJob{Round: 1, UID: "job-A", Result: domain.Completed, Protected: true}
				if _, err := old.svc.SyncTask(t.Context(), taskID, domain.TaskObservation{Job: result}); err != nil {
					t.Fatal(err)
				}
				old.observer.Stop()
				requireRestartTask(t, old.svc, domain.Completed, "job-A")
				before := servicetest.ReadSnapshot(t, old.svc)

				job := completedJob()
				if deleting {
					job.DeletionTimestamp = new(metav1.Now())
				}
				f := restartDispatch(t, old.dbPath, io.Discard, job)
				f.observer.RunWorker()
				synctest.Wait()
				requireJobWrites(t, f.client.Actions(), "patch")
				requireProtectionRemoved(t, f)
				requireRestartTask(t, f.svc, domain.Completed, "job-A")
				if got := servicetest.ReadSnapshot(t, f.svc); !reflect.DeepEqual(got, before) {
					t.Fatalf("cleanup changed tasks or events: %+v", got)
				}
			})
		})
	}
}

func TestObserverRestartRepeatedCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path, a, b := beforeDowntime(t)
		var logs restartLog
		f := restartDispatch(t, path, &logs, completedJob())
		assignCreatedJobUID(f.client, "job-B")
		f.observer.RunWorker()
		synctest.Wait()
		requireRestartTask(t, f.svc, domain.Completed, a.JobUID)
		next, err := f.svc.TaskDetail(t.Context(), b.ID)
		if err != nil || next.Task.Status != domain.Running || next.Task.JobUID != "job-B" ||
			len(next.Events) != 3 || next.Events[0].Kind != domain.Submitted ||
			next.Events[1].Kind != domain.Admitted || next.Events[2].Kind != domain.JobCreated {
			t.Fatalf("expected one admission of B: %+v, %v", next, err)
		}
		requireJobWrites(t, f.client.Actions(), "patch", "create")
		requireProtectionRemoved(t, f)
		stable := servicetest.ReadSnapshot(t, f.svc)
		// Equal snapshots alone would miss a redundant same-value UPDATE.
		triggers := []string{
			"INSERT ON tasks WHEN NEW.id='" + a.ID + "'",
			"UPDATE ON tasks WHEN OLD.id='" + a.ID + "' OR NEW.id='" + a.ID + "'",
			"DELETE ON tasks WHEN OLD.id='" + a.ID + "'",
			"INSERT ON task_events", "UPDATE ON task_events", "DELETE ON task_events",
		}
		servicetest.WithWriteFailures(t, path, triggers, func(marker string) {
			logs.take() // Discard startup logs before the manual repeats.
			for round := 1; round <= 3; round++ {
				f.observer.Enqueue(a.ID)
				synctest.Wait()
				// Wait can return while a failed item is waiting for backoff.
				for line := range strings.Lines(logs.take()) {
					if strings.Contains(line, marker) {
						t.Fatalf("write on repeat %d: %s", round, line)
					}
					if strings.Contains(line, "work item failed") && strings.Contains(line, "task "+a.ID) {
						t.Fatalf("retry on repeat %d: %s", round, line)
					}
				}
				if got := servicetest.ReadSnapshot(t, f.svc); !reflect.DeepEqual(got, stable) {
					t.Fatalf("repeat %d changed state: %+v", round, got)
				}
				requireJobWrites(t, f.client.Actions(), "patch", "create")
				servicetest.CheckQuotaInvariants(t, f.svc)
			}
		})
	})
}

func interruptedWithUID(t *testing.T, status domain.TaskStatus) string {
	t.Helper()
	old := cachedDispatch(t, slog.Default(), managedJob())
	old.observer.RunWorker()
	synctest.Wait()
	requireRestartTask(t, old.svc, domain.Running, "job-A")
	// cachedDispatch has no post-commit enqueuer. Stop before cleanup runs.
	if status == domain.Canceling {
		if _, err := old.svc.Cancel(t.Context(), taskID); err != nil {
			t.Fatal(err)
		}
	}
	old.observer.Stop()
	requireRestartTask(t, old.svc, status, "job-A")
	return old.dbPath
}

// The fake API server deletes immediately even when finalizers are present.
// Acknowledge DELETE but leave removal to the test, after checking the PATCH.
func retainJobOnDelete(f cachedDispatchFixture) {
	f.client.PrependReactor("delete", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, nil
	})
}

func removeTrackedJob(t *testing.T, f cachedDispatchFixture) {
	t.Helper()
	if err := f.client.Tracker().Delete(batchv1.SchemeGroupVersion.WithResource("jobs"), namespace, jobName); err != nil {
		t.Fatal(err)
	}
}

// Only count task-scoped lists after the last object disappears. The
// informers' initial lists are manager-wide and cannot authorize release.
func requireCancellationAfterEmptyLists(t *testing.T, f cachedDispatchFixture, uid string, step func()) {
	t.Helper()
	listed := map[string]bool{}
	f.client.PrependReactor("list", "*", func(a ktesting.Action) (bool, runtime.Object, error) {
		scope := a.(ktesting.ListAction).GetListRestrictions().Labels.String()
		if a.GetNamespace() == namespace && scope == "mini-ai-platform.io/managed-by=mini-ai-platform,mini-ai-platform.io/task-id="+taskID {
			task, err := f.svc.GetTask(t.Context(), taskID)
			if err != nil || task.Status != domain.Canceling {
				t.Errorf("expected cancellation pending during %s list: %+v, %v", a.GetResource(), task, err)
			}
			listed[a.GetResource().Resource] = true
		}
		return false, nil, nil
	})
	step()
	synctest.Wait()
	if !listed["jobs"] || !listed["pods"] {
		t.Fatalf("missing direct list before cancellation: %v", listed)
	}
	requireRestartTask(t, f.svc, domain.Canceled, uid)
	for _, a := range f.client.Actions() {
		if a.GetVerb() == "create" {
			t.Fatalf("unexpected creation: %v", a)
		}
	}
}

func TestObserverRestartDuringCancellation(t *testing.T) {
	t.Run("completed Job and Pod remain", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			job := completedJob()
			pod := pendingPod(job)
			pod.Status.Phase = corev1.PodSucceeded
			f := restartDispatch(t, interruptedWithUID(t, domain.Canceling), io.Discard, job, pod)
			retainJobOnDelete(f)
			f.observer.RunWorker()
			synctest.Wait()
			requireForegroundCleanup(t, f.client.Actions())
			requireProtectionRemoved(t, f)
			requireRestartTask(t, f.svc, domain.Canceling, "job-A")

			removeTrackedJob(t, f)
			synctest.Wait()
			requireRestartTask(t, f.svc, domain.Canceling, "job-A")
			requireCancellationAfterEmptyLists(t, f, "job-A", func() {
				if err := f.client.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("pods"), namespace, pod.Name); err != nil {
					t.Fatal(err)
				}
			})
		})
	})
	t.Run("cluster already empty", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := restartDispatch(t, interruptedWithUID(t, domain.Canceling), io.Discard)
			requireCancellationAfterEmptyLists(t, f, "job-A", f.observer.RunWorker)
			requireJobWrites(t, f.client.Actions())
		})
	})
}

func cancelViaHTTP(t *testing.T, svc *service.Service) {
	t.Helper()
	h := httpapi.NewHandler(nil, svc, httpapi.Options{Mode: domain.ModeK8s, Logger: slog.Default()})
	req := httptest.NewRequest("POST", "/api/tasks/"+taskID+"/cancel", nil)
	var response struct {
		Changed bool
		Task    struct{ Status string }
	}
	status := httpapitest.ServeContractJSON(t, h, req, &response)
	if status != 202 || !response.Changed || response.Task.Status != "CANCELING" {
		t.Fatalf("cancel: %d %+v", status, response)
	}
}

func TestObserverRestartAfterExternalDeletion(t *testing.T) {
	for _, state := range []string{"absent", "deleting"} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var objects []runtime.Object
				if state == "deleting" {
					job := managedJob()
					job.DeletionTimestamp = new(metav1.Now())
					job.Finalizers = []string{"example.com/other", protection}
					objects = append(objects, job)
				}
				var logs restartLog
				f := restartDispatch(t, interruptedWithUID(t, domain.Running), &logs, objects...)
				retainJobOnDelete(f)
				f.observer.RunWorker()
				synctest.Wait()
				requireRestartTask(t, f.svc, domain.Running, "job-A")
				logs.take()
				time.Sleep(time.Minute)
				synctest.Wait()
				if scan := logs.take(); state == "absent" && !strings.Contains(scan, "recorded Job absent from cache") {
					t.Fatalf("no missing Job warning on periodic scan: %s", scan)
				}
				requireRestartTask(t, f.svc, domain.Running, "job-A")
				requireJobWrites(t, f.client.Actions())

				if state == "absent" {
					requireCancellationAfterEmptyLists(t, f, "job-A", func() { cancelViaHTTP(t, f.svc) })
					requireJobWrites(t, f.client.Actions())
					return
				}
				cancelViaHTTP(t, f.svc)
				synctest.Wait()
				requireForegroundCleanup(t, f.client.Actions())
				requireProtectionRemoved(t, f)
				requireRestartTask(t, f.svc, domain.Canceling, "job-A")
				requireCancellationAfterEmptyLists(t, f, "job-A", func() { removeTrackedJob(t, f) })
			})
		})
	}
}

func requireRefusedClaim(t *testing.T, f cachedDispatchFixture, logs *restartLog, status domain.TaskStatus) {
	t.Helper()
	if messages := logs.take(); !strings.Contains(messages, "cannot claim terminating Job job-A for task "+taskID) {
		t.Fatalf("missing refusal while %s: %s", status, messages)
	}
	requireJobWrites(t, f.client.Actions())
	requireRestartTask(t, f.svc, status, "")
	job, err := f.client.BatchV1().Jobs(namespace).Get(t.Context(), jobName, metav1.GetOptions{})
	if err != nil || job.UID != "job-A" || job.DeletionTimestamp == nil || !slices.Contains(job.Finalizers, protection) {
		t.Fatalf("expected original protected Job: %+v, %v", job, err)
	}
}

func TestObserverRestartUnclaimedDeletingJob(t *testing.T) {
	for _, order := range []string{"cancel first", "remove first"} {
		t.Run(order, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				job := completedJob()
				job.DeletionTimestamp = new(metav1.Now())
				job.Finalizers = []string{protection}
				var logs restartLog
				f := restartDispatch(t, interruptedBeforeUID(t), &logs, job)
				assignCreatedJobUID(f.client, "job-new")
				f.observer.RunWorker()
				synctest.Wait()
				requireRefusedClaim(t, f, &logs, domain.Running)

				if order == "remove first" {
					removeTrackedJob(t, f)
					synctest.Wait()
					requireJobWrites(t, f.client.Actions(), "create")
					requireRestartTask(t, f.svc, domain.Running, "job-new")
					return
				}

				// No watch event, manual enqueue or minute tick since the first refusal.
				time.Sleep(250 * time.Millisecond)
				synctest.Wait()
				requireRefusedClaim(t, f, &logs, domain.Running)
				cancelViaHTTP(t, f.svc)
				synctest.Wait()
				requireRefusedClaim(t, f, &logs, domain.Canceling)
				// Model disappearance after manual removal of the last finalizer.
				requireCancellationAfterEmptyLists(t, f, "", func() { removeTrackedJob(t, f) })
				requireJobWrites(t, f.client.Actions())
			})
		})
	}
}
