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
	ctx, cancel := context.WithTimeout(o.ctx, requestTimeout)
	err := o.jobs.Delete(ctx, identity.Name, metav1.DeleteOptions{
		PropagationPolicy: new(metav1.DeletePropagationForeground),
		Preconditions:     &metav1.Preconditions{UID: &job.UID},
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
	defer cancel()
	pods, err := o.pods.List(ctx, opts)
	if err != nil {
		return nil, nil, err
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
