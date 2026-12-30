// Package command holds the write use cases of the notes feature. Each file
// colocates its command struct, handler contract, narrow consumer-side
// persistence interface, and handler implementation.
package command

import (
	"context"
	"fmt"
	"time"

	"example.com/go-backend/internal/features/notes/domain"
	notesevents "example.com/go-backend/internal/features/notes/events"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
)

// NoteView is the write-command result DTO returned by CreateNote and UpdateNote.
type NoteView struct {
	ID         ids.ID
	OwnerID    ids.ID
	Title      string
	Body       string
	Archived   bool
	ArchivedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Version    int
}

func publishDomainEvents(ctx context.Context, pub events.Publisher, evs []domain.Event) error {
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
	if err := pub.Publish(ctx, envelopes...); err != nil {
		return fmt.Errorf("publish note events: %w", err)
	}
	return nil
}

func toEnvelope(e domain.Event) (events.Envelope, error) {
	switch ev := e.(type) {
	case domain.NoteCreated:
		return events.New(notesevents.TypeNoteCreated, 1, ev.NoteID, ev.At, notesevents.NoteCreatedV1{
			NoteID: ev.NoteID, OwnerID: ev.OwnerID, At: ev.At,
		})
	case domain.NoteArchived:
		return events.New(notesevents.TypeNoteArchived, 1, ev.NoteID, ev.At, notesevents.NoteArchivedV1{
			NoteID: ev.NoteID, OwnerID: ev.OwnerID, At: ev.At,
		})
	default:
		return events.Envelope{}, fmt.Errorf("unmapped notes domain event %T", e)
	}
}

func viewOf(n *domain.Note) NoteView {
	return NoteView{
		ID:         n.ID(),
		OwnerID:    n.OwnerID(),
		Title:      n.Title(),
		Body:       n.Body(),
		Archived:   n.Archived(),
		ArchivedAt: n.ArchivedAt(),
		CreatedAt:  n.CreatedAt(),
		UpdatedAt:  n.UpdatedAt(),
		Version:    n.Version(),
	}
}
