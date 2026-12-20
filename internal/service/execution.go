package service

import (
	"context"
	"fmt"
	"log/slog"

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
		if task.Status != domain.Running && task.Status != domain.Canceling {
			return nil
		}
		job := observation.Job
		if job != nil && (job.Round != task.Round || job.UID == "" || task.JobUID != "" && job.UID != task.JobUID) {
			slog.WarnContext(ctx, "ignoring unexpected Job", "task", id, "round", job.Round, "uid", job.UID, "expectedUID", task.JobUID)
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
			slog.WarnContext(ctx, "recorded Job absent from cache", "task", id, "uid", task.JobUID)
		}
		for _, pod := range observation.Pods {
			if pod.JobUID != task.JobUID {
				slog.WarnContext(ctx, "ignoring Pod with different controller", "task", id, "owner", pod.JobUID, "expectedUID", task.JobUID)
				continue
			}
			return tx.RecordPod(ctx, task, pod, at)
		}
		return nil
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
