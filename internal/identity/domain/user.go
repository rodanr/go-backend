// Package domain holds the identity business rules: the User entity, Email and
// the password policy, the domain errors and codes, and the Repository interface
// the service and the repository agree on. It does no I/O and imports only the
// standard library, platform/errs, platform/ids and identity/events.
package domain

import (
	"log/slog"
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Login throttling: after lockoutThreshold consecutive failures the account
// refuses every attempt, even with the correct password, for an exponentially
// growing window capped at maxLockout. This protects the account from guessing
// that is spread over many addresses. The cost is that anyone who knows the
// address can keep it locked by failing again each time a window ends. The
// owner's way back in is a password reset, which clears the lock (see
// TestALockedAccountRecoversThroughPasswordReset). A project that prefers to
// throttle per address follows the login-hardening recipe in docs/extending.md.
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

// User is the account entity and the rules about its credentials and throttling.
//
// This is the "entity" layer: it decides what is allowed and does no I/O, no
// hashing and no clock reads. Fields are exported so the repository can load and
// save it; outside this file and repository/mapping.go, never assign them
// directly: call the methods so the rules apply. No public use case returns a
// *User (see Account), so the password hash never leaves the feature.
type User struct {
	ID              ids.ID
	Email           Email
	PasswordHash    string
	EmailVerifiedAt *time.Time
	FailedLogins    int
	LockedUntil     *time.Time
	DeletedAt       *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Version         int
}

// NewUser creates a user. passwordHash is the already-hashed password (hashing
// is a service concern). verified is true when the address is already proven,
// for example when the user redeemed an invitation sent to it.
func NewUser(id ids.ID, email Email, passwordHash string, verified bool, now time.Time) *User {
	u := &User{ID: id, Email: email, PasswordHash: passwordHash, CreatedAt: now, UpdatedAt: now, Version: 1}
	if verified {
		u.EmailVerifiedAt = &now
	}
	return u
}

// LogValue keeps the password hash out of logs even if a *User is logged.
func (u *User) LogValue() slog.Value {
	return slog.GroupValue(slog.String("id", u.ID.String()), slog.Bool("verified", u.Verified()))
}

// Verified reports whether the email address has been confirmed.
func (u *User) Verified() bool { return u.EmailVerifiedAt != nil }

// CanAttemptLogin reports whether the account is currently accepting login
// attempts (it is not inside a backoff window).
func (u *User) CanAttemptLogin(now time.Time) bool {
	return u.LockedUntil == nil || !now.Before(*u.LockedUntil)
}

// CheckCanSignIn returns ErrEmailNotVerified until the address is confirmed.
// Call it only after the password was verified, so it never reveals whether an
// account exists.
func (u *User) CheckCanSignIn() error {
	if !u.Verified() {
		return ErrEmailNotVerified
	}
	return nil
}

// RecordFailedLogin counts a wrong password and starts a backoff window once the
// threshold is passed.
func (u *User) RecordFailedLogin(now time.Time) {
	u.FailedLogins++
	if d := LockoutFor(u.FailedLogins); d > 0 {
		until := now.Add(d)
		u.LockedUntil = &until
	}
	u.UpdatedAt = now
}

// RecordSuccessfulLogin clears the failure count and any backoff window.
func (u *User) RecordSuccessfulLogin(now time.Time) {
	u.FailedLogins, u.LockedUntil, u.UpdatedAt = 0, nil, now
}

// VerifyEmail confirms the address and reports whether anything changed (it is
// idempotent, so a second call returns false).
func (u *User) VerifyEmail(now time.Time) (changed bool) {
	if u.Verified() {
		return false
	}
	u.EmailVerifiedAt, u.UpdatedAt = &now, now
	return true
}

// ChangePassword replaces the password hash and clears throttling state.
func (u *User) ChangePassword(newHash string, now time.Time) {
	u.PasswordHash, u.FailedLogins, u.LockedUntil, u.UpdatedAt = newHash, 0, nil, now
}

// Deleted reports whether the account has been deleted (it is only a tombstone).
func (u *User) Deleted() bool { return u.DeletedAt != nil }

// Delete erases the personal data of the account: the email address becomes an
// unreachable tombstone, the password hash goes, and every throttling and
// verification trace with them. The row and its id stay so what refers to them
// (other features' rows, the audit log) remains valid. It reports whether
// anything changed (deleting twice does nothing).
func (u *User) Delete(now time.Time) (changed bool) {
	if u.Deleted() {
		return false
	}
	u.DeletedAt = &now
	u.Email = Email("deleted-" + u.ID.String() + "@invalid") // not a parseable address: no one can sign in or reset it
	u.PasswordHash = ""
	u.EmailVerifiedAt, u.FailedLogins, u.LockedUntil, u.UpdatedAt = nil, 0, nil, now
	return true
}

// UpgradeHash replaces the hash with one of stronger parameters. It changes
// nothing about the credential.
func (u *User) UpgradeHash(newHash string, now time.Time) {
	u.PasswordHash, u.UpdatedAt = newHash, now
}
