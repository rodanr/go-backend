package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/notes"
	notesevents "example.com/go-backend/internal/notes/events"
	"example.com/go-backend/internal/platform/events"
)

// publish drains the aggregate's recorded events and writes them to the outbox
// inside tx. Every write path calls it, so an event cannot be forgotten.
func (s *Store) publish(ctx context.Context, tx pgx.Tx, n *notes.Note) error {
	domainEvents := n.PullEvents()
	if len(domainEvents) == 0 {
		return nil
	}
	envelopes := make([]events.Envelope, 0, len(domainEvents))
	for _, de := range domainEvents {
		env, err := toEnvelope(de)
		if err != nil {
			return err
		}
		envelopes = append(envelopes, env)
	}
	if err := s.events.Publish(ctx, tx, envelopes...); err != nil {
		return fmt.Errorf("publish note events: %w", err)
	}
	return nil
}

// toEnvelope maps a domain event to the public, versioned contract.
func toEnvelope(e notes.Event) (events.Envelope, error) {
	switch ev := e.(type) {
	case notes.NoteCreated:
		return events.New(notesevents.TypeNoteCreated, 1, ev.NoteID, ev.At,
			notesevents.NoteCreatedV1{NoteID: ev.NoteID, OwnerID: ev.OwnerID, Title: ev.Title, At: ev.At})
	case notes.NoteArchived:
		return events.New(notesevents.TypeNoteArchived, 1, ev.NoteID, ev.At,
			notesevents.NoteArchivedV1{NoteID: ev.NoteID, OwnerID: ev.OwnerID, At: ev.At})
	default:
		return events.Envelope{}, fmt.Errorf("unmapped notes event %T: add it to toEnvelope", e)
	}
}
