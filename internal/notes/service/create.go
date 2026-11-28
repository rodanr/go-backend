package service

import (
	"context"

	"example.com/go-backend/internal/notes/domain"

	"example.com/go-backend/internal/notes/events"
	"example.com/go-backend/internal/platform/ids"
)

// CreateInput is the data for a new note.
type CreateInput struct {
	Title string
	Body  string
}

// Create validates and stores a new note owned by owner.
func (s *Service) Create(ctx context.Context, owner ids.ID, in CreateInput) (*domain.Note, error) {
	now := s.clock.Now()
	n, err := domain.NewNote(ids.New(), owner, in.Title, in.Body, now)
	if err != nil {
		return nil, err
	}
	created := events.NoteCreatedV1{NoteID: n.ID, OwnerID: owner, Title: n.Title, At: now}
	if err := s.repo.Create(ctx, n, created); err != nil {
		return nil, err
	}
	return n, nil
}
