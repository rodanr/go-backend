package app

import (
	"context"

	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/platform/ids"
)

// Me returns the caller's account.
func (s *Service) Me(ctx context.Context, userID ids.ID) (identity.View, error) {
	return s.store.Get(ctx, userID)
}
