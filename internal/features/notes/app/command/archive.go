package command

import (
	"context"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/tx"
)

// ArchiveNote archives a note.
type ArchiveNote struct {
	ActorID ids.ID
	NoteID  ids.ID
}

// ArchiveNoteHandler is the decorated handler contract for ArchiveNote.
type ArchiveNoteHandler = cqrs.CommandHandler[ArchiveNote]

// ArchiveHandler archives a note and publishes NoteArchived in one transaction.
type ArchiveHandler struct {
	writer NoteUpdater
	txMgr  tx.Manager
	events events.Publisher
	clock  clock.Clock
}

// NewArchiveHandler returns an ArchiveHandler.
func NewArchiveHandler(writer NoteUpdater, txMgr tx.Manager, pub events.Publisher, clk clock.Clock) *ArchiveHandler {
	return &ArchiveHandler{writer: writer, txMgr: txMgr, events: pub, clock: clk}
}

// Handle implements ArchiveNoteHandler.
func (h *ArchiveHandler) Handle(ctx context.Context, cmd ArchiveNote) error {
	now := h.clock.Now()
	return h.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		n, err := h.writer.GetForUpdate(txCtx, cmd.NoteID)
		if err != nil {
			return err
		}
		if err := n.Archive(cmd.ActorID, now); err != nil {
			return err
		}
		if _, err := h.writer.Save(txCtx, n); err != nil {
			return err
		}
		return publishDomainEvents(txCtx, h.events, n.PullEvents())
	})
}
