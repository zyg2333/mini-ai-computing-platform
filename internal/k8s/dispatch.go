package k8s

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	utilnet "k8s.io/apimachinery/pkg/util/net"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
)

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
	identity, err := jobmanifest.NewIdentity(id, 1, params.ManagedBy)
	if err != nil {
		o.cfg.Logger.WarnContext(o.ctx, "ignoring invalid task label", "task", id, "error", err)
		return nil
	}
	var observation domain.TaskObservation
	job, err := o.jobCache.Get(identity.Name)
	if err == nil {
		observation.Job, observation.JobConflict = observeJob(identity, job)
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	pods, err := o.podCache.List(labels.SelectorFromSet(labels.Set{managedByLabel: params.ManagedBy, taskIDLabel: id}))
	if err != nil {
		return err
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
	action, err := o.sync.SyncTask(o.ctx, id, observation)
	if err != nil || action.CreateJob == nil {
		return err
	}
	task := action.CreateJob
	if task.RequestedGPUs > math.MaxInt {
		return fmt.Errorf("GPU request for %s exceeds platform integer range", id)
	}
	desired, err := jobmanifest.NewJob(jobmanifest.Task{
		ID: task.ID, Name: task.Name, Round: task.Round, RequestedGPUs: int(task.RequestedGPUs),
	}, params, jobmanifest.Managed)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(o.ctx, requestTimeout)
	job, err = o.jobs.Create(ctx, desired, metav1.CreateOptions{})
	cancel()
	if apierrors.IsAlreadyExists(err) || apierrors.IsTimeout(err) || apierrors.IsServerTimeout(err) || utilnet.IsTimeout(err) {
		// Creation may have succeeded. A direct read gets its own deadline,
		// including when the create context has already expired.
		readCtx, stop := context.WithTimeout(o.ctx, requestTimeout)
		job, err = o.jobs.Get(readCtx, desired.Name, metav1.GetOptions{})
		stop()
	}
	if err != nil {
		return err
	}
	observation.Job, observation.JobConflict = observeJob(identity, job)
	_, err = o.sync.SyncTask(o.ctx, id, observation)
	return err
}

func observeJob(identity jobmanifest.Identity, job *batchv1.Job) (*domain.ObservedJob, error) {
	if job.Name != identity.Name || !matchesOwnership(identity.Labels, job.Labels) || job.UID == "" {
		return nil, fmt.Errorf("unexpected identity for Job %s (name %s, UID %s)", identity.Name, job.Name, job.UID)
	}
	return &domain.ObservedJob{Round: 1, UID: string(job.UID), Deleting: job.DeletionTimestamp != nil}, nil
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
