package httpapi_test

import (
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func TestHTTPContract(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	router, err := legacy.NewRouter(doc)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "platform.db"), store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	closed, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "closed.db"), store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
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
		{"GET", "/api/missing", s, 404, "NOT_FOUND"},
		{"GET", "/api", s, 404, "NOT_FOUND"},
		{"POST", "/api/system", s, 405, "METHOD_NOT_ALLOWED"},
		{"GET", "/api/system", closed, 500, "INTERNAL"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		route, _, err := router.FindRoute(req)
		if tc.status == 404 || tc.status == 405 {
			if err == nil || routingErrors.Status(tc.status) == nil {
				t.Fatalf("%s %s: expected a routing error documented as %d", tc.method, tc.path, tc.status)
			}
			route = &routers.Route{Spec: doc, Operation: &openapi3.Operation{Responses: routingErrors}}
		} else if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.path, err)
		} else {
			covered[route.Method+" "+route.Path] = true
		}
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			handler := httpapi.NewHandler(tc.db, "dev", slog.New(slog.DiscardHandler))
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			resp := res.Result()
			defer resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.status)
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
