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
	Signup               command.SignupHandlerContract
	VerifyEmail          command.VerifyEmailHandlerContract
	Login                command.LoginHandlerContract
	Refresh              command.RefreshHandlerContract
	Logout               command.LogoutHandlerContract
	LogoutAll            command.LogoutAllHandlerContract
	RevokeSession        command.RevokeSessionHandlerContract
	ChangePassword       command.ChangePasswordHandlerContract
	RequestPasswordReset command.RequestPasswordResetHandlerContract
	HandlePasswordReset  command.HandlePasswordResetHandlerContract
	ConfirmPasswordReset command.ConfirmPasswordResetHandlerContract
	DeleteAccount        command.DeleteAccountHandlerContract
	AdminCreateInvite    command.AdminCreateInviteHandlerContract
	AdminCreateUser      command.AdminCreateUserHandlerContract
	AdminRevokeSessions  command.AdminRevokeSessionsHandlerContract
	AdminDeleteAccount   command.AdminDeleteAccountHandlerContract
	Cleanup              command.CleanupHandlerContract
	RecordAudit          command.RecordAuditHandlerContract
}

// Queries holds all inbound read query handlers of the identity feature.
type Queries struct {
	GetMe        query.GetMeHandlerContract
	ListSessions query.ListSessionsHandlerContract
	Authenticate query.AuthenticateHandlerContract
}
