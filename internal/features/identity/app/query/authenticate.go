package query

import (
	"context"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/token"
)

// AuthenticateHandler resolves a bearer access token to an authctx.Principal.
type AuthenticateHandler struct {
	auth          ports.TokenAuthenticator
	clock         clock.Clock
	maxSessionAge time.Duration
}

// NewAuthenticateHandler returns an AuthenticateHandler.
func NewAuthenticateHandler(auth ports.TokenAuthenticator, clk clock.Clock, maxSessionAge time.Duration) *AuthenticateHandler {
	return &AuthenticateHandler{auth: auth, clock: clk, maxSessionAge: maxSessionAge}
}

// Handle implements cqrs.QueryHandler[ports.AuthenticateQuery, authctx.Principal].
func (h *AuthenticateHandler) Handle(ctx context.Context, q ports.AuthenticateQuery) (authctx.Principal, error) {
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
