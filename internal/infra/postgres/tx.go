package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/platform/tx"
)

type txCtxKey struct{}

// WithTxContext attaches t to ctx so repositories and transactional outbox
// adapters participating in the same unit of work can join it.
func WithTxContext(ctx context.Context, t pgx.Tx) context.Context {
	return context.WithValue(ctx, txCtxKey{}, t)
}

// TxFromContext returns the active pgx.Tx stored in ctx, if any.
func TxFromContext(ctx context.Context) (pgx.Tx, bool) {
	t, ok := ctx.Value(txCtxKey{}).(pgx.Tx)
	return t, ok && t != nil
}

// QuerierFromContext returns the active pgx.Tx in ctx when present, or fallback.
func QuerierFromContext(ctx context.Context, fallback Querier) Querier {
	if t, ok := TxFromContext(ctx); ok {
		return t
	}
	return fallback
}

// TxManager implements platform/tx.Manager over PostgreSQL.
//
// Outermost calls begin a transaction, propagate it through ctx, and retry
// SQLSTATE 40P01 deadlocks up to three times. Nested calls join the active
// transaction without committing or retrying independently.
type TxManager struct {
	db Beginner
}

var _ tx.Manager = (*TxManager)(nil)

// NewTxManager returns a TxManager backed by db (typically *pgxpool.Pool).
func NewTxManager(db Beginner) *TxManager { return &TxManager{db: db} }

// WithinTx implements tx.Manager.
func (m *TxManager) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if _, ok := TxFromContext(ctx); ok {
		return fn(ctx)
	}
	return InTx(ctx, m.db, func(t pgx.Tx) error {
		return fn(WithTxContext(ctx, t))
	})
}
