package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	batchclient "k8s.io/client-go/kubernetes/typed/batch/v1"
	"k8s.io/client-go/util/retry"
)

type ClaimOutcome string

const (
	created     ClaimOutcome = "Created"
	claimed     ClaimOutcome = "Claimed"
	conflict    ClaimOutcome = "Conflict"
	terminating ClaimOutcome = "Terminating"
	unknown     ClaimOutcome = "Unknown"
)

type ClaimResult struct {
	Outcome         ClaimOutcome `json:"outcome"`
	StatusCode      int32        `json:"statusCode"`
	Reason          string       `json:"reason"`
	Name            string       `json:"name"`
	UID             types.UID    `json:"uid"`
	ResourceVersion string       `json:"resourceVersion"`
}

// CreateOrClaim makes a single create attempt. Only AlreadyExists permits
// reading the current owner. A failed read never justifies a second create.
func CreateOrClaim(ctx context.Context, jobs batchclient.JobInterface, id JobIdentity) (ClaimResult, error) {
	name, err := id.Name()
	if err != nil {
		return ClaimResult{}, err
	}
	job, err := jobs.Create(ctx, shortJob(name, id), metav1.CreateOptions{})
	if err == nil {
		return ClaimResult{
			Outcome: created, Reason: "Created", Name: name,
			UID: job.UID, ResourceVersion: job.ResourceVersion,
		}, nil
	}
	result := claimError(name, err)
	if !apierrors.IsAlreadyExists(err) {
		return result, err
	}
	job, err = jobs.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return claimError(name, err), fmt.Errorf("read %s after AlreadyExists: %w", name, err)
	}
	result.UID, result.ResourceVersion = job.UID, job.ResourceVersion
	switch {
	case job.DeletionTimestamp != nil:
		result.Outcome = terminating
	case !id.Matches(job.Labels):
		result.Outcome = conflict
	default:
		result.Outcome = claimed
	}
	return result, nil
}

func claimError(name string, err error) ClaimResult {
	result := ClaimResult{Outcome: unknown, Name: name, Reason: "TransportError"}
	var status apierrors.APIStatus
	if errors.As(err, &status) {
		result.StatusCode = status.Status().Code
		result.Reason = string(status.Status().Reason)
	} else if e, ok := errors.AsType[net.Error](err); ok && e.Timeout() {
		result.Reason = "Timeout"
	}
	return result
}

// ReleaseHold is a separate fixture cleanup step. A normal claim never writes
// to an existing job, even if it sees the gate's test finalizer.
func ReleaseHold(ctx context.Context, jobs batchclient.JobInterface, id JobIdentity, uid types.UID) error {
	const hold = "mini-ai-platform.io/gate-hold"
	name, err := id.Name()
	if err != nil {
		return err
	}
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		job, err := jobs.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if uid == "" || job.UID != uid || !id.Matches(job.Labels) || job.DeletionTimestamp == nil {
			return fmt.Errorf("refusing to release hold: %s is not the terminating fixture with UID %s", name, uid)
		}
		if !slices.Contains(job.Finalizers, hold) {
			return nil
		}
		job.Finalizers = slices.DeleteFunc(job.Finalizers, func(f string) bool { return f == hold })
		// Update carries the UID and resourceVersion from the verified read.
		_, err = jobs.Update(ctx, job, metav1.UpdateOptions{})
		return err
	})
}

func shortJob(name string, id JobIdentity) *batchv1.Job {
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: id.Labels()},
		Spec: batchv1.JobSpec{
			BackoffLimit: new(int32(0)),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: id.Labels()},
				Spec: corev1.PodSpec{
					NodeSelector:  map[string]string{"mini-ai-platform.io/gpu-node": "true"},
					RestartPolicy: corev1.RestartPolicyNever,
					Containers: []corev1.Container{{
						Name:            "short",
						Image:           "busybox@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5",
						ImagePullPolicy: corev1.PullNever,
						Command:         []string{"sleep", "5"},
					}},
				},
			},
		},
	}
}
