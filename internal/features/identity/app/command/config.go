package command

import (
	"context"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/ids"
)

// Config holds the tunable policy of the identity feature.
type Config struct {
	OpenSignup     bool
	PublicURL      string
	AccessTTL      time.Duration
	RefreshTTL     time.Duration
	MaxSessionAge  time.Duration
	VerifyEmailTTL time.Duration
	ResetTTL       time.Duration
	InviteTTL      time.Duration
}

// DefaultConfig returns the recommended lifetimes with invite-only signup.
func DefaultConfig() Config {
	return Config{
		AccessTTL:      15 * time.Minute,
		RefreshTTL:     30 * 24 * time.Hour,
		MaxSessionAge:  90 * 24 * time.Hour,
		VerifyEmailTTL: 24 * time.Hour,
		ResetTTL:       time.Hour,
		InviteTTL:      7 * 24 * time.Hour,
	}
}

// SessionTokens is a freshly issued access/refresh token pair.
type SessionTokens struct {
	AccessToken    string
	AccessExpires  time.Time
	RefreshToken   string
	RefreshExpires time.Time
}

// InviteResult is the plaintext invitation code returned once to an operator.
type InviteResult struct {
	Code    string
	Expires time.Time
}

// PasswordResetJobArgs is the background job payload for password reset requests.
type PasswordResetJobArgs struct {
	Email string `json:"email"`
}

// Kind implements jobs.Args.
func (PasswordResetJobArgs) Kind() string { return "identity.password_reset" }

// --- Consumer-side outbound interfaces (satisfied implicitly by adapters/postgres) ---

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

// AuditRecorder appends idempotent audit entries.
type AuditRecorder interface {
	RecordAudit(ctx context.Context, e domain.AuditEntry) error
}

// Cleaner deletes expired tokens, invites, revoked sessions and old audit entries.
type Cleaner interface {
	Cleanup(ctx context.Context, c domain.CleanupCutoffs) (domain.CleanupResult, error)
}

// PasswordHasher hashes and verifies passwords.
type PasswordHasher interface {
	Hash(ctx context.Context, plain string) (string, error)
	Verify(ctx context.Context, plain, encoded string) (ok, needsRehash bool, err error)
	DummyVerify(ctx context.Context, plain string)
}
