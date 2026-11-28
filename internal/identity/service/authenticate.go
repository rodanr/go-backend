package service

import (
	"context"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/token"
)

// Authenticate resolves a bearer access token to the caller. It implements
// authctx.Authenticator: the HTTP edge calls it for every secured operation.
func (s *Service) Authenticate(ctx context.Context, accessToken string) (authctx.Principal, error) {
	if !token.WellFormed(accessToken, domain.TokenPrefixAccess) {
		return authctx.Principal{}, errs.ErrUnauthenticated
	}
	userID, sessionID, err := s.repo.Authenticate(ctx, token.Hash(accessToken), s.clock.Now())
	if err != nil {
		return authctx.Principal{}, err
	}
	return authctx.Principal{UserID: userID, SessionID: sessionID}, nil
}
