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
