package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func loadContract(t *testing.T) (*openapi3.T, routers.Router) {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	router, err := legacy.NewRouter(doc)
	if err != nil {
		t.Fatal(err)
	}
	return doc, router
}

// serveContractJSON serves req and checks the response against the operation
// the contract defines for it, then decodes the body into out.
func serveContractJSON(t *testing.T, handler http.Handler, req *http.Request, out any) int {
	t.Helper()
	_, router := loadContract(t)
	route, _, err := router.FindRoute(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	body := res.Body.Bytes()
	validateJSONResponse(t, route, req, res.Result())
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatal(err)
	}
	return res.Code
}

func TestHTTPContract(t *testing.T) {
	doc, router := loadContract(t)
	platform := newTestPlatform(t)
	s := platform.db
	closed := openTestStore(t, store.Migrations())
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	// Even a file at the exact request path must not shadow an API or health response.
	web := fstest.MapFS{
		"healthz":     {Data: []byte("static")},
		"api/system":  {Data: []byte("static")},
		"api/missing": {Data: []byte("static")},
	}

	// Routing errors have no matching operation. The contract names their
	// shared response components by HTTP status.
	routingErrors := openapi3.NewResponses()
	if doc.Components != nil {
		for status, ref := range doc.Components.Responses {
			routingErrors.Set(status, ref)
		}
	}
	covered := make(map[string]bool)
	for _, tc := range []struct {
		method, path string
		db           httpapi.Store
		status       int
		code         string
	}{
		{"GET", "/healthz", s, 200, ""},
		{"GET", "/api/system", s, 200, ""},
		{"GET", "/api/tasks", s, 200, ""},
		{"POST", "/api/tasks", s, 201, ""},
		{"GET", "/api/missing", s, 404, "NOT_FOUND"},
		{"GET", "/api//missing", s, 404, "NOT_FOUND"},
		{"GET", "/api/../healthz", s, 404, "NOT_FOUND"},
		{"GET", "/api", s, 404, "NOT_FOUND"},
		{"GET", "/api/", s, 404, "NOT_FOUND"},
		{"GET", "/api//", s, 404, "NOT_FOUND"},
		{"POST", "/api/system", s, 405, "METHOD_NOT_ALLOWED"},
		{"GET", "/api/system", closed, 500, "INTERNAL"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.method == "POST" && tc.path == "/api/tasks" {
			req = httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"name":"train","requestedGpus":1}`))
			req.Header.Set("Content-Type", "application/json")
		}
		route, _, err := router.FindRoute(req)
		if tc.status == 404 || tc.status == 405 {
			if err == nil {
				t.Fatalf("%s %s: expected no matching operation", tc.method, tc.path)
			}
			route = &routers.Route{Spec: doc, Operation: &openapi3.Operation{Responses: routingErrors}}
		} else if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.path, err)
		} else {
			if err := openapi3filter.ValidateRequest(t.Context(), &openapi3filter.RequestValidationInput{Request: req, Route: route}); err != nil {
				t.Fatal(err)
			}
			covered[route.Method+" "+route.Path] = true
		}
		t.Run(fmt.Sprintf("%s %s %d", tc.method, tc.path, tc.status), func(t *testing.T) {
			handler := platform.handlerOn(tc.db, httpapi.Options{Web: web})
			if tc.path == "/api/missing" {
				before := listTasks(t, handler)
				defer func() {
					if after := listTasks(t, handler); !reflect.DeepEqual(before, after) {
						t.Errorf("tasks changed after unknown API path: %+v", after)
					}
				}()
			}
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			resp := res.Result()
			defer resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.status)
			}
			if tc.status == 405 && resp.Header.Get("Allow") != "GET, HEAD" {
				t.Errorf("Allow = %q, want GET, HEAD", resp.Header.Get("Allow"))
			}
			validateJSONResponse(t, route, req, resp)
			if tc.code != "" {
				var body struct{ Code string }
				if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body.Code != tc.code {
					t.Errorf("code = %q, want %q", body.Code, tc.code)
				}
				if strings.Contains(res.Body.String(), "database is closed") {
					t.Errorf("response disclosed database error: %s", res.Body)
				}
			}
		})
	}
	for path, item := range doc.Paths.Map() {
		for method := range item.Operations() {
			if !covered[method+" "+path] {
				t.Errorf("missing contract test for %s %s", method, path)
			}
		}
	}
}

func validateJSONResponse(t *testing.T, route *routers.Route, req *http.Request, resp *http.Response) {
	t.Helper()
	// ValidateResponse skips body validation when the contract omits the schema.
	ref := route.Operation.Responses.Status(resp.StatusCode)
	if ref == nil {
		t.Fatalf("undocumented status %d", resp.StatusCode)
	}
	if media := ref.Value.Content["application/json"]; media == nil || media.Schema == nil {
		t.Fatalf("missing JSON response schema for status %d", resp.StatusCode)
	}
	if err := openapi3filter.ValidateResponse(t.Context(), &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: req, Route: route},
		Status:                 resp.StatusCode,
		Header:                 resp.Header,
		Body:                   resp.Body,
		Options:                &openapi3filter.Options{IncludeResponseStatus: true},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSubmitContractRejectsIncompleteOrMismatchedErrors(t *testing.T) {
	_, router := loadContract(t)
	req := httptest.NewRequest("POST", "/api/tasks", nil)
	route, _, err := router.FindRoute(req)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		status int
		body   string
	}{
		{400, `{"code":"INVALID_ARGUMENT","message":"invalid","details":{"reason":"invalid"}}`},
		{400, `{"code":"INVALID_ARGUMENT","message":"invalid","details":{"field":null}}`},
		{400, `{"code":"GPU_REQUEST_EXCEEDS_LIMIT","message":"limit","details":{}}`},
		{400, `{"code":"GPU_REQUEST_EXCEEDS_LIMIT","message":"limit"}`},
		{500, `{"code":"INVALID_ARGUMENT","message":"invalid"}`},
	} {
		schema := route.Operation.Responses.Status(tc.status).Value.Content["application/json"].Schema.Value
		var body any
		if err := json.Unmarshal([]byte(tc.body), &body); err != nil {
			t.Fatal(err)
		}
		if err := schema.VisitJSON(body); err == nil {
			t.Errorf("contract accepted %d %s", tc.status, tc.body)
		}
	}
}
