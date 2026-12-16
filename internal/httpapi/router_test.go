package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func TestHealthz(t *testing.T) {
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "platform.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	handler := httpapi.NewHandler(s)

	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("GET /healthz returned %d, want 200", res.Code)
	}
	if got := res.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if got := strings.TrimSpace(res.Body.String()); got != `{"status":"ok"}` {
		t.Errorf("unexpected health response: %s", got)
	}
}

func TestHealthzUnavailableAfterDatabaseCloses(t *testing.T) {
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "platform.db"))
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.NewHandler(s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /healthz returned %d, want 503", res.Code)
	}
}
