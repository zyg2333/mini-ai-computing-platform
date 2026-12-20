package k8s

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	utilnet "k8s.io/apimachinery/pkg/util/net"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
)

const dispatchRound = 1

func (o *Observer) Enqueue(taskID string) {
	if taskID != "" {
		o.queue.Add(workItem{taskID: taskID})
	}
}

func (o *Observer) syncTask(id string) error {
	// The platform only dispatches round 1. The service checks the round
	// against the stored task again before accepting any observation.
	params := jobmanifest.DefaultParameters()
	params.Namespace, params.RunSeconds = o.cfg.Namespace, o.cfg.RunSeconds
	identity, err := jobmanifest.NewIdentity(id, dispatchRound, params.ManagedBy)
	if err != nil {
		o.cfg.Logger.WarnContext(o.ctx, "ignoring invalid task label", "task", id, "error", err)
		return nil
	}
	job, err := o.jobCache.Get(identity.Name)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	selector := labels.SelectorFromSet(labels.Set{managedByLabel: params.ManagedBy, taskIDLabel: id})
	pods, err := o.podCache.List(selector)
	if err != nil {
		return err
	}
	observation := observeExecution(identity, job, pods)
	action, err := o.sync.SyncTask(o.ctx, id, observation)
	if err != nil {
		return err
	}
	switch action.Kind {
	case domain.CreateJob:
		job, err = o.createOrRead(action.Task, params)
		if err != nil {
			return err
		}
		observation.Job, observation.JobConflict = observeJob(identity, job)
		action, err = o.sync.SyncTask(o.ctx, id, observation)
	case domain.DirectList:
		// This is the only worker and createOrRead is synchronous. No create
		// can be outstanding when we check for remaining objects.
		job, pods, err = o.directList(identity.Name, selector)
		if err != nil {
			return err
		}
		observation = observeExecution(identity, job, pods)
		observation.FromDirectList = true
		action, err = o.sync.SyncTask(o.ctx, id, observation)
	}
	if err != nil {
		return err
	}
	switch action.Kind {
	case domain.DeleteJob:
		if err := o.deleteJob(identity, job); err != nil {
			return err
		}
	case domain.RemoveProtection:
		return o.removeProtection(identity, job)
	}
	// The cache may never see an object created and removed between watches.
	// On failure leave retries entirely to the queue's exponential backoff.
	if observation.FromDirectList && (job != nil || len(pods) != 0) {
		o.queue.AddAfter(workItem{taskID: id}, time.Second)
	}
	return nil
}

func observeExecution(identity jobmanifest.Identity, job *batchv1.Job, pods []*corev1.Pod) domain.TaskObservation {
	var observation domain.TaskObservation
	if job != nil {
		observation.Job, observation.JobConflict = observeJob(identity, job)
	}
	// A replacement can share its predecessor's creation time. Prefer the
	// active Pod in that case, but keep both for the first start event.
	slices.SortFunc(pods, func(a, b *corev1.Pod) int {
		return cmp.Or(
			b.CreationTimestamp.Time.Compare(a.CreationTimestamp.Time),
			cmp.Compare(podSnapshotRank(a), podSnapshotRank(b)),
			cmp.Compare(a.Name, b.Name),
		)
	})
	for _, pod := range pods {
		observation.Pods = append(observation.Pods, observePod(pod))
	}
	return observation
}

func (o *Observer) createOrRead(task *domain.Task, params jobmanifest.Parameters) (*batchv1.Job, error) {
	if task.RequestedGPUs > math.MaxInt {
		return nil, fmt.Errorf("GPU request for %s exceeds platform integer range", task.ID)
	}
	desired, err := jobmanifest.NewJob(jobmanifest.Task{
		ID: task.ID, Name: task.Name, Round: task.Round, RequestedGPUs: int(task.RequestedGPUs),
	}, params, jobmanifest.Managed)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(o.ctx, requestTimeout)
	job, err := o.jobs.Create(ctx, desired, metav1.CreateOptions{})
	cancel()
	if apierrors.IsAlreadyExists(err) || apierrors.IsTimeout(err) || apierrors.IsServerTimeout(err) || utilnet.IsTimeout(err) {
		// Creation may have succeeded. A direct read gets its own deadline,
		// including when the create context has already expired.
		return o.getJob(desired.Name)
	}
	return job, err
}

func (o *Observer) getJob(name string) (*batchv1.Job, error) {
	ctx, cancel := context.WithTimeout(o.ctx, requestTimeout)
	defer cancel()
	return o.jobs.Get(ctx, name, metav1.GetOptions{})
}

func observeJob(identity jobmanifest.Identity, job *batchv1.Job) (*domain.ObservedJob, error) {
	if job.Name != identity.Name || !matchesOwnership(identity.Labels, job.Labels) || job.UID == "" {
		return nil, fmt.Errorf("unexpected identity for Job %s (name %s, UID %s)", identity.Name, job.Name, job.UID)
	}
	observed := &domain.ObservedJob{
		Round: dispatchRound, UID: string(job.UID), Deleting: job.DeletionTimestamp != nil,
		Protected: slices.Contains(job.Finalizers, jobmanifest.ResultFinalizer),
	}
	if condition := terminalCondition(job); condition != nil {
		if condition.Type == batchv1.JobFailed {
			observed.Result, observed.FailureReason = domain.Failed, condition.Reason
		} else {
			observed.Result = domain.Completed
		}
	}
	return observed, nil
}

func podSnapshotRank(pod *corev1.Pod) int {
	if pod.DeletionTimestamp != nil || pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
		return 1
	}
	return 0
}

func observePod(pod *corev1.Pod) domain.ObservedPod {
	observed := domain.ObservedPod{Node: pod.Spec.NodeName, Phase: string(pod.Status.Phase)}
	if owner := metav1.GetControllerOfNoCopy(pod); owner != nil && owner.Kind == "Job" {
		observed.JobUID = string(owner.UID)
	}
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name != jobmanifest.TaskContainerName {
			continue
		}
		if running := status.State.Running; running != nil {
			observed.StartedAt = running.StartedAt.Time
		} else if terminated := status.State.Terminated; terminated != nil {
			observed.StartedAt = terminated.StartedAt.Time
		}
		break
	}
	return observed
}
