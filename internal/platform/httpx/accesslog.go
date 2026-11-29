package httpx

import (
	"context"
	"log/slog"
	"net/http"
	"time"
)

type routeKey struct{}

// routeHolder carries the matched route pattern up to AccessLog. The API sits on
// its own mux behind a prefix route of the root mux, and middleware in between
// copies the request, so the request AccessLog holds only knows the prefix.
type routeHolder struct{ pattern string }

// RouteFrom reports to AccessLog which route of mux the request will hit,
// decided before any handler runs, so requests rejected early (401, 400) are
// logged with their real route too. Put it where it sees the request first.
func RouteFrom(mux *http.ServeMux) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if h, ok := r.Context().Value(routeKey{}).(*routeHolder); ok {
				_, h.pattern = mux.Handler(r)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Observer is told about every finished request (route pattern, method, status,
// duration): the hook the metrics collector uses.
type Observer interface {
	Observe(route, method string, status int, d time.Duration)
}

// AccessLog logs one line per request: method, route pattern, status, size and
// duration. It logs the matched route pattern (for example "GET /v1/notes/{id}")
// and never the raw path, so identifiers and tokens in URLs stay out of logs
// and log cardinality stays low.
func AccessLog(log *slog.Logger, observers ...Observer) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			holder := &routeHolder{}
			ctx := context.WithValue(r.Context(), routeKey{}, holder)
			r = r.WithContext(ctx)

			next.ServeHTTP(rec, r)

			pattern := holder.pattern
			if pattern == "" {
				pattern = r.Pattern
			}
			if pattern == "" || pattern == "/" {
				pattern = "unmatched" // nothing but the catch-all matched
			}
			elapsed := time.Since(start)
			for _, o := range observers {
				o.Observe(pattern, r.Method, rec.status, elapsed)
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
			log.LogAttrs(ctx, level, "http request",
				slog.String("route", pattern),
				slog.String("method", r.Method),
				slog.Int("status", rec.status),
				slog.Int("bytes", rec.bytes),
				slog.Duration("duration", elapsed),
			)
		})
	}
}
