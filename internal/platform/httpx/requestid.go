package httpx

import (
	"context"
	"log/slog"
	"net/http"

	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/logging"
)

// RequestIDHeader carries the request correlation id.
const RequestIDHeader = "X-Request-Id"

type requestIDKey struct{}

// RequestID returns the request id stored by the RequestID middleware.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// WithRequestID returns a context carrying id. It also tags log records.
func WithRequestID(ctx context.Context, id string) context.Context {
	ctx = context.WithValue(ctx, requestIDKey{}, id)
	return logging.With(ctx, slog.String("request_id", id))
}

// RequestIDMiddleware assigns every request an id, echoes it in the response
// and attaches it to log records. An inbound id is accepted only when it is a
// well-formed UUID, so callers cannot inject arbitrary text into logs.
func RequestIDMiddleware() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Echo the canonical form: ids.Parse also accepts braces, urn: prefixes
			// and dashless hex, none of which belong in logs and headers.
			id := ids.New().String()
			if parsed, err := ids.Parse(r.Header.Get(RequestIDHeader)); err == nil {
				id = parsed.String()
			}
			w.Header().Set(RequestIDHeader, id)
			next.ServeHTTP(w, r.WithContext(WithRequestID(r.Context(), id)))
		})
	}
}
