package app

import (
	"context"

	"example.com/go-backend/internal/notes"
	"example.com/go-backend/internal/platform/ids"
)

// CreateCmd creates a note for its owner.
type CreateCmd struct {
	OwnerID ids.ID
	Title   string
	Body    string
}

// Create validates and stores a new note.
func (s *Service) Create(ctx context.Context, cmd CreateCmd) (notes.View, error) {
	n, err := notes.Create(ids.New(), cmd.OwnerID, cmd.Title, cmd.Body, s.clock.Now())
	if err != nil {
		return notes.View{}, err
	}
	if err := s.store.Create(ctx, n); err != nil {
		return notes.View{}, err
	}
	return n.View(), nil
}
