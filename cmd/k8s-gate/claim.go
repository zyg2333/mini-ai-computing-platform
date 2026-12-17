package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	batchclient "k8s.io/client-go/kubernetes/typed/batch/v1"
	"k8s.io/client-go/util/retry"
)

type ClaimResult struct {
	Outcome         string    `json:"outcome"`
	StatusCode      int32     `json:"statusCode"`
	Reason          string    `json:"reason"`
	Name            string    `json:"name"`
	UID             types.UID `json:"uid"`
	ResourceVersion string    `json:"resourceVersion"`
}

func CreateOrClaim(ctx context.Context, jobs batchclient.JobInterface, id JobIdentity) (ClaimResult, error) {
	name, err := id.Name()
	if err != nil {
		return ClaimResult{}, err
	}
	job, err := jobs.Create(ctx, shortJob(name, id), metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		job, err = jobs.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return unknown(name, err), err
		}
		outcome := "Conflict"
		if job.DeletionTimestamp != nil {
			outcome = "Terminating"
		} else if id.Matches(job.Labels) {
			outcome = "Claimed"
		}
		return ClaimResult{outcome, http.StatusConflict, "AlreadyExists", name, job.UID, job.ResourceVersion}, nil
	}
	if err != nil {
		return unknown(name, err), err
	}
	return ClaimResult{"Created", http.StatusCreated, "Created", name, job.UID, job.ResourceVersion}, nil
}

func unknown(name string, err error) ClaimResult {
	result := ClaimResult{Outcome: "Unknown", Name: name, Reason: "TransportError"}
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
