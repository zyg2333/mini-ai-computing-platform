package k8s

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/rest/fake"
)

// Feed the real informers Kubernetes JSON watch streams without a cluster.
func watchClient(t *testing.T, podEvents string) kubernetes.Interface {
	t.Helper()
	httpClient := fake.CreateHTTPClient(func(r *http.Request) (*http.Response, error) {
		resource := path.Base(r.URL.Path)
		kind := map[string]string{"nodes": "Node", "jobs": "Job", "pods": "Pod"}[resource]
		version := "v1"
		if kind == "Job" {
			version = "batch/v1"
		}
		// A Pod already present at startup must not appear in the watch log.
		// client-go can use either a normal or a streaming initial list.
		initial := ""
		if kind == "Pod" {
			initial = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"preexisting","namespace":"mini-ai-gate","resourceVersion":"9","labels":{"mini-ai-platform.io/managed-by":"mini-ai-gate"}}}`
		}
		reader, writer := io.Pipe()
		go func() {
			defer writer.Close()
			if r.URL.Query().Get("watch") != "true" {
				fmt.Fprintf(writer, `{"kind":"%sList","apiVersion":"%s","metadata":{"resourceVersion":"10"},"items":[%s]}`, kind, version, initial)
				return
			}
			if r.URL.Query().Get("sendInitialEvents") == "true" {
				if initial != "" {
					fmt.Fprintf(writer, `{"type":"ADDED","object":%s}`, initial)
				}
				fmt.Fprintf(writer, `{"type":"BOOKMARK","object":{"kind":"%s","apiVersion":"%s","metadata":{"resourceVersion":"10","annotations":{"k8s.io/initial-events-end":"true"}}}}`, kind, version)
			}
			if kind == "Pod" {
				io.WriteString(writer, podEvents)
			}
			<-r.Context().Done()
		}()
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: reader}, nil
	})
	client, err := kubernetes.NewForConfigAndClient(&rest.Config{Host: "https://gate.test"}, httpClient)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

const addedPod = `{"type":"ADDED","object":{"apiVersion":"v1","kind":"Pod","metadata":{
	"name":"sample","namespace":"mini-ai-gate","resourceVersion":"11","labels":{"mini-ai-platform.io/managed-by":"mini-ai-gate"}
},"status":{"phase":"Pending"}}}`

func TestWatchTerminatingAndBlockedPods(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const events = `{"type":"MODIFIED","object":{"apiVersion":"v1","kind":"Pod",
			"metadata":{"name":"old","namespace":"mini-ai-gate","uid":"old-uid","resourceVersion":"12","deletionTimestamp":"2026-12-17T18:01:00Z"},
			"spec":{"nodeName":"worker"},"status":{"phase":"Running","conditions":[{"type":"PodScheduled","status":"True"}]}}}
			{"type":"MODIFIED","object":{"apiVersion":"v1","kind":"Pod",
			"metadata":{"name":"new","namespace":"mini-ai-gate","uid":"new-uid","resourceVersion":"13"},
			"status":{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":"Unschedulable"}]}}}`
		var out bytes.Buffer
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		if err := WatchResources(ctx, watchClient(t, addedPod+events), namespace, managedByValue, &out); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 3 || !strings.Contains(lines[0], "scheduled=-") ||
			!strings.Contains(lines[1], "uid=old-uid deletionTimestamp=2026-12-17T18:01:00Z scheduled=True") ||
			!strings.Contains(lines[2], "uid=new-uid deletionTimestamp=- scheduled=False") {
			t.Fatalf("unexpected Pod notifications:\n%s", out.String())
		}
	})
}

type interruptedOutput struct{ cancel context.CancelFunc }

func (w interruptedOutput) Write([]byte) (int, error) {
	w.cancel()
	return 0, io.ErrClosedPipe
}

func TestWatchReportsFailureDuringShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		err := WatchResources(ctx, watchClient(t, addedPod), namespace, managedByValue, interruptedOutput{cancel})
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("lost output error on shutdown: %v", err)
		}
	})
}

func TestWatchRejectsRelistAfterExpiration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const expired = `{"type":"ERROR","object":{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Expired","code":410}}`
		var out bytes.Buffer
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		err := WatchResources(ctx, watchClient(t, addedPod+expired), namespace, managedByValue, &out)
		if err == nil || !strings.Contains(err.Error(), "pods watch lost continuity") {
			t.Fatalf("expected a watch gap error, got %v", err)
		}
		if strings.Count(out.String(), "\n") != 1 || !strings.Contains(out.String(), "type=ADDED name=sample") {
			t.Fatalf("unexpected notifications: %q", out.String())
		}
	})
}
