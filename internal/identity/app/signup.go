package app

import (
	"context"
	"errors"

	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/identity/postgres"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/token"
)

// SignupCmd registers an account.
type SignupCmd struct {
	Email      string
	Password   string
	InviteCode string // required unless open signup is enabled
}

// Signup creates an account. It always answers the same way for an address that
// is already registered as for a new one (success with nothing to see), so the
// endpoint cannot be used to find out who has an account.
func (s *Service) Signup(ctx context.Context, cmd SignupCmd) error {
	email, err := identity.ParseEmail(cmd.Email)
	if err != nil {
		return err
	}
	if err := identity.ValidatePassword(cmd.Password, email); err != nil {
		return err
	}

	var inviteHash []byte
	if !s.cfg.OpenSignup {
		if !token.WellFormed(cmd.InviteCode, prefixInvite) {
			return identity.ErrInvalidInvite
		}
		inviteHash = token.Hash(cmd.InviteCode)
	}

	// Hash before touching the database so the cost does not depend on whether
	// the address is taken.
	hash, err := s.hasher.Hash(ctx, cmd.Password)
	if err != nil {
		return err
	}

	now := s.clock.Now()
	// An invitation proves control of the address, so the account starts verified.
	user := identity.Register(ids.New(), email, hash, !s.cfg.OpenSignup, now)

	var verifyToken string
	err = s.store.Atomically(ctx, func(tx *postgres.Store) error {
		if err := tx.Create(ctx, user); err != nil {
			return err
		}
		if inviteHash != nil {
			return tx.ConsumeInvite(ctx, inviteHash, email, user.ID(), now)
		}
		plain, hash, err := token.New(prefixEmail)
		if err != nil {
			return err
		}
		verifyToken = plain
		return tx.CreateEmailToken(ctx, user.ID(), identity.PurposeVerifyEmail, hash, now.Add(s.cfg.VerifyEmailTTL), now)
	})
	switch {
	case errors.Is(err, identity.ErrEmailTaken):
		return nil // indistinguishable from success
	case err != nil:
		return err
	}

	if verifyToken != "" {
		s.sendVerification(ctx, email, verifyToken)
	}
	return nil
}
