package service

import (
	"context"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/platform/token"
)

// Refresh exchanges a refresh token for a new access/refresh pair. Each refresh
// token works exactly once; presenting a used one means a copy leaked, and the
// whole session is revoked. A session older than Config.MaxSessionAge cannot be
// refreshed at all, however recently it was: the user signs in again.
func (s *Service) Refresh(ctx context.Context, refreshToken string) (Session, error) {
	if !token.WellFormed(refreshToken, domain.TokenPrefixRefresh) {
		return Session{}, domain.ErrInvalidRefresh
	}
	now := s.clock.Now()
	sess, tokens, err := s.newTokens(now)
	if err != nil {
		return Session{}, err
	}

	res, err := s.repo.RotateRefresh(ctx, token.Hash(refreshToken), tokens, now, now.Add(-s.cfg.MaxSessionAge))
	if err != nil {
		return Session{}, err
	}
	switch res.Outcome {
	case domain.Rotated:
		return sess, nil
	case domain.Reused:
		s.log.WarnContext(ctx, "refresh token reuse detected; session revoked", "session_id", res.SessionID)
		return Session{}, domain.ErrInvalidRefresh
	default:
		return Session{}, domain.ErrInvalidRefresh
	}
}
