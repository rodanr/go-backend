package query

import (
	"context"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/token"
)

// Authenticate resolves a bearer access token to an authctx.Principal.
type Authenticate struct {
	AccessToken string
}

// AuthenticateHandlerContract is the decorated handler contract for Authenticate.
type AuthenticateHandlerContract = cqrs.QueryHandler[Authenticate, authctx.Principal]

// TokenAuthenticator resolves an access token hash to (userID, sessionID),
// enforcing both token expiry and the absolute session age ceiling (oldestSession).
type TokenAuthenticator interface {
	Authenticate(ctx context.Context, accessHash []byte, now, oldestSession time.Time) (userID, sessionID ids.ID, err error)
}

// AuthenticateHandler resolves a bearer access token to an authctx.Principal.
type AuthenticateHandler struct {
	auth          TokenAuthenticator
	clock         clock.Clock
	maxSessionAge time.Duration
}

// NewAuthenticateHandler returns an AuthenticateHandler.
func NewAuthenticateHandler(auth TokenAuthenticator, clk clock.Clock, maxSessionAge time.Duration) *AuthenticateHandler {
	return &AuthenticateHandler{auth: auth, clock: clk, maxSessionAge: maxSessionAge}
}

// Handle implements AuthenticateHandlerContract.
func (h *AuthenticateHandler) Handle(ctx context.Context, q Authenticate) (authctx.Principal, error) {
	if !token.WellFormed(q.AccessToken, domain.TokenPrefixAccess) {
		return authctx.Principal{}, errs.ErrUnauthenticated
	}
	now := h.clock.Now()
	userID, sessionID, err := h.auth.Authenticate(ctx, token.Hash(q.AccessToken), now, now.Add(-h.maxSessionAge))
	if err != nil {
		return authctx.Principal{}, err
	}
	return authctx.Principal{UserID: userID, SessionID: sessionID}, nil
}
