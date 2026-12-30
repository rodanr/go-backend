package ports

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// SessionTokens is a freshly issued access/refresh token pair.
type SessionTokens struct {
	AccessToken    string
	AccessExpires  time.Time
	RefreshToken   string
	RefreshExpires time.Time
}

// SessionView is one active session as seen by its owner.
type SessionView struct {
	ID        ids.ID
	CreatedAt time.Time
	ExpiresAt time.Time
	Current   bool
}

// LoginCommand authenticates credentials and starts a session.
type LoginCommand struct {
	Email    string
	Password string
}

// RefreshSessionCommand rotates a single-use refresh token.
type RefreshSessionCommand struct {
	RefreshToken string
}

// LogoutCommand ends the caller's current session.
type LogoutCommand struct {
	SessionID ids.ID
}

// LogoutAllCommand ends all sessions of UserID.
type LogoutAllCommand struct {
	UserID ids.ID
}

// RevokeSessionCommand ends one specific session owned by UserID.
type RevokeSessionCommand struct {
	UserID    ids.ID
	SessionID ids.ID
}

// ListSessionsQuery lists the caller's active sessions.
type ListSessionsQuery struct {
	UserID           ids.ID
	CurrentSessionID ids.ID
}

// AuthenticateQuery resolves a bearer access token to an authctx.Principal.
type AuthenticateQuery struct {
	AccessToken string
}
