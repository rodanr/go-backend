// Package ratelimit limits how often something may happen, per key and window.
//
// The production implementation (Postgres) keeps counters in the database, so
// limits hold across every instance of the service, not just one process. A
// fixed window is deliberately simple: it can allow up to twice the limit across a
// window boundary, which is acceptable for protecting credential endpoints. The
// in-memory implementation is for tests and single-process tools.
package ratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/pg"
)

// Limiter counts one event for key and says whether it is within the limit.
type Limiter interface {
	// Allow records an event for key and reports whether the caller is still
	// within limit events per window. When it is not, retryAfter is how long until
	// the window resets. An error means the limiter could not decide.
	Allow(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, retryAfter time.Duration, err error)
}

// KeyForEmail returns a limiter key for an email address without storing the
// address itself (the key is a hash of the normalised address).
func KeyForEmail(scope, email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return scope + ":email:" + hex.EncodeToString(sum[:16])
}

// KeyForIP returns a limiter key for a client IP. An IPv6 client normally controls
// a whole /64, so it is keyed by that prefix: otherwise it could rotate source
// addresses and never meet the limit. IPv4-mapped IPv6 addresses count as the
// IPv4 address they carry. A value that is not an address keeps its own key.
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

// Postgres is a Limiter backed by the rate_limits table.
type Postgres struct {
	db    pg.Querier
	clock clock.Clock
}

// NewPostgres returns a Postgres limiter.
func NewPostgres(db pg.Querier, clk clock.Clock) *Postgres { return &Postgres{db: db, clock: clk} }

// Allow implements Limiter with one atomic upsert: concurrent requests from any
// number of instances count exactly once each.
func (p *Postgres) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	now := p.clock.Now()
	start := now.Truncate(window)
	var hits int64
	var winStart time.Time
	err := p.db.QueryRow(ctx, `
		INSERT INTO rate_limits (key, window_start, hits) VALUES ($1, $2, 1)
		ON CONFLICT (key) DO UPDATE SET
			hits = CASE WHEN rate_limits.window_start < $2 THEN 1 ELSE rate_limits.hits + 1 END,
			window_start = GREATEST(rate_limits.window_start, $2)
		RETURNING hits, window_start`, key, start).Scan(&hits, &winStart)
	if err != nil {
		return false, 0, fmt.Errorf("count rate limit hit: %w", err)
	}
	if hits <= int64(limit) {
		return true, 0, nil
	}
	return false, max(winStart.Add(window).Sub(now), time.Second), nil
}

// Memory is an in-process Limiter for tests and tools.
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

// Allow implements Limiter.
func (m *Memory) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock.Now()
	start := now.Truncate(window)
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

// PurgeArgs is the periodic job that deletes old counters.
type PurgeArgs struct{}

// Kind implements jobs.Args.
func (PurgeArgs) Kind() string { return "ratelimit.purge" }

type purgeWorker struct {
	db    pg.Querier
	clock clock.Clock
}

func (w purgeWorker) Work(ctx context.Context, _ PurgeArgs) error {
	// A window that started more than a day ago can no longer be counted against.
	cutoff := w.clock.Now().Add(-24 * time.Hour)
	// Batches keep each statement and lock short. The loop runs until nothing is
	// left (bounded only by the context and a very high ceiling) so a backlog from
	// a burst of one-off keys cannot outgrow a fixed number of batches per run.
	for range maxPurgeBatches {
		tag, err := w.db.Exec(ctx, `
			DELETE FROM rate_limits WHERE key IN (
				SELECT x.key FROM rate_limits x WHERE x.window_start < $1 LIMIT $2)`, cutoff, purgeBatch)
		if err != nil {
			return fmt.Errorf("purge rate limits: %w", err)
		}
		if tag.RowsAffected() < purgeBatch {
			return nil
		}
	}
	return nil
}

const (
	purgeBatch      = 1000
	maxPurgeBatches = 100_000 // 100 million rows per run
)

// RegisterJobs registers the hourly purge of old counters.
func RegisterJobs(jr *jobs.Registry, db pg.Querier, clk clock.Clock) {
	jobs.Register[PurgeArgs](jr, purgeWorker{db: db, clock: clk})
	jobs.RegisterPeriodic(jr, time.Hour, func() PurgeArgs { return PurgeArgs{} })
}
