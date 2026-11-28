package service

import (
	"context"

	"example.com/go-backend/internal/notes/domain"

	"example.com/go-backend/internal/platform/ids"
)

// Get returns the note, or not found if it is missing or owned by someone else.
func (s *Service) Get(ctx context.Context, owner, id ids.ID) (*domain.Note, error) {
	return s.repo.Get(ctx, id, owner)
}
