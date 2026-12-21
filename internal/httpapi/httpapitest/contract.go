// Package httpapitest checks HTTP responses against the platform OpenAPI contract.
package httpapitest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
)

func LoadContract(t *testing.T) (*openapi3.T, routers.Router) {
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

// ServeContractJSON serves req and checks the response against the operation
// the contract defines for it, then decodes the body into out.
func ServeContractJSON(t *testing.T, handler http.Handler, req *http.Request, out any) int {
	t.Helper()
	_, router := LoadContract(t)
	route, _, err := router.FindRoute(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	body := res.Body.Bytes()
	ValidateJSONResponse(t, route, req, res.Result())
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatal(err)
	}
	return res.Code
}

func ValidateJSONResponse(t *testing.T, route *routers.Route, req *http.Request, resp *http.Response) {
	t.Helper()
	ResponseSchema(t, route, resp.StatusCode)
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
func ResponseSchema(t *testing.T, route *routers.Route, status int) *openapi3.Schema {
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
