package repository

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	notesevents "example.com/go-backend/internal/notes/events"
	"example.com/go-backend/internal/platform/events"
)

// publish writes the events to the outbox inside tx. Every write path calls it,
// so an event cannot be forgotten.
func (r *Repository) publish(ctx context.Context, tx pgx.Tx, evs []notesevents.Event) error {
	if len(evs) == 0 {
		return nil
	}
	envelopes := make([]events.Envelope, 0, len(evs))
	for _, e := range evs {
		env, err := toEnvelope(e)
		if err != nil {
			return err
		}
		envelopes = append(envelopes, env)
	}
	if err := r.events.Publish(ctx, tx, envelopes...); err != nil {
		return fmt.Errorf("publish note events: %w", err)
	}
	return nil
}

// toEnvelope wraps a public event in the versioned envelope. An unmapped event
// fails the write, so adding an event type without mapping it cannot go unnoticed.
func toEnvelope(e notesevents.Event) (events.Envelope, error) {
	switch ev := e.(type) {
	case notesevents.NoteCreatedV1:
		return events.New(notesevents.TypeNoteCreated, 1, ev.NoteID, ev.At, ev)
	case notesevents.NoteArchivedV1:
		return events.New(notesevents.TypeNoteArchived, 1, ev.NoteID, ev.At, ev)
	default:
		return events.Envelope{}, fmt.Errorf("unmapped notes event %T: add it to toEnvelope", e)
	}
}
