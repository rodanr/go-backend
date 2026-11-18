package httpx

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"

	"example.com/go-backend/internal/platform/errs"
)

// Recover turns a panic in a handler into a 500 problem response and logs the
// stack. http.ErrAbortHandler is re-panicked so the server aborts the request
// as the standard library intends.
func Recover(log *slog.Logger, resp *Responder) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer recoverPanic(log, resp, w, r)
			next.ServeHTTP(w, r)
		})
	}
}

// recoverPanic must be the deferred function itself: recover only works when
// called directly by a deferred call.
func recoverPanic(log *slog.Logger, resp *Responder, w http.ResponseWriter, r *http.Request) {
	rec := recover()
	if rec == nil {
		return
	}
	if rec == http.ErrAbortHandler { //nolint:errorlint // sentinel panic value, not an error chain
		panic(rec)
	}
	log.ErrorContext(r.Context(), "panic in handler",
		"panic", fmt.Sprint(rec), "stack", string(debug.Stack()))
	resp.Error(w, r, errs.Wrap(errs.ErrInternal, errors.New("panic")))
}
