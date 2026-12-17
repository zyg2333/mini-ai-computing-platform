package httpapi_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func openTestStore(t *testing.T, migrations fs.FS) *store.Store {
	t.Helper()
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "platform.db"), migrations)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestSystemReportsBuildAndMigratedSchemaVersions(t *testing.T) {
	s := openTestStore(t, fstest.MapFS{
		"001_init.sql": {Data: []byte("CREATE TABLE example (id INTEGER PRIMARY KEY);")},
	})
	handler := httpapi.NewHandler(s, "test-build", slog.New(slog.DiscardHandler), nil)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/system", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("GET /api/system returned %d, want 200", res.Code)
	}
	var info struct {
		Version       string
		SchemaVersion int
	}
	if err := json.Unmarshal(res.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Version != "test-build" || info.SchemaVersion != 1 {
		t.Errorf("system info = %+v, want version test-build and schema version 1", info)
	}
}

func TestHealthzReflectsDatabaseAvailability(t *testing.T) {
	s := openTestStore(t, store.Migrations())
	handler := httpapi.NewHandler(s, "dev", slog.New(slog.DiscardHandler), nil)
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

func TestStaticHosting(t *testing.T) {
	s := openTestStore(t, store.Migrations())
	const index = "<!doctype html><title>Platform</title>"
	web := fstest.MapFS{
		"index.html":     {Data: []byte(index)},
		"assets/app.css": {Data: []byte("body {}")},
	}
	handler := httpapi.NewHandler(s, "dev", slog.New(slog.DiscardHandler), web)
	for _, tc := range []struct {
		path   string
		status int
		body   string
	}{
		{"/", http.StatusOK, index},
		{"/assets/app.css", http.StatusOK, "body {}"},
		{"/assets/missing.js", http.StatusNotFound, "404 page not found\n"},
		{"/assets/index.html", http.StatusNotFound, "404 page not found\n"},
		{"/assets/", http.StatusNotFound, "404 page not found\n"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if res.Code != tc.status || res.Body.String() != tc.body {
				t.Fatalf("GET %s returned %d %q, want %d %q", tc.path, res.Code, res.Body, tc.status, tc.body)
			}
			if tc.status == http.StatusNotFound && res.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
				t.Errorf("missing asset returned %q, want plain text", res.Header().Get("Content-Type"))
			}
		})
	}
}

func TestStaticFilePermissionDenied(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "private.txt")
	if err := os.WriteFile(path, []byte("private contents"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("current user can read files without read permission")
	} else if !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	s := openTestStore(t, store.Migrations())
	handler := httpapi.NewHandler(s, "dev", slog.New(slog.DiscardHandler), os.DirFS(dir))
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/private.txt", nil))
	if res.Code != http.StatusForbidden || res.Body.String() != "403 Forbidden\n" {
		t.Fatalf("expected generic 403, got %d %q", res.Code, res.Body)
	}
}

func TestIndexRefreshesWhenBuildsShareAModificationTime(t *testing.T) {
	s := openTestStore(t, store.Migrations())
	modified := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const index = `<script src="/assets/new.js"></script>`
	web := fstest.MapFS{"index.html": {Data: []byte(index), ModTime: modified}}
	handler := httpapi.NewHandler(s, "dev", slog.New(slog.DiscardHandler), web)
	for _, path := range []string{"/", "/index.html"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("If-Modified-Since", modified.Format(http.TimeFormat))
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusOK || res.Body.String() != index {
			t.Errorf("GET %s returned %d %q, want current index.html", path, res.Code, res.Body)
		}
		if got := res.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want no-store", path, got)
		}
	}
}
