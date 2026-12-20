package k8s_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"log/slog"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ktesting "k8s.io/client-go/testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

const protection = "mini-ai-platform.io/result-sync"

func TestTerminalTaskWarnsWhenSameNameJobHasWrongTaskLabel(t *testing.T) {
	for _, label := range []string{"", "00000000-0000-4000-8000-000000000002"} {
		t.Run("label="+label, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logs bytes.Buffer
				job := completedJob()
				const key = "mini-ai-platform.io/task-id"
				if label == "" {
					delete(job.Labels, key)
				} else {
					job.Labels[key] = label
				}
				svc, client, o := cachedDispatch(t, slog.New(slog.NewTextHandler(&logs, nil)), job)
				// Terminal tasks are absent from active scans. Only the Job event
				// can route this conflict to the task whose name is occupied.
				original := &domain.ObservedJob{UID: "job-A", Round: 1, Result: domain.Completed}
				if _, err := svc.SyncTask(t.Context(), taskID, domain.TaskObservation{Job: original}); err != nil {
					t.Fatal(err)
				}
				before := servicetest.ReadSnapshot(t, svc)
				o.RunWorker()
				synctest.Wait()
				o.Stop()
				if !bytes.Contains(logs.Bytes(), []byte("level=WARN")) || !bytes.Contains(logs.Bytes(), []byte(taskID)) {
					t.Fatalf("missing ownership warning for the original task: %s", logs.String())
				}
				if !reflect.DeepEqual(servicetest.ReadSnapshot(t, svc), before) {
					t.Fatal("conflicting Job changed the terminal task")
				}
				for _, a := range client.Actions() {
					if a.GetVerb() != "watch" && a.GetVerb() != "list" {
						t.Fatalf("unexpected cluster request: %v", a)
					}
				}
			})
		})
	}
}

func TestProtectionRetryDoesNotRepeatCompletion(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{apierrors.NewServiceUnavailable("retry patch"), 2},
		{apierrors.NewNotFound(batchv1.Resource("jobs"), jobName), 1},
	} {
		t.Run(string(apierrors.ReasonForError(tc.err)), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				svc, client, o := cachedDispatch(t, slog.Default(), completedJob())
				attempts := 0
				client.PrependReactor("patch", "jobs", func(a ktesting.Action) (bool, runtime.Object, error) {
					attempts++
					if attempts == 1 {
						return true, nil, tc.err
					}
					return false, nil, nil
				})
				synctest.Wait()
				o.RunWorker()
				synctest.Wait()
				before := servicetest.ReadSnapshot(t, svc)
				if attempts != 1 || before.Tasks[0].Status != domain.Completed {
					t.Fatalf("after first patch: %d attempts, %+v", attempts, before)
				}
				servicetest.CheckQuotaInvariants(t, svc)
				time.Sleep(250 * time.Millisecond)
				synctest.Wait()
				o.Stop()
				if attempts != tc.want || !reflect.DeepEqual(servicetest.ReadSnapshot(t, svc), before) {
					t.Fatalf("expected %d attempts and unchanged state, got %d, %+v", tc.want, attempts, servicetest.ReadSnapshot(t, svc))
				}
				if tc.want == 2 {
					job, err := client.BatchV1().Jobs(namespace).Get(t.Context(), jobName, metav1.GetOptions{})
					if err != nil || slices.Contains(job.Finalizers, protection) {
						t.Fatalf("retry failed to remove protection: %v, %v", job, err)
					}
				}
				servicetest.CheckQuotaInvariants(t, svc)
			})
		})
	}
}

func completedJob() *batchv1.Job {
	job := managedJob()
	job.Finalizers = []string{"example.com/other", protection}
	job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
	return job
}

// An AlreadyExists read can return a finished Job before its informer event.
func TestObserverActsOnResultOfDirectClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		svc, client, _ := dispatchFixture(t)
		o := observe(t, svc, client)
		if err := svc.Start(ctx, domain.ModeK8s, nil); err != nil {
			t.Fatal(err)
		}
		client.PrependReactor("create", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewAlreadyExists(batchv1.Resource("jobs"), jobName)
		})
		client.PrependReactor("get", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
			return true, completedJob(), nil
		})
		if _, err := svc.Submit(ctx, "demo", 2); err != nil {
			t.Fatal(err)
		}
		o.RunWorker()
		synctest.Wait()
		o.Stop()
		if task, err := svc.GetTask(ctx, taskID); err != nil || task.Status != domain.Completed {
			t.Fatalf("direct claim result: %+v, %v", task, err)
		}
		servicetest.CheckQuotaInvariants(t, svc)
		for _, a := range client.Actions() {
			if patch, ok := a.(ktesting.PatchAction); ok {
				requireGuardedPatch(t, patch)
				return
			}
		}
		t.Fatal("no patch after direct claim")
	})
}

