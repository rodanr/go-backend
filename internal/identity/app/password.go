package app

import (
	"context"
	"errors"

	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/identity/postgres"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/token"
)

// ChangePasswordCmd changes the caller's password.
type ChangePasswordCmd struct {
	UserID          ids.ID
	CurrentPassword string
	NewPassword     string
}

// ChangePassword replaces the password after proving the current one, then ends
// every session so a thief holding an old token is locked out. The caller signs
// in again with the new password.
func (s *Service) ChangePassword(ctx context.Context, cmd ChangePasswordCmd) error {
	user, err := s.store.FindByID(ctx, cmd.UserID)
	if err != nil {
		return err
	}
	email, err := identity.ParseEmail(user.State().Email)
	if err != nil {
		return err
	}
	if err := identity.ValidatePassword(cmd.NewPassword, email); err != nil {
		return err
	}

	if !user.CanAttemptLogin(s.clock.Now()) {
		// Inside a backoff window: a guessed "current password" is a login attempt,
		// so the lock applies here too. Burn the time, check nothing.
		s.hasher.DummyVerify(ctx, cmd.CurrentPassword)
		return identity.ErrWrongPassword
	}
	ok, _, err := s.hasher.Verify(ctx, cmd.CurrentPassword, user.PasswordHash())
	if err != nil {
		return err
	}
	if !ok {
		// A guessed "current password" is a login attempt: it counts toward throttling.
		now := s.clock.Now()
		if _, err := s.store.Update(ctx, user.ID(), func(u *identity.User) error {
			u.RecordFailedLogin(now)
			return nil
		}); err != nil {
			return err
		}
		return identity.ErrWrongPassword
	}

	hash, err := s.hasher.Hash(ctx, cmd.NewPassword)
	if err != nil {
		return err
	}
	now := s.clock.Now()
	verifiedHash := user.PasswordHash()
	return s.store.Atomically(ctx, func(tx *postgres.Store) error {
		if _, err := tx.Update(ctx, user.ID(), func(u *identity.User) error {
			// Under the row lock: if a reset or another change committed since we
			// verified, do not overwrite it with a password derived from the old one.
			if !u.HasPasswordHash(verifiedHash) {
				return identity.ErrWrongPassword
			}
			u.ChangePassword(hash, now)
			return nil
		}); err != nil {
			return err
		}
		return tx.RevokeAllSessions(ctx, user.ID(), now)
	})
}

// RequestPasswordReset emails a reset link if the address has an account. It
// always returns nil: the response never reveals whether the address exists.
func (s *Service) RequestPasswordReset(ctx context.Context, rawEmail string) error {
	email, err := identity.ParseEmail(rawEmail)
	if err != nil {
		return nil //nolint:nilerr // a malformed address gets the same answer as an unknown one
	}
	user, err := s.store.FindByEmail(ctx, email)
	if errors.Is(err, errs.ErrNotFound) || errs.Is(err, errs.CodeNotFound) {
		return nil
	}
	if err != nil {
		return err
	}

	plain, hash, err := token.New(prefixEmail)
	if err != nil {
		return err
	}
	now := s.clock.Now()
	if err := s.store.CreateEmailToken(ctx, user.ID(), identity.PurposeResetPassword, hash, now.Add(s.cfg.ResetTTL), now); err != nil {
		return err
	}
	s.sendPasswordReset(ctx, email, plain)
	return nil
}

// ConfirmPasswordResetCmd completes a password reset.
type ConfirmPasswordResetCmd struct {
	Token       string
	NewPassword string
}

// ConfirmPasswordReset sets a new password using the emailed token, ends every
// session, and treats the address as verified (the link proved control of it).
func (s *Service) ConfirmPasswordReset(ctx context.Context, cmd ConfirmPasswordResetCmd) error {
	if !token.WellFormed(cmd.Token, prefixEmail) {
		return identity.ErrInvalidToken
	}
	if err := identity.ValidatePassword(cmd.NewPassword, ""); err != nil {
		return err
	}
	hash, err := s.hasher.Hash(ctx, cmd.NewPassword)
	if err != nil {
		return err
	}

	now := s.clock.Now()
	return s.store.Atomically(ctx, func(tx *postgres.Store) error {
		userID, err := tx.ConsumeEmailToken(ctx, token.Hash(cmd.Token), identity.PurposeResetPassword, now)
		if err != nil {
			return err
		}
		// Now the address is known: apply the policy rule that depends on it. A
		// failure rolls the whole transaction back, so the link is not burned.
		user, err := tx.FindByID(ctx, userID)
		if err != nil {
			return err
		}
		email, err := identity.ParseEmail(user.State().Email)
		if err != nil {
			return err
		}
		if err := identity.ValidatePassword(cmd.NewPassword, email); err != nil {
			return err
		}
		if _, err := tx.Update(ctx, userID, func(u *identity.User) error {
			u.ChangePassword(hash, now)
			u.VerifyEmail(now)
			return nil
		}); err != nil {
			return err
		}
		return tx.RevokeAllSessions(ctx, userID, now)
	})
}
