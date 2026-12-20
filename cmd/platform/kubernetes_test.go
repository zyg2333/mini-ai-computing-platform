package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/k8s"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service/servicetest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func gpuNode(name string, ready bool, gpus int64) *corev1.Node {
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{k8s.GPUNodeLabel: "true"}},
		Status: corev1.NodeStatus{
			Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: status}},
			Allocatable: corev1.ResourceList{"nvidia.com/gpu": *resource.NewQuantity(gpus, resource.DecimalSI)},
		},
	}
}

func fakeCluster(objects ...runtime.Object) *fake.Clientset {
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "mini-ai-platform"}}
	return fake.NewSimpleClientset(append([]runtime.Object{namespace}, objects...)...)
}

// connect hands out client for the context the platform asks for.
func connect(client kubernetes.Interface) cluster {
	return cluster{
		newClient:   func(string) (kubernetes.Interface, error) { return client, nil },
		syncTimeout: 200 * time.Millisecond,
	}
}

// Jobs never finish their first list, so the informers cannot sync.
func unsyncedCluster() *fake.Clientset {
	client := fakeCluster(gpuNode("gpu-4", true, 4))
	client.PrependReactor("list", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewServiceUnavailable("API unavailable")
	})
	return client
}

func k8sFlags(extra ...string) []string {
	return append([]string{"--mode=k8s", "--kube-context=kind-test"}, extra...)
}

func readStoredMode(t *testing.T, path string) domain.ExecutionMode {
	t.Helper()
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var mode domain.ExecutionMode
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		mode, err = tx.ExecutionMode(t.Context())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return mode
}

type quotaCluster struct {
	TotalAllocatable, Admitted, Remaining, MaxNodeAllocatable int
	ObservedAt                                                time.Time
	Nodes                                                     []struct {
		Name            string
		Ready, Eligible bool
		AllocatableGPUs int `json:"allocatableGpus"`
	}
}

func getQuotaCluster(ctx context.Context, addr string) (quotaCluster, error) {
	var got quotaCluster
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/api/cluster", nil)
	if err != nil {
		return got, err
	}
	resp, err := startupClient.Do(req)
	if err != nil {
		return got, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return got, fmt.Errorf("GET /api/cluster returned %s", resp.Status)
	}
	return got, json.NewDecoder(resp.Body).Decode(&got)
}

