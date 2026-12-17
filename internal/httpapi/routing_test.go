package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRegisteredAPISubtreeAcceptsTrailingSlash(t *testing.T) {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/example/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := assembleHandler(api, http.NotFoundHandler(), slog.New(slog.DiscardHandler))
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest("GET", "/api/example/", nil))
	if res.Code != http.StatusNoContent {
		t.Fatalf("subtree root returned %d, want 204", res.Code)
	}
}

func TestUnmappedErrorWithWrappedResponseWriter(t *testing.T) {
	api := http.NewServeMux()
	// TimeoutHandler supplies its own ResponseWriter between the logger and the endpoint.
	api.Handle("GET /api/example", http.TimeoutHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recordError(r, errors.New("private upstream failure"))
		writeError(w, http.StatusBadGateway)
	}), 5*time.Second, ""))
	var logs bytes.Buffer
	handler := assembleHandler(api, http.NotFoundHandler(), slog.New(slog.NewTextHandler(&logs, nil)))
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest("GET", "/api/example", nil))

	var body struct{ Code string }
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if res.Code != http.StatusInternalServerError || body.Code != "INTERNAL" {
		t.Errorf("unmapped error returned %d %s, want 500 INTERNAL", res.Code, res.Body)
	}
	if strings.Contains(res.Body.String(), "private upstream failure") ||
		!strings.Contains(logs.String(), "private upstream failure") || strings.Count(logs.String(), "\n") != 1 {
		t.Errorf("expected details only in a single log entry, got response %q and log %q", res.Body, logs.String())
	}
}
