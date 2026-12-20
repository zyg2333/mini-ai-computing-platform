package k8s

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

const (
	namespace      = "mini-ai-gate"
	managedByValue = "mini-ai-gate"
	testTaskID     = "6681de48-9bf7-4fb4-a16c-6be2c2ed9eab"
	testPrefix     = "mini-ai-t" + testTaskID + "-r"
)

func testIdentity(t *testing.T, round int64) jobmanifest.Identity {
	t.Helper()
	id, err := jobmanifest.NewIdentity(testTaskID, round, managedByValue)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

const expectedJobs = `[
	{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":1,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r1","state":"Running"},
	{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":2,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r2","state":"Failed"},
	{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":3,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r3","state":"Running"}
]`

func reconcileReport(t *testing.T, client *fake.Clientset, input string, wantError bool) ReconcileReport {
	t.Helper()
	var out bytes.Buffer
	err := Reconcile(t.Context(), client.BatchV1().Jobs(namespace), managedByValue, []byte(input), &out)
	t.Logf("%s err=%v", out.String(), err)
	if (err != nil) != wantError {
		t.Fatalf("got error %v, wantError %v", err, wantError)
	}
	var report ReconcileReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	return report
}

func TestReconcile(t *testing.T) {
	running := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: testPrefix + "1", Namespace: namespace, UID: "first", ResourceVersion: "7",
			Labels: testIdentity(t, 1).Labels,
		},
		Status: batchv1.JobStatus{Active: 1},
	}
	other := running.DeepCopy()
	other.Name = "unmanaged"
	delete(other.Labels, managedByLabel)
	complete := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: testPrefix + "3", Namespace: namespace, UID: "third", ResourceVersion: "16",
			Labels: testIdentity(t, 3).Labels,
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
	unknown := []ReconcileResult{
		{Name: testPrefix + "1", Expected: "Running", Outcome: "Unknown"},
		{Name: testPrefix + "2", Expected: "Failed", Outcome: "Unknown"},
		{Name: testPrefix + "3", Expected: "Running", Outcome: "Unknown"},
	}
	cases := []struct {
		name    string
		listErr error
		want    []ReconcileResult
	}{
		{"full list", nil, []ReconcileResult{
			{Name: testPrefix + "1", Expected: "Running", Actual: "Running", Outcome: "Match", UID: "first", ResourceVersion: "7"},
			{Name: testPrefix + "2", Expected: "Failed", Outcome: "Missing"},
			{Name: testPrefix + "3", Expected: "Running", Actual: "Succeeded", Outcome: "Mismatch", UID: "third", ResourceVersion: "16"},
			{Name: "manual", Actual: "Failed", Outcome: "Extra", UID: "extra", ResourceVersion: "17"},
		}},
		{"timeout", context.DeadlineExceeded, unknown},
		{"410 expired", apierrors.NewResourceExpired("list expired"), unknown},
		{"503 unavailable", apierrors.NewServiceUnavailable("API unavailable"), unknown},
	}
	covered := make(map[ReconcileOutcome]bool)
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
			report := reconcileReport(t, client, expectedJobs, tc.listErr != nil)
			if !slices.Equal(report.Results, tc.want) {
				t.Fatalf("got %+v, want %+v", report.Results, tc.want)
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
	for _, outcome := range []ReconcileOutcome{reconcileMatch, reconcileMissing, reconcileExtra, reconcileMismatch, reconcileUnknown} {
		if !covered[outcome] {
			t.Errorf("missing case for %s", outcome)
		}
	}
}

