package k8s_test

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi/httpapitest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

func TestCancellationBetweenDispatchAndJobCreation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := cachedDispatch(t, slog.Default())
		f.svc.SetTaskEnqueuer(f.observer.Enqueue)
		create := make(chan struct{})
		// Hold the request before the fake API server creates the object.
		f.client.PrependReactor("create", "jobs", func(a ktesting.Action) (bool, runtime.Object, error) {
			<-create
			job := a.(ktesting.CreateAction).GetObject().(*batchv1.Job)
			job.UID = "job-A"
			job.Finalizers = append([]string{"example.com/other"}, job.Finalizers...)
			return false, nil, nil
		})
		f.observer.Enqueue(taskID)
		f.observer.RunWorker()
		synctest.Wait()
		change, err := f.svc.Cancel(t.Context(), taskID)
		synctest.Wait()
		held, quotaErr := f.svc.QuotaCluster(t.Context())
		close(create)
		if err != nil || change.Task.Status != domain.Canceling || quotaErr != nil || held.Admitted != 2 {
			t.Fatalf("before create: %+v, %v, %+v, %v", change, err, held, quotaErr)
		}
		synctest.Wait()
		f.observer.Stop()
		detail, err := f.svc.TaskDetail(t.Context(), taskID)
		if err != nil || detail.Task.Status != domain.Canceled || detail.Task.JobUID != "job-A" ||
			len(detail.Events) != 5 || detail.Events[2].Kind != domain.CancelRequested ||
			detail.Events[3].Kind != domain.JobCreated || detail.Events[4].Kind != domain.TaskCanceled {
			t.Fatalf("after create: %+v, %v", detail, err)
		}
		requireForegroundCleanup(t, f.client.Actions())
		servicetest.CheckQuotaInvariants(t, f.svc)
	})
}

func TestRepeatedHTTPCancellationWhileClusterRetainsJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		job := managedJob()
		f := cachedDispatch(t, slog.Default(), job)
		f.client.PrependReactor("delete", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
			return true, nil, nil
		})
		h := httpapi.NewHandler(nil, f.svc, httpapi.Options{Mode: domain.ModeK8s, Logger: slog.Default()})
		for _, want := range []struct {
			changed bool
			jobUID  any
		}{{true, nil}, {false, "job-A"}} {
			req := httptest.NewRequest("POST", "/api/tasks/"+taskID+"/cancel", nil)
			var response struct {
				Changed bool
				Task    struct {
					Status    string
					EndedAt   *time.Time
					Execution map[string]any
				}
			}
			status := httpapitest.ServeContractJSON(t, h, req, &response)
			if status != 202 || response.Changed != want.changed || response.Task.Status != "CANCELING" ||
				response.Task.EndedAt != nil || response.Task.Execution == nil || response.Task.Execution["jobUid"] != want.jobUID {
				t.Fatalf("cancel: %d %+v, want %+v", status, response, want)
			}
			if want.changed {
				f.observer.RunWorker()
				synctest.Wait()
			}
		}
		f.observer.Stop()
		servicetest.CheckQuotaInvariants(t, f.svc)
	})
}

func TestCancellationRetriesWithoutDeletingReplacement(t *testing.T) {
	for _, mismatch := range []string{"label", "UID"} {
		t.Run(mismatch, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logs bytes.Buffer
				job := completedJob()
				job.UID = "job-B"
				if mismatch == "label" {
					job.Labels["mini-ai-platform.io/round"] = "2"
				}
				f := cachedDispatch(t, slog.New(slog.NewTextHandler(&logs, nil)), job)
				original := domain.TaskObservation{Job: &domain.ObservedJob{UID: "job-A", Round: 1}}
				if _, err := f.svc.SyncTask(t.Context(), taskID, original); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				cancelBeforeWorker(t, f)
				time.Sleep(250 * time.Millisecond)
				synctest.Wait()
				f.observer.Stop()
				requireOnlyListWatch(t, f.client.Actions())
				if bytes.Count(logs.Bytes(), []byte("level=WARN")) < 2 || !bytes.Contains(logs.Bytes(), []byte(taskID)) {
					t.Fatalf("missing retry warnings: %s", logs.String())
				}
				if task, err := f.svc.GetTask(t.Context(), taskID); err != nil || task.JobUID != "job-A" || task.Status != domain.Canceling {
					t.Fatalf("replacement changed task: %+v, %v", task, err)
				}
				servicetest.CheckQuotaInvariants(t, f.svc)
			})
		})
	}
}

func TestCancellationRejectsStaleOwnershipSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		job := completedJob()
		job.ResourceVersion = "7"
		f := cachedDispatch(t, slog.New(slog.DiscardHandler), job)
		// Between the watch event and DELETE the same UID was relabeled.
		// The fake client does not enforce the API server's preconditions.
		var rejected bool
		f.client.PrependReactor("delete", "jobs", func(a ktesting.Action) (bool, runtime.Object, error) {
			pre := a.(ktesting.DeleteAction).GetDeleteOptions().Preconditions
			if pre != nil && pre.UID != nil && *pre.UID == job.UID &&
				pre.ResourceVersion != nil && *pre.ResourceVersion == "7" {
				rejected = true
				return true, nil, apierrors.NewConflict(batchv1.Resource("jobs"), jobName, nil)
			}
			return false, nil, nil
		})
		cancelBeforeWorker(t, f)
		f.observer.Stop()
		if !rejected {
			t.Fatal("delete was not bound to the observed ownership labels")
		}
		for _, a := range f.client.Actions() {
			if a.GetVerb() == "patch" {
				t.Fatal("patched a changed Job after delete conflict")
			}
		}
		servicetest.CheckQuotaInvariants(t, f.svc)
	})
}

func TestCancellationDoesNotReleaseQuotaWhenManagerLabelChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		job := completedJob()
		job.Labels["mini-ai-platform.io/managed-by"] = "other"
		f := cachedDispatch(t, slog.New(slog.NewTextHandler(&logs, nil)), job)
		original := domain.TaskObservation{Job: &domain.ObservedJob{UID: "job-A", Round: 1}}
		if _, err := f.svc.SyncTask(t.Context(), taskID, original); err != nil {
			t.Fatal(err)
		}
		cancelBeforeWorker(t, f)
		f.observer.Stop()
		task, err := f.svc.GetTask(t.Context(), taskID)
		if err != nil || task.Status != domain.Canceling || !bytes.Contains(logs.Bytes(), []byte(taskID)) {
			t.Fatalf("same Job no longer matches either label selector: %+v, %v, %s", task, err, logs.String())
		}
		for _, a := range f.client.Actions() {
			if a.GetVerb() == "delete" || a.GetVerb() == "patch" {
				t.Fatalf("modified relabeled Job: %v", a)
			}
		}
		servicetest.CheckQuotaInvariants(t, f.svc)
	})
}

func requireForegroundCleanup(t *testing.T, actions []ktesting.Action) {
	t.Helper()
	deleted, patched := false, false
	for _, action := range actions {
		switch a := action.(type) {
		case ktesting.DeleteAction:
			opts := a.GetDeleteOptions()
			if a.GetNamespace() != namespace || a.GetName() != jobName || a.GetResource().Resource != "jobs" ||
				opts.Preconditions == nil || opts.Preconditions.UID == nil || *opts.Preconditions.UID != "job-A" ||
				opts.PropagationPolicy == nil || *opts.PropagationPolicy != metav1.DeletePropagationForeground {
				t.Fatalf("unsafe delete: %+v", a)
			}
			deleted = true
		case ktesting.PatchAction:
			if !deleted {
				t.Fatal("removed protection before deletion")
			}
			requireGuardedPatch(t, a)
			patched = true
		}
	}
	if !deleted || !patched {
		t.Fatalf("expected delete followed by guarded patch, got %v", actions)
	}
}

func TestCanceledTaskDeletesLateJobFromInformer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		f := cachedDispatch(t, slog.New(slog.NewTextHandler(&logs, nil)))
		cancelBeforeWorker(t, f)
		before := servicetest.ReadSnapshot(t, f.svc)
		if before.Tasks[0].Status != domain.Canceled || before.Tasks[0].JobUID != "" {
			t.Fatalf("expected cancellation before creation: %+v", before)
		}
		f.client.ClearActions()
		if err := f.client.Tracker().Add(completedJob()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		f.observer.Stop()
		requireForegroundCleanup(t, f.client.Actions())
		if !bytes.Contains(logs.Bytes(), []byte(taskID)) || !bytes.Contains(logs.Bytes(), []byte("job-A")) ||
			!reflect.DeepEqual(before, servicetest.ReadSnapshot(t, f.svc)) {
			t.Fatalf("late Job should only be logged and deleted: %s", logs.String())
		}
		servicetest.CheckQuotaInvariants(t, f.svc)
	})
}

func cancelBeforeWorker(t *testing.T, f cachedDispatchFixture) {
	t.Helper()
	f.svc.SetTaskEnqueuer(f.observer.Enqueue)
	change, err := f.svc.Cancel(t.Context(), taskID)
	if err != nil || !change.Changed || change.Task.Status != domain.Canceling {
		t.Fatalf("cancel: %+v, %v", change, err)
	}
	f.observer.RunWorker()
	synctest.Wait()
}

