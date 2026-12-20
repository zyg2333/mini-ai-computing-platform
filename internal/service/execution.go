package service

import (
	"context"
	"fmt"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

// SyncTask re-reads the task for each snapshot, create result and direct list.
// A cancellation may have committed while the worker was contacting the cluster.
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
			if task.Status == domain.Canceling {
				return fmt.Errorf("unexpected Job %s round %d while canceling task %s (expected UID %s)", job.UID, job.Round, id, task.JobUID)
			}
			s.logger.WarnContext(ctx, "ignoring unexpected Job", "task", id, "round", job.Round, "uid", job.UID, "expectedUID", task.JobUID)
			return nil
		}
		if task.Status.IsTerminal() {
			if job != nil && task.Status == domain.Canceled {
				s.logger.WarnContext(ctx, "deleting late Job for canceled task", "task", id, "uid", job.UID)
				action.Kind = domain.DeleteJob
			} else if task.Status.IsJobResult() && task.JobUID != "" && job != nil && job.Protected {
				action.Kind = domain.RemoveProtection
			}
			return nil
		}
		at := s.now().UTC()
		if task.JobUID == "" && job != nil {
			if job.Deleting {
				return fmt.Errorf("cannot claim terminating Job %s for task %s", job.UID, id)
			}
			if err := tx.RecordJob(ctx, id, job.UID, at); err != nil {
				return err
			}
			task.JobUID = job.UID
		} else if job == nil && task.Status == domain.Running {
			if task.JobUID == "" {
				action = domain.TaskAction{Kind: domain.CreateJob, Task: &task}
				return nil
			}
			s.logger.WarnContext(ctx, "recorded Job absent from cache", "task", id, "uid", task.JobUID)
		}
		if task.Status == domain.Canceling {
			action, err = s.syncCancellation(ctx, tx, task, observation, at)
			return err
		}
		finishing := task.Status == domain.Running && job != nil && job.Result.IsJobResult()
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
		if job.Protected {
			action.Kind = domain.RemoveProtection
		}
		return s.scheduleAfterRelease(ctx, tx, at)
	})
	if err != nil {
		return domain.TaskAction{}, err
	}
	return action, nil
}

func (s *Service) syncCancellation(ctx context.Context, tx *store.Tx, task domain.Task, obs domain.TaskObservation, at time.Time) (domain.TaskAction, error) {
	if task.JobUID != "" {
		if err := s.recordPods(ctx, tx, task, obs.Pods, at); err != nil {
			return domain.TaskAction{}, err
		}
	}
	switch {
	case obs.Job != nil:
		return domain.TaskAction{Kind: domain.DeleteJob}, nil
	case len(obs.Pods) > 0:
		if task.JobUID == "" {
			s.logger.WarnContext(ctx, "cannot verify Pod ownership without a recorded Job UID during cancellation", "task", task.ID, "pods", len(obs.Pods))
		}
		return domain.TaskAction{}, nil
	case !obs.FromDirectList:
		return domain.TaskAction{Kind: domain.DirectList}, nil
	}
	current := task
	if err := task.TransitionTo(s.mode, domain.Canceled); err != nil {
		return domain.TaskAction{}, err
	}
	if err := tx.EndTask(ctx, current, task.Status, at); err != nil {
		return domain.TaskAction{}, err
	}
	return domain.TaskAction{}, s.scheduleAfterRelease(ctx, tx, at)
}

func (s *Service) scheduleAfterRelease(ctx context.Context, tx *store.Tx, at time.Time) error {
	tx.AfterCommit(func() { s.scheduled = s.observed })
	return s.schedule(ctx, tx, at, nil)
}

// SetTaskEnqueuer connects admissions and cancellation requests to the worker.
// Only enqueue the ID, since the service still owns the write lock at commit.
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
