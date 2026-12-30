// Package tx defines the technology-agnostic Unit of Work (transaction manager)
// port used by application use cases. Concrete database adapters live under
// internal/infra/ (for example internal/infra/postgres) and propagate the active
// transaction through context.Context.
package tx

import (
	"context"
	"errors"
)

// ErrNoActiveTransaction is returned by transactional ports (such as a
// transactional outbox or mail queue) when called outside WithinTx.
var ErrNoActiveTransaction = errors.New("tx: no active transaction in context")

// Manager executes a function inside a single atomic transaction.
//
// Outermost calls begin, commit/roll back, and may retry transient conflicts
// (such as database deadlocks). Nested calls join the active transaction in ctx
// without committing or retrying independently.
type Manager interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Noop is a Manager for unit tests that runs fn directly without a database.
type Noop struct{}

// WithinTx implements Manager.
func (Noop) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return fn(ctx)
}
