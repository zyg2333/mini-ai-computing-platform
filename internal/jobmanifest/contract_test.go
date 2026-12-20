package jobmanifest_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func readGolden(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func checkLabels(t *testing.T, job *batchv1.Job, want map[string]string) {
	t.Helper()
	if !maps.Equal(job.Labels, want) || !maps.Equal(job.Spec.Template.Labels, want) {
		t.Errorf("unexpected labels: Job %v, Pod %v, want %v", job.Labels, job.Spec.Template.Labels, want)
	}
}

func onlyContainer(t *testing.T, job *batchv1.Job) corev1.Container {
	t.Helper()
	containers := job.Spec.Template.Spec.Containers
	if len(containers) != 1 {
		t.Fatalf("got %d containers, want 1", len(containers))
	}
	return containers[0]
}

// Check the reviewed file independently of the mapping and its constants.
func TestManagedGoldenFields(t *testing.T) {
	data := readGolden(t, "testdata/S2.yaml")
	var job batchv1.Job
	if err := yaml.UnmarshalStrict(data, &job); err != nil {
		t.Fatal(err)
	}
	if job.APIVersion != "batch/v1" || job.Kind != "Job" || job.Namespace != "mini-ai-platform" ||
		job.Name != "mini-ai-t9d58a71a-76d6-49c9-8144-74a9054e33b6-r1" || len(job.Name) != 48 || job.GenerateName != "" {
		t.Errorf("unexpected Job identity: %s %s %s/%s generateName=%q", job.APIVersion, job.Kind, job.Namespace, job.Name, job.GenerateName)
	}
	checkLabels(t, &job, map[string]string{
		"mini-ai-platform.io/managed-by": "mini-ai-platform",
		"mini-ai-platform.io/task-id":    "9d58a71a-76d6-49c9-8144-74a9054e33b6",
		"mini-ai-platform.io/round":      "1",
	})
	template := job.Spec.Template
	if !maps.Equal(job.Annotations, map[string]string{"mini-ai-platform.io/task-name": "训练 甲"}) || len(template.Annotations) != 0 {
		t.Errorf("unexpected annotations: Job %v, Pod %v", job.Annotations, template.Annotations)
	}
	if !slices.Equal(job.Finalizers, []string{"mini-ai-platform.io/result-sync"}) {
		t.Errorf("unexpected finalizers: %v", job.Finalizers)
	}
	spec := job.Spec
	if spec.ActiveDeadlineSeconds == nil || *spec.ActiveDeadlineSeconds != 120 ||
		spec.TTLSecondsAfterFinished == nil || *spec.TTLSecondsAfterFinished != 300 ||
		spec.BackoffLimit == nil || *spec.BackoffLimit != 0 {
		t.Error("expected deadline 120s, TTL 300s and backoff limit 0")
	}
	pod := template.Spec
	if pod.TerminationGracePeriodSeconds == nil || *pod.TerminationGracePeriodSeconds != 5 || pod.RestartPolicy != "Never" {
		t.Error("expected termination grace 5s and restart policy Never")
	}
	if !maps.Equal(pod.NodeSelector, map[string]string{"mini-ai-platform.io/gpu-node": "true"}) ||
		pod.NodeName != "" || pod.Affinity != nil || len(pod.Tolerations) != 0 {
		t.Error("only the GPU node selector should constrain placement")
	}
	c := onlyContainer(t, &job)
	if c.Name != "task" || !slices.Equal(c.Command, []string{"sleep", "60"}) || c.ImagePullPolicy != "Never" ||
		c.Image != "busybox@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5" {
		t.Errorf("unexpected workload: %s %s %s %q", c.Name, c.Image, c.ImagePullPolicy, c.Command)
	}
	request := c.Resources.Requests["nvidia.com/gpu"]
	limit := c.Resources.Limits["nvidia.com/gpu"]
	if request.CmpInt64(2) != 0 || limit.CmpInt64(2) != 0 {
		t.Errorf("GPU request %s, limit %s, want 2 each", request.String(), limit.String())
	}
}

func TestGoldenTaskNameIsAString(t *testing.T) {
	decodeName := func(data []byte) any {
		t.Helper()
		raw, err := yaml.ToJSON(data)
		if err != nil {
			t.Fatal(err)
		}
		var job map[string]any
		if err := json.Unmarshal(raw, &job); err != nil {
			t.Fatal(err)
		}
		name, found, err := unstructured.NestedFieldNoCopy(job, "metadata", "annotations", "mini-ai-platform.io/task-name")
		if err != nil || !found {
			t.Fatalf("missing task name: %v", err)
		}
		return name
	}
	data := readGolden(t, "testdata/S3.yaml")
	if got := decodeName(data); got != "no" {
		t.Errorf("expected string no, got %T(%v)", got, got)
	}
	// YAML 1.1 must reject the unquoted control as a string.
	unquoted := bytes.Replace(data, []byte(`task-name: "no"`), []byte("task-name: no"), 1)
	if got := decodeName(unquoted); got != false {
		t.Errorf("expected unquoted no to decode as boolean false, got %T(%v)", got, got)
	}
}
