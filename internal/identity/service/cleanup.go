package service

import (
	"context"
	"time"

	"example.com/go-backend/internal/identity/domain"
)

// Retention for housekeeping. Tokens and invites are useless once expired; they
// are kept a day for debugging. Audit entries are kept a year; that cutoff lives in
// the database function that deletes them (the runtime role cannot delete audit
// rows itself).
const (
	tokenRetention   = 24 * time.Hour
	sessionRetention = 30 * 24 * time.Hour
)

// Cleanup deletes expired tokens and invites, revoked sessions and old audit
// entries. The periodic housekeeping job calls it; running it again is harmless.
func (s *Service) Cleanup(ctx context.Context) error {
	now := s.clock.Now()
	res, err := s.repo.Cleanup(ctx, domain.CleanupCutoffs{
		Tokens: now.Add(-tokenRetention), Session: now.Add(-sessionRetention),
	})
	if err != nil {
		return err
	}
	s.log.InfoContext(ctx, "identity cleanup",
		"access_tokens", res.AccessTokens, "refresh_tokens", res.RefreshTokens, "email_tokens", res.EmailTokens,
		"invites", res.Invites, "sessions", res.Sessions, "audit_entries", res.AuditEntries)
	return nil
}
