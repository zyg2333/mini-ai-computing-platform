package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

type JobLister interface {
	List(context.Context, metav1.ListOptions) (*batchv1.JobList, error)
}

type expectedJob struct {
	TaskID string `json:"taskID"`
	Round  *int   `json:"round"`
	Name   string `json:"name"`
	State  string `json:"state"`
}

type ReconcileResult struct {
	OwnershipMismatch bool      `json:"ownershipMismatch,omitempty"`
	Name              string    `json:"name"`
	Expected          string    `json:"expected,omitempty"`
	Actual            string    `json:"actual,omitempty"`
	Outcome           string    `json:"outcome"`
	UID               types.UID `json:"uid,omitempty"`
	ResourceVersion   string    `json:"resourceVersion,omitempty"`
}

type ReconcileReport struct {
	ListResourceVersion string            `json:"listResourceVersion,omitempty"`
	Results             []ReconcileResult `json:"results"`
}

func Reconcile(ctx context.Context, jobs JobLister, data []byte, out io.Writer) error {
	var expected []expectedJob
	if err := json.Unmarshal(data, &expected); err != nil {
		return err
	}
	if expected == nil {
		return errors.New("expected a JSON array of Jobs")
	}
	report := ReconcileReport{Results: make([]ReconcileResult, len(expected))}
	byName := make(map[string]int, len(expected))
	for i, want := range expected {
		if want.TaskID == "" || want.Round == nil || *want.Round < 0 {
			return fmt.Errorf("expected Job %d requires a task ID and a non-negative round", i+1)
		}
		id := JobIdentity{TaskID: want.TaskID, Round: *want.Round}
		name, err := id.Name()
		if err != nil {
			return err
		}
		if want.Name != name {
			return fmt.Errorf("expected Job name %q, got %q", name, want.Name)
		}
		if want.State != "Running" && want.State != "Succeeded" && want.State != "Failed" {
			return fmt.Errorf("invalid state %q for %s", want.State, name)
		}
		if _, exists := byName[name]; exists {
			return fmt.Errorf("duplicate expected Job %s", name)
		}
		byName[name] = i
		report.Results[i] = ReconcileResult{Name: want.Name, Expected: want.State, Outcome: "Unknown"}
	}

	list, err := jobs.List(ctx, metav1.ListOptions{LabelSelector: managedSelector})
	if err == nil && list.Continue != "" {
		err = errors.New("incomplete Job list")
	}
	if err == nil {
		report.ListResourceVersion = list.ResourceVersion
	}
	// An empty snapshot is insufficient evidence that every Job is missing.
	if err == nil && len(list.Items) != 0 {
		for i := range report.Results {
			report.Results[i].Outcome = "Missing"
		}
		for i := range list.Items {
			job := &list.Items[i]
			result := ReconcileResult{Name: job.Name, Actual: jobState(job.Status), Outcome: "Extra",
				UID: job.UID, ResourceVersion: job.ResourceVersion}
			index, found := byName[job.Name]
			if !found {
				report.Results = append(report.Results, result)
				continue
			}
			want := expected[index]
			id := JobIdentity{TaskID: want.TaskID, Round: *want.Round}
			result.OwnershipMismatch = !id.Matches(job.Labels)
			result.Expected = want.State
			result.Outcome = "Mismatch"
			if !result.OwnershipMismatch && result.Expected == result.Actual {
				result.Outcome = "Match"
			}
			report.Results[index] = result
		}
	}
	if writeErr := json.NewEncoder(out).Encode(report); writeErr != nil {
		return writeErr
	}
	return err
}

func jobState(status batchv1.JobStatus) string {
	for _, condition := range status.Conditions {
		if condition.Status != corev1.ConditionTrue {
			continue
		}
		switch condition.Type {
		case batchv1.JobComplete:
			return "Succeeded"
		case batchv1.JobFailed:
			return "Failed"
		}
	}
	if status.Active > 0 {
		return "Running"
	}
	return "Inactive"
}
