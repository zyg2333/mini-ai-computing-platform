package k8s

import (
	"context"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
)

func (o *Observer) deleteJob(identity jobmanifest.Identity, job *batchv1.Job) error {
	// The same UID can be relabeled after observation. Bind the delete to
	// the version whose ownership passed validation, just like the patch.
	preconditions := &metav1.Preconditions{UID: &job.UID}
	if job.ResourceVersion != "" {
		preconditions.ResourceVersion = &job.ResourceVersion
	}
	ctx, cancel := context.WithTimeout(o.ctx, requestTimeout)
	err := o.jobs.Delete(ctx, identity.Name, metav1.DeleteOptions{
		PropagationPolicy: new(metav1.DeletePropagationForeground),
		Preconditions:     preconditions,
	})
	cancel()
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return o.removeProtection(identity, job)
}

func (o *Observer) directList(name string, selector labels.Selector) (*batchv1.Job, []*corev1.Pod, error) {
	opts := metav1.ListOptions{LabelSelector: selector.String()}
	ctx, cancel := context.WithTimeout(o.ctx, requestTimeout)
	jobs, err := o.jobs.List(ctx, opts)
	cancel()
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel = context.WithTimeout(o.ctx, requestTimeout)
	pods, err := o.pods.List(ctx, opts)
	cancel()
	if err != nil {
		return nil, nil, err
	}
	if len(jobs.Items) == 0 && len(pods.Items) == 0 {
		// A changed manager or task label hides the Job from both the
		// informer and the lists. Check its name before releasing quota.
		job, err := o.getJob(name)
		if apierrors.IsNotFound(err) {
			return nil, nil, nil
		}
		return job, nil, err
	}
	var job *batchv1.Job
	for i := range jobs.Items {
		// Prefer the expected name. A different name alone must still be
		// reported as a conflict, never as an empty list.
		job = &jobs.Items[i]
		if job.Name == name {
			break
		}
	}
	observed := make([]*corev1.Pod, len(pods.Items))
	for i := range pods.Items {
		observed[i] = &pods.Items[i]
	}
	return job, observed, nil
}
