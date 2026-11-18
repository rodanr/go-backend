package app

import (
	"context"
	"errors"

	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/identity/postgres"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

// LoginCmd signs a user in.
type LoginCmd struct {
	Email    string
	Password string
}

// Login verifies credentials and starts a session.
//
// Every failure before the password is proven correct returns the same
// ErrInvalidCredentials after the same amount of hashing work: an unknown
// address, a malformed one, a locked account and a wrong password are
// indistinguishable to the caller.
func (s *Service) Login(ctx context.Context, cmd LoginCmd) (Session, error) {
	email, err := identity.ParseEmail(cmd.Email)
	if err != nil {
		s.hasher.DummyVerify(ctx, cmd.Password)
		return Session{}, identity.ErrInvalidCredentials
	}

	user, err := s.store.FindByEmail(ctx, email)
	if errors.Is(err, errs.ErrNotFound) || errs.Is(err, errs.CodeNotFound) {
		s.hasher.DummyVerify(ctx, cmd.Password)
		return Session{}, identity.ErrInvalidCredentials
	}
	if err != nil {
		return Session{}, err
	}

	now := s.clock.Now()
	if !user.CanAttemptLogin(now) {
		// Inside a backoff window: spend the time, change nothing, say nothing new.
		s.hasher.DummyVerify(ctx, cmd.Password)
		return Session{}, identity.ErrInvalidCredentials
	}

	ok, needsRehash, err := s.hasher.Verify(ctx, cmd.Password, user.PasswordHash())
	if err != nil {
		return Session{}, err
	}
	if !ok {
		return Session{}, s.failLogin(ctx, user.ID())
	}
	if err := user.CheckCanSignIn(); err != nil {
		return Session{}, err // reached only with the right password
	}

	var newHash string
	if needsRehash {
		if newHash, err = s.hasher.Hash(ctx, cmd.Password); err != nil {
			return Session{}, err
		}
	}
	sess, tokens, err := s.newTokens(now)
	if err != nil {
		return Session{}, err
	}

	// One transaction: the counters reset, the hash upgrade and the session
	// either all happen or none does.
	sessionID := ids.New()
	verifiedHash := user.PasswordHash()
	err = s.store.Atomically(ctx, func(tx *postgres.Store) error {
		if _, err := tx.Update(ctx, user.ID(), func(u *identity.User) error {
			// Re-check under the row lock. A password change or reset that committed
			// since we verified would have ended every session; creating one now from
			// the old credential would defeat that.
			if !u.HasPasswordHash(verifiedHash) || !u.CanAttemptLogin(now) {
				return identity.ErrInvalidCredentials
			}
			u.RecordSuccessfulLogin(now)
			if newHash != "" {
				u.UpgradeHash(newHash, now)
			}
			return nil
		}); err != nil {
			return err
		}
		return tx.StartSession(ctx, user.ID(), sessionID, tokens, now)
	})
	if err != nil {
		return Session{}, err
	}
	return sess, nil
}

// failLogin records a wrong password. It runs in its own transaction, so the
// failure counts even though the request is rejected.
func (s *Service) failLogin(ctx context.Context, userID ids.ID) error {
	now := s.clock.Now()
	if _, err := s.store.Update(ctx, userID, func(u *identity.User) error {
		u.RecordFailedLogin(now)
		return nil
	}); err != nil {
		return err
	}
	return identity.ErrInvalidCredentials
}