func TestCancellationRequiresEmptyDirectListsBeforeReleasingQuota(t *testing.T) {
	for _, tc := range []struct {
		name     string
		job, pod bool
		fail     string
		want     domain.TaskStatus
	}{
		{"job", true, false, "", domain.Canceling},
		{"pod", false, true, "", domain.Canceling},
		{"list jobs fails", false, false, "jobs", domain.Canceling},
		{"list pods fails", false, false, "pods", domain.Canceling},
		{"empty", false, false, "", domain.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logs bytes.Buffer
				f := cachedDispatch(t, slog.New(slog.NewTextHandler(&logs, nil)))
				f.client.ClearActions()
				// Neither object is in the informer cache. The server can still
				// see one, even a Pod whose Job has already disappeared.
				jobs, pods := &batchv1.JobList{}, &corev1.PodList{}
				if tc.job {
					jobs.Items = []batchv1.Job{*managedJob()}
				}
				if tc.pod {
					pods.Items = []corev1.Pod{*pendingPod(managedJob())}
				}
				failed := false
				f.client.PrependReactor("list", "*", func(a ktesting.Action) (bool, runtime.Object, error) {
					resource := a.GetResource().Resource
					if !failed && resource == tc.fail {
						failed = true
						return true, nil, apierrors.NewServiceUnavailable("list failed")
					}
					if resource == "jobs" {
						return true, jobs.DeepCopy(), nil
					}
					return true, pods.DeepCopy(), nil
				})
				cancelBeforeWorker(t, f)
				task, err := f.svc.GetTask(t.Context(), taskID)
				if err != nil || task.Status != tc.want || (task.JobUID == "job-A") != tc.job {
					t.Fatalf("after first list: %+v, %v", task, err)
				}
				if tc.pod {
					if task.JobUID != "" || task.PodPhase != "" || task.PodNode != "" {
						t.Fatalf("recorded an unverified Pod: %+v", task)
					}
					for _, field := range []string{"level=WARN", taskID, "Pod", "Job UID"} {
						if !bytes.Contains(logs.Bytes(), []byte(field)) {
							t.Fatalf("ownership warning missing %q: %s", field, logs.String())
						}
					}
				}
				servicetest.CheckQuotaInvariants(t, f.svc)
				if tc.fail != "" {
					time.Sleep(250 * time.Millisecond)
					synctest.Wait()
					if task, err := f.svc.GetTask(t.Context(), taskID); err != nil || task.Status != domain.Canceled {
						t.Fatalf("after retry: %+v, %v", task, err)
					}
				}
				f.observer.Stop()
				listed := map[string]bool{}
				deleted := false
				for _, a := range f.client.Actions() {
					switch a.GetVerb() {
					case "list":
						got := a.(ktesting.ListAction).GetListRestrictions().Labels.String()
						if a.GetNamespace() != namespace || got != "mini-ai-platform.io/managed-by=mini-ai-platform,mini-ai-platform.io/task-id="+taskID {
							t.Fatalf("unexpected list scope: %q %q", a.GetNamespace(), got)
						}
						listed[a.GetResource().Resource] = true
					case "delete":
						deleted = true
					case "get":
						if a.GetResource().Resource != "jobs" || a.(ktesting.GetAction).GetName() != jobName {
							t.Fatalf("unexpected direct read: %v", a)
						}
					default:
						t.Fatalf("unexpected request: %v", a)
					}
				}
				if !listed["jobs"] || !listed["pods"] || deleted != tc.job {
					t.Fatalf("direct lists: %v, deleted: %v", listed, deleted)
				}
				servicetest.CheckQuotaInvariants(t, f.svc)
			})
		})
	}
}

// A persistent delete failure for an uncached Job must not keep cancellation
// polling every second once the work queue's backoff exceeds that interval.
func TestDirectListDeleteFailuresRespectQueueBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := cachedDispatch(t, slog.New(slog.DiscardHandler))
		f.client.PrependReactor("list", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
			return true, &batchv1.JobList{Items: []batchv1.Job{*completedJob()}}, nil
		})
		var attempts []time.Time
		f.client.PrependReactor("delete", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
			attempts = append(attempts, time.Now())
			return true, nil, apierrors.NewServiceUnavailable("delete failed")
		})
		cancelBeforeWorker(t, f)
		time.Sleep(9 * time.Second)
		synctest.Wait()
		f.observer.Stop()
		if n := len(attempts); n < 2 || attempts[n-1].Sub(attempts[n-2]) <= time.Second {
			t.Fatalf("no backoff beyond one second: %v", attempts)
		}
		for _, a := range f.client.Actions() {
			if a.GetVerb() == "patch" {
				t.Fatal("removed protection despite failed delete")
			}
		}
		if task, err := f.svc.GetTask(t.Context(), taskID); err != nil || task.Status != domain.Canceling {
			t.Fatalf("after failed deletes: %+v, %v", task, err)
		}
		servicetest.CheckQuotaInvariants(t, f.svc)
	})
}
