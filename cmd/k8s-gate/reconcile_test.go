package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

const expectedJobs = `[
	{"taskID":"42","round":1,"name":"mini-ai-t42-r1","state":"Running"},
	{"taskID":"42","round":2,"name":"mini-ai-t42-r2","state":"Failed"},
	{"taskID":"42","round":3,"name":"mini-ai-t42-r3","state":"Running"}
]`

func TestReconcile(t *testing.T) {
	running := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: "mini-ai-t42-r1", Namespace: namespace, UID: "first", ResourceVersion: "7",
			Labels: JobIdentity{TaskID: "42", Round: 1}.Labels(),
		},
		Status: batchv1.JobStatus{Active: 1},
	}
	other := running.DeepCopy()
	other.Name = "unmanaged"
	delete(other.Labels, managedByLabel)
	complete := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: "mini-ai-t42-r3", Namespace: namespace, UID: "third", ResourceVersion: "16",
			Labels: JobIdentity{TaskID: "42", Round: 3}.Labels(),
		},
		Status: batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}},
	}
	extra := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: "manual", Namespace: namespace, UID: "extra", ResourceVersion: "17",
			Labels: map[string]string{managedByLabel: managedByValue},
		},
		Status: batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}},
	}
	cases := []struct {
		name    string
		listErr error
		want    []ReconcileResult
	}{
		{"full list", nil, []ReconcileResult{
			{Name: "mini-ai-t42-r1", Expected: "Running", Actual: "Running", Outcome: "Match", UID: "first", ResourceVersion: "7"},
			{Name: "mini-ai-t42-r2", Expected: "Failed", Outcome: "Missing"},
			{Name: "mini-ai-t42-r3", Expected: "Running", Actual: "Succeeded", Outcome: "Mismatch", UID: "third", ResourceVersion: "16"},
			{Name: "manual", Actual: "Failed", Outcome: "Extra", UID: "extra", ResourceVersion: "17"},
		}},
		{"list failed", context.DeadlineExceeded, []ReconcileResult{
			{Name: "mini-ai-t42-r1", Expected: "Running", Outcome: "Unknown"},
			{Name: "mini-ai-t42-r2", Expected: "Failed", Outcome: "Unknown"},
			{Name: "mini-ai-t42-r3", Expected: "Running", Outcome: "Unknown"},
		}},
	}
	covered := make(map[string]bool)
	for _, tc := range cases {
		for _, row := range tc.want {
			covered[row.Outcome] = true
		}
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(running, other, complete, extra)
			if tc.listErr != nil {
				client.PrependReactor("list", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
					return true, nil, tc.listErr
				})
			}
			var out bytes.Buffer
			err := Reconcile(t.Context(), client.BatchV1().Jobs(namespace), []byte(expectedJobs), &out)
			t.Logf("%s err=%v", out.String(), err)
			if (err != nil) != (tc.listErr != nil) {
				t.Fatalf("got error %v, want %v", err, tc.listErr)
			}
			var report ReconcileReport
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(report.Results, tc.want) {
				t.Fatalf("got %s, want %+v", out.String(), tc.want)
			}
			actions := client.Actions()
			if len(actions) != 1 || !actions[0].Matches("list", "jobs") || actions[0].GetNamespace() != namespace {
				t.Fatalf("expected a single read-only Job list, got %v", actions)
			}
			opts := actions[0].(ktesting.ListActionImpl).GetListOptions()
			if opts != (metav1.ListOptions{LabelSelector: "mini-ai-platform.io/managed-by=mini-ai-gate"}) {
				t.Fatalf("expected a complete fresh list by manager, got %+v", opts)
			}
		})
	}
	for _, outcome := range []string{"Match", "Missing", "Extra", "Mismatch", "Unknown"} {
		if !covered[outcome] {
			t.Errorf("missing case for %s", outcome)
		}
	}
}

