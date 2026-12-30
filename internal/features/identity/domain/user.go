// Package domain holds the identity business rules: the encapsulated User
// aggregate, Email value object, password policy, token prefixes, domain events
// and error codes. It does no I/O and imports only stdlib, platform/errs and
// platform/ids.
package domain

import (
	"log/slog"
	"time"

	"example.com/go-backend/internal/platform/ids"
)

const (
	lockoutThreshold = 5
	baseLockout      = time.Minute
	maxLockout       = 15 * time.Minute
)

// LockoutFor returns how long logins are refused after consecutive failures.
func LockoutFor(failures int) time.Duration {
	if failures < lockoutThreshold {
		return 0
	}
	d := baseLockout << min(failures-lockoutThreshold, 10)
	return min(d, maxLockout)
}

// User is the encapsulated account aggregate and its credential/throttling rules.
type User struct {
	id              ids.ID
	email           Email
	passwordHash    string
	emailVerifiedAt *time.Time
	failedLogins    int
	lockedUntil     *time.Time
	deletedAt       *time.Time
	createdAt       time.Time
	updatedAt       time.Time
	version         int
	events          []Event
}

// UserSnapshot is the mechanical persistence snapshot used to rehydrate a User
// from storage without re-running creation validation.
type UserSnapshot struct {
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

// NewUser creates a new User aggregate and raises UserRegistered.
func NewUser(id ids.ID, email Email, passwordHash string, verified bool, now time.Time) *User {
	u := &User{id: id, email: email, passwordHash: passwordHash, createdAt: now, updatedAt: now, version: 1}
	if verified {
		t := now
		u.emailVerifiedAt = &t
	}
	u.events = append(u.events, UserRegistered{UserID: id, At: now})
	return u
}

// RehydrateUser rebuilds a User from trusted storage rows.
func RehydrateUser(s UserSnapshot) *User {
	return &User{
		id: s.ID, email: s.Email, passwordHash: s.PasswordHash,
		emailVerifiedAt: copyTime(s.EmailVerifiedAt),
		failedLogins:    s.FailedLogins,
		lockedUntil:     copyTime(s.LockedUntil),
		deletedAt:       copyTime(s.DeletedAt),
		createdAt:       s.CreatedAt,
		updatedAt:       s.UpdatedAt,
		version:         s.Version,
	}
}

func copyTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

// ID returns the user identifier.
func (u *User) ID() ids.ID { return u.id }

// Email returns the user's normalised email address.
func (u *User) Email() Email { return u.email }

// PasswordHash returns the encoded password hash.
func (u *User) PasswordHash() string { return u.passwordHash }

// EmailVerifiedAt returns a copy of the verification timestamp, or nil.
func (u *User) EmailVerifiedAt() *time.Time { return copyTime(u.emailVerifiedAt) }

// FailedLogins returns consecutive failed login count.
func (u *User) FailedLogins() int { return u.failedLogins }

// LockedUntil returns a copy of the lockout deadline, or nil.
func (u *User) LockedUntil() *time.Time { return copyTime(u.lockedUntil) }

// DeletedAt returns a copy of the deletion timestamp, or nil.
func (u *User) DeletedAt() *time.Time { return copyTime(u.deletedAt) }

// CreatedAt returns when the account was created.
func (u *User) CreatedAt() time.Time { return u.createdAt }

// UpdatedAt returns when the account was last updated.
func (u *User) UpdatedAt() time.Time { return u.updatedAt }

// Version returns the optimistic-concurrency version.
func (u *User) Version() int { return u.version }

// PullEvents returns and clears all domain events recorded on this aggregate.
func (u *User) PullEvents() []Event {
	if len(u.events) == 0 {
		return nil
	}
	out := u.events
	u.events = nil
	return out
}

// LogValue keeps the password hash out of logs even if a *User is logged.
func (u *User) LogValue() slog.Value {
	return slog.GroupValue(slog.String("id", u.id.String()), slog.Bool("verified", u.Verified()))
}

// Verified reports whether the email address has been confirmed.
func (u *User) Verified() bool { return u.emailVerifiedAt != nil }

// CanAttemptLogin reports whether the account is outside any backoff window.
func (u *User) CanAttemptLogin(now time.Time) bool {
	return u.lockedUntil == nil || !now.Before(*u.lockedUntil)
}

// CheckCanSignIn returns ErrEmailNotVerified until the address is confirmed.
func (u *User) CheckCanSignIn() error {
	if !u.Verified() {
		return ErrEmailNotVerified
	}
	return nil
}

// RecordFailedLogin counts a wrong password, starts backoff once threshold is
// passed, and raises LoginFailed.
func (u *User) RecordFailedLogin(now time.Time) {
	u.failedLogins++
	if d := LockoutFor(u.failedLogins); d > 0 {
		until := now.Add(d)
		u.lockedUntil = &until
	}
	u.updatedAt = now
	u.events = append(u.events, LoginFailed{UserID: u.id, Failures: u.failedLogins, At: now})
}

// RecordSuccessfulLogin clears failure counters and raises LoginSucceeded.
func (u *User) RecordSuccessfulLogin(now time.Time) {
	u.failedLogins, u.lockedUntil, u.updatedAt = 0, nil, now
	u.events = append(u.events, LoginSucceeded{UserID: u.id, At: now})
}

// ClearFailures resets login throttling state without raising LoginSucceeded
// (used when email verification proves the signup password).
func (u *User) ClearFailures(now time.Time) {
	u.failedLogins, u.lockedUntil, u.updatedAt = 0, nil, now
}

// VerifyEmail confirms the address, raises EmailVerified if newly verified, and
// reports whether anything changed.
func (u *User) VerifyEmail(now time.Time) (changed bool) {
	if u.Verified() {
		return false
	}
	t := now
	u.emailVerifiedAt, u.updatedAt = &t, now
	u.events = append(u.events, EmailVerified{UserID: u.id, At: now})
	return true
}

// ChangePassword replaces the password hash, clears throttling, and raises PasswordChanged.
func (u *User) ChangePassword(newHash string, now time.Time) {
	u.passwordHash, u.failedLogins, u.lockedUntil, u.updatedAt = newHash, 0, nil, now
	u.events = append(u.events, PasswordChanged{UserID: u.id, At: now})
}

// ReplacePendingPassword replaces the credential on an unverified pending signup
// without raising PasswordChanged.
func (u *User) ReplacePendingPassword(newHash string, now time.Time) {
	u.passwordHash, u.failedLogins, u.lockedUntil, u.updatedAt = newHash, 0, nil, now
}

// Deleted reports whether the account has been deleted (tombstone).
func (u *User) Deleted() bool { return u.deletedAt != nil }

// Delete erases personal data into a tombstone and raises AccountDeleted.
func (u *User) Delete(now time.Time) (changed bool) {
	if u.Deleted() {
		return false
	}
	t := now
	u.deletedAt = &t
	u.email = Email("deleted-" + u.id.String() + "@invalid")
	u.passwordHash = ""
	u.emailVerifiedAt, u.failedLogins, u.lockedUntil, u.updatedAt = nil, 0, nil, now
	u.events = append(u.events, AccountDeleted{UserID: u.id, At: now})
	return true
}

// UpgradeHash replaces the hash with stronger parameters without changing credentials.
func (u *User) UpgradeHash(newHash string, now time.Time) {
	u.passwordHash, u.updatedAt = newHash, now
}
