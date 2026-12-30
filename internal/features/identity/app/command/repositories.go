package command

import (
	"context"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/ids"
)

// Shared consumer-side outbound interfaces used by multiple command handlers
// (satisfied implicitly by adapters/postgres and platform/password).

// UserRepository persists the User aggregate.
type UserRepository interface {
	Create(ctx context.Context, u *domain.User) error
	GetByIDForUpdate(ctx context.Context, id ids.ID) (*domain.User, error)
	FindByID(ctx context.Context, id ids.ID) (*domain.User, error)
	FindByEmail(ctx context.Context, email domain.Email) (*domain.User, error)
	Save(ctx context.Context, u *domain.User) (*domain.User, error)
}

// SessionStore provides atomic single-use session and token rotation operations.
type SessionStore interface {
	StartSession(ctx context.Context, userID, sessionID ids.ID, t domain.Tokens, now time.Time) error
	RotateRefresh(ctx context.Context, presentedHash []byte, next domain.Tokens, now, oldestSession time.Time) (domain.RotateResult, error)
	RevokeSession(ctx context.Context, sessionID ids.ID, now time.Time) error
	RevokeAllSessions(ctx context.Context, userID ids.ID, now time.Time) error
	RevokeUserSession(ctx context.Context, userID, sessionID ids.ID, now time.Time) error
}

// EmailTokenStore provides atomic single-use verification and reset tokens.
type EmailTokenStore interface {
	CreateEmailToken(ctx context.Context, userID ids.ID, purpose domain.EmailPurpose, hash []byte, expires, now time.Time) error
	PeekEmailToken(ctx context.Context, hash []byte, purpose domain.EmailPurpose, now time.Time) (ids.ID, error)
	ConsumeEmailToken(ctx context.Context, hash []byte, purpose domain.EmailPurpose, now time.Time) (ids.ID, error)
	InvalidateEmailTokens(ctx context.Context, userID ids.ID, now time.Time) error
}

// InviteStore provides atomic single-use invitation redemption.
type InviteStore interface {
	CreateInvite(ctx context.Context, email domain.Email, hash []byte, expires, now time.Time) error
	ConsumeInvite(ctx context.Context, hash []byte, email domain.Email, now time.Time) error
	LinkInviteUser(ctx context.Context, hash []byte, userID ids.ID) error
}

// PasswordHasher hashes and verifies passwords.
type PasswordHasher interface {
	Hash(ctx context.Context, plain string) (string, error)
	Verify(ctx context.Context, plain, encoded string) (ok, needsRehash bool, err error)
	DummyVerify(ctx context.Context, plain string)
}
