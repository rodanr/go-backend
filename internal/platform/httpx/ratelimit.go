package httpx

import (
	"math"
	"net"
	"net/http"
	"net/netip"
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
// trust names a header set by proxies you control.
func RateLimit(limiter ratelimit.Limiter, scope string, limit int, window time.Duration, trust ProxyTrust, resp *Responder) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := ratelimit.KeyForIP(scope, ClientIP(r, trust))
			allowed, retryAfter, err := limiter.Allow(r.Context(), key, limit, window)
			if err != nil {
				resp.Error(w, r, errs.Wrap(errs.ErrUnavailable, err))
				return
			}
			if !allowed {
				w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retryAfter.Seconds()))))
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

// ProxyTrust says whether, and how far, a forwarding header may be believed.
type ProxyTrust struct {
	// Header is the header the proxies append the client address to (for example
	// "X-Forwarded-For"). Empty means no forwarding header is ever trusted.
	Header string
	// Hops is how many trusted proxies append to Header; the client address is the
	// Hops-th entry from the right. Zero counts as one.
	Hops int
}

// ClientIP returns the caller's IP address for rate limiting and audit logs.
//
// Forwarding headers are trivially spoofable, so they are honoured only when
// trust.Header is configured (the service runs behind proxies that append to
// it). Entries are counted from the right across every header line, because
// each trusted proxy appends and the left side is client-controlled: with one
// proxy the right-most entry is the client, with two the second from the right.
// A header that has fewer entries than trusted hops, or an entry that is not an
// address, is ignored and the TCP peer address is used.
func ClientIP(r *http.Request, trust ProxyTrust) string {
	if trust.Header != "" {
		hops := max(trust.Hops, 1)
		var entries []string
		for _, line := range r.Header.Values(trust.Header) {
			for part := range strings.SplitSeq(line, ",") {
				entries = append(entries, strings.TrimSpace(part))
			}
		}
		if len(entries) >= hops {
			if addr, err := netip.ParseAddr(entries[len(entries)-hops]); err == nil {
				return addr.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
