// Package postgres provides PostgreSQL infrastructure adapters: connection pool
// setup, migrations, constraint error classification, deadlock-retrying
// context-propagated transactions (tx.Manager), and Postgres implementations of
// platform ports (ratelimit.Limiter, webhook.Store, idempotency.Store, pool metrics).
package postgres

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Querier is the subset of pgx shared by *pgxpool.Pool and pgx.Tx.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// PoolOptions sizes a connection pool.
type PoolOptions struct {
	MaxConns        int32
	MaxConnLifetime time.Duration
	MaxConnIdleTime time.Duration
	Tracer          pgx.QueryTracer
}

// DefaultPoolOptions suit a small instance: see docs/data.md for the budget.
func DefaultPoolOptions() PoolOptions {
	return PoolOptions{MaxConns: 10, MaxConnLifetime: time.Hour, MaxConnIdleTime: 15 * time.Minute}
}

// Connect opens a pool and verifies connectivity.
func Connect(ctx context.Context, url string, opts PoolOptions) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = opts.MaxConns
	cfg.MaxConnLifetime = opts.MaxConnLifetime
	cfg.MaxConnIdleTime = opts.MaxConnIdleTime
	if opts.Tracer != nil {
		cfg.ConnConfig.Tracer = opts.Tracer
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// Beginner starts transactions. *pgxpool.Pool implements it.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

const (
	maxAttempts      = 3
	sqlstateDeadlock = "40P01"
	rollbackTimeout  = 5 * time.Second
)

// InTx runs fn inside a transaction (READ COMMITTED), retrying SQLSTATE 40P01
// deadlocks up to three times with jittered backoff.
func InTx(ctx context.Context, db Beginner, fn func(tx pgx.Tx) error) error {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = runTx(ctx, db, fn)
		if err == nil || !isDeadlock(err) || attempt == maxAttempts {
			return err
		}
		if waitErr := sleep(ctx, backoff(attempt)); waitErr != nil {
			return errors.Join(err, waitErr)
		}
	}
	return err
}

func runTx(ctx context.Context, db Beginner, fn func(tx pgx.Tx) error) (err error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		if rbErr := tx.Rollback(rbCtx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			err = errors.Join(err, fmt.Errorf("rollback: %w", rbErr))
		}
	}()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

func isDeadlock(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == sqlstateDeadlock
}

func backoff(attempt int) time.Duration {
	base := time.Duration(attempt) * 10 * time.Millisecond
	return base + rand.N(base) //nolint:gosec // jitter does not need a cryptographic source
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Runner runs a function in the caller's transaction when one was joined with
// WithTx, and otherwise in a new deadlock-retried transaction (InTx).
type Runner struct {
	begin Beginner
	tx    pgx.Tx
}

// NewRunner returns a Runner that starts its own transactions on b.
func NewRunner(b Beginner) Runner { return Runner{begin: b} }

// WithTx returns a Runner that runs inside tx.
func (r Runner) WithTx(tx pgx.Tx) Runner { return Runner{tx: tx} }

// InTx runs fn in the joined transaction, or in a new one.
func (r Runner) InTx(ctx context.Context, fn func(pgx.Tx) error) error {
	if r.tx != nil {
		return fn(r.tx)
	}
	if active, ok := TxFromContext(ctx); ok {
		return fn(active)
	}
	return InTx(ctx, r.begin, fn)
}
