package app

import (
	"context"

	"example.com/go-backend/internal/notes"
	"example.com/go-backend/internal/platform/ids"
)

// GetQuery fetches one of the caller's notes.
type GetQuery struct {
	ID      ids.ID
	OwnerID ids.ID
}

// Get returns the note, or not found if it is missing or owned by someone else.
func (s *Service) Get(ctx context.Context, q GetQuery) (notes.View, error) {
	return s.store.Get(ctx, q.ID, q.OwnerID)
}
