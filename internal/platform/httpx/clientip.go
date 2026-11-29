package httpx

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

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
