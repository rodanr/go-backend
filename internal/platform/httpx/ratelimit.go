package httpx

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/httprate"

	"example.com/go-backend/internal/platform/errs"
)

// RateLimit allows at most limit requests per window from one client IP and
// answers the rest with a 429 problem and Retry-After. State is in memory and
// per process: with several instances the effective limit is limit x instances.
// A shared store (for example Redis) is an extension, see docs/extending.md.
//
// The client IP comes from ClientIP: forwarding headers are ignored unless
// trustedHeader names a header set by a proxy you control.
func RateLimit(limit int, window time.Duration, trustedHeader string, resp *Responder) Middleware {
	return httprate.LimitBy(limit, window,
		func(r *http.Request) (string, error) { return ClientIP(r, trustedHeader), nil },
		httprate.WithLimitHandler(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", strconv.Itoa(int(window.Seconds())))
			resp.Error(w, r, errs.ErrRateLimited)
		}),
	)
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
