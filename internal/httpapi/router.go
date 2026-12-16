package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"
)

type Store interface {
	Ping(context.Context) error
	SchemaVersion(context.Context) (int, error)
}

func NewHandler(store Store, version string, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := store.Ping(r.Context()); err != nil {
			recordError(w, err)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"status":"ok"}`)
	})
	api := http.NewServeMux()
	api.HandleFunc("GET /api/system", func(w http.ResponseWriter, r *http.Request) {
		schemaVersion, err := store.SchemaVersion(r.Context())
		if err != nil {
			recordError(w, err)
			writeError(w, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Version       string `json:"version"`
			SchemaVersion int    `json:"schemaVersion"`
		}{version, schemaVersion})
	})
	return logRequests(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAPIPath(r.URL.Path) {
			mux.ServeHTTP(w, r)
			return
		}
		// Reject unknown paths before ServeMux can redirect them outside /api.
		if path.Clean(r.URL.Path) != r.URL.Path {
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

var errorCodes = map[int]string{
	http.StatusNotFound:            "NOT_FOUND",
	http.StatusMethodNotAllowed:    "METHOD_NOT_ALLOWED",
	http.StatusInternalServerError: "INTERNAL",
}

func writeError(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{errorCodes[status], http.StatusText(status)})
}
