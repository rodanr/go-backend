package command

import (
	"context"

	"example.com/go-backend/internal/features/notes/ports"
)

const eraseBatch = 500

// EraseOwnerHandler deletes every note of a deleted user in bounded batches.
type EraseOwnerHandler struct {
	deleter ports.OwnerNoteDeleter
}

// NewEraseOwnerHandler returns an EraseOwnerHandler.
func NewEraseOwnerHandler(deleter ports.OwnerNoteDeleter) *EraseOwnerHandler {
	return &EraseOwnerHandler{deleter: deleter}
}

// Handle implements cqrs.CommandHandler[ports.EraseOwnerNotesCommand].
func (h *EraseOwnerHandler) Handle(ctx context.Context, cmd ports.EraseOwnerNotesCommand) error {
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
