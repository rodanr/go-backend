// Package query holds the read-only use cases of the notes feature. Each file
// colocates its query struct, read DTO, narrow read-model interface, and
// handler implementation without importing app/command or mutating state.
package query

import (
	"context"
	"time"

	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/ids"
)

// NoteView is the read-model projection DTO of a note.
type NoteView struct {
	ID         ids.ID
	OwnerID    ids.ID
	Title      string
	Body       string
	Archived   bool
	ArchivedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Version    int
}

// GetNote fetches a single note owned by OwnerID.
type GetNote struct {
	OwnerID ids.ID
	NoteID  ids.ID
}

// GetNoteHandler is the decorated handler contract for GetNote.
type GetNoteHandler = cqrs.QueryHandler[GetNote, NoteView]

// NoteGetter reads a single NoteView projection.
type NoteGetter interface {
	Get(ctx context.Context, id, ownerID ids.ID) (NoteView, error)
}

// GetHandler returns a single note owned by the caller.
type GetHandler struct {
	reader NoteGetter
}

// NewGetHandler returns a GetHandler.
func NewGetHandler(reader NoteGetter) *GetHandler { return &GetHandler{reader: reader} }

// Handle implements GetNoteHandler.
func (h *GetHandler) Handle(ctx context.Context, q GetNote) (NoteView, error) {
	return h.reader.Get(ctx, q.NoteID, q.OwnerID)
}
