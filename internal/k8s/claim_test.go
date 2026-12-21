package k8s

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"reflect"
	"slices"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestCreateOrClaim(t *testing.T) {
	id := testIdentity(t, 7)
	const name = testPrefix + "7"
	existing := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Name: name, Namespace: namespace, Labels: maps.Clone(id.Labels), UID: "old", ResourceVersion: "75",
	}}
	alreadyExists := apierrors.NewAlreadyExists(batchv1.Resource("jobs"), name)
	foreign := existing.DeepCopy()
	foreign.Labels[roundLabel] = "8"
	missing := existing.DeepCopy()
	delete(missing.Labels, taskIDLabel)
	unmanaged := existing.DeepCopy()
	unmanaged.Labels[managedByLabel] = "someone-else"
	deleting := existing.DeepCopy()
	deleting.DeletionTimestamp = new(metav1.Now())
	deleting.Finalizers = []string{"mini-ai-platform.io/gate-hold"}
	foreignDeleting := deleting.DeepCopy()
	foreignDeleting.Labels[managedByLabel] = "someone-else"
	duplicate := RequestStatus{StatusCode: 409, Reason: "AlreadyExists"}
	observed := func(outcome ClaimOutcome) ClaimResult {
		return ClaimResult{Outcome: outcome, Name: name, RequestStatus: duplicate, UID: "old", ResourceVersion: "75"}
	}
	failed := func(reason string) ClaimResult {
		return ClaimResult{Outcome: "Unknown", Name: name, RequestStatus: RequestStatus{Reason: reason}}
	}
	cases := []struct {
		description string
		existing    *batchv1.Job
		createErr   error
		getErr      error
		want        ClaimResult
	}{
		// A fake client has no HTTP response. Only injected API errors carry a code.
		{"absent", nil, nil, nil, ClaimResult{
			Outcome: "Created", Name: name, RequestStatus: RequestStatus{Reason: "Created"}, UID: "new", ResourceVersion: "101",
		}},
		{"lost response", existing, alreadyExists, nil, observed("Claimed")},
		{"different round", foreign, alreadyExists, nil, observed("Conflict")},
		{"missing task ID", missing, alreadyExists, nil, observed("Conflict")},
		{"different manager", unmanaged, alreadyExists, nil, observed("Conflict")},
		{"deleting", deleting, alreadyExists, nil, observed("Terminating")},
		{"foreign deleting", foreignDeleting, alreadyExists, nil, observed("Terminating")},
		{"network error", existing, io.ErrUnexpectedEOF, nil, failed("TransportError")},
		{"transient network error", nil, io.ErrUnexpectedEOF, nil, failed("TransportError")},
		{"timeout", nil, context.DeadlineExceeded, nil, failed("Timeout")},
		{"canceled", nil, context.Canceled, nil, failed("Canceled")},
		{"other 409", existing, apierrors.NewConflict(batchv1.Resource("jobs"), name, nil), nil, ClaimResult{
			Outcome: "Unknown", Name: name, RequestStatus: RequestStatus{StatusCode: 409, Reason: "Conflict"},
		}},
		{"gone before read", nil, alreadyExists, nil, ClaimResult{
			Outcome: "Unknown", Name: name, RequestStatus: duplicate, ReadError: &RequestStatus{StatusCode: 404, Reason: "NotFound"},
		}},
		{"read failed", existing, alreadyExists, io.ErrUnexpectedEOF, ClaimResult{
			Outcome: "Unknown", Name: name, RequestStatus: duplicate, ReadError: &RequestStatus{Reason: "TransportError"},
		}},
	}
	covered := make(map[ClaimOutcome]bool)
	for _, tc := range cases {
		// Check the table even when -run selects just one subtest.
		covered[tc.want.Outcome] = true
		t.Run(tc.description, func(t *testing.T) {
			var seed []runtime.Object
			if tc.existing != nil {
				seed = append(seed, tc.existing)
			}
			client := fake.NewSimpleClientset(seed...)
			// Fail once. A mistaken second create can then persist a real Job
			// in the tracker, even when the caller ignores its result.
			createErr := tc.createErr
			client.PrependReactor("create", "jobs", func(a ktesting.Action) (bool, runtime.Object, error) {
				if createErr != nil {
					err := createErr
					createErr = nil
					return true, nil, err
				}
				// The client-go tracker doesn't assign server metadata.
				job := a.(ktesting.CreateAction).GetObject().(*batchv1.Job)
				job.UID, job.ResourceVersion = "new", "101"
				return false, nil, nil
			})
			if tc.getErr != nil {
				client.PrependReactor("get", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
					return true, nil, tc.getErr
				})
			}
			jobs := client.BatchV1().Jobs(namespace)
			desired := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: id.Labels}}
			got, err := CreateOrClaim(t.Context(), jobs, desired)
			log, errLog := json.Marshal(got)
			if errLog != nil {
				t.Fatal(errLog)
			}
			t.Logf("%s, err=%v", log, err)
			if (err != nil) != (tc.want.Outcome == ClaimUnknown) || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, %v, want %+v", got, err, tc.want)
			}
			list, err := jobs.List(t.Context(), metav1.ListOptions{})
			if tc.existing == nil && tc.createErr != nil {
				if err != nil || len(list.Items) != 0 {
					t.Fatalf("unexpected job after error: %v, %v", list, err)
				}
				return
			}
			if err != nil || len(list.Items) != 1 || list.Items[0].Name != name {
				t.Fatalf("expected a single %s, got %v, %v", name, list, err)
			}
			job := &list.Items[0]
			if tc.existing != nil {
				if !reflect.DeepEqual(job, tc.existing) {
					t.Fatalf("existing job changed: %+v", job)
				}
			} else if !maps.Equal(job.Labels, id.Labels) {
				t.Fatalf("missing ownership labels: Job %v", job.Labels)
			}
		})
	}
	for _, outcome := range []ClaimOutcome{JobCreated, JobClaimed, ClaimConflict, JobTerminating, ClaimUnknown} {
		if !covered[outcome] {
			t.Errorf("missing case for %s", outcome)
		}
	}
}

