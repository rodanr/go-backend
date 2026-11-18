package app

import (
	"context"

	"example.com/go-backend/internal/platform/ids"
)

// Logout ends the caller's current session.
func (s *Service) Logout(ctx context.Context, sessionID ids.ID) error {
	return s.store.RevokeSession(ctx, sessionID, s.clock.Now())
}

// LogoutAll ends every session of the user, on every device.
func (s *Service) LogoutAll(ctx context.Context, userID ids.ID) error {
	return s.store.RevokeAllSessions(ctx, userID, s.clock.Now())
}
