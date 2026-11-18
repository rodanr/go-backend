package identity

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Event is a domain event recorded by the User aggregate. The Store maps these
// to the public contract in internal/identity/events. They feed the auth audit
// log and let other modules react to account changes.
type Event interface{ isEvent() }

// UserRegistered records that an account was created.
type UserRegistered struct {
	UserID ids.ID
	Email  Email
	At     time.Time
}

// EmailVerified records that the address was confirmed.
type EmailVerified struct {
	UserID ids.ID
	At     time.Time
}

// PasswordChanged records a password change or reset.
type PasswordChanged struct {
	UserID ids.ID
	At     time.Time
}

// LoginSucceeded records a successful sign-in.
type LoginSucceeded struct {
	UserID ids.ID
	At     time.Time
}

// LoginFailed records a wrong password for an existing account.
type LoginFailed struct {
	UserID   ids.ID
	Failures int
	At       time.Time
}

func (UserRegistered) isEvent()  {}
func (EmailVerified) isEvent()   {}
func (PasswordChanged) isEvent() {}
func (LoginSucceeded) isEvent()  {}
func (LoginFailed) isEvent()     {}
