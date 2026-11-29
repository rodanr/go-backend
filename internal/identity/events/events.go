// Package events is the public, versioned event contract of the identity
// feature. Other features (and the auth audit log) import this package, and
// nothing else of identity, to react to account changes. It depends only on the
// standard library and platform/ids.
package events

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Event is implemented by every payload in this package. Use cases return events
// from their writes; the repository publishes them in the same transaction.
type Event interface{ isEvent() }

// Event type names, stable.
const (
	TypeUserRegistered  = "identity.user_registered"
	TypeEmailVerified   = "identity.email_verified"
	TypePasswordChanged = "identity.password_changed"
	TypeLoginSucceeded  = "identity.login_succeeded"
	TypeLoginFailed     = "identity.login_failed"
	TypeAccountDeleted  = "identity.account_deleted"
)

// UserRegisteredV1 is published when an account is created. Like every event it
// carries ids, never personal data (no email address): payloads are copied into
// job rows, and subscribers that need more read it from the account.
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

// AccountDeletedV1 is published when an account is deleted. Features that hold
// data about the user subscribe and erase it (idempotently: delivery is at least
// once).
type AccountDeletedV1 struct {
	UserID ids.ID    `json:"user_id"`
	At     time.Time `json:"at"`
}

func (AccountDeletedV1) isEvent()  {}
func (UserRegisteredV1) isEvent()  {}
func (EmailVerifiedV1) isEvent()   {}
func (PasswordChangedV1) isEvent() {}
func (LoginSucceededV1) isEvent()  {}
func (LoginFailedV1) isEvent()     {}
