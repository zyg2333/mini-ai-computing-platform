package service_test

import (
	"bytes"
	"database/sql"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
)

func TestDispatchRecoversFromRolledBackJobClaim(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := startQuota(t, path, domain.RunnableFirst, observedNodes)
	task := submit(t, svc, "short", 2)
	action, err := svc.SyncTask(ctx, task.ID, domain.TaskObservation{})
	if err != nil || action.Kind != domain.CreateJob || !reflect.DeepEqual(action.Task, &task) {
		t.Fatalf("dispatch = %+v, %v", action, err)
	}

	observed := domain.TaskObservation{Job: &domain.ObservedJob{UID: "job-1", Round: 1}}
	servicetest.InjectWriteFailure(t, path, eventFault("short", domain.JobCreated).trigger, func() error {
		_, err := svc.SyncTask(ctx, task.ID, observed)
		return err
	})
	if got := getTask(t, svc, task.ID); !reflect.DeepEqual(got, task) {
		t.Fatalf("failed claim persisted: %+v", got)
	}
	// A cache hit recovers the UID. Neither a repeat nor a later cache miss may recreate it.
	for _, snapshot := range []domain.TaskObservation{observed, observed, {}} {
		if action, err := svc.SyncTask(ctx, task.ID, snapshot); err != nil || action.Kind != domain.NoAction {
			t.Fatalf("resync = %+v, %v", action, err)
		}
	}
	restarted := startQuota(t, path, domain.RunnableFirst, observedNodes)
	detail, err := restarted.TaskDetail(ctx, task.ID)
	if err != nil || detail.Task.JobUID != "job-1" || detail.Task.ObservedAt == nil ||
		len(detail.Events) != 3 || detail.Events[2].Kind != domain.JobCreated || detail.Events[2].Details.JobUID != "job-1" {
		t.Fatalf("after restart: %+v, %v", detail, err)
	}
}

