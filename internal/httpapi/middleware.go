package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync/atomic"
	"time"
)

type requestLogKey struct{}

type requestLog struct {
	status int
	// A timeout middleware can return while its handler is still reporting an error.
	failure atomic.Pointer[slog.Attr]
}

type loggingResponseWriter struct {
	http.ResponseWriter
	requestLog
}

func (w *loggingResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *loggingResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func recordError(r *http.Request, err error) {
	entry := r.Context().Value(requestLogKey{}).(*requestLog)
	attr := slog.Any("error", err)
	entry.failure.Store(&attr)
}

func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := &loggingResponseWriter{ResponseWriter: w}
		// Inner middleware may wrap the writer. Keep error reporting on the request.
		ctx := context.WithValue(r.Context(), requestLogKey{}, &res.requestLog)
		r = r.WithContext(ctx)
		defer res.log(logger, r, time.Now())
		defer res.recoverPanic(r)
		next.ServeHTTP(res, r)
	})
}

func (w *loggingResponseWriter) recoverPanic(r *http.Request) {
	cause := recover()
	if cause == nil {
		return
	}
	recordError(r, fmt.Errorf("panic: %v\n%s", cause, debug.Stack()))
	if w.status != 0 {
		// Headers are already committed. Abort instead of appending another response.
		panic(http.ErrAbortHandler)
	}
	if isAPIPath(r.URL.Path) {
		writeError(w, http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusInternalServerError)
}

func (entry *requestLog) log(logger *slog.Logger, r *http.Request, start time.Time) {
	failure := entry.failure.Load()
	level := slog.LevelDebug
	switch {
	case entry.status >= 500 || failure != nil:
		level = slog.LevelError
	case entry.status >= 400:
		level = slog.LevelInfo
	}
	attrs := []slog.Attr{
		slog.String("method", r.Method),
		slog.String("path", r.URL.Path),
		slog.Int("status", entry.status),
		slog.Duration("duration", time.Since(start)),
	}
	if failure != nil {
		attrs = append(attrs, *failure)
	}
	logger.LogAttrs(r.Context(), level, "HTTP request", attrs...)
}
