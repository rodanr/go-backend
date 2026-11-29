// Plain data types that the Repository methods take and return: issued token
// pairs, the outcome of a refresh rotation, audit rows and cleanup counts.

package domain

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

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

// SessionInfo is an active session as the account owner sees it.
type SessionInfo struct {
	ID        ids.ID
	CreatedAt time.Time
}

// Mail is a transactional email to queue with QueueMail: plain text, one recipient.
type Mail struct {
	To      Email
	Subject string
	Text    string
}

// CleanupResult counts what a Cleanup run deleted.
type CleanupResult struct {
	AccessTokens, RefreshTokens, EmailTokens, Invites, Sessions, AuditEntries int64
}

// CleanupCutoffs say how old a row must be before it is deleted.
type CleanupCutoffs struct {
	Tokens  time.Time // expired tokens and invites older than this
	Session time.Time // sessions revoked before this
}

// EmailPurpose says what an email token may be used for.
type EmailPurpose string

// Email token purposes (stored as text with a CHECK constraint).
const (
	PurposeVerifyEmail   EmailPurpose = "verify_email"
	PurposeResetPassword EmailPurpose = "reset_password"
)
