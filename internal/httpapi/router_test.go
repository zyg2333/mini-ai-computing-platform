package httpapi_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/zyg2333/mini-ai-computing-platform/internal/httpapi"
)

func TestSystemReportsBuildAndMigratedSchemaVersions(t *testing.T) {
	s := openTestStore(t, fstest.MapFS{
		"001_init.sql": {Data: []byte("CREATE TABLE example (id INTEGER PRIMARY KEY);")},
	})
	handler := newTestPlatform(t).handlerOn(s, httpapi.Options{Version: "test-build"})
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

func TestSystemReportsModeAndSchedulingPoliciesFromStartupFlags(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
		want  string
	}{
		{"strict first fit", []string{"--queue-policy=strict-fifo", "--placement=first-fit"},
			`{"mode":"sim","queuePolicy":"strict-fifo","placement":"first-fit"}`},
		{"defaults", nil,
			`{"mode":"sim","queuePolicy":"runnable-first","placement":"best-fit"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := newTestPlatform(t, tc.flags...).handler(httpapi.Options{})
			var info struct {
				Mode        string `json:"mode"`
				QueuePolicy string `json:"queuePolicy"`
				Placement   string `json:"placement"`
			}
			req := httptest.NewRequest(http.MethodGet, "/api/system", nil)
			if status := serveContractJSON(t, handler, req, &info); status != http.StatusOK {
				t.Fatalf("GET /api/system returned %d, want 200", status)
			}
			got, err := json.Marshal(info)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("system settings = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestHealthzReflectsDatabaseAvailability(t *testing.T) {
	p := newTestPlatform(t)
	handler := p.handler(httpapi.Options{})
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

	if err := p.db.Close(); err != nil {
		t.Fatal(err)
	}
	if got := getHealth().Code; got != http.StatusServiceUnavailable {
		t.Errorf("GET /healthz after database close returned %d, want 503", got)
	}
}

func TestStaticHosting(t *testing.T) {
	const index = "<!doctype html><title>Platform</title>"
	web := fstest.MapFS{
		"index.html":     {Data: []byte(index)},
		"assets/app.css": {Data: []byte("body {}")},
	}
	handler := newTestPlatform(t).handler(httpapi.Options{Web: web})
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
	handler := newTestPlatform(t).handler(httpapi.Options{Web: os.DirFS(dir)})
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/private.txt", nil))
	if res.Code != http.StatusForbidden || res.Body.String() != "403 Forbidden\n" {
		t.Fatalf("expected generic 403, got %d %q", res.Code, res.Body)
	}
}

func TestIndexRefreshesWhenBuildsShareAModificationTime(t *testing.T) {
	modified := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const index = `<script src="/assets/new.js"></script>`
	web := fstest.MapFS{"index.html": {Data: []byte(index), ModTime: modified}}
	handler := newTestPlatform(t).handler(httpapi.Options{Web: web})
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
