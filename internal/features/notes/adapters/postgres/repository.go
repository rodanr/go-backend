// Package postgres is the outbound PostgreSQL adapter of the notes feature. It
// implements ports.NoteWriter, ports.NoteReader and ports.OwnerNoteDeleter
// using sqlc-generated queries, joining any active transaction in ctx via
// infra/postgres.QuerierFromContext. It never imports app/.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/features/notes/domain"
	"example.com/go-backend/internal/features/notes/ports"
	notesdb "example.com/go-backend/internal/gen/db/notes"
	pg "example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/tx"
)

// Repository implements the notes persistence ports over PostgreSQL.
type Repository struct {
	db pg.Querier
}

var (
	_ ports.NoteWriter       = (*Repository)(nil)
	_ ports.NoteReader       = (*Repository)(nil)
	_ ports.OwnerNoteDeleter = (*Repository)(nil)
)

// New returns a Repository backed by db (typically *pgxpool.Pool).
func New(db pg.Querier) *Repository { return &Repository{db: db} }

func (r *Repository) queries(ctx context.Context) *notesdb.Queries {
	return notesdb.New(pg.QuerierFromContext(ctx, r.db))
}

// Create inserts a new note row.
func (r *Repository) Create(ctx context.Context, n *domain.Note) error {
	if err := r.queries(ctx).CreateNote(ctx, createParams(n)); err != nil {
		return fmt.Errorf("insert note: %w", err)
	}
	return nil
}

// GetForUpdate loads and locks the note row for update inside the active transaction.
// It fails closed with tx.ErrNoActiveTransaction if called outside tx.Manager.WithinTx.
func (r *Repository) GetForUpdate(ctx context.Context, id ids.ID) (*domain.Note, error) {
	if _, ok := pg.TxFromContext(ctx); !ok {
		return nil, tx.ErrNoActiveTransaction
	}
	row, err := r.queries(ctx).GetNoteForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock note %s: %w", id, err)
	}
	return noteFromRow(row), nil
}

// Save updates the note row using an optimistic version check and returns the
// refreshed aggregate with bumped version.
func (r *Repository) Save(ctx context.Context, n *domain.Note) (*domain.Note, error) {
	saved, err := r.queries(ctx).UpdateNote(ctx, updateParams(n))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrVersionMismatch
	}
	if err != nil {
		return nil, fmt.Errorf("update note %s: %w", n.ID(), err)
	}
	return noteFromRow(saved), nil
}

// Get returns a NoteView owned by ownerID, or errs.ErrNotFound.
func (r *Repository) Get(ctx context.Context, id, ownerID ids.ID) (ports.NoteView, error) {
	row, err := r.queries(ctx).GetNote(ctx, id, ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.NoteView{}, errs.ErrNotFound
	}
	if err != nil {
		return ports.NoteView{}, fmt.Errorf("get note %s: %w", id, err)
	}
	return viewFromRow(row), nil
}

// List returns up to p.Limit NoteViews owned by p.OwnerID, newest first.
func (r *Repository) List(ctx context.Context, p ports.ListParams) ([]ports.NoteView, error) {
	q := r.queries(ctx)
	limit := int32(p.Limit) //nolint:gosec // Limit is clamped by page.Limit
	var rows []notesdb.Note
	var err error
	if p.IncludeArchived {
		rows, err = q.ListAllNotes(ctx, notesdb.ListAllNotesParams{OwnerID: p.OwnerID, After: p.After, RowLimit: limit})
	} else {
		rows, err = q.ListActiveNotes(ctx, notesdb.ListActiveNotesParams{OwnerID: p.OwnerID, After: p.After, RowLimit: limit})
	}
	if err != nil {
		return nil, fmt.Errorf("list notes: %w", err)
	}
	out := make([]ports.NoteView, len(rows))
	for i, row := range rows {
		out[i] = viewFromRow(row)
	}
	return out, nil
}

// DeleteByOwner deletes up to limit notes owned by ownerID.
func (r *Repository) DeleteByOwner(ctx context.Context, ownerID ids.ID, limit int) (int, error) {
	n, err := r.queries(ctx).DeleteNotesOfOwner(ctx, ownerID, int32(limit)) //nolint:gosec // limit is a small constant
	if err != nil {
		return 0, fmt.Errorf("delete notes of owner: %w", err)
	}
	return int(n), nil
}
