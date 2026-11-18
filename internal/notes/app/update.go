package app

import (
	"context"

	"example.com/go-backend/internal/notes"
	"example.com/go-backend/internal/platform/ids"
)

// UpdateCmd replaces a note's title and body.
type UpdateCmd struct {
	ID        ids.ID
	ActorID   ids.ID
	Title     string
	Body      string
	IfVersion *int // from If-Match; nil means "do not check"
}

// Update edits the note. The aggregate decides whether the actor may.
func (s *Service) Update(ctx context.Context, cmd UpdateCmd) (notes.View, error) {
	// Read the clock outside the closure: the closure must be pure because it
	// can run again after a deadlock retry.
	now := s.clock.Now()
	return s.store.Update(ctx, cmd.ID, func(n *notes.Note) error {
		return n.Edit(cmd.ActorID, cmd.Title, cmd.Body, now, cmd.IfVersion)
	})
}
