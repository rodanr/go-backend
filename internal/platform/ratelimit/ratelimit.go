// Package ratelimit defines the technology-agnostic rate-limiter port, key
// hashing helpers, and an in-memory implementation for unit tests. Concrete
// distributed limiters live in internal/infra/ (for example
// internal/infra/postgres).
package ratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"strings"
	"sync"
	"time"

	"example.com/go-backend/internal/platform/clock"
)

// Limiter counts one event for key and reports whether it is within the limit.
type Limiter interface {
	// Allow records an event for key and reports whether the caller is still
	// within limit events per window. When it is not, retryAfter is how long
	// until the window resets.
	Allow(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, retryAfter time.Duration, err error)
}

// KeyForEmail returns a limiter key for an email address without storing the
// address itself (the key is a hash of the normalised address).
func KeyForEmail(scope, email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return scope + ":email:" + hex.EncodeToString(sum[:16])
}

// KeyForIP returns a limiter key for a client IP. An IPv6 client normally
// controls a whole /64, so it is keyed by that prefix; IPv4-mapped IPv6
// addresses count as their IPv4 address.
func KeyForIP(scope, ip string) string { return scope + ":ip:" + normalizeIP(ip) }

func normalizeIP(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.WithZone("").Unmap()
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr, 64).Masked().String()
}

// Memory is an in-process Limiter for tests and single-process tools.
type Memory struct {
	clock clock.Clock
	mu    sync.Mutex
	hits  map[string]memWindow
}

type memWindow struct {
	start time.Time
	n     int
}

// NewMemory returns a Memory limiter.
func NewMemory(clk clock.Clock) *Memory { return &Memory{clock: clk, hits: map[string]memWindow{}} }

const maxMemoryKeys = 16_384

// Allow implements Limiter. When the in-memory table reaches maxMemoryKeys,
// expired windows are swept (and if still full, cleared) so a spoofed-IP flood
// cannot grow memory without bound.
func (m *Memory) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock.Now()
	start := now.Truncate(window)
	if len(m.hits) >= maxMemoryKeys {
		for k, v := range m.hits {
			if v.start.Before(start) {
				delete(m.hits, k)
			}
		}
		if len(m.hits) >= maxMemoryKeys {
			clear(m.hits)
		}
	}
	w := m.hits[key]
	if w.start.Before(start) {
		w = memWindow{start: start}
	}
	w.n++
	m.hits[key] = w
	if w.n <= limit {
		return true, 0, nil
	}
	return false, max(w.start.Add(window).Sub(now), time.Second), nil
}

// Tiered checks fast (typically an in-memory limiter) before delegating to
// backing (typically Postgres). A burst from one IP is rejected in memory
// without consuming connections from the primary database pool.
type Tiered struct {
	fast    Limiter
	backing Limiter
}

var _ Limiter = (*Tiered)(nil)

// NewTiered returns a Limiter that short-circuits rejections in fast before
// calling backing.
func NewTiered(fast, backing Limiter) *Tiered {
	return &Tiered{fast: fast, backing: backing}
}

// Allow implements Limiter.
func (t *Tiered) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	if t.fast != nil {
		allowed, retryAfter, err := t.fast.Allow(ctx, key, limit, window)
		if err != nil || !allowed {
			return allowed, retryAfter, err
		}
	}
	return t.backing.Allow(ctx, key, limit, window)
}
