package service

import (
	"context"

	"example.com/go-backend/internal/notes/domain"

	"example.com/go-backend/internal/notes/events"
	"example.com/go-backend/internal/platform/ids"
)

// Archive archives the note on behalf of the actor.
func (s *Service) Archive(ctx context.Context, actor, id ids.ID) error {
	now := s.clock.Now()
	_, err := s.repo.Update(ctx, id, func(n *domain.Note) ([]events.Event, error) {
		if err := n.Archive(actor, now); err != nil {
			return nil, err
		}
		return []events.Event{events.NoteArchivedV1{NoteID: n.ID, OwnerID: n.OwnerID, At: now}}, nil
	})
	return err
}
