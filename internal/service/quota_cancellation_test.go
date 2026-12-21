package service_test

import (
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

func TestCancellationAndJobResultHonorFirstDecision(t *testing.T) {
	for _, winner := range []domain.TaskStatus{domain.Canceling, domain.Completed, domain.Failed} {
		t.Run(string(winner), func(t *testing.T) {
			ctx := t.Context()
			// Pause the first writer at its timestamp, before it commits. Start
			// the competing request while the first transaction is still open.
			entered, resume := make(chan struct{}), make(chan struct{})
			var pause func()
			db := openStore(t, filepath.Join(t.TempDir(), "platform.db"))
			svc := service.New(db, service.WithClock(func() time.Time {
				if pause != nil {
					pause()
				}
				return time.Now()
			}))
			if err := svc.UpdateCapacity(ctx, observedNodes); err != nil {
				t.Fatal(err)
			}
			if err := svc.Start(ctx, domain.ModeK8s, nil); err != nil {
				t.Fatal(err)
			}
			a, b := submit(t, svc, "A", 4), submit(t, svc, "B", 4)
			var enqueued []string
			svc.SetTaskEnqueuer(func(id string) { enqueued = append(enqueued, id) })
			pause = sync.OnceFunc(func() {
				close(entered)
				<-resume
			})
			var change service.TaskChange
			var cancelErr, syncErr error
			cancel := func() { change, cancelErr = svc.Cancel(ctx, a.ID) }
			report := func() {
				result := winner
				if winner == domain.Canceling {
					result = domain.Completed
				}
				job := &domain.ObservedJob{Round: 1, UID: "job-A", Result: result}
				_, syncErr = svc.SyncTask(ctx, a.ID, domain.TaskObservation{Job: job})
			}
			first, second := report, cancel
			if winner == domain.Canceling {
				first, second = cancel, report
			}
			var wg sync.WaitGroup
			wg.Go(first)
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				close(resume)
				t.Fatal("first writer did not reach transaction")
			}
			wg.Go(func() { close(resume); second() })
			wg.Wait()
			if syncErr != nil {
				t.Fatal(syncErr)
			}
			want, work := winner, []string{b.ID}
			if winner == domain.Canceling {
				if cancelErr != nil || !change.Changed || change.Task.Status != domain.Canceling ||
					getTask(t, svc, a.ID).Status != domain.Canceling || getTask(t, svc, b.ID).Status != domain.Queued {
					t.Fatalf("cancel first: %+v, %v", change, cancelErr)
				}
				servicetest.CheckQuotaInvariants(t, svc)
				want, work = domain.Canceled, []string{a.ID, b.ID}
			} else {
				requireStateConflict(t, cancelErr, service.StateConflictError{ID: a.ID, Status: winner, Operation: service.OperationCancel}, "取消")
			}
			for range 2 {
				if _, err := svc.SyncTask(ctx, a.ID, domain.TaskObservation{FromDirectList: true}); err != nil {
					t.Fatal(err)
				}
			}
			ended := getTask(t, svc, a.ID)
			next, err := svc.TaskDetail(ctx, b.ID)
			if err != nil || ended.Status != want || ended.EndedAt == nil || next.Task.AdmittedAt == nil ||
				!ended.EndedAt.Equal(*next.Task.AdmittedAt) || len(next.Events) != 2 || next.Events[1].Kind != domain.Admitted ||
				!reflect.DeepEqual(enqueued, work) {
				t.Fatalf("outcome: %+v, successor: %+v, %v, enqueued %v", ended, next, err, enqueued)
			}
			servicetest.CheckQuotaInvariants(t, svc)
		})
	}
}

