// Package query holds the read-only use cases of the notes feature. Queries
// read directly through narrow outbound read ports into NoteView DTOs and never
// import app/command or mutate state.
package query

import (
	"context"

	"example.com/go-backend/internal/features/notes/ports"
)

// GetHandler returns a single note owned by the caller.
type GetHandler struct {
	reader ports.NoteReader
}

// NewGetHandler returns a GetHandler.
func NewGetHandler(reader ports.NoteReader) *GetHandler { return &GetHandler{reader: reader} }

// Handle implements cqrs.QueryHandler[ports.GetNoteQuery, ports.NoteView].
func (h *GetHandler) Handle(ctx context.Context, q ports.GetNoteQuery) (ports.NoteView, error) {
	return h.reader.Get(ctx, q.NoteID, q.OwnerID)
}
