package ports

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// AccountView is the read model of a user (never carries PasswordHash).
type AccountView struct {
	ID            ids.ID
	Email         string
	EmailVerified bool
	CreatedAt     time.Time
}

// InviteResult is the plaintext invitation code returned once to an operator.
type InviteResult struct {
	Code    string
	Expires time.Time
}

// SignupCommand registers a new account.
type SignupCommand struct {
	Email      string
	Password   string
	InviteCode string
}

// VerifyEmailCommand confirms an address with the emailed token and signup password.
type VerifyEmailCommand struct {
	Token    string
	Password string
}

// DeleteAccountCommand erases the caller's account after proving their password.
type DeleteAccountCommand struct {
	UserID   ids.ID
	Password string
}

// AdminCreateInviteCommand issues a single-use invitation code.
type AdminCreateInviteCommand struct {
	Email string
}

// AdminCreateUserCommand creates a verified account directly.
type AdminCreateUserCommand struct {
	Email    string
	Password string
}

// AdminRevokeSessionsCommand revokes all sessions of Email.
type AdminRevokeSessionsCommand struct {
	Email string
}

// AdminDeleteAccountCommand erases the account of Email without a password.
type AdminDeleteAccountCommand struct {
	Email string
}

// CleanupCommand purges expired tokens, invites, revoked sessions and old audit rows.
type CleanupCommand struct{}

// RecordAuditCommand appends one idempotent auth audit log row.
type RecordAuditCommand struct {
	EventID    ids.ID
	UserID     ids.ID
	EventType  string
	OccurredAt time.Time
	Details    map[string]any
}

// GetMeQuery fetches the caller's AccountView.
type GetMeQuery struct {
	UserID ids.ID
}
