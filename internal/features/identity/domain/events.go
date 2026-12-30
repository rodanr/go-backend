package domain

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Event is an internal domain event raised by the User aggregate.
type Event interface{ isDomainEvent() }

// UserRegistered is raised when a new account is created.
type UserRegistered struct {
	UserID ids.ID
	At     time.Time
}

// EmailVerified is raised when an account's email is confirmed.
type EmailVerified struct {
	UserID ids.ID
	At     time.Time
}

// PasswordChanged is raised when a password is changed or reset.
type PasswordChanged struct {
	UserID ids.ID
	At     time.Time
}

// LoginSucceeded is raised on a successful sign-in.
type LoginSucceeded struct {
	UserID ids.ID
	At     time.Time
}

// LoginFailed is raised when a known account receives a wrong password.
type LoginFailed struct {
	UserID   ids.ID
	Failures int
	At       time.Time
}

// AccountDeleted is raised when an account becomes a tombstone.
type AccountDeleted struct {
	UserID ids.ID
	At     time.Time
}

func (UserRegistered) isDomainEvent()  {}
func (EmailVerified) isDomainEvent()   {}
func (PasswordChanged) isDomainEvent() {}
func (LoginSucceeded) isDomainEvent()  {}
func (LoginFailed) isDomainEvent()     {}
func (AccountDeleted) isDomainEvent()  {}
