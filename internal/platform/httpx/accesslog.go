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

// RouteFrom reports which route of mux the request will hit, decided before any
// handler runs, so AccessLog names the real route on early rejections (401, 400)
// and inner middleware (such as Idempotency) can read it via RoutePattern.
func RouteFrom(mux *http.ServeMux) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h, ok := r.Context().Value(routeKey{}).(*routeHolder)
			if !ok {
				h = &routeHolder{}
				r = r.WithContext(context.WithValue(r.Context(), routeKey{}, h))
			}
			_, h.pattern = mux.Handler(r)
			next.ServeHTTP(w, r)
		})
	}
}

// RoutePattern returns the route pattern resolved by RouteFrom (for example
// "POST /v1/notes" or "PUT /v1/notes/{id}"), or "" when unset.
func RoutePattern(ctx context.Context) string {
	if h, ok := ctx.Value(routeKey{}).(*routeHolder); ok {
		return h.pattern
	}
	return ""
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

// statusRecorder captures the status code and size of a response while still
// supporting http.Flusher and http.ResponseController via Unwrap.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wrote {
		s.status = code
		s.wrote = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wrote {
		s.status = http.StatusOK
		s.wrote = true
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

// Unwrap lets http.NewResponseController reach the underlying writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
