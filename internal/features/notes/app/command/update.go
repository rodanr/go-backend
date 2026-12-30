package command

import (
	"context"

	"example.com/go-backend/internal/features/notes/domain"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/tx"
)

// UpdateNote replaces a note's title and body under optimistic concurrency.
type UpdateNote struct {
	ActorID   ids.ID
	NoteID    ids.ID
	Title     string
	Body      string
	IfVersion int
}

// UpdateNoteHandler is the decorated handler contract for UpdateNote.
type UpdateNoteHandler = cqrs.CommandResultHandler[UpdateNote, NoteView]

// NoteUpdater loads, locks and saves an existing note aggregate.
type NoteUpdater interface {
	GetForUpdate(ctx context.Context, id ids.ID) (*domain.Note, error)
	Save(ctx context.Context, n *domain.Note) (*domain.Note, error)
}

// UpdateHandler replaces a note's title and body under optimistic concurrency.
type UpdateHandler struct {
	writer NoteUpdater
	txMgr  tx.Manager
	events events.Publisher
	clock  clock.Clock
}

// NewUpdateHandler returns an UpdateHandler.
func NewUpdateHandler(writer NoteUpdater, txMgr tx.Manager, pub events.Publisher, clk clock.Clock) *UpdateHandler {
	return &UpdateHandler{writer: writer, txMgr: txMgr, events: pub, clock: clk}
}

// Handle implements UpdateNoteHandler.
func (h *UpdateHandler) Handle(ctx context.Context, cmd UpdateNote) (NoteView, error) {
	now := h.clock.Now()
	var view NoteView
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
		return NoteView{}, err
	}
	return view, nil
}
