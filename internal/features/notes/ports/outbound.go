package ports

import (
	"context"

	"example.com/go-backend/internal/features/notes/domain"
	"example.com/go-backend/internal/platform/ids"
)

// NoteWriter is the narrow outbound persistence port for write commands.
type NoteWriter interface {
	Create(ctx context.Context, n *domain.Note) error
	// GetForUpdate loads and locks the note row inside the active transaction.
	GetForUpdate(ctx context.Context, id ids.ID) (*domain.Note, error)
	// Save persists changes and returns the updated aggregate (with bumped version).
	Save(ctx context.Context, n *domain.Note) (*domain.Note, error)
}

// ListParams selects a page of an owner's notes, newest first.
type ListParams struct {
	OwnerID         ids.ID
	IncludeArchived bool
	After           *ids.ID
	Limit           int
}

// NoteReader is the narrow outbound persistence port for read queries,
// projecting directly to NoteView DTOs without hydrating write aggregates.
type NoteReader interface {
	Get(ctx context.Context, id, ownerID ids.ID) (NoteView, error)
	List(ctx context.Context, p ListParams) ([]NoteView, error)
}

// OwnerNoteDeleter deletes a user's notes in bounded batches.
type OwnerNoteDeleter interface {
	DeleteByOwner(ctx context.Context, ownerID ids.ID, limit int) (int, error)
}
