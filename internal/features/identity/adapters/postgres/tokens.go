package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/platform/ids"
)

const emailTokenLockNamespace = 7302411

// CreateEmailToken stores a single-use token and invalidates earlier unused ones.
func (r *Repository) CreateEmailToken(ctx context.Context, userID ids.ID, purpose ports.EmailPurpose, hash []byte, expires, now time.Time) error {
	return r.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int, hashtext($2))`, emailTokenLockNamespace, userID.String()+":"+string(purpose)); err != nil {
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

// PeekEmailToken returns the user a still-valid token belongs to without consuming it.
func (r *Repository) PeekEmailToken(ctx context.Context, hash []byte, purpose ports.EmailPurpose, now time.Time) (ids.ID, error) {
	userID, err := r.queries(ctx).PeekEmailToken(ctx, identitydb.PeekEmailTokenParams{TokenHash: hash, Purpose: string(purpose), Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return ids.Nil(), domain.ErrInvalidToken
	}
	if err != nil {
		return ids.Nil(), fmt.Errorf("peek email token: %w", err)
	}
	return userID, nil
}

// ConsumeEmailToken marks a token used and returns its user.
func (r *Repository) ConsumeEmailToken(ctx context.Context, hash []byte, purpose ports.EmailPurpose, now time.Time) (ids.ID, error) {
	userID, err := r.queries(ctx).ConsumeEmailToken(ctx, identitydb.ConsumeEmailTokenParams{TokenHash: hash, Purpose: string(purpose), Now: &now})
	if errors.Is(err, pgx.ErrNoRows) {
		return ids.Nil(), domain.ErrInvalidToken
	}
	if err != nil {
		return ids.Nil(), fmt.Errorf("consume email token: %w", err)
	}
	return userID, nil
}

// CreateInvite stores a single-use signup invitation bound to an address.
func (r *Repository) CreateInvite(ctx context.Context, email domain.Email, hash []byte, expires, now time.Time) error {
	if err := r.queries(ctx).CreateInvite(ctx, identitydb.CreateInviteParams{
		CodeHash: hash, Email: email.String(), ExpiresAt: expires, CreatedAt: now,
	}); err != nil {
		return fmt.Errorf("create invite: %w", err)
	}
	return nil
}

// ConsumeInvite redeems an invitation for exactly this address.
func (r *Repository) ConsumeInvite(ctx context.Context, hash []byte, email domain.Email, now time.Time) error {
	_, err := r.queries(ctx).ConsumeInvite(ctx, identitydb.ConsumeInviteParams{CodeHash: hash, Email: email.String(), Now: &now})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrInvalidInvite
	}
	if err != nil {
		return fmt.Errorf("consume invite: %w", err)
	}
	return nil
}

// LinkInviteUser records which account redeemed an invitation.
func (r *Repository) LinkInviteUser(ctx context.Context, hash []byte, userID ids.ID) error {
	if err := r.queries(ctx).LinkInviteUser(ctx, &userID, hash); err != nil {
		return fmt.Errorf("link invite to user: %w", err)
	}
	return nil
}

// InvalidateEmailTokens uses up every outstanding email token of the user.
func (r *Repository) InvalidateEmailTokens(ctx context.Context, userID ids.ID, now time.Time) error {
	if err := r.queries(ctx).InvalidateUserEmailTokens(ctx, &now, userID); err != nil {
		return fmt.Errorf("invalidate email tokens: %w", err)
	}
	return nil
}
