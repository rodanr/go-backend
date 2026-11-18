// Package identity is the account and session feature: registration, sign-in,
// token refresh and password recovery.
//
// Everything about the feature lives under its own folder, in three layers:
//
//	identity/            entity (user.go) and use cases (service.go, login.go, ...)
//	identity/repository  the Repository over Postgres (SQL, locking, row mapping)
//	identity/handler     HTTP handlers (JSON <-> use case, nothing else)
//	identity/events      the public event contract (other features may import it)
//
// Where do I write what?
//
//	a rule about emails, passwords, throttling -> user.go, email.go, password.go
//	a use case / sequence of steps             -> its own file here (login.go, ...)
//	SQL, saving, locking                       -> repository/ and identity.sql
//	JSON/HTTP mapping                          -> handler/
//
// This file is the "service" layer: it orchestrates hashing, tokens and the
// Repository, and says which events happened. The rules live in the entity. It
// never imports net/http, SQL or generated code.
package identity

import (
	"context"
	"log/slog"
	"time"

	"example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/ratelimit"
)

// Config holds the tunable policy of the module.
type Config struct {
	// OpenSignup lets anyone register (their email must then be verified).
	// When false, registration requires an invitation.
	OpenSignup bool
	// PublicURL, when set, is the base URL of the client application used to
	// build links in emails. Without it emails contain the bare token.
	PublicURL string

	AccessTTL      time.Duration
	RefreshTTL     time.Duration
	VerifyEmailTTL time.Duration
	ResetTTL       time.Duration
	InviteTTL      time.Duration
}

// DefaultConfig returns the recommended lifetimes with invite-only signup.
func DefaultConfig() Config {
	return Config{
		AccessTTL:      15 * time.Minute,
		RefreshTTL:     30 * 24 * time.Hour,
		VerifyEmailTTL: 24 * time.Hour,
		ResetTTL:       time.Hour,
		InviteTTL:      7 * 24 * time.Hour,
	}
}

// Repository is what the service needs from storage. The service owns this
// interface; identity/repository implements it over Postgres. Tests use the real
// implementation, never a hand-written fake.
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

// Service holds the identity use cases.
type Service struct {
	repo   Repository
	hasher PasswordHasher
	mailer Mailer
	limits ratelimit.Limiter
	jobs   *jobs.Client
	clock  clock.Clock
	log    *slog.Logger
	cfg    Config
}

// NewService returns a Service.
func NewService(repo Repository, hasher PasswordHasher, mailer Mailer, limits ratelimit.Limiter, jobClient *jobs.Client, clk clock.Clock, log *slog.Logger, cfg Config) *Service {
	return &Service{repo: repo, hasher: hasher, mailer: mailer, limits: limits, jobs: jobClient, clock: clk, log: log, cfg: cfg}
}
