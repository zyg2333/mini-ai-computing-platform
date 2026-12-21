package main

import (
	"maps"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/k8s"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The gate's short-lived fixture has ownership labels but no result-sync hold.
func shortJob(id jobmanifest.Identity) *batchv1.Job {
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: id.Name, Namespace: namespace, Labels: id.Labels},
		Spec: batchv1.JobSpec{
			BackoffLimit: new(int32(0)),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: maps.Clone(id.Labels)},
				Spec: corev1.PodSpec{
					NodeSelector:  map[string]string{k8s.GPUNodeLabel: "true"},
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
