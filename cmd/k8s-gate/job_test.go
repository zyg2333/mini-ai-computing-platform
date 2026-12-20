package main

import (
	"bytes"
	"maps"
	"os"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/k8s"

	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
)

// The independent kubectl fixture must exercise the same identity as the gate.
func TestWatchJobIdentity(t *testing.T) {
	template, err := os.ReadFile("../../deploy/kind/manifests/watch.yaml.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	id, err := jobmanifest.NewIdentity(taskID, 1, managedByValue)
	if err != nil {
		t.Fatal(err)
	}
	var job batchv1.Job
	manifest := bytes.ReplaceAll(template, []byte("__TASK_ID__"), []byte(taskID))
	if _, _, err := scheme.Codecs.UniversalDeserializer().Decode(manifest, nil, &job); err != nil {
		t.Fatal(err)
	}
	if job.Name != id.Name || !maps.Equal(id.Labels, job.Labels) || !maps.Equal(id.Labels, job.Spec.Template.Labels) {
		t.Fatalf("expected %s with labels %v on Job and Pod, got %s %v %v",
			id.Name, id.Labels, job.Name, job.Labels, job.Spec.Template.Labels)
	}

	// Both experiments depend on the same preloaded image and GPU nodes.
	// Their commands and durations may legitimately differ.
	jobs := fake.NewSimpleClientset().BatchV1().Jobs(namespace)
	if _, err := k8s.CreateOrClaim(t.Context(), jobs, shortJob(id)); err != nil {
		t.Fatal(err)
	}
	created, err := jobs.Get(t.Context(), id.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(created.Finalizers) != 0 || !maps.Equal(created.Labels, job.Labels) || !maps.Equal(created.Spec.Template.Labels, job.Spec.Template.Labels) {
		t.Fatalf("unexpected gate Job labels %v, Pod labels %v or finalizers %v", created.Labels, created.Spec.Template.Labels, created.Finalizers)
	}
	got, want := created.Spec.Template.Spec, job.Spec.Template.Spec
	if !maps.Equal(got.NodeSelector, want.NodeSelector) {
		t.Errorf("claim node selector %v differs from watch %v", got.NodeSelector, want.NodeSelector)
	}
	if len(got.Containers) != 1 || len(want.Containers) != 1 {
		t.Fatal("expected one container in each short Job")
	}
	a, b := got.Containers[0], want.Containers[0]
	if a.Image != b.Image || a.ImagePullPolicy != b.ImagePullPolicy {
		t.Errorf("claim image %s (%s) differs from watch %s (%s)", a.Image, a.ImagePullPolicy, b.Image, b.ImagePullPolicy)
	}
}

func TestJobName(t *testing.T) {
	id, err := jobmanifest.NewIdentity(taskID, 1_000_000_000_000_000, managedByValue)
	if err != nil || len(id.Name) != 63 {
		t.Fatalf("63-character name: got %q, %v", id.Name, err)
	}
	id, err = jobmanifest.NewIdentity(taskID, 10_000_000_000_000_000, managedByValue)
	if err == nil || id.Name != "" {
		t.Fatalf("64-character name must fail without truncation, got %q, %v", id.Name, err)
	}
}
