// Package jobmanifest maps task facts to Kubernetes Jobs without cluster access.
package jobmanifest

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"strconv"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/api/validate/content"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer/json"
	"k8s.io/apimachinery/pkg/util/validation"
)

type Parameters struct {
	ManagedBy       string
	Namespace       string
	RunSeconds      int64
	Image           string
	ImagePullPolicy corev1.PullPolicy
}

func DefaultParameters() Parameters {
	return Parameters{
		ManagedBy:       "mini-ai-platform",
		Namespace:       "mini-ai-platform",
		RunSeconds:      60,
		Image:           "busybox@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5",
		ImagePullPolicy: corev1.PullNever,
	}
}

const managedByLabel = "mini-ai-platform.io/managed-by"

// TaskContainerName identifies the workload container in the Pod status.
const TaskContainerName = "task"

// ResultFinalizer keeps the Job available until the platform commits its result.
const ResultFinalizer = "mini-ai-platform.io/result-sync"

type Identity struct {
	Name   string
	Labels map[string]string
}

var taskIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

const jobPrefix = "mini-ai-t"

// JobName is the deterministic name for an admitted task and its round.
func JobName(taskID string, round int64) string {
	return jobPrefix + taskID + "-r" + strconv.FormatInt(round, 10)
}

// TaskIDFromJobName is a routing hint only. The caller must still check
// ownership labels and UID before accepting an observation.
func TaskIDFromJobName(name string, round int64) string {
	id, _, _ := strings.Cut(strings.TrimPrefix(name, jobPrefix), "-r")
	if !taskIDPattern.MatchString(id) || JobName(id, round) != name {
		return ""
	}
	return id
}

// NewIdentity validates the name and ownership labels for one execution round.
func NewIdentity(taskID string, round int64, managedBy string) (Identity, error) {
	if !taskIDPattern.MatchString(taskID) {
		return Identity{}, errors.New("task ID must be a canonical lowercase UUID v4")
	}
	if round < 1 {
		return Identity{}, errors.New("round must be positive")
	}
	if errs := content.IsLabelValue(managedBy); len(errs) > 0 {
		return Identity{}, fmt.Errorf("invalid managed-by label: %s", errs[0])
	}
	r := strconv.FormatInt(round, 10)
	name := JobName(taskID, round)
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return Identity{}, fmt.Errorf("invalid Job name: %s", errs[0])
	}
	return Identity{
		Name: name,
		Labels: map[string]string{
			managedByLabel:                managedBy,
			"mini-ai-platform.io/task-id": taskID,
			"mini-ai-platform.io/round":   r,
		},
	}, nil
}

type Task struct {
	ID            string
	Round         int64
	RequestedGPUs int
	Name          string
}

type Form string

const (
	Managed    Form = "managed"
	Standalone Form = "standalone"
)

const deadlineSlack = 60

// ValidateRunSeconds checks that the deadline, run seconds plus 60, fits in an int64.
func ValidateRunSeconds(seconds int64) error {
	if seconds < 1 || seconds > math.MaxInt64-deadlineSlack {
		return errors.New("run seconds must be positive and leave room for the deadline")
	}
	return nil
}

func NewJob(task Task, params Parameters, form Form) (*batchv1.Job, error) {
	id, err := NewIdentity(task.ID, task.Round, params.ManagedBy)
	if err != nil {
		return nil, err
	}
	var finalizers []string
	switch form {
	case Managed:
		finalizers = []string{ResultFinalizer}
	case Standalone:
		delete(id.Labels, managedByLabel)
	default:
		return nil, fmt.Errorf("unknown Job form %q", form)
	}
	if task.RequestedGPUs < 1 {
		return nil, errors.New("requested GPUs must be positive")
	}
	if task.Name == "" {
		return nil, errors.New("task name is required")
	}
	if err := ValidateRunSeconds(params.RunSeconds); err != nil {
		return nil, err
	}
	if params.Image == "" {
		return nil, errors.New("container image is required")
	}
	switch params.ImagePullPolicy {
	case corev1.PullAlways, corev1.PullIfNotPresent, corev1.PullNever:
	default:
		return nil, fmt.Errorf("invalid image pull policy %q", params.ImagePullPolicy)
	}
	if errs := validation.IsDNS1123Label(params.Namespace); len(errs) > 0 {
		return nil, fmt.Errorf("invalid namespace: %s", errs[0])
	}
	gpus := corev1.ResourceList{"nvidia.com/gpu": *resource.NewQuantity(int64(task.RequestedGPUs), resource.DecimalSI)}
	container := corev1.Container{
		Name:            TaskContainerName,
		Image:           params.Image,
		ImagePullPolicy: params.ImagePullPolicy,
		Command:         []string{"sleep", strconv.FormatInt(params.RunSeconds, 10)},
		Resources:       corev1.ResourceRequirements{Requests: gpus, Limits: gpus.DeepCopy()},
	}
	return &batchv1.Job{
		TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"},
		ObjectMeta: metav1.ObjectMeta{
			Name: id.Name, Namespace: params.Namespace, Labels: id.Labels,
			Annotations: map[string]string{"mini-ai-platform.io/task-name": task.Name},
			Finalizers:  finalizers,
		},
		Spec: batchv1.JobSpec{
			ActiveDeadlineSeconds:   new(params.RunSeconds + deadlineSlack),
			TTLSecondsAfterFinished: new(int32(300)),
			BackoffLimit:            new(int32(0)),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: maps.Clone(id.Labels)},
				Spec: corev1.PodSpec{
					RestartPolicy:                 corev1.RestartPolicyNever,
					TerminationGracePeriodSeconds: new(int64(5)),
					NodeSelector:                  map[string]string{"mini-ai-platform.io/gpu-node": "true"},
					Containers:                    []corev1.Container{container},
				},
			},
		},
	}, nil
}

func MarshalYAML(job *batchv1.Job) ([]byte, error) {
	if job == nil {
		return nil, errors.New("job is required")
	}
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(job)
	if err != nil {
		return nil, err
	}
	// JobStatus is a struct, so omitempty alone leaves an empty status map.
	if status, ok := obj["status"].(map[string]any); ok && len(status) == 0 {
		delete(obj, "status")
	}
	encoder := json.NewSerializerWithOptions(json.DefaultMetaFactory, nil, nil, json.SerializerOptions{Yaml: true})
	return runtime.Encode(encoder, &unstructured.Unstructured{Object: obj})
}
