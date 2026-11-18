package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/platform/ids"
)

// CreateEmailToken stores a single-use token for the user and invalidates any
// earlier unused token of the same purpose, so only the newest link works.
func (s *Repository) CreateEmailToken(ctx context.Context, userID ids.ID, purpose identity.EmailPurpose, hash []byte, expires, now time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// Serialise issuance per (user, purpose). Under READ COMMITTED two concurrent
		// requests would each miss the other's uncommitted token and both stay
		// valid, breaking "only the newest link works". An advisory lock (not a lock
		// on the users row) avoids a lock-order cycle with token consumption.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, userID.String()+":"+string(purpose)); err != nil {
			return fmt.Errorf("lock email token issuance: %w", err)
		}
		q := identitydb.New(tx)
		if err := q.InvalidateEmailTokens(ctx, identitydb.InvalidateEmailTokensParams{UserID: userID, Purpose: string(purpose), Now: &now}); err != nil {
			return fmt.Errorf("invalidate email tokens: %w", err)
		}
		if err := q.CreateEmailToken(ctx, identitydb.CreateEmailTokenParams{
			TokenHash: hash, UserID: userID, Purpose: string(purpose), ExpiresAt: expires, CreatedAt: now,
		}); err != nil {
			return fmt.Errorf("create email token: %w", err)
		}
		return nil
	})
}

// PeekEmailToken returns the user a still-valid token belongs to without using it
// up, or identity.ErrInvalidToken.
func (s *Repository) PeekEmailToken(ctx context.Context, hash []byte, purpose identity.EmailPurpose, now time.Time) (ids.ID, error) {
	userID, err := s.queries().PeekEmailToken(ctx, identitydb.PeekEmailTokenParams{TokenHash: hash, Purpose: string(purpose), Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return ids.Nil(), identity.ErrInvalidToken
	}
	if err != nil {
		return ids.Nil(), fmt.Errorf("peek email token: %w", err)
	}
	return userID, nil
}

// ConsumeEmailToken marks a token used and returns its user. Unknown, expired,
// already-used and wrong-purpose tokens all return identity.ErrInvalidToken, so
// a caller cannot probe which tokens exist.
func (s *Repository) ConsumeEmailToken(ctx context.Context, hash []byte, purpose identity.EmailPurpose, now time.Time) (ids.ID, error) {
	userID, err := s.queries().ConsumeEmailToken(ctx, identitydb.ConsumeEmailTokenParams{TokenHash: hash, Purpose: string(purpose), Now: &now})
	if errors.Is(err, pgx.ErrNoRows) {
		return ids.Nil(), identity.ErrInvalidToken
	}
	if err != nil {
		return ids.Nil(), fmt.Errorf("consume email token: %w", err)
	}
	return userID, nil
}

// CreateInvite stores a single-use signup invitation bound to an address.
func (s *Repository) CreateInvite(ctx context.Context, email identity.Email, hash []byte, expires, now time.Time) error {
	if err := s.queries().CreateInvite(ctx, identitydb.CreateInviteParams{
		CodeHash: hash, Email: email.String(), ExpiresAt: expires, CreatedAt: now,
	}); err != nil {
		return fmt.Errorf("create invite: %w", err)
	}
	return nil
}

// ConsumeInvite redeems an invitation for exactly this address, or returns
// identity.ErrInvalidInvite. It must run in the same transaction that creates the
// user (use Atomically), so a failed signup does not burn the invitation. Call it
// before creating the user: its outcome must not depend on whether the account
// exists. Record who redeemed it afterwards with LinkInviteUser.
func (s *Repository) ConsumeInvite(ctx context.Context, hash []byte, email identity.Email, now time.Time) error {
	_, err := s.queries().ConsumeInvite(ctx, identitydb.ConsumeInviteParams{CodeHash: hash, Email: email.String(), Now: &now})
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.ErrInvalidInvite
	}
	if err != nil {
		return fmt.Errorf("consume invite: %w", err)
	}
	return nil
}

// LinkInviteUser records which account redeemed an invitation.
func (s *Repository) LinkInviteUser(ctx context.Context, hash []byte, userID ids.ID) error {
	if err := s.queries().LinkInviteUser(ctx, &userID, hash); err != nil {
		return fmt.Errorf("link invite to user: %w", err)
	}
	return nil
}
