package app

import (
	"context"
	"time"

	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/token"
)

// These use cases back the `app admin` command. They run with operator
// authority (shell access to the server), not on behalf of an API caller.

// CreateInvite issues a single-use invitation for an address and returns the
// plaintext code, which is shown once and never stored.
func (s *Service) CreateInvite(ctx context.Context, rawEmail string) (code string, expires time.Time, err error) {
	email, err := identity.ParseEmail(rawEmail)
	if err != nil {
		return "", time.Time{}, err
	}
	plain, hash, err := token.New(prefixInvite)
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.clock.Now()
	expires = now.Add(s.cfg.InviteTTL)
	if err := s.store.CreateInvite(ctx, email, hash, expires, now); err != nil {
		return "", time.Time{}, err
	}
	return plain, expires, nil
}

// CreateUser creates a verified account directly, bypassing signup rules.
func (s *Service) CreateUser(ctx context.Context, rawEmail, plainPassword string) (ids.ID, error) {
	email, err := identity.ParseEmail(rawEmail)
	if err != nil {
		return ids.Nil(), err
	}
	if err := identity.ValidatePassword(plainPassword, email); err != nil {
		return ids.Nil(), err
	}
	hash, err := s.hasher.Hash(ctx, plainPassword)
	if err != nil {
		return ids.Nil(), err
	}
	user := identity.Register(ids.New(), email, hash, true, s.clock.Now())
	if err := s.store.Create(ctx, user); err != nil {
		return ids.Nil(), err
	}
	return user.ID(), nil
}

// RevokeSessionsOf ends every session of the account with this address.
func (s *Service) RevokeSessionsOf(ctx context.Context, rawEmail string) error {
	email, err := identity.ParseEmail(rawEmail)
	if err != nil {
		return err
	}
	user, err := s.store.FindByEmail(ctx, email)
	if err != nil {
		return err
	}
	return s.store.RevokeAllSessions(ctx, user.ID(), s.clock.Now())
}
