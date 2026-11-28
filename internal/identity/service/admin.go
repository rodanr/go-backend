package service

import (
	"context"
	"time"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/token"
)

// These use cases back the `app admin` command. They run with operator
// authority (shell access to the server), not on behalf of an API caller.

// CreateInvite issues a single-use invitation for an address and returns the
// plaintext code, which is shown once and never stored.
func (s *Service) CreateInvite(ctx context.Context, rawEmail string) (code string, expires time.Time, err error) {
	email, err := domain.ParseEmail(rawEmail)
	if err != nil {
		return "", time.Time{}, err
	}
	plain, hash, err := token.New(domain.TokenPrefixInvite)
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.clock.Now()
	expires = now.Add(s.cfg.InviteTTL)
	if err := s.repo.CreateInvite(ctx, email, hash, expires, now); err != nil {
		return "", time.Time{}, err
	}
	return plain, expires, nil
}

// CreateUser creates a verified account directly, bypassing signup rules.
func (s *Service) CreateUser(ctx context.Context, rawEmail, plainPassword string) (ids.ID, error) {
	email, err := domain.ParseEmail(rawEmail)
	if err != nil {
		return ids.Nil(), err
	}
	if err := domain.ValidatePassword(plainPassword, email); err != nil {
		return ids.Nil(), err
	}
	hash, err := s.hasher.Hash(ctx, plainPassword)
	if err != nil {
		return ids.Nil(), err
	}
	now := s.clock.Now()
	user := domain.NewUser(ids.New(), email, hash, true, now)
	registered := events.UserRegisteredV1{UserID: user.ID, Email: email.String(), At: now}
	if err := s.repo.Create(ctx, user, registered); err != nil {
		return ids.Nil(), err
	}
	return user.ID, nil
}

// RevokeSessionsOf ends every session of the account with this address.
func (s *Service) RevokeSessionsOf(ctx context.Context, rawEmail string) error {
	email, err := domain.ParseEmail(rawEmail)
	if err != nil {
		return err
	}
	user, err := s.repo.FindByEmail(ctx, email)
	if err != nil {
		return err
	}
	return s.repo.RevokeAllSessions(ctx, user.ID, s.clock.Now())
}
