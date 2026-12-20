package jobmanifest_test

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
)

// Regenerate explicitly with go test ./internal/jobmanifest -run '^TestGoldenJobs$' -update.
// Review all three diffs against the field mapping before committing.
var update = flag.Bool("update", false, "rewrite Job YAML golden files")

const sampleTaskID = "9d58a71a-76d6-49c9-8144-74a9054e33b6"

var samples = []struct {
	id   string
	form jobmanifest.Form
	task jobmanifest.Task
}{
	{"S1", jobmanifest.Standalone, jobmanifest.Task{ID: sampleTaskID, Round: 1, RequestedGPUs: 4, Name: "resnet-demo"}},
	{"S2", jobmanifest.Managed, jobmanifest.Task{ID: sampleTaskID, Round: 1, RequestedGPUs: 2, Name: "训练 甲"}},
	{"S3", jobmanifest.Managed, jobmanifest.Task{ID: sampleTaskID, Round: 1, RequestedGPUs: 1, Name: "no"}},
}

func render(t *testing.T, task jobmanifest.Task, form jobmanifest.Form) []byte {
	t.Helper()
	job, err := jobmanifest.NewJob(task, jobmanifest.DefaultParameters(), form)
	if err != nil {
		t.Fatal(err)
	}
	data, err := jobmanifest.MarshalYAML(job)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestGoldenJobs(t *testing.T) {
	checkGoldenJobs(t, *update)
}

func checkGoldenJobs(t *testing.T, rewrite bool) {
	t.Helper()
	for _, sample := range samples {
		t.Run(sample.id, func(t *testing.T) {
			data := render(t, sample.task, sample.form)
			path := "testdata/" + sample.id + ".yaml"
			if rewrite {
				if err := os.WriteFile(path, data, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(data, readGolden(t, path)) {
				t.Errorf("generated Job differs from %s:\n%s", path, data)
			}
		})
	}
}

func TestGoldenJobsInFreshProcess(t *testing.T) {
	// Comparing both runs to the same files also checks cross-process determinism.
	checkGoldenJobs(t, false)
	cmd := exec.Command(os.Args[0], "-test.run=^TestGoldenJobs$")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("golden comparison in fresh process: %v\n%s", err, output)
	}
}

func TestJobForms(t *testing.T) {
	for _, sample := range samples {
		t.Run(sample.id, func(t *testing.T) {
			decode := func(form jobmanifest.Form) map[string]any {
				t.Helper()
				data := render(t, sample.task, form)
				var obj map[string]any
				if err := yaml.UnmarshalStrict(data, &obj); err != nil {
					t.Fatal(err)
				}
				if _, ok := obj["status"]; ok || bytes.Contains(data, []byte("creationTimestamp:")) {
					t.Error("manifest includes server-assigned fields")
				}
				return obj
			}
			managed, standalone := decode(jobmanifest.Managed), decode(jobmanifest.Standalone)
			const managedByKey = "mini-ai-platform.io/managed-by"
			for _, path := range [][]string{{"metadata", "labels"}, {"spec", "template", "metadata", "labels"}} {
				key := append(path, managedByKey)
				if value, _, err := unstructured.NestedString(managed, key...); err != nil || value != "mini-ai-platform" {
					t.Fatalf("unexpected owner at %v: %q, %v", path, value, err)
				}
				unstructured.RemoveNestedField(managed, key...)
			}
			finalizers, _, err := unstructured.NestedStringSlice(managed, "metadata", "finalizers")
			if err != nil || !slices.Equal(finalizers, []string{"mini-ai-platform.io/result-sync"}) {
				t.Fatalf("unexpected finalizers: %v, %v", finalizers, err)
			}
			unstructured.RemoveNestedField(managed, "metadata", "finalizers")
			if !reflect.DeepEqual(managed, standalone) {
				t.Errorf("other differences between normalized managed Job %v and standalone %v", managed, standalone)
			}
		})
	}
}
