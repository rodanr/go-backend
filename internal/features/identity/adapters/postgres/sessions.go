package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/features/identity/app/query"
	"example.com/go-backend/internal/features/identity/domain"
	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

// StartSession creates a session for the user with its first token pair.
func (r *Repository) StartSession(ctx context.Context, userID, sessionID ids.ID, t domain.Tokens, now time.Time) error {
	return r.inTx(ctx, func(tx pgx.Tx) error {
		q := identitydb.New(tx)
		if err := q.CreateSession(ctx, identitydb.CreateSessionParams{ID: sessionID, UserID: userID, CreatedAt: now}); err != nil {
			return fmt.Errorf("create session: %w", err)
		}
		return insertTokens(ctx, q, sessionID, t, now)
	})
}

func insertTokens(ctx context.Context, q *identitydb.Queries, sessionID ids.ID, t domain.Tokens, now time.Time) error {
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

// RotateRefresh exchanges a refresh token for a new pair atomically, revoking
// the entire session on reuse detection.
func (r *Repository) RotateRefresh(ctx context.Context, presentedHash []byte, next domain.Tokens, now, oldestSession time.Time) (domain.RotateResult, error) {
	var res domain.RotateResult
	err := r.inTx(ctx, func(tx pgx.Tx) error {
		q := identitydb.New(tx)
		row, err := q.UseRefreshToken(ctx, identitydb.UseRefreshTokenParams{Now: &now, TokenHash: presentedHash, OldestSession: oldestSession})
		switch {
		case err == nil:
			if err := insertTokens(ctx, q, row.SessionID, next, now); err != nil {
				return err
			}
			res = domain.RotateResult{Outcome: domain.Rotated, UserID: row.UserID, SessionID: row.SessionID}
			return nil
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("use refresh token: %w", err)
		}

		state, err := q.GetRefreshTokenState(ctx, presentedHash)
		if errors.Is(err, pgx.ErrNoRows) {
			res = domain.RotateResult{Outcome: domain.Invalid}
			return nil
		}
		if err != nil {
			return fmt.Errorf("inspect refresh token: %w", err)
		}
		if state.UsedAt != nil {
			if err := q.RevokeSession(ctx, &now, state.SessionID); err != nil {
				return fmt.Errorf("revoke session after reuse: %w", err)
			}
			res = domain.RotateResult{Outcome: domain.Reused, SessionID: state.SessionID}
			return nil
		}
		res = domain.RotateResult{Outcome: domain.Invalid}
		return nil
	})
	if err != nil {
		return domain.RotateResult{}, err
	}
	return res, nil
}

// Authenticate resolves an access token hash to its user and session, enforcing
// both token expiry and the session's absolute lifetime ceiling (oldestSession).
func (r *Repository) Authenticate(ctx context.Context, accessHash []byte, now, oldestSession time.Time) (userID, sessionID ids.ID, err error) {
	row, err := r.queries(ctx).AuthenticateAccessToken(ctx, identitydb.AuthenticateAccessTokenParams{
		TokenHash:     accessHash,
		Now:           now,
		OldestSession: oldestSession,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ids.Nil(), ids.Nil(), errs.ErrUnauthenticated
	}
	if err != nil {
		return ids.Nil(), ids.Nil(), fmt.Errorf("authenticate access token: %w", err)
	}
	return row.UserID, row.SessionID, nil
}

// RevokeSession ends one session (idempotent).
func (r *Repository) RevokeSession(ctx context.Context, sessionID ids.ID, now time.Time) error {
	if err := r.queries(ctx).RevokeSession(ctx, &now, sessionID); err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

// RevokeAllSessions ends every session of a user (idempotent).
func (r *Repository) RevokeAllSessions(ctx context.Context, userID ids.ID, now time.Time) error {
	if err := r.queries(ctx).RevokeUserSessions(ctx, &now, userID); err != nil {
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	return nil
}

// ListSessions returns the user's sessions that can still be refreshed.
func (r *Repository) ListSessions(ctx context.Context, userID ids.ID, now, oldestSession time.Time, limit int) ([]query.SessionInfo, error) {
	rows, err := r.queries(ctx).ListUserSessions(ctx, identitydb.ListUserSessionsParams{
		UserID: userID, OldestSession: oldestSession, Now: now, RowLimit: int32(limit), //nolint:gosec // callers pass a small constant
	})
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	out := make([]query.SessionInfo, len(rows))
	for i, row := range rows {
		out[i] = query.SessionInfo{ID: row.ID, CreatedAt: row.CreatedAt}
	}
	return out, nil
}

// RevokeUserSession ends one session of this user, or reports errs.ErrNotFound.
func (r *Repository) RevokeUserSession(ctx context.Context, userID, sessionID ids.ID, now time.Time) error {
	n, err := r.queries(ctx).RevokeUserSession(ctx, identitydb.RevokeUserSessionParams{Now: &now, ID: sessionID, UserID: userID})
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	if n == 0 {
		return errs.ErrNotFound
	}
	return nil
}
