package main

import (
	"bytes"
	"maps"
	"os"
	"strings"
	"testing"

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
	id := JobIdentity{TaskID: "6681de48-9bf7-4fb4-a16c-6be2c2ed9eab", Round: 1}
	name, err := id.Name()
	if err != nil {
		t.Fatal(err)
	}
	var job batchv1.Job
	manifest := bytes.ReplaceAll(template, []byte("__TASK_ID__"), []byte(id.TaskID))
	if _, _, err := scheme.Codecs.UniversalDeserializer().Decode(manifest, nil, &job); err != nil {
		t.Fatal(err)
	}
	if job.Name != name || !id.Matches(job.Labels) || !id.Matches(job.Spec.Template.Labels) {
		t.Fatalf("expected %s with labels %v on Job and Pod, got %s %v %v",
			name, id.Labels(), job.Name, job.Labels, job.Spec.Template.Labels)
	}

	// Both experiments depend on the same preloaded image and GPU nodes.
	// Their commands and durations may legitimately differ.
	jobs := fake.NewSimpleClientset().BatchV1().Jobs(namespace)
	if _, err := CreateOrClaim(t.Context(), jobs, id); err != nil {
		t.Fatal(err)
	}
	created, err := jobs.Get(t.Context(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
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
	id := JobIdentity{TaskID: "42", Round: 7}
	name, err := id.Name()
	if err != nil || name != "mini-ai-t42-r7" {
		t.Fatalf("got %q, %v", name, err)
	}

	id.TaskID = strings.Repeat("1", 51)
	if name, err := id.Name(); err != nil || len(name) != 63 {
		t.Fatalf("63-character name: got %q, %v", name, err)
	}
	id.TaskID += "2"
	if name, err := id.Name(); err == nil || name != "" {
		t.Fatalf("64-character name must fail without truncation, got %q, %v", name, err)
	}
}

func TestJobOwnership(t *testing.T) {
	id := JobIdentity{TaskID: "42", Round: 7}
	labels := map[string]string{
		"mini-ai-platform.io/managed-by": "mini-ai-gate",
		"mini-ai-platform.io/task-id":    "42",
		"mini-ai-platform.io/round":      "7",
	}
	if got := id.Labels(); !maps.Equal(got, labels) {
		t.Fatalf("got labels %v, want %v", got, labels)
	}
	labels["batch.kubernetes.io/job-name"] = "mini-ai-t42-r7"
	if !id.Matches(labels) {
		t.Fatal("additional Kubernetes labels must not change ownership")
	}
	for key := range id.Labels() {
		changed := maps.Clone(labels)
		delete(changed, key)
		if id.Matches(changed) {
			t.Errorf("accepted missing %s", key)
		}
		changed[key] = "other"
		if id.Matches(changed) {
			t.Errorf("accepted conflicting %s", key)
		}
	}
}