func TestObserverPatchesOnlyAfterCompletionCommits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		svc, client, path := dispatchFixture(t)
		if err := client.Tracker().Add(completedJob()); err != nil {
			t.Fatal(err)
		}
		o := observe(t, svc, client)
		if err := svc.Start(ctx, domain.ModeK8s, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Submit(ctx, "demo", 2); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_result BEFORE INSERT ON task_events
			WHEN NEW.kind = 'COMPLETED' BEGIN SELECT RAISE(ABORT, 'rollback completion'); END`); err != nil {
			t.Fatal(err)
		}
		o.RunWorker()
		synctest.Wait()
		if task, err := svc.GetTask(ctx, taskID); err != nil || task.Status != domain.Running || task.JobUID != "" {
			t.Fatalf("rolled back result: %+v, %v", task, err)
		}
		for _, action := range client.Actions() {
			if action.GetVerb() == "patch" {
				t.Fatal("sent patch after rollback")
			}
		}
		jobs := client.BatchV1().Jobs(namespace)
		if job, err := jobs.Get(ctx, jobName, metav1.GetOptions{}); err != nil || !slices.Contains(job.Finalizers, protection) {
			t.Fatalf("lost protection: %+v, %v", job, err)
		}
		if _, err := db.ExecContext(ctx, "DROP TRIGGER reject_result"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(250 * time.Millisecond)
		synctest.Wait()
		o.Stop()
		if task, err := svc.GetTask(ctx, taskID); err != nil || task.Status != domain.Completed {
			t.Fatalf("retry result: %+v, %v", task, err)
		}
		servicetest.CheckQuotaInvariants(t, svc)
		if job, err := jobs.Get(ctx, jobName, metav1.GetOptions{}); err != nil || !slices.Equal(job.Finalizers, []string{"example.com/other"}) {
			t.Fatalf("expected only the other finalizer after retry: %+v, %v", job, err)
		}
		for _, a := range client.Actions() {
			if patch, ok := a.(ktesting.PatchAction); ok {
				requireGuardedPatch(t, patch)
				return
			}
		}
		t.Fatal("missing JSON patch")
	})
}

func requireGuardedPatch(t *testing.T, patch ktesting.PatchAction) {
	t.Helper()
	var ops []struct{ Op, Path, Value string }
	if patch.GetPatchType() != types.JSONPatchType || json.Unmarshal(patch.GetPatch(), &ops) != nil || len(ops) == 0 {
		t.Fatalf("invalid JSON patch: %s", patch.GetPatch())
	}
	tests := map[string]string{}
	for _, op := range ops[:len(ops)-1] {
		if op.Op != "test" {
			t.Fatalf("unexpected operation before remove: %+v", op)
		}
		tests[op.Path] = op.Value
	}
	last := ops[len(ops)-1]
	if last.Op != "remove" || last.Path != "/metadata/finalizers/1" || !reflect.DeepEqual(tests, map[string]string{
		"/metadata/uid": "job-A",
		"/metadata/labels/mini-ai-platform.io~1managed-by": "mini-ai-platform",
		"/metadata/labels/mini-ai-platform.io~1task-id":    taskID,
		"/metadata/labels/mini-ai-platform.io~1round":      "1",
		"/metadata/finalizers/1":                           protection,
	}) {
		t.Fatalf("unguarded patch: %s", patch.GetPatch())
	}
}

func TestOnlyTerminalConditionsOfTheRecordedJobReleaseQuota(t *testing.T) {
	for _, tc := range []struct {
		condition   batchv1.JobConditionType
		status      corev1.ConditionStatus
		replacement bool
		want        domain.TaskStatus
	}{
		{batchv1.JobFailureTarget, corev1.ConditionTrue, false, domain.Running},
		{batchv1.JobSuccessCriteriaMet, corev1.ConditionTrue, false, domain.Running},
		{batchv1.JobComplete, corev1.ConditionFalse, false, domain.Running},
		{batchv1.JobFailed, corev1.ConditionUnknown, false, domain.Running},
		{batchv1.JobComplete, corev1.ConditionTrue, true, domain.Running},
		{batchv1.JobFailed, corev1.ConditionTrue, false, domain.Failed},
	} {
		t.Run(string(tc.condition)+"="+string(tc.status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logs bytes.Buffer
				job := managedJob()
				if tc.want == domain.Running {
					job.Finalizers = []string{protection}
				}
				if tc.replacement {
					job.UID = "job-B"
				}
				job.Status.Conditions = []batchv1.JobCondition{{Type: tc.condition, Status: tc.status, Reason: "DeadlineExceeded"}}
				svc, client, o := cachedDispatch(t, slog.New(slog.NewTextHandler(&logs, nil)), job)
				if _, err := svc.SyncTask(t.Context(), taskID, domain.TaskObservation{Job: &domain.ObservedJob{Round: 1, UID: "job-A"}}); err != nil {
					t.Fatal(err)
				}
				o.RunWorker()
				synctest.Wait()
				o.Stop()
				detail, err := svc.TaskDetail(t.Context(), taskID)
				if err != nil || detail.Task.Status != tc.want || detail.Task.JobUID != "job-A" {
					t.Fatalf("Job result: %+v, %v", detail, err)
				}
				if tc.want == domain.Failed {
					if detail.Task.FailureReason != "DeadlineExceeded" || len(detail.Events) != 4 || detail.Events[3].Kind != domain.TaskFailed {
						t.Fatalf("failed task: %+v", detail)
					}
				} else if len(detail.Events) != 3 || detail.Task.FailureReason != "" || detail.Task.EndedAt != nil {
					t.Fatalf("premature result: %+v", detail)
				}
				if tc.replacement && !bytes.Contains(logs.Bytes(), []byte("job-B")) {
					t.Fatalf("missing UID warning: %s", logs.String())
				}
				for _, a := range client.Actions() {
					if a.GetVerb() != "watch" && a.GetVerb() != "list" {
						t.Fatalf("unexpected Job mutation: %v", a)
					}
				}
				servicetest.CheckQuotaInvariants(t, svc)
			})
		})
	}
}
