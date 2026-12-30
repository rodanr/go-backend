package ports

import (
	"context"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/ids"
)

// Tokens are the hashes and expiry times of one issued access/refresh pair.
type Tokens struct {
	AccessHash     []byte
	AccessExpires  time.Time
	RefreshHash    []byte
	RefreshExpires time.Time
}

// RotateOutcome says what happened to a presented refresh token.
type RotateOutcome int

// Refresh rotation outcomes.
const (
	Rotated RotateOutcome = iota
	Reused
	Invalid
)

// RotateResult is the outcome of SessionStore.RotateRefresh.
type RotateResult struct {
	Outcome   RotateOutcome
	UserID    ids.ID
	SessionID ids.ID
}

// EmailPurpose distinguishes verification and password-reset tokens.
type EmailPurpose string

// Email token purposes.
const (
	PurposeVerifyEmail   EmailPurpose = "verify_email"
	PurposeResetPassword EmailPurpose = "reset_password"
)

// SessionInfo is a raw active session record returned by SessionReader.
type SessionInfo struct {
	ID        ids.ID
	CreatedAt time.Time
}

// AuditEntry is one row of the append-only auth audit log.
type AuditEntry struct {
	EventID    ids.ID
	UserID     *ids.ID
	EventType  string
	OccurredAt time.Time
	Details    []byte
}

// CleanupCutoffs specify retention thresholds for housekeeping.
type CleanupCutoffs struct {
	Tokens  time.Time
	Session time.Time
}

// CleanupResult reports how many expired rows were deleted.
type CleanupResult struct {
	AccessTokens, RefreshTokens, EmailTokens, Invites, Sessions, AuditEntries int64
}

// --- Segregated Outbound Ports (Write & Atomic Stores) ---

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
	StartSession(ctx context.Context, userID, sessionID ids.ID, t Tokens, now time.Time) error
	RotateRefresh(ctx context.Context, presentedHash []byte, next Tokens, now, oldestSession time.Time) (RotateResult, error)
	RevokeSession(ctx context.Context, sessionID ids.ID, now time.Time) error
	RevokeAllSessions(ctx context.Context, userID ids.ID, now time.Time) error
	RevokeUserSession(ctx context.Context, userID, sessionID ids.ID, now time.Time) error
}

// EmailTokenStore provides atomic single-use verification and reset tokens.
type EmailTokenStore interface {
	CreateEmailToken(ctx context.Context, userID ids.ID, purpose EmailPurpose, hash []byte, expires, now time.Time) error
	PeekEmailToken(ctx context.Context, hash []byte, purpose EmailPurpose, now time.Time) (ids.ID, error)
	ConsumeEmailToken(ctx context.Context, hash []byte, purpose EmailPurpose, now time.Time) (ids.ID, error)
	InvalidateEmailTokens(ctx context.Context, userID ids.ID, now time.Time) error
}

// InviteStore provides atomic single-use invitation redemption.
type InviteStore interface {
	CreateInvite(ctx context.Context, email domain.Email, hash []byte, expires, now time.Time) error
	ConsumeInvite(ctx context.Context, hash []byte, email domain.Email, now time.Time) error
	LinkInviteUser(ctx context.Context, hash []byte, userID ids.ID) error
}

// AuditRecorder appends idempotent audit entries.
type AuditRecorder interface {
	RecordAudit(ctx context.Context, e AuditEntry) error
}

// Cleaner deletes expired tokens, invites, revoked sessions and old audit entries.
type Cleaner interface {
	Cleanup(ctx context.Context, c CleanupCutoffs) (CleanupResult, error)
}

// PasswordHasher hashes and verifies passwords.
type PasswordHasher interface {
	Hash(ctx context.Context, plain string) (string, error)
	Verify(ctx context.Context, plain, encoded string) (ok, needsRehash bool, err error)
	DummyVerify(ctx context.Context, plain string)
}

// --- Segregated Outbound Ports (Read-Only Queries) ---

// AccountReader reads AccountView directly without loading PasswordHash.
type AccountReader interface {
	GetAccount(ctx context.Context, userID ids.ID) (AccountView, error)
}

// SessionReader lists active sessions of a user.
type SessionReader interface {
	ListSessions(ctx context.Context, userID ids.ID, now, oldestSession time.Time, limit int) ([]SessionInfo, error)
}

// TokenAuthenticator resolves an access token hash to (userID, sessionID),
// enforcing both token expiry and the absolute session age ceiling (oldestSession).
type TokenAuthenticator interface {
	Authenticate(ctx context.Context, accessHash []byte, now, oldestSession time.Time) (userID, sessionID ids.ID, err error)
}
