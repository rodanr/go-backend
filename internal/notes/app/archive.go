package app

import (
	"context"

	"example.com/go-backend/internal/notes"
	"example.com/go-backend/internal/platform/ids"
)

// ArchiveCmd archives a note.
type ArchiveCmd struct {
	ID      ids.ID
	ActorID ids.ID
}

// Archive archives the note on behalf of the actor.
func (s *Service) Archive(ctx context.Context, cmd ArchiveCmd) error {
	now := s.clock.Now()
	_, err := s.store.Update(ctx, cmd.ID, func(n *notes.Note) error {
		return n.Archive(cmd.ActorID, now)
	})
	return err
}
