package domain

import (
	"context"
	"time"

	"example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/ids"
)

// Repository is what the use cases need from storage. This package owns the
// interface (the consumer defines what it needs); identity/postgres
// implements it over Postgres and the use cases consume it. Tests use the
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
	// RotateRefresh exchanges a refresh token for next, exactly once. Sessions
	// started before oldestSession are too old to refresh (Invalid).
	RotateRefresh(ctx context.Context, presentedHash []byte, next Tokens, now, oldestSession time.Time) (RotateResult, error)
	Authenticate(ctx context.Context, accessHash []byte, now time.Time) (userID, sessionID ids.ID, err error)
	RevokeSession(ctx context.Context, sessionID ids.ID, now time.Time) error
	RevokeAllSessions(ctx context.Context, userID ids.ID, now time.Time) error
	// ListSessions returns the user's sessions that can still be refreshed and were
	// started after oldestSession, newest first, at most limit.
	ListSessions(ctx context.Context, userID ids.ID, now, oldestSession time.Time, limit int) ([]SessionInfo, error)
	// RevokeUserSession ends one session of this user. A session that is not theirs,
	// does not exist or is already ended is errs.ErrNotFound: callers cannot tell which.
	RevokeUserSession(ctx context.Context, userID, sessionID ids.ID, now time.Time) error
	// InvalidateEmailTokens uses up every outstanding email token of the user.
	InvalidateEmailTokens(ctx context.Context, userID ids.ID, now time.Time) error

	CreateEmailToken(ctx context.Context, userID ids.ID, purpose EmailPurpose, hash []byte, expires, now time.Time) error
	PeekEmailToken(ctx context.Context, hash []byte, purpose EmailPurpose, now time.Time) (ids.ID, error)
	ConsumeEmailToken(ctx context.Context, hash []byte, purpose EmailPurpose, now time.Time) (ids.ID, error)
	CreateInvite(ctx context.Context, email Email, hash []byte, expires, now time.Time) error
	ConsumeInvite(ctx context.Context, hash []byte, email Email, now time.Time) error
	LinkInviteUser(ctx context.Context, hash []byte, userID ids.ID) error

	// QueueMail queues an email for delivery in the same transaction as the other
	// operations of this Repository: inside InTx it commits or rolls back with them,
	// so a token and the email that carries it cannot come apart. Delivery happens
	// later, in a background job.
	QueueMail(ctx context.Context, m Mail) error

	RecordAudit(ctx context.Context, e AuditEntry) error
	Cleanup(ctx context.Context, c CleanupCutoffs) (CleanupResult, error)
}
