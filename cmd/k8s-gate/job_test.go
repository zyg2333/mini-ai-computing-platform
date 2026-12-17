package main

import (
	"bytes"
	"maps"
	"os"
	"strings"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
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