func TestRunKubernetesModeServesTheQuotaViewAndFollowsNodes(t *testing.T) {
	t.Setenv(previewEnv, "1")
	client := fakeCluster(gpuNode("gpu-4", true, 4), gpuNode("gpu-2", true, 2), gpuNode("gpu-down", false, 1))
	path := filepath.Join(t.TempDir(), "platform.db")
	check := func(ctx context.Context, addr string) error {
		got, err := getQuotaCluster(ctx, addr)
		if err != nil {
			return err
		}
		names := make([]string, len(got.Nodes))
		for i, node := range got.Nodes {
			names[i] = fmt.Sprintf("%s ready=%t eligible=%t gpus=%d", node.Name, node.Ready, node.Eligible, node.AllocatableGPUs)
		}
		want := []string{"gpu-2 ready=true eligible=true gpus=2", "gpu-4 ready=true eligible=true gpus=4", "gpu-down ready=false eligible=false gpus=1"}
		if got.TotalAllocatable != 6 || got.Admitted != 0 || got.Remaining != 6 || got.MaxNodeAllocatable != 4 ||
			got.ObservedAt.IsZero() || !reflect.DeepEqual(names, want) {
			return fmt.Errorf("initial quota view = %+v, nodes %q", got, names)
		}
		// A node turning not ready reaches the view without a restart.
		if _, err := client.CoreV1().Nodes().Update(ctx, gpuNode("gpu-4", false, 4), metav1.UpdateOptions{}); err != nil {
			return err
		}
		for {
			got, err := getQuotaCluster(ctx, addr)
			if err != nil {
				return err
			}
			if got.TotalAllocatable == 2 && got.MaxNodeAllocatable == 2 && got.Remaining == 2 {
				return nil
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("quota view never followed gpu-4: %+v", got)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	requireStartupWith(t, connect(client), check, path, k8sFlags("--queue-policy=strict-fifo")...)
	if mode := readStoredMode(t, path); mode != domain.ModeK8s {
		t.Fatalf("stored mode %q, want k8s", mode)
	}
	// A restart reuses the database and does not need a topology.
	requireStartupWith(t, connect(fakeCluster()), nil, path, k8sFlags()...)
}

// captureStderr returns what fn writes to the process's standard error.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	stderr := os.Stderr
	os.Stderr = w
	output := make(chan []byte)
	go func() {
		data, _ := io.ReadAll(r)
		output <- data
	}()
	func() {
		defer func() { os.Stderr = stderr }()
		fn()
	}()
	w.Close()
	return string(<-output)
}

// Acceptance example 1: every rejected startup leaves the database without a
// mode, so the same database can start in sim mode afterwards.
func TestRunRejectsKubernetesStartupWithoutSavingTheMode(t *testing.T) {
	t.Setenv(previewEnv, "1")
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	for _, tc := range []struct {
		name   string
		client *fake.Clientset
		flags  []string
		want   func(error) bool
	}{
		{"missing kube context", fakeCluster(gpuNode("gpu-4", true, 4)), []string{"--addr=invalid", "--mode=k8s"},
			func(err error) bool { return strings.Contains(err.Error(), "--kube-context") }},
		{"missing namespace", fakeCluster(gpuNode("gpu-4", true, 4)), k8sFlags("--addr=invalid", "--namespace=absent"),
			func(err error) bool {
				return strings.Contains(err.Error(), `"absent"`) && strings.Contains(err.Error(), "不存在")
			}},
		{"first sync timeout", unsyncedCluster(), k8sFlags("--addr=invalid"),
			func(err error) bool { return strings.Contains(err.Error(), "首次同步") }},
		{"port in use", fakeCluster(gpuNode("gpu-4", true, 4)), k8sFlags("--addr", occupied.Addr().String()),
			func(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			err := runWith(t.Context(), append([]string{"--db", path}, tc.flags...), connect(tc.client))
			if err == nil || !tc.want(err) || !strings.Contains(err.Error(), path) && !errors.Is(err, syscall.EADDRINUSE) {
				t.Fatalf("run returned %v", err)
			}
			if mode := readStoredMode(t, path); mode != "" {
				t.Fatalf("rejected startup saved mode %q", mode)
			}
			requireStartup(t, path, "--mode=sim")
			if mode := readStoredMode(t, path); mode != domain.ModeSim {
				t.Fatalf("stored mode %q after retrying with sim", mode)
			}
		})
	}
}

func TestRunLogsIgnoredSimulationFlagsInKubernetesMode(t *testing.T) {
	t.Setenv(previewEnv, "1")
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	start := func(extra ...string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "platform.db")
		return captureStderr(t, func() {
			args := append(k8sFlags("--db", path, "--addr", occupied.Addr().String()), extra...)
			if err := runWith(t.Context(), args, connect(fakeCluster())); !errors.Is(err, syscall.EADDRINUSE) {
				t.Errorf("run returned %v, want address already in use", err)
			}
		})
	}
	// An invalid topology does not matter in Kubernetes mode.
	output := start("--nodes=Not_A_Node", "--placement=first-fit", "--queue-policy=strict-fifo")
	for _, flag := range []string{"--nodes", "--placement"} {
		if !strings.Contains(output, `msg="flag ignored in k8s mode" db=`) || !strings.Contains(output, "flag="+flag) {
			t.Errorf("expected %s to be logged as ignored:\n%s", flag, output)
		}
	}
	if strings.Contains(output, "flag=--queue-policy") || !strings.Contains(output, "queue-policy=strict-fifo") ||
		!strings.Contains(output, "kube-context=kind-test") || strings.Contains(output, "placement=") {
		t.Errorf("unexpected startup log:\n%s", output)
	}
	if output := start(); strings.Contains(output, "flag ignored") {
		t.Errorf("default flags logged as ignored:\n%s", output)
	}
}

// With no eligible nodes every submission queues.
func seedKubernetesDatabase(t *testing.T, path string, gpus ...int) servicetest.Snapshot {
	t.Helper()
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := service.New(db)
	if err := svc.UpdateCapacity(t.Context(), domain.ClusterCapacity{}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(t.Context(), domain.ModeK8s, nil); err != nil {
		t.Fatal(err)
	}
	for i, n := range gpus {
		if _, err := svc.Submit(t.Context(), fmt.Sprintf("T%d", i), int64(n)); err != nil {
			t.Fatal(err)
		}
	}
	servicetest.CheckQuotaInvariants(t, svc)
	return readKubernetesSnapshot(t, path)
}

// Inspect persisted state without starting another scheduling round.
func readKubernetesSnapshot(t *testing.T, path string) servicetest.Snapshot {
	t.Helper()
	db, err := store.Open(t.Context(), path, store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	return servicetest.ReadSnapshot(t, service.New(db))
}

func TestRunRejectsUnsyncedClusterWithQueuedTasks(t *testing.T) {
	t.Setenv(previewEnv, "1")
	path := filepath.Join(t.TempDir(), "platform.db")
	before := seedKubernetesDatabase(t, path, 1, 2)
	err := runWith(t.Context(), k8sFlags("--db", path, "--addr=invalid"), connect(unsyncedCluster()))
	if err == nil || !strings.Contains(err.Error(), "首次同步") || !strings.Contains(err.Error(), path) {
		t.Fatalf("run returned %v, want a first sync timeout for %s", err, path)
	}
	after := readKubernetesSnapshot(t, path)
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("state changed: before %+v, after %+v", before, after)
	}
	for _, task := range after.Tasks {
		if task.Status != domain.Queued {
			t.Fatalf("%s is %s after a rejected startup", task.Name, task.Status)
		}
	}
}

// User story 10: neither mode can reuse the other's database.
func TestRunRejectsReusingADatabaseAcrossModes(t *testing.T) {
	t.Setenv(previewEnv, "1")
	t.Run("k8s database in sim mode", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "platform.db")
		before := seedKubernetesDatabase(t, path, 1)
		err := run(t.Context(), []string{"--db", path, "--addr=invalid", "--mode=sim"})
		if !errors.Is(err, service.ErrModeMismatch) || !strings.Contains(err.Error(), path) {
			t.Fatalf("run returned %v, want a mode mismatch naming %s", err, path)
		}
		if after := readKubernetesSnapshot(t, path); !reflect.DeepEqual(after, before) || readStoredMode(t, path) != domain.ModeK8s {
			t.Fatalf("state changed: before %+v, after %+v", before, after)
		}
	})
	t.Run("sim database in k8s mode", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "platform.db")
		before := seedStartupTasks(t, path, nil, startupRequest{"P", 1}, startupRequest{"X", 4})
		var asked bool
		kube := cluster{newClient: func(string) (kubernetes.Interface, error) {
			asked = true
			return fakeCluster(), nil
		}}
		err := runWith(t.Context(), k8sFlags("--db", path, "--addr=invalid"), kube)
		if !errors.Is(err, service.ErrModeMismatch) || !strings.Contains(err.Error(), path) || asked {
			t.Fatalf("run returned %v (cluster contacted: %t), want a mode mismatch naming %s", err, asked, path)
		}
		requireUnchangedStartupState(t, path, before)
		if mode := readStoredMode(t, path); mode != domain.ModeSim {
			t.Fatalf("stored mode %q, want sim", mode)
		}
	})
}

