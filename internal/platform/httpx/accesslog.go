package httpx

import (
	"log/slog"
	"net/http"
	"time"
)

// AccessLog logs one line per request: method, route pattern, status, size and
// duration. It logs the matched route pattern (for example "GET /v1/notes/{id}")
// and never the raw path, so identifiers and tokens in URLs stay out of logs
// and log cardinality stays low.
func AccessLog(log *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

			next.ServeHTTP(rec, r)

			pattern := r.Pattern
			if pattern == "" {
				pattern = "unmatched"
			}
			level := slog.LevelInfo
			switch {
			case rec.status == http.StatusServiceUnavailable:
				// Expected while draining or when a dependency is down; the
				// readiness check itself logs the cause.
				level = slog.LevelWarn
			case rec.status >= http.StatusInternalServerError:
				level = slog.LevelError
			}
			log.LogAttrs(r.Context(), level, "http request",
				slog.String("route", pattern),
				slog.String("method", r.Method),
				slog.Int("status", rec.status),
				slog.Int("bytes", rec.bytes),
				slog.Duration("duration", time.Since(start)),
			)
		})
	}
}
