package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
)

// Patch the exact observation accepted by SyncTask. A replacement Job or a
// reordered finalizer list must fail the tests before any mutation occurs.
func (o *Observer) removeProtection(identity jobmanifest.Identity, job *batchv1.Job) error {
	index := slices.Index(job.Finalizers, jobmanifest.ResultFinalizer)
	if index < 0 {
		return nil
	}
	type operation struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value string `json:"value,omitempty"`
	}
	ops := []operation{{"test", "/metadata/uid", string(job.UID)}}
	for _, key := range []string{managedByLabel, taskIDLabel, roundLabel} {
		path := "/metadata/labels/" + strings.ReplaceAll(key, "/", "~1")
		ops = append(ops, operation{"test", path, identity.Labels[key]})
	}
	path := fmt.Sprintf("/metadata/finalizers/%d", index)
	ops = append(ops, operation{"test", path, jobmanifest.ResultFinalizer}, operation{Op: "remove", Path: path})
	patch, err := json.Marshal(ops)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(o.ctx, requestTimeout)
	defer cancel()
	_, err = o.jobs.Patch(ctx, identity.Name, types.JSONPatchType, patch, metav1.PatchOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