func TestReleaseHold(t *testing.T) {
	id := testIdentity(t, 7)
	const name = testPrefix + "7"
	const hold = "mini-ai-platform.io/gate-hold"
	now := metav1.Now()
	for _, tc := range []struct {
		description string
		uid         string
		round       string
		deleting    *metav1.Time
		wantRelease bool
	}{
		{"terminating fixture", "original", "7", &now, true},
		{"same name replacement", "replacement", "7", &now, false},
		{"wrong ownership", "original", "8", &now, false},
		{"still active", "original", "7", nil, false},
	} {
		t.Run(tc.description, func(t *testing.T) {
			job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
				Name: name, Namespace: namespace, Labels: maps.Clone(id.Labels), UID: types.UID(tc.uid),
				DeletionTimestamp: tc.deleting, Finalizers: []string{hold, "example.org/keep"},
			}}
			job.Labels[roundLabel] = tc.round
			jobs := fake.NewSimpleClientset(job).BatchV1().Jobs(namespace)
			err := ReleaseHold(t.Context(), jobs, id, "original")
			if (err == nil) != tc.wantRelease {
				t.Fatalf("want release %t, got error %v", tc.wantRelease, err)
			}
			got, err := jobs.Get(t.Context(), name, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			want := job.Finalizers
			if tc.wantRelease {
				want = []string{"example.org/keep"}
			}
			if !slices.Equal(got.Finalizers, want) {
				t.Fatalf("got finalizers %q, want %q", got.Finalizers, want)
			}
		})
	}
}

func TestJobOwnership(t *testing.T) {
	id := testIdentity(t, 7)
	desired := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: id.Name, Namespace: namespace, Labels: id.Labels}}
	labels := map[string]string{
		"mini-ai-platform.io/managed-by": "mini-ai-gate",
		"mini-ai-platform.io/task-id":    testTaskID,
		"mini-ai-platform.io/round":      "7",
	}
	if !maps.Equal(id.Labels, labels) {
		t.Fatalf("got labels %v, want %v", id.Labels, labels)
	}
	labels["batch.kubernetes.io/job-name"] = testPrefix + "7"
	check := func(existing map[string]string, want ClaimOutcome) {
		t.Helper()
		job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: id.Name, Namespace: namespace, Labels: existing}}
		jobs := fake.NewSimpleClientset(job).BatchV1().Jobs(namespace)
		got, err := CreateOrClaim(t.Context(), jobs, desired)
		if err != nil || got.Outcome != want {
			t.Errorf("labels %v: got %v, %v, want %s", existing, got, err, want)
		}
	}
	check(labels, JobClaimed)
	for key := range id.Labels {
		changed := maps.Clone(labels)
		delete(changed, key)
		check(changed, ClaimConflict)
		changed[key] = "other"
		check(changed, ClaimConflict)
	}
}