func TestConcurrentFailureAndCancellationCleanup(t *testing.T) {
	ctx := t.Context()
	svc := startQuota(t, filepath.Join(t.TempDir(), "platform.db"), domain.RunnableFirst, observedNodes)
	a := submit(t, svc, "A", 4)
	job := &domain.ObservedJob{UID: "job-A", Round: 1}
	if _, err := svc.SyncTask(ctx, a.ID, domain.TaskObservation{Job: job}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Cancel(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	job.Result, job.FailureReason = domain.Failed, "DeadlineExceeded"
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, obs := range []domain.TaskObservation{{Job: job}, {FromDirectList: true}} {
		wg.Go(func() {
			<-start
			if _, err := svc.SyncTask(ctx, a.ID, obs); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	if task := getTask(t, svc, a.ID); task.Status != domain.Canceled || task.FailureReason != "" {
		t.Fatalf("after cleanup: %+v", task)
	}
	servicetest.CheckQuotaInvariants(t, svc)
}

func TestCancellationKeepsQuotaUntilAdmissionCommits(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := startQuota(t, path, domain.RunnableFirst, observedNodes)
	a, b := submit(t, svc, "A", 4), submit(t, svc, "B", 4)
	if _, err := svc.Cancel(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	job := &domain.ObservedJob{UID: "job-A", Round: 1, Protected: true, Deleting: true}
	// The claim rules still apply when cancellation is pending.
	if action, err := svc.SyncTask(ctx, a.ID, domain.TaskObservation{Job: job}); err == nil || action != (domain.TaskAction{}) {
		t.Fatalf("unclaimed terminating Job: %+v, %v", action, err)
	}
	if task := getTask(t, svc, a.ID); task.JobUID != "" || task.Status != domain.Canceling {
		t.Fatalf("claimed a terminating Job: %+v", task)
	}
	job = &domain.ObservedJob{UID: "job-B", Round: 1, Protected: true}
	if action, err := svc.SyncTask(ctx, a.ID, domain.TaskObservation{Job: job}); err != nil || action.Kind != domain.DeleteJob {
		t.Fatalf("claim during cancellation: %+v, %v", action, err)
	}
	job.Deleting = true
	if action, err := svc.SyncTask(ctx, a.ID, domain.TaskObservation{Job: job}); err != nil || action.Kind != domain.DeleteJob {
		t.Fatalf("known terminating Job: %+v, %v", action, err)
	}
	var queued []string
	svc.SetTaskEnqueuer(func(id string) { queued = append(queued, id) })
	before := servicetest.ReadSnapshot(t, svc)
	cleared := domain.TaskObservation{FromDirectList: true}
	servicetest.InjectWriteFailure(t, path, eventFault("B", domain.Admitted).trigger, func() error {
		_, err := svc.SyncTask(ctx, a.ID, cleared)
		return err
	})
	if len(queued) != 0 || !reflect.DeepEqual(before, servicetest.ReadSnapshot(t, svc)) {
		t.Fatal("failed admission left a partial cancellation")
	}
	servicetest.CheckQuotaInvariants(t, svc)
	if _, err := svc.SyncTask(ctx, a.ID, cleared); err != nil {
		t.Fatal(err)
	}
	late := domain.TaskObservation{Pods: []domain.ObservedPod{{JobUID: job.UID, Node: "gpu-4", Phase: "Failed", StartedAt: a.SubmittedAt}}}
	for range 2 {
		if _, err := svc.SyncTask(ctx, a.ID, late); err != nil {
			t.Fatal(err)
		}
	}
	detail, err := svc.TaskDetail(ctx, a.ID)
	if err != nil || detail.Task.Status != domain.Canceled || detail.Task.PodPhase != "Failed" ||
		len(detail.Events) != 6 || detail.Events[4].Kind != domain.TaskCanceled || detail.Events[5].Kind != domain.PodStarted ||
		!reflect.DeepEqual(queued, []string{b.ID}) {
		t.Fatalf("after retry and late Pod: %+v, %v, queue %v", detail, err, queued)
	}
	servicetest.CheckQuotaInvariants(t, svc)
}
