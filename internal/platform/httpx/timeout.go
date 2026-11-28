package httpx

import (
	"context"
	"net/http"
	"time"
)

// Timeout gives every request a deadline of at most d. It only sets the
// context deadline: handlers and the database calls beneath them stop when it
// expires, and Responder.Error answers the resulting context.DeadlineExceeded
// with a 504 problem. It never writes a response itself, so a handler that is
// about to finish is not cut off mid-response.
//
// A deadline already on the request (a shorter one) is kept.
func Timeout(d time.Duration) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
