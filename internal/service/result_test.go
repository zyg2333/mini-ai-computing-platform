package service_test

import (
	"bytes"
	"errors"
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

func TestTerminalJobObservationOnlyRemovesMatchingProtection(t *testing.T) {
	ctx := t.Context()
	var logs bytes.Buffer
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := startQuota(t, path, domain.RunnableFirst, observedNodes)
	task := submit(t, svc, "failed", 2)
	job := &domain.ObservedJob{Round: 1, UID: "job-A", Result: domain.Failed, FailureReason: "Other Reason / 1", Protected: true}
	if action, err := svc.SyncTask(ctx, task.ID, domain.TaskObservation{Job: job}); err != nil || action.Kind != domain.RemoveProtection {
		t.Fatalf("first result: %+v, %v", action, err)
	}
	before := servicetest.ReadSnapshot(t, svc)
	// Simulate restart while the finalizer is still present.
	restarted := service.New(openStore(t, path), service.WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))
	if err := restarted.UpdateCapacity(ctx, observedNodes); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Start(ctx, domain.ModeK8s, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		obs          domain.TaskObservation
		remove, warn bool
	}{
		{"protected", domain.TaskObservation{Job: &domain.ObservedJob{Round: 1, UID: "job-A", Protected: true, Deleting: true}}, true, false},
		{"waiting for TTL", domain.TaskObservation{Job: &domain.ObservedJob{Round: 1, UID: "job-A", Result: domain.Completed}}, false, false},
		{"ownership mismatch", domain.TaskObservation{JobConflict: errors.New("unexpected labels")}, false, true},
		{"UID mismatch", domain.TaskObservation{Job: &domain.ObservedJob{Round: 1, UID: "job-B", Protected: true}}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			action, err := restarted.SyncTask(ctx, task.ID, tc.obs)
			want := domain.NoAction
			if tc.remove {
				want = domain.RemoveProtection
			}
			if err != nil || action.Kind != want || strings.Contains(logs.String(), task.ID) != tc.warn {
				t.Fatalf("action %+v, %v, logs %s", action, err, logs.String())
			}
			if got := servicetest.ReadSnapshot(t, restarted); !reflect.DeepEqual(got, before) || got.Tasks[0].FailureReason != "Other Reason / 1" {
				t.Fatalf("changed original outcome: %+v", got)
			}
			servicetest.CheckQuotaInvariants(t, restarted)
		})
	}
}

func TestCompletionSelectsSuccessfulPodInSameObservation(t *testing.T) {
	ctx := t.Context()
	svc := startQuota(t, filepath.Join(t.TempDir(), "platform.db"), domain.RunnableFirst, observedNodes)
	task := submit(t, svc, "replacement", 1)
	obs := domain.TaskObservation{
		Job: &domain.ObservedJob{Round: 1, UID: "job-A", Result: domain.Completed},
		Pods: []domain.ObservedPod{
			{JobUID: "job-B", Phase: "Succeeded", Node: "foreign"},
			{JobUID: "job-A", Phase: "Failed", Node: "first", StartedAt: task.SubmittedAt},
			{JobUID: "job-A", Phase: "Succeeded", Node: "replacement", StartedAt: task.SubmittedAt.Add(time.Second)},
		},
	}
	if _, err := svc.SyncTask(ctx, task.ID, obs); err != nil {
		t.Fatal(err)
	}
	detail, err := svc.TaskDetail(ctx, task.ID)
	if err != nil || detail.Task.Status != domain.Completed || detail.Task.PodPhase != "Succeeded" || detail.Task.PodNode != "replacement" ||
		len(detail.Events) != 5 || detail.Events[3].Kind != domain.PodStarted || detail.Events[3].Details.NodeName != "first" ||
		detail.Events[4].Kind != domain.TaskCompleted {
		t.Fatalf("completion with multiple Pods: %+v, %v", detail, err)
	}
}

func TestLatePodAddsStartAfterCompletionWithoutScheduling(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "platform.db")
	svc := startQuota(t, path, domain.RunnableFirst, domain.ClusterCapacity{})
	short := submit(t, svc, "short", 2)
	waiting := submit(t, svc, "waiting", 4)
	if err := svc.UpdateCapacity(ctx, domain.ClusterCapacity{Nodes: observedNodes.Nodes[:1]}); err != nil {
		t.Fatal(err)
	}
	job := &domain.ObservedJob{Round: 1, UID: "job-A", Result: domain.Completed}
	_, err := svc.SyncTask(ctx, short.ID, domain.TaskObservation{Job: job, Pods: []domain.ObservedPod{{JobUID: job.UID, Phase: "Pending"}}})
	if err != nil {
		t.Fatal(err)
	}
	done := getTask(t, svc, short.ID)
	if done.Status != domain.Completed || done.PodPhase != "Pending" || done.EndedAt == nil {
		t.Fatalf("completion before Pod: %+v", done)
	}
	servicetest.CheckQuotaInvariants(t, svc)
	// Only a new scheduling round would now admit the waiting task.
	servicetest.InjectWriteFailure(t, path, eventFault("waiting", domain.Admitted).trigger, func() error {
		return svc.UpdateCapacity(ctx, observedNodes)
	})
	started := done.EndedAt.Truncate(time.Second)
	late := domain.TaskObservation{Pods: []domain.ObservedPod{
		{JobUID: "job-B", Phase: "Failed", Node: "foreign", StartedAt: started.Add(-time.Second)},
		{JobUID: "job-A", Phase: "Succeeded", Node: "gpu-2", StartedAt: started},
	}}
	for range 2 {
		if action, err := svc.SyncTask(ctx, short.ID, late); err != nil || action != (domain.TaskAction{}) {
			t.Fatalf("late Pod sync: %+v, %v", action, err)
		}
		servicetest.CheckQuotaInvariants(t, svc)
	}
	detail, err := svc.TaskDetail(ctx, short.ID)
	if err != nil || detail.Task.Status != domain.Completed || !detail.Task.EndedAt.Equal(*done.EndedAt) ||
		detail.Task.PodPhase != "Succeeded" || detail.Task.PodNode != "gpu-2" || len(detail.Events) != 5 ||
		detail.Events[3].Kind != domain.TaskCompleted || detail.Events[4].Kind != domain.PodStarted ||
		!detail.Events[4].OccurredAt.Equal(started) || detail.Events[4].Details.NodeName != "gpu-2" {
		t.Fatalf("late Pod: %+v, %v", detail, err)
	}
	requireQueued(t, getTask(t, svc, waiting.ID), domain.QueueReason{Kind: domain.InsufficientTotal, TotalFree: 2, MaxNodeAllocatable: new(2)})
}