func TestReconcileEmptyManagedList(t *testing.T) {
	const input = `[{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":1,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r1","state":"Running"}]`
	for _, tc := range []struct {
		manager string
		want    []ReconcileResult
	}{
		{"another-manager", []ReconcileResult{
			{Name: testPrefix + "1", Expected: "Running", Outcome: "Unknown"},
		}},
		{"mini-ai-gate", []ReconcileResult{
			{Name: testPrefix + "1", Expected: "Running", Outcome: "Missing"},
			{Name: "manual", Actual: "Running", Outcome: "Extra"},
		}},
	} {
		t.Run(tc.manager, func(t *testing.T) {
			manual := &batchv1.Job{
				ObjectMeta: metav1.ObjectMeta{Name: "manual", Namespace: namespace, Labels: map[string]string{managedByLabel: tc.manager}},
				Status:     batchv1.JobStatus{Active: 1},
			}
			report := reconcileReport(t, fake.NewSimpleClientset(manual), input, false)
			if !slices.Equal(report.Results, tc.want) {
				t.Fatalf("got %+v, want %+v", report.Results, tc.want)
			}
		})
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
			report := reconcileReport(t, client, expectedJobs, tc.wantError)
			if len(report.Results) != 3 || report.ListResourceVersion != tc.list.ResourceVersion {
				t.Fatalf("unexpected report %+v", report)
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
		`[{"taskID":"42","round":1,"name":"mini-ai-t42-r1","state":"Running"}]`,
		`[{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":0,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r0","state":"Running"}]`,
		`[{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":1,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r1","state":"Pending"}]`,
		`[{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r0","state":"Running"}]`,
		`[{"round":1,"name":"mini-ai-t-r1","state":"Running"}]`,
		`[{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":-1,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r-1","state":"Running"}]`,
		`[{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":1,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r2","state":"Running"}]`,
		`[{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":1,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r1","state":"Running"},
		  {"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":1,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r1","state":"Succeeded"}]`,
	} {
		client := fake.NewSimpleClientset()
		var out bytes.Buffer
		err := Reconcile(t.Context(), client.BatchV1().Jobs(namespace), managedByValue, []byte(data), &out)
		if err == nil || out.Len() != 0 || len(client.Actions()) != 0 {
			t.Errorf("invalid input %s: err=%v report=%s requests=%v", data, err, out.String(), len(client.Actions()))
		}
	}
}

func TestReconcileJobState(t *testing.T) {
	condition := func(kind batchv1.JobConditionType) batchv1.JobStatus {
		return batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: kind, Status: corev1.ConditionTrue}}}
	}
	for _, tc := range []struct {
		name    string
		status  batchv1.JobStatus
		actual  JobState
		outcome ReconcileOutcome
	}{
		{"retrying", batchv1.JobStatus{Active: 1, Failed: 1}, "Running", "Match"},
		{"inactive", batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionFalse}}}, "Inactive", "Mismatch"},
		{"failure target is not terminal", condition(batchv1.JobFailureTarget), "Inactive", "Mismatch"},
		{"success criteria met is not terminal", condition(batchv1.JobSuccessCriteriaMet), "Inactive", "Mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			labels := testIdentity(t, 1).Labels
			job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: testPrefix + "1", Namespace: namespace, Labels: labels}, Status: tc.status}
			const input = `[{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":1,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r1","state":"Running"}]`
			report := reconcileReport(t, fake.NewSimpleClientset(job), input, false)
			if len(report.Results) != 1 || report.Results[0].Outcome != tc.outcome || report.Results[0].Actual != tc.actual {
				t.Fatalf("got %+v, want %s %s", report.Results, tc.actual, tc.outcome)
			}
		})
	}
}

func TestReconcileDifferentOwner(t *testing.T) {
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: testPrefix + "1", Namespace: namespace, UID: "other",
			Labels: testIdentity(t, 2).Labels,
		},
		Status: batchv1.JobStatus{Active: 1},
	}
	const input = `[{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":1,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r1","state":"Running"}]`
	report := reconcileReport(t, fake.NewSimpleClientset(job), input, false)
	want := []ReconcileResult{
		{Name: job.Name, Expected: "Running", Outcome: "Missing", OwnershipMismatch: true},
		{Name: job.Name, Actual: "Running", Outcome: "Extra", OwnershipMismatch: true, UID: "other"},
	}
	if !slices.Equal(report.Results, want) {
		t.Fatalf("different identity with same state: got %+v, want %+v", report.Results, want)
	}
}

func TestReconcileDeletingJob(t *testing.T) {
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: testPrefix + "1", Namespace: namespace, UID: "deleting",
			Labels:            testIdentity(t, 1).Labels,
			DeletionTimestamp: new(metav1.Now()), Finalizers: []string{"mini-ai-platform.io/gate-hold"},
		},
		Status: batchv1.JobStatus{Active: 1},
	}
	const input = `[{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":1,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r1","state":"Running"}]`
	report := reconcileReport(t, fake.NewSimpleClientset(job), input, false)
	want := ReconcileResult{Name: job.Name, Expected: "Running", Actual: "Terminating", Outcome: "Mismatch", UID: "deleting"}
	if len(report.Results) != 1 || report.Results[0] != want {
		t.Fatalf("got %+v, want %+v", report.Results, want)
	}

	// Deleting a completed Job must not erase its terminal result.
	job.Status = batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}}
	const completed = `[{"taskID":"6681de48-9bf7-4fb4-a16c-6be2c2ed9eab","round":1,"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r1","state":"Succeeded"}]`
	report = reconcileReport(t, fake.NewSimpleClientset(job), completed, false)
	want = ReconcileResult{Name: job.Name, Expected: "Succeeded", Actual: "Succeeded", Outcome: "Match", UID: "deleting"}
	if len(report.Results) != 1 || report.Results[0] != want {
		t.Fatalf("got %+v, want %+v", report.Results, want)
	}
}
