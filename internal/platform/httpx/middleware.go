// Package httpx is the HTTP edge: middleware, error responses and the helpers
// that wire generated handlers to net/http. It knows nothing about business
// features.
//
// Middleware are plain func(http.Handler) http.Handler values composed with
// Chain. There is no framework.
package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"time"

	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/logging"
)

// Middleware wraps a handler.
type Middleware func(http.Handler) http.Handler

// Chain wraps h so that the first middleware listed is the outermost one:
// Chain(h, a, b) runs a, then b, then h.
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for _, mw := range slices.Backward(mws) {
		h = mw(h)
	}
	return h
}

// Timeout gives every request a deadline of at most d. It only sets the
// context deadline: handlers and the database calls beneath them stop when it
// expires, and Responder.Error answers the resulting context.DeadlineExceeded
// with a 504 problem. A shorter deadline already on the request is kept.
func Timeout(d time.Duration) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// MaxBody caps request body size. Reads beyond the limit fail with
// *http.MaxBytesError, which the JSON decoding path maps to a 413 problem.
func MaxBody(limit int64) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, r)
		})
	}
}

// SecurityHeaders sets conservative headers on every response. An API serves
// no HTML, so the content security policy forbids everything, and responses are
// not cacheable by default because most carry user data. With hsts set (production,
// where TLS ends at a proxy in front) browsers are told to use HTTPS only.
func SecurityHeaders(hsts bool) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Cache-Control", "no-store")
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
			h.Set("Referrer-Policy", "no-referrer")
			if hsts {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Recover turns a panic in a handler into a 500 problem response and logs the
// stack. http.ErrAbortHandler is re-panicked so the server aborts the request
// as the standard library intends.
func Recover(log *slog.Logger, resp *Responder) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			defer recoverPanic(log, resp, rec, r)
			next.ServeHTTP(rec, r)
		})
	}
}

// recoverPanic must be the deferred function itself: recover only works when
// called directly by a deferred call.
func recoverPanic(log *slog.Logger, resp *Responder, w *statusRecorder, r *http.Request) {
	rec := recover()
	if rec == nil {
		return
	}
	if rec == http.ErrAbortHandler { //nolint:errorlint // sentinel panic value, not an error chain
		panic(rec)
	}
	log.ErrorContext(r.Context(), "panic in handler",
		"panic", fmt.Sprint(rec), "stack", string(debug.Stack()))
	if w.wrote {
		// Status and part of the body are already on the wire: a second body would
		// only corrupt it. The log above is the record.
		return
	}
	resp.Error(w, r, errs.Wrap(errs.ErrInternal, errors.New("panic")))
}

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
