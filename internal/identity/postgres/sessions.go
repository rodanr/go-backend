package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

// Tokens are the hashes and expiry times of one issued access/refresh pair. The
// plaintext tokens never reach the Store.
type Tokens struct {
	AccessHash     []byte
	AccessExpires  time.Time
	RefreshHash    []byte
	RefreshExpires time.Time
}

// StartSession creates a session for the user with its first token pair.
func (s *Store) StartSession(ctx context.Context, userID, sessionID ids.ID, t Tokens, now time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		q := identitydb.New(tx)
		if err := q.CreateSession(ctx, identitydb.CreateSessionParams{ID: sessionID, UserID: userID, CreatedAt: now}); err != nil {
			return fmt.Errorf("create session: %w", err)
		}
		return insertTokens(ctx, q, sessionID, t, now)
	})
}

func insertTokens(ctx context.Context, q *identitydb.Queries, sessionID ids.ID, t Tokens, now time.Time) error {
	if err := q.CreateAccessToken(ctx, identitydb.CreateAccessTokenParams{
		TokenHash: t.AccessHash, SessionID: sessionID, ExpiresAt: t.AccessExpires, CreatedAt: now,
	}); err != nil {
		return fmt.Errorf("create access token: %w", err)
	}
	if err := q.CreateRefreshToken(ctx, identitydb.CreateRefreshTokenParams{
		TokenHash: t.RefreshHash, SessionID: sessionID, ExpiresAt: t.RefreshExpires, CreatedAt: now,
	}); err != nil {
		return fmt.Errorf("create refresh token: %w", err)
	}
	return nil
}

// RotateOutcome says what happened to a presented refresh token.
type RotateOutcome int

const (
	// Rotated means the token was valid and unused; a new pair was issued.
	Rotated RotateOutcome = iota
	// Reused means the token had already been used. Someone holds a stolen copy,
	// so the whole session was revoked.
	Reused
	// Invalid means the token is unknown, expired, or its session was revoked.
	Invalid
)

// RotateResult is the outcome of RotateRefresh.
type RotateResult struct {
	Outcome   RotateOutcome
	UserID    ids.ID
	SessionID ids.ID
}

// RotateRefresh exchanges a refresh token for a new pair, exactly once.
//
// The token is marked used by a single UPDATE ... RETURNING, so of two
// concurrent requests presenting the same token only one succeeds. If the token
// was already used, that is reuse: the session is revoked and Reused is returned
// with a nil error, so the revocation commits instead of rolling back.
func (s *Store) RotateRefresh(ctx context.Context, presentedHash []byte, next Tokens, now time.Time) (RotateResult, error) {
	var res RotateResult
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		q := identitydb.New(tx)

		row, err := q.UseRefreshToken(ctx, &now, presentedHash)
		switch {
		case err == nil:
			if err := insertTokens(ctx, q, row.SessionID, next, now); err != nil {
				return err
			}
			res = RotateResult{Outcome: Rotated, UserID: row.UserID, SessionID: row.SessionID}
			return nil
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("use refresh token: %w", err)
		}

		// Not usable. Distinguish "already used" (theft signal) from "unknown".
		state, err := q.GetRefreshTokenState(ctx, presentedHash)
		if errors.Is(err, pgx.ErrNoRows) {
			res = RotateResult{Outcome: Invalid}
			return nil
		}
		if err != nil {
			return fmt.Errorf("inspect refresh token: %w", err)
		}
		if state.UsedAt != nil {
			if err := q.RevokeSession(ctx, &now, state.SessionID); err != nil {
				return fmt.Errorf("revoke session after reuse: %w", err)
			}
			res = RotateResult{Outcome: Reused, SessionID: state.SessionID}
			return nil
		}
		res = RotateResult{Outcome: Invalid} // expired, or its session was revoked
		return nil
	})
	if err != nil {
		return RotateResult{}, err
	}
	return res, nil
}

// Authenticate resolves an access token to its user and session, or returns
// errs.ErrUnauthenticated. A revoked session fails immediately.
func (s *Store) Authenticate(ctx context.Context, accessHash []byte, now time.Time) (userID, sessionID ids.ID, err error) {
	row, err := s.queries().AuthenticateAccessToken(ctx, accessHash, now)
	if errors.Is(err, pgx.ErrNoRows) {
		return ids.Nil(), ids.Nil(), errs.ErrUnauthenticated
	}
	if err != nil {
		return ids.Nil(), ids.Nil(), fmt.Errorf("authenticate access token: %w", err)
	}
	return row.UserID, row.SessionID, nil
}

// RevokeSession ends one session (idempotent).
func (s *Store) RevokeSession(ctx context.Context, sessionID ids.ID, now time.Time) error {
	if err := s.queries().RevokeSession(ctx, &now, sessionID); err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

// RevokeAllSessions ends every session of a user (idempotent).
func (s *Store) RevokeAllSessions(ctx context.Context, userID ids.ID, now time.Time) error {
	if err := s.queries().RevokeUserSessions(ctx, &now, userID); err != nil {
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	return nil
}
