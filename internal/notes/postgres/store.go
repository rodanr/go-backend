// Package postgres is the storage adapter of the notes module: a concrete Store
// over the sqlc-generated queries. It is the only package that imports
// internal/gen/db/notes, and maps rows to domain types in mapping.go.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	notesdb "example.com/go-backend/internal/gen/db/notes"
	"example.com/go-backend/internal/notes"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/pg"
)

// DB is what a Store needs from the pool: queries and the ability to begin a
// transaction. *pgxpool.Pool satisfies it.
type DB interface {
	pg.Querier
	pg.Beginner
}

// Store reads and writes notes. All writes go through Create and Update so row
// locking, saving and event publishing cannot be forgotten.
type Store struct {
	q      pg.Querier
	begin  pg.Beginner // nil when joined to a caller's transaction
	tx     pgx.Tx      // set when joined to a caller's transaction
	events events.Publisher
}

// NewStore returns a Store over the pool.
func NewStore(db DB, publisher events.Publisher) *Store {
	return &Store{q: db, begin: db, events: publisher}
}

// WithTx returns a Store that joins tx instead of starting its own
// transactions, for writes that span several aggregates. The caller owns commit
// and rollback.
func (s *Store) WithTx(tx pgx.Tx) *Store {
	return &Store{q: tx, tx: tx, events: s.events}
}

// inTx runs fn in the caller's transaction, or starts one (retrying deadlocks).
func (s *Store) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	if s.tx != nil {
		return fn(s.tx)
	}
	return pg.InTx(ctx, s.begin, fn)
}

// Create inserts a new note and publishes its recorded events in the same
// transaction.
func (s *Store) Create(ctx context.Context, n *notes.Note) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if err := notesdb.New(tx).CreateNote(ctx, createParams(n.State())); err != nil {
			return fmt.Errorf("insert note: %w", err)
		}
		return s.publish(ctx, tx, n)
	})
}

// Update loads the note under a row lock, runs fn on the aggregate, saves the
// result and publishes the events fn caused, all in one transaction.
//
// fn must be pure: no I/O, no clock, no goroutines. It can run again after a
// deadlock retry, and anything it did outside the transaction would repeat.
// Whether the caller may act on the note is the aggregate's decision (it
// answers "not found" to non-owners); this method only guarantees atomicity.
func (s *Store) Update(ctx context.Context, id ids.ID, fn func(*notes.Note) error) (notes.View, error) {
	var out notes.View
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		q := notesdb.New(tx)

		row, err := q.GetNoteForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errs.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock note %s: %w", id, err)
		}

		n := notes.Rehydrate(stateFromRow(row))
		if err := fn(n); err != nil {
			return err
		}

		saved, err := q.UpdateNote(ctx, updateParams(n.State()))
		if err != nil {
			return fmt.Errorf("update note %s: %w", id, err)
		}
		if err := s.publish(ctx, tx, n); err != nil {
			return err
		}
		out = notes.ViewOf(stateFromRow(saved))
		return nil
	})
	if err != nil {
		return notes.View{}, err
	}
	return out, nil
}

// Get returns a note owned by owner. A note owned by someone else is reported
// as not found.
func (s *Store) Get(ctx context.Context, id, owner ids.ID) (notes.View, error) {
	row, err := notesdb.New(s.q).GetNote(ctx, id, owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return notes.View{}, errs.ErrNotFound
	}
	if err != nil {
		return notes.View{}, fmt.Errorf("get note %s: %w", id, err)
	}
	return notes.ViewOf(stateFromRow(row)), nil
}

// ListParams selects a page of an owner's notes, newest first.
type ListParams struct {
	Owner           ids.ID
	IncludeArchived bool
	After           *ids.ID // keyset cursor: only notes older than this id
	Limit           int     // rows to return (callers ask for one extra to detect more)
}

// List returns up to Limit notes.
func (s *Store) List(ctx context.Context, p ListParams) ([]notes.View, error) {
	rows, err := notesdb.New(s.q).ListNotes(ctx, notesdb.ListNotesParams{
		OwnerID: p.Owner, IncludeArchived: p.IncludeArchived, After: p.After, RowLimit: int32(p.Limit), //nolint:gosec // Limit is clamped by page.Limit
	})
	if err != nil {
		return nil, fmt.Errorf("list notes: %w", err)
	}
	out := make([]notes.View, len(rows))
	for i, r := range rows {
		out[i] = notes.ViewOf(stateFromRow(r))
	}
	return out, nil
}
