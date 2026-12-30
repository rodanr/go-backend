package command

import (
	"context"

	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/ids"
)

const eraseBatch = 500

// EraseOwnerNotes deletes all notes owned by OwnerID.
type EraseOwnerNotes struct {
	OwnerID ids.ID
}

// EraseOwnerNotesHandler is the decorated handler contract for EraseOwnerNotes.
type EraseOwnerNotesHandler = cqrs.CommandHandler[EraseOwnerNotes]

// OwnerNoteDeleter deletes a user's notes in bounded batches.
type OwnerNoteDeleter interface {
	DeleteByOwner(ctx context.Context, ownerID ids.ID, limit int) (int, error)
}

// EraseOwnerHandler deletes every note of a deleted user in bounded batches.
type EraseOwnerHandler struct {
	deleter OwnerNoteDeleter
}

// NewEraseOwnerHandler returns an EraseOwnerHandler.
func NewEraseOwnerHandler(deleter OwnerNoteDeleter) *EraseOwnerHandler {
	return &EraseOwnerHandler{deleter: deleter}
}

// Handle implements EraseOwnerNotesHandler.
func (h *EraseOwnerHandler) Handle(ctx context.Context, cmd EraseOwnerNotes) error {
	for {
		n, err := h.deleter.DeleteByOwner(ctx, cmd.OwnerID, eraseBatch)
		if err != nil {
			return err
		}
		if n < eraseBatch {
			return nil
		}
	}
}
