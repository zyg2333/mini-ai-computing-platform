package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	restfake "k8s.io/client-go/rest/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestCreateOrClaim(t *testing.T) {
	id := JobIdentity{TaskID: "42", Round: 7}
	const name = "mini-ai-t42-r7"
	existing := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Name: name, Namespace: namespace, Labels: id.Labels(), UID: "old", ResourceVersion: "75",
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
			got, err := CreateOrClaim(t.Context(), jobs, id)
			log, errLog := json.Marshal(got)
			if errLog != nil {
				t.Fatal(errLog)
			}
			t.Logf("%s, err=%v", log, err)
			if (err != nil) != (tc.want.Outcome == claimUnknown) || !reflect.DeepEqual(got, tc.want) {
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
			} else if !id.Matches(job.Labels) || !id.Matches(job.Spec.Template.Labels) {
				t.Fatalf("missing ownership labels: Job %v, Pod %v", job.Labels, job.Spec.Template.Labels)
			}
		})
	}
	for _, outcome := range []ClaimOutcome{jobCreated, jobClaimed, claimConflict, jobTerminating, claimUnknown} {
		if !covered[outcome] {
			t.Errorf("missing case for %s", outcome)
		}
	}
}

// Exercise the command's JSON via client-go and an in-memory HTTP transport.
func TestCreateOrClaimHTTP(t *testing.T) {
	const job = `{"kind":"Job","apiVersion":"batch/v1","metadata":{"name":"mini-ai-t42-r7","uid":"old","resourceVersion":"75"}}`
	const exists = `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"AlreadyExists","code":409}`
	const missing = `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404,"message":"Job disappeared"}`
	const forbidden = `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"Create forbidden"}`
	for _, tc := range []struct {
		name    string
		post    int
		body    string
		get     int
		outcome string
		reason  string
	}{
		{"created", 201, job, 0, "Created", "Created"},
		{"forbidden", 403, forbidden, 0, "Unknown", "Forbidden"},
		{"truncated response", 201, job[:20], 0, "Unknown", "ResponseError"},
		{"foreign", 409, exists, 200, "Conflict", "AlreadyExists"},
		{"gone", 409, exists, 404, "Unknown", "AlreadyExists"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			posts := 0
			httpClient := restfake.CreateHTTPClient(func(req *http.Request) (*http.Response, error) {
				code, body := tc.post, tc.body
				switch req.Method {
				case http.MethodPost:
					posts++
				case http.MethodGet:
					if tc.get == 0 {
						t.Fatal("unexpected lookup without AlreadyExists")
					}
					code, body = tc.get, job
					if code == 404 {
						body = missing
					}
				default:
					t.Fatalf("unexpected write to %s: %s", req.URL.Path, req.Method)
				}
				return &http.Response{
					StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}},
					Body: io.NopCloser(strings.NewReader(body)),
				}, nil
			})
			cfg := &rest.Config{Host: "https://gate.test", Transport: httpClient.Transport}
			var out bytes.Buffer
			err := RunClaim(t.Context(), cfg, JobIdentity{TaskID: "42", Round: 7}, &out)
			t.Logf("%s%v", out.String(), err)
			var got ClaimResult
			if decodeErr := json.Unmarshal(out.Bytes(), &got); decodeErr != nil {
				t.Fatal(decodeErr)
			}
			if posts != 1 || (err == nil) != (tc.outcome == "Created") || string(got.Outcome) != tc.outcome ||
				got.StatusCode != int32(tc.post) || got.Reason != tc.reason {
				t.Fatalf("unexpected claim response after %d POSTs: %s", posts, out.String())
			}
			if tc.get == 404 && (got.ReadError == nil || got.ReadError.StatusCode != 404 || got.ReadError.Reason != "NotFound") {
				t.Fatal("missing read failure")
			}
		})
	}
}

func TestReleaseHold(t *testing.T) {
	id := JobIdentity{TaskID: "42", Round: 7}
	const name = "mini-ai-t42-r7"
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
				Name: name, Namespace: namespace, Labels: id.Labels(), UID: types.UID(tc.uid),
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
