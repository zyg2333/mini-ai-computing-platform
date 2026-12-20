package k8s

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"sync/atomic"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"

	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	batchclient "k8s.io/client-go/kubernetes/typed/batch/v1"
	"k8s.io/client-go/util/retry"
)

type ClaimOutcome string

const (
	JobCreated     ClaimOutcome = "Created"
	JobClaimed     ClaimOutcome = "Claimed"
	ClaimConflict  ClaimOutcome = "Conflict"
	JobTerminating ClaimOutcome = "Terminating"
	ClaimUnknown   ClaimOutcome = "Unknown"
)

type RequestStatus struct {
	StatusCode int32  `json:"statusCode"`
	Reason     string `json:"reason"`
}

type ClaimResult struct {
	Outcome         ClaimOutcome   `json:"outcome"`
	RequestStatus                  // Always describes the create attempt.
	ReadError       *RequestStatus `json:"readError,omitempty"`
	Name            string         `json:"name"`
	UID             types.UID      `json:"uid"`
	ResourceVersion string         `json:"resourceVersion"`
}

// CreateOrClaim makes a single create attempt. Only AlreadyExists permits
// reading the current owner. A failed read never justifies a second create.
func CreateOrClaim(ctx context.Context, jobs batchclient.JobInterface, desired *batchv1.Job) (ClaimResult, error) {
	name := desired.Name
	var postCode atomic.Int32
	postCtx := context.WithValue(ctx, statusKey{}, &postCode)
	job, err := jobs.Create(postCtx, desired, metav1.CreateOptions{})
	result := ClaimResult{Outcome: ClaimUnknown, Name: name, RequestStatus: requestStatus(ctx, postCode.Load(), err)}
	if err == nil {
		result.Outcome = JobCreated
		result.UID, result.ResourceVersion = job.UID, job.ResourceVersion
		return result, nil
	}
	if !apierrors.IsAlreadyExists(err) {
		return result, err
	}
	var getCode atomic.Int32
	getCtx := context.WithValue(ctx, statusKey{}, &getCode)
	job, err = jobs.Get(getCtx, name, metav1.GetOptions{})
	if err != nil {
		result.ReadError = new(requestStatus(ctx, getCode.Load(), err))
		return result, fmt.Errorf("read %s after AlreadyExists: %w", name, err)
	}
	result.UID, result.ResourceVersion = job.UID, job.ResourceVersion
	switch {
	case job.DeletionTimestamp != nil:
		result.Outcome = JobTerminating
	case job.Name != name || !matchesOwnership(desired.Labels, job.Labels):
		result.Outcome = ClaimConflict
	default:
		result.Outcome = JobClaimed
	}
	return result, nil
}

// The typed client drops the HTTP code. Keep each response scoped to its
// own request, including when decoding the body fails.
type statusKey struct{}

// TrackRequestStatus wraps the gate client to include HTTP codes in ClaimResult.
func TrackRequestStatus(next http.RoundTripper) http.RoundTripper {
	return statusTransport{next}
}

type statusTransport struct{ http.RoundTripper }

func (t statusTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.RoundTripper.RoundTrip(req)
	if code, ok := req.Context().Value(statusKey{}).(*atomic.Int32); ok {
		if resp == nil {
			code.Store(0)
		} else {
			code.Store(int32(resp.StatusCode))
		}
	}
	return resp, err
}

func requestStatus(ctx context.Context, code int32, err error) RequestStatus {
	if err == nil {
		return RequestStatus{StatusCode: code, Reason: "Created"}
	}
	var status apierrors.APIStatus
	if errors.As(err, &status) {
		s := status.Status()
		if code == 0 {
			code = s.Code // A fake client has no HTTP response.
		}
		return RequestStatus{StatusCode: code, Reason: string(s.Reason)}
	}
	if errors.Is(err, context.Canceled) || (ctx.Err() == context.Canceled && errors.Is(err, context.Cause(ctx))) {
		return RequestStatus{StatusCode: code, Reason: "Canceled"}
	}
	if e, ok := errors.AsType[net.Error](err); ok && e.Timeout() {
		return RequestStatus{StatusCode: code, Reason: "Timeout"}
	}
	if code != 0 {
		return RequestStatus{StatusCode: code, Reason: "ResponseError"}
	}
	return RequestStatus{Reason: "TransportError"}
}

// ReleaseHold is a separate fixture cleanup step. A normal claim never writes
// to an existing job, even if it sees the gate's test finalizer.
func ReleaseHold(ctx context.Context, jobs batchclient.JobInterface, id jobmanifest.Identity, uid types.UID) error {
	const hold = "mini-ai-platform.io/gate-hold"
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		job, err := jobs.Get(ctx, id.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if uid == "" || job.UID != uid || job.Name != id.Name || !matchesOwnership(id.Labels, job.Labels) || job.DeletionTimestamp == nil {
			return fmt.Errorf("refusing to release hold: %s is not the terminating fixture with UID %s", id.Name, uid)
		}
		if !slices.Contains(job.Finalizers, hold) {
			return nil
		}
		job.Finalizers = slices.DeleteFunc(job.Finalizers, func(f string) bool { return f == hold })
		// Update carries the UID and resourceVersion from the verified read.
		_, err = jobs.Update(ctx, job, metav1.UpdateOptions{})
		return err
	})
}
