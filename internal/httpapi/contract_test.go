package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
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
	// Even a file at the exact request path must not shadow an API or health response.
	web := fstest.MapFS{
		"healthz":     {Data: []byte("static")},
		"api/system":  {Data: []byte("static")},
		"api/missing": {Data: []byte("static")},
	}

	// Routing errors have no matching operation. The contract names their
	// shared response components by HTTP status.
	routingErrors := openapi3.NewResponses()
	routingErrors.Set("404", doc.Components.Responses["404"])
	routingErrors.Set("405", doc.Components.Responses["405"])
	covered := make(map[string]bool)
	for _, tc := range []struct {
		method, path   string
		status         int
		code           string
		body           string
		closeDB        bool
		checkUnchanged bool
		seed           bool
	}{
		{method: "GET", path: "/healthz", status: 200},
		{method: "GET", path: "/api/system", status: 200},
		{method: "GET", path: "/api/tasks", status: 200},
		{method: "GET", path: "/api/tasks?page=1&pageSize=100&sort=waitSeconds&order=asc&status=QUEUED&status=RUNNING", status: 200, seed: true},
		{method: "POST", path: "/api/tasks", status: 201, body: `{"name":"train","requestedGpus":1}`},
		// seed submits a task, which gets the first test ID.
		{method: "GET", path: "/api/tasks/00000000-0000-4000-8000-000000000001", status: 200, seed: true},
		{method: "GET", path: "/api/tasks/00000000-0000-4000-8000-000000000001", status: 404, code: "TASK_NOT_FOUND"},
		{method: "GET", path: "/api/tasks/00000000-0000-4000-8000-000000000001", status: 500, code: "INTERNAL", closeDB: true},
		{method: "POST", path: "/api/tasks/00000000-0000-4000-8000-000000000001/complete", status: 404, code: "TASK_NOT_FOUND"},
		{method: "POST", path: "/api/tasks/00000000-0000-4000-8000-000000000001/cancel", status: 404, code: "TASK_NOT_FOUND"},
		{method: "POST", path: "/api/tasks/00000000-0000-4000-8000-000000000001/complete", status: 500, code: "INTERNAL", closeDB: true},
		{method: "POST", path: "/api/tasks/00000000-0000-4000-8000-000000000001/cancel", status: 500, code: "INTERNAL", closeDB: true},
		{method: "GET", path: "/api/cluster", status: 200},
		{method: "GET", path: "/api/cluster", status: 500, code: "INTERNAL", closeDB: true},
		{method: "GET", path: "/api/missing", status: 404, code: "NOT_FOUND", checkUnchanged: true},
		{method: "GET", path: "/api//missing", status: 404, code: "NOT_FOUND"},
		{method: "GET", path: "/api/../healthz", status: 404, code: "NOT_FOUND"},
		{method: "GET", path: "/api", status: 404, code: "NOT_FOUND"},
		{method: "GET", path: "/api/", status: 404, code: "NOT_FOUND"},
		{method: "GET", path: "/api//", status: 404, code: "NOT_FOUND"},
		{method: "POST", path: "/api/system", status: 405, code: "METHOD_NOT_ALLOWED"},
		{method: "GET", path: "/api/system", status: 500, code: "INTERNAL", closeDB: true},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		route, params, err := router.FindRoute(req)
		if tc.code == "NOT_FOUND" || tc.code == "METHOD_NOT_ALLOWED" {
			if err == nil {
				t.Fatalf("%s %s: expected no matching operation", tc.method, tc.path)
			}
			route = &routers.Route{Spec: doc, Operation: &openapi3.Operation{Responses: routingErrors}}
		} else if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.path, err)
		} else {
			if err := openapi3filter.ValidateRequest(t.Context(), &openapi3filter.RequestValidationInput{Request: req, Route: route, PathParams: params}); err != nil {
				t.Fatal(err)
			}
			covered[route.Method+" "+route.Path] = true
		}
		t.Run(fmt.Sprintf("%s %s %d", tc.method, tc.path, tc.status), func(t *testing.T) {
			platform := newTestPlatform(t)
			if tc.seed {
				submitTask(t, platform.handler(httpapi.Options{}), "existing", 1)
			}
			if tc.closeDB {
				if err := platform.db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			handler := platform.handler(httpapi.Options{Web: web})
			if tc.checkUnchanged {
				submitTask(t, handler, "existing", 1)
				defer assertUnchanged(t, handler, observe(t, handler))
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
	responseSchema(t, route, resp.StatusCode)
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

// ValidateResponse skips body validation when the contract omits the schema.
func responseSchema(t *testing.T, route *routers.Route, status int) *openapi3.Schema {
	t.Helper()
	ref := route.Operation.Responses.Status(status)
	if ref == nil || ref.Value == nil {
		t.Fatalf("undocumented status %d", status)
	}
	media := ref.Value.Content["application/json"]
	if media == nil || media.Schema == nil || media.Schema.Value == nil {
		t.Fatalf("missing JSON response schema for status %d", status)
	}
	return media.Schema.Value
}

func TestSubmitContractRejectsIncompleteOrMismatchedErrors(t *testing.T) {
	assertContractRejects(t, "/api/tasks", 400,
		`{"code":"INVALID_ARGUMENT","message":"invalid","details":{"reason":"invalid"}}`,
		`{"code":"INVALID_ARGUMENT","message":"invalid","details":{"field":null}}`,
		`{"code":"GPU_REQUEST_EXCEEDS_LIMIT","message":"limit","details":{}}`,
		`{"code":"GPU_REQUEST_EXCEEDS_LIMIT","message":"limit"}`)
	assertContractRejects(t, "/api/tasks", 500, `{"code":"INVALID_ARGUMENT","message":"invalid"}`)
}

func TestTaskChangeContractRejectsIncompleteOrMismatchedErrors(t *testing.T) {
	for _, op := range []string{"complete", "cancel"} {
		path := "/api/tasks/00000000-0000-4000-8000-000000000001/" + op
		assertContractRejects(t, path, 404,
			`{"code":"NOT_FOUND","message":"Not Found"}`,
			`{"code":"TASK_NOT_FOUND","message":"missing","details":{}}`)
		assertContractRejects(t, path, 409,
			`{"code":"STATE_CONFLICT","message":"conflict"}`,
			`{"code":"STATE_CONFLICT","message":"conflict","details":{"taskId":"00000000-0000-4000-8000-000000000001","operation":"complete"}}`,
			`{"code":"STATE_CONFLICT","message":"conflict","details":{"taskId":"00000000-0000-4000-8000-000000000001","status":"QUEUED","operation":"start"}}`)
	}
}

func assertContractRejects(t *testing.T, path string, status int, bodies ...string) {
	t.Helper()
	_, router := loadContract(t)
	route, _, err := router.FindRoute(httptest.NewRequest("POST", path, nil))
	if err != nil {
		t.Fatal(err)
	}
	schema := responseSchema(t, route, status)
	for _, raw := range bodies {
		var body any
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatal(err)
		}
		if err := schema.VisitJSON(body); err == nil {
			t.Errorf("POST %s contract accepted %d %s", path, status, raw)
		}
	}
}

// OpenAPI 3.0 nullable only widens the type declared beside it. Without that
// type, and under an allOf that rejects null, strict validators reject null
// even though kin-openapi accepts it.
func TestContractNullableSchemasDeclareTheirType(t *testing.T) {
	doc, _ := loadContract(t)
	seen := make(map[*openapi3.Schema]bool)
	var visit func(path string, ref *openapi3.SchemaRef)
	visit = func(path string, ref *openapi3.SchemaRef) {
		if ref == nil || ref.Value == nil || seen[ref.Value] {
			return
		}
		s := ref.Value
		seen[s] = true
		if s.Nullable && s.Type.IsEmpty() {
			t.Errorf("%s is nullable without a type", path)
		}
		for name, prop := range s.Properties {
			visit(path+"/properties/"+name, prop)
		}
		visit(path+"/items", s.Items)
		for i, sub := range append(append(append(openapi3.SchemaRefs{}, s.AllOf...), s.OneOf...), s.AnyOf...) {
			visit(fmt.Sprintf("%s/of/%d", path, i), sub)
		}
	}
	for name, ref := range doc.Components.Schemas {
		visit("#/components/schemas/"+name, ref)
	}
}
