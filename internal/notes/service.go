// Package notes is the reference feature: personal notes owned by one user.
//
// Everything about a feature lives under its own folder, in three layers:
//
//	notes/            entity (note.go) and use cases (service.go, create.go, ...)
//	notes/repository  the Repository over Postgres (SQL, locking, row mapping)
//	notes/handler     HTTP handlers (JSON <-> use case, nothing else)
//	notes/events      the public event contract (other features may import it)
//
// Where do I write what?
//
//	a business rule                 -> note.go (a method on the entity)
//	a use case / sequence of steps  -> its own file here (create.go, ...)
//	SQL, saving, locking            -> repository/ and notes.sql
//	JSON/HTTP mapping               -> handler/
//	an API change                   -> api/*.yaml, then `make gen`
//
// The request flows handler -> service -> entity rules -> repository -> database.
// This file is the "service" layer: it orchestrates (load, call the entity, save,
// say which events happened) and decides nothing about business meaning; that
// belongs to the entity. It never imports net/http, SQL or generated code.
package notes

import (
	"context"

	"example.com/go-backend/internal/notes/events"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/ids"
)

// Repository is what the service needs from storage. The service owns this
// interface (the consumer defines it); notes/repository implements it over
// Postgres. Tests use the real implementation, never a hand-written fake.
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
}

// ListParams selects a page of an owner's notes, newest first.
type ListParams struct {
	Owner           ids.ID
	IncludeArchived bool
	After           *ids.ID // keyset cursor: only notes older than this id
	Limit           int     // rows to return (callers ask for one extra to detect more)
}

// Service holds the notes use cases.
type Service struct {
	repo  Repository
	clock clock.Clock
}

// NewService returns a Service.
func NewService(repo Repository, clk clock.Clock) *Service {
	return &Service{repo: repo, clock: clk}
}
