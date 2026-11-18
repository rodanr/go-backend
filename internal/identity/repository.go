package identity

import (
	"context"
	"time"

	"example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/ids"
)

// Repository is what the use cases need from storage. The entity package owns
// this interface (the domain defines what it needs); identity/repository
// implements it over Postgres and identity/service consumes it. Tests use the
// real implementation, never a hand-written fake.
//
// Accounts are written with Create and Update. Sessions, tokens and invites are
// not entities: each of their operations is one atomic SQL statement (for example
// "use this refresh token exactly once"), because the guarantee must come from
// the database, not from a read-then-write in Go.
type Repository interface {
	// InTx runs fn with a Repository joined to one transaction, so several
	// operations (create the user AND consume the invite) commit or roll back
	// together. fn may run again after a deadlock retry: keep it free of side
	// effects outside the database.
	InTx(ctx context.Context, fn func(tx Repository) error) error

	// Create inserts a user and publishes evs in the same transaction. A
	// duplicate address returns ErrEmailTaken.
	Create(ctx context.Context, u *User, evs ...events.Event) error
	// Update loads the user under a row lock, runs fn, saves the result and
	// publishes the events fn returns, in one transaction. fn must be pure.
	Update(ctx context.Context, id ids.ID, fn func(*User) ([]events.Event, error)) (*User, error)
	FindByEmail(ctx context.Context, email Email) (*User, error)
	FindByID(ctx context.Context, id ids.ID) (*User, error)

	StartSession(ctx context.Context, userID, sessionID ids.ID, t Tokens, now time.Time) error
	RotateRefresh(ctx context.Context, presentedHash []byte, next Tokens, now time.Time) (RotateResult, error)
	Authenticate(ctx context.Context, accessHash []byte, now time.Time) (userID, sessionID ids.ID, err error)
	RevokeSession(ctx context.Context, sessionID ids.ID, now time.Time) error
	RevokeAllSessions(ctx context.Context, userID ids.ID, now time.Time) error

	CreateEmailToken(ctx context.Context, userID ids.ID, purpose EmailPurpose, hash []byte, expires, now time.Time) error
	PeekEmailToken(ctx context.Context, hash []byte, purpose EmailPurpose, now time.Time) (ids.ID, error)
	ConsumeEmailToken(ctx context.Context, hash []byte, purpose EmailPurpose, now time.Time) (ids.ID, error)
	CreateInvite(ctx context.Context, email Email, hash []byte, expires, now time.Time) error
	ConsumeInvite(ctx context.Context, hash []byte, email Email, now time.Time) error
	LinkInviteUser(ctx context.Context, hash []byte, userID ids.ID) error

	RecordAudit(ctx context.Context, e AuditEntry) error
	Cleanup(ctx context.Context, c CleanupCutoffs) (CleanupResult, error)
}

// Tokens are the hashes and expiry times of one issued access/refresh pair. The
// plaintext tokens never reach the Repository.
type Tokens struct {
	AccessHash     []byte
	AccessExpires  time.Time
	RefreshHash    []byte
	RefreshExpires time.Time
}

// RotateOutcome says what happened to a presented refresh token.
type RotateOutcome int

const (
	// Rotated means the token was valid and unused; a new pair was issued.
	Rotated RotateOutcome = iota
	// Reused means the token had already been used. Someone holds a stolen copy,
	// so the whole session was revoked.
	Reused
	// Invalid means the token is unknown, expired, or its session was revoked.
	Invalid
)

// RotateResult is the outcome of RotateRefresh.
type RotateResult struct {
	Outcome   RotateOutcome
	UserID    ids.ID
	SessionID ids.ID
}

// AuditEntry is one row of the auth audit log.
type AuditEntry struct {
	EventID    ids.ID
	UserID     *ids.ID
	EventType  string
	OccurredAt time.Time
	Details    []byte // JSON object
}

// CleanupResult counts what a Cleanup run deleted.
type CleanupResult struct {
	AccessTokens, RefreshTokens, EmailTokens, Invites, Sessions, AuditEntries int64
}

// CleanupCutoffs say how old a row must be before it is deleted.
type CleanupCutoffs struct {
	Tokens  time.Time // expired tokens and invites older than this
	Session time.Time // sessions revoked before this
	Audit   time.Time // audit entries older than this
}

// EmailPurpose says what an email token may be used for.
type EmailPurpose string

// Email token purposes (stored as text with a CHECK constraint).
const (
	PurposeVerifyEmail   EmailPurpose = "verify_email"
	PurposeResetPassword EmailPurpose = "reset_password"
)
