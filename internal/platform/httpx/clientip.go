package httpx

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ClientIP returns the caller's IP address for rate limiting and audit logs.
//
// Forwarding headers are trivially spoofable, so they are honoured only when
// trustedHeader is configured (the service runs behind a proxy that overwrites
// it). Otherwise the TCP peer address is used. For X-Forwarded-For style lists
// the right-most entry is used: it is the one appended by the nearest trusted
// proxy, whereas the left-most is client-controlled.
func ClientIP(r *http.Request, trustedHeader string) string {
	if trustedHeader != "" {
		if v := r.Header.Get(trustedHeader); v != "" {
			parts := strings.Split(v, ",")
			candidate := strings.TrimSpace(parts[len(parts)-1])
			if addr, err := netip.ParseAddr(candidate); err == nil {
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
