// Package ports defines the explicit Hexagonal boundary of the identity
// feature: inbound command/query contracts & DTOs (inbound.go) and segregated
// outbound persistence/hashing interfaces (outbound.go). Zero implementations.
package ports

import (
	"time"

	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/cqrs"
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

// AccountView is the read model of a user (never carries PasswordHash).
type AccountView struct {
	ID            ids.ID
	Email         string
	EmailVerified bool
	CreatedAt     time.Time
}

// SessionTokens is a freshly issued access/refresh token pair.
type SessionTokens struct {
	AccessToken    string
	AccessExpires  time.Time
	RefreshToken   string
	RefreshExpires time.Time
}

// SessionView is one active session as seen by its owner.
type SessionView struct {
	ID        ids.ID
	CreatedAt time.Time
	ExpiresAt time.Time
	Current   bool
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

// --- Commands ---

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

// LoginCommand authenticates credentials and starts a session.
type LoginCommand struct {
	Email    string
	Password string
}

// RefreshSessionCommand rotates a single-use refresh token.
type RefreshSessionCommand struct {
	RefreshToken string
}

// LogoutCommand ends the caller's current session.
type LogoutCommand struct {
	SessionID ids.ID
}

// LogoutAllCommand ends all sessions of UserID.
type LogoutAllCommand struct {
	UserID ids.ID
}

// RevokeSessionCommand ends one specific session owned by UserID.
type RevokeSessionCommand struct {
	UserID    ids.ID
	SessionID ids.ID
}

// ChangePasswordCommand replaces the caller's password and revokes all sessions.
type ChangePasswordCommand struct {
	UserID          ids.ID
	CurrentPassword string
	NewPassword     string
}

// RequestPasswordResetCommand queues a password reset job.
type RequestPasswordResetCommand struct {
	Email string
}

// HandlePasswordResetCommand executes the queued password reset job.
type HandlePasswordResetCommand struct {
	Email string
}

// ConfirmPasswordResetCommand applies a password reset token.
type ConfirmPasswordResetCommand struct {
	Token       string
	NewPassword string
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

// --- Queries ---

// GetMeQuery fetches the caller's AccountView.
type GetMeQuery struct {
	UserID ids.ID
}

// ListSessionsQuery lists the caller's active sessions.
type ListSessionsQuery struct {
	UserID           ids.ID
	CurrentSessionID ids.ID
}

// AuthenticateQuery resolves a bearer access token to an authctx.Principal.
type AuthenticateQuery struct {
	AccessToken string
}

// Commands groups all inbound write ports of the identity feature.
type Commands struct {
	Signup               cqrs.CommandHandler[SignupCommand]
	VerifyEmail          cqrs.CommandHandler[VerifyEmailCommand]
	Login                cqrs.CommandResultHandler[LoginCommand, SessionTokens]
	Refresh              cqrs.CommandResultHandler[RefreshSessionCommand, SessionTokens]
	Logout               cqrs.CommandHandler[LogoutCommand]
	LogoutAll            cqrs.CommandHandler[LogoutAllCommand]
	RevokeSession        cqrs.CommandHandler[RevokeSessionCommand]
	ChangePassword       cqrs.CommandHandler[ChangePasswordCommand]
	RequestPasswordReset cqrs.CommandHandler[RequestPasswordResetCommand]
	HandlePasswordReset  cqrs.CommandHandler[HandlePasswordResetCommand]
	ConfirmPasswordReset cqrs.CommandHandler[ConfirmPasswordResetCommand]
	DeleteAccount        cqrs.CommandHandler[DeleteAccountCommand]
	AdminCreateInvite    cqrs.CommandResultHandler[AdminCreateInviteCommand, InviteResult]
	AdminCreateUser      cqrs.CommandResultHandler[AdminCreateUserCommand, ids.ID]
	AdminRevokeSessions  cqrs.CommandHandler[AdminRevokeSessionsCommand]
	AdminDeleteAccount   cqrs.CommandHandler[AdminDeleteAccountCommand]
	Cleanup              cqrs.CommandHandler[CleanupCommand]
	RecordAudit          cqrs.CommandHandler[RecordAuditCommand]
}

// Queries groups all inbound read ports of the identity feature.
type Queries struct {
	GetMe        cqrs.QueryHandler[GetMeQuery, AccountView]
	ListSessions cqrs.QueryHandler[ListSessionsQuery, []SessionView]
	Authenticate cqrs.QueryHandler[AuthenticateQuery, authctx.Principal]
}
