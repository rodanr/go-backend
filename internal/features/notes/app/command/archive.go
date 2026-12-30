package command

import (
	"context"

	"example.com/go-backend/internal/features/notes/ports"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/tx"
)

// ArchiveHandler archives a note and publishes NoteArchived in one transaction.
type ArchiveHandler struct {
	writer ports.NoteWriter
	txMgr  tx.Manager
	events events.Publisher
	clock  clock.Clock
}

// NewArchiveHandler returns an ArchiveHandler.
func NewArchiveHandler(writer ports.NoteWriter, txMgr tx.Manager, pub events.Publisher, clk clock.Clock) *ArchiveHandler {
	return &ArchiveHandler{writer: writer, txMgr: txMgr, events: pub, clock: clk}
}

// Handle implements cqrs.CommandHandler[ports.ArchiveNoteCommand].
func (h *ArchiveHandler) Handle(ctx context.Context, cmd ports.ArchiveNoteCommand) error {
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
