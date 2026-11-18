// Package identity is the account and session module: registration, sign-in,
// token refresh and password recovery.
//
// This package is the domain. It holds the User aggregate and the rules about
// emails, passwords and login throttling, and stays pure: standard library plus
// platform/errs and platform/ids, no clock, no hashing, no I/O. Password hashing
// and token handling happen in the application layer through ports.
package identity

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Login throttling: after lockoutThreshold consecutive failures the account
// refuses attempts for an exponentially growing window, capped at maxLockout.
// It is a backoff, not a permanent lock, so an attacker cannot lock a victim out
// for good. The IP rate limiter handles distributed guessing.
const (
	lockoutThreshold = 5
	baseLockout      = time.Minute
	maxLockout       = 15 * time.Minute
)

// LockoutFor returns how long logins are refused after the given number of
// consecutive failures (zero below the threshold).
func LockoutFor(failures int) time.Duration {
	if failures < lockoutThreshold {
		return 0
	}
	d := baseLockout << min(failures-lockoutThreshold, 10)
	return min(d, maxLockout)
}

// User is the account aggregate.
type User struct {
	id              ids.ID
	email           Email
	passwordHash    string
	emailVerifiedAt *time.Time
	failedLogins    int
	lockedUntil     *time.Time
	createdAt       time.Time
	updatedAt       time.Time
	version         int
	events          []Event
}

// State is the persistence snapshot of a User: the single mapping point between
// the domain and storage.
type State struct {
	ID              ids.ID
	Email           string
	PasswordHash    string
	EmailVerifiedAt *time.Time
	FailedLogins    int
	LockedUntil     *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Version         int
}

// Register creates a user. passwordHash is the already-hashed password (hashing
// is an application concern). verified is true when the address is already
// proven, for example when the user redeemed an invitation sent to it.
func Register(id ids.ID, email Email, passwordHash string, verified bool, now time.Time) *User {
	u := &User{id: id, email: email, passwordHash: passwordHash, createdAt: now, updatedAt: now, version: 1}
	if verified {
		u.emailVerifiedAt = &now
	}
	u.record(UserRegistered{UserID: id, Email: email, At: now})
	return u
}

// Rehydrate rebuilds a User from storage without validating or recording events.
func Rehydrate(s State) *User {
	return &User{
		id: s.ID, email: Email(s.Email), passwordHash: s.PasswordHash, emailVerifiedAt: s.EmailVerifiedAt,
		failedLogins: s.FailedLogins, lockedUntil: s.LockedUntil, createdAt: s.CreatedAt, updatedAt: s.UpdatedAt,
		version: s.Version,
	}
}

// State returns the persistence snapshot.
func (u *User) State() State {
	return State{
		ID: u.id, Email: string(u.email), PasswordHash: u.passwordHash, EmailVerifiedAt: u.emailVerifiedAt,
		FailedLogins: u.failedLogins, LockedUntil: u.lockedUntil, CreatedAt: u.createdAt, UpdatedAt: u.updatedAt,
		Version: u.version,
	}
}

// CanAttemptLogin reports whether the account is currently accepting login
// attempts (it is not inside a backoff window).
func (u *User) CanAttemptLogin(now time.Time) bool {
	return u.lockedUntil == nil || !now.Before(*u.lockedUntil)
}

// CheckCanSignIn returns ErrEmailNotVerified until the address is confirmed.
// Call it only after the password was verified, so it never reveals whether an
// account exists.
func (u *User) CheckCanSignIn() error {
	if u.emailVerifiedAt == nil {
		return ErrEmailNotVerified
	}
	return nil
}

// RecordFailedLogin counts a wrong password and starts a backoff window once the
// threshold is passed.
func (u *User) RecordFailedLogin(now time.Time) {
	u.failedLogins++
	if d := LockoutFor(u.failedLogins); d > 0 {
		until := now.Add(d)
		u.lockedUntil = &until
	}
	u.updatedAt = now
	u.record(LoginFailed{UserID: u.id, Failures: u.failedLogins, At: now})
}

// RecordSuccessfulLogin clears the failure count and any backoff window.
func (u *User) RecordSuccessfulLogin(now time.Time) {
	u.failedLogins, u.lockedUntil, u.updatedAt = 0, nil, now
	u.record(LoginSucceeded{UserID: u.id, At: now})
}

// VerifyEmail confirms the address. It is idempotent.
func (u *User) VerifyEmail(now time.Time) {
	if u.emailVerifiedAt != nil {
		return
	}
	u.emailVerifiedAt, u.updatedAt = &now, now
	u.record(EmailVerified{UserID: u.id, At: now})
}

// ChangePassword replaces the password hash and clears throttling state.
func (u *User) ChangePassword(newHash string, now time.Time) {
	u.passwordHash, u.failedLogins, u.lockedUntil, u.updatedAt = newHash, 0, nil, now
	u.record(PasswordChanged{UserID: u.id, At: now})
}

// UpgradeHash replaces the hash with one of stronger parameters. It changes
// nothing about the credential, so it records no event.
func (u *User) UpgradeHash(newHash string, now time.Time) {
	u.passwordHash, u.updatedAt = newHash, now
}

// ID returns the user's identifier.
func (u *User) ID() ids.ID { return u.id }

// HasPasswordHash reports whether the stored hash is exactly h. The login flow
// uses it under the row lock to detect that the password changed (or was reset)
// after it was verified, so a session is never created from a stale credential.
func (u *User) HasPasswordHash(h string) bool { return u.passwordHash == h }

// PasswordHash returns the stored password hash for verification.
func (u *User) PasswordHash() string { return u.passwordHash }

// PullEvents returns the recorded events and clears them.
func (u *User) PullEvents() []Event {
	out := u.events
	u.events = nil
	return out
}

func (u *User) record(e Event) { u.events = append(u.events, e) }

// EmailPurpose says what an email token may be used for.
type EmailPurpose string

// Email token purposes (stored as text with a CHECK constraint).
const (
	PurposeVerifyEmail   EmailPurpose = "verify_email"
	PurposeResetPassword EmailPurpose = "reset_password"
)
