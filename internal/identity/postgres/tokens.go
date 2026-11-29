package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/identity/domain"
	"example.com/go-backend/internal/platform/ids"
)

// emailTokenLockNamespace is the first key of the advisory locks that serialise
// email token issuance.
const emailTokenLockNamespace = 7302411

// CreateEmailToken stores a single-use token for the user and invalidates any
// earlier unused token of the same purpose, so only the newest link works.
func (r *Repository) CreateEmailToken(ctx context.Context, userID ids.ID, purpose domain.EmailPurpose, hash []byte, expires, now time.Time) error {
	return r.inTx(ctx, func(tx pgx.Tx) error {
		// Serialise issuance per (user, purpose). Under READ COMMITTED two concurrent
		// requests would each miss the other's uncommitted token and both stay
		// valid, breaking "only the newest link works". An advisory lock (not a lock
		// on the users row) avoids a lock-order cycle with token consumption. The
		// two-key form keeps our locks in a namespace of their own: the single-key
		// space is shared with every other advisory lock in the database.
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

// PeekEmailToken returns the user a still-valid token belongs to without using it
// up, or identity.ErrInvalidToken.
func (r *Repository) PeekEmailToken(ctx context.Context, hash []byte, purpose domain.EmailPurpose, now time.Time) (ids.ID, error) {
	userID, err := r.queries().PeekEmailToken(ctx, identitydb.PeekEmailTokenParams{TokenHash: hash, Purpose: string(purpose), Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return ids.Nil(), domain.ErrInvalidToken
	}
	if err != nil {
		return ids.Nil(), fmt.Errorf("peek email token: %w", err)
	}
	return userID, nil
}

// ConsumeEmailToken marks a token used and returns its user. Unknown, expired,
// already-used and wrong-purpose tokens all return identity.ErrInvalidToken, so
// a caller cannot probe which tokens exist.
func (r *Repository) ConsumeEmailToken(ctx context.Context, hash []byte, purpose domain.EmailPurpose, now time.Time) (ids.ID, error) {
	userID, err := r.queries().ConsumeEmailToken(ctx, identitydb.ConsumeEmailTokenParams{TokenHash: hash, Purpose: string(purpose), Now: &now})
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
	if err := r.queries().CreateInvite(ctx, identitydb.CreateInviteParams{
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
func (r *Repository) ConsumeInvite(ctx context.Context, hash []byte, email domain.Email, now time.Time) error {
	_, err := r.queries().ConsumeInvite(ctx, identitydb.ConsumeInviteParams{CodeHash: hash, Email: email.String(), Now: &now})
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
	if err := r.queries().LinkInviteUser(ctx, &userID, hash); err != nil {
		return fmt.Errorf("link invite to user: %w", err)
	}
	return nil
}

// InvalidateEmailTokens uses up every outstanding email token of the user.
func (r *Repository) InvalidateEmailTokens(ctx context.Context, userID ids.ID, now time.Time) error {
	if err := r.queries().InvalidateUserEmailTokens(ctx, &now, userID); err != nil {
		return fmt.Errorf("invalidate email tokens: %w", err)
	}
	return nil
}
