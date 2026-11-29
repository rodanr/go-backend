package service

import (
	"context"
	"time"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/ids"
)

// maxListedSessions bounds how many sessions one listing returns.
const maxListedSessions = 50

// SessionView is one of the caller's active sessions.
type SessionView struct {
	ID        ids.ID
	CreatedAt time.Time
	// ExpiresAt is when the session ends at the latest, however often it is refreshed.
	ExpiresAt time.Time
	// Current marks the session that is making the request.
	Current bool
}

// Sessions lists the user's sessions that can still be refreshed, newest first.
func (s *Service) Sessions(ctx context.Context, userID, current ids.ID) ([]SessionView, error) {
	now := s.clock.Now()
	rows, err := s.repo.ListSessions(ctx, userID, now, now.Add(-s.cfg.MaxSessionAge), maxListedSessions)
	if err != nil {
		return nil, err
	}
	out := make([]SessionView, len(rows))
	for i, r := range rows {
		out[i] = SessionView{ID: r.ID, CreatedAt: r.CreatedAt, ExpiresAt: r.CreatedAt.Add(s.cfg.MaxSessionAge), Current: r.ID == current}
	}
	return out, nil
}

// EndSession ends one of the user's sessions and every token issued under it. A
// session that is not theirs, does not exist or already ended is "not found".
func (s *Service) EndSession(ctx context.Context, userID, sessionID ids.ID) error {
	return s.repo.RevokeUserSession(ctx, userID, sessionID, s.clock.Now())
}

// DeleteAccountInput deletes the caller's account.
type DeleteAccountInput struct {
	Password string
}

// DeleteAccount erases the personal data of the account after the password is
// proven, ends every session and pending link, and publishes AccountDeletedV1 so
// the features that hold data about the user erase it too. Guessing the password
// counts toward the same lockout as signing in.
func (s *Service) DeleteAccount(ctx context.Context, userID ids.ID, in DeleteAccountInput) error {
	user, err := s.repo.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	now := s.clock.Now()
	if !user.CanAttemptLogin(now) {
		s.hasher.DummyVerify(ctx, in.Password)
		return domain.ErrWrongPassword
	}
	ok, _, err := s.hasher.Verify(ctx, in.Password, user.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		if _, err := s.repo.Update(ctx, user.ID, func(u *domain.User) ([]events.Event, error) {
			u.RecordFailedLogin(now)
			return []events.Event{events.LoginFailedV1{UserID: u.ID, Failures: u.FailedLogins, At: now}}, nil
		}); err != nil {
			return err
		}
		return domain.ErrWrongPassword
	}

	return s.erase(ctx, userID, now, true, user.PasswordHash)
}

// DeleteAccountOf deletes the account with this address on behalf of an operator
// (`app admin delete-account`): the same erasure, without the owner's password.
func (s *Service) DeleteAccountOf(ctx context.Context, rawEmail string) error {
	email, err := domain.ParseEmail(rawEmail)
	if err != nil {
		return err
	}
	user, err := s.repo.FindByEmail(ctx, email)
	if err != nil {
		return err
	}
	return s.erase(ctx, user.ID, s.clock.Now(), false, "")
}

// erase turns the account into a tombstone, ends its sessions and pending links,
// and announces it, in one transaction. When checkHash is set the erasure is
// refused if the password changed since verifiedHash was checked.
func (s *Service) erase(ctx context.Context, userID ids.ID, now time.Time, checkHash bool, verifiedHash string) error {
	return s.repo.InTx(ctx, func(tx domain.Repository) error {
		if _, err := tx.Update(ctx, userID, func(u *domain.User) ([]events.Event, error) {
			if checkHash && u.PasswordHash != verifiedHash {
				return nil, domain.ErrWrongPassword // changed since we checked it
			}
			if !u.Delete(now) {
				return nil, nil // already deleted: nothing to announce
			}
			return []events.Event{events.AccountDeletedV1{UserID: u.ID, At: now}}, nil
		}); err != nil {
			return err
		}
		if err := tx.RevokeAllSessions(ctx, userID, now); err != nil {
			return err
		}
		return tx.InvalidateEmailTokens(ctx, userID, now)
	})
}
