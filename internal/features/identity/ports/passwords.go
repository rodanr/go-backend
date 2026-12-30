package ports

import "example.com/go-backend/internal/platform/ids"

// PasswordResetJobArgs is the background job payload for password reset requests.
type PasswordResetJobArgs struct {
	Email string `json:"email"`
}

// Kind implements jobs.Args.
func (PasswordResetJobArgs) Kind() string { return "identity.password_reset" }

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
