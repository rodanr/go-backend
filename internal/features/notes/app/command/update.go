package command

import (
	"context"

	"example.com/go-backend/internal/features/notes/ports"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/tx"
)

// UpdateHandler replaces a note's title and body under optimistic concurrency.
type UpdateHandler struct {
	writer ports.NoteWriter
	txMgr  tx.Manager
	events events.Publisher
	clock  clock.Clock
}

// NewUpdateHandler returns an UpdateHandler.
func NewUpdateHandler(writer ports.NoteWriter, txMgr tx.Manager, pub events.Publisher, clk clock.Clock) *UpdateHandler {
	return &UpdateHandler{writer: writer, txMgr: txMgr, events: pub, clock: clk}
}

// Handle implements cqrs.CommandResultHandler[ports.UpdateNoteCommand, ports.NoteView].
func (h *UpdateHandler) Handle(ctx context.Context, cmd ports.UpdateNoteCommand) (ports.NoteView, error) {
	now := h.clock.Now()
	var view ports.NoteView
	err := h.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		n, err := h.writer.GetForUpdate(txCtx, cmd.NoteID)
		if err != nil {
			return err
		}
		if err := n.Edit(cmd.ActorID, cmd.Title, cmd.Body, now, cmd.IfVersion); err != nil {
			return err
		}
		saved, err := h.writer.Save(txCtx, n)
		if err != nil {
			return err
		}
		if err := publishDomainEvents(txCtx, h.events, n.PullEvents()); err != nil {
			return err
		}
		view = viewOf(saved)
		return nil
	})
	if err != nil {
		return ports.NoteView{}, err
	}
	return view, nil
}
