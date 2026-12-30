// Package ports defines the explicit Hexagonal boundary of the identity
// feature: inbound command/query contracts & DTOs (inbound.go, accounts.go,
// sessions.go, passwords.go) and segregated outbound persistence/hashing
// interfaces (outbound.go). Zero implementations.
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
