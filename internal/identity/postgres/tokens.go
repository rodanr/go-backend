package postgres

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
func (s *Store) CreateEmailToken(ctx context.Context, userID ids.ID, purpose identity.EmailPurpose, hash []byte, expires, now time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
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

// ConsumeEmailToken marks a token used and returns its user. Unknown, expired,
// already-used and wrong-purpose tokens all return identity.ErrInvalidToken, so
// a caller cannot probe which tokens exist.
func (s *Store) ConsumeEmailToken(ctx context.Context, hash []byte, purpose identity.EmailPurpose, now time.Time) (ids.ID, error) {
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
func (s *Store) CreateInvite(ctx context.Context, email identity.Email, hash []byte, expires, now time.Time) error {
	if err := s.queries().CreateInvite(ctx, identitydb.CreateInviteParams{
		CodeHash: hash, Email: email.String(), ExpiresAt: expires, CreatedAt: now,
	}); err != nil {
		return fmt.Errorf("create invite: %w", err)
	}
	return nil
}

// ConsumeInvite redeems an invitation for exactly this address, or returns
// identity.ErrInvalidInvite. It must run in the same transaction that creates
// the user (use Atomically), so a failed signup does not burn the invitation.
func (s *Store) ConsumeInvite(ctx context.Context, hash []byte, email identity.Email, usedBy ids.ID, now time.Time) error {
	_, err := s.queries().ConsumeInvite(ctx, identitydb.ConsumeInviteParams{
		CodeHash: hash, Email: email.String(), UsedBy: &usedBy, Now: &now,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.ErrInvalidInvite
	}
	if err != nil {
		return fmt.Errorf("consume invite: %w", err)
	}
	return nil
}
