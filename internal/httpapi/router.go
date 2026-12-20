package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/zyg2333/mini-ai-computing-platform/internal/domain"
	"github.com/zyg2333/mini-ai-computing-platform/internal/service"
)

type Store interface {
	Ping(context.Context) error
	SchemaVersion(context.Context) (int, error)
}

// Options carries the build and startup settings the HTTP layer serves or reports.
type Options struct {
	Version  string
	Mode     domain.ExecutionMode
	Policies domain.SchedulingPolicies
	Logger   *slog.Logger
	// Web holds the built pages. Nil disables static hosting.
	Web fs.FS
}

// NewHandler serves the API, health check and optional static pages.
// Task routes call tasks, which must be started before the handler serves them.
func NewHandler(store Store, tasks *service.Service, opts Options) http.Handler {
	h := &handler{store: store, tasks: tasks, opts: opts}
	nonAPI := http.NewServeMux()
	nonAPI.HandleFunc("GET /healthz", h.getHealth)
	if opts.Web != nil {
		nonAPI.Handle("GET /", staticFiles(opts.Web))
	}
	api := http.NewServeMux()
	api.HandleFunc("GET /api/system", h.getSystem)
	api.HandleFunc("POST /api/tasks", h.submitTask)
	api.HandleFunc("GET /api/tasks", h.listTasks)
	api.HandleFunc("GET /api/tasks/{id}", h.getTask)
	api.HandleFunc("POST /api/tasks/{id}/complete", h.changeTask(tasks.Complete))
	api.HandleFunc("POST /api/tasks/{id}/cancel", h.changeTask(tasks.Cancel))
	api.HandleFunc("GET /api/cluster", h.getCluster)
	return assembleHandler(api, nonAPI, opts.Logger)
}

type handler struct {
	store Store
	tasks *service.Service
	opts  Options
}

func (h *handler) getHealth(w http.ResponseWriter, r *http.Request) {
	if err := h.store.Ping(r.Context()); err != nil {
		recordError(r, err)
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"status":"ok"}`)
}

func (h *handler) getSystem(w http.ResponseWriter, r *http.Request) {
	schemaVersion, err := h.store.SchemaVersion(r.Context())
	if err != nil {
		recordError(r, err)
		writeError(w, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(struct {
		Version       string                 `json:"version"`
		SchemaVersion int                    `json:"schemaVersion"`
		Mode          domain.ExecutionMode   `json:"mode"`
		QueuePolicy   domain.QueuePolicy     `json:"queuePolicy"`
		Placement     domain.PlacementPolicy `json:"placement"`
	}{h.opts.Version, schemaVersion, h.opts.Mode, h.opts.Policies.Queue, h.opts.Policies.Placement})
}

func assembleHandler(api *http.ServeMux, nonAPI http.Handler, logger *slog.Logger) http.Handler {
	return logRequests(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAPIPath(r.URL.Path) {
			nonAPI.ServeHTTP(w, r)
			return
		}
		// Reject dot segments and repeated slashes, but let ServeMux match a trailing slash.
		if path.Clean(r.URL.Path) != strings.TrimSuffix(r.URL.Path, "/") {
			writeError(w, http.StatusNotFound)
			return
		}
		if fallback, pattern := api.Handler(r); pattern == "" {
			fallback.ServeHTTP(routingErrorWriter{w}, r)
			return
		}
		api.ServeHTTP(w, r)
	}))
}

func isAPIPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/")
}

// Keep ServeMux's status and Allow header, replacing its plain-text error body.
type routingErrorWriter struct{ http.ResponseWriter }

func (w routingErrorWriter) WriteHeader(status int)      { writeError(w.ResponseWriter, status) }
func (w routingErrorWriter) Write(p []byte) (int, error) { return len(p), nil }

func writeError(w http.ResponseWriter, status int) {
	var code string
	switch status {
	case http.StatusNotFound:
		code = "NOT_FOUND"
	case http.StatusMethodNotAllowed:
		code = "METHOD_NOT_ALLOWED"
	default:
		status, code = http.StatusInternalServerError, "INTERNAL"
	}
	writeJSON(w, status, apiError{Code: code, Message: http.StatusText(status)})
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}
