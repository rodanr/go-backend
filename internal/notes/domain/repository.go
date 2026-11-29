package domain

import (
	"context"

	"example.com/go-backend/internal/notes/events"
	"example.com/go-backend/internal/platform/ids"
)

// Repository is what the use cases need from storage. This package owns the
// interface (the consumer defines what it needs); notes/postgres implements it
// over Postgres and the use cases consume it. Tests use the real
// implementation, never a hand-written fake.
type Repository interface {
	// Create stores a new note and publishes evs in the same transaction.
	Create(ctx context.Context, n *Note, evs ...events.Event) error
	// Get returns a note owned by owner; someone else's note is "not found".
	Get(ctx context.Context, id, owner ids.ID) (*Note, error)
	// List returns up to p.Limit notes, newest first.
	List(ctx context.Context, p ListParams) ([]*Note, error)
	// Update loads the note under a row lock, runs fn, saves the result and
	// publishes the events fn returns, all in one transaction. fn must be pure
	// (no I/O, no clock): it can run again after a deadlock retry.
	Update(ctx context.Context, id ids.ID, fn func(*Note) ([]events.Event, error)) (*Note, error)
	// DeleteByOwner deletes up to limit notes of owner and returns how many it
	// deleted. It exists for erasing a user's data (a bulk operation, not a rule on
	// a note), and is called until it returns 0.
	DeleteByOwner(ctx context.Context, owner ids.ID, limit int) (int, error)
}

// ListParams selects a page of an owner's notes, newest first.
type ListParams struct {
	Owner           ids.ID
	IncludeArchived bool
	After           *ids.ID // keyset cursor: only notes older than this id
	Limit           int     // rows to return (callers ask for one extra to detect more)
}
