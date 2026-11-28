package identity

import (
	"context"

	"example.com/go-backend/internal/platform/ids"
)

// Me returns the caller's account (never the credential).
func (s *Service) Me(ctx context.Context, userID ids.ID) (Account, error) {
	u, err := s.repo.FindByID(ctx, userID)
	if err != nil {
		return Account{}, err
	}
	return accountOf(u), nil
}
