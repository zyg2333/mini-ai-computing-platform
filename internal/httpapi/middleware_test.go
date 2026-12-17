package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

type panicStore struct{}

func (panicStore) Ping(context.Context) error { panic("private ping failure") }

func (panicStore) SchemaVersion(context.Context) (int, error) {
	panic("private schema failure")
}

func TestPanicDetailsOnlyAppearInRequestLog(t *testing.T) {
	var logs bytes.Buffer
	handler := httpapi.NewHandler(panicStore{}, "dev", slog.New(slog.NewTextHandler(&logs, nil)), nil)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/system", nil))

	if res.Code != http.StatusInternalServerError || res.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("expected JSON 500, got %d %v", res.Code, res.Header())
	}
	var body struct{ Code, Message string }
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "INTERNAL" || body.Message == "" || strings.Contains(res.Body.String(), "private schema failure") {
		t.Errorf("expected generic INTERNAL error, got %s", res.Body)
	}
	line := logs.String()
	if strings.Count(line, "\n") != 1 || !strings.Contains(line, "level=ERROR") ||
		!strings.Contains(line, "status=500") || !strings.Contains(line, "private schema failure") {
		t.Errorf("expected one error log with panic details, got %q", line)
	}
}

func TestStaticFileErrorDetailsOnlyAppearInRequestLog(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	web := root.FS()
	if err := root.Close(); err != nil {
		t.Fatal(err)
	}
	s := openTestStore(t, store.Migrations())
	var logs bytes.Buffer
	handler := httpapi.NewHandler(s, "dev", slog.New(slog.NewTextHandler(&logs, nil)), web)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/app.js", nil))

	if res.Code != http.StatusInternalServerError || strings.Contains(res.Body.String(), os.ErrClosed.Error()) {
		t.Fatalf("expected generic 500, got %d %q", res.Code, res.Body)
	}
	line := logs.String()
	if strings.Count(line, "\n") != 1 || !strings.Contains(line, "level=ERROR") ||
		!strings.Contains(line, "status=500") || !strings.Contains(line, os.ErrClosed.Error()) {
		t.Errorf("expected one error log with filesystem details, got %q", line)
	}
}

func TestRequestLog(t *testing.T) {
	s := openTestStore(t, store.Migrations())
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	handler := httpapi.NewHandler(s, "dev", logger, nil)
	check := func(method, path string, status int, level, detail string) {
		t.Helper()
		logs.Reset()
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(method, path+"?token=private", nil))
		if res.Code != status {
			t.Errorf("%s %s returned %d, want %d", method, path, res.Code, status)
		}
		line := logs.String()
		if strings.Count(line, "\n") != 1 || strings.Contains(line, "private") {
			t.Errorf("expected one request log without query parameters, got %q", line)
		}
		for _, field := range []string{"level=" + level, "method=" + method, "path=" + path,
			fmt.Sprintf("status=%d", status), "duration=", detail} {
			if !strings.Contains(line, field) {
				t.Errorf("missing %q in %q", field, line)
			}
		}
	}
	check("GET", "/api/system", 200, "DEBUG", "")
	check("GET", "/api/missing", 404, "INFO", "")
	check("POST", "/api/system", 405, "INFO", "")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	check("GET", "/api/system", 500, "ERROR", "database is closed")
	check("GET", "/healthz", 503, "ERROR", "database is closed")
}
