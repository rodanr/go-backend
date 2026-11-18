package app

import (
	"context"

	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/identity/postgres"
	"example.com/go-backend/internal/platform/token"
)

// VerifyEmail confirms an address with the token from the verification email.
func (s *Service) VerifyEmail(ctx context.Context, tok string) error {
	if !token.WellFormed(tok, prefixEmail) {
		return identity.ErrInvalidToken
	}
	now := s.clock.Now()
	return s.store.Atomically(ctx, func(tx *postgres.Store) error {
		userID, err := tx.ConsumeEmailToken(ctx, token.Hash(tok), identity.PurposeVerifyEmail, now)
		if err != nil {
			return err
		}
		_, err = tx.Update(ctx, userID, func(u *identity.User) error {
			u.VerifyEmail(now)
			return nil
		})
		return err
	})
}
