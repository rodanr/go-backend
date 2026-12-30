// Package app is the application facade of the identity feature, grouping every
// inbound write command and read query handler into one Application struct.
package app

import (
	"example.com/go-backend/internal/features/identity/app/command"
	"example.com/go-backend/internal/features/identity/app/query"
)

// Config holds the tunable policy of the identity feature.
type Config = command.Config

// DefaultConfig returns the recommended lifetimes with invite-only signup.
func DefaultConfig() Config { return command.DefaultConfig() }

// Application exposes all inbound write and read capabilities of the identity feature.
type Application struct {
	Commands Commands
	Queries  Queries
}

// Commands holds all inbound write command handlers of the identity feature.
type Commands struct {
	Signup               command.SignupHandler
	VerifyEmail          command.VerifyEmailHandler
	Login                command.LoginHandler
	Refresh              command.RefreshHandler
	Logout               command.LogoutHandler
	LogoutAll            command.LogoutAllHandler
	RevokeSession        command.RevokeSessionHandler
	ChangePassword       command.ChangePasswordHandler
	RequestPasswordReset command.RequestPasswordResetHandler
	HandlePasswordReset  command.HandlePasswordResetHandler
	ConfirmPasswordReset command.ConfirmPasswordResetHandler
	DeleteAccount        command.DeleteAccountHandler
	AdminCreateInvite    command.AdminCreateInviteHandler
	AdminCreateUser      command.AdminCreateUserHandler
	AdminRevokeSessions  command.AdminRevokeSessionsHandler
	AdminDeleteAccount   command.AdminDeleteAccountHandler
	Cleanup              command.CleanupHandler
	RecordAudit          command.RecordAuditHandler
}

// Queries holds all inbound read query handlers of the identity feature.
type Queries struct {
	GetMe        query.GetMeHandler
	ListSessions query.ListSessionsHandler
	Authenticate query.AuthenticateHandler
}
