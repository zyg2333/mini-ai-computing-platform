package jobmanifest_test

import (
	"maps"
	"math"
	"slices"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	"k8s.io/apimachinery/pkg/util/yaml"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
)

func TestCustomParameters(t *testing.T) {
	task := jobmanifest.Task{
		ID: "3f2b8c1e-7a4d-4e6b-9c0f-1d2e3f4a5b6c", Round: 7, RequestedGPUs: 8, Name: "1.0",
	}
	params := jobmanifest.Parameters{
		ManagedBy: "demo-owner", Namespace: "demo-ns", RunSeconds: 15,
		Image: "busybox:1.37", ImagePullPolicy: "IfNotPresent",
	}
	job, err := jobmanifest.NewJob(task, params, jobmanifest.Managed)
	if err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, j *batchv1.Job) {
		t.Helper()
		if j.Name != "mini-ai-t3f2b8c1e-7a4d-4e6b-9c0f-1d2e3f4a5b6c-r7" || j.Namespace != "demo-ns" {
			t.Errorf("unexpected Job %s/%s", j.Namespace, j.Name)
		}
		want := map[string]string{
			"mini-ai-platform.io/managed-by": "demo-owner",
			"mini-ai-platform.io/task-id":    "3f2b8c1e-7a4d-4e6b-9c0f-1d2e3f4a5b6c",
			"mini-ai-platform.io/round":      "7",
		}
		if !maps.Equal(j.Labels, want) || !maps.Equal(j.Spec.Template.Labels, want) {
			t.Errorf("unexpected labels: Job %v, Pod %v", j.Labels, j.Spec.Template.Labels)
		}
		if j.Annotations["mini-ai-platform.io/task-name"] != "1.0" {
			t.Errorf("unexpected annotations: %v", j.Annotations)
		}
		if j.Spec.ActiveDeadlineSeconds == nil || *j.Spec.ActiveDeadlineSeconds != 75 {
			t.Error("expected a 75 second deadline")
		}
		if len(j.Spec.Template.Spec.Containers) != 1 {
			t.Fatal("expected one container")
		}
		c := j.Spec.Template.Spec.Containers[0]
		if c.Image != "busybox:1.37" || c.ImagePullPolicy != "IfNotPresent" || !slices.Equal(c.Command, []string{"sleep", "15"}) {
			t.Errorf("unexpected workload: %s %s %q", c.Image, c.ImagePullPolicy, c.Command)
		}
	}
	t.Run("object", func(t *testing.T) { check(t, job) })
	t.Run("YAML", func(t *testing.T) {
		data, err := jobmanifest.MarshalYAML(job)
		if err != nil {
			t.Fatal(err)
		}
		var decoded batchv1.Job
		if err := yaml.Unmarshal(data, &decoded); err != nil {
			t.Fatal(err)
		}
		check(t, &decoded)
	})
}

func TestInvalidInputsReturnNoJob(t *testing.T) {
	type input struct {
		jobmanifest.Task
		jobmanifest.Parameters
		jobmanifest.Form
	}
	for _, tc := range []struct {
		name   string
		change func(*input)
	}{
		{"zero round", func(i *input) { i.Round = 0 }},
		{"zero GPUs", func(i *input) { i.RequestedGPUs = 0 }},
		{"zero seconds", func(i *input) { i.RunSeconds = 0 }},
		{"uppercase UUID", func(i *input) { i.ID = "9D58a71a-76d6-49c9-8144-74a9054e33b6" }},
		{"not UUID", func(i *input) { i.ID = "42" }},
		{"UUID v1", func(i *input) { i.ID = "9d58a71a-76d6-19c9-8144-74a9054e33b6" }},
		{"wrong variant", func(i *input) { i.ID = "9d58a71a-76d6-49c9-c144-74a9054e33b6" }},
		{"empty image", func(i *input) { i.Image = "" }},
		{"unknown policy", func(i *input) { i.ImagePullPolicy = "Sometimes" }},
		{"deadline overflow", func(i *input) { i.RunSeconds = math.MaxInt64 }},
		{"empty name", func(i *input) { i.Name = "" }},
		{"invalid owner", func(i *input) { i.ManagedBy = "demo owner" }},
		{"invalid namespace", func(i *input) { i.Namespace = "Demo" }},
		{"long job name", func(i *input) { i.Round = 100_000_000_000_000_000 }},
		{"unknown form", func(i *input) { i.Form = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := input{
				Task:       jobmanifest.Task{ID: "9d58a71a-76d6-49c9-8144-74a9054e33b6", Round: 1, RequestedGPUs: 1, Name: "demo"},
				Parameters: jobmanifest.DefaultParameters(),
				Form:       jobmanifest.Managed,
			}
			tc.change(&in)
			if job, err := jobmanifest.NewJob(in.Task, in.Parameters, in.Form); err == nil || job != nil {
				t.Errorf("expected error and nil Job, got err=%v, job present=%t", err, job != nil)
			}
		})
	}
}
