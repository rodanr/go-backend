package service

import (
	"context"
	"errors"
	"time"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/ratelimit"
)

// Per-address login budget. It sits well above the account backoff threshold (5):
// the backoff protects one real account, this protects every address, real or
// not, from being guessed at scale.
const (
	loginAttemptsPerEmail = 20
	loginAttemptWindow    = 15 * time.Minute
)

// LoginInput signs a user in.
type LoginInput struct {
	Email    string
	Password string
}

// Login verifies credentials and starts a session.
//
// Every failure before the password is proven correct returns the same
// ErrInvalidCredentials after the same amount of hashing work: an unknown
// address, a malformed one, a locked account and a wrong password are
// indistinguishable to the caller.
func (s *Service) Login(ctx context.Context, in LoginInput) (Session, error) {
	// Limit attempts per address, known or not: the same budget and the same single
	// counter write for every address, so this neither reveals which exist nor
	// lets distributed guessing sidestep the per-account backoff.
	// Limit attempts per address, known or not: the same budget and the same single
	// counter write for every address, so this neither reveals which exist nor
	// lets distributed guessing sidestep the per-account backoff. Malformed
	// addresses all share one budget instead of each getting a row of their own.
	email, parseErr := domain.ParseEmail(in.Email)
	limitKey := "malformed"
	if parseErr == nil {
		limitKey = email.String()
	}
	allowed, _, err := s.limits.Allow(ctx, ratelimit.KeyForEmail("login", limitKey), loginAttemptsPerEmail, loginAttemptWindow)
	if err != nil {
		return Session{}, err
	}
	if !allowed || parseErr != nil {
		s.hasher.DummyVerify(ctx, in.Password)
		return Session{}, domain.ErrInvalidCredentials
	}

	user, err := s.repo.FindByEmail(ctx, email)
	if errors.Is(err, errs.ErrNotFound) || errs.Is(err, errs.CodeNotFound) {
		s.hasher.DummyVerify(ctx, in.Password)
		return Session{}, domain.ErrInvalidCredentials
	}
	if err != nil {
		return Session{}, err
	}

	now := s.clock.Now()
	if user.Deleted() || !user.CanAttemptLogin(now) {
		// Inside a backoff window: spend the time, change nothing, say nothing new.
		s.hasher.DummyVerify(ctx, in.Password)
		return Session{}, domain.ErrInvalidCredentials
	}

	ok, needsRehash, err := s.hasher.Verify(ctx, in.Password, user.PasswordHash)
	if err != nil {
		return Session{}, err
	}
	if !ok {
		return Session{}, s.failLogin(ctx, user.ID)
	}
	if err := user.CheckCanSignIn(); err != nil {
		return Session{}, err // reached only with the right password
	}

	var newHash string
	if needsRehash {
		if newHash, err = s.hasher.Hash(ctx, in.Password); err != nil {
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
	verifiedHash := user.PasswordHash
	err = s.repo.InTx(ctx, func(tx domain.Repository) error {
		if _, err := tx.Update(ctx, user.ID, func(u *domain.User) ([]events.Event, error) {
			// Re-check under the row lock. A password change or reset that committed
			// since we verified would have ended every session; creating one now from
			// the old credential would defeat that.
			if u.PasswordHash != verifiedHash || !u.CanAttemptLogin(now) {
				return nil, domain.ErrInvalidCredentials
			}
			u.RecordSuccessfulLogin(now)
			if newHash != "" {
				u.UpgradeHash(newHash, now)
			}
			return []events.Event{events.LoginSucceededV1{UserID: u.ID, At: now}}, nil
		}); err != nil {
			return err
		}
		return tx.StartSession(ctx, user.ID, sessionID, tokens, now)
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
	if _, err := s.repo.Update(ctx, userID, func(u *domain.User) ([]events.Event, error) {
		u.RecordFailedLogin(now)
		return []events.Event{events.LoginFailedV1{UserID: u.ID, Failures: u.FailedLogins, At: now}}, nil
	}); err != nil {
		return err
	}
	return domain.ErrInvalidCredentials
}
