package service

import (
	"context"
	"fmt"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

// SyncTask handles both informer snapshots and the result of a create request.
// Re-read the task even for the latter: cancellation may have committed meanwhile.
func (s *Service) SyncTask(ctx context.Context, id string, observation domain.TaskObservation) (domain.TaskAction, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.mode != domain.ModeK8s {
		return domain.TaskAction{}, ErrModeMismatch
	}
	var action domain.TaskAction
	err := s.db.Write(ctx, func(tx *store.Tx) error {
		tasks, err := tx.Tasks(ctx, &id)
		if err != nil || len(tasks) == 0 {
			return err
		}
		task := tasks[0]
		if task.Status == domain.Queued {
			return nil
		}
		// A late Pod belongs to the recorded UID independently of whether the
		// original Job still exists under this name.
		if task.Status.IsTerminal() && task.JobUID != "" {
			if err := s.recordPods(ctx, tx, task, observation.Pods, s.now().UTC()); err != nil {
				return err
			}
		}
		if conflict := observation.JobConflict; conflict != nil {
			if task.Status == domain.Canceling || (task.Status == domain.Running && task.JobUID == "") {
				return conflict
			}
			s.logger.WarnContext(ctx, "ignoring conflicting Job", "task", id, "expectedUID", task.JobUID, "error", conflict)
			return nil
		}
		job := observation.Job
		if job != nil && (job.Round != task.Round || job.UID == "" || task.JobUID != "" && job.UID != task.JobUID) {
			s.logger.WarnContext(ctx, "ignoring unexpected Job", "task", id, "round", job.Round, "uid", job.UID, "expectedUID", task.JobUID)
			return nil
		}
		if task.Status.IsTerminal() {
			action.RemoveProtection = (task.Status == domain.Completed || task.Status == domain.Failed) &&
				task.JobUID != "" && job != nil && job.Protected
			return nil
		}
		at := s.now().UTC()
		if task.JobUID == "" {
			if job == nil {
				if task.Status == domain.Running {
					action.CreateJob = &task
				}
				return nil
			}
			if job.Deleting {
				return fmt.Errorf("cannot claim terminating Job %s for task %s", job.UID, id)
			}
			if err := tx.RecordJob(ctx, id, job.UID, at); err != nil {
				return err
			}
			task.JobUID = job.UID
		} else if job == nil && task.Status == domain.Running {
			s.logger.WarnContext(ctx, "recorded Job absent from cache", "task", id, "uid", task.JobUID)
		}
		finishing := task.Status == domain.Running && job != nil && (job.Result == domain.Completed || job.Result == domain.Failed)
		if finishing {
			if err := task.TransitionTo(s.mode, job.Result); err != nil {
				return err
			}
		}
		if err := s.recordPods(ctx, tx, task, observation.Pods, at); err != nil || !finishing {
			return err
		}
		if task.Status == domain.Failed {
			task.FailureReason = job.FailureReason
		}
		if err := tx.RecordJobResult(ctx, task, at); err != nil {
			return err
		}
		action.RemoveProtection = job.Protected
		tx.AfterCommit(func() { s.scheduled = s.observed })
		return s.schedule(ctx, tx, at, nil)
	})
	if err != nil {
		return domain.TaskAction{}, err
	}
	return action, nil
}

// SetTaskEnqueuer connects admissions to the worker. The callback must only
// enqueue the ID, since the service still owns the write lock at commit.
func (s *Service) SetTaskEnqueuer(enqueue func(string)) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.enqueue = enqueue
}

func (s *Service) ActiveTaskIDs(ctx context.Context) ([]string, error) {
	return s.db.ActiveTaskIDs(ctx)
}

// A replacement Pod can be Pending while its predecessor already ran.
// Keep the latest phase, but use the earliest visible start and its own node.
func (s *Service) recordPods(ctx context.Context, tx *store.Tx, task domain.Task, pods []domain.ObservedPod, at time.Time) error {
	var latest, succeeded, first *domain.ObservedPod
	for i := range pods {
		pod := &pods[i]
		if pod.JobUID != task.JobUID {
			s.logger.WarnContext(ctx, "ignoring Pod with different controller", "task", task.ID, "owner", pod.JobUID, "expectedUID", task.JobUID)
			continue
		}
		if latest == nil {
			latest = pod
		}
		if succeeded == nil && pod.Phase == "Succeeded" {
			succeeded = pod
		}
		if !pod.StartedAt.IsZero() && (first == nil || pod.StartedAt.Before(first.StartedAt)) {
			first = pod
		}
	}
	// After completion, prefer the successful Pod. If it has left the cache,
	// keep its stored snapshot even while a predecessor is still visible.
	if task.Status == domain.Completed && (succeeded != nil || task.PodPhase == "Succeeded") {
		latest = succeeded
	}
	if latest != nil && (task.PodPhase != latest.Phase || task.PodNode != latest.Node) {
		if err := tx.RecordPod(ctx, task.ID, *latest, at); err != nil {
			return err
		}
	}
	if first != nil {
		return tx.RecordPodStart(ctx, task.ID, *first)
	}
	return nil
}
