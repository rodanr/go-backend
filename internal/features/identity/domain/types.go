package domain

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Token prefixes distinguish token classes before any database lookup.
const (
	TokenPrefixAccess  = "at_"
	TokenPrefixRefresh = "rt_"
	TokenPrefixEmail   = "et_"
	TokenPrefixInvite  = "iv_"
)

// Tokens are the hashes and expiry times of one issued access/refresh pair.
type Tokens struct {
	AccessHash     []byte
	AccessExpires  time.Time
	RefreshHash    []byte
	RefreshExpires time.Time
}

// RotateOutcome says what happened to a presented refresh token.
type RotateOutcome int

// Refresh rotation outcomes.
const (
	Rotated RotateOutcome = iota
	Reused
	Invalid
)

// RotateResult is the outcome of a refresh-token rotation attempt.
type RotateResult struct {
	Outcome   RotateOutcome
	UserID    ids.ID
	SessionID ids.ID
}

// EmailPurpose distinguishes verification and password-reset tokens.
type EmailPurpose string

// Email token purposes.
const (
	PurposeVerifyEmail   EmailPurpose = "verify_email"
	PurposeResetPassword EmailPurpose = "reset_password"
)

// AuditEntry is one row of the append-only auth audit log.
type AuditEntry struct {
	EventID    ids.ID
	UserID     *ids.ID
	EventType  string
	OccurredAt time.Time
	Details    []byte
}

// CleanupCutoffs specify retention thresholds for housekeeping.
type CleanupCutoffs struct {
	Tokens  time.Time
	Session time.Time
}

// CleanupResult reports how many expired rows were deleted.
type CleanupResult struct {
	AccessTokens, RefreshTokens, EmailTokens, Invites, Sessions, AuditEntries int64
}
