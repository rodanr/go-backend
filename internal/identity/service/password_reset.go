package service

import (
	"context"
	"errors"
	"time"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/ratelimit"
	"example.com/go-backend/internal/platform/token"
)

// ChangePasswordInput changes the caller's password.
type ChangePasswordInput struct {
	CurrentPassword string
	NewPassword     string
}

// ChangePassword replaces the password after proving the current one, then ends
// every session so a thief holding an old token is locked out. The caller signs
// in again with the new password.
func (s *Service) ChangePassword(ctx context.Context, userID ids.ID, in ChangePasswordInput) error {
	user, err := s.repo.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	if err := domain.ValidatePassword(in.NewPassword, user.Email); err != nil {
		return err
	}

	if !user.CanAttemptLogin(s.clock.Now()) {
		// Inside a backoff window: a guessed "current password" is a login attempt,
		// so the lock applies here too. Burn the time, check nothing.
		s.hasher.DummyVerify(ctx, in.CurrentPassword)
		return domain.ErrWrongPassword
	}
	ok, _, err := s.hasher.Verify(ctx, in.CurrentPassword, user.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		// A guessed "current password" is a login attempt: it counts toward throttling.
		now := s.clock.Now()
		if _, err := s.repo.Update(ctx, user.ID, func(u *domain.User) ([]events.Event, error) {
			u.RecordFailedLogin(now)
			return []events.Event{events.LoginFailedV1{UserID: u.ID, Failures: u.FailedLogins, At: now}}, nil
		}); err != nil {
			return err
		}
		return domain.ErrWrongPassword
	}

	hash, err := s.hasher.Hash(ctx, in.NewPassword)
	if err != nil {
		return err
	}
	now := s.clock.Now()
	verifiedHash := user.PasswordHash
	return s.repo.InTx(ctx, func(tx domain.Repository) error {
		if _, err := tx.Update(ctx, user.ID, func(u *domain.User) ([]events.Event, error) {
			// Under the row lock: if a reset or another change committed since we
			// verified, do not overwrite it with a password derived from the old one.
			if u.PasswordHash != verifiedHash {
				return nil, domain.ErrWrongPassword
			}
			u.ChangePassword(hash, now)
			return []events.Event{events.PasswordChangedV1{UserID: u.ID, At: now}}, nil
		}); err != nil {
			return err
		}
		return tx.RevokeAllSessions(ctx, user.ID, now)
	})
}

// Reset requests per address per hour. Past it requests are silently dropped
// (still answering as if accepted), so nobody can flood a mailbox.
const (
	resetRequestsPerEmail = 3
	resetRequestWindow    = time.Hour
)

// PasswordResetArgs is the background job that looks up the account, creates the
// token and sends the email. It carries the address (personal data), which is why
// completed jobs are deleted after an hour (ADR 0009).
type PasswordResetArgs struct {
	Email string `json:"email"`
}

// Kind implements jobs.Args.
func (PasswordResetArgs) Kind() string { return "identity.password_reset" }

// RequestPasswordReset accepts a reset request. It always returns nil and always
// does the same work, enqueue one job, whether or not the address has an account:
// the lookup, token and email happen in a worker, so neither the response nor its
// timing says anything about which addresses are registered.
func (s *Service) RequestPasswordReset(ctx context.Context, rawEmail string) error {
	email, err := domain.ParseEmail(rawEmail)
	if err != nil {
		return nil //nolint:nilerr // a malformed address gets the same answer as an unknown one
	}
	allowed, _, err := s.limits.Allow(ctx, ratelimit.KeyForEmail("reset", email.String()), resetRequestsPerEmail, resetRequestWindow)
	if err != nil {
		return err
	}
	if !allowed {
		return nil // silently dropped: do not reveal the limit or the account
	}
	return s.jobs.Insert(ctx, PasswordResetArgs{Email: email.String()}, nil)
}

// HandlePasswordReset does the work of a reset request: if the address has an
// account, create a single-use token (superseding earlier ones) and email it.
// Unknown addresses are a quiet no-op. It is idempotent enough to retry.
func (s *Service) HandlePasswordReset(ctx context.Context, rawEmail string) error {
	email, err := domain.ParseEmail(rawEmail)
	if err != nil {
		return jobs.Cancel(err)
	}
	user, err := s.repo.FindByEmail(ctx, email)
	if errors.Is(err, errs.ErrNotFound) || errs.Is(err, errs.CodeNotFound) {
		return nil
	}
	if err != nil {
		return err
	}

	plain, hash, err := token.New(domain.TokenPrefixEmail)
	if err != nil {
		return err
	}
	now := s.clock.Now()
	// The token and its email are one transaction: either both exist or neither
	// does. An error fails the job, so River retries it (a retry issues a new
	// token, superseding any earlier one) instead of losing the email.
	return s.repo.InTx(ctx, func(tx domain.Repository) error {
		if err := tx.CreateEmailToken(ctx, user.ID, domain.PurposeResetPassword, hash, now.Add(s.cfg.ResetTTL), now); err != nil {
			return err
		}
		return tx.QueueMail(ctx, s.passwordResetMail(email, plain))
	})
}

// ConfirmPasswordResetInput completes a password reset.
type ConfirmPasswordResetInput struct {
	Token       string
	NewPassword string
}

// ConfirmPasswordReset sets a new password using the emailed token, ends every
// session, and treats the address as verified (the link proved control of it).
func (s *Service) ConfirmPasswordReset(ctx context.Context, in ConfirmPasswordResetInput) error {
	if !token.WellFormed(in.Token, domain.TokenPrefixEmail) {
		return domain.ErrInvalidToken
	}
	if err := domain.ValidatePassword(in.NewPassword, ""); err != nil {
		return err
	}
	hash, err := s.hasher.Hash(ctx, in.NewPassword)
	if err != nil {
		return err
	}

	now := s.clock.Now()
	resetHash := token.Hash(in.Token)
	// Learn whose link it is first, so the user row can be locked before the token
	// row everywhere (confirming, verifying, repeating a signup): one lock order,
	// no deadlocks.
	userID, err := s.repo.PeekEmailToken(ctx, resetHash, domain.PurposeResetPassword, now)
	if err != nil {
		return err
	}
	return s.repo.InTx(ctx, func(tx domain.Repository) error {
		if _, err := tx.Update(ctx, userID, func(u *domain.User) ([]events.Event, error) {
			// The policy rule that depends on the address; a failure rolls the whole
			// transaction back, so the link is not burned.
			if err := domain.ValidatePassword(in.NewPassword, u.Email); err != nil {
				return nil, err
			}
			u.ChangePassword(hash, now)
			evs := []events.Event{events.PasswordChangedV1{UserID: u.ID, At: now}}
			if u.VerifyEmail(now) {
				evs = append(evs, events.EmailVerifiedV1{UserID: u.ID, At: now})
			}
			return evs, nil
		}); err != nil {
			return err
		}
		// Single use: if the link was used since we looked, this fails and the
		// password change above rolls back with it.
		used, err := tx.ConsumeEmailToken(ctx, resetHash, domain.PurposeResetPassword, now)
		if err != nil {
			return err
		}
		if used != userID {
			return domain.ErrInvalidToken
		}
		return tx.RevokeAllSessions(ctx, userID, now)
	})
}
