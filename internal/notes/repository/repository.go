// Package repository is the storage layer of the notes feature: it implements
// domain.Repository over Postgres using the sqlc-generated queries. It is the only
// package that imports internal/gen/db/notes, and it maps rows to the entity in
// mapping.go. It contains SQL, locking and mapping; no business rules.
package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	notesdb "example.com/go-backend/internal/gen/db/notes"
	"example.com/go-backend/internal/notes/domain"
	notesevents "example.com/go-backend/internal/notes/events"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/pg"
)

// DB is what a Repository needs from the pool: queries and the ability to begin
// a transaction. *pgxpool.Pool satisfies it.
type DB interface {
	pg.Querier
	pg.Beginner
}

// Repository reads and writes notes. All writes go through Create and Update so
// row locking, saving and event publishing cannot be forgotten.
type Repository struct {
	q      pg.Querier
	begin  pg.Beginner // nil when joined to a caller's transaction
	tx     pgx.Tx      // set when joined to a caller's transaction
	events events.Publisher
}

var _ domain.Repository = (*Repository)(nil)

// New returns a Repository over the pool.
func New(db DB, publisher events.Publisher) *Repository {
	return &Repository{q: db, begin: db, events: publisher}
}

// WithTx returns a Repository that joins tx instead of starting its own
// transactions, for writes that span several features. The caller owns commit
// and rollback.
func (r *Repository) WithTx(tx pgx.Tx) *Repository {
	return &Repository{q: tx, tx: tx, events: r.events}
}

// inTx runs fn in the caller's transaction, or starts one (retrying deadlocks).
func (r *Repository) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	if r.tx != nil {
		return fn(r.tx)
	}
	return pg.InTx(ctx, r.begin, fn)
}

// Create inserts a new note and publishes evs in the same transaction.
func (r *Repository) Create(ctx context.Context, n *domain.Note, evs ...notesevents.Event) error {
	return r.inTx(ctx, func(tx pgx.Tx) error {
		if err := notesdb.New(tx).CreateNote(ctx, createParams(n)); err != nil {
			return fmt.Errorf("insert note: %w", err)
		}
		return r.publish(ctx, tx, evs)
	})
}

// Update loads the note under a row lock, runs fn, saves the result and
// publishes the events fn returned, all in one transaction.
//
// fn must be pure: no I/O, no clock, no goroutines. It can run again after a
// deadlock retry, and anything it did outside the transaction would repeat.
// Whether the caller may act on the note is the entity's decision (it answers
// "not found" to non-owners); this method only guarantees atomicity.
func (r *Repository) Update(ctx context.Context, id ids.ID, fn func(*domain.Note) ([]notesevents.Event, error)) (*domain.Note, error) {
	var out *domain.Note
	err := r.inTx(ctx, func(tx pgx.Tx) error {
		q := notesdb.New(tx)

		row, err := q.GetNoteForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errs.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock note %s: %w", id, err)
		}

		n := noteFromRow(row)
		evs, err := fn(n)
		if err != nil {
			return err
		}

		saved, err := q.UpdateNote(ctx, updateParams(n))
		if err != nil {
			return fmt.Errorf("update note %s: %w", id, err)
		}
		if err := r.publish(ctx, tx, evs); err != nil {
			return err
		}
		out = noteFromRow(saved)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Get returns a note owned by owner. A note owned by someone else is reported
// as not found.
func (r *Repository) Get(ctx context.Context, id, owner ids.ID) (*domain.Note, error) {
	row, err := notesdb.New(r.q).GetNote(ctx, id, owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get note %s: %w", id, err)
	}
	return noteFromRow(row), nil
}

// List returns up to p.Limit notes, newest first.
func (r *Repository) List(ctx context.Context, p domain.ListParams) ([]*domain.Note, error) {
	rows, err := notesdb.New(r.q).ListNotes(ctx, notesdb.ListNotesParams{
		OwnerID: p.Owner, IncludeArchived: p.IncludeArchived, After: p.After, RowLimit: int32(p.Limit), //nolint:gosec // Limit is clamped by page.Limit
	})
	if err != nil {
		return nil, fmt.Errorf("list notes: %w", err)
	}
	out := make([]*domain.Note, len(rows))
	for i, row := range rows {
		out[i] = noteFromRow(row)
	}
	return out, nil
}
