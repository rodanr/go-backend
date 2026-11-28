package identity

import (
	"context"

	"example.com/go-backend/internal/platform/token"
)

// Refresh exchanges a refresh token for a new access/refresh pair. Each refresh
// token works exactly once; presenting a used one means a copy leaked, and the
// whole session is revoked.
func (s *Service) Refresh(ctx context.Context, refreshToken string) (Session, error) {
	if !token.WellFormed(refreshToken, TokenPrefixRefresh) {
		return Session{}, ErrInvalidRefresh
	}
	now := s.clock.Now()
	sess, tokens, err := s.newTokens(now)
	if err != nil {
		return Session{}, err
	}

	res, err := s.repo.RotateRefresh(ctx, token.Hash(refreshToken), tokens, now)
	if err != nil {
		return Session{}, err
	}
	switch res.Outcome {
	case Rotated:
		return sess, nil
	case Reused:
		s.log.WarnContext(ctx, "refresh token reuse detected; session revoked", "session_id", res.SessionID)
		return Session{}, ErrInvalidRefresh
	default:
		return Session{}, ErrInvalidRefresh
	}
}
