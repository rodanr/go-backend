package httpx

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ratelimit"
)

// RateLimit allows at most limit requests per window from one client IP and
// answers the rest with a 429 problem and Retry-After. Counting goes through the
// Limiter: with the Postgres limiter the budget is shared by every instance. If
// the limiter cannot decide the request is refused with a 503 (fail closed): this
// guards credential endpoints, and a database outage fails them anyway.
//
// The client IP comes from ClientIP: forwarding headers are ignored unless
// trustedHeader names a header set by a proxy you control.
func RateLimit(limiter ratelimit.Limiter, scope string, limit int, window time.Duration, trustedHeader string, resp *Responder) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := ratelimit.KeyForIP(scope, ClientIP(r, trustedHeader))
			allowed, retryAfter, err := limiter.Allow(r.Context(), key, limit, window)
			if err != nil {
				resp.Error(w, r, errs.Wrap(errs.ErrUnavailable, err))
				return
			}
			if !allowed {
				w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
				resp.Error(w, r, errs.ErrRateLimited)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// OnPrefix applies mw only to requests whose path starts with prefix, leaving
// every other route untouched.
func OnPrefix(prefix string, mw Middleware) Middleware {
	return func(next http.Handler) http.Handler {
		limited := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, prefix) {
				limited.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