// Observer shutdown itself is covered by TestObserverStopWaitsForTheWorker in internal/k8s.
func TestRunReturnsCleanlyOnSignalInKubernetesMode(t *testing.T) {
	t.Setenv(previewEnv, "1")
	path := filepath.Join(t.TempDir(), "platform.db")
	// requireStartupWith cancels run once the server is ready and expects a clean return.
	requireStartupWith(t, connect(fakeCluster(gpuNode("gpu-4", true, 4))), nil, path, k8sFlags()...)
	if got := readKubernetesSnapshot(t, path); len(got.Tasks) != 0 {
		t.Fatalf("unexpected tasks %+v", got.Tasks)
	}
}

func TestKubernetesStartupSchedulesBeforeListen(t *testing.T) {
	t.Setenv(previewEnv, "1")
	path := filepath.Join(t.TempDir(), "platform.db")
	seedKubernetesDatabase(t, path, 4, 2, 1)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	client := fakeCluster(gpuNode("gpu-4", true, 4), gpuNode("gpu-2", true, 2))
	output := captureStderr(t, func() {
		err = runWith(t.Context(), k8sFlags("--db", path, "--addr", occupied.Addr().String()), connect(client))
	})
	if !errors.Is(err, syscall.EADDRINUSE) || !strings.Contains(output, "startup scheduling committed before listen failure") {
		t.Errorf("startup error %v, log %q", err, output)
	}
	got := readKubernetesSnapshot(t, path)
	if len(got.Tasks) != 3 || got.Tasks[0].Status != domain.Running || got.Tasks[1].Status != domain.Running || got.Tasks[2].Status != domain.Queued {
		t.Fatalf("startup scheduling: %+v", got.Tasks)
	}
}

func TestKubernetesFirstSubmissionUsesInitialNodeLimit(t *testing.T) {
	t.Setenv(previewEnv, "1")
	client := fakeCluster(gpuNode("gpu-4", true, 4), gpuNode("gpu-2", true, 2))
	check := func(ctx context.Context, addr string) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/api/tasks", strings.NewReader(`{"name":"X","requestedGpus":5}`))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := startupClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		var got struct {
			Code    string
			Details struct{ Limit int }
		}
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			return err
		}
		if resp.StatusCode != 400 || got.Code != "GPU_REQUEST_EXCEEDS_LIMIT" || got.Details.Limit != 4 {
			return fmt.Errorf("first submission returned %d %+v", resp.StatusCode, got)
		}
		return nil
	}
	requireStartupWith(t, connect(client), check, filepath.Join(t.TempDir(), "platform.db"), k8sFlags()...)
}
