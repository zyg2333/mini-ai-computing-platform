package httpapi

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

type responseLog struct {
	http.ResponseWriter
	status int
	err    error
}

func (w *responseLog) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseLog) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func recordError(w http.ResponseWriter, err error) {
	if log, ok := w.(*responseLog); ok {
		log.err = err
	}
}

func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := &responseLog{ResponseWriter: w}
		defer res.log(logger, r, time.Now())
		defer res.recoverPanic(r)
		next.ServeHTTP(res, r)
	})
}

func (w *responseLog) recoverPanic(r *http.Request) {
	cause := recover()
	if cause == nil {
		return
	}
	w.err = fmt.Errorf("panic: %v\n%s", cause, debug.Stack())
	if w.status != 0 {
		// Headers are already committed. Abort instead of appending another response.
		panic(http.ErrAbortHandler)
	}
	if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusInternalServerError, "INTERNAL")
		return
	}
	w.WriteHeader(http.StatusInternalServerError)
}

func (w *responseLog) log(logger *slog.Logger, r *http.Request, start time.Time) {
	level := slog.LevelDebug
	switch {
	case w.status >= 500 || w.err != nil:
		level = slog.LevelError
	case w.status >= 400:
		level = slog.LevelInfo
	}
	attrs := []slog.Attr{
		slog.String("method", r.Method),
		slog.String("path", r.URL.Path),
		slog.Int("status", w.status),
		slog.Duration("duration", time.Since(start)),
	}
	if w.err != nil {
		attrs = append(attrs, slog.Any("error", w.err))
	}
	logger.LogAttrs(r.Context(), level, "HTTP request", attrs...)
}
