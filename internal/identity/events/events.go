// Package events is the public, versioned event contract of the identity
// module. Other modules (and the auth audit log) import this package, and
// nothing else of identity, to react to account changes. It depends only on the
// standard library and platform/ids.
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
)

// UserRegisteredV1 is published when an account is created.
type UserRegisteredV1 struct {
	UserID ids.ID    `json:"user_id"`
	Email  string    `json:"email"`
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
