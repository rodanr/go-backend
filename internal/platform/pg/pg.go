// Package pg owns the PostgreSQL connection pool and the transaction helpers
// every Store builds on.
//
// Transaction model: a Store holds a Querier, which is either the pool or an
// open pgx.Tx. Single-aggregate writes use Store.Update, which begins a
// transaction itself via InTx. Writes that span aggregates call InTx once and
// hand the same pgx.Tx to each Store (WithTx). There are no savepoints: a failed
// statement aborts the transaction, so errors are returned, never swallowed.
package pg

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

// Querier is the subset of pgx shared by *pgxpool.Pool and pgx.Tx. sqlc-generated
// code accepts it, so the same Store code runs inside or outside a transaction.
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
}

// DefaultPoolOptions suit a small instance: see docs/data.md for the budget.
func DefaultPoolOptions() PoolOptions {
	return PoolOptions{MaxConns: 10, MaxConnLifetime: time.Hour, MaxConnIdleTime: 15 * time.Minute}
}

// Connect opens a pool and verifies connectivity. Statement and lock timeouts
// are set on the database role (ALTER ROLE ... SET ...), not here, because
// connection poolers drop startup parameters.
func Connect(ctx context.Context, url string, opts PoolOptions) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = opts.MaxConns
	cfg.MaxConnLifetime = opts.MaxConnLifetime
	cfg.MaxConnIdleTime = opts.MaxConnIdleTime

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
	maxAttempts = 3
	// SQLSTATE 40P01: the database chose this transaction as a deadlock victim.
	// Retrying is safe because nothing from the failed attempt was committed.
	// 40001 (serialization failure) cannot occur under READ COMMITTED.
	sqlstateDeadlock = "40P01"
)

// InTx runs fn inside a transaction (READ COMMITTED), committing if fn returns
// nil and rolling back otherwise. A deadlock victim is retried up to three
// times with jittered backoff, so fn must be safe to run more than once: it must
// not perform I/O or other side effects outside the transaction.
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
		// A rollback after a successful commit is a no-op; after a failure it
		// releases the connection. The rollback must outlive a cancelled ctx.
		if rbErr := tx.Rollback(context.WithoutCancel(ctx)); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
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
// WithTx, and otherwise in a new deadlock-retried transaction (InTx). Every
// repository needs exactly this choice, so it lives here once instead of being
// copied into each feature.
type Runner struct {
	begin Beginner
	tx    pgx.Tx
}

// NewRunner returns a Runner that starts its own transactions on b.
func NewRunner(b Beginner) Runner { return Runner{begin: b} }

// WithTx returns a Runner that runs inside tx. The caller owns commit and
// rollback of tx.
func (r Runner) WithTx(tx pgx.Tx) Runner { return Runner{tx: tx} }

// InTx runs fn in the joined transaction, or in a new one (see InTx for the
// retry rules: fn must be safe to run again).
func (r Runner) InTx(ctx context.Context, fn func(pgx.Tx) error) error {
	if r.tx != nil {
		return fn(r.tx)
	}
	return InTx(ctx, r.begin, fn)
}
