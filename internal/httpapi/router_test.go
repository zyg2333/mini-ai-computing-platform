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

func TestHealthzReflectsDatabaseAvailability(t *testing.T) {
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "platform.db"), store.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	handler := httpapi.NewHandler(s)
	getHealth := func() *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		return res
	}

	res := getHealth()
	if res.Code != http.StatusOK {
		t.Errorf("GET /healthz returned %d, want 200", res.Code)
	}
	if got := res.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if got := strings.TrimSpace(res.Body.String()); got != `{"status":"ok"}` {
		t.Errorf("unexpected health response: %s", got)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got := getHealth().Code; got != http.StatusServiceUnavailable {
		t.Errorf("GET /healthz after database close returned %d, want 503", got)
	}
}
