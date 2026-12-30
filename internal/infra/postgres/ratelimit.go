package postgres

import (
	"context"
	"fmt"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/ratelimit"
)

// RateLimiter implements ratelimit.Limiter backed by the rate_limits table.
type RateLimiter struct {
	db    Querier
	clock clock.Clock
}

var _ ratelimit.Limiter = (*RateLimiter)(nil)

// NewRateLimiter returns a Postgres-backed ratelimit.Limiter.
func NewRateLimiter(db Querier, clk clock.Clock) *RateLimiter {
	return &RateLimiter{db: db, clock: clk}
}

// Allow implements ratelimit.Limiter with one atomic upsert.
func (p *RateLimiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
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

// RateLimitPurgeArgs is the periodic job that deletes old rate-limit counters.
type RateLimitPurgeArgs struct{}

// Kind implements jobs.Args.
func (RateLimitPurgeArgs) Kind() string { return "ratelimit.purge" }

type rateLimitPurgeWorker struct {
	db    Querier
	clock clock.Clock
}

const (
	rateLimitPurgeBatch      = 1000
	rateLimitMaxPurgeBatches = 100_000
)

func (w rateLimitPurgeWorker) Work(ctx context.Context, _ RateLimitPurgeArgs) error {
	return PurgeRateLimits(ctx, w.db, w.clock)
}

// PurgeRateLimits deletes expired rate-limit windows in bounded batches.
func PurgeRateLimits(ctx context.Context, db Querier, clk clock.Clock) error {
	cutoff := clk.Now().Add(-24 * time.Hour)
	for range rateLimitMaxPurgeBatches {
		tag, err := db.Exec(ctx, `
			DELETE FROM rate_limits WHERE key IN (
				SELECT x.key FROM rate_limits x WHERE x.window_start < $1 LIMIT $2)`, cutoff, rateLimitPurgeBatch)
		if err != nil {
			return fmt.Errorf("purge rate limits: %w", err)
		}
		if tag.RowsAffected() < rateLimitPurgeBatch {
			return nil
		}
	}
	return nil
}

// RegisterRateLimitJobs registers the hourly purge of old counters.
func RegisterRateLimitJobs(jr *jobs.Registry, db Querier, clk clock.Clock) {
	jobs.Register[RateLimitPurgeArgs](jr, rateLimitPurgeWorker{db: db, clock: clk})
	jobs.RegisterPeriodic(jr, time.Hour, func() RateLimitPurgeArgs { return RateLimitPurgeArgs{} })
}
