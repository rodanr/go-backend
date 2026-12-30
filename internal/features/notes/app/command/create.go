package command

import (
	"context"

	"example.com/go-backend/internal/features/notes/domain"
	"example.com/go-backend/internal/features/notes/ports"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/tx"
)

// CreateHandler creates a new note and publishes NoteCreated in one transaction.
type CreateHandler struct {
	writer ports.NoteWriter
	txMgr  tx.Manager
	events events.Publisher
	clock  clock.Clock
}

// NewCreateHandler returns a CreateHandler.
func NewCreateHandler(writer ports.NoteWriter, txMgr tx.Manager, pub events.Publisher, clk clock.Clock) *CreateHandler {
	return &CreateHandler{writer: writer, txMgr: txMgr, events: pub, clock: clk}
}

// Handle implements cqrs.CommandResultHandler[ports.CreateNoteCommand, ports.NoteView].
func (h *CreateHandler) Handle(ctx context.Context, cmd ports.CreateNoteCommand) (ports.NoteView, error) {
	now := h.clock.Now()
	id := ids.New()
	var view ports.NoteView
	err := h.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		n, err := domain.NewNote(id, cmd.OwnerID, cmd.Title, cmd.Body, now)
		if err != nil {
			return err
		}
		if err := h.writer.Create(txCtx, n); err != nil {
			return err
		}
		if err := publishDomainEvents(txCtx, h.events, n.PullEvents()); err != nil {
			return err
		}
		view = viewOf(n)
		return nil
	})
	if err != nil {
		return ports.NoteView{}, err
	}
	return view, nil
}
