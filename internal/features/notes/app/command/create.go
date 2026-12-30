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

// CreateNote creates a new note owned by OwnerID.
type CreateNote struct {
	OwnerID ids.ID
	Title   string
	Body    string
}

// CreateNoteHandler is the decorated handler contract for CreateNote.
type CreateNoteHandler = cqrs.CommandResultHandler[CreateNote, NoteView]

// NoteCreator persists a newly created note aggregate.
type NoteCreator interface {
	Create(ctx context.Context, n *domain.Note) error
}

// CreateHandler creates a new note and publishes NoteCreated in one transaction.
type CreateHandler struct {
	writer NoteCreator
	txMgr  tx.Manager
	events events.Publisher
	clock  clock.Clock
}

// NewCreateHandler returns a CreateHandler.
func NewCreateHandler(writer NoteCreator, txMgr tx.Manager, pub events.Publisher, clk clock.Clock) *CreateHandler {
	return &CreateHandler{writer: writer, txMgr: txMgr, events: pub, clock: clk}
}

// Handle implements CreateNoteHandler.
func (h *CreateHandler) Handle(ctx context.Context, cmd CreateNote) (NoteView, error) {
	now := h.clock.Now()
	id := ids.New()
	var view NoteView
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
		return NoteView{}, err
	}
	return view, nil
}
