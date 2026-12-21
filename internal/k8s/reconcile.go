package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

type JobLister interface {
	List(context.Context, metav1.ListOptions) (*batchv1.JobList, error)
}

type JobState string

const (
	jobRunning   JobState = "Running"
	jobSucceeded JobState = "Succeeded"
	jobFailed    JobState = "Failed"
	jobInactive  JobState = "Inactive"
	jobDeleting  JobState = "Terminating"
)

type ReconcileOutcome string

const (
	reconcileMatch    ReconcileOutcome = "Match"
	reconcileMissing  ReconcileOutcome = "Missing"
	reconcileExtra    ReconcileOutcome = "Extra"
	reconcileMismatch ReconcileOutcome = "Mismatch"
	reconcileUnknown  ReconcileOutcome = "Unknown"
)

type ReconcileResult struct {
	Name              string           `json:"name"`
	Expected          JobState         `json:"expected,omitempty"`
	Actual            JobState         `json:"actual,omitempty"`
	Outcome           ReconcileOutcome `json:"outcome"`
	OwnershipMismatch bool             `json:"ownershipMismatch,omitempty"`
	UID               types.UID        `json:"uid,omitempty"`
	ResourceVersion   string           `json:"resourceVersion,omitempty"`
}

type ReconcileReport struct {
	ListResourceVersion string            `json:"listResourceVersion,omitempty"`
	Results             []ReconcileResult `json:"results"`
}

type expectation struct {
	id    jobmanifest.Identity
	index int // Position in the report, preserving the order in the expected file.
}

// Reconcile takes a fresh snapshot and writes one report even on a failed LIST.
func Reconcile(ctx context.Context, jobs JobLister, managedBy string, expectedJSON []byte, out io.Writer) error {
	var report ReconcileReport
	byName, err := report.loadExpected(expectedJSON, managedBy)
	if err != nil {
		return err
	}
	list, err := jobs.List(ctx, metav1.ListOptions{LabelSelector: managedSelector(managedBy)})
	if err == nil && list.Continue != "" {
		err = errors.New("incomplete Job list")
	}
	if err == nil {
		report.ListResourceVersion = list.ResourceVersion
		// An empty snapshot is insufficient evidence that every Job is missing.
		if len(list.Items) != 0 {
			report.compare(byName, list.Items)
		}
	}
	return errors.Join(err, json.NewEncoder(out).Encode(report))
}

func (r *ReconcileReport) loadExpected(expectedJSON []byte, managedBy string) (map[string]expectation, error) {
	var expected []struct {
		TaskID string   `json:"taskID"`
		Round  int64    `json:"round"`
		Name   string   `json:"name"`
		State  JobState `json:"state"`
	}
	if err := json.Unmarshal(expectedJSON, &expected); err != nil {
		return nil, err
	}
	if expected == nil {
		return nil, errors.New("expected a JSON array of Jobs")
	}
	r.Results = make([]ReconcileResult, len(expected))
	byName := make(map[string]expectation, len(expected))
	for i, want := range expected {
		id, err := jobmanifest.NewIdentity(want.TaskID, want.Round, managedBy)
		if err != nil {
			return nil, fmt.Errorf("expected Job %d: %w", i+1, err)
		}
		name := id.Name
		if want.Name != name {
			return nil, fmt.Errorf("expected Job name %q, got %q", name, want.Name)
		}
		if want.State != jobRunning && want.State != jobSucceeded && want.State != jobFailed {
			return nil, fmt.Errorf("invalid state %q for %s", want.State, name)
		}
		if _, exists := byName[name]; exists {
			return nil, fmt.Errorf("duplicate expected Job %s", name)
		}
		byName[name] = expectation{id: id, index: i}
		r.Results[i] = ReconcileResult{Name: name, Expected: want.State, Outcome: reconcileUnknown}
	}
	return byName, nil
}

func (r *ReconcileReport) compare(byName map[string]expectation, jobs []batchv1.Job) {
	for i := range r.Results {
		r.Results[i].Outcome = reconcileMissing
	}
	for i := range jobs {
		job := &jobs[i]
		result := ReconcileResult{
			Name: job.Name, Actual: jobState(job), UID: job.UID, ResourceVersion: job.ResourceVersion,
		}
		want, found := byName[job.Name]
		if !found || !matchesOwnership(want.id.Labels, job.Labels) {
			result.Outcome = reconcileExtra
			if found {
				// The expected identity is missing, but the name is occupied.
				r.Results[want.index].OwnershipMismatch = true
				result.OwnershipMismatch = true
			}
			r.Results = append(r.Results, result)
			continue
		}
		result.Expected = r.Results[want.index].Expected
		result.Outcome = reconcileMismatch
		if result.Expected == result.Actual {
			result.Outcome = reconcileMatch
		}
		r.Results[want.index] = result
	}
}

// Intermediate success or failure conditions may precede Pod termination.
func terminalCondition(job *batchv1.Job) *batchv1.JobCondition {
	for i := range job.Status.Conditions {
		c := &job.Status.Conditions[i]
		if c.Status == corev1.ConditionTrue && (c.Type == batchv1.JobComplete || c.Type == batchv1.JobFailed) {
			return c
		}
	}
	return nil
}

func jobState(job *batchv1.Job) JobState {
	if condition := terminalCondition(job); condition != nil {
		if condition.Type == batchv1.JobFailed {
			return jobFailed
		}
		return jobSucceeded
	}
	if job.DeletionTimestamp != nil {
		return jobDeleting
	}
	if job.Status.Active > 0 {
		return jobRunning
	}
	return jobInactive
}
