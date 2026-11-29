package service

import (
	"context"

	"example.com/go-backend/internal/platform/ids"
)

// eraseBatch is how many notes one statement deletes: small enough to keep locks
// and transactions short.
const eraseBatch = 500

// EraseOwner deletes every note of a user who deleted their account. It is safe to
// run again (delivery of the triggering event is at least once): a second run
// finds nothing.
func (s *Service) EraseOwner(ctx context.Context, owner ids.ID) error {
	for {
		n, err := s.repo.DeleteByOwner(ctx, owner, eraseBatch)
		if err != nil {
			return err
		}
		if n < eraseBatch {
			return nil
		}
	}
}