func TestPodObservationFollowsRecordedJobAndWritesOnlyChanges(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := startQuota(t, path, domain.RunnableFirst, observedNodes)
	task := submit(t, svc, "observed", 1)
	job := &domain.ObservedJob{UID: "job-A", Round: 1}
	started := task.SubmittedAt.Add(2 * time.Second).Truncate(time.Second)
	pod := domain.ObservedPod{JobUID: "job-A", Phase: "Pending"}
	sync := func(job *domain.ObservedJob, pods ...domain.ObservedPod) {
		t.Helper()
		action, err := svc.SyncTask(ctx, task.ID, domain.TaskObservation{Job: job, Pods: pods})
		if err != nil || action.Kind != domain.NoAction {
			t.Fatalf("sync = %+v, %v", action, err)
		}
	}
	sync(job, pod)
	before := getTask(t, svc, task.ID)
	if before.PodPhase != "Pending" || before.PodNode != "" || before.JobUID != job.UID {
		t.Fatalf("initial claim with pending Pod = %+v", before)
	}
	pod.Node, pod.Phase, pod.StartedAt = "gpu-4", "Running", started
	sync(&domain.ObservedJob{UID: "job-B", Round: 1}, pod)
	sync(&domain.ObservedJob{UID: "job-A", Round: 2}, pod)
	foreign := pod
	foreign.JobUID = "job-B"
	sync(job, foreign)
	if got := getTask(t, svc, task.ID); !reflect.DeepEqual(got, before) {
		t.Fatalf("foreign observation changed task: %+v", got)
	}
	// The container status can arrive after the phase and node, or after Job deletion.
	pod.StartedAt = time.Time{}
	sync(job, pod)
	if events, err := svc.TaskEvents(ctx, task.ID); err != nil || len(events) != 3 {
		t.Fatalf("premature start event: %+v, %v", events, err)
	}
	// Late container metadata adds an event without rewriting the Pod snapshot.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_unchanged BEFORE UPDATE OF pod_phase, pod_node ON tasks
		BEGIN SELECT RAISE(ABORT, 'unexpected Pod rewrite'); END`); err != nil {
		t.Fatal(err)
	}
	pod.StartedAt = started
	sync(nil, foreign, pod)
	initial, err := svc.TaskDetail(ctx, task.ID)
	if err != nil || len(initial.Events) != 4 || initial.Events[3].Kind != domain.PodStarted ||
		initial.Events[3].Details.NodeName != "gpu-4" || !initial.Events[3].OccurredAt.Equal(started) ||
		initial.Task.PodPhase != "Running" || initial.Task.PodNode != "gpu-4" {
		t.Fatalf("running task = %+v, %v", initial, err)
	}
	sync(job, pod)
	restarted := startQuota(t, path, domain.RunnableFirst, observedNodes)
	detail, err := restarted.TaskDetail(ctx, task.ID)
	if err != nil || !reflect.DeepEqual(initial.Events, detail.Events) || !reflect.DeepEqual(initial.Task, detail.Task) {
		t.Fatalf("resync or restart changed observation: %+v, %v", detail, err)
	}
}

func TestQuotaEnqueuesOnlyCommittedAdmissions(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := startQuota(t, path, domain.StrictFIFO, domain.ClusterCapacity{})
	var queued []string
	svc.SetTaskEnqueuer(func(id string) { queued = append(queued, id) })
	head := submit(t, svc, "head", 5)
	a := submit(t, svc, "A", 2)
	b := submit(t, svc, "B", 2)
	if err := svc.UpdateCapacity(ctx, observedNodes); err != nil {
		t.Fatal(err)
	}
	servicetest.InjectWriteFailure(t, path, eventFault("B", domain.Admitted).trigger, func() error {
		_, err := svc.Cancel(ctx, head.ID)
		return err
	})
	if len(queued) != 0 {
		t.Fatalf("queued before commit: %v", queued)
	}
	if _, err := svc.Cancel(ctx, head.ID); err != nil {
		t.Fatal(err)
	}
	c := submit(t, svc, "C", 2)
	if !reflect.DeepEqual(queued, []string{a.ID, b.ID, c.ID}) {
		t.Fatalf("enqueued after cancellation and submit: %v", queued)
	}
}

func TestActiveTaskScanAndDispatchDuringCancellation(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := startQuota(t, path, domain.RunnableFirst, observedNodes)
	a, b := submit(t, svc, "A", 4), submit(t, svc, "B", 2)
	c, d := submit(t, svc, "C", 1), submit(t, svc, "D", 1)
	if _, err := svc.Cancel(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	var queued []string
	svc.SetTaskEnqueuer(func(id string) { queued = append(queued, id) })
	servicetest.InjectWriteFailure(t, path, eventFault("B", domain.CancelRequested).trigger, func() error {
		_, err := svc.Cancel(ctx, b.ID)
		return err
	})
	if len(queued) != 0 || getTask(t, svc, b.ID).Status != domain.Running {
		t.Fatal("uncommitted cancellation visible")
	}
	if _, err := svc.Cancel(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Cancel(ctx, b.ID); err != nil || !reflect.DeepEqual(queued, []string{b.ID}) {
		t.Fatalf("repeat cancellation: queue %v, %v", queued, err)
	}
	ids, err := svc.ActiveTaskIDs(ctx)
	if err != nil || !reflect.DeepEqual(ids, []string{a.ID, b.ID}) {
		t.Fatalf("active IDs = %v, %v", ids, err)
	}
	for _, task := range []domain.Task{b, c, d} {
		action, err := svc.SyncTask(ctx, task.ID, domain.TaskObservation{})
		want := domain.NoAction
		if task.ID == b.ID {
			want = domain.DirectList
		}
		if err != nil || action.Kind != want {
			t.Fatalf("dispatched %s: %+v, %v", task.Name, action, err)
		}
	}
	job := &domain.ObservedJob{UID: "late", Round: 1, Result: domain.Completed, Protected: true}
	if action, err := svc.SyncTask(ctx, b.ID, domain.TaskObservation{Job: job}); err != nil || action.Kind != domain.DeleteJob {
		t.Fatalf("late Complete: %+v, %v", action, err)
	}
	if got := getTask(t, svc, b.ID); got.Status != domain.Canceling || got.JobUID != "late" {
		t.Fatalf("late result: %+v", got)
	}
	if getTask(t, svc, c.ID).Status != domain.Queued {
		t.Fatal("quota released before cleanup")
	}
	servicetest.CheckQuotaInvariants(t, svc)
}

func TestExecutionWarningsUseTheServiceLogger(t *testing.T) {
	ctx := t.Context()
	var logs bytes.Buffer
	svc := service.New(openStore(t, filepath.Join(t.TempDir(), "platform.db")),
		service.WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))
	if err := svc.UpdateCapacity(ctx, observedNodes); err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(ctx, domain.ModeK8s, nil); err != nil {
		t.Fatal(err)
	}
	task := submit(t, svc, "warning", 1)
	if _, err := svc.SyncTask(ctx, task.ID, domain.TaskObservation{
		Job: &domain.ObservedJob{UID: "job-A", Round: 1}, Pods: []domain.ObservedPod{{JobUID: "foreign", Phase: "Running"}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"level=WARN", task.ID, "foreign", "job-A"} {
		if !strings.Contains(logs.String(), field) {
			t.Fatalf("warning missing %q: %s", field, logs.String())
		}
	}
}

func TestNewestPodAndFirstContainerStartCanComeFromDifferentPods(t *testing.T) {
	ctx := t.Context()
	svc := startQuota(t, filepath.Join(t.TempDir(), "platform.db"), domain.RunnableFirst, observedNodes)
	task := submit(t, svc, "replacement", 1)
	started := task.SubmittedAt.Add(1 * time.Second)
	obs := domain.TaskObservation{
		Job: &domain.ObservedJob{UID: "job-A", Round: 1},
		Pods: []domain.ObservedPod{
			{JobUID: "job-A", Phase: "Pending", Node: "new"},
			{JobUID: "foreign", Phase: "Running", Node: "foreign", StartedAt: task.SubmittedAt},
			{JobUID: "job-A", Phase: "Failed", Node: "retry", StartedAt: started.Add(time.Second)},
			{JobUID: "job-A", Phase: "Failed", Node: "first", StartedAt: started},
		},
	}
	for range 2 {
		if _, err := svc.SyncTask(ctx, task.ID, obs); err != nil {
			t.Fatal(err)
		}
	}
	d, err := svc.TaskDetail(ctx, task.ID)
	if err != nil || d.Task.PodPhase != "Pending" || d.Task.PodNode != "new" || len(d.Events) != 4 ||
		d.Events[3].Kind != domain.PodStarted || !d.Events[3].OccurredAt.Equal(started) || d.Events[3].Details.NodeName != "first" {
		t.Fatalf("replacement Pod: %+v, %v", d, err)
	}
}