func TestReconcileInconclusiveList(t *testing.T) {
	for _, tc := range []struct {
		name      string
		list      *batchv1.JobList
		wantError bool
	}{
		{"empty", &batchv1.JobList{ListMeta: metav1.ListMeta{ResourceVersion: "51"}}, false},
		{"incomplete", &batchv1.JobList{ListMeta: metav1.ListMeta{Continue: "more"},
			Items: []batchv1.Job{{ObjectMeta: metav1.ObjectMeta{Name: "partial", Labels: map[string]string{managedByLabel: managedByValue}}}}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			client.PrependReactor("list", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
				return true, tc.list, nil
			})
			var out bytes.Buffer
			err := Reconcile(t.Context(), client.BatchV1().Jobs(namespace), []byte(expectedJobs), &out)
			if (err != nil) != tc.wantError {
				t.Errorf("got error %v, wantError %v", err, tc.wantError)
			}
			var report ReconcileReport
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if len(report.Results) != 3 || report.ListResourceVersion != tc.list.ResourceVersion {
				t.Fatalf("unexpected report %s", out.String())
			}
			for _, row := range report.Results {
				if row.Outcome != "Unknown" {
					t.Errorf("inconclusive list produced %+v", row)
				}
			}
		})
	}
}

func TestReconcileRejectsInvalidExpectations(t *testing.T) {
	for _, data := range []string{
		"null", expectedJobs + "[]",
		`[{"taskID":"42","round":1,"name":"mini-ai-t42-r1","state":"Pending"}]`,
		`[{"taskID":"42","name":"mini-ai-t42-r0","state":"Running"}]`,
		`[{"round":1,"name":"mini-ai-t-r1","state":"Running"}]`,
		`[{"taskID":"42","round":-1,"name":"mini-ai-t42-r-1","state":"Running"}]`,
		`[{"taskID":"42","round":1,"name":"mini-ai-t42-r2","state":"Running"}]`,
		`[{"taskID":"42","round":1,"name":"mini-ai-t42-r1","state":"Running"},
		  {"taskID":"42","round":1,"name":"mini-ai-t42-r1","state":"Succeeded"}]`,
	} {
		client := fake.NewSimpleClientset()
		var out bytes.Buffer
		err := Reconcile(t.Context(), client.BatchV1().Jobs(namespace), []byte(data), &out)
		if err == nil || out.Len() != 0 || len(client.Actions()) != 0 {
			t.Errorf("invalid input %s: err=%v report=%s requests=%v", data, err, out.String(), len(client.Actions()))
		}
	}
}

func TestReconcileJobState(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     batchv1.JobStatus
		roundLabel string
		actual     string
		outcome    string
	}{
		{"retrying", batchv1.JobStatus{Active: 1, Failed: 1}, "0", "Running", "Match"},
		{"inactive", batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionFalse}}}, "0", "Inactive", "Mismatch"},
		{"different owner", batchv1.JobStatus{Active: 1}, "1", "Running", "Mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			labels := JobIdentity{TaskID: "42", Round: 0}.Labels()
			labels[roundLabel] = tc.roundLabel
			job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "mini-ai-t42-r0", Namespace: namespace, Labels: labels}, Status: tc.status}
			jobs := fake.NewSimpleClientset(job).BatchV1().Jobs(namespace)
			input := []byte(`[{"taskID":"42","round":0,"name":"mini-ai-t42-r0","state":"Running"}]`)
			var out bytes.Buffer
			if err := Reconcile(t.Context(), jobs, input, &out); err != nil {
				t.Fatal(err)
			}
			var report ReconcileReport
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if len(report.Results) != 1 || report.Results[0].Outcome != tc.outcome || report.Results[0].Actual != tc.actual || report.Results[0].OwnershipMismatch != (tc.roundLabel != "0") {
				t.Fatalf("got %s, want %s %s", out.String(), tc.actual, tc.outcome)
			}
		})
	}
}
