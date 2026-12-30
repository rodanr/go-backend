// Package events is the public, versioned integration event contract of the
// identity feature. Other features may import this package (and nothing else
// of identity) to react to account changes.
package events

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Event type names, stable.
const (
	TypeUserRegistered  = "identity.user_registered"
	TypeEmailVerified   = "identity.email_verified"
	TypePasswordChanged = "identity.password_changed"
	TypeLoginSucceeded  = "identity.login_succeeded"
	TypeLoginFailed     = "identity.login_failed"
	TypeAccountDeleted  = "identity.account_deleted"
)

// UserRegisteredV1 is published when an account is created (IDs only).
type UserRegisteredV1 struct {
	UserID ids.ID    `json:"user_id"`
	At     time.Time `json:"at"`
}

// EmailVerifiedV1 is published when an address is confirmed.
type EmailVerifiedV1 struct {
	UserID ids.ID    `json:"user_id"`
	At     time.Time `json:"at"`
}

// PasswordChangedV1 is published on a password change or reset.
type PasswordChangedV1 struct {
	UserID ids.ID    `json:"user_id"`
	At     time.Time `json:"at"`
}

// LoginSucceededV1 is published on a successful sign-in.
type LoginSucceededV1 struct {
	UserID ids.ID    `json:"user_id"`
	At     time.Time `json:"at"`
}

// LoginFailedV1 is published when a known account gets a wrong password.
type LoginFailedV1 struct {
	UserID   ids.ID    `json:"user_id"`
	Failures int       `json:"failures"`
	At       time.Time `json:"at"`
}

// AccountDeletedV1 is published when an account is deleted.
type AccountDeletedV1 struct {
	UserID ids.ID    `json:"user_id"`
	At     time.Time `json:"at"`
}
