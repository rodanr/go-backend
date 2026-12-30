// Package ratelimit implements platform/ratelimit.Limiter over PostgreSQL's
// unlogged rate_limits table with hourly retention purging.
package ratelimit

import (
	"context"
	"fmt"
	"time"

	"example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/jobs"
	platrl "example.com/go-backend/internal/platform/ratelimit"
)

const (
	purgeBatch      = 1000
	maxPurgeBatches = 100_000
)

// Limiter implements platform/ratelimit.Limiter backed by the rate_limits table.
type Limiter struct {
	db    postgres.Querier
	clock clock.Clock
}

var _ platrl.Limiter = (*Limiter)(nil)

// New returns a Postgres-backed ratelimit.Limiter.
func New(db postgres.Querier, clk clock.Clock) *Limiter {
	return &Limiter{db: db, clock: clk}
}

// Allow implements platform/ratelimit.Limiter with one atomic upsert.
func (p *Limiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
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

// PurgeArgs is the periodic job that deletes old rate-limit counters.
type PurgeArgs struct{}

// Kind implements jobs.Args.
func (PurgeArgs) Kind() string { return "ratelimit.purge" }

type purgeWorker struct {
	db    postgres.Querier
	clock clock.Clock
}

func (w purgeWorker) Work(ctx context.Context, _ PurgeArgs) error {
	return Purge(ctx, w.db, w.clock)
}

// Purge deletes expired rate-limit windows in bounded batches.
func Purge(ctx context.Context, db postgres.Querier, clk clock.Clock) error {
	cutoff := clk.Now().Add(-24 * time.Hour)
	for range maxPurgeBatches {
		tag, err := db.Exec(ctx, `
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

// RegisterJobs registers the hourly purge of old counters.
func RegisterJobs(jr *jobs.Registry, db postgres.Querier, clk clock.Clock) {
	jobs.Register[PurgeArgs](jr, purgeWorker{db: db, clock: clk})
	jobs.RegisterPeriodic(jr, time.Hour, func() PurgeArgs { return PurgeArgs{} })
}
