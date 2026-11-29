package ratelimit

import (
	"context"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/pg"
)

// Purge runs the housekeeping job body once.
func Purge(ctx context.Context, db pg.Querier, clk clock.Clock) error {
	return purgeWorker{db: db, clock: clk}.Work(ctx, PurgeArgs{})
}
