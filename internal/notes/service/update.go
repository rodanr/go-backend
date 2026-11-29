package service

import (
	"context"

	"example.com/go-backend/internal/notes/domain"

	"example.com/go-backend/internal/notes/events"
	"example.com/go-backend/internal/platform/ids"
)

// UpdateInput replaces a note's title and body.
type UpdateInput struct {
	Title     string
	Body      string
	IfVersion int // from If-Match: the version the caller last saw (required)
}

// Update edits the note. The entity decides whether the actor may.
func (s *Service) Update(ctx context.Context, actor, id ids.ID, in UpdateInput) (*domain.Note, error) {
	// Read the clock outside the closure: the closure must be pure because it
	// can run again after a deadlock retry.
	now := s.clock.Now()
	return s.repo.Update(ctx, id, func(n *domain.Note) ([]events.Event, error) {
		return nil, n.Edit(actor, in.Title, in.Body, now, in.IfVersion)
	})
}
