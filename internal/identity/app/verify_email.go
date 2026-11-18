package app

import (
	"context"

	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/identity/postgres"
	"example.com/go-backend/internal/platform/token"
)

// VerifyEmailCmd confirms an address.
type VerifyEmailCmd struct {
	Token string
	// Password must be the password chosen at signup. Without it, someone who
	// registers another person's address with a password they know could have the
	// real owner activate that account just by clicking the emailed link.
	Password string
}

// VerifyEmail confirms an address with the token from the verification email and
// the password chosen at signup. A wrong password does not use up the token.
func (s *Service) VerifyEmail(ctx context.Context, cmd VerifyEmailCmd) error {
	if !token.WellFormed(cmd.Token, prefixEmail) {
		return identity.ErrInvalidToken
	}
	now := s.clock.Now()
	hash := token.Hash(cmd.Token)

	userID, err := s.store.PeekEmailToken(ctx, hash, identity.PurposeVerifyEmail, now)
	if err != nil {
		return err
	}
	user, err := s.store.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	ok, _, err := s.hasher.Verify(ctx, cmd.Password, user.PasswordHash())
	if err != nil {
		return err
	}
	if !ok {
		return identity.ErrPasswordMismatch
	}

	return s.store.Atomically(ctx, func(tx *postgres.Store) error {
		userID, err := tx.ConsumeEmailToken(ctx, hash, identity.PurposeVerifyEmail, now)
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
