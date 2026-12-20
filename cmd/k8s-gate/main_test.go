package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/jobmanifest"
	"github.com/zyg2333/mini-ai-computing-platform/internal/k8s"

	"k8s.io/client-go/rest"
	restfake "k8s.io/client-go/rest/fake"
)

const taskID = "6681de48-9bf7-4fb4-a16c-6be2c2ed9eab"

func TestGateIdentityArguments(t *testing.T) {
	t.Setenv("KUBECONFIG", "/dev/null")
	for _, tc := range []struct{ task, round, want string }{
		{"42", "1", "UUID v4"},
		{strings.ToUpper(taskID), "1", "UUID v4"},
		{taskID, "0", "positive"},
		{taskID, "-1", "positive"},
		{taskID, "1.5", "round"},
		{taskID, "10000000000000000", "Job name"},
		// A 63-character name passes validation and reaches the context guard.
		{taskID, "1000000000000000", "refusing to run: expected context"},
	} {
		for _, args := range [][]string{
			{"claim", tc.task, tc.round},
			{"release-hold", tc.task, tc.round, "uid"},
		} {
			if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%v: got %v, want %q", args, err, tc.want)
			}
		}
	}
}

// Exercise the command's JSON via client-go and an in-memory HTTP transport.
func TestCreateOrClaimHTTP(t *testing.T) {
	id, err := jobmanifest.NewIdentity(taskID, 7, managedByValue)
	if err != nil {
		t.Fatal(err)
	}
	const job = `{"kind":"Job","apiVersion":"batch/v1","metadata":{"name":"mini-ai-t6681de48-9bf7-4fb4-a16c-6be2c2ed9eab-r7","uid":"old","resourceVersion":"75"}}`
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
			err := RunClaim(t.Context(), cfg, id, &out)
			t.Logf("%s%v", out.String(), err)
			var got k8s.ClaimResult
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
