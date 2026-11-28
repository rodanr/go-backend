package service

import (
	"context"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/token"
)

// VerifyEmailInput confirms an address.
type VerifyEmailInput struct {
	Token string
	// Password must be the password chosen at signup. Without it, someone who
	// registers another person's address with a password they know could have the
	// real owner activate that account just by clicking the emailed link.
	Password string
}

// VerifyEmail confirms an address with the token from the verification email and
// the password chosen at signup. A wrong password does not use up the token.
func (s *Service) VerifyEmail(ctx context.Context, in VerifyEmailInput) error {
	if !token.WellFormed(in.Token, domain.TokenPrefixEmail) {
		return domain.ErrInvalidToken
	}
	now := s.clock.Now()
	hash := token.Hash(in.Token)

	userID, err := s.repo.PeekEmailToken(ctx, hash, domain.PurposeVerifyEmail, now)
	if err != nil {
		return err
	}
	user, err := s.repo.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	ok, _, err := s.hasher.Verify(ctx, in.Password, user.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		return domain.ErrPasswordMismatch
	}

	return s.repo.InTx(ctx, func(tx domain.Repository) error {
		userID, err := tx.ConsumeEmailToken(ctx, hash, domain.PurposeVerifyEmail, now)
		if err != nil {
			return err
		}
		_, err = tx.Update(ctx, userID, func(u *domain.User) ([]events.Event, error) {
			if !u.VerifyEmail(now) {
				return nil, nil // already verified: nothing happened, nothing to publish
			}
			return []events.Event{events.EmailVerifiedV1{UserID: u.ID, At: now}}, nil
		})
		return err
	})
}
